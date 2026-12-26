package center

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	distScopeRelease              = "release"
	distScopeKernel               = "kernel"
	distScopeNetbucket            = "netbucket"
	distScopeGeoIP                = "geoip"
	maxPrepareBackoffEntries      = 256
	prepareBackoffBase            = 10 * time.Second
	prepareBackoffMax             = 5 * time.Minute
	distributionBusyAuditInterval = time.Minute
	maxDistBusyAuditEntries       = 256
)

type prepareFailure struct {
	attempts int
	retryAt  time.Time
	errText  string
}

type assetPrepareBackoffError struct {
	retryAfter int
	reason     string
}

func (e *assetPrepareBackoffError) Error() string {
	if e.reason != "" {
		return "上游文件准备失败，退避重试中：" + e.reason
	}
	return "上游文件准备失败，退避重试中"
}

func prepareBackoffDelay(attempts int) time.Duration {
	if attempts <= 1 {
		return prepareBackoffBase
	}
	d := prepareBackoffBase
	for i := 1; i < attempts && d < prepareBackoffMax; i++ {
		d *= 2
	}
	if d > prepareBackoffMax {
		return prepareBackoffMax
	}
	return d
}

func (s *Server) shouldAuditDistBusy(scope string, gateID int, now time.Time) bool {
	key := scope + ":" + itoa(gateID)
	s.distBusyAuditMu.Lock()
	defer s.distBusyAuditMu.Unlock()
	if s.distBusyAuditAt == nil {
		s.distBusyAuditAt = make(map[string]time.Time)
	}
	if last, ok := s.distBusyAuditAt[key]; ok && now.Sub(last) < distributionBusyAuditInterval {
		return false
	}
	if len(s.distBusyAuditAt) >= maxDistBusyAuditEntries {
		var oldestKey string
		var oldestAt time.Time
		for k, at := range s.distBusyAuditAt {
			if now.Sub(at) >= distributionBusyAuditInterval {
				delete(s.distBusyAuditAt, k)
				continue
			}
			if oldestKey == "" || at.Before(oldestAt) {
				oldestKey, oldestAt = k, at
			}
		}
		if len(s.distBusyAuditAt) >= maxDistBusyAuditEntries && oldestKey != "" {
			delete(s.distBusyAuditAt, oldestKey)
		}
	}
	s.distBusyAuditAt[key] = now
	return true
}

func (s *Server) recordPrepareFailureLocked(lockKey string, err error, now time.Time) {
	if s.prepareBackoff == nil {
		s.prepareBackoff = make(map[string]prepareFailure)
	}
	prev := s.prepareBackoff[lockKey]
	attempts := prev.attempts + 1
	if len(s.prepareBackoff) >= maxPrepareBackoffEntries {
		var oldestKey string
		var oldestAt time.Time
		for k, entry := range s.prepareBackoff {
			if !now.Before(entry.retryAt) {
				delete(s.prepareBackoff, k)
				continue
			}
			if oldestKey == "" || entry.retryAt.Before(oldestAt) {
				oldestKey, oldestAt = k, entry.retryAt
			}
		}
		if len(s.prepareBackoff) >= maxPrepareBackoffEntries && oldestKey != "" {
			delete(s.prepareBackoff, oldestKey)
		}
	}
	s.prepareBackoff[lockKey] = prepareFailure{
		attempts: attempts,
		retryAt:  now.Add(prepareBackoffDelay(attempts)),
		errText:  redact(err.Error()),
	}
}

var errAssetPreparing = errors.New("正在从上游准备文件，请稍后重试")

func scopeSlotCount(scope string) int {
	switch scope {
	case distScopeRelease, distScopeKernel:
		return 3
	case distScopeNetbucket, distScopeGeoIP:
		return 2
	default:
		return 3
	}
}

func randomSlotIndex(n int) int {
	if n <= 1 {
		return 0
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0
	}
	return int(binary.LittleEndian.Uint64(b[:]) % uint64(n))
}

func (s *Server) distributionBusyRetryAfter() int {
	lo, hi := s.distributionRetryAfterBounds()
	if hi < lo {
		hi = lo
	}
	if hi <= 0 {
		return 0
	}
	if hi == lo {
		return lo
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return lo
	}
	return lo + int(binary.LittleEndian.Uint64(b[:])%uint64(hi-lo+1))
}

type pacedFileResponse struct {
	http.ResponseWriter
	writer      io.Writer
	ctrl        *http.ResponseController
	idleTimeout time.Duration
	bytes       int64
	err         error
}

func (w *pacedFileResponse) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *pacedFileResponse) Write(p []byte) (int, error) {
	if w.ctrl != nil && w.idleTimeout > 0 {
		if err := w.ctrl.SetWriteDeadline(time.Now().Add(w.idleTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			w.err = err
			return 0, err
		}
	}
	n, err := w.writer.Write(p)
	w.bytes += int64(n)
	if err != nil {
		w.err = err
	}
	return n, err
}

func (s *Server) distributeFile(c *gin.Context, path string, prepare ...func(context.Context) error) {
	s.distributeContentScope(c, distScopeRelease, func(ctx context.Context) (*os.File, error) {
		for _, fn := range prepare {
			if err := fn(ctx); err != nil {
				return nil, err
			}
		}
		return os.Open(path)
	})
}

func (s *Server) distributeContent(c *gin.Context, open func(context.Context) (*os.File, error)) {
	s.distributeContentScope(c, distScopeRelease, open)
}

func (s *Server) tryAcquireScopeSlot(ctx context.Context, scope string, fn func(context.Context) error) (bool, error) {
	slots := scopeSlotCount(scope)
	start := randomSlotIndex(slots)
	for i := 0; i < slots; i++ {
		slot := (start + i) % slots
		lockName := fmt.Sprintf("center-file-dist:%s:slot-%d", scope, slot)
		acquired, err := s.Store.Lock.TryDo(ctx, lockName, 0, fn)
		if err != nil {
			return acquired, err
		}
		if acquired {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) distributeContentScope(c *gin.Context, scope string, open func(context.Context) (*os.File, error)) {
	ctx := c.Request.Context()
	started := time.Now().UTC()
	var sent int64
	acquired, err := s.tryAcquireScopeSlot(ctx, scope, func(ctx context.Context) error {
		file, err := open(ctx)
		if err != nil {
			return err
		}
		if file == nil {
			return nil // The opener already sent the rejection.
		}
		defer file.Close()
		pacer, err := s.syncDistPacer(ctx)
		if err != nil {
			return err
		}
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > relayMaximumBytes {
			return errors.New("distribution_file_invalid")
		}
		writer := &pacedFileResponse{
			ResponseWriter: c.Writer,
			writer:         pacer.Writer(ctx, c.Writer),
			ctrl:           http.NewResponseController(c.Writer),
			idleTimeout:    defaultDistributionWriteIdleTimeout,
		}
		c.Header("Content-Type", "application/octet-stream")
		http.ServeContent(writer, c.Request, info.Name(), info.ModTime(), file)
		sent = writer.bytes
		if writer.err != nil {
			return writer.err
		}
		return ctx.Err()
	})
	if !acquired && err == nil {
		if !c.Writer.Written() {
			c.Header("Retry-After", itoa(s.distributionBusyRetryAfter()))
			failDetail(c, http.StatusServiceUnavailable, "distribution_busy", "中心正在向其他 VPS 分发程序或内核，请稍后重试", nil)
		}
	} else if err != nil && !c.Writer.Written() {
		failInternal(c, 503, "distribution_unavailable", err)
	}
	if !acquired && err == nil && !s.shouldAuditDistBusy(scope, gateFrom(c).ID, started) {
		return
	}
	result := "ok"
	if !acquired || err != nil || c.Writer.Status() >= 400 {
		result = "failed"
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, saveErr := s.Store.Ent.Audit.Create().SetAction("asset.distribute").SetTarget(itoa(gateFrom(c).ID)).SetResult(result).SetDetail(map[string]any{"trace_id": taskTrace(ctx), "origin": "center.distributeFile", "started_at": started, "finished_at": time.Now().UTC(), "body_bytes": sent, "status": c.Writer.Status()}).Save(recordCtx)
	s.tasks.note("asset-distribution-record", saveErr)
}

func isPreparedAssetReady(sha256Hex, destPath string) bool {
	want := strings.ToLower(strings.TrimSpace(sha256Hex))
	if want == "" {
		raw, err := os.ReadFile(destPath + ".sha256")
		if err != nil {
			return false
		}
		want = strings.ToLower(strings.TrimSpace(string(raw)))
	}
	if !validTraceHex(want, 64) {
		return false
	}
	got, err := fileSHA256(destPath)
	return err == nil && got == want
}

func verifyPreparedPartAndRename(sha256Hex, partPath, destPath string) error {
	if isPreparedAssetReady(sha256Hex, destPath) {
		_ = os.Remove(partPath)
		return nil
	}
	want := strings.ToLower(strings.TrimSpace(sha256Hex))
	if want == "" {
		raw, err := os.ReadFile(destPath + ".sha256")
		if err != nil {
			return err
		}
		want = strings.ToLower(strings.TrimSpace(string(raw)))
	}
	if !validTraceHex(want, 64) {
		return errors.New("prepared_asset_digest_missing")
	}
	got, err := fileSHA256(partPath)
	if err != nil {
		return err
	}
	if got != want {
		_ = os.Remove(partPath)
		return errors.New("prepared_asset_digest_mismatch")
	}
	if err := os.Rename(partPath, destPath); err != nil {
		_ = os.Remove(destPath)
		return os.Rename(partPath, destPath)
	}
	return nil
}

// ensurePreparedAsset 检查产物是否已就绪；未就绪时按产物锁 center-file-prepare:<sha256> 在后台单飞准备，
// 热路径不进入分发槽也不阻塞等待，立即返回 errAssetPreparing；失败后在有界指数退避冷却期内不再派生下载。
// 契约：fetchFn 可将未校验内容写入 partPath（由 verifyPreparedPartAndRename 校验并原子重命名），
// 也可直接原子落盘 destPath（如 fetch.Download 内部管理 destPath+".part" 并在校验后重命名）。
func (s *Server) ensurePreparedAsset(ctx context.Context, sha256Hex, destPath string, fetchFn func(bgCtx context.Context, partPath string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if isPreparedAssetReady(sha256Hex, destPath) {
		return nil
	}
	s.initDistRuntime()
	lockKey := strings.ToLower(strings.TrimSpace(sha256Hex))
	if lockKey == "" {
		lockKey = "path-" + digest(destPath)
	}
	now := time.Now()
	s.prepareMu.Lock()
	if s.prepareClosed {
		s.prepareMu.Unlock()
		return context.Canceled
	}
	if s.preparing[lockKey] {
		s.prepareMu.Unlock()
		return errAssetPreparing
	}
	if entry, ok := s.prepareBackoff[lockKey]; ok && now.Before(entry.retryAt) {
		waitSec := int(entry.retryAt.Sub(now).Seconds())
		if waitSec < 1 {
			waitSec = 1
		}
		reason := entry.errText
		s.prepareMu.Unlock()
		return &assetPrepareBackoffError{retryAfter: waitSec, reason: reason}
	}
	if isPreparedAssetReady(sha256Hex, destPath) {
		delete(s.prepareBackoff, lockKey)
		s.prepareMu.Unlock()
		return nil
	}
	s.preparing[lockKey] = true
	bgRoot := s.prepareCtx
	if bgRoot == nil {
		bgRoot = context.Background()
	}
	s.prepareWG.Add(1)
	s.prepareMu.Unlock()

	go func() {
		var runErr error
		defer func() {
			s.prepareMu.Lock()
			if runErr == nil {
				delete(s.prepareBackoff, lockKey)
			} else if bgRoot.Err() == nil && !errors.Is(runErr, context.Canceled) {
				s.recordPrepareFailureLocked(lockKey, runErr, time.Now())
			}
			delete(s.preparing, lockKey)
			s.prepareMu.Unlock()
			s.prepareWG.Done()
		}()
		runPrepare := func(runCtx context.Context) error {
			if isPreparedAssetReady(sha256Hex, destPath) {
				return nil
			}
			if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
				return err
			}
			partPath := destPath + ".part"
			if err := fetchFn(runCtx, partPath); err != nil {
				return err
			}
			return verifyPreparedPartAndRename(sha256Hex, partPath, destPath)
		}
		if s.Store != nil {
			_, runErr = s.Store.Lock.TryDo(bgRoot, "center-file-prepare:"+lockKey, 0, runPrepare)
		} else {
			runErr = runPrepare(bgRoot)
		}
		if runErr != nil {
			s.tasks.note("asset-prepare:"+lockKey, runErr)
		}
	}()

	return errAssetPreparing
}

func respondAssetPreparing(c *gin.Context) {
	c.Header("Retry-After", itoa(defaultAssetPreparingRetryAfterSeconds))
	failDetail(c, http.StatusServiceUnavailable, "asset_preparing", errAssetPreparing.Error(), nil)
}

func (s *Server) agentKernelArchive(c *gin.Context) {
	g, ctx := gateFrom(c), c.Request.Context()
	kernel, version := c.Param("kernel"), c.Param("version")
	if !validKernel(kernel) {
		failure(c, 404, "kernel_not_found")
		return
	}
	artifact, err := s.kernelArtifact(ctx, kernel, version, g.Arch)
	if err != nil {
		failure(c, 404, "kernel_archive_not_found")
		return
	}
	destination := filepath.Join(s.dataDir(), "kernel-archives", artifact.SHA256)
	if err := s.ensurePreparedAsset(ctx, artifact.SHA256, destination, func(bgCtx context.Context, _ string) error {
		pruneErr := s.Store.Lock.Do(bgCtx, kernelArchiveCacheLock, func(lockCtx context.Context) error {
			return s.pruneKernelArchives(lockCtx, artifact.Size, artifact.SHA256, time.Now())
		})
		if pruneErr != nil {
			return pruneErr
		}
		client, err := s.pacedHTTPClient(bgCtx, s.githubClientHTTP())
		if err != nil {
			return err
		}
		defer client.CloseIdleConnections()
		if err := fetch.Download(bgCtx, fetch.Request{URLs: artifact.URLs, Dest: destination, SHA256: artifact.SHA256, MaxSize: artifact.Size, HTTP: client, MinSpeed: -1}); err != nil {
			return err
		}
		info, err := os.Stat(destination)
		if err != nil {
			return err
		}
		if info.Size() != artifact.Size {
			_ = os.Remove(destination)
			return errors.New("kernel_archive_size_invalid")
		}
		return nil
	}); err != nil {
		if errors.Is(err, errAssetPreparing) {
			respondAssetPreparing(c)
			return
		}
		var be *assetPrepareBackoffError
		if errors.As(err, &be) {
			c.Header("Retry-After", itoa(be.retryAfter))
			failDetail(c, http.StatusServiceUnavailable, "distribution_unavailable", be.Error(), nil)
			return
		}
		failInternal(c, http.StatusServiceUnavailable, "distribution_unavailable", err)
		return
	}
	releaseUse := s.acquireKernelArchiveUse(artifact.SHA256)
	defer releaseUse()
	s.distributeContentScope(c, distScopeKernel, func(context.Context) (*os.File, error) {
		f, err := os.Open(destination)
		if err != nil {
			return nil, err
		}
		c.Header("X-Kernel-Archive-SHA256", artifact.SHA256)
		c.Header("ETag", `"sha256:`+artifact.SHA256+`"`)
		return f, nil
	})
}

func (s *Server) netbucketDownloadURLs(ctx context.Context, asset contracts.NetbucketAsset) []string {
	if s.netbucketURLs != nil {
		if urls := s.netbucketURLs[asset.Family]; len(urls) > 0 {
			return append([]string(nil), urls...)
		}
	}
	_, sources, err := s.downloadGitHub(ctx)
	if err != nil {
		return append([]string(nil), asset.URLs...)
	}
	var out []string
	seen := map[string]bool{}
	for _, src := range ghrelease.HTTPOnly(sources) {
		for _, raw := range asset.URLs {
			u := src.URL(raw)
			if u == "" || seen[u] {
				continue
			}
			seen[u] = true
			out = append(out, u)
		}
	}
	if len(out) == 0 {
		return append([]string(nil), asset.URLs...)
	}
	return out
}

func (s *Server) netbucketFamilyReady(family string) bool {
	if s == nil {
		return false
	}
	v, ok := edgeNetbucketCaches.Load(s.netbucketDir())
	if !ok {
		return false
	}
	entry := v.(*edgeNetbucketEntry)
	if entry.cache == nil {
		return false
	}
	v4Ready, v6Ready := entry.cache.Ready()
	switch family {
	case "v4":
		return v4Ready
	case "v6":
		return v6Ready
	default:
		return false
	}
}

func (s *Server) prepareNetbucketFamily(ctx context.Context, family string) (contracts.NetbucketAsset, string, error) {
	asset, ok := s.netbucketAssetLookupFn()(family)
	if !ok {
		return asset, "", errors.New("netbucket_not_found")
	}
	if err := asset.Validate(); err != nil {
		return asset, "", fmt.Errorf("netbucket_invalid: %w", err)
	}
	destination := filepath.Join(s.dataDir(), "netbucket", asset.SHA256)
	if err := s.ensurePreparedAsset(ctx, asset.SHA256, destination, func(bgCtx context.Context, _ string) error {
		urls := s.netbucketDownloadURLs(bgCtx, asset)
		client, err := s.pacedHTTPClient(bgCtx, s.githubClientHTTP())
		if err != nil {
			return err
		}
		defer client.CloseIdleConnections()
		if err := fetch.Download(bgCtx, fetch.Request{URLs: urls, Dest: destination, SHA256: asset.SHA256, MaxSize: asset.Size, HTTP: client, MinSpeed: -1}); err != nil {
			return err
		}
		info, err := os.Stat(destination)
		if err != nil {
			return err
		}
		if info.Size() != asset.Size {
			_ = os.Remove(destination)
			return errors.New("netbucket_size_invalid")
		}
		s.reloadNetbucketCache()
		return nil
	}); err != nil {
		return asset, destination, err
	}
	if !s.netbucketFamilyReady(family) {
		s.reloadNetbucketCache()
	}
	return asset, destination, nil
}

func (s *Server) preloadNetbucketAssets(ctx context.Context) {
	if s == nil {
		return
	}
	if s.Store == nil && len(s.netbucketURLs) == 0 {
		return
	}
	v4Ready, v6Ready := false, false
	if cache := s.netbucketCache(); cache != nil {
		v4Ready, v6Ready = cache.Ready()
	}
	for _, fam := range []struct {
		name  string
		ready bool
	}{
		{"v4", v4Ready},
		{"v6", v6Ready},
	} {
		if fam.ready || ctx.Err() != nil {
			continue
		}
		if _, _, err := s.prepareNetbucketFamily(ctx, fam.name); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("preload netbucket asset failed", "family", fam.name, "err", redact(err.Error()))
		}
	}
	s.reloadNetbucketCache()
}

func (s *Server) agentNetbucket(c *gin.Context) {
	ctx := c.Request.Context()
	family := c.Param("family")
	asset, destination, err := s.prepareNetbucketFamily(ctx, family)
	if err != nil {
		switch {
		case err.Error() == "netbucket_not_found":
			failure(c, http.StatusNotFound, "netbucket_not_found")
		case strings.HasPrefix(err.Error(), "netbucket_invalid"):
			failInternal(c, http.StatusServiceUnavailable, "netbucket_invalid", err)
		case errors.Is(err, errAssetPreparing):
			respondAssetPreparing(c)
		default:
			var be *assetPrepareBackoffError
			if errors.As(err, &be) {
				c.Header("Retry-After", itoa(be.retryAfter))
				failDetail(c, http.StatusServiceUnavailable, "distribution_unavailable", be.Error(), nil)
				return
			}
			failInternal(c, http.StatusServiceUnavailable, "distribution_unavailable", err)
		}
		return
	}
	s.distributeContentScope(c, distScopeNetbucket, func(context.Context) (*os.File, error) {
		f, err := os.Open(destination)
		if err != nil {
			return nil, err
		}
		c.Header("X-Netbucket-SHA256", asset.SHA256)
		c.Header("ETag", `"sha256:`+asset.SHA256+`"`)
		return f, nil
	})
}

func (s *Server) validateKernelInstallResult(ctx context.Context, taskID string, raw []byte) error {
	var result contracts.KernelInstallResult
	if err := contracts.DecodeStrict(raw, &result, 4096); err != nil {
		return err
	}
	record, err := s.Store.Tasks.Get(ctx, taskID)
	if err != nil {
		return err
	}
	body, err := s.Crypto.Decrypt(record.Ciphertext)
	if err != nil {
		return err
	}
	var req contracts.KernelInstallTask
	if err = contracts.DecodeStrict([]byte(body), &req, contracts.MaxTaskPayload); err != nil {
		return err
	}
	if result.Kernel != req.Kernel || result.Version != req.Version || result.Arch != req.Arch || result.ArchiveSHA256 != req.Artifact.SHA256 || !validTraceHex(result.BinarySHA256, 64) {
		return errors.New("kernel_install_result_invalid")
	}
	return nil
}

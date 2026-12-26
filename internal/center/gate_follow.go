package center

// Gate 跟着中心更新：心跳回复里，Gate 版本与中心不同时带上要更新到的版本（ReleaseTarget）；正式构建另给该架构
// 发布包的官方摘要与按「GitHub 加速」顺序的下载地址，Gate 优先从 GitHub 下载，失败时退回中心下载。
// 发布信息按版本缓存在内存里（发布包的摘要不会变），正式构建启动时在后台预热；首次拉取未就绪时延后 1 个心跳，失败或开发构建回退只给版本号。
import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

// releaseAssetInfo 是某架构发布包的 GitHub 原地址与官方摘要。
type releaseAssetInfo struct {
	URL    string
	SHA256 string
	Size   int64
}

type releaseCache struct {
	mu      sync.Mutex
	wg      sync.WaitGroup
	version string
	assets  map[string]releaseAssetInfo // 架构 → 发布包
	err     error
	at      time.Time
	loading chan struct{}
	cancel  context.CancelFunc
	closed  bool
}

func (s *Server) stopReleaseCache() {
	c := &s.weirRel
	c.mu.Lock()
	c.closed = true
	if c.cancel != nil {
		c.cancel()
	}
	c.mu.Unlock()
	c.wg.Wait()
}

// weirReleaseAssets 返回中心同版本发布包的信息。wait 为假时不等 GitHub：没有缓存就在后台去取，先返回空。
// 开发构建没有对应发布，返回空。
func (s *Server) weirReleaseAssets(ctx context.Context, wait bool) (map[string]releaseAssetInfo, error) {
	assets, _, err := s.weirReleaseAssetsState(ctx, wait)
	return assets, err
}

// weirReleaseAssetsState 返回中心同版本发布包信息、后台是否仍在拉取以及最近一次拉取错误。
func (s *Server) weirReleaseAssetsState(ctx context.Context, wait bool) (map[string]releaseAssetInfo, bool, error) {
	if !buildinfo.Release() {
		return nil, false, errors.New("开发构建没有对应的 GitHub 发布")
	}
	c := &s.weirRel
	version := buildinfo.Version
	c.mu.Lock()
	if c.closed {
		err := c.err
		c.mu.Unlock()
		if err == nil {
			err = context.Canceled
		}
		return nil, false, err
	}
	if c.version == version && c.assets != nil {
		out := c.assets
		c.mu.Unlock()
		return out, false, nil
	}
	if c.version != version {
		if c.cancel != nil {
			c.cancel()
		}
		c.version, c.assets, c.err, c.at, c.loading, c.cancel = version, nil, nil, time.Time{}, nil, nil
	}
	if c.loading == nil && (c.err == nil || time.Since(c.at) > defaultReleaseRetry) {
		bgBase := s.initBGRuntime()
		if bgBase == nil {
			c.mu.Unlock()
			return nil, false, context.Canceled
		}
		ch := make(chan struct{})
		lctx, cancel := context.WithTimeout(bgBase, 30*time.Second)
		c.loading = ch
		c.cancel = cancel
		c.wg.Add(1)
		started := s.startBG(func(context.Context) {
			defer c.wg.Done()
			defer cancel()
			assets, err := s.loadReleaseAssets(lctx, version)
			c.mu.Lock()
			if c.version == version {
				c.assets, c.err, c.at = assets, err, time.Now()
				if c.loading == ch {
					c.loading = nil
					c.cancel = nil
				}
			}
			c.mu.Unlock()
			close(ch)
		})
		if !started {
			c.loading = nil
			c.cancel = nil
			cancel()
			c.wg.Done()
			close(ch)
			c.mu.Unlock()
			return nil, false, context.Canceled
		}
	}
	ch, last := c.loading, c.err
	c.mu.Unlock()
	if !wait || ch == nil {
		return nil, ch != nil, last
	}
	select {
	case <-ch:
	case <-ctx.Done():
		c.mu.Lock()
		loading := c.version == version && c.loading != nil
		c.mu.Unlock()
		return nil, loading, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.version != version {
		return nil, c.loading != nil, c.err
	}
	return c.assets, c.loading != nil, c.err
}

// releaseMetadataPending 判断首次发布元数据预热是否仍在进行中；若已出错、已就绪或非正式构建/目标非当前版本则不阻塞心跳。
func (s *Server) releaseMetadataPending(ctx context.Context, targetVersion string) bool {
	if s == nil || !buildinfo.Release() {
		return false
	}
	if targetVersion != "" && targetVersion != buildinfo.Version {
		return false
	}
	assets, loading, err := s.weirReleaseAssetsState(ctx, false)
	return assets == nil && loading && err == nil
}

func (s *Server) loadReleaseAssets(ctx context.Context, version string) (map[string]releaseAssetInfo, error) {
	gh := s.weirGitHub()
	rel, err := gh.Tag(ctx, weirRepo(), "v"+version)
	if err != nil {
		return nil, err
	}
	out := map[string]releaseAssetInfo{}
	for _, arch := range []string{"amd64", "arm64"} {
		if a, ok := rel.Asset(releaseAssetName(version, arch)); ok && a.SHA256() != "" && gh.Allowed(a.URL) == nil {
			out[arch] = releaseAssetInfo{URL: a.URL, SHA256: a.SHA256(), Size: a.Size}
		}
	}
	return out, nil
}

// releaseTarget 是给某台 Gate 的更新目标：仅当正式构建且取得非空 URLs 与 64 位 SHA256 时才下发，
// 并附带已缓存的中心回源 CenterSHA256 与 CenterSize；未就绪或开发构建返回 nil，绝不下发空 URL。
func (s *Server) releaseTarget(ctx context.Context, arch string, wait bool) *contracts.ReleaseTarget {
	if s == nil || !buildinfo.Release() || (arch != "amd64" && arch != "arm64") {
		return nil
	}
	assets, _ := s.weirReleaseAssets(ctx, wait)
	a, ok := assets[arch]
	if !ok || !validTraceHex(a.SHA256, 64) {
		return nil
	}
	gh, sources, err := s.downloadGitHub(ctx)
	if err != nil {
		return nil
	}
	gh.Sources = ghrelease.HTTPOnly(sources)
	urls, err := gh.URLs(a.URL)
	if err != nil || len(urls) == 0 {
		return nil
	}
	t := &contracts.ReleaseTarget{
		Version: buildinfo.Version,
		SHA256:  a.SHA256,
		URLs:    urls,
	}
	if _, centerSHA, centerSize, ready, err := s.cachedGateProgram(arch); err == nil && ready && validTraceHex(centerSHA, 64) {
		t.CenterSHA256 = centerSHA
		t.CenterSize = centerSize
	} else if s.Store != nil {
		_, _, _, _ = s.ensurePreparedGateProgram(ctx, arch)
	}
	return t
}

func (s *Server) releaseTargetForVersion(ctx context.Context, arch, targetVersion string, wait bool) *contracts.ReleaseTarget {
	if targetVersion == "" || targetVersion == buildinfo.Version {
		return s.releaseTarget(ctx, arch, wait)
	}
	return nil
}

// heartbeatRelease 决定心跳回复里要不要带 Release：版本相同、或单机的本机 Gate（在中心进程里运行，随中心一起更新）不带；
// 配置存储就绪时按持久化灰度滚动状态机（gate-rollout）受控下发。
func (s *Server) heartbeatRelease(ctx context.Context, g *ent.Gate, version string) *contracts.ReleaseTarget {
	if s == nil || g == nil || s.Config.GateUpdatesPaused || colocated(g) {
		return nil
	}
	if s.Store != nil {
		return s.gateRolloutHeartbeatTarget(ctx, g, version, time.Now().UTC())
	}
	if version == buildinfo.Version {
		return nil
	}
	if s.releaseMetadataPending(ctx, buildinfo.Version) {
		return nil
	}
	return s.releaseTarget(ctx, g.Arch, false)
}

// updateGateRelease 手动让一台 VPS 更新到中心的版本（release.replace，不受自动更新失败后的冷却限制）。
// 只下发动作、不等结果：Gate 替换程序后会重启，进度与失败原因随心跳出现在 self_update 里。
func (s *Server) updateGateRelease(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	switch {
	case !gateOnline(g):
		failure(c, 409, "gate_offline")
		return
	case g.Version == buildinfo.Version:
		failure(c, 409, "gate_up_to_date")
		return
	case colocated(g):
		failDetail(c, 409, "gate_colocated", "这台 VPS 与中心在同一台机器上，随中心一起更新", nil)
		return
	}
	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	t := s.releaseTarget(wctx, g.Arch, true)
	cancel()
	if t == nil || len(t.URLs) == 0 || !validTraceHex(t.SHA256, 64) {
		failDetail(c, http.StatusServiceUnavailable, "release_unavailable", "当前版本发布清单尚未就绪或缺少有效下载地址，拒绝下发更新", nil)
		return
	}
	payload := map[string]any{"version": t.Version, "sha256": t.SHA256, "urls": t.URLs}
	if validTraceHex(t.CenterSHA256, 64) {
		payload["center_sha256"] = t.CenterSHA256
		if t.CenterSize > 0 {
			payload["center_size"] = t.CenterSize
		}
	}
	a, err := s.enqueueAction(ctx, g.ID, contracts.ActionReleaseReplace, payload, 10*time.Minute)
	if err != nil {
		failInternal(c, 503, "action_failed", err)
		return
	}
	s.audit(c, "gate.update", g.Name+" "+g.Version+" → "+t.Version, "ok")
	c.JSON(202, gin.H{"action_id": a.ID, "release": t})
}

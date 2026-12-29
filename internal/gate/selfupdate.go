package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/releasefiles"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/publicnet"
)

// updateRetry 是自动更新失败后的冷却时间：期间心跳不再触发，手动更新（release.replace）不受限。
const updateRetry = 10 * time.Minute

// releaseMaxSize 与辅助程序 /release 接收程序的上限一致。
const releaseMaxSize = 256 << 20

// defaultHostUpdateTimeout 与 selfupdate.OperationTimeout（31 分钟）对齐（避免与 internal/selfupdate 循环引用）。
const defaultHostUpdateTimeout = 31 * time.Minute

// updater 保证同一时间只跑一个自更新；状态随每次心跳上报。
type updater struct {
	pushed               time.Time // 最近一次单独上报进度的时间
	mu                   sync.Mutex
	status               *contracts.SelfUpdateStatus
	run                  *updateRun
	failedAt             time.Time
	failedRolloutRev     int64
	hostUpdateStatusPath string
	hostUpdateTimeout    time.Duration
	hostUpdatePollEvery  time.Duration
}

type updateRun struct {
	version string
	done    chan struct{}
	err     error
}

// updateStatus 返回当前自更新状态的副本，供心跳上报。
func (a *Agent) updateStatus() *contracts.SelfUpdateStatus {
	a.up.mu.Lock()
	defer a.up.mu.Unlock()
	if a.up.status == nil {
		return nil
	}
	st := *a.up.status
	return &st
}

// updatePushEvery 是下载期间单独上报进度的最短间隔（心跳 30 秒一次，页面看到的进度会一跳一跳）。
const updatePushEvery = 3 * time.Second

func (a *Agent) setUpdateStatus(st *contracts.SelfUpdateStatus) {
	a.up.mu.Lock()
	a.up.status = st
	push := st != nil && a.center != nil && (st.State != "downloading" || time.Since(a.up.pushed) >= updatePushEvery)
	if push {
		a.up.pushed = time.Now()
	}
	a.up.mu.Unlock()
	if push {
		// 只用于页面显示：后台发送、失败忽略（下一次心跳还会带上）
		cp := *st
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = a.center.call(ctx, "POST", "/agent/self-update", cp, nil)
		}()
	}
}

// followCenter 处理心跳回复里的目标版本：与本机不同就在后台更新，不阻塞心跳；没有目标版本表示已与中心同版本，清掉旧状态。
func (a *Agent) followCenter(ctx context.Context, rel *contracts.ReleaseTarget) {
	if rel == nil || rel.Version == "" || rel.Version == buildinfo.Version {
		a.up.mu.Lock()
		if a.up.run == nil {
			a.up.status = nil
		}
		a.up.mu.Unlock()
		return
	}
	a.startUpdate(ctx, *rel, false)
}

// startUpdate 启动一次更新并返回它；已有更新在跑时返回那一个（版本不同时返回 nil 与错误）。
// manual 为假（心跳触发）时，上次失败后 updateRetry 内不再启动，返回 nil。
func (a *Agent) startUpdate(ctx context.Context, rel contracts.ReleaseTarget, manual bool) (*updateRun, error) {
	a.up.mu.Lock()
	defer a.up.mu.Unlock()
	if r := a.up.run; r != nil {
		if r.version != rel.Version {
			return nil, errors.New("正在更新到 " + r.version + "，请等它结束后再试")
		}
		return r, nil
	}
	if !manual && time.Since(a.up.failedAt) < updateRetry && (rel.RolloutRevision == 0 || rel.RolloutRevision == a.up.failedRolloutRev) {
		return nil, nil
	}
	r := &updateRun{version: rel.Version, done: make(chan struct{})}
	a.up.run = r
	go func() {
		r.err = a.selfUpdate(ctx, rel)
		a.up.mu.Lock()
		a.up.run = nil
		if r.err != nil {
			a.up.failedAt = time.Now()
			a.up.failedRolloutRev = rel.RolloutRevision
		} else {
			a.up.failedAt = time.Time{}
			a.up.failedRolloutRev = 0
		}
		a.up.mu.Unlock()
		close(r.done)
	}()
	return r, nil
}

// manualUpdate 是 release.replace：不受失败冷却限制，等更新结束再回报结果。
func (a *Agent) manualUpdate(ctx context.Context, rel contracts.ReleaseTarget) error {
	r, err := a.startUpdate(ctx, rel, true)
	if err != nil {
		return err
	}
	select {
	case <-r.done:
		return r.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// selfUpdate 先按中心给的地址从 GitHub（或镜像）下载发布包，校验后取出 weir 落盘；
// 没有地址或都失败时，必须携带 rel.CenterSHA256 才经 Range/206 从中心流式落盘回源，
// 再通过文件路径流式交给辅助程序替换（辅助程序随后重启本服务）。失败原因写进状态随心跳上报。
func (a *Agent) selfUpdate(ctx context.Context, rel contracts.ReleaseTarget) error {
	release, err := a.downloads.acquire(ctx, false)
	if err != nil {
		return err
	}
	defer release()
	if releasefiles.Trace(ctx) == "" {
		ctx = releasefiles.WithTrace(ctx, "")
	}
	version := rel.Version
	log.Printf("self update trace=%s version=%s stage=start", releasefiles.Trace(ctx), version)
	fail := func(msg string) error {
		log.Printf("self update trace=%s version=%s failed: %s", releasefiles.Trace(ctx), version, msg)
		a.setUpdateStatus(&contracts.SelfUpdateStatus{Version: version, State: "failed", Error: msg, At: time.Now().UTC()})
		return errors.New(msg)
	}
	if !safeVer.MatchString(version) {
		return fail("版本号无效")
	}
	dir := filepath.Join(a.P.Data, "update")
	pkgName := "weir-" + version + ".tar.gz"
	binName := "weir-" + version + ".bin"
	if err := releasefiles.DownloadDir(dir, pkgName); err != nil {
		return fail("准备更新目录失败：" + err.Error())
	}
	a.cleanupUpdateDownloads(ctx, version, map[string]bool{
		pkgName:           true,
		pkgName + ".part": true,
		binName:           true,
		binName + ".part": true,
	})
	binPath := filepath.Join(dir, binName)
	defer os.Remove(binPath)

	a.setUpdateStatus(&contracts.SelfUpdateStatus{Version: version, State: "downloading", At: time.Now().UTC()})
	var reasons []string
	var binSum string
	if len(rel.URLs) > 0 && isLowerHex64(rel.SHA256) {
		sum, dlErr := a.releaseFromGitHub(ctx, rel, binPath)
		if dlErr != nil {
			if ctx.Err() != nil {
				return fail("已取消")
			}
			reasons = append(reasons, "从 GitHub 下载失败："+dlErr.Error())
		} else {
			binSum = sum
		}
	}
	if binSum == "" {
		switch {
		case !isLowerHex64(rel.CenterSHA256):
			reasons = append(reasons, "从中心下载程序失败：中心未提供有效程序摘要（center_sha256）")
		case rel.CenterSize < 0 || rel.CenterSize > releaseMaxSize:
			reasons = append(reasons, "从中心下载程序失败：中心程序大小超出限制")
		default:
			maxSize := rel.CenterSize
			if maxSize == 0 {
				maxSize = releaseMaxSize
			}
			a.setUpdateStatus(&contracts.SelfUpdateStatus{Version: version, State: "downloading", Source: "中心", At: time.Now().UTC()})
			dlErr := a.center.downloadFileWithOptions(ctx, "/agent/release/"+version, rel.CenterSHA256, maxSize, binPath,
				func(p fetch.Progress) {
					a.setUpdateStatus(&contracts.SelfUpdateStatus{Version: version, State: "downloading", Done: p.Done, Total: p.Total, Speed: p.Speed, Source: "中心", At: time.Now().UTC()})
				},
				func(s string) { log.Printf("self update %s (center): %s", version, s) },
			)
			if dlErr != nil {
				if ctx.Err() != nil {
					return fail("已取消")
				}
				reasons = append(reasons, "从中心下载程序失败："+dlErr.Error())
			} else if st, statErr := os.Stat(binPath); statErr != nil || (rel.CenterSize > 0 && st.Size() != rel.CenterSize) {
				_ = os.Remove(binPath)
				reasons = append(reasons, "从中心下载的程序大小与清单不一致")
			} else {
				binSum = rel.CenterSHA256
			}
		}
	}
	if binSum == "" {
		return fail(strings.Join(reasons, "；"))
	}
	a.setUpdateStatus(&contracts.SelfUpdateStatus{Version: version, State: "replacing", At: time.Now().UTC()})
	started := time.Now()
	if err := a.replaceFile(ctx, version, binSum, binPath); err != nil {
		return fail("替换程序失败：" + err.Error())
	}
	if filepath.Clean(a.P.Root) == "/opt/weir" {
		if err := a.waitHostUpdate(ctx, version, started); err != nil {
			return fail(err.Error())
		}
	}
	a.cleanupUpdateDownloads(ctx, version, nil)
	log.Printf("self update trace=%s version=%s stage=done", releasefiles.Trace(ctx), version)
	if filepath.Clean(a.P.Root) != "/opt/weir" {
		a.setUpdateStatus(nil)
	}
	return nil
}

func (a *Agent) waitHostUpdate(ctx context.Context, version string, started time.Time) error {
	statusPath := a.up.hostUpdateStatusPath
	if statusPath == "" {
		statusPath = "/var/lib/weir/update/status.json"
	}
	timeout := a.up.hostUpdateTimeout
	if timeout <= 0 {
		timeout = defaultHostUpdateTimeout
	}
	pollEvery := a.up.hostUpdatePollEvery
	if pollEvery <= 0 {
		pollEvery = time.Second
	}
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	for {
		var st struct {
			Version string    `json:"version"`
			State   string    `json:"state"`
			Error   string    `json:"error"`
			Started time.Time `json:"started_at"`
		}
		body, _ := os.ReadFile(statusPath)
		if len(body) > 0 {
			if err := json.Unmarshal(body, &st); err != nil {
				return fmt.Errorf("宿主升级状态文件解码失败: %w", err)
			} else if st.Version == version && !st.Started.Before(started.Add(-time.Second)) {
				if st.State == "failed" {
					return errors.New("宿主升级失败：" + st.Error)
				}
				if st.State == "done" {
					return nil
				}
			}
		}
		select {
		case <-pollCtx.Done():
			if ctx.Err() != nil {
				return errors.New("等待宿主升级结果中断")
			}
			return errors.New("等待宿主升级结果超时")
		case <-ticker.C:
		}
	}
}

// replaceFile 交给辅助程序替换程序（测试中可通过 replaceFn 拦截）。
func (a *Agent) replaceFile(ctx context.Context, version, sum, binPath string) error {
	if err := a.checkExecutionLease(ctx); err != nil {
		return err
	}
	if a.replaceFn != nil {
		data, err := os.ReadFile(binPath)
		if err != nil {
			return err
		}
		return a.replaceFn(ctx, version, sum, data)
	}
	return a.helper.ReleaseFile(ctx, version, sum, binPath)
}

// releaseFromGitHub 下载发布包到 <数据目录>/update/（断点保留，下次续传），按官方摘要与包内 SHA256SUMS 校验后，
// 将 weir 原子写入 binPath，返回程序 SHA256。
func (a *Agent) releaseFromGitHub(ctx context.Context, rel contracts.ReleaseTarget, binPath string) (string, error) {
	urls, err := a.githubURLs(rel.URLs)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(binPath)
	name := "weir-" + rel.Version + ".tar.gz"
	dest := filepath.Join(dir, name)
	err = fetch.Download(ctx, fetch.Request{URLs: urls, Dest: dest, SHA256: rel.SHA256, MaxSize: releaseMaxSize, HTTP: a.externalHTTP(),
		OnProgress: func(p fetch.Progress) {
			a.setUpdateStatus(&contracts.SelfUpdateStatus{Version: rel.Version, State: "downloading", Done: p.Done, Total: p.Total, Speed: p.Speed, Source: p.Source, At: time.Now().UTC()})
		},
		Log: func(s string) { log.Printf("self update %s: %s", rel.Version, s) }})
	if err != nil {
		return "", err
	}
	pkg, err := os.ReadFile(dest)
	if removeErr := os.Remove(dest); removeErr != nil {
		log.Printf("WARN self update cleanup trace=%s version=%s error=%q", releasefiles.Trace(ctx), rel.Version, removeErr)
	}
	if err != nil {
		return "", err
	}
	files, err := ghrelease.VerifiedPackage(pkg)
	if err != nil {
		return "", err
	}
	weir := files["weir"]
	if err := os.WriteFile(binPath+".part", weir, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(binPath+".part", binPath); err != nil {
		_ = os.Remove(binPath + ".part")
		return "", err
	}
	return sumOf(weir), nil
}

func (a *Agent) cleanupUpdateDownloads(ctx context.Context, version string, keep map[string]bool) {
	stats, err := releasefiles.Prune(filepath.Join(a.P.Data, "update"), keep, func(n string) bool {
		return strings.HasPrefix(n, "weir-") && (strings.HasSuffix(n, ".tar.gz") || strings.HasSuffix(n, ".tar.gz.part") || strings.HasSuffix(n, ".bin") || strings.HasSuffix(n, ".bin.part"))
	}, nil)
	if err != nil {
		log.Printf("WARN self update cleanup trace=%s version=%s %s error=%q", releasefiles.Trace(ctx), version, stats, err)
	} else {
		log.Printf("self update cleanup trace=%s version=%s %s", releasefiles.Trace(ctx), version, stats)
	}
}

// externalHTTP 是访问 GitHub 与镜像的客户端：系统根证书、跟随跳转（发布文件会跳到 objects.githubusercontent.com）、
// 不设整体超时（由 fetch 的无数据超时控制）。
func (a *Agent) externalHTTP() *http.Client {
	if a.extHTTP != nil {
		return a.extHTTP
	}
	return a.workerHTTP(publicnet.Client(0))
}

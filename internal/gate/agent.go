package gate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/hoststats"
	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/netbudget"
	"github.com/shusfun/weir/internal/releasefiles"
	"github.com/shusfun/weir/internal/xray"
	"github.com/shusfun/weir/packages/contracts"
)

// Agent 以 weir-gate 身份运行：与中心通信、计量、本地执行额度与到期，经辅助程序应用配置。
type Agent struct {
	P       Paths
	cfg     Config
	role    string
	center  *centerClient
	helper  *helperClient
	applyMu sync.Mutex // 串行化配置应用流程（不持有 a.mu 进行下载或外部进程等待）
	mu      sync.Mutex // 仅短时保护 st、pids、forced、reportedEventAt 与 switchTried
	st      State
	pids    map[string]int
	forced  map[string]bool
	// 计量与心跳周期；ReportEvery 为每隔几次计量上报一次中心。测试中可调短。
	MeterEvery         time.Duration
	HeartbeatEvery     time.Duration
	HeartbeatFullEvery time.Duration
	HostSampleEvery    time.Duration
	EdgeObsEvery       time.Duration
	ClientGeoEvery     time.Duration
	ReportEvery        int64
	// switchTried 是上一次尝试切换中心地址的时间（由 mu 保护）。
	switchTried    time.Time
	switchTarget   string
	switchStatus   *contracts.CenterSwitchStatus
	switchFrom     string
	switchAt       time.Time
	switchFailures int
	switchNow      func() time.Time
	// 实时上报（live.go）：期限与是否在跑，由 liveMu 保护；runCtx 是 Run 的上下文；liveWG 追踪 liveLoop 生命周期。
	liveMu      sync.Mutex
	liveUntil   time.Time
	liveRunning bool
	liveClosed  bool
	liveWG      sync.WaitGroup
	runCtx      context.Context
	// up 是自更新的进度与失败冷却（selfupdate.go），随心跳上报。
	up updater
	// 测试替换：replaceFn 代替辅助程序替换程序；extHTTP 是访问 GitHub 的客户端；ghHost 是允许的 GitHub 主机；
	// uploadBackoff 是上传重试的起始间隔；workerSleep 替换 workerLoop 的等待逻辑。
	replaceFn         func(ctx context.Context, version, sum string, data []byte) error
	extHTTP           *http.Client
	ghHost            string
	uploadBackoff     time.Duration
	workerSleep       func(ctx context.Context, d time.Duration)
	heartbeats        heartbeatState
	reportedEventAt   time.Time
	workerBudgetMu    sync.RWMutex
	workerBudget      contracts.WorkerBudget
	workerPacer       netbudget.Pacer
	workerObserved    workerObservations
	downloads         downloadCoordinator
	domains           domainCollector
	reaper            connReaper
	activeConns       activeConnCounter
	netbucketMu       sync.Mutex
	netbucket         *netbucket.VIndexCache
	netbucketAssets   map[string]contracts.NetbucketAsset
	edgeObsMu         sync.Mutex
	pendingEdgeObs    []contracts.EdgeObsBucketReport
	clientGeoMu       sync.Mutex
	geoDB             *gateGeoDB
	clientGeoLive     *clientGeoAggregator
	clientGeoBatch    *clientGeoAggregator
	pendingClientGeo  *pendingClientGeoBuffer
	clientGeoCoverage []contracts.ClientGeoCoverage
	singboxGeo        singboxGeoCollector
	xrayGeo           xrayGeoCollector
	statsMu           sync.Mutex
	statsClients      map[string]*xray.GRPCStatsClient
	statsAddrs        map[string]string
}

func NewAgent(p Paths) (*Agent, error) {
	cfg, err := LoadConfig(p.Config)
	if err != nil {
		return nil, err
	}
	role, err := LoadRole(p.Config)
	if err != nil {
		return nil, err
	}
	cc, st, err := newCenterAndState(cfg, filepath.Join(p.Data, "state.json"))
	if err != nil {
		return nil, err
	}
	return &Agent{P: p, cfg: cfg, role: role, center: cc, helper: newHelperClient(p.Socket), st: st, pids: map[string]int{},
		MeterEvery: 10 * time.Second, HeartbeatEvery: 30 * time.Second, HeartbeatFullEvery: contracts.HeartbeatFullEvery, HostSampleEvery: contracts.HostSampleEvery, EdgeObsEvery: 30 * time.Second, ClientGeoEvery: 30 * time.Second, ReportEvery: 3}, nil
}

func (a *Agent) Role() string {
	return contracts.EffectiveGateRole(a.role)
}

func (a *Agent) isScout() bool {
	return a.Role() == contracts.GateRoleScout
}

func (a *Agent) statePath() string { return filepath.Join(a.P.Data, "state.json") }

// Run 启动时先按本地已生效配置重建（中心不可达也能继续服务），然后并行运行各循环。
func (a *Agent) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	var loops sync.WaitGroup
	defer func() {
		cancel()
		loops.Wait()
		a.liveMu.Lock()
		a.liveClosed = true
		a.liveMu.Unlock()
		a.liveWG.Wait()
		a.closeNetbucket()
		a.closeGeoDB()
		a.closeStatsClients()
	}()
	hostSampler.CertDir = a.P.CertsDir
	hostSampler.DNS = hoststats.CompareDNS
	cleanupGeoIPTempFiles(a.geoipDir())
	if err := cleanupAbandonedAssetDownloads(filepath.Join(a.P.Data, "assets")); err != nil {
		return fmt.Errorf("abandoned download cleanup: %w", err)
	}
	a.liveMu.Lock()
	a.runCtx = ctx
	a.liveClosed = false
	a.liveMu.Unlock()
	if a.st.Revoked {
		if !a.isScout() {
			if err := a.helper.Disable(ctx); err != nil {
				return err
			}
		}
		return errGateRevoked
	}
	if !a.isScout() {
		a.mu.Lock()
		var startupCfg *contracts.GateConfig
		if a.st.Config != nil {
			cp := *a.st.Config
			startupCfg = &cp
		}
		a.mu.Unlock()
		if startupCfg != nil {
			a.applyMu.Lock()
			if _, err := a.applyLocked(ctx, *startupCfg); err != nil {
				log.Printf("reapply last config: %v", err)
			}
			a.applyMu.Unlock()
		}
		a.mu.Lock()
		_ = a.st.save(a.statePath())
		a.mu.Unlock()
	}
	loops.Go(func() {
		a.loop(ctx, time.Second, func(ctx context.Context) error {
			if !a.center.revoked.Load() {
				return nil
			}
			// Persist both sides: the root helper must not boot old configuration
			// even if the unprivileged agent has not started after a reboot.
			a.mu.Lock()
			a.st.Revoked = true
			err := a.st.save(a.statePath())
			a.mu.Unlock()
			var disableErr error
			if !a.isScout() {
				disableErr = a.helper.Disable(ctx)
			}
			if err != nil || disableErr != nil {
				return errors.Join(err, disableErr)
			}
			cancel()
			return nil
		})
	})
	loops.Go(func() { a.loop(ctx, a.HeartbeatEvery, a.heartbeat) })
	loops.Go(func() { a.netbucketSyncLoop(ctx) })
	if !a.isScout() {
		obsEvery := a.EdgeObsEvery
		if obsEvery <= 0 {
			obsEvery = 30 * time.Second
		}
		geoEvery := a.ClientGeoEvery
		if geoEvery <= 0 {
			geoEvery = 30 * time.Second
		}
		loops.Go(func() { a.loop(ctx, a.MeterEvery, a.meter) })
		loops.Go(func() { a.loop(ctx, obsEvery, a.reportEdgeObs) })
		loops.Go(func() { a.loop(ctx, geoEvery, a.reportClientGeo) })
		loops.Go(func() { a.geoipSyncLoop(ctx) })
		loops.Go(func() { a.observeWorkerComponents(ctx) })
	}
	a.workerLoop(ctx)
	if a.center.revoked.Load() {
		return errGateRevoked
	}
	return ctx.Err()
}

func (a *Agent) loop(ctx context.Context, every time.Duration, fn func(context.Context) error) {
	for {
		if err := fn(ctx); err != nil && ctx.Err() == nil {
			log.Printf("%v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// ensureKernels 下载并安装配置要求、本机还没有的内核版本（摘要必须与中心下发的一致）。
func (a *Agent) ensureKernels(ctx context.Context, cfg contracts.GateConfig) error {
	if a.isScout() {
		return a.ensureScoutKernels(ctx, cfg)
	}
	if a.helper == nil {
		return errors.New("helper unavailable")
	}
	_, background := ctx.Value(taskLeaseKey{}).(taskLease)
	release, err := a.downloads.acquire(ctx, !background)
	if err != nil {
		return err
	}
	defer release()
	st, err := a.helper.Status(ctx)
	if err != nil {
		return err
	}
	for name, k := range cfg.Kernels {
		if !installable(name) || !safeVer.MatchString(k.Version) {
			return errors.New("invalid kernel reference")
		}
		have := false
		for _, v := range st.Installed[name] {
			have = have || v == k.Version
		}
		if have && a.installedKernelMatches(name, k) {
			continue
		}
		data, err := a.downloadKernel(ctx, name, k)
		if err != nil {
			return fmt.Errorf("download %s %s: %w", name, k.Version, err)
		}
		sum := sumOf(data)
		if err = a.checkExecutionLease(ctx); err != nil {
			return err
		}
		installed := beginTaskStage(ctx, "kernel.install", "gate.ensureKernels")
		if err = a.helper.InstallKernel(ctx, name, k.Version, sum, data); err != nil {
			installed(err)
			return err
		}
		installed(nil)
		if k.Artifact != nil {
			if err = writeJournal(a.kernelReceiptPath(name, k.Version), kernelReceipt{ArchiveSHA256: k.Artifact.SHA256, BinarySHA256: sum}); err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureCerts 下载配置引用、本机缺失或摘要不符的证书。
func (a *Agent) ensureCerts(ctx context.Context, cfg contracts.GateConfig) error {
	if len(cfg.Certs) == 0 {
		return nil
	}
	st, err := a.helper.Status(ctx)
	if err != nil {
		return err
	}
	for _, ref := range cfg.Certs {
		if ref.Panel != "" {
			// 1Panel 管理的本机证书：私钥只在本机，缺文件时经 1Panel 取得；1Panel 续签后摘要会变，不核对。
			if _, ok := st.Certs[strconv.FormatInt(ref.ID, 10)]; !ok {
				if _, err = a.helper.PanelCert(ctx, ref.ID, ref.Panel); err != nil {
					return fmt.Errorf("certificate %d via 1Panel: %w", ref.ID, err)
				}
			}
			continue
		}
		if st.Certs[strconv.FormatInt(ref.ID, 10)] == ref.SHA256 {
			continue
		}
		var body struct {
			Cert string `json:"cert_pem"`
			Key  string `json:"key_pem"`
		}
		if _, err = a.center.call(ctx, "GET", fmt.Sprintf("/agent/certs/%d", ref.ID), nil, &body); err != nil {
			return fmt.Errorf("download certificate %d: %w", ref.ID, err)
		}
		if contracts.CertSum(body.Cert, body.Key) != ref.SHA256 {
			return fmt.Errorf("certificate %d checksum mismatch", ref.ID)
		}
		if err = a.helper.InstallCert(ctx, ref.ID, body.Cert, body.Key); err != nil {
			return err
		}
	}
	return nil
}

// applyLocked 生成内核配置并交给辅助程序应用；调用方持有 a.applyMu（不得持有 a.mu）。
// 返回 err 表示暂时性问题（稍后重试）；配置本身被拒绝时 err 为空、FailedRevision 非零。
func (a *Agent) applyLocked(ctx context.Context, cfg contracts.GateConfig) (contracts.GateState, error) {
	return a.applyConfig(ctx, cfg, nil)
}

func (a *Agent) applyConfig(ctx context.Context, cfg contracts.GateConfig, customBaseline map[string]int64) (contracts.GateState, error) {
	a.mu.Lock()
	revoked := a.st.Revoked || a.center.revoked.Load()
	appliedRev := a.st.Applied
	a.mu.Unlock()
	if revoked {
		return contracts.GateState{}, errGateRevoked
	}
	if a.isScout() {
		return contracts.GateState{AppliedRevision: appliedRev, FailedRevision: cfg.Revision, Error: "scout role cannot apply proxy configuration"}, nil
	}
	if err := a.ensureKernels(ctx, cfg); err != nil {
		return contracts.GateState{}, err
	}
	if err := a.ensureCerts(ctx, cfg); err != nil {
		return contracts.GateState{}, err
	}
	a.mu.Lock()
	draft := a.st
	draft.Baseline = maps.Clone(a.st.Baseline)
	if customBaseline != nil {
		draft.Baseline = maps.Clone(customBaseline)
	} else if a.st.Config == nil || a.st.Config.Revision != cfg.Revision {
		draft.resetBaseline(cfg)
	}
	exhausted := draft.exhausted(cfg)
	forced, revokedUsers := a.forceRestart(cfg, exhausted)
	appliedRev = a.st.Applied
	a.mu.Unlock()
	now := time.Now()
	out, err := kernelconf.Build(cfg, kernelconf.Options{CertDir: a.P.CertsDir, Now: now, Exhausted: exhausted})
	if err != nil {
		return contracts.GateState{AppliedRevision: appliedRev, FailedRevision: cfg.Revision, Error: driverLabel(cfg) + err.Error()}, nil
	}
	req := ApplyRequest{Kernels: map[string]string{}, Configs: map[string][]byte{"xray": out.Xray, "sing-box": out.Singbox, "mihomo": out.Mihomo}, StatsPorts: map[string]int{"xray": cfg.Ports.XrayStats, "sing-box": cfg.Ports.SingboxStats}, HealthPorts: map[string][]int{"xray": {cfg.Ports.XrayStats}, "sing-box": {cfg.Ports.SingboxStats}}, Args: out.Args, HotUsers: hotUsers(cfg), ForceRestart: forced, Revision: cfg.Revision, Observers: cfg.Observers, RevokedUsers: revokedUsers, TraceID: cfg.TraceID}
	req.Firewall = cfg.Firewall
	req.BrowserTest = cfg.BrowserTest
	req.EdgeFront = cfg.EdgeFront
	req.ExitShapers = cfg.ExitShapers
	for name, k := range cfg.Kernels {
		req.Kernels[name] = k.Version
	}
	for _, in := range cfg.Inbounds {
		req.Ports = append(req.Ports, in.Port)
	}
	if cfg.EdgeFront != nil {
		for _, l := range cfg.EdgeFront.Listeners {
			req.Ports = append(req.Ports, l.Port)
			for _, r := range l.Routes {
				req.Ports = append(req.Ports, r.BackendPort)
			}
		}
	}
	req.Ports = append(req.Ports, cfg.Ports.XrayStats, cfg.Ports.SingboxStats)
	req.Ports = append(req.Ports, contracts.ExitShaperPorts(cfg.ExitShapers)...)
	for _, bridge := range cfg.Bridges {
		req.Ports = append(req.Ports, bridge.Port)
		req.HealthPorts[bridge.Kernel] = append(req.HealthPorts[bridge.Kernel], bridge.Port)
	}
	for engine, observer := range cfg.Observers {
		req.Ports = append(req.Ports, observer.Port)
		req.HealthPorts[engine] = append(req.HealthPorts[engine], observer.Port)
	}
	if err := a.checkExecutionLease(ctx); err != nil {
		return contracts.GateState{}, err
	}
	applied := beginTaskStage(ctx, "kernel.apply", "gate.applyLocked")
	res, err := a.helper.Apply(ctx, req)
	stageErr := err
	if stageErr == nil && !res.OK {
		stageErr = errors.New("kernel_apply_rejected")
	}
	applied(stageErr)
	if len(res.PID) > 0 {
		a.setPIDs(res.PID)
	}
	if err != nil {
		return contracts.GateState{}, err
	}
	if !res.OK {
		msg := res.Error
		if res.ConflictPort == 0 {
			msg = driverLabel(cfg) + msg
		}
		return contracts.GateState{AppliedRevision: appliedRev, FailedRevision: cfg.Revision, Error: msg, ConflictPort: res.ConflictPort}, nil
	}
	copyCfg := cfg
	a.mu.Lock()
	a.st.Config, a.st.Applied = &copyCfg, cfg.Revision
	a.st.Baseline = draft.Baseline
	a.st.Signature = signature(cfg, now, exhausted)
	_ = a.st.save(a.statePath())
	a.mu.Unlock()
	report := &contracts.ApplyReport{Mode: res.Mode, Reason: res.Reason, PID: res.PID, Disconnects: res.Disconnects, Events: res.Events, Revision: cfg.Revision, TraceID: cfg.TraceID}
	return contracts.GateState{AppliedRevision: cfg.Revision, Apply: report}, nil
}

func (a *Agent) applyExecution(ctx context.Context, notice contracts.GateConfig) (contracts.GateState, error) {
	a.mu.Lock()
	if a.st.Config == nil {
		appliedRev := a.st.Applied
		a.mu.Unlock()
		return contracts.GateState{AppliedRevision: appliedRev, ExecutionSeq: notice.ExecutionSeq}, nil
	}
	next := *a.st.Config
	next.Budgets = notice.Budgets
	next.ExecutionSeq = notice.ExecutionSeq
	next.ForceDisconnect = notice.ForceDisconnect
	next.ExecutionOnly = false
	draft := a.st
	draft.Baseline = maps.Clone(a.st.Baseline)
	draft.advanceBaseline(next)
	exhausted := draft.exhausted(next)
	appliedRev := a.st.Applied
	if signature(next, time.Now(), exhausted) == a.st.Signature {
		a.st.Config = &next
		a.st.Baseline = draft.Baseline
		_ = a.st.save(a.statePath())
		a.mu.Unlock()
		return contracts.GateState{AppliedRevision: appliedRev, ExecutionSeq: notice.ExecutionSeq, Apply: &contracts.ApplyReport{Mode: contracts.ApplyUnchanged, Reason: "accounting"}}, nil
	}
	a.mu.Unlock()
	state, err := a.applyConfig(ctx, next, draft.Baseline)
	state.ExecutionSeq = notice.ExecutionSeq
	if err != nil {
		// 暂时性错误交由 workerLoop 重试，不伪造 FailedRevision 污染中心状态。
		return contracts.GateState{AppliedRevision: appliedRev, ExecutionSeq: notice.ExecutionSeq}, err
	}
	return state, nil
}

func (a *Agent) setPIDs(pids map[string]int) {
	a.mu.Lock()
	a.pids = maps.Clone(pids)
	if a.pids == nil {
		a.pids = map[string]int{}
	}
	a.mu.Unlock()
}

func (a *Agent) appliedRevision() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.st.Applied
}

func (a *Agent) freshKernelEvents(events []contracts.KernelEvent) []contracts.KernelEvent {
	a.mu.Lock()
	since := a.reportedEventAt
	a.mu.Unlock()
	var fresh []contracts.KernelEvent
	for _, e := range events {
		if !since.IsZero() && !e.At.After(since) {
			continue
		}
		fresh = append(fresh, e)
	}
	if len(fresh) > 40 {
		fresh = fresh[len(fresh)-40:]
	}
	return fresh
}

func (a *Agent) noteReportedEvents(events []contracts.KernelEvent) {
	if len(events) == 0 {
		return
	}
	a.mu.Lock()
	if at := events[len(events)-1].At; at.After(a.reportedEventAt) {
		a.reportedEventAt = at
	}
	a.mu.Unlock()
}

func hotUsers(cfg contracts.GateConfig) map[string]bool {
	out := map[string]bool{}
	for name, text := range cfg.Drivers {
		d, err := kernelconf.ParseDriver(text)
		if err == nil && d.Has("handler_users") {
			out[name] = true
		}
	}
	return out
}

func credentialPasswordValue(c contracts.Credential) string {
	if strings.TrimSpace(c.Password) != "" {
		return c.Password
	}
	return c.UUID
}

func credentialKeyChanged(prev, next contracts.Credential) bool {
	return strings.TrimSpace(prev.UUID) != strings.TrimSpace(next.UUID) || credentialPasswordValue(prev) != credentialPasswordValue(next)
}

func (a *Agent) forceRestart(cfg contracts.GateConfig, exhausted map[string]bool) (map[string]bool, map[string][]string) {
	if cfg.ForceDisconnect != nil && !*cfg.ForceDisconnect {
		return nil, nil
	}
	if a.forced == nil {
		a.forced = map[string]bool{}
	}
	now := time.Now()
	hot := hotUsers(cfg)
	prevCreds := map[string]contracts.Credential{}
	prevInboundKernel := map[int64]string{}
	if a.st.Config != nil {
		for _, in := range a.st.Config.Inbounds {
			prevInboundKernel[in.ID] = in.Kernel
		}
		for _, c := range a.st.Config.Credentials {
			if c.Internal || c.Revoke != "" || !c.InWindow(now) {
				continue
			}
			prevCreds[c.StatsKey] = c
		}
	}
	nextInboundKernel := map[int64]string{}
	for _, in := range cfg.Inbounds {
		nextInboundKernel[in.ID] = in.Kernel
	}
	restart := map[string]bool{}
	revokedSet := map[string]map[string]bool{}
	markRevoked := func(kernel, statsName string) {
		if statsName == "" {
			return
		}
		if revokedSet[kernel] == nil {
			revokedSet[kernel] = map[string]bool{}
		}
		revokedSet[kernel][statsName] = true
	}
	seenNext := map[string]bool{}
	for _, c := range cfg.Credentials {
		seenNext[c.StatsKey] = true
		prevC, existed := prevCreds[c.StatsKey]
		if c.Internal || !existed {
			continue
		}
		reason := c.Revoke
		if reason == "" && !c.InWindow(now) {
			reason = "expired"
		}
		if reason == "" && exhausted[c.UserKey] {
			reason = "exhausted"
		}
		kernel := nextInboundKernel[c.InboundID]
		if kernel == "" {
			kernel = prevInboundKernel[prevC.InboundID]
		}
		if reason == "" && kernel == "sing-box" && hot["sing-box"] && credentialKeyChanged(prevC, c) {
			reason = "rotated"
		}
		if reason == "" {
			continue
		}
		key := c.StatsKey + ":" + reason
		if a.forced[key] {
			continue
		}
		a.forced[key] = true
		for _, in := range cfg.Inbounds {
			if in.ID != c.InboundID {
				continue
			}
			if in.Kernel == "sing-box" && hot["sing-box"] {
				markRevoked(in.Kernel, strings.TrimSpace(c.StatsKey))
			} else {
				restart[in.Kernel] = true
			}
		}
	}
	if hot["sing-box"] {
		for statsKey, prevC := range prevCreds {
			if seenNext[statsKey] {
				continue
			}
			if prevInboundKernel[prevC.InboundID] != "sing-box" {
				continue
			}
			key := statsKey + ":removed"
			if a.forced[key] {
				continue
			}
			a.forced[key] = true
			markRevoked("sing-box", strings.TrimSpace(statsKey))
		}
	}
	var revoked map[string][]string
	if len(revokedSet) > 0 {
		revoked = make(map[string][]string, len(revokedSet))
		for kernel, names := range revokedSet {
			list := make([]string, 0, len(names))
			for name := range names {
				list = append(list, name)
			}
			slices.Sort(list)
			revoked[kernel] = list
		}
	}
	return restart, revoked
}

type statsClientFactory func(ctx context.Context, addr, engine, service string) (*xray.GRPCStatsClient, error)

func (a *Agent) getStatsClient(ctx context.Context, addr, engine, service string) (*xray.GRPCStatsClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := engine + "\x00" + service
	a.statsMu.Lock()
	defer a.statsMu.Unlock()
	if a.statsClients == nil {
		a.statsClients = map[string]*xray.GRPCStatsClient{}
		a.statsAddrs = map[string]string{}
	}
	if existing := a.statsClients[key]; existing != nil && a.statsAddrs[key] == addr {
		return existing, nil
	}
	if prevAddr := a.statsAddrs[key]; prevAddr != "" && prevAddr != addr {
		xray.CloseStatsTransport(prevAddr)
		delete(a.statsClients, key)
		delete(a.statsAddrs, key)
	}
	client, err := xray.NewGRPCStatsClientWithEngineAndService(ctx, addr, engine, service)
	if err != nil {
		return nil, err
	}
	a.statsClients[key] = client
	a.statsAddrs[key] = addr
	return client, nil
}

func (a *Agent) closeStatsClients() {
	a.statsMu.Lock()
	addrs := make([]string, 0, len(a.statsAddrs))
	for _, addr := range a.statsAddrs {
		addrs = append(addrs, addr)
	}
	a.statsClients = nil
	a.statsAddrs = nil
	a.statsMu.Unlock()
	for _, addr := range addrs {
		xray.CloseStatsTransport(addr)
	}
}

// readCounters 读取两个内核的按用户累计；某内核未运行时跳过。
func readCounters(ctx context.Context, cfg contracts.GateConfig) (map[string]map[string]Counter, map[string]map[int64]Counter, bool) {
	return readCountersWith(ctx, cfg, xray.NewGRPCStatsClientWithEngineAndService)
}

func readCountersWith(ctx context.Context, cfg contracts.GateConfig, getClient statsClientFactory) (map[string]map[string]Counter, map[string]map[int64]Counter, bool) {
	raw, ok := map[string]map[string]Counter{}, true
	rules := map[string]map[int64]Counter{}
	names := kernelconf.RuleOutboundNames(cfg)
	for name, spec := range map[string][2]string{"xray": {"xray", "xray.app.stats.command.StatsService"}, "sing-box": {"singbox", "v2ray.core.app.stats.command.StatsService"}} {
		port := cfg.Ports.XrayStats
		if name == "sing-box" {
			port = cfg.Ports.SingboxStats
		}
		if _, used := cfg.Kernels[name]; !used || port == 0 {
			continue
		}
		client, err := getClient(ctx, fmt.Sprintf("127.0.0.1:%d", port), spec[0], spec[1])
		if err != nil {
			ok = false
			continue
		}
		stats, err := client.QueryTrafficStats(ctx)
		if err != nil {
			ok = false
			continue
		}
		raw[name] = map[string]Counter{}
		rules[name] = map[int64]Counter{}
		for _, id := range names[name] {
			rules[name][id] = Counter{}
		}
		for _, s := range stats {
			if s.ScopeType == "client" {
				raw[name][s.ScopeKey] = Counter{Up: s.Uplink, Down: s.Downlink}
			} else if s.ScopeType == "outbound" {
				if id := names[name][s.ScopeKey]; id > 0 {
					v := rules[name][id]
					v.Up += s.Uplink
					v.Down += s.Downlink
					rules[name][id] = v
				}
			}
		}
	}
	return raw, rules, ok
}

// meter 每 10 秒读取计数；用户集合因到期 / 额度变化时在本地重建配置；约每 30 秒上报中心。
func (a *Agent) meter(ctx context.Context) error {
	ctx = releasefiles.WithTrace(ctx, "")
	st, err := a.helper.Status(ctx)
	if err == nil {
		a.setPIDs(st.Running)
	}
	a.mu.Lock()
	if a.st.Config == nil || a.st.Revoked || a.center.revoked.Load() {
		a.mu.Unlock()
		return nil
	}
	if a.st.PendingMeter == nil || a.st.MeterTrace == "" {
		a.st.MeterTrace = releasefiles.Trace(ctx)
	}
	ctx = releasefiles.WithTrace(ctx, a.st.MeterTrace)
	cfg := *a.st.Config
	a.mu.Unlock()

	raw, ruleRaw, fresh := readCountersWith(ctx, cfg, a.getStatsClient)

	a.mu.Lock()
	a.st.markRulesUnavailable(kernelconf.RuleOutboundNames(cfg))
	restarted := false
	for name, counters := range raw {
		if err != nil || st.Running[name] == 0 {
			fresh = false
			continue
		}
		// Commit the baseline only after this engine was successfully observed.
		changed := a.st.absorbKernel(name, st.Running[name], st.Instances[name], counters)
		a.st.absorbRules(name, ruleRaw[name], changed, time.Now().UTC())
		restarted = restarted || changed
	}
	exhausted := a.st.exhausted(cfg)
	needRebuild := signature(cfg, time.Now(), exhausted) != a.st.Signature
	a.mu.Unlock()

	if needRebuild {
		a.applyMu.Lock()
		if state, applyErr := a.applyLocked(ctx, cfg); applyErr != nil || state.FailedRevision != 0 {
			log.Printf("local enforcement rebuild: %v %s", applyErr, state.Error)
		}
		a.applyMu.Unlock()
	}

	// One native snapshot per engine per round; the reaper runs first, outside
	// a.mu, because its loopback DELETE calls must not block heartbeats.
	round := &nativeRound{}
	if !a.isScout() {
		a.reapConnections(ctx, cfg, round, time.Now().UTC())
		for engine, plan := range cfg.Observers {
			conns, cErr := round.connections(ctx, engine, plan)
			a.activeConns.observe(engine, conns, cErr)
		}
	}
	a.mu.Lock()
	a.collectDomains(ctx, cfg, round)
	if !a.isScout() {
		a.collectSingboxClientGeo(ctx, cfg, round, time.Now().UTC())
	}
	a.st.Seq++
	if a.ReportEvery > 1 && a.st.Seq%a.ReportEvery != 0 && !restarted {
		saveErr := a.st.save(a.statePath())
		a.mu.Unlock()
		return saveErr
	}
	rep := a.st.prepareMeter(fresh)
	if saveErr := a.st.save(a.statePath()); saveErr != nil {
		a.mu.Unlock()
		return saveErr
	}
	a.mu.Unlock()

	var ack contracts.MeterAck
	_, err = a.center.call(ctx, "POST", "/agent/meter", rep, &ack)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err = a.st.acknowledgeMeter(ack); err != nil {
		return err
	}
	return a.st.save(a.statePath())
}

func (a *Agent) heartbeat(ctx context.Context) error {
	hb := contracts.Heartbeat{Version: buildinfo.Version, Arch: runtime.GOARCH, Host: sampleHost()}
	hb.SelfUpdate = a.updateStatus()
	hb.Hostname, _ = os.Hostname()
	hb.Center = a.center.origin()
	hb.CenterSwitch = a.centerSwitchStatus()
	if !a.isScout() {
		hb.NodeTestVersion = 3
		hb.ExitConnections = a.reaper.snapshot()
		hb.ActiveConnections = a.activeConns.snapshot()
		hb.Kernels = map[string]string{}
		panelCerts := map[int64]string{}
		a.mu.Lock()
		if a.st.Config != nil {
			for _, ref := range a.st.Config.Certs {
				if ref.Panel != "" {
					panelCerts[ref.ID] = ref.Panel
				}
			}
		}
		a.mu.Unlock()
		if st, certs, err := a.helper.PanelReport(ctx, panelCerts); err == nil {
			hb.Panel, hb.PanelCerts = &st, certs
		}
		if st, err := a.helper.Status(ctx); err == nil {
			a.setPIDs(st.Running)
			if st.Host != nil {
				copied := *st.Host
				hb.Host = &copied
			}
			if st.BrowserTest != nil {
				if _, err := a.center.call(ctx, "POST", "/agent/browser-tests", st.BrowserTest, nil); err != nil {
					log.Printf("browser test observation: %v", err)
				}
			}
			hb.ListeningPorts, hb.Firewall = st.Listening, st.Firewall
			hb.KernelEvents = a.freshKernelEvents(st.Events)
			for name := range st.Running {
				hb.Kernels[name] = st.Active[name]
			}
		}
		if hb.Host != nil {
			health := contracts.HealthCheck{}
			if hb.Host.Health != nil {
				health = *hb.Host.Health
			}
			var ids []int64
			a.mu.Lock()
			if a.st.Config != nil {
				for _, in := range a.st.Config.Inbounds {
					if in.CertID > 0 {
						ids = append(ids, in.CertID)
					}
				}
			}
			a.mu.Unlock()
			cert := hoststats.ObserveCertificates(a.P.CertsDir, ids, time.Now().UTC())
			health.CertDays, health.CertID, health.CertNotBefore, health.CertExpiresAt, health.CertExpiring, health.CertObservedAt = cert.CertDays, cert.CertID, cert.CertNotBefore, cert.CertExpiresAt, cert.CertExpiring, cert.CertObservedAt
			hb.Host.Health = &health
		}
	}
	var reply contracts.HeartbeatReply
	now := time.Now()
	wire, err := a.heartbeats.prepare(hb, now, a.HeartbeatFullEvery, a.HostSampleEvery)
	if err != nil {
		return err
	}
	if _, err = a.center.call(ctx, "POST", "/agent/heartbeat/v2", wire, &reply); err != nil {
		a.onHeartbeatFailure(ctx, err)
		return err
	}
	if reply.HeartbeatProtocol != contracts.HeartbeatProtocol {
		err = errors.New("unsupported heartbeat protocol")
		a.onHeartbeatFailure(ctx, err)
		return err
	}
	a.onHeartbeatSuccess()
	a.noteReportedEvents(wire.KernelEvents)
	a.heartbeats.acknowledge(wire, reply, now)
	a.followCenter(ctx, reply.Release)
	want := strings.TrimRight(reply.GateOrigin, "/")
	if want == "" {
		want = strings.TrimRight(reply.Center, "/")
	}
	if want != "" && want != hb.Center && !loopbackCenter(hb.Center) {
		return a.switchCenter(ctx, want)
	}
	a.clearSwitchStatusForCurrent(hb.Center, want)
	return nil
}

// centerClientFor 创建用来验证新地址的客户端（测试中替换以信任测试证书）。
var centerClientFor = newCenterClient

const (
	// switchRetry 是新地址认证失败或切换后回滚的重试间隔。
	switchRetry             = 10 * time.Minute
	switchRollbackWindow    = 10 * time.Minute
	switchRollbackThreshold = 3
)

func (a *Agent) nowTime() time.Time {
	if a.switchNow != nil {
		return a.switchNow()
	}
	return time.Now()
}

func (a *Agent) centerSwitchStatus() *contracts.CenterSwitchStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.switchStatus == nil {
		return nil
	}
	cp := *a.switchStatus
	return &cp
}

func (a *Agent) clearSwitchStatusForCurrent(current, want string) {
	if want != "" && want != current {
		return
	}
	a.mu.Lock()
	if a.switchStatus != nil && (want == "" || a.switchTarget == current || a.switchStatus.Target != want) {
		a.switchStatus = nil
		a.switchTarget = ""
		a.switchTried = time.Time{}
	}
	a.mu.Unlock()
}

func (a *Agent) recordSwitchFailure(target string, err error) {
	a.mu.Lock()
	a.switchTarget = target
	a.switchStatus = &contracts.CenterSwitchStatus{
		Target: target,
		Error:  truncateSwitchError(err.Error()),
		At:     a.nowTime().UTC(),
	}
	a.mu.Unlock()
}

func truncateSwitchError(s string) string {
	if len(s) <= 1900 {
		return s
	}
	return s[:1900]
}

func (a *Agent) persistCenter(ctx context.Context, center string) error {
	trimmed := strings.TrimRight(center, "/")
	if a.isScout() {
		stored, loadErr := loadStoredConfig(a.P.Config)
		if loadErr != nil {
			return loadErr
		}
		stored.Center = trimmed
		return saveStoredConfig(a.P.Config, stored, a.P.RunAs)
	}
	return a.helper.SetCenter(ctx, trimmed)
}

func (a *Agent) onHeartbeatSuccess() {
	a.mu.Lock()
	a.switchFailures = 0
	if a.switchFrom != "" && a.nowTime().Sub(a.switchAt) >= switchRollbackWindow {
		a.switchFrom = ""
		a.switchAt = time.Time{}
	}
	a.mu.Unlock()
}

func (a *Agent) onHeartbeatFailure(ctx context.Context, hbErr error) {
	failedTarget := a.center.origin()
	a.mu.Lock()
	if a.switchFrom == "" {
		a.mu.Unlock()
		return
	}
	now := a.nowTime()
	if now.Sub(a.switchAt) >= switchRollbackWindow {
		// 超过回滚窗口的失败按普通网络故障处理，不回滚。
		a.switchFrom = ""
		a.switchAt = time.Time{}
		a.switchFailures = 0
		a.mu.Unlock()
		return
	}
	a.switchFailures++
	if a.switchFailures < switchRollbackThreshold {
		a.mu.Unlock()
		return
	}
	rollbackTo := a.switchFrom
	a.switchFrom = ""
	a.switchAt = time.Time{}
	a.switchFailures = 0
	a.switchTarget = failedTarget
	a.switchTried = now
	a.mu.Unlock()

	msg := "切换后心跳连续失败：" + truncateSwitchError(hbErr.Error())
	rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := a.persistCenter(rbCtx, rollbackTo); err != nil {
		log.Printf("center rollback persist to %s failed: %v", rollbackTo, err)
		msg += "（回滚配置写入失败：" + truncateSwitchError(err.Error()) + "）"
	}
	a.center.setOrigin(rollbackTo)
	a.mu.Lock()
	a.switchStatus = &contracts.CenterSwitchStatus{
		Target:     failedTarget,
		Error:      msg,
		RolledBack: true,
		At:         now.UTC(),
	}
	a.mu.Unlock()
	log.Printf("center rolled back from %s to %s after %d heartbeat failures: %v", failedTarget, rollbackTo, switchRollbackThreshold, hbErr)
}

// switchCenter 先用新地址完成一次设备认证（签名挑战），成功后由辅助程序改写设备配置，再改用新地址。
// 失败保持旧地址，10 分钟后再试；设备 ID 与私钥不变。
func (a *Agent) switchCenter(ctx context.Context, center string) error {
	a.mu.Lock()
	now := a.nowTime()
	if a.switchTarget != center {
		a.switchTarget = center
		a.switchTried = time.Time{}
		a.switchStatus = nil
	}
	if !a.switchTried.IsZero() && now.Sub(a.switchTried) < switchRetry {
		a.mu.Unlock()
		return nil
	}
	a.switchTried = now
	a.mu.Unlock()
	if validCenter(center) != nil || !strings.HasPrefix(center, "https://") {
		err := fmt.Errorf("center switch to %q rejected: not https", center)
		a.recordSwitchFailure(center, err)
		return err
	}
	probe, err := centerClientFor(a.cfg)
	if err != nil {
		a.recordSwitchFailure(center, err)
		return err
	}
	probe.setOrigin(center)
	if _, err = probe.bearer(ctx); err != nil {
		err = fmt.Errorf("center switch to %s: authentication failed: %w", center, err)
		a.recordSwitchFailure(center, err)
		return err
	}
	if err = a.persistCenter(ctx, center); err != nil {
		err = fmt.Errorf("center switch to %s: %w", center, err)
		a.recordSwitchFailure(center, err)
		return err
	}
	from := a.center.origin()
	a.center.setOrigin(center)
	a.mu.Lock()
	a.switchTarget = center
	a.switchStatus = nil
	a.switchTried = time.Time{}
	if from != "" && from != center {
		a.switchFrom = from
		a.switchAt = a.nowTime()
		a.switchFailures = 0
	}
	a.mu.Unlock()
	log.Printf("center switched to %s", center)
	return nil
}

// loopbackCenter 判断是否经本机回环连接中心（单机角色），这种连接不跟随公共地址切换。
func loopbackCenter(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback()
}

var errUnknownAction = errors.New("action not allowed")

// driverLabel 是错误前缀「驱动 xray-26.3、sing-box-1.12：」，让控制台看出是哪个驱动生成的配置出了问题。
func driverLabel(cfg contracts.GateConfig) string {
	var names []string
	for _, k := range []string{"xray", "sing-box"} {
		if d, err := kernelconf.DriverFor(cfg, k); err == nil && d != nil {
			names = append(names, d.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "驱动 " + strings.Join(names, "、") + "："
}

func (a *Agent) closeNetbucket() {
	a.netbucketMu.Lock()
	c := a.netbucket
	a.netbucket = nil
	a.netbucketMu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

func (a *Agent) loadExistingNetbucket() {
	if strings.TrimSpace(a.P.Data) == "" {
		return
	}
	dir := filepath.Join(a.P.Data, "netbucket")
	next := netbucket.OpenDir(dir)
	a.netbucketMu.Lock()
	old := a.netbucket
	a.netbucket = next
	a.netbucketMu.Unlock()
	a.clientGeoMu.Lock()
	gdb := a.geoDB
	a.clientGeoMu.Unlock()
	if gdb != nil {
		gdb.SetNetbucket(next)
	}
	if old != nil {
		_ = old.Close()
	}
}

func (a *Agent) netbucketSyncLoop(ctx context.Context) {
	wait := 30 * time.Second
	for ctx.Err() == nil {
		if err := a.ensureNetbucket(ctx); err == nil {
			return
		} else if ctx.Err() == nil {
			log.Printf("netbucket sync: %v", err)
		}
		sleep(ctx, wait)
		if wait < 5*time.Minute {
			wait *= 2
			if wait > 5*time.Minute {
				wait = 5 * time.Minute
			}
		}
	}
}

// ensureNetbucket 按默认清单直拉优先、失败回源中心 /agent/netbucket/{v4,v6} 下载并热加载 VIndexCache。
func (a *Agent) ensureNetbucket(ctx context.Context) error {
	if strings.TrimSpace(a.P.Data) == "" {
		return nil
	}
	assets := a.netbucketAssets
	if assets == nil {
		assets = contracts.DefaultNetbucketAssets()
	}
	dir := filepath.Join(a.P.Data, "netbucket")
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}

	var errs []error
	readyCount := 0
	for _, family := range []string{"v4", "v6"} {
		asset, ok := assets[family]
		if !ok {
			continue
		}
		if err := asset.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", family, err))
			continue
		}
		dest := filepath.Join(dir, asset.Name)
		if fileMatchesSHA256Size(dest, asset.SHA256, asset.Size) {
			readyCount++
			continue
		}
		dlErr := fetch.Download(ctx, fetch.Request{
			URLs:     asset.URLs,
			Dest:     dest,
			SHA256:   asset.SHA256,
			MaxSize:  asset.Size,
			HTTP:     a.externalHTTP(),
			MinSpeed: -1,
		})
		if dlErr != nil && ctx.Err() == nil && a.center != nil {
			dlErr = a.downloadNetbucket(ctx, family, asset.SHA256, asset.Size, dest)
		}
		if dlErr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", family, dlErr))
			continue
		}
		if !fileMatchesSHA256Size(dest, asset.SHA256, asset.Size) {
			_ = os.Remove(dest)
			errs = append(errs, fmt.Errorf("%s: netbucket digest or size mismatch", family))
			continue
		}
		readyCount++
	}

	if readyCount > 0 {
		a.loadExistingNetbucket()
		if !a.isScout() && a.helper != nil {
			if err := a.helper.call(ctx, "POST", "/edgefront/netbucket/reload", nil, nil); err != nil {
				log.Printf("edgefront netbucket reload: %v", err)
			}
		}
	}
	return errors.Join(errs...)
}

func fileMatchesSHA256Size(path, wantSHA string, wantSize int64) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != wantSize {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return strings.EqualFold(hex.EncodeToString(h.Sum(nil)), wantSHA)
}

func (a *Agent) reportEdgeObs(ctx context.Context) error {
	if a.isScout() || a.helper == nil || a.center == nil {
		return nil
	}
	var drained []contracts.EdgeObsBucketReport
	if err := a.helper.call(ctx, "POST", "/edgefront/obs/drain", nil, &drained); err != nil {
		return err
	}
	a.edgeObsMu.Lock()
	merged := mergeEdgeObsReports(a.pendingEdgeObs, drained)
	a.pendingEdgeObs = nil
	a.edgeObsMu.Unlock()
	if len(merged) == 0 {
		return nil
	}
	batch := contracts.EdgeObsBatch{
		GateID:  a.cfg.GateID,
		SentAt:  time.Now().UTC(),
		Reports: merged,
	}
	if err := batch.Validate(); err != nil {
		return err
	}
	if _, err := a.center.call(ctx, "POST", "/agent/edge-obs", batch, nil); err != nil {
		a.edgeObsMu.Lock()
		a.pendingEdgeObs = mergeEdgeObsReports(merged, a.pendingEdgeObs)
		a.edgeObsMu.Unlock()
		return err
	}
	return nil
}

package gate

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/releasefiles"
	"github.com/shusfun/weir/packages/contracts"
)

type workerRunner struct {
	mu        sync.Mutex
	running   map[string]context.CancelFunc
	wg        sync.WaitGroup
	budget    contracts.WorkerBudget
	downloads map[string]bool
}

func (w *workerRunner) stop() {
	w.mu.Lock()
	for _, cancel := range w.running {
		cancel()
	}
	w.mu.Unlock()
	w.wg.Wait()
}

func (w *workerRunner) start(ctx context.Context, task contracts.Task, run func(context.Context, contracts.Task)) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	// Enforce the local budget even if a center sends too many tasks.
	budget := w.budget
	if budget.Validate() != nil {
		budget = contracts.DefaultWorkerBudget()
	}
	if _, exists := w.running[task.ID]; exists {
		return false
	}
	if len(w.running) >= budget.Concurrency || contracts.LargeDownload(task.Kind) && len(w.downloads) > 0 {
		return false
	}
	jobCtx, cancel := context.WithDeadline(ctx, task.Deadline)
	w.running[task.ID] = cancel
	if contracts.LargeDownload(task.Kind) {
		if w.downloads == nil {
			w.downloads = map[string]bool{}
		}
		w.downloads[task.ID] = true
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer cancel()
		defer func() { w.mu.Lock(); delete(w.running, task.ID); delete(w.downloads, task.ID); w.mu.Unlock() }()
		run(jobCtx, task)
	}()
	return true
}

func workerCapabilities() contracts.CapabilityDocument {
	tasks := map[string]int{}
	for _, kind := range []string{contracts.TaskSubscriptionFetch, contracts.TaskReleaseQuery, contracts.TaskTraceRead, contracts.TaskCoreInstall, contracts.TaskNodeProbe, contracts.TaskNodeProbeXray, contracts.TaskSubscriptionProbe, contracts.TaskConcurrencyProbe} {
		tasks[kind] = contracts.TaskSchemaVersion(kind)
	}
	for _, kind := range []string{contracts.ActionAssetFetch, contracts.ActionSourceProbe, contracts.ActionNodeTest, contracts.ActionOutboundProbe, contracts.ActionChainProbe, contracts.ActionRealityProbe, contracts.ActionPanelConfigure, contracts.ActionPanelCert, contracts.ActionPanelDiscover, contracts.ActionPanelRemove, contracts.ActionACMEHTTP01, contracts.ActionDiagnostics, contracts.ActionCoreRestart, contracts.ActionHostRepair, contracts.ActionHostHealth, contracts.ActionHostBench, contracts.ActionHostOptimize, contracts.ActionLiveStart, contracts.ActionReleaseReplace, contracts.ActionUninstall} {
		tasks[kind] = contracts.TaskSchemaVersion(kind)
	}
	features := map[string]int{}
	features[contracts.ConfigOutboundBridges] = 1
	features[contracts.ConfigDomainObservation] = 1
	features[contracts.ConfigBrowserTest] = 1
	features[contracts.ConfigUoT] = 1
	if runtime.GOOS == "linux" {
		features[contracts.ConfigFirewall] = 1
		// 建连准入器的空闲驱逐依赖 TCP_INFO、降权依赖 SysProcAttr.Credential，只在 Linux 上声明。
		features[contracts.ConfigExitShaper] = 1
	}
	return contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Version: buildinfo.Version, Arch: runtime.GOARCH, OS: runtime.GOOS, Role: contracts.GateRoleGate, Tasks: tasks, ConfigFeatures: features}
}

func workerCapabilitiesForRole(role string) contracts.CapabilityDocument {
	if contracts.EffectiveGateRole(role) != contracts.GateRoleScout {
		return workerCapabilities()
	}
	tasks := map[string]int{
		contracts.TaskEdgeDiscover:     contracts.TaskSchemaVersion(contracts.TaskEdgeDiscover),
		contracts.TaskNodeProbe:        contracts.TaskSchemaVersion(contracts.TaskNodeProbe),
		contracts.TaskNodeProbeXray:    contracts.TaskSchemaVersion(contracts.TaskNodeProbeXray),
		contracts.TaskTraceRead:        contracts.TaskSchemaVersion(contracts.TaskTraceRead),
		contracts.ActionReleaseReplace: contracts.TaskSchemaVersion(contracts.ActionReleaseReplace),
	}
	return contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol,
		Version:  buildinfo.Version,
		Arch:     runtime.GOARCH,
		OS:       runtime.GOOS,
		Role:     contracts.GateRoleScout,
		Tasks:    tasks,
	}
}

func isEmptyScoutConfig(cfg contracts.GateConfig) bool {
	return !cfg.CertOnly &&
		len(cfg.Kernels) == 0 &&
		len(cfg.Drivers) == 0 &&
		len(cfg.Inbounds) == 0 &&
		len(cfg.Outbounds) == 0 &&
		len(cfg.Routes) == 0 &&
		len(cfg.Credentials) == 0 &&
		len(cfg.Certs) == 0 &&
		len(cfg.Bridges) == 0 &&
		len(cfg.Observers) == 0 &&
		cfg.Firewall == nil &&
		cfg.BrowserTest == nil &&
		cfg.EdgeFront == nil
}

func (a *Agent) effectiveCapabilities() contracts.CapabilityDocument {
	if a.isScout() {
		return workerCapabilitiesForRole(contracts.GateRoleScout)
	}
	caps := a.workerCapabilities()
	caps.Role = contracts.GateRoleGate
	return caps
}

func (a *Agent) sleepWorker(ctx context.Context, d time.Duration) {
	if a.workerSleep != nil {
		a.workerSleep(ctx, d)
		return
	}
	sleep(ctx, d)
}

const (
	defaultApplyBackoffBase = 2 * time.Second
	defaultApplyBackoffMax  = 5 * time.Minute
)

// applyBackoff 让同一失败修订（或执行序号）按指数退避重试，封顶 max；中心对未生效修订会立即重发，
// 不退避就会每秒重应用并上报一次。调用方负责加锁（workerLoop 用 applyMu）。
type applyBackoff struct {
	base     time.Duration
	max      time.Duration
	now      func() time.Time
	revision int64
	execSeq  int64
	attempts int
	nextAt   time.Time
}

func newApplyBackoff(base, max time.Duration, now func() time.Time) *applyBackoff {
	if base <= 0 {
		base = defaultApplyBackoffBase
	}
	if max < base {
		max = base
	}
	if now == nil {
		now = time.Now
	}
	return &applyBackoff{base: base, max: max, now: now}
}

func (b *applyBackoff) allow(cfg contracts.GateConfig) bool {
	if b.attempts == 0 {
		return true
	}
	if cfg.Revision != b.revision || cfg.ExecutionSeq != b.execSeq {
		b.reset()
		return true
	}
	return !b.now().Before(b.nextAt)
}

func (b *applyBackoff) remaining(cfg contracts.GateConfig) time.Duration {
	if b.attempts == 0 || cfg.Revision != b.revision || cfg.ExecutionSeq != b.execSeq {
		return 0
	}
	if rem := b.nextAt.Sub(b.now()); rem > 0 {
		return rem
	}
	return 0
}

func (b *applyBackoff) recordFailure(cfg contracts.GateConfig) time.Duration {
	if b.attempts > 0 && (cfg.Revision != b.revision || cfg.ExecutionSeq != b.execSeq) {
		b.attempts = 0
	}
	b.revision = cfg.Revision
	b.execSeq = cfg.ExecutionSeq
	wait := b.base
	for i := 0; i < b.attempts && wait < b.max; i++ {
		if wait > b.max/2 {
			wait = b.max
			break
		}
		wait *= 2
	}
	if wait > b.max {
		wait = b.max
	}
	b.attempts++
	b.nextAt = b.now().Add(wait)
	return wait
}

func (b *applyBackoff) reset() {
	b.revision = 0
	b.execSeq = 0
	b.attempts = 0
	b.nextAt = time.Time{}
}

func (a *Agent) workerLoop(ctx context.Context) {
	ctx, cancelLoop := context.WithCancel(ctx)
	w := &workerRunner{running: map[string]context.CancelFunc{}}
	caps := a.effectiveCapabilities()
	capsJSON, _ := json.Marshal(caps)
	sendCaps := true
	var applyWG sync.WaitGroup
	var applied atomic.Int64
	a.mu.Lock()
	applied.Store(a.st.Applied)
	a.mu.Unlock()
	var applyMu sync.Mutex
	applying := false
	backoff := newApplyBackoff(defaultApplyBackoffBase, defaultApplyBackoffMax, nil)
	var pendingState *contracts.GateState
	var pendingSeq uint64
	reportState := func(reportCtx context.Context, seq uint64, st contracts.GateState) bool {
		code, e := a.center.call(reportCtx, "POST", "/agent/state", st, nil)
		if e != nil && (code == 0 || code == 408 || code == 429 || code >= 500) {
			log.Printf("worker configuration report failed revision=%d code=%d", st.AppliedRevision, code)
			return false
		}
		if e != nil {
			log.Printf("worker configuration report dropped revision=%d code=%d", st.AppliedRevision, code)
		}
		applyMu.Lock()
		if pendingSeq == seq {
			pendingState = nil
		}
		applyMu.Unlock()
		return true
	}
	defer func() { cancelLoop(); w.stop(); applyWG.Wait() }()
	for ctx.Err() == nil {
		// 若有尚未被中心确认的回执，先补发（不重复应用/重启配置）。
		applyMu.Lock()
		retryState := pendingState
		retrySeq := pendingSeq
		applyMu.Unlock()
		if retryState != nil {
			if !reportState(ctx, retrySeq, *retryState) {
				a.sleepWorker(ctx, time.Second)
				continue
			}
		}
		currentCaps := a.effectiveCapabilities()
		currentCapsJSON, _ := json.Marshal(currentCaps)
		if string(currentCapsJSON) != string(capsJSON) {
			caps, capsJSON, sendCaps = currentCaps, currentCapsJSON, true
		}
		revision := applied.Load()
		resources := sampleWorkerResources()
		resources.Components = a.workerComponentSnapshot()
		a.workerObserved.RLock()
		if !a.workerObserved.sourcesAt.IsZero() {
			at := a.workerObserved.sourcesAt
			resources.SourcesObservedAt = &at
		}
		a.workerObserved.RUnlock()
		resources.Concurrency = 32 // Local hard cap; center policy may only lower it.
		req := contracts.AgentPoll{Protocol: contracts.AgentProtocol, ConfigRevision: revision, Resources: resources}
		a.mu.Lock()
		if a.st.Config != nil {
			req.ExecutionSeq = a.st.Config.ExecutionSeq
		}
		a.mu.Unlock()
		if sendCaps {
			req.Capabilities = &caps
		}
		var reply contracts.AgentPollReply
		code, err := a.center.call(ctx, "POST", "/agent/poll", req, &reply)

		if err != nil {
			if code == 409 && centerErrorCode(err) == "capabilities_required" {
				sendCaps = true
			}
			a.sleepWorker(ctx, 5*time.Second)
			continue
		}
		if reply.Protocol != contracts.AgentProtocol || reply.MeterProtocol != 2 || reply.HeartbeatProtocol != contracts.HeartbeatProtocol {
			log.Printf("worker: unsupported protocol")
			a.sleepWorker(ctx, 5*time.Second)
			continue
		}
		if reply.WorkerBudget != nil {
			if a.setWorkerBudget(*reply.WorkerBudget) != nil {
				log.Printf("worker: invalid budget")
				a.sleepWorker(ctx, 5*time.Second)
				continue
			}
		}
		w.mu.Lock()
		w.budget = a.currentWorkerBudget()
		w.mu.Unlock()
		a.center.gzipPayload.Store(slices.Contains(reply.PayloadEncodings, "gzip"))
		sendCaps = false
		for _, id := range reply.Cancel {
			w.mu.Lock()
			cancel := w.running[id]
			w.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
		pollSleep := time.Second
		if reply.Config != nil && a.isScout() {
			if isEmptyScoutConfig(*reply.Config) {
				rev := reply.Config.Revision
				if rev > 0 && rev != applied.Load() {
					if _, e := a.center.call(ctx, "POST", "/agent/state", contracts.GateState{AppliedRevision: rev}, nil); e != nil {
						log.Printf("scout state report failed revision=%d: %v", rev, e)
					} else {
						a.mu.Lock()
						a.st.Applied = rev
						if strings.TrimSpace(a.P.Data) != "" {
							if saveErr := a.st.save(a.statePath()); saveErr != nil {
								log.Printf("scout state save failed revision=%d: %v", rev, saveErr)
							}
						}
						a.mu.Unlock()
						applied.Store(rev)
					}
				}
			} else {
				log.Printf("scout role ignores proxy config revision=%d", reply.Config.Revision)
			}
		} else if reply.Config != nil && reply.Config.CertOnly {
			if err = a.ensureCerts(ctx, *reply.Config); err != nil {
				log.Printf("cert sync: %v", err)
			} else if _, err = a.center.call(ctx, "POST", "/agent/state", contracts.GateState{AppliedRevision: a.appliedRevision(), CertSynced: true}, nil); err != nil {
				log.Printf("report cert sync: %v", err)
			} else {
				log.Printf("cert sync: revision %d refs %d", reply.Config.Revision, len(reply.Config.Certs))
			}
			a.sleepWorker(ctx, time.Second)
			continue
		} else if reply.Config != nil {
			applyMu.Lock()
			allowed := backoff.allow(*reply.Config)
			if !applying && allowed {
				applying = true
				cfg := *reply.Config
				configCtx := configurationContext(ctx, cfg)
				applyWG.Add(1)
				go func() {
					defer applyWG.Done()
					defer func() { applyMu.Lock(); applying = false; applyMu.Unlock() }()
					state, e := a.applySyncedConfig(configCtx, cfg)
					applyMu.Lock()
					if e != nil || state.FailedRevision > 0 {
						wait := backoff.recordFailure(cfg)
						log.Printf("worker configuration failed revision=%d retry_in=%s", cfg.Revision, wait)
					} else {
						backoff.reset()
					}
					applyMu.Unlock()
					if e != nil {
						return
					}
					if state.AppliedRevision > applied.Load() {
						applied.Store(state.AppliedRevision)
					}
					cp := state
					// 先由本协程上报；只有上报失败才登记为待补发，否则主循环会在上报途中再发一份同样的回执。
					applyMu.Lock()
					pendingSeq++
					seq := pendingSeq
					pendingState = nil
					applyMu.Unlock()
					if !reportState(configCtx, seq, cp) {
						applyMu.Lock()
						if pendingSeq == seq {
							pendingState = &cp
						}
						applyMu.Unlock()
					}
				}()
			} else if !applying && !allowed {
				if rem := backoff.remaining(*reply.Config); rem > 0 {
					pollSleep = min(rem, 5*time.Second)
				}
			}
			applyMu.Unlock()
		}
		for _, task := range reply.Tasks {
			w.start(ctx, task, a.executeTask)
		}
		// An unapplied revision is returned immediately. Pace retries while an
		// application is running or backing off rather than opening a busy poll loop.
		if reply.Config != nil {
			a.sleepWorker(ctx, pollSleep)
		}
	}
}

type taskJournal struct {
	Kind     string                      `json:"kind"`
	Key      string                      `json:"key"`
	Status   string                      `json:"status"`
	Error    *contracts.TaskError        `json:"error,omitempty"`
	Deadline time.Time                   `json:"deadline"`
	Stages   []contracts.TaskStageRecord `json:"stages,omitempty"`
}

func (a *Agent) executeTask(ctx context.Context, t contracts.Task) {
	if len(t.ID) != 48 || len(t.LeaseToken) != 48 || t.Attempt < 1 || t.IdempotencyKey == "" || !t.LeaseUntil.After(time.Now()) || contracts.ValidateTaskPayload(t.Kind, t.Version, t.Payload) != nil {
		return
	}
	for _, c := range t.ID {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return
		}
	}
	ctx = releasefiles.WithTraceID(ctx, t.TraceID)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	started := time.Now().UTC()
	u := contracts.TaskUpdate{Attempt: t.Attempt, LeaseToken: t.LeaseToken}
	// Validate the lease immediately before work, including an operation that
	// could stop this process (uninstall/update).
	if !t.Deadline.After(time.Now()) {
		return
	}
	if _, err := a.center.call(ctx, "POST", "/agent/tasks/"+t.ID+"/renew", u, nil); err != nil {
		return
	}
	if a.isScout() && !isScoutAllowedTask(t.Kind) {
		u.Error = &contracts.TaskError{Code: "scout_task_forbidden", Origin: "gate.executeTask"}
		_, _ = a.center.call(ctx, "POST", "/agent/tasks/"+t.ID+"/result", u, nil)
		return
	}
	journal := filepath.Join(a.P.Data, "tasks", t.ID+".json")
	var previous taskJournal
	journalErr := readJournal(journal, &previous)
	if journalErr != nil && !errors.Is(journalErr, os.ErrNotExist) {
		u.Error = &contracts.TaskError{Code: "task_journal_invalid", Origin: "gate.readJournal"}
		_, _ = a.center.call(ctx, "POST", "/agent/tasks/"+t.ID+"/result", u, nil)
		return
	}
	if journalErr == nil {
		// Results can contain credentials. Only metadata is persisted on Gate;
		// an uncertain side effect must be reconciled by the center.
		if contracts.Relocatable(t.Kind) && previous.Key == t.IdempotencyKey && previous.Kind == t.Kind {
			// Read-only work can safely run again when a response was lost.
		} else {
			u.Error = &contracts.TaskError{Code: "task_reconciliation_required", Origin: "gate.executeTask"}
			_, _ = a.center.call(ctx, "POST", "/agent/tasks/"+t.ID+"/result", u, nil)
			return
		}
	}
	if err := prepareJournals(filepath.Dir(journal), time.Now()); err != nil {
		u.Error = &contracts.TaskError{Code: "task_journal_capacity", Origin: "gate.prepareJournals"}
		_, _ = a.center.call(ctx, "POST", "/agent/tasks/"+t.ID+"/result", u, nil)
		return
	}
	if err := writeJournal(journal, taskJournal{Kind: t.Kind, Key: t.IdempotencyKey, Status: "running", Deadline: t.Deadline}); err != nil {
		return
	}
	reportProgress := func(stage string) int {
		progressCtx, progressCancel := context.WithTimeout(ctx, 3*time.Second)
		defer progressCancel()
		progress := contracts.TaskUpdate{Attempt: t.Attempt, LeaseToken: t.LeaseToken, Progress: &contracts.TaskProgress{Stage: stage}}
		code, _ := a.center.call(progressCtx, "POST", "/agent/tasks/"+t.ID+"/progress", progress, nil)
		if code == 409 {
			cancel()
		}
		return code
	}
	reportProgress("executing")
	if ctx.Err() != nil {
		return
	}
	stages := &taskStageLog{task: t}
	stages.task.Payload = nil
	stages.task.LeaseToken = ""
	ctx = context.WithValue(ctx, taskLeaseKey{}, taskLease{id: t.ID, attempt: t.Attempt, token: t.LeaseToken})
	ctx = context.WithValue(ctx, taskStageKey{}, stages)
	renewCtx, renewCancel := context.WithCancel(ctx)
	renewStopped := make(chan struct{})
	var stopRenewOnce sync.Once
	stopRenew := func() {
		stopRenewOnce.Do(func() {
			renewCancel()
			<-renewStopped
		})
	}
	defer stopRenew()
	renewal := u
	go func() {
		defer close(renewStopped)
		ticker := time.NewTicker(contracts.TaskRenewEvery)
		defer ticker.Stop()
		for {
			select {
			case <-renewCtx.Done():
				return
			case <-ticker.C:
				// Skip renewal right on the deadline boundary; the deadline context
				// will terminate work without causing a spurious 409 task_lease_lost.
				if time.Until(t.Deadline) <= 2*time.Second {
					return
				}
				if _, err := a.center.call(renewCtx, "POST", "/agent/tasks/"+t.ID+"/renew", renewal, nil); err != nil {
					if renewCtx.Err() == nil {
						cancel()
					}
					return
				}
			}
		}
	}()
	var cpuRaw json.RawMessage
	var cpuErr error
	cpuRan := false
	if contracts.CPUHeavy(t.Kind) {
		reportProgress("cpu_isolated")
		cpuRaw, cpuErr = runCPUChild(ctx, a.P, a.currentWorkerBudget(), t)
		cpuRan = true
	}
	var payload map[string]any
	err := json.Unmarshal(t.Payload, &payload)
	var result contracts.ActionResult
	if cpuRan {
		err = cpuErr
		if err == nil {
			result.OK = true
			_ = json.Unmarshal(cpuRaw, &result.Result)
		} else {
			result.Error = cpuTaskError(cpuErr)
		}
	} else if err == nil && t.Kind == contracts.TaskTraceRead {
		var req contracts.TraceReadTask
		err = contracts.DecodeStrict(t.Payload, &req, contracts.MaxTaskPayload)
		if err == nil {
			var detail contracts.TraceReadResult
			detail, err = readTaskStages(ctx, filepath.Join(a.P.Data, "tasks"), req)
			if err == nil {
				raw, _ := json.Marshal(detail)
				_ = json.Unmarshal(raw, &result.Result)
				result.OK = true
			}
		}
	} else if err == nil && (t.Kind == contracts.TaskNodeProbe || t.Kind == contracts.TaskNodeProbeXray || t.Kind == contracts.TaskSubscriptionProbe) {
		raw, e := a.probeTask(ctx, t)
		err = e
		if e == nil {
			result.OK = true
			_ = json.Unmarshal(raw, &result.Result)
		}
	} else if err == nil && t.Kind == contracts.TaskConcurrencyProbe {
		raw, e := a.concurrencyProbeTask(ctx, t, func(p contracts.TaskProgress) {
			progressCtx, progressCancel := context.WithTimeout(ctx, 3*time.Second)
			defer progressCancel()
			update := contracts.TaskUpdate{Attempt: t.Attempt, LeaseToken: t.LeaseToken, Progress: &p}
			if code, _ := a.center.call(progressCtx, "POST", "/agent/tasks/"+t.ID+"/progress", update, nil); code == 409 {
				cancel()
			}
		})
		err = e
		if e == nil {
			result.OK = true
			_ = json.Unmarshal(raw, &result.Result)
		}
	} else if err == nil && (t.Kind == contracts.TaskLayaPrepare || t.Kind == contracts.TaskLayaInstall || t.Kind == contracts.TaskLayaRemove || t.Kind == contracts.TaskLayaClassify) {
		raw, e := a.layaTask(ctx, t)
		err = e
		if e == nil {
			_ = json.Unmarshal(raw, &result.Result)
			result.OK = true
		} else {
			result.Error = "laya_task_failed"
		}
	} else if err == nil && (t.Kind == contracts.TaskSubscriptionFetch || t.Kind == contracts.TaskReleaseQuery) {
		raw, e := a.networkTask(ctx, t)
		if e == nil {
			result.OK = true
			_ = json.Unmarshal(raw, &result.Result)
		} else {
			result.Error = networkErrorCode(e)
		}
	} else if err == nil && t.Kind == contracts.TaskEdgeDiscover {
		raw, e := a.runEdgeDiscoverTask(ctx, t.Payload)
		err = e
		if e == nil {
			result.OK = true
			_ = json.Unmarshal(raw, &result.Result)
		}
	} else if err == nil {
		result = a.runAction(ctx, contracts.Action{Kind: t.Kind, Payload: payload, ExpiresAt: t.Deadline})
	} else {
		result.Error = "task_payload_invalid"
	}
	t.Payload = nil
	payload = nil
	if result.OK {
		u.Result, _ = json.Marshal(result.Result)
		if string(u.Result) == "null" {
			u.Result = json.RawMessage(`{}`)
		}
	} else {
		code := "task_execution_failed"
		origin := "gate.runAction"
		if result.Error != "" {
			log.Printf("task execution failed kind=%s err=%s", t.Kind, trimTaskErr(result.Error))
		}
		if t.Kind == contracts.TaskSubscriptionFetch || t.Kind == contracts.TaskReleaseQuery {
			code, origin = result.Error, "gate.executeNetworkTask"
		} else if result.Error != "" {
			if candidate := (&contracts.TaskError{Code: result.Error, Origin: origin}); candidate.Validate() == nil {
				code = result.Error
			}
		}
		var detail *contracts.TaskError
		if errors.As(err, &detail) {
			code, origin = detail.Code, detail.Origin
		}
		if t.Kind == contracts.ActionNodeTest {
			if stage, ok := result.Result["stage"].(string); ok {
				switch stage {
				case "prepare", "kernels", "certificates", "ports", "files", "build", "check", "client_build", "client_check", "target", "connect", "download", "start":
					code, origin = "node_test_"+stage+"_failed", "gate.nodeTest"
				}
			}
		}
		if t.Kind == contracts.ActionChainProbe || t.Kind == contracts.ActionOutboundProbe {
			origin = "gate.clientProbe"
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			code = "task_cancelled"
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			code = "task_timeout"
		}
		retryable := contracts.Relocatable(t.Kind) && code != "release_not_found"
		if t.Kind == contracts.TaskReleaseQuery {
			retryable = releaseErrorRetryable(code)
		}
		u.Error = &contracts.TaskError{Code: code, Origin: origin, Retryable: retryable}
	}
	status := "succeeded"
	if u.Error != nil {
		status = "failed"
	}
	stage := contracts.TaskStageRecord{TaskID: t.ID, TraceID: t.TraceID, Kind: t.Kind, Attempt: t.Attempt, Stage: "execute", Started: started, Finished: time.Now().UTC(), Outcome: status, Origin: "gate.executeTask"}
	if u.Error != nil {
		stage.ErrorCode, stage.Origin = u.Error.Code, u.Error.Origin
	}
	stages.mu.Lock()
	records := append(append([]contracts.TaskStageRecord(nil), stages.records...), stage)
	stages.mu.Unlock()
	_ = writeJournal(journal, taskJournal{Kind: t.Kind, Key: t.IdempotencyKey, Status: status, Error: u.Error, Deadline: t.Deadline, Stages: records})
	// Stop and await any in-flight renewal so it cannot race with finalizing/result.
	stopRenew()
	if ctx.Err() == nil && time.Until(t.Deadline) > 2*time.Second {
		if reportProgress("finalizing") == 409 {
			// Lease is already rejected by center; avoid firing a second 409 via /cancelled.
			return
		}
	}
	if ctx.Err() != nil {
		// Only acknowledge explicit center cancellation before the deadline.
		// Deadline expiry is not a cancellation and triggers 409 task_lease_lost
		// if center has not transitioned the task to "cancelling".
		if errors.Is(ctx.Err(), context.Canceled) && time.Now().Before(t.Deadline) {
			ackCtx, ackCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer ackCancel()
			_, _ = a.center.call(ackCtx, "POST", "/agent/tasks/"+t.ID+"/cancelled", renewal, nil)
		}
		return
	}
	if !time.Now().Before(t.Deadline) {
		return
	}
	for attempt := 0; attempt < 3 && ctx.Err() == nil; attempt++ {
		code, e := a.center.call(ctx, "POST", "/agent/tasks/"+t.ID+"/result", u, nil)
		if e == nil || code == 409 {
			return
		}
		sleep(ctx, time.Second)
	}
}

func trimTaskErr(msg string) string {
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

func cpuTaskError(err error) string {
	var detail *contracts.TaskError
	if errors.As(err, &detail) && detail.Code != "" {
		return detail.Code
	}
	text := ""
	if err != nil {
		text = err.Error()
	}
	switch {
	case strings.Contains(text, "cpu_cgroup_permission"):
		return "cpu_cgroup_permission"
	case strings.Contains(text, "cpu_controller_missing"):
		return "cpu_controller_missing"
	case strings.Contains(text, "cpu_cgroup_not_delegated"):
		return "cpu_cgroup_not_delegated"
	case strings.Contains(text, "cpu_cgroup_unavailable"):
		return "cpu_cgroup_unavailable"
	case strings.Contains(text, "cpu_isolated_process_failed"):
		return "cpu_isolated_process_failed"
	default:
		return "task_execution_failed"
	}
}

package center

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
)

type nodeProbeState struct {
	sync.Mutex
	slots   chan struct{}
	targets map[string]time.Time
	jobs    map[int]string
}

type nodeTestResult struct {
	Status          string          `json:"status"`
	Why             string          `json:"why,omitempty"`
	TCP             nodeprobe.Check `json:"tcp"`
	UDP             nodeprobe.Check `json:"udp"`
	At              time.Time       `json:"at"`
	JobID           string          `json:"job_id"`
	TraceID         string          `json:"trace_id"`
	Location        string          `json:"location"` // center / colocated
	ExecutionGateID int             `json:"execution_gate_id,omitempty"`
	External        string          `json:"external"` // passed / failed / unknown
	UserID          int             `json:"user_id,omitempty"`
	LinkID          int             `json:"link_id,omitempty"`
	CredentialID    int             `json:"credential_id,omitempty"`
	Binding         string          `json:"-"`
}

type storedNodeTest struct {
	Result  nodeTestResult `json:"result"`
	Binding string         `json:"binding"`
}

func nodeTestJobID(id int) string { return "node-test:" + itoa(id) }
func nodeTestKey(id int) string   { return "test:node:" + itoa(id) }

func (s *Server) nodeTestJob(id int) (Job, bool) {
	s.nodeProbes.Lock()
	jobID := s.nodeProbes.jobs[id]
	s.nodeProbes.Unlock()
	return s.jobs.Get(jobID)
}

// nodeTestDownload accepts a single bounded download per short-lived grant.
// A fixed path keeps the bearer credential out of proxy access logs.
func (s *Server) nodeTestDownload(c *gin.Context) {
	token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
	if validTraceHex(token, 48) {
		_, found, err := s.Store.KV.GetDel(c.Request.Context(), "node-probe-grant:"+digest(token))
		if err != nil {
			failure(c, 503, "probe_grant_unavailable")
			return
		}
		if found {
			c.Header("Cache-Control", "no-store")
			c.Data(http.StatusOK, "application/octet-stream", nodeprobe.Payload(token))
			return
		}
	}
	s.nodeProbes.Lock()
	until, ok := s.nodeProbes.targets[token]
	delete(s.nodeProbes.targets, token)
	s.nodeProbes.Unlock()
	if !ok || time.Now().After(until) {
		failure(c, 404, "not_found")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/octet-stream", nodeprobe.Payload(token))
}

func (s *Server) probeGrant() (string, func()) {
	token := randomHex(24)
	s.nodeProbes.Lock()
	if s.nodeProbes.targets == nil {
		s.nodeProbes.targets = map[string]time.Time{}
	}
	for key, until := range s.nodeProbes.targets {
		if time.Now().After(until) {
			delete(s.nodeProbes.targets, key)
		}
	}
	s.nodeProbes.targets[token] = time.Now().Add(90 * time.Second)
	s.nodeProbes.Unlock()
	return token, func() { s.nodeProbes.Lock(); delete(s.nodeProbes.targets, token); s.nodeProbes.Unlock() }
}

func (s *Server) issueProbeGrant(ctx context.Context) (string, func(), error) {
	token := randomHex(24)
	key := "node-probe-grant:" + digest(token)
	if err := s.Store.KV.Set(ctx, key, "1", 3*time.Minute); err != nil {
		return "", func() {}, err
	}
	return token, func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = s.Store.KV.Del(cleanup, key)
	}, nil
}

func (s *Server) probeSlots() chan struct{} {
	s.nodeProbes.Lock()
	defer s.nodeProbes.Unlock()
	if s.nodeProbes.slots == nil {
		s.nodeProbes.slots = make(chan struct{}, 1)
	}
	return s.nodeProbes.slots
}

func (s *Server) startDeployedNodeTest(c *gin.Context) {
	n, ok := s.nodeParam(c)
	if !ok {
		return
	}
	if !n.Enabled {
		failDetail(c, 422, "node_test_failed", "节点已停用", nil)
		return
	}
	if isRelayNode(n) {
		failDetail(c, 400, "relay_node_no_public_probe", "中转节点没有公网客户端入口，请通过出口探测从入口 VPS 验证链路", nil)
		return
	}
	var execution struct {
		GateID      int    `json:"gate_id"`
		EdgeEntryID string `json:"edge_entry_id"`
		IncludeEdge bool   `json:"include_edge"`
	}
	if c.Request.ContentLength != 0 && !bindWorker(c, &execution, 4096) {
		return
	}
	if execution.GateID < 0 {
		failure(c, 400, "invalid_gate_id")
		return
	}
	if execution.GateID > 0 {
		g, err := s.Store.Ent.Gate.Get(c.Request.Context(), execution.GateID)
		if err != nil || !gateOnline(g) {
			failure(c, 422, "probe_gate_unavailable")
			return
		}
		kind := contracts.TaskNodeProbe
		if n.Network == "xhttp" {
			kind = contracts.TaskNodeProbeXray
		}
		supported, err := s.gateSupportsTask(c.Request.Context(), g, kind)
		if err != nil {
			failInternal(c, 503, "capabilities_unavailable", err)
			return
		}
		if !supported {
			failure(c, 409, "agent_upgrade_required")
			return
		}
	}
	if execution.EdgeEntryID != "" || execution.IncludeEdge || n.EdgeMode == "edge" {
		s.startEdgeNodeTest(c, n, execution.GateID, execution.EdgeEntryID)
		return
	}
	id, actor, ip := n.ID, c.GetInt("user_id"), c.ClientIP()
	ht, _ := c.Request.Context().Value(httpTraceKey{}).(httpTrace)
	request := c.GetString("request_id")
	gate, err := s.Store.Ent.Gate.Get(c.Request.Context(), n.GateID)
	if err != nil {
		failure(c, 404, "gate_not_found")
		return
	}
	binding, err := s.probeFingerprint(c.Request.Context(), n, gate)
	if err != nil {
		failInternal(c, 503, "probe_unavailable", err)
		return
	}
	s.nodeProbes.Lock()
	if current, ok := s.jobs.Get(s.nodeProbes.jobs[id]); ok && current.Status == jobRunning {
		raw, exists, err := s.Store.KV.Get(c.Request.Context(), pendingNodeProbePrefix+itoa(id))
		var pending pendingNodeProbe
		if err != nil {
			s.nodeProbes.Unlock()
			failInternal(c, 503, "probe_queue_unavailable", err)
			return
		}
		if !exists || json.Unmarshal([]byte(raw), &pending) != nil || pending.Binding == binding {
			s.nodeProbes.Unlock()
			c.JSON(202, gin.H{"job": current})
			return
		}
		// An old task cannot validate the current path. Cancel it before queuing
		// the replacement; fingerprint checks prevent its result overwriting ours.
		if err := s.jobs.Cancel(viewerOf(c), current.ID); err != nil && err != errJobNotRunning {
			s.nodeProbes.Unlock()
			failDetail(c, 409, "probe_busy", "旧配置的实测正在结束，请稍后重试", nil)
			return
		}
	}
	if s.nodeProbes.jobs == nil {
		s.nodeProbes.jobs = map[int]string{}
	}
	jobID := nodeTestJobID(id) + ":" + randomHex(6)
	if ht.ID == "" {
		ht = newHTTPTrace(request)
	}
	queued := pendingNodeProbe{NodeID: id, Actor: actor, Binding: binding, Trace: ht, Deployed: true, ExecutionGateID: execution.GateID}
	queuedJSON, _ := json.Marshal(queued)
	if err := s.Store.KV.Set(c.Request.Context(), pendingNodeProbePrefix+itoa(id), string(queuedJSON), 0); err != nil {
		s.nodeProbes.Unlock()
		failInternal(c, 503, "probe_queue_unavailable", err)
		return
	}
	s.nodeProbes.jobs[id] = jobID
	j := s.jobs.StartWith(jobSpec{ID: jobID, Kind: "action", Title: "实测节点「" + n.Name + "」", Owner: actor, Trace: ht.ID, CancelMsg: "节点测试已取消"},
		func(ctx context.Context, job JobRun) (map[string]any, error) {
			ctx = context.WithValue(ctx, nodeProbeExecutionKey{}, execution.GateID)
			ctx = context.WithValue(withTrace(ctx, request), httpTraceKey{}, ht)
			ctx = context.WithValue(ctx, jobCtxKey{}, &job)
			s.state.RLock()
			defer s.state.RUnlock()
			initial := nodeTestResult{Status: "running", JobID: jobID, TraceID: ht.ID, At: time.Now().UTC(), Binding: binding, TCP: nodeprobe.Check{Status: "unknown"}, UDP: nodeprobe.Check{Status: "unknown"}, External: "unknown"}
			if err := s.storeNodeTest(ctx, id, initial); err != nil {
				return nil, err
			}
			r, err := s.runDeployedNodeTest(ctx, id, actor, job)
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			if err != nil {
				r.Why = safeCheckOutput(err.Error())
			}
			if ctx.Err() != nil {
				r.Status, r.Why, r.External = "unknown", "测试已取消", "unknown"
				r.TCP, r.UDP = nodeprobe.Check{Status: "unknown"}, nodeprobe.Check{Status: "unknown"}
			}
			r.At = time.Now().UTC()
			r.Binding = binding
			if err := s.storeNodeTest(cleanup, id, r); err != nil {
				r.Status, r.Why, r.External = "unknown", "业务配置已变化或结果保存失败，本次结果未知", "unknown"
				r.TCP, r.UDP = nodeprobe.Check{Status: "unknown"}, nodeprobe.Check{Status: "unknown"}
				slog.Error("node test result", "trace", ht.ID, "node", id, "err", redact(err.Error()))
			} else if err := s.clearPendingNodeProbe(cleanup, pendingNodeProbePrefix+itoa(id), string(queuedJSON)); err != nil {
				slog.Error("node test queue receipt", "trace", ht.ID, "node", id, "err", redact(err.Error()))
			}
			if ctx.Err() == nil {
				s.tasks.note("observe-path-probes", s.recordPathProbe(cleanup, n, "", r.Binding, r))
			}
			_, auditErr := s.Store.Ent.Audit.Create().SetActor(actor).SetAction("node.test").SetTarget("node:" + itoa(id)).SetResult(r.Status).SetIP(ip).
				SetDetail(map[string]any{"trace_id": ht.ID, "request_id": request, "job_id": r.JobID, "user_id": r.UserID, "link_id": r.LinkID, "location": r.Location, "execution_gate_id": r.ExecutionGateID, "tcp": r.TCP.Status, "udp": r.UDP.Status}).Save(cleanup)
			if auditErr != nil {
				slog.Error("node test audit", "trace", ht.ID, "node", id, "err", redact(auditErr.Error()))
			}
			slog.Info("node test", "trace", ht.ID, "request", request, "job", r.JobID, "node", id, "user", actor, "status", r.Status, "tcp", r.TCP.Status, "udp", r.UDP.Status, "detail", r.Why)
			if ctx.Err() == nil && (r.Status == "failed" || r.Status == "unknown") {
				_, observeErr := s.enqueueObservation(cleanup, observationInput{Point: "node.test", Resource: "node:" + itoa(id), Text: r.Why + "\n" + r.TCP.Why + "\n" + r.UDP.Why, Origin: "center.startDeployedNodeTest"})
				s.tasks.note("observation-producer", observeErr)
			}
			if ctx.Err() == nil && r.Status == "failed" {
				s.triggerOps(cleanup, n.GateID, "node.test", "节点 "+itoa(id)+" 实测失败："+r.Why)
			}
			s.notifyConsole("gate", itoa(n.GateID))
			body := map[string]any{"test": r}
			if ctx.Err() != nil {
				return map[string]any{"status": 200, "body": body}, ctx.Err()
			}
			if r.Status == "failed" {
				return map[string]any{"status": 200, "body": body}, errors.New("节点实测失败")
			}
			return map[string]any{"status": 200, "body": body}, nil
		})
	s.nodeProbes.Unlock()
	c.JSON(202, gin.H{"job": j})
}

func nodeClient(link string) (contracts.NodeTestClient, error) {
	parsed, err := subscription.ParseLinks([]string{link})
	if err != nil {
		return contracts.NodeTestClient{}, err
	}
	if len(parsed.Nodes) != 1 {
		return contracts.NodeTestClient{}, errors.New("测试客户端无法解析节点链接")
	}
	n := parsed.Nodes[0]
	var settings subscription.Settings
	if err = json.Unmarshal([]byte(n.SettingsJSON), &settings); err != nil {
		return contracts.NodeTestClient{}, err
	}
	if settings.Network == "xhttp" {
		if n.Protocol != "vless" || !settings.TLS || settings.Reality || settings.Flow != "" || settings.AllowInsecure || settings.SPKI != "" || settings.CertificatePin != "" || len(settings.UnsupportedFields) != 0 || settings.PublicKey != "" || settings.ShortID != "" || settings.ServiceName != "" || settings.Obfs != "" || settings.ObfsPassword != "" || settings.CongestionControl != "" || settings.ZeroRTT {
			return contracts.NodeTestClient{}, errors.New("XHTTP 实测不支持此安全参数组合，未忽略任何参数")
		}
		if settings.Path == "" {
			settings.Path = "/"
		}
		if settings.Mode == "" {
			settings.Mode = "auto"
		}
		if settings.Host == "" {
			settings.Host = n.Address
		}
		client := contracts.NodeTestClient{Target: "node-test", XHTTP: &contracts.XHTTPProbeClient{Server: n.Address, Port: n.Port, UUID: n.Username, SNI: settings.SNI, Host: settings.Host, Path: settings.Path, Mode: settings.Mode, Fingerprint: settings.Fingerprint, ALPN: settings.ALPN}}
		return client, client.Validate()
	}
	proxy, err := subout.ClashProxy(link)
	if err != nil {
		return contracts.NodeTestClient{}, err
	}
	return contracts.NodeTestClient{Proxies: []map[string]any{proxy}, Target: proxy["name"].(string)}, nil
}

func (s *Server) nodeTestBinding(ctx context.Context, n *ent.Node, g *ent.Gate, selected *ent.Credential) (string, error) {
	return s.liveNodeViewReader(ctx).nodeTestFingerprint(n, g)
}

var externalProbeSupported = func() bool {
	return runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
}

// Tests replace execution, not credential selection or result invalidation.
var deployedNodeProbe = nodeprobe.Run
var deployedProbeBinary = func(s *Server, ctx context.Context, kernel string) (string, kernelconf.Driver, error) {
	bin, version, err := defaultSubCheckBinary(s, ctx, kernel)
	if err != nil {
		return "", kernelconf.Driver{}, err
	}
	d, _, err := s.drivers(ctx).Select(kernel, version)
	return bin, d, err
}

type nodeProbeExecutionKey struct{}
type nodeProbeEdgeKey struct{}

func (s *Server) runDeployedNodeTest(ctx context.Context, id, actor int, job JobRun) (r nodeTestResult, resultErr error) {
	trace, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	jobID := ""
	if job.e != nil {
		jobID = job.e.job.ID
	}
	r = nodeTestResult{Status: "unknown", JobID: jobID, TraceID: trace.ID, Location: "center", External: "unknown", TCP: nodeprobe.Check{Status: "unknown"}, UDP: nodeprobe.Check{Status: "unknown"}}
	job.StepFor("正在等待其他实测完成", 5*time.Minute)
	queue, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	select {
	case s.probeSlots() <- struct{}{}:
		defer func() { <-s.probeSlots() }()
	case <-queue.Done():
		return r, queue.Err()
	}
	resultErr = s.Store.Lock.Do(queue, "internal-node-probes", func(context.Context) error {
		var err error
		r, err = s.runDeployedNodeTestNow(ctx, id, actor, job)
		return err
	})
	return r, resultErr
}

func (s *Server) runDeployedNodeTestNow(ctx context.Context, id, actor int, job JobRun) (r nodeTestResult, resultErr error) {
	finish := operationStage(ctx, "node.probe.execute", "node_id", id, "actor_id", actor)
	defer func() {
		traceErr := resultErr
		if traceErr == nil && r.Status != "passed" {
			traceErr = errors.New("node probe " + r.Status)
		}
		finish(traceErr)
	}()
	executionCtx := ctx
	ht, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	jobID := ""
	if job.e != nil {
		jobID = job.e.job.ID
	}
	r = nodeTestResult{Status: "unknown", TCP: nodeprobe.Check{Status: "unknown"}, UDP: nodeprobe.Check{Status: "unknown"}, JobID: jobID, TraceID: ht.ID, Location: "center", External: "unknown"}
	executorID, _ := ctx.Value(nodeProbeExecutionKey{}).(int)
	edgeID, _ := ctx.Value(nodeProbeEdgeKey{}).(string)
	if executorID > 0 {
		r.Location = "gate"
		r.ExecutionGateID = executorID
	}
	job.StepFor("正在排队等待节点测试", 5*time.Minute)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	origin := s.centerOrigin(ctx)
	if !strings.HasPrefix(origin, "https://") {
		return r, errors.New("中心尚未记录 HTTPS 公共地址，无法准备下载测试端点")
	}
	job.StepFor("正在读取已部署配置并准备短时内部授权", 5*time.Minute)
	n, err := s.Store.Ent.Node.Get(ctx, id)
	if err != nil {
		return r, err
	}
	g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
	if err != nil {
		return r, err
	}
	if edgeID == "" && executorID == 0 && colocated(g) {
		r.Location = "colocated"
	}
	if !n.Enabled || g.Status != "active" || g.LastSeenAt == nil || time.Since(*g.LastSeenAt) > 90*time.Second {
		return r, errors.New("节点已停用或 VPS 离线／已撤销")
	}
	if edgeID == "" && executorID == 0 && colocated(g) {
		return r, errors.New("中心与这台 VPS 在同一台机器上，无法验证外部连接")
	}
	if executorID == 0 && !externalProbeSupported() {
		return r, errors.New("中心不是 Linux amd64／arm64，无法执行外部实测")
	}
	selected, err := s.probeCredential(ctx, n)
	if err != nil {
		return r, err
	}
	r.CredentialID = selected.ID
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		g, err = s.Store.Ent.Gate.Get(ctx, n.GateID)
		if err != nil {
			return r, err
		}
		if g.FailedRevision >= g.ConfigRevision && g.FailedRevision > 0 {
			return r, errors.New("VPS 配置应用失败：" + g.LastError)
		}
		if g.AppliedRevision >= g.ConfigRevision {
			break
		}
		job.StepFor("正在等待 VPS 应用配置", 5*time.Minute)
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-ticker.C:
		}
	}
	n, err = s.Store.Ent.Node.Get(ctx, id)
	if err != nil {
		return r, err
	}
	if !n.Enabled || g.KernelsRunning[n.Kernel] == "" {
		return r, errors.New("节点已停用或服务端内核尚未运行")
	}
	r.Binding, err = s.nodeTestBinding(ctx, n, g, selected)
	if err != nil {
		return r, err
	}
	var cert *ent.Certificate
	if n.CertID != nil {
		cert, err = s.Store.Ent.Certificate.Get(ctx, *n.CertID)
		if err != nil {
			return r, err
		}
	}
	var edge *contracts.EdgePoolEntry
	if edgeID != "" {
		pool, err := s.nodeEdgePool(ctx, n)
		if err != nil {
			return r, err
		}
		entry, ok := edgeEntry(pool, edgeID)
		if !ok {
			return r, errors.New("优选入口不存在或已变更")
		}
		if ip := net.ParseIP(entry.Addr); ip != nil {
			if !publicAddr(ip) {
				return r, errors.New("优选入口不使用公网地址")
			}
		} else {
			resolved := resolveHost(ctx, entry.Addr)
			if ip := net.ParseIP(resolved); ip == nil || !publicAddr(ip) {
				return r, errors.New("优选入口域名没有解析到公网地址")
			}
			entry.Addr = resolved
		}
		edge = &entry
	}
	link, err := shareLink(n, nodeEdgeDial(n, g, edge), selected, "node-test", cert)
	if err != nil {
		return r, err
	}
	client, err := nodeClient(link)
	if err != nil {
		return r, err
	}
	var bin string
	var driver kernelconf.Driver
	if executorID == 0 {
		bin, driver, err = deployedProbeBinary(s, ctx, client.Kernel())
		if err != nil {
			return r, err
		}
	}
	token, revoke, err := s.issueProbeGrant(executionCtx)
	if err != nil {
		return r, err
	}
	defer revoke()
	// 等待配置的 ctx 到这里结束。出口查询必须用还活着的 executionCtx，
	// 取消后的查询失败会被当成「未知」，于是照常发 UDP，把「出口不支持」测成超时。
	cancel()
	udp := n.Protocol != "http" && n.Protocol != "shadowtls"
	if supported, known := s.nodeUDP(executionCtx, n); known && !supported {
		udp = false
	}
	var res nodeprobe.Result
	var probeErr error
	probeTarget := strings.TrimRight(origin, "/") + "/api/v1/node-test/download"
	if executorID > 0 {
		executor, e := s.Store.Ent.Gate.Get(executionCtx, executorID)
		if e != nil {
			return r, e
		}
		kind := contracts.TaskNodeProbe
		if client.XHTTP != nil {
			kind = contracts.TaskNodeProbeXray
		}
		supported, e := s.gateSupportsTask(executionCtx, executor, kind)
		if e != nil {
			return r, e
		}
		if !supported {
			return r, errors.New("指定 VPS 不支持此实测能力，请升级 Gate")
		}
		kernels, drivers, e := s.gateKernels(executionCtx, executor, map[string]bool{client.Kernel(): true})
		if e != nil {
			return r, e
		}
		request := contracts.NodeProbeTask{Client: client, UDP: udp, Credentials: contracts.FetchSecrets{URL: probeTarget, Authorization: token}, Kernels: kernels, Drivers: drivers}
		job.StepFor("正在指定 VPS 上实测已部署节点", 2*time.Minute)
		raw, _, e := s.dispatchWorkerTask(executionCtx, kind, request, contracts.TaskRequirements{TargetGateID: executorID}, []int{executorID})
		if e != nil {
			return r, e
		}
		if e = contracts.DecodeStrict(raw, &res, 64<<10); e != nil {
			return r, e
		}
		res.TCP.Why, res.UDP.Why = probeReasonText(res.TCP.Why), probeReasonText(res.UDP.Why)
	} else {
		res, probeErr = deployedNodeProbe(executionCtx, nodeprobe.Options{Binary: bin, Run: driver.Run, Check: driver.Check, Client: client, UDP: udp, Target: probeTarget, Token: token, Traceparent: ht.parent(), Step: func(step string) { job.StepFor(step, 60*time.Second) }})
	}
	r.TCP, r.UDP = res.TCP, res.UDP
	if supported, known := s.nodeUDP(executionCtx, n); known && !supported {
		r.UDP = nodeprobe.Check{Status: "not_applicable", Why: "出口不支持"}
	}
	clean := func(msg string) string {
		for _, secret := range []string{selected.UUID, selected.Password, token, nodeSetting(n.Settings, "ss_password")} {
			if secret != "" {
				msg = strings.ReplaceAll(msg, secret, "[redacted]")
			}
		}
		return safeCheckOutput(msg)
	}
	r.TCP.Why, r.UDP.Why = clean(r.TCP.Why), clean(r.UDP.Why)
	switch {
	case r.TCP.Status == "failed" || r.UDP.Status == "failed":
		r.Status = "failed"
		var reasons []string
		for _, check := range []nodeprobe.Check{r.TCP, r.UDP} {
			if check.Status == "failed" && check.Why != "" {
				reasons = append(reasons, check.Why)
			}
		}
		r.Why = strings.Join(reasons, "；")
		if probeErr != nil && clean(probeErr.Error()) != "" {
			r.Why += "；" + clean(probeErr.Error())
		}
	case r.TCP.Status == "passed" && (r.UDP.Status == "passed" || r.UDP.Status == "not_applicable"):
		r.Status = "passed"
	default:
		if probeErr != nil {
			r.Why = clean(probeErr.Error())
		}
	}
	if r.Location != "colocated" && (executorID != g.ID || edgeID != "") {
		r.External = r.Status
	}
	if executorID == g.ID && edgeID == "" {
		r.Why = "在节点所在 VPS 上实测，外部可达性未知。" + r.Why
	}
	return r, nil
}

func (s *Server) storeNodeTest(ctx context.Context, id int, r nodeTestResult) error {
	s.nodeProbes.Lock()
	defer s.nodeProbes.Unlock()
	n, err := s.Store.Ent.Node.Get(ctx, id)
	if err != nil {
		return err
	}
	if r.Binding == "" {
		b, err := json.Marshal(storedNodeTest{Result: r})
		if err != nil {
			return err
		}
		return s.Store.KV.Set(ctx, nodeTestKey(id), string(b), 24*time.Hour)
	}
	g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
	if err != nil {
		return err
	}
	binding, err := s.nodeTestBinding(ctx, n, g, nil)
	if err != nil {
		return err
	}
	if binding != r.Binding {
		return errors.New("节点配置已变化")
	}
	b, err := json.Marshal(storedNodeTest{Result: r, Binding: r.Binding})
	if err != nil {
		return err
	}
	return s.Store.KV.Set(ctx, nodeTestKey(id), string(b), 24*time.Hour)
}

func (s *Server) loadNodeTest(ctx context.Context, n *ent.Node) *nodeTestResult {
	return s.liveNodeViewReader(ctx).loadNodeTest(n)
}

func (r nodeViewReader) loadNodeTest(n *ent.Node) *nodeTestResult {
	if job, ok := r.server.nodeTestJob(n.ID); ok && job.Status == jobRunning {
		return &nodeTestResult{Status: "running", Why: job.Step, At: job.Started, JobID: job.ID, TraceID: job.Trace, TCP: nodeprobe.Check{Status: "unknown"}, UDP: nodeprobe.Check{Status: "unknown"}, External: "unknown"}
	}
	raw, ok := r.readKV(nodeTestKey(n.ID))
	var stored storedNodeTest
	if !ok || json.Unmarshal([]byte(raw), &stored) != nil {
		return nil
	}
	result := stored.Result
	if result.Status == "running" {
		result.Status, result.Why = "unknown", "中心重启过或任务记录已丢失，请重新测试"
	}
	if stored.Binding == "" {
		return &result
	}
	g, err := r.gate(n.GateID)
	if err != nil {
		return nil
	}
	binding, err := r.nodeTestFingerprint(n, g)
	if err == nil && binding != stored.Binding {
		err = errors.New("节点配置已变化")
	}

	if err != nil {
		result.Status, result.Why, result.External = "unknown", "业务配置已变化，上次实测结果已失效", "unknown"
		result.TCP, result.UDP = nodeprobe.Check{Status: "unknown"}, nodeprobe.Check{Status: "unknown"}
	}
	return &result
}

func (r nodeViewReader) nodeTestFingerprint(n *ent.Node, g *ent.Gate) (string, error) {
	if !n.Enabled || g.Status != "active" {
		return "", errors.New("节点已停用或 VPS 已撤销")
	}
	return r.probeFingerprint(n, g)
}

func nodeEdgeTestKey(id int, entryID string) string {
	return nodeTestKey(id) + ":edge:" + entryID
}

func edgeTestBinding(n *ent.Node, e contracts.EdgePoolEntry, base string) string {
	return version([]any{base, n.EdgeMode, n.EdgePoolID, nodeSetting(n.Settings, "cdn_host"), e.ID, e.Addr, e.Enabled})
}

func (s *Server) loadEdgeNodeTest(ctx context.Context, n *ent.Node, e contracts.EdgePoolEntry) *nodeTestResult {
	return s.liveNodeViewReader(ctx).loadEdgeNodeTest(n, e)
}

func (r nodeViewReader) loadEdgeNodeTest(n *ent.Node, e contracts.EdgePoolEntry) *nodeTestResult {
	raw, ok := r.readKV(nodeEdgeTestKey(n.ID, e.ID))
	var stored storedNodeTest
	if !ok || json.Unmarshal([]byte(raw), &stored) != nil {
		return nil
	}
	g, err := r.gate(n.GateID)
	if err != nil {
		return nil
	}
	base, err := r.nodeTestFingerprint(n, g)
	if err != nil || stored.Binding != edgeTestBinding(n, e, base) {
		return nil
	}
	return &stored.Result
}

func (s *Server) saveEdgeNodeTest(ctx context.Context, n *ent.Node, e contracts.EdgePoolEntry, r nodeTestResult) error {
	current, err := s.Store.Ent.Node.Get(ctx, n.ID)
	if err != nil {
		return err
	}
	p, err := s.nodeEdgePool(ctx, current)
	if err != nil {
		return err
	}
	currentEntry, ok := edgeEntry(p, e.ID)
	if !ok || edgeTestBinding(current, currentEntry, r.Binding) != edgeTestBinding(n, e, r.Binding) {
		return errors.New("优选入口已变更")
	}
	g, err := s.Store.Ent.Gate.Get(ctx, current.GateID)
	if err != nil {
		return err
	}
	base, err := s.nodeTestBinding(ctx, current, g, nil)
	if err != nil {
		return err
	}
	if base != r.Binding {
		return errors.New("节点配置已变化")
	}
	raw, err := json.Marshal(storedNodeTest{Result: r, Binding: edgeTestBinding(n, e, base)})
	if err != nil {
		return err
	}
	return s.Store.KV.Set(ctx, nodeEdgeTestKey(n.ID, e.ID), string(raw), 24*time.Hour)
}

func (s *Server) probeEdgeEntry(ctx context.Context, n *ent.Node, e contracts.EdgePoolEntry, actor int, job JobRun) (nodeTestResult, error) {
	probeCtx := context.WithValue(ctx, nodeProbeEdgeKey{}, e.ID)
	r, err := s.runDeployedNodeTest(probeCtx, n.ID, actor, job)
	if err != nil {
		r.Why = safeCheckOutput(err.Error())
		if r.Status != "failed" {
			r.Status = "unknown"
			r.External = "unknown"
		}
	}
	r.At = time.Now().UTC()
	if r.Binding != "" {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		saveErr := s.saveEdgeNodeTest(cleanup, n, e, r)
		if saveErr == nil && ctx.Err() == nil && e.Enabled {
			s.tasks.note("observe-path-probes", s.recordPathProbe(cleanup, n, e.ID, edgeTestBinding(n, e, r.Binding), r))
		}
		cancel()
		if saveErr != nil {
			r.Status, r.Why, r.External = "unknown", "节点配置已变化或结果保存失败", "unknown"
			err = errors.Join(err, saveErr)
		}
	}
	return r, err
}

func (s *Server) startEdgeNodeTest(c *gin.Context, n *ent.Node, executor int, selected string) {
	ctx := c.Request.Context()
	pool, err := s.nodeEdgePool(ctx, n)
	if err != nil {
		failInternal(c, 503, "probe_unavailable", err)
		return
	}
	if pool == nil {
		if selected == "" {
			failure(c, 422, "edge_pool_required")
		} else {
			failure(c, 422, "edge_entry_unavailable")
		}
		return
	}
	entries := []contracts.EdgePoolEntry{}
	for _, e := range pool.Entries {
		if selected == "" && e.Enabled || selected != "" && e.ID == selected {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		failure(c, 422, "edge_entry_unavailable")
		return
	}
	direct := selected == "" && n.EdgeMode != "edge"
	actor := c.GetInt("user_id")
	ht, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	if ht.ID == "" {
		ht = newHTTPTrace(c.GetString("request_id"))
	}
	s.nodeProbes.Lock()
	if s.nodeProbes.jobs == nil {
		s.nodeProbes.jobs = map[int]string{}
	}
	if current, ok := s.jobs.Get(s.nodeProbes.jobs[n.ID]); ok && current.Status == jobRunning {
		s.nodeProbes.Unlock()
		c.JSON(202, gin.H{"job": current})
		return
	}
	jobID := nodeTestJobID(n.ID) + ":" + randomHex(6)
	s.nodeProbes.jobs[n.ID] = jobID
	j := s.jobs.StartWith(jobSpec{ID: jobID, Kind: "action", Title: "实测节点「" + n.Name + "」", Owner: actor, Trace: ht.ID, CancelMsg: "节点测试已取消"}, func(ctx context.Context, job JobRun) (map[string]any, error) {
		ctx = context.WithValue(ctx, nodeProbeExecutionKey{}, executor)
		ctx = context.WithValue(withTrace(ctx, ht.ID), httpTraceKey{}, ht)
		ctx = context.WithValue(ctx, jobCtxKey{}, &job)
		s.state.RLock()
		defer s.state.RUnlock()
		results := map[string]nodeTestResult{}
		body := map[string]any{"edge_results": results, "primary_path": "edge"}
		var outcome error
		run := func(ctx context.Context) nodeTestResult {
			r, err := s.runDeployedNodeTest(ctx, n.ID, actor, job)
			if err != nil {
				r.Why = safeCheckOutput(err.Error())
				outcome = errors.Join(outcome, err)
			}
			r.At = time.Now().UTC()
			return r
		}
		if direct {
			body["primary_path"] = "direct"
			r := run(ctx)
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			if err := s.storeNodeTest(cleanup, n.ID, r); err != nil {
				outcome = errors.Join(outcome, err)
			} else if ctx.Err() == nil {
				s.tasks.note("observe-path-probes", s.recordPathProbe(cleanup, n, "", r.Binding, r))
			}
			cancel()
			body["test"] = r
		} else {
			body["test"] = nodeTestResult{Status: "unknown", External: "unknown", Why: "本次仅实测优选入口，直连状态见节点详情"}
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				break
			}
			r, err := s.probeEdgeEntry(ctx, n, e, actor, job)
			if err != nil {
				outcome = errors.Join(outcome, err)
			}
			if r.Status == "failed" {
				outcome = errors.Join(outcome, errors.New("优选入口实测失败"))
			}
			results[e.ID] = r
		}
		s.notifyConsole("gate", itoa(n.GateID))
		return map[string]any{"status": 200, "body": body}, errors.Join(outcome, ctx.Err())
	})
	s.nodeProbes.Unlock()
	c.JSON(202, gin.H{"job": j})
}

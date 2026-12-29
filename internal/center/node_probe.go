package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgeprobesample"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
)

type nodeProbeBypassCooldownKey struct{}

var (
	errEdgeRoutePending  = errors.New("edge_route_pending")
	errEdgeProbeCooldown = errors.New("edge_probe_cooldown")

	edgeProbeHTTPStatusRE = regexp.MustCompile(`(?i)(?:http|status)[^0-9]{0,8}([1-5][0-9]{2})`)
)

func withEdgeProbeBypassCooldown(ctx context.Context) context.Context {
	return context.WithValue(ctx, nodeProbeBypassCooldownKey{}, true)
}

func edgeCandidateProbeCooldownKey(nodeID int, candCode string) string {
	return fmt.Sprintf("edge-probe-cd:%d:%s", nodeID, strings.ToLower(strings.TrimSpace(candCode)))
}

type nodeProbeState struct {
	sync.Mutex
	slots   chan struct{}
	targets map[string]time.Time
	jobs    map[int]string
}

type nodeTestResult struct {
	Status          string          `json:"status"`
	Stage           string          `json:"stage,omitempty"`
	Why             string          `json:"why,omitempty"`
	TCP             nodeprobe.Check `json:"tcp"`
	UDP             nodeprobe.Check `json:"udp"`
	At              time.Time       `json:"at"`
	JobID           string          `json:"job_id"`
	TraceID         string          `json:"trace_id"`
	Location        string          `json:"location"` // center / colocated
	ExecutionGateID int             `json:"execution_gate_id,omitempty"`
	External        string          `json:"external"` // passed / failed / unknown
	ProbeBps        *float64        `json:"probe_bps,omitempty"`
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
		GateID        int    `json:"gate_id"`
		CandidateCode string `json:"candidate_code"`
		IncludeEdge   bool   `json:"include_edge"`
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
	if execution.CandidateCode != "" || execution.IncludeEdge || !nodeHasEffectiveDirectRoute(n) {
		s.startEdgeNodeTest(c, n, execution.GateID, execution.CandidateCode)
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
		if !exists {
			s.nodeProbes.Unlock()
			c.JSON(202, gin.H{"job": current})
			return
		}
		if err := json.Unmarshal([]byte(raw), &pending); err != nil {
			s.nodeProbes.Unlock()
			failInternal(c, 503, "probe_queue_unavailable", fmt.Errorf("解析待执行节点探测任务失败: %w", err))
			return
		}
		if pending.Binding == binding {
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
	queuedJSON, err := json.Marshal(queued)
	if err != nil {
		s.nodeProbes.Unlock()
		failInternal(c, 500, "encode_failed", err)
		return
	}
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
				s.tasks.note("node-probe-history", s.recordNodeProbeHistory(cleanup, n, r))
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

type preparedNodeProbe struct {
	Client   contracts.NodeTestClient
	Selected *ent.Credential
	Binding  string
	UDP      bool
}

// prepareNodeProbeClient 统一校验节点、Gate、配置收敛并构造用于单次探测与并发压测的客户端配置。
func (s *Server) prepareNodeProbeClient(ctx context.Context, n *ent.Node, g *ent.Gate, candCode string) (preparedNodeProbe, error) {
	var out preparedNodeProbe
	if n == nil || g == nil {
		return out, errors.New("节点或 VPS 不可用")
	}
	if !n.Enabled || g.Status != gate.StatusActive || g.LastSeenAt == nil || time.Since(*g.LastSeenAt) > gateOnlineTTL {
		return out, errors.New("节点已停用或 VPS 离线／已撤销")
	}
	if g.FailedRevision >= g.ConfigRevision && g.FailedRevision > 0 {
		return out, errors.New("VPS 配置应用失败：" + g.LastError)
	}
	if g.AppliedRevision < g.ConfigRevision {
		return out, errors.New("VPS 尚未应用最新配置，请稍后重试")
	}
	if g.KernelsRunning[n.Kernel] == "" {
		return out, errors.New("节点已停用或服务端内核尚未运行")
	}
	selected, err := s.probeCredential(ctx, n)
	if err != nil {
		return out, err
	}
	out.Selected = selected
	out.Binding, err = s.nodeTestBinding(ctx, n, g, selected)
	if err != nil {
		return out, err
	}
	var cert *ent.Certificate
	if n.CertID != nil {
		cert, err = s.Store.Ent.Certificate.Get(ctx, *n.CertID)
		if err != nil {
			return out, err
		}
	}
	var cand *ent.EdgeCandidate
	if candCode != "" {
		pool, err := s.nodeEdgePool(ctx, n)
		if err != nil {
			return out, err
		}
		if pool == nil {
			return out, errors.New("节点未关联优选入口池")
		}
		entry, err := s.Store.Ent.EdgeCandidate.Query().
			Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ(candCode)).
			Only(ctx)
		if err != nil {
			return out, errors.New("优选候选不存在或已变更")
		}
		dialCand := *entry
		if ip := net.ParseIP(dialCand.Addr); ip != nil {
			if !publicAddr(ip) {
				return out, errors.New("优选候选不使用公网地址")
			}
		} else {
			resolved := s.resolveHost(ctx, dialCand.Addr)
			if ip := net.ParseIP(resolved); ip == nil || !publicAddr(ip) {
				return out, errors.New("优选候选域名没有解析到公网地址")
			}
			dialCand.Addr = resolved
		}
		cand = &dialCand
	}
	var salt string
	linkTag := ""
	if cand != nil {
		salt, err = s.Store.EnsureEdgeRouteSalt(ctx)
		if err != nil {
			return out, err
		}
		linkTag = contracts.EdgeInternalProbeLinkTag
	}
	dial, err := nodeEdgeDialWithSalt(salt, n, g, cand, linkTag)
	if err != nil {
		return out, err
	}
	link, err := shareLink(n, dial, selected, "node-test", cert)
	if err != nil {
		return out, err
	}
	client, err := nodeClient(link)
	if err != nil {
		return out, err
	}
	out.Client = client
	out.UDP = n.Protocol != "http" && n.Protocol != "shadowtls"
	if supported, known := s.nodeUDP(ctx, n); known && !supported {
		out.UDP = false
	}
	return out, nil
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
	candCode, _ := ctx.Value(nodeProbeEdgeKey{}).(string)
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
	if candCode == "" && executorID == 0 && colocated(g) {
		r.Location = "colocated"
	}
	if !n.Enabled || g.Status != gate.StatusActive || g.LastSeenAt == nil || time.Since(*g.LastSeenAt) > gateOnlineTTL {
		return r, errors.New("节点已停用或 VPS 离线／已撤销")
	}
	if candCode == "" && executorID == 0 && colocated(g) {
		return r, errors.New("中心与这台 VPS 在同一台机器上，无法验证外部连接")
	}
	if executorID == 0 && !s.externalProbeSupportedFn()() {
		return r, errors.New("中心不是 Linux amd64／arm64，无法执行外部实测")
	}
	selected, err := s.probeCredential(ctx, n)
	if err != nil {
		return r, err
	}
	r.CredentialID = selected.ID
	waitInterval := time.Second
	waitTimeout := 5 * time.Minute
	if candCode != "" {
		waitInterval = s.edgeRouteApplyPollIntervalDuration()
		waitTimeout = s.edgeRouteApplyWaitTimeoutDuration()
	}
	targetRev := g.ConfigRevision
	waitCtx, waitCancel := context.WithTimeout(ctx, waitTimeout)
	ticker := time.NewTicker(waitInterval)
	for {
		g, err = s.Store.Ent.Gate.Get(waitCtx, n.GateID)
		if err != nil {
			ticker.Stop()
			waitCancel()
			if candCode != "" && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				r.Status, r.External, r.Stage, r.Why = "unknown", "unknown", "route_pending", "VPS 尚未应用最新优选路由，请稍后重试"
				return r, errEdgeRoutePending
			}
			return r, err
		}
		if g.FailedRevision >= g.ConfigRevision && g.FailedRevision > 0 {
			ticker.Stop()
			waitCancel()
			return r, errors.New("VPS 配置应用失败：" + g.LastError)
		}
		checkTarget := g.ConfigRevision
		if candCode != "" && targetRev > checkTarget {
			checkTarget = targetRev
		}
		if g.AppliedRevision >= checkTarget {
			ticker.Stop()
			waitCancel()
			break
		}
		job.StepFor("正在等待 VPS 应用配置", 5*time.Minute)
		select {
		case <-waitCtx.Done():
			ticker.Stop()
			waitCancel()
			if candCode != "" && errors.Is(waitCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
				r.Status, r.External, r.Stage, r.Why = "unknown", "unknown", "route_pending", "VPS 尚未应用最新优选路由，请稍后重试"
				return r, errEdgeRoutePending
			}
			return r, waitCtx.Err()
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
	var cand *ent.EdgeCandidate
	if candCode != "" {
		pool, err := s.nodeEdgePool(ctx, n)
		if err != nil {
			return r, err
		}
		if pool == nil {
			return r, errors.New("节点未关联优选入口池")
		}
		entry, err := s.Store.Ent.EdgeCandidate.Query().
			Where(edgecandidate.PoolIDEQ(pool.ID), edgecandidate.CodeEQ(candCode)).
			Only(ctx)
		if err != nil {
			return r, errors.New("优选候选不存在或已变更")
		}
		dialCand := *entry
		if ip := net.ParseIP(dialCand.Addr); ip != nil {
			if !publicAddr(ip) {
				return r, errors.New("优选候选不使用公网地址")
			}
		} else {
			resolved := s.resolveHost(ctx, dialCand.Addr)
			if ip := net.ParseIP(resolved); ip == nil || !publicAddr(ip) {
				return r, errors.New("优选候选域名没有解析到公网地址")
			}
			dialCand.Addr = resolved
		}
		cand = &dialCand
	}
	var salt string
	linkTag := ""
	if cand != nil {
		var err error
		salt, err = s.Store.EnsureEdgeRouteSalt(ctx)
		if err != nil {
			return r, err
		}
		linkTag = contracts.EdgeInternalProbeLinkTag
	}
	dial, err := nodeEdgeDialWithSalt(salt, n, g, cand, linkTag)
	if err != nil {
		return r, err
	}
	link, err := shareLink(n, dial, selected, "node-test", cert)
	if err != nil {
		return r, err
	}
	client, err := nodeClient(link)
	if err != nil {
		return r, err
	}
	var bin, kernelVersion string
	var driver kernelconf.Driver
	if executorID == 0 {
		bin, kernelVersion, driver, err = s.deployedProbeBinaryFn()(s, ctx, client.Kernel())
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
		res, probeErr = s.deployedNodeProbeFn()(executionCtx, nodeprobe.Options{Binary: bin, KernelVersion: kernelVersion, Run: driver.Run, Check: driver.Check, Client: client, UDP: udp, Target: probeTarget, Token: token, Traceparent: ht.parent(), Step: func(step string) { job.StepFor(step, 60*time.Second) }})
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
	if r.Location != "colocated" && (executorID != g.ID || candCode != "") {
		r.External = r.Status
	}
	if executorID == g.ID && candCode == "" {
		r.Why = "在节点所在 VPS 上实测，外部可达性未知。" + r.Why
	}
	r.Stage, _, _, _, _, _ = classifyProbeSampleOutcome(r, probeErr)
	_, _, r.ProbeBps, _, _ = candidateProbeView(&r)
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
	raw, ok, err := r.readKV(nodeTestKey(n.ID))
	if err != nil {
		slog.ErrorContext(r.ctx, "loadNodeTest kv read failed", "node_id", n.ID, "err", sanitizeReasonError(err))
		return nil
	}
	if !ok {
		return nil
	}
	var stored storedNodeTest
	if err = json.Unmarshal([]byte(raw), &stored); err != nil { // json-err-tolerated: treat corrupt cached node test result as absent
		slog.ErrorContext(r.ctx, "loadNodeTest decode failed", "node_id", n.ID, "err", sanitizeReasonError(err))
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
	if !n.Enabled || g.Status != gate.StatusActive {
		return "", errors.New("节点已停用或 VPS 已撤销")
	}
	return r.probeFingerprint(n, g)
}

func nodeEdgeTestKey(id int, candCode string) string {
	return nodeTestKey(id) + ":edge:" + candCode
}

func edgeTestBinding(n *ent.Node, c *ent.EdgeCandidate, base string) string {
	return version([]any{base, n.EdgeMode, n.EdgePoolID, nodeSetting(n.Settings, "cdn_host"), c.Code, c.Addr, c.Port, c.State})
}

func (s *Server) loadCandidateNodeTest(ctx context.Context, n *ent.Node, c *ent.EdgeCandidate) *nodeTestResult {
	return s.liveNodeViewReader(ctx).loadCandidateNodeTest(n, c)
}

func (r nodeViewReader) loadCandidateNodeTest(n *ent.Node, c *ent.EdgeCandidate) *nodeTestResult {
	if c == nil {
		return nil
	}
	raw, ok, err := r.readKV(nodeEdgeTestKey(n.ID, c.Code))
	if err != nil {
		slog.ErrorContext(r.ctx, "loadCandidateNodeTest kv read failed", "node_id", n.ID, "candidate", c.Code, "err", sanitizeReasonError(err))
		return nil
	}
	if !ok {
		return nil
	}
	return candidateNodeTestFrom(n, c, r.candidateTestBase(n), raw)
}

// candidateTestBase 是节点实测指纹；读不到 Gate 或算不出指纹时为空，此时任何候选实测都不可信。
func (r nodeViewReader) candidateTestBase(n *ent.Node) string {
	g, err := r.gate(n.GateID)
	if err != nil {
		return ""
	}
	base, err := r.nodeTestFingerprint(n, g)
	if err != nil {
		return ""
	}
	return base
}

// candidateNodeTestFrom 解出 KV 里存的候选实测，绑定与当前节点、候选不一致（配置已变）时丢弃。
func candidateNodeTestFrom(n *ent.Node, c *ent.EdgeCandidate, base, raw string) *nodeTestResult {
	var stored storedNodeTest
	if base == "" || raw == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil { // json-err-tolerated: treat corrupt cached candidate test result as absent
		slog.Error("candidateNodeTestFrom decode failed", "node_id", n.ID, "candidate", c.Code, "err", sanitizeReasonError(err))
		return nil
	}
	if stored.Binding != edgeTestBinding(n, c, base) {
		return nil
	}
	_, _, stored.Result.ProbeBps, _, _ = candidateProbeView(&stored.Result)
	return &stored.Result
}

func (s *Server) saveCandidateNodeTest(ctx context.Context, n *ent.Node, c *ent.EdgeCandidate, r nodeTestResult) error {
	current, err := s.Store.Ent.Node.Get(ctx, n.ID)
	if err != nil {
		return err
	}
	p, err := s.nodeEdgePool(ctx, current)
	if err != nil || p == nil {
		return errors.New("优选入口池已变更")
	}
	currentCand, err := s.Store.Ent.EdgeCandidate.Query().
		Where(edgecandidate.PoolIDEQ(p.ID), edgecandidate.CodeEQ(c.Code)).
		Only(ctx)
	if err != nil || edgeTestBinding(current, currentCand, r.Binding) != edgeTestBinding(n, c, r.Binding) {
		return errors.New("优选候选已变更")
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
	_, _, r.ProbeBps, _, _ = candidateProbeView(&r)
	raw, err := json.Marshal(storedNodeTest{Result: r, Binding: edgeTestBinding(n, c, base)})
	if err != nil {
		return err
	}
	return s.Store.KV.Set(ctx, nodeEdgeTestKey(n.ID, c.Code), string(raw), 24*time.Hour)
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	out := make([]rune, 0, max)
	for _, r := range s {
		if len(out) >= max {
			break
		}
		out = append(out, r)
	}
	return string(out)
}

func classifyProbeSampleOutcome(r nodeTestResult, probeErr error) (stage string, httpStatus int, bytesCount, durationMS int64, ok bool, why string) {
	ok = r.Status == "passed"
	bytesCount = r.TCP.Bytes
	if bytesCount <= 0 && r.UDP.Bytes > 0 {
		bytesCount = r.UDP.Bytes
	}
	durationMS = r.TCP.LatencyMS
	if durationMS <= 0 && r.UDP.LatencyMS > 0 {
		durationMS = r.UDP.LatencyMS
	}
	why = truncateRunes(safeCheckOutput(r.Why), 255)
	combined := r.TCP.Why + " " + r.Why
	if probeErr != nil {
		combined += " " + probeErr.Error()
		var nf nodeprobe.Failure
		if errors.As(probeErr, &nf) && nf.Stage != "" {
			stage = nf.Stage
		}
	}
	if stage == "" {
		stage = strings.TrimSpace(r.Stage)
	}
	if m := edgeProbeHTTPStatusRE.FindStringSubmatch(combined); len(m) == 2 {
		if code, err := strconv.Atoi(m[1]); err == nil && code >= 100 && code <= 599 {
			httpStatus = code
		}
	}
	if ok {
		if stage == "" {
			stage = "ok"
		}
		if httpStatus == 0 {
			httpStatus = 200
		}
		return stage, httpStatus, bytesCount, durationMS, true, why
	}
	if httpStatus > 0 && stage == "" {
		stage = "http"
	}
	if stage == "" {
		lower := strings.ToLower(combined)
		switch {
		case strings.Contains(lower, "tls") || strings.Contains(lower, "x509") || strings.Contains(lower, "certificate"):
			stage = "tls"
		case strings.Contains(lower, "ws") || strings.Contains(lower, "websocket") || strings.Contains(lower, "http"):
			stage = "http"
		case strings.Contains(lower, "dial") || strings.Contains(lower, "timeout") || strings.Contains(lower, "refused"):
			stage = "dial"
		case r.UDP.Status == "failed" && r.TCP.Status == "passed":
			stage = "udp"
		default:
			stage = "probe"
		}
	}
	return stage, httpStatus, bytesCount, durationMS, false, why
}

func (s *Server) recordNodeProbeHistory(ctx context.Context, n *ent.Node, r nodeTestResult) error {
	if s == nil || s.Store == nil || s.Store.Ent == nil || n == nil || n.GateID <= 0 {
		return nil
	}
	if r.Status != "passed" && r.Status != "failed" && r.Status != "unknown" {
		return nil
	}
	at := r.At.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	create := s.Store.Ent.NodeProbeHistory.Create().
		SetGateID(n.GateID).
		SetNodeID(n.ID).
		SetNodeName(n.Name).
		SetAt(at).
		SetStatus(r.Status).
		SetUDPStatus(r.UDP.Status).
		SetLocation(r.Location).
		SetWhy(truncateRunes(safeCheckOutput(r.Why), 500))
	if r.TCP.LatencyMS > 0 || r.TCP.Status == "passed" {
		create.SetTCPMs(float64(r.TCP.LatencyMS))
	}
	probeBps := r.ProbeBps
	if probeBps == nil {
		_, _, probeBps, _, _ = candidateProbeView(&r)
	}
	if probeBps != nil && *probeBps > 0 {
		create.SetProbeBps(*probeBps)
	}
	if r.ExecutionGateID > 0 {
		create.SetExecutionGateID(r.ExecutionGateID)
	}
	return create.Exec(ctx)
}

func (s *Server) recordEdgeProbeSample(ctx context.Context, n *ent.Node, c *ent.EdgeCandidate, r nodeTestResult, probeErr error) error {
	if s == nil || s.Store == nil || s.Store.Ent == nil || n == nil || c == nil {
		return nil
	}
	stage, httpStatus, bytesCount, durationMS, ok, why := classifyProbeSampleOutcome(r, probeErr)
	vantage := edgeprobesample.VantageCenter
	execBucketID := ""
	if r.ExecutionGateID > 0 {
		execGate, err := s.Store.Ent.Gate.Get(ctx, r.ExecutionGateID)
		if err == nil {
			if execGate.Role == gate.RoleScout {
				vantage = edgeprobesample.VantageLocalScout
			} else {
				vantage = edgeprobesample.VantageOverseasGate
			}
			if b := s.lookupBucketInMemory(execGate.PublicHost); b != "" && b != netbucket.BucketUnknown {
				execBucketID = b
			}
		} else {
			vantage = edgeprobesample.VantageOverseasGate
		}
	}
	at := r.At.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	return s.Store.Ent.EdgeProbeSample.Create().
		SetNodeID(n.ID).
		SetCandidateCode(strings.ToLower(strings.TrimSpace(c.Code))).
		SetVantage(vantage).
		SetExecutorGateID(r.ExecutionGateID).
		SetExecutorBucketID(execBucketID).
		SetStage(stage).
		SetHTTPStatus(httpStatus).
		SetBytes(bytesCount).
		SetDurationMs(durationMS).
		SetOk(ok).
		SetWhy(why).
		SetAt(at).
		Exec(ctx)
}

func (s *Server) probeEdgeCandidate(ctx context.Context, n *ent.Node, c *ent.EdgeCandidate, actor int, job JobRun) (nodeTestResult, error) {
	cooldown := s.edgeCandidateProbeCooldownDuration()
	if cooldown > 0 && ctx.Value(nodeProbeBypassCooldownKey{}) != true && s.Store != nil && s.Store.KV != nil {
		cdKey := edgeCandidateProbeCooldownKey(n.ID, c.Code)
		if acquired, cdErr := s.Store.KV.SetNX(ctx, cdKey, "1", cooldown); cdErr == nil && !acquired {
			return nodeTestResult{
				Status:   "unknown",
				External: "unknown",
				Stage:    "cooldown",
				Why:      "探测过于频繁，请稍后重试",
				TCP:      nodeprobe.Check{Status: "unknown"},
				UDP:      nodeprobe.Check{Status: "unknown"},
			}, errEdgeProbeCooldown
		}
	}
	probeCtx := context.WithValue(ctx, nodeProbeEdgeKey{}, c.Code)
	r, err := s.runDeployedNodeTest(probeCtx, n.ID, actor, job)
	if err != nil {
		r.Why = safeCheckOutput(err.Error())
		if r.Status != "failed" {
			r.Status = "unknown"
			r.External = "unknown"
		}
		if errors.Is(err, errEdgeRoutePending) {
			r.Stage = "route_pending"
		}
	}
	if errors.Is(err, errEdgeRoutePending) || (r.Status != "passed" && r.Status != "failed") {
		if s.Store != nil && s.Store.KV != nil {
			_ = s.Store.KV.Del(context.WithoutCancel(ctx), edgeCandidateProbeCooldownKey(n.ID, c.Code))
		}
	}
	r.At = time.Now().UTC()
	_, _, r.ProbeBps, _, _ = candidateProbeView(&r)
	if r.Binding != "" {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		saveErr := s.saveCandidateNodeTest(cleanup, n, c, r)
		if saveErr == nil && ctx.Err() == nil && r.Stage != "route_pending" && (r.Status == "passed" || r.Status == "failed") {
			if c.State == edgecandidate.StateActive || c.State == edgecandidate.StateShadow {
				s.tasks.note("observe-path-probes", s.recordPathProbe(cleanup, n, c.Code, edgeTestBinding(n, c, r.Binding), r))
			}
			if sampleErr := s.recordEdgeProbeSample(cleanup, n, c, r, err); sampleErr != nil {
				slog.Warn("record edge probe sample failed", "node_id", n.ID, "candidate_code", c.Code, "err", safeCheckOutput(sampleErr.Error()))
			}
			s.tasks.note("node-probe-history", s.recordNodeProbeHistory(cleanup, n, r))
		}
		cancel()
		if saveErr != nil {
			r.Status, r.Why, r.External = "unknown", "节点配置已变化或结果保存失败", "unknown"
			err = errors.Join(err, saveErr)
		}
	}
	return r, err
}

func (s *Server) availableProbeExecutors(ctx context.Context, n *ent.Node) ([]*ent.Gate, error) {
	kind := contracts.TaskNodeProbe
	if n.Network == "xhttp" {
		kind = contracts.TaskNodeProbeXray
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Order(gate.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	var out []*ent.Gate
	for _, g := range gates {
		if !gateOnline(g) {
			continue
		}
		supported, err := s.gateSupportsTask(ctx, g, kind)
		if err == nil && supported {
			out = append(out, g)
		}
	}
	return out, nil
}

func (s *Server) selectCFProbeExecutor(ctx context.Context, n *ent.Node) int {
	executors, err := s.availableProbeExecutors(ctx, n)
	if err != nil {
		return 0
	}
	for _, g := range executors {
		if g.Role == gate.RoleScout {
			return g.ID
		}
	}
	for _, g := range executors {
		if g.ID != n.GateID {
			return g.ID
		}
	}
	if len(executors) > 0 && colocated(executors[0]) {
		return executors[0].ID
	}
	return 0
}

// pickCrossGateExecutor 选择用于自动互测的第三方 Gate：
// 在线、active、支持对应实测任务、不是节点所在 Gate、也不与中心同机；
// 优先 scout，其次按 ID 最小。没有可用执行方时返回 nil, false。
func (s *Server) pickCrossGateExecutor(ctx context.Context, n *ent.Node) (*ent.Gate, bool) {
	if s == nil || s.Store == nil || n == nil {
		return nil, false
	}
	executors, err := s.availableProbeExecutors(ctx, n)
	if err != nil {
		return nil, false
	}
	var fallback *ent.Gate
	for _, g := range executors {
		if g.ID == n.GateID || colocated(g) {
			continue
		}
		if g.Role == gate.RoleScout {
			return g, true
		}
		if fallback == nil {
			fallback = g
		}
	}
	if fallback != nil {
		return fallback, true
	}
	return nil, false
}

func (s *Server) startCFNodeFirstProbe(ctx context.Context, nodeID, actor int) {
	if s == nil || s.Store == nil || nodeID <= 0 {
		return
	}
	n, err := s.Store.Ent.Node.Get(ctx, nodeID)
	if err != nil || !n.Enabled || !hasNodeEdgePool(n) {
		return
	}
	pool, err := s.nodeEdgePool(ctx, n)
	if err != nil || pool == nil {
		return
	}
	cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
	if err != nil || len(cands) == 0 {
		return
	}
	var targets []*ent.EdgeCandidate
	for _, cd := range cands {
		if cd.State == edgecandidate.StateActive || cd.State == edgecandidate.StateShadow {
			targets = append(targets, cd)
		}
	}
	if len(targets) == 0 {
		for _, cd := range cands {
			if cd.State == edgecandidate.StateProposed {
				targets = append(targets, cd)
				if len(targets) >= 3 {
					break
				}
			}
		}
	}
	if len(targets) == 0 {
		return
	}
	executor := s.selectCFProbeExecutor(ctx, n)
	if executor == 0 && !s.externalProbeSupportedFn()() {
		return
	}
	ht, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	if ht.ID == "" {
		ht = newHTTPTrace("")
	}
	s.nodeProbes.Lock()
	defer s.nodeProbes.Unlock()
	if s.nodeProbes.jobs == nil {
		s.nodeProbes.jobs = map[int]string{}
	}
	if current, ok := s.jobs.Get(s.nodeProbes.jobs[n.ID]); ok && current.Status == jobRunning {
		return
	}
	jobID := nodeTestJobID(n.ID) + ":cf:" + randomHex(6)
	s.nodeProbes.jobs[n.ID] = jobID
	s.jobs.StartWith(jobSpec{ID: jobID, Kind: "action", Title: "Cloudflare 节点首测「" + n.Name + "」", Owner: actor, Trace: ht.ID, CancelMsg: "节点首测已取消"}, func(runCtx context.Context, job JobRun) (map[string]any, error) {
		runCtx = context.WithValue(runCtx, nodeProbeExecutionKey{}, executor)
		runCtx = context.WithValue(withTrace(runCtx, ht.ID), httpTraceKey{}, ht)
		runCtx = context.WithValue(runCtx, jobCtxKey{}, &job)
		s.state.RLock()
		defer s.state.RUnlock()
		results := map[string]nodeTestResult{}
		var outcome error
		for _, cd := range targets {
			if runCtx.Err() != nil {
				break
			}
			r, err := s.probeEdgeCandidate(runCtx, n, cd, actor, job)
			if err != nil {
				outcome = errors.Join(outcome, err)
			}
			results[cd.Code] = r
		}
		s.notifyConsole("gate", itoa(n.GateID))
		return map[string]any{"status": 200, "body": map[string]any{"edge_results": results, "primary_path": "edge"}}, errors.Join(outcome, runCtx.Err())
	})
}

func (s *Server) startEdgeNodeTest(c *gin.Context, n *ent.Node, executor int, selectedCode string) {
	ctx := c.Request.Context()
	pool, err := s.nodeEdgePool(ctx, n)
	if err != nil {
		failInternal(c, 503, "probe_unavailable", err)
		return
	}
	if pool == nil {
		if selectedCode == "" {
			failure(c, 422, "edge_pool_required")
		} else {
			failure(c, 422, "edge_candidate_unavailable")
		}
		return
	}
	allCands, err := s.nodeEdgeCandidates(ctx, pool.ID)
	if err != nil {
		failInternal(c, 503, "probe_unavailable", err)
		return
	}
	var cands []*ent.EdgeCandidate
	selectedCode = strings.ToLower(strings.TrimSpace(selectedCode))
	for _, cd := range allCands {
		if selectedCode != "" {
			if cd.Code == selectedCode {
				cands = append(cands, cd)
			}
		} else if cd.State == edgecandidate.StateActive || cd.State == edgecandidate.StateShadow {
			cands = append(cands, cd)
		}
	}
	if len(cands) == 0 {
		failure(c, 422, "edge_candidate_unavailable")
		return
	}
	direct := selectedCode == "" && nodeHasEffectiveDirectRoute(n)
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
			_, _, r.ProbeBps, _, _ = candidateProbeView(&r)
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
				s.tasks.note("node-probe-history", s.recordNodeProbeHistory(cleanup, n, r))
			}
			cancel()
			body["test"] = r
			body["probe_bps"] = r.ProbeBps
			body["probe_why"] = r.Why
		} else {
			body["test"] = nodeTestResult{Status: "unknown", External: "unknown", Why: "本次仅实测优选候选，直连状态见节点详情"}
		}
		for _, cd := range cands {
			if ctx.Err() != nil {
				break
			}
			r, err := s.probeEdgeCandidate(ctx, n, cd, actor, job)
			if err != nil {
				outcome = errors.Join(outcome, err)
			}
			if r.Status == "failed" {
				outcome = errors.Join(outcome, errors.New("优选候选实测失败"))
			}
			results[cd.Code] = r
		}
		s.notifyConsole("gate", itoa(n.GateID))
		return map[string]any{"status": 200, "body": body}, errors.Join(outcome, ctx.Err())
	})
	s.nodeProbes.Unlock()
	c.JSON(202, gin.H{"job": j})
}

type edgePoolProbeReq struct {
	NodeID          int      `json:"node_id"`
	States          []string `json:"states"`
	CandidateCodes  []string `json:"candidate_codes"`
	Limit           int      `json:"limit"`
	ExecutionGateID int      `json:"execution_gate_id"`
}

func (s *Server) startEdgePoolProbe(c *gin.Context) {
	poolID, ok := parseEdgePoolRouteID(c)
	if !ok {
		return
	}
	var req edgePoolProbeReq
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		failure(c, 400, "invalid_request")
		return
	}
	limit := req.Limit
	if limit == 0 {
		limit = 10
	}
	if limit < 0 || limit > 20 {
		failure(c, 400, "invalid_edge_probe_limit")
		return
	}

	ctx := c.Request.Context()
	pool, err := s.Store.Ent.EdgePool.Get(ctx, poolID)
	if err != nil {
		if ent.IsNotFound(err) {
			failure(c, 404, "edge_pool_not_found")
			return
		}
		failInternal(c, 500, "probe_unavailable", err)
		return
	}

	var targetNode *ent.Node
	if req.NodeID > 0 {
		n, err := s.Store.Ent.Node.Get(ctx, req.NodeID)
		if err != nil {
			if ent.IsNotFound(err) {
				failure(c, 404, "node_not_found")
				return
			}
			failInternal(c, 500, "probe_unavailable", err)
			return
		}
		if !n.Enabled || !hasNodeEdgePool(n) || *n.EdgePoolID != poolID {
			failure(c, 422, "edge_pool_has_no_enabled_nodes")
			return
		}
		targetNode = n
	} else {
		attached, err := s.Store.Ent.Node.Query().
			Where(node.EdgePoolIDEQ(poolID), node.EnabledEQ(true), node.EdgeModeNEQ(""), node.EdgeModeNEQ("off")).
			Order(node.ByID()).
			All(ctx)
		if err != nil {
			failInternal(c, 500, "probe_unavailable", err)
			return
		}
		for _, n := range attached {
			if hasNodeEdgePool(n) {
				targetNode = n
				break
			}
		}
		if targetNode == nil {
			failure(c, 422, "edge_pool_has_no_enabled_nodes")
			return
		}
	}

	executor := 0
	if req.ExecutionGateID > 0 {
		executors, err := s.availableProbeExecutors(ctx, targetNode)
		if err != nil {
			failInternal(c, 503, "probe_unavailable", err)
			return
		}
		found := false
		for _, g := range executors {
			if g.ID == req.ExecutionGateID {
				found = true
				break
			}
		}
		if !found {
			failure(c, 422, "probe_executor_unavailable")
			return
		}
		executor = req.ExecutionGateID
	} else {
		executor = s.selectCFProbeExecutor(ctx, targetNode)
	}
	if executor == 0 && !s.externalProbeSupportedFn()() {
		failure(c, 503, "probe_unavailable")
		return
	}

	stateSet := make(map[contracts.EdgeCandidateState]bool)
	for _, rawState := range req.States {
		st := contracts.EdgeCandidateState(strings.ToLower(strings.TrimSpace(rawState)))
		if !contracts.ValidEdgeCandidateState(st) {
			failure(c, 400, "invalid_candidate_state")
			return
		}
		stateSet[st] = true
	}
	codeSet := make(map[string]bool)
	for _, rawCode := range req.CandidateCodes {
		code := strings.ToLower(strings.TrimSpace(rawCode))
		if code != "" {
			codeSet[code] = true
		}
	}
	if len(stateSet) == 0 && len(codeSet) == 0 {
		stateSet[contracts.EdgeCandidateProposed] = true
		stateSet[contracts.EdgeCandidateShadow] = true
	}

	allCands, err := s.nodeEdgeCandidates(ctx, poolID)
	if err != nil {
		failInternal(c, 503, "probe_unavailable", err)
		return
	}
	var targets []*ent.EdgeCandidate
	for _, cd := range allCands {
		if len(codeSet) > 0 && !codeSet[strings.ToLower(strings.TrimSpace(cd.Code))] {
			continue
		}
		if len(stateSet) > 0 && !stateSet[contracts.EdgeCandidateState(cd.State)] {
			continue
		}
		targets = append(targets, cd)
		if len(targets) >= limit {
			break
		}
	}
	if len(targets) == 0 {
		failure(c, 422, "edge_candidate_unavailable")
		return
	}

	actor := c.GetInt("user_id")
	ht, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	if ht.ID == "" {
		ht = newHTTPTrace(c.GetString("request_id"))
	}
	s.nodeProbes.Lock()
	if s.nodeProbes.jobs == nil {
		s.nodeProbes.jobs = map[int]string{}
	}
	if current, ok := s.jobs.Get(s.nodeProbes.jobs[targetNode.ID]); ok && current.Status == jobRunning {
		s.nodeProbes.Unlock()
		c.JSON(202, gin.H{"job": current})
		return
	}
	jobID := nodeTestJobID(targetNode.ID) + ":pool:" + randomHex(6)
	s.nodeProbes.jobs[targetNode.ID] = jobID
	j := s.jobs.StartWith(jobSpec{ID: jobID, Kind: "action", Title: "批量实测优选池「" + pool.Name + "」", Owner: actor, Trace: ht.ID, CancelMsg: "优选池批量实测已取消"}, func(runCtx context.Context, job JobRun) (map[string]any, error) {
		runCtx = context.WithValue(runCtx, nodeProbeExecutionKey{}, executor)
		runCtx = context.WithValue(withTrace(runCtx, ht.ID), httpTraceKey{}, ht)
		runCtx = context.WithValue(runCtx, jobCtxKey{}, &job)
		s.state.RLock()
		defer s.state.RUnlock()
		results := make(map[string]nodeTestResult, len(targets))
		passed, failed, unknown := 0, 0, 0
		for i, cd := range targets {
			if runCtx.Err() != nil {
				break
			}
			job.Step(fmt.Sprintf("正在实测候选 %d/%d（%s）", i+1, len(targets), formatEdgeAddrPort(cd.Addr, cd.Port)))
			r, err := s.probeEdgeCandidate(withEdgeProbeBypassCooldown(runCtx), targetNode, cd, actor, job)
			if r.Why == "" && err != nil {
				r.Why = safeCheckOutput(err.Error())
			}
			switch r.Status {
			case "passed":
				passed++
			case "failed":
				failed++
			default:
				unknown++
			}
			results[cd.Code] = r
		}
		var matErr error
		if runCtx.Err() == nil {
			job.Step("正在汇总探活评分并评估自动转灰度")
			matErr = s.MaterializeEdgeScores(runCtx, time.Now().UTC())
		}
		s.notifyConsole("gate", itoa(targetNode.GateID))
		return map[string]any{
			"status": 200,
			"body": map[string]any{
				"pool_id":      poolID,
				"node_id":      targetNode.ID,
				"total":        len(targets),
				"passed":       passed,
				"failed":       failed,
				"unknown":      unknown,
				"edge_results": results,
			},
		}, errors.Join(matErr, runCtx.Err())
	})
	s.nodeProbes.Unlock()
	c.JSON(202, gin.H{"job": j})
}

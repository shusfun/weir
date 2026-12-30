package center

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	crossGateProbeCooldown    = 10 * time.Minute
	crossGateProbeTimeout     = 30 * time.Second
	crossGateProbeConcurrency = 2
	crossGateRetrySuffix      = "将尝试由其他 VPS 代测"
	crossGateNoExecutorSuffix = "当前没有可代测的其他 VPS"
)

func (s *Server) storeReach(ctx context.Context, nodeID int, r reachResult) error {
	b, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("encode reach result: %w", err)
	}
	if err := s.Store.KV.Set(ctx, reachKey(nodeID), string(b), 24*time.Hour); err != nil {
		return fmt.Errorf("save reach result: %w", err)
	}
	return nil
}

type crossGateTarget struct {
	nodeID  int
	gateID  int
	binding string
	traceID string
	udpOnly bool
}

type crossGateTask struct {
	target   crossGateTarget
	execGate *ent.Gate
}

func (s *Server) checkReachabilities(ctx context.Context, ids []int) {
	s.checkStaleReachabilities(ctx, ids, 0)
}

// checkStaleReachabilities 持锁后再次复检每个节点的新鲜度与配置指纹，
// 避免并发排队的自动检查在前一轮刚测完后立即重复拉起 mihomo。
func (s *Server) checkStaleReachabilities(ctx context.Context, ids []int, maxAge time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	select {
	case s.probeSlots() <- struct{}{}:
		defer func() { <-s.probeSlots() }()
	case <-ctx.Done():
		return
	}
	if err := s.Store.Lock.Do(ctx, "internal-node-probes", func(ctx context.Context) error {
		s.checkReachabilitiesNow(ctx, ids, maxAge)
		return ctx.Err()
	}); err != nil && ctx.Err() == nil {
		slog.Error("外部检查排队失败", "err", redact(err.Error()))
	}
}

func (s *Server) checkReachabilitiesNow(ctx context.Context, ids []int, maxAge time.Duration) {
	trace, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	if trace.ID == "" {
		trace = newHTTPTrace("")
		ctx = context.WithValue(ctx, httpTraceKey{}, trace)
	}
	type candidate struct {
		n             *ent.Node
		g             *ent.Gate
		result        reachResult
		proxy         map[string]any
		needCrossGate bool
	}
	var candidates []candidate
	var proxies []map[string]any
	bin, _, driver, binaryErr := s.deployedProbeBinaryFn()(s, ctx, "mihomo")
	for _, id := range ids {
		n, err := s.Store.Ent.Node.Get(ctx, id)
		if err != nil || !n.Enabled || isRelayNode(n) {
			continue
		}
		g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
		if err != nil {
			continue
		}
		binding, err := s.probeFingerprint(ctx, n, g)
		if err != nil {
			continue
		}
		if maxAge > 0 {
			if existing, valid := s.loadReach(ctx, id); valid && existing.Binding == binding && time.Since(existing.At) < maxAge {
				continue
			}
		}
		r := reachResult{Status: "unknown", At: time.Now().UTC(), Revision: g.ConfigRevision, Host: g.PublicHost, Port: nodePort(n), Binding: binding, TraceID: trace.ID}
		c := candidate{n: n, g: g, result: r}
		switch {
		case !nodeHasEffectiveDirectRoute(n):
			c.result.Why = "节点仅启用优选入口，直连可达性未测"
			if nodeEdgeDirectRootForbidden(n) {
				c.result.Why = "节点直连根路径已被跳过，仅通过优选入口提供服务"
			}
		case colocated(g):
			c.result.Why = "中心与这台 VPS 在同一台机器上，无法验证外部连接"
			c.needCrossGate = true
		case !s.externalProbeSupportedFn()():
			c.result.Why = "中心不是 Linux amd64／arm64，无法执行外部实测"
		case binaryErr != nil:
			c.result.Why = "mihomo 未就绪：" + safeCheckOutput(binaryErr.Error())
			s.autoKernelFetch(ctx, "mihomo", s.newestAnyArch(ctx, "mihomo"))
		case g.PublicHost == "":
			c.result.Why = "VPS 没有公网地址"
		case g.Status != gate.StatusActive || g.LastSeenAt == nil || time.Since(*g.LastSeenAt) > gateOnlineTTL:
			c.result.Why = "VPS 离线或已撤销"
		default:
			credential, err := s.probeCredential(ctx, n)
			if err != nil {
				c.result.Why = "无法准备内部测试授权"
				break
			}
			var cert *ent.Certificate
			if n.CertID != nil {
				cert, err = s.Store.Ent.Certificate.Get(ctx, *n.CertID)
				if err != nil {
					c.result.Why = "无法读取节点证书"
					break
				}
			}
			link, err := shareLink(n, subscriptionDial{server: g.PublicHost}, credential, "probe-"+itoa(n.ID), cert)
			if err != nil {
				c.result.Why = safeCheckOutput(err.Error())
				break
			}
			client, err := nodeClient(link)
			if err != nil {
				c.result.Why = safeCheckOutput(err.Error())
				break
			}
			if client.XHTTP != nil {
				c.result.Why = "XHTTP 不支持 mihomo 批量延迟测试，请使用节点实测"
				break
			}
			c.proxy = client.Proxies[0]
		}
		candidates = append(candidates, c)
	}
	if len(candidates) == 0 {
		return
	}
	gateErrors := map[int]error{}
	for i := range candidates {
		c := &candidates[i]
		if c.proxy == nil {
			continue
		}
		if _, checked := gateErrors[c.g.ID]; !checked {
			_, gateErrors[c.g.ID] = s.waitProbeApplied(ctx, c.n)
		}
		if err := gateErrors[c.g.ID]; err != nil {
			c.result.Why = safeCheckOutput(err.Error())
			c.proxy = nil
			continue
		}
		proxies = append(proxies, c.proxy)
	}
	var (
		results map[string]nodeprobe.Check
		err     error
	)
	if len(proxies) > 0 {
		results, err = s.batchNodeProbeFn()(ctx, nodeprobe.BatchOptions{Binary: bin, Run: driver.Run, Check: driver.Check, Proxies: proxies, Target: contracts.GroupProbeURL})
	}
	finishedAt := time.Now().UTC()
	var groupedChecks []probeGroupCheck
	if err == nil {
		for _, c := range candidates {
			if c.proxy == nil {
				continue
			}
			groupedChecks = append(groupedChecks, probeGroupCheck{
				group: reachProbeGroup(c.n),
				check: results[fmt.Sprint(c.proxy["name"])],
			})
		}
	}
	allTimedOut := timedOutProbeGroups(groupedChecks)
	var crossTargets []crossGateTarget
	for _, c := range candidates {
		r := c.result
		r.At = finishedAt
		if c.proxy != nil {
			if err != nil {
				r.Why = safeCheckOutput(err.Error())
			} else {
				check, ok := results[fmt.Sprint(c.proxy["name"])]
				if !ok {
					r.Why = "mihomo 没有返回此节点的结果"
				} else {
					r.Why, r.LatencyMS = safeCheckOutput(check.Why), int(check.LatencyMS)
					switch check.Status {
					case "passed":
						r.Status = "ok"
					case "failed":
						r.Status = "failed"
						group := reachProbeGroup(c.n)
						switch allTimedOut[group] {
						case probeTimeoutGate:
							r.Status = "unknown"
							r.Why += fmt.Sprintf("（本轮此 VPS 的远程 %s 节点均超时，可能是中心本机 %s 出站网络或安全组受限，可在节点详情切换其他 VPS 实测）", group.transport, group.transport)
							c.needCrossGate = true
						case probeTimeoutSite:
							r.Status = "unknown"
							if _, hasExec := s.pickCrossGateExecutor(ctx, c.n); hasExec {
								r.Why += fmt.Sprintf("（本轮全站远程 %s 节点均超时，判定为中心本机 %s 出站网络或安全组受限，%s）", group.transport, group.transport, crossGateRetrySuffix)
								c.needCrossGate = true
							} else {
								r.Why += fmt.Sprintf("（本轮全站远程 %s 节点均超时，判定为中心本机 %s 出站网络或安全组受限，%s）", group.transport, group.transport, crossGateNoExecutorSuffix)
							}
						}
					}
				}
			}
		}
		current, nerr := s.Store.Ent.Node.Get(ctx, c.n.ID)
		g, gerr := s.Store.Ent.Gate.Get(ctx, c.g.ID)
		if nerr != nil || gerr != nil {
			continue
		}
		binding, ferr := s.probeFingerprint(ctx, current, g)
		if ferr != nil || binding != r.Binding {
			continue
		}
		previous, hadPrevious := s.loadReach(ctx, c.n.ID)
		if saveErr := s.storeReach(ctx, c.n.ID, r); saveErr != nil {
			slog.Error("node reach save", "trace", trace.ID, "node", c.n.ID, "err", redact(saveErr.Error()))
			continue
		}
		slog.Info("node reach", "trace", trace.ID, "node", c.n.ID, "status", r.Status, "detail", r.Why)
		tested := c.proxy != nil
		shouldAudit := tested && ((!hadPrevious && (r.Status == "ok" || r.Status == "failed")) || (hadPrevious && previous.Status != r.Status))
		if shouldAudit {
			if _, auditErr := s.Store.Ent.Audit.Create().SetActor(0).SetAction("node.reach").SetTarget("node:" + itoa(c.n.ID)).SetResult(r.Status).SetDetail(map[string]any{"trace_id": trace.ID, "automatic": true}).Save(ctx); auditErr != nil {
				slog.Error("外部实测审计保存失败", "trace", trace.ID, "node", c.n.ID, "err", redact(auditErr.Error()))
			}
		}
		if c.needCrossGate && r.Status == "unknown" && g.Status == gate.StatusActive && gateOnline(g) && g.PublicHost != "" {
			crossTargets = append(crossTargets, crossGateTarget{
				nodeID:  c.n.ID,
				gateID:  c.g.ID,
				binding: r.Binding,
				traceID: trace.ID,
				udpOnly: isUDPProbeProtocol(current.Protocol),
			})
		}
	}
	if len(crossTargets) > 0 {
		s.scheduleCrossGateProbes(ctx, crossTargets)
	}
}

func (s *Server) scheduleCrossGateProbes(ctx context.Context, targets []crossGateTarget) {
	var tasks []crossGateTask
	for _, target := range targets {
		n, err := s.Store.Ent.Node.Get(ctx, target.nodeID)
		if err != nil || !n.Enabled {
			continue
		}
		// 先确认存在可用第三方 Gate 再占用 10 分钟冷却键，避免无可用执行方时白耗冷却窗口。
		execGate, ok := s.pickCrossGateExecutor(ctx, n)
		if !ok {
			s.markReachNoCrossGateExecutor(ctx, target)
			continue
		}
		acquired, cdErr := s.Store.KV.SetNX(ctx, "reach-cross:"+itoa(target.nodeID), "1", crossGateProbeCooldown)
		if cdErr != nil || !acquired {
			continue
		}
		tasks = append(tasks, crossGateTask{target: target, execGate: execGate})
	}
	if len(tasks) == 0 {
		return
	}
	s.startBG(func(bgCtx context.Context) {
		sem := make(chan struct{}, crossGateProbeConcurrency)
		var wg sync.WaitGroup
	loop:
		for _, task := range tasks {
			select {
			case sem <- struct{}{}:
			case <-bgCtx.Done():
				break loop
			}
			if bgCtx.Err() != nil {
				<-sem
				break loop
			}
			wg.Add(1)
			go func(t crossGateTask) {
				defer func() {
					<-sem
					wg.Done()
				}()
				nctx, cancel := context.WithTimeout(bgCtx, crossGateProbeTimeout)
				defer cancel()
				runCtx := context.WithValue(nctx, nodeProbeExecutionKey{}, t.execGate.ID)
				var (
					res      nodeTestResult
					probeErr error
				)
				if s != nil && s.hooks.crossGateNodeTest != nil {
					res, probeErr = s.hooks.crossGateNodeTest(runCtx, t.target.nodeID, 0, JobRun{})
				} else {
					res, probeErr = s.runDeployedNodeTest(runCtx, t.target.nodeID, 0, JobRun{})
				}
				s.saveCrossGateReach(nctx, t, res, probeErr)
			}(task)
		}
		wg.Wait()
	})
}

func (s *Server) markReachNoCrossGateExecutor(ctx context.Context, target crossGateTarget) {
	prev, ok := s.loadReach(ctx, target.nodeID)
	if !ok || prev.Binding != target.binding || prev.Status != "unknown" {
		return
	}
	updated := strings.Replace(prev.Why, crossGateRetrySuffix, crossGateNoExecutorSuffix, 1)
	if updated == prev.Why {
		return
	}
	prev.Why = updated
	if err := s.storeReach(ctx, target.nodeID, prev); err != nil {
		slog.Error("node reach no-executor save", "trace", target.traceID, "node", target.nodeID, "err", redact(err.Error()))
	}
}

func (s *Server) saveCrossGateReach(ctx context.Context, task crossGateTask, res nodeTestResult, probeErr error) {
	if probeErr != nil || (res.Status != "passed" && res.Status != "failed") {
		if probeErr != nil {
			slog.Warn("node reach cross-gate failed", "trace", task.target.traceID, "node", task.target.nodeID, "executor_gate", task.execGate.ID, "err", redact(probeErr.Error()))
		}
		return
	}
	current, nerr := s.Store.Ent.Node.Get(ctx, task.target.nodeID)
	g, gerr := s.Store.Ent.Gate.Get(ctx, task.target.gateID)
	if nerr != nil || gerr != nil {
		return
	}
	binding, ferr := s.probeFingerprint(ctx, current, g)
	if ferr != nil || binding != task.target.binding {
		return
	}
	r := reachResult{
		Revision: g.ConfigRevision,
		Host:     g.PublicHost,
		Port:     nodePort(current),
		At:       time.Now().UTC(),
		Binding:  binding,
		TraceID:  task.target.traceID,
	}
	if task.target.udpOnly && res.UDP.LatencyMS > 0 {
		r.LatencyMS = int(res.UDP.LatencyMS)
	} else if res.TCP.LatencyMS > 0 {
		r.LatencyMS = int(res.TCP.LatencyMS)
	} else if res.UDP.LatencyMS > 0 {
		r.LatencyMS = int(res.UDP.LatencyMS)
	}
	if res.Status == "passed" {
		r.Status = "ok"
		// proxy_policy.go 的 healthOf 在 ok 分支会丢弃 Why，因此只有 ok 状态写 Gate 名不会经 proxy_routes 泄露给普通用户。
		r.Why = fmt.Sprintf("由 %s 代测", task.execGate.Name)
	} else {
		r.Status = "failed"
		// failed/unknown 分支的 Why 目前会被 healthOf -> proxy_routes 原样返回给普通用户，此处不写入 Gate 名以防泄露。
		if detail := safeCheckOutput(res.Why); detail != "" {
			r.Why = detail + "（由其他节点代测）"
		} else {
			r.Why = "由其他节点代测"
		}
	}
	previous, hadPrevious := s.loadReach(ctx, task.target.nodeID)
	if saveErr := s.storeReach(ctx, task.target.nodeID, r); saveErr != nil {
		slog.Error("node reach cross-gate save", "trace", task.target.traceID, "node", task.target.nodeID, "err", redact(saveErr.Error()))
		return
	}
	slog.Info("node reach cross-gate", "trace", task.target.traceID, "node", task.target.nodeID, "executor_gate", task.execGate.ID, "status", r.Status, "detail", r.Why)
	shouldAudit := (!hadPrevious && (r.Status == "ok" || r.Status == "failed")) || (hadPrevious && previous.Status != r.Status)
	if shouldAudit {
		detail := map[string]any{
			"trace_id":         task.target.traceID,
			"automatic":        true,
			"cross_gate":       true,
			"executor_gate_id": task.execGate.ID,
		}
		if _, auditErr := s.Store.Ent.Audit.Create().SetActor(0).SetAction("node.reach").SetTarget("node:" + itoa(task.target.nodeID)).SetResult(r.Status).SetDetail(detail).Save(ctx); auditErr != nil {
			slog.Error("跨 Gate 实测审计保存失败", "trace", task.target.traceID, "node", task.target.nodeID, "err", redact(auditErr.Error()))
		}
	}
}

func isUDPProbeProtocol(protocol string) bool {
	switch protocol {
	case "hysteria2", "tuic", "wireguard":
		return true
	default:
		return false
	}
}

type probeGroup struct {
	gateID    int
	transport string
}

func reachProbeGroup(n *ent.Node) probeGroup {
	transport := "TCP"
	if isUDPProbeProtocol(n.Protocol) {
		transport = "UDP"
	}
	return probeGroup{gateID: n.GateID, transport: transport}
}

type probeGroupCheck struct {
	group probeGroup
	check nodeprobe.Check
}

const (
	probeTimeoutGate = "gate"
	probeTimeoutSite = "site"
)

func timedOutProbeGroups(checks []probeGroupCheck) map[probeGroup]string {
	type counts struct{ total, timeouts int }
	groups := map[probeGroup]counts{}
	transports := map[string]counts{}
	for _, item := range checks {
		count := groups[item.group]
		tc := transports[item.group.transport]
		count.total++
		tc.total++
		why := strings.ToLower(item.check.Why)
		if item.check.Status == "failed" && (strings.Contains(why, "超时") || strings.Contains(why, "timeout")) {
			count.timeouts++
			tc.timeouts++
		}
		groups[item.group] = count
		transports[item.group.transport] = tc
	}
	timedOut := map[probeGroup]string{}
	for group, count := range groups {
		tc := transports[group.transport]
		switch {
		case tc.total >= 2 && tc.total == tc.timeouts:
			timedOut[group] = probeTimeoutSite
		case count.total >= 2 && count.total == count.timeouts:
			timedOut[group] = probeTimeoutGate
		}
	}
	return timedOut
}

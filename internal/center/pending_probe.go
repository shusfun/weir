package center

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

type pendingNodeProbe struct {
	NodeID          int       `json:"node_id"`
	Actor           int       `json:"actor"`
	Binding         string    `json:"binding"`
	Trace           httpTrace `json:"trace"`
	Deployed        bool      `json:"deployed,omitempty"`
	ExecutionGateID int       `json:"execution_gate_id,omitempty"`
}

const pendingNodeProbePrefix = "pending-node-probe:"

func (s *Server) clearNodePendingProbe(ctx context.Context, nodeID int) {
	if s == nil || s.Store == nil {
		return
	}
	s.nodeProbes.Lock()
	_ = s.Store.KV.Del(ctx, pendingNodeProbePrefix+itoa(nodeID))
	s.nodeProbes.Unlock()
}

func (s *Server) queueNodeProbe(ctx context.Context, n *ent.Node, actor int) error {
	if isRelayNode(n) || !nodeHasEffectiveDirectRoute(n) {
		s.clearNodePendingProbe(ctx, n.ID)
		return nil
	}
	g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
	if err != nil {
		return err
	}
	binding, err := s.probeFingerprint(ctx, n, g)
	if err != nil {
		return err
	}
	trace, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	if trace.ID == "" {
		trace = newHTTPTrace("")
	}
	b, err := json.Marshal(pendingNodeProbe{NodeID: n.ID, Actor: actor, Binding: binding, Trace: trace})
	if err != nil {
		return err
	}
	s.nodeProbes.Lock()
	err = s.Store.KV.Set(ctx, pendingNodeProbePrefix+itoa(n.ID), string(b), 0)
	s.nodeProbes.Unlock()
	if err != nil {
		return err
	}
	err = s.storeNodeTest(ctx, n.ID, nodeTestResult{Status: "pending", Why: "待实测：等待配置应用、VPS 在线及测试内核就绪", TraceID: trace.ID, At: time.Now().UTC(), Location: "gate", External: "unknown", TCP: nodeprobe.Check{Status: "unknown"}, UDP: nodeprobe.Check{Status: "unknown"}, Binding: binding})
	if err == nil {
		s.notifyConsole("gate", itoa(n.GateID))
	}
	return err
}

func (s *Server) clearPendingNodeProbe(ctx context.Context, key, expected string) error {
	_, err := s.Store.KV.DelIfValue(ctx, key, expected)
	return err
}

// 队列独立于内存任务，重启后由维护任务与配置应用事件恢复。
func (s *Server) resumePendingNodeProbes(ctx context.Context) {
	if !s.pendingProbesResuming.CompareAndSwap(false, true) {
		return
	}
	defer s.pendingProbesResuming.Store(false)
	st, ready := s.storeSnapshot()
	if !ready || st == nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-s.events.stopped():
			cancel()
		case <-ctx.Done():
		}
	}()
	keys, err := st.KV.Keys(ctx, pendingNodeProbePrefix, 10000)
	if err != nil {
		slog.Error("pending node probes", "err", redact(err.Error()))
		return
	}
	for _, key := range keys {
		raw, ok, err := s.Store.KV.Get(ctx, key)
		if err != nil || !ok {
			continue
		}
		var pending pendingNodeProbe
		if err := json.Unmarshal([]byte(raw), &pending); err != nil { // json-err-tolerated: skip corrupt pending probe entry while reconciling others
			slog.ErrorContext(ctx, "pending node probe decode failed", "key", key, "err", sanitizeReasonError(err))
			continue
		}
		n, err := s.Store.Ent.Node.Get(ctx, pending.NodeID)
		if ent.IsNotFound(err) {
			_ = s.clearPendingNodeProbe(ctx, key, raw)
			continue
		}
		if err != nil {
			continue
		}
		if isRelayNode(n) || !n.Enabled || !nodeHasEffectiveDirectRoute(n) {
			_ = s.clearPendingNodeProbe(ctx, key, raw)
			continue
		}
		g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
		if err != nil || g.Status != gate.StatusActive || g.AppliedRevision < g.ConfigRevision || g.LastSeenAt == nil || time.Since(*g.LastSeenAt) > gateOnlineTTL {
			continue
		}
		binding, err := s.probeFingerprint(ctx, n, g)
		if err != nil {
			continue
		}
		if binding != pending.Binding {
			// 若该节点仍有正在运行的实测任务，不能删掉旧绑定记录；否则 startNodeTest 会误以为
			// 该任务仍在跑当前配置而直接复用旧任务，而不是取消并替换为新配置的实测。
			s.nodeProbes.Lock()
			running := false
			if j, ok := s.jobs.Get(s.nodeProbes.jobs[n.ID]); ok && j.Status == jobRunning {
				running = true
			}
			s.nodeProbes.Unlock()
			if !running {
				_ = s.clearPendingNodeProbe(ctx, key, raw)
			}
			continue
		}
		if !pending.Deployed {
			if _, _, err = s.gateKernels(ctx, g, map[string]bool{"mihomo": true}); err != nil {
				continue
			}
		}
		s.nodeProbes.Lock()
		if j, ok := s.jobs.Get(s.nodeProbes.jobs[n.ID]); ok && j.Status == jobRunning {
			s.nodeProbes.Unlock()
			continue
		}
		if s.nodeProbes.jobs == nil {
			s.nodeProbes.jobs = map[int]string{}
		}
		jobID := "pending-node-test:" + itoa(n.ID) + ":" + binding[:16]
		s.nodeProbes.jobs[n.ID] = jobID
		p := pending
		s.jobs.StartWith(jobSpec{ID: jobID, Kind: "action", Title: "自动补测节点「" + n.Name + "」", Owner: p.Actor, Trace: p.Trace.ID}, func(bg context.Context, job JobRun) (map[string]any, error) {
			st, ready := s.storeSnapshot()
			if !ready || st == nil {
				return nil, context.Canceled
			}
			// 监听 goroutine 不能捕获随后被重新赋值的 bg，统一用 cancelOnStop 并在退出前回收。
			bg, stop := cancelOnStop(bg, s.events.stopped())
			defer stop()
			bg = context.WithValue(bg, httpTraceKey{}, p.Trace)
			bg = context.WithValue(bg, jobCtxKey{}, &job)
			var output map[string]any
			err := s.Store.Lock.Do(bg, key, func(bg context.Context) error {
				currentRaw, exists, err := s.Store.KV.Get(bg, key)
				if err != nil {
					return err
				}
				if !exists || currentRaw != raw {
					return nil
				}
				current, err := s.Store.Ent.Node.Get(bg, p.NodeID)
				if err != nil {
					return err
				}
				if isRelayNode(current) || !current.Enabled || !nodeHasEffectiveDirectRoute(current) {
					return s.clearPendingNodeProbe(bg, key, raw)
				}
				gate, err := s.Store.Ent.Gate.Get(bg, current.GateID)
				if err != nil {
					return err
				}
				fingerprint, err := s.probeFingerprint(bg, current, gate)
				if err != nil {
					return err
				}
				if fingerprint != p.Binding {
					return errors.New("业务配置已变化，旧补测任务已失效")
				}
				res := map[string]any{}
				var testErr error
				if !p.Deployed {
					res, testErr = s.testNode(bg, current, current.Settings)
				}
				if missingMihomo(testErr) {
					return testErr
				}
				location := "gate"
				if colocated(gate) {
					location = "colocated"
				}
				r := nodeTestResult{Status: "passed", At: time.Now().UTC(), JobID: job.e.job.ID, TraceID: p.Trace.ID, Location: location, ExecutionGateID: gate.ID, External: "unknown", Binding: p.Binding, TCP: nodeprobe.Check{Status: "passed"}, UDP: nodeprobe.Check{Status: "unknown", Why: "本机候选配置实测仅验证下载"}}
				if ms, ok := res["latency_ms"].(float64); ok {
					r.TCP.LatencyMS = int64(ms)
				}
				if testErr != nil {
					r.Status, r.Why = "failed", safeCheckOutput(testErr.Error())
					r.TCP = nodeprobe.Check{Status: "failed", Why: r.Why}
				}
				if p.Deployed || testErr == nil && s.externalProbeSupportedFn()() && !colocated(gate) {
					bg = context.WithValue(bg, nodeProbeExecutionKey{}, p.ExecutionGateID)
					r, testErr = s.runDeployedNodeTest(bg, current.ID, p.Actor, job)
					r.At = time.Now().UTC()
					if testErr != nil {
						r.Why = safeCheckOutput(testErr.Error())
					}
				}
				r.Binding = p.Binding
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(bg), 10*time.Second)
				defer cancel()
				if err = s.storeNodeTest(cleanup, p.NodeID, r); err != nil {
					return err
				}
				s.tasks.note("node-probe-history", s.recordNodeProbeHistory(cleanup, current, r))
				if err = s.clearPendingNodeProbe(cleanup, key, raw); err != nil {
					return err
				}
				_, err = s.Store.Ent.Audit.Create().SetActor(p.Actor).SetAction("node.test").SetTarget("node:" + itoa(p.NodeID)).SetResult(r.Status).SetDetail(map[string]any{"trace_id": p.Trace.ID, "job_id": r.JobID, "automatic": true}).Save(cleanup)
				if err != nil {
					return err
				}
				s.notifyConsole("gate", itoa(current.GateID))
				output = map[string]any{"test": r}
				return testErr
			})
			return output, err
		})
		s.nodeProbes.Unlock()
	}
}

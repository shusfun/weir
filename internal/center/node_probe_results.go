package center

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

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
	stored, ok := decodeStoredNodeTest(r.ctx, n.ID, raw, "loadNodeTest")
	if !ok {
		return nil
	}
	result := stored.Result
	result.Binding = stored.Binding
	if result.Status == "running" {
		result.Status, result.Why = "unknown", "中心重启过或任务记录已丢失，请重新测试"
	}
	if stored.Binding == "" {
		if result.Status != "unknown" {
			result.Status, result.Why, result.External = "unknown", "实测结果缺少配置绑定，上次实测结果已失效", "unknown"
			result.TCP, result.UDP = nodeprobe.Check{Status: "unknown"}, nodeprobe.Check{Status: "unknown"}
		}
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

// loadBoundNodeTest 只返回绑定当前配置指纹、且是明确结论的实测记录，供资格口径使用：
// 本机实测的失败仍计入结论，只有通过需要外部验证（External == "passed"）才算结论；
// 运行中、待测、未知或未绑定指纹的记录不算结论。
func (s *Server) loadBoundNodeTest(ctx context.Context, n *ent.Node, g *ent.Gate, binding string) (nodeTestResult, bool) {
	return s.liveNodeViewReader(ctx).loadBoundNodeTest(n, g, binding)
}

func (r nodeViewReader) loadBoundNodeTest(n *ent.Node, g *ent.Gate, binding string) (nodeTestResult, bool) {
	if binding == "" || !n.Enabled || g.Status != gate.StatusActive {
		return nodeTestResult{}, false
	}
	raw, ok, err := r.readKV(nodeTestKey(n.ID))
	if err != nil {
		slog.ErrorContext(r.ctx, "loadBoundNodeTest kv read failed", "node_id", n.ID, "err", sanitizeReasonError(err))
		return nodeTestResult{}, false
	}
	if !ok {
		return nodeTestResult{}, false
	}
	stored, ok := decodeStoredNodeTest(r.ctx, n.ID, raw, "loadBoundNodeTest")
	if !ok {
		return nodeTestResult{}, false
	}
	res := stored.Result
	verdict := res.Status == "failed" || (res.Status == "passed" && res.External == "passed")
	if !verdict || stored.Binding == "" || stored.Binding != binding {
		return nodeTestResult{}, false
	}
	res.Binding = stored.Binding
	return res, true
}

// decodeStoredNodeTest 是 test:node: 记录的唯一容错解码入口：损坏的缓存按「没有记录」处理。
func decodeStoredNodeTest(ctx context.Context, nodeID int, raw, op string, attrs ...any) (storedNodeTest, bool) {
	var stored storedNodeTest
	if err := json.Unmarshal([]byte(raw), &stored); err != nil { // json-err-tolerated: treat corrupt cached node test result as absent
		logAttrs := make([]any, 0, 4+len(attrs))
		logAttrs = append(logAttrs, "node_id", nodeID, "err", sanitizeReasonError(err))
		logAttrs = append(logAttrs, attrs...)
		slog.ErrorContext(ctx, op+" decode failed", logAttrs...)
		return storedNodeTest{}, false
	}
	return stored, true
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
	return candidateNodeTestFrom(r.ctx, n, c, r.candidateTestBase(n), raw)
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
func candidateNodeTestFrom(ctx context.Context, n *ent.Node, c *ent.EdgeCandidate, base, raw string) *nodeTestResult {
	if base == "" || raw == "" {
		return nil
	}
	stored, ok := decodeStoredNodeTest(ctx, n.ID, raw, "candidateNodeTestFrom", "candidate", c.Code)
	if !ok || stored.Binding != edgeTestBinding(n, c, base) {
		return nil
	}
	_, _, stored.Result.ProbeBps, _, _ = candidateProbeView(&stored.Result)
	return &stored.Result
}

// reloadNodeProbeTargetAfterSlot 在获取执行槽位后重新读取节点与 Gate 并核验状态，防止陈旧快照继续派发。
func (s *Server) reloadNodeProbeTargetAfterSlot(ctx context.Context, id int) (*ent.Node, *ent.Gate, error) {
	n, err := s.Store.Ent.Node.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
	if err != nil {
		return nil, nil, err
	}
	if !n.Enabled || g.Status != gate.StatusActive || gateOfflineAt(g, time.Now()) {
		return nil, nil, errors.New("节点已停用或 VPS 离线／已撤销")
	}
	if g.KernelsRunning[n.Kernel] == "" {
		return nil, nil, errors.New("节点已停用或服务端内核尚未运行")
	}
	return n, g, nil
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

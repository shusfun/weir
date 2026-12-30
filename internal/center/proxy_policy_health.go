package center

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
)

func (s *Server) readReach(ctx context.Context, id int) (reachResult, bool) {
	return s.liveNodeViewReader(ctx).readReach(id)
}

func (r nodeViewReader) readReach(id int) (reachResult, bool) {
	raw, ok, err := r.readKV(reachKey(id))
	if err != nil {
		slog.ErrorContext(r.ctx, "loadReach kv read failed", "node_id", id, "err", sanitizeReasonError(err))
		return reachResult{}, false
	}
	if !ok {
		return reachResult{}, false
	}
	var result reachResult
	if err = json.Unmarshal([]byte(raw), &result); err != nil { // json-err-tolerated: treat corrupt cached reach probe as cache miss
		slog.ErrorContext(r.ctx, "loadReach decode failed", "node_id", id, "err", sanitizeReasonError(err))
		return reachResult{}, false
	}
	return result, true
}

func (s *Server) loadReachBound(ctx context.Context, id int, binding string) (reachResult, bool) {
	return s.liveNodeViewReader(ctx).loadReachBound(id, binding)
}

func (r nodeViewReader) loadReachBound(id int, binding string) (reachResult, bool) {
	if binding == "" {
		return reachResult{}, false
	}
	result, ok := r.readReach(id)
	if !ok || result.Binding == "" || result.Binding != binding {
		return reachResult{}, false
	}
	return result, true
}

func (s *Server) loadReach(ctx context.Context, id int) (reachResult, bool) {
	return s.liveNodeViewReader(ctx).loadReach(id, nil, nil)
}

func (r nodeViewReader) loadReach(id int, n *ent.Node, g *ent.Gate) (reachResult, bool) {
	result, ok := r.readReach(id)
	if !ok || result.Binding == "" {
		return reachResult{}, false
	}
	var err error
	if n == nil {
		n, err = r.node(id)
		if err != nil {
			return reachResult{}, false
		}
	}
	if g == nil {
		g, err = r.gate(n.GateID)
		if err != nil {
			return reachResult{}, false
		}
	}
	binding, err := r.probeFingerprint(n, g)
	if err != nil || result.Binding != binding {
		return reachResult{}, false
	}
	return result, true
}

// nodeObservation 是一条绑定当前配置指纹的连通结论。
type nodeObservation struct {
	Status string // ok / failed / unknown
	Why    string
	At     time.Time
	Source string // "reach" / "test"
	Reach  *reachResult
	Test   *nodeTestResult
}

func (o nodeObservation) verdict() bool { return o.Status == "ok" || o.Status == "failed" }

func (o nodeObservation) toReachResult() *reachResult {
	if o.Source == "reach" && o.Reach != nil {
		r := *o.Reach
		return &r
	}
	res := &reachResult{Status: o.Status, Why: o.Why, At: o.At}
	if o.Test != nil {
		res.Binding, res.TraceID = o.Test.Binding, o.Test.TraceID
	}
	return res
}

// latestNodeObservation 是节点可用性（AI 专线成员、订阅输出、池计数、单点告警与管理端诊断）的唯一观测读取入口：
// 合并后台外部连接检查（reach:node:）与手动或批量实测（test:node:），两者都只认当前配置指纹。
// 明确结论（ok / failed）里取较新的一条；没有明确结论时退回后台检查的「未知」；什么都没有返回 false。
// 较新的「未知」不覆盖较旧的明确失败：未知只说明这次没测准，失败要等新的明确结论或配置变化才解除。
func (s *Server) latestNodeObservation(ctx context.Context, n *ent.Node, g *ent.Gate) (nodeObservation, bool) {
	return s.liveNodeViewReader(ctx).latestNodeObservation(n, g)
}

func (r nodeViewReader) latestNodeObservation(n *ent.Node, g *ent.Gate) (nodeObservation, bool) {
	binding, err := r.probeFingerprint(n, g)
	if err != nil || binding == "" {
		return nodeObservation{}, false
	}
	var obs []nodeObservation
	if reach, ok := r.loadReachBound(n.ID, binding); ok {
		status := reach.Status
		if status != "ok" && status != "failed" {
			status = "unknown"
		}
		reachCopy := reach
		obs = append(obs, nodeObservation{Status: status, Why: reach.Why, At: reach.At, Source: "reach", Reach: &reachCopy})
	}
	if t, ok := r.loadBoundNodeTest(n, g, binding); ok {
		testCopy := t
		o := nodeObservation{Status: "ok", At: t.At, Source: "test", Test: &testCopy}
		if t.Status == "failed" {
			o.Status, o.Why = "failed", firstNonEmpty(t.Why, "节点实测未通过")
		}
		obs = append(obs, o)
	}
	return mergeNodeObservations(obs)
}

// mergeNodeObservations 在明确结论里取最新；同一时刻失败优先。
func mergeNodeObservations(obs []nodeObservation) (nodeObservation, bool) {
	var best nodeObservation
	found := false
	for _, o := range obs {
		switch {
		case !found:
			best, found = o, true
		case o.verdict() != best.verdict():
			if o.verdict() {
				best = o
			}
		case o.At.After(best.At), o.At.Equal(best.At) && o.Status == "failed":
			best = o
		}
	}
	return best, found
}

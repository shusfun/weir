package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/ai"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

type edgeDraftKey struct{}

type edgeGuardError struct {
	Code    string
	Message string
	Err     error
}

func (e *edgeGuardError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code != "" && e.Message != "" {
		return e.Code + ": " + e.Message
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Code != "" {
		return e.Code
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "edge_guard_failed"
}

func (e *edgeGuardError) Unwrap() error { return e.Err }

func newEdgeGuardErr(code, msg string) error {
	return &edgeGuardError{Code: code, Message: msg}
}

var errEdgeDraftStale error = &edgeGuardError{Code: "edge_draft_stale", Message: "优选入口或关联节点已变更"}

type edgeDraftSnapshot struct {
	PoolRevision        int                          `json:"pool_revision"`
	CandidateCode       string                       `json:"candidate_code,omitempty"`
	PrevState           contracts.EdgeCandidateState `json:"prev_state,omitempty"`
	PrevQuarantineCount int                          `json:"prev_quarantine_count,omitempty"`
	PrevStateReason     string                       `json:"prev_state_reason,omitempty"`
	TargetState         contracts.EdgeCandidateState `json:"target_state,omitempty"`
	PolicyBefore        *contracts.EdgePoolPolicy    `json:"policy_before,omitempty"`
	NodeVersion         string                       `json:"node_version"`
	NodeIDs             []int                        `json:"node_ids"`
	Mode                string                       `json:"mode"`
	CDNHost             any                          `json:"cdn_host,omitempty"`
}

type edgeDraftGuard struct {
	poolID, poolRevision  int
	nodeID                int
	nodeVersion           string
	nodeIDs               []int
	checkMembership       bool
	savedPool             *ent.EdgePool
	savedNode             *ent.Node
	newCandidateCode      string
	newCandidateCreated   bool
	newCandidatePrevState contracts.EdgeCandidateState
	savedTargetState      contracts.EdgeCandidateState
}

func edgeNodeVersion(n *ent.Node) string {
	return version([]any{n.ID, n.GateID, n.Name, n.Enabled, n.Role, n.Protocol, n.Kernel, nodePort(n), n.Settings, n.CertID, n.ExitID, n.EdgeMode, n.EdgePoolID})
}

func edgeNodeIDs(ctx context.Context, db *ent.Client, id int) ([]int, error) {
	return db.Node.Query().Where(node.EdgePoolIDEQ(id)).Order(node.ByID()).IDs(ctx)
}

func (g *edgeDraftGuard) checkNode(ctx context.Context, db *ent.Client, id int) error {
	n, err := db.Node.Get(ctx, id)
	if err != nil {
		return err
	}
	p, err := db.EdgePool.Get(ctx, g.poolID)
	if err != nil {
		return err
	}
	if g.nodeVersion != edgeNodeVersion(n) || g.poolRevision != p.Revision {
		return errEdgeDraftStale
	}
	return nil
}

func (g *edgeDraftGuard) checkPool(ctx context.Context, db *ent.Client, id, revision int) error {
	if g.poolID != id || g.poolRevision != revision {
		return errEdgeDraftStale
	}
	if g.checkMembership {
		ids, err := edgeNodeIDs(ctx, db, id)
		if err != nil {
			return err
		}
		if !slices.Equal(ids, g.nodeIDs) {
			return errEdgeDraftStale
		}
		if g.nodeID > 0 {
			n, err := db.Node.Get(ctx, g.nodeID)
			if err != nil {
				return err
			}
			if edgeNodeVersion(n) != g.nodeVersion {
				return errEdgeDraftStale
			}
		}
	}
	return nil
}

func edgeStepTarget(st *DraftStep) (nodeID, poolID int, code string) {
	code, _ = st.Args["candidate_code"].(string)
	return intArg(st.Args, "node_id"), intArg(st.Args, "edge_pool_id"), strings.ToLower(strings.TrimSpace(code))
}

func rejectLegacyEdgeArgs(args map[string]any) error {
	if args == nil {
		return nil
	}
	if _, legacy := args["shadow_min_users"]; legacy {
		return newEdgeGuardErr("legacy_draft_schema_outdated", "参数 shadow_min_users 已废弃，请改用 min_users 重新生成草稿")
	}
	return nil
}

func edgePolicyReqFromArgs(args map[string]any) edgePoolRequest {
	var req edgePoolRequest
	if v, ok := args["top_k"].(float64); ok {
		n := int(v)
		req.TopK = &n
	}
	if v, ok := args["explore_ratio_pct"].(float64); ok {
		n := int(v)
		req.ExploreRatioPct = &n
	}
	if v, ok := args["min_users"].(float64); ok {
		n := int(v)
		req.MinUsers = &n
	}
	if v, ok := args["min_goodput_bps"].(float64); ok {
		gp := int64(v)
		req.MinGoodputBps = &gp
	}
	if v, ok := args["auto_adopt_probed"].(bool); ok {
		req.AutoAdoptProbed = &v
	}
	if v, ok := args["auto_promote"].(bool); ok {
		req.AutoPromote = &v
	}
	if v, ok := args["auto_quarantine"].(bool); ok {
		req.AutoQuarantine = &v
	}
	return req
}

func parseDraftOptionalPort(args map[string]any) (*int, error) {
	if args == nil {
		return nil, nil
	}
	raw, exists := args["port"]
	if !exists || raw == nil {
		return nil, nil
	}
	var p int
	switch v := raw.(type) {
	case float64:
		if v != float64(int(v)) {
			return nil, newEdgeGuardErr("invalid_edge_candidate_port", "候选端口必须为 0–65535 的整数")
		}
		p = int(v)
	case int:
		p = v
	default:
		return nil, newEdgeGuardErr("invalid_edge_candidate_port", "候选端口必须为 0–65535 的整数")
	}
	if !contracts.ValidEdgeCandidatePort(p) {
		return nil, newEdgeGuardErr("invalid_edge_candidate_port", "候选端口必须为 0–65535 的整数")
	}
	return &p, nil
}

func resolveEdgeCandidateSelector(cands []*ent.EdgeCandidate, candCode, rawAddr string, explicitPort *int, rawLabel string) (*ent.EdgeCandidate, error) {
	code := strings.ToLower(strings.TrimSpace(candCode))
	if code != "" {
		for _, cd := range cands {
			if cd.Code == code {
				return cd, nil
			}
		}
		return nil, newEdgeGuardErr("edge_candidate_not_found", "指定的候选不存在")
	}
	if addrTrim := strings.TrimSpace(rawAddr); addrTrim != "" {
		norm, port, parseCode := resolveCandidateAddrPort(addrTrim, explicitPort)
		if parseCode != "" {
			if parseCode == "invalid_edge_candidate_port" {
				return nil, newEdgeGuardErr(parseCode, "候选端口无效或与地址端口冲突")
			}
			return nil, newEdgeGuardErr("invalid_edge_candidate_addr", "候选公网地址无效或不属于公网地址")
		}
		if port > 0 || explicitPort != nil {
			for _, cd := range cands {
				if cd.Addr == norm && cd.Port == port {
					return cd, nil
				}
			}
			return nil, nil
		}
		var matches []*ent.EdgeCandidate
		for _, cd := range cands {
			if cd.Addr == norm {
				matches = append(matches, cd)
			}
		}
		switch len(matches) {
		case 0:
			return nil, nil
		case 1:
			return matches[0], nil
		default:
			return nil, newEdgeGuardErr("edge_candidate_ambiguous", "多个候选使用了相同地址的不同端口，请指定 port 或 candidate_code")
		}
	}
	if labelTrim := strings.TrimSpace(rawLabel); labelTrim != "" {
		var matches []*ent.EdgeCandidate
		for _, cd := range cands {
			if strings.EqualFold(strings.TrimSpace(cd.Label), labelTrim) {
				matches = append(matches, cd)
			}
		}
		switch len(matches) {
		case 0:
			return nil, newEdgeGuardErr("edge_candidate_not_found", "未找到匹配标签的候选")
		case 1:
			return matches[0], nil
		default:
			return nil, newEdgeGuardErr("edge_candidate_ambiguous", "多个候选使用了相同标签，请改用 candidate_code 或 addr 指定")
		}
	}
	return nil, nil
}

func planEdgeChange(ctx context.Context, s *Server, p *planCtx, st *DraftStep) error {
	if err := rejectLegacyEdgeArgs(st.Args); err != nil {
		return err
	}
	nodeID, poolID, candCode := edgeStepTarget(st)
	if p.edgeTargets[poolID] {
		return newEdgeGuardErr("edge_draft_duplicate_pool", "一份草稿中同一优选入口池只能调整一次")
	}
	if p.edgeTargets == nil {
		p.edgeTargets = map[int]bool{}
	}
	p.edgeTargets[poolID] = true
	pool, err := s.Store.Ent.EdgePool.Get(ctx, poolID)
	if err != nil {
		if ent.IsNotFound(err) {
			return newEdgeGuardErr("edge_pool_not_found", "指定的优选入口池不存在")
		}
		return err
	}
	var n *ent.Node
	if nodeID > 0 {
		n, err = s.Store.Ent.Node.Get(ctx, nodeID)
		if err != nil {
			if ent.IsNotFound(err) {
				return newEdgeGuardErr("node_not_found", "指定的节点不存在")
			}
			return err
		}
		if !n.Enabled || !supportsNodeEdge(n) {
			return newEdgeGuardErr("edge_node_unsupported", "节点未启用或协议不支持 Cloudflare 优选")
		}
	}
	cands, err := s.nodeEdgeCandidates(ctx, poolID)
	if err != nil {
		return err
	}
	before := &edgeDraftSnapshot{PoolRevision: pool.Revision, CandidateCode: candCode}
	guard := &edgeDraftGuard{poolID: pool.ID, poolRevision: pool.Revision, nodeID: nodeID}
	if n != nil {
		before.NodeVersion = edgeNodeVersion(n)
		before.Mode = n.EdgeMode
		before.CDNHost = n.Settings["cdn_host"]
		guard.nodeVersion = before.NodeVersion
	}
	activeCount := 0
	var matched *ent.EdgeCandidate
	for _, cd := range cands {
		if cd.State == edgecandidate.StateActive {
			activeCount++
		}
		if candCode != "" && cd.Code == candCode {
			matched = cd
		}
	}
	switch st.Action {
	case "edge.enable":
		if n == nil {
			return newEdgeGuardErr("edge_node_required", "启用优选需要指定节点")
		}
		if n.EdgePoolID != nil || (n.EdgeMode != "" && n.EdgeMode != "off") || activeCount == 0 {
			return newEdgeGuardErr("edge_enable_precondition_failed", "仅能为尚未启用优选的节点绑定有活跃候选的池")
		}
		before.NodeIDs = []int{nodeID}
		actor, err := s.systemActor(ctx)
		if err != nil {
			return err
		}
		actor.Request = actor.Request.WithContext(context.WithValue(ctx, edgeDraftKey{}, guard))
		body := map[string]any{"edge_mode": "edge+direct", "edge_pool_id": poolID, "settings": map[string]any{"cdn_host": st.Args["cdn_host"]}, "skip_probe": true}
		if code, out := call(actor, s.updateNodeNow, "PATCH", pathOf("id", itoa(nodeID)), nil, body, true); code >= 400 {
			return handlerError(code, out)
		}
	case "edge.pool.adopt_candidate":
		if n != nil && (n.EdgePoolID == nil || *n.EdgePoolID != poolID || n.EdgeMode == "off" || n.EdgeMode == "") {
			return newEdgeGuardErr("edge_node_pool_mismatch", "节点未使用所选优选入口池")
		}
		rawAddr, _ := st.Args["addr"].(string)
		rawLabel, _ := st.Args["label"].(string)
		explicitPort, pErr := parseDraftOptionalPort(st.Args)
		if pErr != nil {
			return pErr
		}
		sel, selErr := resolveEdgeCandidateSelector(cands, candCode, rawAddr, explicitPort, rawLabel)
		if selErr != nil {
			return selErr
		}
		if sel != nil {
			matched = sel
			candCode = sel.Code
			before.CandidateCode = sel.Code
		}
		toState := contracts.EdgeCandidateShadow
		if rawState, _ := st.Args["state"].(string); strings.TrimSpace(rawState) != "" {
			toState = contracts.EdgeCandidateState(strings.TrimSpace(rawState))
		} else if matched != nil && (matched.State == edgecandidate.StateShadow || matched.State == edgecandidate.StateQuarantined) {
			toState = contracts.EdgeCandidateActive
		}
		if toState != contracts.EdgeCandidateShadow && toState != contracts.EdgeCandidateActive {
			return newEdgeGuardErr("invalid_candidate_state", "采纳候选目标状态只能为 shadow 或 active")
		}
		before.TargetState = toState
		if matched != nil {
			fromState := contracts.EdgeCandidateState(matched.State)
			if !contracts.CanTransitionEdgeCandidate(fromState, toState) {
				return newEdgeGuardErr("invalid_candidate_transition", fmt.Sprintf("候选当前状态 %s 不能迁移为 %s", fromState, toState))
			}
			before.PrevState = fromState
			before.PrevQuarantineCount = matched.QuarantineCount
			before.PrevStateReason = matched.StateReason
		} else {
			if _, _, parseCode := resolveCandidateAddrPort(rawAddr, explicitPort); parseCode != "" {
				if parseCode == "invalid_edge_candidate_port" {
					return newEdgeGuardErr(parseCode, "候选端口无效或与地址端口冲突")
				}
				return newEdgeGuardErr("invalid_edge_candidate_addr", "采纳候选须提供有效的公网地址 addr 或既有 candidate_code / 唯一 label")
			}
		}
		before.NodeIDs, err = edgeNodeIDs(ctx, s.Store.Ent, poolID)
		if err != nil {
			return err
		}
		guard.nodeIDs, guard.checkMembership = before.NodeIDs, true
	case "edge.pool.update_policy":
		if n != nil && (n.EdgePoolID == nil || *n.EdgePoolID != poolID || n.EdgeMode == "off" || n.EdgeMode == "") {
			return newEdgeGuardErr("edge_node_pool_mismatch", "节点未使用所选优选入口池")
		}
		curPolicy := edgePoolPolicyFromEnt(pool)
		nextPolicy, err := applyPoolPolicyPatch(curPolicy, edgePolicyReqFromArgs(st.Args))
		if err != nil {
			return newEdgeGuardErr("invalid_edge_pool_policy", err.Error())
		}
		if nextPolicy == curPolicy {
			return newEdgeGuardErr("edge_policy_unchanged", "草稿与入口池当前的策略相同")
		}
		before.PolicyBefore = &curPolicy
		before.NodeIDs, err = edgeNodeIDs(ctx, s.Store.Ent, poolID)
		if err != nil {
			return err
		}
		guard.nodeIDs, guard.checkMembership = before.NodeIDs, true
	case "edge.pool.retire_candidate":
		if n != nil && (n.EdgePoolID == nil || *n.EdgePoolID != poolID || n.EdgeMode == "off" || n.EdgeMode == "") {
			return newEdgeGuardErr("edge_node_pool_mismatch", "节点未使用所选优选入口池")
		}
		rawAddr, _ := st.Args["addr"].(string)
		rawLabel, _ := st.Args["label"].(string)
		explicitPort, pErr := parseDraftOptionalPort(st.Args)
		if pErr != nil {
			return pErr
		}
		sel, selErr := resolveEdgeCandidateSelector(cands, candCode, rawAddr, explicitPort, rawLabel)
		if selErr != nil {
			return selErr
		}
		if sel == nil {
			return newEdgeGuardErr("edge_candidate_not_found", "指定的候选不存在")
		}
		matched = sel
		candCode = sel.Code
		before.CandidateCode = sel.Code
		fromState := contracts.EdgeCandidateState(matched.State)
		if !contracts.CanTransitionEdgeCandidate(fromState, contracts.EdgeCandidateRetired) {
			return newEdgeGuardErr("invalid_candidate_transition", fmt.Sprintf("候选当前状态 %s 不能迁移为 retired", fromState))
		}
		before.NodeIDs, err = edgeNodeIDs(ctx, s.Store.Ent, poolID)
		if err != nil {
			return err
		}
		if fromState == contracts.EdgeCandidateActive && activeCount <= 1 && len(before.NodeIDs) > 0 {
			return newEdgeGuardErr("edge_last_active_protected", "入口池至少要保留一个活跃候选")
		}
		before.PrevState = fromState
		before.PrevQuarantineCount = matched.QuarantineCount
		before.PrevStateReason = matched.StateReason
		before.TargetState = contracts.EdgeCandidateRetired
		guard.nodeIDs, guard.checkMembership = before.NodeIDs, true
	default:
		return newEdgeGuardErr("edge_unsupported_action", fmt.Sprintf("不支持的优选草稿动作 %s", st.Action))
	}
	if p.confirm && st.EdgeBefore != nil && (st.EdgeBefore.NodeVersion != before.NodeVersion || st.EdgeBefore.PoolRevision != before.PoolRevision || !slices.Equal(st.EdgeBefore.NodeIDs, before.NodeIDs)) {
		return errEdgeDraftStale
	}
	st.EdgeBefore = before
	st.Preview = []string{fmt.Sprintf("入口池 #%d，版本 %d，涉及 %d 个节点；复测未确认或冲突时回退", poolID, pool.Revision, len(before.NodeIDs))}
	for i := range st.Fields {
		f := &st.Fields[i]
		if f.Key == "candidate_code" && matched != nil {
			f.Before = matched.Code + " (" + string(matched.State) + ")"
		}
	}
	return nil
}

func execEdgeChange(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
	if err := rejectLegacyEdgeArgs(st.Args); err != nil {
		return nil, err
	}
	resolved, err := resolveStepArgs(x, findEdgeCapParams(st.Action), st.Args)
	if err != nil {
		return nil, err
	}
	tempStep := *st
	tempStep.Args = resolved
	nodeID, poolID, candCode := edgeStepTarget(&tempStep)
	before := st.EdgeBefore
	if before == nil {
		return nil, errEdgeDraftStale
	}
	if candCode == "" && before.CandidateCode != "" {
		candCode = before.CandidateCode
	}
	finish := operationStage(ctx, "edge.draft.apply", "node_id", nodeID, "edge_pool_id", poolID)
	guard := &edgeDraftGuard{poolID: poolID, poolRevision: before.PoolRevision, nodeID: nodeID, nodeVersion: before.NodeVersion, nodeIDs: before.NodeIDs, checkMembership: st.Action != "edge.enable", savedTargetState: before.TargetState}
	actor := x.actor.Copy()
	actor.Request = x.actor.Request.WithContext(context.WithValue(ctx, edgeDraftKey{}, guard))
	var applyErr error
	var statusCode int
	var out map[string]any
	reason, _ := resolved["reason"].(string)
	if strings.TrimSpace(reason) == "" {
		reason = "draft:" + st.Action
	}
	switch st.Action {
	case "edge.enable":
		body := map[string]any{"edge_mode": "edge+direct", "edge_pool_id": poolID, "settings": map[string]any{"cdn_host": resolved["cdn_host"]}, "skip_probe": true}
		statusCode, out = call(actor, s.updateNodeNow, "PATCH", pathOf("id", itoa(nodeID)), nil, body, false)
		if statusCode >= 400 {
			applyErr = handlerError(statusCode, out)
		}
	case "edge.pool.update_policy":
		if before.PolicyBefore == nil {
			return nil, errEdgeDraftStale
		}
		applyErr = s.withEntTx(ctx, func(tx *ent.Tx) error {
			if err := guard.checkPool(ctx, tx.Client(), poolID, before.PoolRevision); err != nil {
				return err
			}
			curPool, err := tx.EdgePool.Get(ctx, poolID)
			if err != nil {
				return err
			}
			nextPolicy, err := applyPoolPolicyPatch(edgePoolPolicyFromEnt(curPool), edgePolicyReqFromArgs(resolved))
			if err != nil {
				return newEdgeGuardErr("invalid_edge_pool_policy", err.Error())
			}
			n, err := tx.EdgePool.Update().
				Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(before.PoolRevision)).
				SetTopK(nextPolicy.TopK).
				SetExploreRatioPct(nextPolicy.ExploreRatioPct).
				SetMinUsers(nextPolicy.MinUsers).
				SetMinGoodputBps(nextPolicy.MinGoodputBps).
				SetAutoAdoptProbed(nextPolicy.AutoAdoptProbed).
				SetAutoPromote(nextPolicy.AutoPromote).
				SetAutoQuarantine(nextPolicy.AutoQuarantine).
				AddRevision(1).
				Save(ctx)
			if err != nil {
				return err
			}
			if n == 0 {
				return errEdgePoolConflict
			}
			p, err := tx.EdgePool.Get(ctx, poolID)
			if err == nil {
				guard.savedPool = p
			}
			return err
		})
	case "edge.pool.adopt_candidate":
		toState := before.TargetState
		if toState == "" {
			toState = contracts.EdgeCandidateShadow
		}
		applyErr = s.withEntTx(ctx, func(tx *ent.Tx) error {
			if err := guard.checkPool(ctx, tx.Client(), poolID, before.PoolRevision); err != nil {
				return err
			}
			if candCode != "" {
				updated, err := transitionCandidateStateTx(ctx, tx, poolID, before.PoolRevision, candCode, toState, reason, "dsh")
				if err != nil {
					return err
				}
				guard.newCandidateCode = updated.Code
				guard.newCandidatePrevState = before.PrevState
			} else {
				rawAddr, _ := resolved["addr"].(string)
				explicitPort, pErr := parseDraftOptionalPort(resolved)
				if pErr != nil {
					return pErr
				}
				addr, port, parseCode := resolveCandidateAddrPort(rawAddr, explicitPort)
				if parseCode != "" {
					if parseCode == "invalid_edge_candidate_port" {
						return newEdgeGuardErr(parseCode, "无效的优选候选端口")
					}
					return newEdgeGuardErr("invalid_edge_candidate_addr", "无效的优选候选公网地址")
				}
				n, err := tx.EdgePool.Update().Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(before.PoolRevision)).AddRevision(1).Save(ctx)
				if err != nil {
					return err
				}
				if n == 0 {
					return errEdgePoolConflict
				}
				code, gErr := generateEdgeCandidateCode(ctx, tx, poolID)
				if gErr != nil {
					return gErr
				}
				label, _ := resolved["label"].(string)
				label = strings.TrimSpace(label)
				if label == "" {
					label = formatEdgeAddrPort(addr, port)
				}
				coloHint, _ := resolved["colo_hint"].(string)
				if _, cErr := tx.EdgeCandidate.Create().
					SetPoolID(poolID).
					SetCode(code).
					SetAddr(addr).
					SetPort(port).
					SetLabel(label).
					SetColoHint(strings.TrimSpace(coloHint)).
					SetState(edgecandidate.State(toState)).
					SetSource("draft").
					SetLastStateAt(time.Now().UTC()).
					SetStateReason(reason).
					Save(ctx); cErr != nil {
					return cErr
				}
				guard.newCandidateCode = code
				guard.newCandidateCreated = true
			}
			p, err := tx.EdgePool.Get(ctx, poolID)
			if err == nil {
				guard.savedPool = p
			}
			return err
		})
	case "edge.pool.retire_candidate":
		applyErr = s.withEntTx(ctx, func(tx *ent.Tx) error {
			if err := guard.checkPool(ctx, tx.Client(), poolID, before.PoolRevision); err != nil {
				return err
			}
			updated, err := transitionCandidateStateTx(ctx, tx, poolID, before.PoolRevision, candCode, contracts.EdgeCandidateRetired, reason, "dsh")
			if err != nil {
				return err
			}
			guard.newCandidateCode = updated.Code
			guard.newCandidatePrevState = before.PrevState
			p, err := tx.EdgePool.Get(ctx, poolID)
			if err == nil {
				guard.savedPool = p
			}
			return err
		})
	default:
		applyErr = newEdgeGuardErr("edge_unsupported_action", fmt.Sprintf("不支持的优选草稿动作 %s", st.Action))
	}
	if applyErr == nil && st.Action != "edge.enable" {
		_ = s.afterEdgePoolMutation(ctx, poolID)
	}
	undo := func(ctx context.Context) (err error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		finish := operationStage(ctx, "edge.draft.rollback", "node_id", nodeID, "edge_pool_id", poolID)
		defer func() { finish(err) }()
		restore := &edgeDraftGuard{poolID: poolID, poolRevision: guard.poolRevision}
		rActor := x.actor.Copy()
		rActor.Request = x.actor.Request.WithContext(context.WithValue(ctx, edgeDraftKey{}, restore))
		if guard.savedNode != nil {
			restore.nodeVersion = edgeNodeVersion(guard.savedNode)
			body := map[string]any{"edge_mode": firstNonEmpty(before.Mode, "off"), "settings": map[string]any{"cdn_host": before.CDNHost}, "skip_probe": true}
			code, out := call(rActor, s.updateNodeNow, "PATCH", pathOf("id", itoa(nodeID)), nil, body, false)
			if code >= 400 {
				return handlerError(code, out)
			}
		} else if guard.savedPool != nil {
			if err := s.withEntTx(ctx, func(tx *ent.Tx) error {
				p, err := tx.EdgePool.Get(ctx, poolID)
				if err != nil {
					return err
				}
				if p.Revision != guard.savedPool.Revision {
					return errEdgeDraftStale
				}
				if guard.checkMembership {
					ids, err := edgeNodeIDs(ctx, tx.Client(), poolID)
					if err != nil {
						return err
					}
					if !slices.Equal(ids, guard.nodeIDs) {
						return errEdgeDraftStale
					}
					if guard.nodeID > 0 {
						n, err := tx.Node.Get(ctx, guard.nodeID)
						if err != nil {
							return err
						}
						if edgeNodeVersion(n) != guard.nodeVersion {
							return errEdgeDraftStale
						}
					}
				}
				switch st.Action {
				case "edge.pool.update_policy":
					pb := before.PolicyBefore
					n, err := tx.EdgePool.Update().
						Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(guard.savedPool.Revision)).
						SetTopK(pb.TopK).
						SetExploreRatioPct(pb.ExploreRatioPct).
						SetMinUsers(pb.MinUsers).
						SetMinGoodputBps(pb.MinGoodputBps).
						SetAutoAdoptProbed(pb.AutoAdoptProbed).
						SetAutoPromote(pb.AutoPromote).
						SetAutoQuarantine(pb.AutoQuarantine).
						AddRevision(1).
						Save(ctx)
					if err != nil {
						return err
					}
					if n == 0 {
						return errEdgePoolConflict
					}
				case "edge.pool.adopt_candidate":
					if guard.newCandidateCreated {
						n, err := tx.EdgePool.Update().Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(guard.savedPool.Revision)).AddRevision(1).Save(ctx)
						if err != nil {
							return err
						}
						if n == 0 {
							return errEdgePoolConflict
						}
						if _, dErr := tx.EdgeCandidate.Delete().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.CodeEQ(guard.newCandidateCode)).Exec(ctx); dErr != nil {
							return dErr
						}
					} else if guard.newCandidatePrevState != "" {
						if err := restoreEdgeCandidateStateTx(ctx, tx, poolID, guard.savedPool.Revision, guard.newCandidateCode, before); err != nil {
							return err
						}
					}
				case "edge.pool.retire_candidate":
					if err := restoreEdgeCandidateStateTx(ctx, tx, poolID, guard.savedPool.Revision, candCode, before); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				return err
			}
			_ = s.afterEdgePoolMutation(ctx, poolID)
		}
		return nil
	}
	if applyErr != nil {
		err := errors.Join(applyErr, undo(context.WithoutCancel(ctx)))
		finish(err)
		return nil, err
	}
	st.edgeAfter = guard
	finish(nil)
	return undo, nil
}

func findEdgeCapParams(action string) []Param {
	for _, c := range edgeCapabilities() {
		if c.Name == action {
			return c.Params
		}
	}
	return nil
}

func restoreEdgeCandidateStateTx(ctx context.Context, tx *ent.Tx, poolID, expectedRev int, code string, before *edgeDraftSnapshot) error {
	prev := before.PrevState
	if prev == "" {
		return nil
	}
	cand, err := tx.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.CodeEQ(code)).Only(ctx)
	if err != nil {
		return err
	}
	cur := contracts.EdgeCandidateState(cand.State)
	switch {
	case prev == contracts.EdgeCandidateProposed || cur == contracts.EdgeCandidateProposed:
		n, err := tx.EdgePool.Update().Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(expectedRev)).AddRevision(1).Save(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return errEdgePoolConflict
		}
	case contracts.CanTransitionEdgeCandidate(cur, prev):
		if _, err := transitionCandidateStateTx(ctx, tx, poolID, expectedRev, code, prev, "rollback", "dsh"); err != nil {
			return err
		}
	default:
		if _, err := transitionCandidateStateTx(ctx, tx, poolID, expectedRev, code, contracts.EdgeCandidateShadow, "rollback", "dsh"); err != nil {
			return err
		}
		if prev != contracts.EdgeCandidateShadow {
			if _, err := transitionCandidateStateTx(ctx, tx, poolID, 0, code, prev, "rollback", "dsh"); err != nil {
				return err
			}
		}
	}
	return tx.EdgeCandidate.UpdateOneID(cand.ID).
		SetState(edgecandidate.State(prev)).
		SetQuarantineCount(before.PrevQuarantineCount).
		SetStateReason(before.PrevStateReason).
		Exec(ctx)
}

func proposeEdgeChange(ctx context.Context, s *Server, origin DraftOrigin, args map[string]any) (any, error) {
	if _, err := draftPolicy(origin); err != nil {
		return nil, err
	}
	if err := rejectLegacyEdgeArgs(args); err != nil {
		return nil, err
	}
	action, _ := args["action"].(string)
	explain, _ := args["explain"].(string)
	if strings.TrimSpace(explain) == "" {
		return nil, errors.New("请填写起草理由")
	}
	stepArgs := map[string]any{}
	for k, v := range args {
		if k != "action" && k != "explain" && k != "dry_run" {
			stepArgs[k] = v
		}
	}
	step := DraftStep{Action: action, Args: stepArgs}
	if args["dry_run"] == false {
		d, err := s.submitActionDraft(ctx, origin, explain, []DraftStep{step})
		if err != nil {
			return nil, err
		}
		return map[string]any{"draft_id": d.ID, "status": "pending_confirmation", "dry_run": false}, nil
	}
	d := &Draft{Origin: origin, Steps: []DraftStep{step}}
	if err := s.planDraft(ctx, d, false); err != nil {
		return nil, err
	}
	return map[string]any{"dry_run": true, "preview": d.Steps[0].Preview}, nil
}

// invoke 以确认者的身份调用手动操作的处理函数：同一份校验、同一份写入、同一条审计。
// 请求只在进程内构造，不经过路由，外部无法伪造。
func invoke(x *execCtx, handler gin.HandlerFunc, method string, params gin.Params, body any) (int, map[string]any) {
	return call(x.actor, handler, method, params, nil, body, false)
}

// call 在进程内调用处理函数。dry 为真时只校验并预演；需要持久任务的实测留到确认时，第一次写入之前
// 用 dryRun 返回预演并停下（没接入试运行的处理函数不能登记成草稿能力，见 capability_ops.go）。
func call(actor *gin.Context, handler gin.HandlerFunc, method string, params gin.Params, query url.Values, body any, dry bool) (int, map[string]any) {
	b, err := json.Marshal(body)
	if err != nil { // json-err-tolerated: returns explicit HTTP 500 encode_failed response instead of invoking handler
		slog.Error("draft step request encode failed", "method", method, "err", sanitizeReasonError(err))
		return 500, map[string]any{"error": "encode_failed"}
	}
	// 在后台任务里（确认草稿）时，处理函数的步骤照常报给这个任务，标题与提交由外层决定
	c, w, err := newDetachedJSONContext(context.WithValue(actor.Request.Context(), nestedKey{}, true), method, "/internal?"+query.Encode(), strings.NewReader(string(b)))
	if err != nil {
		slog.Error("draft step request build failed", "method", method, "err", sanitizeReasonError(err))
		return 500, map[string]any{"error": "request_failed"}
	}
	c.Request.RemoteAddr = actor.Request.RemoteAddr
	for _, h := range []string{"X-Forwarded-For", "X-Real-IP"} {
		if v := actor.GetHeader(h); v != "" {
			c.Request.Header.Set(h, v)
		}
	}
	c.Params = params
	for _, k := range []string{"user_id", "account", "role", "session_key", "session", "trace_id", "request_id", "span_id"} {
		if v, ok := actor.Get(k); ok {
			c.Set(k, v)
		}
	}
	if dry {
		markPreview(c)
	}
	handler(c)
	c.Writer.WriteHeaderNow()
	var out map[string]any
	if rawBody := w.Body.Bytes(); len(rawBody) > 0 {
		if err := json.Unmarshal(rawBody, &out); err != nil { // json-err-tolerated: handler already wrote raw HTTP response; status code is preserved for caller
			slog.Error("draft step response decode failed", "method", method, "status", w.Code, "err", sanitizeReasonError(err))
		}
	}
	// 进程内调用不经过请求日志中间件：处理函数的 5xx 在这里记下真实原因，编号用外层请求或 MCP 调用的排查编号。
	if w.Code >= 500 {
		attrs := []any{"trace", firstNonEmpty(actor.GetString("request_id"), traceOf(actor.Request.Context())), "method", method, "status", w.Code, "dry_run", dry, "code", c.GetString("error_code")}
		if len(c.Errors) > 0 {
			attrs = append(attrs, "err", redact(strings.Join(c.Errors.Errors(), "; ")))
		}
		slog.Error("draft step handler failed", attrs...)
	}
	return w.Code, out
}

// systemActor 是试运行与只读调用用的身份：没有登录会话，来源是本机回环。
// 只读和试运行不写数据，审计里的操作者以确认时点确认的管理员为准。
func systemActor(ctx context.Context) *gin.Context { return newDetachedSystemContext(ctx) }

// MCP 的只读与预演只向管理员开放；使用仍有效的管理员身份复用手动接口的归属检查。
func (s *Server) systemActor(ctx context.Context) (*gin.Context, error) {
	u, err := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin), user.EnabledEQ(true)).Order(ent.Asc(user.FieldID)).First(ctx)
	if err != nil {
		return nil, err
	}
	c := systemActor(ctx)
	c.Set("account", u)
	c.Set("user_id", u.ID)
	c.Set("role", string(u.Role))
	if trace, ok := ctx.Value(httpTraceKey{}).(httpTrace); ok {
		c.Set("trace_id", trace.ID)
		c.Set("span_id", trace.Span)
	}
	return c, nil
}

const dryRunKey = "weir_dry_run"

type previewKey struct{}

func markPreview(c *gin.Context) {
	c.Set(dryRunKey, true)
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), previewKey{}, true))
}

func isPreview(ctx context.Context) bool {
	v, _ := ctx.Value(previewKey{}).(bool)
	return v
}

// dryResult 是试运行的预演：Pin 是系统这次替草稿定下的值（自动分配的端口、实测选中的伪装目标），
// 写回草稿参数，确认时原样使用、不再重新挑选；Preview 是给人看的预演；Result 是实测结果（如延迟）。
type dryResult struct {
	Pin     map[string]any `json:"pin,omitempty"`
	Preview []string       `json:"preview,omitempty"`
	Result  map[string]any `json:"result,omitempty"`
	Impact  *subImpact     `json:"impact,omitempty"`
}

// dryRun 在处理函数第一次写入之前调用：试运行时返回预演并结束请求（返回 true），手动操作时什么也不做。
func dryRun(c *gin.Context, r dryResult) bool {
	if !c.GetBool(dryRunKey) {
		return false
	}
	c.JSON(200, gin.H{"dry_run": r})
	return true
}

// handlerError 取出处理函数返回的错误说明。
func handlerError(code int, out map[string]any) error {
	if e, ok := out["error"].(map[string]any); ok {
		s := func(k string) string { v, _ := e[k].(string); return v }
		return errors.New(firstNonEmpty(s("detail"), s("message"), s("code"), fmt.Sprintf("HTTP %d", code)))
	}
	return fmt.Errorf("HTTP %d", code)
}

// resolveID 解析单个对象引用参数（真实编号或 "$名字"）；未定义或无效时明确报错。
func (x *execCtx) resolveID(v any) (int, error) {
	if s, ok := v.(string); ok {
		if alias, isRef := strings.CutPrefix(strings.TrimSpace(s), "$"); isRef {
			if x == nil || x.created == nil {
				return 0, fmt.Errorf("引用了未定义别名 $%s", alias)
			}
			id, ok := x.created[alias]
			if !ok {
				return 0, fmt.Errorf("引用了未定义别名 $%s", alias)
			}
			return id, nil
		}
	}
	id := numberOf(v)
	if id <= 0 {
		return 0, fmt.Errorf("无效的对象编号 %v", v)
	}
	return id, nil
}

// resolveIDList 解析编号列表（其中元素可能是 "$名字"）；存在未定义别名时明确报错。
func (x *execCtx) resolveIDList(v any) (any, error) {
	list, ok := v.([]any)
	if !ok {
		return v, nil
	}
	out := make([]any, len(list))
	for i, item := range list {
		id, err := x.resolveID(item)
		if err != nil {
			return nil, err
		}
		out[i] = id
	}
	return out, nil
}

// planBody 把套餐参数换成处理函数的请求字段：GB → 字节，天数 → 到期时间。
func (x *execCtx) planBody(args map[string]any) (map[string]any, error) {
	body := map[string]any{}
	for _, k := range []string{"name", "unlimited", "monthly_reset", "all_nodes", "allow_chain", "enabled"} {
		if v, ok := args[k]; ok {
			body[k] = v
		}
	}
	if v, ok := args["quota_gb"].(float64); ok {
		body["quota"] = int64(v * (1 << 30))
		if _, explicit := body["unlimited"]; !explicit {
			body["unlimited"] = false
		}
	}
	if v, ok := args["expires_days"].(float64); ok {
		if v > 0 {
			body["expires_at"] = time.Now().Add(time.Duration(v*24) * time.Hour).UTC()
		} else {
			body["expires_at"] = nil
		}
	}
	if v, ok := args["node_ids"]; ok {
		resolved, err := x.resolveIDList(v)
		if err != nil {
			return nil, err
		}
		body["node_ids"] = resolved
	}
	return body, nil
}

// —— 用户 ——

func planUserCreate(ctx context.Context, s *Server, p *planCtx, st *DraftStep) error {
	email := strings.ToLower(strings.TrimSpace(fmt.Sprint(st.Args["email"])))
	if !validEmail(email) {
		return errors.New("邮箱格式不对")
	}
	if n, _ := s.Store.Ent.User.Query().Where(user.EmailEQ(email)).Count(ctx); n > 0 {
		return fmt.Errorf("邮箱 %s 已被使用", email)
	}
	st.Args["email"] = email
	st.Title = "新建用户 " + email
	st.Preview = []string{"新建普通用户 " + email + "（初始密码由系统生成，确认后只显示一次）", "自动生成一条包含其可用节点的订阅链接"}
	return nil
}

func execUserCreate(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
	body, err := x.planBody(st.Args)
	if err != nil {
		return nil, err
	}
	body["email"] = st.Args["email"]
	code, out := invoke(x, s.createUser, "POST", nil, body)
	if code != 200 {
		return nil, handlerError(code, out)
	}
	id := numberOf(out["id"])
	if st.As != "" {
		x.created[st.As] = id
	}
	x.outputs = append(x.outputs, map[string]any{"step": st.Title, "user_id": id, "email": out["email"], "password": out["password"]})
	return func(context.Context) error {
		code, out := invoke(x, s.deleteUser, "DELETE", gin.Params{{Key: "uid", Value: itoa(id)}}, nil)
		if code >= 300 {
			return handlerError(code, out)
		}
		return nil
	}, nil
}

// userBefore 是用户当前的套餐字段（与参数同名同单位），确认窗据此显示改前 / 改后。
func userBefore(u *entUser) map[string]any {
	days := float64(0)
	if u.ExpiresAt != nil {
		days = float64(int(time.Until(*u.ExpiresAt).Hours()/24 + 0.5))
	}
	ids := make([]any, 0, len(u.NodeIds))
	for _, id := range u.NodeIds {
		ids = append(ids, float64(id))
	}
	return map[string]any{"name": u.Name, "quota_gb": float64(u.Quota) / (1 << 30), "unlimited": u.Unlimited, "expires_days": days, "monthly_reset": u.MonthlyReset,
		"all_nodes": u.AllNodes, "node_ids": ids, "allow_chain": u.AllowChain, "enabled": u.Enabled}
}

func planUserUpdate(ctx context.Context, s *Server, p *planCtx, st *DraftStep) error {
	if ref, ok := st.Args["user_id"].(string); ok && strings.HasPrefix(ref, "$") {
		st.Title = "修改新建的用户"
		return nil
	}
	u, err := s.Store.Ent.User.Get(ctx, intArg(st.Args, "user_id"))
	if err != nil {
		return errors.New("用户不存在")
	}
	if u.Role == user.RoleAdmin {
		return errors.New("管理员账户不在能力目录里，不能通过草稿修改")
	}
	before, changed := userBefore(u), 0
	for i := range st.Fields {
		f := &st.Fields[i]
		if b, ok := before[f.Key]; ok {
			f.Before = s.display(ctx, p, f.Param, b)
			f.Changed = f.Before != f.Display
			if f.Changed {
				changed++
			}
		}
	}
	if changed == 0 {
		return errors.New("草稿与用户现在的设置相同")
	}
	st.Title = "修改用户 " + firstNonEmpty(u.Name, u.Email)
	return nil
}

func execUserUpdate(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
	uid, err := x.resolveID(st.Args["user_id"])
	if err != nil {
		return nil, err
	}
	u, err := s.Store.Ent.User.Get(ctx, uid)
	if err != nil {
		return nil, errors.New("用户不存在")
	}
	if u.Role == user.RoleAdmin {
		return nil, errors.New("不能修改管理员账户")
	}
	body, err := x.planBody(st.Args)
	if err != nil {
		return nil, err
	}
	params := gin.Params{{Key: "uid", Value: itoa(uid)}}
	code, out := invoke(x, s.updateUser, "PATCH", params, body)
	if code != 200 {
		return nil, handlerError(code, out)
	}
	// 撤回：把本步改过的字段恢复成改前的值（到期时间按原值恢复，不按天数换算）。
	prev := map[string]any{"name": u.Name, "quota": u.Quota, "unlimited": u.Unlimited, "expires_at": u.ExpiresAt, "monthly_reset": u.MonthlyReset,
		"all_nodes": u.AllNodes, "node_ids": u.NodeIds, "allow_chain": u.AllowChain, "enabled": u.Enabled}
	return func(context.Context) error {
		if code, out := invoke(x, s.updateUser, "PATCH", params, prev); code >= 300 {
			return handlerError(code, out)
		}
		return nil
	}, nil
}

func planUserDelete(ctx context.Context, s *Server, p *planCtx, st *DraftStep) error {
	u, err := s.Store.Ent.User.Get(ctx, intArg(st.Args, "user_id"))
	if err != nil {
		return errors.New("用户不存在")
	}
	if u.Role == user.RoleAdmin {
		return errors.New("管理员账户不在能力目录里，不能通过草稿删除")
	}
	links, _ := s.Store.Ent.Link.Query().Where(link.UserIDEQ(u.ID)).Count(ctx)
	st.Title = "删除用户 " + firstNonEmpty(u.Name, u.Email)
	st.Preview = []string{fmt.Sprintf("删除用户 %s、他的 %d 条订阅链接与自建链式代理；已导入客户端的订阅随即失效", u.Email, links), "删除不能撤回"}
	return nil
}

func execUserDelete(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
	uid, err := x.resolveID(st.Args["user_id"])
	if err != nil {
		return nil, err
	}
	if u, err := s.Store.Ent.User.Get(ctx, uid); err != nil || u.Role == user.RoleAdmin {
		return nil, errors.New("不能删除这个账户")
	}
	if code, out := invoke(x, s.deleteUser, "DELETE", gin.Params{{Key: "uid", Value: itoa(uid)}}, nil); code >= 300 {
		return nil, handlerError(code, out)
	}
	return nil, nil
}

// —— 订阅链接 ——

func planLinkCreate(ctx context.Context, s *Server, p *planCtx, st *DraftStep) error {
	name, _ := s.refName(ctx, p, "user", st.Args["user_id"])
	st.Title = "为 " + name + " 新建订阅链接"
	st.Preview = []string{"生成一个新的订阅令牌；订阅地址确认后在「订阅链接」里查看"}
	// 生效时间在提交草稿时就校验（与手动新建的规则相同），不等到确认时才报错
	startRaw, err := rawArg(st.Args["starts_at"])
	if err != nil {
		return fmt.Errorf("开始时间编码失败: %w", err)
	}
	start, _, err := optionalTime(startRaw)
	if err != nil {
		return errors.New("开始时间格式无效，要 RFC 3339 时间")
	}
	endRaw, err := rawArg(st.Args["ends_at"])
	if err != nil {
		return fmt.Errorf("结束时间编码失败: %w", err)
	}
	end, _, err := optionalTime(endRaw)
	if err != nil {
		return errors.New("结束时间格式无效，要 RFC 3339 时间")
	}
	if uid, ok := st.Args["user_id"].(float64); ok {
		if u, err := s.Store.Ent.User.Get(ctx, int(uid)); err == nil {
			switch err := checkLinkWindow(u, start, end); {
			case err == nil:
			case err.Error() == "link_window_order":
				return errors.New("结束时间要晚于开始时间")
			default:
				return errors.New("生效时间不能超过用户到期时间")
			}
		}
	}
	if start != nil || end != nil {
		st.Preview = append(st.Preview, "生效时间："+windowPreview(start, end)+"；不在这段时间里拉不到节点，VPS 也停用这条链接的凭据")
	}
	return nil
}

// rawArg 把草稿参数换成 optionalTime 认的 JSON；没给时为空（不改）。
func rawArg(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

func windowPreview(start, end *time.Time) string {
	from, to := "现在起", "不限结束"
	if start != nil {
		from = start.Local().Format("2006-01-02 15:04") + " 起"
	}
	if end != nil {
		to = "到 " + end.Local().Format("2006-01-02 15:04")
	}
	return from + "，" + to
}

func execLinkCreate(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
	uid, err := x.resolveID(st.Args["user_id"])
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	for _, k := range []string{"name", "all_nodes", "starts_at", "ends_at"} {
		if v, ok := st.Args[k]; ok {
			body[k] = v
		}
	}
	if v, ok := st.Args["node_ids"]; ok {
		resolved, err := x.resolveIDList(v)
		if err != nil {
			return nil, err
		}
		body["node_ids"] = resolved
	}
	handler := func(c *gin.Context) { s.createLink(c, true) }
	code, out := invoke(x, handler, "POST", gin.Params{{Key: "uid", Value: itoa(uid)}}, body)
	if code != 200 {
		return nil, handlerError(code, out)
	}
	lid := numberOf(out["id"])
	if st.As != "" {
		x.created[st.As] = lid
	}
	return func(context.Context) error {
		del := func(c *gin.Context) { s.deleteLink(c, true) }
		if code, out := invoke(x, del, "DELETE", gin.Params{{Key: "uid", Value: itoa(uid)}, {Key: "lid", Value: itoa(lid)}}, nil); code >= 300 {
			return handlerError(code, out)
		}
		return nil
	}, nil
}

// —— 节点：只能改 editable_fields；在节点所在 VPS 上用真实内核实测，通过才可确认 ——

func valueKind(v any) string {
	switch v.(type) {
	case bool:
		return "bool"
	case float64:
		return "int"
	case string, nil:
		return "string"
	}
	return "object"
}

func planNodeUpdate(ctx context.Context, s *Server, p *planCtx, st *DraftStep) error {
	set, _ := st.Args["set"].(map[string]any)
	if err := ai.CheckPatch(ai.Patch{Set: set, Explain: "-"}); err != nil && len(set) > 0 {
		return err
	}
	for k := range set {
		if !editable(k) {
			return fmt.Errorf("字段 %s 不允许修改（只能用 get_node_state 的 editable_fields）", k)
		}
	}
	if ref, ok := st.Args["node_id"].(string); ok && strings.HasPrefix(strings.TrimSpace(ref), "$") {
		if em, ok := st.Args["edge_mode"].(string); ok && (em == "edge" || em == "edge+direct") && st.Args["edge_pool_id"] == nil {
			return errors.New("启用优选模式时必须提供 edge_pool_id")
		}
		st.Title = "修改新建的节点"
		st.Preview = []string{"引用了前面步骤新建的节点：确认时按拓扑序试运行并实测"}
		return nil
	}
	n, err := s.Store.Ent.Node.Get(ctx, intArg(st.Args, "node_id"))
	if err != nil {
		return errors.New("节点不存在")
	}
	after := ai.Apply(n.Settings, ai.Patch{Set: set})
	fields := []StepField{}
	for _, f := range st.Fields {
		switch f.Key {
		case "node_id":
			fields = append(fields, f)
		case "name", "enabled", "edge_mode", "edge_pool_id":
			old := map[string]any{
				"name":         n.Name,
				"enabled":      n.Enabled,
				"edge_mode":    effectiveEdgeMode(n.EdgeMode),
				"edge_pool_id": refOrNil(n.EdgePoolID),
			}[f.Key]
			f.Before = s.display(ctx, p, f.Param, old)
			f.Changed = f.Before != f.Display
			fields = append(fields, f)
		}
	}
	for _, c := range ai.Diff(n.Settings, after) {
		label, unit, err := s.fieldLabel(ctx, c.Key)
		if err != nil {
			return err
		}
		pa := Param{Key: "set." + c.Key, Label: label, Kind: valueKind(c.After), Unit: unit}
		fields = append(fields, StepField{Param: pa, Value: c.After, Display: s.display(ctx, p, pa, c.After), Before: s.display(ctx, p, pa, c.Before), Changed: true})
	}
	st.Fields = fields
	changed := len(set) > 0
	for _, f := range fields {
		changed = changed || f.Changed
	}
	if !changed {
		return errors.New("草稿与节点现在的设置相同")
	}
	st.Title = "修改节点 " + n.Name
	_, hasEdgeMode := st.Args["edge_mode"]
	_, hasEdgePool := st.Args["edge_pool_id"]
	if hasEdgeMode || hasEdgePool {
		actor, err := s.systemActor(ctx)
		if err != nil {
			return err
		}
		dryBody := map[string]any{"skip_probe": true}
		if len(set) > 0 {
			dryBody["settings"] = set
		}
		for _, k := range []string{"name", "enabled", "edge_mode", "edge_pool_id"} {
			if v, ok := st.Args[k]; ok {
				dryBody[k] = v
			}
		}
		if code, out := call(actor, s.updateNodeNow, "PATCH", pathOf("id", itoa(n.ID)), nil, dryBody, true); code >= 400 {
			return handlerError(code, out)
		}
	}
	if len(set) > 0 {
		if h, err := settingsHash(after); err != nil {
			return fmt.Errorf("无法计算参数摘要，拒绝执行：%v", err)
		} else if st.Tested != h {
			g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
			if err != nil {
				return errors.New("节点所在 VPS 不存在")
			}
			if err = s.checkSettings(ctx, g, n.Kernel, n.Protocol, n.Network, n.Security, nodePort(n), after); err != nil {
				return fmt.Errorf("参数无法生成配置：%v", err)
			}
			res, err := s.testNode(ctx, n, after)
			st.Result = res
			if err != nil {
				return fmt.Errorf("未通过实测，节点保持原样：%v", err)
			}
			st.Tested = h
		}
		st.Preview = append(st.Preview, "已在节点所在 VPS 上用真实内核实测通过")
	}
	return nil
}

func execNodeUpdate(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
	nid, err := x.resolveID(st.Args["node_id"])
	if err != nil {
		return nil, err
	}
	n, err := s.Store.Ent.Node.Get(ctx, nid)
	if err != nil {
		return nil, errors.New("节点不存在")
	}
	set, _ := st.Args["set"].(map[string]any)
	body := map[string]any{"skip_probe": true} // 试运行时已经实测通过
	if len(set) > 0 {
		body["settings"] = set
	}
	for _, k := range []string{"name", "enabled", "edge_mode", "edge_pool_id"} {
		if v, ok := st.Args[k]; ok {
			body[k] = v
		}
	}
	params := gin.Params{{Key: "id", Value: itoa(nid)}}
	if code, out := invoke(x, s.updateNode, "PATCH", params, body); code != 200 {
		return nil, handlerError(code, out)
	}
	// 撤回：改过的参数恢复原值，原来没有的字段删除（null）。
	prevSet := map[string]any{}
	for k := range set {
		prevSet[k] = n.Settings[k]
	}
	prev := map[string]any{"name": n.Name, "enabled": n.Enabled, "edge_mode": effectiveEdgeMode(n.EdgeMode), "settings": prevSet, "skip_probe": true}
	if n.EdgePoolID != nil {
		prev["edge_pool_id"] = *n.EdgePoolID
	}
	return func(context.Context) error {
		if code, out := invoke(x, s.updateNode, "PATCH", params, prev); code >= 300 {
			return handlerError(code, out)
		}
		return nil
	}, nil
}

// —— 防御：封禁一个安全事件的来源 ——

func planDefenseBlock(ctx context.Context, s *Server, p *planCtx, st *DraftStep) error {
	e, err := s.loadEvent(ctx, intArg(st.Args, "event_id"))
	if err != nil {
		return errors.New("安全事件不存在")
	}
	switch {
	case e.Status == "blocked" || e.Status == "dismissed":
		return errors.New("该事件已处理")
	case !blockable(e.SourceIP):
		return errors.New("该来源是本机或无效地址，不能封禁")
	}
	st.Title = fmt.Sprintf("封禁安全事件 #%d 的来源", e.ID)
	// 来源地址只出现在管理员的确认窗里（草稿内容不返回给 dsh）。
	st.Preview = []string{fmt.Sprintf("封禁来源 %s %s，到期自动解封；可在「系统设置 → 安全防御」提前解封", e.SourceIP, duration(intArg(st.Args, "minutes")))}
	if e.Judge != nil {
		st.Preview = append(st.Preview, fmt.Sprintf("判断模型结论：%s（置信度 %d%%）", e.Judge.Category, int(e.Judge.Confidence*100)))
	} else {
		st.Preview = append(st.Preview, "判断模型结论：未知")
	}
	return nil
}

func duration(m int) string {
	switch {
	case m >= 1440 && m%1440 == 0:
		return fmt.Sprintf("%d 天", m/1440)
	case m >= 60 && m%60 == 0:
		return fmt.Sprintf("%d 小时", m/60)
	}
	return fmt.Sprintf("%d 分钟", m)
}

func execDefenseBlock(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
	e, err := s.loadEvent(ctx, intArg(st.Args, "event_id"))
	if err != nil {
		return nil, errors.New("安全事件不存在")
	}
	key, err := s.blockSource(x.actor, e, intArg(st.Args, "minutes"), st.Title)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		_ = s.Store.KV.Del(ctx, key)
		s.markEvent(ctx, e.ID, "new", "")
		return nil
	}, nil
}

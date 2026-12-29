package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/packages/contracts"
)

func autoOptimizeDraftTarget(steps []DraftStep) (string, error) {
	target := ""
	for _, st := range steps {
		var cur string
		switch st.Action {
		case "host.repair":
			if gid := intArg(st.Args, "gate_id"); gid > 0 {
				cur = "gate:" + itoa(gid)
			}
		case "edge.enable":
			if nid := intArg(st.Args, "node_id"); nid > 0 {
				cur = "node:" + itoa(nid)
			}
		case "edge.pool.adopt_candidate":
			if pid := intArg(st.Args, "edge_pool_id"); pid > 0 {
				cur = "pool:" + itoa(pid)
			}
		case "proxy.group_update":
			if uid, gid := intArg(st.Args, "user_id"), intArg(st.Args, "group_id"); uid > 0 && gid > 0 {
				cur = "group:" + itoa(uid) + ":" + itoa(gid)
			}
		}
		if cur == "" {
			return "", fmt.Errorf("无法解析动作 %s 的目标", st.Action)
		}
		if target != "" && target != cur {
			return "", errors.New("一次只能作用于一个目标")
		}
		target = cur
	}
	return target, nil
}

func parseMemberSet(raw string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range strings.Split(raw, ",") {
		if m := strings.TrimSpace(tok); m != "" {
			out[m] = true
		}
	}
	return out
}

func selectorExitIDsFromAny(v any) ([]int, bool, error) {
	if v == nil {
		return nil, false, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, false, fmt.Errorf("selector 编码失败: %w", err)
	}
	var sel contracts.ProxyGroupSelector
	if err := contracts.DecodeStrict(b, &sel, 512); err != nil {
		return nil, false, fmt.Errorf("selector 解码失败: %w", err)
	}
	norm, msg := normalizeSelectorExitIDs(sel.ExitIDs)
	if msg != "" {
		return nil, false, fmt.Errorf("selector 解码失败: %s", msg)
	}
	return norm, true, nil
}

func checkAutoOptimizeProxyGroup(ctx context.Context, s *Server, args map[string]any) error {
	cur, err := loadProxyGroup(ctx, s, args)
	if err != nil {
		return fmt.Errorf("读不到当前分组，不能自动执行：%w", err)
	}
	const deny = "自优化不能删成员或换 AI 固定落地"
	oldSet := parseMemberSet(strArg(cur, "members"))
	if rawNew, has := args["members"]; has {
		newRaw, ok := rawNew.(string)
		if !ok {
			return errors.New(deny)
		}
		newSet := parseMemberSet(newRaw)
		for m := range oldSet {
			if !newSet[m] {
				return errors.New(deny)
			}
		}
	}
	oldExitIDs, hasOldSel, err := selectorExitIDsFromAny(cur["selector"])
	if err != nil {
		return fmt.Errorf("无法解析当前分组选择器：%w", err)
	}
	if rawSel, hasNewSel := args["selector"]; hasNewSel {
		if newExitIDs, hasObj, err := selectorExitIDsFromAny(rawSel); err != nil || !hasOldSel || !hasObj || !slices.Equal(newExitIDs, oldExitIDs) {
			return errors.New(deny)
		}
	} else if hasOldSel && strings.TrimSpace(strArg(args, "members")) != "" {
		return errors.New(deny)
	}
	return nil
}

func (s *Server) checkAutoOptimizeOnlyAdd(ctx context.Context, steps []DraftStep) error {
	for _, st := range steps {
		switch st.Action {
		case "proxy.group_update":
			if err := checkAutoOptimizeProxyGroup(ctx, s, st.Args); err != nil {
				return err
			}
		case "edge.pool.adopt_candidate":
			poolID, rawAddr, rawLabel, candCode := intArg(st.Args, "edge_pool_id"), strArg(st.Args, "addr"), strArg(st.Args, "label"), strArg(st.Args, "candidate_code")
			explicitPort, pErr := parseDraftOptionalPort(st.Args)
			if pErr != nil || (strings.TrimSpace(rawAddr) != "" && func() bool { _, _, code := resolveCandidateAddrPort(rawAddr, explicitPort); return code != "" }()) {
				return errors.New("只允许采纳公网候选地址")
			}
			cands, err := s.nodeEdgeCandidates(ctx, poolID)
			if err != nil {
				return fmt.Errorf("读不到优选候选，不能自动执行：%w", err)
			}
			matched, selErr := resolveEdgeCandidateSelector(cands, candCode, rawAddr, explicitPort, rawLabel)
			if selErr != nil {
				return fmt.Errorf("无法定位优选候选：%w", selErr)
			}
			toState := contracts.EdgeCandidateShadow
			if rs := strings.TrimSpace(strArg(st.Args, "state")); rs != "" {
				toState = contracts.EdgeCandidateState(rs)
			} else if matched != nil && (matched.State == edgecandidate.StateShadow || matched.State == edgecandidate.StateQuarantined) {
				toState = contracts.EdgeCandidateActive
			}
			if toState != contracts.EdgeCandidateShadow && !(toState == contracts.EdgeCandidateActive && matched != nil && matched.State == edgecandidate.StateShadow) {
				return errors.New("只允许采纳为 shadow 或从 shadow 晋升为 active")
			}
		case "edge.enable":
			if rawMode, exists := st.Args["edge_mode"]; exists {
				if mode, ok := rawMode.(string); !ok || mode != "edge+direct" {
					return errors.New("edge.enable 的 edge_mode 必须是 edge+direct")
				}
			}
		}
	}
	return nil
}

func strArg(args map[string]any, key string) string { v, _ := args[key].(string); return v }

func hostRepairCurrentValue(health map[string]any, key string) string {
	switch key {
	case "net.ipv4.tcp_congestion_control":
		// hoststats.ReadHealth 把 tcp_congestion_control 与 actual_qdisc 拼成 "<cc>+<qdisc>"。
		if raw, ok := health["congestion"].(string); ok && strings.TrimSpace(raw) != "" {
			return strings.TrimSpace(strings.SplitN(raw, "+", 2)[0])
		}
	case "tc.qdisc":
		if raw, ok := health["actual_qdisc"].(string); ok {
			return strings.TrimSpace(raw)
		}
	case "net.tcpmss":
		if clamped, ok := health["tcpmss_clamped"].(bool); ok {
			if clamped {
				return "clamp"
			}
			return "off"
		}
	}
	return ""
}

func (s *Server) buildAutoOptimizeInverse(ctx context.Context, runID string, steps []DraftStep) (inverse, dryInverse []DraftStep, adoptions []autoOptimizeAdoptSnapshot, err error) {
	totalGroupSteps, groupUndoIdx := 0, 0
	for _, st := range steps {
		if st.Action == "proxy.group_update" {
			totalGroupSteps++
		}
	}
	for _, st := range steps {
		switch st.Action {
		case "host.repair":
			gid, key := intArg(st.Args, "gate_id"), strArg(st.Args, "key")
			g, err := s.Store.Ent.Gate.Get(ctx, gid)
			if err != nil {
				return nil, nil, nil, errors.New("读不到执行前的值，不能自动执行")
			}
			health, _ := g.Host["health"].(map[string]any)
			prev := hostRepairCurrentValue(health, key)
			if prev == "" {
				return nil, nil, nil, errors.New("读不到执行前的值，不能自动执行")
			}
			if !hostRepairAllowed(key, prev) {
				return nil, nil, nil, fmt.Errorf("执行前的值 %s=%s 不在白名单内，不能自动执行", key, prev)
			}
			step := DraftStep{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": key, "value": prev}}
			inverse, dryInverse = append(inverse, step), append(dryInverse, cloneDraftSteps([]DraftStep{step})[0])
		case "proxy.group_update":
			cur, err := loadProxyGroup(ctx, s, st.Args)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("读不到执行前的分组快照，不能自动执行：%w", err)
			}
			oldRev := numberOf(cur["revision"])
			revArgs := map[string]any{"user_id": float64(intArg(st.Args, "user_id")), "group_id": float64(intArg(st.Args, "group_id"))}
			for _, k := range []string{"name", "kind", "members", "selector"} {
				if v, ok := cur[k]; ok {
					revArgs[k] = v
				}
			}
			if v, ok := cur["tolerance_ms"]; ok {
				revArgs["tolerance_ms"] = float64(numberOf(v))
			}
			// interval_seconds=0 表示未显式设置，传入会触发参数校验 Min: 30。
			if v, ok := cur["interval_seconds"]; ok && numberOf(v) > 0 {
				revArgs["interval_seconds"] = float64(numberOf(v))
			}
			dryArgs := maps.Clone(revArgs)
			// 逆序回放时，第 1 个回退步看到的 revision 是 oldRev + totalGroupSteps。
			revArgs["revision"] = float64(oldRev + totalGroupSteps + (totalGroupSteps - 1 - groupUndoIdx))
			dryArgs["revision"] = float64(oldRev)
			groupUndoIdx++
			inverse, dryInverse = append(inverse, DraftStep{Action: "proxy.group_update", Args: revArgs}), append(dryInverse, DraftStep{Action: "proxy.group_update", Args: dryArgs})
		case "edge.enable":
			nid := intArg(st.Args, "node_id")
			n, err := s.Store.Ent.Node.Get(ctx, nid)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("读不到执行前的节点状态，不能自动执行：%w", err)
			}
			args := map[string]any{"node_id": float64(nid), "edge_mode": effectiveEdgeMode(n.EdgeMode)}
			if n.EdgePoolID != nil {
				args["edge_pool_id"] = float64(*n.EdgePoolID)
			}
			step := DraftStep{Action: "node.update", Args: args}
			inverse, dryInverse = append(inverse, step), append(dryInverse, cloneDraftSteps([]DraftStep{step})[0])
		case "edge.pool.adopt_candidate":
			step, snap, err := s.buildAutoOptimizeAdoptInverse(ctx, runID, st)
			if err != nil {
				return nil, nil, nil, err
			}
			inverse, dryInverse = append(inverse, step), append(dryInverse, cloneDraftSteps([]DraftStep{step})[0])
			adoptions = append(adoptions, snap)
		default:
			return nil, nil, nil, fmt.Errorf("动作 %s 暂无可执行的撤销步骤", st.Action)
		}
	}
	slices.Reverse(inverse)
	slices.Reverse(dryInverse)
	return inverse, dryInverse, adoptions, nil
}

func (s *Server) validateAutoOptimizeInverse(ctx context.Context, dryInverse []DraftStep) error {
	for i, st := range dryInverse {
		if st.Action == "edge.pool.unadopt_candidate" {
			// 执行前尚无采纳记录，planDraft 试运行必然失败；仅校验能力存在、参数齐全和入口池存在。
			if err := s.validateUnadoptInverseStep(ctx, st); err != nil {
				return err
			}
			continue
		}
		d := &Draft{ID: "dry-inverse-" + itoa(i), Kind: "actions", Origin: DraftOriginConsole, Status: "passed", Explain: "校验自优化撤销步骤", CreatedAt: time.Now().UTC(), Steps: []DraftStep{st}}
		if err := s.planDraft(ctx, d, false); err != nil {
			msg := err.Error()
			if (st.Action == "node.update" && strings.Contains(msg, "草稿与节点现在的设置相同")) || (st.Action == "proxy.group_update" && strings.Contains(msg, "草稿与现在的设置相同")) {
				continue
			}
			return err
		}
	}
	return nil
}

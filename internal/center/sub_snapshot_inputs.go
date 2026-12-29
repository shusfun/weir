package center

// 本文件规范化订阅快照的编排输入：深拷贝策略、生成确定性摘要、解码快照与丢弃失效引用。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

func clonePolicyForSnapshot(pol contracts.ProxyPolicy) contracts.ProxyPolicy {
	out := pol
	if len(pol.HiddenLines) > 0 {
		out.HiddenLines = slices.Clone(pol.HiddenLines)
	} else {
		out.HiddenLines = nil
	}
	if len(pol.Disabled) > 0 {
		out.Disabled = slices.Clone(pol.Disabled)
	} else {
		out.Disabled = nil
	}
	if len(pol.Groups) > 0 {
		out.Groups = make([]contracts.ProxyGroup, len(pol.Groups))
		for i, g := range pol.Groups {
			gc := g
			if len(g.Members) > 0 {
				gc.Members = slices.Clone(g.Members)
			} else {
				gc.Members = nil
			}
			if g.Selector != nil {
				sel := *g.Selector
				gc.Selector = &sel
			}
			if len(g.Rules) > 0 {
				gc.Rules = slices.Clone(g.Rules)
			} else {
				gc.Rules = nil
			}
			out.Groups[i] = gc
		}
	} else {
		out.Groups = nil
	}
	if len(pol.GroupInheritance) > 0 {
		out.GroupInheritance = slices.Clone(pol.GroupInheritance)
	} else {
		out.GroupInheritance = nil
	}
	if len(pol.RejectedRules) > 0 {
		out.RejectedRules = slices.Clone(pol.RejectedRules)
	} else {
		out.RejectedRules = nil
	}
	if len(pol.TargetMigration) > 0 {
		out.TargetMigration = slices.Clone(pol.TargetMigration)
	} else {
		out.TargetMigration = nil
	}
	if len(pol.Custom.Entries) > 0 {
		entries := make([]contracts.CustomEntry, len(pol.Custom.Entries))
		for i, e := range pol.Custom.Entries {
			ec := e
			if e.Inherited != nil {
				inh := *e.Inherited
				ec.Inherited = &inh
			}
			entries[i] = ec
		}
		out.Custom.Entries = entries
	} else {
		out.Custom.Entries = []contracts.CustomEntry{}
	}
	if pol.Custom.Pending != nil {
		p := *pol.Custom.Pending
		p.Entries = slices.Clone(pol.Custom.Pending.Entries)
		out.Custom.Pending = &p
	}
	if pol.Custom.Check != nil {
		chk := *pol.Custom.Check
		out.Custom.Check = &chk
	}
	return out
}

// canonicalSnapshotInputs 剔除计数、时间与检查候选字段，生成确定性的用户级编排输入序列化与摘要。
// 不包含任何实时节点 URI、凭据、主机、健康、速率、排名或保护主机。
func canonicalSnapshotInputs(pol contracts.ProxyPolicy) ([]byte, map[string]any, string, error) {
	norm := clonePolicyForSnapshot(pol.Normalized())
	norm.Revision = 0
	norm.NextGroupID = 0
	norm.Custom.Revision = 0
	norm.Custom.Pending = nil
	norm.Custom.Check = nil
	raw, err := json.Marshal(norm)
	if err != nil {
		return nil, nil, "", err
	}
	var inputs map[string]any
	if err := json.Unmarshal(raw, &inputs); err != nil {
		return nil, nil, "", err
	}
	sum := sha256.Sum256(raw)
	return raw, inputs, hex.EncodeToString(sum[:]), nil
}

func decodeSubSnapshotPolicy(snap *ent.SubSnapshot) (contracts.ProxyPolicy, error) {
	if snap == nil || len(snap.Inputs) == 0 {
		return contracts.ProxyPolicy{}, errSubSnapshotInvalid
	}
	raw, err := json.Marshal(snap.Inputs)
	if err != nil {
		return contracts.ProxyPolicy{}, fmt.Errorf("%w: %v", errSubSnapshotInvalid, err)
	}
	var pol contracts.ProxyPolicy
	if err := json.Unmarshal(raw, &pol); err != nil {
		return contracts.ProxyPolicy{}, fmt.Errorf("%w: %v", errSubSnapshotInvalid, err)
	}
	migrated, err := migratePolicyJSON(pol.Normalized(), snap.Inputs)
	if err != nil {
		return contracts.ProxyPolicy{}, fmt.Errorf("%w: %v", errSubSnapshotInvalid, err)
	}
	return migrated, nil
}

// dropUnavailableSnapshotRefs 在覆盖渲染时丢弃已不存在或未授权的节点引用，并生成兼容告警。
// Selector 组保留由 expandSelectorGroups 实时填充，不在此过滤。
func dropUnavailableSnapshotRefs(pol contracts.ProxyPolicy, entries []Entry) (contracts.ProxyPolicy, []subout.RuleImpact) {
	available := make(map[string]bool, len(entries)*2)
	for _, e := range entries {
		if e.Ref == "" {
			continue
		}
		available[e.Ref] = true
		if base, _, hasEdge := strings.Cut(e.Ref, ":edge:"); hasEdge && base != "" {
			available[base] = true
		}
	}
	out := clonePolicyForSnapshot(pol)
	var warnings []subout.RuleImpact
	for i := range out.Groups {
		if out.Groups[i].Selector != nil {
			continue
		}
		kept := make([]string, 0, len(out.Groups[i].Members))
		for _, ref := range out.Groups[i].Members {
			if available[ref] {
				kept = append(kept, ref)
				continue
			}
			warnings = append(warnings, subout.RuleImpact{
				ID:     fmt.Sprintf("group:%d", out.Groups[i].ID),
				Name:   out.Groups[i].Name,
				Reason: fmt.Sprintf("快照引用的节点 %s 当前不存在或未授权，已丢弃", ref),
			})
		}
		out.Groups[i].Members = kept
	}
	if len(out.HiddenLines) > 0 {
		keptHidden := make([]string, 0, len(out.HiddenLines))
		for _, ref := range out.HiddenLines {
			if available[ref] {
				keptHidden = append(keptHidden, ref)
				continue
			}
			warnings = append(warnings, subout.RuleImpact{
				ID:     "hidden_lines",
				Name:   "隐藏线路",
				Reason: fmt.Sprintf("快照引用的节点 %s 当前不存在或未授权，已丢弃", ref),
			})
		}
		out.HiddenLines = keptHidden
	}
	return out, warnings
}

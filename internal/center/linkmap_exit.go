package center

import (
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/shusfun/weir/internal/store/ent"
)

func mapExitID(exitID, gateID int) string {
	return fmt.Sprintf("exit:%d@%d", exitID, gateID)
}

func toMapExitBindings(bs []*ent.ExitBinding) []mapExitBinding {
	if len(bs) == 0 {
		return nil
	}
	sorted := append([]*ent.ExitBinding(nil), bs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].GateID < sorted[j].GateID })
	out := make([]mapExitBinding, 0, len(sorted))
	for _, b := range sorted {
		out = append(out, mapExitBinding{
			GateID:     b.GateID,
			Status:     string(b.Status),
			Reason:     b.Reason,
			VerifiedAt: b.VerifiedAt,
		})
	}
	return out
}

// fillExit 补上出口的显示信息：地址（填写的或订阅源里第一个成员）、位置（优先用实测到的出口 IP）、实测结果、成员。
func (b *linkMapBuilder) fillExit(e *mapExit, address, probeOwner, sourceOwner string) {
	if e.Label == "" {
		e.Label = exitKindLabel(map[string]string{"direct": "freedom", "block": "blackhole"}[e.Kind])
	}
	if sourceOwner != "" {
		srcID := atoiOr(strings.TrimPrefix(sourceOwner, "exit:"))
		if v, ok, err := b.reader.loadGateExit(srcID, e.FromGate); err != nil {
			slog.WarnContext(b.reader.ctx, "loadGateExit failed for linkmap", "exit_id", srcID, "gate_id", e.FromGate, "err", sanitizeReasonError(err))
			e.Sub = "出口绑定读取失败"
		} else if ok {
			e.Members, e.Skipped, e.Group = v.Names, len(v.Skipped), v.Outbound.Protocol == "group"
			if ms := v.Outbound.Members; len(ms) > 0 {
				address = ms[0].Address
			} else {
				address = v.Outbound.Address
			}
			if len(v.Names) > 1 {
				e.Sub = fmt.Sprintf("%s 等 %d 个，内核自动切换", v.Names[0], len(v.Names))
			} else if len(v.Names) == 1 {
				e.Sub = v.Names[0]
			}
		} else {
			e.Sub = "还没有解析成功（流量丢弃）"
		}
	}
	e.Address = address
	e.Place = geoPlace{Why: "还没有这台 VPS 的落地实测"}
	if probeOwner == "" {
		return
	}
	probeID := atoiOr(strings.TrimPrefix(probeOwner, "exit:"))
	p, ok, err := b.reader.locatedProbe(probeID, "gate", e.FromGate)
	if err != nil {
		slog.WarnContext(b.reader.ctx, "locatedProbe failed for linkmap", "exit_id", probeID, "gate_id", e.FromGate, "err", sanitizeReasonError(err))
		e.Place = geoPlace{Why: "出口探测读取失败"}
		return
	}
	if !ok {
		return
	}
	e.Probe = &p
	if p.OK && p.Mode == "proxy" && net.ParseIP(p.ExitIP) != nil {
		if p.Place != nil {
			e.Place = *p.Place
		} else {
			e.Place = b.reader.locate(p.ExitIP)
		}
	}
}

// redactExit：普通用户看到管理员配的出口（含直连与共享出口）时，只留类型与地区（地图上的点仍按城市放），不显示地址、端口、备注、标签中的管理信息、绑定状态与运营商。
func redactExit(e *mapExit) {
	kind := e.Kind
	e.Address, e.Port, e.Remark, e.Members, e.Link, e.Bindings = "", 0, "", nil, "", nil
	e.Place = memberRedactPlace(e.Place)
	e.ToGate, e.ToNode = 0, 0
	if e.Probe != nil {
		p := *e.Probe
		p.ExitIP, p.Error = "", ""
		e.Probe = &p
	}
	switch kind {
	case "direct":
		e.Label = exitKindLabel("freedom")
		e.Sub = "直接出站"
	case "block":
		e.Label = exitKindLabel("blackhole")
		e.Sub = "管理员配置的出口"
	case "unknown":
		e.Label = "出口未知"
		e.Sub = "管理员配置的出口"
	default:
		e.Label = exitKindLabel(kind)
		e.Sub = "管理员配置的出口"
	}
}

func (b *linkMapBuilder) chainExit(ch *ent.Chain, entryGate int) *mapExit {
	out := b.mapStoredExit(ch.ExitID, entryGate)
	if e := b.exits[ch.ExitID]; e != nil && e.PolicyType == "" {
		out.Label = b.reader.exitSummaryOnGate(e, ch.Name, entryGate).Name
	}
	return out
}

func (b *linkMapBuilder) nodeChainExit(n *ent.Node) *mapExit {
	return b.mapStoredExit(n.ExitID, n.GateID)
}

func mapExitOwner(e *ent.Exit) string {
	if e != nil && e.OwnerUserID != nil {
		return "self"
	}
	return "admin"
}

func (b *linkMapBuilder) mapStoredExit(id, gid int) *mapExit {
	eid := mapExitID(id, gid)
	e := b.exits[id]
	if e == nil {
		return &mapExit{ID: eid, ExitRef: id, Kind: "unknown", Label: "出口未知", FromGate: gid, Owner: mapExitOwner(e), Link: "/proxies?exit=" + itoa(id), Place: geoPlace{Why: "出口不可用"}}
	}
	allBindings := toMapExitBindings(b.bindingsByExit[id])
	if e.Tag != "direct" {
		eb := b.bindingByKey[[2]int{id, gid}]
		if eb == nil {
			out := &mapExit{ID: eid, ExitRef: id, Kind: "unknown", Label: "出口未知", Remark: e.Remark, FromGate: gid, Owner: mapExitOwner(e), Bindings: allBindings, Link: "/proxies?exit=" + itoa(id), Place: geoPlace{Why: "缺少这台 VPS 的生效配置"}}
			if !b.admin && e.Kind == "node" {
				redactMemberNodeExit(out)
			}
			return out
		}
		e = appliedExit(e, eb)
	}
	out := &mapExit{
		ID:       eid,
		ExitRef:  id,
		Kind:     string(e.Kind),
		Label:    b.reader.exitSummaryOnGate(e, "", gid).Name,
		Remark:   e.Remark,
		FromGate: gid,
		Owner:    mapExitOwner(e),
		Bindings: allBindings,
		Link:     "/proxies?exit=" + itoa(id),
		tag:      e.Tag,
	}
	switch e.Kind {
	case "freedom":
		out.Kind = "direct"
		if g := b.gates[gid]; g != nil {
			out.Place = g.Place
		}
		return out
	case "blackhole":
		out.Kind = "block"
		out.Place = geoPlace{Why: "丢弃流量，不出去"}
		return out
	case "node":
		if e.ExitNodeID == nil || b.nodes[*e.ExitNodeID] == nil {
			out.Sub = "出口节点已不存在"
			out.Place = geoPlace{Why: out.Sub}
			if !b.admin {
				redactMemberNodeExit(out)
			}
			return out
		}
		n := b.nodes[*e.ExitNodeID]
		out.ToNode, out.ToGate = n.ID, n.GateID
		if b.admin {
			out.Sub = n.Name
			if g := b.gates[n.GateID]; g != nil {
				out.Address = g.Place.IP
			}
			b.fillExit(out, out.Address, exitOwner(id), "")
			return out
		}
		out.Sub = b.reader.memberNodeName(n, b.entGates[n.GateID], b.exits[n.ExitID])
		b.fillExit(out, "", exitOwner(id), "")
		redactMemberNodeExit(out)
		return out
	case "source":
		b.fillExit(out, "", exitOwner(id), exitOwner(id))
	default:
		out.Port = e.Port
		b.fillExit(out, e.Address, exitOwner(id), "")
		out.Sub = e.Address + ":" + strconv.Itoa(e.Port)
	}
	return out
}

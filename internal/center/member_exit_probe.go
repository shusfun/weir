package center

import "github.com/gin-gonic/gin"

func asGinMap(x any) gin.H {
	if m, ok := x.(gin.H); ok {
		return m
	}
	if m, ok := x.(map[string]any); ok {
		return gin.H(m)
	}
	return nil
}

func probeInt(raw any) int {
	switch id := raw.(type) {
	case int:
		return id
	case int64:
		return int(id)
	case float64:
		return int(id)
	}
	return 0
}

// sanitizeMemberExitProbes 过滤非管理员可见的探针（只留中心与已授权 VPS），替换来源名占位，并在过滤完成后剥离 gate_id。
func sanitizeMemberExitProbes(v gin.H, uses, probes []gin.H, singleProbe any, hasSingleProbe bool, allowedGates map[int]bool, isOwn bool) []gin.H {
	probeAllowed := func(probe any) bool {
		m := asGinMap(probe)
		if m == nil {
			return false
		}
		loc, _ := m["location"].(string)
		gid := probeInt(m["gate_id"])
		return loc == "center" || (loc == "gate" && gid > 0 && allowedGates[gid])
	}
	stripProbeGateID := func(probe any) {
		if m := asGinMap(probe); m != nil {
			delete(m, "gate_id")
		}
	}
	if uses != nil {
		for _, item := range uses {
			item["name"], item["gate_name"] = memberEntryGateLabel, memberEntryGateLabel
			gateAllowed := allowedGates[probeInt(item["gate_id"])]
			if p, has := item["probe"]; has {
				if !gateAllowed || !probeAllowed(p) {
					delete(item, "probe")
				} else {
					sanitizeProbeSourceGate(p, !isOwn)
					stripProbeGateID(p)
				}
			}
			delete(item, "gate_id")
		}
	}
	if probes != nil {
		filtered := make([]gin.H, 0, len(probes))
		for _, p := range probes {
			if !probeAllowed(p) {
				continue
			}
			sanitizeProbeSourceGate(p, !isOwn)
			stripProbeGateID(p)
			filtered = append(filtered, p)
		}
		v["probes"], probes = filtered, filtered
	}
	if hasSingleProbe {
		if !probeAllowed(singleProbe) {
			delete(v, "probe")
		} else {
			sanitizeProbeSourceGate(singleProbe, !isOwn)
			stripProbeGateID(singleProbe)
		}
	}
	return probes
}

// sanitizeMemberExitApplications 剥离保存出口返回的应用结果中的 gate_id 与 VPS 真名。
func sanitizeMemberExitApplications(v gin.H) {
	switch apps := v["applications"].(type) {
	case []exitApplyResult:
		out := make([]gin.H, 0, len(apps))
		for _, a := range apps {
			item := gin.H{"name": memberEntryGateLabel, "status": a.Status}
			if a.Reason != "" {
				item["reason"] = a.Reason
			}
			out = append(out, item)
		}
		v["applications"] = out
	case []gin.H:
		for _, item := range apps {
			if item == nil {
				continue
			}
			delete(item, "gate_id")
			item["name"] = memberEntryGateLabel
		}
	}
}

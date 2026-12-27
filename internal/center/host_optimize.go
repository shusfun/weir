package center

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/packages/contracts"
)

func buildHostOptimizeItems(health *contracts.HealthCheck) []contracts.HostRepairTask {
	items := slices.Clone(contracts.HostNetworkProfile)
	if health != nil && health.MTU != nil && *health.MTU > 0 && *health.MTU < 1500 {
		items = append(items, contracts.HostTCPMSSRepair)
	}
	return items
}

func decodeHostOptimizeResult(raw map[string]any) (contracts.HostOptimizeResult, bool, error) {
	if len(raw) == 0 {
		return contracts.HostOptimizeResult{}, false, nil
	}
	_, hasApplied := raw["applied"]
	_, hasRolledBack := raw["rolled_back"]
	if !hasApplied && !hasRolledBack {
		return contracts.HostOptimizeResult{}, false, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return contracts.HostOptimizeResult{}, true, err
	}
	var res contracts.HostOptimizeResult
	if err := json.Unmarshal(b, &res); err != nil {
		return contracts.HostOptimizeResult{}, true, err
	}
	if res.Applied == nil {
		res.Applied = []contracts.HostOptimizeStep{}
	}
	return res, true, nil
}

func (s *Server) optimizeGateNetwork(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	items := buildHostOptimizeItems(hostHealth(g))

	preview := make([]string, 0, len(items))
	for _, it := range items {
		preview = append(preview, it.Key+"="+it.Value)
	}
	if dryRun(c, dryResult{Preview: preview}) {
		return
	}

	if !gateOnline(g) {
		failure(c, 409, "gate_offline")
		return
	}
	ctx := c.Request.Context()
	supported, err := s.gateSupportsTask(ctx, g, contracts.ActionHostOptimize)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if !supported {
		failure(c, 409, "gate_upgrade_required")
		return
	}

	raw, probeErr := s.gateProbe(ctx, g, contracts.ActionHostOptimize, map[string]any{"items": items}, 60*time.Second)
	res, hasResult, decodeErr := decodeHostOptimizeResult(raw)
	if hasResult {
		if decodeErr != nil {
			s.audit(c, "gate.optimize_network", "gate:"+itoa(g.ID), "failed")
			s.notifyConsole("gate", itoa(g.ID))
			failInternal(c, 502, "gate_optimize_invalid", decodeErr)
			return
		}
		// Gate 调优未全部成功时会同时返回完整 result 和失败状态，err != nil 时强制保持 OK=false。
		if probeErr != nil {
			res.OK = false
		}
		auditResult := "failed"
		if res.OK {
			auditResult = "ok"
		}
		s.audit(c, "gate.optimize_network", "gate:"+itoa(g.ID), auditResult)
		s.notifyConsole("gate", itoa(g.ID))
		c.JSON(200, res)
		return
	}

	if errors.Is(probeErr, errGateOffline) {
		failure(c, 409, "gate_offline")
		return
	}
	if errors.Is(probeErr, errNoWorker) {
		failure(c, 409, "gate_upgrade_required")
		return
	}
	s.audit(c, "gate.optimize_network", "gate:"+itoa(g.ID), "failed")
	s.notifyConsole("gate", itoa(g.ID))
	detail := "Gate 未返回调优结果"
	if probeErr != nil {
		detail = probeErr.Error()
	}
	failDetail(c, 502, "gate_optimize_failed", detail, nil)
}

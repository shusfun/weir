package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

// 资产画像与推荐方案的统一阈值，集中维护以免各处口径漂移。
const (
	// 下行带宽 >= 300 Mbps 视为高带宽入口机。
	advisorHighBandwidthMbps = 300.0
	// 晚高峰对比默认回溯 7 天，兼顾样本量与近期线路变化。
	advisorPeakCompareDays = 7
	// 出口或 VPS 到期临近窗口为 7 天，便于提前续费或切换。
	advisorExitExpiringDays = 7
	// 基准体检结果超过 7 天视为过期，建议重测。
	advisorBenchmarkStaleDays = 7
	// AI 出口跳数硬上限：0 跳直出或 1 跳固定落地，杜绝多层套娃。
	advisorMaxAIHops = 1
	// AI 专线组默认最多推荐 2 台低延迟健康入口 VPS。
	advisorMaxAIEntryGates = 2
	// exitHops 递归深度上限，防止异常引用链耗尽栈或产生长循环。
	advisorMaxExitHopDepth = 4
)

func (s *Server) advisorGateBenchmarkFn(ctx context.Context, gateID int) (*contracts.GateBenchmark, error) {
	if s != nil && s.hooks.advisorGateBenchmark != nil {
		return s.hooks.advisorGateBenchmark(ctx, gateID)
	}
	return s.cachedGateBenchmark(ctx, gateID)
}

func (s *Server) advisorExitPurityFn(ctx context.Context, exitID int) (*contracts.ExitPurity, error) {
	if s != nil && s.hooks.advisorExitPurity != nil {
		return s.hooks.advisorExitPurity(ctx, exitID)
	}
	return s.cachedExitPurity(ctx, exitID)
}

func (s *Server) advisorPeakCompareFn(ctx context.Context, gateID, days int) (contracts.PeakCompare, error) {
	if s != nil && s.hooks.advisorPeakCompare != nil {
		return s.hooks.advisorPeakCompare(ctx, gateID, days)
	}
	return s.peakCompare(ctx, gateID, days)
}

func (s *Server) advisorUserProxyModeFn(ctx context.Context, uid int) (string, int, error) {
	if s != nil && s.hooks.advisorUserProxyMode != nil {
		return s.hooks.advisorUserProxyMode(ctx, uid)
	}
	return s.userProxyMode(ctx, uid)
}

func hostHealth(g *ent.Gate) *contracts.HealthCheck {
	if g == nil || g.Host == nil {
		return nil
	}
	raw, ok := g.Host["health"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	// json-err-tolerated: 返回 nil 即「体检数据未知」，与未上报同等处理，不当作健康
	if err != nil {
		slog.Warn("encode gate host health failed", "gate_id", g.ID, "err", sanitizeReasonError(err))
		return nil
	}
	var hc contracts.HealthCheck
	// json-err-tolerated: 返回 nil 即「体检数据未知」，与未上报同等处理，不当作健康
	if err := json.Unmarshal(b, &hc); err != nil {
		slog.Warn("decode gate host health failed", "gate_id", g.ID, "err", sanitizeReasonError(err))
		return nil
	}
	return &hc
}

type peakDropInfo struct {
	nodeID      int
	dropPct     float64
	samplesDay  int
	samplesPeak int
}

// peakMaxDropCandidate 仅从样本充足且白天吞吐达标的节点中挑选晚高峰跌幅最大者。
// 无节点满足条件时返回 nil（未知），不把低流量噪声当成 0% 或限速。
func peakMaxDropCandidate(pc contracts.PeakCompare) *peakDropInfo {
	var best *peakDropInfo
	for _, n := range pc.Nodes {
		if n.DropPct == nil || n.DaytimeP90BPS == nil {
			continue
		}
		if n.SamplesDay < advisorPeakDropMinSamples || n.SamplesPeak < advisorPeakDropMinSamples {
			continue
		}
		if *n.DaytimeP90BPS < advisorPeakDropMinDaytimeBPS {
			continue
		}
		if best == nil || *n.DropPct > best.dropPct {
			best = &peakDropInfo{
				nodeID:      n.NodeID,
				dropPct:     *n.DropPct,
				samplesDay:  n.SamplesDay,
				samplesPeak: n.SamplesPeak,
			}
		}
	}
	return best
}

func exitLabel(e *ent.Exit) string {
	if e == nil {
		return "未知出口"
	}
	if name := strings.TrimSpace(e.Remark); name != "" {
		return name
	}
	if tag := strings.TrimSpace(e.Tag); tag != "" {
		return tag
	}
	return fmt.Sprintf("出口 #%d", e.ID)
}

func purityRiskRank(risk string) int {
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case "low":
		return 0
	case "medium":
		return 1
	default:
		// 未知风险有意排在所有已知等级之后，避免被误排到低风险候选前面。
		return 9
	}
}

func purityTypeRank(typ string) int {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "residential":
		return 0
	case "isp":
		return 1
	case "hosting":
		return 3
	default:
		// 未知类型有意排在所有已知类型（含 hosting=3）之后，避免被误排到前面。
		return 9
	}
}

func purityRiskLabel(risk string) string {
	switch v := strings.ToLower(strings.TrimSpace(risk)); v {
	case "low", "medium", "high":
		return v
	default:
		return "未知"
	}
}

func purityTypeLabel(typ string) string {
	switch v := strings.ToLower(strings.TrimSpace(typ)); v {
	case "residential", "isp", "hosting":
		return v
	default:
		return "未知"
	}
}

func (s *Server) resolveScenarioTarget(c *gin.Context) (target *ent.User, scope string, ok bool) {
	ctx := c.Request.Context()
	raw := strings.TrimSpace(c.Query("user"))
	if raw == "" {
		primary, err := s.Store.Ent.User.Query().
			Where(user.RoleEQ(user.RoleAdmin)).
			Order(ent.Asc(user.FieldCreatedAt, user.FieldID)).
			First(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return nil, "", false
		}
		return primary, "global", true
	}
	uid, err := strconv.Atoi(raw)
	if err != nil || uid <= 0 {
		failure(c, 400, "invalid_user")
		return nil, "", false
	}
	u, err := s.Store.Ent.User.Get(ctx, uid)
	if ent.IsNotFound(err) {
		failure(c, 404, "user_not_found")
		return nil, "", false
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return nil, "", false
	}
	if u.Role == user.RoleAdmin {
		return u, "global", true
	}
	return u, "user", true
}

type advisorGateInfo struct {
	gate            *ent.Gate
	online          bool
	colocated       bool
	health          *contracts.HealthCheck
	bench           *contracts.GateBenchmark
	maxDropPct      *float64
	forecast        gateTrafficForecast
	quotaProtected  bool
	rateLimited     bool
	rateLimitReason string
	highBandwidth   bool
	stealAvg1h      *float64
	stealWarn       bool
	nonProxyWarn    bool
	qdiscNeedsTune  bool
	benchStale      bool
	enabledNodes    int
	excluded        bool
	reasons         []string
	warnings        []string
	eligibility     gateEligibilityResult
}

type advisorExitInfo struct {
	exit        *ent.Exit
	hops        int
	hopErr      error
	purity      *contracts.ExitPurity
	expired     bool
	expiring    bool
	refCount    int
	aiCandidate bool
}

func (s *Server) getScenarioAdvisor(c *gin.Context) {
	target, scope, ok := s.resolveScenarioTarget(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	siteOrigin, err := s.siteOriginChecked(c)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	advisor, err := s.buildScenarioAdvisorWithOrigin(ctx, target, scope, siteOrigin)
	if err != nil {
		if errors.Is(err, errProtectedHostsUnavailable) {
			failInternal(c, 503, "settings_unavailable", err)
			return
		}
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, advisor)
}

func (s *Server) buildScenarioAdvisor(ctx context.Context, target *ent.User, scope string) (contracts.ScenarioAdvisor, error) {
	return s.buildScenarioAdvisorWithOrigin(ctx, target, scope, "")
}

func (s *Server) buildScenarioAdvisorWithOrigin(ctx context.Context, target *ent.User, scope, siteOrigin string) (contracts.ScenarioAdvisor, error) {
	now := s.advisorNowUTC()
	mode, followers, err := s.advisorUserProxyModeFn(ctx, target.ID)
	if err != nil {
		return contracts.ScenarioAdvisor{}, fmt.Errorf("读取用户代理模式失败: %w", err)
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Order(ent.Asc(gate.FieldID)).All(ctx)
	if err != nil {
		return contracts.ScenarioAdvisor{}, err
	}
	exits, err := s.Store.Ent.Exit.Query().Where(entexit.EnabledEQ(true)).Order(ent.Asc(entexit.FieldID)).All(ctx)
	if err != nil {
		return contracts.ScenarioAdvisor{}, err
	}
	allNodes, err := s.Store.Ent.Node.Query().Order(ent.Asc(node.FieldID)).All(ctx)
	if err != nil {
		return contracts.ScenarioAdvisor{}, err
	}

	gateEnabledNodes := make(map[int]int, len(gates))
	exitRefCount := make(map[int]int, len(exits))
	for _, n := range allNodes {
		if n.Enabled {
			gateEnabledNodes[n.GateID]++
		}
		exitRefCount[n.ExitID]++
	}

	dailyEligibility, err := s.gateEligibilityBatch(ctx, gates, gatePurposeDaily, 0, now)
	if err != nil {
		return contracts.ScenarioAdvisor{}, err
	}
	gateInfos := make([]advisorGateInfo, 0, len(gates))
	for _, g := range gates {
		res := dailyEligibility[g.ID]
		hc := hostHealth(g)
		nonProxyWarn := hc != nil && len(hc.TopNonProxyProcs) > 0
		qdiscNeedsTune := hc != nil && hc.ActualQdisc != nil && *hc.ActualQdisc != "fq"
		highBW := res.Facts.Bench != nil && res.Facts.Bench.DownloadMbps != nil && *res.Facts.Bench.DownloadMbps >= advisorHighBandwidthMbps
		benchStale := res.Facts.Bench == nil || res.Facts.Bench.MeasuredAt.IsZero() || now.Sub(res.Facts.Bench.MeasuredAt) > advisorBenchmarkStaleDays*24*time.Hour
		enabledCnt := gateEnabledNodes[g.ID]
		gateInfos = append(gateInfos, advisorGateInfo{
			gate:            g,
			online:          res.Facts.Online,
			colocated:       res.Facts.Colocated,
			health:          hc,
			bench:           res.Facts.Bench,
			maxDropPct:      res.Facts.MaxDropPct,
			forecast:        res.Facts.Forecast,
			quotaProtected:  res.Facts.QuotaProtected,
			rateLimited:     res.Facts.RateLimited,
			rateLimitReason: res.Facts.RateLimitReason,
			highBandwidth:   highBW,
			stealAvg1h:      res.Facts.StealAvg1h,
			stealWarn:       res.Facts.StealWarn,
			nonProxyWarn:    nonProxyWarn,
			qdiscNeedsTune:  qdiscNeedsTune,
			benchStale:      benchStale,
			enabledNodes:    enabledCnt,
			excluded:        res.Excluded,
			reasons:         res.Reasons,
			warnings:        res.Warnings,
			eligibility:     res,
		})
	}

	exitInfos := make([]advisorExitInfo, 0, len(exits))
	var aiCandidates []advisorExitInfo
	for _, ex := range exits {
		hops, hopErr := s.exitHops(ctx, ex)
		purity, err := s.advisorExitPurityFn(ctx, ex.ID)
		if err != nil {
			return contracts.ScenarioAdvisor{}, fmt.Errorf("读取出口 %d 纯净度失败: %w", ex.ID, err)
		}
		expired := ex.ExpiresAt != nil && !ex.ExpiresAt.IsZero() && !ex.ExpiresAt.After(now)
		expiring := ex.ExpiresAt != nil && !ex.ExpiresAt.IsZero() && ex.ExpiresAt.After(now) && ex.ExpiresAt.Sub(now) <= advisorExitExpiringDays*24*time.Hour
		googleBlocked := purity != nil && purity.GoogleOK != nil && !*purity.GoogleOK
		isAI := hopErr == nil && hops <= advisorMaxAIHops && !expired &&
			purity != nil && (purity.Risk == "low" || purity.Risk == "medium") && !googleBlocked
		info := advisorExitInfo{
			exit:        ex,
			hops:        hops,
			hopErr:      hopErr,
			purity:      purity,
			expired:     expired,
			expiring:    expiring,
			refCount:    exitRefCount[ex.ID],
			aiCandidate: isAI,
		}
		exitInfos = append(exitInfos, info)
		if isAI {
			aiCandidates = append(aiCandidates, info)
		}
	}

	sort.Slice(aiCandidates, func(i, j int) bool {
		ri, rj := purityRiskRank(aiCandidates[i].purity.Risk), purityRiskRank(aiCandidates[j].purity.Risk)
		if ri != rj {
			return ri < rj
		}
		ti, tj := purityTypeRank(aiCandidates[i].purity.Type), purityTypeRank(aiCandidates[j].purity.Type)
		if ti != tj {
			return ti < tj
		}
		return aiCandidates[i].exit.ID < aiCandidates[j].exit.ID
	})

	var aiEligibility map[int]gateEligibilityResult
	hasSingBoxAI := make(map[int]bool, len(gates))
	hasXrayAI := make(map[int]bool, len(gates))
	if len(aiCandidates) > 0 {
		chosenExitID := aiCandidates[0].exit.ID
		for _, n := range allNodes {
			if !n.Enabled || n.Role != node.RoleClient || n.ExitID != chosenExitID {
				continue
			}
			switch n.Kernel {
			case "sing-box":
				hasSingBoxAI[n.GateID] = true
			case "xray":
				hasXrayAI[n.GateID] = true
			}
		}
		// 延迟基准仅纳入有指向该出口的启用 client sing-box 节点的 Gate，避免无 AI 节点的 Gate 拉低 best RTT。
		aiBenchGates := make([]*ent.Gate, 0, len(hasSingBoxAI))
		for _, g := range gates {
			if hasSingBoxAI[g.ID] {
				aiBenchGates = append(aiBenchGates, g)
			}
		}
		aiEligibility, err = s.gateEligibilityBatch(ctx, aiBenchGates, gatePurposeAI, chosenExitID, now)
		if err != nil {
			return contracts.ScenarioAdvisor{}, err
		}
		// 仅有 Xray 节点的 Gate 不参与 AI 延迟基准，沿用 daily 资格保留补建 sing-box 节点的提示。
		for _, g := range gates {
			if !hasSingBoxAI[g.ID] && hasXrayAI[g.ID] {
				aiEligibility[g.ID] = dailyEligibility[g.ID]
			}
		}
	}

	assets := make([]contracts.ScenarioAsset, 0, len(gateInfos)+len(exitInfos))
	advice := make([]contracts.ScenarioAdvice, 0)
	onlineNonColocated := 0
	onlineGates := 0
	unmeasuredOnline := make([]string, 0)

	for _, gi := range gateInfos {
		if gi.online {
			onlineGates++
			if !gi.colocated {
				onlineNonColocated++
			}
			if gi.bench == nil {
				unmeasuredOnline = append(unmeasuredOnline, gi.gate.Name)
			}
		}
		role := contracts.AssetRolePrimaryEntry
		badges := make([]string, 0, 5)
		switch {
		case gi.colocated:
			role = contracts.AssetRoleCenterOnly
			badges = append(badges, "中心同机")
		case gi.quotaProtected:
			role = contracts.AssetRoleQuotaProtected
		case gi.enabledNodes == 0:
			role = contracts.AssetRoleIdleCleanup
			badges = append(badges, "无启用节点")
		case gi.online && !gi.rateLimited && gi.highBandwidth:
			role = contracts.AssetRoleHighBandwidth
		}
		if gi.quotaProtected {
			if quotaBadges, sev, title, reason := gateQuotaAdvice(gi.gate.Name, gi.eligibility.Facts); sev != "" {
				badges = append(badges, quotaBadges...)
				advice = append(advice, contracts.ScenarioAdvice{
					ID:          fmt.Sprintf("gate-%d-quota", gi.gate.ID),
					Severity:    sev,
					TargetKind:  "gate",
					TargetID:    gi.gate.ID,
					Title:       title,
					Reason:      reason,
					ActionLabel: "查看详情",
					ActionKind:  "open_detail",
				})
			}
		}
		if gi.bench == nil || gi.bench.DownloadMbps == nil {
			badges = append(badges, "带宽未测")
		}
		if gi.rateLimited {
			badges = append(badges, "限速机")
		}
		if !gi.online {
			badges = append(badges, "离线")
		}
		if gi.stealWarn {
			badges = append(badges, "CPU 争抢")
		}
		if len(aiCandidates) > 0 && !aiEligibility[gi.gate.ID].Excluded && !hasSingBoxAI[gi.gate.ID] && hasXrayAI[gi.gate.ID] {
			badges = append(badges, "仅有 Xray 节点")
			advice = append(advice, contracts.ScenarioAdvice{
				ID:          fmt.Sprintf("gate-%d-ai-xray-only", gi.gate.ID),
				Severity:    "warn",
				TargetKind:  "gate",
				TargetID:    gi.gate.ID,
				Title:       gi.gate.Name + " 需创建 sing-box 入口节点",
				Reason:      "该入口仅有 Xray 节点，请在该 VPS 创建 sing-box 的 Hysteria2/TUIC 节点",
				ActionLabel: "查看详情",
				ActionKind:  "open_detail",
			})
		}
		if gi.nonProxyWarn {
			badges = append(badges, "非代理高占")
		}
		if gi.qdiscNeedsTune {
			badges = append(badges, "qdisc 非 fq")
		}
		if gi.gate.ExpiresAt != nil && !gi.gate.ExpiresAt.IsZero() && gi.gate.ExpiresAt.Sub(now) <= advisorExitExpiringDays*24*time.Hour {
			if !gi.gate.ExpiresAt.After(now) {
				badges = append(badges, "已过期")
			} else {
				badges = append(badges, "7 天内到期")
			}
		}

		actions := make([]contracts.ScenarioAction, 0, 3)
		if gi.qdiscNeedsTune || gi.stealWarn {
			actions = append(actions, contracts.ScenarioAction{ID: "optimize_network", Label: "一键网络调优", Kind: "optimize_network"})
			reasonParts := make([]string, 0, 2)
			if gi.qdiscNeedsTune {
				reasonParts = append(reasonParts, fmt.Sprintf("实际 qdisc 为 %s（非 fq）", *gi.health.ActualQdisc))
			}
			if gi.stealWarn {
				if gi.stealAvg1h != nil {
					reasonParts = append(reasonParts, fmt.Sprintf("近 1 小时平均 CPU steal 达 %.1f%%（阈值 %.0f%%）", *gi.stealAvg1h, gateStealThresholdPct()))
				} else {
					reasonParts = append(reasonParts, fmt.Sprintf("CPU steal 达阈值 %.0f%%", gateStealThresholdPct()))
				}
			}
			advice = append(advice, contracts.ScenarioAdvice{
				ID:          fmt.Sprintf("gate-%d-optimize", gi.gate.ID),
				Severity:    "warn",
				TargetKind:  "gate",
				TargetID:    gi.gate.ID,
				Title:       gi.gate.Name + " 建议网络调优",
				Reason:      strings.Join(reasonParts, "，"),
				ActionLabel: "一键网络调优",
				ActionKind:  "optimize_network",
			})
		}
		if gi.benchStale {
			actions = append(actions, contracts.ScenarioAction{ID: "benchmark", Label: "基准体检", Kind: "benchmark"})
			if gi.online && !gi.colocated {
				why := "尚未做过基准体检，带宽与回程未知"
				if gi.bench != nil {
					why = "上次基准体检已超过 7 天，建议重测"
				}
				advice = append(advice, contracts.ScenarioAdvice{
					ID:          fmt.Sprintf("gate-%d-benchmark", gi.gate.ID),
					Severity:    "info",
					TargetKind:  "gate",
					TargetID:    gi.gate.ID,
					Title:       gi.gate.Name + " 需要基准体检",
					Reason:      why,
					ActionLabel: "查看详情",
					ActionKind:  "open_detail",
				})
			}
		}
		actions = append(actions, contracts.ScenarioAction{ID: "open_detail", Label: "查看详情", Kind: "open_detail"})

		if gi.rateLimited {
			advice = append(advice, contracts.ScenarioAdvice{
				ID:          fmt.Sprintf("gate-%d-ratelimit", gi.gate.ID),
				Severity:    "warn",
				TargetKind:  "gate",
				TargetID:    gi.gate.ID,
				Title:       gi.gate.Name + " 存在限速提醒（自动池保留，主备排后）",
				Reason:      gi.rateLimitReason,
				ActionLabel: "查看详情",
				ActionKind:  "open_detail",
			})
		}
		if gi.nonProxyWarn {
			names := make([]string, 0, len(gi.health.TopNonProxyProcs))
			for _, p := range gi.health.TopNonProxyProcs {
				names = append(names, fmt.Sprintf("%s(%.1f%%)", p.Name, p.CPUPct))
			}
			advice = append(advice, contracts.ScenarioAdvice{
				ID:          fmt.Sprintf("gate-%d-nonproxy", gi.gate.ID),
				Severity:    "warn",
				TargetKind:  "gate",
				TargetID:    gi.gate.ID,
				Title:       gi.gate.Name + " 存在非代理高占进程",
				Reason:      "发现非代理进程占用较高：" + strings.Join(names, "、"),
				ActionLabel: "查看详情",
				ActionKind:  "open_detail",
			})
		}

		reasons, warnings := eligibilityView(gi.eligibility, true, gi.gate.Status == gate.StatusActive)
		assets = append(assets, contracts.ScenarioAsset{
			Kind:     "gate",
			ID:       gi.gate.ID,
			Name:     gi.gate.Name,
			Role:     role,
			Badges:   badges,
			Summary:  formatGateSummary(gi),
			Actions:  actions,
			Reasons:  reasons,
			Warnings: warnings,
		})
	}

	for _, ei := range exitInfos {
		role := ""
		badges := make([]string, 0, 5)
		switch {
		case ei.aiCandidate:
			role = contracts.AssetRoleAIFixedExit
		case ei.refCount == 0:
			role = contracts.AssetRoleIdleCleanup
		}
		if ei.hopErr != nil {
			badges = append(badges, "跳数异常")
		} else {
			badges = append(badges, fmt.Sprintf("%d 跳", ei.hops))
		}
		if ei.purity == nil {
			badges = append(badges, "纯净度未测")
		} else {
			badges = append(badges, "风险 "+purityRiskLabel(ei.purity.Risk))
			badges = append(badges, "类型 "+purityTypeLabel(ei.purity.Type))
			if ei.purity.GoogleOK != nil && !*ei.purity.GoogleOK {
				badges = append(badges, "Google 不可达")
			}
		}
		if ei.expired {
			badges = append(badges, "已过期")
		} else if ei.expiring {
			badges = append(badges, "7 天内到期")
			advice = append(advice, contracts.ScenarioAdvice{
				ID:          fmt.Sprintf("exit-%d-expiring", ei.exit.ID),
				Severity:    "warn",
				TargetKind:  "exit",
				TargetID:    ei.exit.ID,
				Title:       exitLabel(ei.exit) + " 即将到期",
				Reason:      fmt.Sprintf("到期时间 %s（7 天内），请及时续费或切换固定落地", ei.exit.ExpiresAt.Format("2006-01-02")),
				ActionLabel: "查看详情",
				ActionKind:  "open_detail",
			})
		}
		if ei.refCount == 0 {
			badges = append(badges, "未被节点引用")
		}

		assets = append(assets, contracts.ScenarioAsset{
			Kind:    "exit",
			ID:      ei.exit.ID,
			Name:    exitLabel(ei.exit),
			Role:    role,
			Badges:  badges,
			Summary: formatExitSummary(ei),
			Actions: []contracts.ScenarioAction{{ID: "open_detail", Label: "查看详情", Kind: "open_detail"}},
		})
	}

	if len(aiCandidates) == 0 {
		advice = append([]contracts.ScenarioAdvice{{
			ID:          "missing-ai-exit",
			Severity:    "critical",
			TargetKind:  "exit",
			TargetID:    0,
			Title:       "缺少可用的 AI 固定落地",
			Reason:      "需要一个固定的干净落地 IP（住宅/ISP 优先），用于 AI 账号登录与 API，不随线路切换",
			ActionLabel: "查看详情",
			ActionKind:  "open_detail",
		}}, advice...)
	}

	protected, err := s.protectedHosts(ctx, siteOrigin)
	if err != nil {
		return contracts.ScenarioAdvisor{}, protectedHostsErr(err)
	}
	pol, err := loadPolicy(target)
	if err != nil {
		return contracts.ScenarioAdvisor{}, err
	}
	directDomains := existingDirectDomains(pol, protected)
	hasDirectBypass := false
	for _, e := range pol.Custom.Entries {
		if e.Enabled && e.Target == "direct" && e.Bypass && (e.Kind == "domain" || e.Kind == "domain_suffix") {
			hasDirectBypass = true
			break
		}
	}

	checklist := make([]contracts.ScenarioChecklistItem, 0, 4)
	entryItem := contracts.ScenarioChecklistItem{
		ID:          "entry_vps",
		Title:       "入口 VPS",
		Requirement: "至少需要 1 台在线且非中心同机的入口 VPS",
	}
	if onlineNonColocated > 0 {
		entryItem.Status = "ready"
		entryItem.Detail = fmt.Sprintf("已有 %d 台在线非同机 VPS 可做入口", onlineNonColocated)
	} else {
		entryItem.Status = "missing"
		entryItem.Detail = "当前没有在线的非同机 VPS"
	}
	checklist = append(checklist, entryItem)

	aiItem := contracts.ScenarioChecklistItem{
		ID:          "ai_exit",
		Title:       "AI 固定落地",
		Requirement: "需要一个固定的干净落地 IP（住宅/ISP 优先），用于 AI 账号登录与 API，不随线路切换",
	}
	if len(aiCandidates) > 0 {
		aiItem.Status = "ready"
		aiItem.Detail = fmt.Sprintf("候选 %d 个，推荐「%s」", len(aiCandidates), exitLabel(aiCandidates[0].exit))
	} else {
		aiItem.Status = "missing"
		aiItem.Detail = "暂无满足纯净度（low/medium）、<=1 跳、未过期且 Google 可达的落地出口"
	}
	checklist = append(checklist, aiItem)

	directItem := contracts.ScenarioChecklistItem{
		ID:          "direct_domains",
		Title:       "自建业务直连域名",
		Requirement: "自建在同一台 VPS 上的业务域名请提供，编排后直连并绕过代理",
	}
	if hasDirectBypass {
		directItem.Status = "ready"
		directItem.Detail = fmt.Sprintf("已配置 %d 个直连域名（含彻底绕过）", len(directDomains))
	} else {
		directItem.Status = "warn"
		directItem.Detail = "自建在同一台 VPS 上的业务域名请提供，编排后直连并绕过代理"
	}
	checklist = append(checklist, directItem)

	benchItem := contracts.ScenarioChecklistItem{
		ID:          "benchmark",
		Title:       "VPS 基准体检",
		Requirement: "所有在线 VPS 应完成基准体检以识别限速与回程质量",
	}
	switch {
	case onlineGates == 0:
		benchItem.Status = "missing"
		benchItem.Detail = "当前没有在线 VPS"
	case len(unmeasuredOnline) == 0:
		benchItem.Status = "ready"
		benchItem.Detail = "全部在线 VPS 均已完成基准体检"
	default:
		benchItem.Status = "warn"
		benchItem.Detail = "以下在线 VPS 尚未测速体检：" + strings.Join(unmeasuredOnline, "、")
	}
	checklist = append(checklist, benchItem)

	plan := buildRecommendedPlan(gateInfos, aiCandidates, aiEligibility, hasSingBoxAI, hasXrayAI, directDomains)
	return contracts.ScenarioAdvisor{
		Scope:           scope,
		UserID:          target.ID,
		UserName:        firstNonEmpty(target.Name, target.Email),
		OverrideMode:    mode,
		FollowersCount:  followers,
		Checklist:       checklist,
		Assets:          assets,
		Advice:          advice,
		RecommendedPlan: plan,
	}, nil
}

func formatGateSummary(gi advisorGateInfo) string {
	parts := make([]string, 0, 6)
	if gi.bench != nil && gi.bench.DownloadMbps != nil {
		parts = append(parts, fmt.Sprintf("带宽 %.0f Mbps", *gi.bench.DownloadMbps))
	} else {
		parts = append(parts, "带宽未测")
	}
	if gi.bench != nil && (gi.bench.ReturnRoutes.CT != "" || gi.bench.ReturnRoutes.CU != "" || gi.bench.ReturnRoutes.CM != "") {
		var rr []string
		if gi.bench.ReturnRoutes.CT != "" {
			rr = append(rr, "电信:"+gi.bench.ReturnRoutes.CT)
		}
		if gi.bench.ReturnRoutes.CU != "" {
			rr = append(rr, "联通:"+gi.bench.ReturnRoutes.CU)
		}
		if gi.bench.ReturnRoutes.CM != "" {
			rr = append(rr, "移动:"+gi.bench.ReturnRoutes.CM)
		}
		parts = append(parts, "回程 "+strings.Join(rr, "/"))
	} else {
		parts = append(parts, "回程未测")
	}
	if gi.health != nil && gi.health.CPUSteal != nil {
		parts = append(parts, fmt.Sprintf("steal %.1f%%", *gi.health.CPUSteal))
	} else {
		parts = append(parts, "steal 未测")
	}
	if gi.health != nil && gi.health.ActualQdisc != nil {
		parts = append(parts, "qdisc "+*gi.health.ActualQdisc)
	} else {
		parts = append(parts, "qdisc 未测")
	}
	if gi.maxDropPct != nil {
		parts = append(parts, fmt.Sprintf("晚高峰跌幅 %.1f%%", *gi.maxDropPct))
	} else {
		parts = append(parts, "晚高峰未测")
	}
	if gi.health != nil && len(gi.health.TopNonProxyProcs) > 0 {
		names := make([]string, 0, len(gi.health.TopNonProxyProcs))
		for _, p := range gi.health.TopNonProxyProcs {
			names = append(names, p.Name)
		}
		parts = append(parts, "高占进程 "+strings.Join(names, "、"))
	}
	return strings.Join(parts, " · ")
}

func formatExitSummary(ei advisorExitInfo) string {
	parts := make([]string, 0, 4)
	parts = append(parts, "类型 "+string(ei.exit.Kind))
	if ei.hopErr != nil {
		parts = append(parts, "跳数异常（"+ei.hopErr.Error()+"）")
	} else {
		parts = append(parts, fmt.Sprintf("%d 跳", ei.hops))
	}
	if ei.purity == nil {
		parts = append(parts, "纯净度未测")
	} else {
		parts = append(parts, fmt.Sprintf("纯净度风险 %s / %s", purityRiskLabel(ei.purity.Risk), purityTypeLabel(ei.purity.Type)))
		if ei.purity.GoogleOK == nil {
			parts = append(parts, "Google 未测")
		} else if *ei.purity.GoogleOK {
			parts = append(parts, "Google 可达")
		} else {
			parts = append(parts, "Google 不可达")
		}
	}
	return strings.Join(parts, " · ")
}

func existingDirectDomains(pol contracts.ProxyPolicy, protected []subout.ProtectedHost) []string {
	seen := make(map[string]bool)
	out := make([]string, 0)
	for _, e := range pol.Custom.Entries {
		if !e.Enabled || e.Target != "direct" || (e.Kind != "domain" && e.Kind != "domain_suffix") {
			continue
		}
		v := strings.TrimSpace(e.Value)
		if v == "" || seen[v] {
			continue
		}
		if _, hit := subout.MatchesProtectedHost(protected, e.Kind, v); hit {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func exitRTTMS(bench *contracts.GateBenchmark, exitID int) (float64, bool) {
	if bench == nil {
		return 0, false
	}
	for _, r := range bench.ExitRTTs {
		if r.ExitID == exitID && r.RTTMS != nil {
			return *r.RTTMS, true
		}
	}
	return 0, false
}

func buildRecommendedPlan(gates []advisorGateInfo, aiCandidates []advisorExitInfo, aiEligibility map[int]gateEligibilityResult, hasSingBoxAI, hasXrayAI map[int]bool, directDomains []string) contracts.ScenarioPlan {
	plan := contracts.ScenarioPlan{
		AIEntryGateIDs:             make([]int, 0),
		DailyGateIDs:               make([]int, 0),
		ExcludedGateIDs:            make([]int, 0),
		DirectDomains:              directDomains,
		IncludeCloudflareChallenge: true,
		SummaryLines:               make([]string, 0),
		ChangesPreview:             make([]string, 0),
	}
	eligible := make([]advisorGateInfo, 0)
	for _, gi := range gates {
		if gi.excluded {
			plan.ExcludedGateIDs = append(plan.ExcludedGateIDs, gi.gate.ID)
			plan.SummaryLines = append(plan.SummaryLines, fmt.Sprintf("已排除 VPS「%s」：%s", gi.gate.Name, strings.Join(gi.reasons, "；")))
			continue
		}
		eligible = append(eligible, gi)
		plan.DailyGateIDs = append(plan.DailyGateIDs, gi.gate.ID)
		if len(gi.warnings) > 0 {
			plan.SummaryLines = append(plan.SummaryLines, fmt.Sprintf("VPS「%s」已保留但排序靠后：%s", gi.gate.Name, strings.Join(gi.warnings, "；")))
		}
	}
	sort.Ints(plan.DailyGateIDs)
	sort.Ints(plan.ExcludedGateIDs)

	if len(aiCandidates) > 0 {
		chosen := aiCandidates[0].exit
		id := chosen.ID
		plan.AIExitID = &id
		plan.AIExitName = exitLabel(chosen)
		aiEligible := make([]advisorGateInfo, 0, len(eligible))
		for _, gi := range eligible {
			aiRes, ok := aiEligibility[gi.gate.ID]
			if ok && aiRes.Excluded {
				plan.SummaryLines = append(plan.SummaryLines, fmt.Sprintf("已从 AI 入口排除 VPS「%s」：%s", gi.gate.Name, strings.Join(aiRes.Reasons, "；")))
				continue
			}
			if !hasSingBoxAI[gi.gate.ID] {
				if hasXrayAI[gi.gate.ID] {
					plan.SummaryLines = append(plan.SummaryLines, fmt.Sprintf("VPS「%s」仅存在指向落地「%s」的 Xray 节点，请创建 sing-box 的 Hysteria2/TUIC 节点", gi.gate.Name, plan.AIExitName))
				}
				continue
			}
			if ok && aiRes.hasWarnings() {
				plan.SummaryLines = append(plan.SummaryLines, fmt.Sprintf("AI 入口 VPS「%s」已保留但排序靠后：%s", gi.gate.Name, strings.Join(aiRes.Warnings, "；")))
			}
			aiEligible = append(aiEligible, gi)
		}
		sort.Slice(aiEligible, func(i, j int) bool {
			wi := aiEligibility[aiEligible[i].gate.ID].hasWarnings()
			wj := aiEligibility[aiEligible[j].gate.ID].hasWarnings()
			if wi != wj {
				return !wi
			}
			ri, oki := exitRTTFromEligibility(aiEligibility[aiEligible[i].gate.ID], aiEligible[i].bench, id)
			rj, okj := exitRTTFromEligibility(aiEligibility[aiEligible[j].gate.ID], aiEligible[j].bench, id)
			if oki != okj {
				return oki
			}
			if oki && ri != rj {
				return ri < rj
			}
			return aiEligible[i].gate.ID < aiEligible[j].gate.ID
		})
		limit := min(len(aiEligible), advisorMaxAIEntryGates)
		for _, gi := range aiEligible[:limit] {
			plan.AIEntryGateIDs = append(plan.AIEntryGateIDs, gi.gate.ID)
		}
		plan.ChangesPreview = append(plan.ChangesPreview,
			fmt.Sprintf("创建或更新 %s（fallback，按用户错峰，落地「%s」）", contracts.ScenarioAIGroupName, plan.AIExitName))
		plan.ChangesPreview = append(plan.ChangesPreview,
			fmt.Sprintf("写入 %d 条 AI 与登录鉴权域名规则，全部指向「%s」", len(mergedAIDomains(plan.IncludeCloudflareChallenge)), contracts.ScenarioAIGroupName))
	} else {
		plan.SummaryLines = append(plan.SummaryLines, fmt.Sprintf("暂无可用 AI 固定落地，暂无法生成「%s」编排", contracts.ScenarioAIGroupName))
	}
	if len(plan.DailyGateIDs) > 0 {
		plan.ChangesPreview = append(plan.ChangesPreview,
			fmt.Sprintf("内置自动选择将包含 %d 台合格 VPS（不合格的仅保留手选）", len(plan.DailyGateIDs)))
	}
	if len(directDomains) > 0 {
		plan.ChangesPreview = append(plan.ChangesPreview,
			fmt.Sprintf("保留/写入 %d 个自建直连域名规则并默认开启彻底绕过", len(directDomains)))
	}
	return plan
}

func exitRTTFromEligibility(res gateEligibilityResult, bench *contracts.GateBenchmark, exitID int) (float64, bool) {
	if res.Facts.ExitRTTMS != nil {
		return *res.Facts.ExitRTTMS, true
	}
	return exitRTTMS(bench, exitID)
}

// exitHops 是 AI 出口 <=1 跳不变量的唯一实现：freedom=0，外链出口=1，node=1+目标节点出口跳数。
func (s *Server) exitHops(ctx context.Context, e *ent.Exit) (int, error) {
	return s.exitHopsDepth(ctx, e, map[int]bool{}, 0)
}

func (s *Server) exitHopsDepth(ctx context.Context, e *ent.Exit, visited map[int]bool, depth int) (int, error) {
	if e == nil {
		return 0, errors.New("出口不存在")
	}
	if depth > advisorMaxExitHopDepth {
		return 0, fmt.Errorf("出口引用深度超过 %d 层", advisorMaxExitHopDepth)
	}
	if visited[e.ID] {
		return 0, fmt.Errorf("出口 #%d 存在循环引用", e.ID)
	}
	visited[e.ID] = true
	switch e.Kind {
	case entexit.KindFreedom:
		return 0, nil
	case entexit.KindSocks5, entexit.KindHTTP, entexit.KindHTTPS, entexit.KindLink, entexit.KindSource:
		return 1, nil
	case entexit.KindBlackhole:
		return 0, errors.New("blackhole 出口不能用作 AI 出口")
	case entexit.KindNode:
		if e.ExitNodeID == nil || *e.ExitNodeID <= 0 {
			return 0, fmt.Errorf("node 出口 #%d 缺少目标节点", e.ID)
		}
		targetNode, err := s.Store.Ent.Node.Get(ctx, *e.ExitNodeID)
		if err != nil {
			return 0, fmt.Errorf("读取 node 出口 #%d 的目标节点 %d 失败: %w", e.ID, *e.ExitNodeID, err)
		}
		targetExit, err := s.Store.Ent.Exit.Get(ctx, targetNode.ExitID)
		if err != nil {
			return 0, fmt.Errorf("读取目标节点 %d 的出口 %d 失败: %w", targetNode.ID, targetNode.ExitID, err)
		}
		next, err := s.exitHopsDepth(ctx, targetExit, visited, depth+1)
		if err != nil {
			return 0, err
		}
		return 1 + next, nil
	default:
		return 0, fmt.Errorf("不支持的出口类型：%s", e.Kind)
	}
}

package center

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	// 下行带宽 < 25 Mbps 或晚高峰 P90 跌幅 >= 50% 视为限速机，保留进池但排在正常 VPS 后面并提醒。
	// 单线程 15 MB 测速下，直连优质 9929/CN2 线路常见实测 30–80 Mbps，真正被 ISP 限速（如 10–15 Mbps）会低于 25 Mbps。
	advisorRateLimitedMbps = 25.0
	advisorPeakDropWarnPct = 50.0
	// 晚高峰跌幅只采信样本与流量均充足的节点，避免低流量噪声把整台 VPS 误判为限速机：
	// 7 天窗口内白天与晚高峰小时桶各至少 12 个（否则 p90 会退化为取最大值），
	// 且白天 P90 至少 5 Mbps（低于此说明白天未跑满，跌幅只反映用量波动）。
	// DaytimeP90BPS 实际单位为字节/秒（B/s），按 1e6/8 换算。
	advisorPeakDropMinSamples     = 12
	advisorPeakDropMinDaytimeMbps = 5.0
	advisorPeakDropMinDaytimeBPS  = advisorPeakDropMinDaytimeMbps * 1e6 / 8
	// CPU steal >= 5% 提示宿主机超售或邻居争抢，仅用于告警标签与调优建议。
	advisorCPUStealWarnPct = 5.0
	// 近 1 小时平均 CPU steal >= 30% 视为宿主机严重争抢，保留进池但排在正常 VPS 后面并提醒。
	advisorCPUStealExcludePct = 30.0
)

type gateEligibilityPurpose string

const (
	gatePurposeDaily gateEligibilityPurpose = "daily"
	gatePurposeAI    gateEligibilityPurpose = "ai"
)

// 缺失维度：只标未知，不推断受限。
type gateEligibilityFacts struct {
	Online, Colocated, QuotaProtected, QuotaExhausted, OverageBilling bool
	RateLimited, RateLimitLowBandwidth, RateLimitPeakDrop             bool
	StealWarn, StealSustained                                         bool
	ExitRTTSlow                                                       bool // 仅 ai：到 AI 落地延迟明显慢于最优入口
	RateLimitReason                                                   string
	UsedBytes                                                         *uint64 // 本计费周期实际已用量；无当前周期观测或额度为 0 时为 nil
	QuotaBytes                                                        uint64  // 0 表示不限
	StealAvg1h                                                        *float64
	ExitRTTMS                                                         *float64 // 仅 ai 且 aiExitID>0 时填：本 Gate 到该出口实测 RTT
	Bench                                                             *contracts.GateBenchmark
	MaxDropPct                                                        *float64
	Forecast                                                          gateTrafficForecast
	Missing                                                           []string // 例如 "benchmark"、"cpu_steal_1h"、"exit_rtt"
}

// 资格判定分三档：
//   - Excluded=true（第 1 档，手动硬剔除）：未启用/已撤销。
//   - !Excluded && len(Warnings)>0（第 2 档，保留进池并降权提示）：离线、超额按量计费已达额度、
//     中心同机、配额预警（预测会超，或已超但未标超额按量计费）、限速、CPU steal 严重偏高、AI 落地延迟偏高。
//   - !Excluded && len(Warnings)==0（第 3 档，正常）。
type gateEligibilityResult struct {
	Excluded bool     // 第 1 档硬剔除：仅手动未启用/已撤销
	Unknown  bool     // len(Facts.Missing) > 0
	Reasons  []string // 第 1 档中文剔除原因：未启用
	Warnings []string // 第 2 档中文提醒原因：离线、超额按量已达额度、中心同机、配额、限速、CPU steal、AI 入口延迟
	Facts    gateEligibilityFacts
}

func (r gateEligibilityResult) hasWarnings() bool {
	return len(r.Warnings) > 0
}

type gateEligibilityInput struct {
	Gate           *ent.Gate
	Bench          *contracts.GateBenchmark
	MaxDropPct     *float64
	Forecast       gateTrafficForecast
	StealAvg1h     *float64
	UsedBytes      *uint64
	QuotaBytes     uint64
	OverageBilling bool
}

func isQuotaProtected(f gateTrafficForecast) bool {
	return f.QuotaRisk == forecastRiskCritical || f.QuotaRisk == forecastRiskWarn
}

func gateQuotaExceededUnbilled(facts gateEligibilityFacts) bool {
	return facts.QuotaBytes > 0 && facts.UsedBytes != nil && *facts.UsedBytes >= facts.QuotaBytes && !facts.OverageBilling
}

func gateQuotaExhaustedMsg(facts gateEligibilityFacts) string {
	if facts.UsedBytes == nil || facts.QuotaBytes == 0 {
		return "已标超额按量计费且本周期已用量达额度"
	}
	return fmt.Sprintf("已标超额按量计费且本周期已用量达额度（%s / %s）",
		subgroup.FormatBytes(int64(min(*facts.UsedBytes, 1<<63-1))),
		subgroup.FormatBytes(int64(min(facts.QuotaBytes, 1<<63-1))))
}

func gateQuotaExceededUnbilledMsg(facts gateEligibilityFacts) string {
	return fmt.Sprintf("本周期已用量达额度（%s / %s，未标超额按量计费）",
		subgroup.FormatBytes(int64(min(*facts.UsedBytes, 1<<63-1))),
		subgroup.FormatBytes(int64(min(facts.QuotaBytes, 1<<63-1))))
}

func quotaWarningReason(f gateTrafficForecast) string {
	label := "配额预警"
	if f.QuotaRisk == forecastRiskCritical {
		label = "配额告急"
	}
	if f.EstimatedDaysLeft != nil {
		return fmt.Sprintf("%s（预计 %.1f 天用完）", label, *f.EstimatedDaysLeft)
	}
	return label
}

// gateQuotaAdvice 是配额提醒（已超但未标超额按量计费 vs 预计会超）的单一真源，避免推荐与资格判定各写一套口径或混用文案。
// 已标超额按量计费且已达额度（QuotaExhausted）已进入 Warnings 降权（不硬剔除），不再输出配额预警以免重复。
func gateQuotaAdvice(name string, facts gateEligibilityFacts) (badges []string, sev, title, reason string) {
	if facts.QuotaExhausted {
		return nil, "", "", ""
	}
	if gateQuotaExceededUnbilled(facts) {
		msg := gateQuotaExceededUnbilledMsg(facts)
		return []string{"已达配额"}, "critical", name + " 本周期已达配额", msg + "，已排在主备后面；如超额按量计费可在流量设置中开启"
	}
	if !isQuotaProtected(facts.Forecast) {
		return nil, "", "", ""
	}
	badge := "配额预警"
	sev = "warn"
	title = name + " 流量配额预警"
	if facts.Forecast.QuotaRisk == forecastRiskCritical {
		badge = "配额告急"
		sev = "critical"
		title = name + " 流量配额告急"
	}
	badges = []string{badge}
	reason = "预计本周期流量将接近或超出配额，已排在主备后面；如超额按量计费可在流量设置中开启"
	if facts.Forecast.EstimatedDaysLeft != nil {
		badges = append(badges, fmt.Sprintf("预计 %.1f 天用完", *facts.Forecast.EstimatedDaysLeft))
		reason = fmt.Sprintf("预计 %.1f 天用完本周期配额，已排在主备后面；如超额按量计费可在流量设置中开启", *facts.Forecast.EstimatedDaysLeft)
	}
	return badges, sev, title, reason
}

func gateRateLimited(bench *contracts.GateBenchmark, maxDrop *float64) (lowBandwidth, peakDrop bool, reason string) {
	var reasons []string
	if bench != nil && bench.DownloadMbps != nil && *bench.DownloadMbps < advisorRateLimitedMbps {
		lowBandwidth = true
		reasons = append(reasons, fmt.Sprintf("下行带宽 %.1f Mbps（低于 %.0f Mbps）", *bench.DownloadMbps, advisorRateLimitedMbps))
	}
	if maxDrop != nil && *maxDrop >= advisorPeakDropWarnPct {
		peakDrop = true
		reasons = append(reasons, fmt.Sprintf("晚高峰跌幅 %.1f%%（达到 %.0f%%）", *maxDrop, advisorPeakDropWarnPct))
	}
	if len(reasons) == 0 {
		return false, false, ""
	}
	return lowBandwidth, peakDrop, "限速机：" + strings.Join(reasons, "，")
}

func appendMissingKey(list []string, key string) []string {
	if slices.Contains(list, key) {
		return list
	}
	return append(list, key)
}

// 纯函数，daily 口径。
func evaluateGateEligibility(in gateEligibilityInput) gateEligibilityResult {
	facts := gateEligibilityFacts{
		Bench:    in.Bench,
		Forecast: in.Forecast,
	}
	if in.MaxDropPct != nil {
		v := *in.MaxDropPct
		facts.MaxDropPct = &v
	}
	if in.StealAvg1h != nil {
		v := *in.StealAvg1h
		facts.StealAvg1h = &v
	}

	if in.UsedBytes != nil {
		v := *in.UsedBytes
		facts.UsedBytes = &v
	}
	facts.QuotaBytes = in.QuotaBytes
	facts.OverageBilling = in.OverageBilling

	active := false
	if in.Gate != nil {
		active = in.Gate.Status == gate.StatusActive
		facts.Colocated = colocated(in.Gate)
		facts.Online = gateOnline(in.Gate)
	}
	actualExceeded := facts.QuotaBytes > 0 && facts.UsedBytes != nil && *facts.UsedBytes >= facts.QuotaBytes
	facts.QuotaExhausted = facts.OverageBilling && actualExceeded
	facts.QuotaProtected = isQuotaProtected(in.Forecast) || gateQuotaExceededUnbilled(facts)
	facts.RateLimitLowBandwidth, facts.RateLimitPeakDrop, facts.RateLimitReason = gateRateLimited(in.Bench, facts.MaxDropPct)
	facts.RateLimited = facts.RateLimitLowBandwidth || facts.RateLimitPeakDrop
	facts.StealWarn = facts.StealAvg1h != nil && *facts.StealAvg1h >= advisorCPUStealWarnPct
	facts.StealSustained = facts.StealAvg1h != nil && *facts.StealAvg1h >= advisorCPUStealExcludePct

	if in.Bench == nil {
		facts.Missing = appendMissingKey(facts.Missing, "benchmark")
	}
	if facts.StealAvg1h == nil {
		facts.Missing = appendMissingKey(facts.Missing, "cpu_steal_1h")
	}

	var reasons []string
	// 仅手动未启用/已撤销硬剔除；离线与超额按量已达额度保留进池并降权提示。
	if !active {
		if in.Gate != nil && in.Gate.Status == gate.StatusRevoked {
			reasons = append(reasons, "未启用（已撤销）")
		} else {
			reasons = append(reasons, "未启用")
		}
	}

	var warnings []string
	if !facts.Online {
		warnings = append(warnings, "离线")
	}
	if facts.QuotaExhausted {
		warnings = append(warnings, gateQuotaExhaustedMsg(facts))
	}
	if facts.Colocated {
		warnings = append(warnings, "中心同机")
	}
	if !facts.QuotaExhausted {
		if gateQuotaExceededUnbilled(facts) {
			warnings = append(warnings, gateQuotaExceededUnbilledMsg(facts))
		} else if isQuotaProtected(in.Forecast) {
			warnings = append(warnings, quotaWarningReason(in.Forecast))
		}
	}
	if facts.RateLimited {
		warnings = append(warnings, facts.RateLimitReason)
	}
	if facts.StealSustained {
		warnings = append(warnings, fmt.Sprintf("近 1 小时平均 CPU steal 达 %.1f%%（阈值 %.0f%%）", *facts.StealAvg1h, advisorCPUStealExcludePct))
	}

	return gateEligibilityResult{
		Excluded: len(reasons) > 0,
		Unknown:  len(facts.Missing) > 0,
		Reasons:  reasons,
		Warnings: warnings,
		Facts:    facts,
	}
}

// 纯函数：在 daily 结果上叠加 ai 入口延迟规则（就地修改 results）。
// 到 AI 落地延迟偏高只标记 ExitRTTSlow 并追加到 Warnings 供排序和提醒，不再剔除。
func applyAIExitLatency(results map[int]gateEligibilityResult, exitID int) {
	if exitID <= 0 || len(results) == 0 {
		return
	}
	includedCount := 0
	var best float64
	hasBest := false
	for id, r := range results {
		available := !r.Excluded && isNodeHealthAvailable(applyGateEligibilityHealth(r, nodeHealth{Status: "ok"}))
		if available {
			includedCount++
		}
		if rtt, ok := exitRTTMS(r.Facts.Bench, exitID); ok {
			v := rtt
			r.Facts.ExitRTTMS = &v
			if available && (!hasBest || v < best) {
				best = v
				hasBest = true
			}
		} else {
			r.Facts.ExitRTTMS = nil
			r.Facts.Missing = appendMissingKey(r.Facts.Missing, "exit_rtt")
			r.Unknown = len(r.Facts.Missing) > 0
		}
		results[id] = r
	}
	if includedCount <= 1 || !hasBest {
		return
	}
	threshold := max(250.0, 2*best)
	for id, r := range results {
		available := !r.Excluded && isNodeHealthAvailable(applyGateEligibilityHealth(r, nodeHealth{Status: "ok"}))
		if !available || r.Facts.ExitRTTMS == nil {
			continue
		}
		if *r.Facts.ExitRTTMS > threshold {
			r.Facts.ExitRTTSlow = true
			r.Warnings = append(r.Warnings, fmt.Sprintf("到 AI 落地延迟 %.0fms，明显慢于最优入口 %.0fms", *r.Facts.ExitRTTMS, best))
			results[id] = r
		}
	}
}

func (s *Server) queryGateStealAvg1h(ctx context.Context, gateIDs []int, now time.Time) (map[int]float64, error) {
	if s == nil || s.Store == nil || s.Store.Ent == nil {
		return nil, fmt.Errorf("读取 VPS 近 1 小时 CPU steal 样本失败: store 未初始化")
	}
	if len(gateIDs) == 0 {
		return map[int]float64{}, nil
	}
	cutoff := now.UTC().Add(-time.Hour)
	rows, err := s.Store.Ent.Sample.Query().
		Where(
			sample.ScopeEQ(sample.ScopeGate),
			sample.SubjectIDIn(gateIDs...),
			sample.AtGTE(cutoff),
			sample.AtLTE(now.UTC()),
			sample.CPUStealNotNil(),
		).
		Select(sample.FieldSubjectID, sample.FieldCPUSteal).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取 VPS %v 近 1 小时 CPU steal 样本失败: %w", gateIDs, err)
	}
	sums := make(map[int]float64, len(gateIDs))
	counts := make(map[int]int, len(gateIDs))
	for _, r := range rows {
		if r.CPUSteal == nil {
			continue
		}
		sums[r.SubjectID] += *r.CPUSteal
		counts[r.SubjectID]++
	}
	out := make(map[int]float64, len(counts))
	for gid, cnt := range counts {
		if cnt > 0 {
			out[gid] = sums[gid] / float64(cnt)
		}
	}
	return out, nil
}

// 单次请求内按 Gate 批量读取；gates 去重后逐 Gate 读一次，近 1h steal 一条 Ent 查询覆盖全部 gateIDs。
func (s *Server) gateEligibilityBatch(ctx context.Context, gates []*ent.Gate, purpose gateEligibilityPurpose, aiExitID int, now time.Time) (out map[int]gateEligibilityResult, err error) {
	finish := operationStage(ctx, "gate.eligibility.evaluate", "purpose", string(purpose), "ai_exit_id", aiExitID, "gate_count", len(gates))
	defer func() { finish(err) }()
	if purpose != gatePurposeDaily && purpose != gatePurposeAI {
		return nil, fmt.Errorf("读取 VPS 资格数据失败: 未知用途 %q", purpose)
	}
	if s == nil || s.Store == nil || s.Store.Ent == nil {
		return nil, fmt.Errorf("读取 VPS 资格数据失败: store 未初始化")
	}
	unique := make([]*ent.Gate, 0, len(gates))
	seen := make(map[int]struct{}, len(gates))
	gateIDs := make([]int, 0, len(gates))
	for _, g := range gates {
		if g == nil {
			continue
		}
		if _, ok := seen[g.ID]; ok {
			continue
		}
		seen[g.ID] = struct{}{}
		unique = append(unique, g)
		gateIDs = append(gateIDs, g.ID)
	}
	results := make(map[int]gateEligibilityResult, len(unique))
	if len(unique) == 0 {
		return results, nil
	}

	stealAvg, err := s.queryGateStealAvg1h(ctx, gateIDs, now)
	if err != nil {
		return nil, err
	}

	settingsByGate, usageByGate, trafficErr := s.readGateTrafficBatch(ctx, unique)

	drops := make(map[int]*peakDropInfo, len(unique))
	for _, g := range unique {
		bench, err := s.advisorGateBenchmarkFn(ctx, g.ID)
		if err != nil {
			return nil, fmt.Errorf("读取 VPS %d 基准体检失败: %w", g.ID, err)
		}
		pc, err := s.advisorPeakCompareFn(ctx, g.ID, advisorPeakCompareDays)
		if err != nil {
			return nil, fmt.Errorf("读取 VPS %d 晚高峰对比失败: %w", g.ID, err)
		}
		var settings gateTrafficSettings
		var usage gateNetworkUsage
		var forecast gateTrafficForecast
		if s.hooks.advisorGateTrafficForecast != nil {
			forecast, err = s.hooks.advisorGateTrafficForecast(ctx, g.ID, now)
			if err != nil {
				return nil, fmt.Errorf("读取 VPS %d 流量配额预测失败: %w", g.ID, err)
			}
			if trafficErr != nil {
				return nil, fmt.Errorf("读取 VPS %d 流量设置失败: %w", g.ID, trafficErr)
			}
			settings, usage = settingsByGate[g.ID], usageByGate[g.ID]
		} else {
			if trafficErr != nil {
				return nil, fmt.Errorf("读取 VPS %d 流量配额预测失败: %w", g.ID, trafficErr)
			}
			settings, usage = settingsByGate[g.ID], usageByGate[g.ID]
			daily, dErr := readGateTrafficDaily(ctx, s.Store.Ent, g.ID, now, 30)
			if dErr != nil {
				return nil, fmt.Errorf("读取 VPS %d 流量配额预测失败: %w", g.ID, dErr)
			}
			forecast = computeGateTrafficForecast(settings, usage, daily, now)
		}
		usedPtr, quotaBytes, overageBilling, _ := gateQuotaStatus(settings, usage, now)
		var avgPtr *float64
		if avg, ok := stealAvg[g.ID]; ok {
			v := avg
			avgPtr = &v
		}
		drop := peakMaxDropCandidate(pc)
		drops[g.ID] = drop
		var maxDrop *float64
		if drop != nil {
			v := drop.dropPct
			maxDrop = &v
		}
		results[g.ID] = evaluateGateEligibility(gateEligibilityInput{
			Gate:           g,
			Bench:          bench,
			MaxDropPct:     maxDrop,
			Forecast:       forecast,
			StealAvg1h:     avgPtr,
			UsedBytes:      usedPtr,
			QuotaBytes:     quotaBytes,
			OverageBilling: overageBilling,
		})
	}
	if purpose == gatePurposeAI && aiExitID > 0 {
		applyAIExitLatency(results, aiExitID)
	}
	for _, g := range unique {
		res := results[g.ID]
		if !res.Excluded && !res.hasWarnings() {
			continue
		}
		attrs := []any{
			"gate_id", g.ID,
			"purpose", string(purpose),
		}
		if res.Excluded {
			attrs = append(attrs, "reasons", strings.Join(res.Reasons, "；"))
		}
		if res.hasWarnings() {
			attrs = append(attrs, "warnings", strings.Join(res.Warnings, "；"))
		}
		if d := drops[g.ID]; d != nil && d.dropPct >= advisorPeakDropWarnPct {
			attrs = append(attrs,
				"node_id", d.nodeID,
				"drop_pct", d.dropPct,
				"samples_day", d.samplesDay,
				"samples_peak", d.samplesPeak,
			)
		}
		stage := "gate.eligibility.warned"
		if res.Excluded {
			stage = "gate.eligibility.excluded"
		}
		operationStage(ctx, stage, attrs...)(nil)
	}
	return results, nil
}

// gateStealThresholdPct 返回展示文案使用的 CPU steal 告警阈值。
func gateStealThresholdPct() float64 {
	return advisorCPUStealWarnPct
}

// selectGatePool 是池子取 VPS 的唯一口径：除第 1 档硬剔除外全部进池；
// candidates 未出现在 results 里的 VPS 视为未评估，不进池。
func selectGatePool(results map[int]gateEligibilityResult, candidates []int) map[int]bool {
	allowed := make(map[int]bool, len(candidates))
	for _, id := range candidates {
		if r, ok := results[id]; ok && !r.Excluded {
			allowed[id] = true
		}
	}
	return allowed
}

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
	"github.com/shusfun/weir/packages/contracts"
)

const (
	// 下行带宽 < 25 Mbps 或晚高峰 P90 跌幅 >= 50% 视为限速机，不进 AI 与内置自动选择推荐。
	// 单线程 15 MB 测速下，直连优质 9929/CN2 线路常见实测 30–80 Mbps，真正被 ISP 限速（如 10–15 Mbps）会低于 25 Mbps。
	advisorRateLimitedMbps = 25.0
	advisorPeakDropWarnPct = 50.0
	// CPU steal >= 5% 提示宿主机超售或邻居争抢，仅用于告警标签与调优建议，不触发硬排除。
	advisorCPUStealWarnPct = 5.0
	// 近 1 小时平均 CPU steal >= 30% 视为宿主机严重争抢，触发硬排除。
	advisorCPUStealExcludePct = 30.0
)

type gateEligibilityPurpose string

const (
	gatePurposeDaily gateEligibilityPurpose = "daily"
	gatePurposeAI    gateEligibilityPurpose = "ai"
)

// 缺失维度：只标未知，不推断受限。
type gateEligibilityFacts struct {
	Online, Colocated, QuotaProtected, RateLimited, StealWarn, StealSustained bool
	RateLimitReason                                                           string
	StealAvg1h                                                                *float64 // 近 1h 主机采样 CPUSteal 均值；无样本为 nil
	ExitRTTMS                                                                 *float64 // 仅 ai 且 aiExitID>0 时填：本 Gate 到该出口实测 RTT
	Bench                                                                     *contracts.GateBenchmark
	MaxDropPct                                                                *float64
	Forecast                                                                  gateTrafficForecast
	Missing                                                                   []string // 例如 "benchmark"、"cpu_steal_1h"、"exit_rtt"
}

type gateEligibilityResult struct {
	Eligible bool
	Unknown  bool     // len(Facts.Missing) > 0
	Reasons  []string // 中文排除原因，顺序固定：中心同机、离线/未启用、配额、限速、CPU steal、AI 入口延迟
	Facts    gateEligibilityFacts
}

type gateEligibilityInput struct {
	Gate       *ent.Gate
	Bench      *contracts.GateBenchmark
	MaxDropPct *float64
	Forecast   gateTrafficForecast
	StealAvg1h *float64
}

func isQuotaProtected(f gateTrafficForecast) bool {
	return f.QuotaRisk == forecastRiskCritical || f.QuotaRisk == forecastRiskWarn
}

func gateRateLimited(bench *contracts.GateBenchmark, maxDrop *float64) (bool, string) {
	var reasons []string
	if bench != nil && bench.DownloadMbps != nil && *bench.DownloadMbps < advisorRateLimitedMbps {
		reasons = append(reasons, fmt.Sprintf("下行带宽 %.1f Mbps（低于 %.0f Mbps）", *bench.DownloadMbps, advisorRateLimitedMbps))
	}
	if maxDrop != nil && *maxDrop >= advisorPeakDropWarnPct {
		reasons = append(reasons, fmt.Sprintf("晚高峰跌幅 %.1f%%（达到 %.0f%%）", *maxDrop, advisorPeakDropWarnPct))
	}
	if len(reasons) == 0 {
		return false, ""
	}
	return true, "限速机：" + strings.Join(reasons, "，")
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

	active := false
	if in.Gate != nil {
		active = in.Gate.Status == gate.StatusActive
		facts.Colocated = colocated(in.Gate)
		facts.Online = gateOnline(in.Gate)
	}
	facts.QuotaProtected = isQuotaProtected(in.Forecast)
	facts.RateLimited, facts.RateLimitReason = gateRateLimited(in.Bench, facts.MaxDropPct)
	facts.StealWarn = facts.StealAvg1h != nil && *facts.StealAvg1h >= advisorCPUStealWarnPct
	facts.StealSustained = facts.StealAvg1h != nil && *facts.StealAvg1h >= advisorCPUStealExcludePct

	if in.Bench == nil {
		facts.Missing = appendMissingKey(facts.Missing, "benchmark")
	}
	if facts.StealAvg1h == nil {
		facts.Missing = appendMissingKey(facts.Missing, "cpu_steal_1h")
	}

	var reasons []string
	// 中文排除原因顺序固定：中心同机、离线/未启用、配额、限速、CPU steal、AI 入口延迟。
	if facts.Colocated {
		reasons = append(reasons, "中心同机")
	}
	if !facts.Online {
		reasons = append(reasons, "离线")
	}
	if !active {
		if in.Gate != nil && in.Gate.Status == gate.StatusRevoked {
			reasons = append(reasons, "未启用（已撤销）")
		} else {
			reasons = append(reasons, "未启用")
		}
	}
	if facts.QuotaProtected {
		reasons = append(reasons, quotaExcludedReason(in.Forecast))
	}
	if facts.RateLimited {
		reasons = append(reasons, facts.RateLimitReason)
	}
	if facts.StealSustained {
		reasons = append(reasons, fmt.Sprintf("近 1 小时平均 CPU steal 达 %.1f%%（阈值 %.0f%%）", *facts.StealAvg1h, advisorCPUStealExcludePct))
	}

	return gateEligibilityResult{
		Eligible: len(reasons) == 0,
		Unknown:  len(facts.Missing) > 0,
		Reasons:  reasons,
		Facts:    facts,
	}
}

// 纯函数：在 daily 结果上叠加 ai 入口延迟规则（就地修改 results）。
func applyAIExitLatency(results map[int]gateEligibilityResult, exitID int) {
	if exitID <= 0 || len(results) == 0 {
		return
	}
	eligibleCount := 0
	var best float64
	hasBest := false
	for id, r := range results {
		if r.Eligible {
			eligibleCount++
		}
		if rtt, ok := exitRTTMS(r.Facts.Bench, exitID); ok {
			v := rtt
			r.Facts.ExitRTTMS = &v
			if r.Eligible && (!hasBest || v < best) {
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
	if eligibleCount <= 1 || !hasBest {
		return
	}
	threshold := max(250.0, 2*best)
	for id, r := range results {
		if !r.Eligible || r.Facts.ExitRTTMS == nil {
			continue
		}
		if *r.Facts.ExitRTTMS > threshold {
			r.Eligible = false
			r.Reasons = append(r.Reasons, fmt.Sprintf("到 AI 落地延迟 %.0fms，明显慢于最优入口 %.0fms", *r.Facts.ExitRTTMS, best))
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

	for _, g := range unique {
		bench, err := s.advisorGateBenchmarkFn(ctx, g.ID)
		if err != nil {
			return nil, fmt.Errorf("读取 VPS %d 基准体检失败: %w", g.ID, err)
		}
		pc, err := s.advisorPeakCompareFn(ctx, g.ID, advisorPeakCompareDays)
		if err != nil {
			return nil, fmt.Errorf("读取 VPS %d 晚高峰对比失败: %w", g.ID, err)
		}
		forecast, err := s.advisorGateTrafficForecastFn(ctx, g.ID, now)
		if err != nil {
			return nil, fmt.Errorf("读取 VPS %d 流量配额预测失败: %w", g.ID, err)
		}
		var avgPtr *float64
		if avg, ok := stealAvg[g.ID]; ok {
			v := avg
			avgPtr = &v
		}
		results[g.ID] = evaluateGateEligibility(gateEligibilityInput{
			Gate:       g,
			Bench:      bench,
			MaxDropPct: peakMaxDropPct(pc),
			Forecast:   forecast,
			StealAvg1h: avgPtr,
		})
	}
	if purpose == gatePurposeAI && aiExitID > 0 {
		applyAIExitLatency(results, aiExitID)
	}
	return results, nil
}

// gateStealThresholdPct 返回展示文案使用的 CPU steal 告警阈值。
func gateStealThresholdPct() float64 {
	return advisorCPUStealWarnPct
}

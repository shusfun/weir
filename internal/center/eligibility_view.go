package center

import "slices"

// eligibilityView 把资格判定转成对外字段：管理员给完整中文原文；普通用户只给原因类别，不带 VPS 名称与任何数值。
// active 由调用方按 Gate 状态显式传入；gateEligibilityFacts 暂无 Active 字段。
func eligibilityView(r gateEligibilityResult, admin, active bool) (reasons, warnings []string) {
	if admin {
		if len(r.Reasons) > 0 {
			reasons = slices.Clone(r.Reasons)
		}
		if len(r.Warnings) > 0 {
			warnings = slices.Clone(r.Warnings)
		}
		return reasons, warnings
	}
	// 第 1 档硬剔除原因，顺序与 evaluateGateEligibility 一致：仅手动未启用。
	if !active {
		reasons = append(reasons, "未启用")
	}

	// 第 2 档提醒原因，顺序与 evaluateGateEligibility / applyAIExitLatency 一致：
	// 离线、超额按量已达额度、中心同机、配额、限速、CPU steal、AI 入口延迟。
	if !r.Facts.Online {
		warnings = append(warnings, "离线")
	}
	if r.Facts.QuotaExhausted {
		warnings = append(warnings, "本周期流量已用完")
	}
	if r.Facts.Colocated {
		warnings = append(warnings, "与中心同机")
	}
	if !r.Facts.QuotaExhausted && r.Facts.QuotaProtected {
		warnings = append(warnings, "流量快用完")
	}
	if r.Facts.RateLimited {
		if r.Facts.RateLimitLowBandwidth {
			warnings = append(warnings, "带宽偏低")
		}
		if r.Facts.RateLimitPeakDrop {
			warnings = append(warnings, "晚高峰偏慢")
		}
		if !r.Facts.RateLimitLowBandwidth && !r.Facts.RateLimitPeakDrop {
			warnings = append(warnings, "速度偏慢")
		}
	}
	if r.Facts.StealSustained {
		warnings = append(warnings, "VPS 负载偏高")
	}
	if r.Facts.ExitRTTSlow {
		warnings = append(warnings, "AI 线路延迟偏高")
	}
	return reasons, warnings
}

package center

import (
	"strings"
	"testing"
)

func TestGateQuotaAdviceDistinguishesActualExceededUnbilledFromForecast(t *testing.T) {
	parallelTest(t)
	used := uint64(110 * 1024 * 1024 * 1024)
	quota := uint64(100 * 1024 * 1024 * 1024)
	daysLeft := 2.5

	badges, sev, title, reason := gateQuotaAdvice("hk-1", gateEligibilityFacts{
		UsedBytes:      &used,
		QuotaBytes:     quota,
		OverageBilling: false,
		Forecast: gateTrafficForecast{
			QuotaRisk:         forecastRiskCritical,
			EstimatedDaysLeft: &daysLeft,
		},
	})
	if sev != "critical" {
		t.Fatalf("exceeded unbilled sev = %q, want critical", sev)
	}
	if len(badges) != 1 || badges[0] != "已达配额" {
		t.Fatalf("exceeded unbilled badges = %v, want [已达配额]", badges)
	}
	if !strings.Contains(title, "已达配额") || !strings.Contains(reason, "未标超额按量计费") || strings.Contains(reason, "预计") {
		t.Fatalf("exceeded unbilled wording mixed forecast text: title=%q reason=%q", title, reason)
	}

	usedLow := uint64(80 * 1024 * 1024 * 1024)
	badges, sev, title, reason = gateQuotaAdvice("hk-2", gateEligibilityFacts{
		UsedBytes:      &usedLow,
		QuotaBytes:     quota,
		OverageBilling: false,
		Forecast: gateTrafficForecast{
			QuotaRisk:         forecastRiskWarn,
			EstimatedDaysLeft: &daysLeft,
		},
	})
	if sev != "warn" {
		t.Fatalf("forecast warn sev = %q, want warn", sev)
	}
	if len(badges) != 2 || badges[0] != "配额预警" || badges[1] != "预计 2.5 天用完" {
		t.Fatalf("forecast warn badges = %v", badges)
	}
	if !strings.Contains(title, "流量配额预警") || !strings.Contains(reason, "预计 2.5 天用完") || strings.Contains(reason, "未标超额按量计费") {
		t.Fatalf("forecast warn wording wrong: title=%q reason=%q", title, reason)
	}

	// 已标超额按量计费且已达额度（硬剔除）：不再输出相互矛盾的预警文案。
	badges, sev, title, reason = gateQuotaAdvice("hk-3", gateEligibilityFacts{
		UsedBytes:      &used,
		QuotaBytes:     quota,
		OverageBilling: true,
		QuotaExhausted: true,
		Forecast: gateTrafficForecast{
			QuotaRisk:         forecastRiskCritical,
			EstimatedDaysLeft: &daysLeft,
		},
	})
	if len(badges) != 0 || sev != "" || title != "" || reason != "" {
		t.Fatalf("quota exhausted must not emit advice, got badges=%v sev=%q title=%q reason=%q", badges, sev, title, reason)
	}

	// 未超额且无预测风险：不输出预警文案。
	badges, sev, title, reason = gateQuotaAdvice("hk-4", gateEligibilityFacts{
		UsedBytes:      &usedLow,
		QuotaBytes:     quota,
		OverageBilling: false,
	})
	if len(badges) != 0 || sev != "" || title != "" || reason != "" {
		t.Fatalf("healthy gate must not emit advice, got badges=%v sev=%q title=%q reason=%q", badges, sev, title, reason)
	}
}

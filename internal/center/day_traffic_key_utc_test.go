package center

import (
	"testing"
	"time"
)

// 按日流量键与 dailyUsage / gateTrafficDaily / rule_meter 一样按 UTC 切日：
// 东八区 2026-12-27 07:30 仍属 UTC 2026-12-26。
func TestDayTrafficKeyUsesUTCDay(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)
	at := time.Date(2026, 12, 27, 7, 30, 0, 0, cst)
	if got, want := dayTrafficKey(at, 42), "traffic-day:20261226:42"; got != want {
		t.Fatalf("dayTrafficKey(%s) = %q, want %q", at, got, want)
	}
	if got, want := todayTrafficDay(at), "20261226"; got != want {
		t.Fatalf("todayTrafficDay(%s) = %q, want %q", at, got, want)
	}
}

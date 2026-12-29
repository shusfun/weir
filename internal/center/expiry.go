package center

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
)

const (
	expirySoonDays      = 7
	maxBillingNoteRunes = 200
)

func intPtr(v int) *int { return &v }

// computeExpiry 按服务器本地日历日计算到期状态，供视图、通知和告警共用，避免阈值漂移。
func computeExpiry(expiresAt *time.Time, now time.Time) (status string, daysLeft *int) {
	if expiresAt == nil {
		return "unset", nil
	}
	days := calendarDaysBetween(now, *expiresAt, time.Local)
	switch {
	case days < 0:
		return "expired", &days
	case days <= expirySoonDays:
		return "expiring", &days
	default:
		return "ok", &days
	}
}

func formatExpiryDate(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.In(time.Local).Format("2006-01-02")
}

// parseExpiryInput 实现三态到期时间解析：未传字段保留原值，传 null 或空串清空，支持 YYYY-MM-DD（当地 23:59:59）或 RFC3339。
func parseExpiryInput(req map[string]json.RawMessage, key string) (present bool, val *time.Time, err error) {
	raw, ok := req[key]
	if !ok {
		return false, nil, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return true, nil, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		slog.Warn("parse expiry input failed", "field", key, "err", sanitizeReasonError(err))
		return true, nil, wrapErrCause("invalid_expires_at: 到期时间格式无效", err)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return true, nil, nil
	}
	if len(s) == len("2006-01-02") {
		d, perr := time.ParseInLocation("2006-01-02", s, time.Local)
		if perr != nil {
			return true, nil, errors.New("invalid_expires_at: 到期日期格式应为 YYYY-MM-DD")
		}
		eod := time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 0, time.Local)
		return true, &eod, nil
	}
	parsed, perr := time.Parse(time.RFC3339Nano, s)
	if perr != nil {
		return true, nil, errors.New("invalid_expires_at: 到期时间请用 YYYY-MM-DD 或 RFC3339 格式")
	}
	return true, &parsed, nil
}

func validateBillingNote(raw string) (string, error) {
	note := strings.TrimSpace(raw)
	if utf8.RuneCountInString(note) > maxBillingNoteRunes {
		return "", errors.New("invalid_billing_note: 财务备注最多 200 字")
	}
	return note, nil
}

func calendarDaysBetween(from, to time.Time, loc *time.Location) int {
	a := from.In(loc)
	b := to.In(loc)
	aDate := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, loc)
	bDate := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, loc)
	return int(math.Round(bDate.Sub(aDate).Hours() / 24))
}

func applyExpiryViewFields(v gin.H, expiresAt *time.Time, now time.Time) {
	status, daysLeft := computeExpiry(expiresAt, now)
	v["expires_at"] = expiresAt
	v["expires_date"] = formatExpiryDate(expiresAt)
	v["expiry_status"] = status
	v["expiry_days_left"] = daysLeft
	v["days_left"] = daysLeft
}

// subscriptionStatusFields 统一计算用户订阅的到期状态、剩余天数、距下次流量重置天数与流量状态。
// 用户 expires_at 为 NULL 语义为 "unlimited"（区别于 Gate/Exit 的 "unset"），quota<=0 && !unlimited 归为中性态 "idle"。
func subscriptionStatusFields(u *ent.User, expiresAt *time.Time, now time.Time) gin.H {
	expiryStatus := "unlimited"
	var daysLeft *int
	if expiresAt != nil {
		expiryStatus, daysLeft = computeExpiry(expiresAt, now)
	}

	var resetInDays *int
	if u != nil && u.MonthlyReset {
		resetAt := nextReset(u.UsageResetAt)
		days := calendarDaysBetween(now, resetAt, time.Local)
		if days < 0 {
			days = 0
		}
		resetInDays = &days
	}

	trafficState := "unknown"
	if u != nil {
		switch {
		case u.Unlimited:
			trafficState = "unlimited"
		case u.Quota <= 0:
			trafficState = "idle"
		case u.Used >= u.Quota:
			trafficState = "critical"
		default:
			ratio := float64(u.Used) / float64(u.Quota)
			switch {
			case ratio >= 0.95:
				trafficState = "critical"
			case ratio >= 0.80:
				trafficState = "warning"
			default:
				trafficState = "ok"
			}
		}
	}

	return gin.H{
		"expiry_status": expiryStatus,
		"days_left":     daysLeft,
		"reset_in_days": resetInDays,
		"traffic_state": trafficState,
	}
}

// gateTrafficState 按统一状态语义返回 VPS 周期流量状态（unset / unknown / ok / warning / critical）与距下次重置的剩余天数。
func gateTrafficState(settings gateTrafficSettings, usage gateNetworkUsage, now time.Time) (string, *int) {
	if settings.Quota == 0 {
		return "unset", nil
	}
	start, next := networkPeriod(now, settings.ResetDay)
	days := calendarDaysBetween(now, next, time.UTC)
	if days < 0 {
		days = 0
	}
	if usage.ObservedAt.IsZero() || !usage.Start.Equal(start) {
		return "unknown", &days
	}
	used := billedNetworkBytes(settings, usage)
	ratio := float64(used) / float64(settings.Quota)
	switch {
	case ratio >= 0.95:
		return "critical", &days
	case ratio >= 0.80:
		return "warning", &days
	default:
		return "ok", &days
	}
}

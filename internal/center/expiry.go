package center

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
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
	loc := time.Local
	today := now.In(loc)
	target := expiresAt.In(loc)
	todayDate := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
	targetDate := time.Date(target.Year(), target.Month(), target.Day(), 0, 0, 0, 0, loc)
	days := int(math.Round(targetDate.Sub(todayDate).Hours() / 24))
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
	if json.Unmarshal(raw, &s) != nil {
		return true, nil, errors.New("invalid_expires_at: 到期时间格式无效")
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

func applyExpiryViewFields(v gin.H, expiresAt *time.Time, billingNote string, now time.Time) {
	status, daysLeft := computeExpiry(expiresAt, now)
	v["expires_at"] = expiresAt
	v["expires_date"] = formatExpiryDate(expiresAt)
	v["billing_note"] = billingNote
	v["expiry_status"] = status
	v["expiry_days_left"] = daysLeft
}

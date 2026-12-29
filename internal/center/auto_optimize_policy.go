package center

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const (
	autoOptimizeSettingKey = "auto-optimize"
	autoOptimizeCircuitKey = "auto-optimize-circuit"
	autoOptimizeRunKind    = "auto-optimize-run"
	autoOptimizeMaxSteps   = 3

	defaultAutoOptimizeMinIndependentGates = 2
)

func effectiveMinIndependentGates(n int) int {
	if n <= 0 {
		return defaultAutoOptimizeMinIndependentGates
	}
	return n
}

func poolLowRedundancy(eligible, minIndependent int) bool {
	return eligible < effectiveMinIndependentGates(minIndependent)
}

var autoOptimizeAutoApply = []string{"host.repair", "edge.pool.adopt_candidate", "edge.enable", "proxy.group_update"}

// 自优化运行状态与模式的唯一来源。
const (
	autoOptimizeModeOff    = "off"
	autoOptimizeModeShadow = "shadow"
	autoOptimizeModeAuto   = "auto"

	autoOptimizeStatusShadowRecorded = "shadow_recorded"
	autoOptimizeStatusBlocked        = "blocked"
	autoOptimizeStatusApplied        = "applied"
	autoOptimizeStatusRolledBack     = "rolled_back"
	autoOptimizeStatusRollbackFailed = "rollback_failed"
	autoOptimizeStatusRevoking       = "revoking"
	autoOptimizeStatusRevoked        = "revoked"
	autoOptimizeStatusRevokeFailed   = "revoke_failed"

	// 撤销占位超时后允许重试，避免进程中途崩溃导致记录永久卡在 revoking。
	autoOptimizeRevokeLease = 5 * time.Minute
	// 单次逆操作执行超时必须小于租约，避免旧请求在租约失效后仍继续执行撤销。
	autoOptimizeRevokeExecTimeout = 3 * time.Minute
)

var autoOptimizeDraftOnly = []string{"edge.pool.retire_candidate"}

var autoOptimizeReads = []string{
	"list_gates",
	"get_gate",
	"list_nodes",
	"get_observation_evidence",
	"edge_pools",
	"edge_entry_stats",
	"draft_edge_change",
	"get_proxy",
}

type autoOptimizeInvalidError struct{ msg string }

func (e autoOptimizeInvalidError) Error() string { return e.msg }

var (
	errAutoOptimizeConflict        = errors.New("auto-optimize settings changed")
	errAutoOptimizeRunNotFound     = errors.New("auto-optimize run not found")
	errAutoOptimizeNotRevocable    = errors.New("auto-optimize run not revocable")
	errAutoOptimizeMissingInverse  = errors.New("auto-optimize run missing inverse steps")
	errAutoOptimizeRevokeLeaseLost = errors.New("auto-optimize revoke lease lost")
)

type autoOptimizeSettings struct {
	Mode                  string `json:"mode"`                    // off | shadow | auto
	HourlyLimit           int    `json:"hourly_limit"`            // 1–10，默认 3
	TargetCooldownMinutes int    `json:"target_cooldown_minutes"` // 5–1440，默认 30
	CircuitThreshold      int    `json:"circuit_threshold"`       // 1–10，默认 2
	MinIndependentGates   int    `json:"min_independent_gates"`   // 1–10，默认 2
	Revision              string `json:"revision"`                // 内容摘要，PUT 时必须带上一次读到的值
}

type autoOptimizeCircuitState struct {
	Open                bool       `json:"open"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	OpenedAt            *time.Time `json:"opened_at"`
	Reason              string     `json:"reason"`
	LastRunID           string     `json:"last_run_id"`
}

type autoOptimizeStep struct {
	Action   string         `json:"action"`
	Title    string         `json:"title"`
	Args     map[string]any `json:"args"` // 已去机密（调用方用 withoutSecrets 处理后再传）
	Verified string         `json:"verified,omitempty"`
}

type autoOptimizeRun struct {
	ID         string             `json:"id"`
	Mode       string             `json:"mode"`   // shadow | auto
	Status     string             `json:"status"` // shadow_recorded | blocked | applied | rolled_back | rollback_failed | revoking | revoked | revoke_failed
	DraftID    string             `json:"draft_id"`
	Origin     string             `json:"origin"`
	Explain    string             `json:"explain"`
	Target     string             `json:"target"` // gate:<id> | node:<id> | pool:<id> | group:<uid>:<gid>
	Steps      []autoOptimizeStep `json:"steps"`
	Inverse    []DraftStep        `json:"inverse,omitempty"`
	Reason     string             `json:"reason"`
	TraceID    string             `json:"trace_id"`
	CreatedAt  time.Time          `json:"created_at"`
	FinishedAt *time.Time         `json:"finished_at,omitempty"`
	RevokingAt *time.Time         `json:"revoking_at,omitempty"`
	RevokedAt  *time.Time         `json:"revoked_at,omitempty"`
	RevokedBy  int                `json:"revoked_by,omitempty"`
}

// autoOptimizeCounts24h 是近 24 小时自优化运行统计的唯一输出结构。
type autoOptimizeCounts24h struct {
	Shadow         int `json:"shadow"`
	Applied        int `json:"applied"`
	RolledBack     int `json:"rolled_back"`
	RollbackFailed int `json:"rollback_failed"`
	Blocked        int `json:"blocked"`
	Revoking       int `json:"revoking"`
	Revoked        int `json:"revoked"`
	RevokeFailed   int `json:"revoke_failed"`
	Unknown        int `json:"unknown"`
}

// autoOptimizeRunBucket 是自优化运行归入「影子 / 已执行」的唯一纯函数真源。
// 归类一律以 Status 为准，不按 Mode 分流；blocked、空串及未知状态返回 ok=false。
func autoOptimizeRunBucket(status string) (bucket string, ok bool) {
	switch status {
	case autoOptimizeStatusShadowRecorded:
		return "shadow", true
	case autoOptimizeStatusApplied, autoOptimizeStatusRolledBack, autoOptimizeStatusRollbackFailed,
		autoOptimizeStatusRevoking, autoOptimizeStatusRevoked, autoOptimizeStatusRevokeFailed:
		return "executed", true
	default:
		return "", false
	}
}

// summarizeAutoOptimizeRuns24h 是近 24 小时自优化运行统计的唯一纯函数真源。
// 统计口径一律以 Status 为准并复用 autoOptimizeRunBucket；未知状态计入 Unknown 并打 Warn。
func summarizeAutoOptimizeRuns24h(runs []autoOptimizeRun, now time.Time) autoOptimizeCounts24h {
	var out autoOptimizeCounts24h
	cutoff := now.Add(-24 * time.Hour)
	for _, r := range runs {
		if r.CreatedAt.Before(cutoff) {
			continue
		}
		bucket, ok := autoOptimizeRunBucket(r.Status)
		if !ok {
			if r.Status == autoOptimizeStatusBlocked {
				out.Blocked++
			} else {
				out.Unknown++
				slog.Warn("unknown auto-optimize run status in 24h summary", "run_id", r.ID, "status", r.Status)
			}
			continue
		}
		if bucket == "shadow" {
			out.Shadow++
			continue
		}
		switch r.Status {
		case autoOptimizeStatusApplied:
			out.Applied++
		case autoOptimizeStatusRolledBack:
			out.RolledBack++
		case autoOptimizeStatusRollbackFailed:
			out.RollbackFailed++
		case autoOptimizeStatusRevoking:
			out.Revoking++
		case autoOptimizeStatusRevoked:
			out.Revoked++
		case autoOptimizeStatusRevokeFailed:
			out.RevokeFailed++
		default:
			out.Unknown++
			slog.Warn("unknown auto-optimize run status in 24h summary", "run_id", r.ID, "status", r.Status)
		}
	}
	return out
}

type autoOptimizeBlock struct{ Code, Reason string } // Code: disabled | circuit_open | hourly_limit | target_cooldown

func (b *autoOptimizeBlock) Error() string {
	if b == nil {
		return ""
	}
	if b.Reason == "" {
		return b.Code
	}
	return b.Code + ": " + b.Reason
}

func autoOptimizeSettingsRevision(cfg autoOptimizeSettings) (string, error) {
	return settingsHash(map[string]any{
		"mode":                    cfg.Mode,
		"hourly_limit":            cfg.HourlyLimit,
		"target_cooldown_minutes": cfg.TargetCooldownMinutes,
		"circuit_threshold":       cfg.CircuitThreshold,
		"min_independent_gates":   cfg.MinIndependentGates,
	})
}

func defaultAutoOptimizeSettings() (autoOptimizeSettings, error) {
	cfg := autoOptimizeSettings{
		Mode:                  autoOptimizeModeOff,
		HourlyLimit:           3,
		TargetCooldownMinutes: 30,
		CircuitThreshold:      2,
		MinIndependentGates:   defaultAutoOptimizeMinIndependentGates,
	}
	rev, err := autoOptimizeSettingsRevision(cfg)
	if err != nil {
		return autoOptimizeSettings{}, err
	}
	cfg.Revision = rev
	return cfg, nil
}

func validateAutoOptimizeSettings(in autoOptimizeSettings) (autoOptimizeSettings, error) {
	mode := strings.TrimSpace(in.Mode)
	switch mode {
	case autoOptimizeModeOff, autoOptimizeModeShadow, autoOptimizeModeAuto:
	default:
		return autoOptimizeSettings{}, autoOptimizeInvalidError{msg: fmt.Sprintf("mode 无效（%q），可选值为 off、shadow、auto", in.Mode)}
	}
	if in.HourlyLimit < 1 || in.HourlyLimit > 10 {
		return autoOptimizeSettings{}, autoOptimizeInvalidError{msg: "hourly_limit 必须在 1–10 之间"}
	}
	if in.TargetCooldownMinutes < 5 || in.TargetCooldownMinutes > 1440 {
		return autoOptimizeSettings{}, autoOptimizeInvalidError{msg: "target_cooldown_minutes 必须在 5–1440 之间"}
	}
	if in.CircuitThreshold < 1 || in.CircuitThreshold > 10 {
		return autoOptimizeSettings{}, autoOptimizeInvalidError{msg: "circuit_threshold 必须在 1–10 之间"}
	}
	if in.MinIndependentGates < 1 || in.MinIndependentGates > 10 {
		return autoOptimizeSettings{}, autoOptimizeInvalidError{msg: "min_independent_gates 必须在 1–10 之间"}
	}
	out := autoOptimizeSettings{
		Mode:                  mode,
		HourlyLimit:           in.HourlyLimit,
		TargetCooldownMinutes: in.TargetCooldownMinutes,
		CircuitThreshold:      in.CircuitThreshold,
		MinIndependentGates:   in.MinIndependentGates,
	}
	rev, err := autoOptimizeSettingsRevision(out)
	if err != nil {
		return autoOptimizeSettings{}, err
	}
	out.Revision = rev
	return out, nil
}

func autoOptimizeToMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func autoOptimizeCountsTowardQuota(run autoOptimizeRun) (bool, error) {
	switch run.Mode {
	case autoOptimizeModeShadow, autoOptimizeModeAuto:
	default:
		return false, fmt.Errorf("未知的自优化运行模式 %q", run.Mode)
	}
	switch run.Status {
	case autoOptimizeStatusApplied, autoOptimizeStatusRolledBack, autoOptimizeStatusRollbackFailed, autoOptimizeStatusRevoking, autoOptimizeStatusRevoked, autoOptimizeStatusRevokeFailed:
		return run.Mode == autoOptimizeModeAuto, nil
	case autoOptimizeStatusShadowRecorded, autoOptimizeStatusBlocked:
		return false, nil
	default:
		return false, fmt.Errorf("未知的自优化运行状态 %q", run.Status)
	}
}

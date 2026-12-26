package contracts

import (
	"errors"
	"math"
	"net"
	"strings"
	"time"
)

const (
	ConcurrencyPayloadNone     = 0
	ConcurrencyPayloadSmall    = 64 << 10
	ConcurrencyPayloadStandard = ProbePayloadSize

	MaxAdminConcurrency        = 32
	MaxAdminTotalRequests      = 64
	MaxUserConcurrency         = 8
	MaxUserTotalRequests       = 24
	MaxConcurrencyLevels       = 5
	MaxConcurrencyRounds       = 4
	MaxConcurrencyExitIPs      = 16
	MaxConcurrencyDurationSec  = 120
	DefaultConcurrencyDuration = 90

	// 并发压测早停原因（ConcurrencyProbeResult.StopReason）。
	ConcurrencyStopCancelled       = "cancelled"
	ConcurrencyStopMaxDuration     = "max_duration"
	ConcurrencyStopHighFailureRate = "high_failure_rate"
	ConcurrencyStopLatencyDegraded = "latency_degraded"
)

// ConcurrencyProbeTask 约束中心与 Gate 之间单对象多路并发压测的任务载荷。
type ConcurrencyProbeTask struct {
	Client         NodeTestClient    `json:"client"`
	Native         *Outbound         `json:"native,omitempty"`
	PublicOnly     bool              `json:"public_only,omitempty"`
	Credentials    FetchSecrets      `json:"credentials"`
	Levels         []int             `json:"levels"`
	Rounds         int               `json:"rounds"`
	PayloadBytes   int               `json:"payload_bytes"`
	StopOnDegrade  bool              `json:"stop_on_degrade,omitempty"`
	MaxDurationSec int               `json:"max_duration_sec,omitempty"`
	Kernels        map[string]Kernel `json:"kernels"`
	Drivers        map[string]string `json:"drivers"`
}

// ConcurrencyStageResult 记录单个并发阶梯的统计指标。
type ConcurrencyStageResult struct {
	Concurrency    int            `json:"concurrency"`
	Requests       int            `json:"requests"`
	Succeeded      int            `json:"succeeded"`
	Failed         int            `json:"failed"`
	SuccessRate    *float64       `json:"success_rate"`
	DurationMS     int64          `json:"duration_ms"`
	LatencyP50MS   *int64         `json:"latency_p50_ms"`
	LatencyP95MS   *int64         `json:"latency_p95_ms"`
	LatencyMaxMS   *int64         `json:"latency_max_ms"`
	TotalBytes     int64          `json:"total_bytes"`
	AggregateBps   *float64       `json:"aggregate_bps"`
	PerConnBps     *float64       `json:"per_conn_bps"`
	ErrorBreakdown map[string]int `json:"error_breakdown,omitempty"`
	ExitIPs        []string       `json:"exit_ips,omitempty"`
}

// ConcurrencyProbeResult 记录单对象并发压测的完整结果快照。
type ConcurrencyProbeResult struct {
	Status               string                   `json:"status"`
	Mode                 string                   `json:"mode"`
	PayloadBytes         int                      `json:"payload_bytes"`
	MaxStableConcurrency *int                     `json:"max_stable_concurrency"`
	PeakAggregateBps     *float64                 `json:"peak_aggregate_bps"`
	BestP50MS            *int64                   `json:"best_p50_ms"`
	IPDrift              *bool                    `json:"ip_drift,omitempty"`
	ExitIPs              []string                 `json:"exit_ips,omitempty"`
	StoppedEarly         bool                     `json:"stopped_early,omitempty"`
	StopReason           string                   `json:"stop_reason,omitempty"`
	Stages               []ConcurrencyStageResult `json:"stages"`
	Location             string                   `json:"location,omitempty"`
	ExecutionGateID      int                      `json:"execution_gate_id,omitempty"`
	At                   time.Time                `json:"at"`
	TraceID              string                   `json:"trace_id,omitempty"`
	JobID                string                   `json:"job_id,omitempty"`
	Why                  string                   `json:"why,omitempty"`
}

// ValidConcurrencyPayload 校验并发压测每次请求的响应荷载档位。
func ValidConcurrencyPayload(bytes int) bool {
	return bytes == ConcurrencyPayloadNone || bytes == ConcurrencyPayloadSmall || bytes == ConcurrencyPayloadStandard
}

// ValidConcurrencyErrorKey 校验错误分类键名是否属于受控白名单。
func ValidConcurrencyErrorKey(key string) bool {
	switch key {
	case "dial", "tls", "transfer", "http", "verify", "timeout", "cancelled", "unknown":
		return true
	default:
		return false
	}
}

// Validate 校验并发压测任务载荷的边界、内核一致性与总请求配额。
func (t *ConcurrencyProbeTask) Validate() error {
	if t == nil {
		return errors.New("task_payload_invalid")
	}
	if !taskURL(t.Credentials.URL) || !taskHeader(t.Credentials.Authorization, 256) || !taskKernelRefs(t.Kernels) {
		return errors.New("task_payload_invalid")
	}
	if t.Rounds < 1 || t.Rounds > MaxConcurrencyRounds || len(t.Levels) < 1 || len(t.Levels) > MaxConcurrencyLevels {
		return errors.New("task_payload_invalid")
	}
	if !ValidConcurrencyPayload(t.PayloadBytes) {
		return errors.New("task_payload_invalid")
	}
	if t.MaxDurationSec < 0 || t.MaxDurationSec > MaxConcurrencyDurationSec {
		return errors.New("task_payload_invalid")
	}
	if len(t.Drivers) > 3 {
		return errors.New("task_payload_invalid")
	}
	totalRequests := 0
	for _, lv := range t.Levels {
		if lv < 1 || lv > MaxAdminConcurrency {
			return errors.New("task_payload_invalid")
		}
		totalRequests += lv * t.Rounds
	}
	if totalRequests <= 0 || totalRequests > MaxAdminTotalRequests {
		return errors.New("task_payload_invalid")
	}
	if t.Native != nil {
		o := t.Native
		if o.Protocol != "shadowsocks" || o.Address == "" || len(o.Address) > 253 || strings.ContainsAny(o.Address, "/\\\x00\r\n") || o.Port < 1 || o.Port > 65535 || o.Username != "2022-blake3-aes-128-gcm" || o.Settings["udp_over_tcp"] != true || len(o.Password) > 128 || len(o.Client) != 0 || len(o.Members) != 0 {
			return errors.New("task_payload_invalid")
		}
		if len(t.Kernels) != 1 {
			return errors.New("task_payload_invalid")
		}
		if _, ok := t.Kernels["sing-box"]; !ok {
			return errors.New("task_payload_invalid")
		}
		return nil
	}
	if err := t.Client.Validate(); err != nil {
		return errors.New("task_payload_invalid")
	}
	if len(t.Kernels) != 1 {
		return errors.New("task_payload_invalid")
	}
	if _, ok := t.Kernels[t.Client.Kernel()]; !ok {
		return errors.New("task_payload_invalid")
	}
	return nil
}

func validFiniteFloatPtr(v *float64, min, max float64) bool {
	if v == nil {
		return true
	}
	if math.IsNaN(*v) || math.IsInf(*v, 0) || *v < min {
		return false
	}
	return max <= 0 || *v <= max
}

// Validate 校验并发压测结果边界、浮点合法性及错误分类键白名单。
func (r *ConcurrencyProbeResult) Validate() error {
	if r == nil {
		return errors.New("probe_result_invalid")
	}
	switch r.Status {
	case "passed", "degraded", "failed", "unknown":
	default:
		return errors.New("probe_result_invalid")
	}
	switch r.Mode {
	case "step", "fixed":
	default:
		return errors.New("probe_result_invalid")
	}
	if !ValidConcurrencyPayload(r.PayloadBytes) || len(r.Stages) > MaxConcurrencyLevels || len(r.ExitIPs) > MaxConcurrencyExitIPs || len(r.StopReason) > 64 || len(r.Why) > 512 {
		return errors.New("probe_result_invalid")
	}
	if r.MaxStableConcurrency != nil && (*r.MaxStableConcurrency < 0 || *r.MaxStableConcurrency > MaxAdminConcurrency) {
		return errors.New("probe_result_invalid")
	}
	if !validFiniteFloatPtr(r.PeakAggregateBps, 0, 10<<30) {
		return errors.New("probe_result_invalid")
	}
	if r.BestP50MS != nil && (*r.BestP50MS < 0 || *r.BestP50MS > 300000) {
		return errors.New("probe_result_invalid")
	}
	for _, ip := range r.ExitIPs {
		if net.ParseIP(ip) == nil {
			return errors.New("probe_result_invalid")
		}
	}
	for _, st := range r.Stages {
		if st.Concurrency < 1 || st.Concurrency > MaxAdminConcurrency || st.Requests < 0 || st.Requests > MaxAdminTotalRequests || st.Succeeded < 0 || st.Failed < 0 || st.Succeeded+st.Failed != st.Requests || st.DurationMS < 0 || st.DurationMS > 600000 || st.TotalBytes < 0 || st.TotalBytes > int64(MaxAdminTotalRequests)*int64(ConcurrencyPayloadStandard) {
			return errors.New("probe_result_invalid")
		}
		if !validFiniteFloatPtr(st.SuccessRate, 0, 1.0001) || !validFiniteFloatPtr(st.AggregateBps, 0, 10<<30) || !validFiniteFloatPtr(st.PerConnBps, 0, 10<<30) {
			return errors.New("probe_result_invalid")
		}
		for _, lat := range []*int64{st.LatencyP50MS, st.LatencyP95MS, st.LatencyMaxMS} {
			if lat != nil && (*lat < 0 || *lat > 300000) {
				return errors.New("probe_result_invalid")
			}
		}
		if len(st.ErrorBreakdown) > 16 || len(st.ExitIPs) > MaxConcurrencyExitIPs {
			return errors.New("probe_result_invalid")
		}
		for k, count := range st.ErrorBreakdown {
			if !ValidConcurrencyErrorKey(k) || count < 0 || count > st.Failed {
				return errors.New("probe_result_invalid")
			}
		}
		for _, ip := range st.ExitIPs {
			if net.ParseIP(ip) == nil {
				return errors.New("probe_result_invalid")
			}
		}
	}
	return nil
}

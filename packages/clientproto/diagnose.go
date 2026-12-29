package clientproto

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Whitelisted diagnostic actions a center may request from a client device.
const (
	DiagnoseRefetchConfig = "refetch_config"
	DiagnoseSpeedtestLine = "speedtest_line" // 必须带 Line
	DiagnoseReportErrors  = "report_errors"
)

// ErrDiagnoseNotAllowed indicates a diagnostic action is not in the whitelist.
var ErrDiagnoseNotAllowed = errors.New("diagnose action not allowed")

// DiagnoseAction describes a whitelisted diagnostic command dispatched to a device.
type DiagnoseAction struct {
	ID     string `json:"id"` // 中心生成
	Action string `json:"action"`
	Line   string `json:"line,omitempty"`
}

func validDiagnoseActionName(action string) bool {
	switch action {
	case DiagnoseRefetchConfig, DiagnoseSpeedtestLine, DiagnoseReportErrors:
		return true
	default:
		return false
	}
}

// Validate checks that the diagnostic action is allowlisted and its required parameters are valid.
func (d DiagnoseAction) Validate() error {
	if !validDiagnoseActionName(d.Action) {
		return ErrDiagnoseNotAllowed
	}
	if d.Action == DiagnoseSpeedtestLine {
		if len(d.Line) < 1 || len(d.Line) > 64 || strings.TrimSpace(d.Line) == "" {
			return errors.New("line required for speedtest_line")
		}
	} else if len(d.Line) > 64 {
		return errors.New("invalid line")
	}
	return nil
}

// DiagnoseResult carries the structured outcome reported by a device for a DiagnoseAction.
type DiagnoseResult struct {
	ID        string        `json:"id"`
	Action    string        `json:"action"`
	OK        bool          `json:"ok"`
	LatencyMs *int64        `json:"latency_ms,omitempty"` // speedtest_line
	Errors    []ErrorDigest `json:"errors,omitempty"`     // report_errors，≤50 条
}

// ErrorDigest summarizes repeated client errors by stage and code without raw details or destinations.
type ErrorDigest struct {
	Stage  string    `json:"stage"`
	Code   string    `json:"code"`
	Count  int64     `json:"count"`
	LastAt time.Time `json:"last_at"`
}

func validErrorToken(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// Validate checks DiagnoseResult fields and error digest constraints.
func (r DiagnoseResult) Validate() error {
	if len(r.ID) < 1 || len(r.ID) > 128 || strings.TrimSpace(r.ID) != r.ID {
		return errors.New("invalid id")
	}
	if !validDiagnoseActionName(r.Action) {
		return ErrDiagnoseNotAllowed
	}
	if r.LatencyMs != nil && *r.LatencyMs < 0 {
		return errors.New("invalid latency_ms")
	}
	if len(r.Errors) > 50 {
		return errors.New("too many errors")
	}
	for i, e := range r.Errors {
		if !validErrorToken(e.Stage) {
			return fmt.Errorf("errors[%d]: invalid stage", i)
		}
		if !validErrorToken(e.Code) {
			return fmt.Errorf("errors[%d]: invalid code", i)
		}
		if e.Count < 0 {
			return fmt.Errorf("errors[%d]: invalid count", i)
		}
		if e.LastAt.IsZero() {
			return fmt.Errorf("errors[%d]: invalid last_at", i)
		}
	}
	return nil
}

// DecodeDiagnoseResult strictly decodes a DiagnoseResult JSON payload (rejecting unknown fields with ErrForbiddenField) and validates it.
func DecodeDiagnoseResult(r io.Reader) (DiagnoseResult, error) {
	var res DiagnoseResult
	if err := decodeStrictJSON(r, &res); err != nil {
		return DiagnoseResult{}, err
	}
	if err := res.Validate(); err != nil {
		return DiagnoseResult{}, err
	}
	return res, nil
}

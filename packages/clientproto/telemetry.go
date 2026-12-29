package clientproto

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
)

// LatencyBucketsMs defines upper bounds in milliseconds; an implicit +Inf bucket follows the last bound.
var LatencyBucketsMs = []int{50, 100, 200, 400, 800, 1600, 3200}

// ErrForbiddenField indicates a telemetry or diagnose payload contained an unknown/disallowed field.
var ErrForbiddenField = errors.New("telemetry field not allowed")

const (
	maxTelemetryLines = 200
	maxLineCount      = 10_000_000
	minTelemetryWin   = time.Minute
	maxTelemetryWin   = 60 * time.Minute
	maxTelemetryAge   = 24 * time.Hour
	maxTelemetryAhead = 2 * time.Minute
)

// Telemetry holds aggregated per-line counters for a single reporting window.
type Telemetry struct {
	WindowStart time.Time  `json:"window_start"`
	WindowEnd   time.Time  `json:"window_end"` // 窗口 1..60 分钟，不早于 now-24h，不晚于 now+2m
	Lines       []LineStat `json:"lines"`      // 1..200
}

// LineStat holds aggregated counters and latency histogram for one proxy line name.
type LineStat struct {
	Line      string  `json:"line"`       // 配置里的代理名，1..64 字符
	Attempts  int64   `json:"attempts"`   // 0..1e7
	Successes int64   `json:"successes"`  // 0..Attempts
	Drops     int64   `json:"drops"`      // 断流次数 0..1e7
	LatencyMs []int64 `json:"latency_ms"` // 直方图，长度必须 = len(LatencyBucketsMs)+1，元素 ≥0，总和 ≤ Successes
}

// Validate checks window bounds, line count, counters, and latency histogram invariants.
func (t Telemetry) Validate(now time.Time) error {
	if t.WindowStart.IsZero() || t.WindowEnd.IsZero() {
		return errors.New("invalid window")
	}
	dur := t.WindowEnd.Sub(t.WindowStart)
	if dur < minTelemetryWin || dur > maxTelemetryWin {
		return errors.New("invalid window duration")
	}
	if t.WindowStart.Before(now.Add(-maxTelemetryAge)) {
		return errors.New("window_start too old")
	}
	if t.WindowEnd.After(now.Add(maxTelemetryAhead)) {
		return errors.New("window_end in future")
	}
	if len(t.Lines) < 1 || len(t.Lines) > maxTelemetryLines {
		return errors.New("invalid lines count")
	}
	wantBuckets := len(LatencyBucketsMs) + 1
	for i, line := range t.Lines {
		if len(line.Line) < 1 || len(line.Line) > 64 || strings.TrimSpace(line.Line) == "" {
			return fmt.Errorf("lines[%d]: invalid line", i)
		}
		if line.Attempts < 0 || line.Attempts > maxLineCount {
			return fmt.Errorf("lines[%d]: invalid attempts", i)
		}
		if line.Successes < 0 || line.Successes > line.Attempts {
			return fmt.Errorf("lines[%d]: invalid successes", i)
		}
		if line.Drops < 0 || line.Drops > maxLineCount {
			return fmt.Errorf("lines[%d]: invalid drops", i)
		}
		if len(line.LatencyMs) != wantBuckets {
			return fmt.Errorf("lines[%d]: invalid latency_ms length", i)
		}
		var sum int64
		for _, v := range line.LatencyMs {
			if v < 0 {
				return fmt.Errorf("lines[%d]: negative latency bucket", i)
			}
			if v > math.MaxInt64-sum {
				return fmt.Errorf("lines[%d]: latency sum overflow", i)
			}
			sum += v
		}
		if sum > line.Successes {
			return fmt.Errorf("lines[%d]: latency sum exceeds successes", i)
		}
	}
	return nil
}

func decodeStrictJSON(r io.Reader, dst any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			return fmt.Errorf("%w: %s", ErrForbiddenField, strings.TrimPrefix(err.Error(), "json: unknown field "))
		}
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}

// DecodeTelemetry strictly decodes a Telemetry JSON payload (rejecting any unknown field with ErrForbiddenField) and validates it.
func DecodeTelemetry(r io.Reader, now time.Time) (Telemetry, error) {
	var t Telemetry
	if err := decodeStrictJSON(r, &t); err != nil {
		return Telemetry{}, err
	}
	if err := t.Validate(now); err != nil {
		return Telemetry{}, err
	}
	return t, nil
}

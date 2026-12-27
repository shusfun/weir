package contracts

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func validConcurrencyPayloadJSON(overrides string) json.RawMessage {
	base := map[string]any{
		"client": map[string]any{
			"proxies": []map[string]any{{"name": "p1", "type": "socks5", "server": "203.0.113.10", "port": 1080}},
			"target":  "p1",
		},
		"credentials": map[string]any{
			"url":           "https://center.example.test/api/v1/probe/concurrency",
			"authorization": "Bearer abc123",
		},
		"levels":        []int{1, 4, 8, 16},
		"rounds":        1,
		"payload_bytes": ConcurrencyPayloadNone,
		"kernels": map[string]any{
			"mihomo": map[string]any{
				"version": "1.19.33",
				"sha256":  strings.Repeat("a", 64),
			},
		},
	}
	if overrides != "" {
		var patch map[string]any
		if err := json.Unmarshal([]byte(overrides), &patch); err == nil {
			for k, v := range patch {
				if v == nil {
					delete(base, k)
				} else {
					base[k] = v
				}
			}
		}
	}
	b, _ := json.Marshal(base)
	return b
}

func TestConcurrencyProbeTaskValidation(t *testing.T) {
	if err := ValidateTaskPayload(TaskConcurrencyProbe, TaskSchemaVersion(TaskConcurrencyProbe), validConcurrencyPayloadJSON("")); err != nil {
		t.Fatalf("expected valid payload, got %v", err)
	}
	// XHTTP client with xray kernel
	xhttpRaw := validConcurrencyPayloadJSON(`{
		"client": {"target":"node-test","xhttp":{"server":"203.0.113.10","port":443,"uuid":"11111111-1111-1111-1111-111111111111","sni":"example.com","path":"/p","mode":"auto"}},
		"kernels": {"xray":{"version":"26.3.27","sha256":"` + strings.Repeat("b", 64) + `"}}
	}`)
	if err := ValidateTaskPayload(TaskConcurrencyProbe, TaskSchemaVersion(TaskConcurrencyProbe), xhttpRaw); err != nil {
		t.Fatalf("expected valid xhttp payload, got %v", err)
	}
	// Native SS2022 UoT with sing-box
	nativeRaw := validConcurrencyPayloadJSON(`{
		"native": {"protocol":"shadowsocks","address":"203.0.113.10","port":8388,"username":"2022-blake3-aes-128-gcm","password":"secret","settings":{"udp_over_tcp":true}},
		"kernels": {"sing-box":{"version":"1.12.0","sha256":"` + strings.Repeat("c", 64) + `"}}
	}`)
	if err := ValidateTaskPayload(TaskConcurrencyProbe, TaskSchemaVersion(TaskConcurrencyProbe), nativeRaw); err != nil {
		t.Fatalf("expected valid native payload, got %v", err)
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{"unknown field", `{"extra":"bad"}`},
		{"bad payload bytes", `{"payload_bytes": 12345}`},
		{"too many levels", `{"levels": [1,2,3,4,5,6]}`},
		{"level exceeds max", `{"levels": [33]}`},
		{"total requests exceed cap", `{"levels": [32, 32, 4], "rounds": 1}`},
		{"rounds exceed cap", `{"levels": [16], "rounds": 5}`},
		{"zero rounds", `{"rounds": 0}`},
		{"duration exceed cap", `{"max_duration_sec": 121}`},
		{"mismatched kernel", `{"kernels": {"xray":{"version":"26.3.27","sha256":"` + strings.Repeat("d", 64) + `"}}}`},
		{"invalid url", `{"credentials": {"url": "ftp://example.com"}}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			var raw json.RawMessage
			if tc.name == "unknown field" {
				raw = json.RawMessage(`{"client":{"proxies":[{"name":"p1"}],"target":"p1"},"credentials":{"url":"https://a.test/p"},"levels":[1],"rounds":1,"payload_bytes":0,"kernels":{"mihomo":{"version":"1.19.33","sha256":"` + strings.Repeat("a", 64) + `"}},"unknown":1}`)
			} else {
				raw = validConcurrencyPayloadJSON(tc.raw)
			}
			if err := ValidateTaskPayload(TaskConcurrencyProbe, TaskSchemaVersion(TaskConcurrencyProbe), raw); err == nil {
				t.Fatalf("expected %s to fail validation", tc.name)
			}
		})
	}
}

func TestConcurrencyProbeResultValidation(t *testing.T) {
	rate := 1.0
	bps := 125000.0
	p50 := int64(50)
	maxC := 4
	ok := ConcurrencyProbeResult{
		Status:               "passed",
		Mode:                 "step",
		PayloadBytes:         ConcurrencyPayloadNone,
		MaxStableConcurrency: &maxC,
		PeakAggregateBps:     &bps,
		BestP50MS:            &p50,
		ExitIPs:              []string{"203.0.113.5"},
		Stages: []ConcurrencyStageResult{{
			Concurrency:    4,
			Requests:       4,
			Succeeded:      4,
			Failed:         0,
			SuccessRate:    &rate,
			DurationMS:     200,
			LatencyP50MS:   &p50,
			TotalBytes:     4 * 16,
			AggregateBps:   &bps,
			PerConnBps:     &bps,
			ErrorBreakdown: map[string]int{},
		}},
	}
	if err := ok.Validate(); err != nil {
		t.Fatalf("expected valid result, got %v", err)
	}

	nan := math.NaN()
	badNaN := ok
	badNaN.PeakAggregateBps = &nan
	if err := badNaN.Validate(); err == nil {
		t.Fatal("expected NaN bps to fail")
	}

	badErrKey := ok
	badErrKey.Stages = []ConcurrencyStageResult{{
		Concurrency:    4,
		Requests:       4,
		Succeeded:      3,
		Failed:         1,
		ErrorBreakdown: map[string]int{"raw_shell": 1},
	}}
	if err := badErrKey.Validate(); err == nil {
		t.Fatal("expected unknown error breakdown key to fail")
	}

	badIP := ok
	badIP.ExitIPs = []string{"not-an-ip"}
	if err := badIP.Validate(); err == nil {
		t.Fatal("expected invalid ip to fail")
	}
}

package gate

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func stagedConcurrencyPayload(t *testing.T, mutate func(m map[string]any)) json.RawMessage {
	t.Helper()
	m := map[string]any{
		"client": map[string]any{
			"proxies": []map[string]any{{"name": "p1", "type": "socks5", "server": "203.0.113.10", "port": 1080}},
			"target":  "p1",
		},
		"credentials": map[string]any{
			"url":           "https://center.example.test/api/v1/probe/concurrency",
			"authorization": "Bearer tok",
		},
		"levels":        []int{1, 4},
		"rounds":        1,
		"payload_bytes": contracts.ConcurrencyPayloadNone,
		"kernels": map[string]any{
			"mihomo": map[string]any{"version": "1.19.33", "sha256": strings.Repeat("a", 64)},
		},
		"drivers": map[string]any{"mihomo": `{}`},
	}
	if mutate != nil {
		mutate(m)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestConcurrencyProbeThroughputStageAccepted(t *testing.T) {
	raw := stagedConcurrencyPayload(t, func(m map[string]any) {
		m["stage"] = contracts.ProbeStageThroughput
		m["levels"] = []int{}
		m["rounds"] = 0
	})
	if err := contracts.ValidateTaskPayload(contracts.TaskConcurrencyProbe, contracts.TaskSchemaVersion(contracts.TaskConcurrencyProbe), raw); err != nil {
		t.Fatalf("expected throughput-only payload to pass validation, got: %v", err)
	}

	a := &Agent{P: Paths{KernelsDir: t.TempDir()}}
	task := contracts.Task{
		ID:       strings.Repeat("c", 48),
		Kind:     contracts.TaskConcurrencyProbe,
		Version:  contracts.TaskSchemaVersion(contracts.TaskConcurrencyProbe),
		Deadline: time.Now().Add(time.Minute),
		Payload:  raw,
	}
	_, err := a.concurrencyProbeTask(t.Context(), task, nil)
	if err == nil {
		t.Fatal("expected missing kernel binary to fail")
	}
	if strings.Contains(err.Error(), "task_payload_invalid") || strings.Contains(err.Error(), "invalid_probe_stage_plan") {
		t.Fatalf("throughput-only payload failed at decode/validation stage: %v", err)
	}
}

func TestConcurrencyProbeStageRejectsInvalidPayloads(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(m map[string]any)
	}{
		{
			name: "custom cdn url",
			mutate: func(m map[string]any) {
				m["cdn_targets"] = []string{"https://evil.example.com/x"}
			},
		},
		{
			name: "byte budget exceeds 32MiB",
			mutate: func(m map[string]any) {
				m["byte_budget"] = contracts.MaxThroughputByteBudget + 1
			},
		},
		{
			name: "nonzero payload bytes",
			mutate: func(m map[string]any) {
				m["payload_bytes"] = 65536
			},
		},
	}

	a := &Agent{P: Paths{KernelsDir: t.TempDir()}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := stagedConcurrencyPayload(t, tc.mutate)
			if err := contracts.ValidateTaskPayload(contracts.TaskConcurrencyProbe, contracts.TaskSchemaVersion(contracts.TaskConcurrencyProbe), raw); err == nil {
				t.Fatalf("expected ValidateTaskPayload to reject %s", tc.name)
			}
			task := contracts.Task{
				ID:       strings.Repeat("d", 48),
				Kind:     contracts.TaskConcurrencyProbe,
				Version:  contracts.TaskSchemaVersion(contracts.TaskConcurrencyProbe),
				Deadline: time.Now().Add(time.Minute),
				Payload:  raw,
			}
			if _, err := a.concurrencyProbeTask(t.Context(), task, nil); err == nil || !strings.Contains(err.Error(), "task_payload_invalid") {
				t.Fatalf("expected concurrencyProbeTask to reject %s with task_payload_invalid, got: %v", tc.name, err)
			}
		})
	}
}

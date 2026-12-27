package gate

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestWorkerCapabilitiesIncludeConcurrencyProbeButScoutExcludesIt(t *testing.T) {
	gateCaps := workerCapabilities()
	if gateCaps.Tasks[contracts.TaskConcurrencyProbe] != contracts.TaskSchemaVersion(contracts.TaskConcurrencyProbe) {
		t.Fatalf("expected Gate capabilities to register %s", contracts.TaskConcurrencyProbe)
	}
	scoutCaps := workerCapabilitiesForRole(contracts.GateRoleScout)
	if _, ok := scoutCaps.Tasks[contracts.TaskConcurrencyProbe]; ok {
		t.Fatalf("expected Scout capabilities to exclude %s", contracts.TaskConcurrencyProbe)
	}
}

func TestConcurrencyProbeTaskRejectsInvalidPayloadAndMissingKernel(t *testing.T) {
	a := &Agent{P: Paths{KernelsDir: t.TempDir()}}

	badTask := contracts.Task{
		ID:      strings.Repeat("a", 48),
		Kind:    contracts.TaskConcurrencyProbe,
		Version: contracts.TaskSchemaVersion(contracts.TaskConcurrencyProbe),
		Payload: json.RawMessage(`{"unknown_field": true}`),
	}
	if _, err := a.concurrencyProbeTask(t.Context(), badTask, nil); err == nil {
		t.Fatal("expected invalid payload to be rejected")
	}

	missingKernelPayload, _ := json.Marshal(contracts.ConcurrencyProbeTask{
		Client: contracts.NodeTestClient{
			Proxies: []map[string]any{{"name": "p1", "type": "socks5", "server": "203.0.113.10", "port": 1080}},
			Target:  "p1",
		},
		Credentials:  contracts.FetchSecrets{URL: "https://center.example.test/api/v1/probe/concurrency", Authorization: "Bearer tok"},
		Levels:       []int{1, 4},
		Rounds:       1,
		PayloadBytes: contracts.ConcurrencyPayloadNone,
		Kernels: map[string]contracts.Kernel{
			"mihomo": {Version: "1.19.33", SHA256: strings.Repeat("a", 64)},
		},
		Drivers: map[string]string{"mihomo": `{}`},
	})
	task := contracts.Task{
		ID:       strings.Repeat("b", 48),
		Kind:     contracts.TaskConcurrencyProbe,
		Version:  contracts.TaskSchemaVersion(contracts.TaskConcurrencyProbe),
		Deadline: time.Now().Add(time.Minute),
		Payload:  missingKernelPayload,
	}
	if _, err := a.concurrencyProbeTask(t.Context(), task, nil); err == nil {
		t.Fatal("expected missing kernel binary to fail")
	}
}

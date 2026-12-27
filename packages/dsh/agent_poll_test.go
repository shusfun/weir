package dsh

import (
	"testing"
)

func TestAgentPollIntervalBackoff(t *testing.T) {
	a := &agent{}
	if got := a.pollInterval(); got != agentIdlePollInterval {
		t.Fatalf("idle pollInterval = %v, want %v", got, agentIdlePollInterval)
	}

	a.desired.Version = "1.2.3"
	if got := a.pollInterval(); got != agentActivePollInterval {
		t.Fatalf("enabled pollInterval = %v, want %v", got, agentActivePollInterval)
	}

	a.desired.Version = ""
	a.busy.Store(true)
	if got := a.pollInterval(); got != agentActivePollInterval {
		t.Fatalf("busy pollInterval = %v, want %v", got, agentActivePollInterval)
	}

	a.busy.Store(false)
	if got := a.pollInterval(); got != agentIdlePollInterval {
		t.Fatalf("returned-to-idle pollInterval = %v, want %v", got, agentIdlePollInterval)
	}
}

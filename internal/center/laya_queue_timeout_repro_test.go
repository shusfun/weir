package center

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"
)

func TestLayaDispatchDeadlineBeforeEnqueueReturnsQueueTimeout(t *testing.T) {
	parallelTest(t)
	newReady := func(t *testing.T) (*Server, int, contracts.LayaClassifyTask) {
		t.Helper()
		s, admin := newInstalledServer(t)
		g := pairFakeGate(t, admin)
		heartbeat(t, g, contracts.Heartbeat{Version: "test", Arch: "amd64"})
		caps := contracts.CapabilityDocument{
			Protocol: contracts.AgentProtocol,
			Version:  "test",
			Arch:     "amd64",
			Tasks:    map[string]int{contracts.TaskLayaClassify: contracts.TaskVersion},
		}
		if err := s.Store.Tasks.SetCapabilities(t.Context(), int(g.id), caps); err != nil {
			t.Fatal(err)
		}
		payload := contracts.LayaClassifyTask{
			Model:                  laya.DefaultModel,
			State:                  json.RawMessage(`"synthetic event"`),
			ExpectedRuntimeVersion: "0.18.0",
			Questions: map[string]contracts.DecisionQuestion{
				"category": {Type: "choice", Criteria: json.RawMessage(`{"normal":"normal","suspicious":"suspicious"}`)},
			},
		}
		return s, int(g.id), payload
	}

	t.Run("expired before candidate lookup", func(t *testing.T) {
		s, gid, payload := newReady(t)
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		_, _, err := s.dispatchWorkerTask(ctx, contracts.TaskLayaClassify, payload, contracts.TaskRequirements{TargetGateID: gid}, []int{gid})
		var failure *contracts.TaskError
		if !errors.As(err, &failure) || failure.Code != "queue_timeout" {
			t.Fatalf("expected queue_timeout, got %v", err)
		}
	})

	t.Run("expires waiting for enqueue lock", func(t *testing.T) {
		s, gid, payload := newReady(t)
		locked := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- s.Store.Lock.Do(t.Context(), "worker-enqueue", func(context.Context) error {
				close(locked)
				<-release
				return nil
			})
		}()
		<-locked
		defer func() {
			close(release)
			if err := <-done; err != nil {
				t.Errorf("hold enqueue lock: %v", err)
			}
		}()

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		_, _, err := s.dispatchWorkerTask(ctx, contracts.TaskLayaClassify, payload, contracts.TaskRequirements{TargetGateID: gid}, []int{gid})
		var failure *contracts.TaskError
		if !errors.As(err, &failure) || failure.Code != "queue_timeout" {
			t.Fatalf("expected queue_timeout, got %v", err)
		}
	})
}

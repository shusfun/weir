package center

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestReleaseQueryRetryableResultIdempotentAndDeadlineNotCancelled(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g1 := pairFakeGate(t, admin)
	g2 := pairFakeGate(t, admin)
	now := time.Now().UTC()
	caps := contracts.CapabilityDocument{
		Sources:  map[string]bool{"github": true},
		Protocol: contracts.AgentProtocol,
		Version:  "test",
		Arch:     "amd64",
		Tasks:    map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.TaskReleaseQuery: contracts.TaskSchemaVersion(contracts.TaskReleaseQuery)},
	}
	configRev := map[int64]int64{}
	for _, g := range []*fakeGate{g1, g2} {
		heartbeat(t, g, contracts.Heartbeat{Version: "test", Arch: "amd64"})
		code, body := g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
			Protocol:       contracts.AgentProtocol,
			ConfigRevision: -1,
			Capabilities:   &caps,
			Resources:      contracts.WorkerResources{Concurrency: 1, SourcesObservedAt: &now},
		})
		if code != 200 {
			t.Fatalf("initial poll gate=%d: %d %s", g.id, code, body)
		}
		var initPoll contracts.AgentPollReply
		if err := json.Unmarshal(body, &initPoll); err != nil || initPoll.Config == nil {
			t.Fatalf("initial poll reply gate=%d: %d %s %v", g.id, code, body, err)
		}
		configRev[g.id] = initPoll.Config.Revision
	}

	// 1. Retryable failure /result retry from the same Gate before G2 claims must be idempotent (204, not 409 task_lease_lost).
	t.Run("retryable result retry is idempotent", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		query := contracts.ReleaseQueryTask{Repository: "owner/repo", PerPage: 10, MaxBytes: 1 << 20}
		done := make(chan error, 1)
		go func() {
			_, _, err := s.dispatchNetwork(ctx, contracts.TaskReleaseQuery, query, int(g1.id))
			done <- err
		}()
		code, body := g1.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
			Protocol:       contracts.AgentProtocol,
			ConfigRevision: configRev[g1.id],
			Resources:      contracts.WorkerResources{Concurrency: 1, SourcesObservedAt: &now},
		})
		var poll contracts.AgentPollReply
		if err := json.Unmarshal(body, &poll); err != nil || code != 200 || len(poll.Tasks) != 1 {
			t.Fatalf("poll g1: %d %s %v", code, body, err)
		}
		task := poll.Tasks[0]
		failUpdate := contracts.TaskUpdate{
			Attempt:    task.Attempt,
			LeaseToken: task.LeaseToken,
			Error:      &contracts.TaskError{Code: "release_query_failed", Origin: "gate.executeNetworkTask", Retryable: true},
		}
		if code, body = g1.call("POST", "/api/v1/agent/tasks/"+task.ID+"/result", failUpdate); code != 204 {
			t.Fatalf("first result failed: %d %s", code, body)
		}
		if code, body = g1.call("POST", "/api/v1/agent/tasks/"+task.ID+"/result", failUpdate); code != 204 {
			t.Fatalf("duplicate retryable result returned %d %s, want 204", code, body)
		}
		cancel()
		<-done
	})

	// 2. When dispatchWorkerTask hits its own deadline, the task must expire (not be turned into "cancelling"/"cancelled").
	t.Run("deadline timeout does not mark task cancelling", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		query := contracts.ReleaseQueryTask{Repository: "owner/repo", PerPage: 10, MaxBytes: 1 << 20}
		done := make(chan error, 1)
		go func() {
			_, _, err := s.dispatchNetwork(ctx, contracts.TaskReleaseQuery, query, int(g1.id))
			done <- err
		}()
		code, body := g1.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
			Protocol:       contracts.AgentProtocol,
			ConfigRevision: configRev[g1.id],
			Resources:      contracts.WorkerResources{Concurrency: 1, SourcesObservedAt: &now},
		})
		var poll contracts.AgentPollReply
		if err := json.Unmarshal(body, &poll); err != nil || code != 200 || len(poll.Tasks) != 1 {
			t.Fatalf("poll g1: %d %s %v", code, body, err)
		}
		task := poll.Tasks[0]
		err := <-done
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("dispatch err=%v, want DeadlineExceeded", err)
		}
		rec, getErr := s.Store.Tasks.Get(t.Context(), task.ID)
		if getErr != nil {
			t.Fatal(getErr)
		}
		if rec.Status == "cancelling" || rec.Status == "cancelled" {
			t.Fatalf("expired task marked %q instead of staying leased/expired", rec.Status)
		}
	})
}

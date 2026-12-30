package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestWorkerPollRejectsUnsupportedTaskWithDetail(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)

	caps := contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol,
		Version:  "0.1.73",
		Arch:     "amd64",
		OS:       "linux",
		Tasks: map[string]int{
			"laya.prepare": 1,
		},
	}
	code, body := g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
		Protocol:     contracts.AgentProtocol,
		Capabilities: &caps,
		Resources:    contracts.WorkerResources{Concurrency: 1},
	})
	if code != 400 {
		t.Fatalf("status = %d body = %s, want 400", code, body)
	}
	var env struct {
		Error struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("unmarshal error body: %v (%s)", err, body)
	}
	if env.Error.Code != "invalid_worker_payload" {
		t.Fatalf("code = %q, want invalid_worker_payload", env.Error.Code)
	}
	if !strings.Contains(env.Error.Detail, "unsupported task capability: laya.prepare") {
		t.Fatalf("detail = %q, want unsupported task capability: laya.prepare", env.Error.Detail)
	}
}

func TestWorkerTaskRemovedKindFailsExplicitly(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)

	now := time.Now().UTC()
	leaseToken := strings.Repeat("a", 48)
	taskID := "legacy-laya-task-1"
	s.Store.Ent.WorkerTask.Create().
		SetID(taskID).
		SetKind("laya.prepare").
		SetVersion(1).
		SetIdem("legacy:laya:1").
		SetTraceID(strings.Repeat("b", 32)).
		SetPayloadHash(strings.Repeat("c", 64)).
		SetBody("{}").
		SetRequirements("{}").
		SetCandidates("[" + itoa(int(g.id)) + "]").
		SetStatus("leased").
		SetGateID(int(g.id)).
		SetAttempt(1).
		SetLeaseToken(leaseToken).
		SetLeaseUntil(now.Add(time.Minute).UnixMilli()).
		SetDeadline(now.Add(time.Hour).UnixMilli()).
		SetCreatedAt(now.UnixMilli()).
		SaveX(t.Context())

	code, body := g.call("POST", "/api/v1/agent/tasks/"+taskID+"/result", contracts.TaskUpdate{
		Attempt:    1,
		LeaseToken: leaseToken,
		Result:     json.RawMessage(`{"ok":true}`),
	})
	if code != 400 || !strings.Contains(string(body), "task_kind_removed") {
		t.Fatalf("result = %d %s, want 400 task_kind_removed", code, body)
	}
	rec, err := s.Store.Tasks.Get(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != "failed" || rec.Error == nil || rec.Error.Code != "task_kind_removed" {
		t.Fatalf("task state = %s err=%+v, want failed/task_kind_removed", rec.Status, rec.Error)
	}
}

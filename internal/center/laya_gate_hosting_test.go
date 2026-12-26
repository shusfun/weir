package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"
)

func TestPruneGateLayaJobKeysRemovesCorruptAndOrphanPointers(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := t.Context()
	keys := []string{"laya-gate-job:bad", "laya-gate-job:" + itoa(int(g.id)), "laya-gate-job:" + itoa(int(g.id)+999)}
	values := []string{"{", `{"id":"empty-task"}`, jsonText(layaGateOperation{ID: "orphan", TaskID: "deleted-task", GateID: int(g.id) + 999})}
	for i, key := range keys {
		if err := s.Store.KV.Set(ctx, key, values[i], 0); err != nil {
			t.Fatal(err)
		}
	}
	doc := contracts.RetentionDocument{Policy: contracts.RetentionPolicy{TaskDays: 14}}
	if err := s.pruneGateLayaJobKeys(ctx, time.Now().UTC(), doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if _, ok, err := s.Store.KV.Get(ctx, key); err != nil || ok {
			t.Fatalf("orphan pointer retained: %s exists=%v err=%v", key, ok, err)
		}
	}
}

func TestConfirmGateLayaTreatsMissingTaskPointerAsExpired(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := t.Context()
	key := "laya-gate-job:" + itoa(int(g.id))
	operation := layaGateOperation{ID: "old-op", TaskID: "already-pruned", Actor: 1, GateID: int(g.id), Operation: "install"}
	if err := s.Store.KV.Set(ctx, key, jsonText(operation), time.Hour); err != nil {
		t.Fatal(err)
	}
	remove, err := s.gateLayaJobExpired(ctx, int(g.id), operation, time.Now().UTC())
	if err != nil || !remove {
		t.Fatalf("missing task was not recognized as expired: remove=%v err=%v", remove, err)
	}
	var raw layaGateOperation
	value, found, err := s.Store.KV.Get(ctx, key)
	if err != nil || !found || json.Unmarshal([]byte(value), &raw) != nil || raw.TaskID != operation.TaskID {
		t.Fatalf("test pointer changed unexpectedly: %s %v %v", value, found, err)
	}
}

func TestGateLayaGetAndConfirmRecoverFromPrunedTask(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	heartbeat(t, g, contracts.Heartbeat{Version: "test", Arch: "amd64"})
	digest := "sha256:" + strings.Repeat("a", 64)
	caps := contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64", Tasks: map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.TaskLayaInstall: contracts.TaskVersion}}
	if err := s.Store.Tasks.SetCapabilities(t.Context(), int(g.id), caps); err != nil {
		t.Fatal(err)
	}
	resources := contracts.WorkerResources{Concurrency: 1, Components: map[string]contracts.ComponentObservation{"laya": {State: "unknown", ObservedAt: time.Now().UTC(), ImageDigest: digest, DeploymentVersion: laya.OllayaVersion}}}
	if err := s.recordWorkerResources(t.Context(), int(g.id), resources); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/admin/gates/" + itoa(int(g.id)) + "/laya"
	preview := mustJSON(t, admin, "POST", base+"/preview", map[string]any{"operation": "install"}, 200)
	old := layaGateOperation{ID: "old-op", TaskID: "pruned-task", Actor: 1, GateID: int(g.id), Operation: "install"}
	if err := s.Store.KV.Set(t.Context(), "laya-gate-job:"+itoa(int(g.id)), jsonText(old), time.Hour); err != nil {
		t.Fatal(err)
	}
	if w := admin.do("GET", base, nil, nil); w.Code != 200 || strings.Contains(w.Body.String(), "task_record_unavailable") {
		t.Fatalf("missing task polluted status: %d %s", w.Code, w.Body.String())
	}
	w := admin.do("POST", base+"/"+preview["id"].(string)+"/confirm", nil, nil)
	if w.Code != 202 {
		t.Fatalf("stale operation blocked confirmation: %d %s", w.Code, w.Body.String())
	}
}

func TestPruneGateLayaJobKeysRespectsTaskStatusAndGraceWindow(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()
	for _, test := range []struct {
		name      string
		status    string
		deadline  time.Time
		wantExist bool
	}{
		{name: "active", status: "pending", deadline: now.Add(time.Hour), wantExist: true},
		{name: "recent terminal", status: "succeeded", deadline: now.Add(-time.Hour), wantExist: true},
		{name: "old terminal", status: "failed", deadline: now.Add(-25 * time.Hour)},
	} {
		t.Run(test.name, func(t *testing.T) {
			g := pairFakeGate(t, admin)
			key := "laya-gate-job:" + itoa(int(g.id))
			payload, _ := json.Marshal(contracts.LayaInstallTask{WarmupSeconds: 30, DeploymentVersion: "v0.18.0", Manifest: json.RawMessage(`{"image_digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)})
			record, err := s.Store.Tasks.Enqueue(ctx, taskqueue.Request{Kind: contracts.TaskLayaInstall, TraceID: strings.Repeat("a", 32), Key: test.name, Payload: payload, Requirements: contracts.TaskRequirements{TargetGateID: int(g.id)}, Candidates: []int{int(g.id)}, Deadline: now.Add(time.Hour)}, "sealed", now)
			if err != nil {
				t.Fatal(err)
			}
			if test.status != "pending" {
				if err := s.Store.Ent.WorkerTask.UpdateOneID(record.Task.ID).SetStatus(test.status).SetDeadline(test.deadline.UnixMilli()).SetProjectionAfter(-1).Exec(ctx); err != nil {
					t.Fatal(err)
				}
			}
			operation := layaGateOperation{ID: "op-" + record.Task.ID, TaskID: record.Task.ID, GateID: int(g.id), Operation: "install"}
			if err := s.Store.KV.Set(ctx, key, jsonText(operation), 0); err != nil {
				t.Fatal(err)
			}
			doc := contracts.RetentionDocument{Policy: contracts.RetentionPolicy{TaskDays: 14}}
			if err := s.pruneGateLayaJobKeys(ctx, now, doc); err != nil {
				t.Fatal(err)
			}
			_, found, err := s.Store.KV.Get(ctx, key)
			if err != nil || found != test.wantExist {
				t.Fatalf("pointer exists=%v want=%v err=%v", found, test.wantExist, err)
			}
		})
	}
}

func TestPruneGateLayaJobKeysPagesPastBacklogAndKeepsActiveTask(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := t.Context()
	now := time.Now().UTC()
	manifest := json.RawMessage("{\"image_digest\":\"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"}")
	payload, err := json.Marshal(contracts.LayaInstallTask{WarmupSeconds: 30, DeploymentVersion: laya.OllayaVersion, Manifest: manifest})
	if err != nil {
		t.Fatal(err)
	}
	active, err := s.Store.Tasks.Enqueue(ctx, taskqueue.Request{Kind: contracts.TaskLayaInstall, TraceID: strings.Repeat("a", 32), Key: "retention-active", Payload: payload, Requirements: contracts.TaskRequirements{TargetGateID: int(g.id)}, Candidates: []int{int(g.id)}, Deadline: now.Add(time.Hour)}, "sealed", now)
	if err != nil {
		t.Fatal(err)
	}
	activeKey := "laya-gate-job:" + itoa(int(g.id))
	if err := s.Store.KV.Set(ctx, activeKey, jsonText(layaGateOperation{ID: "active", TaskID: active.Task.ID, GateID: int(g.id)}), 0); err != nil {
		t.Fatal(err)
	}
	for i := range 7 {
		key := "laya-gate-job:corrupt-" + itoa(i)
		if err := s.Store.KV.Set(ctx, key, "{", 0); err != nil {
			t.Fatal(err)
		}
	}
	doc := contracts.RetentionDocument{Policy: contracts.RetentionPolicy{TaskDays: 14}}
	if err := s.pruneGateLayaJobKeysPageSize(ctx, now, doc, 2); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.Store.KV.Get(ctx, activeKey); err != nil || !found {
		t.Fatalf("active task pointer removed: found=%v err=%v", found, err)
	}
	keys, err := s.Store.KV.Keys(ctx, "laya-gate-job:", 10)
	if err != nil || len(keys) != 1 || keys[0] != activeKey {
		t.Fatalf("backlog was not fully paged: keys=%v err=%v", keys, err)
	}
}

func TestAuditGateLayaTaskUsesSameFiniteTTLForExistingAndNewAudit(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := t.Context()
	now := time.Now().UTC()
	makeRecord := func(key string, hasPreviousAudit bool) taskqueue.Record {
		t.Helper()
		manifest := json.RawMessage("{\"image_digest\":\"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"}")
		payload, err := json.Marshal(contracts.LayaInstallTask{WarmupSeconds: 30, DeploymentVersion: laya.OllayaVersion, Manifest: manifest})
		if err != nil {
			t.Fatal(err)
		}
		record, err := s.Store.Tasks.Enqueue(ctx, taskqueue.Request{Kind: contracts.TaskLayaInstall, TraceID: strings.Repeat("a", 32), Key: key, Payload: payload, Requirements: contracts.TaskRequirements{TargetGateID: int(g.id)}, Candidates: []int{int(g.id)}, Deadline: now.Add(time.Hour)}, "sealed", now)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Store.Ent.WorkerTask.UpdateOneID(record.Task.ID).SetStatus("succeeded").SetProjectionAfter(-1).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		record, err = s.Store.Tasks.Get(ctx, record.Task.ID)
		if err != nil {
			t.Fatal(err)
		}
		operation := layaGateOperation{ID: key, TaskID: record.Task.ID, Actor: 1, GateID: int(g.id), Operation: "install"}
		if err := s.Store.KV.Set(ctx, "laya-gate-operation:"+key, jsonText(operation), time.Hour); err != nil {
			t.Fatal(err)
		}
		if hasPreviousAudit {
			if _, err := s.Store.Ent.Audit.Create().SetActor(1).SetAction("laya.install").SetTarget("gate:" + itoa(int(g.id))).SetResult("ok").SetDetail(map[string]any{"task_id": record.Task.ID}).Save(ctx); err != nil {
				t.Fatal(err)
			}
		}
		return record
	}
	previous := makeRecord("previous-audit", true)
	created := makeRecord("new-audit", false)
	if err := s.auditGateLayaTask(ctx, previous); err != nil {
		t.Fatal(err)
	}
	if err := s.auditGateLayaTask(ctx, created); err != nil {
		t.Fatal(err)
	}
	readTTL := func(taskID string) time.Duration {
		t.Helper()
		ttl, ok, err := s.Store.KV.TTL(ctx, "laya-gate-audited:"+taskID)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Fatalf("audit deduplication key missing for task %s", taskID)
		}
		return ttl
	}
	previousTTL, createdTTL := readTTL(previous.Task.ID), readTTL(created.Task.ID)
	difference := previousTTL - createdTTL
	if difference < 0 {
		difference = -difference
	}
	if previousTTL <= 0 || createdTTL <= 0 || difference > 5*time.Second {
		t.Fatalf("audit deduplication TTLs differ or are permanent: existing=%v new=%v", previousTTL, createdTTL)
	}
	if n, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("laya.install"), audit.TargetEQ("gate:"+itoa(int(g.id)))).Count(ctx); err != nil || n != 2 {
		t.Fatalf("audit rows=%d err=%v", n, err)
	}
}

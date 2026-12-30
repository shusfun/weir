package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

func TestNodeObjectStateGateBlockTiers(t *testing.T) {
	parallelTest(t)
	s, admin, fake := setupGate(t)
	ctx := t.Context()
	created := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": fake.id, "preset": "ss2022", "skip_probe": true,
	}, 200)
	node := s.Store.Ent.Node.GetX(ctx, int(created["id"].(float64)))

	readNodeState := func() map[string]any {
		t.Helper()
		resp := mustJSON(t, admin, "GET", "/api/v1/admin/nodes", nil, 200)
		items, ok := resp["items"].([]any)
		if !ok {
			t.Fatalf("missing items: %+v", resp)
		}
		for _, raw := range items {
			item := raw.(map[string]any)
			if int(item["id"].(float64)) == node.ID {
				return item["object_state"].(map[string]any)
			}
		}
		t.Fatalf("node %d not found in /admin/nodes", node.ID)
		return nil
	}

	now := time.Now()
	setGate := func(update func(g *ent.GateUpdateOne)) {
		t.Helper()
		u := s.Store.Ent.Gate.UpdateOneID(node.GateID)
		update(u)
		if err := u.Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Online, AppliedRevision < ConfigRevision, restartHeld = true -> restart_window
	setGate(func(u *ent.GateUpdateOne) {
		u.SetStatus(gate.StatusActive).
			SetLastSeenAt(now).
			SetConfigRevision(5).
			SetAppliedRevision(4).
			SetFailedRevision(0)
	})
	s.restartWindows().setHold(node.GateID, true)
	st := readNodeState()
	if st["gate_block"] != "restart_window" || st["status"] != "pending" || st["label"] != "待低峰生效" {
		t.Fatalf("restart_window mismatch: got %+v", st)
	}
	reason, _ := st["reason"].(string)
	if !strings.Contains(reason, "低峰重启") || strings.Contains(reason, "离线") {
		t.Fatalf("restart_window reason mismatch: got %q", reason)
	}
	// Gate 自身状态保持 pending，不因 restartHeld 改动 Status。
	gRow := s.Store.Ent.Gate.GetX(ctx, node.GateID)
	gst := gateObjectStateAt(gRow, now)
	if gst.Status != "pending" || gst.Label != "待生效" {
		t.Fatalf("gateObjectStateAt must remain pending/待生效, got %+v", gst)
	}

	// 2. Online, AppliedRevision < ConfigRevision, restartHeld = false -> pending
	s.restartWindows().setHold(node.GateID, false)
	st = readNodeState()
	if st["gate_block"] != "pending" || st["status"] != "pending" || st["label"] != "待生效" {
		t.Fatalf("pending mismatch: got %+v", st)
	}

	// 3. Online, FailedRevision >= ConfigRevision > 0 -> failed
	setGate(func(u *ent.GateUpdateOne) {
		u.SetFailedRevision(5)
	})
	st = readNodeState()
	if st["gate_block"] != "failed" || st["status"] != "failed" || st["label"] != "应用失败" {
		t.Fatalf("failed mismatch: got %+v", st)
	}
	reason, _ = st["reason"].(string)
	if !strings.Contains(reason, "回执") {
		t.Fatalf("failed reason should mention 回执, got %q", reason)
	}

	// 4. Offline -> offline
	old := now.Add(-10 * time.Minute)
	setGate(func(u *ent.GateUpdateOne) {
		u.SetLastSeenAt(old).SetFailedRevision(0).SetAppliedRevision(5)
	})
	if err := s.Store.SetGateObservation(ctx, node.GateID, store.GateObservation{SeenAt: old}); err != nil {
		t.Fatal(err)
	}
	st = readNodeState()
	if st["gate_block"] != "offline" || st["status"] != "stale" || st["label"] != "离线" {
		t.Fatalf("offline mismatch: got %+v", st)
	}

	// 5. Revoked -> revoked
	setGate(func(u *ent.GateUpdateOne) {
		u.SetStatus(gate.StatusRevoked).SetLastSeenAt(now)
	})
	if err := s.Store.SetGateObservation(ctx, node.GateID, store.GateObservation{SeenAt: now}); err != nil {
		t.Fatal(err)
	}
	st = readNodeState()
	if st["gate_block"] != "revoked" || st["status"] != "revoked" || st["label"] != "已撤销" {
		t.Fatalf("revoked mismatch: got %+v", st)
	}

	// 6. Unreported (LastSeenAt == nil) -> unreported
	setGate(func(u *ent.GateUpdateOne) {
		u.SetStatus(gate.StatusActive).ClearLastSeenAt()
	})
	if err := s.Store.Transient.Del(ctx, "gate-observation:"+itoa(node.GateID)); err != nil {
		t.Fatal(err)
	}
	st = readNodeState()
	if st["gate_block"] != "unreported" || st["status"] != "unknown" || st["label"] != "未知" {
		t.Fatalf("unreported mismatch: got %+v", st)
	}

	// 7. Deleted (g == nil) -> deleted
	deletedState := s.nodeObjectState(ctx, node, nil)
	rawDeleted, err := json.Marshal(deletedState)
	if err != nil {
		t.Fatal(err)
	}
	var deletedMap map[string]any
	if err := json.Unmarshal(rawDeleted, &deletedMap); err != nil {
		t.Fatal(err)
	}
	if deletedMap["gate_block"] != "deleted" || deletedMap["status"] != "unavailable" || deletedMap["reason"] != "VPS 已删除" {
		t.Fatalf("deleted mismatch: got %s", string(rawDeleted))
	}
	if _, hasOld := deletedMap["blocked_by_gate"]; hasOld {
		t.Fatalf("blocked_by_gate must be removed from JSON: %s", string(rawDeleted))
	}

	// 8. Healthy online -> no gate_block
	setGate(func(u *ent.GateUpdateOne) {
		u.SetStatus(gate.StatusActive).SetLastSeenAt(now).SetConfigRevision(5).SetAppliedRevision(5).SetFailedRevision(0)
	})
	if err := s.Store.SetGateObservation(ctx, node.GateID, store.GateObservation{SeenAt: now}); err != nil {
		t.Fatal(err)
	}
	st = readNodeState()
	if _, has := st["gate_block"]; has {
		t.Fatalf("healthy online node must omit gate_block, got %+v", st)
	}
	if _, hasOld := st["blocked_by_gate"]; hasOld {
		t.Fatalf("blocked_by_gate must be removed from JSON: %+v", st)
	}
}

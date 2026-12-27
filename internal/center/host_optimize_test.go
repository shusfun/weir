package center

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/store/ent/workertask"
	"github.com/shusfun/weir/packages/contracts"
)

func seedOptimizeGate(t *testing.T, s *Server, name string, lastSeen time.Time, host map[string]any, supportOptimize bool) int {
	t.Helper()
	ctx := t.Context()
	g := s.Store.Ent.Gate.Create().
		SetName(name).
		SetPublicKey("pk-opt-" + name).
		SetStatus(gate.StatusActive).
		SetLastSeenAt(lastSeen).
		SetHost(host).
		SaveX(ctx)
	tasks := map[string]int{}
	if supportOptimize {
		tasks[contracts.ActionHostOptimize] = contracts.TaskSchemaVersion(contracts.ActionHostOptimize)
	}
	if err := s.Store.Tasks.SetCapabilities(ctx, g.ID, contracts.CapabilityDocument{
		Protocol: contracts.AgentProtocol,
		Version:  "test",
		Arch:     "amd64",
		Tasks:    tasks,
	}); err != nil {
		t.Fatal(err)
	}
	return g.ID
}

type fakeOptimizeGateResponder struct {
	calls    atomic.Int64
	mu       sync.Mutex
	payloads []map[string]any
	stop     func()
}

func startFakeOptimizeGate(t *testing.T, s *Server, gateID int, status gateaction.Status, errMsg string, result map[string]any) *fakeOptimizeGateResponder {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	fg := &fakeOptimizeGateResponder{
		stop: func() {
			cancel()
			<-done
		},
	}
	go func() {
		defer close(done)
		seen := map[int]bool{}
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				actions, err := s.Store.Ent.GateAction.Query().
					Where(
						gateaction.GateIDEQ(gateID),
						gateaction.KindEQ(contracts.ActionHostOptimize),
						gateaction.StatusEQ(gateaction.StatusRunning),
					).
					All(ctx)
				if err != nil {
					continue
				}
				for _, a := range actions {
					if seen[a.ID] {
						continue
					}
					// createWorkerAction 先建 GateAction 再写 WorkerTask，PG 多连接下等 WorkerTask 落库后再处理。
					wt, err := s.Store.Ent.WorkerTask.Query().Where(workertask.LegacyID(a.ID)).Only(ctx)
					if err != nil || wt.Body == "" {
						continue
					}
					seen[a.ID] = true
					var payload map[string]any
					if plain, derr := s.Crypto.Decrypt(wt.Body); derr == nil {
						_ = json.Unmarshal([]byte(plain), &payload)
					}
					fg.calls.Add(1)
					fg.mu.Lock()
					fg.payloads = append(fg.payloads, payload)
					fg.mu.Unlock()
					upd := s.Store.Ent.GateAction.UpdateOneID(a.ID).
						SetStatus(status).
						SetError(errMsg).
						SetFinishedAt(time.Now().UTC())
					if result != nil {
						upd.SetResult(result)
					}
					if err := upd.Exec(ctx); err == nil {
						s.actionDone.notify(a.ID)
					}
				}
			}
		}
	}()
	t.Cleanup(fg.stop)
	return fg
}

func payloadItemKeys(t *testing.T, payload map[string]any) []string {
	t.Helper()
	raw, ok := payload["items"].([]any)
	if !ok {
		t.Fatalf("payload missing items: %#v", payload)
	}
	keys := make([]string, 0, len(raw))
	for _, entry := range raw {
		m, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("invalid item entry: %#v", entry)
		}
		k, _ := m["key"].(string)
		keys = append(keys, k)
	}
	return keys
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func TestOptimizeGateNetworkSuccess(t *testing.T) {
	s, admin := newInstalledServer(t)
	gid := seedOptimizeGate(t, s, "opt-ok", time.Now().UTC(), map[string]any{
		"health": map[string]any{"mtu": 1400},
	}, true)
	fg := startFakeOptimizeGate(t, s, gid, gateaction.StatusDone, "", map[string]any{
		"ok": true,
		"applied": []map[string]any{
			{"key": "net.ipv4.tcp_congestion_control", "before": "cubic", "after": "bbr", "live": true},
			{"key": "net.tcpmss", "before": "off", "after": "clamp", "live": true},
		},
	})

	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/optimize-network", nil, nil)
	if w.Code != 200 {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	var res contracts.HostOptimizeResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !res.OK || len(res.Applied) != 2 || res.Applied[0].After != "bbr" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if fg.calls.Load() != 1 {
		t.Fatalf("expected 1 gate call, got %d", fg.calls.Load())
	}
	keys := payloadItemKeys(t, fg.payloads[0])
	if !containsString(keys, contracts.HostTCPMSSRepair.Key) {
		t.Fatalf("MTU 1400 must include %s, got %v", contracts.HostTCPMSSRepair.Key, keys)
	}
	row := s.Store.Ent.Audit.Query().
		Where(audit.ActionEQ("gate.optimize_network"), audit.TargetEQ("gate:"+itoa(gid))).
		Order(audit.ByID()).
		FirstX(t.Context())
	if row.Result != "ok" {
		t.Fatalf("audit result = %q, want ok", row.Result)
	}
}

func TestOptimizeGateNetworkRolledBackReturns200WithFailedAudit(t *testing.T) {
	s, admin := newInstalledServer(t)
	gid := seedOptimizeGate(t, s, "opt-rollback", time.Now().UTC(), map[string]any{
		"health": map[string]any{"mtu": 1500},
	}, true)
	// 真实 Gate 调优失败时：GateAction 状态为 failed，同时 result 含完整的 ok:false / applied / rolled_back / errors。
	fg := startFakeOptimizeGate(t, s, gid, gateaction.StatusFailed, "verify_failed", map[string]any{
		"ok": false,
		"applied": []map[string]any{
			{"key": "net.ipv4.tcp_congestion_control", "before": "cubic", "after": "bbr", "live": true},
		},
		"rolled_back": []string{"net.ipv4.tcp_congestion_control"},
		"errors": []map[string]any{
			{"key": "tc.qdisc", "stage": "verify", "error": "still pfifo_fast"},
		},
	})

	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/optimize-network", nil, nil)
	if w.Code != 200 {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	var res contracts.HostOptimizeResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if res.OK {
		t.Fatalf("expected ok=false, got %+v", res)
	}
	if len(res.Applied) != 1 || len(res.RolledBack) != 1 || res.RolledBack[0] != "net.ipv4.tcp_congestion_control" {
		t.Fatalf("applied/rolled_back not preserved: %+v", res)
	}
	if len(res.Errors) != 1 || res.Errors[0].Key != "tc.qdisc" || res.Errors[0].Stage != "verify" {
		t.Fatalf("errors not preserved: %+v", res)
	}
	keys := payloadItemKeys(t, fg.payloads[0])
	if containsString(keys, contracts.HostTCPMSSRepair.Key) {
		t.Fatalf("MTU 1500 must not include %s, got %v", contracts.HostTCPMSSRepair.Key, keys)
	}
	row := s.Store.Ent.Audit.Query().
		Where(audit.ActionEQ("gate.optimize_network"), audit.TargetEQ("gate:"+itoa(gid))).
		FirstX(t.Context())
	if row.Result != "failed" {
		t.Fatalf("audit result = %q, want failed", row.Result)
	}
}

func TestOptimizeGateNetworkUnknownMTUOmitted(t *testing.T) {
	s, admin := newInstalledServer(t)
	gid := seedOptimizeGate(t, s, "opt-nomtu", time.Now().UTC(), map[string]any{}, true)
	fg := startFakeOptimizeGate(t, s, gid, gateaction.StatusDone, "", map[string]any{
		"ok":      true,
		"applied": []map[string]any{},
	})

	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/optimize-network", nil, nil)
	if w.Code != 200 {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	keys := payloadItemKeys(t, fg.payloads[0])
	if containsString(keys, contracts.HostTCPMSSRepair.Key) {
		t.Fatalf("unknown MTU must not include %s, got %v", contracts.HostTCPMSSRepair.Key, keys)
	}
	if len(keys) != len(contracts.HostNetworkProfile) {
		t.Fatalf("got %d items, want %d", len(keys), len(contracts.HostNetworkProfile))
	}
}

func TestOptimizeGateNetworkOfflineAndUpgradeRequired(t *testing.T) {
	s, admin := newInstalledServer(t)
	offlineID := seedOptimizeGate(t, s, "opt-offline", time.Now().UTC().Add(-2*time.Minute), nil, true)
	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(offlineID)+"/optimize-network", nil, nil)
	if w.Code != 409 {
		t.Fatalf("offline status = %d body = %s", w.Code, w.Body.String())
	}
	if errCode := decode(t, w)["error"].(map[string]any)["code"]; errCode != "gate_offline" {
		t.Fatalf("offline code = %v, want gate_offline", errCode)
	}

	oldID := seedOptimizeGate(t, s, "opt-old", time.Now().UTC(), nil, false)
	w2 := admin.do("POST", "/api/v1/admin/gates/"+itoa(oldID)+"/optimize-network", nil, nil)
	if w2.Code != 409 {
		t.Fatalf("upgrade status = %d body = %s", w2.Code, w2.Body.String())
	}
	if errCode := decode(t, w2)["error"].(map[string]any)["code"]; errCode != "gate_upgrade_required" {
		t.Fatalf("upgrade code = %v, want gate_upgrade_required", errCode)
	}
}

func TestOptimizeGateNetworkNonAdminForbidden(t *testing.T) {
	s, admin := newInstalledServer(t)
	gid := seedOptimizeGate(t, s, "opt-auth", time.Now().UTC(), nil, true)
	created := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "user-opt@example.test", "quota": 1 << 30}, 200)
	pw, _ := created["password"].(string)
	userClient := login(t, s, "user-opt@example.test", pw)

	w := userClient.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/optimize-network", nil, nil)
	if w.Code != 403 {
		t.Fatalf("non-admin status = %d body = %s", w.Code, w.Body.String())
	}
}

func TestOptimizeGateNetworkDryRunDoesNotDispatch(t *testing.T) {
	s, admin := newInstalledServer(t)
	gid := seedOptimizeGate(t, s, "opt-dry", time.Now().UTC(), map[string]any{
		"health": map[string]any{"mtu": 1400},
	}, true)
	fg := startFakeOptimizeGate(t, s, gid, gateaction.StatusDone, "", map[string]any{"ok": true, "applied": []map[string]any{}})

	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/optimize-network?dryRun=true", nil, nil)
	if w.Code != 200 {
		t.Fatalf("dry-run status = %d body = %s", w.Code, w.Body.String())
	}
	body := decode(t, w)
	dr, ok := body["dry_run"].(map[string]any)
	if !ok {
		t.Fatalf("missing dry_run field: %v", body)
	}
	preview, _ := dr["preview"].([]any)
	if len(preview) != len(contracts.HostNetworkProfile)+1 {
		t.Fatalf("dry-run preview len = %d, want %d (%v)", len(preview), len(contracts.HostNetworkProfile)+1, preview)
	}
	if fg.calls.Load() != 0 {
		t.Fatalf("dry-run must not call gate, got %d calls", fg.calls.Load())
	}
	if cnt := s.Store.Ent.GateAction.Query().Where(gateaction.GateIDEQ(gid)).CountX(t.Context()); cnt != 0 {
		t.Fatalf("dry-run must not enqueue GateAction, got %d", cnt)
	}
}

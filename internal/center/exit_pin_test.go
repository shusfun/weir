package center

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

func TestExitPinPolicyValidationAndEnforcement(t *testing.T) {
	s, admin, g1 := setupGate(t)
	ctx := t.Context()
	g2 := pairFakeGate(t, admin)
	if code, body := g2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg", Arch: "amd64"}); code != 200 {
		t.Fatalf("g2 heartbeat = %d %s", code, body)
	}
	probeOK := map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: true, Result: map[string]any{"mode": "proxy", "latency_ms": 8, "exit_ip": "198.51.100.41", "udp": true}}
		},
	}
	g1.serveActions(t, s, probeOK)
	g2.serveActions(t, s, probeOK)

	// 禁止绑定 blackhole、手动传 pending_rebind、或 unrestricted 与 pinned_gate_id 混用。
	mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "blackhole", "pin_mode": "pinned", "pinned_gate_id": int(g1.id)}, 400)
	mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "address": "203.0.113.5", "port": 1080, "pin_mode": "pending_rebind"}, 400)
	mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "address": "203.0.113.5", "port": 1080, "pin_mode": "unrestricted", "pinned_gate_id": int(g1.id)}, 400)

	created := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":           "socks5",
		"remark":         "ISP-Pinned",
		"address":        "203.0.113.5",
		"port":           1080,
		"username":       "u",
		"password":       "p",
		"pin_mode":       "pinned",
		"pinned_gate_id": int(g1.id),
	}, 200)
	eid := int(created["id"].(float64))
	if created["pin_mode"] != "pinned" || int(created["pinned_gate_id"].(float64)) != int(g1.id) || int(created["policy_version"].(float64)) != 1 {
		t.Fatalf("created pinned exit = %v", created)
	}

	// 允许在 g1 上实测、分流、建节点、编译与测 UDP。
	mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/probe", map[string]any{"gate_id": int(g1.id)}, 200)
	rtG1 := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(int(g1.id))+"/routes", map[string]any{"exit_id": eid, "domain": "domain:example.com", "priority": 1}, 200)
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g1.id), "preset": "ss2022", "exit_id": eid, "skip_probe": true}, 200)

	// 禁止从控制中心或非绑定入口 g2 实测，以及在 g2 上分流、建节点、直接应用或编译/UDP 探测。
	res := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/probe", map[string]any{"location": "center"}, 409)
	if res["error"].(map[string]any)["code"] != "exit_pinned_to_other_gate" {
		t.Fatalf("unexpected center probe error = %v", res)
	}
	res = mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/probe", map[string]any{"gate_id": int(g2.id)}, 409)
	if res["error"].(map[string]any)["code"] != "exit_pinned_to_other_gate" {
		t.Fatalf("unexpected error = %v", res)
	}
	res = mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(int(g2.id))+"/routes", map[string]any{"exit_id": eid, "domain": "domain:example.net", "priority": 1}, 409)
	if res["error"].(map[string]any)["code"] != "exit_pinned_to_other_gate" {
		t.Fatalf("unexpected route error = %v", res)
	}
	res = mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g2.id), "preset": "ss2022", "exit_id": eid, "skip_probe": true}, 409)
	if res["error"].(map[string]any)["code"] != "exit_pinned_to_other_gate" {
		t.Fatalf("unexpected node error = %v", res)
	}

	// 用户自建链式代理也不得把已锁定在 g1 的自有出口挂到 g2 的入口节点。
	uNode := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g2.id), "preset": "ss2022", "skip_probe": true}, 200)
	u := s.Store.Ent.User.Create().SetEmail("pin-chain@example.test").SetPasswordHash("x").SetAllowChain(true).SetNodeIds([]int{int(uNode["id"].(float64))}).SaveX(ctx)
	uExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(u.ID).
		SetKind(entexit.KindSocks5).
		SetRemark("User-Pinned").
		SetAddress("203.0.113.6").
		SetPort(1080).
		SetTag("user-pinned-test").
		SetPinMode(entexit.PinModePinned).
		SetPinnedGateID(int(g1.id)).
		SetPinnedGateName("HK-1").
		SetEnabled(true).
		SaveX(ctx)
	res = mustJSON(t, admin, "POST", "/api/v1/admin/users/"+itoa(u.ID)+"/chains", map[string]any{"name": "bad-chain", "entry_node_id": int(uNode["id"].(float64)), "exit_id": uExit.ID, "skip_probe": true}, 409)
	if res["error"].(map[string]any)["code"] != "exit_pinned_to_other_gate" {
		t.Fatalf("unexpected chain error = %v", res)
	}

	// 直接调用底层 apply / compile / UDP 也严格拒绝 g2、放行 g1。
	exRow := s.Store.Ent.Exit.GetX(ctx, eid)
	g2Row := s.Store.Ent.Gate.GetX(ctx, int(g2.id))
	spec, err := s.exitSpec(exRow)
	if err != nil {
		t.Fatal(err)
	}
	if applied := s.applyExitOnGate(ctx, exRow, g2Row, spec, true); applied.Status != "failed" {
		t.Fatalf("apply on g2 = %+v", applied)
	}
	if _, err := s.compileExitForGate(ctx, exRow, int(g2.id)); err == nil {
		t.Fatal("compileExitForGate succeeded on non-pinned gate")
	}
	if _, known := s.exitUDPOnGate(ctx, eid, int(g2.id), map[int]bool{}); known {
		t.Fatal("exitUDPOnGate returned known on non-pinned gate")
	}
	if _, err := s.compileExitForGate(ctx, exRow, int(g1.id)); err != nil {
		t.Fatalf("compileExitForGate on g1 failed: %v", err)
	}

	// 仍被 g1 引用时，不能直接把单源出口切到 g2。
	res = mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "pinned", "pinned_gate_id": int(g2.id)}, 409)
	if res["error"].(map[string]any)["code"] != "exit_in_use_by_other_gates" {
		t.Fatalf("switch while referenced = %v", res)
	}

	// g1 上的 node + route 都用上了该出口；先保持引用完整性即可。
	_ = rtG1
	_ = n1
}

func TestExitPinSwitchClearanceRevokeProbeAndOfflineConfirm(t *testing.T) {
	s, admin, g1 := setupGate(t)
	ctx := t.Context()
	g2 := pairFakeGate(t, admin)
	if code, body := g2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg", Arch: "amd64"}); code != 200 {
		t.Fatalf("g2 heartbeat = %d %s", code, body)
	}

	var mu sync.Mutex
	var probeStarted chan int
	var probeRelease chan struct{}
	handler := map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(a contracts.Action) contracts.ActionResult {
			mu.Lock()
			started, rel := probeStarted, probeRelease
			mu.Unlock()
			if started != nil {
				select {
				case started <- int(a.ID):
				default:
				}
			}
			if rel != nil {
				<-rel
			}
			return contracts.ActionResult{OK: true, Result: map[string]any{"mode": "proxy", "latency_ms": 11, "exit_ip": "198.51.100.77", "udp": true}}
		},
	}
	g1.serveActions(t, s, handler)
	g2.serveActions(t, s, handler)

	// 1. 创建一个不限制出口并在 g1 建立分流规则。
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":     "socks5",
		"remark":   "Static-ISP",
		"address":  "203.0.113.88",
		"port":     1080,
		"username": "u",
		"password": "p",
	}, 200)
	eid := int(ex["id"].(float64))
	rt := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(int(g1.id))+"/routes", map[string]any{"exit_id": eid, "domain": "domain:example.org", "priority": 1}, 200)
	rid := int(rt["id"].(float64))

	// 2. 删除 g1 上最后一条引用后，事务内已写入 exit-revoke 并推进 config_revision。
	mustJSON(t, admin, "DELETE", "/api/v1/admin/gates/"+itoa(int(g1.id))+"/routes/"+itoa(rid), nil, 204)
	revokeCount := s.Store.Ent.Resource.Query().Where(resource.KindEQ(exitRevokeKind), resource.OwnerIDEQ(int(g1.id))).CountX(ctx)
	if revokeCount != 1 {
		t.Fatalf("expected 1 exit-revoke row, got %d", revokeCount)
	}

	// g1 在线但尚未 ACK 新版本 -> 切锁到 g2 必须阻塞。
	res := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "pinned", "pinned_gate_id": int(g2.id)}, 409)
	if res["error"].(map[string]any)["code"] != "exit_switch_waiting_clear" {
		t.Fatalf("expected exit_switch_waiting_clear, got %v", res)
	}
	// g1 上报低于所需版本的 AppliedRevision 仍不足以清理。
	g1Cur := s.Store.Ent.Gate.GetX(ctx, int(g1.id))
	if code, _ := g1.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: g1Cur.ConfigRevision - 1}); code != 200 {
		t.Fatalf("stale ack status = %d", code)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "pinned", "pinned_gate_id": int(g2.id)}, 409)

	// g1 ACK >= ConfigRevision -> 清理 exit-revoke，切锁到 g2 成功且清除 g1 上残余 binding。
	if code, _ := g1.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: g1Cur.ConfigRevision}); code != 200 {
		t.Fatalf("final ack status = %d", code)
	}
	if c := s.Store.Ent.Resource.Query().Where(resource.KindEQ(exitRevokeKind), resource.OwnerIDEQ(int(g1.id))).CountX(ctx); c != 0 {
		t.Fatalf("exit-revoke not cleared after ACK: %d", c)
	}
	switched := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "pinned", "pinned_gate_id": int(g2.id)}, 200)
	if int(switched["policy_version"].(float64)) != 2 {
		t.Fatalf("expected policy_version=2, got %v", switched)
	}
	if n := s.Store.Ent.ExitBinding.Query().Where(exitbinding.ExitIDEQ(eid), exitbinding.GateIDEQ(int(g1.id))).CountX(ctx); n != 0 {
		t.Fatalf("non-target binding on g1 not cleaned: %d", n)
	}

	// 3. 在 g2 上发起一次实测并在 HTTP 请求中途取消；已派发的 GateAction 仍在途且带 exit_id 元数据，切回 g1 必须继续阻塞直到远端探测结束。
	mu.Lock()
	probeStarted = make(chan int, 1)
	probeRelease = make(chan struct{})
	mu.Unlock()

	reqCtx, cancelReq := context.WithCancel(ctx)
	reqErrCh := make(chan int, 1)
	go func() {
		b, _ := json.Marshal(map[string]any{"gate_id": int(g2.id)})
		req := httptest.NewRequest("POST", "https://example.com/api/v1/admin/exits/"+itoa(eid)+"/probe", bytes.NewReader(b)).WithContext(reqCtx)
		req.Header.Set("Content-Type", "application/json")
		if admin.cookie != nil {
			req.AddCookie(admin.cookie)
		}
		w := httptest.NewRecorder()
		admin.router.ServeHTTP(w, req)
		reqErrCh <- w.Code
	}()

	var actID int
	select {
	case actID = <-probeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for chain_probe dispatch")
	}
	cancelReq()
	<-reqErrCh

	actRow := s.Store.Ent.GateAction.GetX(ctx, actID)
	if actRow.Status != gateaction.StatusRunning || int(anyInt64(actRow.Payload["exit_id"])) != eid {
		t.Fatalf("expected running GateAction with exit_id=%d, got status=%s payload=%v", eid, actRow.Status, actRow.Payload)
	}

	// 尽管原 HTTP 请求已取消，但 g2 在线且探测未终态，切锁到 g1 必须继续阻止。
	res = mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "pinned", "pinned_gate_id": int(g1.id)}, 409)
	if res["error"].(map[string]any)["code"] != "exit_switch_waiting_clear" {
		t.Fatalf("expected wait on in-flight cancelled probe, got %v", res)
	}

	// 放行 g2 远端探测并等待 GateAction 落到终态，此时可切回 g1。
	close(probeRelease)
	mu.Lock()
	probeStarted, probeRelease = nil, nil
	mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		a := s.Store.Ent.GateAction.GetX(ctx, actID)
		if a.Status == gateaction.StatusDone || a.Status == gateaction.StatusFailed || a.Status == gateaction.StatusExpired {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "pinned", "pinned_gate_id": int(g1.id)}, 200)

	// 4. Node 切换出口也必须记入 exit-revoke 并在在线 Gate ACK 前阻止切换。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "unrestricted"}, 200)
	nodeG2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g2.id), "preset": "ss2022", "exit_id": eid, "skip_probe": true}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(int(nodeG2["id"].(float64))), map[string]any{"exit": map[string]any{"kind": "freedom"}}, 200)
	res = mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "pinned", "pinned_gate_id": int(g1.id)}, 409)
	if res["error"].(map[string]any)["code"] != "exit_switch_waiting_clear" {
		t.Fatalf("expected wait after node exit switch, got %v", res)
	}
	g2Cur := s.Store.Ent.Gate.GetX(ctx, int(g2.id))
	if code, _ := g2.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: g2Cur.ConfigRevision}); code != 200 {
		t.Fatalf("g2 ack status = %d", code)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "pinned", "pinned_gate_id": int(g1.id)}, 200)

	// 5. 若原 Gate 已离线（无后台心跳刷新）且仍有未确认撤回，默认报 409 exit_pin_confirm_offline，勾选 confirm_offline_switch 后放行。
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "unrestricted"}, 200)
	gOffline := pairFakeGate(t, admin)
	if code, _ := gOffline.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "offline", Arch: "amd64"}); code != 200 {
		t.Fatal("offline gate initial heartbeat failed")
	}
	offRev := s.Store.Ent.Gate.UpdateOneID(int(gOffline.id)).AddConfigRevision(1).SaveX(ctx)
	s.Store.Ent.Resource.Create().SetKind(exitRevokeKind).SetKey(exitRevokeKey(eid, int(gOffline.id))).SetOwnerID(int(gOffline.id)).SetData(map[string]any{"exit_id": eid, "gate_id": int(gOffline.id), "revision": offRev.ConfigRevision}).SaveX(ctx)
	staleAt := nowUTC().Add(-10 * time.Minute)
	s.Store.Ent.Gate.UpdateOneID(int(gOffline.id)).SetLastSeenAt(staleAt).ExecX(ctx)
	if err := s.Store.SetGateObservation(ctx, int(gOffline.id), store.GateObservation{SeenAt: staleAt}); err != nil {
		t.Fatal(err)
	}

	res = mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"pin_mode": "pinned", "pinned_gate_id": int(g1.id)}, 409)
	if res["error"].(map[string]any)["code"] != "exit_pin_confirm_offline" {
		t.Fatalf("expected exit_pin_confirm_offline, got %v", res)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"pin_mode":               "pinned",
		"pinned_gate_id":         int(g1.id),
		"confirm_offline_switch": true,
	}, 200)
}

func TestGateDeletePinnedExitsPendingRebind(t *testing.T) {
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	other := pairFakeGate(t, admin)
	if code, _ := other.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "jp", Arch: "amd64"}); code != 200 {
		t.Fatal("other heartbeat failed")
	}

	created := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":           "socks5",
		"remark":         "Pinned-Keep",
		"address":        "198.51.100.123",
		"port":           1080,
		"username":       "isp-user",
		"password":       "isp-secret",
		"pin_mode":       "pinned",
		"pinned_gate_id": int(fg.id),
	}, 200)
	eid := int(created["id"].(float64))
	expTime := time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second)
	s.Store.Ent.Exit.UpdateOneID(eid).SetExpiresAt(expTime).SetBillingNote("Provider-Note-Private").ExecX(ctx)

	base := "/api/v1/admin/gates/" + itoa(int(fg.id))
	mustJSON(t, admin, "POST", base+"/revoke", map[string]any{}, 200)
	preview := mustJSON(t, admin, "POST", base+"/delete-preview", map[string]any{}, 200)
	impact := preview["impact"].(map[string]any)
	pinnedList, _ := impact["pinned_exits"].([]any)
	if len(pinnedList) != 1 || int(pinnedList[0].(map[string]any)["id"].(float64)) != eid {
		t.Fatalf("pinned_exits = %v", impact)
	}
	mustJSON(t, admin, "DELETE", base, map[string]any{"preview_token": preview["preview_token"], "confirm_name": impact["gate"].(map[string]any)["name"]}, 200)

	// 原出口记录与凭据、到期、财务备注完好保留，只转为 pending_rebind 且自动停用。
	exRow := s.Store.Ent.Exit.GetX(ctx, eid)
	if exRow.PinMode != entexit.PinModePendingRebind || exRow.PinnedGateID != nil || exRow.PinnedGateName != "HK-1" || exRow.Enabled || exRow.PolicyVersion != 2 {
		t.Fatalf("unexpected pending_rebind exit = %+v", exRow)
	}
	if exRow.BillingNote != "Provider-Note-Private" || exRow.ExpiresAt == nil {
		t.Fatalf("billing/expiry lost on gate delete: %+v", exRow)
	}
	plainPass, err := s.reveal(exRow.Password)
	if err != nil || plainPass != "isp-secret" {
		t.Fatalf("password lost: %v %q", err, plainPass)
	}

	view := mustJSON(t, admin, "GET", "/api/v1/admin/exits", nil, 200)
	items := view["items"].([]any)
	if len(items) == 0 {
		t.Fatal("missing exit in list")
	}
	var item map[string]any
	for _, raw := range items {
		m := raw.(map[string]any)
		if int(m["id"].(float64)) == eid {
			item = m
		}
	}
	if item == nil {
		t.Fatalf("exit %d not returned", eid)
	}
	st := item["object_state"].(map[string]any)
	if st["status"] != "warning" || !strings.Contains(st["label"].(string), "待重新绑定") {
		t.Fatalf("object_state = %v", st)
	}

	// pending_rebind 状态下不得直接启用、实测或被使用，必须先重绑或改为 unrestricted。
	res := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"enabled": true}, 409)
	if res["error"].(map[string]any)["code"] != "exit_pending_rebind" {
		t.Fatalf("expected exit_pending_rebind on enable, got %v", res)
	}
	res = mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/probe", map[string]any{"location": "center"}, 409)
	if res["error"].(map[string]any)["code"] != "exit_pending_rebind" {
		t.Fatalf("expected exit_pending_rebind on center probe, got %v", res)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(int(other.id))+"/routes", map[string]any{"exit_id": eid, "domain": "domain:example.com"}, 409)

	// 重绑到 other 并重新启用成功。
	rebound := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"pin_mode":       "pinned",
		"pinned_gate_id": int(other.id),
		"enabled":        true,
	}, 200)
	if rebound["pin_mode"] != "pinned" || int(rebound["pinned_gate_id"].(float64)) != int(other.id) || rebound["enabled"] != true || int(rebound["policy_version"].(float64)) != 3 {
		t.Fatalf("rebound = %v", rebound)
	}
	if _, err := s.Store.Ent.Gate.Get(ctx, int(fg.id)); err == nil || gate.Table == "" {
		t.Fatal("deleted gate still present")
	}
}

func TestExitPinConcurrencyCenterProbeAndOrphanActionReconcile(t *testing.T) {
	s, admin, g1 := setupGate(t)
	ctx := t.Context()
	g2 := pairFakeGate(t, admin)
	if code, body := g2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg", Arch: "amd64"}); code != 200 {
		t.Fatalf("g2 heartbeat = %d %s", code, body)
	}

	created := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":     "socks5",
		"remark":   "Clearance-Test",
		"address":  "198.51.100.140",
		"port":     1080,
		"pin_mode": "unrestricted",
	}, 200)
	eid := int(created["id"].(float64))

	// 1. Concurrent higher revoke revision must survive an older ACK cleanup!
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := recordExitRevokePendingTx(ctx, tx, eid, int(g2.id), 6); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := clearExitRevokeOnAck(ctx, s.Store.Ent, int(g2.id), 5); err != nil {
		t.Fatal(err)
	}
	if rem := s.Store.Ent.Resource.Query().Where(resource.KindEQ(exitRevokeKind), resource.KeyEQ(exitRevokeKey(eid, int(g2.id)))).CountX(ctx); rem != 1 {
		t.Fatalf("expected revision-6 revoke preserved after ack=5, count=%d", rem)
	}
	if err := clearExitRevokeOnAck(ctx, s.Store.Ent, int(g2.id), 6); err != nil {
		t.Fatal(err)
	}
	if rem := s.Store.Ent.Resource.Query().Where(resource.KindEQ(exitRevokeKind), resource.KeyEQ(exitRevokeKey(eid, int(g2.id)))).CountX(ctx); rem != 0 {
		t.Fatalf("expected revision-6 revoke cleared after ack=6, count=%d", rem)
	}

	// 2. Active Center probe blocks pinning even with confirm_offline_switch=true until probe finishes.
	probeCtx, stopProbe, err := beginCenterExitProbe(ctx, s.Store.Lock, s.Store.Ent, eid)
	if err != nil {
		t.Fatal(err)
	}
	if probeCtx == nil {
		t.Fatal("expected non-nil probeCtx")
	}
	res := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"pin_mode":               "pinned",
		"pinned_gate_id":         int(g1.id),
		"confirm_offline_switch": true,
	}, 409)
	if res["error"].(map[string]any)["code"] != "exit_switch_waiting_clear" {
		t.Fatalf("expected exit_switch_waiting_clear during active center probe, got %v", res)
	}
	stopProbe()

	// 3. Expired orphan StatusRunning chain.probe GateAction (missing WorkerTask) is reconciled and unblocks rebinding.
	orphan, err := s.Store.Ent.GateAction.Create().
		SetGateID(int(g2.id)).
		SetKind(contracts.ActionChainProbe).
		SetPayload(map[string]any{"exit_id": eid, "protocol": contracts.AgentProtocol}).
		SetStatus(gateaction.StatusRunning).
		SetExpiresAt(time.Now().Add(-time.Minute)).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res = mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"pin_mode":       "pinned",
		"pinned_gate_id": int(g1.id),
	}, 409)
	if res["error"].(map[string]any)["code"] != "exit_switch_waiting_clear" {
		t.Fatalf("expected orphan running action to block first, got %v", res)
	}
	if err := s.reconcileOrphanRunningActions(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := s.Store.Ent.GateAction.GetX(ctx, orphan.ID); got.Status != gateaction.StatusExpired || got.Error != "orphan_task_missing" {
		t.Fatalf("expected orphan action marked expired, got %+v", got)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"pin_mode":       "pinned",
		"pinned_gate_id": int(g1.id),
	}, 200)
}

func TestCenterProbeCancelsBeforeRegistrationExpiresAndMetadataPatchPreservesPendingRebind(t *testing.T) {
	s, admin, g1 := setupGate(t)
	ctx := t.Context()
	g2 := pairFakeGate(t, admin)
	if code, _ := g2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg", Arch: "amd64"}); code != 200 {
		t.Fatal("g2 heartbeat failed")
	}

	created := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":         "socks5",
		"remark":       "before",
		"address":      "198.51.100.41",
		"port":         1080,
		"username":     "u",
		"password":     "p",
		"billing_note": "keep-note",
		"expires_at":   "2027-06-01",
	}, 200)
	eid := int(created["id"].(float64))

	// 1. [P1 #8] probeCtx deadline is strictly earlier than registration lease expires_at.
	origTTL := exitCenterProbeTTL
	exitCenterProbeTTL = 300 * time.Millisecond
	defer func() { exitCenterProbeTTL = origTTL }()

	probeCtx, stopProbe, err := beginCenterExitProbe(ctx, s.Store.Lock, s.Store.Ent, eid)
	if err != nil {
		t.Fatal(err)
	}
	defer stopProbe()

	select {
	case <-probeCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("expected probeCtx to cancel before lease expires")
	}
	// Immediately upon probeCtx cancellation, registration lease is STILL active so pinning remains blocked.
	res := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"pin_mode":               "pinned",
		"pinned_gate_id":         int(g1.id),
		"confirm_offline_switch": true,
	}, 409)
	if res["error"].(map[string]any)["code"] != "exit_switch_waiting_clear" {
		t.Fatalf("expected registration still blocking immediately on probeCtx expiry, got %v", res)
	}
	stopProbe()
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"pin_mode":       "pinned",
		"pinned_gate_id": int(g2.id),
	}, 200)

	// 2. [P1 #12] Delete g2 so exit becomes pending_rebind & disabled, then verify:
	// - pure metadata PATCH updates remark/billing_note while preserving pending_rebind + disabled + nil pinned_gate_id;
	// - stale full-payload PATCH referencing deleted g2 fails 409 gate_revoked and does not re-enable exit.
	base := "/api/v1/admin/gates/" + itoa(int(g2.id))
	mustJSON(t, admin, "POST", base+"/revoke", map[string]any{}, 200)
	preview := mustJSON(t, admin, "POST", base+"/delete-preview", map[string]any{}, 200)
	impact := preview["impact"].(map[string]any)
	mustJSON(t, admin, "DELETE", base, map[string]any{"preview_token": preview["preview_token"], "confirm_name": impact["gate"].(map[string]any)["name"]}, 200)

	afterDel := s.Store.Ent.Exit.GetX(ctx, eid)
	if afterDel.PinMode != entexit.PinModePendingRebind || afterDel.Enabled || afterDel.PinnedGateID != nil {
		t.Fatalf("expected pending_rebind disabled exit after delete, got %+v", afterDel)
	}

	metaPatched := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"remark":       "still-pending",
		"billing_note": "updated-note",
	}, 200)
	if metaPatched["pin_mode"] != "pending_rebind" || metaPatched["enabled"] != false || metaPatched["pinned_gate_id"] != nil {
		t.Fatalf("pure metadata PATCH clobbered pin state: %v", metaPatched)
	}
	if metaPatched["remark"] != "still-pending" || metaPatched["billing_note"] != "updated-note" {
		t.Fatalf("pure metadata PATCH did not save metadata: %v", metaPatched)
	}
	if afterMeta := s.Store.Ent.Exit.GetX(ctx, eid); afterMeta.PinMode != entexit.PinModePendingRebind || afterMeta.Enabled || afterMeta.PinnedGateID != nil {
		t.Fatalf("DB state corrupted after pure metadata PATCH: %+v", afterMeta)
	}

	stale := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"kind":           "socks5",
		"address":        "198.51.100.41",
		"port":           1080,
		"enabled":        true,
		"pin_mode":       "pinned",
		"pinned_gate_id": int(g2.id),
		"remark":         "stale-overwrite",
	}, 404)
	if stale["error"].(map[string]any)["code"] != "gate_not_found" {
		t.Fatalf("expected 404 gate_not_found on stale deleted pinned_gate_id PATCH, got %v", stale)
	}
	staleEnable := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"kind":    "socks5",
		"address": "198.51.100.41",
		"port":    1080,
		"enabled": true,
		"remark":  "stale-enable",
	}, 409)
	if staleEnable["error"].(map[string]any)["code"] != "exit_pending_rebind" {
		t.Fatalf("expected 409 exit_pending_rebind on stale re-enable PATCH, got %v", staleEnable)
	}
	if finalRow := s.Store.Ent.Exit.GetX(ctx, eid); finalRow.PinMode != entexit.PinModePendingRebind || finalRow.Enabled || finalRow.PinnedGateID != nil || finalRow.Remark != "still-pending" {
		t.Fatalf("stale PATCH must not mutate pending_rebind exit, got %+v", finalRow)
	}
}

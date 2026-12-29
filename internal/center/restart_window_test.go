package center

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/credential"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

func enableRestartWindow(t *testing.T, s *Server, threshold *int) {
	t.Helper()
	if err := s.saveRestartWindowSettings(context.Background(), restartWindowSettings{
		Enabled:        true,
		MaxWaitMinutes: defaultRestartWindowMaxWait,
		Threshold:      threshold,
	}); err != nil {
		t.Fatal(err)
	}
}

func activeConnLight(t *testing.T, conns map[string]*int) contracts.Heartbeat {
	t.Helper()
	full := contracts.Heartbeat{Protocol: 2, Full: true, Version: "test", Arch: "amd64", Hostname: "host"}
	digest, err := contracts.HeartbeatDigest(full)
	if err != nil {
		t.Fatal(err)
	}
	return contracts.Heartbeat{Protocol: 2, Digest: digest, ActiveConnections: conns}
}

func TestClassifyGateChange(t *testing.T) {
	now := time.Date(2026, 12, 28, 6, 0, 0, 0, time.UTC)
	expiredAt := now.Add(-time.Hour)
	base := contracts.GateConfig{
		Revision: 1,
		Version:  "v1",
		Inbounds: []contracts.Inbound{{ID: 1, Tag: "in-1", Kernel: "sing-box", Protocol: "vless", Port: 443}},
		Credentials: []contracts.Credential{
			{ID: 1, InboundID: 1, StatsKey: "u1-n1", UserKey: "u1", UUID: "uuid-1"},
			{ID: 2, InboundID: 1, StatsKey: "internal-1", UserKey: "sys", Password: "p-internal", Internal: true},
			{ID: 3, InboundID: 1, StatsKey: "expired-1", UserKey: "u3", UUID: "uuid-exp", ExpiresAt: &expiredAt},
		},
	}

	// 只增删凭据/元数据字段 → users_only
	usersOnly := base
	usersOnly.Revision = 2
	usersOnly.TraceID = "trace-2"
	usersOnly.Version = "v2"
	usersOnly.ExecutionSeq = 9
	usersOnly.Budgets = map[string]contracts.GateBudget{"u1": {Allocated: 100}}
	usersOnly.Credentials = append(append([]contracts.Credential(nil), base.Credentials...),
		contracts.Credential{ID: 4, InboundID: 1, StatsKey: "u2-n1", UserKey: "u2", UUID: "uuid-2"})
	if got := classifyGateChangeAt(base, usersOnly, now); got != gateChangeUsersOnly {
		t.Fatalf("users_only case got %q", got)
	}

	// 只改端口（活跃凭据不变）→ restart
	portChanged := base
	portChanged.Revision = 2
	portChanged.Inbounds = []contracts.Inbound{{ID: 1, Tag: "in-1", Kernel: "sing-box", Protocol: "vless", Port: 8443}}
	if got := classifyGateChangeAt(base, portChanged, now); got != gateChangeRestart {
		t.Fatalf("restart port change got %q", got)
	}

	// 内部凭据/已过期凭据消失 + 改端口 → 仍为 restart
	dropNonActive := portChanged
	dropNonActive.Credentials = []contracts.Credential{
		{ID: 1, InboundID: 1, StatsKey: "u1-n1", UserKey: "u1", UUID: "uuid-1"},
	}
	if got := classifyGateChangeAt(base, dropNonActive, now); got != gateChangeRestart {
		t.Fatalf("dropping internal/expired cred with port change got %q, want restart", got)
	}

	// 改端口同时撤权 → security
	portAndRevoke := portChanged
	portAndRevoke.Credentials = []contracts.Credential{
		{ID: 1, InboundID: 1, StatsKey: "u1-n1", UserKey: "u1", UUID: "uuid-1", Revoke: "disabled"},
	}
	if got := classifyGateChangeAt(base, portAndRevoke, now); got != gateChangeSecurity {
		t.Fatalf("port + revoke got %q, want security", got)
	}

	// 改端口同时删活跃凭据 → security
	portAndDelete := portChanged
	portAndDelete.Credentials = nil
	if got := classifyGateChangeAt(base, portAndDelete, now); got != gateChangeSecurity {
		t.Fatalf("port + delete cred got %q, want security", got)
	}

	// 改端口同时轮换活跃凭据密钥 → security
	portAndRotate := portChanged
	portAndRotate.Credentials = []contracts.Credential{
		{ID: 1, InboundID: 1, StatsKey: "u1-n1", UserKey: "u1", UUID: "uuid-rotated"},
	}
	if got := classifyGateChangeAt(base, portAndRotate, now); got != gateChangeSecurity {
		t.Fatalf("port + rotate secret got %q, want security", got)
	}
}

func TestRestartWindowSettingsAndValidation(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	path := "/api/v1/admin/gates/restart-window"

	if d := defaultRestartWindowSettings(); !d.Enabled || d.MaxWaitMinutes != 30 || d.Threshold != nil {
		t.Fatalf("unexpected defaultRestartWindowSettings(): %+v", d)
	}
	if _, err := s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(gateRestartWindowKey)).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	def := mustJSON(t, admin, "GET", path, nil, 200)
	if def["enabled"] != true || def["max_wait_minutes"] != float64(30) || def["threshold"] != nil {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	// 非管理员 403
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "rw-user@example.test", "password": "Passw0rd"}, 200)
	user := login(t, s, "rw-user@example.test", "Passw0rd")
	mustJSON(t, user, "GET", path, nil, 403)
	mustJSON(t, user, "PUT", path, map[string]any{"enabled": false, "max_wait_minutes": 10, "threshold": nil}, 403)

	// 越界 / 未知字段 400
	for _, body := range []map[string]any{
		{"enabled": true, "max_wait_minutes": 0, "threshold": nil},
		{"enabled": true, "max_wait_minutes": 241, "threshold": nil},
		{"enabled": true, "max_wait_minutes": 30, "threshold": -1},
		{"enabled": true, "max_wait_minutes": 30, "threshold": 100001},
		{"enabled": true, "max_wait_minutes": 30, "threshold": nil, "extra": 1},
	} {
		mustJSON(t, admin, "PUT", path, body, 400)
	}

	// threshold = 0 是合法显式阈值，不能被吞成 null
	saved := mustJSON(t, admin, "PUT", path, map[string]any{"enabled": true, "max_wait_minutes": 45, "threshold": 0}, 200)
	if saved["max_wait_minutes"] != float64(45) || saved["threshold"] != float64(0) {
		t.Fatalf("saved zero threshold = %+v", saved)
	}
	reloaded := mustJSON(t, admin, "GET", path, nil, 200)
	if reloaded["threshold"] != float64(0) {
		t.Fatalf("reloaded zero threshold = %+v", reloaded)
	}

	// threshold = null 切回自动最低水位
	mustJSON(t, admin, "PUT", path, map[string]any{"enabled": true, "max_wait_minutes": 30, "threshold": nil}, 200)
	reloaded = mustJSON(t, admin, "GET", path, nil, 200)
	if reloaded["threshold"] != nil {
		t.Fatalf("reloaded auto threshold = %+v, want nil", reloaded)
	}
}

func seedRestartWindowGate(t *testing.T, s *Server, gid int) (*nodeFixture, int) {
	t.Helper()
	ctx := t.Context()
	seedGateNodeKernel(t, s, gid)
	u := s.Store.Ent.User.Create().SetEmail("rw-cred@example.test").SetPasswordHash("unused").SaveX(ctx)
	directExit := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(gid), entexit.TagEQ("direct")).OnlyX(ctx)
	n := s.Store.Ent.Node.Create().
		SetGateID(gid).
		SetExitID(directExit.ID).
		SetName("rw-node").
		SetKernel("sing-box").
		SetProtocol("shadowsocks").
		SetPort(24443).
		SetEnabled(true).
		SaveX(ctx)
	cred := s.Store.Ent.Credential.Create().
		SetNodeID(n.ID).
		SetUserID(u.ID).
		SetStatsKey("rw-stats-key").
		SetUUID("secret-uuid-plaintext-check").
		SetPassword("secret-pass-plaintext-check").
		SaveX(ctx)
	return &nodeFixture{nodeID: n.ID, userID: u.ID}, cred.ID
}

type nodeFixture struct {
	nodeID int
	userID int
}

func seedGateNodeKernel(t *testing.T, s *Server, gid int) {
	t.Helper()
	ctx := t.Context()
	if _, err := s.kernelCache().Put("sing-box", "1.12.4", "amd64", []byte("sing-box-binary")); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Tasks.SetCapabilities(ctx, gid, contracts.CapabilityDocument{
		Protocol:       2,
		Version:        "test",
		Arch:           "amd64",
		Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionLiveStart: 1},
		ConfigFeatures: map[string]int{contracts.ConfigDomainObservation: 1},
	}); err != nil {
		t.Fatal(err)
	}
	_ = s.Store.Ent.Gate.UpdateOneID(gid).SetArch("amd64").SetPublicHost("203.0.113.10").Exec(ctx)
}

func TestDeliverableRevisionScenarios(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, credID := seedRestartWindowGate(t, s, gid)

	// 无下发记录 → 立即放行
	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	t0 := time.Date(2026, 12, 28, 6, 0, 0, 0, time.UTC)
	if rev, hold, err := s.deliverableRevisionAt(ctx, cur, t0); err != nil || hold != nil || rev != cur.ConfigRevision {
		t.Fatalf("no delivered record: rev=%d hold=%+v err=%v", rev, hold, err)
	}

	// 记录首次下发快照，验证不存储明文凭据
	cfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatalf("compile initial config: %v", err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg); err != nil {
		t.Fatalf("record delivered: %v", err)
	}
	rawProj, ok, err := s.Store.KV.Get(ctx, deliveredConfigKey(gid))
	if err != nil || !ok {
		t.Fatalf("delivered projection missing: ok=%v err=%v", ok, err)
	}
	if strings.Contains(rawProj, "secret-uuid-plaintext-check") || strings.Contains(rawProj, "secret-pass-plaintext-check") {
		t.Fatalf("plaintext credential leaked into KV: %s", rawProj)
	}

	// 记录近 1 小时活跃连接数：最低 5，当前 20
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(5)}, t0.Add(-20*time.Minute))
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(20)}, t0.Add(-time.Minute))

	// 改端口触发 restart 变更
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24444).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0)
	if err != nil || hold == nil || gotRev != cfg.Revision {
		t.Fatalf("expected hold at rev %d, got rev=%d hold=%+v err=%v", cfg.Revision, gotRev, hold, err)
	}
	origSince, origDeadline := hold.Since, hold.Deadline
	if origDeadline.Sub(origSince) != 30*time.Minute {
		t.Fatalf("unexpected deadline delta: %v", origDeadline.Sub(origSince))
	}

	// hold 期间再次推进 restart 版本 → 沿用原 since/deadline，不重置等待
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24445).ExecX(ctx)
	rev3, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	gotRev, hold, err = s.deliverableRevisionAt(ctx, cur, t0.Add(5*time.Minute))
	if err != nil || hold == nil || gotRev != cfg.Revision || hold.Revision != rev3 {
		t.Fatalf("expected updated hold for rev %d, got rev=%d hold=%+v err=%v", rev3, gotRev, hold, err)
	}
	if !hold.Since.Equal(origSince) || !hold.Deadline.Equal(origDeadline) {
		t.Fatalf("hold window reset: got (%v, %v), want (%v, %v)", hold.Since, hold.Deadline, origSince, origDeadline)
	}

	// 活跃连接未知（某内核 nil）→ 不误判为 0，继续 hold
	s.recordActiveConnections(gid, map[string]*int{"sing-box": nil}, t0.Add(10*time.Minute))
	if gotRev, hold, err = s.deliverableRevisionAt(ctx, cur, t0.Add(10*time.Minute)); err != nil || hold == nil || gotRev != cfg.Revision {
		t.Fatalf("unknown active conns should keep holding: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}

	// 超过 deadline → 放行并清 hold
	if gotRev, hold, err = s.deliverableRevisionAt(ctx, cur, origDeadline); err != nil || hold != nil || gotRev != rev3 {
		t.Fatalf("deadline should release: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
	if _, hasHold, _ := s.loadRestartHold(ctx, gid); hasHold {
		t.Fatal("hold not cleared after deadline release")
	}
	_ = rev2

	// 更新已下发基线到 rev3，测试「连接数降到阈值以下放行」
	cfg3, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg3); err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24446).ExecX(ctx)
	rev4, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	t1 := t0.Add(40 * time.Minute)
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(4)}, t1.Add(-20*time.Minute))
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(15)}, t1)
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t1); err != nil || hold == nil || gotRev != rev3 {
		t.Fatalf("above threshold should hold: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(4)}, t1.Add(time.Minute))
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t1.Add(time.Minute)); err != nil || hold != nil || gotRev != rev4 {
		t.Fatalf("at threshold should release: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}

	// 更新已下发基线到 rev4，测试「hold 期间追加 security 变更 → 立即放行」
	cfg4, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg4); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(5 * time.Minute)
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(30)}, t2)
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24447).ExecX(ctx)
	if _, err := s.bumpGate(ctx, gid); err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if _, hold, err := s.deliverableRevisionAt(ctx, cur, t2); err != nil || hold == nil {
		t.Fatalf("expected hold before security change: hold=%+v err=%v", hold, err)
	}
	// 删除凭据 → security，立即放行
	s.Store.Ent.Credential.DeleteOneID(credID).ExecX(ctx)
	rev5, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t2.Add(time.Second)); err != nil || hold != nil || gotRev != rev5 {
		t.Fatalf("security change must bypass hold: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}

	// security 审计 source 白名单 → 立即放行
	cfg5, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg5); err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24448).ExecX(ctx)
	rev6, err := s.bumpGate(WithRevisionCause(ctx, "defense.auto.apply", 0), gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t2.Add(2*time.Second)); err != nil || hold != nil || gotRev != rev6 {
		t.Fatalf("defense source must bypass hold: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}

	// 功能关闭 → 立即放行并清 hold
	cfg6, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg6); err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24449).ExecX(ctx)
	rev7, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if _, hold, err := s.deliverableRevisionAt(ctx, cur, t2.Add(3*time.Second)); err != nil || hold == nil {
		t.Fatalf("expected hold before disabling: hold=%+v err=%v", hold, err)
	}
	if err := s.saveRestartWindowSettings(ctx, restartWindowSettings{Enabled: false, MaxWaitMinutes: 30}); err != nil {
		t.Fatal(err)
	}
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t2.Add(4*time.Second)); err != nil || hold != nil || gotRev != rev7 {
		t.Fatalf("disabled setting must bypass hold: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
	if _, hasHold, _ := s.loadRestartHold(ctx, gid); hasHold {
		t.Fatal("hold not cleared when feature disabled")
	}
	_ = credential.FieldID
	_ = node.FieldID
}

func TestWorkerChannelRestartWindowAndApplyNow(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)

	// 注册非管理员用户用于 403 断言
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "rw-op@example.test", "password": "Passw0rd"}, 200)
	user := login(t, s, "rw-op@example.test", "Passw0rd")

	// 无 hold 时 apply-now 返回 409 restart_window_not_pending
	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/restart-window/apply-now", nil, nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "restart_window_not_pending") {
		t.Fatalf("apply-now without hold: %d %s", w.Code, w.Body.String())
	}

	// 清掉 pairFakeGate 空白配对轮询留下的基线，以验证首次业务配置下发写入 gate-delivered-config:<id>
	_ = s.Store.KV.Del(ctx, deliveredConfigKey(gid))
	if _, err := s.bumpGate(ctx, gid); err != nil {
		t.Fatal(err)
	}
	caps := contracts.CapabilityDocument{
		Protocol:       2,
		Version:        "test",
		Arch:           "amd64",
		Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionLiveStart: 1},
		ConfigFeatures: map[string]int{contracts.ConfigDomainObservation: 1},
	}
	code, body := g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, Capabilities: &caps, Resources: contracts.WorkerResources{Concurrency: 1}})
	if code != 200 {
		t.Fatalf("initial poll: %d %s", code, body)
	}
	var first contracts.AgentPollReply
	if json.Unmarshal(body, &first) != nil || first.Config == nil {
		t.Fatalf("initial config missing: %s", body)
	}
	baseRev := first.Config.Revision
	if code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: baseRev}); code != 200 {
		t.Fatalf("initial state ack: %d %s", code, body)
	}
	rawProj, ok, err := s.Store.KV.Get(ctx, deliveredConfigKey(gid))
	if err != nil || !ok || strings.Contains(rawProj, "secret-uuid-plaintext-check") {
		t.Fatalf("delivered projection invalid: ok=%v err=%v raw=%s", ok, err, rawProj)
	}

	// 发送完整心跳与轻量心跳（带活跃连接数）
	full := contracts.Heartbeat{Protocol: 2, Full: true, Version: "test", Arch: "amd64", Hostname: "host"}
	full.Digest, _ = contracts.HeartbeatDigest(full)
	if code, body = g.call("POST", "/api/v1/agent/heartbeat/v2", full); code != 200 {
		t.Fatalf("full heartbeat: %d %s", code, body)
	}
	// 非法活跃连接数应返回 400
	neg := -1
	if code, _ = g.call("POST", "/api/v1/agent/heartbeat/v2", activeConnLight(t, map[string]*int{"sing-box": &neg})); code != 400 {
		t.Fatalf("negative active connection accepted: %d", code)
	}
	if code, _ = g.call("POST", "/api/v1/agent/heartbeat/v2", activeConnLight(t, map[string]*int{"unknown": intPtr(1)})); code != 400 {
		t.Fatalf("unknown engine accepted: %d", code)
	}
	// 设置显式阈值 5，然后上报当前 25（高于阈值）
	mustJSON(t, admin, "PUT", "/api/v1/admin/gates/restart-window", map[string]any{"enabled": true, "max_wait_minutes": 30, "threshold": 5}, 200)
	if code, body = g.call("POST", "/api/v1/agent/heartbeat/v2", activeConnLight(t, map[string]*int{"sing-box": intPtr(25)})); code != 200 {
		t.Fatalf("active conn heartbeat: %d %s", code, body)
	}

	// 改端口触发 restart 变更
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24555).ExecX(ctx)
	targetRev, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}

	// 心跳应返回旧版本 baseRev
	code, body = g.call("POST", "/api/v1/agent/heartbeat/v2", activeConnLight(t, map[string]*int{"sing-box": intPtr(25)}))
	var hbReply contracts.HeartbeatReply
	if code != 200 || json.Unmarshal(body, &hbReply) != nil || hbReply.ConfigRevision != baseRev {
		t.Fatalf("heartbeat during hold should return %d, got %d %s", baseRev, code, body)
	}

	// gateView 的 state 仍为 pending，restart_window 包含完整字段
	view := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid), nil, 200)
	if view["state"] != "pending" {
		t.Fatalf("state = %v, want pending", view["state"])
	}
	rw, ok := view["restart_window"].(map[string]any)
	if !ok || rw["revision"] != float64(targetRev) || rw["reason"] != restartHoldReason ||
		rw["active_connections"] != float64(25) || rw["threshold"] != float64(5) ||
		rw["since"] == "" || rw["eta"] == "" {
		t.Fatalf("unexpected restart_window view: %+v", view["restart_window"])
	}

	// hold 中轮询：入队一个任务让 poll 立即返回，确认 reply.Config == nil 且任务正常下发
	if _, err := s.enqueueAction(ctx, gid, contracts.ActionLiveStart, map[string]any{"seconds": 10}, time.Minute); err != nil {
		t.Fatal(err)
	}
	code, body = g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, ConfigRevision: baseRev, Resources: contracts.WorkerResources{Concurrency: 1}})
	var heldReply contracts.AgentPollReply
	if code != 200 || json.Unmarshal(body, &heldReply) != nil {
		t.Fatalf("held poll: %d %s", code, body)
	}
	if heldReply.Config != nil {
		t.Fatalf("held poll must not deliver full config, got %+v", heldReply.Config)
	}
	if len(heldReply.Tasks) != 1 {
		t.Fatalf("held poll should still deliver tasks, got %d", len(heldReply.Tasks))
	}

	// hold 中 ExecutionOnly 不受阻，仍带旧 Revision
	if err := s.publishExecution(ctx, gid); err != nil {
		t.Fatal(err)
	}
	code, body = g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, ConfigRevision: baseRev, Resources: contracts.WorkerResources{Concurrency: 1}})
	var execReply contracts.AgentPollReply
	if code != 200 || json.Unmarshal(body, &execReply) != nil || execReply.Config == nil || !execReply.Config.ExecutionOnly || execReply.Config.Revision != baseRev {
		t.Fatalf("execution-only during hold failed: %d %s", code, body)
	}

	// hold 中 CertOnly 不受阻，仍带旧 Revision
	if err := s.Store.KV.Set(ctx, certPushKey(gid), "1", 0); err != nil {
		t.Fatal(err)
	}
	code, body = g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, ConfigRevision: baseRev, ExecutionSeq: execReply.Config.ExecutionSeq, Resources: contracts.WorkerResources{Concurrency: 1}})
	var certReply contracts.AgentPollReply
	if code != 200 || json.Unmarshal(body, &certReply) != nil || certReply.Config == nil || !certReply.Config.CertOnly || certReply.Config.Revision != baseRev {
		t.Fatalf("cert-only during hold failed: %d %s", code, body)
	}
	_ = s.Store.KV.Del(ctx, certPushKey(gid))

	// apply-now：非管理员 403
	mustJSON(t, user, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/restart-window/apply-now", nil, 403)

	// apply-now：管理员 200，写审计，下一次轮询立即下发新配置
	mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/restart-window/apply-now", nil, 200)
	if n := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("gate.restart_window.apply_now"), audit.TargetEQ(itoa(gid))).CountX(ctx); n != 1 {
		t.Fatalf("apply_now audit count = %d, want 1", n)
	}
	code, body = g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, ConfigRevision: baseRev, ExecutionSeq: execReply.Config.ExecutionSeq, Resources: contracts.WorkerResources{Concurrency: 1}})
	var releasedReply contracts.AgentPollReply
	if code != 200 || json.Unmarshal(body, &releasedReply) != nil || releasedReply.Config == nil || releasedReply.Config.Revision != targetRev {
		t.Fatalf("poll after apply-now should deliver rev %d, got %d %s", targetRev, code, body)
	}
	if code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: targetRev}); code != 200 {
		t.Fatalf("targetRev state ack: %d %s", code, body)
	}
	if _, hasHold, _ := s.loadRestartHold(ctx, gid); hasHold {
		t.Fatal("hold not cleared after delivery")
	}
	if _, hasAllow, _ := s.loadRestartAllowRevision(ctx, gid); hasAllow {
		t.Fatal("allow key not cleared after delivery")
	}
}

func TestRestartWindowGateViewNullObservations(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)
	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	cfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg); err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24666).ExecX(ctx)
	if _, err := s.bumpGate(ctx, gid); err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if _, hold, err := s.deliverableRevisionAt(ctx, cur, time.Now().UTC()); err != nil || hold == nil {
		t.Fatalf("expected hold: %+v %v", hold, err)
	}

	view := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid), nil, 200)
	rw, ok := view["restart_window"].(map[string]any)
	if !ok {
		t.Fatalf("restart_window missing: %+v", view["restart_window"])
	}
	if v, exists := rw["active_connections"]; !exists || v != nil {
		t.Fatalf("active_connections must be JSON null, got exists=%v val=%v", exists, v)
	}
	if v, exists := rw["threshold"]; !exists || v != nil {
		t.Fatalf("threshold must be JSON null, got exists=%v val=%v", exists, v)
	}
}

func TestRestartWindowAuditLabelRegistered(t *testing.T) {
	if got := auditActionLabel("gate.restart_window.apply_now"); got != "立即生效待重启变更" {
		t.Fatalf("apply_now label = %q", got)
	}
	if got := auditActionLabel("gate.restart_window.settings"); got != "修改重启等待窗口设置" {
		t.Fatalf("settings label = %q", got)
	}
}

type rwCountingKV struct {
	store.KV
	total     int
	mgetCalls int
	mgetKeys  [][]string
	byKey     map[string]int
	sets      map[string]int
	dels      map[string]int
}

func newRWCountingKV(base store.KV) *rwCountingKV {
	return &rwCountingKV{KV: base, byKey: map[string]int{}, sets: map[string]int{}, dels: map[string]int{}}
}

func (c *rwCountingKV) reset() {
	c.total = 0
	c.mgetCalls = 0
	c.mgetKeys = nil
	c.byKey = map[string]int{}
	c.sets = map[string]int{}
	c.dels = map[string]int{}
}

func (c *rwCountingKV) MGet(ctx context.Context, keys ...string) (map[string]string, error) {
	c.mgetCalls++
	c.mgetKeys = append(c.mgetKeys, append([]string(nil), keys...))
	c.total++
	for _, k := range keys {
		c.byKey[k]++
	}
	return c.KV.MGet(ctx, keys...)
}

func (c *rwCountingKV) record(op, key string) {
	c.total++
	c.byKey[key]++
	if op == "set" {
		c.sets[key]++
	} else if op == "del" {
		c.dels[key]++
	}
}

func (c *rwCountingKV) rwPrefixCalls() int {
	n := 0
	for k, v := range c.byKey {
		if strings.HasPrefix(k, gateDeliveredConfigKeyPrefix) || strings.HasPrefix(k, gateRestartHoldKeyPrefix) || strings.HasPrefix(k, gateRestartAllowKeyPrefix) {
			n += v
		}
	}
	return n
}

func (c *rwCountingKV) Get(ctx context.Context, key string) (string, bool, error) {
	c.record("get", key)
	return c.KV.Get(ctx, key)
}

func (c *rwCountingKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	c.record("set", key)
	return c.KV.Set(ctx, key, value, ttl)
}

func (c *rwCountingKV) Del(ctx context.Context, keys ...string) error {
	for _, k := range keys {
		c.record("del", k)
	}
	return c.KV.Del(ctx, keys...)
}

func TestRestartWindowIdleReleasesImmediately(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)
	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	cfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg); err != nil {
		t.Fatal(err)
	}

	// 场景 1：没有历史桶、无 hold，但当前连接数明确为 0 → 立即放行，不写 hold。
	t0 := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24701).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(0)}, t0)
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0)
	if err != nil || hold != nil || gotRev != rev2 {
		t.Fatalf("idle active=0 should release immediately: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
	if _, hasHold, _ := s.loadRestartHold(ctx, gid); hasHold {
		t.Fatal("idle release must not leave a hold record")
	}

	// 场景 2：已有 hold（连接数 10 > 阈值 1）后连接数降到 0 → 立即放行并清 hold。
	cfg2, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg2); err != nil {
		t.Fatal(err)
	}
	threshold := 1
	if err := s.saveRestartWindowSettings(ctx, restartWindowSettings{Enabled: true, MaxWaitMinutes: 30, Threshold: &threshold}); err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24702).ExecX(ctx)
	rev3, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(10)}, t0.Add(time.Minute))
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if _, hold, err := s.deliverableRevisionAt(ctx, cur, t0.Add(time.Minute)); err != nil || hold == nil {
		t.Fatalf("expected hold before going idle: hold=%+v err=%v", hold, err)
	}
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(0)}, t0.Add(2*time.Minute))
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0.Add(2*time.Minute)); err != nil || hold != nil || gotRev != rev3 {
		t.Fatalf("existing hold should release when active=0: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
	if _, hasHold, _ := s.loadRestartHold(ctx, gid); hasHold {
		t.Fatal("hold not cleared after idle release")
	}
}

func TestRestartWindowZeroKVWhenNoPendingRevision(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()

	// 先完成一次完整心跳，让后续轻量心跳走正常快路径。
	full := contracts.Heartbeat{Protocol: 2, Full: true, Version: "test", Arch: "amd64", Hostname: "host"}
	full.Digest, _ = contracts.HeartbeatDigest(full)
	if code, body := g.call("POST", "/api/v1/agent/heartbeat/v2", full); code != 200 {
		t.Fatalf("full heartbeat: %d %s", code, body)
	}

	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	s.Store.Ent.Gate.UpdateOneID(gid).SetAppliedRevision(cur.ConfigRevision).ExecX(ctx)
	cur = s.Store.Ent.Gate.GetX(ctx, gid)

	origKV := s.Store.KV
	ckv := newRWCountingKV(origKV)
	s.Store.KV = ckv
	defer func() { s.Store.KV = origKV }()

	rev, hold, err := s.deliverableRevisionAt(ctx, cur, time.Now().UTC())
	if err != nil || hold != nil || rev != cur.ConfigRevision {
		t.Fatalf("fast path returned rev=%d hold=%+v err=%v", rev, hold, err)
	}
	if ckv.total != 0 {
		t.Fatalf("deliverableRevisionAt touched KV %d times on fast path: %+v", ckv.total, ckv.byKey)
	}

	ckv.reset()
	if code, body := g.call("POST", "/api/v1/agent/heartbeat/v2", activeConnLight(t, map[string]*int{"sing-box": intPtr(5)})); code != 200 {
		t.Fatalf("light heartbeat: %d %s", code, body)
	}
	if n := ckv.rwPrefixCalls(); n != 0 {
		t.Fatalf("heartbeat without pending revision touched restart-window KV %d times: %+v", n, ckv.byKey)
	}
}

func TestRestartWindowHoldReusesClassificationWithoutRecompile(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, credID := seedRestartWindowGate(t, s, gid)

	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	cfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(5)}, t0.Add(-20*time.Minute))
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(20)}, t0)
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24710).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)

	// 第一次判定：编译分类并写入 hold（含 kind 与中文 reason）。
	gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0)
	if err != nil || hold == nil || gotRev != cfg.Revision {
		t.Fatalf("expected hold at rev %d, got rev=%d hold=%+v err=%v", cfg.Revision, gotRev, hold, err)
	}
	if hold.Kind != gateChangeRestart || hold.Reason != restartHoldReason {
		t.Fatalf("unexpected hold fields: %+v", hold)
	}

	// 不推进 ConfigRevision，直接删掉凭据：如果再次调用 compileGateConfig 会变成 security 并立即放行。
	s.Store.Ent.Credential.DeleteOneID(credID).ExecX(ctx)

	origKV := s.Store.KV
	ckv := newRWCountingKV(origKV)
	s.Store.KV = ckv
	defer func() { s.Store.KV = origKV }()

	for i := 1; i <= 3; i++ {
		r, h, dErr := s.deliverableRevisionAt(ctx, cur, t0.Add(time.Duration(i)*time.Minute))
		if dErr != nil || h == nil || r != cfg.Revision {
			t.Fatalf("iter %d recompiled or released unexpectedly: rev=%d hold=%+v err=%v", i, r, h, dErr)
		}
	}
	if ckv.sets[restartHoldKey(gid)] != 0 {
		t.Fatalf("hold KV rewritten unnecessarily during same-revision heartbeats: %+v", ckv.sets)
	}

	// 推进 ConfigRevision 后才重新编译分类，此时识别到凭据被删 → security 立即放行。
	rev3, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if rev3 <= rev2 {
		t.Fatalf("expected rev3 > rev2, got %d <= %d", rev3, rev2)
	}
	gotRev, hold, err = s.deliverableRevisionAt(ctx, cur, t0.Add(4*time.Minute))
	if err != nil || hold != nil || gotRev != rev3 {
		t.Fatalf("new revision should recompile and bypass hold as security: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
}

func TestClassifyBlankBaselineAllowsNewInbounds(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	blank := contracts.GateConfig{Revision: 1, Version: "v1"}
	withInbound := contracts.GateConfig{
		Revision: 2,
		Version:  "v1",
		Inbounds: []contracts.Inbound{{ID: 1, Tag: "in-1", Kernel: "sing-box", Protocol: "vless", Port: 443}},
	}
	if got := classifyGateChangeAt(blank, withInbound, now); got != gateChangeUsersOnly {
		t.Fatalf("blank baseline + new inbound got %q, want %q", got, gateChangeUsersOnly)
	}

	// 负向：已有入站后再新增第二个入站或改端口，仍须判定为 restart。
	withSecondInbound := withInbound
	withSecondInbound.Revision = 3
	withSecondInbound.Inbounds = append(append([]contracts.Inbound(nil), withInbound.Inbounds...),
		contracts.Inbound{ID: 2, Tag: "in-2", Kernel: "sing-box", Protocol: "vless", Port: 8443})
	if got := classifyGateChangeAt(withInbound, withSecondInbound, now); got != gateChangeRestart {
		t.Fatalf("non-blank baseline + new inbound got %q, want %q", got, gateChangeRestart)
	}
}

func TestRestartWindowFixtureDefaultDisabledAndOptIn(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)

	def := mustJSON(t, admin, "GET", "/api/v1/admin/gates/restart-window", nil, 200)
	if def["enabled"] != false {
		t.Fatalf("fixture default enabled = %v, want false", def["enabled"])
	}

	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	cfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg); err != nil {
		t.Fatal(err)
	}

	// 夹具默认关闭时，即使未上报活跃连接数，需重启变更也立即下发。
	t0 := time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC)
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24801).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0); err != nil || hold != nil || gotRev != rev2 {
		t.Fatalf("fixture default disabled should release immediately: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}

	// 显式开启后，同样未上报活跃连接数的需重启变更必须被挂起。
	cfg2, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg2); err != nil {
		t.Fatal(err)
	}
	enableRestartWindow(t, s, nil)
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24802).ExecX(ctx)
	rev3, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0)
	if err != nil || hold == nil || gotRev != rev2 || hold.Revision != rev3 {
		t.Fatalf("enabled restart window must hold rev %d at %d: rev=%d hold=%+v err=%v", rev3, rev2, gotRev, hold, err)
	}
}

func setGateDomainObservation(t *testing.T, s *Server, gid int, enabled bool) {
	t.Helper()
	caps := contracts.CapabilityDocument{
		Protocol: 2,
		Version:  "test",
		Arch:     "amd64",
		Tasks:    map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionLiveStart: 1},
	}
	if enabled {
		caps.ConfigFeatures = map[string]int{contracts.ConfigDomainObservation: 1}
	}
	if err := s.Store.Tasks.SetCapabilities(t.Context(), gid, caps); err != nil {
		t.Fatal(err)
	}
}

func TestRestartWindowNoObserverReleasesImmediately(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)
	setGateDomainObservation(t, s, gid, false)

	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	cfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Observers) != 0 {
		t.Fatalf("expected no observers without capability, got %+v", cfg.Observers)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg); err != nil {
		t.Fatal(err)
	}
	// 先模拟上一版曾留下 hold，再变更需重启配置 → 应立即放行并清 hold。
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	if err := s.saveRestartHold(ctx, gid, restartHold{
		Revision: cur.ConfigRevision,
		Since:    t0.Add(-time.Minute),
		Deadline: t0.Add(29 * time.Minute),
		Kind:     gateChangeRestart,
		Reason:   restartHoldReason,
	}); err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24901).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0)
	if err != nil || hold != nil || gotRev != rev2 {
		t.Fatalf("no-observer gate should release immediately: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
	if _, hasHold, err := s.loadRestartHold(ctx, gid); err != nil || hasHold {
		t.Fatalf("no-observer release must clear hold: hasHold=%v err=%v", hasHold, err)
	}
}

func TestRestartWindowObserverUnknownWaitsUntilDeadline(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)
	setGateDomainObservation(t, s, gid, true)

	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	cfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Observers) == 0 {
		t.Fatal("expected observers when ConfigDomainObservation capability is declared")
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC)
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24902).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0)
	if err != nil || hold == nil || gotRev != cfg.Revision {
		t.Fatalf("observable gate with unknown conns must hold: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
	if gotRev, hold2, err := s.deliverableRevisionAt(ctx, cur, hold.Deadline.Add(-time.Second)); err != nil || hold2 == nil || gotRev != cfg.Revision {
		t.Fatalf("before deadline must keep holding: rev=%d hold=%+v err=%v", gotRev, hold2, err)
	}
	if gotRev, hold3, err := s.deliverableRevisionAt(ctx, cur, hold.Deadline); err != nil || hold3 != nil || gotRev != rev2 {
		t.Fatalf("at deadline must release: rev=%d hold=%+v err=%v", gotRev, hold3, err)
	}
}

func TestRestartWindowBaselineConfirmedOnlyAfterApply(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)
	setGateDomainObservation(t, s, gid, true)

	_ = s.Store.KV.Del(ctx, deliveredConfigKey(gid))
	_ = s.Store.KV.Del(ctx, deliveredPendingKey(gid))
	if _, err := s.bumpGate(ctx, gid); err != nil {
		t.Fatal(err)
	}
	caps := contracts.CapabilityDocument{
		Protocol:       2,
		Version:        "test",
		Arch:           "amd64",
		Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionLiveStart: 1},
		ConfigFeatures: map[string]int{contracts.ConfigDomainObservation: 1},
	}
	code, body := g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, Capabilities: &caps, Resources: contracts.WorkerResources{Concurrency: 1}})
	if code != 200 {
		t.Fatalf("initial poll: %d %s", code, body)
	}
	var first contracts.AgentPollReply
	if err := json.Unmarshal(body, &first); err != nil || first.Config == nil {
		t.Fatalf("initial config missing: %v %s", err, body)
	}
	baseRev := first.Config.Revision

	// 下发后未收到回执：正式基线不应存在，pending 应存在。
	if _, ok, err := s.Store.KV.Get(ctx, deliveredConfigKey(gid)); err != nil || ok {
		t.Fatalf("delivered baseline written before agent/state ack: ok=%v err=%v", ok, err)
	}
	rawPending, ok, err := s.Store.KV.Get(ctx, deliveredPendingKey(gid))
	if err != nil || !ok || rawPending == "" {
		t.Fatalf("pending delivery missing after poll: ok=%v err=%v", ok, err)
	}

	// Gate 回执 AppliedRevision = baseRev → 基线提升、pending 删除。
	if code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: baseRev}); code != 200 {
		t.Fatalf("agent/state ack baseRev: %d %s", code, body)
	}
	proj, hasBase, err := s.loadDeliveredProjection(ctx, gid)
	if err != nil || !hasBase || proj.Revision != baseRev {
		t.Fatalf("baseline not promoted after ack: proj=%+v ok=%v err=%v", proj, hasBase, err)
	}
	if _, ok, _ := s.Store.KV.Get(ctx, deliveredPendingKey(gid)); ok {
		t.Fatal("pending key not deleted after ack")
	}

	// 制造 hold + apply-now，下发 rev2 后未回执前：基线仍为 baseRev，allow 仍在。
	threshold := 5
	if err := s.saveRestartWindowSettings(ctx, restartWindowSettings{Enabled: true, MaxWaitMinutes: 30, Threshold: &threshold}); err != nil {
		t.Fatal(err)
	}
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(20)}, time.Now().UTC())
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24911).ExecX(ctx)
	targetRev, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	if _, hold, err := s.deliverableRevisionAt(ctx, cur, time.Now().UTC()); err != nil || hold == nil {
		t.Fatalf("expected hold before apply-now: hold=%+v err=%v", hold, err)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/restart-window/apply-now", nil, 200)
	code, body = g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, ConfigRevision: baseRev, Resources: contracts.WorkerResources{Concurrency: 1}})
	var second contracts.AgentPollReply
	if code != 200 || json.Unmarshal(body, &second) != nil || second.Config == nil || second.Config.Revision != targetRev {
		t.Fatalf("poll rev2: %d %s", code, body)
	}
	if proj, ok, err := s.loadDeliveredProjection(ctx, gid); err != nil || !ok || proj.Revision != baseRev {
		t.Fatalf("baseline moved before ack: proj=%+v ok=%v err=%v", proj, ok, err)
	}
	if _, hasAllow, _ := s.loadRestartAllowRevision(ctx, gid); !hasAllow {
		t.Fatal("allow cleared before ack")
	}

	// Gate 回执 AppliedRevision = targetRev → 基线前移到 targetRev，hold/allow/pending 全部清空。
	if code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: targetRev}); code != 200 {
		t.Fatalf("agent/state ack targetRev: %d %s", code, body)
	}
	if proj, ok, err := s.loadDeliveredProjection(ctx, gid); err != nil || !ok || proj.Revision != targetRev {
		t.Fatalf("baseline not promoted to targetRev: proj=%+v ok=%v err=%v", proj, ok, err)
	}
	if _, ok, _ := s.Store.KV.Get(ctx, deliveredPendingKey(gid)); ok {
		t.Fatal("pending key not cleared after targetRev ack")
	}
	if _, hasHold, _ := s.loadRestartHold(ctx, gid); hasHold {
		t.Fatal("hold not cleared after targetRev ack")
	}
	if _, hasAllow, _ := s.loadRestartAllowRevision(ctx, gid); hasAllow {
		t.Fatal("allow not cleared after targetRev ack")
	}
}

func TestRestartWindowBaselineKeptOnGateRollback(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)
	setGateDomainObservation(t, s, gid, true)

	_ = s.Store.KV.Del(ctx, deliveredConfigKey(gid))
	_ = s.Store.KV.Del(ctx, deliveredPendingKey(gid))
	if _, err := s.bumpGate(ctx, gid); err != nil {
		t.Fatal(err)
	}
	code, body := g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, Resources: contracts.WorkerResources{Concurrency: 1}})
	var first contracts.AgentPollReply
	if code != 200 || json.Unmarshal(body, &first) != nil || first.Config == nil {
		t.Fatalf("initial poll: %d %s", code, body)
	}
	baseRev := first.Config.Revision
	if code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: baseRev}); code != 200 {
		t.Fatalf("initial ack: %d %s", code, body)
	}

	threshold := 5
	if err := s.saveRestartWindowSettings(ctx, restartWindowSettings{Enabled: true, MaxWaitMinutes: 30, Threshold: &threshold}); err != nil {
		t.Fatal(err)
	}
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(25)}, time.Now().UTC())
	// 改端口为 24921 触发 rev2，经 apply-now 下发后 Gate 回执应用失败/回滚。
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24921).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	if _, hold, err := s.deliverableRevisionAt(ctx, cur, time.Now().UTC()); err != nil || hold == nil {
		t.Fatalf("expected hold for rev2: hold=%+v err=%v", hold, err)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/restart-window/apply-now", nil, 200)
	code, body = g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, ConfigRevision: baseRev, Resources: contracts.WorkerResources{Concurrency: 1}})
	var second contracts.AgentPollReply
	if code != 200 || json.Unmarshal(body, &second) != nil || second.Config == nil || second.Config.Revision != rev2 {
		t.Fatalf("poll rev2: %d %s", code, body)
	}
	if code, body = g.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: baseRev,
		FailedRevision:  rev2,
		Error:           "simulated apply failure",
	}); code != 200 {
		t.Fatalf("rollback state report: %d %s", code, body)
	}
	// 基线不得前移，allow 不清，pending 保留。
	proj, ok, err := s.loadDeliveredProjection(ctx, gid)
	if err != nil || !ok || proj.Revision != baseRev {
		t.Fatalf("baseline moved on gate rollback: proj=%+v ok=%v err=%v", proj, ok, err)
	}
	if _, hasAllow, _ := s.loadRestartAllowRevision(ctx, gid); !hasAllow {
		t.Fatal("allow cleared on gate rollback")
	}
	// 把端口改回旧基线 24443 并推进到 rev3（> allowRev rev2）：若按旧基线分类，shape 一致 → users_only 立即放行；
	// 若错用 rev2 作基线，会误判为 restart 并继续 hold。
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(24443).ExecX(ctx)
	rev3, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, time.Now().UTC()); err != nil || hold != nil || gotRev != rev3 {
		t.Fatalf("revert to old baseline should classify as users_only and release: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
}

func TestRestartWindowListUsesSingleMGet(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g1 := pairFakeGate(t, admin)
	g2 := pairFakeGate(t, admin)
	g3 := pairFakeGate(t, admin)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	for _, gid := range []int{int(g1.id), int(g2.id)} {
		s.Store.Ent.Gate.UpdateOneID(gid).SetConfigRevision(5).SetAppliedRevision(3).ExecX(ctx)
		if err := s.saveRestartHold(ctx, gid, restartHold{
			Revision: 5,
			Since:    now,
			Deadline: now.Add(30 * time.Minute),
			Kind:     gateChangeRestart,
			Reason:   restartHoldReason,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// g3 已生效，不应进入 MGet keys。
	cur3 := s.Store.Ent.Gate.GetX(ctx, int(g3.id))
	s.Store.Ent.Gate.UpdateOneID(int(g3.id)).SetAppliedRevision(cur3.ConfigRevision).ExecX(ctx)

	origKV := s.Store.KV
	ckv := newRWCountingKV(origKV)
	s.Store.KV = ckv
	defer func() { s.Store.KV = origKV }()

	resp := mustJSON(t, admin, "GET", "/api/v1/admin/gates", nil, 200)
	items, ok := resp["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("expected 3 gates, got %+v", resp["items"])
	}
	if ckv.mgetCalls != 1 {
		t.Fatalf("mgetCalls = %d, want 1", ckv.mgetCalls)
	}
	for k, n := range ckv.byKey {
		if strings.HasPrefix(k, gateRestartHoldKeyPrefix) && n != 1 {
			t.Fatalf("hold key %s fetched %d times, want 1", k, n)
		}
	}
	if len(ckv.mgetKeys) != 1 || len(ckv.mgetKeys[0]) != 2 {
		t.Fatalf("unexpected MGet keys: %+v", ckv.mgetKeys)
	}
	byID := map[int]map[string]any{}
	for _, raw := range items {
		m := raw.(map[string]any)
		byID[int(m["id"].(float64))] = m
	}
	for _, gid := range []int{int(g1.id), int(g2.id)} {
		if byID[gid]["restart_window"] == nil {
			t.Fatalf("gate %d missing restart_window in list", gid)
		}
	}
	if byID[int(g3.id)]["restart_window"] != nil {
		t.Fatalf("applied gate %d should have nil restart_window, got %+v", int(g3.id), byID[int(g3.id)]["restart_window"])
	}
}

func TestRestartWindowForgetGateState(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()

	keys := []string{
		deliveredConfigKey(gid),
		deliveredPendingKey(gid),
		restartHoldKey(gid),
		restartAllowKey(gid),
	}
	for _, k := range keys {
		if err := s.Store.KV.Set(ctx, k, `{"revision":1}`, 0); err != nil {
			t.Fatal(err)
		}
	}
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(3)}, time.Now().UTC())
	s.restartWindows().setClassified(gid, 1, gateChangeRestart, true)
	s.restartWindows().setHold(gid, true)

	base := "/api/v1/admin/gates/" + itoa(gid)
	preview := mustJSON(t, admin, "POST", base+"/delete-preview", map[string]any{}, 200)
	p := preview["impact"].(map[string]any)
	confirm := map[string]any{"preview_token": preview["preview_token"], "confirm_name": p["gate"].(map[string]any)["name"]}
	mustJSON(t, admin, "DELETE", base, confirm, 200)

	for _, k := range keys {
		if _, ok, err := s.Store.KV.Get(ctx, k); err != nil || ok {
			t.Fatalf("KV key %s still present after gate delete: ok=%v err=%v", k, ok, err)
		}
	}
	st := s.restartWindows()
	st.mu.Lock()
	_, hasGate := st.gates[gid]
	_, hasClass := st.classified[gid]
	_, hasHold := st.held[gid]
	st.mu.Unlock()
	if hasGate || hasClass || hasHold {
		t.Fatalf("in-memory maps not cleared after gate delete: gates=%v classified=%v held=%v", hasGate, hasClass, hasHold)
	}
}

func TestRestartWindowLateAckKeepsNewerPending(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)
	setGateDomainObservation(t, s, gid, true)

	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	baseCfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	baseRev := baseCfg.Revision
	if err := s.recordDeliveredConfig(ctx, gid, baseCfg); err != nil {
		t.Fatal(err)
	}
	// 先推进到 rev5 并记录为 Gate 已确认版本之前的一个中间版本。
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(25005).ExecX(ctx)
	rev5, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	// 再推进到 rev6，下发 rev6（pending=rev6）并保存 rev6 的 hold。
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(25006).ExecX(ctx)
	rev6, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	cfg6, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordPendingDelivery(ctx, gid, cfg6); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 28, 13, 0, 0, 0, time.UTC)
	origDeadline := t0.Add(30 * time.Minute)
	if err := s.saveRestartHold(ctx, gid, restartHold{
		Revision:   rev6,
		Since:      t0,
		Deadline:   origDeadline,
		Kind:       gateChangeRestart,
		Reason:     restartHoldReason,
		Observable: true,
	}); err != nil {
		t.Fatal(err)
	}

	// 收到迟到的 rev5 回执（当前 Gate.AppliedRevision 仍 < rev5，因此会进入 confirmDeliveredConfig）。
	if code, body := g.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: rev5}); code != 200 {
		t.Fatalf("late rev5 ack: %d %s", code, body)
	}
	rawPending, ok, err := s.Store.KV.Get(ctx, deliveredPendingKey(gid))
	if err != nil || !ok || rawPending == "" {
		t.Fatalf("rev6 pending missing after late rev5 ack: ok=%v err=%v", ok, err)
	}
	var pendingProj gateDeliveredProjection
	if err := json.Unmarshal([]byte(rawPending), &pendingProj); err != nil || pendingProj.Revision != rev6 {
		t.Fatalf("pending revision = %d (err=%v), want %d", pendingProj.Revision, err, rev6)
	}
	hold, hasHold, err := s.loadRestartHold(ctx, gid)
	if err != nil || !hasHold || hold == nil || hold.Revision != rev6 || !hold.Deadline.Equal(origDeadline) {
		t.Fatalf("rev6 hold altered by late rev5 ack: hasHold=%v hold=%+v err=%v", hasHold, hold, err)
	}
	baseProj, hasBase, err := s.loadDeliveredProjection(ctx, gid)
	if err != nil || !hasBase || baseProj.Revision != baseRev {
		t.Fatalf("baseline moved by late rev5 ack: hasBase=%v proj=%+v err=%v (want rev %d)", hasBase, baseProj, err, baseRev)
	}

	// 已有 AppliedRevision=rev5 后再收到更旧的 baseRev 回执（stale=true），不得调用 confirmDeliveredConfig 动 rev6/allow。
	if err := s.saveRestartAllowRevision(ctx, gid, baseRev); err != nil {
		t.Fatal(err)
	}
	if code, body := g.call("POST", "/api/v1/agent/state", contracts.GateState{AppliedRevision: baseRev}); code != 200 {
		t.Fatalf("stale baseRev ack: %d %s", code, body)
	}
	if allowRev, hasAllow, err := s.loadRestartAllowRevision(ctx, gid); err != nil || !hasAllow || allowRev != baseRev {
		t.Fatalf("stale ack cleared allow key: hasAllow=%v allowRev=%d err=%v", hasAllow, allowRev, err)
	}
}

func TestRestartWindowConcurrentAckAndDelivery(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	seedRestartWindowGate(t, s, gid)

	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	cfgBase, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	rev5 := cfgBase.Revision + 1
	rev6 := cfgBase.Revision + 2
	cfg5 := cfgBase
	cfg5.Revision = rev5
	cfg6 := cfgBase
	cfg6.Revision = rev6
	if err := s.recordDeliveredConfig(ctx, gid, cfgBase); err != nil {
		t.Fatal(err)
	}

	for round := 0; round < 50; round++ {
		if err := s.recordPendingDelivery(ctx, gid, cfg5); err != nil {
			t.Fatalf("round %d seed pending rev5: %v", round, err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		var errDeliv, errAck error
		go func() {
			defer wg.Done()
			<-start
			errDeliv = s.recordPendingDelivery(ctx, gid, cfg6)
		}()
		go func() {
			defer wg.Done()
			<-start
			errAck = s.confirmDeliveredConfig(ctx, gid, rev5)
		}()
		close(start)
		wg.Wait()
		if errDeliv != nil {
			t.Fatalf("round %d recordPendingDelivery(rev6): %v", round, errDeliv)
		}
		if errAck != nil {
			t.Fatalf("round %d confirmDeliveredConfig(rev5): %v", round, errAck)
		}
		rawPending, hasPending, err := s.Store.KV.Get(ctx, deliveredPendingKey(gid))
		if err != nil {
			t.Fatalf("round %d read pending: %v", round, err)
		}
		if hasPending && rawPending != "" {
			var p gateDeliveredProjection
			if err := json.Unmarshal([]byte(rawPending), &p); err != nil {
				t.Fatalf("round %d unmarshal pending: %v", round, err)
			}
			if p.Revision != rev6 {
				t.Fatalf("round %d pending rev = %d, want %d", round, p.Revision, rev6)
			}
		} else {
			baseProj, hasBase, err := s.loadDeliveredProjection(ctx, gid)
			if err != nil || !hasBase || baseProj.Revision < rev6 {
				t.Fatalf("round %d pending vanished without rev>=%d baseline: hasBase=%v base=%+v err=%v", round, rev6, hasBase, baseProj, err)
			}
		}
	}
}

func TestRestartWindowShortHistoryDoesNotRelease(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	// 使用 120 分钟上限，保证 60 分钟处验证的是历史最低水位放行而非 deadline 放行。
	if err := s.saveRestartWindowSettings(context.Background(), restartWindowSettings{Enabled: true, MaxWaitMinutes: 120, Threshold: nil}); err != nil {
		t.Fatal(err)
	}
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)
	setGateDomainObservation(t, s, gid, true)

	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	cfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC)
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(5)}, t0)
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(25101).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	// 仅有 1 个分钟桶（历史不足 60 分钟）：阈值未知，不应立即放行。
	gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0)
	if err != nil || hold == nil || gotRev != cfg.Revision {
		t.Fatalf("short history released prematurely: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
	// 59 分钟时仍历史不足。
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(5)}, t0.Add(59*time.Minute))
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0.Add(59*time.Minute)); err != nil || hold == nil || gotRev != cfg.Revision {
		t.Fatalf("59m history released prematurely: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
	// 推进到 60 分钟后历史完整，当前值 <= 最低水位（5）→ 放行。
	s.recordActiveConnections(gid, map[string]*int{"sing-box": intPtr(5)}, t0.Add(60*time.Minute))
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0.Add(60*time.Minute)); err != nil || hold != nil || gotRev != rev2 {
		t.Fatalf("60m history at min threshold should release: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
}

func TestRestartWindowObservableFromAppliedConfig(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)

	// 场景 1：基线配置无观测器，待下发配置有观测器 → 按已生效配置判断，立即放行。
	setGateDomainObservation(t, s, gid, false)
	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	baseCfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if len(baseCfg.Observers) != 0 {
		t.Fatalf("expected baseline without observers, got %+v", baseCfg.Observers)
	}
	if err := s.recordDeliveredConfig(ctx, gid, baseCfg); err != nil {
		t.Fatal(err)
	}
	setGateDomainObservation(t, s, gid, true)
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(25201).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	t0 := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0); err != nil || hold != nil || gotRev != rev2 {
		t.Fatalf("baseline without observer must release immediately even when next config has observer: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}

	// 场景 2：基线配置有观测器，待下发配置无观测器 → 按已生效配置判断，继续等待。
	obsCfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if len(obsCfg.Observers) == 0 {
		t.Fatal("expected observable baseline config")
	}
	if err := s.recordDeliveredConfig(ctx, gid, obsCfg); err != nil {
		t.Fatal(err)
	}
	setGateDomainObservation(t, s, gid, false)
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(25202).ExecX(ctx)
	if _, err := s.bumpGate(ctx, gid); err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0.Add(time.Minute)); err != nil || hold == nil || gotRev != obsCfg.Revision {
		t.Fatalf("baseline with observer must hold even when next config has no observer: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
}

func TestHasSecurityRevisionSourceParsing(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()

	// 先直接验证 auditInt64 支持全部合法数值类型并拒绝非法类型/非整数。
	for _, tc := range []struct {
		name string
		val  any
		want int64
		ok   bool
	}{
		{name: "float64_int", val: float64(7), want: 7, ok: true},
		{name: "float64_frac", val: float64(7.5), ok: false},
		{name: "float64_nan", val: math.NaN(), ok: false},
		{name: "float64_inf", val: math.Inf(1), ok: false},
		{name: "float64_overflow", val: float64(math.MaxInt64), ok: false},
		{name: "int", val: int(8), want: 8, ok: true},
		{name: "int64", val: int64(9), want: 9, ok: true},
		{name: "json_number", val: json.Number("10"), want: 10, ok: true},
		{name: "json_number_frac", val: json.Number("10.5"), ok: false},
		{name: "string_dec", val: "11", want: 11, ok: true},
		{name: "string_non_numeric", val: "abc", ok: false},
		{name: "nil", val: nil, ok: false},
		{name: "bool", val: true, ok: false},
	} {
		got, ok := auditInt64(tc.val)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("auditInt64(%s: %#v) = (%d, %v), want (%d, %v)", tc.name, tc.val, got, ok, tc.want, tc.ok)
		}
	}

	// 非数字 new_revision（"abc" / nil / true）：必须保守返回 true 并带 security_source_unparsed 原因。
	for _, tc := range []struct {
		name string
		val  any
	}{
		{name: "string_non_numeric", val: "abc"},
		{name: "nil", val: nil},
		{name: "bool", val: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.Store.Ent.Audit.Delete().Where(audit.ActionEQ("config.revision"), audit.TargetEQ("gate:"+itoa(gid))).ExecX(ctx)
			s.Store.Ent.Audit.Create().
				SetAction("config.revision").
				SetTarget("gate:" + itoa(gid)).
				SetResult("ok").
				SetDetail(map[string]any{"new_revision": tc.val, "source": "node.update"}).
				SaveX(ctx)
			got, reason, err := s.hasSecurityRevisionSource(ctx, gid, 1, 10)
			if err != nil {
				t.Fatalf("hasSecurityRevisionSource err: %v", err)
			}
			if !got || reason != securitySourceUnparsedReason {
				t.Fatalf("unparsed new_revision=%#v got (%v, %q), want (true, %q)", tc.val, got, reason, securitySourceUnparsedReason)
			}
		})
	}

	// float64 / int / int64 / json.Number / 十进制字符串 经审计查询都能识别安全来源。
	for _, tc := range []struct {
		name string
		val  any
	}{
		{name: "float64", val: float64(5)},
		{name: "int", val: int(5)},
		{name: "int64", val: int64(5)},
		{name: "json_number", val: json.Number("5")},
		{name: "string", val: "5"},
	} {
		t.Run("valid_"+tc.name, func(t *testing.T) {
			s.Store.Ent.Audit.Delete().Where(audit.ActionEQ("config.revision"), audit.TargetEQ("gate:"+itoa(gid))).ExecX(ctx)
			s.Store.Ent.Audit.Create().
				SetAction("config.revision").
				SetTarget("gate:" + itoa(gid)).
				SetResult("ok").
				SetDetail(map[string]any{"new_revision": tc.val, "source": "defense.auto.apply"}).
				SaveX(ctx)
			got, reason, err := s.hasSecurityRevisionSource(ctx, gid, 1, 10)
			if err != nil || !got || reason != securitySourceReason {
				t.Fatalf("%s new_revision security source: got=(%v, %q) err=%v, want (true, %q)", tc.name, got, reason, err, securitySourceReason)
			}
		})
	}
}

func TestHasSecurityRevisionSourceWindowExceeded(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()

	// 造 51 条普通来源审计且 rev 都在 deliveredRev(1) 之后。
	for i := 2; i <= 52; i++ {
		s.Store.Ent.Audit.Create().
			SetAction("config.revision").
			SetTarget("gate:" + itoa(gid)).
			SetResult("ok").
			SetDetail(map[string]any{"new_revision": i, "source": "node.update"}).
			SaveX(ctx)
	}
	got, reason, err := s.hasSecurityRevisionSource(ctx, gid, 1, 60)
	if err != nil {
		t.Fatalf("hasSecurityRevisionSource err: %v", err)
	}
	if !got || reason != securitySourceWindowExceededReason {
		t.Fatalf("window exceeded (>50 rows after deliveredRev) got (%v, %q), want (true, %q)", got, reason, securitySourceWindowExceededReason)
	}
}

func TestRestartWindowShrinkMaxWaitShortensHold(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	enableRestartWindow(t, s, nil)
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	ctx := context.Background()
	fix, _ := seedRestartWindowGate(t, s, gid)
	setGateDomainObservation(t, s, gid, true)

	cur := s.Store.Ent.Gate.GetX(ctx, gid)
	cfg, err := s.compileGateConfig(ctx, cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.recordDeliveredConfig(ctx, gid, cfg); err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.UpdateOneID(fix.nodeID).SetPort(25301).ExecX(ctx)
	rev2, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	cur = s.Store.Ent.Gate.GetX(ctx, gid)
	t0 := time.Now().UTC().Truncate(time.Second)
	gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0)
	if err != nil || hold == nil || gotRev != cfg.Revision {
		t.Fatalf("expected hold under 30m setting: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}

	// 将 max_wait_minutes 从 30 分钟缩短为 5 分钟。
	if err := s.saveRestartWindowSettings(ctx, restartWindowSettings{Enabled: true, MaxWaitMinutes: 5, Threshold: nil}); err != nil {
		t.Fatal(err)
	}
	// 视图 eta 应为 since + 5 分钟。
	views := s.restartWindowViews(ctx, []*ent.Gate{cur})
	v := views[gid]
	if v == nil {
		t.Fatal("missing restart_window view")
	}
	wantETA := t0.Add(5 * time.Minute).UTC().Format(time.RFC3339)
	if v.ETA != wantETA {
		t.Fatalf("view eta = %s, want %s", v.ETA, wantETA)
	}
	// 6 分钟时应立即放行。
	if gotRev, hold, err := s.deliverableRevisionAt(ctx, cur, t0.Add(6*time.Minute)); err != nil || hold != nil || gotRev != rev2 {
		t.Fatalf("hold should release at 6m after shrinking max_wait to 5m: rev=%d hold=%+v err=%v", gotRev, hold, err)
	}
}

func TestRestartWindowLongGapResetsHistory(t *testing.T) {
	s := &Server{}
	const gid = 1
	t0 := time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC)

	// 1. t0 起每分钟记一个有效样本，记满 61 分钟 → minLastHour 非 nil。
	for i := 0; i <= 60; i++ {
		n := 5
		at := t0.Add(time.Duration(i) * time.Minute)
		s.recordActiveConnections(gid, map[string]*int{"sing-box": &n}, at)
	}
	if _, minLastHour := s.activeConnSnapshot(gid, t0.Add(60*time.Minute)); minLastHour == nil || *minLastHour != 5 {
		t.Fatalf("after 61 samples minLastHour = %v, want 5", optIntValue(minLastHour))
	}

	// 2. 断采 3 小时（所有历史桶过期），在 t0+4h 记 1 个有效样本 → minLastHour 为 nil。
	t1 := t0.Add(4 * time.Hour)
	firstAfterGap := 25
	s.recordActiveConnections(gid, map[string]*int{"sing-box": &firstAfterGap}, t1)
	if cur, minLastHour := s.activeConnSnapshot(gid, t1); cur == nil || *cur != firstAfterGap || minLastHour != nil {
		t.Fatalf("right after long gap got (current=%v, minLastHour=%v), want (%d, unknown)", optIntValue(cur), optIntValue(minLastHour), firstAfterGap)
	}

	// 3. 从 t0+4h 起每分钟继续记到满 60 分钟 → 59 分钟仍为 nil，60 分钟非 nil 且等于这段时间的最小值。
	const wantMin = 12
	for i := 1; i <= 59; i++ {
		n := 20
		if i == 30 {
			n = wantMin
		}
		at := t1.Add(time.Duration(i) * time.Minute)
		s.recordActiveConnections(gid, map[string]*int{"sing-box": &n}, at)
	}
	if _, minLastHour := s.activeConnSnapshot(gid, t1.Add(59*time.Minute)); minLastHour != nil {
		t.Fatalf("59m after long gap minLastHour = %v, want unknown", optIntValue(minLastHour))
	}
	last := 20
	s.recordActiveConnections(gid, map[string]*int{"sing-box": &last}, t1.Add(60*time.Minute))
	if _, minLastHour := s.activeConnSnapshot(gid, t1.Add(60*time.Minute)); minLastHour == nil || *minLastHour != wantMin {
		t.Fatalf("60m after long gap minLastHour = %v, want %d", optIntValue(minLastHour), wantMin)
	}
}

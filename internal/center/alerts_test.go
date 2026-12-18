package center

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/gate"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAlertDeliveryThresholdCooldownRecoveryAndSanitizedPayload(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx, now := t.Context(), time.Now().UTC()
	gid := int(g.id)
	var mu sync.Mutex
	var messages []string
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		messages = append(messages, request.Text)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer sink.Close()
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{
		"enabled": true, "bot_token": "fixture", "chat_id": "7", "api_base": sink.URL,
	}, 200)
	cfg := mustJSON(t, admin, "GET", "/api/v1/admin/settings/alert-rules", nil, 200)
	keys := cfg["rules"].(map[string]any)
	if len(keys) != len(alertRegistry) || len(keys) != 15 || cfg["revision"] != nil {
		t.Fatal("unexpected rules contract", cfg)
	}
	for _, kind := range []string{"gate_offline", "gate_traffic", "user_quota", "user_expiry", "source_expiry", "source_failed", "gate_expiry", "exit_expiry", "cert_expiry", "cert_failed", "task_failed", "ai_down", "update_failed", "security_tighten", "traffic_leak"} {
		if _, ok := keys[kind].(map[string]any); !ok {
			t.Fatalf("missing alert rule %s", kind)
		}
	}
	if cfg["vps_traffic_warn_percent"] != float64(80) || cfg["vps_traffic_crit_percent"] != float64(95) || cfg["traffic_leak_threshold_mib"] != float64(defaultTrafficLeakThresholdMiB) || cfg["recovery_notify"] != true {
		t.Fatal(cfg)
	}
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/alert-rules", map[string]any{
		"vps_traffic_warn_percent": 95, "vps_traffic_crit_percent": 80,
	}, 422)
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/alert-rules", map[string]any{
		"rules": map[string]any{"unknown": map[string]bool{"bell": true}},
	}, 422)

	secret := "https://example.test/sub?token=never-send"
	c := s.Store.Ent.Certificate.Create().SetName(secret).SetDomain("example.test").SetSource(certificate.SourceUpload).
		SetCertPem("cert").SetKeyPem("fixture-key").SetNotAfter(now.Add(-time.Hour)).SaveX(ctx)
	self := s.Store.Ent.Certificate.Create().SetName("自签名").SetDomain("self.example.test").SetSource(certificate.SourceSelfSigned).
		SetCertPem("cert").SetKeyPem("fixture-key").SetNotAfter(now.AddDate(1, 0, 0)).SaveX(ctx)
	source := s.Store.Ent.SubSource.Create().SetName("机场示例").SetURL(secret).SetLastError(secret).SetEnabled(true).SaveX(ctx)
	s.tasks.note("worker-leases", errors.New("recover worker leases"))
	s.tasks.mu.Lock()
	s.tasks.failing["worker-leases"] = taskFailure{msg: secret, since: now.Add(-2 * time.Minute)}
	s.tasks.mu.Unlock()
	s.Store.Ent.Resource.Create().SetKind(gateTrafficConfigKind).SetKey(itoa(gid)).
		SetData(toMap(gateTrafficSettings{Quota: 1000, Mode: "sum", ResetDay: 1})).ExecX(ctx)
	start, next := networkPeriod(now, 1)
	usage := gateNetworkUsage{Start: start, Next: next, ObservedAt: now, TotalRX: 800}
	meter := s.Store.Ent.Resource.Create().SetKind(gateTrafficKind).SetKey(itoa(gid)).SetData(toMap(usage)).SaveX(ctx)

	check := func(at time.Time, count int) {
		t.Helper()
		if err := s.CheckAlerts(ctx, at); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(messages) != count {
			t.Fatalf("messages (%d): %q", len(messages), messages)
		}
		for _, message := range messages {
			if strings.Contains(message, secret) || strings.Contains(message, "fixture-key") || strings.Contains(message, "AI 服务") {
				t.Fatalf("unexpected message: %s", message)
			}
		}
	}
	check(now, 5)
	check(now.Add(time.Minute), 5)
	items := mustJSON(t, admin, "GET", "/api/v1/admin/alerts", nil, 200)["items"].([]any)
	if len(items) != 5 || certView(self)["degraded"] != true || certView(c)["degraded"] != false {
		t.Fatalf("registry or certificate degradation: %v", items)
	}
	usage.TotalRX = 950
	s.Store.Ent.Resource.UpdateOneID(meter.ID).SetData(toMap(usage)).ExecX(ctx)
	check(now.Add(2*time.Minute), 6)
	reminderAt := now.Add(24*time.Hour + 2*time.Minute)
	usage.Start, usage.Next = networkPeriod(reminderAt, 1)
	usage.ObservedAt = reminderAt
	s.Store.Ent.Resource.UpdateOneID(meter.ID).SetData(toMap(usage)).ExecX(ctx)
	check(reminderAt, 11)
	s.Store.Ent.Certificate.UpdateOneID(c.ID).SetNotAfter(now.AddDate(1, 0, 0)).ExecX(ctx)
	s.Store.Ent.SubSource.UpdateOneID(source.ID).SetLastError("").SetFetchedAt(now.Add(24 * time.Hour)).ExecX(ctx)
	s.tasks.note("worker-leases", nil)
	// Use a fresh positive recovery observation after the artificial test clock.
	s.tasks.mu.Lock()
	s.tasks.healthy["worker-leases"] = now.Add(25 * time.Hour)
	s.tasks.mu.Unlock()
	usage.TotalRX = 0
	s.Store.Ent.Resource.UpdateOneID(meter.ID).SetData(toMap(usage)).ExecX(ctx)
	check(now.Add(25*time.Hour), 15)
	check(now.Add(25*time.Hour+time.Minute), 15)
	mu.Lock()
	defer mu.Unlock()
	for _, msg := range messages[11:] {
		if !strings.Contains(msg, "已恢复") {
			t.Fatal(msg)
		}
	}
}

func TestGateDeletionOnlineCleansBindingsAndRecordsRejectedReconnect(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	fg := pairFakeGate(t, admin)
	ctx, gid := t.Context(), int(fg.id)
	g := s.Store.Ent.Gate.UpdateOneID(gid).SetLastSeenAt(time.Now()).SaveX(ctx)
	src := s.Store.Ent.SubSource.Create().SetName("订阅源").SetURL("https://example.test/source").SetGateID(gid).SaveX(ctx)
	s.Store.Ent.Setting.Create().SetKey(subscriptionSettingKey).SetValue(map[string]any{"default_gate_id": gid}).ExecX(ctx)
	a, err := s.enqueueAction(ctx, gid, contracts.ActionLiveStart, map[string]any{"seconds": 30}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.Store.Tasks.Legacy(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := "/api/v1/admin/gates/" + itoa(gid)
	preview := mustJSON(t, admin, "POST", p+"/delete-preview", map[string]any{}, 200)
	impact := preview["impact"].(map[string]any)
	if impact["online"] != true || impact["will_revoke"] != true || impact["default_fetch_gate"] != true ||
		impact["pending_tasks"] != float64(1) || len(impact["sub_sources"].([]any)) != 1 {
		t.Fatal(impact)
	}
	if impact["colocated"] != false || impact["verify_stop_command"] != "systemctl status weir-gate --no-pager" ||
		impact["verify_log_command"] != "journalctl -u weir-gate -n 20 --no-pager" ||
		!strings.Contains(jsonText(impact["uninstall_command"]), "install-online.sh | bash -s -- uninstall --purge") {
		t.Fatal("remote deletion commands", impact)
	}
	req := map[string]any{"preview_token": preview["preview_token"], "confirm_name": g.Name + " "}
	mustJSON(t, admin, "DELETE", p, req, 422)
	req["confirm_name"] = g.Name
	deleted := mustJSON(t, admin, "DELETE", p, req, 200)
	if deleted["waiting_confirm"] != true || deleted["tombstone_id"] != float64(gid) ||
		deleted["uninstall_command"] != impact["uninstall_command"] || deleted["verify_stop_command"] != impact["verify_stop_command"] ||
		deleted["verify_log_command"] != impact["verify_log_command"] ||
		s.Store.Ent.SubSource.GetX(ctx, src.ID).GateID != 0 {
		t.Fatal(deleted)
	}
	if cfg, err := s.subscriptionSettings(ctx); err != nil || cfg.DefaultGateID != 0 {
		t.Fatalf("default fetch gate: %+v %v", cfg, err)
	}
	if r := s.Store.Ent.WorkerTask.GetX(ctx, task.Task.ID); r.Status != "cancelled" || r.ProjectionAfter != -1 {
		t.Fatalf("pending task: %+v", r)
	}
	if _, err := s.Store.Ent.WorkerCapability.Get(ctx, gid); !ent.IsNotFound(err) {
		t.Fatal("capabilities remained", err)
	}
	tomb, err := s.deletedGate(ctx, gid)
	if err != nil || tomb.Data["public_key"] != g.PublicKey {
		t.Fatalf("tombstone key: %v", err)
	}
	path := "/api/v1/admin/gates/tombstones/" + itoa(int(deleted["tombstone_id"].(float64)))
	challenge := "/api/v1/agent/challenge"
	auth := "/api/v1/agent/auth"
	bad := mustJSON(t, fg.c, "POST", challenge, map[string]any{"gate_id": gid}, 200)
	mustJSON(t, fg.c, "POST", auth, map[string]any{"gate_id": gid, "challenge": bad["challenge"], "signature": "false"}, 401)
	if got := mustJSON(t, admin, "GET", path, nil, 200); got["rejected"] != false || got["status"] != "pending" || got["last_rejected_at"] != nil || got["confirmed"] != nil || got["public_key"] != nil {
		t.Fatal(got)
	}
	valid := mustJSON(t, fg.c, "POST", challenge, map[string]any{"gate_id": gid}, 200)["challenge"].(string)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(fg.priv, []byte(valid)))
	reply := mustJSON(t, fg.c, "POST", auth, map[string]any{"gate_id": gid, "challenge": valid, "signature": sig}, 403)
	if !strings.Contains(jsonText(reply), "gate_revoked") {
		t.Fatal(reply)
	}
	if got := mustJSON(t, admin, "GET", path, nil, 200); got["rejected"] != true || got["status"] != "rejected" || got["last_rejected_at"] == nil || got["confirmed"] != nil {
		t.Fatal(got)
	}
}

func TestLocalGateRetiredVerifiedIdentityAndBackups(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	fg := pairFakeGate(t, admin)
	gid := int(fg.id)
	listen := "http://127.0.0.1:22341"
	s.Store.Ent.Gate.UpdateOneID(gid).SetCenterURL(listen).ExecX(t.Context())
	mustJSON(t, admin, "DELETE", "/api/v1/admin/gates/"+itoa(gid), nil, 200)
	cfg := gate.Config{Center: listen, GateID: fg.id, PrivateKey: base64.StdEncoding.EncodeToString(fg.priv)}
	tomb, err := s.retiredLocalGate(t.Context(), cfg, listen)
	if err != nil || tomb == nil || tomb.Name != "HK-1" {
		t.Fatalf("retired identity: %+v %v", tomb, err)
	}
	for _, wrong := range []gate.Config{
		{Center: "http://127.0.0.1:1", GateID: cfg.GateID, PrivateKey: cfg.PrivateKey},
		{Center: cfg.Center, GateID: cfg.GateID, PrivateKey: base64.StdEncoding.EncodeToString(make([]byte, ed25519.PrivateKeySize))},
	} {
		if match, err := s.retiredLocalGate(t.Context(), wrong, listen); err != nil || match != nil {
			t.Fatalf("wrong identity matched: %+v %v", match, err)
		}
	}
	dir := t.TempDir()
	paths := gate.Paths{Config: filepath.Join(dir, "agent.json"), Data: dir, CoresDir: filepath.Join(dir, "cores"), KernelsDir: dir}
	for path, data := range map[string]string{paths.Config: jsonText(cfg), filepath.Join(dir, "state.json"): "{}", filepath.Join(dir, ".revoked"): "revoked"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rejected := errors.New("write request unavailable")
	if err := prepareRetiredLocalGate(paths, cfg, func() error { return rejected }); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.Config); err != nil {
		t.Fatal(err)
	}
	if err := prepareRetiredLocalGate(paths, cfg, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agent.json", "state.json", ".revoked"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
		matches, err := filepath.Glob(filepath.Join(dir, name+".retired-*"))
		if err != nil || len(matches) != 1 {
			t.Fatal(matches, err)
		}
	}
}

func TestUserListIncludesBoundedLinkNames(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	u := s.Store.Ent.User.Create().SetEmail("links@example.test").SetPasswordHash("fixture").SaveX(ctx)
	for _, name := range []string{"第一条", "第二条", "第三条"} {
		s.Store.Ent.Link.Create().SetUserID(u.ID).SetName(name).SetToken(randomToken(24)).ExecX(ctx)
	}
	result := mustJSON(t, admin, "GET", "/api/v1/admin/users", nil, 200)
	for _, item := range result["items"].([]any) {
		v := item.(map[string]any)
		if v["id"] == float64(u.ID) {
			names := v["link_names"].([]any)
			if v["links"] != float64(3) || len(names) != 2 || names[0] != "第一条" || names[1] != "第二条" {
				t.Fatal(v)
			}
			return
		}
	}
	t.Fatal("missing user", result)
}

func TestSubSourceViewDistinguishesUnknownQuota(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	for raw, want := range map[string]any{
		"upload=100; download=200; total=0":    nil,
		"upload=100; download=200":             nil,
		"upload=100; download=200; total=1000": int64(1000),
	} {
		src := &ent.SubSource{UserInfo: raw}
		info := s.subscriptionSourceView(t.Context(), src)["user_info"].(map[string]any)
		if total, exists := info["total"]; !exists || total != want || info["download"] != int64(200) {
			t.Fatal(info)
		}
	}
}

func TestLiveStateKeepsMissingCountersUnknown(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx, gid := t.Context(), int(g.id)
	if st := s.ensureLive(ctx, []int{gid})[gid]; st.State != "offline" {
		t.Fatal(st)
	}
	s.Store.Ent.Gate.UpdateOneID(gid).SetLastSeenAt(time.Now().Add(-time.Hour)).ExecX(ctx)
	if err := s.Store.SetGateObservation(ctx, gid, store.GateObservation{SeenAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	caps, err := s.Store.Tasks.Capabilities(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	delete(caps.Tasks, contracts.ActionLiveStart)
	if err := s.Store.Tasks.SetCapabilities(ctx, gid, caps); err != nil {
		t.Fatal(err)
	}
	if st := s.ensureLive(ctx, []int{gid})[gid]; st.State != "unsupported" || !strings.Contains(st.Reason, "live.start") {
		t.Fatal(st)
	}
	caps.Tasks[contracts.ActionLiveStart] = contracts.TaskSchemaVersion(contracts.ActionLiveStart)
	if err := s.Store.Tasks.SetCapabilities(ctx, gid, caps); err != nil {
		t.Fatal(err)
	}
	if st := s.ensureLive(ctx, []int{gid})[gid]; st.State != "requested" {
		t.Fatal(st)
	}
	now := time.Now()
	s.live.ingest(gid, contracts.LiveReport{At: now, Users: []contracts.MeterSample{{StatsKey: "reset", Down: 42}}})
	s.live.ingest(gid, contracts.LiveReport{At: now.Add(2 * time.Second), Users: []contracts.MeterSample{{StatsKey: "reset", Down: 1}}})
	if st := s.ensureLive(ctx, []int{gid})[gid]; st.State != "receiving" {
		t.Fatal(st)
	}
	view := &linkMap{index: liveIndex{keys: map[int]map[string]string{gid: {"omitted": "zero", "reset": "unknown"}}}}
	got := view.eventFor(gid, s.live.frames(gid, time.Time{})[0])
	if len(got.Paths) != 0 {
		t.Fatal(got)
	}
}

func TestNoticeColdRecommendationReturnsImmediately(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	state := s.recommendationRuntime()
	state.mu.Lock()
	for _, k := range []string{"xray", "sing-box", "mihomo"} {
		state.running[k] = true
	}
	state.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	value, err := s.readRecommendation("xray")
	if err != errChecking || value.Version != "" {
		t.Fatalf("cold recommendation: %+v %v", value, err)
	}
	got := mustJSON(t, admin, "GET", "/api/v1/admin/notices", nil, 200)
	if !strings.Contains(jsonText(got), "推荐版本尚未查询") || ctx.Err() != nil {
		t.Fatal(got)
	}
}

func TestLiveSSEHelloIncludesGateState(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "https://example.com/api/v1/admin/linkmap/live", nil).WithContext(ctx)
	req.AddCookie(admin.cookie)
	w := httptest.NewRecorder()
	admin.router.ServeHTTP(w, req)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "event: hello") || !strings.Contains(body, `"live_states":{"`+itoa(int(g.id))+`":{"state":"offline"`) {
		t.Fatalf("live hello: %d %s", w.Code, body)
	}
}

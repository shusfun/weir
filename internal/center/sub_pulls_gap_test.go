package center

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent/subpull"
)

func TestPullGapState(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time {
		v := now.Add(-d)
		return &v
	}
	cases := []struct {
		name        string
		enabled     bool
		active      bool
		lastOK      *time.Time
		expectedSec int
		wantState   string
		wantOverdue int
	}{
		{"suspected_gap_2h1m", true, true, ago(2*time.Hour + time.Minute), 3600, "suspected_gap", 60},
		{"ok_1h59m", true, true, ago(time.Hour + 59*time.Minute), 3600, "ok", 0},
		{"ok_exact_2h", true, true, ago(2 * time.Hour), 3600, "ok", 0},
		{"unknown_never_ok", true, true, nil, 3600, "unknown", 0},
		{"inactive_disabled_1d", false, true, ago(24 * time.Hour), 3600, "inactive", 0},
		{"inactive_window", true, false, ago(24 * time.Hour), 3600, "inactive", 0},
		{"unknown_expected_zero", true, true, ago(24 * time.Hour), 0, "unknown", 0},
		{"unknown_expected_negative", true, true, ago(24 * time.Hour), -60, "unknown", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotState, gotOverdue := pullGapState(now, tc.enabled, tc.active, tc.lastOK, tc.expectedSec)
			if gotState != tc.wantState || gotOverdue != tc.wantOverdue {
				t.Fatalf("pullGapState() = (%q, %d), want (%q, %d)", gotState, gotOverdue, tc.wantState, tc.wantOverdue)
			}
		})
	}
}

func TestPullGapStatsAndFailedInterval(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	u := s.Store.Ent.User.Create().SetEmail("gap-user@example.test").SetPasswordHash("fixture").SaveX(ctx)
	lGap := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("gap-link").SetToken(randomToken(16)).SaveX(ctx)
	lOK := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("ok-link").SetToken(randomToken(16)).SaveX(ctx)
	lNever := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("never-link").SetToken(randomToken(16)).SaveX(ctx)
	lDisabled := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("disabled-link").SetToken(randomToken(16)).SetEnabled(false).SaveX(ctx)
	lExpired := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("expired-link").SetToken(randomToken(16)).SetEndsAt(now.Add(-time.Hour)).SaveX(ctx)
	lZeroExp := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("zero-exp-link").SetToken(randomToken(16)).SaveX(ctx)

	// gap-link: 最近一次成功拉取 2h1m 前（interval=3600），最近一次失败拉取 1m 前（interval=0）。
	s.Store.Ent.SubPull.Create().SetLinkID(lGap.ID).SetUserID(u.ID).SetAt(now.Add(-2*time.Hour - time.Minute)).SetStatus("ok").SetExpectedIntervalSec(3600).SetPath("direct").SaveX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(lGap.ID).SetUserID(u.ID).SetAt(now.Add(-time.Minute)).SetStatus("failed").SetExpectedIntervalSec(0).SetPath("direct").SaveX(ctx)

	s.Store.Ent.SubPull.Create().SetLinkID(lOK.ID).SetUserID(u.ID).SetAt(now.Add(-time.Hour - 59*time.Minute)).SetStatus("ok").SetExpectedIntervalSec(3600).SetPath("direct").SaveX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(lDisabled.ID).SetUserID(u.ID).SetAt(now.Add(-24 * time.Hour)).SetStatus("ok").SetExpectedIntervalSec(3600).SetPath("direct").SaveX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(lExpired.ID).SetUserID(u.ID).SetAt(now.Add(-24 * time.Hour)).SetStatus("ok").SetExpectedIntervalSec(3600).SetPath("direct").SaveX(ctx)
	s.Store.Ent.SubPull.Create().SetLinkID(lZeroExp.ID).SetUserID(u.ID).SetAt(now.Add(-24 * time.Hour)).SetStatus("ok").SetExpectedIntervalSec(0).SetPath("direct").SaveX(ctx)

	resp := mustJSON(t, admin, "GET", "/api/v1/admin/link-stats?user="+itoa(u.ID), nil, 200)
	items := resp["items"].([]any)
	byID := map[int]map[string]any{}
	for _, raw := range items {
		m := raw.(map[string]any)
		byID[int(m["id"].(float64))] = m
	}

	assertGap := func(id int, wantState string, wantLastOKNil bool, wantExp any) {
		t.Helper()
		row, ok := byID[id]
		if !ok {
			t.Fatalf("missing link %d in link-stats", id)
		}
		pg, ok := row["pull_gap"].(map[string]any)
		if !ok {
			t.Fatalf("link %d missing pull_gap: %#v", id, row)
		}
		if pg["state"] != wantState {
			t.Fatalf("link %d pull_gap.state = %v, want %q", id, pg["state"], wantState)
		}
		if (pg["last_ok_at"] == nil) != wantLastOKNil {
			t.Fatalf("link %d pull_gap.last_ok_at = %v, wantNil=%v", id, pg["last_ok_at"], wantLastOKNil)
		}
		if pg["expected_interval_sec"] != wantExp {
			t.Fatalf("link %d pull_gap.expected_interval_sec = %#v, want %#v", id, pg["expected_interval_sec"], wantExp)
		}
	}

	assertGap(lGap.ID, "suspected_gap", false, float64(3600))
	assertGap(lOK.ID, "ok", false, float64(3600))
	assertGap(lNever.ID, "unknown", true, nil)
	assertGap(lDisabled.ID, "inactive", false, float64(3600))
	assertGap(lExpired.ID, "inactive", false, float64(3600))
	assertGap(lZeroExp.ID, "unknown", false, nil)

	// 失败记录的 expected_interval_sec=0 在接口里输出为 null。
	pulls := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(u.ID)+"/links/"+itoa(lGap.ID)+"/pulls", nil, 200)["items"].([]any)
	if len(pulls) != 2 {
		t.Fatalf("want 2 pulls, got %d", len(pulls))
	}
	latest := pulls[0].(map[string]any)
	if latest["status"] != "failed" || latest["expected_interval_sec"] != nil {
		t.Fatalf("failed pull projection = %#v, want status=failed expected_interval_sec=nil", latest)
	}
	okRow := pulls[1].(map[string]any)
	if okRow["status"] != "ok" || okRow["expected_interval_sec"] != float64(3600) {
		t.Fatalf("ok pull projection = %#v, want status=ok expected_interval_sec=3600", okRow)
	}
}

func TestPullPathClassificationAndPrivacy(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	created := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "path-user@example.test", "name": "path-user", "password": "Passw0rd!1", "role": "user", "enabled": true,
	}, 200)
	ownerID := int(created["id"].(float64))
	userClient := &testClient{t: t, router: s.Router()}
	mustJSON(t, userClient, "POST", "/api/v1/auth/login", map[string]any{
		"email": "path-user@example.test", "password": "Passw0rd!1",
	}, 200)
	l := s.Store.Ent.Link.Create().SetUserID(ownerID).SetName("path-link").SetToken(randomToken(16)).SaveX(ctx)

	const gateName = "VPS-SECRET-TOKYO-99"
	const gateIP = "198.51.100.42"
	g := s.Store.Ent.Gate.Create().SetName(gateName).SetPublicKey("pk-path-gate").SetPublicHost(gateIP).SaveX(ctx)

	recordWithIP := func(ip, status string, interval int) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest("GET", "/sub/"+l.Token, nil)
		req.RemoteAddr = ""
		if ip != "" {
			req.RemoteAddr = ip + ":54321"
		}
		req.Header.Set("User-Agent", "FlClash/1.0")
		c.Request = req
		s.recordPull(c, l, "clash", status, interval)
	}

	recordWithIP(gateIP, "ok", 3600)
	recordWithIP("203.0.113.7", "ok", 3600)
	recordWithIP("", "failed", 0)

	// 数据库校验
	rows := s.Store.Ent.SubPull.Query().Where(subpull.LinkIDEQ(l.ID)).Order(subpull.ByID()).AllX(ctx)
	if len(rows) != 3 {
		t.Fatalf("want 3 pulls, got %d", len(rows))
	}
	if rows[0].Path != "proxy" || rows[0].ViaGateID == nil || *rows[0].ViaGateID != g.ID || rows[0].ExpectedIntervalSec != 3600 {
		t.Fatalf("proxy row = %+v", rows[0])
	}
	if rows[1].Path != "direct" || rows[1].ViaGateID != nil || rows[1].ExpectedIntervalSec != 3600 {
		t.Fatalf("direct row = %+v", rows[1])
	}
	if rows[2].Path != "" || rows[2].ViaGateID != nil || rows[2].ExpectedIntervalSec != 0 {
		t.Fatalf("unknown row = %+v", rows[2])
	}

	// 管理员接口：含 via_gate_name 与 expected_interval_sec
	adminBody := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(ownerID)+"/links/"+itoa(l.ID)+"/pulls", nil, 200)
	adminItems := adminBody["items"].([]any)
	found := map[string]map[string]any{}
	for _, raw := range adminItems {
		m := raw.(map[string]any)
		found[m["path"].(string)] = m
	}
	if found["proxy"]["via_gate_name"] != gateName || found["proxy"]["expected_interval_sec"] != float64(3600) {
		t.Fatalf("admin proxy item = %#v", found["proxy"])
	}
	if found["direct"]["via_gate_name"] != nil || found["direct"]["expected_interval_sec"] != float64(3600) {
		t.Fatalf("admin direct item = %#v", found["direct"])
	}
	if found["unknown"]["expected_interval_sec"] != nil {
		t.Fatalf("admin unknown item = %#v", found["unknown"])
	}

	// 普通用户接口：同一条 proxy 记录只有 path=proxy，响应 body 不含 VPS 名、Gate ID 字段、Gate IP
	w := userClient.do("GET", "/api/v1/me/links/"+itoa(l.ID)+"/pulls", nil, nil)
	if w.Code != 200 {
		t.Fatalf("user pulls status=%d body=%s", w.Code, w.Body.String())
	}
	rawBody := w.Body.String()
	for _, forbidden := range []string{gateName, gateIP, "via_gate_name", "via_gate_id"} {
		if strings.Contains(rawBody, forbidden) {
			t.Fatalf("user pulls response leaked %q: %s", forbidden, rawBody)
		}
	}
	var userResp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &userResp); err != nil {
		t.Fatal(err)
	}
	var proxyItem map[string]any
	for _, it := range userResp.Items {
		if it["path"] == "proxy" {
			proxyItem = it
		}
	}
	if proxyItem == nil || proxyItem["expected_interval_sec"] != float64(3600) {
		t.Fatalf("user proxy item = %#v", proxyItem)
	}

	// 普通用户 /api/v1/me/link-stats 的 last_pull 为 proxy 时也不得泄露 VPS 名、Gate ID 字段、Gate IP
	recordWithIP(gateIP, "ok", 3600)
	wStats := userClient.do("GET", "/api/v1/me/link-stats", nil, nil)
	if wStats.Code != 200 {
		t.Fatalf("user link-stats status=%d body=%s", wStats.Code, wStats.Body.String())
	}
	rawStats := wStats.Body.String()
	for _, forbidden := range []string{gateName, gateIP, "via_gate_name", "via_gate_id"} {
		if strings.Contains(rawStats, forbidden) {
			t.Fatalf("user link-stats response leaked %q: %s", forbidden, rawStats)
		}
	}

	// 当所有活跃 Gate 均无公网 IP 时，不可误判为 direct，必须记为 ""（未知）
	s.Store.Ent.Gate.UpdateOneID(g.ID).SetPublicHost("").ExecX(ctx)
	s.invalidateGateIPDirectory()
	recordWithIP("203.0.113.8", "ok", 3600)
	last := s.Store.Ent.SubPull.Query().Where(subpull.LinkIDEQ(l.ID)).Order(subpull.ByID()).AllX(ctx)
	if got := last[len(last)-1]; got.Path != "" || got.ViaGateID != nil {
		t.Fatalf("pull with unavailable gate public IP classified as %q (via=%v), want unknown", got.Path, got.ViaGateID)
	}
}

func TestCustomTraceRouteSubInfo(t *testing.T) {
	if !customTraceRoute("/sub/:token/info") {
		t.Fatal(`customTraceRoute("/sub/:token/info") = false, want true`)
	}
	buf := captureLog(t)
	r := gin.New()
	r.Use(requestLog)
	r.GET("/sub/:token/info", func(c *gin.Context) { c.Status(200) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/sub/SUPER-SECRET-TOKEN/info", nil))
	out := buf.String()
	if !strings.Contains(out, "route=/sub/:token/info") || !strings.Contains(out, "trace="+w.Header().Get("X-Trace-Id")) {
		t.Fatalf("missing trace log for /sub/:token/info: %s", out)
	}
	if strings.Contains(out, "SUPER-SECRET-TOKEN") {
		t.Fatalf("token leaked into trace log: %s", out)
	}
}

package center

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent/subpull"
)

func TestPullPathUnresolvedActiveGateHidesSourceIP(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	const (
		gateAIP   = "198.51.100.10"
		gateBHost = "gate-b.invalid"
		gateBIP   = "198.51.100.20"
		sourceIP  = "203.0.113.55"
		secretOrg = "SECRET-UNRESOLVED-GATE-ISP"
	)
	s.GeoDB = fakeGeo{
		sourceIP: {IP: sourceIP, Country: "JP", City: "Tokyo", Org: secretOrg},
	}

	created := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "unresolved-path@example.test", "name": "unresolved-path", "password": "Passw0rd!1", "role": "user", "enabled": true,
	}, 200)
	ownerID := int(created["id"].(float64))
	userClient := &testClient{t: t, router: s.Router()}
	mustJSON(t, userClient, "POST", "/api/v1/auth/login", map[string]any{
		"email": "unresolved-path@example.test", "password": "Passw0rd!1",
	}, 200)
	l := s.Store.Ent.Link.Create().SetUserID(ownerID).SetName("unresolved-link").SetToken(randomToken(16)).SaveX(ctx)

	s.Store.Ent.Gate.Create().SetName("VPS-A").SetPublicKey("pk-unresolved-a").SetPublicHost(gateAIP).SaveX(ctx)
	gateB := s.Store.Ent.Gate.Create().SetName("VPS-B").SetPublicKey("pk-unresolved-b").SetPublicHost(gateBHost).SaveX(ctx)

	recordFrom := func(ip string) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest("GET", "/sub/"+l.Token, nil)
		req.RemoteAddr = ip + ":54321"
		req.Header.Set("User-Agent", "FlClash/1.0")
		c.Request = req
		s.recordPull(c, l, "clash", "ok", 3600)
	}

	// Gate B 的域名尚未解析进缓存：来源 IP 不等于 Gate A 时必须判为未知，不能误判为 direct。
	recordFrom(sourceIP)
	rows := s.Store.Ent.SubPull.Query().Where(subpull.LinkIDEQ(l.ID)).Order(subpull.ByID()).AllX(ctx)
	if len(rows) != 1 {
		t.Fatalf("want 1 pull, got %d", len(rows))
	}
	if rows[0].Path != "" || rows[0].ViaGateID != nil {
		t.Fatalf("pull with unresolved active gate classified as path=%q via=%v, want unknown", rows[0].Path, rows[0].ViaGateID)
	}

	// 普通用户视角：不含来源 IP、place、org。
	wUser := userClient.do("GET", "/api/v1/me/links/"+itoa(l.ID)+"/pulls", nil, nil)
	if wUser.Code != 200 {
		t.Fatalf("user pulls status=%d body=%s", wUser.Code, wUser.Body.String())
	}
	rawUser := wUser.Body.String()
	for _, forbidden := range []string{sourceIP, secretOrg, `"place"`, `"org"`} {
		if strings.Contains(rawUser, forbidden) {
			t.Fatalf("user pulls leaked %s for unknown path: %s", forbidden, rawUser)
		}
	}

	// 管理员视角：仍可见来源 IP、place、org。
	adminItems := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(ownerID)+"/links/"+itoa(l.ID)+"/pulls", nil, 200)["items"].([]any)
	if len(adminItems) != 1 {
		t.Fatalf("want 1 admin pull, got %d", len(adminItems))
	}
	adminRow := adminItems[0].(map[string]any)
	if adminRow["ip"] != sourceIP || adminRow["org"] != secretOrg || adminRow["path"] != "unknown" {
		t.Fatalf("admin pull = %#v, want ip=%q org=%q path=unknown", adminRow, sourceIP, secretOrg)
	}

	// 快照完整（所有活跃 Gate 均已解析为 IP）时，同一来源 IP 判为 direct，普通用户可见 IP。
	s.Store.Ent.Gate.UpdateOneID(gateB.ID).SetPublicHost(gateBIP).ExecX(ctx)
	s.invalidateGateIPDirectory()
	recordFrom(sourceIP)
	rows = s.Store.Ent.SubPull.Query().Where(subpull.LinkIDEQ(l.ID)).Order(subpull.ByID()).AllX(ctx)
	if len(rows) != 2 {
		t.Fatalf("want 2 pulls, got %d", len(rows))
	}
	if rows[1].Path != "direct" || rows[1].ViaGateID != nil {
		t.Fatalf("pull with complete gate snapshot classified as path=%q via=%v, want direct", rows[1].Path, rows[1].ViaGateID)
	}
	userItems := mustJSON(t, userClient, "GET", "/api/v1/me/links/"+itoa(l.ID)+"/pulls", nil, 200)["items"].([]any)
	var directRow map[string]any
	for _, raw := range userItems {
		m := raw.(map[string]any)
		if m["path"] == "direct" {
			directRow = m
		}
	}
	if directRow == nil || directRow["ip"] != sourceIP || directRow["org"] != secretOrg {
		t.Fatalf("user direct pull = %#v, want ip=%q org=%q", directRow, sourceIP, secretOrg)
	}
}

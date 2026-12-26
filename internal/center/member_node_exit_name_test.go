package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/link"
)

func TestMemberKindNodeExitRedactsTargetNodeNameAndVPSInfo(t *testing.T) {
	parallelTest(t)
	s, admin, entryGate := setupGate(t)
	followProbeRevisions(t, s)
	entryGate.serveActions(t, s, nil)
	targetGate := pairFakeGate(t, admin)
	targetGate.serveActions(t, s, nil)
	ctx := t.Context()

	s.GeoDB = fakeGeo{
		"203.0.113.10":  {IP: "203.0.113.10", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "SECRET-ENTRY-ORG", ASN: 64510},
		"198.51.100.20": {IP: "198.51.100.20", Lat: 35.7, Lon: 139.7, City: "东京", Country: "JP", Org: "SECRET-TARGET-ORG", ASN: 64520},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(entryGate.id)), map[string]any{
		"name":        "SECRET-ENTRY-VPS",
		"public_host": "203.0.113.10",
	}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(targetGate.id)), map[string]any{
		"name":        "SECRET-TARGET-VPS",
		"public_host": "198.51.100.20",
	}, 200)

	entryNode := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(entryGate.id), "preset": "vless-reality", "skip_probe": true,
		"name": "SECRET-ENTRY-VPS VLESS + REALITY",
	}, 200)
	targetNode := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(targetGate.id), "preset": "vless-reality", "skip_probe": true,
		"name": "SECRET-TARGET-VPS VLESS + REALITY",
	}, 200)
	entryNodeID := int(entryNode["id"].(float64))
	targetNodeID := int(targetNode["id"].(float64))

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "node-exit-member@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "node-exit-member@example.test", u["password"].(string))
	member.router = admin.router

	// 直接构造用户自建 kind=node 出口及链式代理（指向目标节点），并附带目标 VPS 的探测与绑定记录。
	ex := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).
		SetKind(entexit.KindNode).
		SetExitNodeID(targetNodeID).
		SetTag("u-node-exit").
		SetEnabled(true).
		SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().
		SetExitID(ex.ID).
		SetGateID(int(entryGate.id)).
		SetKind(exitbinding.KindNode).
		SetExitNodeID(targetNodeID).
		SetStatus(exitbinding.StatusApplied).
		SetReason("SECRET-BINDING-REASON SECRET-TARGET-VPS").
		SetVerifiedAt(time.Now()).
		SaveX(ctx)
	s.Store.Ent.Chain.Create().
		SetUserID(uid).
		SetEntryNodeID(entryNodeID).
		SetExitID(ex.ID).
		SetName("我的自建节点链").
		SetEnabled(true).
		SaveX(ctx)
	if err := s.saveLocatedProbe(ctx, exitOwner(ex.ID), "gate", int(entryGate.id), &exitProbe{
		OK: true, Mode: "proxy", ExitIP: "198.51.100.20", Error: "SECRET-PROBE-ERROR", At: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	// 用未入定位库的 IP 测试 place.why 不得带出 IP。
	s.Store.Ent.Gate.UpdateOneID(int(targetGate.id)).SetPublicHost("198.51.100.99").ExecX(ctx)
	if err := s.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.saveLocatedProbe(ctx, exitOwner(ex.ID), "gate", int(entryGate.id), &exitProbe{
		OK: true, Mode: "proxy", ExitIP: "198.51.100.99", Error: "SECRET-PROBE-ERROR", At: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	// 恢复 targetGate public_host 为 198.51.100.20，使 gate place 命中 GeoDB，同时 probe exit_ip 是 198.51.100.99 未入库，验证两处都脱敏。
	s.Store.Ent.Gate.UpdateOneID(int(targetGate.id)).SetPublicHost("198.51.100.20").ExecX(ctx)

	secrets := []string{
		"SECRET-ENTRY-VPS",
		"SECRET-TARGET-VPS",
		"SECRET-TARGET-VPS VLESS + REALITY",
		"SECRET-ENTRY-ORG",
		"SECRET-TARGET-ORG",
		"64510",
		"64520",
		"203.0.113.10",
		"198.51.100.20",
		"198.51.100.99",
		"SECRET-PROBE-ERROR",
		"SECRET-BINDING-REASON",
		"定位数据里没有 ",
	}

	// 1. GET /api/v1/me/linkmap
	lm := mustJSON(t, member, "GET", "/api/v1/me/linkmap", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/linkmap", lm, secrets)
	foundNodeExit := false
	for _, raw := range lm["exits"].([]any) {
		item := raw.(map[string]any)
		if int(item["exit_ref"].(float64)) == ex.ID {
			foundNodeExit = true
			if item["sub"] != "VLESS + REALITY" {
				t.Fatalf("/me/linkmap kind=node exit sub = %q, want %q", item["sub"], "VLESS + REALITY")
			}
		}
	}
	if !foundNodeExit {
		t.Fatalf("expected user kind=node exit %d in /me/linkmap: %v", ex.ID, lm["exits"])
	}

	// 2. GET /api/v1/me/chains
	chains := mustJSON(t, member, "GET", "/api/v1/me/chains", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/chains", chains, secrets)

	// 3. GET /api/v1/me/exits/:eid
	meExit := mustJSON(t, member, "GET", "/api/v1/me/exits/"+itoa(ex.ID), nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/exits/:eid", meExit, secrets)

	// 4. GET /api/v1/proxy
	proxy := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	assertNoSecrets(t, "GET /api/v1/proxy", proxy, secrets)

	// 5. 订阅节点显示名也不得包含目标 VPS 名或目标节点原名。
	memberUser := s.Store.Ent.User.GetX(ctx, uid)
	l := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).FirstX(ctx)
	entries, err := s.selectSubscriptionEntries(ctx, memberUser, l)
	if err != nil {
		t.Fatal(err)
	}
	s.nameSubscriptionEntries(ctx, memberUser, entries)
	for _, e := range entries {
		for _, secret := range secrets {
			if strings.Contains(e.Name, secret) {
				t.Fatalf("subscription entry name %q leaked %q", e.Name, secret)
			}
		}
	}

	// 6. 管理员视图仍保留目标节点原名与目标 VPS IP。
	adminLM := mustJSON(t, admin, "GET", "/api/v1/admin/linkmap", nil, 200)
	rawAdmin, _ := json.Marshal(adminLM)
	for _, want := range []string{"SECRET-TARGET-VPS VLESS + REALITY", "198.51.100.20"} {
		if !strings.Contains(string(rawAdmin), want) {
			t.Fatalf("/admin/linkmap missing %q for admin: %s", want, rawAdmin)
		}
	}
}

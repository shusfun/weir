package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
)

func TestMemberUnappliedExitOwnerRedaction(t *testing.T) {
	parallelTest(t)
	s, admin, entryGate := setupGate(t)
	followProbeRevisions(t, s)
	entryGate.serveActions(t, s, nil)
	otherGate := pairFakeGate(t, admin)
	otherGate.serveActions(t, s, nil)
	ctx := t.Context()

	s.GeoDB = fakeGeo{
		"203.0.113.50":  {IP: "203.0.113.50", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "SECRET-ENTRY-ORG", ASN: 64530},
		"198.51.100.50": {IP: "198.51.100.50", Lat: 35.7, Lon: 139.7, City: "东京", Country: "JP", Org: "SECRET-OTHER-ORG", ASN: 64531},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(entryGate.id)), map[string]any{
		"name":        "SECRET-ENTRY-VPS",
		"public_host": "203.0.113.50",
	}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(otherGate.id)), map[string]any{
		"name":        "SECRET-OTHER-VPS",
		"public_host": "198.51.100.50",
	}, 200)

	// 管理员出口（OwnerUserID == nil），仅在 otherGate 上有 ExitBinding，在 entryGate 上缺失生效配置（eb == nil）。
	adminExit := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetRemark("SECRET-UNAPPLIED-REMARK").
		SetAddress("198.51.100.8").
		SetPort(1080).
		SetTag("exit-unapplied-admin").
		SetEnabled(true).
		SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().
		SetExitID(adminExit.ID).
		SetGateID(int(otherGate.id)).
		SetKind(exitbinding.KindSocks5).
		SetStatus(exitbinding.StatusFailed).
		SetReason("SECRET-BINDING-REASON SECRET-OTHER-VPS 198.51.100.50").
		SetVerifiedAt(time.Now()).
		SaveX(ctx)

	entryNode := s.Store.Ent.Node.Create().
		SetGateID(int(entryGate.id)).
		SetExitID(adminExit.ID).
		SetName("SECRET-ENTRY-VPS VLESS + REALITY").
		SetPreset("vless-reality").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(36301).
		SetEnabled(true).
		SaveX(ctx)

	targetNode := s.Store.Ent.Node.Create().
		SetGateID(int(otherGate.id)).
		SetExitID(adminExit.ID).
		SetName("SECRET-OTHER-VPS VLESS + REALITY").
		SetPreset("vless-reality").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(36302).
		SetEnabled(true).
		SaveX(ctx)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "unapplied-member@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "unapplied-member@example.test", u["password"].(string))
	member.router = admin.router

	// 用户自有 kind=node 出口，同样只在 otherGate 上有 ExitBinding，在 entryGate 上缺失生效配置（eb == nil）。
	memberNodeExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).
		SetKind(entexit.KindNode).
		SetExitNodeID(targetNode.ID).
		SetTag("u-unapplied-node").
		SetEnabled(true).
		SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().
		SetExitID(memberNodeExit.ID).
		SetGateID(int(otherGate.id)).
		SetKind(exitbinding.KindNode).
		SetExitNodeID(targetNode.ID).
		SetStatus(exitbinding.StatusFailed).
		SetReason("SECRET-NODE-BINDING-REASON SECRET-OTHER-VPS 198.51.100.50").
		SetVerifiedAt(time.Now()).
		SaveX(ctx)
	s.Store.Ent.Chain.Create().
		SetUserID(uid).
		SetEntryNodeID(entryNode.ID).
		SetExitID(memberNodeExit.ID).
		SetName("我的未生效节点链").
		SetEnabled(true).
		SaveX(ctx)

	if err := s.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}

	secrets := []string{
		"SECRET-UNAPPLIED-REMARK",
		"SECRET-BINDING-REASON",
		"SECRET-NODE-BINDING-REASON",
		"SECRET-ENTRY-VPS",
		"SECRET-OTHER-VPS",
		"SECRET-ENTRY-VPS VLESS + REALITY",
		"SECRET-OTHER-VPS VLESS + REALITY",
		"SECRET-ENTRY-ORG",
		"SECRET-OTHER-ORG",
		"64530",
		"64531",
		"203.0.113.50",
		"198.51.100.50",
		"198.51.100.8",
	}

	lm := mustJSON(t, member, "GET", "/api/v1/me/linkmap", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/linkmap", lm, secrets)

	var sawAdminExit, sawMemberNodeExit bool
	for _, raw := range lm["exits"].([]any) {
		item := raw.(map[string]any)
		switch int(item["exit_ref"].(float64)) {
		case adminExit.ID:
			sawAdminExit = true
			if item["owner"] != "admin" {
				t.Fatalf("unapplied admin exit owner = %v, want admin: %v", item["owner"], item)
			}
			if item["remark"] != nil || item["bindings"] != nil || item["link"] != nil {
				t.Fatalf("unapplied admin exit was not redacted: %v", item)
			}
		case memberNodeExit.ID:
			sawMemberNodeExit = true
			if item["owner"] != "self" {
				t.Fatalf("unapplied member node exit owner = %v, want self: %v", item["owner"], item)
			}
			if item["bindings"] != nil {
				t.Fatalf("unapplied member kind=node exit leaked bindings: %v", item)
			}
		}
	}
	if !sawAdminExit || !sawMemberNodeExit {
		t.Fatalf("expected both exits in member linkmap: sawAdmin=%v sawMemberNode=%v exits=%v", sawAdminExit, sawMemberNodeExit, lm["exits"])
	}

	adminLM := mustJSON(t, admin, "GET", "/api/v1/admin/linkmap", nil, 200)
	rawAdmin, _ := json.Marshal(adminLM)
	for _, want := range []string{"SECRET-UNAPPLIED-REMARK", "SECRET-BINDING-REASON", "SECRET-NODE-BINDING-REASON", "SECRET-ENTRY-VPS VLESS + REALITY"} {
		if !strings.Contains(string(rawAdmin), want) {
			t.Fatalf("/admin/linkmap missing %q for admin: %s", want, rawAdmin)
		}
	}
}

func TestMapStoredExitMissingExitSetsAdminOwner(t *testing.T) {
	parallelTest(t)
	b := &linkMapBuilder{admin: false}
	out := b.mapStoredExit(999999, 1)
	if out.Owner != "admin" {
		t.Fatalf("missing exit owner = %q, want %q", out.Owner, "admin")
	}
	redactExit(out)
	if out.Link != "" {
		t.Fatalf("redacted missing exit kept link %q", out.Link)
	}
}

package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/packages/contracts"
)

func TestMemberObjectContextRedactsNodeAndGateNames(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	s.GeoDB = fakeGeo{
		"203.0.113.66": {IP: "203.0.113.66", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "SECRET-OBJ-ORG", ASN: 64566},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "SECRET-OBJ-VPS",
		"public_host": "203.0.113.66",
	}, 200)

	directExit, err := s.directExit(ctx, s.Store.Ent, gid)
	if err != nil {
		t.Fatal(err)
	}
	// 默认直连命名（VPS 名 + 预设名），以及另一条含 VPS 名的显式节点名。
	nDefault := s.Store.Ent.Node.Create().
		SetGateID(gid).
		SetExitID(directExit.ID).
		SetName("SECRET-OBJ-VPS VLESS + REALITY").
		SetPreset("vless-reality").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(36501).
		SetEnabled(true).
		SaveX(ctx)
	nExactGate := s.Store.Ent.Node.Create().
		SetGateID(gid).
		SetExitID(directExit.ID).
		SetName("SECRET-OBJ-VPS").
		SetPreset("vless-reality").
		SetKernel("xray").
		SetProtocol("vless").
		SetPort(36502).
		SetEnabled(true).
		SaveX(ctx)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "obj-ctx-member@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "obj-ctx-member@example.test", u["password"].(string))
	member.router = admin.router

	// 再建一条用户自有链式代理，覆盖 /api/v1/objects/chain/:id/context。
	userExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).
		SetKind(entexit.KindSocks5).
		SetRemark("我的落地代理").
		SetAddress("198.51.100.66").
		SetPort(1080).
		SetTag("u-obj-ctx").
		SetEnabled(true).
		SaveX(ctx)
	ch := s.Store.Ent.Chain.Create().
		SetUserID(uid).
		SetEntryNodeID(nDefault.ID).
		SetExitID(userExit.ID).
		SetName("我的测试链路").
		SetEnabled(true).
		SaveX(ctx)

	if err := s.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	l := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).FirstX(ctx)

	// 写入两帧实时数据，触发 node context 中的 resp.Live（确保无敏感字段透出）。
	t0 := time.Now().UTC().Add(-2 * time.Second)
	var rx0, tx0, rx1, tx1 uint64 = 1000, 500, 5000, 2500
	s.live.ingest(gid, contracts.LiveReport{At: t0, NetRx: &rx0, NetTx: &tx0})
	s.live.ingest(gid, contracts.LiveReport{At: t0.Add(2 * time.Second), NetRx: &rx1, NetTx: &tx1})

	secrets := []string{
		"SECRET-OBJ-VPS",
		"SECRET-OBJ-VPS VLESS + REALITY",
		"203.0.113.66",
		"SECRET-OBJ-ORG",
		"64566",
	}

	for _, tc := range []struct {
		name string
		path string
		want string
	}{
		{"node_default", "/api/v1/objects/node/" + itoa(nDefault.ID) + "/context", "VLESS + REALITY"},
		{"node_exact_gate", "/api/v1/objects/node/" + itoa(nExactGate.ID) + "/context", "VLESS + REALITY"},
		{"link", "/api/v1/objects/link/" + itoa(l.ID) + "/context", "VLESS + REALITY"},
		{"chain", "/api/v1/objects/chain/" + itoa(ch.ID) + "/context", "VLESS + REALITY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := mustJSON(t, member, "GET", tc.path, nil, 200)
			assertNoSecrets(t, tc.path, res, secrets)
			raw, _ := json.Marshal(res)
			if !strings.Contains(string(raw), tc.want) {
				t.Fatalf("GET %s expected redacted name %q in response: %s", tc.path, tc.want, raw)
			}
		})
	}

	// 管理员视图仍保留原节点名与原 VPS 名。
	for _, tc := range []struct {
		path string
		want []string
	}{
		{"/api/v1/objects/node/" + itoa(nDefault.ID) + "/context", []string{"SECRET-OBJ-VPS VLESS + REALITY", "SECRET-OBJ-VPS"}},
		{"/api/v1/objects/link/" + itoa(l.ID) + "/context", []string{"SECRET-OBJ-VPS VLESS + REALITY", "SECRET-OBJ-VPS"}},
		{"/api/v1/objects/chain/" + itoa(ch.ID) + "/context", []string{"SECRET-OBJ-VPS VLESS + REALITY"}},
	} {
		adminRes := mustJSON(t, admin, "GET", tc.path, nil, 200)
		rawAdmin, _ := json.Marshal(adminRes)
		for _, want := range tc.want {
			if !strings.Contains(string(rawAdmin), want) {
				t.Fatalf("admin GET %s missing %q: %s", tc.path, want, rawAdmin)
			}
		}
	}
}

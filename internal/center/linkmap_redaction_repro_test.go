package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
)

func TestLinkMapRedactsEntryGateAndAdminExitForMember(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	fg.serveActions(t, s, nil)
	gid := int(fg.id)
	s.GeoDB = fakeGeo{
		"203.0.113.50": {IP: "203.0.113.50", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "SECRET-HK-ORG", ASN: 64500},
		"198.51.100.5": {IP: "198.51.100.5", Lat: 35.7, Lon: 139.7, City: "东京", Country: "JP", Org: "SECRET-JP-ORG", ASN: 64501},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "SECRET-ENTRY-VPS",
		"public_host": "203.0.113.50",
	}, 200)

	// 节点 1：管理员共享 SOCKS5 出口（带敏感备注）。
	nSocks := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "MemberSocksNode",
		"exit": map[string]any{"kind": "socks5", "remark": "SECRET-SOCKS-REMARK", "address": "198.51.100.5", "port": 1080},
	}, 200)
	socksExitID := int(nSocks["exit_id"].(float64))
	s.saveLocatedProbe(t.Context(), exitOwner(socksExitID), "gate", gid, &exitProbe{OK: true, Mode: "proxy", ExitIP: "198.51.100.5", At: time.Now()})

	// 节点 2：直连出口（管理员自由出站，同样不得向普通用户泄露入口 VPS IP/Org/ASN）。
	exDirect, err := s.directExit(t.Context(), s.Store.Ent, gid)
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Exit.UpdateOneID(exDirect.ID).SetRemark("SECRET-DIRECT-REMARK").ExecX(t.Context())
	nDirect := s.Store.Ent.Node.Create().
		SetGateID(gid).SetExitID(exDirect.ID).SetName("MemberDirectNode").
		SetKernel("xray").SetProtocol("vless").SetPort(36202).SetEnabled(true).SaveX(t.Context())
	// 确认有节点使用管理员共享出口与直连出口。
	if nDirect.ID <= 0 || exDirect.Kind != entexit.KindFreedom {
		t.Fatal("unexpected direct fixture")
	}

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "lm-member@example.test", "all_nodes": true,
	}, 200)
	member := login(t, s, "lm-member@example.test", u["password"].(string))
	member.router = admin.router

	mine := mustJSON(t, member, "GET", "/api/v1/me/linkmap", nil, 200)
	rawMine, _ := json.Marshal(mine)
	for _, secret := range []string{
		"SECRET-ENTRY-VPS",
		"203.0.113.50",
		"SECRET-HK-ORG",
		"64500",
		"SECRET-SOCKS-REMARK",
		"198.51.100.5",
		"SECRET-JP-ORG",
		"64501",
		"SECRET-DIRECT-REMARK",
	} {
		if strings.Contains(string(rawMine), secret) {
			t.Fatalf("/me/linkmap leaked %q to member: %s", secret, rawMine)
		}
	}

	// 粗粒度地理位置（国家/城市/坐标）必须保留用于地图展示。
	gView := mine["gates"].([]any)[0].(map[string]any)
	gp := gView["place"].(map[string]any)
	if gp["known"] != true || gp["country"] != "HK" || gp["city"] != "香港" || gp["lat"] != 22.3 || gp["lon"] != 114.2 {
		t.Fatalf("coarse geo lost for member entry gate: %v", gp)
	}
	if gp["ip"] != nil || gp["org"] != nil || (gp["asn"] != nil && gp["asn"] != float64(0)) {
		t.Fatalf("entry gate place leaked sensitive fields: %v", gp)
	}

	// 管理员视图必须保持完整字段不变。
	full := mustJSON(t, admin, "GET", "/api/v1/admin/linkmap", nil, 200)
	rawFull, _ := json.Marshal(full)
	for _, want := range []string{"SECRET-ENTRY-VPS", "203.0.113.50", "SECRET-HK-ORG", "SECRET-SOCKS-REMARK"} {
		if !strings.Contains(string(rawFull), want) {
			t.Fatalf("/admin/linkmap missing %q for admin", want)
		}
	}

	// /me/linkmap/live SSE 也不得泄露敏感字段。
	// 首帧读取走事件驱动 helper：固定 200ms 截止在 PG 全量负载下会截断 buildLinkMap，误报 query_failed。
	sse := readLinkMapLiveSSE(t, member, "/api/v1/me/linkmap/live")
	for _, secret := range []string{"SECRET-ENTRY-VPS", "203.0.113.50", "SECRET-HK-ORG", "SECRET-SOCKS-REMARK", "SECRET-DIRECT-REMARK"} {
		if strings.Contains(sse, secret) {
			t.Fatalf("/me/linkmap/live leaked %q: %s", secret, sse)
		}
	}

	// 对象上下文（node 与共享 exit）同样不得向普通用户泄露敏感字段。
	for _, path := range []string{
		"/api/v1/objects/node/" + itoa(int(nSocks["id"].(float64))) + "/context",
		"/api/v1/objects/exit/" + itoa(socksExitID) + "/context",
	} {
		ctxRes := mustJSON(t, member, "GET", path, nil, 200)
		rawCtx, _ := json.Marshal(ctxRes)
		for _, secret := range []string{"SECRET-ENTRY-VPS", "203.0.113.50", "SECRET-HK-ORG", "SECRET-SOCKS-REMARK", "198.51.100.5", "SECRET-JP-ORG"} {
			if strings.Contains(string(rawCtx), secret) {
				t.Fatalf("%s leaked %q to member: %s", path, secret, rawCtx)
			}
		}
	}
}

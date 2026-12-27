package center

import (
	"encoding/base64"
	"strings"
	"testing"
)

// 小火箭把同一个链接当「订阅」添加时只解析节点列表；未显式指定格式时必须给节点列表，
// 托管 .conf 只经 ?target=shadowrocket（控制台一键导入）输出。
func TestShadowrocketUASubscribeGetsNodeList(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "CNRuleNode",
	}, 200)
	const memberEmail = "cnrule-member@example.test"
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": memberEmail, "password": "MemberPass2026", "all_nodes": true,
	}, 200)
	member := login(t, s, memberEmail, "MemberPass2026")
	links := mustJSON(t, member, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	if len(links) == 0 {
		t.Fatal("expected member link")
	}
	token := links[0].(map[string]any)["token"].(string)
	anon := &testClient{t: t, router: admin.router}
	_ = s
	_ = ctx
	const ua = "Shadowrocket/3564 CFNetwork/3896.300.71.2.4 Darwin/27.3.0 iPhone16,2"

	w := anon.do("GET", "/sub/"+token, nil, map[string]string{"User-Agent": ua})
	if w.Code != 200 {
		t.Fatalf("shadowrocket subscribe = %d %.200s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "[Proxy Group]") {
		t.Fatalf("shadowrocket subscribe without target must not return managed .conf:\n%.300s", w.Body.String())
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(w.Body.String()))
	if err != nil || !strings.Contains(string(raw), "vless://") {
		t.Fatalf("shadowrocket subscribe must be base64 node links: err=%v raw=%.200q", err, string(raw))
	}

	conf := anon.do("GET", "/sub/"+token+"?target=shadowrocket", nil, map[string]string{"User-Agent": ua})
	if conf.Code != 200 || !strings.Contains(conf.Body.String(), "[Proxy Group]") || !strings.Contains(conf.Body.String(), "policy-path=") {
		t.Fatalf("explicit target=shadowrocket must keep managed .conf: %d %.200s", conf.Code, conf.Body.String())
	}
}

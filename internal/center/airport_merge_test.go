package center

import (
	"bytes"
	"context"
	"encoding/base64"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAirportNodesMergedIntoMainSubscription(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	// 在任何 /sub/ 请求触发后台 recordSubCheck 之前先判定本机是否有匹配的 mihomo 二进制，避免并发读写 s.hooks。
	realMihomoBin, realMihomoVer, realMihomoErr := s.subCheckBinaryFn()(s, ctx, "mihomo")
	var mihomoMismatch string
	if realMihomoErr == nil && realMihomoBin != "" {
		if ok, reason := testExecutableMatchesHost(realMihomoBin); !ok {
			mihomoMismatch = reason
			realMihomoBin = ""
		}
	}
	var stubCheckCalled atomic.Bool
	if mihomoMismatch != "" {
		t.Logf("mihomo 实检：未执行（二进制与当前平台 %s/%s 不匹配：%s）", runtime.GOOS, runtime.GOARCH, mihomoMismatch)
	} else if realMihomoErr != nil || realMihomoBin == "" {
		t.Logf("mihomo 实检：未执行（测试环境无可用 mihomo 二进制: %v）", realMihomoErr)
		s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) {
			return "stub-mihomo", "test", nil
		}
		s.hooks.subCheckRun = func(_ context.Context, _, kernel, _ string, body []byte) ([]byte, error) {
			if kernel == "mihomo" && bytes.Contains(body, []byte(subout.GroupAirportAuto)) {
				stubCheckCalled.Store(true)
			}
			return nil, nil
		}
	}
	s.GeoDB = fakeGeo{"203.0.113.1": {Country: "HK"}}

	// 自建节点（ss2022 无需证书，默认名含 VPS 名以验证普通用户脱敏）
	device := s.Store.Ent.Gate.GetX(ctx, int(g.id))
	s.Store.Ent.Gate.UpdateOneID(device.ID).SetName("SECRET-VPS").ExecX(ctx)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true,
	}, 200)
	nodeID := int(n["id"].(float64))
	device = s.Store.Ent.Gate.GetX(ctx, int(g.id))
	s.Store.Ent.Gate.UpdateOneID(device.ID).
		SetLastSeenAt(time.Now()).
		SetAppliedRevision(device.ConfigRevision).
		SetKernelsRunning(map[string]string{"xray": "test", "sing-box": "test"}).
		SetListeningPorts([]map[string]any{{"port": n["port"]}}).
		ExecX(ctx)

	// 订阅源机场节点（包含敏感 URL / Remark / UserInfo 与节点名）
	secretURL := "https://secret-airport.example/sub?token=ultra-secret-token"
	secretRemark := "PRIVATE-SOURCE-REMARK"
	secretUserInfo := "upload=1; download=2; total=100; expire=1900000000"
	src := s.Store.Ent.SubSource.Create().
		SetName("SecretAirport").
		SetURL(secretURL).
		SetRemark(secretRemark).
		SetUserInfo(secretUserInfo).
		SetEnabled(true).
		SaveX(ctx)
	srcURI := "trojan://ap-pass@198.51.100.10:443?sni=ap.example&remarks=" + secretRemark + "#剩余流量:10GB|到期2028-01-01|" + secretURL
	if err := s.syncSourceCatalog(ctx, src.ID, []string{srcURI}); err != nil {
		t.Fatal(err)
	}
	srcRow := s.Store.Ent.Resource.Query().Where(resource.KindEQ(catalogSourceKind), resource.OwnerIDEQ(src.ID)).OnlyX(ctx)
	srcRef := "source:" + itoa(srcRow.ID)
	mustJSON(t, admin, "PUT", "/api/v1/admin/node-catalog/source/"+itoa(srcRow.ID)+"/selection", map[string]any{"selected": true}, 204)

	// 手动机场节点（trojan 与未授权节点）
	manual := s.Store.Ent.SubNode.Create().
		SetName("MANUAL-SECRET-NAME-剩余流量").
		SetURL("trojan://man-pass@198.51.100.11:443?sni=man.example#MANUAL-SECRET-REMARK").
		SetEnabled(true).
		SaveX(ctx)
	manualRef := "manual:" + itoa(manual.ID)

	unauthManual := s.Store.Ent.SubNode.Create().
		SetName("OTHER-USER-MANUAL").
		SetURL("trojan://other-pass@198.51.100.12:443?sni=other.example#OTHER-SECRET").
		SetEnabled(true).
		SaveX(ctx)
	unauthRef := "manual:" + itoa(unauthManual.ID)

	// 创建普通用户并授权自建节点 + 2 个机场节点（不含 unauthManual）
	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "merge-member@example.test", "password": "MergePass2026!", "all_nodes": false, "node_ids": []int{nodeID}, "unlimited": true,
	}, 200)
	uid := int(uResp["id"].(float64))
	catBase := "/api/v1/admin/users/" + itoa(uid) + "/node-catalog"
	catView := mustJSON(t, admin, "GET", catBase, nil, 200)
	mustJSON(t, admin, "PUT", catBase+"/grants", map[string]any{
		"refs":     []string{"node:" + itoa(nodeID), srcRef, manualRef},
		"revision": catView["revision"],
	}, 204)

	// 给普通用户配置一个含机场节点的自建分组与自定义规则
	u := s.Store.Ent.User.GetX(ctx, uid)
	pol := mustLoadPolicy(t, u)
	pol.Groups = []contracts.ProxyGroup{
		{ID: 1, Name: "混合组", Kind: "select", Members: []string{"node:" + itoa(nodeID), srcRef, manualRef}, IntervalSeconds: 300, ToleranceMS: 50},
	}
	pol.Custom.Entries = []contracts.CustomEntry{
		{ID: "rule-ap", Kind: "domain", Value: "airport-only.example", Target: "airport-auto", Enabled: true},
	}
	s.Store.Ent.User.UpdateOneID(uid).SetProxyPolicy(mustPolicyMap(t, pol)).ExecX(ctx)

	member := login(t, s, "merge-member@example.test", "MergePass2026!")
	links := mustJSON(t, member, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	token := links[0].(map[string]any)["token"].(string)

	// 7 种格式拉取：普通用户脱敏、含「机场 · 自动」、不含于「自动选择」、自建分组含机场节点、连续两次逐字节一致
	forbidden := []string{secretURL, "ultra-secret-token", secretRemark, secretUserInfo, "剩余流量", "到期2028", "MANUAL-SECRET-NAME", "MANUAL-SECRET-REMARK", "SECRET-VPS"}
	targets := []string{"clash", "singbox", "surge", "loon", "quanx", "shadowrocket", "egern"}
	for _, target := range targets {
		w1 := member.do("GET", "/sub/"+token+"?target="+target, nil, nil)
		if w1.Code != 200 {
			t.Fatalf("target=%s status=%d body=%s", target, w1.Code, w1.Body.String())
		}
		w2 := member.do("GET", "/sub/"+token+"?target="+target, nil, nil)
		if w2.Code != 200 {
			t.Fatalf("target=%s second status=%d body=%s", target, w2.Code, w2.Body.String())
		}
		if !bytes.Equal(w1.Body.Bytes(), w2.Body.Bytes()) {
			t.Fatalf("target=%s body drifted across consecutive renders", target)
		}
		body := w1.Body.String()
		for _, bad := range forbidden {
			if strings.Contains(body, bad) {
				t.Fatalf("target=%s leaked %q in member subscription:\n%s", target, bad, body)
			}
		}
		if !strings.Contains(body, subout.GroupAirportAuto) {
			t.Fatalf("target=%s missing %q group:\n%s", target, subout.GroupAirportAuto, body)
		}
	}

	// 精确校验 clash 结构：自动选择不含机场节点；机场 · 自动成员按 Ref 稳定编号；混合组含机场节点
	clashResp := member.do("GET", "/sub/"+token+"?target=clash", nil, nil)
	var clashDoc struct {
		Groups []struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal(clashResp.Body.Bytes(), &clashDoc); err != nil {
		t.Fatalf("unmarshal clash yaml: %v", err)
	}
	groupsByName := map[string][]string{}
	for _, gr := range clashDoc.Groups {
		groupsByName[gr.Name] = gr.Proxies
	}
	airportMembers := groupsByName[subout.GroupAirportAuto]
	if len(airportMembers) != 2 {
		t.Fatalf("clash %q members=%v, want 2 airport nodes", subout.GroupAirportAuto, airportMembers)
	}
	for _, m := range airportMembers {
		if !strings.HasPrefix(m, "机场 · Trojan") {
			t.Fatalf("unexpected member airport name %q", m)
		}
	}
	if slices.ContainsFunc(groupsByName[subout.GroupAuto], func(name string) bool { return strings.Contains(name, "机场") }) {
		t.Fatalf("clash %q leaked airport nodes: %v", subout.GroupAuto, groupsByName[subout.GroupAuto])
	}
	mixed := groupsByName["混合组"]
	for _, m := range airportMembers {
		if !slices.Contains(mixed, m) {
			t.Fatalf("clash 混合组 missing airport member %q: %v", m, mixed)
		}
	}

	// 复用 subCheckBinaryFn / subCheckRunFn 验证检查入口链路；平台不匹配时显式 Skip，不再切换到恒过 stub 冒充绿灯。
	t.Run("mihomo_real_check", func(t *testing.T) {
		if mihomoMismatch != "" {
			t.Skipf("二进制与当前平台 %s/%s 不匹配：%s，未实检", runtime.GOOS, runtime.GOARCH, mihomoMismatch)
		}
		if realMihomoErr == nil && realMihomoBin != "" {
			t.Logf("mihomo 实检：已执行 bin=%s ver=%s", realMihomoBin, realMihomoVer)
			if res := s.checkSubscription(ctx, "clash", clashResp.Body.Bytes()); res.Status != "passed" {
				t.Fatalf("mihomo real check failed: %+v", res)
			}
		} else {
			if res := s.checkSubscription(ctx, "clash", clashResp.Body.Bytes()); res.Status != "passed" || !stubCheckCalled.Load() {
				t.Fatalf("subCheck hook failed: res=%+v called=%v", res, stubCheckCalled.Load())
			}
		}
	})

	// 管理员拉订阅可以看到机场节点原名
	adminCat := mustJSON(t, admin, "GET", "/api/v1/admin/node-catalog", nil, 200)
	adminUser := s.Store.Ent.User.Query().FirstX(ctx)
	adminCatBase := "/api/v1/admin/users/" + itoa(adminUser.ID) + "/node-catalog"
	adminView := mustJSON(t, admin, "GET", adminCatBase, nil, 200)
	mustJSON(t, admin, "PUT", adminCatBase+"/grants", map[string]any{
		"refs":     []string{"node:" + itoa(nodeID), srcRef, manualRef},
		"revision": adminView["revision"],
	}, 204)
	_ = adminCat
	adminLinks := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	adminToken := adminLinks[0].(map[string]any)["token"].(string)
	adminClash := admin.do("GET", "/sub/"+adminToken+"?target=clash", nil, nil)
	if adminClash.Code != 200 || !strings.Contains(adminClash.Body.String(), "MANUAL-SECRET-NAME-剩余流量") {
		t.Fatalf("admin should see original airport node name, status=%d body=%s", adminClash.Code, adminClash.Body.String())
	}

	// GET /api/v1/proxy：types 含 external:trojan，ranking 不含机场节点，layout 含「机场 · 自动」
	proxyView := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	foundExtType := false
	for _, raw := range proxyView["types"].([]any) {
		item := raw.(map[string]any)
		if item["key"] == "external:trojan" {
			foundExtType = true
			if item["label"] != "Trojan" {
				t.Fatalf("external:trojan label=%v, want Trojan", item["label"])
			}
			for _, nr := range item["nodes"].([]any) {
				if strings.Contains(mustString(nr), secretRemark) || strings.Contains(mustString(nr), secretURL) {
					t.Fatalf("member proxy type view leaked airport secret: %v", nr)
				}
			}
		}
	}
	if !foundExtType {
		t.Fatalf("proxy types missing external:trojan: %v", proxyView["types"])
	}
	for _, raw := range proxyView["ranking"].([]any) {
		item := raw.(map[string]any)
		ref, _ := item["ref"].(string)
		if subout.IsAirportRef(ref) {
			t.Fatalf("proxy ranking leaked airport node: %v", item)
		}
	}

	// PUT /api/v1/proxy：保存策略时引用未授权机场 ref -> 422 且含中文原因
	polNow := proxyView["policy"].(map[string]any)
	rev := int(polNow["revision"].(float64))
	badResp := mustJSON(t, member, "PUT", "/api/v1/proxy", map[string]any{
		"revision":     rev,
		"disabled":     []string{},
		"hidden_lines": []string{unauthRef},
		"auto":         map[string]any{"refresh_minutes": 60},
	}, 422)
	if !strings.Contains(mustString(badResp), "未授权") {
		t.Fatalf("expected Chinese unauthorized reason on 422, got %v", badResp)
	}

	// 已授权机场 ref 允许保存，且禁用 external:trojan 后机场节点从订阅消失
	saved := mustJSON(t, member, "PUT", "/api/v1/proxy", map[string]any{
		"revision":     rev,
		"disabled":     []string{"external:trojan"},
		"hidden_lines": []string{manualRef},
		"auto":         map[string]any{"refresh_minutes": 60},
	}, 200)
	_ = saved
	disabledClash := member.do("GET", "/sub/"+token+"?target=clash", nil, nil)
	if disabledClash.Code != 200 || strings.Contains(disabledClash.Body.String(), subout.GroupAirportAuto) {
		t.Fatalf("disabling external:trojan should remove airport group, status=%d body=%s", disabledClash.Code, disabledClash.Body.String())
	}
}

func TestRewriteExternalLinkNamePreservesIdentity(t *testing.T) {
	parallelTest(t)
	vmessJSON := `{"v":"2","ps":"剩余流量:10GB|https://secret.example","add":"203.0.113.20","port":"443","id":"11111111-1111-1111-1111-111111111111","aid":"0","net":"tcp","type":"none","tls":"tls"}`
	rawVMess := "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON))
	gotVMess, err := rewriteExternalLinkName(rawVMess, "机场 · VMess")
	if err != nil {
		t.Fatalf("rewrite vmess failed: %v", err)
	}
	if subscription.InventoryIdentity(gotVMess) != subscription.InventoryIdentity(rawVMess) {
		t.Fatal("vmess rewrite changed inventory identity")
	}
	parsedVMess, err := subscription.ParseLink(gotVMess)
	if err != nil || parsedVMess.Remark != "机场 · VMess" {
		t.Fatalf("parsed vmess=%+v err=%v", parsedVMess, err)
	}
	if rawJSON, err := decodeBase64Flexible(strings.TrimPrefix(gotVMess, "vmess://")); err != nil || strings.Contains(string(rawJSON), "secret.example") {
		t.Fatalf("vmess payload still leaked secret: %s err=%v", string(rawJSON), err)
	}

	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	rawSSR := "ssr://" + enc("203.0.113.21:443:origin:aes-256-cfb:plain:"+enc("pw")+"/?remarks="+enc("剩余流量")+"&group="+enc("https://secret.example"))
	gotSSR, err := rewriteExternalLinkName(rawSSR, "机场 · SSR")
	if err != nil {
		t.Fatalf("rewrite ssr failed: %v", err)
	}
	if subscription.InventoryIdentity(gotSSR) != subscription.InventoryIdentity(rawSSR) {
		t.Fatal("ssr rewrite changed inventory identity")
	}
	parsedSSR, err := subscription.ParseLink(gotSSR)
	if err != nil || parsedSSR.Remark != "机场 · SSR" {
		t.Fatalf("parsed ssr=%+v err=%v", parsedSSR, err)
	}
	decodedSSR, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(gotSSR, "ssr://"))
	if strings.Contains(string(decodedSSR), "group=") {
		t.Fatalf("ssr rewrite leaked group param: %s", string(decodedSSR))
	}

	rawTrojan := "trojan://pass@203.0.113.22:443?sni=ex.example&remarks=SECRET-QUERY#SECRET-FRAG"
	gotTrojan, err := rewriteExternalLinkName(rawTrojan, "机场 · Trojan")
	if err != nil {
		t.Fatalf("rewrite trojan failed: %v", err)
	}
	if subscription.InventoryIdentity(gotTrojan) != subscription.InventoryIdentity(rawTrojan) {
		t.Fatal("trojan rewrite changed inventory identity")
	}
	if strings.Contains(gotTrojan, "SECRET-QUERY") || strings.Contains(gotTrojan, "SECRET-FRAG") {
		t.Fatalf("trojan rewrite leaked secret: %s", gotTrojan)
	}
}

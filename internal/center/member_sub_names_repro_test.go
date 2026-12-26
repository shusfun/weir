package center

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
)

func setupMemberSubNamesFixture(t *testing.T) (*Server, *testClient, *testClient, string, int, string, int) {
	t.Helper()
	s, admin, fg := setupGate(t)
	fg.serveActions(t, s, nil)
	gid := int(fg.id)
	s.GeoDB = fakeGeo{
		"203.0.113.50": {IP: "203.0.113.50", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "SECRET-HK-ORG", ASN: 64500},
		"198.51.100.5": {IP: "198.51.100.5", Lat: 35.7, Lon: 139.7, City: "东京", Country: "JP", Org: "SECRET-JP-ORG", ASN: 64501},
		"198.51.100.9": {IP: "198.51.100.9", Lat: 37.7, Lon: -122.4, City: "旧金山", Country: "US", Org: "OWN-US-ORG", ASN: 64509},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "SECRET-GATE",
		"public_host": "203.0.113.50",
	}, 200)

	exDirect, err := s.directExit(t.Context(), s.Store.Ent, gid)
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Exit.UpdateOneID(exDirect.ID).SetRemark("SECRET-DIRECT-REMARK").ExecX(t.Context())

	// 节点 1：默认直连节点（名字等于 "SECRET-GATE VLESS REALITY"）。
	nDefaultDirect := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "SECRET-GATE VLESS REALITY",
	}, 200)
	// 节点 2：含 VPS 名的非精确预设名直连节点（同协议，验证避让与脱敏）。
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "SECRET-GATE 备线",
	}, 200)
	// 节点 3：管理员显式命名的直连节点（不含 VPS 名）。
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "ExplicitDirectNode",
	}, 200)
	// 节点 4：默认名节点，挂管理员 SOCKS5 出口（带 SECRET-REMARK）。
	nDefaultSocks := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "",
		"exit": map[string]any{"kind": "socks5", "remark": "SECRET-REMARK", "address": "198.51.100.5", "port": 1080},
	}, 200)
	socksExitID := int(nDefaultSocks["exit_id"].(float64))
	s.saveLocatedProbe(t.Context(), exitOwner(socksExitID), "gate", gid, &exitProbe{OK: true, Mode: "proxy", ExitIP: "198.51.100.5", At: time.Now()})
	// 节点 5：显式命名节点，挂另一个管理员 SOCKS5 出口（带 SECRET-REMARK-2）。
	nExplicitSocks := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "ExplicitSocksNode",
		"exit": map[string]any{"kind": "socks5", "remark": "SECRET-REMARK-2", "address": "198.51.100.5", "port": 1081},
	}, 200)
	socksExit2ID := int(nExplicitSocks["exit_id"].(float64))
	s.saveLocatedProbe(t.Context(), exitOwner(socksExit2ID), "gate", gid, &exitProbe{OK: true, Mode: "proxy", ExitIP: "198.51.100.5", At: time.Now()})

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "sub-member@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	member := login(t, s, "sub-member@example.test", u["password"].(string))
	member.router = admin.router
	memberID := int(u["id"].(float64))

	// 普通用户自有出口与链式代理：名称和备注应照常显示。
	ownExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(memberID).
		SetKind(entexit.KindSocks5).
		SetRemark("MY-OWN-EXIT-REMARK").
		SetAddress("198.51.100.9").
		SetPort(2080).
		SetTag("exit-own-sub").
		SetEnabled(true).
		SaveX(t.Context())
	s.saveLocatedProbe(t.Context(), exitOwner(ownExit.ID), "gate", gid, &exitProbe{OK: true, Mode: "proxy", ExitIP: "198.51.100.9", At: time.Now()})
	entryNodeID := int(nDefaultDirect["id"].(float64))
	s.Store.Ent.Chain.Create().
		SetUserID(memberID).SetEntryNodeID(entryNodeID).SetExitID(ownExit.ID).SetName("MY-OWN-CHAIN").SetEnabled(true).SaveX(t.Context())

	memberLink := mustJSON(t, member, "POST", "/api/v1/me/links", map[string]any{"name": "成员订阅", "all_nodes": true}, 200)
	adminLinks := mustJSON(t, admin, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	adminLinkMap := adminLinks[0].(map[string]any)

	if err := s.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}

	return s, admin, member,
		memberLink["token"].(string), int(memberLink["id"].(float64)),
		adminLinkMap["token"].(string), int(adminLinkMap["id"].(float64))
}

func extractClashProxyNames(t *testing.T, body []byte) []string {
	t.Helper()
	var doc struct {
		Proxies []struct {
			Name string `yaml:"name"`
		} `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("unmarshal clash yaml: %v\n%s", err, body)
	}
	names := make([]string, 0, len(doc.Proxies))
	for _, p := range doc.Proxies {
		names = append(names, p.Name)
	}
	slices.Sort(names)
	return names
}

func isSubscriptionInfoURI(u *url.URL) bool {
	return u != nil && u.Scheme == "trojan" && u.User != nil && u.User.Username() == "weir-info" && u.Host == "127.0.0.1:1"
}

func extractBase64Remarks(t *testing.T, body []byte) []string {
	t.Helper()
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(body)))
	if err != nil {
		t.Fatalf("decode base64: %v\n%s", err, body)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(decoded)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		u, err := url.Parse(line)
		if err != nil {
			t.Fatalf("parse uri %q: %v", line, err)
		}
		if isSubscriptionInfoURI(u) {
			continue
		}
		names = append(names, u.Fragment)
	}
	slices.Sort(names)
	return names
}

func TestMemberSubscriptionRedactsGateAndAdminRemark(t *testing.T) {
	parallelTest(t)
	_, _, member, memberToken, memberLinkID, _, _ := setupMemberSubNamesFixture(t)
	secrets := []string{
		"SECRET-GATE",
		"SECRET-REMARK",
		"SECRET-REMARK-2",
		"SECRET-DIRECT-REMARK",
	}

	var subClashNames []string
	for _, target := range []string{"clash", "singbox", "base64"} {
		t.Run("sub/"+target, func(t *testing.T) {
			w := member.do("GET", "/sub/"+memberToken+"?target="+target, nil, nil)
			if w.Code != 200 {
				t.Fatalf("/sub target=%s status=%d body=%s", target, w.Code, w.Body)
			}
			body := w.Body.Bytes()
			text := string(body)
			if target == "base64" {
				decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
				if err != nil {
					t.Fatalf("decode base64: %v", err)
				}
				text = string(decoded)
			}
			for _, secret := range secrets {
				if strings.Contains(text, secret) {
					t.Fatalf("/sub/%s leaked %q:\n%s", target, secret, text)
				}
			}

			switch target {
			case "clash":
				subClashNames = extractClashProxyNames(t, body)
				for _, want := range []string{"🇭🇰 香港 · ExplicitDirectNode", "🇯🇵 日本 · ExplicitSocksNode", "🇺🇸 美西 · MY-OWN-EXIT-REMARK"} {
					if !slices.Contains(subClashNames, want) {
						t.Fatalf("clash missing expected name %q, got %q", want, subClashNames)
					}
				}
				if !strings.Contains(text, "自动选择") {
					t.Fatalf("clash proxy group name changed unexpectedly:\n%s", text)
				}
			case "singbox":
				var doc struct {
					Outbounds []struct {
						Tag string `json:"tag"`
					} `json:"outbounds"`
				}
				if err := json.Unmarshal(body, &doc); err != nil {
					t.Fatalf("unmarshal singbox: %v", err)
				}
				tags := make([]string, 0, len(doc.Outbounds))
				for _, o := range doc.Outbounds {
					tags = append(tags, o.Tag)
				}
				for _, want := range []string{"🇭🇰 香港 · ExplicitDirectNode", "🇯🇵 日本 · ExplicitSocksNode", "🇺🇸 美西 · MY-OWN-EXIT-REMARK"} {
					if !slices.Contains(tags, want) {
						t.Fatalf("singbox missing expected tag %q, got %q", want, tags)
					}
				}
			case "base64":
				remarks := extractBase64Remarks(t, body)
				for _, want := range []string{"🇭🇰 香港 · ExplicitDirectNode", "🇯🇵 日本 · ExplicitSocksNode", "🇺🇸 美西 · MY-OWN-EXIT-REMARK"} {
					if !slices.Contains(remarks, want) {
						t.Fatalf("base64 missing expected remark %q, got %q", want, remarks)
					}
				}
			}
		})

		t.Run("preview/"+target, func(t *testing.T) {
			res := mustJSON(t, member, "GET", "/api/v1/proxy/preview?link_id="+itoa(memberLinkID)+"&target="+target, nil, 200)
			bodyStr := res["body"].(string)
			text := bodyStr
			if target == "base64" {
				decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
				if err != nil {
					t.Fatalf("decode preview base64: %v", err)
				}
				text = string(decoded)
			}
			for _, secret := range secrets {
				if strings.Contains(text, secret) {
					t.Fatalf("/proxy/preview target=%s leaked %q:\n%s", target, secret, text)
				}
			}
			if target == "clash" {
				previewNames := extractClashProxyNames(t, []byte(bodyStr))
				if !slices.Equal(previewNames, subClashNames) {
					t.Fatalf("preview names %q != sub names %q", previewNames, subClashNames)
				}
			}
		})
	}
}

func TestAdminSubscriptionKeepsGateAndExitRemark(t *testing.T) {
	parallelTest(t)
	_, admin, _, _, _, adminToken, adminLinkID := setupMemberSubNamesFixture(t)

	for _, target := range []string{"clash", "singbox", "base64"} {
		w := admin.do("GET", "/sub/"+adminToken+"?target="+target, nil, nil)
		if w.Code != 200 {
			t.Fatalf("admin /sub target=%s status=%d body=%s", target, w.Code, w.Body)
		}
		text := w.Body.String()
		if target == "base64" {
			text = strings.Join(extractBase64Remarks(t, w.Body.Bytes()), "\n")
		}
		for _, want := range []string{"SECRET-GATE VLESS REALITY", "SECRET-GATE 备线", "ExplicitDirectNode", "SECRET-GATE → SECRET-REMARK", "SECRET-GATE → SECRET-REMARK-2"} {
			if !strings.Contains(text, want) {
				t.Fatalf("admin /sub/%s lost expected text %q:\n%s", target, want, text)
			}
		}
	}

	preview := mustJSON(t, admin, "GET", "/api/v1/proxy/preview?link_id="+itoa(adminLinkID)+"&target=clash", nil, 200)
	previewBody := preview["body"].(string)
	for _, want := range []string{"SECRET-GATE VLESS REALITY", "SECRET-GATE 备线", "ExplicitDirectNode", "SECRET-GATE → SECRET-REMARK", "SECRET-GATE → SECRET-REMARK-2"} {
		if !strings.Contains(previewBody, want) {
			t.Fatalf("admin /proxy/preview lost expected text %q:\n%s", want, previewBody)
		}
	}
}

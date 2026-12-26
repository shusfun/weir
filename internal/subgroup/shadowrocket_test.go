package subgroup

import (
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestShadowrocketTargetDetection(t *testing.T) {
	cases := []struct {
		ua    string
		query string
		want  string
	}{
		{"Shadowrocket/2.2.50 CFNetwork/1496.0.7 Darwin/23.5.0", "", "shadowrocket"},
		{"curl/8.4.0", "target=shadowrocket", "shadowrocket"},
		{"curl/8.4.0", "shadowrocket=1", "shadowrocket"},
		// policy-path 回调必须保留显式 base64，不回环到 .conf
		{"Shadowrocket/2.2.50 CFNetwork/1496.0.7 Darwin/23.5.0", "target=base64&group=PROXY", "base64"},
		{"Shadowrocket/2.2.50 CFNetwork/1496.0.7 Darwin/23.5.0", "base64=1", "base64"},
		{"Shadowrocket/2.2.50 CFNetwork/1496.0.7 Darwin/23.5.0", "target=clash", "clash"},
	}
	for _, tc := range cases {
		if got := Target(tc.ua, tc.query); got != tc.want {
			t.Fatalf("Target(%q, %q) = %q, want %q", tc.ua, tc.query, got, tc.want)
		}
	}
}

func TestShadowrocketRenderAndGroupNodes(t *testing.T) {
	nodeList := strings.Join([]string{
		"vless://11111111-1111-1111-1111-111111111111@203.0.113.10:443?encryption=none&security=reality&sni=example.com&fp=chrome&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&type=tcp#HK-Reality",
		"hysteria2://secret-pass@198.51.100.20:8443?sni=hy2.example.com#JP-Hy2",
	}, "\n")

	t.Run("managed_conf_with_policy_path_and_group_fetch", func(t *testing.T) {
		opts := RenderOptions{
			FileName:   "WeirGroup",
			RuleLevel:  "std",
			ManagedURL: "https://weir.example.test/sub/g/tok1234567890abcd",
		}
		body, ct, _, err := Render(nodeList, "shadowrocket", opts, Template{})
		if err != nil {
			t.Fatalf("Render shadowrocket failed: %v", err)
		}
		if ct != "text/plain; charset=utf-8" {
			t.Fatalf("unexpected content-type: %q", ct)
		}
		text := string(body)
		for _, want := range []string{"[General]", "[Proxy Group]", "[Rule]", "policy-path=https://weir.example.test/sub/g/tok1234567890abcd?", "FINAL,"} {
			if !strings.Contains(text, want) {
				t.Fatalf("shadowrocket conf missing %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "[Proxy]\n") {
			t.Fatalf("managed shadowrocket conf should use policy-path instead of inline [Proxy]:\n%s", text)
		}

		// 提取至少一个 policy-path，调用 RenderGroupNodes 验证返回有效 Base64 节点列表。
		checked := 0
		for _, line := range strings.Split(text, "\n") {
			idx := strings.Index(line, "policy-path=")
			if idx < 0 {
				continue
			}
			rest := line[idx+len("policy-path="):]
			if comma := strings.IndexByte(rest, ','); comma >= 0 {
				rest = rest[:comma]
			}
			u, err := url.Parse(strings.TrimSpace(rest))
			if err != nil {
				t.Fatalf("invalid policy-path %q: %v", rest, err)
			}
			if u.Query().Get("target") != "base64" {
				t.Fatalf("policy-path missing target=base64: %q", rest)
			}
			groupName := u.Query().Get("group")
			if groupName == "" {
				t.Fatalf("policy-path missing group param: %q", rest)
			}
			gBody, gCT, err := RenderGroupNodes(nodeList, groupName, opts, Template{})
			if err != nil {
				t.Fatalf("RenderGroupNodes(%q) failed: %v", groupName, err)
			}
			if gCT != "text/plain; charset=utf-8" {
				t.Fatalf("unexpected group content-type: %q", gCT)
			}
			raw, err := base64.StdEncoding.DecodeString(string(gBody))
			if err != nil {
				t.Fatalf("group %q invalid base64: %v", groupName, err)
			}
			if !strings.Contains(string(raw), "://") {
				t.Fatalf("group %q decoded nodes empty: %q", groupName, string(raw))
			}
			checked++
		}
		if checked == 0 {
			t.Fatalf("no policy-path found in shadowrocket conf:\n%s", text)
		}

		if _, _, err := RenderGroupNodes(nodeList, "不存在的分组", opts, Template{}); !errors.Is(err, ErrGroupNotFound) {
			t.Fatalf("expected ErrGroupNotFound, got %v", err)
		}
	})

	t.Run("preview_without_managed_url_renders_conf", func(t *testing.T) {
		body, _, _, err := Render(nodeList, "shadowrocket", RenderOptions{FileName: "Preview", RuleLevel: "std"}, Template{})
		if err != nil {
			t.Fatalf("preview render failed: %v", err)
		}
		text := string(body)
		for _, want := range []string{"[General]", "[Proxy]", "[Proxy Group]", "[Rule]", "vless://", "hysteria2://"} {
			if !strings.Contains(text, want) {
				t.Fatalf("preview shadowrocket conf missing %q:\n%s", want, text)
			}
		}
	})

	t.Run("yaml_template_rejected_and_empty_rejected", func(t *testing.T) {
		if _, _, _, err := Render(nodeList, "shadowrocket", RenderOptions{}, Template{Kind: "custom", Text: "proxies: []", INI: false}); err == nil {
			t.Fatal("expected non-INI template rejection for shadowrocket")
		}
		if _, _, _, err := Render("# comment only\n", "shadowrocket", RenderOptions{}, Template{}); err == nil {
			t.Fatal("expected empty_output error for empty node list")
		}
	})
}

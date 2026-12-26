package sub

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	js "github.com/shusfun/weir/internal/sub/jscompat"
	"github.com/shusfun/weir/internal/subout"
)

func assertSingboxFullSampleFields(t *testing.T, name, out string) {
	t.Helper()
	var doc struct {
		DNS struct {
			Servers []struct {
				Tag    string `json:"tag"`
				Detour string `json:"detour"`
			} `json:"servers"`
		} `json:"dns"`
		Outbounds []struct {
			Tag               string `json:"tag"`
			Type              string `json:"type"`
			CongestionControl string `json:"congestion_control"`
			TLS               *struct {
				Reality *struct {
					Enabled bool `json:"enabled"`
				} `json:"reality"`
				UTLS *struct {
					Enabled bool `json:"enabled"`
				} `json:"utls"`
			} `json:"tls"`
			Transport *struct {
				Type string `json:"type"`
			} `json:"transport"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("[%s] invalid JSON: %v", name, err)
	}
	for _, s := range doc.DNS.Servers {
		if strings.HasPrefix(s.Tag, "dns-cn-") && strings.EqualFold(s.Detour, "DIRECT") {
			t.Errorf("[%s] domestic dns server %q must not set deprecated detour=%q", name, s.Tag, s.Detour)
		}
	}
	for _, ob := range doc.Outbounds {
		if ob.Type == "snell" {
			t.Errorf("[%s] outbound %q uses unsupported type=snell", name, ob.Tag)
		}
		if ob.Type == "wireguard" {
			t.Errorf("[%s] outbound %q uses removed outbound type=wireguard (must be in endpoints)", name, ob.Tag)
		}
		if ob.Type == "block" {
			t.Errorf("[%s] outbound %q uses removed type=block", name, ob.Tag)
		}
		if ob.Type == "vmess" && ob.CongestionControl != "" {
			t.Errorf("[%s] vmess outbound %q must not set unknown field congestion_control=%q", name, ob.Tag, ob.CongestionControl)
		}
		if (ob.Type == "socks" || ob.Type == "shadowsocks") && ob.TLS != nil {
			t.Errorf("[%s] %s outbound %q must not set unknown field tls", name, ob.Type, ob.Tag)
		}
		if ob.TLS != nil && ob.TLS.Reality != nil && ob.TLS.Reality.Enabled && (ob.TLS.UTLS == nil || !ob.TLS.UTLS.Enabled) {
			t.Errorf("[%s] reality outbound %q must enable uTLS", name, ob.Tag)
		}
		if ob.Transport != nil && (ob.Transport.Type == "tcp" || ob.Transport.Type == "xhttp" || ob.Transport.Type == "h2") {
			t.Errorf("[%s] outbound %q uses unsupported transport.type=%q", name, ob.Tag, ob.Transport.Type)
		}
	}
}

func TestSingboxFullSampleLinksNoUnsupportedFields(t *testing.T) {
	nodeList := strings.Join(sampleLinks, "\n")
	builtin, builtinWarnings := GenerateBuiltinSingboxConfig(nodeList, js.Obj("ruleLevel", "std"))
	ini, iniWarnings := RenderSingboxFromIniTemplate(GetBuiltinTemplate("clash_weir_minimal").Content, js.Obj("nodeList", nodeList))
	proxies := objs(URLsToClashProxies(sampleLinks, nil))
	model, modelWarnings := RenderSingboxFromTemplateModel(BuildIniTemplateModel(GetBuiltinTemplate("clash_weir_minimal").Content, js.Obj("proxies", proxies)), nil)

	for _, want := range []string{"sing-box 不支持 xhttp，已跳过该节点", "sing-box 不支持 snell，已跳过该节点", "sing-box 不支持 socks5-tls，已跳过该节点"} {
		if !containsWarning(builtinWarnings, want) {
			t.Errorf("builtin warnings missing %q: %+v", want, builtinWarnings)
		}
	}
	for _, want := range []string{"sing-box 不支持 xhttp，已跳过该节点", "sing-box 不支持 snell，已跳过该节点", "sing-box 不支持 h2，已跳过该节点"} {
		if !containsWarning(iniWarnings, want) {
			t.Errorf("ini warnings missing %q: %+v", want, iniWarnings)
		}
		if !containsWarning(modelWarnings, want) {
			t.Errorf("model warnings missing %q: %+v", want, modelWarnings)
		}
	}

	assertSingboxFullSampleFields(t, "builtin", builtin)
	assertSingboxFullSampleFields(t, "ini", ini)
	assertSingboxFullSampleFields(t, "model", model)

	if dir := os.Getenv("WEIR_SINGBOX_SAMPLE_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]string{
			"builtin-sample.json": builtin,
			"ini-sample.json":     ini,
			"model-sample.json":   model,
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func containsWarning(list []subout.RuleImpact, target string) bool {
	for _, w := range list {
		if w.Reason == target {
			return true
		}
	}
	return false
}

package subscription

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func readSettings(t *testing.T, node ParsedLink) Settings {
	t.Helper()
	var cfg Settings
	if err := json.Unmarshal([]byte(node.SettingsJSON), &cfg); err != nil {
		t.Fatalf("decode SettingsJSON %q: %v", node.SettingsJSON, err)
	}
	return cfg
}

func TestDecodeBodyFormats(t *testing.T) {
	sample := "# header comment\r\n  vless://11111111-1111-4111-8111-111111111111@node-a.example:443#alpha\r\n\nnot-a-uri\ntrojan://token@node-b.example:443#beta\n"
	expected := []string{
		"vless://11111111-1111-4111-8111-111111111111@node-a.example:443#alpha",
		"trojan://token@node-b.example:443#beta",
	}
	cases := []struct {
		name  string
		input []byte
		want  []string
	}{
		{name: "plain text", input: []byte(sample), want: expected},
		{name: "std base64", input: []byte(base64.StdEncoding.EncodeToString([]byte(sample))), want: expected},
		{name: "raw url base64 with whitespace", input: []byte("  " + base64.RawURLEncoding.EncodeToString([]byte(sample)) + "\n"), want: expected},
		{name: "blank payload", input: []byte("   \r\n\t "), want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DecodeBody(tc.input); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("DecodeBody() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestParseLinkProtocols(t *testing.T) {
	cases := []struct {
		name         string
		raw          string
		wantProtocol string
		wantAddr     string
		wantPort     int
		wantUser     string
		wantPass     string
		wantRemark   string
		verify       func(t *testing.T, cfg Settings)
	}{
		{
			name:         "vless reality ws with options",
			raw:          "vless://11111111-1111-4111-8111-111111111111:ignored@edge.example:443?security=reality&type=ws&host=cdn.example&path=%2Fstream&flow=xtls-rprx-vision&sni=sni.example&fp=chrome&pbk=KEYVAL&sid=0a1b&alpn=h2,http/1.1#RealityNode",
			wantProtocol: "vless",
			wantAddr:     "edge.example",
			wantPort:     443,
			wantUser:     "11111111-1111-4111-8111-111111111111",
			wantRemark:   "RealityNode",
			verify: func(t *testing.T, cfg Settings) {
				if !cfg.Reality || cfg.TLS || cfg.Network != "ws" || cfg.Host != "cdn.example" || cfg.Path != "/stream" {
					t.Fatalf("unexpected transport/security: %+v", cfg)
				}
				if cfg.Flow != "xtls-rprx-vision" || cfg.SNI != "sni.example" || cfg.Fingerprint != "chrome" || cfg.PublicKey != "KEYVAL" || cfg.ShortID != "0a1b" {
					t.Fatalf("unexpected reality fields: %+v", cfg)
				}
				if !reflect.DeepEqual(cfg.ALPN, []string{"h2", "http/1.1"}) {
					t.Fatalf("ALPN = %#v, want [h2 http/1.1]", cfg.ALPN)
				}
			},
		},
		{
			name:         "trojan explicit tls",
			raw:          "trojan://pass123@tr.example:8443?security=tls&sni=sni.tr.example&fp=firefox#TR",
			wantProtocol: "trojan",
			wantAddr:     "tr.example",
			wantPort:     8443,
			wantPass:     "pass123",
			wantRemark:   "TR",
			verify: func(t *testing.T, cfg Settings) {
				if !cfg.TLS || cfg.Security != "tls" || cfg.SNI != "sni.tr.example" || cfg.Fingerprint != "firefox" {
					t.Fatalf("unexpected trojan settings: %+v", cfg)
				}
			},
		},
		{
			name:         "shadowsocks base64 userinfo",
			raw:          "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:demo-pass")) + "@ss.example:8388#SS",
			wantProtocol: "shadowsocks",
			wantAddr:     "ss.example",
			wantPort:     8388,
			wantUser:     "aes-128-gcm",
			wantPass:     "demo-pass",
			wantRemark:   "SS",
			verify: func(t *testing.T, cfg Settings) {
				if cfg.Method != "aes-128-gcm" || cfg.ShadowTLS != nil {
					t.Fatalf("unexpected ss settings: %+v", cfg)
				}
			},
		},
		{
			name:         "shadowsocks legacy full base64 with shadow-tls v3",
			raw:          "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:demo-pass@stls.example:9443")) + "?plugin=shadow-tls%3Bhost%3Dmask.example%3Bpassword%3Dhandshake%3Bversion%3D3#STLS",
			wantProtocol: "shadowsocks",
			wantAddr:     "stls.example",
			wantPort:     9443,
			wantUser:     "aes-256-gcm",
			wantPass:     "demo-pass",
			wantRemark:   "STLS",
			verify: func(t *testing.T, cfg Settings) {
				want := &ShadowTLSSettings{Host: "mask.example", Password: "handshake", Version: 3}
				if !reflect.DeepEqual(cfg.ShadowTLS, want) || len(cfg.UnsupportedFields) != 0 {
					t.Fatalf("ShadowTLS = %+v, unsupported = %#v", cfg.ShadowTLS, cfg.UnsupportedFields)
				}
			},
		},
		{
			name:         "https default port and implicit tls",
			raw:          "https://alice:bob@proxy.example#WebProxy",
			wantProtocol: "http",
			wantAddr:     "proxy.example",
			wantPort:     443,
			wantUser:     "alice",
			wantPass:     "bob",
			wantRemark:   "WebProxy",
			verify: func(t *testing.T, cfg Settings) {
				if !cfg.TLS || cfg.SNI != "proxy.example" {
					t.Fatalf("unexpected https settings: %+v", cfg)
				}
			},
		},
		{
			name:         "http default port without credentials",
			raw:          "http://plain.example/subpath#HTTP",
			wantProtocol: "http",
			wantAddr:     "plain.example",
			wantPort:     80,
			wantRemark:   "HTTP",
			verify: func(t *testing.T, cfg Settings) {
				if cfg.TLS || !reflect.DeepEqual(cfg.UnsupportedFields, []string{"uri_path"}) {
					t.Fatalf("unexpected http settings: %+v", cfg)
				}
			},
		},
		{
			name:         "tuic forces tls",
			raw:          "tuic://user-id:secret@tuic.example:443?congestion_control=bbr&zero_rtt_handshake=true#TUIC",
			wantProtocol: "tuic",
			wantAddr:     "tuic.example",
			wantPort:     443,
			wantUser:     "user-id",
			wantPass:     "secret",
			wantRemark:   "TUIC",
			verify: func(t *testing.T, cfg Settings) {
				if !cfg.TLS || !cfg.ZeroRTT || cfg.CongestionControl != "bbr" {
					t.Fatalf("unexpected tuic settings: %+v", cfg)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node, err := ParseLink(tc.raw)
			if err != nil {
				t.Fatalf("ParseLink failed: %v", err)
			}
			if node.Protocol != tc.wantProtocol || node.Address != tc.wantAddr || node.Port != tc.wantPort ||
				node.Username != tc.wantUser || node.Password != tc.wantPass || node.Remark != tc.wantRemark {
				t.Fatalf("unexpected node: %+v", node)
			}
			if node.Identity == "" || node.RawLink != tc.raw {
				t.Fatalf("identity or raw link missing: %+v", node)
			}
			tc.verify(t, readSettings(t, node))
		})
	}
}

func TestParseLinkRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: "   "},
		{name: "unsupported scheme", raw: "ftp://example.com:21"},
		{name: "missing port", raw: "vless://uuid@example.com"},
		{name: "missing vless creds", raw: "vless://example.com:443"},
		{name: "tuic missing password", raw: "tuic://only-user@example.com:443"},
		{name: "invalid ss", raw: "ss://not-valid@example.com:8388"},
		{name: "unsupported shadow-tls version", raw: "ss://YWVzLTEyOC1nY206cGFzcw@example.com:8388?plugin=shadow-tls%3Bhost%3Dmask.example%3Bpassword%3Dpw%3Bversion%3D2"},
		{name: "invalid shadow-tls host", raw: "ss://YWVzLTEyOC1nY206cGFzcw@example.com:8388?plugin=shadow-tls%3Bhost%3Dbad/host%3Bpassword%3Dpw%3Bversion%3D3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseLink(tc.raw); err == nil {
				t.Fatalf("expected error for %q", tc.raw)
			}
		})
	}
}

func TestParseLinksCollectsSkipped(t *testing.T) {
	brokenVMess := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"add":"broken.example"}`))
	res, err := ParseLinks([]string{
		"trojan://demo-secret@valid.example:443#valid",
		brokenVMess,
		"mystery://nowhere.example:1234",
	})
	if err != nil {
		t.Fatalf("mixed input returned unexpected error: %v", err)
	}
	if len(res.Nodes) != 1 || len(res.Skipped) != 2 {
		t.Fatalf("got %d nodes and %d skipped, want 1 and 2", len(res.Nodes), len(res.Skipped))
	}
	if res.Skipped[0].Protocol != "vmess" || !strings.Contains(res.Skipped[0].Reason, "invalid vmess") {
		t.Fatalf("unexpected vmess skip: %+v", res.Skipped[0])
	}
	if res.Skipped[1].Protocol != "mystery" {
		t.Fatalf("unexpected scheme skip: %+v", res.Skipped[1])
	}

	_, err = ParseLinks([]string{"mystery://nowhere.example:1234"})
	if err == nil || err.Error() != "no supported subscription links found" {
		t.Fatalf("all-invalid input error = %v, want no supported subscription links found", err)
	}
}

func TestTransportUserAgentAndXPadding(t *testing.T) {
	xhttpLink := "vless://11111111-1111-4111-8111-111111111111@xh.example:443?security=tls&type=xhttp&host=cdn.example&path=%2Fedge&mode=packet-up&User-Agent=Custom%2F2.0&xPaddingBytes=50-200&xPaddingObfsMode=true&xPaddingKey=k&xPaddingHeader=Referer&xPaddingPlacement=queryInHeader#XH"
	xhNode, err := ParseLink(xhttpLink)
	if err != nil {
		t.Fatalf("xhttp parse error: %v", err)
	}
	xhCfg := readSettings(t, xhNode)
	if len(xhCfg.UnsupportedFields) != 0 || xhCfg.UserAgent != "Custom/2.0" || xhCfg.Mode != "packet-up" ||
		xhCfg.XPaddingBytes != "50-200" || xhCfg.XPaddingObfsMode == nil || !*xhCfg.XPaddingObfsMode ||
		xhCfg.XPaddingKey != "k" || xhCfg.XPaddingHeader != "Referer" || xhCfg.XPaddingPlacement != "queryInHeader" {
		t.Fatalf("unexpected xhttp settings: %+v", xhCfg)
	}

	for _, netType := range []string{"ws", "httpupgrade"} {
		t.Run(netType+"_user_agent", func(t *testing.T) {
			n, parseErr := ParseLink("vless://11111111-1111-4111-8111-111111111111@ua.example:443?security=tls&type=" + netType + "&User-Agent=Agent%2F1.0")
			if parseErr != nil {
				t.Fatalf("parse failed: %v", parseErr)
			}
			cfg := readSettings(t, n)
			if cfg.UserAgent != "Agent/1.0" || len(cfg.UnsupportedFields) != 0 {
				t.Fatalf("got UA=%q unsupported=%v", cfg.UserAgent, cfg.UnsupportedFields)
			}
		})
	}

	badQueries := []struct {
		name  string
		query string
	}{
		{name: "invalid xPaddingObfsMode", query: "type=xhttp&xPaddingObfsMode=invalid"},
		{name: "crlf in User-Agent", query: "type=ws&User-Agent=line1%0d%0aInjected"},
	}
	for _, tc := range badQueries {
		t.Run(tc.name, func(t *testing.T) {
			if _, parseErr := ParseLink("vless://11111111-1111-4111-8111-111111111111@bad.example:443?security=tls&" + tc.query); parseErr == nil {
				t.Fatalf("expected parse error for %s", tc.query)
			}
		})
	}

	unsupportedCases := []struct {
		name  string
		query string
		want  []string
	}{
		{name: "xPaddingBytes on ws", query: "type=ws&xPaddingBytes=100-200", want: []string{"xPaddingBytes"}},
		{name: "User-Agent on grpc", query: "type=grpc&User-Agent=Agent%2F1.0", want: []string{"User-Agent"}},
	}
	for _, tc := range unsupportedCases {
		t.Run(tc.name, func(t *testing.T) {
			n, parseErr := ParseLink("vless://11111111-1111-4111-8111-111111111111@unsup.example:443?security=tls&" + tc.query)
			if parseErr != nil {
				t.Fatalf("parse failed: %v", parseErr)
			}
			if got := readSettings(t, n).UnsupportedFields; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("UnsupportedFields = %v, want %v", got, tc.want)
			}
		})
	}
}

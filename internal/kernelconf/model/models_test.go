package model_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/shusfun/weir/internal/kernelconf/model"
)

func TestClientValueFallbacks(t *testing.T) {
	c := model.Client{UUID: "  u-1  ", CredentialID: "  cred-1  ", Password: "  pw-1  "}
	if got := c.CredentialIDValue(); got != "cred-1" {
		t.Fatalf("CredentialIDValue = %q, want cred-1", got)
	}
	if got := c.PasswordValue(); got != "  pw-1  " {
		t.Fatalf("PasswordValue = %q, want untrimmed password", got)
	}

	fallback := model.Client{UUID: "  u-2  ", CredentialID: "   ", Password: "   "}
	if got := fallback.CredentialIDValue(); got != "u-2" {
		t.Fatalf("CredentialIDValue fallback = %q, want u-2", got)
	}
	if got := fallback.PasswordValue(); got != "  u-2  " {
		t.Fatalf("PasswordValue fallback = %q, want untrimmed uuid", got)
	}
}

func TestParseOutboundSettings(t *testing.T) {
	if got := model.ParseOutboundSettings(""); got.Network != "" || got.TLS || got.UDPOverTCP {
		t.Fatalf("empty input must return zero value: %+v", got)
	}
	if got := model.ParseOutboundSettings("   \n\t  "); got.SNI != "" {
		t.Fatalf("whitespace input must return zero value: %+v", got)
	}
	got := model.ParseOutboundSettings(`{"network":"ws","security":"tls","tls":true,"sni":"a.example","alpn":["h2","http/1.1"],"udp_over_tcp":true,"shadowtls_version":3,"mode":"packet-up"}`)
	if got.Network != "ws" || got.Security != "tls" || !got.TLS || got.SNI != "a.example" ||
		!slices.Equal(got.ALPN, []string{"h2", "http/1.1"}) || !got.UDPOverTCP || got.ShadowTLSVersion != 3 || got.Mode != "packet-up" {
		t.Fatalf("unexpected parsed settings: %+v", got)
	}
	if partial := model.ParseOutboundSettings(`{"sni":"kept.example","port":"bad"}`); partial.SNI != "kept.example" {
		t.Fatalf("partial valid field lost: %+v", partial)
	}
	if bad := model.ParseOutboundSettings(`not-json`); bad.Network != "" || bad.SNI != "" {
		t.Fatalf("invalid json must return zero value: %+v", bad)
	}
}

func TestInboundJSONTagContract(t *testing.T) {
	in := model.Inbound{
		ID: 1, UUID: "u", Remark: "r", Protocol: "vless", Core: "xray", Listen: "127.0.0.1", Port: 443,
		Network: "ws", Security: "tls", Enabled: true, WsPath: "/ws", WsHost: "h",
		HTTPUpgradePath: "/hu", HTTPUpgradeHost: "huh", GrpcServiceName: "g",
		RealityDest: "d", RealityServerNames: "sn", RealityShortID: "sid", RealityPrivateKey: "pk", RealityPublicKey: "pub",
		SSMethod: "m", SSPassword: "p", TCPOnly: true, TLSCertFile: "c", CertificateID: 9, TLSKeyFile: "k",
		TLSSNI: "sni", TLSFingerprint: "fp", TLSALPN: "h2", XHTTPPath: "/x", XHTTPMode: "auto",
		Hy2UpMbps: 10, Hy2DownMbps: 20, Hy2Obfs: "salamander", Hy2ObfsPassword: "op", Hy2MPort: "2000-2005",
		TuicCongestionControl: "bbr", TuicZeroRTT: true, WgPrivateKey: "wp", WgAddress: "wa",
		WgPeerPublicKey: "wpp", WgAllowedIPs: "wai", WgEndpoint: "we", WgPresharedKey: "wps", WgMTU: 1380,
		ShadowTLSVersion: 3, ShadowTLSPassword: "sp", Clients: []model.Client{{ID: 2}},
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	required := []string{
		"id", "uuid", "remark", "protocol", "core", "listen", "port", "network", "security", "enabled",
		"ws_path", "ws_host", "httpupgrade_path", "httpupgrade_host", "grpc_service_name",
		"reality_dest", "reality_server_names", "reality_short_id", "reality_private_key", "reality_public_key",
		"ss_method", "ss_password", "tcp_only", "tls_cert_file", "certificate_id", "tls_key_file",
		"tls_sni", "tls_fingerprint", "tls_alpn", "xhttp_path", "xhttp_mode",
		"hy2_up_mbps", "hy2_down_mbps", "hy2_obfs", "hy2_obfs_password", "hy2_mport",
		"tuic_congestion_control", "tuic_zero_rtt", "wg_private_key", "wg_address",
		"wg_peer_public_key", "wg_allowed_ips", "wg_endpoint", "wg_preshared_key", "wg_mtu",
		"shadowtls_version", "shadowtls_password", "clients",
	}
	for _, key := range required {
		if _, ok := m[key]; !ok {
			t.Errorf("missing expected json key %q on Inbound", key)
		}
	}
	if len(m) != len(required) {
		t.Errorf("Inbound json key count = %d, want %d", len(m), len(required))
	}
	if model.OutboundSourceSubscription != "subscription" {
		t.Fatalf("OutboundSourceSubscription = %q", model.OutboundSourceSubscription)
	}
}

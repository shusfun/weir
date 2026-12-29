package center

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
)

func TestPreviewPlaceholderCredentialKnownProtocols(t *testing.T) {
	link := &ent.Link{ID: 10, UserID: 20}
	cases := []struct {
		proto string
		check func(t *testing.T, cred *ent.Credential)
	}{
		{
			proto: "vless",
			check: func(t *testing.T, cred *ent.Credential) {
				if cred.UUID == "" || cred.Password != "" {
					t.Fatalf("vless got uuid=%q password=%q", cred.UUID, cred.Password)
				}
			},
		},
		{
			proto: "vmess",
			check: func(t *testing.T, cred *ent.Credential) {
				if cred.UUID == "" || cred.Password != "" {
					t.Fatalf("vmess got uuid=%q password=%q", cred.UUID, cred.Password)
				}
			},
		},
		{
			proto: "trojan",
			check: func(t *testing.T, cred *ent.Credential) {
				assertHexLen(t, "trojan", cred.Password, 16)
			},
		},
		{
			proto: "hysteria2",
			check: func(t *testing.T, cred *ent.Credential) {
				assertHexLen(t, "hysteria2", cred.Password, 16)
			},
		},
		{
			proto: "anytls",
			check: func(t *testing.T, cred *ent.Credential) {
				assertHexLen(t, "anytls", cred.Password, 16)
			},
		},
		{
			proto: "tuic",
			check: func(t *testing.T, cred *ent.Credential) {
				if cred.UUID == "" {
					t.Fatalf("tuic got empty uuid")
				}
				assertHexLen(t, "tuic", cred.Password, 12)
			},
		},
		{
			proto: "shadowsocks",
			check: func(t *testing.T, cred *ent.Credential) {
				assertBase64Len(t, "shadowsocks", cred.Password, 16)
			},
		},
		{
			proto: "shadowtls",
			check: func(t *testing.T, cred *ent.Credential) {
				assertBase64Len(t, "shadowtls", cred.Password, 16)
			},
		},
		{
			proto: "socks",
			check: func(t *testing.T, cred *ent.Credential) {
				if !strings.HasPrefix(cred.UUID, "u") {
					t.Fatalf("socks got uuid=%q want prefix u", cred.UUID)
				}
				assertHexLen(t, "socks", cred.Password, 12)
			},
		},
		{
			proto: "http",
			check: func(t *testing.T, cred *ent.Credential) {
				if !strings.HasPrefix(cred.UUID, "u") {
					t.Fatalf("http got uuid=%q want prefix u", cred.UUID)
				}
				assertHexLen(t, "http", cred.Password, 12)
			},
		},
		{
			proto: "wireguard",
			check: func(t *testing.T, cred *ent.Credential) {
				assertBase64Len(t, "wireguard", cred.Password, 32)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.proto, func(t *testing.T) {
			cred, err := previewPlaceholderCredential(link, &ent.Node{ID: 30, Protocol: tc.proto})
			if err != nil {
				t.Fatalf("protocol %q returned unexpected error: %v", tc.proto, err)
			}
			if cred == nil {
				t.Fatalf("protocol %q returned nil credential", tc.proto)
			}
			if cred.NodeID != 30 {
				t.Fatalf("protocol %q nodeID=%d want 30", tc.proto, cred.NodeID)
			}
			tc.check(t, cred)
		})
	}
}

func TestPreviewPlaceholderCredentialRejectsUnknownProtocol(t *testing.T) {
	link := &ent.Link{ID: 10, UserID: 20}
	const proto = "unknown-proto"
	cred, err := previewPlaceholderCredential(link, &ent.Node{ID: 30, Protocol: proto})
	if err == nil {
		t.Fatalf("expected unknown protocol %q to return error, got cred=%+v", proto, cred)
	}
	if cred != nil {
		t.Fatalf("expected nil credential for unknown protocol %q, got %+v", proto, cred)
	}
	if !strings.Contains(err.Error(), proto) {
		t.Fatalf("expected error %q to contain protocol %q", err.Error(), proto)
	}
}

func assertHexLen(t *testing.T, proto, val string, wantBytes int) {
	t.Helper()
	b, err := hex.DecodeString(val)
	if err != nil || len(b) != wantBytes {
		t.Fatalf("%s password=%q want %d-byte hex (err=%v len=%d)", proto, val, wantBytes, err, len(b))
	}
}

func assertBase64Len(t *testing.T, proto, val string, wantBytes int) {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(val)
	if err != nil || len(b) != wantBytes {
		t.Fatalf("%s password=%q want %d-byte base64 (err=%v len=%d)", proto, val, wantBytes, err, len(b))
	}
}

package xray_test

import (
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/shusfun/weir/internal/xray"
)

func TestGenerateAndDeriveRealityKey(t *testing.T) {
	priv, pub, err := xray.GenerateRealityKey()
	if err != nil {
		t.Fatalf("GenerateRealityKey: %v", err)
	}
	for label, key := range map[string]string{"private": priv, "public": pub} {
		if len(key) != 43 {
			t.Fatalf("%s key length = %d, want 43 (%q)", label, len(key), key)
		}
		raw, err := base64.RawURLEncoding.DecodeString(key)
		if err != nil {
			t.Fatalf("decode %s key: %v", label, err)
		}
		if len(raw) != 32 {
			t.Fatalf("%s decoded size = %d, want 32", label, len(raw))
		}
	}
	derived, err := xray.DeriveRealityPublicKey(priv)
	if err != nil {
		t.Fatalf("DeriveRealityPublicKey: %v", err)
	}
	if derived != pub {
		t.Fatalf("derived public key = %q, want %q", derived, pub)
	}
}

func TestDeriveRealityPublicKeyRFC7748Vector(t *testing.T) {
	// RFC 7748 Section 6.1 test vector for X25519 scalar multiplication.
	privRaw, err := hex.DecodeString("77076d0a7318a57d3c16c17251b26645df4c2f87ebc0992ab177fba51db92c2a")
	if err != nil {
		t.Fatal(err)
	}
	wantRaw, err := hex.DecodeString("8520f0098930a754748b7ddcb43ef75a0dbf3a0d26381af4eba4a98eaa9b4e6a")
	if err != nil {
		t.Fatal(err)
	}
	priv := base64.RawURLEncoding.EncodeToString(privRaw)
	want := base64.RawURLEncoding.EncodeToString(wantRaw)

	got, err := xray.DeriveRealityPublicKey(priv)
	if err != nil {
		t.Fatalf("DeriveRealityPublicKey: %v", err)
	}
	if got != want {
		t.Fatalf("derived public key = %q, want %q", got, want)
	}
}

func TestDeriveRealityPublicKeyRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		key  string
	}{
		{"empty", ""},
		{"invalid_base64", "%%%not-base64%%%"},
		{"short_scalar", base64.RawURLEncoding.EncodeToString(make([]byte, 16))},
		{"long_scalar", base64.RawURLEncoding.EncodeToString(make([]byte, 33))},
		{"padded_base64", base64.URLEncoding.EncodeToString(make([]byte, 32))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := xray.DeriveRealityPublicKey(tc.key); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestRealityKeyPureGoWithoutExternalCLI(t *testing.T) {
	emptyDir := filepath.Join(t.TempDir(), "no-bin")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", emptyDir)

	priv, pub, err := xray.GenerateRealityKey()
	if err != nil {
		t.Fatalf("GenerateRealityKey with empty PATH: %v", err)
	}
	got, err := xray.DeriveRealityPublicKey(priv)
	if err != nil {
		t.Fatalf("DeriveRealityPublicKey with empty PATH: %v", err)
	}
	if got != pub {
		t.Fatalf("derived = %q, want %q", got, pub)
	}
}

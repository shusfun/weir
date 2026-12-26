package sub

import (
	"strings"
	"testing"
)

func TestEgernPreviewWarningsForTLSFingerprint(t *testing.T) {
	nodeList := strings.Join([]string{
		"# 注释行",
		"",
		"vless://b831381d-6324-4d53-ad4f-8cda48b30811@203.0.113.10:443?security=reality&sni=example.com&fp=chrome&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=01020304#HK-Chrome",
		"trojan://secret@203.0.113.11:443?sni=example.com&fp=firefox#JP-Firefox",
		"trojan://secret@203.0.113.12:443?sni=example.com#SG-Plain",
		"not-a-valid-uri",
	}, "\n")

	out, warnings, ok, err := TransformBuiltinSubscription(nodeList, "egern", nil)
	if err != nil || !ok {
		t.Fatalf("TransformBuiltinSubscription(egern) failed: ok=%v err=%v", ok, err)
	}
	if strings.TrimSpace(out) == "" {
		t.Fatal("TransformBuiltinSubscription(egern) returned empty output")
	}
	if len(warnings) != 2 {
		t.Fatalf("expected 2 Egern TLS fingerprint warnings, got %d: %+v", len(warnings), warnings)
	}
	wantNames := []string{"HK-Chrome", "JP-Firefox"}
	for i, want := range wantNames {
		if warnings[i].Name != want {
			t.Errorf("warnings[%d].Name = %q, want %q", i, warnings[i].Name, want)
		}
		if warnings[i].Reason != "Egern 不支持 TLS 指纹，已按客户端默认输出。" {
			t.Errorf("warnings[%d].Reason = %q, want Egern TLS fingerprint reason", i, warnings[i].Reason)
		}
	}
}

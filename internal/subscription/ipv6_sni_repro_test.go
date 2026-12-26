package subscription

import (
	"encoding/json"
	"testing"
)

func TestSub19TLSIPv6LiteralNotFilledIntoSNI(t *testing.T) {
	link := "trojan://pw@[2001:db8::1]:443#ipv6"
	parsed, err := ParseLinks([]string{link})
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Nodes) != 1 {
		t.Fatalf("expected 1 node, got %d (skipped=%v)", len(parsed.Nodes), parsed.Skipped)
	}
	var s Settings
	if err := json.Unmarshal([]byte(parsed.Nodes[0].SettingsJSON), &s); err != nil {
		t.Fatal(err)
	}
	if s.SNI != "" {
		t.Fatalf("expected empty SNI for IPv6 literal without explicit sni, got %q", s.SNI)
	}
}

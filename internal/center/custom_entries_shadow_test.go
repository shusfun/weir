package center

import (
	"context"
	"errors"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestCustomEntriesShadowingRules(t *testing.T) {
	entries := []contracts.CustomEntry{
		{ID: "r0", Kind: "domain_suffix", Value: "disabled.example", Target: "direct", Enabled: false},
		{ID: "r1", Kind: "domain", Value: "sub.disabled.example", Target: "proxy", Enabled: true},
		{ID: "r2", Kind: "domain_suffix", Value: "example.com", Target: "direct", Enabled: true},
		{ID: "r3", Kind: "domain", Value: "Example.Com", Target: "direct", Enabled: true},
		{ID: "r4", Kind: "domain", Value: "api.example.com", Target: "proxy", Enabled: true},
		{ID: "r5", Kind: "domain", Value: "badexample.com", Target: "proxy", Enabled: true},
		{ID: "r6", Kind: "domain_suffix", Value: "sub.example.com", Target: "proxy", Enabled: true},
		{ID: "r7", Kind: "domain_keyword", Value: "google", Target: "proxy", Enabled: true},
		{ID: "r8", Kind: "domain", Value: "mail.google.com", Target: "direct", Enabled: true},
		{ID: "r9", Kind: "domain_suffix", Value: "googleapis.com", Target: "proxy", Enabled: true},
		{ID: "r10", Kind: "domain_keyword", Value: "GOOGLEAPI", Target: "direct", Enabled: true},
		{ID: "r11", Kind: "ip_cidr", Value: "10.0.0.0/8", Target: "direct", Enabled: true},
		{ID: "r12", Kind: "ip_cidr", Value: "10.1.0.0/16", Target: "proxy", Enabled: true},
		{ID: "r13", Kind: "ip_cidr", Value: "10.1.2.0/24", Target: "direct", Enabled: true},
		{ID: "r14", Kind: "ip_cidr", Value: "2001:db8::/32", Target: "proxy", Enabled: true},
		{ID: "r15", Kind: "ip_cidr", Value: "2001:db8:1::/48", Target: "proxy", Enabled: true},
		{ID: "r16", Kind: "geosite", Value: "cn", Target: "direct", Enabled: true},
		{ID: "r17", Kind: "geoip", Value: "cn", Target: "direct", Enabled: true},
		{ID: "r18", Kind: "process_name", Value: "curl", Target: "direct", Enabled: true},
		{ID: "r19", Kind: "domain_regex", Value: "^foo.*$", Target: "proxy", Enabled: true},
		{ID: "r20", Kind: "domain", Value: "disabled-narrow.example.com", Target: "proxy", Enabled: false},
		{ID: "r21", Kind: "domain_suffix", Value: "Sub.Example.COM", Target: "direct", Enabled: true},
	}

	got := analyzeCustomEntryShadowing(entries)
	if len(got) != len(entries) {
		t.Fatalf("len=%d want %d", len(got), len(entries))
	}

	assertShadow := func(idx int, wantStatus string, wantByIdx int, wantByID, wantByVal string) {
		t.Helper()
		s := got[idx]
		if s.ShadowStatus != wantStatus {
			t.Fatalf("entry %d (%s): status=%q want %q (%+v)", idx, entries[idx].ID, s.ShadowStatus, wantStatus, s)
		}
		if wantByIdx < 0 {
			if s.ShadowedByIndex != nil || s.ShadowedByID != "" || s.ShadowedByLine != 0 || s.ShadowedByValue != "" {
				t.Fatalf("entry %d (%s): unexpected shadowed_by metadata: %+v", idx, entries[idx].ID, s)
			}
			return
		}
		if s.ShadowedByIndex == nil || *s.ShadowedByIndex != wantByIdx || s.ShadowedByLine != wantByIdx+1 || s.ShadowedByID != wantByID || s.ShadowedByValue != wantByVal {
			t.Fatalf("entry %d (%s): got shadowed_by=%+v want idx=%d id=%s val=%s", idx, entries[idx].ID, s, wantByIdx, wantByID, wantByVal)
		}
	}

	// Disabled r0 does not shadow r1.
	assertShadow(0, "none", -1, "", "")
	assertShadow(1, "none", -1, "", "")
	// r2 domain_suffix example.com -> direct covers r3 (same target => redundant) & r4 (diff target => shadowed) & r6 (diff target => shadowed).
	assertShadow(2, "none", -1, "", "")
	assertShadow(3, "redundant", 2, "r2", "example.com")
	assertShadow(4, "shadowed", 2, "r2", "example.com")
	// badexample.com is not under example.com.
	assertShadow(5, "none", -1, "", "")
	assertShadow(6, "shadowed", 2, "r2", "example.com")
	// r7 keyword "google" covers r8, r9, r10.
	assertShadow(7, "none", -1, "", "")
	assertShadow(8, "shadowed", 7, "r7", "google")
	assertShadow(9, "redundant", 7, "r7", "google")
	assertShadow(10, "shadowed", 7, "r7", "google")
	// r11 10.0.0.0/8 covers r12 and r13 (first covering rule r11 wins over r12).
	assertShadow(11, "none", -1, "", "")
	assertShadow(12, "shadowed", 11, "r11", "10.0.0.0/8")
	assertShadow(13, "redundant", 11, "r11", "10.0.0.0/8")
	// IPv6 CIDR containment, not mixed with IPv4.
	assertShadow(14, "none", -1, "", "")
	assertShadow(15, "redundant", 14, "r14", "2001:db8::/32")
	// Unsupported kinds -> unknown.
	assertShadow(16, "unknown", -1, "", "")
	assertShadow(17, "unknown", -1, "", "")
	assertShadow(18, "unknown", -1, "", "")
	assertShadow(19, "unknown", -1, "", "")
	// Disabled rule itself is not marked shadowed.
	assertShadow(20, "none", -1, "", "")
	// r21 covered by r2 (first covering rule, even though r6 also matches).
	assertShadow(21, "redundant", 2, "r2", "example.com")

	// Index 0 shadowing must serialize shadowed_by_index=0 (not omitted).
	zeroShadow := analyzeCustomEntryShadowing([]contracts.CustomEntry{
		{ID: "first", Kind: "domain", Value: "a.example", Target: "direct", Enabled: true},
		{ID: "second", Kind: "domain", Value: "A.Example", Target: "proxy", Enabled: true},
	})
	if zeroShadow[1].ShadowedByIndex == nil || *zeroShadow[1].ShadowedByIndex != 0 || zeroShadow[1].ShadowedByLine != 1 {
		t.Fatalf("expected index 0 shadowed_by metadata, got %+v", zeroShadow[1])
	}

	// Direct non-bypass broad rule must NOT mark a narrower direct+bypass rule redundant,
	// nor allow an intermediate shadowed proxy rule to mark that bypass rule shadowed.
	bypassAware := analyzeCustomEntryShadowing([]contracts.CustomEntry{
		{ID: "d_broad", Kind: "domain_suffix", Value: "ulic.com.cn", Target: "direct", Enabled: true, Bypass: false},
		{ID: "p_dead", Kind: "domain_suffix", Value: "vpn.ulic.com.cn", Target: "proxy", Enabled: true},
		{ID: "d_vpn", Kind: "domain", Value: "vpn.ulic.com.cn", Target: "direct", Enabled: true, Bypass: true},
		{ID: "d_dup_broad", Kind: "domain_suffix", Value: "hz-ins.cn", Target: "direct", Enabled: true, Bypass: true},
		{ID: "d_dup_child", Kind: "domain", Value: "oa.hz-ins.cn", Target: "direct", Enabled: true, Bypass: true},
		{ID: "p_block", Kind: "domain_suffix", Value: "blocked.example", Target: "proxy", Enabled: true},
		{ID: "d_blocked", Kind: "domain", Value: "vpn.blocked.example", Target: "direct", Enabled: true, Bypass: true},
	})
	if bypassAware[2].ShadowStatus != "none" {
		t.Fatalf("expected narrower bypass rule over non-bypass direct (even across dead proxy rule) to remain none, got %+v", bypassAware[2])
	}
	if bypassAware[4].ShadowStatus != "redundant" || bypassAware[4].ShadowedByID != "d_dup_broad" {
		t.Fatalf("expected narrower bypass rule under bypass broad rule to be redundant, got %+v", bypassAware[4])
	}
	if bypassAware[6].ShadowStatus != "shadowed" || bypassAware[6].ShadowedByID != "p_block" {
		t.Fatalf("expected bypass direct rule after active proxy broad rule to be shadowed, got %+v", bypassAware[6])
	}
}

func TestCustomEntriesShadowingInWriteResponse(t *testing.T) {
	s, admin, g := setupGate(t)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "vless-reality", "skip_probe": true}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "shadow@example.test", "password": "Shadow2026", "all_nodes": true}, 200)
	owner := login(t, s, "shadow@example.test", "Shadow2026")
	t.Cleanup(func() { subCheckBinary, subCheckRun = defaultSubCheckBinary, runSubCheck })
	subCheckBinary = func(*Server, context.Context, string) (string, string, error) { return "checker", "shadow-test", nil }
	subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) { return nil, nil }
	_ = errors.New("")

	root := "/api/v1/proxy/custom"
	view := mustJSON(t, owner, "POST", root+"/append", map[string]any{
		"revision": 0,
		"source":   "example.com\nDOMAIN,child.example.com",
		"target":   "direct",
	}, 200)
	custom := view["custom"].(map[string]any)
	rows := custom["entries"].([]any)
	first := rows[0].(map[string]any)
	second := rows[1].(map[string]any)
	if first["shadow_status"] != "none" {
		t.Fatalf("expected first rule shadow_status=none, got %v", first)
	}
	if second["shadow_status"] != "redundant" || second["shadowed_by_index"] != float64(0) || second["shadowed_by_line"] != float64(1) || second["shadowed_by_id"] != first["id"] || second["shadowed_by_value"] != "example.com" {
		t.Fatalf("expected second rule redundant by index 0, got %v", second)
	}

	// Changing second's target to proxy turns redundant -> shadowed.
	rev := int(custom["revision"].(float64))
	patched := mustJSON(t, owner, "PATCH", root+"/entries/"+second["id"].(string), map[string]any{
		"revision": rev,
		"target":   "proxy",
	}, 200)
	pRows := patched["custom"].(map[string]any)["entries"].([]any)
	if pRows[1].(map[string]any)["shadow_status"] != "shadowed" {
		t.Fatalf("expected second rule shadowed when target differs, got %v", pRows[1])
	}

	// Reordering second above first clears shadowing on both.
	rev = int(patched["custom"].(map[string]any)["revision"].(float64))
	reordered := mustJSON(t, owner, "PATCH", root+"/entries/"+second["id"].(string), map[string]any{
		"revision": rev,
		"position": 0,
	}, 200)
	rRows := reordered["custom"].(map[string]any)["entries"].([]any)
	if rRows[0].(map[string]any)["shadow_status"] != "none" || rRows[1].(map[string]any)["shadow_status"] != "none" {
		t.Fatalf("expected no shadowing after moving narrow rule above broad rule, got %v", rRows)
	}
}

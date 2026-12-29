package contracts

import (
	"slices"
	"strings"
	"testing"
)

func TestHostRepairTableMatchesLegacyBehavior(t *testing.T) {
	expected := map[string]struct {
		kind   HostRepairKind
		values []string
	}{
		"net.ipv4.tcp_congestion_control":    {HostRepairTuning, []string{"bbr", "cubic"}},
		"net.core.default_qdisc":             {HostRepairTuning, []string{"fq", "fq_codel"}},
		"net.core.rmem_max":                  {HostRepairTuning, []string{"16777216", "8388608", "212992"}},
		"net.core.wmem_max":                  {HostRepairTuning, []string{"16777216", "8388608", "212992"}},
		"net.ipv4.tcp_slow_start_after_idle": {HostRepairTuning, []string{"0", "1"}},
		"net.ipv4.tcp_mtu_probing":           {HostRepairTuning, []string{"0", "1", "2"}},
		"net.ipv4.tcp_fastopen":              {HostRepairTuning, []string{"0", "1", "3"}},
		"net.ipv4.tcp_notsent_lowat":         {HostRepairTuning, []string{"16384", "131072", "4294967295"}},
		"net.ipv4.tcp_tw_reuse":              {HostRepairTuning, []string{"0", "1", "2"}},
		"net.ipv4.tcp_rmem":                  {HostRepairTuning, []string{"4096 262144 16777216", "4096 131072 6291456", "4096 87380 6291456"}},
		"net.ipv4.tcp_wmem":                  {HostRepairTuning, []string{"4096 262144 16777216", "4096 16384 4194304"}},
		"net.core.somaxconn":                 {HostRepairTuning, []string{"8192", "4096", "128"}},
		"net.core.netdev_max_backlog":        {HostRepairTuning, []string{"16384", "1000"}},
		"tc.qdisc":                           {HostRepairTuning, []string{"fq", "fq_codel", "mq", "pfifo_fast", "cake", "noqueue"}},
		"net.tcpmss":                         {HostRepairTuning, []string{"clamp", "off"}},
		"dns.resolvers":                      {HostRepairDNS, []string{"public"}},
		"dns.recheck":                        {HostRepairRead, []string{"read"}},
	}

	allKeys := HostRepairKeysOf(HostRepairTuning, HostRepairDNS, HostRepairRead)
	if len(allKeys) != len(expected) {
		t.Fatalf("HostRepairKeysOf(all) len = %d, want %d: %v", len(allKeys), len(expected), allKeys)
	}
	if !slices.IsSorted(allKeys) {
		t.Fatalf("HostRepairKeysOf(all) is not sorted: %v", allKeys)
	}

	for key, spec := range expected {
		kind, ok := HostRepairKindOf(key)
		if !ok || kind != spec.kind {
			t.Errorf("HostRepairKindOf(%q) = (%q, %v), want (%q, true)", key, kind, ok, spec.kind)
		}
		vals := HostRepairValues(key)
		if !slices.Equal(vals, spec.values) {
			t.Errorf("HostRepairValues(%q) = %v, want %v", key, vals, spec.values)
		}
		for _, v := range spec.values {
			if !HostRepairAllowed(key, v) {
				t.Errorf("HostRepairAllowed(%q, %q) = false, want true", key, v)
			}
		}
		if HostRepairAllowed(key, "invalid-value") {
			t.Errorf("HostRepairAllowed(%q, invalid-value) = true, want false", key)
		}
		if HostRepairAllowed(key, spec.values[0]+"\n") {
			t.Errorf("HostRepairAllowed(%q, trailing newline) = true, want false", key)
		}
	}

	// Returned slices must be copies.
	draftKeys := HostRepairKeysOf(HostRepairTuning, HostRepairDNS)
	if slices.Contains(draftKeys, "dns.recheck") {
		t.Fatalf("draftKeys must exclude read-only dns.recheck: %v", draftKeys)
	}
	if len(draftKeys) != len(expected)-1 {
		t.Fatalf("draftKeys len = %d, want %d", len(draftKeys), len(expected)-1)
	}
	mut := HostRepairValues("tc.qdisc")
	mut[0] = "tampered"
	if HostRepairValues("tc.qdisc")[0] == "tampered" {
		t.Fatal("HostRepairValues did not return a defensive copy")
	}

	// Unknown keys and dirty inputs.
	if vals := HostRepairValues("unknown.key"); vals != nil {
		t.Fatalf("HostRepairValues(unknown) = %v, want nil", vals)
	}
	if _, ok := HostRepairKindOf("unknown.key"); ok {
		t.Fatal("HostRepairKindOf(unknown) = true, want false")
	}
	badInputs := [][2]string{
		{"", "bbr"},
		{"net.ipv4.tcp_congestion_control", ""},
		{strings.Repeat("a", 65), "bbr"},
		{"net.ipv4.tcp_congestion_control", strings.Repeat("b", 65)},
		{"net..ipv4", "bbr"},
		{"net/ipv4", "bbr"},
		{"net\\ipv4", "bbr"},
		{"net.ipv4.tcp_congestion_control", "bbr\r\n"},
		{"net.ipv4.tcp_congestion_control", "bbr\x00"},
		{"kernel.panic", "1"},
		{"dns.recheck", "public"},
		{"dns.resolvers", "read"},
	}
	for _, pair := range badInputs {
		if HostRepairAllowed(pair[0], pair[1]) {
			t.Errorf("HostRepairAllowed(%q, %q) = true, want false", pair[0], pair[1])
		}
	}
}

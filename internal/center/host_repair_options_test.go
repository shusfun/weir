package center

import (
	"slices"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestHostRepairOptionsMatchWhitelist(t *testing.T) {
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	c, ok := findCap("dsh", "host.repair")
	if !ok {
		t.Fatal("host.repair capability not found in dsh scope")
	}
	missing := []struct {
		key   string
		value string
	}{
		{"tc.qdisc", "fq"},
		{"net.tcpmss", "clamp"},
		{"net.ipv4.tcp_rmem", "4096 262144 16777216"},
		{"net.ipv4.tcp_wmem", "4096 262144 16777216"},
		{"net.core.somaxconn", "8192"},
		{"net.core.netdev_max_backlog", "16384"},
	}
	for _, tc := range missing {
		args := map[string]any{
			"gate_id": float64(g.id),
			"key":     tc.key,
			"value":   tc.value,
		}
		if err := s.checkArgs(t.Context(), newPlanCtx("dsh"), c.Params, args); err != nil {
			t.Errorf("checkArgs rejected whitelisted %s=%s: %v", tc.key, tc.value, err)
		}
	}
	for _, pa := range c.Params {
		if pa.Key == "key" {
			for _, opt := range pa.Options {
				if opt[0] == "dns.recheck" {
					t.Errorf("dns.recheck is read-only and must not appear in host.repair draft options")
				}
			}
		}
	}
}

func TestHostRepairOptionsLabelsComplete(t *testing.T) {
	keys := contracts.HostRepairKeysOf(contracts.HostRepairTuning, contracts.HostRepairDNS)
	for _, k := range keys {
		if label := hostRepairKeyLabels[k]; label == "" {
			t.Errorf("hostRepairKeyLabels missing label for %q", k)
		}
	}
	c, ok := findCap("dsh", "host.repair")
	if !ok {
		t.Fatal("host.repair capability not found")
	}
	var optKeys []string
	for _, pa := range c.Params {
		if pa.Key == "key" {
			for _, opt := range pa.Options {
				optKeys = append(optKeys, opt[0])
			}
		}
		if pa.Key == "value" && pa.Hint == "" {
			t.Error("host.repair value Hint must not be empty")
		}
	}
	if !slices.Equal(optKeys, keys) {
		t.Fatalf("host.repair key options = %v, want %v", optKeys, keys)
	}
}

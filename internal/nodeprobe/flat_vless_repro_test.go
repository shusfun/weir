package nodeprobe

import "testing"

func TestSetXrayOutboundAddressFormats(t *testing.T) {
	t.Run("flat-vless", func(t *testing.T) {
		cfg := map[string]any{
			"outbounds": []any{
				map[string]any{
					"protocol": "vless",
					"settings": map[string]any{
						"address":    "origin.example.test",
						"port":       443,
						"id":         "12345678-1234-1234-1234-123456789abc",
						"encryption": "none",
					},
				},
			},
		}
		if err := setXrayOutboundAddress(cfg, "203.0.113.10"); err != nil {
			t.Fatalf("flat outbound rewrite failed: %v", err)
		}
		settings := cfg["outbounds"].([]any)[0].(map[string]any)["settings"].(map[string]any)
		if got := settings["address"]; got != "203.0.113.10" {
			t.Fatalf("flat settings.address = %v, want 203.0.113.10", got)
		}
	})

	t.Run("legacy-vnext", func(t *testing.T) {
		cfg := map[string]any{
			"outbounds": []any{
				map[string]any{
					"protocol": "vless",
					"settings": map[string]any{
						"vnext": []any{
							map[string]any{"address": "origin.example.test", "port": 443},
						},
					},
				},
			},
		}
		if err := setXrayOutboundAddress(cfg, "203.0.113.11"); err != nil {
			t.Fatalf("legacy vnext rewrite failed: %v", err)
		}
		addr := cfg["outbounds"].([]any)[0].(map[string]any)["settings"].(map[string]any)["vnext"].([]any)[0].(map[string]any)["address"]
		if addr != "203.0.113.11" {
			t.Fatalf("vnext[0].address = %v, want 203.0.113.11", addr)
		}
	})

	t.Run("legacy-servers", func(t *testing.T) {
		cfg := map[string]any{
			"outbounds": []any{
				map[string]any{
					"protocol": "trojan",
					"settings": map[string]any{
						"servers": []any{
							map[string]any{"address": "origin.example.test", "port": 443},
						},
					},
				},
			},
		}
		if err := setXrayOutboundAddress(cfg, "203.0.113.12"); err != nil {
			t.Fatalf("legacy servers rewrite failed: %v", err)
		}
		addr := cfg["outbounds"].([]any)[0].(map[string]any)["settings"].(map[string]any)["servers"].([]any)[0].(map[string]any)["address"]
		if addr != "203.0.113.12" {
			t.Fatalf("servers[0].address = %v, want 203.0.113.12", addr)
		}
	})

	t.Run("invalid-shapes-return-error", func(t *testing.T) {
		badCases := []struct {
			name string
			cfg  map[string]any
		}{
			{"nil-cfg", nil},
			{"missing-outbounds", map[string]any{}},
			{"empty-outbounds", map[string]any{"outbounds": []any{}}},
			{"wrong-outbound-type", map[string]any{"outbounds": []any{"bad"}}},
			{"missing-settings", map[string]any{"outbounds": []any{map[string]any{"protocol": "vless"}}}},
			{"empty-vnext", map[string]any{"outbounds": []any{map[string]any{"settings": map[string]any{"vnext": []any{}}}}}},
			{"bad-vnext-entry", map[string]any{"outbounds": []any{map[string]any{"settings": map[string]any{"vnext": []any{"bad"}}}}}},
			{"empty-servers", map[string]any{"outbounds": []any{map[string]any{"settings": map[string]any{"servers": []any{}}}}}},
			{"bad-flat-address", map[string]any{"outbounds": []any{map[string]any{"settings": map[string]any{"address": 123}}}}},
			{"empty-settings", map[string]any{"outbounds": []any{map[string]any{"settings": map[string]any{}}}}},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				if err := setXrayOutboundAddress(tc.cfg, "203.0.113.99"); err == nil {
					t.Fatalf("%s: expected error, got nil", tc.name)
				}
			})
		}
	})
}

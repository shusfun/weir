package kernelconf

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestXrayDoHFallbackLatencyAndGrouping(t *testing.T) {
	cases := []struct {
		version              string
		wantHasParallelField bool
	}{
		{version: "25.8.29", wantHasParallelField: false},
		{version: "26.3.27", wantHasParallelField: true},
		{version: "26.12.22", wantHasParallelField: true},
	}

	for _, tc := range cases {
		t.Run(tc.version, func(t *testing.T) {
			out, err := withDNS([]byte(`{"outbounds":[]}`), "xray", tc.version, true)
			if err != nil {
				t.Fatalf("withDNS(%q) unexpected error: %v", tc.version, err)
			}
			var doc map[string]any
			if err := json.Unmarshal(out, &doc); err != nil {
				t.Fatalf("unmarshal dns config: %v", err)
			}
			dns, ok := doc["dns"].(map[string]any)
			if !ok {
				t.Fatalf("missing dns object: %v", doc)
			}

			parallelVal, hasParallel := dns["enableParallelQuery"]
			if hasParallel != tc.wantHasParallelField {
				t.Fatalf("version %s: has enableParallelQuery = %v (%v), want %v", tc.version, hasParallel, parallelVal, tc.wantHasParallelField)
			}

			servers, ok := dns["servers"].([]any)
			if !ok || len(servers) == 0 {
				t.Fatalf("missing dns.servers: %v", dns["servers"])
			}

			var dohCount int
			var totalDoHTimeoutMs float64
			seenUDP := false
			for _, item := range servers {
				switch s := item.(type) {
				case map[string]any:
					addr, _ := s["address"].(string)
					if !strings.HasPrefix(addr, "https://") {
						t.Fatalf("non-DoH object server in xray dns.servers: %v", s)
					}
					if seenUDP {
						t.Fatalf("DoH server must precede UDP fallback servers: %v", servers)
					}
					domains, _ := s["domains"].([]any)
					if len(domains) != 1 || domains[0] != "regexp:.*" {
						t.Fatalf("DoH server %q must match priority domains regexp:.*, got %v", addr, domains)
					}
					timeout, ok := s["timeoutMs"].(float64)
					if !ok || timeout <= 0 {
						t.Fatalf("version %s: DoH server %q missing positive timeoutMs, got %v", tc.version, addr, s["timeoutMs"])
					}
					dohCount++
					totalDoHTimeoutMs += timeout
				case string:
					seenUDP = true
				default:
					t.Fatalf("unexpected dns server entry type: %T (%v)", item, item)
				}
			}
			if dohCount < 2 || !seenUDP {
				t.Fatalf("expected >=2 DoH servers and UDP fallback, got dohCount=%d seenUDP=%v", dohCount, seenUDP)
			}

			parallelEnabled, _ := parallelVal.(bool)
			if !parallelEnabled && totalDoHTimeoutMs > 2000 {
				t.Fatalf("serial DoH worst-case timeout = %.0fms (%d servers), want <= 2000ms", totalDoHTimeoutMs, dohCount)
			}
		})
	}
}

func TestXrayLegacyAndEmptyVersionOmitNewDNSFields(t *testing.T) {
	for _, version := range []string{"", "1.8.24", "24.12.31"} {
		name := version
		if name == "" {
			name = "empty"
		}
		t.Run(name, func(t *testing.T) {
			out, err := withDNS([]byte(`{"outbounds":[]}`), "xray", version, true)
			if err != nil {
				t.Fatalf("withDNS(%q) unexpected error: %v", version, err)
			}
			var doc map[string]any
			if err := json.Unmarshal(out, &doc); err != nil {
				t.Fatalf("unmarshal dns config: %v", err)
			}
			dns, ok := doc["dns"].(map[string]any)
			if !ok {
				t.Fatalf("missing dns object: %v", doc)
			}
			if v, exists := dns["enableParallelQuery"]; exists {
				t.Fatalf("version %q must omit enableParallelQuery, got %v", version, v)
			}
			servers, _ := dns["servers"].([]any)
			dohCount := 0
			udpCount := 0
			for _, item := range servers {
				switch s := item.(type) {
				case map[string]any:
					if udpCount > 0 {
						t.Fatalf("DoH server must precede UDP fallback: %v", servers)
					}
					if v, exists := s["timeoutMs"]; exists {
						t.Fatalf("version %q must omit timeoutMs on DoH server, got %v", version, v)
					}
					dohCount++
				case string:
					udpCount++
				default:
					t.Fatalf("unexpected server entry: %T (%v)", item, item)
				}
			}
			if dohCount < 2 || udpCount == 0 {
				t.Fatalf("expected >=2 DoH and >=1 UDP fallback, got doh=%d udp=%d", dohCount, udpCount)
			}
		})
	}
}

func TestXrayInvalidVersionReturnsError(t *testing.T) {
	for _, version := range []string{"invalid", "26.x.1"} {
		t.Run(version, func(t *testing.T) {
			_, err := withDNS([]byte(`{"outbounds":[]}`), "xray", version, true)
			if err == nil {
				t.Fatalf("withDNS(%q) expected error, got nil", version)
			}
		})
	}
}

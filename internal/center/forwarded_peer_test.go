package center

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestForwardedPeerEdgePeerAndClientIPSymmetry(t *testing.T) {
	cases := []struct {
		name         string
		remoteAddr   string
		headers      map[string]string
		wantEdgePeer string // "" 表示无效 netip.Addr
		wantClientIP string
	}{
		{
			name:         "no headers loopback",
			remoteAddr:   "127.0.0.1:1234",
			wantEdgePeer: "127.0.0.1",
			wantClientIP: "127.0.0.1",
		},
		{
			name:         "no headers ipv6 loopback",
			remoteAddr:   "[::1]:1234",
			wantEdgePeer: "::1",
			wantClientIP: "::1",
		},
		{
			name:       "valid XFF from ipv6 loopback",
			remoteAddr: "[::1]:1234",
			headers: map[string]string{
				"X-Forwarded-For": "203.0.113.12, ::1",
			},
			wantEdgePeer: "203.0.113.12",
			wantClientIP: "203.0.113.12",
		},
		{
			name:       "malformed XFF from ipv6 loopback diverges by policy",
			remoteAddr: "[::1]:1234",
			headers: map[string]string{
				"X-Forwarded-For": "garbage",
			},
			wantEdgePeer: "",
			wantClientIP: "::1",
		},
		{
			name:         "no headers non-loopback",
			remoteAddr:   "203.0.113.2:5555",
			wantEdgePeer: "203.0.113.2",
			wantClientIP: "203.0.113.2",
		},
		{
			name:       "valid single XFF from loopback",
			remoteAddr: "127.0.0.1:1234",
			headers: map[string]string{
				"X-Forwarded-For": "203.0.113.9",
			},
			wantEdgePeer: "203.0.113.9",
			wantClientIP: "203.0.113.9",
		},
		{
			name:       "multi-hop XFF skips right loopback",
			remoteAddr: "127.0.0.1:1234",
			headers: map[string]string{
				"X-Forwarded-For": "198.51.100.1, 203.0.113.5, 127.0.0.1",
			},
			wantEdgePeer: "203.0.113.5",
			wantClientIP: "203.0.113.5",
		},
		{
			name:       "all-loopback XFF without X-Real-IP",
			remoteAddr: "127.0.0.1:1234",
			headers: map[string]string{
				"X-Forwarded-For": "127.0.0.1, ::1",
			},
			wantEdgePeer: "127.0.0.1",
			wantClientIP: "127.0.0.1",
		},
		{
			name:       "valid X-Real-IP from loopback",
			remoteAddr: "127.0.0.1:1234",
			headers: map[string]string{
				"X-Real-IP": "::ffff:203.0.113.7",
			},
			wantEdgePeer: "203.0.113.7",
			wantClientIP: "203.0.113.7",
		},
		{
			name:       "malformed XFF without X-Real-IP diverges by policy",
			remoteAddr: "127.0.0.1:1234",
			headers: map[string]string{
				"X-Forwarded-For": "garbage",
			},
			wantEdgePeer: "",
			wantClientIP: "127.0.0.1",
		},
		{
			name:       "malformed XFF with valid X-Real-IP uses X-Real-IP",
			remoteAddr: "127.0.0.1:1234",
			headers: map[string]string{
				"X-Forwarded-For": "garbage",
				"X-Real-IP":       "203.0.113.8",
			},
			wantEdgePeer: "203.0.113.8",
			wantClientIP: "203.0.113.8",
		},
		{
			name:       "malformed X-Real-IP diverges by policy",
			remoteAddr: "127.0.0.1:1234",
			headers: map[string]string{
				"X-Real-IP": "not-an-ip",
			},
			wantEdgePeer: "",
			wantClientIP: "127.0.0.1",
		},
		{
			name:       "malformed tail in multi-hop XFF diverges by policy",
			remoteAddr: "127.0.0.1:1234",
			headers: map[string]string{
				"X-Forwarded-For": "203.0.113.5, garbage",
			},
			wantEdgePeer: "",
			wantClientIP: "127.0.0.1",
		},
		{
			name:       "CF-Connecting-IP alone is ignored by both",
			remoteAddr: "127.0.0.1:1234",
			headers: map[string]string{
				"CF-Connecting-IP": "198.51.100.77",
			},
			wantEdgePeer: "127.0.0.1",
			wantClientIP: "127.0.0.1",
		},
		{
			name:       "forwarded headers and CF-Connecting-IP ignored from non-loopback",
			remoteAddr: "203.0.113.2:5555",
			headers: map[string]string{
				"CF-Connecting-IP": "198.51.100.77",
				"X-Forwarded-For":  "198.51.100.88",
				"X-Real-IP":        "198.51.100.99",
			},
			wantEdgePeer: "203.0.113.2",
			wantClientIP: "203.0.113.2",
		},
		{
			name:         "invalid remote addr",
			remoteAddr:   "bad-addr",
			wantEdgePeer: "",
			wantClientIP: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "https://weir.example.test/", nil)
			req.RemoteAddr = tc.remoteAddr
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			gotEdge := edgePeer(req)
			if tc.wantEdgePeer == "" {
				if gotEdge.IsValid() {
					t.Errorf("edgePeer = %v, want invalid", gotEdge)
				}
			} else if !gotEdge.IsValid() || gotEdge.String() != tc.wantEdgePeer {
				t.Errorf("edgePeer = %v, want %q", gotEdge, tc.wantEdgePeer)
			}
			if gotClient := clientIP(req); gotClient != tc.wantClientIP {
				t.Errorf("clientIP = %q, want %q", gotClient, tc.wantClientIP)
			}
		})
	}

	if got := edgePeer(nil); got.IsValid() {
		t.Errorf("edgePeer(nil) = %v, want invalid", got)
	}
	if got := clientIP(nil); got != "" {
		t.Errorf("clientIP(nil) = %q, want empty", got)
	}
}

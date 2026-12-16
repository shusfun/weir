package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestEdgeCandidateRoutePrefix(t *testing.T) {
	sum := sha256.Sum256([]byte("salt-secret:42:abcd1234"))
	tok := hex.EncodeToString(sum[:])[:12]

	for _, tr := range []string{EdgeTransportWS, EdgeTransportHTTPUpgrade, EdgeTransportXHTTP} {
		pathPrefix, linkPrefix := EdgeCandidateRoutePrefix("salt-secret", 42, " AbCd1234 ", tr)
		if pathPrefix != "/s/"+tok || linkPrefix != "" {
			t.Fatalf("transport %s: got (%q, %q), want (%q, %q)", tr, pathPrefix, linkPrefix, "/s/"+tok, "")
		}
	}

	pathPrefix, linkPrefix := EdgeCandidateRoutePrefix("salt-secret", 42, "ABCD1234", EdgeTransportGRPC)
	if pathPrefix != "" || linkPrefix != "s"+tok+"-" {
		t.Fatalf("grpc: got (%q, %q), want (%q, %q)", pathPrefix, linkPrefix, "", "s"+tok+"-")
	}

	// Changing any input component yields a different token.
	p2, _ := EdgeCandidateRoutePrefix("other-salt", 42, "abcd1234", EdgeTransportWS)
	p3, _ := EdgeCandidateRoutePrefix("salt-secret", 43, "abcd1234", EdgeTransportWS)
	p4, _ := EdgeCandidateRoutePrefix("salt-secret", 42, "abcd1235", EdgeTransportWS)
	for _, other := range []string{p2, p3, p4} {
		if other == "/s/"+tok || !strings.HasPrefix(other, "/s/") || len(other) != 15 {
			t.Fatalf("unexpected derived prefix %q (orig /s/%s)", other, tok)
		}
	}

	// Dirty / invalid inputs fail closed with empty pair.
	badInputs := []struct {
		salt      string
		nodeID    int64
		candCode  string
		transport string
	}{
		{"", 1, "abcd1234", EdgeTransportWS},
		{"   ", 1, "abcd1234", EdgeTransportWS},
		{"salt", 0, "abcd1234", EdgeTransportWS},
		{"salt", -5, "abcd1234", EdgeTransportWS},
		{"salt", 1, "", EdgeTransportWS},
		{"salt", 1, "   ", EdgeTransportWS},
		{"salt", 1, "abcd1234", ""},
		{"salt", 1, "abcd1234", "tcp"},
	}
	for _, tc := range badInputs {
		pp, lp := EdgeCandidateRoutePrefix(tc.salt, tc.nodeID, tc.candCode, tc.transport)
		if pp != "" || lp != "" {
			t.Fatalf("invalid input %+v expected (\"\", \"\"), got (%q, %q)", tc, pp, lp)
		}
	}
}

func TestEdgeFrontRouteValidate(t *testing.T) {
	validDirect := []EdgeFrontRoute{
		{NodeID: 1, Direct: true, Transport: EdgeTransportWS, BackendPort: 30001, OrigPath: "/ws"},
		{NodeID: 1, Direct: true, Transport: EdgeTransportHTTPUpgrade, BackendPort: 30002, OrigPath: "/hu/"},
		{NodeID: 1, Direct: true, Transport: EdgeTransportXHTTP, BackendPort: 30003, OrigPath: "/xhttp?ed=2048"},
		{NodeID: 1, Direct: true, Transport: EdgeTransportWS, BackendPort: 30004, OrigPath: "ws"},
		{NodeID: 1, Direct: true, Transport: EdgeTransportGRPC, BackendPort: 30005, OrigServiceName: "weir.grpc.Service"},
	}
	for i, r := range validDirect {
		if err := r.Validate(); err != nil {
			t.Fatalf("valid direct route %d (%+v) failed: %v", i, r, err)
		}
	}

	invalidCases := []struct {
		name    string
		route   EdgeFrontRoute
		wantErr string
	}{
		{
			name:    "direct_with_candidate_code",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, CandidateCode: "abcd1234", Transport: EdgeTransportWS, BackendPort: 30001, OrigPath: "/ws"},
			wantErr: "edge_front_route_invalid",
		},
		{
			name:    "direct_with_path_prefix",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, PathPrefix: "/s/0123456789ab", Transport: EdgeTransportWS, BackendPort: 30001, OrigPath: "/ws"},
			wantErr: "edge_front_route_invalid",
		},
		{
			name:    "direct_with_link_tag_prefix",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, LinkTagPrefix: "s0123456789ab-", Transport: EdgeTransportGRPC, BackendPort: 30001, OrigServiceName: "svc"},
			wantErr: "edge_front_route_invalid",
		},
		{
			name:    "direct_with_min_goodput",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, MinGoodputBps: 1024, Transport: EdgeTransportWS, BackendPort: 30001, OrigPath: "/ws"},
			wantErr: "edge_front_route_invalid",
		},
		{
			name:    "direct_grpc_empty_service",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, Transport: EdgeTransportGRPC, BackendPort: 30001, OrigServiceName: "   "},
			wantErr: "edge_front_route_invalid",
		},
		{
			name:    "direct_grpc_slash_service",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, Transport: EdgeTransportGRPC, BackendPort: 30001, OrigServiceName: "/"},
			wantErr: "edge_front_route_invalid",
		},
		{
			name:    "direct_ws_empty_orig_path",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, Transport: EdgeTransportWS, BackendPort: 30001, OrigPath: ""},
			wantErr: "edge_front_route_invalid",
		},
		{
			name:    "direct_ws_query_only_orig_path",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, Transport: EdgeTransportWS, BackendPort: 30001, OrigPath: "?ed=2048"},
			wantErr: "edge_front_route_invalid",
		},
		{
			name:    "direct_ws_root_path",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, Transport: EdgeTransportWS, BackendPort: 30001, OrigPath: "/"},
			wantErr: "edge_direct_root_path_forbidden",
		},
		{
			name:    "direct_httpupgrade_double_slash",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, Transport: EdgeTransportHTTPUpgrade, BackendPort: 30001, OrigPath: "//"},
			wantErr: "edge_direct_root_path_forbidden",
		},
		{
			name:    "direct_xhttp_dot_root",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, Transport: EdgeTransportXHTTP, BackendPort: 30001, OrigPath: "/a/.."},
			wantErr: "edge_direct_root_path_forbidden",
		},
		{
			name:    "direct_ws_root_with_query",
			route:   EdgeFrontRoute{NodeID: 1, Direct: true, Transport: EdgeTransportWS, BackendPort: 30001, OrigPath: "/?ed=2048"},
			wantErr: "edge_direct_root_path_forbidden",
		},
		{
			name:    "cand_missing_code",
			route:   EdgeFrontRoute{NodeID: 1, PathPrefix: "/s/0123456789ab", Transport: EdgeTransportWS, BackendPort: 30001},
			wantErr: "edge_front_route_invalid",
		},
		{
			name:    "cand_missing_prefix",
			route:   EdgeFrontRoute{NodeID: 1, CandidateCode: "abcd1234", Transport: EdgeTransportWS, BackendPort: 30001},
			wantErr: "edge_front_route_prefix_required",
		},
		{
			name:    "cand_bad_path_prefix",
			route:   EdgeFrontRoute{NodeID: 1, CandidateCode: "abcd1234", PathPrefix: "s/0123456789ab", Transport: EdgeTransportWS, BackendPort: 30001},
			wantErr: "edge_front_path_prefix_invalid",
		},
		{
			name:    "cand_negative_min_goodput",
			route:   EdgeFrontRoute{NodeID: 1, CandidateCode: "abcd1234", PathPrefix: "/s/0123456789ab", Transport: EdgeTransportWS, BackendPort: 30001, MinGoodputBps: -1},
			wantErr: "edge_invalid_min_goodput_bps",
		},
		{
			name:    "cand_over_max_min_goodput",
			route:   EdgeFrontRoute{NodeID: 1, CandidateCode: "abcd1234", PathPrefix: "/s/0123456789ab", Transport: EdgeTransportWS, BackendPort: 30001, MinGoodputBps: MaxEdgeMinGoodputBps + 1},
			wantErr: "edge_invalid_min_goodput_bps",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.route.Validate()
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("Validate() = %v, want %q", err, tc.wantErr)
			}
		})
	}

	validCand := EdgeFrontRoute{
		NodeID:        1,
		CandidateCode: "abcd1234",
		PathPrefix:    "/s/0123456789ab",
		Transport:     EdgeTransportWS,
		BackendPort:   30001,
		MinGoodputBps: MaxEdgeMinGoodputBps,
	}
	if err := validCand.Validate(); err != nil {
		t.Fatalf("valid candidate route failed: %v", err)
	}
}

func TestEdgeObsBucketReportValidate(t *testing.T) {
	base := EdgeObsBucketReport{
		NodeID:          1,
		CandidateCode:   "abcd1234",
		BucketID:        "cn:ct:gd",
		HourAt:          time.Now().UTC().Truncate(time.Hour),
		TrafficConns:    10,
		LowGoodputConns: 0,
		BytesDown:       4096,
		DurationMS:      12000,
		ErrCount:        1,
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid report failed: %v", err)
	}
	base.LowGoodputConns = 3
	if err := base.Validate(); err != nil {
		t.Fatalf("valid report with low_goodput_conns=3 failed: %v", err)
	}
	base.LowGoodputConns = -1
	if err := base.Validate(); err == nil || err.Error() != "edge_obs_report_invalid" {
		t.Fatalf("negative low_goodput_conns expected edge_obs_report_invalid, got %v", err)
	}
}

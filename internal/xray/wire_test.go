package xray

import (
	"reflect"
	"sort"
	"testing"
)

func TestGRPCFramingRoundTripAndErrors(t *testing.T) {
	first := packGRPCMessage([]byte("alpha"))
	second := packGRPCMessage([]byte("beta"))
	joined := append(first, second...)

	msgs, err := unpackGRPCMessages(joined)
	if err != nil {
		t.Fatalf("unpackGRPCMessages: %v", err)
	}
	want := [][]byte{[]byte("alpha"), []byte("beta")}
	if !reflect.DeepEqual(msgs, want) {
		t.Fatalf("msgs = %q, want %q", msgs, want)
	}

	errCases := []struct {
		name string
		raw  []byte
	}{
		{"truncated_header", []byte{0, 0, 0}},
		{"compressed_flag", []byte{1, 0, 0, 0, 0}},
		{"truncated_body", []byte{0, 0, 0, 0, 5, 'a', 'b'}},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := unpackGRPCMessages(tc.raw); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestProtoRoundTripsAndMalformedPayloads(t *testing.T) {
	stats := []TrafficStat{
		{ScopeType: ScopeClient, ScopeKey: "u1", Uplink: 10, Downlink: 20},
		{ScopeType: ScopeOutbound, ScopeKey: "direct", Uplink: 0, Downlink: 30},
	}
	samples, err := unmarshalQueryStatsResponse(marshalQueryStatsResponse(stats))
	if err != nil {
		t.Fatalf("unmarshalQueryStatsResponse: %v", err)
	}
	if len(samples) != 3 {
		t.Fatalf("expected 3 non-zero samples, got %#v", samples)
	}

	ips, err := unmarshalOnlineIPListResponse(
		marshalOnlineIPListResponse("user>>>u1>>>online", map[string]int64{"198.51.100.1": 1, "198.51.100.2": 2}),
		10,
	)
	if err != nil {
		t.Fatalf("unmarshalOnlineIPListResponse: %v", err)
	}
	sort.Strings(ips)
	if !reflect.DeepEqual(ips, []string{"198.51.100.1", "198.51.100.2"}) {
		t.Fatalf("ips = %v", ips)
	}

	users, err := unmarshalOnlineUsersResponse(marshalOnlineUsersResponse([]string{"u1", "", "u2", "u3"}), 2)
	if err != nil {
		t.Fatalf("unmarshalOnlineUsersResponse: %v", err)
	}
	if !reflect.DeepEqual(users, []string{"u1", "u2"}) {
		t.Fatalf("users = %v, want [u1 u2]", users)
	}

	badPayloads := []struct {
		name string
		fn   func([]byte) error
		raw  []byte
	}{
		{"online_ip_truncated_entry", func(b []byte) error { _, err := unmarshalOnlineIPListResponse(b, 10); return err }, []byte{0x12, 0x05, 0x0a}},
		{"online_users_truncated", func(b []byte) error { _, err := unmarshalOnlineUsersResponse(b, 10); return err }, []byte{0x0a, 0x10, 'a'}},
		{"query_stats_zero_field_num", func(b []byte) error { _, err := unmarshalQueryStatsResponse(b); return err }, []byte{0x00}},
		{"skip_fixed64_truncated", func(b []byte) error { _, err := unmarshalQueryStatsResponse(b); return err }, []byte{0x19, 1, 2}},
		{"skip_fixed32_truncated", func(b []byte) error { _, err := unmarshalQueryStatsResponse(b); return err }, []byte{0x1d, 1, 2}},
		{"skip_bad_wire_type", func(b []byte) error { _, err := unmarshalQueryStatsResponse(b); return err }, []byte{0x1b}},
	}
	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.fn(tc.raw); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

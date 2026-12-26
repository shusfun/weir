package xray

import (
	"reflect"
	"testing"
)

func TestScopeConstants(t *testing.T) {
	cases := []struct {
		got  string
		want string
	}{
		{ScopeClient, "client"},
		{ScopeInbound, "inbound"},
		{ScopeOutbound, "outbound"},
		{ScopeCore, "core"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("scope constant = %q, want %q", tc.got, tc.want)
		}
	}
}

func TestFoldCountersScopesAndFiltering(t *testing.T) {
	samples := []counterSample{
		{name: "outbound>>>direct>>>traffic>>>downlink", value: 60},
		{name: "outbound>>>direct>>>traffic>>>uplink", value: 50},
		{name: "user>>>acct-1>>>traffic>>>uplink", value: 10},
		{name: "user>>>acct-1>>>traffic>>>downlink", value: 20},
		{name: "inbound>>>in-1>>>traffic>>>uplink", value: 30},
		{name: "inbound>>>in-1>>>traffic>>>downlink", value: 40},
		{name: "core>>>sys>>>traffic>>>uplink", value: 7},
		{name: "unknown>>>x>>>traffic>>>uplink", value: 99},
		{name: "user>>>   >>>traffic>>>uplink", value: 88},
		{name: "user>>>acct-1>>>online>>>uplink", value: 77},
		{name: "user>>>acct-1>>>traffic>>>other", value: 66},
		{name: "malformed", value: 55},
	}

	got := foldCounters("xray", samples)
	want := []TrafficStat{
		{Engine: "xray", ScopeType: ScopeClient, ScopeKey: "acct-1", Uplink: 10, Downlink: 20},
		{Engine: "xray", ScopeType: ScopeCore, ScopeKey: "sys", Uplink: 7, Downlink: 0},
		{Engine: "xray", ScopeType: ScopeInbound, ScopeKey: "in-1", Uplink: 30, Downlink: 40},
		{Engine: "xray", ScopeType: ScopeOutbound, ScopeKey: "direct", Uplink: 50, Downlink: 60},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("foldCounters = %#v, want %#v", got, want)
	}
}

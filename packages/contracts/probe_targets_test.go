package contracts

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProbeCDNWhitelist(t *testing.T) {
	for _, host := range []string{"speed.cloudflare.com", "www.cloudflare.com", "proof.ovh.net", "SPEED.CLOUDFLARE.COM"} {
		if !AllowedProbeCDNHost(host) {
			t.Fatalf("expected %s to be allowed", host)
		}
	}
	for _, host := range []string{"", "evil.example.com", "speed.cloudflare.com.evil.test", "cloudflare.com", "center.example.test", "speed.cloudflare.com:443"} {
		if AllowedProbeCDNHost(host) {
			t.Fatalf("expected %s to be rejected", host)
		}
	}

	u, rng, host, ok := ResolveProbeCDNTarget(ProbeCDNCloudflare, 5<<20)
	if !ok || u != "https://speed.cloudflare.com/__down?bytes=5242880" || rng != "" || host != "speed.cloudflare.com" {
		t.Fatalf("cloudflare target = %q %q %q %v", u, rng, host, ok)
	}
	u, rng, host, ok = ResolveProbeCDNTarget(ProbeCDNOVH, 1<<20)
	if !ok || u != "https://proof.ovh.net/files/10Mb.dat" || rng != "bytes=0-1048575" || host != "proof.ovh.net" {
		t.Fatalf("ovh target = %q %q %q %v", u, rng, host, ok)
	}
	for _, tc := range []struct {
		key   string
		bytes int
	}{{"custom", 1 << 20}, {ProbeCDNCloudflare, 0}, {ProbeCDNCloudflare, MaxThroughputBytes + 1}, {ProbeCDNOVH, -1}} {
		if _, _, _, ok := ResolveProbeCDNTarget(tc.key, tc.bytes); ok {
			t.Fatalf("expected %s/%d to be rejected", tc.key, tc.bytes)
		}
	}
}

func TestProbeStagePlanDefaultsAndBounds(t *testing.T) {
	p, err := ResolveProbeStagePlan("", 0, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Stage != ProbeStageBoth || !p.RunsConcurrency() || !p.RunsThroughput() || p.ThroughputBytes != DefaultThroughputBytes || p.ThroughputConns != DefaultThroughputConns || p.ByteBudget != DefaultThroughputByteBudget || strings.Join(p.CDNTargets, ",") != "cloudflare,ovh" {
		t.Fatalf("unexpected default plan %+v", p)
	}
	p, err = ResolveProbeStagePlan(ProbeStageConcurrency, 0, 0, 0, nil)
	if err != nil || p.RunsThroughput() || !p.RunsConcurrency() || p.ByteBudget != 0 {
		t.Fatalf("concurrency plan must not reserve throughput bytes: %+v %v", p, err)
	}
	p, err = ResolveProbeStagePlan(ProbeStageThroughput, 2<<20, 4, MaxThroughputByteBudget, []string{ProbeCDNOVH})
	if err != nil || p.RunsConcurrency() || p.ThroughputConns != 4 || strings.Join(p.CDNTargets, ",") != "ovh" {
		t.Fatalf("unexpected throughput plan %+v %v", p, err)
	}
	bad := []struct {
		name   string
		stage  string
		bytes  int
		conns  int
		budget int64
		cdns   []string
	}{
		{"unknown stage", "bulk", 0, 0, 0, nil},
		{"bytes below min", "", MinThroughputBytes - 1, 0, 0, nil},
		{"bytes above max", "", MaxThroughputBytes + 1, 0, 0, nil},
		{"conns above max", "", 0, MaxThroughputConns + 1, 0, nil},
		{"negative conns", "", 0, -1, 0, nil},
		{"budget above max", "", 0, 0, MaxThroughputByteBudget + 1, nil},
		{"negative budget", "", 0, 0, -1, nil},
		{"custom cdn", "", 0, 0, 0, []string{"https://evil.example.com/big.bin"}},
		{"duplicate cdn", "", 0, 0, 0, []string{ProbeCDNOVH, ProbeCDNOVH}},
	}
	for _, tc := range bad {
		if _, err := ResolveProbeStagePlan(tc.stage, tc.bytes, tc.conns, tc.budget, tc.cdns); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
	}
}

func TestConcurrencyProbeTaskStageValidation(t *testing.T) {
	ok := validConcurrencyPayloadJSON(`{"stage":"both","throughput_bytes":2097152,"throughput_conns":2,"byte_budget":20971520,"cdn_targets":["cloudflare","ovh"]}`)
	if err := ValidateTaskPayload(TaskConcurrencyProbe, TaskSchemaVersion(TaskConcurrencyProbe), ok); err != nil {
		t.Fatalf("expected staged payload to be valid: %v", err)
	}
	throughputOnly := validConcurrencyPayloadJSON(`{"stage":"throughput","levels":[],"rounds":0}`)
	if err := ValidateTaskPayload(TaskConcurrencyProbe, TaskSchemaVersion(TaskConcurrencyProbe), throughputOnly); err != nil {
		t.Fatalf("throughput-only stage must not require concurrency levels: %v", err)
	}
	for name, raw := range map[string]string{
		"custom cdn url":        `{"cdn_targets":["https://evil.example.com/x"]}`,
		"budget above max":      `{"byte_budget":33554433}`,
		"conns above max":       `{"throughput_conns":5}`,
		"bad stage":             `{"stage":"all"}`,
		"non zero payload":      `{"payload_bytes":65536}`,
		"concurrency no levels": `{"stage":"concurrency","levels":[]}`,
	} {
		if err := ValidateTaskPayload(TaskConcurrencyProbe, TaskSchemaVersion(TaskConcurrencyProbe), validConcurrencyPayloadJSON(raw)); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
}

func TestConcurrencyProbeResultThroughputValidation(t *testing.T) {
	agg := 9.25e6
	per := 4.6e6
	res := ConcurrencyProbeResult{
		Status:          "passed",
		Mode:            "step",
		Stage:           ProbeStageThroughput,
		Stages:          []ConcurrencyStageResult{},
		ByteBudgetUsed:  10 << 20,
		ByteBudgetLimit: DefaultThroughputByteBudget,
		Throughput: &ThroughputStageResult{
			Status: ThroughputStatusOK, CDN: ProbeCDNCloudflare, Connections: 2,
			TotalBytes: 10 << 20, DurationMS: 1200, AggregateBps: &agg, PerConnBps: &per,
		},
	}
	if err := res.Validate(); err != nil {
		t.Fatalf("expected valid throughput result: %v", err)
	}
	mutate := map[string]func(r *ConcurrencyProbeResult){
		"used over limit":  func(r *ConcurrencyProbeResult) { r.ByteBudgetUsed = r.ByteBudgetLimit + 1 },
		"limit over max":   func(r *ConcurrencyProbeResult) { r.ByteBudgetLimit = MaxThroughputByteBudget + 1 },
		"unknown cdn":      func(r *ConcurrencyProbeResult) { r.Throughput.CDN = "evil" },
		"bad status":       func(r *ConcurrencyProbeResult) { r.Throughput.Status = "great" },
		"too many conns":   func(r *ConcurrencyProbeResult) { r.Throughput.Connections = MaxThroughputConns + 1 },
		"bytes over limit": func(r *ConcurrencyProbeResult) { r.Throughput.TotalBytes = MaxThroughputByteBudget + 1 },
		"bad stage":        func(r *ConcurrencyProbeResult) { r.Stage = "bulk" },
		"bottleneck keeps max": func(r *ConcurrencyProbeResult) {
			r.CenterBottleneck, r.BottleneckReason = true, "受中心带宽限制，结果不可信"
			v := 4
			r.MaxStableConcurrency = &v
		},
		"bottleneck without reason": func(r *ConcurrencyProbeResult) { r.CenterBottleneck = true },
	}
	for name, fn := range mutate {
		raw, _ := json.Marshal(res)
		var cp ConcurrencyProbeResult
		_ = json.Unmarshal(raw, &cp)
		fn(&cp)
		if err := cp.Validate(); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
}

func TestAIProbeStatusMapping(t *testing.T) {
	for status, want := range map[string]*bool{
		AIProbeReachable:   ptrBool(true),
		AIProbeGeoBlocked:  ptrBool(false),
		AIProbeCFChallenge: ptrBool(false),
		AIProbeUnreachable: ptrBool(false),
		AIProbeUnknown:     nil,
		"":                 nil,
		"weird":            nil,
	} {
		got := AIProbeOK(status)
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Fatalf("AIProbeOK(%q) = %v, want %v", status, got, want)
		}
	}
	for _, p := range []string{AIProviderOpenAI, AIProviderAnthropic, AIProviderGoogle} {
		u, ok := AIProbeURL(p)
		if !ok || !strings.HasPrefix(u, "https://") {
			t.Fatalf("missing probe url for %s", p)
		}
	}
	if _, ok := AIProbeURL("https://evil.example.com"); ok {
		t.Fatal("custom provider must be rejected")
	}
}

func ptrBool(v bool) *bool { return &v }

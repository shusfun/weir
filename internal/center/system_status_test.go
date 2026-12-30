package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/dsh"
)

func TestSystemStatusMissingAndStaleRemainUnknown(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	now := time.Now().UTC()
	gate := pairFakeGate(t, admin)
	if _, err := s.Store.Ent.Gate.UpdateOneID(int(gate.id)).SetLastSeenAt(now).Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	caps := contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64", OS: "linux", Tasks: map[string]int{contracts.TaskSubscriptionFetch: 1}}
	if err := s.Store.Tasks.SetCapabilities(t.Context(), int(gate.id), caps); err != nil {
		t.Fatal(err)
	}
	if err := s.recordWorkerResources(t.Context(), int(gate.id), contracts.WorkerResources{Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	w := admin.do("GET", "/api/v1/admin/workers/system", nil, nil)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("system snapshot: %d %s", w.Code, w.Body.String())
	}
	var snapshot struct {
		Center struct{ Host *contracts.HostSample }
		Gates  []systemGateSnapshot
		Judge  componentHealth
	}
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Center.Host != nil || len(snapshot.Gates) != 1 || snapshot.Gates[0].Kernels["xray"].State != "unknown" || snapshot.Judge.State != "disabled" {
		t.Fatalf("unknown or stale observations became healthy: %s", w.Body.String())
	}
	if snapshot.Gates[0].Active == nil || *snapshot.Gates[0].Active != 0 || snapshot.Gates[0].Limit == nil || *snapshot.Gates[0].Limit != 1 {
		t.Fatalf("known worker occupancy missing: %s", w.Body.String())
	}
	if got := processHealth(contracts.ProcessSample{State: "running", ObservedAt: now.Add(time.Hour)}, true, "v1", now); got.State != "unknown" {
		t.Fatal("future process observation accepted")
	}
	if got := processHealth(contracts.ProcessSample{State: "stopped", ObservedAt: now}, true, "v1", now); got.State != "stopped" {
		t.Fatal("confirmed stop reported as unknown")
	}
}

func TestSystemStatusDSHProjectionExcludesTokensAndOldHeartbeat(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, Version: "test", AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	s.dsh.mu.Lock()
	s.dsh.domain, s.dsh.verified = "dsh.example.test", true
	s.dsh.desired = dsh.Desired{Generation: 9}
	s.dsh.cacheAt = now
	s.dsh.cache = dsh.AgentStatus{Status: dsh.Status{State: "running", Version: "test", Logs: []string{"PRIVATE_TASK_TEXT"}}, Generation: 9, TrustedHost: "dsh.example.test", Port: 12345, Token: "PRIVATE_LAUNCH_TOKEN", Heartbeat: now}
	s.dsh.mu.Unlock()
	w := admin.do("GET", "/api/v1/admin/workers/system", nil, nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), "PRIVATE_") || !strings.Contains(w.Body.String(), `"background_enabled":true`) {
		t.Fatalf("dsh status projection: %d %s", w.Code, w.Body.String())
	}
	s.dsh.mu.Lock()
	s.dsh.cacheAt = time.Now()
	s.dsh.cache.Heartbeat = now.Add(-time.Minute)
	s.dsh.mu.Unlock()
	value, err := s.dshHealth(t.Context(), now)
	if err != nil || value["health"].(componentHealth).State != "unknown" || value["background_enabled"] != false {
		t.Fatalf("stale dsh stayed healthy: %+v %v", value, err)
	}
	for _, kind := range []string{"judge", "dsh"} {
		w = admin.do("POST", "/api/v1/admin/workers/diagnostics/preview", map[string]any{"items": []map[string]string{{"kind": kind, "id": "current"}}}, nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), "PRIVATE_") {
			t.Fatalf("component diagnostic leaked secrets: %s %d %s", kind, w.Code, w.Body.String())
		}
	}
}

func TestSystemStatusJudgeSnapshotFollowsRealCalls(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	if h := s.judgeHealthSnapshot(t.Context()); h.State != "disabled" {
		t.Fatalf("unconfigured judge health = %+v, want disabled", h)
	}
	configured := judgeSettings{Enabled: true, Protocol: string(judgeProtocolOpenAIChat), BaseURL: "http://127.0.0.1:11435/v1", Model: "cheap-model"}
	if _, err := s.Store.Ent.Setting.Create().SetKey(judgeSettingKey).SetValue(mustToMap(t, configured)).Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h := s.judgeHealthSnapshot(t.Context()); h.State != "unknown" {
		t.Fatalf("never-called judge health = %+v, want unknown", h)
	}
	s.recordJudgeHealth(s.judgeHealthEpoch(), true, "", "cheap-model", 18)
	if h := s.judgeHealthSnapshot(t.Context()); h.State != "ok" || h.Model != "cheap-model" {
		t.Fatalf("after ok call = %+v, want ok", h)
	}
	s.recordJudgeHealth(s.judgeHealthEpoch(), false, "judge_http_error", "cheap-model", 25)
	if h := s.judgeHealthSnapshot(t.Context()); h.State != "failed" || h.Code != "judge_http_error" {
		t.Fatalf("after failed call = %+v, want failed/judge_http_error", h)
	}
}

func TestSystemStatusAndAdminDSHGenerationConsistent(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, Domain: "dsh.example.com", Version: "test", AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, pair := range [][2]int64{{41, 42}, {99, 99}} {
		s.dsh.mu.Lock()
		s.dsh.domain = "dsh.example.com"
		s.dsh.verified = true
		s.dsh.desired = dsh.Desired{Generation: pair[1]}
		s.dsh.cacheAt = time.Now()
		s.dsh.cache = dsh.AgentStatus{
			Status:      dsh.Status{State: "running", Version: "test"},
			Generation:  pair[0],
			TrustedHost: "dsh.example.com",
			Port:        12345,
			Token:       "PRIVATE_LAUNCH_TOKEN",
			Heartbeat:   now,
		}
		s.dsh.mu.Unlock()

		dshResp := mustJSON(t, admin, "GET", "/api/v1/admin/dsh", nil, 200)
		sysResp := mustJSON(t, admin, "GET", "/api/v1/admin/workers/system", nil, 200)
		sysDSH := sysResp["dsh"].(map[string]any)
		if int64(dshResp["generation"].(float64)) != pair[0] || int64(dshResp["desired_generation"].(float64)) != pair[1] {
			t.Fatalf("/admin/dsh generation mismatch for %v: %v", pair, dshResp)
		}
		if dshResp["generation"] != sysDSH["generation"] || dshResp["desired_generation"] != sysDSH["desired_generation"] {
			t.Fatalf("generation disagreement between /admin/dsh (%v, %v) and system_status (%v, %v)",
				dshResp["generation"], dshResp["desired_generation"], sysDSH["generation"], sysDSH["desired_generation"])
		}
	}
}

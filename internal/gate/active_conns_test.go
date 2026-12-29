package gate

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestActiveConnCounterCountsErrorStaleAndCopy(t *testing.T) {
	var c activeConnCounter
	t0 := time.Date(2026, 12, 28, 5, 0, 0, 0, time.UTC)

	// 初始为空 → 未知（nil）
	if got := c.snapshotAt(t0); got != nil {
		t.Fatalf("empty snapshot = %v, want nil", got)
	}

	// 正常计数（含 0 连接，不能变成 nil）
	c.observeAt("sing-box", []nativeConnection{{ID: "1"}, {ID: "2"}, {ID: "3"}}, nil, t0)
	c.observeAt("xray", nil, nil, t0)
	got := c.snapshotAt(t0.Add(30 * time.Second))
	if got == nil || got["sing-box"] == nil || *got["sing-box"] != 3 {
		t.Fatalf("sing-box count = %+v, want 3", got)
	}
	if got["xray"] == nil || *got["xray"] != 0 {
		t.Fatalf("xray count = %+v, want 0", got)
	}

	// 修改返回副本不影响内部状态
	*got["sing-box"] = 999
	got["injected"] = got["sing-box"]
	again := c.snapshotAt(t0.Add(time.Minute))
	if *again["sing-box"] != 3 {
		t.Fatalf("snapshot mutated internal state: %d", *again["sing-box"])
	}
	if _, ok := again["injected"]; ok {
		t.Fatalf("snapshot map mutation leaked: %+v", again)
	}

	// 某内核读取失败 → 该内核记为 nil，不抹掉其他内核
	c.observeAt("sing-box", []nativeConnection{{ID: "1"}}, errors.New("native_api_unavailable"), t0.Add(time.Minute))
	afterErr := c.snapshotAt(t0.Add(90 * time.Second))
	if afterErr == nil {
		t.Fatal("expected non-nil snapshot with nil sing-box entry")
	}
	if v, ok := afterErr["sing-box"]; !ok || v != nil {
		t.Fatalf("errored engine sing-box = (%v, %v), want (nil, true)", v, ok)
	}
	if afterErr["xray"] == nil || *afterErr["xray"] != 0 {
		t.Fatalf("unaffected engine xray = %+v, want 0", afterErr["xray"])
	}

	// 恰好在 2 分钟边界仍有效；超过 2 分钟视为未知（nil）
	if border := c.snapshotAt(t0.Add(3 * time.Minute)); border == nil {
		t.Fatal("snapshot at exactly 2m should still be valid")
	}
	if stale := c.snapshotAt(t0.Add(3*time.Minute + time.Millisecond)); stale != nil {
		t.Fatalf("stale snapshot = %+v, want nil", stale)
	}
}

func TestAgentHeartbeatCarriesActiveConnectionsAndNilOnError(t *testing.T) {
	var received []contracts.Heartbeat
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var hb contracts.Heartbeat
		if err := json.NewDecoder(r.Body).Decode(&hb); err != nil {
			t.Errorf("decode heartbeat: %v", err)
			w.WriteHeader(400)
			return
		}
		received = append(received, hb)
		_ = json.NewEncoder(w).Encode(contracts.HeartbeatReply{
			HeartbeatProtocol: contracts.HeartbeatProtocol,
			Digest:            hb.Digest,
		})
	}))
	defer srv.Close()

	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(HelperStatus{})
	}))
	defer helper.Close()

	a := &Agent{
		center: &centerClient{center: srv.URL, http: srv.Client(), token: "test", until: time.Now().Add(time.Hour)},
		helper: &helperClient{http: &http.Client{Transport: helperTestTransport{url: helper.URL, base: http.DefaultTransport}}},
	}

	// 1. 无观测数据时，ActiveConnections 为 nil（不是 0）
	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("heartbeat without obs: %v", err)
	}
	if len(received) != 1 || received[0].ActiveConnections != nil {
		t.Fatalf("empty active connections heartbeat = %+v, want nil", received)
	}

	// 2. 正常观测到 2 个连接和 0 个连接时，轻量心跳也要携带 ActiveConnections（含 0，不能丢）
	now := time.Now().UTC()
	a.activeConns.observeAt("sing-box", []nativeConnection{{ID: "a"}, {ID: "b"}}, nil, now)
	a.activeConns.observeAt("xray", nil, nil, now)
	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("heartbeat with counts: %v", err)
	}
	got := received[1].ActiveConnections
	if got == nil || got["sing-box"] == nil || *got["sing-box"] != 2 {
		t.Fatalf("sing-box active_connections = %+v, want 2", got)
	}
	if got["xray"] == nil || *got["xray"] != 0 {
		t.Fatalf("xray active_connections = %+v, want 0", got)
	}

	// 3. 某内核读取失败时，该内核值必须是 nil（不是 0），并完整透传到轻量心跳
	a.activeConns.observeAt("sing-box", nil, errors.New("native_api_unavailable"), now)
	if err := a.heartbeat(t.Context()); err != nil {
		t.Fatalf("heartbeat with error obs: %v", err)
	}
	afterErr := received[2].ActiveConnections
	if afterErr == nil {
		t.Fatal("expected ActiveConnections map with nil entry, got nil map")
	}
	if v, ok := afterErr["sing-box"]; !ok || v != nil {
		t.Fatalf("errored engine sing-box = (%v, %v), want (nil, true)", v, ok)
	}
	if afterErr["xray"] == nil || *afterErr["xray"] != 0 {
		t.Fatalf("unaffected engine xray = %+v, want 0", afterErr["xray"])
	}
}

package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestGateHelperSubprocess(t *testing.T) {
	mode := os.Getenv("WEIR_TEST_HELPER_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "crash_count":
		countFile := os.Getenv("WEIR_TEST_COUNT_FILE")
		f, err := os.OpenFile(countFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.WriteString("x")
			_ = f.Close()
		}
		os.Exit(1)
	case "exit_after":
		os.Exit(0)
	}
}

func buildCrashBinary(t *testing.T, countFile string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	bin := filepath.Join(dir, "fakekernel")
	if strings.HasSuffix(os.Args[0], ".exe") {
		bin += ".exe"
	}
	code := `package main
import "os"
func main() {
	if f, err := os.OpenFile(` + strconv.Quote(countFile) + `, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.WriteString("x")
		_ = f.Close()
	}
	os.Exit(1)
}
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "build", "-o", bin, src).CombinedOutput()
	if err != nil {
		t.Fatalf("build crash binary: %v\n%s", err, out)
	}
	return bin
}

// Stop() called while keep() is sleeping in backoff must interrupt backoff
// and never restart the stopped kernel.
func TestSupervisorStopDuringBackoff(t *testing.T) {
	countFile := filepath.Join(t.TempDir(), "starts")
	bin := buildCrashBinary(t, countFile)
	pr := &proc{name: "sing-box", done: make(chan struct{})}
	sup := NewSupervisor(Paths{CoresDir: t.TempDir()})
	sup.stopGrace = 50 * time.Millisecond
	sup.killWait = 2 * time.Second
	sup.procs["sing-box"] = pr

	started := make(chan error, 1)
	go sup.keep(pr, bin, started)
	if err := <-started; err != nil {
		t.Fatalf("initial start failed: %v", err)
	}

	// Wait until the first crash has been recorded (now keep is in 1s backoff sleep).
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(countFile); err == nil && len(b) >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Give keep() a brief moment to enter backoff wait after Wait() returns.
	time.Sleep(100 * time.Millisecond)

	stopStart := time.Now()
	sup.Stop("sing-box")
	stopElapsed := time.Since(stopStart)

	select {
	case <-pr.done:
	case <-time.After(3 * time.Second):
		t.Fatal("keep goroutine did not exit after Stop during backoff")
	}
	// Wait past the 1s backoff window to prove it does not wake up and restart.
	time.Sleep(1200 * time.Millisecond)
	b, _ := os.ReadFile(countFile)
	if len(b) != 1 {
		t.Fatalf("stopped kernel restarted during backoff: start count=%d (want 1)", len(b))
	}
	if stopElapsed >= 900*time.Millisecond {
		t.Fatalf("Stop should interrupt backoff promptly, took %v", stopElapsed)
	}
}

// Gate side: applyExecution transient error must not set FailedRevision.
func TestApplyExecutionTransientErrorDoesNotSetFailedRevision(t *testing.T) {
	dir := t.TempDir()
	cfg := contracts.GateConfig{
		Revision:     7,
		ExecutionSeq: 1,
		Credentials:  []contracts.Credential{{StatsKey: "c1", UserKey: "u1"}},
		Budgets:      map[string]contracts.GateBudget{"u1": {Allocated: 1000, Used: 400}},
	}
	st, err := loadState(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.Config, st.Applied = &cfg, cfg.Revision
	st.Totals["c1"] = Counter{Down: 400}
	st.resetBaseline(cfg)
	st.Signature = signature(cfg, time.Now(), st.exhausted(cfg))
	// Point helper to a nonexistent unix socket so ensureCerts/Apply returns a transient error.
	a := &Agent{
		P:      Paths{Data: dir, Socket: filepath.Join(dir, "missing.sock")},
		st:     st,
		helper: newHelperClient(filepath.Join(dir, "missing.sock")),
		center: &centerClient{},
	}
	// Trigger signature change by exhausting quota via new budget.
	notice := contracts.GateConfig{
		ExecutionOnly: true,
		ExecutionSeq:  2,
		Budgets:       map[string]contracts.GateBudget{"u1": {Allocated: 400, Used: 400}},
	}
	state, err := a.applySyncedConfig(t.Context(), notice)
	if err == nil {
		// On buggy code, applyExecution swallows err into state.FailedRevision.
		if state.FailedRevision != 0 {
			t.Fatalf("transient error in applyExecution polluted FailedRevision=%d error=%q", state.FailedRevision, state.Error)
		}
		t.Fatal("expected transient error to be returned so workerLoop retries")
	}
	if state.FailedRevision != 0 {
		t.Fatalf("expected FailedRevision=0 on transient error, got %d", state.FailedRevision)
	}
}

func startMockHelper(t *testing.T, handler http.Handler) (string, *helperClient) {
	t.Helper()
	dir, err := os.MkdirTemp("", "whb2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "h.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock, newHelperClient(sock)
}

func newLoopTestAgent(t *testing.T, hc *helperClient, centerHandler http.HandlerFunc) *Agent {
	t.Helper()
	dir := t.TempDir()
	srv := httptest.NewServer(centerHandler)
	t.Cleanup(srv.Close)
	cc := &centerClient{
		center: srv.URL,
		http:   srv.Client(),
		long:   srv.Client(),
		token:  "tok",
		until:  time.Now().Add(time.Hour),
	}
	st, err := loadState(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	return &Agent{
		P:      Paths{Data: dir, CertsDir: filepath.Join(dir, "certs"), CoresDir: filepath.Join(dir, "cores")},
		cfg:    Config{Center: srv.URL, GateID: 1},
		center: cc,
		helper: hc,
		st:     st,
		pids:   map[string]int{},
	}
}

// workerLoop must retry POST /agent/state after a 503 without re-applying the config.
func TestWorkerLoopRetriesPendingStateReportWithoutReapplying(t *testing.T) {
	var applyCalls atomic.Int32
	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(HelperStatus{Installed: map[string][]string{}, Running: map[string]int{}, Certs: map[string]string{}})
		case "/apply":
			applyCalls.Add(1)
			_ = json.NewEncoder(w).Encode(ApplyResult{OK: true, Mode: contracts.ApplyUnchanged, PID: map[string]int{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	var stateCalls atomic.Int32
	gotRev1 := make(chan int64, 1)
	stateFailedOnce := make(chan struct{})
	var failOnce sync.Once
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/poll":
			var req contracts.AgentPoll
			_ = json.NewDecoder(r.Body).Decode(&req)
			reply := contracts.AgentPollReply{
				Protocol:          contracts.AgentProtocol,
				MeterProtocol:     2,
				HeartbeatProtocol: contracts.HeartbeatProtocol,
			}
			if req.ConfigRevision < 1 {
				reply.Config = &contracts.GateConfig{Revision: 1}
			} else {
				select {
				case <-r.Context().Done():
					return
				case <-stateFailedOnce:
				}
			}
			_ = json.NewEncoder(w).Encode(reply)
		case "/api/v1/agent/state":
			var st contracts.GateState
			_ = json.NewDecoder(r.Body).Decode(&st)
			if stateCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"code":"temp","message":"temp"}}`))
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				failOnce.Do(func() { close(stateFailedOnce) })
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case gotRev1 <- st.AppliedRevision:
			default:
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	a.workerSleep = func(ctx context.Context, _ time.Duration) {
		select {
		case <-stateFailedOnce:
		case <-ctx.Done():
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		a.workerLoop(ctx)
	}()

	select {
	case rev := <-gotRev1:
		cancel()
		if rev != 1 {
			t.Fatalf("retried AppliedRevision=%d, want 1", rev)
		}
	case <-time.After(4 * time.Second):
		cancel()
		<-done
		t.Fatalf("workerLoop never retried POST /agent/state (stateCalls=%d applyCalls=%d)", stateCalls.Load(), applyCalls.Load())
	}
	<-done
	if applyCalls.Load() != 1 {
		t.Fatalf("config re-applied unnecessarily: applyCalls=%d, want 1", applyCalls.Load())
	}
}

// Gate side: 409 config_unavailable must not trigger resending Capabilities.
func TestWorkerLoopPoll409DistinguishesConfigUnavailable(t *testing.T) {
	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	var mu sync.Mutex
	var pollReqs []contracts.AgentPoll
	var sleepDurs []time.Duration
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agent/poll" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req contracts.AgentPoll
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		pollReqs = append(pollReqs, req)
		n := len(pollReqs)
		mu.Unlock()
		switch n {
		case 1:
			// Initial poll always sends caps; respond 200 to clear sendCaps.
			_ = json.NewEncoder(w).Encode(contracts.AgentPollReply{
				Protocol:          contracts.AgentProtocol,
				MeterProtocol:     2,
				HeartbeatProtocol: contracts.HeartbeatProtocol,
			})
		case 2:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":{"code":"config_unavailable","message":"compile failed"}}`))
		case 3:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":{"code":"capabilities_required","message":"caps missing"}}`))
		default:
			cancel()
			_ = json.NewEncoder(w).Encode(contracts.AgentPollReply{
				Protocol:          contracts.AgentProtocol,
				MeterProtocol:     2,
				HeartbeatProtocol: contracts.HeartbeatProtocol,
			})
		}
	})
	a.workerSleep = func(_ context.Context, d time.Duration) {
		mu.Lock()
		sleepDurs = append(sleepDurs, d)
		mu.Unlock()
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		a.workerLoop(ctx)
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		cancel()
		<-done
		t.Fatal("timed out waiting for poll sequence")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(pollReqs) < 4 {
		t.Fatalf("expected at least 4 polls, got %d", len(pollReqs))
	}
	if len(sleepDurs) < 2 || sleepDurs[0] != 5*time.Second || sleepDurs[1] != 5*time.Second {
		t.Fatalf("expected two 5s error backoffs, got %v", sleepDurs)
	}
	if pollReqs[2].Capabilities != nil {
		t.Fatal("409 config_unavailable must not trigger resending Capabilities")
	}
	if pollReqs[3].Capabilities == nil {
		t.Fatal("409 capabilities_required must trigger resending Capabilities")
	}
}

// applySyncedConfig in workerLoop must not hold a.mu while blocked in helper IO.
func TestApplyDoesNotHoldStateLockDuringIO(t *testing.T) {
	inStatus := make(chan struct{})
	releaseStatus := make(chan struct{})
	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			select {
			case <-inStatus:
			default:
				close(inStatus)
			}
			<-releaseStatus
			_ = json.NewEncoder(w).Encode(HelperStatus{Installed: map[string][]string{}, Running: map[string]int{}, Certs: map[string]string{}})
		case "/apply":
			_ = json.NewEncoder(w).Encode(ApplyResult{OK: true, Mode: contracts.ApplyUnchanged, PID: map[string]int{}})
		}
	}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var polled atomic.Int32
	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/poll":
			reply := contracts.AgentPollReply{
				Protocol:          contracts.AgentProtocol,
				MeterProtocol:     2,
				HeartbeatProtocol: contracts.HeartbeatProtocol,
			}
			if polled.Add(1) == 1 {
				reply.Config = &contracts.GateConfig{
					Revision: 2,
					Kernels:  map[string]contracts.Kernel{"xray": {Version: "26.3.27"}},
				}
			} else {
				<-r.Context().Done()
				return
			}
			_ = json.NewEncoder(w).Encode(reply)
		case "/api/v1/agent/state":
			_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.workerLoop(ctx)
	}()

	select {
	case <-inStatus:
	case <-time.After(3 * time.Second):
		close(releaseStatus)
		cancel()
		<-done
		t.Fatal("apply never reached helper /status")
	}

	gotLock := make(chan struct{})
	go func() {
		_ = a.appliedRevision()
		close(gotLock)
	}()
	select {
	case <-gotLock:
	case <-time.After(300 * time.Millisecond):
		close(releaseStatus)
		cancel()
		<-done
		t.Fatal("a.mu remained locked while applySyncedConfig waited on helper IO")
	}
	close(releaseStatus)
	cancel()
	<-done
}

// reportClientGeo must drop deterministic 4xx batches and retain 5xx batches for retry.
func TestReportClientGeoDrops4xxRetries5xx(t *testing.T) {
	now := time.Now().UTC()
	mkBatch := func(nodeID int64) contracts.ClientGeoBatch {
		return contracts.ClientGeoBatch{
			GateID:   1,
			SentAt:   now,
			WindowMS: contracts.ClientGeoBatchWindowMS,
			Samples: []contracts.ClientGeoSample{{
				Source:     contracts.ClientGeoSourceSingBox,
				Via:        contracts.ClientGeoViaDirect,
				NodeID:     nodeID,
				Geo:        contracts.ClientGeoKey{Country: "US", City: "nyc"},
				Clients:    1,
				BytesKnown: true,
				Up:         10,
				Down:       20,
				LastSeen:   now,
			}},
		}
	}
	a := newLoopTestAgent(t, nil, func(w http.ResponseWriter, r *http.Request) {
		var b contracts.ClientGeoBatch
		_ = json.NewDecoder(r.Body).Decode(&b)
		switch b.Samples[0].NodeID {
		case 101:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"unknown_stats_key","message":"bad key"}}`))
		case 102:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"node_not_owned","message":"forbidden"}}`))
		case 103:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"busy","message":"retry later"}}`))
		}
	})
	a.initClientGeo()
	a.pendingClientGeo.Push(mkBatch(101))
	a.pendingClientGeo.Push(mkBatch(102))
	a.pendingClientGeo.Push(mkBatch(103))

	err := a.reportClientGeo(t.Context())
	if err == nil {
		t.Fatal("expected error from 503 batch")
	}
	if got := a.pendingClientGeo.Len(); got != 1 {
		t.Fatalf("pendingClientGeo.Len()=%d, want 1 (only 503 batch retained)", got)
	}
	batches, _, _ := a.pendingClientGeo.PopAll()
	if len(batches) != 1 || batches[0].Samples[0].NodeID != 103 {
		t.Fatalf("unexpected retained batches: %+v", batches)
	}
}

// other bucket preserves overflow counters, client set is bounded per bucket, MergeSample sanitizes inputs.
func TestClientGeoOtherBucketClientCapAndMergeSanitize(t *testing.T) {
	now := time.Now().UTC()

	// 1. maxEntries=2 with 3 distinct keys must preserve total bytes via "other" bucket.
	agg := newClientGeoAggregator(2)
	agg.Record(contracts.ClientGeoSourceSingBox, contracts.ClientGeoViaDirect, 1, "", "",
		contracts.ClientGeoKey{Country: "US", City: "a"}, 1, true, 10, 20, 1, 0, "", now)
	agg.Record(contracts.ClientGeoSourceSingBox, contracts.ClientGeoViaDirect, 1, "", "",
		contracts.ClientGeoKey{Country: "US", City: "b"}, 2, true, 30, 40, 2, 0, "", now)
	agg.Record(contracts.ClientGeoSourceSingBox, contracts.ClientGeoViaDirect, 1, "", "",
		contracts.ClientGeoKey{Country: "US", City: "c"}, 3, true, 50, 60, 3, 0, "", now)
	samples, dropped, truncated := agg.Drain()
	if len(samples) > 2 || dropped != 1 || !truncated {
		t.Fatalf("drain = len:%d dropped:%d trunc:%v", len(samples), dropped, truncated)
	}
	var sumUp, sumDown, sumErr int64
	foundOther := false
	for _, s := range samples {
		sumUp += s.Up
		sumDown += s.Down
		sumErr += s.Errors
		if s.Geo.City == "other" {
			foundOther = true
		}
	}
	if !foundOther || sumUp != 90 || sumDown != 120 || sumErr != 6 {
		t.Fatalf("overflow counters lost: foundOther=%v up=%d down=%d err=%d samples=%+v", foundOther, sumUp, sumDown, sumErr, samples)
	}

	// 2. Single bucket client set must be capped.
	aggCap := newClientGeoAggregator(10)
	for i := uint64(1); i <= 5000; i++ {
		aggCap.Record(contracts.ClientGeoSourceSingBox, contracts.ClientGeoViaDirect, 1, "", "",
			contracts.ClientGeoKey{Country: "US", City: "flood"}, i, true, 1, 1, 0, 0, "", now)
	}
	sCap, _, _ := aggCap.Drain()
	if len(sCap) != 1 || sCap[0].Clients >= 5000 {
		t.Fatalf("client set unbounded: len=%d clients=%d", len(sCap), sCap[0].Clients)
	}

	// 3. MergeSample must sanitize !BytesKnown and negative fields on first insert.
	aggM := newClientGeoAggregator(10)
	aggM.MergeSample(contracts.ClientGeoSample{
		Source:     contracts.ClientGeoSourceEdgeFront,
		Via:        contracts.ClientGeoViaEdge,
		NodeID:     1,
		Geo:        contracts.ClientGeoKey{Country: "JP", City: "tokyo"},
		Clients:    -2,
		BytesKnown: false,
		Up:         100,
		Down:       -5,
		Errors:     -3,
		LowGoodput: -1,
		LastSeen:   now,
	})
	sM, _, _ := aggM.Drain()
	if len(sM) != 1 {
		t.Fatalf("expected 1 sample, got %d", len(sM))
	}
	if sM[0].Up != 0 || sM[0].Down != 0 || sM[0].Clients != 0 || sM[0].Errors != 0 || sM[0].LowGoodput != 0 {
		t.Fatalf("MergeSample kept dirty values: %+v", sM[0])
	}
}

// collect must handle lines >64KiB without stalling, and Running() must not race cmd.Wait().
func TestSupervisorCollectLongLineAndRunningRace(t *testing.T) {
	pr := &proc{name: "xray", done: make(chan struct{})}
	sup := NewSupervisor(Paths{})
	longLine := strings.Repeat("a", 128<<10)
	input := longLine + "\nafter-long-line\n"
	sup.collect(pr, strings.NewReader(input))
	if len(pr.logs) < 2 || pr.logs[len(pr.logs)-1] != "after-long-line" {
		t.Fatalf("collect stalled on long line: len=%d last=%q", len(pr.logs), lastStr(pr.logs))
	}

	// Race test: Running() concurrent with process exit via Wait().
	cmd := exec.Command(os.Args[0], "-test.run=^TestGateHelperSubprocess$")
	cmd.Env = append(os.Environ(), "WEIR_TEST_HELPER_MODE=exit_after")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pr2 := &proc{name: "sing-box", cmd: cmd, done: make(chan struct{})}
	sup.mu.Lock()
	sup.procs["sing-box"] = pr2
	sup.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	for {
		_ = sup.Running()
		select {
		case <-done:
			return
		default:
		}
	}
}

func lastStr(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}

// helper.Status must synchronize a.pids so xray OnlineUsersProbeCache receives real PID.
func TestAgentUpdatesPIDsForXrayProbeCache(t *testing.T) {
	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(HelperStatus{
				Installed: map[string][]string{},
				Running:   map[string]int{"xray": 4242},
				Instances: map[string]string{"xray": "inst-1"},
				Certs:     map[string]string{},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"accepted": true})
	})
	a.st.Config = &contracts.GateConfig{Revision: 1}
	_ = a.meter(t.Context())
	a.mu.Lock()
	got := a.pids["xray"]
	a.mu.Unlock()
	if got != 4242 {
		t.Fatalf("a.pids[xray]=%d, want 4242", got)
	}
}

// maskIPs must preserve timestamps and mask leading-:: IPv6 literals.
func TestMaskIPsPreservesTimestampsAndMasksShortIPv6(t *testing.T) {
	in := "2026/12/22 18:39:50 client=::1 err=::ffff:192.0.2.1 ipv6=2001:db8::1 ipv4=203.0.113.5"
	got := maskIPs(in)
	if !strings.Contains(got, "18:39:50") {
		t.Fatalf("timestamp corrupted: %q", got)
	}
	for _, raw := range []string{"::1", "::ffff:192.0.2.1", "2001:db8::1", "203.0.113.5"} {
		if strings.Contains(got, raw) {
			t.Fatalf("IP %q not masked in %q", raw, got)
		}
	}
}

// helperClient.do() preserves error JSON for non-*ApplyResult out and escapes Restart name.
func TestHelperClientDoPreservesErrorAndEscapesRestart(t *testing.T) {
	var gotRawQuery string
	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/diagnostics":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"bad_kernel_name"}`))
		case "/restart":
			gotRawQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	if _, err := hc.Diagnostics(t.Context(), "invalid"); err == nil || !strings.Contains(err.Error(), "bad_kernel_name") {
		t.Fatalf("expected bad_kernel_name in error, got %v", err)
	}
	if err := hc.Restart(t.Context(), "a&b=c"); err != nil {
		t.Fatalf("Restart unexpected error: %v", err)
	}
	if gotRawQuery != "name=a%26b%3Dc" {
		t.Fatalf("Restart RawQuery=%q, want %q", gotRawQuery, "name=a%26b%3Dc")
	}
}

// installKernel and release stream to temp file and verify SHA-256 without leaving temp files on error.
func TestHelperInstallKernelAndReleaseStreaming(t *testing.T) {
	p := newTestHelperPaths(t)
	h := NewHelper(p)
	h.ProcRoot = t.TempDir()
	h.releaseRestart = func() {}

	// Valid kernel install.
	payload := bytes.Repeat([]byte("kernel-bin-"), 1024)
	req := httptest.NewRequest(http.MethodPost, "/kernel", bytes.NewReader(payload))
	req.Header.Set("X-Kernel", "xray")
	req.Header.Set("X-Version", "26.3.27")
	req.Header.Set("X-SHA256", sumOf(payload))
	rw := httptest.NewRecorder()
	h.Handler().ServeHTTP(rw, req)
	if rw.Code != http.StatusOK {
		t.Fatalf("installKernel valid = %d %s", rw.Code, rw.Body.String())
	}
	got, err := os.ReadFile(filepath.Join(p.KernelsDir, "xray-26.3.27"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("installed kernel mismatch: err=%v len=%d", err, len(got))
	}

	// Checksum mismatch leaves no temp files behind.
	badReq := httptest.NewRequest(http.MethodPost, "/kernel", bytes.NewReader([]byte("corrupt")))
	badReq.Header.Set("X-Kernel", "xray")
	badReq.Header.Set("X-Version", "26.3.28")
	badReq.Header.Set("X-SHA256", sumOf([]byte("expected")))
	badRW := httptest.NewRecorder()
	h.Handler().ServeHTTP(badRW, badReq)
	if badRW.Code != http.StatusUnprocessableEntity {
		t.Fatalf("installKernel bad sum = %d %s", badRW.Code, badRW.Body.String())
	}
	entries, _ := os.ReadDir(p.KernelsDir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".new") || strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file in KernelsDir: %s", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(p.KernelsDir, "xray-26.3.28")); !os.IsNotExist(err) {
		t.Fatal("bad checksum kernel should not be installed")
	}

	// Verify reader streaming error handling does not panic on io.ErrUnexpectedEOF.
	errReq := httptest.NewRequest(http.MethodPost, "/kernel", &errReader{err: errors.New("boom")})
	errReq.Header.Set("X-Kernel", "xray")
	errReq.Header.Set("X-Version", "26.3.29")
	errReq.Header.Set("X-SHA256", sumOf([]byte("x")))
	errRW := httptest.NewRecorder()
	h.Handler().ServeHTTP(errRW, errReq)
	if errRW.Code != http.StatusUnprocessableEntity {
		t.Fatalf("installKernel read error = %d %s", errRW.Code, errRW.Body.String())
	}
}

type errReader struct{ err error }

func (e *errReader) Read([]byte) (int, error) { return 0, e.err }

// Agent.Run must wait for liveLoop to exit before closing GeoDB and returning.
// Every network call in liveOnce aborts with the run context, so the loop is held on the live
// client-geo buffer lock instead; only a lock ignores cancellation and keeps liveLoop running
// after Run's context is gone.
func TestLiveLoopTrackedByAgentRunWaitGroup(t *testing.T) {
	inLive := make(chan struct{})
	var signalOnce sync.Once
	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/edgefront/client-geo/live") {
			signalOnce.Do(func() { close(inLive) })
			_ = json.NewEncoder(w).Encode(contracts.EdgeFrontClientGeoReply{DBReady: true})
			return
		}
		_ = json.NewEncoder(w).Encode(HelperStatus{Installed: map[string][]string{}, Running: map[string]int{}, Certs: map[string]string{}})
	}))
	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/poll":
			// The server only notices the client hanging up after the body is consumed;
			// an unread body leaves this handler, and httptest.Server.Close, waiting forever.
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	})
	a.HeartbeatEvery = time.Hour
	a.MeterEvery = time.Hour
	a.EdgeObsEvery = time.Hour
	a.ClientGeoEvery = time.Hour

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan error, 1)
	go func() {
		runDone <- a.Run(ctx)
	}()

	// Wait until Agent.Run sets runCtx.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.liveMu.Lock()
		ready := a.runCtx != nil
		a.liveMu.Unlock()
		if ready {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.initClientGeo()
	a.clientGeoLive.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			a.clientGeoLive.mu.Unlock()
		}
	}
	defer unlock()
	a.startLive(30)
	select {
	case <-inLive:
	case <-time.After(3 * time.Second):
		unlock()
		cancel()
		<-runDone
		t.Fatal("liveLoop never reached the helper client-geo call")
	}
	cancel()
	// liveLoop is now blocked on the buffer lock; Run must keep waiting for it.
	select {
	case <-runDone:
		t.Fatal("Agent.Run returned while liveLoop was still running")
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	select {
	case <-runDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Agent.Run hung on shutdown")
	}
	a.liveMu.Lock()
	running := a.liveRunning
	a.liveMu.Unlock()
	if running {
		t.Fatal("Agent.Run returned before liveLoop finished")
	}
}

// waitHostUpdate must time out instead of hanging forever when status.json stays in installing.
func TestSelfUpdateHostPollTimeout(t *testing.T) {
	dir := t.TempDir()
	statusPath := filepath.Join(dir, "status.json")
	started := time.Now().UTC()
	body, _ := json.Marshal(map[string]any{
		"version":    "1.2.3",
		"state":      "installing",
		"started_at": started,
	})
	if err := os.WriteFile(statusPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	a := &Agent{P: Paths{Data: dir, Root: "/opt/weir"}}
	a.up.hostUpdateStatusPath = statusPath
	a.up.hostUpdateTimeout = 120 * time.Millisecond
	a.up.hostUpdatePollEvery = 20 * time.Millisecond

	err := a.waitHostUpdate(t.Context(), "1.2.3", started)
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("expected timeout error from waitHostUpdate, got %v", err)
	}
	// Also verify done returns nil and failed returns the error message.
	doneBody, _ := json.Marshal(map[string]any{
		"version":    "1.2.3",
		"state":      "done",
		"started_at": started,
	})
	_ = os.WriteFile(statusPath, doneBody, 0o600)
	if err := a.waitHostUpdate(t.Context(), "1.2.3", started); err != nil {
		t.Fatalf("expected nil on done status, got %v", err)
	}
	failBody, _ := json.Marshal(map[string]any{
		"version":    "1.2.3",
		"state":      "failed",
		"error":      "disk full",
		"started_at": started,
	})
	_ = os.WriteFile(statusPath, failBody, 0o600)
	if err := a.waitHostUpdate(t.Context(), "1.2.3", started); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("expected disk full failure, got %v", err)
	}
}

// repairDNS rollback must remove newly created resolved drop-in or restore previous content.
func TestRepairDNSRollbackRestoresDropIn(t *testing.T) {
	t.Run("removes_new_drop_in_on_rollback", func(t *testing.T) {
		root := t.TempDir()
		resolvPath := filepath.Join(root, "resolv.conf")
		dropInDir := filepath.Join(root, "resolved.conf.d")
		fakeBin := filepath.Join(root, "resolvectl")
		origResolv := []byte("nameserver 9.9.9.9\n")
		if err := os.WriteFile(resolvPath, origResolv, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fakeBin, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &Helper{
			P:                 Paths{Data: filepath.Join(root, "data")},
			resolvConfPath:    resolvPath,
			resolvedDropInDir: dropInDir,
			resolvectlPaths:   []string{fakeBin},
			dnsCompareFn:      func(context.Context) (string, bool) { return "hijacked", true },
		}
		if _, err := h.repairDNS(t.Context(), "public"); err == nil {
			t.Fatal("expected repairDNS failure when recheck stays hijacked")
		}
		gotResolv, _ := os.ReadFile(resolvPath)
		if !bytes.Equal(gotResolv, origResolv) {
			t.Fatalf("resolv.conf not restored: %q", string(gotResolv))
		}
		if _, err := os.Stat(filepath.Join(dropInDir, "weir.conf")); !os.IsNotExist(err) {
			t.Fatalf("expected newly created weir.conf to be removed on rollback, err=%v", err)
		}
	})

	t.Run("restores_existing_drop_in_on_rollback", func(t *testing.T) {
		root := t.TempDir()
		resolvPath := filepath.Join(root, "resolv.conf")
		dropInDir := filepath.Join(root, "resolved.conf.d")
		fakeBin := filepath.Join(root, "resolvectl")
		origResolv := []byte("nameserver 9.9.9.9\n")
		origDropIn := []byte("[Resolve]\nDNS=9.9.9.9\n")
		if err := os.MkdirAll(dropInDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(resolvPath, origResolv, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dropInDir, "weir.conf"), origDropIn, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fakeBin, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &Helper{
			P:                 Paths{Data: filepath.Join(root, "data")},
			resolvConfPath:    resolvPath,
			resolvedDropInDir: dropInDir,
			resolvectlPaths:   []string{fakeBin},
			dnsCompareFn:      func(context.Context) (string, bool) { return "hijacked", true },
		}
		if _, err := h.repairDNS(t.Context(), "public"); err == nil {
			t.Fatal("expected repairDNS failure when recheck stays hijacked")
		}
		gotDropIn, _ := os.ReadFile(filepath.Join(dropInDir, "weir.conf"))
		if !bytes.Equal(gotDropIn, origDropIn) {
			t.Fatalf("weir.conf not restored: %q", string(gotDropIn))
		}
	})
}

// Unused import guards for future subtests in this file.
var _ = fmt.Sprintf
var _ = io.Discard
var _ = strconv.Itoa

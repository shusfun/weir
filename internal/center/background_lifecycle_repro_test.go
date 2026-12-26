package center

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/geoip"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/publiclayers"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/clientgeominute"
	"github.com/shusfun/weir/internal/store/ent/edgebucketuser"
	"github.com/shusfun/weir/internal/store/ent/edgeobsrollup"
	"github.com/shusfun/weir/internal/store/ent/edgeprobesample"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/store/ent/objecthealthhourly"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/workertask"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/dsh"
)

func TestReconcileOrphanRunningActionsCancelledAndUnknown(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := t.Context()
	past := time.Now().UTC().Add(-time.Minute)

	for _, status := range []string{"cancelled", "unknown"} {
		a, err := s.Store.Ent.GateAction.Create().
			SetGateID(int(g.id)).
			SetKind(contracts.ActionLiveStart).
			SetPayload(map[string]any{"protocol": contracts.AgentProtocol}).
			SetStatus(gateaction.StatusRunning).
			SetExpiresAt(past).
			Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		req := taskqueue.Request{
			Kind:         contracts.ActionLiveStart,
			TraceID:      randomHex(16),
			Key:          "st01:" + status + ":" + itoa(a.ID),
			Payload:      json.RawMessage(`{"seconds":10}`),
			Requirements: contracts.TaskRequirements{TargetGateID: int(g.id)},
			Candidates:   []int{int(g.id)},
			Deadline:     past,
			LegacyID:     a.ID,
		}
		rec, err := s.Store.Tasks.Enqueue(ctx, req, "sealed", past.Add(-time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Store.Ent.WorkerTask.UpdateOneID(rec.Task.ID).
			SetStatus(status).
			SetProjectionAfter(-1).
			Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if err := s.reconcileOrphanRunningActions(ctx, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		got, err := s.Store.Ent.GateAction.Get(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == gateaction.StatusRunning {
			t.Fatalf("GateAction %d stuck in running when WorkerTask status=%q", a.ID, status)
		}
	}
}

func TestKernelArchiveLockUsesSharedCacheLock(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	dir := filepath.Join(s.dataDir(), "kernel-archives")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	activeSHA := strings.Repeat("a", 64)
	partPath := filepath.Join(dir, activeSHA+".part")
	if err := os.WriteFile(partPath, []byte("in-flight"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * kernelArchiveCacheTTL)
	if err := os.Chtimes(partPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	// Mark activeSHA as currently being served/prepared.
	s.prepareMu.Lock()
	if s.preparing == nil {
		s.preparing = map[string]bool{}
	}
	s.preparing[activeSHA] = true
	s.prepareMu.Unlock()
	t.Cleanup(func() {
		s.prepareMu.Lock()
		delete(s.preparing, activeSHA)
		s.prepareMu.Unlock()
	})
	if err := s.pruneKernelArchives(t.Context(), 0, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(partPath); err != nil {
		t.Fatalf("pruneKernelArchives deleted active preparing partial: %v", err)
	}
}

func TestEnsurePreparedAssetFailureBackoff(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	s.initDistRuntime()
	t.Cleanup(s.stopAssetPrepares)

	sha := strings.Repeat("b", 64)
	dest := filepath.Join(t.TempDir(), sha)
	var calls atomic.Int32
	done := make(chan struct{}, 4)
	fetchFn := func(context.Context, string) error {
		calls.Add(1)
		done <- struct{}{}
		return errors.New("upstream unreachable")
	}

	err := s.ensurePreparedAsset(t.Context(), sha, dest, fetchFn)
	if !errors.Is(err, errAssetPreparing) {
		t.Fatalf("first call err = %v, want errAssetPreparing", err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("first background fetch did not run")
	}
	// Wait for the background goroutine to finish releasing s.preparing.
	s.prepareWG.Wait()

	err2 := s.ensurePreparedAsset(t.Context(), sha, dest, fetchFn)
	if errors.Is(err2, errAssetPreparing) {
		t.Fatalf("second call after failure immediately re-entered asset_preparing (calls=%d)", calls.Load())
	}
	if err2 == nil {
		t.Fatal("second call after failure returned nil")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("fetchFn called %d times during failure backoff, want 1", got)
	}
}

func TestDistributeContentScopeBusyAuditThrottled(t *testing.T) {
	oldVer := buildinfo.Version
	buildinfo.Version = "0.1.20"
	t.Cleanup(func() { buildinfo.Version = oldVer })

	s, _, fg := setupGate(t)
	otherArch := "arm64"
	if runtime.GOARCH == "arm64" {
		otherArch = "amd64"
	}
	if err := s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetArch(otherArch).Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	relDir := filepath.Join(s.dataDir(), "releases", "0.1.20", otherArch)
	if err := os.MkdirAll(relDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("bin")
	sum := sha256.Sum256(body)
	if err := os.WriteFile(filepath.Join(relDir, "weir"), body, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relDir, "weir.sha256"), []byte(hex.EncodeToString(sum[:])), 0o644); err != nil {
		t.Fatal(err)
	}

	slots := scopeSlotCount(distScopeRelease)
	entered := make(chan struct{}, slots)
	release := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < slots; i++ {
		name := "center-file-dist:release:slot-" + itoa(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.Store.Lock.Do(t.Context(), name, func(context.Context) error {
				entered <- struct{}{}
				<-release
				return nil
			})
		}()
	}
	for i := 0; i < slots; i++ {
		<-entered
	}
	defer func() {
		close(release)
		wg.Wait()
	}()

	reqPath := "/api/v1/agent/release/0.1.20"
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "https://example.com"+reqPath, nil)
		for k, v := range fg.requestHeaders(reqPath) {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		fg.c.router.ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("req %d status = %d, want 503", i, w.Code)
		}
	}
	cnt, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("asset.distribute")).Count(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("expected 1 throttled busy audit row for 5 busy requests, got %d", cnt)
	}
}

func TestPublicLayersScheduleCloseRace(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	if err := s.Store.Ent.Setting.Create().SetKey(publicLayersSettingKey).SetValue(map[string]any{
		"enabled":    true,
		"fetch_mode": publicLayerFetchDirect,
		"layers": map[string]any{
			publiclayers.LayerTor: true,
		},
	}).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(50 * time.Millisecond):
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	s.publicLayersHTTP = srv.Client()
	s.publicLayersEndpoints = publiclayers.Endpoints{
		TorDetails: srv.URL + "/tor",
	}
	s.initPublicLayersRuntime()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				s.scheduleDuePublicLayers(ctx, time.Now().UTC())
			}
		}()
	}
	time.Sleep(5 * time.Millisecond)
	s.Close()
	wg.Wait()
}

func TestDefenseAnalyzeEventTrackedByClose(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	ev := &SecurityEvent{
		ID:       7001,
		Kind:     "bruteforce",
		Scope:    "login",
		Severity: "high",
		SourceIP: "203.0.113.10",
		Status:   "new",
		TraceID:  randomHex(16),
	}
	if err := s.saveEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	exited := make(chan struct{})
	s.dsh.mu.Lock()
	s.dsh.endpoint = func() (string, string, bool) { return "http://127.0.0.1:1", "tok", true }
	s.dsh.jobRunner = func(ctx context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
		close(started)
		defer close(exited)
		<-ctx.Done()
		return dsh.JobResult{}, ctx.Err()
	}
	s.dsh.mu.Unlock()

	// Verify analyzeEventHandler returns 202 and Close cancels and waits for the goroutine.
	w := admin.do(http.MethodPost, "/api/v1/admin/defense/events/7001/analyze", nil, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("analyzeEventHandler = %d %s, want 202", w.Code, w.Body.String())
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("analyzeEvent goroutine did not start")
	}
	closeDone := make(chan struct{})
	go func() {
		s.Close()
		close(closeDone)
	}()
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel analyzeEvent goroutine")
	}
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not finish promptly")
	}
	// After Close, store must be nil and background goroutine must have exited cleanly.
	s.state.RLock()
	st := s.Store
	s.state.RUnlock()
	if st != nil {
		t.Fatal("Store not nil after Close")
	}
}

type blockingGeoLocator struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingGeoLocator) Lookup(string) (geoip.Location, bool) { return geoip.Location{}, false }
func (b *blockingGeoLocator) Status() geoip.Status {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return geoip.Status{Ready: false}
}

func TestDeleteGateLocateOutsideLocks(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	started := make(chan struct{})
	release := make(chan struct{})
	s.GeoDB = &blockingGeoLocator{started: started, release: release}

	previewResp := admin.do(http.MethodPost, "/api/v1/admin/gates/"+itoa(int(fg.id))+"/delete-preview", map[string]any{}, nil)
	if previewResp.Code != http.StatusOK {
		t.Fatalf("delete-preview = %d %s", previewResp.Code, previewResp.Body.String())
	}
	var previewBody struct {
		PreviewToken string `json:"preview_token"`
	}
	if err := json.Unmarshal(previewResp.Body.Bytes(), &previewBody); err != nil {
		t.Fatal(err)
	}
	gateRow := s.Store.Ent.Gate.GetX(t.Context(), int(fg.id))
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- admin.do(http.MethodDelete, "/api/v1/admin/gates/"+itoa(int(fg.id)), map[string]any{
			"preview_token": previewBody.PreviewToken,
			"confirm_name":  gateRow.Name,
		}, nil)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("deleteGate did not reach locate")
	}
	// While locate is blocked, cred-sync and worker-dispatch locks must NOT be held!
	for _, lockName := range []string{"cred-sync", "worker-dispatch", "gate-capabilities:" + itoa(int(fg.id))} {
		acquired, err := s.Store.Lock.TryDo(t.Context(), lockName, 0, func(context.Context) error { return nil })
		if err != nil {
			close(release)
			t.Fatalf("TryDo %s error: %v", lockName, err)
		}
		if !acquired {
			close(release)
			<-done
			t.Fatalf("lock %q was held while deleteGate called s.locate (DNS IO)", lockName)
		}
	}
	close(release)
	resp := <-done
	if resp.Code != http.StatusOK {
		t.Fatalf("deleteGate = %d %s, want 200", resp.Code, resp.Body.String())
	}
}

func TestProcessObservationQuarantinesPoisonRow(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	// 1. Insert poison pending observation (invalid timezone).
	poison := observationRecord{
		ID:             strings.Repeat("1", 64),
		Point:          "gate.direct",
		Resource:       "node:1",
		Origin:         "test",
		TraceID:        randomHex(16),
		CreatedAt:      time.Now().UTC().Add(-time.Minute),
		ProfileVersion: "v1",
		Timezone:       "Invalid/NonExistent_Zone",
		DSHStatus:      "not_requested",
	}
	if err := s.Store.Ent.Resource.Create().SetKind(observationPendingKind).SetKey(poison.ID).SetData(toMap(poison)).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	// 2. Insert valid pending observation after it.
	good := observationRecord{
		ID:             strings.Repeat("2", 64),
		Point:          "gate.direct",
		Resource:       "node:2",
		Origin:         "test",
		TraceID:        randomHex(16),
		CreatedAt:      time.Now().UTC(),
		ProfileVersion: "v1",
		Timezone:       "UTC",
		DSHStatus:      "not_requested",
	}
	good.ExternalData.Text = "normal healthy observation"
	if err := s.Store.Ent.Resource.Create().SetKind(observationPendingKind).SetKey(good.ID).SetData(toMap(good)).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	_ = s.processObservation(ctx)
	_ = s.processObservation(ctx)

	stillPending, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(observationPendingKind), resource.KeyEQ(good.ID)).
		Exist(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stillPending {
		t.Fatal("valid observation was starved behind poison pending observation")
	}
	quarantined, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(observationKind), resource.KeyEQ(poison.ID)).
		Exist(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !quarantined {
		t.Fatal("poison observation was not quarantined out of pending queue")
	}
}

func TestAnalyzeObservationProfileChangeAudited(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	// Enable automatic AI (stub DSH endpoint + verified + profile).
	s.dsh.mu.Lock()
	s.dsh.verified = true
	s.dsh.endpoint = func() (string, string, bool) { return "http://127.0.0.1:1", "tok", true }
	s.dsh.mu.Unlock()
	if _, err := s.aiProfile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.Setting.Create().SetKey("dsh").SetValue(map[string]any{
		"enabled":      true,
		"auto_analyze": true,
	}).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	r := observationRecord{
		ID:             strings.Repeat("3", 64),
		Point:          "edge.bucket",
		Resource:       "node:1",
		Origin:         "center.RunAIOptimization",
		TraceID:        randomHex(16),
		CreatedAt:      time.Now().UTC(),
		ProfileVersion: "stale-rev",
		Timezone:       "UTC",
		DSHStatus:      "queued",
	}
	row, err := s.Store.Ent.Resource.Create().SetKind(observationKind).SetKey(r.ID).SetData(toMap(r)).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.analyzeObservation(ctx, row.ID, &r); err != nil {
		t.Fatal(err)
	}
	if r.DSHStatus != "paused" || r.DSHCode != "analysis_profile_changed" {
		t.Fatalf("unexpected result status=%q code=%q", r.DSHStatus, r.DSHCode)
	}
	cnt, err := s.Store.Ent.Audit.Query().
		Where(audit.ActionEQ("observation.dispatch"), audit.TargetEQ(r.ID)).
		Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("expected 1 observation.dispatch audit row for profile change pause, got %d", cnt)
	}
}

func TestGateDeleteKeepsAndArchivePurgeCleansTables(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	at := time.Now().UTC().Truncate(time.Hour)

	ex := s.Store.Ent.Exit.Create().SetGateID(gid).SetTag("arch-exit").SetRemark("arch-exit").SetKind("socks5").SetAddress("203.0.113.5").SetPort(1080).SaveX(ctx)
	n := s.Store.Ent.Node.Create().SetGateID(gid).SetName("edge-node").SetKernel("xray").SetProtocol("vless").SetPort(443).SetNetwork("ws").SetSecurity("tls").SetEnabled(true).SetExitID(ex.ID).SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().SetGateID(gid).SetExitID(ex.ID).SetKind("socks5").ExecX(ctx)
	ch := s.Store.Ent.Chain.Create().SetUserID(1).SetEntryNodeID(n.ID).SetName("arch-chain").SetExitID(ex.ID).SaveX(ctx)

	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(n.ID).SetSource("xray").SetVia("direct").SetGeoKey("US").SetBucketAt(at).SetCountry("US").SetLastSeenAt(at).ExecX(ctx)
	s.Store.Ent.EdgeObsRollup.Create().SetNodeID(n.ID).SetCandidateCode("c1").SetBucketID("b1").SetHourAt(at).ExecX(ctx)
	s.Store.Ent.EdgeBucketUser.Create().SetNodeID(n.ID).SetCandidateCode("c1").SetBucketID("b1").SetHourAt(at).SetUserID(1).ExecX(ctx)
	s.Store.Ent.EdgeProbeSample.Create().SetNodeID(n.ID).SetCandidateCode("c1").SetVantage("overseas_gate").SetExecutorGateID(gid).SetAt(at).ExecX(ctx)
	s.Store.Ent.EdgeScore.Create().SetNodeID(n.ID).SetCandidateCode("c1").SetBucketID("b1").ExecX(ctx)
	s.Store.Ent.ObjectHealthHourly.Create().SetObjectType("chain").SetObjectKey(itoa(ch.ID)).SetHourAt(at).SetState("ok").ExecX(ctx)
	s.Store.Ent.ObjectHealthHourly.Create().SetObjectType("exit").SetObjectKey(itoa(ex.ID)).SetHourAt(at).SetState("ok").ExecX(ctx)

	// Delete Gate: per owner decision, history stays with archive until archive purge.
	previewResp := admin.do(http.MethodPost, "/api/v1/admin/gates/"+itoa(gid)+"/delete-preview", map[string]any{}, nil)
	if previewResp.Code != http.StatusOK {
		t.Fatalf("delete-preview = %d %s", previewResp.Code, previewResp.Body.String())
	}
	var previewBody struct {
		PreviewToken string `json:"preview_token"`
	}
	if err := json.Unmarshal(previewResp.Body.Bytes(), &previewBody); err != nil {
		t.Fatal(err)
	}
	gateRow := s.Store.Ent.Gate.GetX(ctx, gid)
	delResp := admin.do(http.MethodDelete, "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"preview_token": previewBody.PreviewToken,
		"confirm_name":  gateRow.Name,
	}, nil)
	if delResp.Code != http.StatusOK {
		t.Fatalf("deleteGate = %d %s", delResp.Code, delResp.Body.String())
	}
	if !s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.GateIDEQ(gid)).ExistX(ctx) {
		t.Fatal("client_geo_minutes deleted prematurely on gate delete")
	}
	if !s.Store.Ent.EdgeObsRollup.Query().Where(edgeobsrollup.NodeIDEQ(n.ID)).ExistX(ctx) {
		t.Fatal("edge_obs_rollups deleted prematurely on gate delete")
	}
	if !s.Store.Ent.ObjectHealthHourly.Query().Where(objecthealthhourly.ObjectTypeEQ("chain"), objecthealthhourly.ObjectKeyEQ(itoa(ch.ID))).ExistX(ctx) {
		t.Fatal("object_health_hourly chain deleted prematurely on gate delete")
	}

	// Purge GateArchive: all archived history tables must be cleaned.
	purgeResp := admin.do(http.MethodDelete, "/api/v1/admin/gate-archives/"+itoa(gid), nil, nil)
	if purgeResp.Code != http.StatusOK {
		t.Fatalf("purgeGateArchive = %d %s", purgeResp.Code, purgeResp.Body.String())
	}
	if s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.GateIDEQ(gid)).ExistX(ctx) {
		t.Fatal("client_geo_minutes remained after archive purge")
	}
	if s.Store.Ent.EdgeObsRollup.Query().Where(edgeobsrollup.NodeIDEQ(n.ID)).ExistX(ctx) {
		t.Fatal("edge_obs_rollups remained after archive purge")
	}
	if s.Store.Ent.EdgeBucketUser.Query().Where(edgebucketuser.NodeIDEQ(n.ID)).ExistX(ctx) {
		t.Fatal("edge_bucket_users remained after archive purge")
	}
	if s.Store.Ent.EdgeProbeSample.Query().Where(edgeprobesample.Or(edgeprobesample.NodeIDEQ(n.ID), edgeprobesample.ExecutorGateIDEQ(gid))).ExistX(ctx) {
		t.Fatal("edge_probe_samples remained after archive purge")
	}
	if s.Store.Ent.EdgeScore.Query().Where(edgescore.NodeIDEQ(n.ID)).ExistX(ctx) {
		t.Fatal("edge_scores remained after archive purge")
	}
	if s.Store.Ent.ObjectHealthHourly.Query().Where(objecthealthhourly.ObjectTypeEQ("chain"), objecthealthhourly.ObjectKeyEQ(itoa(ch.ID))).ExistX(ctx) {
		t.Fatal("object_health_hourly chain remained after archive purge")
	}
	if s.Store.Ent.ObjectHealthHourly.Query().Where(objecthealthhourly.ObjectTypeEQ("exit"), objecthealthhourly.ObjectKeyEQ(itoa(ex.ID))).ExistX(ctx) {
		t.Fatal("object_health_hourly exit remained after archive purge")
	}
}

func TestAgentPollIsolatesCorruptTaskAndKeepsValidTasks(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := t.Context()

	caps := contracts.CapabilityDocument{Protocol: 2, Version: "test", Arch: "amd64", Tasks: map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionLiveStart: 1}}
	code, body := g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, Capabilities: &caps, Resources: contracts.WorkerResources{Concurrency: 2}})
	if code != 200 {
		t.Fatalf("initial poll: %d %s", code, body)
	}
	var first contracts.AgentPollReply
	_ = json.Unmarshal(body, &first)

	// Task 1: corrupt ciphertext in DB.
	badAction, err := s.enqueueAction(ctx, int(g.id), contracts.ActionLiveStart, map[string]any{"seconds": 10}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	badRec, err := s.Store.Tasks.Legacy(ctx, badAction.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.WorkerTask.UpdateOneID(badRec.Task.ID).SetBody("not-valid-ciphertext").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	// Task 2: valid task.
	goodAction, err := s.enqueueAction(ctx, int(g.id), contracts.ActionLiveStart, map[string]any{"seconds": 20}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// The default worker budget claims one task per poll, ordered by created_at (ms) and then
	// the random task ID. Both tasks are enqueued within the same millisecond, so pin the corrupt
	// one first; otherwise the valid task can be claimed alone and the corrupt one stays pending.
	goodRec, err := s.Store.Tasks.Legacy(ctx, goodAction.ID)
	if err != nil {
		t.Fatal(err)
	}
	badRow, err := s.Store.Ent.WorkerTask.Get(ctx, badRec.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.WorkerTask.UpdateOneID(goodRec.Task.ID).SetCreatedAt(badRow.CreatedAt + 1).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	code, body = g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: 2, ConfigRevision: first.Config.Revision, Resources: contracts.WorkerResources{Concurrency: 2}})
	if code != 200 {
		t.Fatalf("agentPoll failed with %d %s instead of isolating corrupt task", code, body)
	}
	var reply contracts.AgentPollReply
	if err := json.Unmarshal(body, &reply); err != nil {
		t.Fatal(err)
	}
	if len(reply.Tasks) != 1 {
		t.Fatalf("expected 1 valid task delivered, got %d", len(reply.Tasks))
	}
	badTaskRow, err := s.Store.Ent.WorkerTask.Query().Where(workertask.IDEQ(badRec.Task.ID)).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if badTaskRow.Status != "failed" {
		t.Fatalf("corrupt task status = %q, want failed", badTaskRow.Status)
	}
	_ = goodAction
}

func TestPublicLayerFailureSameCodeSkipsSidecarRewrite(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	s.initPublicLayersRuntime()
	t.Cleanup(s.stopPublicLayers)

	id := publiclayers.LayerTor
	dir := s.publicLayersDir()
	now := time.Now().UTC()
	meta := publiclayers.Meta{Layer: id, Schema: publiclayers.SchemaVersion, SHA256: strings.Repeat("c", 64)}
	if err := publiclayers.WriteSnapshot(dir, id, []byte(`{"items":[]}`), meta); err != nil {
		t.Fatal(err)
	}
	s.ensurePublicLayersLoaded()
	s.recordPublicLayerFailure(id, now, "public_address_private", "blocked private ip")

	metaPath, err := publiclayers.MetaPath(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	info1, err := os.Stat(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(25 * time.Millisecond)
	s.recordPublicLayerFailure(id, now.Add(time.Minute), "public_address_private", "blocked private ip")
	info2, err := os.Stat(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatalf("sidecar metadata rewritten on identical error code: %v -> %v", info1.ModTime(), info2.ModTime())
	}
}

func init() {
	// Keep unused imports guard happy when building before fixes.
	_ = bytes.Equal
	_ = strconv.Itoa
	_ = url.Parse
	_ = ghrelease.Client{}
	_ = gin.Context{}
}

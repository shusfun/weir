package center

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"
)

func TestFLifeObserveLayaHealthOutsideStateLock(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	if err := s.Store.Ent.Setting.Create().
		SetKey("laya").
		SetValue(map[string]any{
			"enabled": true,
			"mode":    "center",
			"url":     srv.URL,
			"model":   laya.DefaultModel,
		}).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		Exec(t.Context()); err != nil {
		t.Fatal(err)
	}

	s.startBG(s.observeLayaHealth)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		s.Close()
	})

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("observeLayaHealth did not reach Laya HTTP endpoint")
	}

	if !s.state.TryLock() {
		close(release)
		t.Fatal("s.state lock was held while observeLayaHealth executed Laya HTTP probe")
	}
	s.state.Unlock()
	close(release)
}

func TestFLifeObserveResourcesOutsideStateLock(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once

	s.Store.Ent.Sample.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			once.Do(func() { close(entered) })
			<-release
			return next.Mutate(ctx, m)
		})
	})

	s.startBG(s.observeResources)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		s.Close()
	})

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("observeResources did not reach sample DB write")
	}

	if !s.state.TryLock() {
		close(release)
		t.Fatal("s.state lock was held while observeResources wrote resource sample to DB")
	}
	s.state.Unlock()
	close(release)
}

func TestFLifeCloseCancelsAndWaitsRepresentativeBG(t *testing.T) {
	t.Run("node_access_refreshGateReachability", func(t *testing.T) {
		started := make(chan struct{})
		exited := make(chan struct{})
		var startOnce sync.Once
		s, _, n := readyDeployedNode(t, "ss2022",
			withDeployedProbe(func(ctx context.Context, _ nodeprobe.Options) (nodeprobe.Result, error) {
				return nodeprobe.Result{}, ctx.Err()
			}),
			withBatchNodeProbe(func(ctx context.Context, _ nodeprobe.BatchOptions) (map[string]nodeprobe.Check, error) {
				startOnce.Do(func() { close(started) })
				defer close(exited)
				<-ctx.Done()
				return nil, ctx.Err()
			}),
		)
		// Clear any reach result written when readyDeployedNode created the node.
		_ = s.Store.KV.Del(t.Context(), reachKey(n.ID))

		s.refreshGateReachability(n.GateID)
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("refreshGateReachability probe did not start")
		}
		if !s.state.TryLock() {
			t.Fatal("s.state lock was held while refreshGateReachability ran network probe")
		}
		s.state.Unlock()

		closeDone := make(chan struct{})
		go func() {
			s.Close()
			close(closeDone)
		}()
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not cancel refreshGateReachability goroutine")
		}
		select {
		case <-closeDone:
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not wait/finish promptly for refreshGateReachability")
		}
	})

	t.Run("notify_RefreshSources", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		s.AllowPrivateSources = true
		started := make(chan struct{})
		releaseUpstream := make(chan struct{})
		var once sync.Once
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			once.Do(func() { close(started) })
			select {
			case <-r.Context().Done():
			case <-releaseUpstream:
			}
			w.WriteHeader(http.StatusRequestTimeout)
		}))
		t.Cleanup(func() {
			close(releaseUpstream)
			upstream.CloseClientConnections()
			upstream.Close()
		})

		s.Store.Ent.SubSource.Create().
			SetName("flife-due-src").
			SetURL(upstream.URL + "/sub").
			SetEnabled(true).
			SetRefreshHours(1).
			SetLastAttemptAt(time.Now().Add(-2 * time.Hour)).
			SaveX(t.Context())

		if err := s.RefreshSources(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("RefreshSources background fetch did not start")
		}

		closeDone := make(chan struct{})
		go func() {
			s.Close()
			close(closeDone)
		}()
		select {
		case <-closeDone:
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not finish promptly after cancelling RefreshSources")
		}
		// worker_dispatch.go:320 wraps the shared singleflight fetch with context.WithoutCancel,
		// so assert directly on the RefreshSources task outcome recorded before waitBG returned.
		s.tasks.mu.Lock()
		got := s.tasks.failing["subscription-source-result"].msg
		s.tasks.mu.Unlock()
		if got != context.Canceled.Error() {
			t.Fatalf("Close did not cancel RefreshSources goroutine (subscription-source-result=%q, want %q)", got, context.Canceled.Error())
		}
	})

	t.Run("update_check_CloseRejectsAndCancels", func(t *testing.T) {
		s, _ := newInstalledServer(t)
		started := make(chan struct{})
		exited := make(chan struct{})
		var once sync.Once
		s.GitHub = &ghrelease.Client{Query: func(ctx context.Context, _, _ string, _, _ int) ([]ghrelease.Release, error) {
			once.Do(func() { close(started) })
			defer close(exited)
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		s.updates.Lock()
		s.updates.ctx = t.Context()
		s.updates.Unlock()

		if _, err := s.beginUpdateCheck("trace-flife", "manual"); err != nil {
			t.Fatal(err)
		}
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("beginUpdateCheck did not start")
		}

		closeDone := make(chan struct{})
		go func() {
			s.Close()
			close(closeDone)
		}()
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not cancel beginUpdateCheck goroutine")
		}
		select {
		case <-closeDone:
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not finish promptly after cancelling beginUpdateCheck")
		}
		if _, err := s.beginUpdateCheck("trace-after-close", "manual"); err == nil {
			t.Fatal("beginUpdateCheck accepted new work after Close")
		}
	})
}

func TestFLifeAIOptimizationIdleZeroQueries(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Prime cache with disabled default.
	if err := s.RunAIOptimization(ctx, now); err != nil {
		t.Fatal(err)
	}

	measured, metrics := store.ObserveQueries(ctx)
	for i := 0; i < 5; i++ {
		if err := s.RunAIOptimization(measured, now.Add(time.Duration(i)*2*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if got := metrics.Count.Load(); got != 0 {
		t.Fatalf("RunAIOptimization when disabled issued %d DB queries (writes=%d), want 0", got, metrics.WriteCount.Load())
	}

	// Changing setting via HTTP PUT must invalidate the cache so the next tick observes the change.
	opt := defaultAIOptimizationSettings()
	opt.Enabled = true
	mustJSON(t, admin, http.MethodPut, "/api/v1/admin/ai/optimization", map[string]any{
		"enabled":          true,
		"interval_minutes": opt.IntervalMinutes,
		"cooldown_minutes": opt.CooldownMinutes,
		"max_daily_runs":   opt.MaxDailyRuns,
		"auto_draft":       opt.AutoDraft,
	}, http.StatusOK)

	m2, q2 := store.ObserveQueries(ctx)
	if err := s.RunAIOptimization(m2, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if q2.Count.Load() == 0 {
		t.Fatal("RunAIOptimization did not re-read settings after PUT invalidated cache")
	}
}

func TestFLifePrepareNetbucketFamilySkipsReloadWhenReady(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	t.Cleanup(s.closeNetbucketCache)
	t.Cleanup(s.stopAssetPrepares)

	xdb1Path := buildEdgeScoreTestXDB(t, []edgeTestSegment{{
		start:  netip.MustParseAddr("113.108.0.0"),
		end:    netip.MustParseAddr("113.108.255.255"),
		region: "中国|广东省|广州市|中国电信|CN",
	}})
	xdb1, err := os.ReadFile(xdb1Path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(xdb1)
	wantSHA := hex.EncodeToString(sum[:])

	dir := s.netbucketDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, wantSHA), xdb1, 0o600); err != nil {
		t.Fatal(err)
	}

	s.hooks.netbucketAssetLookup = func(family string) (contracts.NetbucketAsset, bool) {
		if family != "v4" {
			return contracts.NetbucketAsset{}, false
		}
		return contracts.NetbucketAsset{
			Family: "v4",
			Tag:    contracts.NetbucketTag,
			Name:   contracts.NetbucketV4Name,
			URLs:   []string{"https://example.invalid/ip2region_v4.xdb"},
			Size:   int64(len(xdb1)),
			SHA256: wantSHA,
		}, true
	}

	if _, _, err := s.prepareNetbucketFamily(t.Context(), "v4"); err != nil {
		t.Fatal(err)
	}
	beforeBucket := s.lookupBucketInMemory("113.108.1.1")

	// Drop a different valid xdb at the standard name: if prepareNetbucketFamily
	// redundantly reloads an already-ready cache, lookupBucketInMemory changes.
	xdb2Path := buildEdgeScoreTestXDB(t, []edgeTestSegment{{
		start:  netip.MustParseAddr("113.108.0.0"),
		end:    netip.MustParseAddr("113.108.255.255"),
		region: "中国|北京市|北京市|中国联通|CN",
	}})
	xdb2, err := os.ReadFile(xdb2Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ip2region_v4.xdb"), xdb2, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.prepareNetbucketFamily(t.Context(), "v4"); err != nil {
		t.Fatal(err)
	}
	afterBucket := s.lookupBucketInMemory("113.108.1.1")
	if afterBucket != beforeBucket {
		t.Fatalf("prepareNetbucketFamily redundantly reloaded an already-ready cache: bucket %q -> %q", beforeBucket, afterBucket)
	}
}

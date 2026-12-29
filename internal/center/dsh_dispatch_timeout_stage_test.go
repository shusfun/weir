package center

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/dsh"
)

func TestDSHDispatchTimeoutDistinguishesPreAndPostStage(t *testing.T) {
	parallelTest(t)

	layaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"observer"}]}`))
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"outcome\":\"needed\",\"confidence\":0.9,\"reason\":\"ok\"}"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(layaSrv.Close)

	setupEnv := func(t *testing.T) (*Server, *testClient) {
		t.Helper()
		srv, srvAdmin := newInstalledServer(t)
		ctx := t.Context()
		saveVerifiedLayaFixture(t, srv, srvAdmin, map[string]any{"url": layaSrv.URL, "model": "observer"})
		if err := srv.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
			t.Fatal(err)
		}
		mustJSON(t, srvAdmin, "PUT", "/api/v1/admin/ai/cost-policy", map[string]any{
			"currency": "CNY", "daily_auto_runs_limit": 1, "auto_run_cooldown_seconds": 300, "usage_retention_days": 90,
		}, 200)
		mustJSON(t, srvAdmin, "PUT", "/api/v1/admin/ai/optimization", map[string]any{
			"enabled": true, "interval_minutes": 60, "cooldown_minutes": 120,
			"max_daily_runs": 1, "auto_draft": true,
		}, 200)
		return srv, srvAdmin
	}

	seedObs := func(t *testing.T, srv *Server, nodeNum int, token, text string) (int, observationRecord, string) {
		t.Helper()
		ctx := t.Context()
		cKey := aiOptimizationNodeCooldownPrefix + itoa(nodeNum)
		if err := srv.Store.KV.Set(ctx, cKey, token, time.Hour); err != nil {
			t.Fatal(err)
		}
		profile, err := srv.aiProfile(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rec := observationRecord{
			ID:             randomHex(32),
			Point:          "edge.bucket",
			Resource:       "node:" + itoa(nodeNum),
			Origin:         "center.RunAIOptimization",
			TraceID:        randomHex(16),
			CreatedAt:      time.Now().UTC(),
			FinishedAt:     time.Now().UTC(),
			ProfileVersion: profile.Revision,
			Config:         profile.Effective.Observations["edge.bucket"],
			Timezone:       *profile.Effective.Timezone,
			Day:            time.Now().UTC().Format(time.DateOnly),
			CooldownKey:    cKey,
			CooldownToken:  token,
			DSHStatus:      "queued",
		}
		rec.ExternalData.Text = text
		row, err := srv.Store.Ent.Resource.Create().SetKind(observationKind).SetKey(rec.ID).SetData(mustToMap(t, rec)).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return row.ID, rec, cKey
	}

	assertQuota := func(t *testing.T, srv *Server, srvAdmin *testClient, wantRuns int64, wantAutoCool bool, label string) {
		t.Helper()
		u := mustJSON(t, srvAdmin, "GET", "/api/v1/admin/ai/usage?days=7", nil, 200)
		if u["today_auto_runs"] != float64(wantRuns) || u["today_edge_opt_auto_runs"] != float64(wantRuns) {
			t.Fatalf("%s: expected today_auto_runs/edge_opt=%d, got %v", label, wantRuns, u)
		}
		_, active, err := srv.Store.KV.Get(t.Context(), aiAutoCooldownKey)
		if err != nil || active != wantAutoCool {
			t.Fatalf("%s: expected aiAutoCooldownKey active=%v, got %v (err=%v)", label, wantAutoCool, active, err)
		}
	}

	t.Run("pre_dispatch_lock_timeout", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		var runnerCalls atomic.Int32
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			runnerCalls.Add(1)
			return dsh.JobResult{}, nil
		}
		origLock := srv.Store.Lock
		srv.Store.Lock = &testHookLocker{
			Locker: origLock,
			do: func(lockCtx context.Context, name string, fn func(context.Context) error) error {
				if name == "dsh-analysis-capacity" {
					return context.DeadlineExceeded
				}
				return origLock.Do(lockCtx, name, fn)
			},
		}

		_, dispatched, err := srv.runDSHProfileDispatch(context.WithValue(t.Context(), automaticDraftKey{}, true), "pre-lock-timeout", "edge-optimize")
		if dispatched || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("pre-dispatch lock timeout: dispatched=%v err=%v, want false / DeadlineExceeded", dispatched, err)
		}
		if runnerCalls.Load() != 0 {
			t.Fatalf("jobRunner must not run on pre-dispatch lock timeout")
		}
		if !strings.Contains(err.Error(), "派发前") || !strings.Contains(err.Error(), "未送到") {
			t.Fatalf("expected pre-dispatch timeout wording, got %q", err.Error())
		}
		assertQuota(t, srv, srvAdmin, 0, false, "direct_pre_lock_timeout")

		id, rec, cKey := seedObs(t, srv, 401, "tok-pre-lock-timeout", "edge latency improved")
		_ = srv.analyzeObservation(t.Context(), id, &rec)
		if rec.DSHStatus != "failed" || rec.DSHCode != "dsh_pre_dispatch_timeout" {
			t.Fatalf("obs pre-dispatch lock timeout: status=%q code=%q, want failed/dsh_pre_dispatch_timeout", rec.DSHStatus, rec.DSHCode)
		}
		assertQuota(t, srv, srvAdmin, 0, false, "obs_pre_lock_timeout")
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); ok {
			t.Fatalf("expected node cooldown released on pre-dispatch lock timeout")
		}
	})

	t.Run("pre_dispatch_security_run_kv_timeout", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			t.Fatal("jobRunner must not run on security-run KV timeout")
			return dsh.JobResult{}, nil
		}
		origKV := srv.Store.KV
		srv.Store.KV = &testHookKV{
			KV: origKV,
			set: func(ctx context.Context, key, value string, ttl time.Duration) error {
				if strings.HasPrefix(key, "security-run:") {
					return context.DeadlineExceeded
				}
				return origKV.Set(ctx, key, value, ttl)
			},
		}

		_, dispatched, err := srv.runDSHProfileDispatch(context.WithValue(t.Context(), automaticDraftKey{}, true), "pre-kv-timeout", "edge-optimize")
		if dispatched || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("pre-dispatch kv timeout: dispatched=%v err=%v, want false / DeadlineExceeded", dispatched, err)
		}
		if !strings.Contains(err.Error(), "派发前") || !strings.Contains(err.Error(), "未送到") {
			t.Fatalf("expected pre-dispatch timeout wording, got %q", err.Error())
		}
		assertQuota(t, srv, srvAdmin, 0, false, "direct_pre_kv_timeout")
	})

	t.Run("pre_dispatch_post_set_deadline_guard", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		var runnerCalls atomic.Int32
		srv.dsh.jobRunner = func(_ context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			runnerCalls.Add(1)
			return dsh.JobResult{}, nil
		}
		var expire func()
		var lastSecKey atomic.Value
		origKV := srv.Store.KV
		srv.Store.KV = &testHookKV{
			KV: origKV,
			set: func(ctx context.Context, key, value string, ttl time.Duration) error {
				err := origKV.Set(ctx, key, value, ttl)
				if err == nil && strings.HasPrefix(key, "security-run:") {
					lastSecKey.Store(key)
					if expire != nil {
						expire()
						<-ctx.Done()
					}
				}
				return err
			},
		}

		manual := newManualDeadlineContext(t.Context())
		expire = manual.expire
		_, dispatched, err := srv.runDSHProfileDispatch(context.WithValue(manual, automaticDraftKey{}, true), "pre-post-set-timeout", "edge-optimize")
		if dispatched || !errors.Is(err, context.DeadlineExceeded) || runnerCalls.Load() != 0 {
			t.Fatalf("pre-dispatch post-set deadline: dispatched=%v runner=%d err=%v", dispatched, runnerCalls.Load(), err)
		}
		if !strings.Contains(err.Error(), "派发前") || !strings.Contains(err.Error(), "未送到") {
			t.Fatalf("expected pre-dispatch timeout wording, got %q", err.Error())
		}
		assertQuota(t, srv, srvAdmin, 0, false, "direct_pre_post_set_timeout")
		if k, _ := lastSecKey.Load().(string); k != "" {
			if _, ok, _ := srv.Store.KV.Get(t.Context(), k); ok {
				t.Fatalf("expected %s cleaned up on pre-dispatch deadline guard", k)
			}
		}
	})

	t.Run("post_dispatch_wait_timeout", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		srv.dsh.mu.Lock()
		srv.dsh.verified = true
		srv.dsh.mu.Unlock()
		if err := os.MkdirAll(filepath.Join(srv.dshLayout().Control(), "jobs"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(srv.dshLayout().Status(), "jobs"), 0o755); err != nil {
			t.Fatal(err)
		}

		manual := newManualDeadlineContext(context.WithValue(t.Context(), automaticDraftKey{}, true))
		found, stopWatch := watchForDispatchedJobFile(t, srv, manual.expire)
		_, dispatched, err := srv.runDSHProfileDispatch(manual, "post-wait-timeout", "edge-optimize")
		stopWatch()
		if !waitForDispatchedJob(t, found, "post_dispatch_wait_timeout") {
			t.Fatalf("did not observe dispatched job file before deadline (err=%v)", err)
		}
		if !dispatched || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errDSHJobNotDispatched) {
			t.Fatalf("post-dispatch timeout: dispatched=%v err=%v", dispatched, err)
		}
		if !strings.Contains(err.Error(), "派发后") || !strings.Contains(err.Error(), "已送到") {
			t.Fatalf("expected post-dispatch timeout wording, got %q", err.Error())
		}
		assertQuota(t, srv, srvAdmin, 1, true, "direct_post_wait_timeout")
	})

	t.Run("post_dispatch_obs_keeps_analysis_timeout", func(t *testing.T) {
		srv, srvAdmin := setupEnv(t)
		manual := newManualDeadlineContext(t.Context())
		srv.dsh.jobRunner = func(runCtx context.Context, _ dsh.JobRequest) (dsh.JobResult, error) {
			manual.expire()
			<-runCtx.Done()
			return dsh.JobResult{}, runCtx.Err()
		}
		id, rec, cKey := seedObs(t, srv, 402, "tok-post-obs-timeout", "edge latency improved")
		_ = srv.analyzeObservation(manual, id, &rec)
		if rec.DSHStatus != "unknown" || rec.DSHCode != "analysis_timeout" {
			t.Fatalf("obs post-dispatch timeout: status=%q code=%q, want unknown/analysis_timeout", rec.DSHStatus, rec.DSHCode)
		}
		assertQuota(t, srv, srvAdmin, 1, true, "obs_post_dispatch_timeout")
		if _, ok, _ := srv.Store.KV.Get(t.Context(), cKey); !ok {
			t.Fatalf("expected node cooldown retained on post-dispatch timeout")
		}
	})
}

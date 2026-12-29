package center

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"
)

type afterLayaSettingsLock struct {
	base    store.Locker
	reached chan struct{}
	release chan struct{}
	once    sync.Once
}

func (l *afterLayaSettingsLock) Do(ctx context.Context, name string, fn func(context.Context) error) error {
	err := l.base.Do(ctx, name, fn)
	if name == "laya-settings" && err == nil {
		blocked := false
		l.once.Do(func() {
			blocked = true
			close(l.reached)
		})
		if blocked {
			select {
			case <-l.release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return err
}

func (l *afterLayaSettingsLock) HoldSession(ctx context.Context, name string, probeInterval time.Duration, fn func(context.Context) error) error {
	return l.base.HoldSession(ctx, name, probeInterval, fn)
}

func (l *afterLayaSettingsLock) TryDo(ctx context.Context, name string, wait time.Duration, fn func(context.Context) error) (bool, error) {
	return l.base.TryDo(ctx, name, wait, fn)
}

func saveCenterLayaSettings(t *testing.T, s *Server, value layaSettings) {
	t.Helper()
	if err := s.Store.Ent.Setting.Create().SetKey("laya").SetValue(mustToMap(t, value)).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestPutLayaProbeFailureDoesNotFailSave(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	values := map[string]any{"enabled": false, "mode": "center", "url": "http://127.0.0.1:1", "model": "observer"}
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/laya", values, 200)
	configured, _, err := s.readLayaSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.KV.Set(t.Context(), layaVerificationKey(configured), "verified", time.Hour); err != nil {
		t.Fatal(err)
	}
	values["enabled"] = true
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/laya", values, 200)
	if result := s.centerLayaHealth(t.Context(), time.Now().UTC())["health"].(componentHealth); result.Code != "model_status_unavailable" {
		t.Fatalf("failed probe did not leave a current observation: %+v", result)
	}
	values["warmup_seconds"] = 30
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/laya", values, 200)
	values["enabled"] = false
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/laya", values, 200)
	if result := s.centerLayaHealth(t.Context(), time.Now().UTC())["health"].(componentHealth); result.State != "disabled" {
		t.Fatalf("disabled state retained stale observation: %+v", result)
	}
	values["mode"], values["gate_id"] = "gate", int(g.id)
	mustJSON(t, admin, "PUT", "/api/v1/admin/defense/laya", values, 200)
	s.layaHealth.RLock()
	if s.layaHealth.revision != "" || s.layaHealth.model.State != "" {
		t.Fatal("mode switch retained center health")
	}
	s.layaHealth.RUnlock()
}

func TestDeleteLayaClearsCenterObservation(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	s.layaHealth.revision = "stale"
	s.layaHealth.model = contracts.ComponentObservation{State: "available"}
	if w := admin.do("DELETE", "/api/v1/admin/defense/laya", nil, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	s.layaHealth.RLock()
	defer s.layaHealth.RUnlock()
	if s.layaHealth.revision != "" || s.layaHealth.model.State != "" {
		t.Fatalf("health not cleared: revision=%q model=%+v", s.layaHealth.revision, s.layaHealth.model)
	}
}

func TestPutLayaLateDisableDoesNotClearNewEnableProbe(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	modelServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			_ = json.NewEncoder(w).Encode(map[string]string{"digest": laya.ModelManifestSHA256})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "v0.18.0"})
	}))
	defer modelServer.Close()
	settings := layaSettings{Enabled: true, Mode: "center", URL: modelServer.URL, Model: laya.DefaultModel}
	saveCenterLayaSettings(t, s, settings)
	lock := &afterLayaSettingsLock{base: s.Store.Lock, reached: make(chan struct{}), release: make(chan struct{})}
	s.Store.Lock = lock
	defer func() { s.Store.Lock = lock.base }()
	lateDisable := &testClient{t: t, router: admin.router, cookie: admin.cookie}
	disabled := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		disabled <- lateDisable.do("PUT", "/api/v1/admin/defense/laya", map[string]any{"enabled": false, "mode": "center", "url": modelServer.URL, "model": laya.DefaultModel}, nil)
	}()
	<-lock.reached
	if err := s.Store.KV.Set(t.Context(), layaVerificationKey(settings), "verified", time.Hour); err != nil {
		t.Fatal(err)
	}
	newEnable := &testClient{t: t, router: admin.router, cookie: admin.cookie}
	mustJSON(t, newEnable, "PUT", "/api/v1/admin/defense/laya", map[string]any{"enabled": true, "mode": "center", "url": modelServer.URL, "model": laya.DefaultModel}, 200)
	s.layaHealth.RLock()
	newRevision, newState := s.layaHealth.revision, s.layaHealth.model.State
	s.layaHealth.RUnlock()
	if newRevision == "" || newState != "available" {
		t.Fatalf("new enable probe missing before releasing old request: revision=%q state=%q", newRevision, newState)
	}
	close(lock.release)
	if w := <-disabled; w.Code != http.StatusOK {
		t.Fatalf("late disable response: %d %s", w.Code, w.Body.String())
	}
	s.layaHealth.RLock()
	defer s.layaHealth.RUnlock()
	if s.layaHealth.revision != newRevision || s.layaHealth.model.State != newState {
		t.Fatalf("late disable erased the newer observation: revision=%q state=%q", s.layaHealth.revision, s.layaHealth.model.State)
	}
}

func TestProbeCenterLayaKeepsNewestValidGeneration(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	firstShow, secondShow := make(chan struct{}), make(chan struct{})
	releaseFirst, releaseSecond := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	showCount := 0
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			mu.Lock()
			showCount++
			count := showCount
			mu.Unlock()
			if count == 1 {
				close(firstShow)
				<-releaseFirst
			} else {
				close(secondShow)
				<-releaseSecond
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"digest": laya.ModelManifestSHA256})
			return
		}
		if r.URL.Path == "/api/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "v0.18.0"})
			return
		}
		http.NotFound(w, r)
	}))
	defer runtime.Close()
	saveCenterLayaSettings(t, s, layaSettings{Enabled: true, Mode: "center", URL: runtime.URL, Model: laya.DefaultModel})
	firstDone := make(chan struct{})
	go func() { s.probeCenterLaya(t.Context()); close(firstDone) }()
	<-firstShow
	secondDone := make(chan struct{})
	go func() { s.probeCenterLaya(t.Context()); close(secondDone) }()
	<-secondShow
	close(releaseFirst)
	<-firstDone
	s.layaHealth.RLock()
	if s.layaHealth.revision == "" || s.layaHealth.model.State != "available" || s.layaHealth.writtenGen != 0 {
		revision, model, writtenGen, minValidGen := s.layaHealth.revision, s.layaHealth.model, s.layaHealth.writtenGen, s.layaHealth.minValidGen
		s.layaHealth.RUnlock()
		t.Fatalf("fast probe was discarded: revision=%q model=%+v writtenGen=%d minValidGen=%d", revision, model, writtenGen, minValidGen)
	}
	fastRevision := s.layaHealth.revision
	s.layaHealth.RUnlock()
	close(releaseSecond)
	<-secondDone
	s.layaHealth.RLock()
	defer s.layaHealth.RUnlock()
	if s.layaHealth.revision != fastRevision || s.layaHealth.writtenGen != 1 {
		t.Fatal("slower same-revision probe corrupted the observation barrier")
	}
}

func TestProbeCenterLayaDiscardsOldRevision(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	started, release := make(chan struct{}), make(chan struct{})
	var count int
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			count++
			if count == 1 {
				close(started)
				<-release
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"digest": laya.ModelManifestSHA256})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "v0.18.0"})
	}))
	defer runtime.Close()
	saveCenterLayaSettings(t, s, layaSettings{Enabled: true, Mode: "center", URL: runtime.URL, Model: laya.DefaultModel})
	oldDone := make(chan struct{})
	go func() { s.probeCenterLaya(t.Context()); close(oldDone) }()
	<-started
	saveCenterLayaSettings(t, s, layaSettings{Enabled: true, Mode: "center", URL: runtime.URL, Model: "changed-model"})
	s.probeCenterLaya(t.Context())
	_, revision, err := s.readLayaSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	<-oldDone
	s.layaHealth.RLock()
	defer s.layaHealth.RUnlock()
	if s.layaHealth.revision != revision || s.layaHealth.model.State != "available" {
		t.Fatalf("old revision replaced new observation: revision=%s model=%+v", s.layaHealth.revision, s.layaHealth.model)
	}
}

func TestProbeCenterLayaFencesRevisionABA(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	started, release := make(chan struct{}), make(chan struct{})
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			close(started)
			<-release
			_ = json.NewEncoder(w).Encode(map[string]string{"digest": laya.ModelManifestSHA256})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "v0.18.0"})
	}))
	defer runtime.Close()
	settings := layaSettings{Enabled: true, Mode: "center", URL: runtime.URL, Model: laya.DefaultModel}
	saveCenterLayaSettings(t, s, settings)
	done := make(chan struct{})
	go func() { s.probeCenterLaya(t.Context()); close(done) }()
	<-started
	saveCenterLayaSettings(t, s, layaSettings{Enabled: true, Mode: "center", URL: runtime.URL, Model: "revision-b"})
	s.invalidateCenterLayaProbes()
	saveCenterLayaSettings(t, s, settings)
	s.invalidateCenterLayaProbes()
	close(release)
	<-done
	s.layaHealth.RLock()
	defer s.layaHealth.RUnlock()
	if s.layaHealth.revision != "" || s.layaHealth.writtenGen != 0 {
		t.Fatalf("pre-ABA probe wrote stale health: revision=%q writtenGen=%d", s.layaHealth.revision, s.layaHealth.writtenGen)
	}
}

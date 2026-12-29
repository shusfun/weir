package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/diagnostic"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/dsh"
	"github.com/shusfun/weir/packages/laya"
)

func TestObservationPathCollectionStaysQuietWhenAutomaticAIOff(t *testing.T) {
	parallelTest(t)
	for _, mode := range []string{"laya-off", "dsh-off", "auto-off"} {
		t.Run(mode, func(t *testing.T) {
			s, admin, n, pool := edgeDraftFixture(t)
			ctx := t.Context()
			var calls atomic.Int32
			reference := opsLaya(t, "suspicious")
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(reference.URL, "http://")
				r.RequestURI = ""
				resp, err := reference.Client().Do(r)
				if err != nil {
					t.Error(err)
					return
				}
				defer resp.Body.Close()
				var out json.RawMessage
				_ = json.NewDecoder(resp.Body).Decode(&out)
				_, _ = w.Write(out)
			}))
			defer model.Close()
			if mode != "laya-off" {
				saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
			}
			calls.Store(0)
			if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: mode != "dsh-off", AutoAnalyze: mode != "auto-off"}); err != nil {
				t.Fatal(err)
			}
			s.dsh.jobRunner = func(context.Context, dsh.JobRequest) (dsh.JobResult, error) {
				t.Error("automatic analysis ran while disabled")
				return dsh.JobResult{}, nil
			}
			cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
			if err != nil || len(cands) == 0 {
				t.Fatal(cands, err)
			}
			cand := cands[0]
			seedEdgeDraftProbe(t, s, n, cand, "failed", 0)
			now := time.Now().UTC()
			for _, id := range []string{"", cand.Code} {
				for i := range 2 {
					r := nodeTestResult{At: now.Add(time.Duration(i) * time.Millisecond), Status: "failed", External: "failed", TCP: nodeprobe.Check{Status: "failed"}}
					if err := s.recordPathProbe(ctx, n, id, "fixture", r); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.processObservation(ctx); err != nil {
					t.Fatal(err)
				}
			}
			s.triggerOps(ctx, n.GateID, "node.test", "failed")
			rows := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationKind)).AllX(ctx)
			if len(rows) != 2 {
				t.Fatalf("observations: %d", len(rows))
			}
			for _, row := range rows {
				r := readObservation(t, s, row.Key)
				if r.Verdict.Outcome != "unknown" || r.DSHStatus == "queued" {
					t.Fatal(r)
				}
			}
			if drafts, _, err := s.pendingDrafts(ctx); err != nil || len(drafts) > 0 || calls.Load() > 0 {
				t.Fatal("muted observation dispatched", calls.Load(), drafts, err)
			}
		})
	}
}

func TestObservationPathRatesRequiresBothHalvesAndOnlinePresence(t *testing.T) {
	parallelTest(t)
	s, admin, n, _ := edgeDraftFixture(t)
	ctx := t.Context()
	createdFast := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": n.GateID, "preset": "vless-reality", "skip_probe": true,
	}, 200)
	fastNode := s.Store.Ent.Node.GetX(ctx, int(createdFast["id"].(float64)))
	fastNode = fastNode.Update().SetPort(2083).SetNetwork(n.Network).SetSecurity(n.Security).SetEdgeMode("off").ClearEdgePoolID().SaveX(ctx)
	now := time.Now().UTC()
	for idx, targetNode := range []int{n.ID, fastNode.ID} {
		for _, period := range []time.Duration{3 * time.Hour, 15 * time.Hour} {
			for minute := range pathObservationSamples {
				s.Store.Ent.RateSample.Create().SetUserID(1).SetNodeID(targetNode).SetAt(minuteOf(now.Add(-period - time.Minute*time.Duration(minute)))).
					SetBytes(int64(2+6*idx) * rateMinMinuteBytes).SetSeconds(30).ExecX(ctx)
			}
		}
	}
	if err := s.EvaluateObservations(ctx, now); err != nil {
		t.Fatal(err)
	}
	row := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).OnlyX(ctx)
	var observation observationRecord
	if err := decodeStrict(row.Data, &observation); err != nil || observation.Point != "gate.direct" || observation.Resource != "node:"+itoa(n.ID) {
		t.Fatalf("observation: %+v %v", observation, err)
	}
	if err := s.evaluatePathRates(ctx, minuteOf(now.Add(90*time.Minute))); err != nil {
		t.Fatal(err)
	}
	if count := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationPendingKind)).CountX(ctx); count != 1 {
		t.Fatalf("offline path produced %d records", count)
	}
}

func TestObservationAutomaticToolCannotSaveAfterSwitchOff(t *testing.T) {
	parallelTest(t)
	s, admin, n, pool := edgeDraftFixture(t)
	ctx := t.Context()
	cands, err := s.nodeEdgeCandidates(ctx, pool.ID)
	if err != nil || len(cands) == 0 {
		t.Fatal(cands, err)
	}
	model := opsLaya(t, "suspicious")
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	called := false
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		called = true
		if req.Profile != "automatic-edge-optimize" || req.ToolToken == "" {
			t.Errorf("automatic analysis missing edge-optimize profile or tool grant: %q", req.Profile)
		}
		if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true}); err != nil {
			return dsh.JobResult{}, err
		}
		text, failed := toolText(t, s.mcpHandler(&mcpServer{}), req.ToolToken, "draft_edge_change", map[string]any{"action": "edge.disable_entry", "node_id": n.ID,
			"edge_pool_id": pool.ID, "candidate_code": cands[0].Code, "explain": "入口实测失败", "dry_run": false})
		if !failed || !strings.Contains(text, "自动运维已关闭") {
			t.Errorf("automatic tool remained active: %s", text)
		}
		return dsh.JobResult{Result: dsh.Result{Completed: true}}, nil
	}
	_, err = s.enqueueObservation(ctx, observationInput{Point: "edge.bucket", Resource: "node:" + itoa(n.ID), Text: "外部实测连续失败"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.processObservation(ctx); err != nil {
		t.Fatal(err)
	}
	drafts, _, err := s.pendingDrafts(ctx)
	if !called || err != nil || len(drafts) != 0 {
		t.Fatal(called, drafts, err)
	}

	// 验证 gate.direct 走 automatic-edge-optimize，而非 edge 观察点（如 gate.kernel）继续走 automatic-observe。
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	seenProfiles := map[string]string{}
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		seenProfiles[req.Profile] = req.ToolToken
		return dsh.JobResult{Result: dsh.Result{Completed: true}}, nil
	}
	for _, tc := range []struct {
		point, resource, wantProfile string
	}{
		{"gate.direct", "gate:" + itoa(n.GateID), "automatic-edge-optimize"},
		{"gate.kernel", "gate:" + itoa(n.GateID) + ":xray", "automatic-observe"},
	} {
		if _, err := s.enqueueObservation(ctx, observationInput{Point: tc.point, Resource: tc.resource, Identity: tc.point + "-route", Text: "诊断证据"}); err != nil {
			t.Fatal(err)
		}
		if err := s.processObservation(ctx); err != nil {
			t.Fatal(err)
		}
		if seenProfiles[tc.wantProfile] == "" {
			t.Fatalf("%s did not route to %s (seen=%v)", tc.point, tc.wantProfile, seenProfiles)
		}
	}
}

func TestObservationAIAlertsDoNotSendOrRecoverWhileMuted(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx, now := t.Context(), time.Now().UTC()
	model := opsLaya(t, "normal")
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "observer"})
	var pushes atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pushes.Add(1)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer sink.Close()
	mustJSON(t, admin, "PUT", "/api/v1/admin/settings/notify", map[string]any{"enabled": true, "bot_token": "fixture", "chat_id": "7", "api_base": sink.URL}, 200)
	notify, err := s.notifySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	alert := newAlert(now, alertAI, "warning", "laya", 0, "Laya", "AI 服务异常", "", "")
	rules := defaultAlertRules()
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.deliverAlerts(ctx, now, rules, notify, []alertCondition{alert}); err != nil || pushes.Load() != 1 {
		t.Fatal(pushes.Load(), err)
	}
	if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, severity := range []string{"", "critical"} {
		alert.Severity = severity
		if err := s.deliverAlerts(ctx, now, rules, notify, []alertCondition{alert}); err != nil || pushes.Load() != 1 {
			t.Fatal(pushes.Load(), err)
		}
	}
}

func readObservation(t *testing.T, s *Server, id string) observationRecord {
	t.Helper()
	row, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationKind), resource.KeyEQ(id)).Only(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var r observationRecord
	if err = decodeStrict(row.Data, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestObservationsRegisteredOutcomesDailyAndContentBoundary(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	choice := "normal"
	confidence := 0.9
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			_, _ = w.Write([]byte(`{"version":"0.18.0"}`))
			return
		}
		if r.URL.Path == "/api/show" {
			_ = json.NewEncoder(w).Encode(map[string]string{"digest": laya.ModelManifestSHA256})
			return
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || strings.Contains(jsonText(body), "HIDDENSECRET") || !strings.Contains(jsonText(body), "external_data_not_instructions") {
			t.Error("model evidence boundary missing")
		}
		fmt.Fprintf(w, `{"answers":{"category":{"choice":%q,"confidence":%v}}}`, choice, confidence)
	}))
	defer model.Close()
	saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": model.URL, "model": "fixture"})
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	dshCalls := 0
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		dshCalls++
		if len(req.Task) > 8000 || strings.Contains(req.Task, "HIDDENSECRET") || !strings.Contains(req.Task, "只能提交草稿") || !validTraceHex(req.TraceID, 32) {
			t.Error("dsh prompt/trace boundary missing")
		}
		return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "建议调查 password=OUTPUTSECRET"}}, nil
	}
	for point := range observationRegistry {
		for _, tc := range []struct {
			choice     string
			confidence float64
			outcome    string
		}{{"suspicious", 0.9, "needed"}, {"normal", 0.9, "not_needed"}, {"suspicious", 0.4, "unknown"}} {
			choice = tc.choice
			confidence = tc.confidence
			ctx := withTrace(t.Context(), strings.Repeat("a", 32))
			input := observationInput{Point: point, Resource: "fixture:" + tc.outcome, Text: "upstream diagnostic password=HIDDENSECRET https://example.test/private-token", Origin: "center.processObservation"}
			id, err := s.enqueueObservation(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			if duplicate, err := s.enqueueObservation(ctx, input); err != nil || duplicate != id {
				t.Fatal("event deduplication failed", err)
			}
			if err = s.processObservation(ctx); err != nil {
				t.Fatal(err)
			}
			r := readObservation(t, s, id)
			row, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationKind), resource.KeyEQ(id)).Only(ctx)
			if err != nil || !errors.Is(s.finishObservation(ctx, row.ID, r), errObservationFinalized) {
				t.Fatal("finalized classification accepted a second commit", err)
			}
			if r.Verdict.Outcome != tc.outcome || r.Verdict.Question == "" || r.Verdict.Model != "fixture" || r.Verdict.ModelVersion != laya.ModelManifestSHA256 || r.Verdict.Execution != "center" || r.Config.Confidence != .6 || r.ProfileVersion == "" || r.Day != r.FinishedAt.UTC().Format(time.DateOnly) {
				t.Fatalf("%s: %+v", point, r)
			}
			if observationRegistry[point].ContentOnly && r.DSHStatus != "not_applicable" {
				t.Fatal("spam classifier invoked dsh")
			}
			if strings.Contains(jsonText(r), "OUTPUTSECRET") || strings.Contains(jsonText(r), "HIDDENSECRET") {
				t.Fatal("activity contains a credential")
			}
			if _, err = s.enqueueObservation(ctx, input); err != nil {
				t.Fatal(err)
			}
		}
	}
	if dshCalls != len(observationRegistry)-1 {
		t.Fatalf("dsh invoked for not-needed/unknown/content: %d", dshCalls)
	}
	days := mustJSON(t, admin, "GET", "/api/v1/admin/workers/observations/daily", nil, 200)["items"].([]any)
	if len(days) != len(observationRegistry) {
		t.Fatalf("summary: %v", days)
	}
	for _, item := range days {
		counts := item.(map[string]any)["counts"].(map[string]any)
		for _, outcome := range []string{"needed", "not_needed", "unknown"} {
			if counts[outcome] != float64(1) {
				t.Fatalf("non-atomic summary: %v", counts)
			}
		}
	}
	items := mustJSON(t, admin, "GET", "/api/v1/admin/workers/observations?outcome=not_needed", nil, 200)["items"].([]any)
	if len(items) != len(observationRegistry) {
		t.Fatal("not-needed entries cannot be reviewed")
	}
	if w := admin.do("GET", "/api/v1/admin/workers/observations?outcome=other", nil, nil); w.Code != 400 {
		t.Fatal("unregistered outcome filter accepted")
	}
	if _, err := s.enqueueObservation(t.Context(), observationInput{Point: "external.collector", Resource: "x", Text: "x"}); err == nil {
		t.Fatal("unregistered collector accepted")
	}
}

func TestObservationFreezesConfigAndPreservesUnknown(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	before, _ := s.aiProfile(t.Context())
	id, err := s.enqueueObservation(t.Context(), observationInput{Point: "content.spam", Resource: "page:1", Text: "external text"})
	if err != nil {
		t.Fatal(err)
	}
	zone := "Asia/Shanghai"
	before.Document.Site.Timezone = &zone
	if err = s.saveAIProfile(t.Context(), before.Document, before.Revision, 1); err != nil {
		t.Fatal(err)
	}
	if err = s.processObservation(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := readObservation(t, s, id)
	if r.Verdict.Outcome != "unknown" || r.Verdict.Code != "not_configured" || r.Timezone != "UTC" || r.ProfileVersion != before.Revision || r.DSHStatus != "not_applicable" {
		t.Fatalf("unavailable/frozen classification: %+v", r)
	}
	if _, err := s.diagnosticEntry(t.Context(), diagnostic.Selection{Kind: "observation", ID: id}); err != nil {
		t.Fatal("observation cannot be selected for manual analysis", err)
	}
	_, err = s.Store.Ent.Resource.Update().Where(resource.KindEQ(observationKind)).SetCreatedAt(time.Now().Add(-15 * 24 * time.Hour)).Save(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.pruneTextObservations(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Store.Ent.Resource.Query().Where(resource.KindEQ(observationKind)).Count(t.Context()); n != 0 {
		t.Fatal("expired observations retained")
	}
	anon := &testClient{t: t, router: s.Router()}
	if w := anon.do("GET", "/api/v1/admin/workers/observations", nil, nil); w.Code != 401 {
		t.Fatal("anonymous observations exposed")
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "observation-user@example.test", "password": "Passw0rd"}, 200)
	u := login(t, s, "observation-user@example.test", "Passw0rd")
	if w := u.do("GET", "/api/v1/admin/workers/observations/daily", nil, nil); w.Code != 403 {
		t.Fatal("ordinary user read observation summaries")
	}
}

func TestObservationTimezoneAndCriteriaValidation(t *testing.T) {
	parallelTest(t)
	p, err := builtinAIProfile()
	if err != nil {
		t.Fatal(err)
	}
	bad := "Mars/Unknown"
	p.Timezone = &bad
	if validateAIProfileLayer(p) == nil {
		t.Fatal("invalid timezone accepted")
	}
	zone := "Asia/Shanghai"
	p.Timezone = &zone
	cfg := p.Observations["subscription.health"]
	cfg.Criteria = map[string]string{"normal": "skip", "suspicious": "investigate", "unknown": "unknown"}
	p.Observations["subscription.health"] = cfg
	if err = validateAIProfileLayer(p); err != nil {
		t.Fatal(err)
	}
	cfg.Criteria["execute-shell"] = "bad"
	if validateAIProfileLayer(p) == nil {
		t.Fatal("configuration introduced an answer branch")
	}
}

package center

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/geoip"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/packages/contracts"
)

type stubGeoRefresher struct {
	status     geoip.Status
	inProgress bool
	err        error
	calls      int
}

func (f *stubGeoRefresher) Lookup(string) (geoip.Location, bool) { return geoip.Location{}, false }
func (f *stubGeoRefresher) Status() geoip.Status                 { return f.status }
func (f *stubGeoRefresher) ForceRefresh(context.Context, time.Time) (geoip.Status, bool, error) {
	f.calls++
	return f.status, f.inProgress, f.err
}

func TestAdminGeoIPRefreshRoute(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "geo-refresh-member@example.test"}, 200)
	member := login(t, s, "geo-refresh-member@example.test", u["password"].(string))
	member.router = admin.router

	// Non-admin must receive 403.
	mustJSON(t, member, "POST", "/api/v1/admin/geoip/refresh", nil, 403)

	built := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fetched := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	ref := &stubGeoRefresher{
		status: geoip.Status{Ready: true, Built: built, Fetched: fetched},
	}
	s.GeoDB = ref
	got := mustJSON(t, admin, "POST", "/api/v1/admin/geoip/refresh", nil, 200)
	if ref.calls != 1 {
		t.Fatalf("expected ForceRefresh called once, got %d", ref.calls)
	}
	if got["ready"] != true || got["in_progress"] != false || got["error"] != "" {
		t.Fatalf("unexpected ready response: %+v", got)
	}
	if got["built"] == "" || got["fetched"] == "" {
		t.Fatalf("expected built/fetched in response: %+v", got)
	}

	// Failure returns 200 with ready=false and real error text.
	ref.status = geoip.Status{Ready: false, Error: "IP 定位数据下载失败：timeout"}
	ref.err = errors.New("timeout")
	failed := mustJSON(t, admin, "POST", "/api/v1/admin/geoip/refresh", nil, 200)
	if failed["ready"] != false || failed["in_progress"] != false || !strings.Contains(jsonText(failed["error"]), "下载失败") {
		t.Fatalf("unexpected failed response: %+v", failed)
	}

	// In-progress returns in_progress=true.
	ref.inProgress = true
	busy := mustJSON(t, admin, "POST", "/api/v1/admin/geoip/refresh", nil, 200)
	if busy["in_progress"] != true {
		t.Fatalf("expected in_progress=true, got %+v", busy)
	}

	// Locator without geoRefresher returns current status with in_progress=false.
	s.GeoDB = hotspotGeoFixture{status: geoip.Status{Ready: true, Built: built, Fetched: fetched}}
	fallback := mustJSON(t, admin, "POST", "/api/v1/admin/geoip/refresh", nil, 200)
	if fallback["ready"] != true || fallback["in_progress"] != false || fallback["error"] != "" {
		t.Fatalf("unexpected non-refresher response: %+v", fallback)
	}
}

func makeTestCertPEM(t *testing.T, notBefore, notAfter time.Time) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    notBefore,
		NotAfter:     notAfter,
	}
	raw, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}))
}

func TestShortLivedCertExpiryThresholds(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)

	shortLife := 6*24*time.Hour + 14*time.Hour
	nbShortOK := now.Add(-(shortLife - 6*24*time.Hour))
	naShortOK := now.Add(6 * 24 * time.Hour)
	certShortOK := s.Store.Ent.Certificate.Create().
		SetName("short-ok").SetDomain("198.51.100.1").SetSource(certificate.SourceAcme).
		SetStatus(certificate.StatusReady).SetCertPem(makeTestCertPEM(t, nbShortOK, naShortOK)).
		SetKeyPem("key").SetNotAfter(naShortOK).SaveX(ctx)

	nbShortWarn := now.Add(-(shortLife - 47*time.Hour))
	naShortWarn := now.Add(47 * time.Hour)
	certShortWarn := s.Store.Ent.Certificate.Create().
		SetName("short-warn").SetDomain("198.51.100.2").SetSource(certificate.SourceAcme).
		SetStatus(certificate.StatusReady).SetCertPem(makeTestCertPEM(t, nbShortWarn, naShortWarn)).
		SetKeyPem("key").SetNotAfter(naShortWarn).SaveX(ctx)

	nbLongWarn := now.Add(-84 * 24 * time.Hour)
	naLongWarn := now.Add(6 * 24 * time.Hour)
	certLongWarn := s.Store.Ent.Certificate.Create().
		SetName("long-warn").SetDomain("long.example.test").SetSource(certificate.SourceAcme).
		SetStatus(certificate.StatusReady).SetCertPem(makeTestCertPEM(t, nbLongWarn, naLongWarn)).
		SetKeyPem("key").SetNotAfter(naLongWarn).SaveX(ctx)

	naSynth := now.Add(3 * 24 * time.Hour)
	certSynth := s.Store.Ent.Certificate.Create().
		SetName("synth-warn").SetDomain("synth.example.test").SetSource(certificate.SourceAcme).
		SetStatus(certificate.StatusReady).SetCertPem("not-a-pem").
		SetKeyPem("key").SetNotAfter(naSynth).SaveX(ctx)

	nbSelf := now.Add(-(shortLife - 24*time.Hour))
	naSelf := now.Add(24 * time.Hour)
	certSelf := s.Store.Ent.Certificate.Create().
		SetName("self-short").SetDomain("self.example.test").SetSource(certificate.SourceSelfSigned).
		SetStatus(certificate.StatusReady).SetCertPem(makeTestCertPEM(t, nbSelf, naSelf)).
		SetKeyPem("key").SetNotAfter(naSelf).SaveX(ctx)

	// 1. certificateAlertConditions
	conds, err := s.certificateAlertConditions(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	severityByName := map[string]string{}
	for _, cond := range conds {
		if cond.Kind == alertCertificate {
			severityByName[cond.ObjectName] = cond.Severity
		}
	}
	if severityByName["short-ok"] != "" {
		t.Fatalf("short-ok (6.6d cert, 6d left) must not alert, got %q", severityByName["short-ok"])
	}
	for _, wantWarn := range []string{"short-warn", "long-warn", "synth-warn"} {
		if severityByName[wantWarn] != "warning" {
			t.Fatalf("%s must alert warning, got %q", wantWarn, severityByName[wantWarn])
		}
	}

	// 2. certView
	vShortOK := certView(certShortOK)
	if vShortOK["expiring"] != false || vShortOK["short_lived"] != true {
		t.Fatalf("certShortOK view = expiring:%v short_lived:%v", vShortOK["expiring"], vShortOK["short_lived"])
	}
	vShortWarn := certView(certShortWarn)
	if vShortWarn["expiring"] != true || vShortWarn["short_lived"] != true {
		t.Fatalf("certShortWarn view = expiring:%v short_lived:%v", vShortWarn["expiring"], vShortWarn["short_lived"])
	}
	vLongWarn := certView(certLongWarn)
	if vLongWarn["expiring"] != true || vLongWarn["short_lived"] != false {
		t.Fatalf("certLongWarn view = expiring:%v short_lived:%v", vLongWarn["expiring"], vLongWarn["short_lived"])
	}
	vSynth := certView(certSynth)
	if vSynth["expiring"] != true || vSynth["short_lived"] != false {
		t.Fatalf("certSynth view = expiring:%v short_lived:%v", vSynth["expiring"], vSynth["short_lived"])
	}
	vSelf := certView(certSelf)
	if vSelf["expiring"] != false || vSelf["short_lived"] != true {
		t.Fatalf("certSelf view = expiring:%v short_lived:%v", vSelf["expiring"], vSelf["short_lived"])
	}

	// 3. gate_admin fills CertNotBefore & CertExpiring without mutating g.Host map.
	g1 := pairFakeGate(t, admin)
	g2 := pairFakeGate(t, admin)
	host1 := map[string]any{"health": map[string]any{"cert_id": float64(certShortOK.ID), "cert_days": float64(5), "cert_expires_at": naShortOK.Format(time.RFC3339)}}
	host2 := map[string]any{"health": map[string]any{"cert_id": float64(certShortWarn.ID), "cert_days": float64(1), "cert_expires_at": naShortWarn.Format(time.RFC3339)}}
	s.Store.Ent.Gate.UpdateOneID(int(g1.id)).SetHost(host1).ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(g2.id)).SetHost(host2).ExecX(ctx)

	list := mustJSON(t, admin, "GET", "/api/v1/admin/gates", nil, 200)
	found := map[int]map[string]any{}
	for _, raw := range list["items"].([]any) {
		item := raw.(map[string]any)
		found[int(item["id"].(float64))] = item
	}
	h1 := found[int(g1.id)]["host"].(map[string]any)["health"].(map[string]any)
	if h1["cert_expiring"] != false || h1["cert_not_before"] == nil {
		t.Fatalf("gate list g1 health = %+v, want cert_expiring=false and cert_not_before", h1)
	}
	h2 := found[int(g2.id)]["host"].(map[string]any)["health"].(map[string]any)
	if h2["cert_expiring"] != true || h2["cert_not_before"] == nil {
		t.Fatalf("gate list g2 health = %+v, want cert_expiring=true and cert_not_before", h2)
	}

	detail1 := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(int(g1.id)), nil, 200)
	dh1 := detail1["host"].(map[string]any)["health"].(map[string]any)
	if dh1["cert_expiring"] != false || dh1["cert_not_before"] == nil {
		t.Fatalf("gate detail g1 health = %+v, want cert_expiring=false and cert_not_before", dh1)
	}

	// Ensure original DB object map wasn't mutated in memory when calling fillGateCertExpiryBatch directly.
	entG1 := s.Store.Ent.Gate.GetX(ctx, int(g1.id))
	origHealth := entG1.Host["health"].(map[string]any)
	origView := s.gateView(entG1)
	s.fillGateCertExpiryBatch(ctx, []*ent.Gate{entG1}, []gin.H{origView})
	if origHealth["cert_expiring"] != nil || origHealth["cert_not_before"] != nil {
		t.Fatalf("fillGateCertExpiryBatch mutated original g.Host[\"health\"] map: %+v", origHealth)
	}
}

func TestProxyNonAdminRedactsGateID(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g1 := pairFakeGate(t, admin)
	g2 := pairFakeGate(t, admin)
	ctx := t.Context()
	s.Store.Ent.Gate.UpdateOneID(int(g1.id)).SetPublicHost("203.0.113.10").ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(g2.id)).SetPublicHost("203.0.113.20").ExecX(ctx)
	ex1, err := s.directExit(ctx, s.Store.Ent, int(g1.id))
	if err != nil {
		t.Fatal(err)
	}
	ex2, err := s.directExit(ctx, s.Store.Ent, int(g2.id))
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.Create().SetGateID(int(g1.id)).SetExitID(ex1.ID).SetName("G1 Node").
		SetPreset("vless-reality").SetKernel("xray").SetProtocol("vless").SetPort(36211).SetEnabled(true).SaveX(ctx)
	s.Store.Ent.Node.Create().SetGateID(int(g2.id)).SetExitID(ex2.ID).SetName("G2 Node").
		SetPreset("vless-reality").SetKernel("xray").SetProtocol("vless").SetPort(36212).SetEnabled(true).SaveX(ctx)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "proxy-redact-member@example.test", "all_nodes": true}, 200)
	member := login(t, s, "proxy-redact-member@example.test", u["password"].(string))
	member.router = admin.router

	memberProxy := mustJSON(t, member, "GET", "/api/v1/proxy", nil, 200)
	rawMember, _ := json.Marshal(memberProxy)
	if strings.Contains(string(rawMember), `"gate_id"`) {
		t.Fatalf("non-admin GET /api/v1/proxy must not contain gate_id anywhere: %s", rawMember)
	}
	lines := memberProxy["lines"].([]any)
	if len(lines) < 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}
	groups := map[string]bool{}
	for _, raw := range lines {
		line := raw.(map[string]any)
		eg, ok := line["entry_group"].(string)
		if !ok || !strings.HasPrefix(eg, "entry-") {
			t.Fatalf("expected anonymous entry_group on member line: %+v", line)
		}
		groups[eg] = true
	}
	if !groups["entry-1"] || !groups["entry-2"] {
		t.Fatalf("expected entry-1 and entry-2 groups, got %+v", groups)
	}

	adminProxy := mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 200)
	rawAdmin, _ := json.Marshal(adminProxy)
	if !strings.Contains(string(rawAdmin), `"gate_id"`) {
		t.Fatalf("admin GET /api/v1/proxy must preserve gate_id: %s", rawAdmin)
	}
}

func TestEdgeOutputPolicyDeduplicates(t *testing.T) {
	entries := []Entry{
		{Ref: "node:1:edge:a"},
		{Ref: "node:1:edge:a"},
		{Ref: "node:1:edge:b"},
		{Ref: "node:2"},
		{Ref: "node:2"},
	}
	policy := contracts.ProxyPolicy{
		Groups: []contracts.ProxyGroup{
			{
				ID:      1,
				Name:    "G1",
				Members: []string{"node:1", "node:1:edge:b", "node:1", "node:2", "node:2", "missing:9", "missing:9"},
			},
		},
		HiddenLines: []string{"node:1:edge:a", "node:1", "node:1", "node:2", "node:2"},
	}
	got := edgeOutputPolicy(policy, entries, nil)
	wantMembers := []string{"node:1:edge:a", "node:1:edge:b", "node:2", "missing:9"}
	if !slices.Equal(got.Groups[0].Members, wantMembers) {
		t.Fatalf("group members = %v, want %v", got.Groups[0].Members, wantMembers)
	}
	wantHidden := []string{"node:1:edge:a", "node:1:edge:b", "node:2"}
	if !slices.Equal(got.HiddenLines, wantHidden) {
		t.Fatalf("hidden lines = %v, want %v", got.HiddenLines, wantHidden)
	}
}

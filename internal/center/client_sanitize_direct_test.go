package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/packages/clientproto"
)

func firstProxyLineName(t *testing.T, format, body string) string {
	t.Helper()
	switch format {
	case clientproto.FormatMihomo:
		var doc struct {
			Proxies []struct {
				Name string `yaml:"name"`
			} `yaml:"proxies"`
		}
		if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatalf("parse %s body: %v", format, err)
		}
		for _, p := range doc.Proxies {
			if p.Name != "" {
				return p.Name
			}
		}
		t.Fatalf("no proxy line in %s body", format)
	case clientproto.FormatSingbox:
		var doc struct {
			Outbounds []struct {
				Type string `json:"type"`
				Tag  string `json:"tag"`
			} `json:"outbounds"`
		}
		if err := json.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatalf("parse %s body: %v", format, err)
		}
		for _, ob := range doc.Outbounds {
			if ob.Tag != "" && ob.Type != "selector" && ob.Type != "urltest" && ob.Type != "direct" {
				return ob.Tag
			}
		}
		t.Fatalf("no proxy line in %s body", format)
	default:
		t.Fatalf("unknown format %q", format)
	}
	return ""
}

func assertNoMarkers(t *testing.T, label, payload string, markers []string) {
	t.Helper()
	for _, m := range markers {
		if strings.Contains(payload, m) {
			t.Fatalf("%s leaked forbidden marker %q:\n%s", label, m, payload)
		}
	}
}

func TestClientEnvelopeDirectNodeMatchesSub(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	// setupGate 向临时内核缓存写入占位文本而非真实可执行文件，阻止后台 recordSubCheck 直接 exec。
	s.hooks.subCheckBinary = func(srv *Server, c context.Context, kernel string) (string, string, error) {
		bin, ver, err := defaultSubCheckBinary(srv, c, kernel)
		if err != nil || bin == "" {
			return bin, ver, err
		}
		if ok, reason := testExecutableMatchesHost(bin); !ok {
			return "", "", errors.New("test binary does not match host " + runtime.GOOS + "/" + runtime.GOARCH + ": " + reason)
		}
		return bin, ver, nil
	}
	clock := newTestClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	s.client.now = clock.now

	seedClientCenterOrigin(t, admin, "https://panel.example.test")

	const (
		secretVPSName  = "secret-vps-name"
		secretGateIP   = "203.0.113.77"
		secretProvider = "SecretProviderOrgXYZ"
		secretRemark   = "SecretBillingNoteXYZ"
	)
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).
		SetName(secretVPSName).
		SetPublicHost(secretGateIP).
		SetProviderName(secretProvider).
		SetBillingNote(secretRemark).
		ExecX(ctx)

	// Direct node only: default vless-reality without edge pool or edge_mode, so subscription connects to Gate PublicHost.
	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "PublicNode",
	}, 200)
	nodeID := int(nRes["id"].(float64))

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "san-direct-alice@example.test", "Passw0rd1!")
	allFalse := false
	ids := []int{nodeID}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}
	aliceLink := s.Store.Ent.Link.Query().Where(link.ID(aliceLinkID)).OnlyX(ctx)

	fc := newFakeClient(t, s, admin.router)
	devID := fc.pair(alice, aliceLinkID, "Alice Direct", "macos")

	bodyForbidden := []string{secretVPSName, secretProvider, secretRemark, "gate_id"}
	allForbidden := []string{secretGateIP, secretVPSName, secretProvider, secretRemark, "gate_id"}

	formats := []struct {
		format string
		target string
	}{
		{clientproto.FormatMihomo, "clash"},
		{clientproto.FormatSingbox, "singbox"},
	}

	for i, tc := range formats {
		t.Run(tc.format, func(t *testing.T) {
			w, reply := fc.hello(tc.format, "")
			if w.Code != http.StatusOK || !reply.Changed || reply.Config == nil {
				t.Fatalf("hello = %d %s", w.Code, w.Body.String())
			}

			subResp := alice.do("GET", "/sub/"+aliceLink.Token+"?target="+tc.target, nil, nil)
			if subResp.Code != http.StatusOK {
				t.Fatalf("GET /sub/:token?target=%s = %d %s", tc.target, subResp.Code, subResp.Body.String())
			}
			body := reply.Config.Body
			if body != subResp.Body.String() {
				t.Fatalf("hello body does not match /sub/:token?target=%s byte-for-byte\n--- hello ---\n%s\n--- sub ---\n%s", tc.target, body, subResp.Body.String())
			}

			if !strings.Contains(body, secretGateIP) {
				t.Fatalf("direct node body expected to contain Gate PublicHost %q:\n%s", secretGateIP, body)
			}
			assertNoMarkers(t, "envelope body", body, bodyForbidden)

			var rawEnvelope map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &rawEnvelope); err != nil {
				t.Fatalf("decode raw hello reply: %v", err)
			}
			cfgMap, ok := rawEnvelope["config"].(map[string]any)
			if !ok {
				t.Fatalf("hello reply missing config object: %s", w.Body.String())
			}
			if _, hasBody := cfgMap["body"]; !hasBody {
				t.Fatalf("hello reply config missing body field: %s", w.Body.String())
			}
			delete(cfgMap, "body")
			metaBytes, err := json.Marshal(rawEnvelope)
			if err != nil {
				t.Fatalf("marshal envelope metadata: %v", err)
			}
			assertNoMarkers(t, "envelope metadata", string(metaBytes), allForbidden)

			devListResp := alice.do("GET", "/api/v1/me/client-devices", nil, nil)
			if devListResp.Code != http.StatusOK {
				t.Fatalf("GET /api/v1/me/client-devices = %d %s", devListResp.Code, devListResp.Body.String())
			}
			assertNoMarkers(t, "GET /api/v1/me/client-devices", devListResp.Body.String(), allForbidden)

			devDetailPath := fmt.Sprintf("/api/v1/me/client-devices/%d", devID)
			devDetailResp := alice.do("GET", devDetailPath, nil, nil)
			if devDetailResp.Code != http.StatusOK {
				t.Fatalf("GET %s = %d %s", devDetailPath, devDetailResp.Code, devDetailResp.Body.String())
			}
			assertNoMarkers(t, "GET "+devDetailPath, devDetailResp.Body.String(), allForbidden)

			if i > 0 {
				clock.advance(60 * time.Second)
			}
			curNow := clock.now()
			lineName := firstProxyLineName(t, tc.format, body)
			tel := clientproto.Telemetry{
				WindowStart: curNow.Add(-5 * time.Minute),
				WindowEnd:   curNow,
				Lines: []clientproto.LineStat{
					{
						Line:      lineName,
						Attempts:  20,
						Successes: 20,
						LatencyMs: []int64{5, 5, 5, 5, 0, 0, 0, 0},
					},
				},
			}
			telResp := fc.signedPost(ctx, "/api/v1/client/telemetry", tel)
			if telResp.Code != http.StatusNoContent {
				t.Fatalf("POST /api/v1/client/telemetry = %d %s", telResp.Code, telResp.Body.String())
			}

			qualResp := alice.do("GET", "/api/v1/me/client-quality?hours=24", nil, nil)
			if qualResp.Code != http.StatusOK {
				t.Fatalf("GET /api/v1/me/client-quality?hours=24 = %d %s", qualResp.Code, qualResp.Body.String())
			}
			assertNoMarkers(t, "GET /api/v1/me/client-quality?hours=24", qualResp.Body.String(), allForbidden)
			if !strings.Contains(qualResp.Body.String(), lineName) {
				t.Fatalf("GET /api/v1/me/client-quality?hours=24 missing reported line %q:\n%s", lineName, qualResp.Body.String())
			}
		})
	}
}

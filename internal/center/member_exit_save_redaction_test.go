package center

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
)

func findJSONKeyPaths(v any, targetKey, prefix string) []string {
	var paths []string
	switch cur := v.(type) {
	case map[string]any:
		for k, val := range cur {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			if k == targetKey {
				paths = append(paths, p)
			}
			paths = append(paths, findJSONKeyPaths(val, targetKey, p)...)
		}
	case []any:
		for i, val := range cur {
			p := prefix + "[" + itoa(i) + "]"
			paths = append(paths, findJSONKeyPaths(val, targetKey, p)...)
		}
	}
	return paths
}

func assertNoJSONKey(t *testing.T, label string, payload any, key string) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("%s marshal: %v", label, err)
	}
	var normalized any
	if err := json.Unmarshal(raw, &normalized); err != nil {
		t.Fatalf("%s unmarshal: %v", label, err)
	}
	if paths := findJSONKeyPaths(normalized, key, ""); len(paths) > 0 {
		t.Fatalf("%s must not contain key %q (found at %v): %s", label, key, paths, raw)
	}
}

func nextPredictedExitID(t *testing.T, s *Server) int {
	t.Helper()
	last, err := s.Store.Ent.Exit.Query().Order(ent.Desc(entexit.FieldID)).First(t.Context())
	if ent.IsNotFound(err) {
		return 1
	}
	if err != nil {
		t.Fatalf("query max exit id: %v", err)
	}
	return last.ID + 1
}

func seedExitProbes(t *testing.T, s *Server, exitID, gidA, gidB int, ipA, ipB, ipCenter string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	for _, tc := range []struct {
		loc string
		gid int
		ip  string
	}{
		{"gate", gidA, ipA},
		{"gate", gidB, ipB},
		{"center", 0, ipCenter},
	} {
		if err := s.saveLocatedProbe(t.Context(), exitOwner(exitID), tc.loc, tc.gid, &exitProbe{
			OK: true, Mode: "proxy", LatencyMS: 25, ExitIP: tc.ip, Location: tc.loc, GateID: tc.gid, At: now,
		}); err != nil {
			t.Fatalf("seed probe exit=%d loc=%s gid=%d: %v", exitID, tc.loc, tc.gid, err)
		}
	}
}

func TestMemberExitSaveRedactsMemberAndPreservesAdmin(t *testing.T) {
	parallelTest(t)
	s, admin, gA := setupGate(t)
	gB := pairFakeGate(t, admin)
	ctx := t.Context()
	gidA, gidB := int(gA.id), int(gB.id)

	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gidA), map[string]any{
		"name": "AUTH-GATE-ALPHA", "public_host": "203.0.113.10",
	}, 200)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gidB), map[string]any{
		"name": "SECRET-GATE-BRAVO", "public_host": "203.0.113.99",
	}, 200)

	nA := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gidA, "preset": "ss2022", "skip_probe": true,
	}, 200)
	nB := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gidB, "preset": "ss2022", "skip_probe": true,
	}, 200)
	nodeAID := int(nA["id"].(float64))
	nodeBID := int(nB["id"].(float64))

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "save-redact-member@example.test", "allow_chain": true, "node_ids": []int{nodeAID},
	}, 200)
	member := login(t, s, "save-redact-member@example.test", u["password"].(string))
	member.router = admin.router

	otherU := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "save-redact-other@example.test", "allow_chain": true, "node_ids": []int{nodeBID},
	}, 200)
	otherUserID := int(otherU["id"].(float64))

	// 预置下一条出口 ID 对应的实测，使 POST /api/v1/me/exits 响应本身即携带 A/B/center 三条实测。
	predictedID := nextPredictedExitID(t, s)
	seedExitProbes(t, s, predictedID, gidA, gidB, "198.51.100.71", "198.51.100.72", "198.51.100.73")

	assertMemberSaveClean := func(label string, resp map[string]any, wantUses bool) {
		t.Helper()
		assertNoJSONKey(t, label, resp, "gate_id")
		rawBytes, err := json.Marshal(resp)
		if err != nil {
			t.Fatal(err)
		}
		raw := string(rawBytes)
		for _, tok := range []string{"AUTH-GATE-ALPHA", "SECRET-GATE-BRAVO", "203.0.113.10", "203.0.113.99", "198.51.100.72"} {
			if strings.Contains(raw, tok) {
				t.Fatalf("%s leaked %q: %s", label, tok, raw)
			}
		}
		probes, _ := resp["probes"].([]any)
		var sawA, sawCenter bool
		for _, pr := range probes {
			p := pr.(map[string]any)
			loc, _ := p["location"].(string)
			switch loc {
			case "gate":
				if p["exit_ip"] != "198.51.100.71" {
					t.Fatalf("%s unexpected gate probe: %+v", label, p)
				}
				if p["probe_source_gate_name"] != memberEntryGateLabel {
					t.Fatalf("%s gate probe source name = %v, want %q", label, p["probe_source_gate_name"], memberEntryGateLabel)
				}
				sawA = true
			case "center":
				if p["exit_ip"] != "198.51.100.73" {
					t.Fatalf("%s unexpected center probe: %+v", label, p)
				}
				sawCenter = true
			default:
				t.Fatalf("%s unexpected probe location: %+v", label, p)
			}
		}
		if !sawA || !sawCenter || len(probes) != 2 {
			t.Fatalf("%s want authorized gate A + center (2 probes), got %+v", label, probes)
		}
		if wantUses {
			uses, _ := resp["uses"].([]any)
			if len(uses) != 2 {
				t.Fatalf("%s want 2 uses entries, got %+v", label, uses)
			}
			var usesWithProbe int
			for _, ur := range uses {
				item := ur.(map[string]any)
				if item["name"] != memberEntryGateLabel || item["gate_name"] != memberEntryGateLabel {
					t.Fatalf("%s uses item names must be %q, got %+v", label, memberEntryGateLabel, item)
				}
				if pr, hasProbe := item["probe"]; hasProbe {
					usesWithProbe++
					pm := pr.(map[string]any)
					if pm["exit_ip"] != "198.51.100.71" || pm["probe_source_gate_name"] != memberEntryGateLabel {
						t.Fatalf("%s uses[].probe must be redacted authorized gate A probe, got %+v", label, pm)
					}
				}
			}
			if usesWithProbe != 1 {
				t.Fatalf("%s want 1 uses item with probe (gate A) and 1 without (gate B), got %d in %+v", label, usesWithProbe, uses)
			}
		}
	}

	postResp := mustJSON(t, member, "POST", "/api/v1/me/exits", map[string]any{
		"kind": "socks5", "remark": "my-save-exit", "address": "198.51.100.70", "port": 1080,
	}, 200)
	createdID := int(postResp["id"].(float64))
	if createdID != predictedID {
		t.Fatalf("predicted exit id %d, got %d", predictedID, createdID)
	}
	assertMemberSaveClean("POST /api/v1/me/exits", postResp, false)

	// 让授权 VPS A 与未授权 VPS B 都引用该出口，并用现有 serveChainProbes 返回探测失败，
	// 既让 PATCH 非元数据变更路径（exits.go:1323）立即返回，又保留预置的三条实测与完整 uses[]。
	memberID := int(u["id"].(float64))
	s.Store.Ent.Chain.Create().
		SetUserID(memberID).SetName("chain-a").SetEntryNodeID(nodeAID).SetExitID(createdID).SetEnabled(true).SaveX(ctx)
	s.Store.Ent.Chain.Create().
		SetUserID(otherUserID).SetName("chain-b").SetEntryNodeID(nodeBID).SetExitID(createdID).SetEnabled(true).SaveX(ctx)
	gA.serveChainProbes(t, s, "198.51.100.70")
	gB.serveChainProbes(t, s, "198.51.100.70")

	patchResp := mustJSON(t, member, "PATCH", "/api/v1/me/exits/"+itoa(createdID), map[string]any{
		"port": 1081,
	}, 200)
	assertMemberSaveClean("PATCH /api/v1/me/exits/:eid", patchResp, true)

	// 负向对照：管理员同路径保留 gate_id 与全部实测（含 VPS 真名）。
	adminPredictedID := nextPredictedExitID(t, s)
	seedExitProbes(t, s, adminPredictedID, gidA, gidB, "198.51.100.91", "198.51.100.92", "198.51.100.93")
	adminPost := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind": "socks5", "remark": "admin-save-exit", "address": "198.51.100.90", "port": 1080,
	}, 200)
	adminExitID := int(adminPost["id"].(float64))
	if adminExitID != adminPredictedID {
		t.Fatalf("predicted admin exit id %d, got %d", adminPredictedID, adminExitID)
	}
	adminPatch := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(adminExitID), map[string]any{
		"port": 1081,
	}, 200)
	for label, resp := range map[string]map[string]any{
		"POST /api/v1/admin/exits":       adminPost,
		"PATCH /api/v1/admin/exits/:eid": adminPatch,
	} {
		if _, hasTopGateID := resp["gate_id"]; !hasTopGateID {
			t.Fatalf("%s must retain top-level gate_id: %+v", label, resp)
		}
		probes, _ := resp["probes"].([]any)
		var sawA, sawB, sawCenter bool
		for _, pr := range probes {
			p := pr.(map[string]any)
			loc, _ := p["location"].(string)
			gidRaw, hasGID := p["gate_id"]
			switch {
			case loc == "gate":
				if !hasGID {
					t.Fatalf("%s gate probe must retain gate_id: %+v", label, p)
				}
				gid := int(gidRaw.(float64))
				if gid == gidA && p["probe_source_gate_name"] == "AUTH-GATE-ALPHA" {
					sawA = true
				} else if gid == gidB && p["probe_source_gate_name"] == "SECRET-GATE-BRAVO" {
					sawB = true
				}
			case loc == "center":
				sawCenter = true
			}
		}
		if !sawA || !sawB || !sawCenter || len(probes) != 3 {
			t.Fatalf("%s want A+B+center with gate_id and names, got %+v", label, probes)
		}
	}
}

func TestMemberExitSaveNonOwnProbeDropsGateID(t *testing.T) {
	parallelTest(t)
	s, admin, gA := setupGate(t)
	ctx := t.Context()
	gidA := int(gA.id)

	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gidA), map[string]any{
		"name": "AUTH-GATE-ALPHA", "public_host": "203.0.113.10",
	}, 200)
	nA := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gidA, "preset": "ss2022", "skip_probe": true,
	}, 200)
	nodeAID := int(nA["id"].(float64))
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "non-own-gid@example.test", "allow_chain": true, "node_ids": []int{nodeAID},
	}, 200)
	memberID := int(u["id"].(float64))

	adminExit := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetTag("exit-admin-non-own").
		SetRemark("admin-exit").
		SetAddress("198.51.100.60").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	for _, tc := range []struct {
		name  string
		probe gin.H
	}{
		{
			name: "authorized-gate",
			probe: gin.H{
				"location": "gate", "gate_id": gidA, "probe_source_gate_name": "AUTH-GATE-ALPHA",
				"exit_ip": "198.51.100.61", "error": "secret-err",
				"place": map[string]any{"ip": "198.51.100.61", "org": "ExampleISP", "asn": 64500, "country": "US"},
			},
		},
		{
			name: "center",
			probe: gin.H{
				"location": "center", "gate_id": 0, "exit_ip": "198.51.100.62", "error": "secret-center-err",
			},
		},
	} {
		v := gin.H{
			"gate_id": gidA,
			"probe":   tc.probe,
		}
		got := s.sanitizeMemberExitView(ctx, v, adminExit, memberID)
		assertNoJSONKey(t, tc.name, got, "gate_id")
		p, ok := got["probe"].(gin.H)
		if !ok {
			t.Fatalf("%s expected retained sanitized probe, got %+v", tc.name, got["probe"])
		}
		if _, has := p["gate_id"]; has {
			t.Fatalf("%s probe must drop gate_id: %+v", tc.name, p)
		}
		if _, has := p["exit_ip"]; has {
			t.Fatalf("%s probe must drop exit_ip: %+v", tc.name, p)
		}
		if _, has := p["error"]; has {
			t.Fatalf("%s probe must drop error: %+v", tc.name, p)
		}
		if tc.name == "authorized-gate" {
			if p["probe_source_gate_name"] != memberEntryGateLabel {
				t.Fatalf("%s probe_source_gate_name = %v, want %q", tc.name, p["probe_source_gate_name"], memberEntryGateLabel)
			}
			place := p["place"].(map[string]any)
			if _, has := place["ip"]; has {
				t.Fatalf("%s place must drop ip: %+v", tc.name, place)
			}
		}
	}
}

func TestMemberExitSaveMarksCorruptProbeKVUnknown(t *testing.T) {
	s, admin, gA := setupGate(t)
	gB := pairFakeGate(t, admin)
	ctx := t.Context()
	gidA, gidB := int(gA.id), int(gB.id)

	nA := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gidA, "preset": "ss2022", "skip_probe": true,
	}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "corrupt-kv-member@example.test", "allow_chain": true, "node_ids": []int{int(nA["id"].(float64))},
	}, 200)
	memberID := int(u["id"].(float64))
	member := login(t, s, "corrupt-kv-member@example.test", u["password"].(string))
	member.router = admin.router

	ex := s.Store.Ent.Exit.Create().
		SetOwnerUserID(memberID).
		SetKind(entexit.KindSocks5).
		SetTag("exit-corrupt-kv").
		SetRemark("corrupt-kv").
		SetAddress("198.51.100.80").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	now := time.Now().UTC().Truncate(time.Second)
	if err := s.saveLocatedProbe(ctx, exitOwner(ex.ID), "gate", gidA, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 20, ExitIP: "198.51.100.81", Location: "gate", GateID: gidA, At: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveLocatedProbe(ctx, exitOwner(ex.ID), "center", 0, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 30, ExitIP: "198.51.100.83", Location: "center", At: now,
	}); err != nil {
		t.Fatal(err)
	}
	corruptKey := exitProbeKey(exitOwner(ex.ID)) + ":gate:" + itoa(gidB)
	if err := s.Store.KV.Set(ctx, corruptKey, "{corrupt", 0); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(prevLogger)

	listResp := mustJSON(t, admin, "GET", "/api/v1/admin/exits", nil, 200)
	var target map[string]any
	for _, raw := range listResp["items"].([]any) {
		item := raw.(map[string]any)
		if int(item["id"].(float64)) == ex.ID {
			target = item
			break
		}
	}
	if target == nil {
		t.Fatalf("exit %d missing from admin exits list", ex.ID)
	}

	detailResp := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(ex.ID), nil, 200)
	for label, item := range map[string]map[string]any{
		"GET /api/v1/admin/exits":      target,
		"GET /api/v1/admin/exits/:eid": detailResp,
	} {
		probes, _ := item["probes"].([]any)
		var sawA, sawBUnknown, sawCenter bool
		for _, pr := range probes {
			p := pr.(map[string]any)
			loc, _ := p["location"].(string)
			gidRaw, _ := p["gate_id"].(float64)
			gid := int(gidRaw)
			if loc == "gate" && gid == gidB {
				rawP, _ := json.Marshal(p)
				if strings.Contains(string(rawP), "{corrupt") {
					t.Fatalf("%s corrupt probe must not leak raw bytes: %s", label, rawP)
				}
				if p["ok"] != false || p["error"] != corruptExitProbeError || p["at"] != "0001-01-01T00:00:00Z" {
					t.Fatalf("%s corrupt gate B probe must be rendered as unknown, got %+v", label, p)
				}
				sawBUnknown = true
			}
			if loc == "gate" && gid == gidA && p["exit_ip"] == "198.51.100.81" {
				sawA = true
			}
			if loc == "center" && p["exit_ip"] == "198.51.100.83" {
				sawCenter = true
			}
		}
		if !sawA || !sawBUnknown || !sawCenter || len(probes) != 3 {
			t.Fatalf("%s want valid gate A + unknown gate B + center (3 probes), got %+v", label, probes)
		}
	}
	memberDetail := mustJSON(t, member, "GET", "/api/v1/me/exits/"+itoa(ex.ID), nil, 200)
	assertNoJSONKey(t, "GET /api/v1/me/exits/:eid", memberDetail, "gate_id")
	if rawM, _ := json.Marshal(memberDetail); strings.Contains(string(rawM), "{corrupt") {
		t.Fatalf("member detail leaked corrupt raw bytes: %s", rawM)
	}
	memberProbes, _ := memberDetail["probes"].([]any)
	if len(memberProbes) != 2 {
		t.Fatalf("member detail want authorized gate A + center (2 probes), got %+v", memberProbes)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, corruptKey) {
		t.Fatalf("expected warn log containing corrupt key %q, got: %s", corruptKey, logs)
	}
}

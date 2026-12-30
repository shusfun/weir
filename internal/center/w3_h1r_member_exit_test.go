package center

import (
	"encoding/json"
	"strings"
	"testing"
)

func setupMemberExitGateFixture(t *testing.T, emailPrefix string) (*Server, *testClient, *testClient, *fakeGate, *fakeGate, int, int, int, int, int, int) {
	t.Helper()
	s, admin, gA := setupGate(t)
	gB := pairFakeGate(t, admin)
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
		"email": emailPrefix + "-member@example.test", "allow_chain": true, "node_ids": []int{nodeAID},
	}, 200)
	member := login(t, s, emailPrefix+"-member@example.test", u["password"].(string))
	member.router = admin.router

	otherU := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": emailPrefix + "-other@example.test", "allow_chain": true, "node_ids": []int{nodeBID},
	}, 200)

	return s, admin, member, gA, gB, gidA, gidB, nodeAID, nodeBID, int(u["id"].(float64)), int(otherU["id"].(float64))
}

func TestMemberExitNoGateIDAnyDepth(t *testing.T) {
	parallelTest(t)
	s, admin, member, gA, gB, gidA, gidB, nodeAID, nodeBID, memberID, otherUserID := setupMemberExitGateFixture(t, "w3h1r-nogid")
	ctx := t.Context()

	predictedID := nextPredictedExitID(t, s)
	seedExitProbes(t, s, predictedID, gidA, gidB, "198.51.100.71", "198.51.100.72", "198.51.100.73")

	assertExitView := func(label string, item map[string]any, wantUses bool) {
		t.Helper()
		assertNoJSONKey(t, label, item, "gate_id")
		rawBytes, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		raw := string(rawBytes)
		for _, tok := range []string{"AUTH-GATE-ALPHA", "SECRET-GATE-BRAVO", "203.0.113.10", "203.0.113.99", "198.51.100.72"} {
			if strings.Contains(raw, tok) {
				t.Fatalf("%s leaked %q: %s", label, tok, raw)
			}
		}
		probes, _ := item["probes"].([]any)
		var sawA, sawCenter bool
		for _, pr := range probes {
			p := pr.(map[string]any)
			switch p["location"] {
			case "gate":
				if p["exit_ip"] != "198.51.100.71" {
					t.Fatalf("%s unexpected gate probe (must drop unauthorized B): %+v", label, p)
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
			t.Fatalf("%s want gate A + center (2 probes), got %+v", label, probes)
		}
		if wantUses {
			uses, _ := item["uses"].([]any)
			if len(uses) != 2 {
				t.Fatalf("%s want 2 uses entries, got %+v", label, uses)
			}
			var usesWithProbe, usesWithoutProbe int
			for _, ur := range uses {
				u := ur.(map[string]any)
				if u["name"] != memberEntryGateLabel || u["gate_name"] != memberEntryGateLabel {
					t.Fatalf("%s uses item names must be %q, got %+v", label, memberEntryGateLabel, u)
				}
				if pr, hasProbe := u["probe"]; hasProbe {
					usesWithProbe++
					pm := pr.(map[string]any)
					if pm["exit_ip"] != "198.51.100.71" || pm["probe_source_gate_name"] != memberEntryGateLabel {
						t.Fatalf("%s authorized uses[].probe must be redacted gate A probe, got %+v", label, pm)
					}
				} else {
					usesWithoutProbe++
				}
			}
			if usesWithProbe != 1 || usesWithoutProbe != 1 {
				t.Fatalf("%s want 1 use with probe (gate A) and 1 without (gate B), got with=%d without=%d in %+v", label, usesWithProbe, usesWithoutProbe, uses)
			}
		}
	}

	postResp := mustJSON(t, member, "POST", "/api/v1/me/exits", map[string]any{
		"kind": "socks5", "remark": "nogid-exit", "address": "198.51.100.70", "port": 1080,
	}, 200)
	createdID := int(postResp["id"].(float64))
	if createdID != predictedID {
		t.Fatalf("predicted exit id %d, got %d", predictedID, createdID)
	}
	assertExitView("POST /api/v1/me/exits", postResp, false)

	s.Store.Ent.Chain.Create().
		SetUserID(memberID).SetName("chain-a").SetEntryNodeID(nodeAID).SetExitID(createdID).SetEnabled(true).SaveX(ctx)
	s.Store.Ent.Chain.Create().
		SetUserID(otherUserID).SetName("chain-b").SetEntryNodeID(nodeBID).SetExitID(createdID).SetEnabled(true).SaveX(ctx)

	listResp := mustJSON(t, member, "GET", "/api/v1/me/exits", nil, 200)
	assertNoJSONKey(t, "GET /api/v1/me/exits (full)", listResp, "gate_id")
	var listItem map[string]any
	for _, raw := range listResp["items"].([]any) {
		item := raw.(map[string]any)
		if int(item["id"].(float64)) == createdID {
			listItem = item
			break
		}
	}
	if listItem == nil {
		t.Fatalf("exit %d missing from GET /api/v1/me/exits", createdID)
	}
	assertExitView("GET /api/v1/me/exits", listItem, true)

	detailResp := mustJSON(t, member, "GET", "/api/v1/me/exits/"+itoa(createdID), nil, 200)
	assertExitView("GET /api/v1/me/exits/:eid", detailResp, true)

	gA.serveChainProbes(t, s, "198.51.100.70")
	gB.serveChainProbes(t, s, "198.51.100.70")
	patchResp := mustJSON(t, member, "PATCH", "/api/v1/me/exits/"+itoa(createdID), map[string]any{
		"port": 1081,
	}, 200)
	assertExitView("PATCH /api/v1/me/exits/:eid", patchResp, true)

	// 管理员视图仍保留顶层 gate_id。
	adminDetail := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(createdID), nil, 200)
	if _, hasTop := adminDetail["gate_id"]; !hasTop {
		t.Fatalf("admin detail must retain top-level gate_id: %+v", adminDetail)
	}
}

func TestMemberExitMetadataOnlyPatchReturnsSanitizedApplications(t *testing.T) {
	parallelTest(t)
	s, admin, member, _, _, gidA, gidB, nodeAID, nodeBID, memberID, otherUserID := setupMemberExitGateFixture(t, "w3h1r-meta")
	ctx := t.Context()

	postResp := mustJSON(t, member, "POST", "/api/v1/me/exits", map[string]any{
		"kind": "socks5", "remark": "meta-exit-initial", "address": "198.51.100.70", "port": 1080,
	}, 200)
	exitID := int(postResp["id"].(float64))
	seedExitProbes(t, s, exitID, gidA, gidB, "198.51.100.71", "198.51.100.72", "198.51.100.73")

	s.Store.Ent.Chain.Create().
		SetUserID(memberID).SetName("chain-meta-a").SetEntryNodeID(nodeAID).SetExitID(exitID).SetEnabled(true).SaveX(ctx)
	s.Store.Ent.Chain.Create().
		SetUserID(otherUserID).SetName("chain-meta-b").SetEntryNodeID(nodeBID).SetExitID(exitID).SetEnabled(true).SaveX(ctx)

	// 元数据-only PATCH（未修改连接参数，走 exits.go:766-784 早返回路径）。
	memberPatch := mustJSON(t, member, "PATCH", "/api/v1/me/exits/"+itoa(exitID), map[string]any{
		"remark": "meta-exit-updated",
	}, 200)
	apps, ok := memberPatch["applications"].([]any)
	if !ok || len(apps) != 0 {
		t.Fatalf("member metadata-only PATCH must return empty applications slice, got %#v", memberPatch["applications"])
	}
	assertNoJSONKey(t, "member metadata-only PATCH", memberPatch, "gate_id")
	rawBytes, err := json.Marshal(memberPatch)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(rawBytes)
	for _, tok := range []string{"AUTH-GATE-ALPHA", "SECRET-GATE-BRAVO", "203.0.113.10", "203.0.113.99", "198.51.100.72"} {
		if strings.Contains(raw, tok) {
			t.Fatalf("member metadata-only PATCH leaked %q: %s", tok, raw)
		}
	}
	var memberSawA bool
	for _, pr := range memberPatch["probes"].([]any) {
		p := pr.(map[string]any)
		if p["location"] == "gate" {
			if p["exit_ip"] != "198.51.100.71" || p["probe_source_gate_name"] != memberEntryGateLabel {
				t.Fatalf("member metadata-only PATCH unexpected gate probe: %+v", p)
			}
			memberSawA = true
		}
	}
	if !memberSawA {
		t.Fatalf("member metadata-only PATCH missing authorized gate A probe: %+v", memberPatch["probes"])
	}

	// 管理员同路径元数据-only PATCH 保留顶层 gate_id 与两台 VPS 的真实信息。
	adminPatch := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(exitID), map[string]any{
		"remark": "admin-meta-updated",
	}, 200)
	adminApps, ok := adminPatch["applications"].([]any)
	if !ok || len(adminApps) != 0 {
		t.Fatalf("admin metadata-only PATCH must return empty applications slice, got %#v", adminPatch["applications"])
	}
	if _, hasTop := adminPatch["gate_id"]; !hasTop {
		t.Fatalf("admin metadata-only PATCH must retain top-level gate_id: %+v", adminPatch)
	}
	adminRawBytes, err := json.Marshal(adminPatch)
	if err != nil {
		t.Fatal(err)
	}
	adminRaw := string(adminRawBytes)
	for _, tok := range []string{"AUTH-GATE-ALPHA", "SECRET-GATE-BRAVO"} {
		if !strings.Contains(adminRaw, tok) {
			t.Fatalf("admin metadata-only PATCH must preserve %q: %s", tok, adminRaw)
		}
	}
	var sawA, sawB bool
	for _, pr := range adminPatch["probes"].([]any) {
		p := pr.(map[string]any)
		if p["location"] == "gate" {
			gid := int(p["gate_id"].(float64))
			if gid == gidA {
				sawA = true
			} else if gid == gidB {
				sawB = true
			}
		}
	}
	if !sawA || !sawB {
		t.Fatalf("admin metadata-only PATCH must preserve probes for gidA and gidB, got %+v", adminPatch["probes"])
	}
}

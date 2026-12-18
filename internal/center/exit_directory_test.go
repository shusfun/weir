package center

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

func TestExitCredentialsRequireExplicitAuditedAdminReveal(t *testing.T) {
	s, admin, g := setupGate(t)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "secret-owner@example.test", "allow_chain": true}, 200)
	uid := int(u["id"].(float64))
	user := login(t, s, "secret-owner@example.test", u["password"].(string))
	e, err := s.persistExit(t.Context(), s.Store.Ent, int(g.id), &uid, "", ExitSpec{Kind: "socks5", Address: "203.0.113.7", Port: 1080, Username: "account", Password: "fixture-private-password"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/admin/exits/" + itoa(e.ID)
	for _, check := range []struct {
		client *testClient
		path   string
	}{{admin, path}, {admin, "/api/v1/admin/exits"}, {user, "/api/v1/me/exits"}} {
		w := check.client.do("GET", check.path, nil, nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), "fixture-private-password") || strings.Contains(w.Body.String(), `"password":`) || !strings.Contains(w.Body.String(), `"has_password":true`) {
			t.Fatalf("unsafe view %d %s", w.Code, w.Body)
		}
	}
	mustJSON(t, user, "POST", path+"/credentials", map[string]any{"confirm": true}, 403)
	mustJSON(t, admin, "POST", path+"/credentials", map[string]any{}, 400)
	w := admin.do("POST", path+"/credentials", map[string]any{"confirm": true}, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "fixture-private-password") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body)
	}
	a := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("exit.credentials.reveal"), audit.TargetEQ(exitOwner(e.ID))).OnlyX(t.Context())
	if a.Detail["trace_id"] != w.Header().Get("X-Trace-Id") || a.Actor == uid {
		t.Fatal("missing correlated admin audit")
	}
	// A metadata-only patch must preserve encrypted credentials without revealing them.
	mustJSON(t, admin, "PATCH", path, map[string]any{"remark": "renamed"}, 200)
	saved, err := s.exitSpec(s.Store.Ent.Exit.GetX(t.Context(), e.ID))
	if err != nil || saved.Password != "fixture-private-password" || saved.Remark != "renamed" {
		t.Fatal("metadata patch lost credentials", err)
	}
	s.Store.Ent.Audit.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			return nil, errors.New("audit unavailable")
		})
	})
	w = admin.do("POST", path+"/credentials", map[string]any{"confirm": true}, nil)
	if w.Code != 503 || strings.Contains(w.Body.String(), "fixture-private-password") {
		t.Fatal("revealed without durable audit", w.Code, w.Body)
	}
}

func TestExitDirectoryGroupsDeploymentsWithoutMergingConflictingCredentials(t *testing.T) {
	parallelTest(t)
	s, _, g := setupGate(t)
	uid := 8
	items := []*ent.Exit{}
	views := []gin.H{}
	for i, spec := range []ExitSpec{
		{Kind: "socks5", Address: "proxy.example.test", Port: 1080, Username: "a", Password: "one"},
		{Kind: "socks5", Address: "PROXY.example.test", Port: 1080, Username: "a", Password: "one", Remark: "another deployment"},
		{Kind: "socks5", Address: "proxy.example.test", Port: 1080, Username: "a", Password: "two"},
		{Kind: "socks5", Address: "proxy.example.test", Port: 1080, Username: "a", Password: "one"},
		{Kind: "blackhole", Remark: "keep blocking controls"},
	} {
		var owner *int
		if i == 3 {
			owner = &uid
		}
		gid := int(g.id)
		if i > 0 {
			gid = s.Store.Ent.Gate.Create().SetName("another VPS").SetPublicKey("directory-gate-" + itoa(i)).SaveX(t.Context()).ID
		}
		e, err := s.persistExit(t.Context(), s.Store.Ent, gid, owner, "", spec, nil)
		if err != nil {
			t.Fatal(err)
		}
		v, err := s.exitResourceView(t.Context(), e)
		if err != nil {
			t.Fatal(err)
		}
		items, views = append(items, e), append(views, v)
	}
	groups, err := s.exitDirectory(t.Context(), items, views)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 4 || len(groups[0]["deployments"].([]gin.H)) != 2 || groups[0]["conflict"] != true || groups[1]["conflict"] != true || groups[2]["conflict"] != false || groups[3]["kind"] != "blackhole" {
		t.Fatalf("directory = %#v", groups)
	}
}

func TestExitsExcludeKindNodeAndActiveReferenceFiltering(t *testing.T) {
	parallelTest(t)
	s, admin, entry := setupGate(t)
	ctx := t.Context()
	backend := pairFakeGate(t, admin)
	if code, _ := backend.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "backend", Arch: "amd64"}); code != 200 {
		t.Fatalf("backend heartbeat = %d", code)
	}
	for _, gid := range []int{int(entry.id), int(backend.id)} {
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, contracts.CapabilityDocument{
			Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64",
			Tasks:          map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionChainProbe: 1},
			ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1, contracts.ConfigFirewall: 1},
		}); err != nil {
			t.Fatal(err)
		}
	}
	followGateApply(t, s, backend)
	probeStop, probeDone := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(probeStop); <-probeDone })
	go func() {
		defer close(probeDone)
		for {
			select {
			case <-probeStop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			code, body := entry.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{Protocol: contracts.AgentProtocol, ConfigRevision: 0, Resources: contracts.WorkerResources{Concurrency: 1}})
			if code == 409 {
				continue
			}
			var reply contracts.AgentPollReply
			if code != 200 || json.Unmarshal(body, &reply) != nil {
				return
			}
			for _, task := range reply.Tasks {
				_, _ = entry.call("POST", "/api/v1/agent/tasks/"+task.ID+"/result", contracts.TaskUpdate{
					Attempt:    task.Attempt,
					LeaseToken: task.LeaseToken,
					Result:     json.RawMessage(`{"latency_ms":1}`),
				})
			}
		}
	}()

	relayResp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(backend.id), "role": "relay", "name": "Relay-A"}, 200)
	relayID := int(relayResp["id"].(float64))
	entryResp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    int(entry.id),
		"preset":     "vless-reality",
		"name":       "Entry-A",
		"skip_probe": true,
		"exit":       map[string]any{"kind": "node", "node_id": relayID, "remark": "InitRelayRemark"},
	}, 200)
	entryNodeID := int(entryResp["id"].(float64))
	relayExitID := int(entryResp["exit_id"].(float64))

	// /admin/exits (without gate_id) must exclude kind == "node" from items and directory.
	exitsList := mustJSON(t, admin, "GET", "/api/v1/admin/exits", nil, 200)
	for _, raw := range exitsList["items"].([]any) {
		if raw.(map[string]any)["kind"] == "node" {
			t.Fatalf("kind=node leaked in /admin/exits items: %v", raw)
		}
	}
	for _, raw := range exitsList["directory"].([]any) {
		if raw.(map[string]any)["kind"] == "node" {
			t.Fatalf("kind=node leaked in /admin/exits directory: %v", raw)
		}
	}

	// ?gate_id=... must also exclude kind == "node", while direct /admin/exits/:eid and /routes resolve names cleanly.
	scoped := mustJSON(t, admin, "GET", "/api/v1/admin/exits?gate_id="+itoa(int(entry.id)), nil, 200)
	for _, raw := range scoped["items"].([]any) {
		if raw.(map[string]any)["kind"] == "node" {
			t.Fatalf("kind=node leaked in /admin/exits?gate_id=%d items: %v", entry.id, raw)
		}
	}
	directRelay := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(relayExitID), nil, 200)
	if int(directRelay["id"].(float64)) != relayExitID {
		t.Fatalf("direct lookup for kind=node exit failed: %v", directRelay)
	}

	// PATCH /admin/exits/:eid with remark only on kind=node returns 200.
	patched := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(relayExitID), map[string]any{"remark": "UpdatedRelayRemark"}, 200)
	if patched["remark"] != "UpdatedRelayRemark" {
		t.Fatalf("remark patch failed: %v", patched)
	}
	createdRoute := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(int(entry.id))+"/routes", map[string]any{
		"exit_id": relayExitID,
		"domain":  "example.com",
		"enabled": true,
	}, 200)
	routesList := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(int(entry.id))+"/routes", nil, 200)
	routeItems := routesList["items"].([]any)
	if len(routeItems) != 1 || routeItems[0].(map[string]any)["exit_name"] != "UpdatedRelayRemark" {
		t.Fatalf("expected route exit_name UpdatedRelayRemark, got %v", routeItems)
	}
	mustJSON(t, admin, "DELETE", "/api/v1/admin/gates/"+itoa(int(entry.id))+"/routes/"+itoa(int(createdRoute["id"].(float64))), nil, 204)

	// Active referencingGates / references include entry gate; disabling node or revoking gate filters it out.
	gates, err := s.referencingGates(ctx, relayExitID)
	if err != nil || len(gates) != 1 || gates[0] != int(entry.id) {
		t.Fatalf("expected referencingGates=[%d], got %v err=%v", entry.id, gates, err)
	}
	// Check uses[].online & probe_source_gate_name.
	if err := s.saveLocatedProbe(ctx, exitOwner(relayExitID), "gate", int(entry.id), &exitProbe{OK: true, Mode: "proxy", LatencyMS: 12}); err != nil {
		t.Fatal(err)
	}
	detail := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(relayExitID), nil, 200)
	uses := detail["uses"].([]any)
	if len(uses) != 1 || uses[0].(map[string]any)["online"] != true || uses[0].(map[string]any)["probe"].(map[string]any)["probe_source_gate_name"] == "" {
		t.Fatalf("exit usage view missing online or probe_source_gate_name: %v", uses)
	}

	// Disable entry node -> filtered out from referencingGates & references.
	s.Store.Ent.Node.UpdateOneID(entryNodeID).SetEnabled(false).ExecX(ctx)
	gatesAfterDisable, err := s.referencingGates(ctx, relayExitID)
	if err != nil || len(gatesAfterDisable) != 0 {
		t.Fatalf("disabled node not filtered from referencingGates: %v err=%v", gatesAfterDisable, err)
	}
	// Re-enable node, revoke gate -> filtered out.
	s.Store.Ent.Node.UpdateOneID(entryNodeID).SetEnabled(true).ExecX(ctx)
	s.Store.Ent.Gate.UpdateOneID(int(entry.id)).SetStatus(gate.StatusRevoked).ExecX(ctx)
	gatesAfterRevoke, err := s.referencingGates(ctx, relayExitID)
	if err != nil || len(gatesAfterRevoke) != 0 {
		t.Fatalf("revoked gate not filtered from referencingGates: %v err=%v", gatesAfterRevoke, err)
	}
	_ = node.FieldEnabled
}

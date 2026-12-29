package center

import (
	"context"
	"errors"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

func TestPutTypeExitNoDroppedGatesSkipsPrune(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	followProbeRevisions(t, s)
	gid := int(fg.id)
	ctx := t.Context()

	fg.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: true, Result: map[string]any{"latency_ms": 8, "exit_ip": "198.51.100.9"}}
		},
	})
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "NoDrop-1",
	}, 200)
	nid := int(n["id"].(float64))
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	actor := s.Store.Ent.User.GetX(ctx, adminID)
	pol := mustLoadPolicy(t, actor)
	pol.Groups = []contracts.ProxyGroup{
		{ID: 1, Name: "TestGroup", Kind: "select", Members: []string{"node:" + itoa(nid), "node:999999"}},
	}
	pm, err := policyMap(pol)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.User.UpdateOneID(adminID).SetProxyPolicy(pm).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	actor = s.Store.Ent.User.GetX(ctx, adminID)

	c, w := newSyncTypeExitCtx(ctx, "PUT", "/api/v1/proxy/types/vless-reality/exit", actor, "vless-reality", map[string]any{
		"revision": pol.Revision,
		"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
	})
	s.putTypeExitNow(c, true)
	if w.Code != 200 {
		t.Fatalf("putTypeExitNow status=%d body=%s, want 200", w.Code, w.Body.String())
	}

	after := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminID))
	if len(after.Groups) != 1 {
		t.Fatalf("expected group preserved, got %+v", after.Groups)
	}
	hasStale := false
	for _, m := range after.Groups[0].Members {
		if m == "node:999999" {
			hasStale = true
		}
	}
	if !hasStale {
		t.Fatalf("expected pruneUserGroupMembers not to run when bumpedDropped is empty, but stale member was removed: %+v", after.Groups[0].Members)
	}

	s.tasks.mu.Lock()
	_, hasFail := s.tasks.failing["proxy-group-prune"]
	_, hasHealthy := s.tasks.healthy["proxy-group-prune"]
	s.tasks.mu.Unlock()
	if hasFail || hasHealthy {
		t.Fatalf("expected proxy-group-prune task note untouched when bumpedDropped is empty (fail=%v healthy=%v)", hasFail, hasHealthy)
	}
}

func TestPutTypeExitDroppedGatePruneFailureNotesTask(t *testing.T) {
	parallelTest(t)
	s, admin, fg1 := setupGate(t)
	ctx := t.Context()
	fg2 := pairFakeGate(t, admin)
	if code, _ := fg2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg", Arch: "amd64"}); code != 200 {
		t.Fatalf("fg2 heartbeat = %d", code)
	}
	if err := s.Store.Ent.Gate.UpdateOneID(int(fg2.id)).SetPublicHost("203.0.113.2").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	followProbeRevisions(t, s)

	probeOK := map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: true, Result: map[string]any{"latency_ms": 11, "exit_ip": "198.51.100.9"}}
		},
	}
	fg1.serveActions(t, s, probeOK)
	fg2.serveActions(t, s, probeOK)

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg1.id), "preset": "vless-reality", "skip_probe": true, "name": "DropPrune-1",
	}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg2.id), "preset": "vless-reality", "skip_probe": true, "name": "DropPrune-2",
	}, 200)
	n1ID := int(n1["id"].(float64))
	n2ID := int(n2["id"].(float64))
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	actor := s.Store.Ent.User.GetX(ctx, adminID)
	pol := mustLoadPolicy(t, actor)

	// First PUT creates policy chains on both n1 (fg1) and n2 (fg2).
	c1, w1 := newSyncTypeExitCtx(ctx, "PUT", "/api/v1/proxy/types/vless-reality/exit", actor, "vless-reality", map[string]any{
		"revision": pol.Revision,
		"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
	})
	s.putTypeExitNow(c1, true)
	if w1.Code != 200 {
		t.Fatalf("initial putTypeExitNow status=%d body=%s, want 200", w1.Code, w1.Body.String())
	}

	// Seed a proxy group so pruneUserGroupMembers reaches liveLineRefs.
	actor = s.Store.Ent.User.GetX(ctx, adminID)
	pol = mustLoadPolicy(t, actor)
	pol.Groups = []contracts.ProxyGroup{
		{ID: 1, Name: "DropGroup", Kind: "select", Members: []string{"node:" + itoa(n1ID), "node:999999"}},
	}
	pm, err := policyMap(pol)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Ent.User.UpdateOneID(adminID).SetProxyPolicy(pm).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	// Disable n2 so the second PUT drops n2's chain and bumps fg2's revision.
	if err := s.Store.Ent.Node.UpdateOneID(n2ID).SetEnabled(false).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	var injected atomic.Bool
	boom := errors.New("prune liveLineRefs boom")
	s.Store.Ent.Node.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if strings.Contains(string(debug.Stack()), "liveLineRefs") {
				injected.Store(true)
				return nil, boom
			}
			return next.Query(ctx, q)
		})
	}))

	actor = s.Store.Ent.User.GetX(ctx, adminID)
	c2, w2 := newSyncTypeExitCtx(ctx, "PUT", "/api/v1/proxy/types/vless-reality/exit", actor, "vless-reality", map[string]any{
		"revision": pol.Revision,
		"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
	})
	s.putTypeExitNow(c2, true)
	if w2.Code != 200 {
		t.Fatalf("second putTypeExitNow status=%d body=%s, want 200", w2.Code, w2.Body.String())
	}
	if !injected.Load() {
		t.Fatalf("expected pruneUserGroupMembers to run and hit liveLineRefs when a gate was dropped")
	}

	s.tasks.mu.Lock()
	tf, ok := s.tasks.failing["proxy-group-prune"]
	s.tasks.mu.Unlock()
	if !ok {
		t.Fatalf("expected proxy-group-prune failure recorded in task notes")
	}
	if !strings.Contains(tf.msg, "prune liveLineRefs boom") {
		t.Fatalf("unexpected proxy-group-prune task note message: %q", tf.msg)
	}
}

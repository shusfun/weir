package center

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/packages/contracts"
)

func TestProxyViewGateGetErrorNotCachedAndReturned(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "GateErr-1",
	}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "GateErr-2",
	}, 200)

	var (
		mode      atomic.Int32 // 0=normal, 1=db error, 2=not found
		gateCalls atomic.Int32
	)
	boom := errors.New("gate get boom")
	s.hooks.faultHook = func(site string) error {
		if site != "proxyViewWithOrigin.gateGet" {
			return nil
		}
		switch mode.Load() {
		case 1:
			gateCalls.Add(1)
			return boom
		case 2:
			gateCalls.Add(1)
			return &ent.NotFoundError{}
		}
		return nil
	}

	// 1. Non-NotFound DB error must return 503 query_failed without writing nil into gates cache.
	mode.Store(1)
	if w := admin.do("GET", "/api/v1/proxy", nil, nil); w.Code != 503 || !strings.Contains(w.Body.String(), "query_failed") {
		t.Fatalf("GET /api/v1/proxy during Gate.Get failure = %d body=%s, want 503 query_failed", w.Code, w.Body.String())
	}
	// 2. After recovery, proxyViewWithOrigin succeeds with the real gate metadata (no nil cached).
	mode.Store(0)
	res := mustJSON(t, admin, "GET", "/api/v1/proxy", nil, 200)
	types, _ := res["types"].([]any)
	nodes, _ := types[0].(map[string]any)["nodes"].([]any)
	if len(nodes) == 0 || nodes[0].(map[string]any)["gate_id"] == nil {
		t.Fatalf("expected gate_id populated after recovery, got %v", nodes)
	}
	// 3. NotFound must keep existing semantics (200) and cache nil across nodes sharing the gate ID in the same request.
	gateCalls.Store(0)
	mode.Store(2)
	if w := admin.do("GET", "/api/v1/proxy", nil, nil); w.Code != 200 {
		t.Fatalf("GET /api/v1/proxy with NotFound gate = %d body=%s, want 200", w.Code, w.Body.String())
	}
	if gateCalls.Load() != 1 {
		t.Fatalf("expected Gate.Get to cache nil on NotFound within one request; calls=%d want 1", gateCalls.Load())
	}
}

func TestProxyViewMemberMissingExitErrorReturned(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	followProbeRevisions(t, s)
	gid := int(fg.id)
	ctx := t.Context()

	ex := s.Store.Ent.Exit.Create().SetGateID(gid).SetKind(entexit.KindFreedom).SetTag("direct-exit").SaveX(ctx)
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "MissingExit-1",
	}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "MissingExit-2",
	}, 200)
	n1ID := int(n1["id"].(float64))
	n2ID := int(n2["id"].(float64))
	s.Store.Ent.Node.UpdateOneID(n1ID).SetExitID(ex.ID).ExecX(ctx)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "missing-exit-member@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "missing-exit-member@example.test", u["password"].(string))
	member.router = admin.router

	// Add a policy chain on n2 only, so n1 enters the missing_exit branch as non-admin.
	chainExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).SetPolicyType("vless-reality").SetKind(entexit.KindSocks5).
		SetTag("policy-exit").SetAddress("198.51.100.10").SetPort(1080).SaveX(ctx)
	s.Store.Ent.Chain.Create().SetUserID(uid).SetEntryNodeID(n2ID).SetExitID(chainExit.ID).SetName("c2").SaveX(ctx)

	var inject atomic.Bool
	boom := errors.New("exit lookup boom")
	s.hooks.faultHook = func(site string) error {
		if site == "proxyViewWithOrigin.readerExit" && inject.Load() {
			return boom
		}
		return nil
	}

	inject.Store(true)
	if w := member.do("GET", "/api/v1/proxy", nil, nil); w.Code != 503 || !strings.Contains(w.Body.String(), "query_failed") {
		t.Fatalf("GET /api/v1/proxy during reader.exit failure = %d body=%s, want 503 query_failed", w.Code, w.Body.String())
	}
}

func TestChainExitViewNodeGetErrorReturned(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "ChainExit-1",
	}, 200)
	n1ID := int(n1["id"].(float64))
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	chainExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(adminID).SetPolicyType("vless-reality").SetKind(entexit.KindSocks5).
		SetTag("chain-exit-view").SetAddress("198.51.100.11").SetPort(1080).SaveX(ctx)
	s.Store.Ent.Chain.Create().SetUserID(adminID).SetEntryNodeID(n1ID).SetExitID(chainExit.ID).SetName("c1").SaveX(ctx)

	var inject atomic.Bool
	boom := errors.New("chain exit node get boom")
	s.hooks.faultHook = func(site string) error {
		if site == "chainExitView.nodeGet" && inject.Load() {
			return boom
		}
		return nil
	}

	inject.Store(true)
	if w := admin.do("GET", "/api/v1/proxy", nil, nil); w.Code != 503 || !strings.Contains(w.Body.String(), "query_failed") {
		t.Fatalf("GET /api/v1/proxy during chainExitView Node.Get failure = %d body=%s, want 503 query_failed", w.Code, w.Body.String())
	}
}

func TestPutTypeExitExistingExitGetErrorAborts(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	var probeCount atomic.Int32
	fg.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			probeCount.Add(1)
			return contracts.ActionResult{OK: true, Result: map[string]any{"latency_ms": 9, "exit_ip": "198.51.100.9"}}
		},
	})

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "PinCheck-1",
	}, 200)
	n1ID := int(n1["id"].(float64))
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	existingExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(adminID).SetPolicyType("vless-reality").SetKind(entexit.KindSocks5).
		SetTag("existing-pin-exit").SetAddress("198.51.100.12").SetPort(1080).SaveX(ctx)
	existingChain := s.Store.Ent.Chain.Create().SetUserID(adminID).SetEntryNodeID(n1ID).SetExitID(existingExit.ID).SetName("old").SaveX(ctx)

	revBefore := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminID)).Revision
	chainCountBefore := s.Store.Ent.Chain.Query().CountX(ctx)
	exitCountBefore := s.Store.Ent.Exit.Query().CountX(ctx)

	var inject atomic.Bool
	boom := errors.New("existing exit get boom")
	s.hooks.faultHook = func(site string) error {
		if site == "putTypeExitNow.existingExitGet" && inject.Load() {
			return boom
		}
		return nil
	}

	inject.Store(true)
	w := admin.do("PUT", "/api/v1/proxy/types/vless-reality/exit", map[string]any{
		"revision": revBefore,
		"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
	}, nil)
	code, body, _, _ := settleActionJob(t, admin, "PUT", "/api/v1/proxy/types/vless-reality/exit", w, true)
	if code != 503 || !strings.Contains(string(body), "query_failed") {
		t.Fatalf("PUT type exit during existing Exit.Get failure = %d body=%s, want 503 query_failed", code, string(body))
	}
	if probeCount.Load() != 0 {
		t.Fatalf("expected no probe after Exit.Get failure, got %d", probeCount.Load())
	}
	if revAfter := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminID)).Revision; revAfter != revBefore {
		t.Fatalf("policy revision mutated: before=%d after=%d", revBefore, revAfter)
	}
	if s.Store.Ent.Chain.Query().CountX(ctx) != chainCountBefore || s.Store.Ent.Exit.Query().CountX(ctx) != exitCountBefore {
		t.Fatalf("DB mutated on Exit.Get failure")
	}
	if got := s.Store.Ent.Chain.GetX(ctx, existingChain.ID); got.ExitID != existingExit.ID {
		t.Fatalf("existing chain exit_id changed: got=%d want=%d", got.ExitID, existingExit.ID)
	}
}

func TestPutTypeExitMemberNodeNameLookupErrorAborts(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	var probeCount atomic.Int32
	fg.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			probeCount.Add(1)
			return contracts.ActionResult{OK: true, Result: map[string]any{"latency_ms": 9, "exit_ip": "198.51.100.9"}}
		},
	})

	ex := s.Store.Ent.Exit.Create().SetGateID(gid).SetKind(entexit.KindFreedom).SetTag("member-node-exit").SaveX(ctx)
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "SECRET-GATE-NAME",
	}, 200)
	s.Store.Ent.Node.UpdateOneID(int(n1["id"].(float64))).SetExitID(ex.ID).ExecX(ctx)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "member-name-err@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "member-name-err@example.test", u["password"].(string))
	member.router = admin.router

	revBefore := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid)).Revision
	var inject atomic.Bool
	var releaseBarrier atomic.Pointer[chan struct{}]
	boom := errors.New("member exit lookup boom")
	s.hooks.faultHook = func(site string) error {
		if site == "putTypeExitNow.readerExit" && inject.Load() {
			if ch := releaseBarrier.Load(); ch != nil {
				<-*ch
			}
			return boom
		}
		return nil
	}

	t.Run("default_or_202", func(t *testing.T) {
		inject.Store(true)
		defer inject.Store(false)
		w := member.do("PUT", "/api/v1/proxy/types/vless-reality/exit", map[string]any{
			"revision": revBefore,
			"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
		}, nil)
		code, body, _, _ := settleActionJob(t, member, "PUT", "/api/v1/proxy/types/vless-reality/exit", w, true)
		if code != 503 || !strings.Contains(string(body), "query_failed") {
			t.Fatalf("PUT type exit during reader.exit failure = %d body=%s, want 503 query_failed", code, string(body))
		}
	})

	t.Run("forced_202_tracks_to_completion", func(t *testing.T) {
		prev := s.hooks.actionInline
		s.hooks.actionInline = time.Millisecond
		defer func() { s.hooks.actionInline = prev }()
		release := make(chan struct{})
		released := false
		defer func() {
			releaseBarrier.Store(nil)
			if !released {
				close(release)
			}
		}()
		releaseBarrier.Store(&release)
		inject.Store(true)
		defer inject.Store(false)
		w := member.do("PUT", "/api/v1/proxy/types/vless-reality/exit", map[string]any{
			"revision": revBefore,
			"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
		}, nil)
		if w.Code != 202 {
			t.Fatalf("expected initial 202 async response, got %d body=%s", w.Code, w.Body.String())
		}
		close(release)
		released = true
		code, body, _, settled := settleActionJob(t, member, "PUT", "/api/v1/proxy/types/vless-reality/exit", w, true)
		if !settled {
			t.Fatalf("expected settleActionJob to track async 202 job to completion, got settled=false code=%d body=%s", code, string(body))
		}
		if code != 503 || !strings.Contains(string(body), "query_failed") {
			t.Fatalf("forced 202 PUT type exit during reader.exit failure = %d body=%s, want 503 query_failed", code, string(body))
		}
	})

	if probeCount.Load() != 0 {
		t.Fatalf("expected no probe when memberNodeName lookup fails, got %d", probeCount.Load())
	}
	if revAfter := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid)).Revision; revAfter != revBefore {
		t.Fatalf("policy revision mutated: before=%d after=%d", revBefore, revAfter)
	}
}

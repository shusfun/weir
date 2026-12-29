package center

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/credential"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

func TestPutTypeExitDroppedChainNodeGetErrorRollsBack(t *testing.T) {
	parallelTest(t)
	s, admin, g1 := setupGate(t)
	followProbeRevisions(t, s)
	g2 := pairFakeGate(t, admin)
	g1ID, g2ID := int(g1.id), int(g2.id)
	ctx := t.Context()
	if code, _ := g2.sendHeartbeat(contracts.Heartbeat{NodeTestVersion: 3, Version: "test", Hostname: "sg", Arch: "amd64"}); code != 200 {
		t.Fatalf("g2 heartbeat = %d", code)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(g2ID), map[string]any{"public_host": "203.0.113.22"}, 200)
	for _, gid := range []int{g1ID, g2ID} {
		caps := contracts.CapabilityDocument{Protocol: contracts.AgentProtocol, Version: "test", Arch: "amd64", Tasks: map[string]int{contracts.TaskCoreInstall: contracts.TaskVersion, contracts.ActionChainProbe: 1}, ConfigFeatures: map[string]int{contracts.ConfigUoT: 1, contracts.ConfigOutboundBridges: 1}}
		if err := s.Store.Tasks.SetCapabilities(ctx, gid, caps); err != nil {
			t.Fatal(err)
		}
	}

	var probeFired atomic.Bool
	for _, fg := range []*fakeGate{g1, g2} {
		fg.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
			contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
				probeFired.Store(true)
				return contracts.ActionResult{OK: true, Result: map[string]any{"latency_ms": 9, "exit_ip": "198.51.100.9"}}
			},
		})
	}

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": g1ID, "preset": "vless-reality", "skip_probe": true, "name": "DropNode-1",
	}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": g2ID, "preset": "vless-reality", "skip_probe": true, "name": "DropNode-2",
	}, 200)
	n1ID, n2ID := int(n1["id"].(float64)), int(n2["id"].(float64))
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))

	// Seed existing policy chains on both n1 and n2 with a socks5 policy exit.
	oldExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(adminID).SetPolicyType("vless-reality").SetKind(entexit.KindSocks5).
		SetTag("old-type-exit").SetAddress("198.51.100.12").SetPort(1080).SaveX(ctx)
	c1 := s.Store.Ent.Chain.Create().SetUserID(adminID).SetEntryNodeID(n1ID).SetExitID(oldExit.ID).SetName("old-1").SaveX(ctx)
	c2 := s.Store.Ent.Chain.Create().SetUserID(adminID).SetEntryNodeID(n2ID).SetExitID(oldExit.ID).SetName("old-2").SaveX(ctx)
	cred1 := s.Store.Ent.Credential.Create().SetUserID(adminID).SetNodeID(n1ID).SetChainID(c1.ID).SetStatsKey("stats-drop-1").SaveX(ctx)

	revBefore := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminID)).Revision
	exitCountBefore := s.Store.Ent.Exit.Query().CountX(ctx)
	var txGateBumps atomic.Int32
	s.Store.Ent.Gate.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if probeFired.Load() && m.Op().Is(ent.OpUpdateOne) {
				if _, ok := m.Field("config_revision"); ok {
					txGateBumps.Add(1)
				}
			}
			return next.Mutate(ctx, m)
		})
	})

	// Switch type exit to kind=node pointing at n1, so c1 is dropped while c2 is updated.
	// Fail tx.Node.Get(n1ID) after the probe succeeds.
	boom := errors.New("dropped chain node get boom")
	s.hooks.faultHook = func(site string) error {
		if site == "dropPolicyChainsTx.nodeGet" && probeFired.Load() {
			return boom
		}
		return nil
	}

	// Invoke putTypeExitNow directly so jobCommit runs synchronously and returns the tx error status.
	rawBody, _ := json.Marshal(map[string]any{
		"revision": revBefore,
		"exit":     map[string]any{"kind": "node", "node_id": n1ID},
	})
	actor := s.Store.Ent.User.GetX(ctx, adminID)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PUT", "/api/v1/proxy/types/vless-reality/exit", strings.NewReader(string(rawBody))).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "type", Value: "vless-reality"}}
	c.Set("account", actor)
	c.Set("user_id", actor.ID)
	c.Set("role", string(actor.Role))
	s.putTypeExitNow(c, true)

	if w.Code != 500 || !strings.Contains(w.Body.String(), "save_failed") {
		t.Fatalf("putTypeExitNow during dropped chain tx.Node.Get failure = %d body=%s, want 500 save_failed", w.Code, w.Body.String())
	}

	// Verify full rollback: c1 intact, credential not revoked, c2 unchanged, no new Exit, revisions unchanged.
	if exists, err := s.Store.Ent.Chain.Query().Where(chain.IDEQ(c1.ID)).Exist(ctx); err != nil || !exists {
		t.Fatalf("dropped chain c1 exist check = (%v, %v), want (true, nil)", exists, err)
	}
	if got := s.Store.Ent.Chain.GetX(ctx, c2.ID); got.ExitID != oldExit.ID {
		t.Fatalf("chain c2 exit_id mutated: got=%d want=%d", got.ExitID, oldExit.ID)
	}
	if exists, err := s.Store.Ent.Credential.Query().Where(credential.IDEQ(cred1.ID)).Exist(ctx); err != nil || !exists {
		t.Fatalf("credential for c1 exist check = (%v, %v), want (true, nil)", exists, err)
	}
	if cnt := s.Store.Ent.Exit.Query().CountX(ctx); cnt != exitCountBefore {
		t.Fatalf("exit count mutated despite rollback: got=%d want=%d", cnt, exitCountBefore)
	}
	if txGateBumps.Load() != 0 {
		t.Fatalf("expected 0 gate mutations inside rolled-back tx, got %d", txGateBumps.Load())
	}
	if cnt := s.Store.Ent.Resource.Query().Where(resource.KindEQ(exitRevokeKind), resource.KeyEQ(exitRevokeKey(oldExit.ID, g1ID))).CountX(ctx); cnt != 0 {
		t.Fatalf("expected no exit revoke pending record after rollback, got %d", cnt)
	}
	if got := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminID)).Revision; got != revBefore {
		t.Fatalf("policy revision mutated: got=%d want=%d", got, revBefore)
	}
}

func TestSubImpactOriginErrorAndUnsetFail(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	u := s.Store.Ent.User.GetX(ctx, adminID)

	// Ensure no center-origin row exists and cache is cold.
	s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(originSettingKey)).ExecX(ctx)
	s.origin.Lock()
	s.origin.value, s.origin.loaded = "", false
	s.origin.Unlock()
	var inject atomic.Bool
	boom := errors.New("origin setting boom")
	s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if inject.Load() {
				return nil, boom
			}
			return next.Query(ctx, q)
		})
	}))
	inject.Store(true)
	_, err := s.previewSubscriptionImpact(ctx, true, []subCandidate{{User: cloneUserCopy(u)}})
	if err == nil || !strings.Contains(err.Error(), "origin_unavailable") || !strings.Contains(err.Error(), "无法确定中心访问地址") {
		t.Fatalf("expected origin_unavailable Chinese error when centerOriginChecked fails, got %v", err)
	}
	inject.Store(false)
	s.origin.Lock()
	s.origin.value, s.origin.loaded = "", false
	s.origin.Unlock()
	_, err = s.previewSubscriptionImpact(ctx, true, []subCandidate{{User: cloneUserCopy(u)}})
	if err == nil || !strings.Contains(err.Error(), "origin_unavailable") {
		t.Fatalf("expected origin_unavailable when origin unset, got %v", err)
	}
}

func TestSubImpactFallbackNodeQueryErrorReturned(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "FallbackNode-1",
	}, 200)
	nid := int(n["id"].(float64))
	// Clear kernel so agg.kernels stays empty and previewSubscriptionImpact enters the fallback Node query.
	s.Store.Ent.Node.UpdateOneID(nid).SetKernel("").ExecX(ctx)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "fallback-node-err@example.test", "all_nodes": false,
	}, 200)
	uid := int(u["id"].(float64))
	candUser := cloneUserCopy(s.Store.Ent.User.GetX(ctx, uid))
	candUser.AllNodes = true

	var inject atomic.Bool
	boom := errors.New("fallback node query boom")
	s.hooks.faultHook = func(site string) error {
		if site == "previewSubscriptionImpact.fallbackNodeQuery" && inject.Load() {
			return boom
		}
		return nil
	}

	inject.Store(true)
	_, err := s.previewSubscriptionImpact(withProtectedSiteOrigin(ctx, "https://center.example.test"), true, []subCandidate{{User: candUser}})
	if err == nil {
		t.Fatalf("expected error from fallback Node.Query failure, got nil")
	}
	if !errors.Is(err, boom) {
		t.Fatalf("expected wrapped boom error, got %v", err)
	}
}

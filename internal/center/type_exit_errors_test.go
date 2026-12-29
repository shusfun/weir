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
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

func newSyncTypeExitCtx(ctx context.Context, method, path string, actor *ent.User, typ string, body any) (*gin.Context, *httptest.ResponseRecorder) {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(string(raw))).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "type", Value: typ}}
	c.Set("account", actor)
	c.Set("user_id", actor.ID)
	c.Set("role", string(actor.Role))
	return c, w
}

func TestPutTypeExitUserGetErrorReturns503NoPanic(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	followProbeRevisions(t, s)
	gid := int(fg.id)
	ctx := t.Context()

	fg.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: true, Result: map[string]any{"latency_ms": 9, "exit_ip": "198.51.100.9"}}
		},
	})
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "PutUserGet-1",
	}, 200)
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	actor := s.Store.Ent.User.GetX(ctx, adminID)
	revBefore := mustLoadPolicy(t, actor).Revision

	var policySaved atomic.Bool
	s.Store.Ent.User.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			v, err := next.Mutate(ctx, m)
			if err == nil && m.Op().Is(ent.OpUpdateOne) {
				if _, ok := m.Field("proxy_policy"); ok {
					policySaved.Store(true)
				}
			}
			return v, err
		})
	})

	boom := errors.New("post-save user get boom")
	s.hooks.faultHook = func(site string) error {
		if site == "putTypeExitNow.postSaveUserGet" && policySaved.Load() {
			return boom
		}
		return nil
	}

	c, w := newSyncTypeExitCtx(ctx, "PUT", "/api/v1/proxy/types/vless-reality/exit", actor, "vless-reality", map[string]any{
		"revision": revBefore,
		"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
	})
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("putTypeExitNow panicked when User.Get failed: %v", r)
			}
		}()
		s.putTypeExitNow(c, true)
	}()

	if !policySaved.Load() {
		t.Fatalf("expected proxy_policy save before User.Get injection")
	}
	if w.Code != 503 || !strings.Contains(w.Body.String(), "query_failed") {
		t.Fatalf("putTypeExitNow during post-save User.Get failure = %d body=%s, want 503 query_failed", w.Code, w.Body.String())
	}
}

func TestDeleteTypeExitUserGatesErrorAborts(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "DelUserGates-1",
	}, 200)
	nid := int(n["id"].(float64))
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	actor := s.Store.Ent.User.GetX(ctx, adminID)

	ex := s.Store.Ent.Exit.Create().
		SetOwnerUserID(adminID).SetPolicyType("vless-reality").SetKind(entexit.KindSocks5).
		SetTag("del-ug-exit").SetAddress("198.51.100.12").SetPort(1080).SaveX(ctx)
	ch := s.Store.Ent.Chain.Create().SetUserID(adminID).SetEntryNodeID(nid).SetExitID(ex.ID).SetName("del-ug").SaveX(ctx)

	revBefore := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminID)).Revision
	gateRevBefore := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision

	var inject atomic.Bool
	boom := errors.New("userGates credential query boom")
	s.hooks.faultHook = func(site string) error {
		if site == "userGates.credentialQuery" && inject.Load() {
			return boom
		}
		return nil
	}

	inject.Store(true)
	c, w := newSyncTypeExitCtx(ctx, "DELETE", "/api/v1/proxy/types/vless-reality/exit", actor, "vless-reality", map[string]any{
		"revision": revBefore,
	})
	s.deleteTypeExitNow(c, true)

	if w.Code != 503 || !strings.Contains(w.Body.String(), "query_failed") {
		t.Fatalf("deleteTypeExitNow during userGates failure = %d body=%s, want 503 query_failed", w.Code, w.Body.String())
	}
	if exists, err := s.Store.Ent.Chain.Query().Where(chain.IDEQ(ch.ID)).Exist(ctx); err != nil || !exists {
		t.Fatalf("chain %d exist check = (%v, %v), want (true, nil)", ch.ID, exists, err)
	}
	if got := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision; got != gateRevBefore {
		t.Fatalf("gate ConfigRevision mutated: got=%d want=%d", got, gateRevBefore)
	}
	if got := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminID)).Revision; got != revBefore {
		t.Fatalf("policy revision mutated: got=%d want=%d", got, revBefore)
	}
}

func TestDeleteTypeExitNodeGetErrorRollsBack(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "DelNodeGet-1",
	}, 200)
	nid := int(n["id"].(float64))
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	actor := s.Store.Ent.User.GetX(ctx, adminID)

	ex := s.Store.Ent.Exit.Create().
		SetOwnerUserID(adminID).SetPolicyType("vless-reality").SetKind(entexit.KindSocks5).
		SetTag("del-ng-exit").SetAddress("198.51.100.13").SetPort(1080).SaveX(ctx)
	ch := s.Store.Ent.Chain.Create().SetUserID(adminID).SetEntryNodeID(nid).SetExitID(ex.ID).SetName("del-ng").SaveX(ctx)
	cred := s.Store.Ent.Credential.Create().SetUserID(adminID).SetNodeID(nid).SetChainID(ch.ID).SetStatsKey("stats-del-ng").SaveX(ctx)

	revBefore := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminID)).Revision
	gateRevBefore := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision

	var inject atomic.Bool
	boom := errors.New("delete tx node get boom")
	s.hooks.faultHook = func(site string) error {
		if site == "dropPolicyChainsTx.nodeGet" && inject.Load() {
			return boom
		}
		return nil
	}

	inject.Store(true)
	c, w := newSyncTypeExitCtx(ctx, "DELETE", "/api/v1/proxy/types/vless-reality/exit", actor, "vless-reality", map[string]any{
		"revision": revBefore,
	})
	s.deleteTypeExitNow(c, true)

	if w.Code != 500 || !strings.Contains(w.Body.String(), "delete_failed") {
		t.Fatalf("deleteTypeExitNow during tx.Node.Get failure = %d body=%s, want 500 delete_failed", w.Code, w.Body.String())
	}
	if exists, err := s.Store.Ent.Chain.Query().Where(chain.IDEQ(ch.ID)).Exist(ctx); err != nil || !exists {
		t.Fatalf("chain %d exist check = (%v, %v), want (true, nil)", ch.ID, exists, err)
	}
	if exists, err := s.Store.Ent.Credential.Query().Where(credential.IDEQ(cred.ID)).Exist(ctx); err != nil || !exists {
		t.Fatalf("credential %d exist check = (%v, %v), want (true, nil)", cred.ID, exists, err)
	}
	if got := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision; got != gateRevBefore {
		t.Fatalf("gate ConfigRevision mutated: got=%d want=%d", got, gateRevBefore)
	}
	if cnt := s.Store.Ent.Resource.Query().Where(resource.KindEQ(exitRevokeKind), resource.KeyEQ(exitRevokeKey(ex.ID, gid))).CountX(ctx); cnt != 0 {
		t.Fatalf("expected no exit revoke pending record after rollback, got %d", cnt)
	}
	if got := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminID)).Revision; got != revBefore {
		t.Fatalf("policy revision mutated: got=%d want=%d", got, revBefore)
	}
}

func TestNodeCatalogMemberExitLookupErrorReturned(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	ex := s.Store.Ent.Exit.Create().SetGateID(gid).SetKind(entexit.KindFreedom).SetTag("catalog-exit").SaveX(ctx)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "CatalogExit-1",
	}, 200)
	s.Store.Ent.Node.UpdateOneID(int(n["id"].(float64))).SetExitID(ex.ID).ExecX(ctx)

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "catalog-member-err@example.test", "all_nodes": true,
	}, 200)
	u := s.Store.Ent.User.GetX(ctx, int(uResp["id"].(float64)))

	var mode atomic.Int32 // 1=db error, 2=not found
	boom := errors.New("catalog reader exit boom")
	s.hooks.faultHook = func(site string) error {
		if site == "nodeCatalogFor.readerExit" {
			switch mode.Load() {
			case 1:
				return boom
			case 2:
				return &ent.NotFoundError{}
			}
		}
		return nil
	}

	mode.Store(1)
	if _, err := s.nodeCatalog(ctx, u, false); !errors.Is(err, boom) {
		t.Fatalf("nodeCatalog during reader.exit failure = %v, want %v", err, boom)
	}
	mode.Store(2)
	if items, err := s.nodeCatalog(ctx, u, false); err != nil || len(items) == 0 {
		t.Fatalf("nodeCatalog during reader.exit NotFound = (%d items, %v), want items and nil err", len(items), err)
	}
}

func TestSelectSubscriptionEntriesChainGetErrorReturned(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	gid := int(fg.id)
	ctx := t.Context()

	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "SubNamesChain-1",
	}, 200)
	nid := int(n["id"].(float64))

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "subnames-chain-err@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(uResp["id"].(float64))
	u := s.Store.Ent.User.GetX(ctx, uid)
	l := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).FirstX(ctx)

	ex := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).SetPolicyType("vless-reality").SetKind(entexit.KindSocks5).
		SetTag("sn-chain-exit").SetAddress("198.51.100.14").SetPort(1080).SaveX(ctx)
	ch := s.Store.Ent.Chain.Create().SetUserID(uid).SetEntryNodeID(nid).SetExitID(ex.ID).SetName("sn-ch").SaveX(ctx)
	s.Store.Ent.Credential.Create().SetUserID(uid).SetLinkID(l.ID).SetNodeID(nid).SetChainID(ch.ID).SetStatsKey("stats-sn-ch").SaveX(ctx)

	var mode atomic.Int32 // 1=db error, 2=not found
	boom := errors.New("sub_names chain get boom")
	s.hooks.faultHook = func(site string) error {
		if site == "selectSubscriptionEntriesFor.chainGet" {
			switch mode.Load() {
			case 1:
				return boom
			case 2:
				return &ent.NotFoundError{}
			}
		}
		return nil
	}

	mode.Store(1)
	if _, _, err := s.selectSubscriptionEntriesWithBucket(ctx, u, l); !errors.Is(err, boom) {
		t.Fatalf("selectSubscriptionEntriesWithBucket during Chain.Get failure = %v, want %v", err, boom)
	}
	mode.Store(2)
	if _, _, err := s.selectSubscriptionEntriesWithBucket(ctx, u, l); err != nil {
		t.Fatalf("selectSubscriptionEntriesWithBucket during Chain.Get NotFound = %v, want nil", err)
	}
}

func TestFailPreviewImpactMapsErrors(t *testing.T) {
	parallelTest(t)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/admin/scenario/apply?dry_run=1", nil)
	failPreviewImpact(c, errors.Join(errPreviewOriginUnavailable, errors.New("setting down")))
	if w.Code != 503 || !strings.Contains(w.Body.String(), "origin_unavailable") {
		t.Fatalf("failPreviewImpact(origin unavailable) = %d body=%s, want 503 origin_unavailable", w.Code, w.Body.String())
	}

	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest("POST", "/api/v1/admin/scenario/apply?dry_run=1", nil)
	failPreviewImpact(c2, errors.New("preview boom"))
	if w2.Code != 500 || !strings.Contains(w2.Body.String(), "preview_failed") {
		t.Fatalf("failPreviewImpact(generic error) = %d body=%s, want 500 preview_failed", w2.Code, w2.Body.String())
	}
}

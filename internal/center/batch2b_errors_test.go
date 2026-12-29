package center

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/link"
)

func TestBatch2BRemainingErrorPaths(t *testing.T) {
	t.Run("select_subscription_entries_node_gate_chain_db_errors", func(t *testing.T) {
		parallelTest(t)
		s, admin, fg := setupGate(t)
		gid := int(fg.id)
		ctx := t.Context()

		n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
			"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "B2B-SubErr-1",
		}, 200)
		nid := int(n["id"].(float64))

		uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
			"email": "b2b-suberr@example.test", "all_nodes": true, "allow_chain": true,
		}, 200)
		uid := int(uResp["id"].(float64))
		u := s.Store.Ent.User.GetX(ctx, uid)
		l := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).FirstX(ctx)

		ex := s.Store.Ent.Exit.Create().
			SetOwnerUserID(uid).SetPolicyType("vless-reality").SetKind(entexit.KindSocks5).
			SetTag("b2b-sub-exit").SetAddress("198.51.100.30").SetPort(1080).SaveX(ctx)
		ch := s.Store.Ent.Chain.Create().SetUserID(uid).SetEntryNodeID(nid).SetExitID(ex.ID).SetName("b2b-ch").SaveX(ctx)
		s.Store.Ent.Credential.Create().SetUserID(uid).SetLinkID(l.ID).SetNodeID(nid).SetChainID(ch.ID).SetStatsKey("stats-b2b-sub").SaveX(ctx)

		boom := errors.New("b2b sub_names db boom")
		var failNode, failGate, failChain atomic.Bool
		s.Store.Ent.Node.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if failNode.Load() {
					return nil, boom
				}
				return next.Query(ctx, q)
			})
		}))
		s.Store.Ent.Gate.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if failGate.Load() {
					return nil, boom
				}
				return next.Query(ctx, q)
			})
		}))
		s.Store.Ent.Chain.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if failChain.Load() {
					return nil, boom
				}
				return next.Query(ctx, q)
			})
		}))

		failNode.Store(true)
		if _, _, err := s.selectSubscriptionEntriesWithBucket(ctx, u, l); !errors.Is(err, boom) {
			t.Fatalf("Node.Get DB error = %v, want %v", err, boom)
		}
		failNode.Store(false)

		failGate.Store(true)
		if _, _, err := s.selectSubscriptionEntriesWithBucket(ctx, u, l); !errors.Is(err, boom) {
			t.Fatalf("Gate.Get DB error = %v, want %v", err, boom)
		}
		failGate.Store(false)

		failChain.Store(true)
		if _, _, err := s.selectSubscriptionEntriesWithBucket(ctx, u, l); !errors.Is(err, boom) {
			t.Fatalf("Chain.Get DB error = %v, want %v", err, boom)
		}
		failChain.Store(false)
	})

	t.Run("exit_policy_notfound_and_db_error_propagate", func(t *testing.T) {
		parallelTest(t)
		s, admin, fg := setupGate(t)
		gid := int(fg.id)
		ctx := t.Context()

		n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
			"gate_id": gid, "preset": "vless-reality", "skip_probe": true, "name": "B2B-ExitPol-1",
		}, 200)
		nid := int(n["id"].(float64))
		nodeRow := s.Store.Ent.Node.GetX(ctx, nid)

		uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
			"email": "b2b-exitpol@example.test", "all_nodes": false, "allow_chain": true, "unlimited": true, "node_ids": []int{nid},
		}, 200)
		uid := int(uResp["id"].(float64))
		u := s.Store.Ent.User.GetX(ctx, uid)
		l := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).FirstX(ctx)
		s.Store.Ent.Link.UpdateOneID(l.ID).SetAllNodes(false).SetNodeIds([]int{nid}).ExecX(ctx)
		l = s.Store.Ent.Link.GetX(ctx, l.ID)

		ex := s.Store.Ent.Exit.Create().
			SetOwnerUserID(uid).SetPolicyType("vless-reality").SetKind(entexit.KindSocks5).
			SetTag("b2b-ep-exit").SetAddress("198.51.100.31").SetPort(1080).SaveX(ctx)
		ch := s.Store.Ent.Chain.Create().SetUserID(uid).SetEntryNodeID(nid).SetExitID(ex.ID).SetName("b2b-ep-ch").SaveX(ctx)
		sampleCred := s.Store.Ent.Credential.Create().SetUserID(uid).SetLinkID(l.ID).SetNodeID(nid).SetChainID(ch.ID).SetStatsKey("b2b-ep-cred").SaveX(ctx)

		if pol, err := s.exitPolicy(ctx, 9999999); err != nil || pol != "" {
			t.Fatalf("exitPolicy(missing) = (%q, %v), want (\"\", nil)", pol, err)
		}

		boom := errors.New("b2b exit policy boom")
		var failExit atomic.Bool
		s.Store.Ent.Exit.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if failExit.Load() {
					return nil, boom
				}
				return next.Query(ctx, q)
			})
		}))

		failExit.Store(true)
		if _, err := s.exitPolicy(ctx, ex.ID); !errors.Is(err, boom) {
			t.Fatalf("exitPolicy DB error = %v, want %v", err, boom)
		}
		if _, _, err := s.selectSubscriptionEntriesWithBucket(ctx, u, l); !errors.Is(err, boom) {
			t.Fatalf("selectSubscriptionEntriesWithBucket exitPolicy DB error = %v, want %v", err, boom)
		}
		if _, err := s.inferSyncRevokeReason(
			ctx,
			u,
			sampleCred,
			map[int]*ent.Link{l.ID: l},
			map[int]*ent.Chain{ch.ID: ch},
			map[int]*ent.Node{nid: nodeRow},
			nil,
			time.Now().UTC(),
		); !errors.Is(err, boom) {
			t.Fatalf("inferSyncRevokeReason DB error = %v, want %v", err, boom)
		}
		failExit.Store(false)
	})

	t.Run("load_gate_exit_notfound_db_error_and_corrupt_json", func(t *testing.T) {
		parallelTest(t)
		s, _, fg := setupGate(t)
		gid := int(fg.id)
		ctx := t.Context()

		ex := s.Store.Ent.Exit.Create().
			SetGateID(gid).SetKind(entexit.KindSource).SetTag("b2b-source-exit").SaveX(ctx)

		if _, ok, err := s.loadGateExit(ctx, ex.ID, gid); err != nil || ok {
			t.Fatalf("loadGateExit(missing binding) = (ok=%v, err=%v), want (false, nil)", ok, err)
		}

		s.Store.Ent.ExitBinding.Create().
			SetExitID(ex.ID).
			SetGateID(gid).
			SetKind(exitbinding.KindSource).
			SetStatus(exitbinding.StatusApplied).
			SetResolved([]byte("123")).
			SaveX(ctx)

		if _, ok, err := s.loadGateExit(ctx, ex.ID, gid); err == nil || ok {
			t.Fatalf("loadGateExit(corrupt json) = (ok=%v, err=%v), want (false, error)", ok, err)
		}
		if err := s.liveNodeViewReader(ctx).attachMatchingProbe(gin.H{}, ex.ID, gid); err == nil {
			t.Fatal("attachMatchingProbe(corrupt json) = nil, want error")
		}

		boom := errors.New("b2b exitbinding db boom")
		var failBinding atomic.Bool
		s.Store.Ent.ExitBinding.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				if failBinding.Load() {
					return nil, boom
				}
				return next.Query(ctx, q)
			})
		}))
		failBinding.Store(true)
		if _, ok, err := s.loadGateExit(ctx, ex.ID, gid); !errors.Is(err, boom) || ok {
			t.Fatalf("loadGateExit(db error) = (ok=%v, err=%v), want (false, %v)", ok, err, boom)
		}
		failBinding.Store(false)
	})

	t.Run("record_pull_db_error_warns_without_blocking", func(t *testing.T) {
		s, admin := newInstalledServer(t)
		ctx := t.Context()
		uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
			"email": "b2b-pull@example.test",
		}, 200)
		uid := int(uResp["id"].(float64))
		l := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).FirstX(ctx)

		boom := errors.New("b2b subpull insert boom")
		s.Store.Ent.SubPull.Use(func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
				return nil, boom
			})
		})

		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))) // 改全局 logger，不能并行
		defer slog.SetDefault(prev)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/sub/test", nil).WithContext(ctx)
		s.recordPull(c, l, "clash", "ok", 60)

		logged := buf.String()
		if !strings.Contains(logged, "sub pull record failed") || !strings.Contains(logged, boom.Error()) {
			t.Fatalf("expected warn log containing error, got: %q", logged)
		}
	})

	t.Run("cf_edge_invalid_peer_type_no_panic", func(t *testing.T) {
		parallelTest(t)
		restoreGlobalCFRanges(t)
		s, _ := newInstalledServer(t)
		s.cfEdgeHostsFn = func(context.Context) ([]string, error) {
			return []string{"edge.example.test"}, nil
		}
		s.invalidateCFEdge()
		runMiddleware := func(remoteAddr string) (*httptest.ResponseRecorder, *gin.Context, any) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("GET", "https://edge.example.test/api/v1/me", nil)
			c.Request.Host = "edge.example.test"
			c.Request.RemoteAddr = remoteAddr
			c.Set("edge_peer", "not-a-netip-addr")
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				s.cfEdgeOriginMiddleware(c)
			}()
			return w, c, recovered
		}

		// 回环来源：无效 edge_peer 不 panic，退回 RemoteAddr 判定并放行（非 403、未 abort、无 edge_blocked）。
		w, c, panicked := runMiddleware("127.0.0.1:12345")
		if panicked != nil {
			t.Fatalf("cfEdgeOriginMiddleware panicked on invalid edge_peer (loopback): %v", panicked)
		}
		if w.Code == 403 || c.IsAborted() {
			t.Fatalf("loopback fallback should allow after invalid edge_peer type assertion, got code=%d aborted=%v body=%s", w.Code, c.IsAborted(), w.Body.String())
		}
		if blocked, exists := c.Get("edge_blocked"); exists {
			t.Fatalf("loopback fallback unexpectedly set edge_blocked=%v", blocked)
		}

		// 非回环非 CF 来源：标记 gate 目录已加载后，无效 edge_peer 不 panic，退回 RemoteAddr 并拦截为 403 edge_origin_forbidden。
		s.cfEdge.mu.Lock()
		s.cfEdge.gateLoaded = true
		s.cfEdge.gateDir = &gateIPDirectory{}
		s.cfEdge.gateAt = time.Now()
		s.cfEdge.mu.Unlock()
		wBlocked, cBlocked, panickedBlocked := runMiddleware("198.51.100.10:12345")
		if panickedBlocked != nil {
			t.Fatalf("cfEdgeOriginMiddleware panicked on invalid edge_peer (non-loopback): %v", panickedBlocked)
		}
		if wBlocked.Code != http.StatusForbidden || !cBlocked.IsAborted() || !strings.Contains(wBlocked.Body.String(), "edge_origin_forbidden") {
			t.Fatalf("non-loopback fallback should reject with 403 edge_origin_forbidden, got code=%d aborted=%v body=%s", wBlocked.Code, cBlocked.IsAborted(), wBlocked.Body.String())
		}
		if blocked := cBlocked.GetString("edge_blocked"); blocked != "origin_forbidden" {
			t.Fatalf("expected edge_blocked=origin_forbidden, got %q", blocked)
		}

		if !allLoopbackForwarded("127.0.0.1, ::1") {
			t.Fatal("allLoopbackForwarded rejected valid loopback chain")
		}
		if allLoopbackForwarded("127.0.0.1, 203.0.113.10") {
			t.Fatal("allLoopbackForwarded accepted non-loopback address")
		}
	})
}

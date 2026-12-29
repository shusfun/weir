package center

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/packages/contracts"
)

type failingSubSnapshotLocker struct {
	store.Locker
	fail    atomic.Bool
	release atomic.Pointer[chan struct{}]
}

func (l *failingSubSnapshotLocker) Do(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	if l.fail.Load() && strings.HasPrefix(name, "sub-snapshot:") {
		if ch := l.release.Load(); ch != nil {
			select {
			case <-*ch:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return errors.New("injected sub-snapshot lock failure")
	}
	return l.Locker.Do(ctx, name, fn)
}

func TestClearSubOverrideErrorsNotIgnored(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no go files found in internal/center")
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", name, parseErr)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for i, lhs := range assign.Lhs {
				ident, ok := lhs.(*ast.Ident)
				if !ok || ident.Name != "_" || i >= len(assign.Rhs) {
					continue
				}
				call, ok := assign.Rhs[i].(*ast.CallExpr)
				if !ok {
					continue
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "clearSubOverride" {
					continue
				}
				t.Errorf("%s: clearSubOverride return value discarded with _", fset.Position(call.Pos()))
			}
			return true
		})
	}
}

func TestClearSubOverrideWritePathsFailOnError(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	// 本用例只验证 clearSubOverride 失败传播；与同包其他 custom 规则单测一致，不依赖宿主内核二进制或联网 GeoIP。
	s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) {
		return "checker", "cso-test", nil
	}
	s.hooks.subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) {
		return nil, nil
	}
	ctx := t.Context()

	locker := &failingSubSnapshotLocker{Locker: s.Store.Lock}
	s.Store.Lock = locker

	n1Resp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(g.id), "preset": "ss2022", "name": "cso-node-1", "skip_probe": true,
	}, 200)
	n2Resp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(g.id), "preset": "vless-reality", "name": "cso-node-2", "skip_probe": true,
	}, 200)
	node1ID := int(n1Resp["id"].(float64))
	node2ID := int(n2Resp["id"].(float64))

	uResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "cso-user@example.test", "password": "Passw0rd-cso1", "node_ids": []int{node1ID},
	}, 200)
	uid := int(uResp["id"].(float64))
	tok := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).OnlyX(ctx).Token
	userClient := login(t, s, "cso-user@example.test", "Passw0rd-cso1")

	// 拉一次订阅生成快照，再设为覆盖；随后注入 sub-snapshot 锁失败。
	if w := userClient.do("GET", "/sub/"+tok+"?target=weir", nil, nil); w.Code != 200 {
		t.Fatalf("seed pull failed: %d %s", w.Code, w.Body.String())
	}
	adminID := s.Store.Ent.User.Query().FirstX(ctx).ID
	snapRow := s.Store.Ent.SubSnapshot.Query().FirstX(ctx)
	if err := s.restoreSubSnapshot(ctx, adminID, uid, snapRow.ID); err != nil {
		t.Fatalf("restore snapshot failed: %v", err)
	}

	assertClearErr := func(t *testing.T, code int, body []byte) {
		t.Helper()
		if code != 500 {
			t.Fatalf("status = %d, want 500; body = %s", code, string(body))
		}
		var resp struct {
			Error struct {
				Code   string `json:"code"`
				Detail string `json:"detail"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("decode error body %q: %v", string(body), err)
		}
		if resp.Error.Code != "sub_override_clear_failed" {
			t.Fatalf("error.code = %q, want sub_override_clear_failed; body = %s", resp.Error.Code, string(body))
		}
		if resp.Error.Detail == "" {
			t.Fatalf("error.detail is empty; body = %s", string(body))
		}
	}

	t.Run("auth_nodes", func(t *testing.T) {
		locker.fail.Store(true)
		defer locker.fail.Store(false)
		path := "/api/v1/admin/nodes/" + itoa(node2ID) + "/authorized-users"
		w := admin.do("PUT", path, map[string]any{
			"user_ids": []int{uid},
		}, nil)
		code, body, _, _ := settleActionJob(t, admin, "PUT", path, w, true)
		assertClearErr(t, code, body)
	})

	t.Run("custom_entries", func(t *testing.T) {
		view := mustJSON(t, userClient, "GET", "/api/v1/proxy", nil, 200)
		rev := int(view["policy"].(map[string]any)["revision"].(float64))
		locker.fail.Store(true)
		defer locker.fail.Store(false)
		w := userClient.do("PUT", "/api/v1/proxy/custom", map[string]any{
			"revision": rev,
			"entries": []contracts.CustomEntry{
				{ID: "e1", Kind: "domain_suffix", Value: "example.com", Target: "proxy", Enabled: true},
			},
		}, nil)
		code, body, _, _ := settleActionJob(t, userClient, "PUT", "/api/v1/proxy/custom", w, true)
		assertClearErr(t, code, body)
	})

	t.Run("users_update", func(t *testing.T) {
		locker.fail.Store(true)
		defer locker.fail.Store(false)
		path := "/api/v1/admin/users/" + itoa(uid)
		w := admin.do("PATCH", path, map[string]any{
			"name": "renamed-cso",
		}, nil)
		code, body, _, _ := settleActionJob(t, admin, "PATCH", path, w, true)
		assertClearErr(t, code, body)
	})

	t.Run("node_catalog_grants", func(t *testing.T) {
		cat := mustJSON(t, admin, "GET", "/api/v1/admin/users/"+itoa(uid)+"/node-catalog", nil, 200)
		rev := cat["revision"].(string)
		locker.fail.Store(true)
		defer locker.fail.Store(false)
		path := "/api/v1/admin/users/" + itoa(uid) + "/node-catalog/grants"
		w := admin.do("PUT", path, map[string]any{
			"revision": rev,
			"refs":     []string{"node:" + itoa(node1ID)},
		}, nil)
		code, body, _, _ := settleActionJob(t, admin, "PUT", path, w, true)
		assertClearErr(t, code, body)
	})

	t.Run("proxy_update", func(t *testing.T) {
		view := mustJSON(t, userClient, "GET", "/api/v1/proxy", nil, 200)
		rev := int(view["policy"].(map[string]any)["revision"].(float64))
		locker.fail.Store(true)
		defer locker.fail.Store(false)
		w := userClient.do("PUT", "/api/v1/proxy", map[string]any{
			"revision": rev,
			"auto":     map[string]any{"refresh_minutes": 60},
		}, nil)
		code, body, _, _ := settleActionJob(t, userClient, "PUT", "/api/v1/proxy", w, true)
		assertClearErr(t, code, body)
	})

	t.Run("proxy_groups", func(t *testing.T) {
		view := mustJSON(t, userClient, "GET", "/api/v1/proxy", nil, 200)
		rev := int(view["policy"].(map[string]any)["revision"].(float64))
		locker.fail.Store(true)
		defer locker.fail.Store(false)
		w := userClient.do("POST", "/api/v1/proxy/groups", map[string]any{
			"revision": rev,
			"name":     "测试分组",
			"kind":     "select",
			"members":  []string{"node:" + itoa(node1ID)},
		}, nil)
		code, body, _, _ := settleActionJob(t, userClient, "POST", "/api/v1/proxy/groups", w, true)
		assertClearErr(t, code, body)
	})

	t.Run("scenario_apply", func(t *testing.T) {
		aiExit := s.Store.Ent.Exit.Create().
			SetKind(exit.KindSocks5).
			SetTag("cso-ai-exit").
			SetAddress("203.0.113.20").
			SetPort(1080).
			SetEnabled(true).
			SaveX(ctx)
		s.Store.Ent.Node.Create().
			SetGateID(int(g.id)).
			SetExitID(aiExit.ID).
			SetKernel("sing-box").
			SetProtocol("shadowsocks").
			SetNetwork("tcp").
			SetSecurity("none").
			SetPort(18443).
			SetName("cso-ai-node").
			SetEnabled(true).
			SaveX(ctx)
		// scenario.apply 针对管理员自身调用，给管理员也建一条快照覆盖。
		adminRow := s.Store.Ent.User.GetX(ctx, adminID)
		adminLink := s.Store.Ent.Link.Query().Where(link.UserIDEQ(adminRow.ID)).FirstX(ctx)
		if w := admin.do("GET", "/sub/"+adminLink.Token+"?target=weir", nil, nil); w.Code != 200 {
			t.Fatalf("admin seed pull failed: %d %s", w.Code, w.Body.String())
		}
		adminSnap := s.Store.Ent.SubSnapshot.Query().Where().Order().AllX(ctx)
		var targetSnapID int
		for _, row := range adminSnap {
			if row.UserID == adminRow.ID {
				targetSnapID = row.ID
			}
		}
		if err := s.restoreSubSnapshot(ctx, adminRow.ID, adminRow.ID, targetSnapID); err != nil {
			t.Fatalf("admin restore snapshot failed: %v", err)
		}
		locker.fail.Store(true)
		defer locker.fail.Store(false)
		w := admin.do("POST", "/api/v1/admin/scenario/apply", map[string]any{
			"ai_exit_id":        aiExit.ID,
			"ai_entry_gate_ids": []int{int(g.id)},
			"daily_gate_ids":    []int{int(g.id)},
		}, nil)
		code, body, _, _ := settleActionJob(t, admin, "POST", "/api/v1/admin/scenario/apply", w, true)
		assertClearErr(t, code, body)
	})

	t.Run("forced_202_tracks_to_completion", func(t *testing.T) {
		prev := s.hooks.actionInline
		s.hooks.actionInline = time.Millisecond
		defer func() { s.hooks.actionInline = prev }()
		view := mustJSON(t, userClient, "GET", "/api/v1/proxy", nil, 200)
		rev := int(view["policy"].(map[string]any)["revision"].(float64))
		release := make(chan struct{})
		released := false
		defer func() {
			locker.release.Store(nil)
			if !released {
				close(release)
			}
		}()
		locker.release.Store(&release)
		locker.fail.Store(true)
		defer locker.fail.Store(false)
		// 使用被 s.asJob 包装的 PUT /api/v1/proxy/custom，确保真正进入 202 异步任务路径并跟踪到终态。
		w := userClient.do("PUT", "/api/v1/proxy/custom", map[string]any{
			"revision": rev,
			"entries": []contracts.CustomEntry{
				{ID: "e2", Kind: "domain_suffix", Value: "async.example.com", Target: "proxy", Enabled: true},
			},
		}, nil)
		if w.Code != 202 {
			t.Fatalf("expected initial 202 async response, got %d body=%s", w.Code, w.Body.String())
		}
		close(release)
		released = true
		code, body, _, settled := settleActionJob(t, userClient, "PUT", "/api/v1/proxy/custom", w, true)
		if !settled {
			t.Fatalf("expected settleActionJob to track async 202 job to completion, got settled=false code=%d body=%s", code, string(body))
		}
		assertClearErr(t, code, body)
	})
}

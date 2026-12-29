package center

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/dsh"
)

func TestDecodeStoredExit(t *testing.T) {
	if _, _, err := decodeStoredExit([]byte("{bad-json")); err == nil {
		t.Fatal("expected error for corrupted storedExit JSON")
	}
	v, ok, err := decodeStoredExit([]byte(`{"outbound":{}}`))
	if err != nil || ok || v.Outbound.Protocol != "" {
		t.Fatalf("empty protocol got v=%+v ok=%v err=%v, want ok=false err=nil", v, ok, err)
	}
	v, ok, err = decodeStoredExit([]byte(`{"outbound":{"protocol":"socks","address":"198.51.100.1","port":1080},"names":["n1"]}`))
	if err != nil || !ok || v.Outbound.Protocol != "socks" || len(v.Names) != 1 {
		t.Fatalf("valid storedExit got v=%+v ok=%v err=%v", v, ok, err)
	}
}

func TestExitUDPOnGateAndFillExitOnLoadGateExitError(t *testing.T) {
	parallelTest(t)
	s, _, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	ex := s.Store.Ent.Exit.Create().
		SetGateID(gid).
		SetKind(entexit.KindSource).
		SetTag("corrupt-source-exit").
		SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().
		SetExitID(ex.ID).
		SetGateID(gid).
		SetKind(exitbinding.KindSource).
		SetStatus(exitbinding.StatusApplied).
		SetDesiredDigest("d1").
		SetResolved(json.RawMessage(`{"outbound":"not-an-object"}`)).
		ExecX(ctx)

	reader := s.liveNodeViewReader(ctx)
	supported, known := reader.exitUDPOnGate(ex.ID, gid, map[int]bool{})
	if known || supported {
		t.Fatalf("exitUDPOnGate on corrupt binding = (supported=%v, known=%v), want (false, false)", supported, known)
	}

	b := &linkMapBuilder{reader: reader}
	me := &mapExit{FromGate: gid, Kind: "source"}
	b.fillExit(me, "", "", exitOwner(ex.ID))
	if me.Sub != "出口绑定读取失败" {
		t.Fatalf("fillExit Sub on corrupt binding = %q, want %q", me.Sub, "出口绑定读取失败")
	}
}

func TestNodeViewReaderSnapshotDecodeErrors(t *testing.T) {
	r := nodeViewReader{
		ctx: t.Context(),
		snapshot: &nodeViewSnapshot{
			kv: map[string]string{
				sourceExitKey(exitOwner(7)):                                   "{bad",
				exitProbeKey("exit:7:gate:1"):                                 "{bad",
				exitProbeKey(exitProbeLocationOwner(exitOwner(7), "gate", 1)): "{bad",
			},
			bindings: map[[2]int]*ent.ExitBinding{
				{7, 1}: {ExitID: 7, GateID: 1, Kind: exitbinding.KindSource, Resolved: json.RawMessage("{bad")},
			},
		},
	}

	if _, err := r.sourceExitView(7); err == nil {
		t.Fatal("expected sourceExitView to return decode error on corrupt snapshot KV")
	}
	if _, _, err := r.locatedProbe(7, "gate", 1); err == nil {
		t.Fatal("expected locatedProbe to return decode error on corrupt snapshot KV")
	}
	if _, _, err := r.loadGateExit(7, 1); err == nil {
		t.Fatal("expected loadGateExit snapshot branch to return decode error on corrupt Resolved")
	}
}

func TestIsGlobalFollowerUsesParsedPolicy(t *testing.T) {
	if !isGlobalFollower(contracts.ProxyPolicy{OverrideGlobal: false}) {
		t.Fatal("expected OverrideGlobal=false to be global follower")
	}
	if isGlobalFollower(contracts.ProxyPolicy{OverrideGlobal: true}) {
		t.Fatal("expected OverrideGlobal=true not to be global follower")
	}
}

func TestRecordDSHRunUsageClosedStoreSafe(t *testing.T) {
	parallelTest(t)
	s, _, _ := setupGate(t)
	s.Close()
	if _, ready := s.storeSnapshot(); ready {
		t.Fatal("expected storeSnapshot ready=false after Close")
	}
	// Must safely return via storeSnapshot() without panicking or accessing closed Store.
	s.recordDSHRunUsage(t.Context(), "", dsh.Result{Completed: true}, nil)
	if _, ready := s.storeSnapshot(); ready {
		t.Fatal("expected storeSnapshot to remain ready=false after recordDSHRunUsage")
	}
}

func TestSubSnapshotCacheStoreMismatchAndLatestOverrideRow(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	ctx := t.Context()

	var cache subSnapshotCache
	stA := s.Store
	stB := &store.Store{}
	if err := cache.setOverride(stA, 1, nil); err != nil {
		t.Fatalf("setOverride stA: %v", err)
	}
	if applied, err := cache.setOverrideIfGen(stB, 1, 0, nil); err != nil || applied {
		t.Fatalf("setOverrideIfGen mismatch = (applied=%v, err=%v), want (false, nil)", applied, err)
	}
	if cache.store != stB || cache.entries != nil {
		t.Fatalf("expected cache reset to stB on mismatch, got storeMatch=%v entries=%v", cache.store == stB, cache.entries)
	}

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "override-helper@example.test", "all_nodes": true,
	}, 200)
	uid := int(u["id"].(float64))

	if row, err := s.latestOverrideRow(ctx, uid); err != nil || row != nil {
		t.Fatalf("empty latestOverrideRow = (%v, %v), want (nil, nil)", row, err)
	}
	t1 := time.Now().UTC().Add(-2 * time.Minute)
	t2 := time.Now().UTC().Add(-1 * time.Minute)
	s.Store.Ent.SubSnapshot.Create().SetUserID(uid).SetDigest("d1").SetInputs(map[string]any{"v": 1}).SetOverrideAt(t1).SaveX(ctx)
	want := s.Store.Ent.SubSnapshot.Create().SetUserID(uid).SetDigest("d2").SetInputs(map[string]any{"v": 2}).SetOverrideAt(t2).SaveX(ctx)

	got, err := s.latestOverrideRow(ctx, uid)
	if err != nil || got == nil || got.ID != want.ID {
		t.Fatalf("latestOverrideRow = (%v, %v), want id=%d", got, err, want.ID)
	}
}

func TestJSONCodecFailurePaths(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	// 1. appearance.go: corrupted setting returns error instead of (nil, nil)
	t.Run("loadAppearance_corrupt", func(t *testing.T) {
		uid := s.Store.Ent.User.Query().FirstX(ctx).ID
		key := appearanceKey(uid)
		s.Store.Ent.Setting.Create().
			SetKey(key).
			SetValue(map[string]any{"theme": 123}).
			SaveX(ctx)
		if _, err := s.loadAppearance(ctx, uid); err == nil {
			t.Fatal("expected loadAppearance error on invalid JSON field type")
		}
		row := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(key)).OnlyX(ctx)
		if theme, ok := row.Value["theme"].(float64); !ok || theme != 123 {
			t.Fatalf("expected corrupt appearance setting unchanged, got %#v", row.Value)
		}
	})

	// 2. github_sources.go: corrupted legacy mirrors returns error instead of empty list
	t.Run("legacyClientMirrors_corrupt", func(t *testing.T) {
		s.Store.Ent.Resource.Create().
			SetKind("settings").
			SetKey("client-mirrors").
			SetData(map[string]any{"mirrors": "not-an-array"}).
			SaveX(ctx)
		if _, err := s.legacyClientMirrors(ctx); err == nil {
			t.Fatal("expected legacyClientMirrors error on non-array mirrors")
		}
		row := s.Store.Ent.Resource.Query().Where(resource.KindEQ("settings"), resource.KeyEQ("client-mirrors")).OnlyX(ctx)
		if mirrors, ok := row.Data["mirrors"].(string); !ok || mirrors != "not-an-array" {
			t.Fatalf("expected corrupt client-mirrors resource unchanged, got %#v", row.Data)
		}
	})

	// 3. gate_budget.go: corrupted execution KV aborts without overwriting
	t.Run("publishExecutionLocked_corrupt", func(t *testing.T) {
		key := executionKey(gid)
		if err := s.Store.KV.Set(ctx, key, "{corrupt-exec", 0); err != nil {
			t.Fatal(err)
		}
		if err := s.publishExecutionLocked(ctx, gid); err == nil {
			t.Fatal("expected publishExecutionLocked error on corrupt previous snapshot")
		}
		raw, ok, err := s.Store.KV.Get(ctx, key)
		if err != nil || !ok || raw != "{corrupt-exec" {
			t.Fatalf("expected corrupt KV unchanged, got ok=%v raw=%q err=%v", ok, raw, err)
		}
	})

	// 4. nodes.go: checkSettings returns error on unmarshalable settings
	t.Run("checkSettings_unmarshalable", func(t *testing.T) {
		beforeNodes := s.Store.Ent.Node.Query().CountX(ctx)
		g := s.Store.Ent.Gate.GetX(ctx, gid)
		err := s.checkSettings(ctx, g, "xray", "vless", "tcp", "none", 443, map[string]any{"bad": math.NaN()})
		if err == nil || !strings.Contains(err.Error(), "invalid settings") {
			t.Fatalf("expected invalid settings marshal error, got %v", err)
		}
		if afterNodes := s.Store.Ent.Node.Query().CountX(ctx); afterNodes != beforeNodes {
			t.Fatalf("expected node count unchanged (%d -> %d)", beforeNodes, afterNodes)
		}
	})

	// 5. pending_exit.go: pendingExitScope returns error on corrupt body
	t.Run("pendingExitScope_corrupt", func(t *testing.T) {
		if _, err := pendingExitScope(pendingExit{Subject: 1, Kind: "chain.create", Body: json.RawMessage("{bad")}); err == nil {
			t.Fatal("expected pendingExitScope error on corrupt JSON body")
		}
	})

	// 6. auth.go: requireAuth returns 503 session_unavailable on corrupt session KV
	t.Run("requireAuth_corrupt_session", func(t *testing.T) {
		uid := s.Store.Ent.User.Query().FirstX(ctx).ID
		tok := randomToken(32)
		key := sessionKey(uid, tok)
		if err := s.Store.KV.Set(ctx, key, "{corrupt-session", time.Minute); err != nil {
			t.Fatal(err)
		}
		c := &testClient{t: t, router: admin.router, cookie: &http.Cookie{Name: sessionCookie, Value: itoa(uid) + "." + tok}}
		w := c.do("GET", "/api/v1/me", nil, nil)
		if w.Code != 503 || !strings.Contains(w.Body.String(), "session_unavailable") {
			t.Fatalf("corrupt session response = %d body=%s, want 503 session_unavailable", w.Code, w.Body.String())
		}
		raw, ok, err := s.Store.KV.Get(ctx, key)
		if err != nil || !ok || raw != "{corrupt-session" {
			t.Fatalf("expected corrupt session KV unchanged, got ok=%v raw=%q err=%v", ok, raw, err)
		}
	})

	// 7. action_steps.go: rawArg returns error on unmarshalable value
	t.Run("rawArg_unmarshalable", func(t *testing.T) {
		if _, err := rawArg(math.NaN()); err == nil {
			t.Fatal("expected rawArg error on NaN")
		}
	})

	// 8. exit_binding.go: connectionDigest handles valid ExitSpec
	t.Run("connectionDigest_valid", func(t *testing.T) {
		d1, err := s.connectionDigest(ExitSpec{Kind: "socks5", Address: "198.51.100.1", Port: 1080, Remark: "a"})
		if err != nil || d1 == "" {
			t.Fatalf("connectionDigest failed: d=%q err=%v", d1, err)
		}
		d2, err := s.connectionDigest(ExitSpec{Kind: "socks5", Address: "198.51.100.1", Port: 1080, Remark: "b"})
		if err != nil || d1 != d2 {
			t.Fatalf("connectionDigest should ignore remark: d1=%q d2=%q err=%v", d1, d2, err)
		}
	})
}

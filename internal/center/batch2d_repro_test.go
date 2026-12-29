package center

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/policydata"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
)

func TestBatch2DExitFreedomNonStringPinMode(t *testing.T) {
	parallelTest(t)
	_, admin, _ := setupGate(t)

	for _, kind := range []string{"blackhole", "freedom"} {
		t.Run(kind, func(t *testing.T) {
			w := admin.do("POST", "/api/v1/admin/exits", map[string]any{
				"kind":     kind,
				"pin_mode": 123,
			}, nil)
			if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_pin_policy") {
				t.Fatalf("POST exit kind=%s pin_mode=123: got status=%d body=%s, want 400 invalid_pin_policy", kind, w.Code, w.Body.String())
			}
		})
	}
}

func TestBatch2DPassUserCorruptCredential(t *testing.T) {
	parallelTest(t)
	s, _, _ := setupGate(t)
	ctx := t.Context()

	u := s.Store.Ent.User.Query().FirstX(ctx)
	s.Store.Ent.Passkey.Create().
		SetUserID(u.ID).
		SetCredentialID("corrupt-cred-id").
		SetCredential(json.RawMessage(`{not-json`)).
		SaveX(ctx)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/", nil)

	_, err := s.passUser(c, u)
	if err == nil {
		t.Fatal("expected passUser to return error on corrupt credential JSON, got nil")
	}
	if !strings.Contains(err.Error(), "凭据损坏") {
		t.Fatalf("expected error to mention 凭据损坏, got %v", err)
	}
}

func TestBatch2DSubSnapshotCacheStoreSwitch(t *testing.T) {
	parallelTest(t)
	stA := &store.Store{}
	stB := &store.Store{}

	t.Run("getOverrideWithGen_resets_store_and_returns_unloaded", func(t *testing.T) {
		var cache subSnapshotCache
		if err := cache.setOverride(stA, 1, &ent.SubSnapshot{ID: 10, UserID: 1}); err != nil {
			t.Fatal(err)
		}
		prevGen := cache.overrideBaseGen
		snap, loaded, gen, err := cache.getOverrideWithGen(stB, 1)
		if err != nil || loaded || snap != nil {
			t.Fatalf("getOverrideWithGen on store switch = (snap=%v, loaded=%v, err=%v), want (nil, false, nil)", snap, loaded, err)
		}
		if cache.store != stB || cache.entries != nil || gen <= prevGen {
			t.Fatalf("cache not reset to stB: storeMatch=%v entries=%v gen=%d prevGen=%d", cache.store == stB, cache.entries, gen, prevGen)
		}
	})

	t.Run("setOverride_resets_old_entries_to_new_store", func(t *testing.T) {
		var cache subSnapshotCache
		if err := cache.setOverride(stA, 1, &ent.SubSnapshot{ID: 10, UserID: 1}); err != nil {
			t.Fatal(err)
		}
		if err := cache.setOverride(stB, 2, &ent.SubSnapshot{ID: 20, UserID: 2}); err != nil {
			t.Fatal(err)
		}
		if cache.store != stB {
			t.Fatal("expected cache.store switched to stB")
		}
		if snap, loaded, _, err := cache.getOverrideWithGen(stB, 1); err != nil || loaded || snap != nil {
			t.Fatalf("old store entry 1 leaked after switch: snap=%v loaded=%v err=%v", snap, loaded, err)
		}
		snap2, loaded2, _, err := cache.getOverrideWithGen(stB, 2)
		if err != nil || !loaded2 || snap2 == nil || snap2.ID != 20 {
			t.Fatalf("new store entry 2 missing: snap=%v loaded=%v err=%v", snap2, loaded2, err)
		}
	})

	t.Run("setOverrideIfGen_resets_store_and_treats_as_unloaded", func(t *testing.T) {
		var cache subSnapshotCache
		if err := cache.setOverride(stA, 1, &ent.SubSnapshot{ID: 10, UserID: 1}); err != nil {
			t.Fatal(err)
		}
		_, _, oldGen, err := cache.getOverrideWithGen(stA, 1)
		if err != nil {
			t.Fatal(err)
		}
		applied, err := cache.setOverrideIfGen(stB, 1, oldGen, &ent.SubSnapshot{ID: 30, UserID: 1})
		if err != nil || applied {
			t.Fatalf("setOverrideIfGen on store switch = (applied=%v, err=%v), want (false, nil)", applied, err)
		}
		if cache.store != stB || cache.entries != nil {
			t.Fatalf("cache not reset to stB after setOverrideIfGen mismatch: storeMatch=%v entries=%v", cache.store == stB, cache.entries)
		}
		// 切换后按新代次再次回填应成功。
		_, _, newGen, err := cache.getOverrideWithGen(stB, 1)
		if err != nil {
			t.Fatal(err)
		}
		applied, err = cache.setOverrideIfGen(stB, 1, newGen, &ent.SubSnapshot{ID: 30, UserID: 1})
		if err != nil || !applied {
			t.Fatalf("setOverrideIfGen retry on stB = (applied=%v, err=%v), want (true, nil)", applied, err)
		}
	})

	t.Run("setDigest_resets_old_entries_to_new_store", func(t *testing.T) {
		var cache subSnapshotCache
		if err := cache.setOverride(stA, 1, &ent.SubSnapshot{ID: 10, UserID: 1}); err != nil {
			t.Fatal(err)
		}
		cache.setDigest(stA, 1, "digest-a")
		prevGen := cache.overrideBaseGen
		cache.setDigest(stB, 2, "digest-b")
		if cache.store != stB || cache.overrideBaseGen <= prevGen {
			t.Fatalf("expected cache reset to stB and gen bumped: storeMatch=%v gen=%d prevGen=%d", cache.store == stB, cache.overrideBaseGen, prevGen)
		}
		if d, loaded := cache.getDigest(stB, 1); loaded || d != "" {
			t.Fatalf("old store digest leaked after switch: d=%q loaded=%v", d, loaded)
		}
		if snap, loaded, _, err := cache.getOverrideWithGen(stB, 1); err != nil || loaded || snap != nil {
			t.Fatalf("old store override leaked after setDigest switch: snap=%v loaded=%v err=%v", snap, loaded, err)
		}
		if d, loaded := cache.getDigest(stB, 2); !loaded || d != "digest-b" {
			t.Fatalf("new store digest missing: d=%q loaded=%v", d, loaded)
		}
	})
}

func TestBatch2DCompileExitForGateCorruptResolved(t *testing.T) {
	parallelTest(t)
	s, _, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	ex := s.Store.Ent.Exit.Create().
		SetGateID(gid).
		SetKind(entexit.KindSource).
		SetTag("corrupt-compile-source").
		SaveX(ctx)
	s.Store.Ent.ExitBinding.Create().
		SetExitID(ex.ID).
		SetGateID(gid).
		SetKind(exitbinding.KindSource).
		SetStatus(exitbinding.StatusApplied).
		SetDesiredDigest("d1").
		SetResolved(json.RawMessage(`{"outbound":"bad-type"}`)).
		ExecX(ctx)

	_, err := s.compileExitForGate(ctx, ex, gid)
	if err == nil {
		t.Fatal("expected compileExitForGate to return error on corrupt Resolved JSON")
	}
	if !strings.Contains(err.Error(), "解析已保存的订阅源出口失败") {
		t.Fatalf("expected wrapped decodeStoredExit error reason, got %v", err)
	}
}

func TestBatch2DAccountPolicyNumericWarnings(t *testing.T) {
	before := policydata.Values{
		"mail_ip_hour":         json.RawMessage(`30`),
		"code_attempts":        json.RawMessage(`"corrupt-old"`),
		"human_provider":       json.RawMessage(`"altcha"`),
		"email_allow_suffixes": json.RawMessage(`["example.com"]`),
	}
	after := policydata.Values{
		"mail_ip_hour":         json.RawMessage(`"corrupt-new"`),
		"code_attempts":        json.RawMessage(`5`),
		"human_provider":       json.RawMessage(`"turnstile"`),
		"email_allow_suffixes": json.RawMessage(`"not-numeric"`),
		"mail_site_hour":       json.RawMessage(`2000`),
	}
	before["mail_site_hour"] = json.RawMessage(`1000`)

	joined := strings.Join(accountPolicyNumericWarnings(before, after), "\n")
	if !strings.Contains(joined, "无法判断 mail_ip_hour 是否放宽") {
		t.Fatalf("expected warning for corrupt new numeric key, got:\n%s", joined)
	}
	if !strings.Contains(joined, "无法判断 code_attempts 是否放宽") {
		t.Fatalf("expected warning for corrupt old numeric key, got:\n%s", joined)
	}
	if !strings.Contains(joined, "放宽警告：mail_site_hour") {
		t.Fatalf("expected loosening warning for mail_site_hour, got:\n%s", joined)
	}
	if strings.Contains(joined, "human_provider") || strings.Contains(joined, "email_allow_suffixes") {
		t.Fatalf("non-numeric keys should be skipped, got:\n%s", joined)
	}
}

func TestJSONCodecGuardMatchers(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		wantHits int
	}{
		{
			name: "if_unmarshal_eq_nil",
			src: `package p
import "encoding/json"
func f(b []byte, v any) {
	if json.Unmarshal(b, v) == nil {}
}`,
			wantHits: 1,
		},
		{
			name: "and_unmarshal_eq_nil",
			src: `package p
import "encoding/json"
func f(ok bool, b []byte, v any) {
	if ok && json.Unmarshal(b, v) == nil {}
}`,
			wantHits: 1,
		},
		{
			name: "or_unmarshal_eq_nil",
			src: `package p
import "encoding/json"
func f(ok bool, b []byte, v any) {
	if ok || json.Unmarshal(b, v) == nil {}
}`,
			wantHits: 1,
		},
		{
			name: "return_unmarshal_eq_nil_allowed",
			src: `package p
import "encoding/json"
func f(b []byte, v any) bool {
	return json.Unmarshal(b, v) == nil
}`,
			wantHits: 0,
		},
		{
			name: "new_encoder_encode_discarded",
			src: `package p
import (
	"encoding/json"
	"io"
)
func f(w io.Writer, v any) {
	_ = json.NewEncoder(w).Encode(v)
}`,
			wantHits: 1,
		},
		{
			name: "new_decoder_decode_ignored",
			src: `package p
import (
	"encoding/json"
	"io"
)
func f(r io.Reader, v any) {
	json.NewDecoder(r).Decode(v)
}`,
			wantHits: 1,
		},
		{
			name: "encoder_var_encode_discarded",
			src: `package p
import (
	"encoding/json"
	"io"
)
func f(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	_ = enc.Encode(v)
}`,
			wantHits: 1,
		},
		{
			name: "decoder_var_decode_discarded",
			src: `package p
import (
	"encoding/json"
	"io"
)
func f(r io.Reader, v any) {
	dec := json.NewDecoder(r)
	_ = dec.Decode(v)
}`,
			wantHits: 1,
		},
		{
			name: "aliased_import_discarded_and_eq_nil",
			src: `package p
import (
	js "encoding/json"
	"io"
)
func f(w io.Writer, b []byte, v any) {
	if js.Unmarshal(b, v) == nil {}
	_ = js.NewEncoder(w).Encode(v)
}`,
			wantHits: 2,
		},
		{
			name: "empty_if_err_branch_unmarshal",
			src: `package p
import "encoding/json"
func f(b []byte, v any) {
	if err := json.Unmarshal(b, v); err != nil {
		// swallowed
	}
}`,
			wantHits: 1,
		},
		{
			name: "empty_if_err_branch_alias_encoder",
			src: `package p
import (
	js "encoding/json"
	"io"
)
func f(w io.Writer, v any) {
	if err := js.NewEncoder(w).Encode(v); err != nil {}
}`,
			wantHits: 1,
		},
		{
			name: "non_empty_if_err_branch_allowed",
			src: `package p
import "encoding/json"
func f(b []byte, v any) error {
	if err := json.Unmarshal(b, v); err != nil {
		return err
	}
	return nil
}`,
			wantHits: 0,
		},
	}

	fset := token.NewFileSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.ParseFile(fset, tc.name+".go", tc.src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parse %s: %v", tc.name, err)
			}
			hits := findSwallowedJSONCodecErrors(fset, f)
			if len(hits) != tc.wantHits {
				t.Fatalf("got %d hits (%v), want %d", len(hits), hits, tc.wantHits)
			}
		})
	}
}

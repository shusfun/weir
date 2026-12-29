package center

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/clientproto"
)

func TestClientHelloIdleZeroWrite(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	clock := newTestClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	s.client.now = clock.now
	seedClientCenterOrigin(t, admin, "https://panel.example.test")
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetPublicHost("203.0.113.10").ExecX(ctx)
	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "IdleNode",
	}, 200)
	nodeID := int(nRes["id"].(float64))

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "idle-alice@example.test", "Passw0rd1!")
	allFalse := false
	ids := []int{nodeID}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}

	fc := newFakeClient(t, s, admin.router)
	fc.pair(alice, aliceLinkID, "Alice Mac", "macos")

	w, first := fc.hello(clientproto.FormatMihomo, "")
	if w.Code != 200 || !first.Changed || first.Config == nil {
		t.Fatalf("first hello = %d %s", w.Code, w.Body.String())
	}
	digest := first.Config.Digest

	type devSnap struct {
		ID              int
		UserID          int
		LinkID          int
		PublicKey       string
		Name            string
		Platform        string
		CreatedAt       int64
		RevokedAt       int64
		LastSeenAt      int64
		LastAsn         int64
		LastOrg         string
		Format          string
		DeliveredDigest string
		DeliveredAt     int64
		PushedDigest    string
		PushedAt        int64
		CenterDigest    string
		CenterDigestAt  int64
	}
	timeNano := func(t *time.Time) int64 {
		if t == nil {
			return 0
		}
		return t.UTC().UnixNano()
	}
	i64Val := func(v *int64) int64 {
		if v == nil {
			return 0
		}
		return *v
	}
	snapDev := func(d *ent.ClientDevice) devSnap {
		return devSnap{
			ID:              d.ID,
			UserID:          d.UserID,
			LinkID:          d.LinkID,
			PublicKey:       d.PublicKey,
			Name:            d.Name,
			Platform:        d.Platform,
			CreatedAt:       d.CreatedAt.UTC().UnixNano(),
			RevokedAt:       timeNano(d.RevokedAt),
			LastSeenAt:      timeNano(d.LastSeenAt),
			LastAsn:         i64Val(d.LastAsn),
			LastOrg:         d.LastOrg,
			Format:          d.Format,
			DeliveredDigest: d.DeliveredDigest,
			DeliveredAt:     timeNano(d.DeliveredAt),
			PushedDigest:    d.PushedDigest,
			PushedAt:        timeNano(d.PushedAt),
			CenterDigest:    d.CenterDigest,
			CenterDigestAt:  timeNano(d.CenterDigestAt),
		}
	}
	type linkSnap struct {
		ID         int
		Enabled    bool
		LastUsedAt int64
	}
	type kvSnap struct {
		Value     string
		ExpiresAt int64
		TTL       time.Duration
	}
	type dbSnapshot struct {
		devices   []devSnap
		pulls     int
		links     []linkSnap
		snapshots int
		kvs       map[string]kvSnap
	}
	snap := func() dbSnapshot {
		t.Helper()
		devs, err := s.Store.Ent.ClientDevice.Query().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ds := make([]devSnap, len(devs))
		for i, d := range devs {
			ds[i] = snapDev(d)
		}
		pulls, err := s.Store.Ent.SubPull.Query().Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		links, err := s.Store.Ent.Link.Query().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ls := make([]linkSnap, len(links))
		for i, l := range links {
			ls[i] = linkSnap{ID: l.ID, Enabled: l.Enabled, LastUsedAt: timeNano(l.LastUsedAt)}
		}
		snaps, err := s.Store.Ent.SubSnapshot.Query().Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		kvs := map[string]kvSnap{}
		if s.Store.Driver == store.DriverSQLite {
			kvRows, err := s.Store.Ent.KV.Query().All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, kv := range kvRows {
				kvs[kv.ID] = kvSnap{Value: kv.Value, ExpiresAt: kv.ExpiresAt}
			}
		} else {
			kvKeys, err := s.Store.KV.Keys(ctx, "", 10000)
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(kvKeys)
			vals, err := s.Store.KV.MGet(ctx, kvKeys...)
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range kvKeys {
				ttl, ok, err := s.Store.KV.TTL(ctx, k)
				if err != nil {
					t.Fatal(err)
				}
				if ok {
					kvs[k] = kvSnap{Value: vals[k], TTL: ttl}
				}
			}
		}
		return dbSnapshot{devices: ds, pulls: pulls, links: ls, snapshots: snaps, kvs: kvs}
	}

	assertKVNoRenew := func(before, after map[string]kvSnap) {
		t.Helper()
		if len(before) != len(after) {
			t.Fatalf("KV key count changed on idle hellos:\nbefore=%+v\nafter=%+v", before, after)
		}
		for k, b := range before {
			a, ok := after[k]
			if !ok {
				t.Fatalf("KV key %q disappeared on idle hellos", k)
			}
			if a.Value != b.Value {
				t.Fatalf("KV key %q value changed: before=%q after=%q", k, b.Value, a.Value)
			}
			if s.Store.Driver == store.DriverSQLite {
				if a.ExpiresAt != b.ExpiresAt {
					t.Fatalf("KV key %q ExpiresAt changed on idle hellos: before=%d after=%d", k, b.ExpiresAt, a.ExpiresAt)
				}
			} else {
				// Redis PTTL 只能自然递减，不得被空闲请求续期。
				if b.TTL == 0 && a.TTL != 0 {
					t.Fatalf("KV key %q permanent TTL gained expiry on idle hellos: after=%v", k, a.TTL)
				}
				if b.TTL > 0 && (a.TTL <= 0 || a.TTL > b.TTL) {
					t.Fatalf("KV key %q TTL renewed or dropped on idle hellos: before=%v after=%v", k, b.TTL, a.TTL)
				}
			}
		}
	}

	before := snap()
	for i := 0; i < 3; i++ {
		clock.advance(5 * time.Second)
		w, reply := fc.hello(clientproto.FormatMihomo, digest)
		if w.Code != 200 || reply.Changed || reply.Config != nil || reply.PollAfterSeconds != clientPollInterval {
			t.Fatalf("idle hello #%d = %d %s", i+1, w.Code, w.Body.String())
		}
	}
	after := snap()
	assertKVNoRenew(before.kvs, after.kvs)
	before.kvs, after.kvs = nil, nil
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("DB changed on idle hellos:\nbefore=%+v\nafter=%+v", before, after)
	}

	// Cache expired (>60s, still <10m touch interval): re-renders, digest matches, still no DB update to digest/format fields.
	devBefore := snapDev(s.Store.Ent.ClientDevice.GetX(ctx, int(fc.id)))
	clock.advance(clientDigestCacheTTL + time.Second)
	w, reply := fc.hello(clientproto.FormatMihomo, digest)
	if w.Code != 200 || reply.Changed || reply.Config != nil {
		t.Fatalf("post-ttl unchanged hello = %d %s", w.Code, w.Body.String())
	}
	devAfter := snapDev(s.Store.Ent.ClientDevice.GetX(ctx, int(fc.id)))
	if devBefore != devAfter {
		t.Fatalf("ClientDevice changed on post-ttl unchanged hello:\nbefore=%+v\nafter=%+v", devBefore, devAfter)
	}
}

func TestClientHelloValidationAndCache(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s.client.now = func() time.Time { return now }
	seedClientCenterOrigin(t, admin, "https://panel.example.test")
	s.Store.Ent.Gate.UpdateOneID(int(fg.id)).SetPublicHost("203.0.113.11").ExecX(ctx)
	nRes := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(fg.id), "preset": "vless-reality", "skip_probe": true, "name": "ValNode",
	}, 200)
	nodeID := int(nRes["id"].(float64))

	alice, aliceID, aliceLinkID := createTestUserWithLink(t, s, admin, "val-alice@example.test", "Passw0rd1!")
	allFalse := false
	noNodes := []int{}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &noNodes}, false); err != nil {
		t.Fatal(err)
	}
	fc := newFakeClient(t, s, admin.router)
	fc.pair(alice, aliceLinkID, "Alice Val", "linux")

	// No authorized nodes -> 422 subscription_no_nodes.
	if w, _ := fc.hello(clientproto.FormatMihomo, ""); w.Code != 422 || errorCodeOf(t, w) != "subscription_no_nodes" {
		t.Fatalf("no nodes hello = %d %s", w.Code, w.Body.String())
	}

	// Unknown field rejected -> 400 invalid_hello.
	if w := fc.signedPostRaw(ctx, "/api/v1/client/hello", []byte(`{"protocol":1,"format":"mihomo","digest":"","extra":true}`)); w.Code != 400 || errorCodeOf(t, w) != "invalid_hello" {
		t.Fatalf("unknown field hello = %d %s", w.Code, w.Body.String())
	}
	// Trailing JSON rejected -> 400 invalid_hello.
	if w := fc.signedPostRaw(ctx, "/api/v1/client/hello", []byte(`{"protocol":1,"format":"mihomo"}{}`)); w.Code != 400 || errorCodeOf(t, w) != "invalid_hello" {
		t.Fatalf("trailing json hello = %d %s", w.Code, w.Body.String())
	}
	// Bad protocol / format / uppercase digest rejected -> 400 invalid_hello.
	badPayloads := []string{
		`{"protocol":2,"format":"mihomo"}`,
		`{"protocol":1,"format":"clash"}`,
		`{"protocol":1,"format":"mihomo","digest":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`,
		``,
	}
	for _, p := range badPayloads {
		if w := fc.signedPostRaw(ctx, "/api/v1/client/hello", []byte(p)); w.Code != 400 || errorCodeOf(t, w) != "invalid_hello" {
			t.Fatalf("bad hello %q = %d %s", p, w.Code, w.Body.String())
		}
	}

	// Grant node and verify singbox format matches subContentDigest("singbox", body).
	ids := []int{nodeID}
	if _, err := s.ApplyUserGrants(ctx, GrantRequest{UserID: aliceID, AllNodes: &allFalse, NodeIDs: &ids}, false); err != nil {
		t.Fatal(err)
	}
	w, reply := fc.hello(clientproto.FormatSingbox, "")
	if w.Code != 200 || !reply.Changed || reply.Config == nil {
		t.Fatalf("singbox hello = %d %s", w.Code, w.Body.String())
	}
	if reply.Config.Format != clientproto.FormatSingbox || reply.Config.Version != clientproto.Protocol {
		t.Fatalf("unexpected envelope metadata: %+v", reply.Config)
	}
	if want := subContentDigest("singbox", []byte(reply.Config.Body)); reply.Config.Digest != want {
		t.Fatalf("singbox digest = %s, want %s", reply.Config.Digest, want)
	}

	// Digest cache bounds: cap at 4096 and evict oldest `at`.
	var ch clientChannel
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for i := 0; i < clientDigestCacheCap+5; i++ {
		ch.setDigest(i, "clash", fmt.Sprintf("d-%d", i), base.Add(time.Duration(i)*time.Millisecond))
	}
	ch.mu.Lock()
	gotLen := len(ch.digests)
	ch.mu.Unlock()
	if gotLen != clientDigestCacheCap {
		t.Fatalf("digest cache len = %d, want %d", gotLen, clientDigestCacheCap)
	}
	if _, ok := ch.getDigest(0, "clash", base.Add(5*time.Second)); ok {
		t.Fatal("expected oldest entry (link 0) to be evicted")
	}
	if got, ok := ch.getDigest(clientDigestCacheCap+4, "clash", base.Add(5*time.Second)); !ok || got != fmt.Sprintf("d-%d", clientDigestCacheCap+4) {
		t.Fatalf("expected newest entry present, got %q ok=%v", got, ok)
	}
}

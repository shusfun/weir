package center

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/subpull"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func setupSubStableFixture(t *testing.T) (*Server, *testClient, int, int, int, string) {
	t.Helper()
	s, admin, g := setupGate(t)
	s.GeoDB = fakeGeo{"203.0.113.1": {Country: "HK"}}
	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "vless-reality", "skip_probe": true}, 200)
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "stable@example.test", "password": "StablePass2026", "all_nodes": true}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "stable@example.test", "StablePass2026")
	links := mustJSON(t, member, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	token := links[0].(map[string]any)["token"].(string)
	return s, member, uid, int(n1["id"].(float64)), int(n2["id"].(float64)), token
}

func TestSubOutputStableAcrossRendersAndObs(t *testing.T) {
	parallelTest(t)
	s, member, uid, n1ID, n2ID, token := setupSubStableFixture(t)
	ctx := t.Context()

	formats := []string{"clash", "singbox", "surge", "loon", "egern"}
	firstBodies := make(map[string][]byte, len(formats))
	firstETags := make(map[string]string, len(formats))
	for _, target := range formats {
		w1 := member.do("GET", "/sub/"+token+"?target="+target, nil, nil)
		if w1.Code != 200 {
			t.Fatalf("target=%s first status=%d body=%s", target, w1.Code, w1.Body.String())
		}
		etag1 := w1.Header().Get("ETag")
		if etag1 == "" || !strings.HasPrefix(etag1, `"`) || !strings.HasSuffix(etag1, `"`) {
			t.Fatalf("target=%s missing quoted ETag: %q", target, etag1)
		}
		if cc := w1.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("target=%s Cache-Control=%q want no-store", target, cc)
		}
		w2 := member.do("GET", "/sub/"+token+"?target="+target, nil, nil)
		if w2.Code != 200 {
			t.Fatalf("target=%s second status=%d body=%s", target, w2.Code, w2.Body.String())
		}
		if !bytes.Equal(w1.Body.Bytes(), w2.Body.Bytes()) {
			t.Fatalf("target=%s body drifted across consecutive renders", target)
		}
		if w2.Header().Get("ETag") != etag1 {
			t.Fatalf("target=%s ETag drifted: %q vs %q", target, etag1, w2.Header().Get("ETag"))
		}
		firstBodies[target] = w1.Body.Bytes()
		firstETags[target] = etag1
	}

	// target=weir: X-Weir-Generated-At 在响应头，body 不含 generated_at，两次 body 逐字节相同。
	weir1 := member.do("GET", "/sub/"+token+"?target=weir", nil, nil)
	if weir1.Code != 200 {
		t.Fatalf("weir first status=%d body=%s", weir1.Code, weir1.Body.String())
	}
	genHeader := weir1.Header().Get("X-Weir-Generated-At")
	if _, err := time.Parse(time.RFC3339, genHeader); err != nil {
		t.Fatalf("missing or invalid X-Weir-Generated-At header: %q err=%v", genHeader, err)
	}
	weirETag1 := weir1.Header().Get("ETag")
	if weirETag1 == "" {
		t.Fatalf("weir missing ETag header")
	}
	var raw1 map[string]any
	if err := json.Unmarshal(weir1.Body.Bytes(), &raw1); err != nil {
		t.Fatalf("unmarshal weir doc1: %v", err)
	}
	if genVal, hasGen := raw1["generated_at"]; hasGen {
		t.Fatalf("weir body must not contain generated_at key, got %v", genVal)
	}
	weir2 := member.do("GET", "/sub/"+token+"?target=weir", nil, nil)
	if weir2.Code != 200 {
		t.Fatalf("weir second status=%d body=%s", weir2.Code, weir2.Body.String())
	}
	if !bytes.Equal(weir1.Body.Bytes(), weir2.Body.Bytes()) {
		t.Fatalf("weir body drifted across renders:\n1=%s\n2=%s", weir1.Body.String(), weir2.Body.String())
	}
	if weir2.Header().Get("ETag") != weirETag1 {
		t.Fatalf("weir ETag drifted: %q vs %q", weirETag1, weir2.Header().Get("ETag"))
	}

	// 更改节点健康观测（unknown -> ok）与速率观测（产生不同 P90 与名次）。
	n1 := s.Store.Ent.Node.GetX(ctx, n1ID)
	g1 := s.Store.Ent.Gate.GetX(ctx, n1.GateID)
	fp1, err := s.probeFingerprint(ctx, n1, g1)
	if err != nil {
		t.Fatal(err)
	}
	rawReach, _ := json.Marshal(reachResult{Status: "ok", At: time.Now().UTC(), Binding: fp1})
	if err := s.Store.KV.Set(ctx, reachKey(n1ID), string(rawReach), time.Hour); err != nil {
		t.Fatal(err)
	}
	sampleAt := minuteOf(time.Now().Add(-5 * time.Minute))
	s.Store.Ent.RateSample.Create().SetUserID(uid).SetNodeID(n1ID).SetAt(sampleAt).SetBytes(2 << 20).SetSeconds(2).ExecX(ctx)
	s.Store.Ent.RateSample.Create().SetUserID(uid).SetNodeID(n2ID).SetAt(sampleAt).SetBytes(8 << 20).SetSeconds(2).ExecX(ctx)

	for _, target := range formats {
		w := member.do("GET", "/sub/"+token+"?target="+target, nil, nil)
		if w.Code != 200 {
			t.Fatalf("target=%s after obs status=%d body=%s", target, w.Code, w.Body.String())
		}
		if !bytes.Equal(firstBodies[target], w.Body.Bytes()) {
			t.Fatalf("target=%s body changed after obs update", target)
		}
		if w.Header().Get("ETag") != firstETags[target] {
			t.Fatalf("target=%s ETag changed after obs update: %q vs %q", target, firstETags[target], w.Header().Get("ETag"))
		}
	}
	weirAfterObs := member.do("GET", "/sub/"+token+"?target=weir", nil, nil)
	if weirAfterObs.Code != 200 {
		t.Fatalf("weir after obs status=%d body=%s", weirAfterObs.Code, weirAfterObs.Body.String())
	}
	if weirAfterObs.Header().Get("ETag") != weirETag1 {
		t.Fatalf("weir ETag changed after obs update: %q vs %q", weirETag1, weirAfterObs.Header().Get("ETag"))
	}
	var docAfter contracts.WeirSubscription
	if err := json.Unmarshal(weirAfterObs.Body.Bytes(), &docAfter); err != nil {
		t.Fatalf("unmarshal weir docAfter: %v", err)
	}
	if len(docAfter.Nodes) != 2 || docAfter.Nodes[0].RateBps == docAfter.Nodes[1].RateBps {
		t.Fatalf("expected obs rate samples to be reflected in weir doc, got %+v", docAfter.Nodes)
	}
}

func TestSubOutputStableConditionalNotModified(t *testing.T) {
	parallelTest(t)
	s, member, uid, _, _, token := setupSubStableFixture(t)
	ctx := t.Context()

	w1 := member.do("GET", "/sub/"+token+"?target=clash", nil, nil)
	if w1.Code != 200 {
		t.Fatalf("initial pull status=%d body=%s", w1.Code, w1.Body.String())
	}
	etag := w1.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("missing ETag header on 200 response")
	}
	beforeCount := s.Store.Ent.SubPull.Query().Where(subpull.UserIDEQ(uid)).CountX(ctx)

	w304 := member.do("GET", "/sub/"+token+"?target=clash", nil, map[string]string{"If-None-Match": etag})
	if w304.Code != 304 {
		t.Fatalf("expected 304 for matching If-None-Match %q, got %d body=%s", etag, w304.Code, w304.Body.String())
	}
	if w304.Body.Len() != 0 {
		t.Fatalf("expected empty body on 304, got %d bytes", w304.Body.Len())
	}
	if w304.Header().Get("Cache-Control") != "no-store" || w304.Header().Get("ETag") != etag {
		t.Fatalf("unexpected 304 headers: Cache-Control=%q ETag=%q", w304.Header().Get("Cache-Control"), w304.Header().Get("ETag"))
	}
	afterCount := s.Store.Ent.SubPull.Query().Where(subpull.UserIDEQ(uid)).CountX(ctx)
	if afterCount != beforeCount+1 {
		t.Fatalf("expected SubPull count %d, got %d", beforeCount+1, afterCount)
	}
	latest := s.Store.Ent.SubPull.Query().Where(subpull.UserIDEQ(uid)).Order(ent.Desc(subpull.FieldID)).FirstX(ctx)
	if latest.Status != "ok" {
		t.Fatalf("expected latest SubPull status=ok on 304, got %q", latest.Status)
	}

	wMiss := member.do("GET", "/sub/"+token+"?target=clash", nil, map[string]string{"If-None-Match": `"000000"`})
	if wMiss.Code != 200 || wMiss.Body.Len() == 0 {
		t.Fatalf("expected 200 with body for non-matching If-None-Match, got %d len=%d", wMiss.Code, wMiss.Body.Len())
	}

	weir1 := member.do("GET", "/sub/"+token+"?target=weir", nil, nil)
	weir304 := member.do("GET", "/sub/"+token+"?target=weir", nil, map[string]string{"If-None-Match": "W/" + weir1.Header().Get("ETag")})
	if weir304.Code != 304 || weir304.Body.Len() != 0 {
		t.Fatalf("expected weak ETag 304 for weir, got %d len=%d", weir304.Code, weir304.Body.Len())
	}
	if _, err := time.Parse(time.RFC3339, weir304.Header().Get("X-Weir-Generated-At")); err != nil {
		t.Fatalf("expected X-Weir-Generated-At on weir 304, got %q", weir304.Header().Get("X-Weir-Generated-At"))
	}
}

func TestSubOutputStableNodeNamesOnAddRemove(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	s.GeoDB = fakeGeo{"203.0.113.1": {Country: "HK"}}

	n1 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "vless-reality", "skip_probe": true}, 200)
	n1ID := int(n1["id"].(float64))
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "names@example.test", "password": "NamesPass2026", "all_nodes": true}, 200)
	uid := int(u["id"].(float64))
	adminUser := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	memberUser := s.Store.Ent.User.GetX(ctx, uid)
	adminLink := s.Store.Ent.Link.Query().Where(link.UserIDEQ(adminUser.ID)).FirstX(ctx)
	memberLink := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).FirstX(ctx)

	nameOf := func(viewer *ent.User, l *ent.Link, nodeID int) string {
		t.Helper()
		es, err := s.selectSubscriptionEntries(ctx, viewer, l)
		if err != nil {
			t.Fatal(err)
		}
		s.nameSubscriptionEntries(ctx, viewer, es)
		for _, e := range es {
			if e.NodeID == nodeID && e.ChainID == 0 {
				return e.Name
			}
		}
		t.Fatalf("node %d not found in entries for user %d: %+v", nodeID, viewer.ID, es)
		return ""
	}

	admin1 := nameOf(adminUser, adminLink, n1ID)
	member1 := nameOf(memberUser, memberLink, n1ID)

	// 增加第 2 个默认名节点
	n2 := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "ss2022", "skip_probe": true}, 200)
	n2ID := int(n2["id"].(float64))
	admin2 := nameOf(adminUser, adminLink, n1ID)
	member2 := nameOf(memberUser, memberLink, n1ID)
	if admin2 != admin1 {
		t.Fatalf("admin node1 name changed on add: %q -> %q", admin1, admin2)
	}
	if member2 != member1 {
		t.Fatalf("member node1 name changed on add: %q -> %q", member1, member2)
	}

	// 删除第 2 个节点
	mustJSON(t, admin, "DELETE", "/api/v1/admin/nodes/"+itoa(n2ID), nil, 204)
	admin3 := nameOf(adminUser, adminLink, n1ID)
	member3 := nameOf(memberUser, memberLink, n1ID)
	if admin3 != admin1 {
		t.Fatalf("admin node1 name changed on delete: %q -> %q", admin1, admin3)
	}
	if member3 != member1 {
		t.Fatalf("member node1 name changed on delete: %q -> %q", member1, member3)
	}

	// 重名避让按 Ref 稳定排序决定序号，不按切片位置
	hk := &ent.Gate{ID: 1, Name: "香港"}
	eA := subscriptionEntry{Entry: Entry{Ref: "node:10"}, gate: hk, node: &ent.Node{ID: 10, Name: "自定义"}, exit: &ent.Exit{Kind: "freedom"}}
	eB := subscriptionEntry{Entry: Entry{Ref: "node:2"}, gate: hk, node: &ent.Node{ID: 2, Name: "自定义"}, exit: &ent.Exit{Kind: "freedom"}}
	pair1 := []subscriptionEntry{eA, eB}
	pair2 := []subscriptionEntry{eB, eA}
	s.nameSubscriptionEntries(ctx, adminUser, pair1)
	s.nameSubscriptionEntries(ctx, adminUser, pair2)
	byRef := func(es []subscriptionEntry) map[string]string {
		m := map[string]string{}
		for _, e := range es {
			m[e.Ref] = e.Name
		}
		return m
	}
	m1, m2 := byRef(pair1), byRef(pair2)
	if !slices.Equal([]string{m1["node:10"], m1["node:2"]}, []string{m2["node:10"], m2["node:2"]}) {
		t.Fatalf("collision suffix depended on slice order: %v vs %v", m1, m2)
	}
	if !strings.HasSuffix(m1["node:10"], " 01") || !strings.HasSuffix(m1["node:2"], " 02") {
		t.Fatalf("expected lexicographical Ref order (node:10 -> 01, node:2 -> 02), got %v", m1)
	}
}

func TestSubOutputStableDigestNormalization(t *testing.T) {
	parallelTest(t)
	a := []byte(`{"version":2,"name":"sub","nodes":[{"ref":"node:1","name":"A","type":"vless","uri":"vless://a","rank":1,"health":"ok","rate_bps":123456,"rate_minutes":5,"rate_from":"self","auto":true}],"groups":[],"rules":[],"types":{"vless":"vless"}}`)
	b := []byte(`{"types":{"vless":"vless"},"rules":[],"groups":[],"nodes":[{"auto":true,"rate_from":"all","rate_minutes":10,"rate_bps":999,"health":"degraded","rank":2,"uri":"vless://a","type":"vless","name":"A","ref":"node:1"}],"name":"sub","version":2}`)
	c := []byte(`{"version":2,"name":"sub","nodes":[{"ref":"node:1","name":"B","type":"vless","uri":"vless://a","rank":1,"health":"ok","auto":true}],"groups":[],"rules":[],"types":{"vless":"vless"}}`)
	da := subContentDigest("weir", a)
	db := subContentDigest("weir", b)
	dc := subContentDigest("weir", c)
	if da == "" || da != db {
		t.Fatalf("weir digest must ignore obs and key order: %q vs %q", da, db)
	}
	if da == dc {
		t.Fatalf("weir digest must change when node name changes: %q", da)
	}
	if subContentDigest("clash", []byte("proxies:\n- a\n")) == subContentDigest("clash", []byte("proxies:\n- b\n")) {
		t.Fatalf("clash digest must change when body changes")
	}
}

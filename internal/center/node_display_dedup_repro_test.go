package center

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
)

func TestNodeDisplayNameDeduplicatesUnknownRegion(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	g.serveActions(t, s, nil)
	gid := int(g.id)

	// Clear gate name/geo so admin and member naming both observe unknown region without gate arrow.
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "ss2022", "name": "入口备注", "skip_probe": true,
	}, 200)
	nodeID := int(n["id"].(float64))

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "dedup@example.test", "password": "DedupPassword2026", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "dedup@example.test", "DedupPassword2026")
	member.router = admin.router

	// User-owned type exit with unknown geo, no remark, and empty chain name.
	// PolicyType is required for /me/nodes to resolve the member's own exit on the entry node.
	ownExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).
		SetKind(entexit.KindSocks5).
		SetPolicyType("ss2022").
		SetRemark("").
		SetAddress("203.0.113.77").
		SetPort(1080).
		SetTag("exit-dedup").
		SetEnabled(true).
		SaveX(t.Context())
	ch := s.Store.Ent.Chain.Create().
		SetUserID(uid).
		SetEntryNodeID(nodeID).
		SetExitID(ownExit.ID).
		SetName("").
		SetEnabled(true).
		SaveX(t.Context())
	// Bind credential to the chain so /sub base64 renders this chain entry.
	links := mustJSON(t, member, "GET", "/api/v1/me/links", nil, 200)["items"].([]any)
	linkMap := links[0].(map[string]any)
	linkID := int(linkMap["id"].(float64))
	token := linkMap["token"].(string)
	s.Store.Ent.Credential.Create().
		SetNodeID(nodeID).
		SetLinkID(linkID).
		SetUserID(uid).
		SetChainID(ch.ID).
		SetStatsKey("c-dedup").
		SetPassword("test-only-password").
		SaveX(t.Context())
	if err := s.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Admin direct naming without gate name: unknown region should appear once.
	adminNode, _ := s.Store.Ent.Node.Get(t.Context(), nodeID)
	adminName := s.nodeDisplayName(t.Context(), adminNode, nil, ownExit, ch)
	if adminName != "地区未知" {
		t.Fatalf("admin display name = %q, want %q", adminName, "地区未知")
	}

	// Member console /me/nodes.
	meNodes := mustJSON(t, member, "GET", "/api/v1/me/nodes", nil, 200)["items"].([]any)
	if len(meNodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(meNodes))
	}
	if got := meNodes[0].(map[string]any)["display_name"]; got != "地区未知" {
		t.Fatalf("/me/nodes display_name = %q, want %q", got, "地区未知")
	}

	// Member subscription base64 output.
	w := member.do("GET", "/sub/"+token+"?target=base64", nil, nil)
	if w.Code != 200 {
		t.Fatalf("/sub base64 status = %d body=%s", w.Code, w.Body.String())
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(w.Body.String()))
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(string(decoded)), "\n") {
		parsed, err := url.Parse(strings.TrimSpace(line))
		if err != nil {
			t.Fatalf("parse uri %q: %v", line, err)
		}
		if isSubscriptionInfoURI(parsed) {
			continue
		}
		found = true
		if parsed.Fragment != "地区未知" {
			t.Fatalf("base64 remark = %q, want %q", parsed.Fragment, "地区未知")
		}
	}
	if !found {
		t.Fatalf("base64 contained no node entries: %s", decoded)
	}

	// Known region with PolicyType set (no remark/chain fallback) must also deduplicate.
	s.GeoDB = fakeGeo{"198.51.100.44": {Country: "JP"}}
	s.Store.Ent.Exit.UpdateOneID(ownExit.ID).SetPolicyType("vless").ExecX(t.Context())
	s.saveLocatedProbe(t.Context(), exitOwner(ownExit.ID), "gate", gid, &exitProbe{OK: true, Mode: "proxy", ExitIP: "198.51.100.44", At: time.Now()})
	ownExit, _ = s.Store.Ent.Exit.Get(t.Context(), ownExit.ID)
	if got := s.nodeDisplayName(t.Context(), adminNode, &ent.Gate{ID: gid}, ownExit, ch); got != "🇯🇵 日本" {
		t.Fatalf("admin known-region display name = %q, want %q", got, "🇯🇵 日本")
	}
	meNodes = mustJSON(t, member, "GET", "/api/v1/me/nodes", nil, 200)["items"].([]any)
	if got := meNodes[0].(map[string]any)["display_name"]; got != "🇯🇵 日本" {
		t.Fatalf("/me/nodes known-region display_name = %q, want %q", got, "🇯🇵 日本")
	}
}

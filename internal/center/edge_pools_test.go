package center

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestEdgePoolCredentialLifecycleAndRate(t *testing.T) {
	s, admin, g := setupGate(t)
	ctx := t.Context()
	poolPath := "/api/v1/admin/edge-pools"
	entries := []contracts.EdgePoolEntry{{Addr: "104.16.0.8", Label: "入口一", Enabled: true}, {Addr: "EDGE.example.test.", Label: "入口二", Enabled: true}}
	v := mustJSON(t, admin, "POST", poolPath, map[string]any{"name": "线路池", "entries": entries}, 200)
	pid := int(v["id"].(float64))
	path := poolPath + "/" + itoa(pid)
	entries = s.Store.Ent.EdgePool.GetX(ctx, pid).Entries
	if len(entries[0].ID) != 12 || entries[1].Addr != "edge.example.test" {
		t.Fatalf("normalized entries: %+v", entries)
	}
	for _, raw := range []string{"https://example.test", "127.0.0.1", "a..test", "bad:443"} {
		if normalizeEdgeAddr(raw) != "" {
			t.Errorf("accepted invalid or local address %q", raw)
		}
	}
	entries[1].Label = "入口二的新标签"
	mustJSON(t, admin, "PATCH", path, map[string]any{"entries": []contracts.EdgePoolEntry{entries[1], entries[0]}}, 200)
	reordered := s.Store.Ent.EdgePool.GetX(ctx, pid)
	if reordered.Revision != 2 || reordered.Entries[0] != entries[1] || reordered.Entries[1] != entries[0] {
		t.Fatalf("renamed or reordered entries lost identity: %v", reordered.Entries)
	}
	gid := int(g.id)
	cert := s.Store.Ent.Certificate.Create().SetName("test cert").SetDomain("origin.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	req := map[string]any{"gate_id": gid, "preset": "vless-grpc-tls", "cert_id": cert.ID, "port": 2053, "name": "入口节点", "skip_probe": true, "edge_mode": "edge+direct", "edge_pool_id": pid, "settings": map[string]any{"cdn_host": "cdn.example.test"}}
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", req, 200)
	nid := int(n["id"].(float64))
	if n["edge_mode"] != "edge+direct" || n["edge_pool_name"] != "线路池" || len(n["edge_entries"].([]any)) != 2 {
		t.Fatalf("node view: %v", n)
	}
	mustJSON(t, admin, "DELETE", path, nil, 409)
	preview := mustJSON(t, admin, "POST", path+"/delete-preview", nil, 200)
	if len(preview["nodes"].([]any)) != 1 {
		t.Fatalf("preview: %v", preview)
	}
	u := s.Store.Ent.User.Create().SetEmail("edge@test.example").SetPasswordHash("test").SetRole(user.RoleUser).SetAllNodes(true).SetUnlimited(true).SaveX(ctx)
	l := s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("线路").SetToken(randomHex(16)).SetAllNodes(true).SaveX(ctx)
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	list := func() map[string]*ent.Credential {
		t.Helper()
		out := map[string]*ent.Credential{}
		for _, cr := range s.Store.Ent.Credential.Query().Where(credential.LinkIDEQ(l.ID), credential.NodeIDEQ(nid)).AllX(ctx) {
			out[edgeID(cr)] = cr
		}
		return out
	}
	creds := list()
	if len(creds) != 3 || creds[""].UUID == creds[entries[0].ID].UUID || creds[entries[0].ID].UUID == creds[entries[1].ID].UUID {
		t.Fatalf("credentials were not assigned independently: %d", len(creds))
	}
	paths, err := s.linkEntries(ctx, u, l)
	if err != nil || len(paths) != 3 {
		t.Fatalf("paths: %d %v", len(paths), err)
	}
	for _, line := range paths {
		if line.EdgeEntryID == "" {
			continue
		}
		parsed, err := url.Parse(line.URI)
		if err != nil || parsed.Hostname() != line.Host || parsed.Query().Get("sni") != "cdn.example.test" || parsed.Query().Get("authority") != "cdn.example.test" || parsed.Query().Has("allowInsecure") {
			t.Fatal("invalid gRPC edge output")
		}
	}
	at := minuteOf(time.Now().Add(-time.Minute))
	before := at.Add(-20 * time.Second)
	for i, line := range entries {
		cr := creds[line.ID]
		cr.MeterEpoch, cr.MeterAt = "test", &before
		if err := s.recordRate(ctx, cr, "test", int64((i+1)*2)<<20, at); err != nil {
			t.Fatal(err)
		}
	}
	view := s.nodeView(ctx, s.Store.Ent.Node.GetX(ctx, nid))
	rows := view["edge_entries"].([]gin.H)
	if rows[0]["p90_bps"] == nil || rows[1]["p90_bps"] == nil || rows[0]["p90_bps"] == rows[1]["p90_bps"] {
		t.Fatalf("entry rates are not independent: %v", rows)
	}
	disable := entries[0]
	disable.Enabled = false
	mustJSON(t, admin, "PATCH", path, map[string]any{"entries": []contracts.EdgePoolEntry{disable, entries[1]}}, 200)
	if id := list()[disable.ID].ID; id != creds[disable.ID].ID {
		t.Fatal("disabled entry lost credential")
	}
	paths, err = s.linkEntries(ctx, u, l)
	if err != nil || len(paths) != 2 {
		t.Fatalf("disabled path remains: %d %v", len(paths), err)
	}
	replace := entries[0]
	replace.Addr = "104.16.0.9"
	mustJSON(t, admin, "PATCH", path, map[string]any{"entries": []contracts.EdgePoolEntry{replace, entries[1]}}, 200)
	replacement := s.Store.Ent.EdgePool.GetX(ctx, pid).Entries[0]
	if replacement.ID == "" || replacement.ID == replace.ID || replacement.Addr != replace.Addr || list()[replace.ID] != nil {
		t.Fatalf("replacement retained old identity or credential: %+v", replacement)
	}
	if err := s.SyncUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	newCred := list()[replacement.ID]
	if newCred == nil || newCred.UUID == creds[replace.ID].UUID {
		t.Fatal("replacement is missing its own credential")
	}
	rates, err := s.edgeRates(ctx, nid)
	if err != nil || rates[replace.ID] == 0 || rates[replacement.ID] != 0 {
		t.Fatalf("old rates were lost or mixed with replacement: %v %v", rates, err)
	}
	newCred.MeterEpoch, newCred.MeterAt = "test", &before
	if err := s.recordRate(ctx, newCred, "test", 12<<20, at); err != nil {
		t.Fatal(err)
	}
	updated, err := s.edgeRates(ctx, nid)
	if err != nil || updated[replace.ID] != rates[replace.ID] || updated[replacement.ID] <= updated[replace.ID] {
		t.Fatalf("replacement did not collect separate rates: %v %v", updated, err)
	}
	replace.ID, replace.Addr = "", "104.16.0.10"
	mustJSON(t, admin, "PATCH", path, map[string]any{"entries": []contracts.EdgePoolEntry{replace, entries[1]}}, 200)
	withoutID := s.Store.Ent.EdgePool.GetX(ctx, pid).Entries[0]
	if withoutID.ID == "" || withoutID.ID == replacement.ID || withoutID.Addr != replace.Addr || list()[replacement.ID] != nil {
		t.Fatalf("replacement without ID retained old identity or credential: %+v", withoutID)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/nodes/"+itoa(nid), map[string]any{"edge_mode": "edge", "skip_probe": true}, 200)
	if list()[""] != nil {
		t.Fatal("edge mode still has user direct credential")
	}

}

func TestEdgePoolMembershipRevisions(t *testing.T) {
	s, admin, n, from := edgeDraftFixture(t)
	ctx := t.Context()
	to := s.Store.Ent.EdgePool.Create().SetName("另一个优选池").SetEntries(from.Entries).SaveX(ctx)
	path := "/api/v1/admin/nodes/" + itoa(n.ID)
	checkRevisions := func(fromRev, toRev int) {
		t.Helper()
		gotFrom := s.Store.Ent.EdgePool.GetX(ctx, from.ID).Revision
		gotTo := s.Store.Ent.EdgePool.GetX(ctx, to.ID).Revision
		if gotFrom != fromRev || gotTo != toRev {
			t.Fatalf("pool revisions = %d, %d; want %d, %d", gotFrom, gotTo, fromRev, toRev)
		}
	}
	mustJSON(t, admin, "PATCH", path, map[string]any{"edge_mode": "edge", "skip_probe": true}, 200)
	checkRevisions(from.Revision, to.Revision)
	mustJSON(t, admin, "PATCH", path, map[string]any{"edge_pool_id": to.ID, "skip_probe": true}, 200)
	checkRevisions(from.Revision+1, to.Revision+1)
	mustJSON(t, admin, "PATCH", path, map[string]any{"edge_mode": "off", "skip_probe": true}, 200)
	checkRevisions(from.Revision+1, to.Revision+2)
	mustJSON(t, admin, "PATCH", path, map[string]any{"edge_mode": "edge", "edge_pool_id": to.ID, "skip_probe": true}, 200)
	checkRevisions(from.Revision+1, to.Revision+3)
	mustJSON(t, admin, "DELETE", path, nil, 204)
	checkRevisions(from.Revision+1, to.Revision+4)
}

func TestShareLinkCloudflareXHTTP(t *testing.T) {
	port := 8443
	n := &ent.Node{Port: &port, Network: "xhttp", Protocol: "vless", Security: "tls", Settings: map[string]any{"xhttp_path": "/t", "xhttp_mode": "stream-one", "xhttp-host": "cf.example.test"}}
	dial := subscriptionDial{server: "104.16.0.2", sni: "cf.example.test", stripPin: true}
	raw, err := shareLink(n, dial, &ent.Credential{UUID: "03618a13-809f-4cbe-9a75-521f2e0b32a9"}, "测试", nil)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Query().Get("host") != "cf.example.test" || parsed.Query().Get("mode") != "stream-one" || strings.Contains(raw, "allowInsecure") {
		t.Fatal("missing XHTTP options")
	}
	client, err := nodeClient(raw)
	if err != nil || client.XHTTP == nil || client.XHTTP.Host != "cf.example.test" {
		t.Fatalf("test client: %v", err)
	}
}

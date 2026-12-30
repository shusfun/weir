package center

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/link"
)

func TestW3BRCorruptExitProbeStructuredFlag(t *testing.T) {
	parallelTest(t)
	s, admin, gA := setupGate(t)
	gB := pairFakeGate(t, admin)
	ctx := t.Context()
	gidA, gidB := int(gA.id), int(gB.id)

	nA := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gidA, "preset": "ss2022", "skip_probe": true,
	}, 200)
	nodeAID := int(nA["id"].(float64))
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "w3br-corrupt-member@example.test", "allow_chain": true, "node_ids": []int{nodeAID},
	}, 200)
	memberID := int(u["id"].(float64))
	member := login(t, s, "w3br-corrupt-member@example.test", u["password"].(string))
	member.router = admin.router

	ex := s.Store.Ent.Exit.Create().
		SetOwnerUserID(memberID).
		SetKind(entexit.KindSocks5).
		SetTag("exit-w3br-corrupt").
		SetRemark("w3br-corrupt").
		SetAddress("198.51.100.90").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	now := time.Now().UTC().Truncate(time.Second)
	// 已授权 VPS A 写入损坏 KV，未授权 VPS B 与中心写入正常实测。
	corruptKey := exitProbeKey(exitOwner(ex.ID)) + ":gate:" + itoa(gidA)
	if err := s.Store.KV.Set(ctx, corruptKey, "{corrupt", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.saveLocatedProbe(ctx, exitOwner(ex.ID), "gate", gidB, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 20, ExitIP: "198.51.100.92", Location: "gate", GateID: gidB, At: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveLocatedProbe(ctx, exitOwner(ex.ID), "center", 0, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 30, ExitIP: "198.51.100.93", Location: "center", At: now,
	}); err != nil {
		t.Fatal(err)
	}

	// 管理员列表
	listResp := mustJSON(t, admin, "GET", "/api/v1/admin/exits", nil, 200)
	var listItem map[string]any
	for _, raw := range listResp["items"].([]any) {
		item := raw.(map[string]any)
		if int(item["id"].(float64)) == ex.ID {
			listItem = item
			break
		}
	}
	if listItem == nil {
		t.Fatalf("exit %d missing from admin exits list", ex.ID)
	}
	// 管理员详情
	detailResp := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(ex.ID), nil, 200)
	for label, item := range map[string]map[string]any{
		"GET /api/v1/admin/exits":      listItem,
		"GET /api/v1/admin/exits/:eid": detailResp,
	} {
		probes, _ := item["probes"].([]any)
		if len(probes) != 3 {
			t.Fatalf("%s want 3 probes, got %+v", label, probes)
		}
		var sawCorruptA, sawNormalB, sawCenter bool
		for _, pr := range probes {
			p := pr.(map[string]any)
			loc, _ := p["location"].(string)
			gid := int(probeInt(p["gate_id"]))
			switch {
			case loc == "gate" && gid == gidA:
				if p["corrupt"] != true {
					t.Fatalf("%s corrupt gate A probe want corrupt=true, got %+v", label, p)
				}
				if p["ok"] != false || p["error"] != corruptExitProbeError || p["at"] != "0001-01-01T00:00:00Z" {
					t.Fatalf("%s corrupt gate A probe unexpected fields: %+v", label, p)
				}
				sawCorruptA = true
			case loc == "gate" && gid == gidB:
				if _, has := p["corrupt"]; has {
					t.Fatalf("%s normal gate B probe must omit corrupt field, got %+v", label, p)
				}
				sawNormalB = true
			case loc == "center":
				if _, has := p["corrupt"]; has {
					t.Fatalf("%s normal center probe must omit corrupt field, got %+v", label, p)
				}
				sawCenter = true
			}
		}
		if !sawCorruptA || !sawNormalB || !sawCenter {
			t.Fatalf("%s missing expected probes: A=%v B=%v center=%v probes=%+v", label, sawCorruptA, sawNormalB, sawCenter, probes)
		}
	}

	// 成员详情（自有出口，VPS A 已授权，VPS B 未授权）
	memberDetail := mustJSON(t, member, "GET", "/api/v1/me/exits/"+itoa(ex.ID), nil, 200)
	assertNoJSONKey(t, "GET /api/v1/me/exits/:eid", memberDetail, "gate_id")
	if rawM, _ := json.Marshal(memberDetail); strings.Contains(string(rawM), "{corrupt") {
		t.Fatalf("member detail leaked corrupt raw bytes: %s", rawM)
	}
	memberProbes, _ := memberDetail["probes"].([]any)
	if len(memberProbes) != 2 {
		t.Fatalf("member detail want 2 probes (authorized gate A + center), got %+v", memberProbes)
	}
	var sawMemberCorrupt, sawMemberCenter bool
	for _, pr := range memberProbes {
		p := pr.(map[string]any)
		if _, has := p["gate_id"]; has {
			t.Fatalf("member probe must strip gate_id: %+v", p)
		}
		loc, _ := p["location"].(string)
		switch loc {
		case "gate":
			if p["corrupt"] != true || p["error"] != corruptExitProbeError {
				t.Fatalf("member corrupt gate probe want corrupt=true and error=%q, got %+v", corruptExitProbeError, p)
			}
			sawMemberCorrupt = true
		case "center":
			if _, has := p["corrupt"]; has {
				t.Fatalf("member normal center probe must omit corrupt field, got %+v", p)
			}
			sawMemberCenter = true
		}
	}
	if !sawMemberCorrupt || !sawMemberCenter {
		t.Fatalf("member detail missing expected probes: gate=%v center=%v probes=%+v", sawMemberCorrupt, sawMemberCenter, memberProbes)
	}

	// 非自有出口脱敏路径：剥离 error 与 gate_id，但保留 corrupt。
	nonOwnView := gin.H{}
	nonOwnProbes := []gin.H{
		{"location": "gate", "gate_id": gidA, "ok": false, "error": corruptExitProbeError, "corrupt": true, "exit_ip": "198.51.100.99"},
	}
	got := sanitizeMemberExitProbes(nonOwnView, nil, nonOwnProbes, nil, false, map[int]bool{gidA: true}, false)
	if len(got) != 1 {
		t.Fatalf("non-own sanitized probes want 1, got %+v", got)
	}
	if got[0]["corrupt"] != true {
		t.Fatalf("non-own sanitized probe must keep corrupt=true, got %+v", got[0])
	}
	if _, has := got[0]["gate_id"]; has {
		t.Fatalf("non-own sanitized probe must strip gate_id, got %+v", got[0])
	}
	if _, has := got[0]["error"]; has {
		t.Fatalf("non-own sanitized probe must strip error, got %+v", got[0])
	}
}

func TestW3BRExitUsageStateCenterProbeOutcomes(t *testing.T) {
	parallelTest(t)
	at := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	ex := &ent.Exit{}
	ex.Enabled = true

	// 1. 中心实测通过
	stPass := exitUsageState(ex, 0, 0, 0, true, &at)
	if stPass.Status != "partial" || stPass.Label != "仅中心测通" || stPass.Reason != "中心实测通过，尚未在 VPS 上验证" || stPass.ObservedAt == nil || !stPass.ObservedAt.Equal(at) {
		t.Fatalf("center pass state = %+v", stPass)
	}
	// 2. 中心实测失败
	stFail := exitUsageState(ex, 0, 0, 0, false, &at)
	if stFail.Status != "unknown" || stFail.Label != "未知" || stFail.Reason != "尚未在 VPS 上使用；中心实测未通过" || stFail.ObservedAt == nil || !stFail.ObservedAt.Equal(at) {
		t.Fatalf("center fail state = %+v", stFail)
	}
	// 3. 无中心实测
	stNone := exitUsageState(ex, 0, 0, 0, false, nil)
	if stNone.Status != "unknown" || stNone.Label != "未知" || stNone.Reason != "尚未在 VPS 上使用，也没有实测" || stNone.ObservedAt != nil {
		t.Fatalf("no center probe state = %+v", stNone)
	}

	// 经 exitUsageView 验证 KV → exitUsageState 完整口径。
	s, _, _ := setupGate(t)
	ctx := t.Context()
	e := s.Store.Ent.Exit.Create().
		SetKind(entexit.KindSocks5).
		SetTag("exit-w3br-center-state").
		SetRemark("center-state").
		SetAddress("203.0.113.50").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	_, _, viewNone, err := s.exitUsageView(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	if viewNone.Status != "unknown" || viewNone.Label != "未知" || viewNone.Reason != "尚未在 VPS 上使用，也没有实测" || viewNone.ObservedAt != nil {
		t.Fatalf("exitUsageView no center probe = %+v", viewNone)
	}

	if err := s.saveLocatedProbe(ctx, exitOwner(e.ID), "center", 0, &exitProbe{
		OK: false, Mode: "proxy", Error: "dial timeout", Location: "center", At: at,
	}); err != nil {
		t.Fatal(err)
	}
	_, _, viewFail, err := s.exitUsageView(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	if viewFail.Status != "unknown" || viewFail.Label != "未知" || viewFail.Reason != "尚未在 VPS 上使用；中心实测未通过" || viewFail.ObservedAt == nil || !viewFail.ObservedAt.Equal(at) {
		t.Fatalf("exitUsageView center fail = %+v", viewFail)
	}

	if err := s.saveLocatedProbe(ctx, exitOwner(e.ID), "center", 0, &exitProbe{
		OK: true, Mode: "proxy", LatencyMS: 12, ExitIP: "203.0.113.51", Location: "center", At: at,
	}); err != nil {
		t.Fatal(err)
	}
	_, _, viewPass, err := s.exitUsageView(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	if viewPass.Status != "partial" || viewPass.Label != "仅中心测通" || viewPass.Reason != "中心实测通过，尚未在 VPS 上验证" || viewPass.ObservedAt == nil || !viewPass.ObservedAt.Equal(at) {
		t.Fatalf("exitUsageView center pass = %+v", viewPass)
	}
}

func TestW3BRSubImpactSkippedReasonsNoDuplicateUnchecked(t *testing.T) {
	s, u, _ := emptyLinkImpactFixture(t)
	ctx := t.Context()

	// 1. 未变化
	impUnchanged, err := s.previewSubscriptionImpact(ctx, true, []subCandidate{{User: cloneUserCopy(u)}})
	if err != nil {
		t.Fatal(err)
	}
	clashUnchanged := impactFormat(t, impUnchanged.Users[0], "clash")
	if clashUnchanged.Changed || clashUnchanged.Check != "skipped" || clashUnchanged.Error != "未变化" {
		t.Fatalf("unchanged format = %+v, want skipped 未变化", clashUnchanged)
	}

	// 2. 只有空链接（改动前后都没有可输出节点）；Notice 文案保留不动。
	_, err = s.Store.Ent.Link.Delete().Where(link.UserIDEQ(u.ID), link.AllNodesEQ(false)).Exec(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Link.Create().SetUserID(u.ID).SetName("仅空链接").SetToken(randomHex(16)).SetAllNodes(false).SaveX(ctx)
	// 把原本有节点的链接改成禁用，保留唯一启用的空链接。
	if err := s.Store.Ent.Link.Update().Where(link.UserIDEQ(u.ID), link.NameNEQ("仅空链接")).SetEnabled(false).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	impAllEmpty, err := s.previewSubscriptionImpact(ctx, true, []subCandidate{{User: cloneUserCopy(u)}})
	if err != nil {
		t.Fatal(err)
	}
	iuEmpty := impAllEmpty.Users[0]
	clashEmpty := impactFormat(t, iuEmpty, "clash")
	if clashEmpty.Changed || clashEmpty.Check != "skipped" || clashEmpty.Error != "链接改动前后都没有可输出的节点" {
		t.Fatalf("all-empty format = %+v, want skipped 链接改动前后都没有可输出的节点", clashEmpty)
	}
	if iuEmpty.Notice != "跳过了 1 条空链接（改动前后都没有可输出的节点）" {
		t.Fatalf("all-empty notice changed unexpectedly: %q", iuEmpty.Notice)
	}

	// 3. 无启用订阅链接
	if err := s.Store.Ent.Link.Update().Where(link.UserIDEQ(u.ID)).SetEnabled(false).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	impNoLinks, err := s.previewSubscriptionImpact(ctx, true, []subCandidate{{User: cloneUserCopy(u)}})
	if err != nil {
		t.Fatal(err)
	}
	clashNoLinks := impactFormat(t, impNoLinks.Users[0], "clash")
	if clashNoLinks.Changed || clashNoLinks.Check != "skipped" || clashNoLinks.Error != "无启用订阅链接" {
		t.Fatalf("no-links format = %+v, want skipped 无启用订阅链接", clashNoLinks)
	}
}

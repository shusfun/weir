package center

import (
	"context"
	"slices"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/packages/contracts"
)

// emptyLinkImpactFixture：用户有一条带节点的主链接和一条原本就没有节点的空链接；内核检查打桩为通过。
func emptyLinkImpactFixture(t *testing.T) (*Server, *ent.User, int) {
	t.Helper()
	s, admin, fg := setupGate(t, func(s *Server) {
		s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) { return "checker", "test", nil }
		s.hooks.subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) { return nil, nil }
	})
	ctx := t.Context()
	nid := int(mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(fg.id), "preset": "ss2022", "name": "impact-node", "skip_probe": true}, 200)["id"].(float64))
	uid := int(mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "impact-empty-link@example.test", "password": "Kq83-impact-Link", "all_nodes": false, "node_ids": []int{nid}, "unlimited": true,
	}, 200)["id"].(float64))
	if n := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid), link.EnabledEQ(true)).CountX(ctx); n != 1 {
		t.Fatalf("fixture expects exactly one default link, got %d", n)
	}
	s.Store.Ent.Link.Create().SetUserID(uid).SetName("空链接").SetToken(randomHex(16)).SetAllNodes(false).SaveX(ctx)
	s.origin.value, s.origin.loaded = "https://center.example.test", true
	return s, s.Store.Ent.User.GetX(ctx, uid), nid
}

func impactFormat(t *testing.T, u subImpactUser, target string) subImpactFormat {
	t.Helper()
	i := slices.IndexFunc(u.Formats, func(f subImpactFormat) bool { return f.Target == target })
	if i < 0 {
		t.Fatalf("format %s missing: %+v", target, u.Formats)
	}
	return u.Formats[i]
}

// 原本就空的链接不能把主链接的检查结论盖成「未知 · 没有可输出的代理节点」，改为单独汇总跳过条数。
func TestSubImpactSkipsLinksEmptyBeforeAndAfter(t *testing.T) {
	s, u, nid := emptyLinkImpactFixture(t)
	pol, err := loadPolicy(u)
	if err != nil {
		t.Fatal(err)
	}
	pol.Groups = append(pol.Groups, contracts.ProxyGroup{ID: 1, Name: "影响检查组", Kind: "select", Members: []string{"node:" + itoa(nid)}})
	imp, err := s.previewSubscriptionImpact(t.Context(), true, []subCandidate{{User: cloneUserCopy(u), Policy: &pol}})
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.Users) != 1 {
		t.Fatalf("users = %+v", imp.Users)
	}
	iu := imp.Users[0]
	clash := impactFormat(t, iu, "clash")
	if !clash.Changed || clash.Check != "passed" {
		t.Fatalf("main link clash check overwritten by empty link: %+v", clash)
	}
	if iu.SkippedEmptyLinks != 1 || iu.Notice != "跳过了 1 条空链接（改动前后都没有可输出的节点）" {
		t.Fatalf("empty link summary = %d %q", iu.SkippedEmptyLinks, iu.Notice)
	}
	// 不做内核检查的格式是「未检查」，不是真正的未知。
	surge := impactFormat(t, iu, "surge")
	if surge.Check != "skipped" || surge.Error != "这种格式不做内核检查" {
		t.Fatalf("no-kernel format = %+v, want skipped", surge)
	}
}

// 负向：改完才变空仍判失败，不能被当成「原本即空」跳过而放行。
func TestSubImpactLinkEmptiedByChangeStillFails(t *testing.T) {
	s, u, _ := emptyLinkImpactFixture(t)
	after := cloneUserCopy(u)
	after.NodeIds = []int{}
	imp, err := s.previewSubscriptionImpact(t.Context(), true, []subCandidate{{User: after}})
	if err != nil {
		t.Fatal(err)
	}
	iu := imp.Users[0]
	clash := impactFormat(t, iu, "clash")
	if clash.Check != "failed" || clash.Error != "没有可输出的代理节点" {
		t.Fatalf("link emptied by change = %+v, want failed", clash)
	}
	if iu.SkippedEmptyLinks != 1 {
		t.Fatalf("only the originally empty link should be skipped, got %d", iu.SkippedEmptyLinks)
	}
}

// 没有任何改动：标为「未变化」的 skipped，而不是未知。
func TestSubImpactUnchangedIsSkippedNotUnknown(t *testing.T) {
	s, u, _ := emptyLinkImpactFixture(t)
	imp, err := s.previewSubscriptionImpact(t.Context(), true, []subCandidate{{User: cloneUserCopy(u)}})
	if err != nil {
		t.Fatal(err)
	}
	clash := impactFormat(t, imp.Users[0], "clash")
	if clash.Changed || clash.Check != "skipped" || clash.Error != "未变化" {
		t.Fatalf("unchanged format = %+v, want skipped 未变化", clash)
	}
}

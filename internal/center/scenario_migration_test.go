package center

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/proxygroupversion"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestScenarioV2Migration(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	g := s.Store.Ent.Gate.Create().
		SetName("mig-gate").
		SetPublicKey("pk-mig-gate").
		SetStatus("active").
		SetCenterURL("https://center.example.test").
		SetPublicHost("203.0.113.50").
		SaveX(ctx)

	exitA := s.Store.Ent.Exit.Create().
		SetRemark("exit-a").
		SetTag("exit-a").
		SetKind(exit.KindSocks5).
		SetAddress("198.51.100.11").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)
	exitB := s.Store.Ent.Exit.Create().
		SetRemark("exit-b").
		SetTag("exit-b").
		SetKind(exit.KindSocks5).
		SetAddress("198.51.100.12").
		SetPort(1080).
		SetEnabled(true).
		SaveX(ctx)

	makeNode := func(name string, exID int, port int) *ent.Node {
		return s.Store.Ent.Node.Create().
			SetGateID(g.ID).
			SetRole(node.RoleClient).
			SetName(name).
			SetPreset("ss2022").
			SetKernel("sing-box").
			SetProtocol("shadowsocks").
			SetNetwork("tcp").
			SetSecurity("none").
			SetPort(port).
			SetExitID(exID).
			SetEnabled(true).
			SaveX(ctx)
	}
	n1 := makeNode("n1", exitA.ID, 30001)
	n2 := makeNode("n2", exitA.ID, 30002)
	n3 := makeNode("n3", exitB.ID, 30003)

	adminU := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).FirstX(ctx)
	follower := s.Store.Ent.User.Create().
		SetEmail("follower-mig@example.test").
		SetPasswordHash("hash").
		SetRole(user.RoleUser).
		SetNodeIds([]int{n1.ID, n2.ID}).
		SaveX(ctx)
	mixedUser := s.Store.Ent.User.Create().
		SetEmail("mixed-mig@example.test").
		SetPasswordHash("hash").
		SetRole(user.RoleUser).
		SetNodeIds([]int{n1.ID, n3.ID}).
		SaveX(ctx)

	// ① 管理员 + 跟随者各有「高速直连」(ID=10/20) 与指向它的规则
	// ② 管理员 + 跟随者各有同出口「AI 极速」(ID=11/21) 与指向它的规则
	adminDaily := contracts.ProxyGroup{ID: 10, Name: "高速直连", Kind: "url-test", Members: []string{"node:" + itoa(n1.ID)}, IntervalSeconds: 300, ToleranceMS: 50}
	adminAI := contracts.ProxyGroup{ID: 11, Name: contracts.LegacyScenarioAIGroupName, Kind: "select", Members: []string{"node:" + itoa(n1.ID), "node:" + itoa(n2.ID)}, IntervalSeconds: 300, ToleranceMS: 50}
	adminPolicy := contracts.ProxyPolicy{
		Version:     3,
		Revision:    5,
		NextGroupID: 12,
		Groups:      []contracts.ProxyGroup{adminDaily, adminAI},
		Custom: contracts.CustomRules{
			Version:  3,
			Revision: 2,
			Entries: []contracts.CustomEntry{
				{ID: "r-daily", Kind: "domain_suffix", Value: "daily.example.com", Target: "group:10", Enabled: true},
				{ID: "r-ai", Kind: "domain_suffix", Value: "openai.com", Target: "group:11", Enabled: true},
				{ID: "r-demoted-ai-1", Kind: "domain_suffix", Value: "www.googleapis.com", Target: "group:11", Enabled: true},
				{ID: "r-demoted-ai-2", Kind: "domain", Value: "ssl.gstatic.com", Target: "group:11", Enabled: true},
				{ID: "r-demoted-direct", Kind: "domain_suffix", Value: "www.googleapis.com", Target: "direct", Enabled: true},
				{ID: "r-cf-ai", Kind: "domain_suffix", Value: "challenges.cloudflare.com", Target: "group:11", Enabled: true},
			},
		},
	}
	adminU.Update().SetProxyPolicy(mustPolicyMap(t, adminPolicy)).ExecX(ctx)
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeGroupVersion(ctx, tx, adminU.ID, groupWithBoundRules(adminPolicy, adminDaily), false); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := writeGroupVersion(ctx, tx, adminU.ID, groupWithBoundRules(adminPolicy, adminAI), false); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	followerPolicy := contracts.ProxyPolicy{
		Version:     3,
		Revision:    4,
		NextGroupID: 22,
		Groups: []contracts.ProxyGroup{
			{ID: 20, Name: "高速直连", Kind: "url-test", Members: []string{"node:" + itoa(n1.ID)}, IntervalSeconds: 300, ToleranceMS: 50},
			{ID: 21, Name: contracts.LegacyScenarioAIGroupName, Kind: "select", Members: []string{"node:" + itoa(n1.ID), "node:" + itoa(n2.ID)}, IntervalSeconds: 300, ToleranceMS: 50},
		},
		GroupInheritance: []contracts.ProxyGroupInheritance{
			{OwnerID: adminU.ID, GroupID: 10, LocalID: 20},
			{OwnerID: adminU.ID, GroupID: 11, LocalID: 21},
		},
		Custom: contracts.CustomRules{
			Version:  3,
			Revision: 1,
			Entries: []contracts.CustomEntry{
				{ID: "f-daily", Kind: "domain_suffix", Value: "daily.example.com", Target: "group:20", Enabled: true, Inherited: &contracts.InheritedRuleRef{OwnerID: adminU.ID, GroupID: 10}},
				{ID: "f-ai", Kind: "domain_suffix", Value: "openai.com", Target: "group:21", Enabled: true, Inherited: &contracts.InheritedRuleRef{OwnerID: adminU.ID, GroupID: 11}},
			},
		},
	}
	follower.Update().SetProxyPolicy(mustPolicyMap(t, followerPolicy)).ExecX(ctx)

	// ③ 成员跨出口的「AI 极速」→ 不动
	mixedPolicy := contracts.ProxyPolicy{
		Version:     3,
		Revision:    3,
		NextGroupID: 31,
		Groups: []contracts.ProxyGroup{
			{ID: 30, Name: contracts.LegacyScenarioAIGroupName, Kind: "select", Members: []string{"node:" + itoa(n1.ID), "node:" + itoa(n3.ID)}, IntervalSeconds: 300, ToleranceMS: 50},
		},
	}
	mixedUser.Update().SetProxyPolicy(mustPolicyMap(t, mixedPolicy)).ExecX(ctx)

	// 首次迁移。
	if err := s.migrateScenarioV2Groups(ctx); err != nil {
		t.Fatalf("first migrateScenarioV2Groups failed: %v", err)
	}

	// 验证管理员：高速直连已删且版本关闭，规则改 auto；AI 极速原地升级为 AI 专线 + fallback + Selector，ID 保持 11。
	gotAdmin := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, adminU.ID))
	if len(gotAdmin.Groups) != 1 {
		t.Fatalf("admin groups = %+v, want 1", gotAdmin.Groups)
	}
	aAI := gotAdmin.Groups[0]
	if aAI.ID != 11 || aAI.Name != contracts.ScenarioAIGroupName || aAI.Kind != "fallback" || aAI.Selector == nil || !slices.Equal(aAI.Selector.ExitIDs, []int{exitA.ID}) || len(aAI.Members) != 0 {
		t.Fatalf("admin migrated AI group = %+v", aAI)
	}
	seenAdminRules := map[string]string{}
	for _, e := range gotAdmin.Custom.Entries {
		seenAdminRules[e.ID] = e.Target
		switch e.ID {
		case "r-daily":
			if e.Target != "auto" {
				t.Fatalf("admin daily rule target = %q, want auto", e.Target)
			}
		case "r-ai":
			if e.Target != "group:11" {
				t.Fatalf("admin AI rule target = %q, want group:11", e.Target)
			}
		case "r-demoted-ai-1", "r-demoted-ai-2":
			t.Fatalf("demoted AI login rule %s (%s) should have been deleted", e.ID, e.Value)
		case "r-demoted-direct":
			if e.Target != "direct" {
				t.Fatalf("direct rule for www.googleapis.com target = %q, want direct", e.Target)
			}
		case "r-cf-ai":
			if e.Target != "group:11" {
				t.Fatalf("challenges.cloudflare.com rule target = %q, want group:11", e.Target)
			}
		}
	}
	if _, ok := seenAdminRules["r-demoted-direct"]; !ok {
		t.Fatalf("expected r-demoted-direct to be preserved, got %+v", gotAdmin.Custom.Entries)
	}
	if _, ok := seenAdminRules["r-cf-ai"]; !ok {
		t.Fatalf("expected r-cf-ai to be preserved, got %+v", gotAdmin.Custom.Entries)
	}
	dailyActive := s.Store.Ent.ProxyGroupVersion.Query().
		Where(proxygroupversion.OwnerIDEQ(adminU.ID), proxygroupversion.GroupIDEQ(10), proxygroupversion.ValidUntilIsNil()).
		CountX(ctx)
	if dailyActive != 0 {
		t.Fatalf("admin daily group active version count = %d, want 0", dailyActive)
	}
	aiActive := s.Store.Ent.ProxyGroupVersion.Query().
		Where(proxygroupversion.OwnerIDEQ(adminU.ID), proxygroupversion.GroupIDEQ(11), proxygroupversion.ValidUntilIsNil()).
		OnlyX(ctx)
	if aiActive.Snapshot.Name != contracts.ScenarioAIGroupName || aiActive.Snapshot.Kind != "fallback" || aiActive.Snapshot.Selector == nil || !slices.Equal(aiActive.Snapshot.Selector.ExitIDs, []int{exitA.ID}) || len(aiActive.Snapshot.Members) != 0 {
		t.Fatalf("admin AI active version snapshot = %+v", aiActive.Snapshot)
	}

	// 验证跟随者：高速直连及对应 GroupInheritance 已删、规则改 auto；AI 极速升级保留 LocalID=21。
	gotFollower := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, follower.ID))
	if len(gotFollower.Groups) != 1 {
		t.Fatalf("follower groups = %+v, want 1", gotFollower.Groups)
	}
	fAI := gotFollower.Groups[0]
	if fAI.ID != 21 || fAI.Name != contracts.ScenarioAIGroupName || fAI.Kind != "fallback" || fAI.Selector == nil || !slices.Equal(fAI.Selector.ExitIDs, []int{exitA.ID}) || len(fAI.Members) != 0 {
		t.Fatalf("follower migrated AI group = %+v", fAI)
	}
	if len(gotFollower.GroupInheritance) != 1 || gotFollower.GroupInheritance[0].LocalID != 21 {
		t.Fatalf("follower GroupInheritance = %+v, want only LocalID 21", gotFollower.GroupInheritance)
	}
	for _, e := range gotFollower.Custom.Entries {
		switch e.ID {
		case "f-daily":
			if e.Target != "auto" {
				t.Fatalf("follower daily rule target = %q, want auto", e.Target)
			}
		case "f-ai":
			if e.Target != "group:21" {
				t.Fatalf("follower AI rule target = %q, want group:21", e.Target)
			}
		}
	}

	// 验证跨出口用户：保持原样未修改。
	gotMixed := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, mixedUser.ID))
	if gotMixed.Revision != 3 || len(gotMixed.Groups) != 1 {
		t.Fatalf("mixed user unexpectedly changed: %+v", gotMixed)
	}
	mAI := gotMixed.Groups[0]
	if mAI.Name != contracts.LegacyScenarioAIGroupName || mAI.Selector != nil || !slices.Equal(mAI.Members, []string{"node:" + itoa(n1.ID), "node:" + itoa(n3.ID)}) {
		t.Fatalf("mixed user AI group changed: %+v", mAI)
	}

	// ④ 用 Ent hook 统计带 ProxyPolicy 的更新：二次运行与清 KV 后再跑都必须写库 0 次。
	var policyWrites atomic.Int64
	s.Store.Ent.User.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if m.Op().Is(ent.OpUpdate | ent.OpUpdateOne) {
				if _, ok := m.Field(user.FieldProxyPolicy); ok {
					policyWrites.Add(1)
				}
			}
			return next.Mutate(ctx, m)
		})
	})

	if err := s.migrateScenarioV2Groups(ctx); err != nil {
		t.Fatalf("second migrateScenarioV2Groups failed: %v", err)
	}
	if n := policyWrites.Load(); n != 0 {
		t.Fatalf("second run wrote ProxyPolicy %d times, want 0", n)
	}

	if err := s.Store.KV.Del(ctx, scenarioV2MigrationKey); err != nil {
		t.Fatalf("delete migration KV failed: %v", err)
	}
	if err := s.migrateScenarioV2Groups(ctx); err != nil {
		t.Fatalf("rerun after clearing KV failed: %v", err)
	}
	if n := policyWrites.Load(); n != 0 {
		t.Fatalf("rerun after clearing KV wrote ProxyPolicy %d times, want 0", n)
	}
}

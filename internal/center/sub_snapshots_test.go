package center

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/subsnapshot"
	"github.com/shusfun/weir/packages/contracts"
)

func TestSubSnapshotsEndToEnd(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()

	n1Resp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(g.id), "preset": "ss2022", "name": "node-one", "skip_probe": true,
	}, 200)
	n2Resp := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": int(g.id), "preset": "vless-reality", "name": "node-two", "skip_probe": true,
	}, 200)
	node1ID := int(n1Resp["id"].(float64))
	node2ID := int(n2Resp["id"].(float64))

	uAResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "snap-a@example.test", "password": "Passw0rd-snapA", "node_ids": []int{node1ID, node2ID},
	}, 200)
	uBResp := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "snap-b@example.test", "password": "Passw0rd-snapB", "node_ids": []int{node1ID},
	}, 200)
	uidA := int(uAResp["id"].(float64))
	uidB := int(uBResp["id"].(float64))
	tokA := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uidA)).OnlyX(ctx).Token
	tokB := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uidB)).OnlyX(ctx).Token
	userA := login(t, s, "snap-a@example.test", "Passw0rd-snapA")
	userB := login(t, s, "snap-b@example.test", "Passw0rd-snapB")

	// 校验迁移版本与表存在
	var schemaVer string
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT version FROM schema_migrations LIMIT 1`).Scan(&schemaVer); err != nil {
		t.Fatalf("read schema_migrations: %v", err)
	}
	if schemaVer != store.SchemaVersion {
		t.Fatalf("SchemaVersion=%q, want %q", schemaVer, store.SchemaVersion)
	}
	if n, err := s.Store.Ent.SubSnapshot.Query().Count(ctx); err != nil || n != 0 {
		t.Fatalf("sub_snapshots initial count=%d err=%v", n, err)
	}

	var snapWrites atomic.Int64
	var snapReads atomic.Int64
	s.Store.Ent.SubSnapshot.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			snapWrites.Add(1)
			return next.Mutate(ctx, m)
		})
	})
	s.Store.Ent.SubSnapshot.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			snapReads.Add(1)
			return next.Query(ctx, q)
		})
	}))

	// 1. 零写入与缓存命中零读：连续拉 3 次订阅，Policy 不变 → 表里 1 行，第 2、3 次 0 写 0 读。
	if w := userA.do("GET", "/sub/"+tokA+"?target=weir", nil, nil); w.Code != 200 {
		t.Fatalf("first pull failed: %d %s", w.Code, w.Body.String())
	}
	if cnt := s.Store.Ent.SubSnapshot.Query().Where(subsnapshot.UserIDEQ(uidA)).CountX(ctx); cnt != 1 {
		t.Fatalf("expected 1 snapshot after first pull, got %d", cnt)
	}
	writesAfterFirst := snapWrites.Load()
	readsAfterFirst := snapReads.Load()
	for i := 2; i <= 3; i++ {
		if w := userA.do("GET", "/sub/"+tokA+"?target=weir", nil, nil); w.Code != 200 {
			t.Fatalf("pull %d failed: %d %s", i, w.Code, w.Body.String())
		}
	}
	if dw := snapWrites.Load() - writesAfterFirst; dw != 0 {
		t.Fatalf("expected 0 writes on unchanged pulls 2-3, got %d", dw)
	}
	if dr := snapReads.Load() - readsAfterFirst; dr != 0 {
		t.Fatalf("expected 0 reads on cache-hit pulls 2-3, got %d", dr)
	}

	// 6. inputs 不含凭据字段
	firstSnap := s.Store.Ent.SubSnapshot.Query().Where(subsnapshot.UserIDEQ(uidA)).OnlyX(ctx)
	rawInputs, err := json.Marshal(firstSnap.Inputs)
	if err != nil {
		t.Fatalf("marshal inputs: %v", err)
	}
	lowerInputs := strings.ToLower(string(rawInputs))
	for _, forbidden := range []string{"uuid", "password", "://"} {
		if strings.Contains(lowerInputs, forbidden) {
			t.Fatalf("snapshot inputs leaked %q: %s", forbidden, string(rawInputs))
		}
	}

	// 确保用户 B 也有一份快照，供越权测试使用
	if w := userB.do("GET", "/sub/"+tokB+"?target=weir", nil, nil); w.Code != 200 {
		t.Fatalf("user B pull failed: %d %s", w.Code, w.Body.String())
	}
	snapB := s.Store.Ent.SubSnapshot.Query().Where(subsnapshot.UserIDEQ(uidB)).OnlyX(ctx)

	// 2. 改 Policy 7 次（每次拉一次）→ 剩 5 行，且是最新 5 份（refresh_minutes 分别为 90..150）。
	for i := 1; i <= 7; i++ {
		uRow := s.Store.Ent.User.GetX(ctx, uidA)
		pol := mustLoadPolicy(t, uRow)
		pol.Revision++
		pol.Auto.RefreshMinutes = 30 + i*10
		pol.Groups = []contracts.ProxyGroup{{
			ID:              1,
			Name:            fmt.Sprintf("grp-%d", i),
			Kind:            "select",
			Members:         []string{fmt.Sprintf("node:%d", node1ID), fmt.Sprintf("node:%d", node2ID)},
			IntervalSeconds: 300,
		}}
		uRow.Update().SetProxyPolicy(mustPolicyMap(t, pol)).ExecX(ctx)
		if w := userA.do("GET", "/sub/"+tokA+"?target=weir", nil, nil); w.Code != 200 {
			t.Fatalf("pull after policy change %d failed: %d %s", i, w.Code, w.Body.String())
		}
	}
	rowsA := s.Store.Ent.SubSnapshot.Query().
		Where(subsnapshot.UserIDEQ(uidA)).
		Order(ent.Desc(subsnapshot.FieldCreatedAt), ent.Desc(subsnapshot.FieldID)).
		AllX(ctx)
	if len(rowsA) != 5 {
		t.Fatalf("expected 5 retained snapshots, got %d", len(rowsA))
	}
	wantRefresh := []int{100, 90, 80, 70, 60}
	for i, row := range rowsA {
		p, err := decodeSubSnapshotPolicy(row)
		if err != nil {
			t.Fatalf("decode snapshot %d: %v", row.ID, err)
		}
		if p.Auto.RefreshMinutes != wantRefresh[i] {
			t.Fatalf("snapshot[%d] refresh_minutes=%d, want %d", i, p.Auto.RefreshMinutes, wantRefresh[i])
		}
	}

	// 4. 越权：普通用户 A 对用户 B 的快照 restore → 403 snapshot_forbidden（不是 404）。
	wForbidden := userA.do("POST", fmt.Sprintf("/api/v1/me/subscription/snapshots/%d/restore", snapB.ID), nil, nil)
	if wForbidden.Code != 403 || !strings.Contains(wForbidden.Body.String(), "snapshot_forbidden") {
		t.Fatalf("expected 403 snapshot_forbidden, got %d %s", wForbidden.Code, wForbidden.Body.String())
	}
	// 不存在的快照 → 404 snapshot_not_found
	wMissing := userA.do("POST", "/api/v1/me/subscription/snapshots/999999/restore", nil, nil)
	if wMissing.Code != 404 || !strings.Contains(wMissing.Body.String(), "snapshot_not_found") {
		t.Fatalf("expected 404 snapshot_not_found, got %d %s", wMissing.Code, wMissing.Body.String())
	}
	// 管理员对用户 B 的快照错配到用户 A → 403 snapshot_forbidden
	wAdminMismatch := admin.do("POST", fmt.Sprintf("/api/v1/admin/users/%d/subscription/snapshots/%d/restore", uidA, snapB.ID), nil, nil)
	if wAdminMismatch.Code != 403 || !strings.Contains(wAdminMismatch.Body.String(), "snapshot_forbidden") {
		t.Fatalf("expected 403 snapshot_forbidden for admin mismatch, got %d %s", wAdminMismatch.Code, wAdminMismatch.Body.String())
	}

	// 3. restore 第 2 新的一份（refresh=90, grp-6）→ 拉订阅反映旧 Policy；撤销 node2 授权后再拉，node2 不出现且产生 Warning。
	secondNewest := rowsA[1]
	mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/users/%d/subscription/snapshots/%d/restore", uidA, secondNewest.ID), nil, 200)

	// 覆盖期间再拉订阅：反映 grp-6 & refresh=90，且不新增快照。
	snapCountBeforeOverridePull := s.Store.Ent.SubSnapshot.Query().Where(subsnapshot.UserIDEQ(uidA)).CountX(ctx)
	wRestored := userA.do("GET", "/sub/"+tokA+"?target=weir", nil, nil)
	if wRestored.Code != 200 {
		t.Fatalf("pull under override failed: %d %s", wRestored.Code, wRestored.Body.String())
	}
	var doc contracts.WeirSubscription
	if err := json.Unmarshal(wRestored.Body.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshal weir sub: %v", err)
	}
	if doc.Refresh != 90 {
		t.Fatalf("expected restored refresh=90, got %d", doc.Refresh)
	}
	hasGrp6 := false
	for _, grp := range doc.Groups {
		if grp.Name == "grp-6" {
			hasGrp6 = true
		}
	}
	if !hasGrp6 {
		t.Fatalf("expected restored group grp-6, got %+v", doc.Groups)
	}
	if got := s.Store.Ent.SubSnapshot.Query().Where(subsnapshot.UserIDEQ(uidA)).CountX(ctx); got != snapCountBeforeOverridePull {
		t.Fatalf("expected no new snapshot during override, before=%d after=%d", snapCountBeforeOverridePull, got)
	}

	// 撤销 node2 授权后再拉订阅：node2 不出现（不复活），且 /sub/:token/info 与 /sub/:token/group/:key 共用覆盖接入点。
	s.Store.Ent.User.UpdateOneID(uidA).SetNodeIds([]int{node1ID}).ExecX(ctx)
	wAfterRevoke := userA.do("GET", "/sub/"+tokA+"?target=weir", nil, nil)
	if wAfterRevoke.Code != 200 {
		t.Fatalf("pull after revoke failed: %d %s", wAfterRevoke.Code, wAfterRevoke.Body.String())
	}
	var docAfterRevoke contracts.WeirSubscription
	if err := json.Unmarshal(wAfterRevoke.Body.Bytes(), &docAfterRevoke); err != nil {
		t.Fatalf("unmarshal weir sub after revoke: %v", err)
	}
	node2Ref := fmt.Sprintf("node:%d", node2ID)
	for _, n := range docAfterRevoke.Nodes {
		if n.Ref == node2Ref {
			t.Fatalf("revoked node %s resurrected in nodes: %+v", node2Ref, docAfterRevoke.Nodes)
		}
	}
	for _, grp := range docAfterRevoke.Groups {
		for _, m := range grp.MemberRefs {
			if m == node2Ref {
				t.Fatalf("revoked node %s resurrected in group %s: %+v", node2Ref, grp.Name, grp.MemberRefs)
			}
		}
	}

	// /sub/:token/info 也反映覆盖，并带有丢失引用的兼容 Warning。
	wInfo := userA.do("GET", "/sub/"+tokA+"/info", nil, nil)
	if wInfo.Code != 200 {
		t.Fatalf("subInfo failed: %d %s", wInfo.Code, wInfo.Body.String())
	}
	if !strings.Contains(wInfo.Body.String(), node2Ref) || !strings.Contains(wInfo.Body.String(), "已丢弃") {
		t.Fatalf("expected dropped snapshot ref warning in subInfo compatibility, got %s", wInfo.Body.String())
	}
	// /sub/:token/group/group-1 也走同一接入点（node2 不出现）。
	wGroup := userA.do("GET", "/sub/"+tokA+"/group/group-1", nil, nil)
	if wGroup.Code != 200 {
		t.Fatalf("serveGroupNodes failed: %d %s", wGroup.Code, wGroup.Body.String())
	}
	if len(wGroup.Body.String()) == 0 {
		t.Fatalf("expected non-empty group base64 body")
	}

	// 列表接口确认覆盖标志且不含 inputs 原文。
	listResp := mustJSON(t, userA, "GET", "/api/v1/me/subscription/snapshots", nil, 200)
	listItems := listResp["items"].([]any)
	foundOverride := false
	for _, raw := range listItems {
		m := raw.(map[string]any)
		if _, hasInputs := m["inputs"]; hasInputs {
			t.Fatalf("snapshot list must not expose raw inputs: %+v", m)
		}
		if int(m["id"].(float64)) == secondNewest.ID && m["override"] == true {
			foundOverride = true
		}
	}
	if !foundOverride {
		t.Fatalf("expected snapshot %d marked override=true in list: %+v", secondNewest.ID, listItems)
	}

	// 5. 保存 Policy 后覆盖自动清除。
	curPol := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uidA))
	mustJSON(t, userA, "PUT", "/api/v1/proxy", map[string]any{
		"revision":     curPol.Revision,
		"disabled":     curPol.Disabled,
		"hidden_lines": curPol.HiddenLines,
		"auto":         map[string]any{"refresh_minutes": 120},
	}, 200)
	if ov, err := s.activeSubOverride(ctx, uidA); err != nil || ov != nil {
		t.Fatalf("expected override cleared after saving policy, got ov=%v err=%v", ov, err)
	}

	// 管理员恢复后手动取消覆盖 + 审计记录验证
	mustJSON(t, admin, "POST", fmt.Sprintf("/api/v1/admin/users/%d/subscription/snapshots/%d/restore", uidB, snapB.ID), nil, 200)
	mustJSON(t, admin, "DELETE", fmt.Sprintf("/api/v1/admin/users/%d/subscription/override", uidB), nil, 200)
	if ov, err := s.activeSubOverride(ctx, uidB); err != nil || ov != nil {
		t.Fatalf("expected user B override cleared, got ov=%v err=%v", ov, err)
	}
	restoreAudit := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("subscription.snapshot.restore"), audit.TargetEQ("user:"+itoa(uidB))).CountX(ctx)
	cancelAudit := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("subscription.snapshot.cancel"), audit.TargetEQ("user:"+itoa(uidB))).CountX(ctx)
	if restoreAudit == 0 || cancelAudit == 0 {
		t.Fatalf("expected restore/cancel audit entries, restore=%d cancel=%d", restoreAudit, cancelAudit)
	}

	// 审计中文标签非空且非原码
	if auditActionLabel("subscription.snapshot.restore") == "subscription.snapshot.restore" {
		t.Fatalf("missing audit label for subscription.snapshot.restore")
	}
	if auditActionLabel("subscription.snapshot.cancel") == "subscription.snapshot.cancel" {
		t.Fatalf("missing audit label for subscription.snapshot.cancel")
	}

	// 孤儿快照清理：删除用户 B 后维护清理回收快照行。
	s.Store.Ent.User.DeleteOneID(uidB).ExecX(ctx)
	if err := s.pruneOrphanSubSnapshots(ctx); err != nil {
		t.Fatalf("pruneOrphanSubSnapshots: %v", err)
	}
	if cnt := s.Store.Ent.SubSnapshot.Query().Where(subsnapshot.UserIDEQ(uidB)).CountX(ctx); cnt != 0 {
		t.Fatalf("expected orphan snapshots pruned for deleted user %d, got %d", uidB, cnt)
	}
}

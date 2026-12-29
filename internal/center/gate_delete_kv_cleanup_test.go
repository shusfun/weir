package center

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
)

type failingDelKV struct {
	store.KV
	failKey string
}

func (f failingDelKV) Del(ctx context.Context, keys ...string) error {
	for _, k := range keys {
		if k == f.failKey {
			return errors.New("injected kv delete failure")
		}
	}
	return f.KV.Del(ctx, keys...)
}

func TestGateDeleteCleansAllKVAndTransientState(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	delGID := int(fg.id)
	other := pairFakeGate(t, admin)
	keepGID := int(other.id)

	delExit := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(delGID), entexit.TagEQ("direct")).OnlyX(ctx)
	keepExit := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(keepGID), entexit.TagEQ("direct")).OnlyX(ctx)
	delNode := s.Store.Ent.Node.Create().SetGateID(delGID).SetExitID(delExit.ID).SetName("del-node").SetKernel("xray").SetProtocol("vless").SetPort(24101).SaveX(ctx)
	keepNode := s.Store.Ent.Node.Create().SetGateID(keepGID).SetExitID(keepExit.ID).SetName("keep-node").SetKernel("xray").SetProtocol("vless").SetPort(24102).SaveX(ctx)

	delKVKeys := []string{
		"laya-gate-job:" + itoa(delGID),
		gateApplyFailAuditKey(delGID),
		"gate-kernel-events:" + itoa(delGID),
		"gate-kernel-events:" + itoa(delGID) + ".corrupt",
		deliveredPendingKey(delGID) + ".corrupt",
		certPushKey(delGID),
		executionKey(delGID),
		"cf-migrate-fail:" + itoa(delGID),
		"cf-migrate-wait:" + itoa(delGID),
		fmt.Sprintf("cert-grant:%d:%d", delGID, 901),
		"gate-challenge:" + itoa(delGID) + ":chal-del",
		"ops-auto:" + itoa(delGID) + ":kernel.crash",
		alertStatePrefix + alertGateOffline + ":gate:" + itoa(delGID) + "|0",
		alertStatePrefix + alertVPSTraffic + ":gate:" + itoa(delGID) + "|0",
		alertStatePrefix + alertGateExpiry + ":gate:" + itoa(delGID) + "|0",
		alertStatePrefix + alertTrafficLeak + ":gate:" + itoa(delGID) + ":c123|0",
		pendingNodeProbePrefix + itoa(delNode.ID),
		nodeTestKey(delNode.ID),
		nodeEdgeTestKey(delNode.ID, "cand-a"),
		reachKey(delNode.ID),
		edgeCandidateProbeCooldownKey(delNode.ID, "cand-a"),
		concurrencySnapshotKey("node", delNode.ID),
		aiOptimizationNodeCooldownPrefix + itoa(delNode.ID),
		"observation-streak:node:" + itoa(delNode.ID),
		"observation-streak:node:" + itoa(delNode.ID) + ":cand:cand-a",
		"observation-rate:node:" + itoa(delNode.ID),
		"observation-rate:node:" + itoa(delNode.ID) + ":cand:cand-a",
		exitProbeKey(exitOwner(delExit.ID)),
		exitProbeKey(exitProbeLocationOwner(exitOwner(delExit.ID), "gate", keepGID)),
		exitProbeKey(exitProbeLocationOwner(exitOwner(keepExit.ID), "gate", delGID)),
		sourceExitKey(exitOwner(delExit.ID)),
		sourceExitKey(sourceExitGateOwner(exitOwner(keepExit.ID), delGID)),
		concurrencySnapshotKey("exit", delExit.ID),
		alertStatePrefix + alertExitExpiry + ":exit:" + itoa(delExit.ID) + "|0",
	}
	keepKVKeys := []string{
		"laya-gate-job:" + itoa(keepGID),
		gateApplyFailAuditKey(keepGID),
		"gate-kernel-events:" + itoa(keepGID),
		"gate-kernel-events:" + itoa(keepGID) + ".corrupt",
		deliveredPendingKey(keepGID) + ".corrupt",
		certPushKey(keepGID),
		executionKey(keepGID),
		"cf-migrate-fail:" + itoa(keepGID),
		"cf-migrate-wait:" + itoa(keepGID),
		fmt.Sprintf("cert-grant:%d:%d", keepGID, 902),
		"gate-challenge:" + itoa(keepGID) + ":chal-keep",
		"ops-auto:" + itoa(keepGID) + ":kernel.crash",
		alertStatePrefix + alertGateOffline + ":gate:" + itoa(keepGID) + "|0",
		alertStatePrefix + alertVPSTraffic + ":gate:" + itoa(keepGID) + "|0",
		alertStatePrefix + alertGateExpiry + ":gate:" + itoa(keepGID) + "|0",
		alertStatePrefix + alertTrafficLeak + ":gate:" + itoa(keepGID) + ":c456|0",
		pendingNodeProbePrefix + itoa(keepNode.ID),
		nodeTestKey(keepNode.ID),
		nodeEdgeTestKey(keepNode.ID, "cand-b"),
		reachKey(keepNode.ID),
		edgeCandidateProbeCooldownKey(keepNode.ID, "cand-b"),
		concurrencySnapshotKey("node", keepNode.ID),
		aiOptimizationNodeCooldownPrefix + itoa(keepNode.ID),
		"observation-streak:node:" + itoa(keepNode.ID),
		"observation-streak:node:" + itoa(keepNode.ID) + ":cand:cand-b",
		"observation-rate:node:" + itoa(keepNode.ID),
		"observation-rate:node:" + itoa(keepNode.ID) + ":cand:cand-b",
		exitProbeKey(exitOwner(keepExit.ID)),
		exitProbeKey(exitProbeLocationOwner(exitOwner(keepExit.ID), "gate", keepGID)),
		sourceExitKey(exitOwner(keepExit.ID)),
		sourceExitKey(sourceExitGateOwner(exitOwner(keepExit.ID), keepGID)),
		concurrencySnapshotKey("exit", keepExit.ID),
		alertStatePrefix + alertExitExpiry + ":exit:" + itoa(keepExit.ID) + "|0",
		// Prefix collision guards (id*10 must never be deleted with id).
		"gate-challenge:" + itoa(delGID*10) + ":chal-other",
		"observation-streak:node:" + itoa(delNode.ID*10),
		"observation-rate:node:" + itoa(delNode.ID*10),
		exitProbeKey(exitProbeLocationOwner(exitOwner(keepExit.ID), "gate", delGID*10)),
		sourceExitKey(sourceExitGateOwner(exitOwner(keepExit.ID), delGID*10)),
		exitProbeKey(exitOwner(delExit.ID * 10)),
	}
	delTransientKeys := []string{
		"browser-test:" + itoa(delGID),
		"worker-resources:" + itoa(delGID),
	}
	keepTransientKeys := []string{
		"browser-test:" + itoa(keepGID),
		"worker-resources:" + itoa(keepGID),
	}

	for _, k := range append(append([]string{}, delKVKeys...), keepKVKeys...) {
		if err := s.Store.KV.Set(ctx, k, "v", time.Hour); err != nil {
			t.Fatalf("seed kv %s: %v", k, err)
		}
	}
	for _, k := range append(append([]string{}, delTransientKeys...), keepTransientKeys...) {
		if err := s.Store.Transient.Set(ctx, k, "v", time.Hour); err != nil {
			t.Fatalf("seed transient %s: %v", k, err)
		}
	}

	base := "/api/v1/admin/gates/" + itoa(delGID)
	preview := mustJSON(t, admin, "POST", base+"/delete-preview", map[string]any{}, 200)
	impact := preview["impact"].(map[string]any)
	confirm := map[string]any{
		"preview_token": preview["preview_token"],
		"confirm_name":  impact["gate"].(map[string]any)["name"],
	}
	resp := mustJSON(t, admin, "DELETE", base, confirm, 200)
	if ws, _ := resp["warnings"].([]any); len(ws) != 0 {
		t.Fatalf("unexpected warnings: %v", ws)
	}

	var leaked []string
	for _, k := range delKVKeys {
		if _, found, err := s.Store.KV.Get(ctx, k); err != nil {
			t.Fatalf("get kv %s: %v", k, err)
		} else if found {
			leaked = append(leaked, "kv:"+k)
		}
	}
	for _, k := range delTransientKeys {
		if _, found, err := s.Store.Transient.Get(ctx, k); err != nil {
			t.Fatalf("get transient %s: %v", k, err)
		} else if found {
			leaked = append(leaked, "transient:"+k)
		}
	}
	if len(leaked) > 0 {
		t.Fatalf("deleted gate left %d stale keys: %v", len(leaked), leaked)
	}

	var lost []string
	for _, k := range keepKVKeys {
		if _, found, err := s.Store.KV.Get(ctx, k); err != nil {
			t.Fatalf("get retained kv %s: %v", k, err)
		} else if !found {
			lost = append(lost, "kv:"+k)
		}
	}
	for _, k := range keepTransientKeys {
		if _, found, err := s.Store.Transient.Get(ctx, k); err != nil {
			t.Fatalf("get retained transient %s: %v", k, err)
		} else if !found {
			lost = append(lost, "transient:"+k)
		}
	}
	if len(lost) > 0 {
		t.Fatalf("deleting gate removed %d unrelated keys: %v", len(lost), lost)
	}
}

func TestGateDeleteKVCleanupErrorReturnsWarning(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)
	targetKey := gateApplyFailAuditKey(gid)
	if err := s.Store.KV.Set(ctx, targetKey, "fp-1", 0); err != nil {
		t.Fatal(err)
	}
	origKV := s.Store.KV
	s.Store.KV = failingDelKV{KV: origKV, failKey: targetKey}
	t.Cleanup(func() { s.Store.KV = origKV })

	base := "/api/v1/admin/gates/" + itoa(gid)
	preview := mustJSON(t, admin, "POST", base+"/delete-preview", map[string]any{}, 200)
	impact := preview["impact"].(map[string]any)
	confirm := map[string]any{
		"preview_token": preview["preview_token"],
		"confirm_name":  impact["gate"].(map[string]any)["name"],
	}
	resp := mustJSON(t, admin, "DELETE", base, confirm, 200)
	if resp["deleted"] != true {
		t.Fatalf("expected delete to succeed despite kv cleanup error: %v", resp)
	}
	ws, _ := resp["warnings"].([]any)
	foundRetry := false
	for _, w := range ws {
		if s, ok := w.(string); ok && strings.Contains(s, "清理待重试") {
			foundRetry = true
		}
	}
	if !foundRetry {
		t.Fatalf("expected retry warning for kv cleanup failure, got warnings=%v", ws)
	}
}

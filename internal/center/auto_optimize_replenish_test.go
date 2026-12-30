package center

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/node"
)

type replenishSpyKV struct {
	store.KV
	sets []string
	dels []string
}

func (k *replenishSpyKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if strings.HasPrefix(key, poolReplenishKVPrefix) {
		k.sets = append(k.sets, key)
	}
	return k.KV.Set(ctx, key, value, ttl)
}

func (k *replenishSpyKV) Del(ctx context.Context, keys ...string) error {
	for _, key := range keys {
		if strings.HasPrefix(key, poolReplenishKVPrefix) {
			k.dels = append(k.dels, key)
		}
	}
	return k.KV.Del(ctx, keys...)
}

func TestPoolReplenishSuggestsDedupRecoversAndNeverMutates(t *testing.T) {
	parallelTest(t)

	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "rp-a", bwMbps: 400, steal: 1, rttMS: 80},
		hardFactsGateSpec{name: "rp-b", bwMbps: 400, steal: 1, rttMS: 90},
		hardFactsGateSpec{name: "rp-off", bwMbps: 400, steal: 1, rttMS: 100, offline: true},
	)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)

	// 让 rp-b 缺少日常池可用节点，但保留其 AI 节点在线；这样 daily 只剩 1 台合格（rp-a），
	// 而 rp-b（在线合格）应进入补位建议，离线 VPS 不作为补位建议（补位只推荐能提升健康可用数的 VPS）。
	f.s.Store.Ent.Node.UpdateOneID(f.daily[1].ID).SetEnabled(false).ExecX(ctx)
	f.s.Store.Ent.Node.UpdateOneID(f.daily[2].ID).SetEnabled(false).ExecX(ctx)

	nodesBefore := snapshotNodes(t, f.s)
	policyBefore := mustString(mustToMap(t, mustLoadPolicy(t, f.s.Store.Ent.User.GetX(ctx, f.adminID))))

	origKV := f.s.Store.KV
	spy := &replenishSpyKV{KV: origKV}
	f.s.Store.KV = spy
	defer func() { f.s.Store.KV = origKV }()

	trace1 := "11111111111111111111111111111111"
	trace2 := "22222222222222222222222222222222"
	trace3 := "33333333333333333333333333333333"
	trace4 := "44444444444444444444444444444444"
	if err := f.s.CheckPoolReplenish(withTrace(ctx, trace1), now); err != nil {
		t.Fatalf("CheckPoolReplenish(1): %v", err)
	}

	audits := f.s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.replenish_check")).Order(audit.ByID()).AllX(ctx)
	if len(audits) != 1 {
		t.Fatalf("want 1 replenish audit, got %d: %+v", len(audits), audits)
	}
	a := audits[0]
	if a.Actor != 0 || a.Target != "pool:daily" || a.Result != "short" {
		t.Fatalf("unexpected audit header: actor=%d target=%q result=%q", a.Actor, a.Target, a.Result)
	}
	if a.Detail["pool"] != "daily" || a.Detail["trace_id"] != trace1 {
		t.Fatalf("unexpected audit detail: %+v", a.Detail)
	}
	rawDetail, _ := json.Marshal(a.Detail)
	var parsedDetail struct {
		EligibleGates int                       `json:"eligible_gates"`
		Min           int                       `json:"min"`
		Suggestions   []poolReplenishSuggestion `json:"suggestions"`
	}
	if err := json.Unmarshal(rawDetail, &parsedDetail); err != nil {
		t.Fatalf("decode audit detail: %v", err)
	}
	if parsedDetail.EligibleGates != 1 || parsedDetail.Min != 2 {
		t.Fatalf("unexpected counts in detail: %+v", parsedDetail)
	}
	if len(parsedDetail.Suggestions) != 1 || parsedDetail.Suggestions[0].ID != f.gates[1].ID || parsedDetail.Suggestions[0].Name != "rp-b" {
		t.Fatalf("suggestions = %+v, want only rp-b (id=%d)", parsedDetail.Suggestions, f.gates[1].ID)
	}

	kvVal, found, err := origKV.Get(ctx, poolReplenishKVPrefix+"daily")
	if err != nil || !found {
		t.Fatalf("expected pool-replenish:daily KV, found=%v err=%v", found, err)
	}

	// 节点表和用户分组 JSON 必须丝毫未变。
	if got := snapshotNodes(t, f.s); got != nodesBefore {
		t.Fatalf("nodes mutated by CheckPoolReplenish:\nbefore: %s\nafter:  %s", nodesBefore, got)
	}
	if got := mustString(mustToMap(t, mustLoadPolicy(t, f.s.Store.Ent.User.GetX(ctx, f.adminID)))); got != policyBefore {
		t.Fatalf("user policy mutated by CheckPoolReplenish:\nbefore: %s\nafter:  %s", policyBefore, got)
	}

	// 同样数据再跑一次：零写入（Audit 行数不变、KV 无 Set/Del、值不变）。
	spy.sets, spy.dels = nil, nil
	if err := f.s.CheckPoolReplenish(withTrace(ctx, trace2), now.Add(time.Minute)); err != nil {
		t.Fatalf("CheckPoolReplenish(2): %v", err)
	}
	if got := f.s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.replenish_check")).CountX(ctx); got != 1 {
		t.Fatalf("expected zero new audits on identical state, got %d", got)
	}
	if len(spy.sets) != 0 || len(spy.dels) != 0 {
		t.Fatalf("expected zero KV writes on identical state, sets=%v dels=%v", spy.sets, spy.dels)
	}
	if kvVal2, found2, err2 := origKV.Get(ctx, poolReplenishKVPrefix+"daily"); err2 != nil || !found2 || kvVal2 != kvVal {
		t.Fatalf("KV changed unexpectedly: before=%q after=%q found=%v err=%v", kvVal, kvVal2, found2, err2)
	}

	// 池恢复到 2 台合格 VPS：写一条恢复 Audit 并删除 KV。
	f.s.Store.Ent.Node.UpdateOneID(f.daily[1].ID).SetEnabled(true).ExecX(ctx)
	nodesBeforeRecover := snapshotNodes(t, f.s)
	spy.sets, spy.dels = nil, nil
	if err := f.s.CheckPoolReplenish(withTrace(ctx, trace3), now.Add(2*time.Minute)); err != nil {
		t.Fatalf("CheckPoolReplenish(recover): %v", err)
	}
	audits = f.s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.replenish_check")).Order(audit.ByID()).AllX(ctx)
	if len(audits) != 2 {
		t.Fatalf("want 2 audits after recovery, got %d", len(audits))
	}
	if audits[1].Result != "recovered" || audits[1].Detail["recovered"] != true || audits[1].Detail["trace_id"] != trace3 {
		t.Fatalf("unexpected recovery audit: %+v", audits[1].Detail)
	}
	if _, foundAfter, err := origKV.Get(ctx, poolReplenishKVPrefix+"daily"); err != nil || foundAfter {
		t.Fatalf("expected KV deleted after recovery, found=%v err=%v", foundAfter, err)
	}
	if !slices.Equal(spy.dels, []string{poolReplenishKVPrefix + "daily"}) || len(spy.sets) != 0 {
		t.Fatalf("unexpected KV ops on recovery: sets=%v dels=%v", spy.sets, spy.dels)
	}
	if got := snapshotNodes(t, f.s); got != nodesBeforeRecover {
		t.Fatalf("nodes mutated during recovery check")
	}

	// 恢复后再次运行：零写入。
	spy.sets, spy.dels = nil, nil
	if err := f.s.CheckPoolReplenish(withTrace(ctx, trace4), now.Add(3*time.Minute)); err != nil {
		t.Fatalf("CheckPoolReplenish(steady): %v", err)
	}
	if got := f.s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.replenish_check")).CountX(ctx); got != 2 {
		t.Fatalf("expected no extra audit after recovery, got %d", got)
	}
	if len(spy.sets) != 0 || len(spy.dels) != 0 {
		t.Fatalf("expected zero KV writes after recovery, sets=%v dels=%v", spy.sets, spy.dels)
	}
}

func TestPoolReplenishCapsSuggestionsAtFiveOrderedByID(t *testing.T) {
	parallelTest(t)

	specs := []hardFactsGateSpec{
		{name: "cap-0", bwMbps: 400, steal: 1, rttMS: 80},
		{name: "cap-1", bwMbps: 400, steal: 1, rttMS: 81},
		{name: "cap-2", bwMbps: 400, steal: 1, rttMS: 82},
		{name: "cap-3", bwMbps: 400, steal: 1, rttMS: 83},
		{name: "cap-4", bwMbps: 400, steal: 1, rttMS: 84},
		{name: "cap-5", bwMbps: 400, steal: 1, rttMS: 85},
		{name: "cap-6", bwMbps: 400, steal: 1, rttMS: 86},
	}
	f := newHardFactsFixture(t, specs...)
	ctx := t.Context()
	for i := 1; i < len(f.daily); i++ {
		f.s.Store.Ent.Node.UpdateOneID(f.daily[i].ID).SetEnabled(false).ExecX(ctx)
	}

	if err := f.s.CheckPoolReplenish(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("CheckPoolReplenish: %v", err)
	}
	a := f.s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.replenish_check")).OnlyX(ctx)
	rawDetail, _ := json.Marshal(a.Detail)
	var parsed struct {
		Suggestions []poolReplenishSuggestion `json:"suggestions"`
	}
	if err := json.Unmarshal(rawDetail, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Suggestions) != 5 {
		t.Fatalf("want 5 suggestions max, got %d: %+v", len(parsed.Suggestions), parsed.Suggestions)
	}
	for i := 0; i < 5; i++ {
		if parsed.Suggestions[i].ID != f.gates[i+1].ID {
			t.Fatalf("suggestion[%d] = %+v, want gate id %d", i, parsed.Suggestions[i], f.gates[i+1].ID)
		}
	}
}

func TestPoolReplenishSourceGuard(t *testing.T) {
	raw, err := os.ReadFile("auto_optimize_replenish.go")
	if err != nil {
		t.Fatalf("read auto_optimize_replenish.go: %v", err)
	}
	src := string(raw)
	forbidden := []string{
		".Node.Update",
		".Node.Create",
		".Node.Delete",
		"writeProxyGroup",
		"submitActionDraft",
		"executeDraft",
	}
	for _, token := range forbidden {
		if strings.Contains(src, token) {
			t.Fatalf("auto_optimize_replenish.go must not contain %q", token)
		}
	}
}

func snapshotNodes(t *testing.T, s *Server) string {
	t.Helper()
	rows := s.Store.Ent.Node.Query().Order(node.ByID()).AllX(t.Context())
	type snap struct {
		ID      int    `json:"id"`
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
		GateID  int    `json:"gate_id"`
		ExitID  int    `json:"exit_id"`
		Port    *int   `json:"port"`
	}
	out := make([]snap, 0, len(rows))
	for _, r := range rows {
		var port *int
		if r.Port != nil {
			p := *r.Port
			port = &p
		}
		out = append(out, snap{ID: r.ID, Name: r.Name, Enabled: r.Enabled, GateID: r.GateID, ExitID: r.ExitID, Port: port})
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

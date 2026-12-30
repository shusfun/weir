package center

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/subout"
)

func TestPoolReplenishSkipsOverageExhaustedAndKeepsExistingMember(t *testing.T) {
	parallelTest(t)

	now := time.Now().UTC().Truncate(time.Second)
	f := newHardFactsFixture(t,
		hardFactsGateSpec{name: "rp-h-a", bwMbps: 400, steal: 1, rttMS: 80},
		hardFactsGateSpec{name: "rp-h-b", bwMbps: 400, steal: 1, rttMS: 90},
		hardFactsGateSpec{name: "rp-h-overage", bwMbps: 400, steal: 1, rttMS: 100},
	)
	ctx := t.Context()
	overageGate := f.gates[2]
	start, next := networkPeriod(now, 1)
	f.s.Store.Ent.Resource.Create().
		SetKind(gateTrafficConfigKind).
		SetKey(itoa(overageGate.ID)).
		SetOwnerID(overageGate.ID).
		SetData(mustToMap(t, gateTrafficSettings{Quota: 1000, Mode: "sum", ResetDay: 1, OverageBilling: true})).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().
		ExecX(ctx)
	f.s.Store.Ent.Resource.Create().
		SetKind(gateTrafficKind).
		SetKey(itoa(overageGate.ID)).
		SetOwnerID(overageGate.ID).
		SetData(mustToMap(t, gateNetworkUsage{Start: start, Next: next, ObservedAt: now, TotalTX: 1000})).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().
		ExecX(ctx)

	// 让 rp-h-b 与 rp-h-overage 成为日常池外的补位候选；rp-h-overage 在线但超额按量已达额度，
	// 不会提升池子健康可用数，不应进入补位建议。
	f.s.Store.Ent.Node.UpdateOneID(f.daily[1].ID).SetEnabled(false).ExecX(ctx)
	f.s.Store.Ent.Node.UpdateOneID(f.daily[2].ID).SetEnabled(false).ExecX(ctx)

	if err := f.s.CheckPoolReplenish(ctx, now); err != nil {
		t.Fatalf("CheckPoolReplenish(candidate): %v", err)
	}
	audits := f.s.Store.Ent.Audit.Query().Where(audit.ActionEQ("auto_optimize.replenish_check")).Order(audit.ByID()).AllX(ctx)
	if len(audits) != 1 {
		t.Fatalf("want 1 replenish audit, got %d: %+v", len(audits), audits)
	}
	rawDetail, _ := json.Marshal(audits[0].Detail)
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
	if len(parsedDetail.Suggestions) != 1 || parsedDetail.Suggestions[0].ID != f.gates[1].ID || parsedDetail.Suggestions[0].Name != "rp-h-b" {
		t.Fatalf("suggestions = %+v, want only rp-h-b (id=%d)", parsedDetail.Suggestions, f.gates[1].ID)
	}

	// 同一台超额按量已达额度的 VPS 在池中已有成员时，必须仍保留在池里（不被移出）。
	f.s.Store.Ent.Node.UpdateOneID(f.daily[2].ID).SetEnabled(true).ExecX(ctx)
	nodesBefore := snapshotNodes(t, f.s)
	if err := f.s.CheckPoolReplenish(ctx, now.Add(time.Minute)); err != nil {
		t.Fatalf("CheckPoolReplenish(member): %v", err)
	}
	if got := snapshotNodes(t, f.s); got != nodesBefore {
		t.Fatalf("nodes mutated by CheckPoolReplenish:\nbefore: %s\nafter:  %s", nodesBefore, got)
	}
	counts, err := f.s.poolGroupCounts(ctx, now.Add(time.Minute), 2)
	if err != nil {
		t.Fatalf("poolGroupCounts: %v", err)
	}
	daily := findPoolCount(t, counts, "daily")
	if daily.CandidateGates != 2 || daily.EligibleGates != 1 {
		t.Fatalf("daily pool count = %+v, want candidate=2 eligible=1", daily)
	}

	adminU := f.s.Store.Ent.User.GetX(ctx, f.adminID)
	p, err := f.s.planEntries(ctx, adminU, f.entries, false)
	if err != nil {
		t.Fatalf("planEntries: %v", err)
	}
	overageDailyRef := "node:" + itoa(f.daily[2].ID)
	overageAIRef := "node:" + itoa(f.ai[2].ID)
	for i, e := range p.Entries {
		if e.Ref == overageDailyRef && !p.Ranked[i].Auto {
			t.Fatalf("existing overage member %s Auto = false, want true (kept in pool)", e.Ref)
		}
	}
	doc, _, body := f.render(t)
	autoMembers, ok := doc.group(subout.GroupAuto)
	if !ok {
		t.Fatalf("自动选择 group missing\n%s", body)
	}
	if !containsMemberNamed(autoMembers, f.daily[2].Name) {
		t.Fatalf("自动选择 removed existing overage member %s: %v", f.daily[2].Name, autoMembers)
	}
	var aiRefs []string
	for _, g := range p.Policy.Groups {
		if g.Selector != nil {
			aiRefs = g.Members
		}
	}
	if !slices.Contains(aiRefs, overageAIRef) {
		t.Fatalf("AI 专线 removed existing overage member %s: %v", overageAIRef, aiRefs)
	}
}

package center

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/gatearchive"
	"github.com/shusfun/weir/internal/store/ent/gatedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/gateeventrecord"
	"github.com/shusfun/weir/internal/store/ent/gatehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/nodeprobehistory"
	"github.com/shusfun/weir/internal/store/ent/ratedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

func TestGateArchivePurgeIsAtomicAndAudited(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	createArchiveFixtures(t, s, ctx, 901)
	failAudit := true
	s.Store.Ent.Audit.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, mutation ent.Mutation) (ent.Value, error) {
			if mutation.Op().Is(ent.OpCreate) {
				if auditMutation, ok := mutation.(*ent.AuditMutation); ok {
					action, exists := auditMutation.Action()
					if exists && action == "gate.archive.purge" && failAudit {
						return nil, errors.New("audit unavailable")
					}
				}
			}
			return next.Mutate(ctx, mutation)
		})
	})
	if err := s.purgeGateArchive(ctx, nil, 901); err == nil {
		t.Fatal("purge succeeded despite audit failure")
	}
	assertArchiveFixturesRemain(t, s, ctx, 901)
	failAudit = false
	if err := s.purgeGateArchive(ctx, nil, 901); err != nil {
		t.Fatal(err)
	}
	assertArchiveFixturesRemoved(t, s, ctx, 901)
	if n := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("gate.archive.purge"), audit.TargetEQ("901")).CountX(ctx); n != 1 {
		t.Fatalf("single purge audit count %d", n)
	}
}

func TestGateArchivePurgeAllIsAtomicAndAudited(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	ctx := t.Context()
	createArchiveFixtures(t, s, ctx, 902, 903)
	failAudit := true
	s.Store.Ent.Audit.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, mutation ent.Mutation) (ent.Value, error) {
			if mutation.Op().Is(ent.OpCreate) {
				if auditMutation, ok := mutation.(*ent.AuditMutation); ok {
					action, exists := auditMutation.Action()
					if exists && action == "gate.archive.purge" && failAudit {
						return nil, errors.New("audit unavailable")
					}
				}
			}
			return next.Mutate(ctx, mutation)
		})
	})
	if err := s.purgeAllGateArchives(ctx, nil); err == nil {
		t.Fatal("purge-all succeeded despite audit failure")
	}
	for _, gid := range []int{902, 903} {
		assertArchiveFixturesRemain(t, s, ctx, gid)
	}
	failAudit = false
	if err := s.purgeAllGateArchives(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, gid := range []int{902, 903} {
		assertArchiveFixturesRemoved(t, s, ctx, gid)
	}
	if n := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("gate.archive.purge"), audit.TargetEQ("all")).CountX(ctx); n != 1 {
		t.Fatalf("purge-all audit count %d", n)
	}
}

func TestGateArchiveHTTPEndpointsAndAuth(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	createArchiveFixtures(t, s, ctx, 911, 912)
	s.Store.Ent.GateArchive.Update().Where(gatearchive.GateIDEQ(911)).
		SetNodeNamesJSON(map[string]string{"node:1": "HK-Alpha", "node:2": "HK-Beta", "chain:3": "HK-Alpha"}).
		SetPlaceJSON(map[string]any{"known": true, "country": "HK"}).
		SetAssetJSON(map[string]any{"provider_name": "TestCloud"}).
		ExecX(ctx)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "arch-user@example.test", "password": "Passw0rd-arch"}, 200)
	_ = u
	norm := login(t, s, "arch-user@example.test", "Passw0rd-arch")
	mustJSON(t, norm, "GET", "/api/v1/admin/gate-archives", nil, 403)
	mustJSON(t, norm, "GET", "/api/v1/admin/gate-archives/911", nil, 403)
	mustJSON(t, norm, "DELETE", "/api/v1/admin/gate-archives/911", nil, 403)
	mustJSON(t, norm, "DELETE", "/api/v1/admin/gate-archives", nil, 403)

	list := mustJSON(t, admin, "GET", "/api/v1/admin/gate-archives", nil, 200)["items"].([]any)
	if len(list) != 2 {
		t.Fatalf("expected 2 archives, got %d", len(list))
	}
	single := mustJSON(t, admin, "GET", "/api/v1/admin/gate-archives/911", nil, 200)
	names := single["node_names"].([]any)
	if len(names) != 2 || names[0] != "HK-Alpha" || names[1] != "HK-Beta" {
		t.Fatalf("expected sorted deduplicated node_names, got %v", names)
	}
	if single["place"].(map[string]any)["country"] != "HK" || single["asset"].(map[string]any)["provider_name"] != "TestCloud" {
		t.Fatalf("expected place & asset mapped: %v", single)
	}

	mustJSON(t, admin, "GET", "/api/v1/admin/gate-archives/99999", nil, 404)
	mustJSON(t, admin, "DELETE", "/api/v1/admin/gate-archives/99999", nil, 404)

	delOne := mustJSON(t, admin, "DELETE", "/api/v1/admin/gate-archives/911", nil, 200)
	if delOne["ok"] != true || delOne["purged"] != float64(1) {
		t.Fatalf("unexpected single delete result: %v", delOne)
	}
	assertArchiveFixturesRemoved(t, s, ctx, 911)

	delAll := mustJSON(t, admin, "DELETE", "/api/v1/admin/gate-archives", nil, 200)
	if delAll["ok"] != true || delAll["purged"] != float64(1) {
		t.Fatalf("unexpected purge-all result: %v", delAll)
	}
	assertArchiveFixturesRemoved(t, s, ctx, 912)
}

func createArchiveFixtures(t *testing.T, s *Server, ctx context.Context, gateIDs ...int) {
	t.Helper()
	at := time.Now().UTC().Truncate(time.Hour)
	for _, gid := range gateIDs {
		s.Store.Ent.GateArchive.Create().SetGateID(gid).SetName("archived").SetRole("worker").SetCreatedAt(at.Add(-time.Hour)).SetDeletedAt(at).ExecX(ctx)
		s.Store.Ent.GateHourlyRollup.Create().SetGateID(gid).SetBucketAt(at).ExecX(ctx)
		s.Store.Ent.GateDailyRollup.Create().SetGateID(gid).SetDay(at.Format("2006-01-02")).ExecX(ctx)
		s.Store.Ent.RateHourlyRollup.Create().SetGateID(gid).SetNodeID(gid).SetBucketAt(at).ExecX(ctx)
		s.Store.Ent.RateDailyRollup.Create().SetGateID(gid).SetNodeID(gid).SetDay(at.Format("2006-01-02")).ExecX(ctx)
		s.Store.Ent.GateEventRecord.Create().SetGateID(gid).SetAt(at).SetKernel("xray").SetEvent("crash").ExecX(ctx)
		s.Store.Ent.NodeProbeHistory.Create().SetGateID(gid).SetNodeID(gid).SetAt(at).SetStatus("ok").ExecX(ctx)
		s.Store.Ent.Resource.Create().SetKind(gateTrafficDailyKind).SetKey(at.Format("2006-01-02") + ":" + itoa(gid)).SetOwnerID(gid).SetData(map[string]any{"gate_id": gid, "day": at.Format("2006-01-02")}).ExecX(ctx)
	}
}

func assertArchiveFixturesRemain(t *testing.T, s *Server, ctx context.Context, gid int) {
	t.Helper()
	if !s.Store.Ent.GateArchive.Query().Where(gatearchive.GateIDEQ(gid)).ExistX(ctx) || !s.Store.Ent.GateHourlyRollup.Query().Where(gatehourlyrollup.GateIDEQ(gid)).ExistX(ctx) || !s.Store.Ent.GateDailyRollup.Query().Where(gatedailyrollup.GateIDEQ(gid)).ExistX(ctx) || !s.Store.Ent.RateHourlyRollup.Query().Where(ratehourlyrollup.GateIDEQ(gid)).ExistX(ctx) || !s.Store.Ent.RateDailyRollup.Query().Where(ratedailyrollup.GateIDEQ(gid)).ExistX(ctx) || !s.Store.Ent.GateEventRecord.Query().Where(gateeventrecord.GateIDEQ(gid)).ExistX(ctx) || !s.Store.Ent.NodeProbeHistory.Query().Where(nodeprobehistory.GateIDEQ(gid)).ExistX(ctx) || !s.Store.Ent.Resource.Query().Where(resource.KindEQ(gateTrafficDailyKind), resource.OwnerIDEQ(gid)).ExistX(ctx) {
		t.Fatalf("partial purge for Gate %d escaped", gid)
	}
}

func assertArchiveFixturesRemoved(t *testing.T, s *Server, ctx context.Context, gid int) {
	t.Helper()
	if s.Store.Ent.GateArchive.Query().Where(gatearchive.GateIDEQ(gid)).ExistX(ctx) || s.Store.Ent.GateHourlyRollup.Query().Where(gatehourlyrollup.GateIDEQ(gid)).ExistX(ctx) || s.Store.Ent.GateDailyRollup.Query().Where(gatedailyrollup.GateIDEQ(gid)).ExistX(ctx) || s.Store.Ent.RateHourlyRollup.Query().Where(ratehourlyrollup.GateIDEQ(gid)).ExistX(ctx) || s.Store.Ent.RateDailyRollup.Query().Where(ratedailyrollup.GateIDEQ(gid)).ExistX(ctx) || s.Store.Ent.GateEventRecord.Query().Where(gateeventrecord.GateIDEQ(gid)).ExistX(ctx) || s.Store.Ent.NodeProbeHistory.Query().Where(nodeprobehistory.GateIDEQ(gid)).ExistX(ctx) || s.Store.Ent.Resource.Query().Where(resource.KindEQ(gateTrafficDailyKind), resource.OwnerIDEQ(gid)).ExistX(ctx) {
		t.Fatalf("archive fixtures remain for Gate %d", gid)
	}
}

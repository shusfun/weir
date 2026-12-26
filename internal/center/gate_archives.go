package center

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/clientgeominute"
	"github.com/shusfun/weir/internal/store/ent/edgebucketuser"
	"github.com/shusfun/weir/internal/store/ent/edgeobsrollup"
	"github.com/shusfun/weir/internal/store/ent/edgeprobesample"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	"github.com/shusfun/weir/internal/store/ent/gatearchive"
	"github.com/shusfun/weir/internal/store/ent/gatedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/gateeventrecord"
	"github.com/shusfun/weir/internal/store/ent/gatehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/nodeprobehistory"
	"github.com/shusfun/weir/internal/store/ent/objecthealthhourly"
	"github.com/shusfun/weir/internal/store/ent/ratedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

func gateArchiveNodeNames(raw map[string]string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		name := strings.TrimSpace(v)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func gateArchiveView(a *ent.GateArchive) gin.H {
	var place any
	if len(a.PlaceJSON) > 0 {
		place = maps.Clone(a.PlaceJSON)
	}
	var asset any
	if len(a.AssetJSON) > 0 {
		asset = maps.Clone(a.AssetJSON)
	}
	return gin.H{
		"gate_id":     a.GateID,
		"name":        a.Name,
		"role":        a.Role,
		"hostname":    a.Hostname,
		"public_host": a.PublicHost,
		"arch":        a.Arch,
		"version":     a.Version,
		"place":       place,
		"node_names":  gateArchiveNodeNames(a.NodeNamesJSON),
		"asset":       asset,
		"created_at":  a.CreatedAt,
		"deleted_at":  a.DeletedAt,
	}
}

func (s *Server) listGateArchivesHandler(c *gin.Context) {
	rows, err := s.listGateArchives(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, a := range rows {
		items = append(items, gateArchiveView(a))
	}
	c.JSON(200, gin.H{"items": items})
}

func (s *Server) getGateArchiveHandler(c *gin.Context) {
	gid, err := strconv.Atoi(c.Param("id"))
	if err != nil || gid <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	a, err := s.getGateArchive(c.Request.Context(), gid)
	if ent.IsNotFound(err) {
		failure(c, 404, "gate_archive_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, gateArchiveView(a))
}

func (s *Server) deleteGateArchiveHandler(c *gin.Context) {
	gid, err := strconv.Atoi(c.Param("id"))
	if err != nil || gid <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	ctx := c.Request.Context()
	if _, err := s.getGateArchive(ctx, gid); ent.IsNotFound(err) {
		failure(c, 404, "gate_archive_not_found")
		return
	} else if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if err := s.purgeGateArchive(ctx, c, gid); err != nil {
		failInternal(c, 500, "purge_failed", err)
		return
	}
	s.notifyConsole("gate", itoa(gid))
	c.JSON(200, gin.H{"ok": true, "purged": 1})
}

func (s *Server) deleteAllGateArchivesHandler(c *gin.Context) {
	purged, err := s.purgeAllGateArchivesCount(c.Request.Context(), c)
	if err != nil {
		failInternal(c, 500, "purge_failed", err)
		return
	}
	if purged > 0 {
		s.notifyConsole("gate", "")
	}
	c.JSON(200, gin.H{"ok": true, "purged": purged})
}

func (s *Server) listGateArchives(ctx context.Context) ([]*ent.GateArchive, error) {
	return s.Store.Ent.GateArchive.Query().Order(ent.Desc(gatearchive.FieldDeletedAt), ent.Asc(gatearchive.FieldGateID)).All(ctx)
}

func (s *Server) getGateArchive(ctx context.Context, gid int) (*ent.GateArchive, error) {
	return s.Store.Ent.GateArchive.Query().Where(gatearchive.GateIDEQ(gid)).Only(ctx)
}

func (s *Server) purgeGateArchive(ctx context.Context, c *gin.Context, gid int) error {
	return s.Store.Lock.Do(ctx, "gate-archive:"+itoa(gid), func(ctx context.Context) error {
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = purgeGateArchiveTx(ctx, tx, gid); err != nil {
			return err
		}
		actor, traceID := 0, ""
		if c != nil {
			actor, traceID = c.GetInt("user_id"), c.GetString("trace_id")
		}
		if err = tx.Audit.Create().SetActor(actor).SetAction("gate.archive.purge").SetTarget(itoa(gid)).SetResult("ok").SetDetail(map[string]any{"trace_id": traceID}).Exec(ctx); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (s *Server) purgeAllGateArchives(ctx context.Context, c *gin.Context) error {
	_, err := s.purgeAllGateArchivesCount(ctx, c)
	return err
}

func (s *Server) purgeAllGateArchivesCount(ctx context.Context, c *gin.Context) (int, error) {
	purged := 0
	err := s.Store.Lock.Do(ctx, "gate-archive:all", func(ctx context.Context) error {
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		rows, err := tx.GateArchive.Query().All(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err = purgeGateArchiveTx(ctx, tx, row.GateID); err != nil {
				return err
			}
		}
		actor, traceID := 0, ""
		if c != nil {
			actor, traceID = c.GetInt("user_id"), c.GetString("trace_id")
		}
		if err = tx.Audit.Create().SetActor(actor).SetAction("gate.archive.purge").SetTarget("all").SetResult("ok").SetDetail(map[string]any{"count": len(rows), "trace_id": traceID}).Exec(ctx); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		purged = len(rows)
		return nil
	})
	return purged, err
}

func (s *Server) purgeGateArchiveTx(ctx context.Context, gid int) error {
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = purgeGateArchiveTx(ctx, tx, gid); err != nil {
		return err
	}
	return tx.Commit()
}

func archivedEntityIDs(a *ent.GateArchive) (nodeIDs []int, chainKeys []string, exitKeys []string) {
	if a == nil {
		return nil, nil, nil
	}
	for k := range a.NodeNamesJSON {
		if raw, ok := strings.CutPrefix(k, "node:"); ok {
			if id, err := strconv.Atoi(raw); err == nil && id > 0 {
				nodeIDs = append(nodeIDs, id)
			}
		} else if raw, ok := strings.CutPrefix(k, "chain:"); ok {
			if id, err := strconv.Atoi(raw); err == nil && id > 0 {
				chainKeys = append(chainKeys, strconv.Itoa(id))
			}
		}
	}
	if rawExits, ok := a.AssetJSON["exit_ids"]; ok {
		switch ids := rawExits.(type) {
		case []int:
			for _, id := range ids {
				if id > 0 {
					exitKeys = append(exitKeys, strconv.Itoa(id))
				}
			}
		case []any:
			for _, v := range ids {
				switch x := v.(type) {
				case float64:
					if int(x) > 0 {
						exitKeys = append(exitKeys, strconv.Itoa(int(x)))
					}
				case int:
					if x > 0 {
						exitKeys = append(exitKeys, strconv.Itoa(x))
					}
				}
			}
		}
	}
	return nodeIDs, chainKeys, exitKeys
}

func purgeGateArchiveTx(ctx context.Context, tx *ent.Tx, gid int) error {
	archive, err := tx.GateArchive.Query().Where(gatearchive.GateIDEQ(gid)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	nodeIDs, chainKeys, exitKeys := archivedEntityIDs(archive)
	if _, err := tx.GateArchive.Delete().Where(gatearchive.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.GateHourlyRollup.Delete().Where(gatehourlyrollup.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.GateDailyRollup.Delete().Where(gatedailyrollup.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.RateHourlyRollup.Delete().Where(ratehourlyrollup.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.RateDailyRollup.Delete().Where(ratedailyrollup.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.GateEventRecord.Delete().Where(gateeventrecord.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.NodeProbeHistory.Delete().Where(nodeprobehistory.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.ClientGeoMinute.Delete().Where(clientgeominute.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if len(nodeIDs) > 0 {
		if _, err := tx.EdgeObsRollup.Delete().Where(edgeobsrollup.NodeIDIn(nodeIDs...)).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.EdgeBucketUser.Delete().Where(edgebucketuser.NodeIDIn(nodeIDs...)).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.EdgeScore.Delete().Where(edgescore.NodeIDIn(nodeIDs...)).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.EdgeProbeSample.Delete().Where(edgeprobesample.Or(edgeprobesample.ExecutorGateIDEQ(gid), edgeprobesample.NodeIDIn(nodeIDs...))).Exec(ctx); err != nil {
			return err
		}
	} else {
		if _, err := tx.EdgeProbeSample.Delete().Where(edgeprobesample.ExecutorGateIDEQ(gid)).Exec(ctx); err != nil {
			return err
		}
	}
	if len(chainKeys) > 0 {
		if _, err := tx.ObjectHealthHourly.Delete().Where(objecthealthhourly.ObjectTypeEQ("chain"), objecthealthhourly.ObjectKeyIn(chainKeys...)).Exec(ctx); err != nil {
			return err
		}
	}
	if len(exitKeys) > 0 {
		if _, err := tx.ObjectHealthHourly.Delete().Where(objecthealthhourly.ObjectTypeEQ("exit"), objecthealthhourly.ObjectKeyIn(exitKeys...)).Exec(ctx); err != nil {
			return err
		}
	}
	_, err = tx.Resource.Delete().Where(resource.KindEQ(gateTrafficDailyKind), resource.Or(resource.OwnerIDEQ(gid), resource.KeyHasSuffix(":"+itoa(gid)))).Exec(ctx)
	return err
}

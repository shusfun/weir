package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	credTombstoneKind = "cred-tombstone"
	trafficLeakKind   = "traffic-leak"

	defaultTrafficLeakThresholdMiB = 20
	trafficLeakGracePeriod         = 10 * time.Minute
	trafficLeakRetention           = 30 * 24 * time.Hour

	credRevokeUserDisabled     = "user_disabled"
	credRevokeUserExpired      = "user_expired"
	credRevokeUserQuota        = "user_quota"
	credRevokeUserDeleted      = "user_deleted"
	credRevokeLinkDisabled     = "link_disabled"
	credRevokeLinkExpired      = "link_expired"
	credRevokeLinkDeleted      = "link_deleted"
	credRevokeLinkRotated      = "link_rotated"
	credRevokeNodeUnauthorized = "node_unauthorized"
	credRevokeNodeDeleted      = "node_deleted"
	credRevokeChainRemoved     = "chain_removed"
	credRevokePlanChanged      = "plan_changed"
)

var errTrafficLeakNotFound = errors.New("traffic_leak_not_found")

func validCredRevokeReason(reason string) bool {
	switch reason {
	case credRevokeUserDisabled,
		credRevokeUserExpired,
		credRevokeUserQuota,
		credRevokeUserDeleted,
		credRevokeLinkDisabled,
		credRevokeLinkExpired,
		credRevokeLinkDeleted,
		credRevokeLinkRotated,
		credRevokeNodeUnauthorized,
		credRevokeNodeDeleted,
		credRevokeChainRemoved,
		credRevokePlanChanged:
		return true
	default:
		return false
	}
}

type credTombstone struct {
	GateID          int        `json:"gate_id"`
	GateName        string     `json:"gate_name,omitempty"`
	NodeID          int        `json:"node_id"`
	NodeName        string     `json:"node_name"`
	ChainID         int        `json:"chain_id,omitempty"`
	UserID          int        `json:"user_id"`
	UserName        string     `json:"user_name"`
	UserEmail       string     `json:"user_email"`
	LinkID          int        `json:"link_id"`
	LinkName        string     `json:"link_name"`
	StatsKey        string     `json:"stats_key"`
	Reason          string     `json:"reason"`
	RevokedAt       time.Time  `json:"revoked_at"`
	RevokedRevision int64      `json:"revoked_revision"`
	AppliedAt       *time.Time `json:"applied_at"`
	MeterEpoch      string     `json:"meter_epoch,omitempty"`
	MeterUp         int64      `json:"meter_up,omitempty"`
	MeterDown       int64      `json:"meter_down,omitempty"`
}

type trafficLeakRecord struct {
	GateID          int        `json:"gate_id"`
	GateName        string     `json:"gate_name"`
	NodeID          int        `json:"node_id"`
	NodeName        string     `json:"node_name"`
	ChainID         int        `json:"chain_id,omitempty"`
	UserID          int        `json:"user_id"`
	UserName        string     `json:"user_name"`
	UserEmail       string     `json:"user_email"`
	LinkID          int        `json:"link_id"`
	LinkName        string     `json:"link_name"`
	StatsKey        string     `json:"stats_key"`
	Reason          string     `json:"reason"`
	RevokedAt       time.Time  `json:"revoked_at"`
	RevokedRevision int64      `json:"revoked_revision"`
	AppliedAt       *time.Time `json:"applied_at,omitempty"`
	MeterEpoch      string     `json:"meter_epoch"`
	MeterUp         int64      `json:"meter_up"`
	MeterDown       int64      `json:"meter_down"`
	LeakBytes       int64      `json:"leak_bytes"`
	ThresholdBytes  int64      `json:"threshold_bytes"`
	Active          bool       `json:"active"`
	LastSeenAt      time.Time  `json:"last_seen_at"`
	DismissedAt     *time.Time `json:"dismissed_at"`
	RecoveredAt     *time.Time `json:"recovered_at,omitempty"`
	PendingRecover  bool       `json:"pending_recover,omitempty"`
	RecoverRevision int64      `json:"recover_revision,omitempty"`
}

func trafficLeakResourceKey(gateID int, statsKey string) string {
	return itoa(gateID) + ":" + statsKey
}

func decodeResourceData(m map[string]any, out any) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func gateResourceFilter(kind string, gateID int) func(*ent.ResourceQuery) {
	prefix := itoa(gateID) + ":"
	return func(q *ent.ResourceQuery) {
		q.Where(
			resource.KindEQ(kind),
			resource.Or(resource.OwnerIDEQ(gateID), resource.KeyHasPrefix(prefix)),
		)
	}
}

// revokeUserCredentials 是撤销用户凭据的唯一出口：
// 跳过内部凭据与探针凭据写入墓碑（cred-tombstone），随后统一删除全部传入凭据。
func revokeUserCredentials(ctx context.Context, db *ent.Client, creds []*ent.Credential, reason string) error {
	if db == nil || len(creds) == 0 {
		return nil
	}
	if !validCredRevokeReason(reason) {
		return fmt.Errorf("invalid credential revoke reason: %q", reason)
	}
	seenID := make(map[int]bool, len(creds))
	allIDs := make([]int, 0, len(creds))
	userCreds := make([]*ent.Credential, 0, len(creds))
	var nodeIDs, userIDs, linkIDs []int
	for _, c := range creds {
		if c == nil || c.ID <= 0 || seenID[c.ID] {
			continue
		}
		seenID[c.ID] = true
		allIDs = append(allIDs, c.ID)
		if c.Internal || c.ProbeParentID != nil {
			continue
		}
		userCreds = append(userCreds, c)
		if c.NodeID > 0 {
			nodeIDs = append(nodeIDs, c.NodeID)
		}
		if c.UserID != nil && *c.UserID > 0 {
			userIDs = append(userIDs, *c.UserID)
		}
		if c.LinkID != nil && *c.LinkID > 0 {
			linkIDs = append(linkIDs, *c.LinkID)
		}
	}
	if len(userCreds) > 0 {
		nodeMap := map[int]*ent.Node{}
		gateIDs := make([]int, 0, len(nodeIDs))
		if ids := dedupe(nodeIDs); len(ids) > 0 {
			rows, err := db.Node.Query().Where(node.IDIn(ids...)).All(ctx)
			if err != nil {
				return err
			}
			for _, n := range rows {
				nodeMap[n.ID] = n
				if n.GateID > 0 {
					gateIDs = append(gateIDs, n.GateID)
				}
			}
		}
		gateMap := map[int]*ent.Gate{}
		if ids := dedupe(gateIDs); len(ids) > 0 {
			rows, err := db.Gate.Query().Where(gate.IDIn(ids...)).All(ctx)
			if err != nil {
				return err
			}
			for _, g := range rows {
				gateMap[g.ID] = g
			}
		}
		userMap := map[int]*ent.User{}
		if ids := dedupe(userIDs); len(ids) > 0 {
			rows, err := db.User.Query().Where(user.IDIn(ids...)).All(ctx)
			if err != nil {
				return err
			}
			for _, u := range rows {
				userMap[u.ID] = u
			}
		}
		linkMap := map[int]*ent.Link{}
		if ids := dedupe(linkIDs); len(ids) > 0 {
			rows, err := db.Link.Query().Where(link.IDIn(ids...)).All(ctx)
			if err != nil {
				return err
			}
			for _, l := range rows {
				linkMap[l.ID] = l
			}
		}
		now := time.Now().UTC()
		for _, c := range userCreds {
			n := nodeMap[c.NodeID]
			if n == nil || n.GateID <= 0 || c.StatsKey == "" {
				continue
			}
			tomb := credTombstone{
				GateID:          n.GateID,
				NodeID:          c.NodeID,
				NodeName:        n.Name,
				StatsKey:        c.StatsKey,
				Reason:          reason,
				RevokedAt:       now,
				RevokedRevision: 0,
				AppliedAt:       nil,
				MeterEpoch:      c.MeterEpoch,
				MeterUp:         c.MeterUp,
				MeterDown:       c.MeterDown,
			}
			if g := gateMap[n.GateID]; g != nil {
				tomb.GateName = g.Name
			}
			if c.ChainID != nil {
				tomb.ChainID = *c.ChainID
			}
			if c.UserID != nil {
				tomb.UserID = *c.UserID
				if u := userMap[*c.UserID]; u != nil {
					tomb.UserName = u.Name
					tomb.UserEmail = u.Email
				}
			}
			if c.LinkID != nil {
				tomb.LinkID = *c.LinkID
				if l := linkMap[*c.LinkID]; l != nil {
					tomb.LinkName = l.Name
				}
			}
			tombData, encErr := toMap(tomb)
			if encErr != nil {
				return encErr
			}
			if err := db.Resource.Create().
				SetKind(credTombstoneKind).
				SetKey(trafficLeakResourceKey(n.GateID, c.StatsKey)).
				SetOwnerID(n.GateID).
				SetData(tombData).
				OnConflictColumns(resource.FieldKind, resource.FieldKey).
				UpdateNewValues().
				Exec(ctx); err != nil {
				return err
			}
		}
	}
	if len(allIDs) > 0 {
		if _, err := db.Credential.Delete().Where(credential.IDIn(allIDs...)).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// backfillTombstoneRevisionTx 在 ConfigRevision 递增的同一事务内，
// 将待下发墓碑（revoked_revision == 0）与待恢复泄漏标记回填为本次新版本号。
func backfillTombstoneRevisionTx(ctx context.Context, tx *ent.Tx, gateID int, rev int64) error {
	if tx == nil || gateID <= 0 || rev <= 0 {
		return nil
	}
	q := tx.Resource.Query()
	gateResourceFilter(credTombstoneKind, gateID)(q)
	rows, err := q.All(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		var tomb credTombstone
		if err := decodeResourceData(row.Data, &tomb); err != nil {
			return err
		}
		if tomb.RevokedRevision != 0 {
			continue
		}
		tomb.RevokedRevision = rev
		tombData, encErr := toMap(tomb)
		if encErr != nil {
			return encErr
		}
		if err := row.Update().SetOwnerID(gateID).SetData(tombData).Exec(ctx); err != nil {
			return err
		}
	}
	lq := tx.Resource.Query()
	gateResourceFilter(trafficLeakKind, gateID)(lq)
	leakRows, err := lq.All(ctx)
	if err != nil {
		return err
	}
	for _, row := range leakRows {
		var leak trafficLeakRecord
		if err := decodeResourceData(row.Data, &leak); err != nil {
			return err
		}
		if !leak.PendingRecover || leak.RecoverRevision != 0 {
			continue
		}
		leak.RecoverRevision = rev
		leakData, encErr := toMap(leak)
		if encErr != nil {
			return encErr
		}
		if err := row.Update().SetOwnerID(gateID).SetData(leakData).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// markTombstonesApplied 在心跳或状态确认已应用版本后，为已生效的墓碑打上 applied_at，
// 并清理已重新生成凭据且同步生效的旧活跃泄漏记录。
func (s *Server) markTombstonesApplied(ctx context.Context, gateID int, appliedRevision int64, now time.Time) error {
	if s == nil || s.Store == nil || s.Store.Ent == nil || gateID <= 0 || appliedRevision <= 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	return s.Store.Lock.Do(ctx, "meter:"+itoa(gateID), func(ctx context.Context) error {
		q := s.Store.Ent.Resource.Query()
		gateResourceFilter(credTombstoneKind, gateID)(q)
		rows, err := q.All(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			var tomb credTombstone
			if err := decodeResourceData(row.Data, &tomb); err != nil {
				return err
			}
			if tomb.RevokedRevision > 0 && tomb.RevokedRevision <= appliedRevision && tomb.AppliedAt == nil {
				appliedAt := now
				tomb.AppliedAt = &appliedAt
				tombData, encErr := toMap(tomb)
				if encErr != nil {
					return encErr
				}
				if err := row.Update().SetOwnerID(gateID).SetData(tombData).Exec(ctx); err != nil {
					return err
				}
			}
		}
		return s.clearRecoveredLeaksLocked(ctx, gateID, appliedRevision, now)
	})
}

func (s *Server) clearRecoveredLeaksLocked(ctx context.Context, gateID int, appliedRevision int64, now time.Time) error {
	lq := s.Store.Ent.Resource.Query()
	gateResourceFilter(trafficLeakKind, gateID)(lq)
	leakRows, err := lq.All(ctx)
	if err != nil || len(leakRows) == 0 {
		return err
	}
	g, err := s.Store.Ent.Gate.Get(ctx, gateID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil
		}
		return err
	}
	nodeIDs, err := s.Store.Ent.Node.Query().Where(node.GateIDEQ(gateID)).IDs(ctx)
	if err != nil {
		return err
	}
	type activeKey struct {
		nodeID, userID, linkID int
	}
	activeCreds := map[activeKey]bool{}
	if len(nodeIDs) > 0 && appliedRevision >= g.ConfigRevision {
		creds, err := s.Store.Ent.Credential.Query().
			Where(credential.NodeIDIn(nodeIDs...), credential.InternalEQ(false), credential.ProbeParentIDIsNil(), credential.UserIDNotNil(), credential.LinkIDNotNil()).
			All(ctx)
		if err != nil {
			return err
		}
		for _, c := range creds {
			activeCreds[activeKey{c.NodeID, *c.UserID, *c.LinkID}] = true
		}
	}
	for _, row := range leakRows {
		var leak trafficLeakRecord
		if err := decodeResourceData(row.Data, &leak); err != nil {
			return err
		}
		if !leak.Active {
			continue
		}
		recoveredByRev := leak.PendingRecover && leak.RecoverRevision > 0 && leak.RecoverRevision <= appliedRevision
		recoveredByCred := appliedRevision >= g.ConfigRevision && leak.UserID > 0 && leak.LinkID > 0 && activeCreds[activeKey{leak.NodeID, leak.UserID, leak.LinkID}]
		if !recoveredByRev && !recoveredByCred {
			continue
		}
		recoveredAt := now.UTC()
		leak.Active = false
		leak.LeakBytes = 0
		leak.PendingRecover = false
		leak.RecoverRevision = 0
		leak.RecoveredAt = &recoveredAt
		leakData, encErr := toMap(leak)
		if encErr != nil {
			return encErr
		}
		if err := row.Update().SetOwnerID(gateID).SetData(leakData).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// markTrafficLeakPendingRecover 在同步重新生成用户凭据时标记同位置上的旧活跃泄漏待生效后自清。
func (s *Server) markTrafficLeakPendingRecover(ctx context.Context, created []*ent.Credential, nodes map[int]*ent.Node) error {
	if s == nil || s.Store == nil || s.Store.Ent == nil || len(created) == 0 {
		return nil
	}
	type targetKey struct {
		nodeID, userID, linkID int
	}
	byGate := map[int]map[targetKey]bool{}
	for _, c := range created {
		if c == nil || c.Internal || c.ProbeParentID != nil || c.UserID == nil || c.LinkID == nil {
			continue
		}
		n := nodes[c.NodeID]
		if n == nil || n.GateID <= 0 {
			continue
		}
		if byGate[n.GateID] == nil {
			byGate[n.GateID] = map[targetKey]bool{}
		}
		byGate[n.GateID][targetKey{c.NodeID, *c.UserID, *c.LinkID}] = true
	}
	for gid, targets := range byGate {
		lq := s.Store.Ent.Resource.Query()
		gateResourceFilter(trafficLeakKind, gid)(lq)
		rows, err := lq.All(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			var leak trafficLeakRecord
			if err := decodeResourceData(row.Data, &leak); err != nil {
				return err
			}
			if !leak.Active || !targets[targetKey{leak.NodeID, leak.UserID, leak.LinkID}] {
				continue
			}
			leak.PendingRecover = true
			leak.RecoverRevision = 0
			leakData, encErr := toMap(leak)
			if encErr != nil {
				return encErr
			}
			if err := row.Update().SetOwnerID(gid).SetData(leakData).Exec(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) trafficLeakThresholdBytes(ctx context.Context) int64 {
	mib := defaultTrafficLeakThresholdMiB
	if s != nil && s.Store != nil && s.Store.Ent != nil {
		if rules, err := s.alertRules(ctx); err == nil && rules.TrafficLeakThresholdMiB > 0 {
			mib = rules.TrafficLeakThresholdMiB
		}
	}
	return int64(mib) << 20
}

// collectRevokedMeterSamples 在 meter:<gateID> 锁与计量事务内批量读取未知 stats_key 是否属于已撤销凭据的泄漏，
// 返回待统一排序写入的 resources 变更。
func (s *Server) collectRevokedMeterSamples(ctx context.Context, g *ent.Gate, epoch string, samples []contracts.MeterSample, now time.Time, thresholdBytes int64) ([]meterResourceWrite, error) {
	if g == nil || g.ID <= 0 || len(samples) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(samples))
	byKey := make(map[string]contracts.MeterSample, len(samples))
	for _, sample := range samples {
		if sample.StatsKey == "" {
			continue
		}
		key := trafficLeakResourceKey(g.ID, sample.StatsKey)
		keys = append(keys, key)
		byKey[key] = sample
	}
	if len(keys) == 0 {
		return nil, nil
	}
	tombs, err := loadResourcesByKeys(ctx, s.Store.Ent, credTombstoneKind, keys)
	if err != nil {
		return nil, err
	}
	if len(tombs) == 0 {
		return nil, nil
	}
	tombKeys := make([]string, 0, len(tombs))
	for k := range tombs {
		tombKeys = append(tombKeys, k)
	}
	leaks, err := loadResourcesByKeys(ctx, s.Store.Ent, trafficLeakKind, tombKeys)
	if err != nil {
		return nil, err
	}
	nowUTC := now.UTC()
	var writes []meterResourceWrite
	for _, key := range tombKeys {
		tombRow := tombs[key]
		sample := byKey[key]
		var tomb credTombstone
		if err := decodeResourceData(tombRow.Data, &tomb); err != nil {
			return nil, err
		}
		// 配置尚未下发生效时不判泄漏（ADR 0016）。
		if tomb.RevokedRevision <= 0 || g.AppliedRevision < tomb.RevokedRevision {
			continue
		}
		if tomb.AppliedAt == nil {
			appliedAt := nowUTC
			tomb.AppliedAt = &appliedAt
			tombData, encErr := toMap(tomb)
			if encErr != nil {
				return nil, encErr
			}
			writes = append(writes, meterResourceWrite{
				kind:       credTombstoneKind,
				key:        key,
				ownerID:    g.ID,
				data:       tombData,
				existingID: tombRow.ID,
			})
		}
		leakRow := leaks[key]
		var leak trafficLeakRecord
		hasLeakRow := leakRow != nil
		if hasLeakRow {
			if err := decodeResourceData(leakRow.Data, &leak); err != nil {
				return nil, err
			}
		} else {
			leak = trafficLeakRecord{
				GateID:          g.ID,
				GateName:        firstNonEmpty(g.Name, tomb.GateName),
				NodeID:          tomb.NodeID,
				NodeName:        tomb.NodeName,
				ChainID:         tomb.ChainID,
				UserID:          tomb.UserID,
				UserName:        tomb.UserName,
				UserEmail:       tomb.UserEmail,
				LinkID:          tomb.LinkID,
				LinkName:        tomb.LinkName,
				StatsKey:        tomb.StatsKey,
				Reason:          tomb.Reason,
				RevokedAt:       tomb.RevokedAt,
				RevokedRevision: tomb.RevokedRevision,
				AppliedAt:       tomb.AppliedAt,
				MeterEpoch:      tomb.MeterEpoch,
				MeterUp:         tomb.MeterUp,
				MeterDown:       tomb.MeterDown,
				ThresholdBytes:  thresholdBytes,
			}
		}
		if g.Name != "" {
			leak.GateName = g.Name
		}
		leak.AppliedAt = tomb.AppliedAt
		leak.ThresholdBytes = thresholdBytes

		inGrace := nowUTC.Sub(*tomb.AppliedAt) < trafficLeakGracePeriod
		if inGrace {
			if hasLeakRow && leak.MeterEpoch == epoch && leak.MeterUp == sample.Up && leak.MeterDown == sample.Down {
				continue
			}
			leak.MeterEpoch = epoch
			leak.MeterUp = sample.Up
			leak.MeterDown = sample.Down
			leak.LastSeenAt = nowUTC
			leakData, encErr := toMap(leak)
			if encErr != nil {
				return nil, encErr
			}
			writes = append(writes, meterResourceWrite{kind: trafficLeakKind, key: key, ownerID: g.ID, data: leakData, upsert: true})
			continue
		}

		delta, ok := meterDelta(leak.MeterEpoch, leak.MeterUp, leak.MeterDown, epoch, sample.Up, sample.Down)
		if !ok {
			continue
		}
		if delta == 0 {
			if hasLeakRow && leak.MeterEpoch != epoch {
				leak.MeterEpoch = epoch
				leak.MeterUp = sample.Up
				leak.MeterDown = sample.Down
				leakData, encErr := toMap(leak)
				if encErr != nil {
					return nil, encErr
				}
				writes = append(writes, meterResourceWrite{kind: trafficLeakKind, key: key, ownerID: g.ID, data: leakData, upsert: true})
			}
			continue
		}
		leak.MeterEpoch = epoch
		leak.MeterUp = sample.Up
		leak.MeterDown = sample.Down
		leak.LeakBytes += delta
		leak.LastSeenAt = nowUTC
		if thresholdBytes > 0 && leak.LeakBytes >= thresholdBytes {
			leak.Active = true
			leak.DismissedAt = nil
			leak.RecoveredAt = nil
		}
		leakData, encErr := toMap(leak)
		if encErr != nil {
			return nil, encErr
		}
		writes = append(writes, meterResourceWrite{kind: trafficLeakKind, key: key, ownerID: g.ID, data: leakData, upsert: true})
	}
	return writes, nil
}

type trafficLeakGateItem struct {
	GateID     int       `json:"gate_id"`
	GateName   string    `json:"gate_name"`
	NodeID     int       `json:"node_id"`
	NodeName   string    `json:"node_name"`
	StatsKey   string    `json:"stats_key"`
	Reason     string    `json:"reason"`
	LeakBytes  int64     `json:"leak_bytes"`
	LastSeenAt time.Time `json:"last_seen_at"`
	RevokedAt  time.Time `json:"revoked_at"`
}

type trafficLeakGroup struct {
	UserID     int                   `json:"user_id"`
	UserName   string                `json:"user_name"`
	UserEmail  string                `json:"user_email"`
	LinkID     int                   `json:"link_id"`
	LinkName   string                `json:"link_name"`
	Reason     string                `json:"reason"`
	Reasons    []string              `json:"reasons"`
	LeakBytes  int64                 `json:"leak_bytes"`
	LastSeenAt time.Time             `json:"last_seen_at"`
	Items      []trafficLeakGateItem `json:"items"`
}

func (s *Server) listTrafficLeaks(c *gin.Context) {
	ctx := c.Request.Context()
	rows, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	var active []trafficLeakRecord
	var gateIDs, userIDs, linkIDs, nodeIDs []int
	for _, row := range rows {
		var leak trafficLeakRecord
		if err := decodeResourceData(row.Data, &leak); err != nil {
			failInternal(c, 500, "decode_failed", err)
			return
		}
		if !leak.Active {
			continue
		}
		active = append(active, leak)
		if leak.GateID > 0 {
			gateIDs = append(gateIDs, leak.GateID)
		}
		if leak.UserID > 0 {
			userIDs = append(userIDs, leak.UserID)
		}
		if leak.LinkID > 0 {
			linkIDs = append(linkIDs, leak.LinkID)
		}
		if leak.NodeID > 0 {
			nodeIDs = append(nodeIDs, leak.NodeID)
		}
	}
	gateNames := map[int]string{}
	if ids := dedupe(gateIDs); len(ids) > 0 {
		gs, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(ids...)).Select(gate.FieldID, gate.FieldName).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		for _, g := range gs {
			gateNames[g.ID] = g.Name
		}
	}
	userMap := map[int]*ent.User{}
	if ids := dedupe(userIDs); len(ids) > 0 {
		us, err := s.Store.Ent.User.Query().Where(user.IDIn(ids...)).Select(user.FieldID, user.FieldName, user.FieldEmail).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		for _, u := range us {
			userMap[u.ID] = u
		}
	}
	linkNames := map[int]string{}
	if ids := dedupe(linkIDs); len(ids) > 0 {
		ls, err := s.Store.Ent.Link.Query().Where(link.IDIn(ids...)).Select(link.FieldID, link.FieldName).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		for _, l := range ls {
			linkNames[l.ID] = l.Name
		}
	}
	nodeNames := map[int]string{}
	if ids := dedupe(nodeIDs); len(ids) > 0 {
		ns, err := s.Store.Ent.Node.Query().Where(node.IDIn(ids...)).Select(node.FieldID, node.FieldName).All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		for _, n := range ns {
			nodeNames[n.ID] = n.Name
		}
	}

	type groupKey struct {
		userID, linkID int
	}
	groupsMap := map[groupKey]*trafficLeakGroup{}
	reasonSeen := map[groupKey]map[string]bool{}
	for _, leak := range active {
		k := groupKey{leak.UserID, leak.LinkID}
		g := groupsMap[k]
		if g == nil {
			uName, uEmail := leak.UserName, leak.UserEmail
			if u := userMap[leak.UserID]; u != nil {
				uName = firstNonEmpty(u.Name, uName)
				uEmail = firstNonEmpty(u.Email, uEmail)
			}
			lName := firstNonEmpty(linkNames[leak.LinkID], leak.LinkName)
			g = &trafficLeakGroup{
				UserID:    leak.UserID,
				UserName:  uName,
				UserEmail: uEmail,
				LinkID:    leak.LinkID,
				LinkName:  lName,
				Reasons:   []string{},
				Items:     []trafficLeakGateItem{},
			}
			groupsMap[k] = g
			reasonSeen[k] = map[string]bool{}
		}
		if leak.Reason != "" && !reasonSeen[k][leak.Reason] {
			reasonSeen[k][leak.Reason] = true
			g.Reasons = append(g.Reasons, leak.Reason)
			if g.Reason == "" {
				g.Reason = leak.Reason
			}
		}
		g.LeakBytes += leak.LeakBytes
		if leak.LastSeenAt.After(g.LastSeenAt) {
			g.LastSeenAt = leak.LastSeenAt
			if leak.Reason != "" {
				g.Reason = leak.Reason
			}
		}
		g.Items = append(g.Items, trafficLeakGateItem{
			GateID:     leak.GateID,
			GateName:   firstNonEmpty(gateNames[leak.GateID], leak.GateName, "VPS #"+itoa(leak.GateID)),
			NodeID:     leak.NodeID,
			NodeName:   firstNonEmpty(nodeNames[leak.NodeID], leak.NodeName),
			StatsKey:   leak.StatsKey,
			Reason:     leak.Reason,
			LeakBytes:  leak.LeakBytes,
			LastSeenAt: leak.LastSeenAt,
			RevokedAt:  leak.RevokedAt,
		})
	}
	out := make([]trafficLeakGroup, 0, len(groupsMap))
	for _, g := range groupsMap {
		sort.Slice(g.Items, func(i, j int) bool {
			if g.Items[i].GateID != g.Items[j].GateID {
				return g.Items[i].GateID < g.Items[j].GateID
			}
			return g.Items[i].StatsKey < g.Items[j].StatsKey
		})
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastSeenAt.Equal(out[j].LastSeenAt) {
			return out[i].LastSeenAt.After(out[j].LastSeenAt)
		}
		if out[i].UserID != out[j].UserID {
			return out[i].UserID < out[j].UserID
		}
		return out[i].LinkID < out[j].LinkID
	})
	c.JSON(200, gin.H{"items": out})
}

func (s *Server) dismissTrafficLeak(c *gin.Context) {
	gateID := atoiOr(c.Param("gateID"))
	statsKey := strings.TrimSpace(c.Param("statsKey"))
	if gateID <= 0 || statsKey == "" || len(statsKey) > 200 {
		failure(c, 400, "invalid_request")
		return
	}
	ctx := c.Request.Context()
	found, err := s.dismissGateTrafficLeaks(ctx, gateID, []string{statsKey}, time.Now().UTC())
	if err != nil {
		failInternal(c, 500, "dismiss_failed", err)
		return
	}
	if found == 0 {
		failure(c, 404, errTrafficLeakNotFound.Error())
		return
	}
	s.audit(c, "traffic_leak.dismiss", "traffic_leak:"+itoa(gateID)+":"+statsKey, "ok")
	c.JSON(200, gin.H{"ok": true, "dismissed": found})
}

func (s *Server) batchDismissTrafficLeaks(c *gin.Context) {
	var req struct {
		Items []struct {
			GateID   int    `json:"gate_id"`
			StatsKey string `json:"stats_key"`
		} `json:"items"`
	}
	if !bind(c, &req) {
		return
	}
	if len(req.Items) == 0 || len(req.Items) > 5000 {
		failure(c, 400, "invalid_request")
		return
	}
	byGate := map[int][]string{}
	seenByGate := map[int]map[string]bool{}
	var gateIDs []int
	for _, item := range req.Items {
		key := strings.TrimSpace(item.StatsKey)
		if item.GateID <= 0 || key == "" || len(key) > 200 {
			failure(c, 400, "invalid_request")
			return
		}
		if seenByGate[item.GateID] == nil {
			seenByGate[item.GateID] = map[string]bool{}
			gateIDs = append(gateIDs, item.GateID)
		}
		if !seenByGate[item.GateID][key] {
			seenByGate[item.GateID][key] = true
			byGate[item.GateID] = append(byGate[item.GateID], key)
		}
	}
	// 按 gateID 升序加锁，避免并发批量忽略产生跨锁死锁。
	slices.Sort(gateIDs)
	ctx := c.Request.Context()
	now := time.Now().UTC()
	dismissed := 0
	for _, gid := range gateIDs {
		n, err := s.dismissGateTrafficLeaks(ctx, gid, byGate[gid], now)
		if err != nil {
			failInternal(c, 500, "dismiss_failed", err)
			return
		}
		dismissed += n
	}
	s.audit(c, "traffic_leak.dismiss_batch", "traffic_leaks:"+itoa(dismissed), "ok")
	c.JSON(200, gin.H{"ok": true, "dismissed": dismissed})
}

func (s *Server) dismissGateTrafficLeaks(ctx context.Context, gateID int, statsKeys []string, now time.Time) (int, error) {
	dismissed := 0
	err := s.Store.Lock.Do(ctx, "meter:"+itoa(gateID), func(ctx context.Context) error {
		for _, statsKey := range statsKeys {
			key := trafficLeakResourceKey(gateID, statsKey)
			row, err := s.Store.Ent.Resource.Query().
				Where(resource.KindEQ(trafficLeakKind), resource.KeyEQ(key)).
				Only(ctx)
			if ent.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			var leak trafficLeakRecord
			if err := decodeResourceData(row.Data, &leak); err != nil {
				return err
			}
			dismissedAt := now.UTC()
			leak.LeakBytes = 0
			leak.Active = false
			leak.DismissedAt = &dismissedAt
			leak.PendingRecover = false
			leak.RecoverRevision = 0
			leakData, encErr := toMap(leak)
			if encErr != nil {
				return encErr
			}
			if err := row.Update().SetOwnerID(gateID).SetData(leakData).Exec(ctx); err != nil {
				return err
			}
			dismissed++
		}
		return nil
	})
	return dismissed, err
}

func (s *Server) trafficLeakAlertConditions(ctx context.Context, now time.Time) ([]alertCondition, error) {
	rows, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(trafficLeakKind)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Select(gate.FieldID, gate.FieldName).All(ctx)
	if err != nil {
		return nil, err
	}
	activeGates := make(map[int]string, len(gates))
	for _, g := range gates {
		activeGates[g.ID] = g.Name
	}
	var out []alertCondition
	for _, row := range rows {
		var leak trafficLeakRecord
		if err := decodeResourceData(row.Data, &leak); err != nil {
			return nil, err
		}
		gName, gateActive := activeGates[leak.GateID]
		href := "/gates?gate=" + itoa(leak.GateID)
		updatedAt := leak.LastSeenAt
		if updatedAt.IsZero() {
			updatedAt = now
		}
		gateLabel := firstNonEmpty(gName, leak.GateName, "VPS #"+itoa(leak.GateID))
		userLabel := firstNonEmpty(leak.UserName, leak.UserEmail, "用户 #"+itoa(leak.UserID))
		linkLabel := firstNonEmpty(leak.LinkName, "链接 #"+itoa(leak.LinkID))
		a := newAlert(
			updatedAt,
			alertTrafficLeak,
			"",
			"gate",
			leak.GateID,
			gateLabel,
			"VPS「"+gateLabel+"」检测到已撤销凭据流量泄漏",
			fmt.Sprintf("%s（%s）累计泄漏 %s", userLabel, linkLabel, subgroup.FormatBytes(leak.LeakBytes)),
			href,
		)
		a.ID = alertTrafficLeak + ":gate:" + itoa(leak.GateID) + ":" + leak.StatsKey
		// ADR 0041 脱敏：Telegram 通知仅含对象类型、编号与超额字节，不输出名称/备注。
		if leak.UserID > 0 {
			a.notifyName = fmt.Sprintf("VPS #%d 用户 #%d", leak.GateID, leak.UserID)
		} else {
			a.notifyName = "VPS #" + itoa(leak.GateID)
		}
		if !gateActive {
			a.silent = true
		} else if leak.Active {
			a.Severity = "warning"
			a.message = "已撤销凭据流量泄漏 " + subgroup.FormatBytes(leak.LeakBytes)
		} else if leak.DismissedAt == nil && leak.RecoveredAt == nil {
			// 宽限期或未触发过确定性恢复时不发送恢复通知（ADR 0045）。
			a.silent = true
		}
		out = append(out, a)
	}
	return out, nil
}

// pruneTrafficLeakData 在安全保留期内按 ID 游标分页清理已生效超 30 天的凭据墓碑与休眠超 30 天的泄漏记录。
// applied_at == nil（离线从未生效）的凭据墓碑永不清理。
func (s *Server) pruneTrafficLeakData(ctx context.Context, now time.Time) error {
	var firstErr error
	batch := s.pruneBatchSize()

	lastTombID := 0
	for {
		tombRows, err := s.Store.Ent.Resource.Query().
			Where(resource.KindEQ(credTombstoneKind), resource.IDGT(lastTombID)).
			Order(ent.Asc(resource.FieldID)).
			Limit(batch).
			All(ctx)
		if err != nil {
			return err
		}
		if len(tombRows) == 0 {
			break
		}
		var expiredTombIDs []int
		for _, row := range tombRows {
			lastTombID = row.ID
			var tomb credTombstone
			if err := decodeResourceData(row.Data, &tomb); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if tomb.AppliedAt != nil && now.Sub(*tomb.AppliedAt) > trafficLeakRetention {
				expiredTombIDs = append(expiredTombIDs, row.ID)
			}
		}
		if len(expiredTombIDs) > 0 {
			if _, err := s.Store.Ent.Resource.Delete().Where(resource.IDIn(expiredTombIDs...)).Exec(ctx); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if len(tombRows) < batch {
			break
		}
	}

	lastLeakID := 0
	for {
		leakRows, err := s.Store.Ent.Resource.Query().
			Where(resource.KindEQ(trafficLeakKind), resource.IDGT(lastLeakID)).
			Order(ent.Asc(resource.FieldID)).
			Limit(batch).
			All(ctx)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return firstErr
		}
		if len(leakRows) == 0 {
			break
		}
		var expiredLeakIDs []int
		for _, row := range leakRows {
			lastLeakID = row.ID
			var leak trafficLeakRecord
			if err := decodeResourceData(row.Data, &leak); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if leak.Active {
				continue
			}
			inactiveAt := leak.LastSeenAt
			if leak.DismissedAt != nil && leak.DismissedAt.After(inactiveAt) {
				inactiveAt = *leak.DismissedAt
			}
			if leak.RecoveredAt != nil && leak.RecoveredAt.After(inactiveAt) {
				inactiveAt = *leak.RecoveredAt
			}
			if inactiveAt.IsZero() {
				inactiveAt = row.CreatedAt
			}
			if now.Sub(inactiveAt) > trafficLeakRetention {
				expiredLeakIDs = append(expiredLeakIDs, row.ID)
			}
		}
		if len(expiredLeakIDs) > 0 {
			if _, err := s.Store.Ent.Resource.Delete().Where(resource.IDIn(expiredLeakIDs...)).Exec(ctx); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if len(leakRows) < batch {
			break
		}
	}
	return firstErr
}

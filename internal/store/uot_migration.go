package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

// Migration: uot-endpoints (2026120401)
//
// Changes:
//   - Nodes table gains enum `role` (client/relay, default client) and nullable `port` (preserving UNIQUE(gate_id, port) for multiple NULL relay rows).
//   - Exits table gains `pin_mode` (unrestricted/pinned/pending_rebind), `pinned_gate_id`, `pinned_gate_name`, `policy_version`, `expires_at`, `billing_note`.
//   - Gates table gains `expires_at`, `billing_note`.
//   - Upgrades `resources` (`kind = "gate-uot"`) from single-entry keys (`<exitID>`) to shared receiver keys (`<exitID>:<nodeID>`) with per-entry credentials (`entries[]`) and explicit probe keys (`probe:<entryID>:<nodeID>`).
//
// Authority:
//   - Ent schemas (`node.go`, `exit.go`, `gate.go`) own relational schema via Atlas migrations; `resources` (`kind = "gate-uot"`) remains authoritative for UoT receiver endpoints.
//
// Backfill & Idempotency:
//   - Formal legacy rows without `:` in `key` are upgraded to `<exitID>:<nodeID>` (or merged by `entry_id` if already present) and bound to existing formal internal credentials (`stats_key = "exitx-<exitID>"`) without modifying or deleting any `Credential` row.
//   - Expired legacy `probe` rows are removed from `resources`; unexpired active `probe` rows are preserved under `probe:<entryID>:<nodeID>`.
//   - Rows whose `key` already contains `:` (`probe:*` or `<exitID>:<nodeID>` without top-level legacy `entry_id`) are skipped on repeated runs.
//
// Rollback / Downgrade:
//   - Schema/version rollback is blocked by `SchemaVersion` guard; pre-upgrade snapshots remain recoverable via backup prior to applying migrations.
//
// Impact:
//   - Runs once inside startup migration transaction; zero downtime for existing credentials or active node listeners.

type uotMigrationEntry struct {
	EntryID            int    `json:"entry_id"`
	UserKey            string `json:"user_key"`
	CredentialID       int    `json:"credential_id,omitempty"`
	StatsKey           string `json:"stats_key,omitempty"`
	ReceiverRevision   int64  `json:"receiver_revision,omitempty"`
	Ready              bool   `json:"ready,omitempty"`
	DrainUntilRevision int64  `json:"drain_until_revision,omitempty"`
}

type uotMigrationRaw struct {
	ExitID           int                 `json:"exit_id"`
	NodeID           int                 `json:"node_id"`
	EntryID          int                 `json:"entry_id"`
	GateID           int                 `json:"gate_id"`
	Port             int                 `json:"port"`
	ServerKey        string              `json:"server_key"`
	UserKey          string              `json:"user_key"`
	ReceiverRevision int64               `json:"receiver_revision,omitempty"`
	Ready            bool                `json:"ready,omitempty"`
	Probe            bool                `json:"probe,omitempty"`
	Expires          time.Time           `json:"expires,omitempty"`
	ProbeExpires     time.Time           `json:"probe_expires,omitempty"`
	ProbeUserKey     string              `json:"probe_user_key,omitempty"`
	ProbeStatsKey    string              `json:"probe_stats_key,omitempty"`
	CredentialID     int                 `json:"credential_id,omitempty"`
	Entries          []uotMigrationEntry `json:"entries,omitempty"`
}

func uotMigrationMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal uot migration payload: %w", err)
	}
	out := map[string]any{}
	if err = json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("unmarshal uot migration payload: %w", err)
	}
	return out, nil
}

func (s *Store) migrateUoTEndpoints(ctx context.Context) error {
	rows, err := s.Ent.Resource.Query().Where(resource.KindEQ("gate-uot")).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.Ent.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now()
	for _, row := range rows {
		rawBytes, err := json.Marshal(row.Data)
		if err != nil {
			return err
		}
		var d uotMigrationRaw
		if err = json.Unmarshal(rawBytes, &d); err != nil {
			return err
		}
		// Skip already-migrated records cleanly on repeated runs.
		if strings.HasPrefix(row.Key, "probe:") {
			continue
		}
		if strings.Contains(row.Key, ":") && d.EntryID == 0 {
			continue
		}
		if d.Probe {
			exp := d.Expires
			if !d.ProbeExpires.IsZero() {
				exp = d.ProbeExpires
			}
			if exp.IsZero() || !exp.After(now) {
				// Only delete expired probe resource row; NEVER delete Credential rows.
				if err = tx.Resource.DeleteOneID(row.ID).Exec(ctx); err != nil {
					return err
				}
				continue
			}
			probeKey := fmt.Sprintf("probe:%d:%d", d.EntryID, d.NodeID)
			statsKey := d.ProbeStatsKey
			if statsKey == "" {
				statsKey = fmt.Sprintf("uot-probe-%d", d.ExitID)
			}
			userKey := d.ProbeUserKey
			if userKey == "" {
				userKey = d.UserKey
			}
			newData := map[string]any{
				"probe":           true,
				"probe_expires":   exp,
				"probe_user_key":  userKey,
				"probe_stats_key": statsKey,
				"credential_id":   d.CredentialID,
				"exit_id":         d.ExitID,
				"node_id":         d.NodeID,
				"entry_id":        d.EntryID,
				"gate_id":         d.GateID,
				"port":            d.Port,
				"server_key":      d.ServerKey,
			}
			existing, err := tx.Resource.Query().Where(resource.KindEQ("gate-uot"), resource.KeyEQ(probeKey)).First(ctx)
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
			if existing != nil && existing.ID != row.ID {
				if err = tx.Resource.DeleteOneID(row.ID).Exec(ctx); err != nil {
					return err
				}
				continue
			}
			if err = tx.Resource.UpdateOneID(row.ID).SetKey(probeKey).SetOwnerID(d.GateID).SetData(newData).Exec(ctx); err != nil {
				return err
			}
			continue
		}

		// Legacy formal gate-uot row: key was <exitID>.
		if d.ExitID <= 0 || d.NodeID <= 0 || d.EntryID <= 0 || d.GateID <= 0 {
			return fmt.Errorf("invalid legacy gate-uot resource id=%d key=%q", row.ID, row.Key)
		}
		statsKey := "exitx-" + strconv.Itoa(d.ExitID)
		credID := d.CredentialID
		cred, err := tx.Credential.Query().Where(credential.StatsKeyEQ(statsKey)).First(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return err
		}
		if cred != nil {
			credID = cred.ID
			statsKey = cred.StatsKey
		}
		newEntry := uotMigrationEntry{
			EntryID:          d.EntryID,
			UserKey:          d.UserKey,
			CredentialID:     credID,
			StatsKey:         statsKey,
			ReceiverRevision: d.ReceiverRevision,
			Ready:            d.Ready,
		}
		formalKey := fmt.Sprintf("%d:%d", d.ExitID, d.NodeID)
		existing, err := tx.Resource.Query().Where(resource.KindEQ("gate-uot"), resource.KeyEQ(formalKey)).First(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return err
		}
		if existing != nil && existing.ID != row.ID {
			exBytes, err := json.Marshal(existing.Data)
			if err != nil {
				return err
			}
			var target uotMigrationRaw
			if err = json.Unmarshal(exBytes, &target); err != nil {
				return err
			}
			found := false
			for _, cur := range target.Entries {
				if cur.EntryID == newEntry.EntryID {
					found = true
					break
				}
			}
			if !found {
				target.Entries = append(target.Entries, newEntry)
				targetData, mapErr := uotMigrationMap(target)
				if mapErr != nil {
					return mapErr
				}
				if err = tx.Resource.UpdateOneID(existing.ID).SetData(targetData).Exec(ctx); err != nil {
					return err
				}
			}
			if err = tx.Resource.DeleteOneID(row.ID).Exec(ctx); err != nil {
				return err
			}
			continue
		}
		newPayload := uotMigrationRaw{
			ExitID:    d.ExitID,
			NodeID:    d.NodeID,
			GateID:    d.GateID,
			Port:      d.Port,
			ServerKey: d.ServerKey,
			Entries:   []uotMigrationEntry{newEntry},
		}
		newData, mapErr := uotMigrationMap(newPayload)
		if mapErr != nil {
			return mapErr
		}
		if err = tx.Resource.UpdateOneID(row.ID).SetKey(formalKey).SetOwnerID(d.GateID).SetData(newData).Exec(ctx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

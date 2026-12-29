package center

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/credential"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
)

const uotResourceKind = "gate-uot"
const uotMethod = "2022-blake3-aes-128-gcm"
const uotProbePrefix = "probe:"
const uotProvisioningTTL = 5 * time.Minute

type uotEntry struct {
	EntryID            int        `json:"entry_id"`
	UserKey            string     `json:"user_key"`
	CredentialID       int        `json:"credential_id,omitempty"`
	StatsKey           string     `json:"stats_key,omitempty"`
	ReceiverRevision   int64      `json:"receiver_revision,omitempty"`
	Ready              bool       `json:"ready,omitempty"`
	DrainUntilRevision int64      `json:"drain_until_revision,omitempty"`
	ProvisioningAt     *time.Time `json:"provisioning_at,omitempty"`
}

type uotEndpoint struct {
	ExitID        int        `json:"exit_id"`
	NodeID        int        `json:"node_id"`
	GateID        int        `json:"gate_id"`
	Port          int        `json:"port"`
	ServerKey     string     `json:"server_key"`
	Entries       []uotEntry `json:"entries,omitempty"`
	Probe         bool       `json:"probe,omitempty"`
	ProbeExpires  time.Time  `json:"probe_expires,omitempty"`
	ProbeUserKey  string     `json:"probe_user_key,omitempty"`
	ProbeStatsKey string     `json:"probe_stats_key,omitempty"`
	EntryID       int        `json:"entry_id,omitempty"`
	CredentialID  int        `json:"credential_id,omitempty"`
}

func uotFormalKey(exitID, nodeID int) string {
	return itoa(exitID) + ":" + itoa(nodeID)
}

func uotProbeKey(entryID, nodeID int) string {
	return fmt.Sprintf("%s%d:%d", uotProbePrefix, entryID, nodeID)
}

func uotEntryStatsKey(exitID, nodeID, entryID int) string {
	return fmt.Sprintf("exitx-%d-n%d-g%d", exitID, nodeID, entryID)
}

func uotExitCredentialPrefix(exitID int) string {
	return fmt.Sprintf("exitx-%d-n", exitID)
}

func uotEntryCredentialSuffix(entryID int) string {
	return fmt.Sprintf("-g%d", entryID)
}

func (p *uotEndpoint) findEntry(entryID int) (int, *uotEntry) {
	if p == nil {
		return -1, nil
	}
	for i := range p.Entries {
		if p.Entries[i].EntryID == entryID {
			return i, &p.Entries[i]
		}
	}
	return -1, nil
}

func readUoT(ctx context.Context, db *ent.Client, eid, nid int) (*uotEndpoint, error) {
	row, err := db.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.KeyEQ(uotFormalKey(eid, nid))).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeUoT(row)
}

func decodeUoT(row *ent.Resource) (*uotEndpoint, error) {
	var p uotEndpoint
	if err := decodeResource(row, &p); err != nil {
		return nil, err
	}
	if p.Port < 1024 || p.Port > 65535 || p.ServerKey == "" || p.NodeID <= 0 || p.GateID <= 0 {
		return nil, errors.New("invalid internal UDP transport")
	}
	if p.Probe {
		if row.Key != uotProbeKey(p.EntryID, p.NodeID) || row.OwnerID != p.GateID || p.EntryID <= 0 || p.EntryID == p.GateID || p.ProbeUserKey == "" || p.ProbeStatsKey == "" || p.ProbeExpires.IsZero() {
			return nil, errors.New("invalid internal UDP probe transport")
		}
		return &p, nil
	}
	if p.ExitID <= 0 || row.Key != uotFormalKey(p.ExitID, p.NodeID) || row.OwnerID != p.GateID || len(p.Entries) == 0 {
		return nil, errors.New("invalid internal UDP transport")
	}
	for _, entry := range p.Entries {
		if entry.EntryID <= 0 || entry.EntryID == p.GateID || entry.UserKey == "" || entry.StatsKey == "" {
			return nil, errors.New("invalid internal UDP transport entry")
		}
	}
	return &p, nil
}

func (s *Server) uotCapability(ctx context.Context, gid int) (bool, error) {
	caps, err := s.Store.Tasks.Capabilities(ctx, gid)
	if errors.Is(err, taskqueue.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return caps.ConfigFeatures[contracts.ConfigUoT] >= 1 && caps.ConfigFeatures[contracts.ConfigOutboundBridges] >= 1, nil
}

func (s *Server) revealUoTKey(sealed string) (string, error) {
	plain, err := s.reveal(sealed)
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(plain)
	if err != nil || len(raw) != 16 {
		return "", errors.New("invalid internal transport key")
	}
	return plain, nil
}

func (s *Server) uotKeysFor(serverSealed, userSealed string) (string, string, error) {
	server, err := s.revealUoTKey(serverSealed)
	if err != nil {
		return "", "", err
	}
	user, err := s.revealUoTKey(userSealed)
	if err != nil {
		return "", "", err
	}
	return server, user, nil
}

func (s *Server) uotEntryKeys(p *uotEndpoint, entryID int) (string, string, error) {
	_, entry := p.findEntry(entryID)
	if entry == nil {
		return "", "", errors.New("未找到入口的内部 UDP 中转条目")
	}
	return s.uotKeysFor(p.ServerKey, entry.UserKey)
}

func (s *Server) sealNewUoTKey() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return s.seal(base64.StdEncoding.EncodeToString(raw))
}

func (s *Server) ensureUoTEntryCredentialTx(ctx context.Context, tx *ent.Tx, n *ent.Node, statsKey string) (*ent.Credential, error) {
	cred, err := tx.Credential.Query().Where(credential.NodeIDEQ(n.ID), credential.StatsKeyEQ(statsKey), credential.InternalEQ(true)).Only(ctx)
	if err == nil {
		return cred, nil
	}
	if !ent.IsNotFound(err) {
		return nil, err
	}
	proto := n.Protocol
	if proto == "" {
		proto = "shadowsocks"
	}
	id, password := newSecret(proto)
	return tx.Credential.Create().SetNodeID(n.ID).SetStatsKey(statsKey).SetUUID(id).SetPassword(password).SetInternal(true).Save(ctx)
}

// upsertUoTEntryTx ensures a formal (exitID, nodeID, entryID) entry and its internal
// credential exist atomically with the target Gate revision bump.
func (s *Server) upsertUoTEntryTx(ctx context.Context, tx *ent.Tx, exitID int, n *ent.Node, target *ent.Gate, entryID int, provisioning bool) (*uotEndpoint, uotEntry, bool, error) {
	key := uotFormalKey(exitID, n.ID)
	row, err := tx.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.KeyEQ(key)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, uotEntry{}, false, err
	}
	if row == nil {
		own, err := s.gateOwnPortsDB(ctx, tx.Client(), target)
		if err != nil {
			return nil, uotEntry{}, false, err
		}
		port, err := pickPort(own, foreignPorts(target, own))
		if err != nil {
			return nil, uotEntry{}, false, err
		}
		server, err := s.sealNewUoTKey()
		if err != nil {
			return nil, uotEntry{}, false, err
		}
		user, err := s.sealNewUoTKey()
		if err != nil {
			return nil, uotEntry{}, false, err
		}
		statsKey := uotEntryStatsKey(exitID, n.ID, entryID)
		cred, err := s.ensureUoTEntryCredentialTx(ctx, tx, n, statsKey)
		if err != nil {
			return nil, uotEntry{}, false, err
		}
		rev := target.ConfigRevision + 1
		var provAt *time.Time
		if provisioning {
			now := time.Now().UTC()
			provAt = &now
		}
		entry := uotEntry{
			EntryID:          entryID,
			UserKey:          user,
			CredentialID:     cred.ID,
			StatsKey:         cred.StatsKey,
			ReceiverRevision: rev,
			ProvisioningAt:   provAt,
		}
		p := uotEndpoint{
			ExitID:    exitID,
			NodeID:    n.ID,
			GateID:    target.ID,
			Port:      port,
			ServerKey: server,
			Entries:   []uotEntry{entry},
		}
		pData, encErr := toMap(p)
		if encErr != nil {
			return nil, uotEntry{}, false, encErr
		}
		if err = tx.Resource.Create().SetKind(uotResourceKind).SetKey(key).SetOwnerID(target.ID).SetData(pData).Exec(ctx); err != nil {
			return nil, uotEntry{}, false, err
		}
		if err = advanceOperationRevision(ctx, tx, target.ID); err != nil {
			return nil, uotEntry{}, false, err
		}
		return &p, entry, true, nil
	}

	p, err := decodeUoT(row)
	if err != nil {
		return nil, uotEntry{}, false, err
	}
	idx, existing := p.findEntry(entryID)
	if existing != nil {
		statsKey := existing.StatsKey
		if statsKey == "" {
			statsKey = uotEntryStatsKey(exitID, n.ID, entryID)
		}
		cred, err := s.ensureUoTEntryCredentialTx(ctx, tx, n, statsKey)
		if err != nil {
			return nil, uotEntry{}, false, err
		}
		changed, bumped := false, false
		if existing.CredentialID != cred.ID {
			existing.CredentialID = cred.ID
			changed = true
		}
		if existing.StatsKey != cred.StatsKey {
			existing.StatsKey = cred.StatsKey
			changed = true
		}
		if existing.DrainUntilRevision > 0 {
			existing.DrainUntilRevision = 0
			changed = true
		}
		if !existing.Ready && existing.ReceiverRevision == 0 {
			existing.ReceiverRevision = target.ConfigRevision + 1
			changed = true
			bumped = true
		}
		if provisioning {
			now := time.Now().UTC()
			existing.ProvisioningAt = &now
			changed = true
		}
		if changed {
			p.Entries[idx] = *existing
			pData, encErr := toMap(p)
			if encErr != nil {
				return nil, uotEntry{}, false, encErr
			}
			if err = tx.Resource.UpdateOneID(row.ID).SetData(pData).Exec(ctx); err != nil {
				return nil, uotEntry{}, false, err
			}
			if bumped {
				if err = advanceOperationRevision(ctx, tx, target.ID); err != nil {
					return nil, uotEntry{}, false, err
				}
			}
		}
		return p, p.Entries[idx], bumped, nil
	}

	user, err := s.sealNewUoTKey()
	if err != nil {
		return nil, uotEntry{}, false, err
	}
	statsKey := uotEntryStatsKey(exitID, n.ID, entryID)
	cred, err := s.ensureUoTEntryCredentialTx(ctx, tx, n, statsKey)
	if err != nil {
		return nil, uotEntry{}, false, err
	}
	rev := target.ConfigRevision + 1
	var provAt *time.Time
	if provisioning {
		now := time.Now().UTC()
		provAt = &now
	}
	entry := uotEntry{
		EntryID:          entryID,
		UserKey:          user,
		CredentialID:     cred.ID,
		StatsKey:         cred.StatsKey,
		ReceiverRevision: rev,
		ProvisioningAt:   provAt,
	}
	p.Entries = append(p.Entries, entry)
	pData, encErr := toMap(p)
	if encErr != nil {
		return nil, uotEntry{}, false, encErr
	}
	if err = tx.Resource.UpdateOneID(row.ID).SetData(pData).Exec(ctx); err != nil {
		return nil, uotEntry{}, false, err
	}
	if err = advanceOperationRevision(ctx, tx, target.ID); err != nil {
		return nil, uotEntry{}, false, err
	}
	return p, entry, true, nil
}

func (s *Server) clearUoTEntryProvisioningTx(ctx context.Context, tx *ent.Tx, exitID, nodeID, entryID int) error {
	row, err := tx.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.KeyEQ(uotFormalKey(exitID, nodeID))).Only(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := decodeUoT(row)
	if err != nil {
		return err
	}
	idx, entry := p.findEntry(entryID)
	if entry == nil || entry.ProvisioningAt == nil {
		return nil
	}
	entry.ProvisioningAt = nil
	p.Entries[idx] = *entry
	pData, encErr := toMap(p)
	if encErr != nil {
		return encErr
	}
	return tx.Resource.UpdateOneID(row.ID).SetData(pData).Exec(ctx)
}

func (s *Server) deleteUnusedUoTCredential(ctx context.Context, c *ent.Credential) (bool, error) {
	if c == nil {
		return false, nil
	}
	n, err := s.Store.Ent.Node.Get(ctx, c.NodeID)
	if ent.IsNotFound(err) {
		if delErr := s.Store.Ent.Credential.DeleteOneID(c.ID).Exec(ctx); delErr != nil && !ent.IsNotFound(delErr) {
			return false, delErr
		}
		return true, nil
	}
	if err != nil {
		return false, err
	}
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err = lockGateAnyStatus(ctx, tx.Client(), n.GateID); err != nil {
		return false, err
	}
	rows, err := tx.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.OwnerIDEQ(n.GateID)).All(ctx)
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		p, dErr := decodeUoT(row)
		if dErr != nil {
			return false, dErr
		}
		if p.Probe {
			continue
		}
		for _, entry := range p.Entries {
			if entry.StatsKey == c.StatsKey || entry.CredentialID == c.ID {
				return false, nil
			}
		}
	}
	if err = tx.Credential.DeleteOneID(c.ID).Exec(ctx); err != nil && !ent.IsNotFound(err) {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// syncUoT synchronizes shared multi-entry UoT receivers and returns desired internal
// credential stats keys (including draining entries) plus receiver Gate IDs that changed.
func (s *Server) syncUoT(ctx context.Context, exits []*ent.Exit) ([]int, map[string]int, error) {
	exitsCache := map[int]*ent.Exit{}
	for _, e := range exits {
		if e != nil {
			exitsCache[e.ID] = e
		}
	}
	getExit := func(id int) (*ent.Exit, error) {
		if e, ok := exitsCache[id]; ok {
			return e, nil
		}
		e, err := s.Store.Ent.Exit.Get(ctx, id)
		if ent.IsNotFound(err) {
			exitsCache[id] = nil
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		exitsCache[id] = e
		return e, nil
	}

	desiredTriples := map[[3]int]bool{}
	nodesCache := map[int]*ent.Node{}
	getNode := func(id int) (*ent.Node, error) {
		if n, ok := nodesCache[id]; ok {
			return n, nil
		}
		n, err := s.Store.Ent.Node.Get(ctx, id)
		if ent.IsNotFound(err) {
			nodesCache[id] = nil
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		nodesCache[id] = n
		return n, nil
	}

	gatesActiveCache := map[int]bool{}
	isGateActive := func(gid int) (bool, error) {
		if gid <= 0 {
			return false, nil
		}
		if active, ok := gatesActiveCache[gid]; ok {
			return active, nil
		}
		g, err := s.Store.Ent.Gate.Get(ctx, gid)
		if ent.IsNotFound(err) {
			gatesActiveCache[gid] = false
			return false, nil
		}
		if err != nil {
			return false, err
		}
		active := g.Status == gate.StatusActive
		gatesActiveCache[gid] = active
		return active, nil
	}

	capsCache := map[int]bool{}
	hasUoTCap := func(gid int) (bool, error) {
		if v, ok := capsCache[gid]; ok {
			return v, nil
		}
		v, err := s.uotCapability(ctx, gid)
		if err != nil {
			return false, err
		}
		capsCache[gid] = v
		return v, nil
	}

	allBindings, err := s.Store.Ent.ExitBinding.Query().Where(exitbinding.KindEQ(exitbinding.KindNode), exitbinding.ExitNodeIDNotNil()).Order(ent.Asc(exitbinding.FieldID)).All(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, b := range allBindings {
		if b.ExitNodeID == nil || *b.ExitNodeID <= 0 {
			continue
		}
		e, err := getExit(b.ExitID)
		if err != nil {
			return nil, nil, err
		}
		if e == nil || !e.Enabled {
			continue
		}
		n, err := getNode(*b.ExitNodeID)
		if err != nil {
			return nil, nil, err
		}
		if n == nil || !n.Enabled || n.GateID == b.GateID {
			continue
		}
		entryActive, err := isGateActive(b.GateID)
		if err != nil {
			return nil, nil, err
		}
		targetActive, err := isGateActive(n.GateID)
		if err != nil {
			return nil, nil, err
		}
		if !entryActive || !targetActive {
			continue
		}
		entryCap, err := hasUoTCap(b.GateID)
		if err != nil {
			return nil, nil, err
		}
		targetCap, err := hasUoTCap(n.GateID)
		if err != nil {
			return nil, nil, err
		}
		if entryCap && targetCap {
			desiredTriples[[3]int{b.ExitID, n.ID, b.GateID}] = true
		}
	}

	for _, e := range exits {
		if e == nil || !e.Enabled {
			continue
		}
		if e.Kind == entexit.KindNode && e.ExitNodeID != nil {
			if gid := exitGateID(e); gid > 0 {
				curBinding, bErr := s.exitBinding(ctx, e.ID, gid)
				if bErr != nil {
					return nil, nil, bErr
				}
				if curBinding != nil && curBinding.Kind != exitbinding.KindNode {
					continue
				}
				if n, err := getNode(*e.ExitNodeID); err != nil {
					return nil, nil, err
				} else if n != nil && n.Enabled && n.GateID != gid {
					entryActive, err := isGateActive(gid)
					if err != nil {
						return nil, nil, err
					}
					targetActive, err := isGateActive(n.GateID)
					if err != nil {
						return nil, nil, err
					}
					if !entryActive || !targetActive {
						continue
					}
					entryCap, err := hasUoTCap(gid)
					if err != nil {
						return nil, nil, err
					}
					targetCap, err := hasUoTCap(n.GateID)
					if err != nil {
						return nil, nil, err
					}
					if entryCap && targetCap {
						desiredTriples[[3]int{e.ID, n.ID, gid}] = true
					}
				}
			}
		}
	}

	rows, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(uotResourceKind)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil {
		return nil, nil, err
	}

	desiredCreds := map[string]int{}
	haveTriples := map[[3]int]bool{}
	notifyGates := map[int]bool{}
	now := time.Now()

	for _, row := range rows {
		p, err := decodeUoT(row)
		if err != nil {
			return nil, nil, err
		}
		if p.Probe {
			if !p.ProbeExpires.After(now) {
				_ = s.Store.Ent.Resource.DeleteOneID(row.ID).Exec(ctx)
			}
			continue
		}

		// 在开启事务前预取能力档案，避免 SQLite 单连接事务中跨句柄查询。
		if _, err := hasUoTCap(p.GateID); err != nil {
			return nil, nil, err
		}
		for _, item := range p.Entries {
			if _, err := hasUoTCap(item.EntryID); err != nil {
				return nil, nil, err
			}
		}

		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return nil, nil, err
		}
		var rowKept []uotEntry
		var rowExitID, rowNodeID int
		var rowNotify bool
		var rowTargetID int
		var missingRow bool
		err = func() error {
			defer tx.Rollback()
			tg, err := lockGateAnyStatus(ctx, tx.Client(), p.GateID)
			if err != nil {
				return err
			}
			freshRow, err := tx.Resource.Get(ctx, row.ID)
			if ent.IsNotFound(err) {
				missingRow = true
				return nil
			}
			if err != nil {
				return err
			}
			freshP, err := decodeUoT(freshRow)
			if err != nil {
				return err
			}
			tn, err := tx.Node.Get(ctx, freshP.NodeID)
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
			if ent.IsNotFound(err) {
				tn = nil
			}
			e, err := tx.Exit.Get(ctx, freshP.ExitID)
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
			if ent.IsNotFound(err) {
				e = nil
			}
			txBindingsList, err := tx.ExitBinding.Query().Where(exitbinding.ExitIDEQ(freshP.ExitID)).All(ctx)
			if err != nil {
				return err
			}
			txBindings := make(map[int]*ent.ExitBinding, len(txBindingsList))
			for _, b := range txBindingsList {
				txBindings[b.GateID] = b
			}
			targetCap := capsCache[freshP.GateID]
			dropAll := tg == nil || tg.Status != gate.StatusActive || tn == nil || !tn.Enabled

			kept := make([]uotEntry, 0, len(freshP.Entries))
			rowMutated := false
			receiverChanged := false
			for _, item := range freshP.Entries {
				if dropAll {
					rowMutated, receiverChanged = true, true
					continue
				}
				eg, err := tx.Gate.Get(ctx, item.EntryID)
				if err != nil && !ent.IsNotFound(err) {
					return err
				}
				if ent.IsNotFound(err) || eg == nil || eg.Status != gate.StatusActive {
					rowMutated, receiverChanged = true, true
					continue
				}
				var entryDesired bool
				if b := txBindings[item.EntryID]; b != nil {
					entryDesired = b.Kind == exitbinding.KindNode && b.ExitNodeID != nil && *b.ExitNodeID == freshP.NodeID
				} else {
					entryDesired = e != nil && e.Kind == entexit.KindNode && e.ExitNodeID != nil && *e.ExitNodeID == freshP.NodeID && exitGateID(e) == item.EntryID
				}
				entryDesired = entryDesired && tg.ID != item.EntryID
				provisioningActive := item.DrainUntilRevision == 0 && item.ProvisioningAt != nil && now.Sub(*item.ProvisioningAt) < uotProvisioningTTL
				entryCap, hasCapCached := capsCache[item.EntryID]
				// 并发加入尚未缓存在 capsCache 的有效在途成员在本轮予以保留，避免并发丢成员。
				effectiveEntryCap := !hasCapCached || entryCap
				if (entryDesired || provisioningActive) && e != nil && e.Enabled && effectiveEntryCap && targetCap {
					if entryDesired && item.DrainUntilRevision != 0 {
						item.DrainUntilRevision = 0
						rowMutated = true
					}
					kept = append(kept, item)
					continue
				}
				if e != nil && e.Enabled && effectiveEntryCap && targetCap {
					drainRev := item.DrainUntilRevision
					if drainRev == 0 && item.Ready && eg.AppliedRevision > 0 && eg.AppliedRevision < eg.ConfigRevision {
						drainRev = eg.ConfigRevision
					}
					if drainRev > 0 && eg.AppliedRevision < drainRev {
						if item.DrainUntilRevision != drainRev {
							item.DrainUntilRevision = drainRev
							rowMutated = true
						}
						kept = append(kept, item)
						continue
					}
				}
				rowMutated, receiverChanged = true, true
			}

			if rowMutated {
				if len(kept) == 0 {
					if err := tx.Resource.DeleteOneID(freshRow.ID).Exec(ctx); err != nil && !ent.IsNotFound(err) {
						return err
					}
				} else {
					freshP.Entries = kept
					freshData, encErr := toMap(freshP)
					if encErr != nil {
						return encErr
					}
					if err := tx.Resource.UpdateOneID(freshRow.ID).SetData(freshData).Exec(ctx); err != nil {
						return err
					}
				}
				if receiverChanged && tg != nil && tg.Status == gate.StatusActive {
					if err := advanceOperationRevision(ctx, tx, tg.ID); err != nil {
						return err
					}
					rowNotify, rowTargetID = true, tg.ID
				}
			}
			rowKept, rowExitID, rowNodeID = kept, freshP.ExitID, freshP.NodeID
			return tx.Commit()
		}()
		if err != nil {
			return nil, nil, err
		}
		if missingRow {
			continue
		}
		for _, item := range rowKept {
			haveTriples[[3]int{rowExitID, rowNodeID, item.EntryID}] = true
			desiredCreds[item.StatsKey] = rowNodeID
		}
		if rowNotify && rowTargetID > 0 {
			notifyGates[rowTargetID] = true
		}
	}

	missing := make([][3]int, 0, len(desiredTriples))
	for triple := range desiredTriples {
		if !haveTriples[triple] {
			missing = append(missing, triple)
		}
	}
	sort.Slice(missing, func(i, j int) bool {
		if missing[i][0] != missing[j][0] {
			return missing[i][0] < missing[j][0]
		}
		if missing[i][1] != missing[j][1] {
			return missing[i][1] < missing[j][1]
		}
		return missing[i][2] < missing[j][2]
	})

	for _, triple := range missing {
		exitID, nodeID, entryID := triple[0], triple[1], triple[2]
		n, err := getNode(nodeID)
		if err != nil || n == nil || !n.Enabled {
			if err != nil {
				return nil, nil, err
			}
			continue
		}
		entryActive, err := isGateActive(entryID)
		if err != nil {
			return nil, nil, err
		}
		targetActive, err := isGateActive(n.GateID)
		if err != nil {
			return nil, nil, err
		}
		if !entryActive || !targetActive {
			continue
		}
		entryCap, err := hasUoTCap(entryID)
		if err != nil {
			return nil, nil, err
		}
		targetCap, err := hasUoTCap(n.GateID)
		if err != nil {
			return nil, nil, err
		}
		if !entryCap || !targetCap {
			continue
		}
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return nil, nil, err
		}
		var statsKey string
		var targetID int
		var changed bool
		err = func() error {
			defer tx.Rollback()
			locked, err := lockGatesAnyStatus(ctx, tx.Client(), entryID, n.GateID)
			if err != nil {
				return err
			}
			eg, tg := locked[entryID], locked[n.GateID]
			if eg == nil || eg.Status != gate.StatusActive || tg == nil || tg.Status != gate.StatusActive || tg.ID == eg.ID {
				return nil
			}
			txExit, err := tx.Exit.Get(ctx, exitID)
			if err != nil {
				if ent.IsNotFound(err) {
					return nil
				}
				return err
			}
			if !txExit.Enabled {
				return nil
			}
			txNode, err := tx.Node.Get(ctx, nodeID)
			if err != nil {
				if ent.IsNotFound(err) {
					return nil
				}
				return err
			}
			if !txNode.Enabled || txNode.GateID != tg.ID {
				return nil
			}
			txBinding, err := tx.ExitBinding.Query().Where(exitbinding.ExitIDEQ(exitID), exitbinding.GateIDEQ(entryID)).Only(ctx)
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
			var stillDesired bool
			if txBinding != nil {
				stillDesired = txBinding.Kind == exitbinding.KindNode && txBinding.ExitNodeID != nil && *txBinding.ExitNodeID == txNode.ID
			} else {
				stillDesired = txExit.Kind == entexit.KindNode && txExit.ExitNodeID != nil && *txExit.ExitNodeID == txNode.ID && exitGateID(txExit) == entryID
			}
			if !stillDesired {
				return nil
			}
			_, entry, c, err := s.upsertUoTEntryTx(ctx, tx, exitID, txNode, tg, entryID, false)
			if err != nil {
				return err
			}
			statsKey, targetID, changed = entry.StatsKey, tg.ID, c
			return tx.Commit()
		}()
		if err != nil {
			return nil, nil, err
		}
		if statsKey != "" {
			desiredCreds[statsKey] = nodeID
		}
		if changed && targetID > 0 {
			notifyGates[targetID] = true
		}
	}

	for gid := range notifyGates {
		s.publishOperationRevision(ctx, gid)
	}
	return nil, desiredCreds, nil
}

// ensureUoTEntryReady provisions the target receiver entry and waits until the receiver
// Gate confirms applying it before the caller swaps any ExitBinding.
func (s *Server) ensureUoTEntryReady(ctx context.Context, e *ent.Exit, entryGate *ent.Gate, nodeID int) (func(), error) {
	if e == nil || entryGate == nil || nodeID <= 0 {
		return nil, errors.New("出口节点无效")
	}
	n, err := s.Store.Ent.Node.Get(ctx, nodeID)
	if err != nil || !n.Enabled {
		return nil, errors.New("出口节点不可用")
	}
	if n.GateID == entryGate.ID {
		return nil, errors.New("exit_same_gate")
	}
	entryCap, err := s.uotCapability(ctx, entryGate.ID)
	if err != nil {
		return nil, err
	}
	targetCap, err := s.uotCapability(ctx, n.GateID)
	if err != nil {
		return nil, err
	}
	if !entryCap || !targetCap {
		return nil, errors.New("链路两端必须支持原生 UDP over TCP")
	}
	if p, err := readUoT(ctx, s.Store.Ent, e.ID, n.ID); err != nil {
		return nil, err
	} else if p != nil {
		if _, entry := p.findEntry(entryGate.ID); entry != nil && entry.Ready && entry.DrainUntilRevision == 0 {
			b, bErr := s.exitBinding(ctx, e.ID, entryGate.ID)
			if bErr != nil {
				return nil, bErr
			}
			if b != nil && b.Kind == exitbinding.KindNode && b.ExitNodeID != nil && *b.ExitNodeID == n.ID {
				return func() {}, nil
			}
		}
	}

	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return nil, err
	}
	var rev int64
	var targetGate *ent.Gate
	var bumped bool
	err = func() error {
		defer tx.Rollback()
		if err := lockActiveGates(ctx, tx.Client(), entryGate.ID, n.GateID); err != nil {
			return err
		}
		tg, err := tx.Gate.Get(ctx, n.GateID)
		if err != nil {
			return err
		}
		if tg.Status != gate.StatusActive {
			return errors.New("出口 VPS 已撤销")
		}
		_, entry, changed, err := s.upsertUoTEntryTx(ctx, tx, e.ID, n, tg, entryGate.ID, true)
		if err != nil {
			return err
		}
		rev, targetGate, bumped = entry.ReceiverRevision, tg, changed
		return tx.Commit()
	}()
	if err != nil {
		return nil, err
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			// Roll back provisioning entries (or clear ProvisioningAt if binding committed concurrently).
			cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			var cleanBumped bool
			_ = func() error {
				cTx, txErr := s.Store.Ent.Tx(cleanupCtx)
				if txErr != nil {
					return txErr
				}
				defer cTx.Rollback()
				tg, lockErr := lockGateAnyStatus(cleanupCtx, cTx.Client(), n.GateID)
				if lockErr != nil {
					return lockErr
				}
				b, bErr := cTx.ExitBinding.Query().Where(exitbinding.ExitIDEQ(e.ID), exitbinding.GateIDEQ(entryGate.ID)).Only(cleanupCtx)
				if bErr != nil && !ent.IsNotFound(bErr) {
					return bErr
				}
				row, qErr := cTx.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.KeyEQ(uotFormalKey(e.ID, n.ID))).Only(cleanupCtx)
				if qErr != nil {
					return qErr
				}
				cur, dErr := decodeUoT(row)
				if dErr != nil {
					return dErr
				}
				if b != nil && b.Kind == exitbinding.KindNode && b.ExitNodeID != nil && *b.ExitNodeID == n.ID {
					idx, item := cur.findEntry(entryGate.ID)
					if item == nil || item.ProvisioningAt == nil {
						return nil
					}
					item.ProvisioningAt = nil
					cur.Entries[idx] = *item
					curData, encErr := toMap(cur)
					if encErr != nil {
						return encErr
					}
					if txErr = cTx.Resource.UpdateOneID(row.ID).SetData(curData).Exec(cleanupCtx); txErr != nil {
						return txErr
					}
					return cTx.Commit()
				}
				kept := make([]uotEntry, 0, len(cur.Entries))
				removed := false
				for _, item := range cur.Entries {
					if item.EntryID == entryGate.ID {
						removed = true
						continue
					}
					kept = append(kept, item)
				}
				if !removed {
					return nil
				}
				if len(kept) == 0 {
					if txErr = cTx.Resource.DeleteOneID(row.ID).Exec(cleanupCtx); txErr != nil {
						return txErr
					}
				} else {
					cur.Entries = kept
					curData, encErr := toMap(cur)
					if encErr != nil {
						return encErr
					}
					if txErr = cTx.Resource.UpdateOneID(row.ID).SetData(curData).Exec(cleanupCtx); txErr != nil {
						return txErr
					}
				}
				if tg != nil && tg.Status == gate.StatusActive {
					if txErr = advanceOperationRevision(cleanupCtx, cTx, n.GateID); txErr != nil {
						return txErr
					}
					cleanBumped = true
				}
				return cTx.Commit()
			}()
			if cleanBumped {
				s.publishOperationRevision(cleanupCtx, n.GateID)
			}
		})
	}
	if bumped {
		s.publishOperationRevision(ctx, n.GateID)
	}
	if targetGate.LastSeenAt == nil || time.Since(*targetGate.LastSeenAt) > gateOnlineTTL {
		cleanup()
		return nil, errGateOffline
	}
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		p, err := readUoT(waitCtx, s.Store.Ent, e.ID, n.ID)
		if err != nil {
			cleanup()
			return nil, err
		}
		if p != nil {
			if _, entry := p.findEntry(entryGate.ID); entry != nil && entry.Ready {
				return cleanup, nil
			}
		}
		tg, err := s.Store.Ent.Gate.Get(waitCtx, n.GateID)
		if err != nil {
			cleanup()
			return nil, err
		}
		if tg.Status != gate.StatusActive {
			cleanup()
			return nil, errors.New("出口 VPS 已撤销")
		}
		if tg.FailedRevision >= rev && rev > 0 && tg.FailedRevision > 0 {
			cleanup()
			return nil, errors.New("出口 VPS 配置应用失败：" + tg.LastError)
		}
		if tg.LastSeenAt == nil || time.Since(*tg.LastSeenAt) > gateOnlineTTL {
			cleanup()
			return nil, errGateOffline
		}
		wake := s.waiters.wait(n.GateID)
		select {
		case <-waitCtx.Done():
			cleanup()
			return nil, waitCtx.Err()
		case <-wake:
		case <-ticker.C:
		}
	}
}

func (s *Server) markUoTEntryDrainTx(ctx context.Context, tx *ent.Tx, exitID, oldNodeID, entryID int, drainUntilRevision int64) error {
	row, err := tx.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.KeyEQ(uotFormalKey(exitID, oldNodeID))).Only(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := decodeUoT(row)
	if err != nil {
		return err
	}
	idx, entry := p.findEntry(entryID)
	if entry == nil {
		return nil
	}
	if drainUntilRevision > entry.DrainUntilRevision {
		entry.DrainUntilRevision = drainUntilRevision
		p.Entries[idx] = *entry
		pData, encErr := toMap(p)
		if encErr != nil {
			return encErr
		}
		return tx.Resource.UpdateOneID(row.ID).SetData(pData).Exec(ctx)
	}
	return nil
}

func (s *Server) uotOutbound(ctx context.Context, e *ent.Exit) (contracts.Outbound, error) {
	if e == nil || e.ExitNodeID == nil {
		return contracts.Outbound{}, errors.New("出口节点缺失")
	}
	if entryID := exitGateID(e); entryID > 0 {
		return s.uotOutboundForEntry(ctx, e, entryID)
	}
	p, err := readUoT(ctx, s.Store.Ent, e.ID, *e.ExitNodeID)
	if err != nil {
		return contracts.Outbound{}, err
	}
	if p == nil {
		return contracts.Outbound{}, errors.New("自有 VPS 的加密 UDP 中转尚未准备")
	}
	for _, entry := range p.Entries {
		if entry.Ready && entry.DrainUntilRevision == 0 {
			return s.uotOutboundForEntry(ctx, e, entry.EntryID)
		}
	}
	return contracts.Outbound{}, errors.New("等待出口 VPS 确认加密 UDP 中转配置生效")
}

func (s *Server) uotOutboundForEntry(ctx context.Context, e *ent.Exit, entryID int) (contracts.Outbound, error) {
	if e == nil || e.ExitNodeID == nil || *e.ExitNodeID <= 0 {
		return contracts.Outbound{}, errors.New("出口节点缺失")
	}
	p, err := readUoT(ctx, s.Store.Ent, e.ID, *e.ExitNodeID)
	if err != nil {
		return contracts.Outbound{}, err
	}
	if p == nil || p.Probe || entryID <= 0 {
		return contracts.Outbound{}, errors.New("自有 VPS 的加密 UDP 中转尚未准备")
	}
	_, entry := p.findEntry(entryID)
	if entry == nil {
		return contracts.Outbound{}, errors.New("自有 VPS 的加密 UDP 中转尚未准备")
	}
	if !entry.Ready {
		return contracts.Outbound{}, errors.New("等待出口 VPS 确认加密 UDP 中转配置生效")
	}
	entryCap, err := s.uotCapability(ctx, entryID)
	if err != nil {
		return contracts.Outbound{}, err
	}
	targetCap, err := s.uotCapability(ctx, p.GateID)
	if err != nil {
		return contracts.Outbound{}, err
	}
	if !entryCap || !targetCap {
		return contracts.Outbound{}, errors.New("链路两端必须支持原生 UDP over TCP")
	}
	n, err := s.Store.Ent.Node.Get(ctx, p.NodeID)
	if err != nil || !n.Enabled {
		return contracts.Outbound{}, errors.New("出口节点不可用")
	}
	g, err := s.Store.Ent.Gate.Get(ctx, p.GateID)
	if err != nil {
		return contracts.Outbound{}, err
	}
	if g.PublicHost == "" || g.Status != gate.StatusActive {
		return contracts.Outbound{}, errors.New("出口 VPS 不可用")
	}
	server, user, err := s.uotEntryKeys(p, entryID)
	if err != nil {
		return contracts.Outbound{}, err
	}
	return contracts.Outbound{ID: int64(e.ID), Tag: e.Tag, Protocol: "shadowsocks", Address: g.PublicHost, Port: p.Port, Username: uotMethod, Password: server + ":" + user, Settings: map[string]any{"udp_over_tcp": true}}, nil
}

// acknowledgeUoT unlocks newly ready receiver entries when the receiver Gate confirms
// its revision, and prunes draining entries once the entry Gate confirms switchover.
func (s *Server) acknowledgeUoT(ctx context.Context, gid int, applied int64) (resultErr error) {
	finish := operationStage(ctx, "proxy.uot.receiver-applied", "gate_id", gid, "revision", applied)
	defer func() { finish(resultErr) }()
	rows, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(uotResourceKind)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	capsCache := map[int]bool{}
	hasUoTCap := func(id int) (bool, error) {
		if v, ok := capsCache[id]; ok {
			return v, nil
		}
		v, err := s.uotCapability(ctx, id)
		if err != nil {
			return false, err
		}
		capsCache[id] = v
		return v, nil
	}
	lockSet := map[int]bool{}
	for _, row := range rows {
		p, err := decodeUoT(row)
		if err != nil {
			return err
		}
		if p.Probe {
			continue
		}
		if p.GateID == gid {
			gCap, err := hasUoTCap(gid)
			if err != nil {
				return err
			}
			if gCap {
				for _, entry := range p.Entries {
					if !entry.Ready && entry.ReceiverRevision > 0 && applied >= entry.ReceiverRevision {
						entryCap, err := hasUoTCap(entry.EntryID)
						if err != nil {
							return err
						}
						if entryCap {
							lockSet[gid] = true
							lockSet[entry.EntryID] = true
						}
					}
				}
			}
		}
		if _, entry := p.findEntry(gid); entry != nil && entry.DrainUntilRevision > 0 && applied >= entry.DrainUntilRevision {
			lockSet[gid] = true
			lockSet[p.GateID] = true
		}
	}
	if len(lockSet) == 0 {
		return nil
	}
	lockIDs := sortedKeys(lockSet)
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockActiveGates(ctx, tx.Client(), lockIDs...); err != nil {
		return err
	}
	txRows, err := tx.Resource.Query().Where(resource.KindEQ(uotResourceKind)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	entries := map[int]bool{}
	drainedReceivers := map[int]bool{}
	for _, row := range txRows {
		p, err := decodeUoT(row)
		if err != nil {
			return err
		}
		if p.Probe {
			continue
		}
		mutated := false
		if p.GateID == gid && capsCache[gid] {
			for i := range p.Entries {
				entry := &p.Entries[i]
				if !entry.Ready && entry.ReceiverRevision > 0 && applied >= entry.ReceiverRevision && capsCache[entry.EntryID] {
					entry.Ready = true
					mutated = true
					entries[entry.EntryID] = true
				}
			}
		}
		if len(p.Entries) > 0 {
			kept := p.Entries[:0]
			for _, entry := range p.Entries {
				if entry.EntryID == gid && entry.DrainUntilRevision > 0 && applied >= entry.DrainUntilRevision {
					mutated = true
					drainedReceivers[p.GateID] = true
					continue
				}
				kept = append(kept, entry)
			}
			p.Entries = kept
		}
		if !mutated {
			continue
		}
		if len(p.Entries) == 0 {
			if err = tx.Resource.DeleteOneID(row.ID).Exec(ctx); err != nil {
				return err
			}
		} else if pData, encErr := toMap(p); encErr != nil {
			return encErr
		} else if err = tx.Resource.UpdateOneID(row.ID).SetData(pData).Exec(ctx); err != nil {
			return err
		}
	}
	revTargets := map[int]bool{}
	for id := range entries {
		revTargets[id] = true
	}
	for id := range drainedReceivers {
		revTargets[id] = true
	}
	for _, id := range sortedKeys(revTargets) {
		g, err := tx.Gate.Get(ctx, id)
		if ent.IsNotFound(err) || (err == nil && g.Status != gate.StatusActive) {
			continue
		}
		if err != nil {
			return err
		}
		if err = advanceOperationRevision(ctx, tx, id); err != nil {
			return err
		}
	}
	if len(entries) > 0 || len(drainedReceivers) > 0 {
		if err = tx.Audit.Create().SetAction("proxy.uot.receiver-applied").SetTarget(itoa(gid)).SetResult("ok").SetDetail(map[string]any{"revision": applied, "trace_id": taskTrace(ctx)}).Exec(ctx); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.waiters.notify(gid)
	for _, id := range sortedKeys(revTargets) {
		s.publishOperationRevision(ctx, id)
	}
	if len(drainedReceivers) > 0 {
		_, err = s.RequestCredSync(ctx)
		s.noteUoTDrainCredSync(err)
	}
	return nil
}

func (s *Server) compileUoTReceivers(ctx context.Context, g *ent.Gate, cfg *contracts.GateConfig, need map[string]bool) error {
	return s.compileUoTReceiversWithNodes(ctx, g, cfg, need, nil, nil, nil)
}

// compileUoTReceiversWithNodes compiles shared sing-box SS-2022 TCP-only UoT receivers
// for both public client nodes and hidden relay nodes without requiring public inbounds.
func (s *Server) compileUoTReceiversWithNodes(ctx context.Context, g *ent.Gate, cfg *contracts.GateConfig, need map[string]bool, enabledNodes map[int]*ent.Node, nodeRoutes map[int][]contracts.Route, nodeRejectUDP map[int]bool) error {
	rows, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.OwnerIDEQ(g.ID)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	original := append([]contracts.Route(nil), cfg.Routes...)
	hasDriverChecked := false
	ensureDriver := func() error {
		if hasDriverChecked {
			return nil
		}
		_, drivers, err := s.gateKernels(ctx, g, map[string]bool{"sing-box": true})
		if err != nil {
			return err
		}
		driver, err := kernelconf.ParseDriver(drivers["sing-box"])
		if err != nil {
			return err
		}
		if !driver.Has("udp-over-tcp") {
			return errors.New("sing-box 驱动缺少原生 UDP over TCP")
		}
		hasDriverChecked = true
		return nil
	}

	resolveNodeContext := func(nodeID int) (ok bool, rejectUDP bool, routes []contracts.Route) {
		if enabledNodes != nil {
			n := enabledNodes[nodeID]
			if n == nil || !n.Enabled {
				return false, false, nil
			}
			rejectUDP := nodeRejectUDP[nodeID]
			if rs := nodeRoutes[nodeID]; len(rs) > 0 {
				return true, rejectUDP, rs
			}
			return true, rejectUDP, nil
		}
		tag := nodeTag(nodeID)
		for i := range cfg.Inbounds {
			if cfg.Inbounds[i].ID == int64(nodeID) {
				rejectUDP := cfg.Inbounds[i].Settings["reject_udp"] == true
				var matched []contracts.Route
				for _, r := range original {
					if r.InboundTag == tag {
						matched = append(matched, r)
					}
				}
				return true, rejectUDP, matched
			}
		}
		return false, false, nil
	}

	targetCap, err := s.uotCapability(ctx, g.ID)
	if err != nil {
		return err
	}
	if !targetCap {
		return nil
	}
	for _, row := range rows {
		p, err := decodeUoT(row)
		if err != nil {
			return err
		}
		if p.Probe {
			if !p.ProbeExpires.After(time.Now()) {
				continue
			}
			entryCap, err := s.uotCapability(ctx, p.EntryID)
			if err != nil {
				return err
			}
			if !entryCap {
				continue
			}
			nodeOK, rejectUDP, matchedRoutes := resolveNodeContext(p.NodeID)
			if !nodeOK {
				continue
			}
			if err = ensureDriver(); err != nil {
				return err
			}
			server, user, err := s.uotKeysFor(p.ServerKey, p.ProbeUserKey)
			if err != nil {
				return err
			}
			id := kernelconf.UoTInboundIDBase + int64(row.ID)
			tag := fmt.Sprintf("%sprobe-%d-%d", kernelconf.UoTInboundTagPrefix, p.EntryID, p.NodeID)
			cfg.Inbounds = append(cfg.Inbounds, contracts.Inbound{
				ID: id, Tag: tag, Kernel: "sing-box", Protocol: "shadowsocks", Port: p.Port, Network: "tcp",
				Settings: map[string]any{"ss_method": uotMethod, "ss_password": server, "tcp_only": true, "reject_udp": rejectUDP},
			})
			exp := p.ProbeExpires
			credID := -int64(row.ID)
			if p.CredentialID > 0 {
				credID = int64(p.CredentialID)
			}
			cfg.Credentials = append(cfg.Credentials, contracts.Credential{
				ID: credID, InboundID: id, StatsKey: p.ProbeStatsKey, UserKey: "internal", Password: user, Internal: true, ExpiresAt: &exp,
			})
			for _, r := range matchedRoutes {
				r.InboundTag = tag
				cfg.Routes = append(cfg.Routes, r)
			}
			need["sing-box"] = true
			continue
		}

		e, err := s.Store.Ent.Exit.Get(ctx, p.ExitID)
		if ent.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !e.Enabled {
			continue
		}
		nodeOK, rejectUDP, matchedRoutes := resolveNodeContext(p.NodeID)
		if !nodeOK {
			continue
		}
		var activeCreds []contracts.Credential
		for _, entry := range p.Entries {
			entryCap, err := s.uotCapability(ctx, entry.EntryID)
			if err != nil {
				return err
			}
			if !entryCap {
				continue
			}
			eg, err := s.Store.Ent.Gate.Get(ctx, entry.EntryID)
			if err != nil || eg.Status != gate.StatusActive {
				continue
			}
			if entry.DrainUntilRevision > 0 {
				if eg.AppliedRevision >= entry.DrainUntilRevision {
					continue
				}
			} else if entry.Ready || entry.ReceiverRevision == 0 {
				boundNodeMatches := e.Kind == entexit.KindNode && e.ExitNodeID != nil && *e.ExitNodeID == p.NodeID && (exitGateID(e) == entry.EntryID || exitGateID(e) == 0)
				if !boundNodeMatches {
					b, bErr := s.exitBinding(ctx, e.ID, entry.EntryID)
					if bErr != nil || b == nil || b.Kind != exitbinding.KindNode || b.ExitNodeID == nil || *b.ExitNodeID != p.NodeID {
						continue
					}
				}
			}
			cred, err := s.Store.Ent.Credential.Query().Where(credential.NodeIDEQ(p.NodeID), credential.InternalEQ(true), credential.StatsKeyEQ(entry.StatsKey)).Only(ctx)
			if err != nil {
				if ent.IsNotFound(err) {
					continue
				}
				return err
			}
			_, user, err := s.uotKeysFor(p.ServerKey, entry.UserKey)
			if err != nil {
				return err
			}
			activeCreds = append(activeCreds, contracts.Credential{
				ID:        int64(cred.ID),
				InboundID: kernelconf.UoTInboundIDBase + int64(row.ID),
				StatsKey:  cred.StatsKey,
				UserKey:   "internal",
				Password:  user,
				Internal:  true,
			})
		}
		if len(activeCreds) == 0 {
			continue
		}
		if err = ensureDriver(); err != nil {
			return err
		}
		server, err := s.revealUoTKey(p.ServerKey)
		if err != nil {
			return err
		}
		id := kernelconf.UoTInboundIDBase + int64(row.ID)
		tag := fmt.Sprintf("%s%d-%d", kernelconf.UoTInboundTagPrefix, p.ExitID, p.NodeID)
		cfg.Inbounds = append(cfg.Inbounds, contracts.Inbound{
			ID: id, Tag: tag, Kernel: "sing-box", Protocol: "shadowsocks", Port: p.Port, Network: "tcp",
			Settings: map[string]any{"ss_method": uotMethod, "ss_password": server, "tcp_only": true, "reject_udp": rejectUDP},
		})
		cfg.Credentials = append(cfg.Credentials, activeCreds...)
		for _, r := range matchedRoutes {
			r.InboundTag = tag
			cfg.Routes = append(cfg.Routes, r)
		}
		need["sing-box"] = true
	}
	return nil
}

// probeUoT verifies connectivity from entry Gate to target node over sing-box SS-2022 UoT.
// When an existing formal receiver entry on target Gate is already Ready for entry Gate, it is
// reused directly without altering target Gate configuration or restarting sing-box.
func (s *Server) probeUoT(ctx context.Context, entry *ent.Gate, nid int, exitID int, publicOnly bool) (result *exitProbe, resultErr error) {
	finish := operationStage(ctx, "proxy.uot.probe", "gate_id", entry.ID, "node_id", nid)
	defer func() { finish(resultErr) }()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	n, err := s.Store.Ent.Node.Get(ctx, nid)
	if err != nil {
		return nil, err
	}
	// Fast path: reuse an existing Ready formal UoT entry for this (entryGate, targetNode) pair.
	formalRows, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.OwnerIDEQ(n.GateID)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var reused *uotEndpoint
	for _, row := range formalRows {
		p, err := decodeUoT(row)
		if err != nil || p.Probe || p.NodeID != n.ID {
			continue
		}
		_, entItem := p.findEntry(entry.ID)
		if entItem == nil || !entItem.Ready || entItem.DrainUntilRevision > 0 {
			continue
		}
		reused = p
		if exitID > 0 && p.ExitID == exitID {
			break
		}
	}
	if reused != nil {
		target, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
		if err != nil {
			return nil, err
		}
		if target.PublicHost == "" || target.Status != gate.StatusActive {
			return nil, errors.New("出口 VPS 不可用")
		}
		server, user, err := s.uotEntryKeys(reused, entry.ID)
		if err != nil {
			return nil, err
		}
		return s.runUoTChainProbe(ctx, entry, target, reused.Port, server, user, exitID, publicOnly)
	}

	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockActiveGates(ctx, tx.Client(), entry.ID, n.GateID); err != nil {
		return nil, err
	}
	target, err := tx.Gate.Get(ctx, n.GateID)
	if err != nil {
		return nil, err
	}
	own, err := s.gateOwnPortsDB(ctx, tx.Client(), target)
	if err != nil {
		return nil, err
	}
	port, err := pickPort(own, foreignPorts(target, own))
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return nil, err
	}
	server, user := base64.StdEncoding.EncodeToString(raw[:16]), base64.StdEncoding.EncodeToString(raw[16:32])
	sk, err := s.seal(server)
	if err != nil {
		return nil, err
	}
	uk, err := s.seal(user)
	if err != nil {
		return nil, err
	}
	probeKey := uotProbeKey(entry.ID, n.ID)
	if oldRow, err := tx.Resource.Query().Where(resource.KindEQ(uotResourceKind), resource.KeyEQ(probeKey)).Only(ctx); err == nil {
		if err = tx.Resource.DeleteOneID(oldRow.ID).Exec(ctx); err != nil {
			return nil, err
		}
	} else if !ent.IsNotFound(err) {
		return nil, err
	}
	p := uotEndpoint{
		NodeID:        n.ID,
		EntryID:       entry.ID,
		GateID:        n.GateID,
		Port:          port,
		ServerKey:     sk,
		Probe:         true,
		ProbeExpires:  time.Now().Add(3 * time.Minute),
		ProbeUserKey:  uk,
		ProbeStatsKey: fmt.Sprintf("uot-probe-%d-%d", entry.ID, n.ID),
	}
	pData, encErr := toMap(p)
	if encErr != nil {
		return nil, encErr
	}
	row, err := tx.Resource.Create().SetKind(uotResourceKind).SetKey(probeKey).SetOwnerID(n.GateID).SetData(pData).Save(ctx)
	if err != nil {
		return nil, err
	}
	if err = advanceOperationRevision(ctx, tx, n.GateID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.publishOperationRevision(ctx, n.GateID)
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
		finishCleanup := operationStage(cleanup, "proxy.uot.cleanup", "gate_id", n.GateID)
		err := func() error {
			tx, err := s.Store.Ent.Tx(cleanup)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if err = tx.Resource.DeleteOneID(row.ID).Exec(cleanup); ent.IsNotFound(err) {
				return nil
			} else if err != nil {
				return err
			}
			if err = advanceOperationRevision(cleanup, tx, n.GateID); err != nil {
				return err
			}
			return tx.Commit()
		}()
		finishCleanup(err)
		if err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("临时中转清理失败：%w", err))
			return
		}
		s.publishOperationRevision(cleanup, n.GateID)
	}()
	if _, err = s.waitProbeApplied(ctx, n); err != nil {
		return nil, err
	}
	return s.runUoTChainProbe(ctx, entry, target, port, server, user, exitID, publicOnly)
}

func (s *Server) runUoTChainProbe(ctx context.Context, entry, target *ent.Gate, port int, server, user string, exitID int, publicOnly bool) (*exitProbe, error) {
	ctx = withProbeExitID(ctx, exitID)
	kernels, drivers, err := s.gateKernels(ctx, entry, map[string]bool{"sing-box": true})
	if err != nil {
		return nil, err
	}
	ob := contracts.Outbound{ID: 1, Tag: "probe-exit", Protocol: "shadowsocks", Address: target.PublicHost, Port: port, Username: uotMethod, Password: server + ":" + user, Settings: map[string]any{"udp_over_tcp": true}}
	nativeData, encErr := toMap(ob)
	if encErr != nil {
		return nil, encErr
	}
	payload := map[string]any{"address": ob.Address, "port": ob.Port, "public_only": publicOnly, "target": s.probeTarget(ctx), "native": nativeData, "kernels": kernels, "drivers": drivers}
	if download := s.probeDownload(ctx); download != "" {
		payload["download"] = download
	}
	finishConnect := operationStage(ctx, "exit.probe.connect", "gate.id", entry.ID, "echo", probeHost(s.probeTarget(ctx)))
	response, err := s.gateProbe(ctx, entry, contracts.ActionChainProbe, payload, 3*time.Minute)
	finishConnect(err)
	if err != nil {
		return nil, err
	}
	probe := &exitProbe{OK: true, Mode: "proxy", At: time.Now().UTC(), Note: "已通过加密 TCP 内部链路实测；UDP 往返需独立测试"}
	applyProbeFields(probe, response)
	s.finishProbe(ctx, probe)
	return probe, nil
}

// pruneUoTOnGateDeleteTx removes or trims all shared UoT entries affected by deleting gid
// and returns the remaining remote receiver Gate IDs that need revision bump.
func (s *Server) pruneUoTOnGateDeleteTx(ctx context.Context, tx *ent.Tx, gid int, nodeIDs, exitIDs []int) ([]int, error) {
	rows, err := tx.Resource.Query().Where(resource.KindEQ(uotResourceKind)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	affected := []int{}
	for _, row := range rows {
		p, err := decodeUoT(row)
		if err != nil {
			return nil, err
		}
		if p.GateID == gid || slices.Contains(nodeIDs, p.NodeID) || (!p.Probe && slices.Contains(exitIDs, p.ExitID)) || (p.Probe && p.EntryID == gid) {
			if err = tx.Resource.DeleteOne(row).Exec(ctx); err != nil {
				return nil, err
			}
			if p.GateID != gid {
				affected = append(affected, p.GateID)
			}
			continue
		}
		if p.Probe {
			continue
		}
		kept := p.Entries[:0]
		changed := false
		for _, entry := range p.Entries {
			if entry.EntryID == gid {
				changed = true
				continue
			}
			kept = append(kept, entry)
		}
		if !changed {
			continue
		}
		p.Entries = kept
		if len(p.Entries) == 0 {
			if err = tx.Resource.DeleteOne(row).Exec(ctx); err != nil {
				return nil, err
			}
		} else if pData, encErr := toMap(p); encErr != nil {
			return nil, encErr
		} else if err = tx.Resource.UpdateOneID(row.ID).SetData(pData).Exec(ctx); err != nil {
			return nil, err
		}
		if p.GateID != gid {
			affected = append(affected, p.GateID)
		}
	}
	return affected, nil
}

// deleteUoTForExitTx removes all formal UoT receiver resources belonging to exitID
// and returns any active receiver Gate IDs that need revision bump.
func deleteUoTForExitTx(ctx context.Context, tx *ent.Tx, exitID int) ([]int, error) {
	rows, err := tx.Resource.Query().Where(resource.KindEQ(uotResourceKind)).Order(ent.Asc(resource.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	affected := []int{}
	for _, row := range rows {
		p, err := decodeUoT(row)
		if err != nil {
			return nil, err
		}
		if !p.Probe && p.ExitID == exitID {
			if err = tx.Resource.DeleteOne(row).Exec(ctx); err != nil {
				return nil, err
			}
			affected = append(affected, p.GateID)
		}
	}
	return affected, nil
}

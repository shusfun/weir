package center

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	gatehost "github.com/shusfun/weir/internal/gate"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/budget"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgefeed"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/predicate"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/store/ent/subsource"
	"github.com/shusfun/weir/internal/store/ent/workerattempt"
	"github.com/shusfun/weir/internal/store/ent/workercapability"
	"github.com/shusfun/weir/internal/store/ent/workertask"
)

const deletedGateKind = "deleted-gate"

var errGateDeleteStale = errors.New("gate_delete_preview_stale")
var errGateDeleteName = errors.New("gate_delete_confirm_name_mismatch")

type gateDeleteClaim struct {
	GateID   int       `json:"gate_id"`
	Actor    int       `json:"actor"`
	Revision string    `json:"revision"`
	Expires  time.Time `json:"expires"`
}

type gateDeleteObject struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type gateDeletePlan struct {
	Gate         gateDeleteObject   `json:"gate"`
	Nodes        []gateDeleteObject `json:"nodes"`
	Chains       []gateDeleteObject `json:"chains"`
	Exits        []gateDeleteObject `json:"exits"`
	BlockedExits []gateDeleteObject `json:"blocked_exits"`
	PinnedExits  []gateDeleteObject `json:"pinned_exits"`
	Routes       []int              `json:"routes"`
	Users        []int              `json:"users"`
	Links        []int              `json:"links"`
	Credentials  []int              `json:"credentials"`
	Certificates []gateDeleteObject `json:"certificates"`
	Laya         bool               `json:"laya"`

	// EverSeen and confirmation are based on durable or fresh heartbeat evidence.
	EverSeen                                                                 bool               `json:"ever_seen"`
	RequireConfirmName                                                       bool               `json:"require_confirm_name"`
	Online                                                                   bool               `json:"online"`
	Colocated                                                                bool               `json:"colocated"`
	WillRevoke                                                               bool               `json:"will_revoke"`
	WillStopLaya                                                             bool               `json:"will_stop_laya"`
	SubSources                                                               []gateDeleteObject `json:"sub_sources"`
	EdgeFeeds                                                                []gateDeleteObject `json:"edge_feeds"`
	DefaultFetchGate                                                         bool               `json:"default_fetch_gate"`
	PublicLayersFetchGate                                                    bool               `json:"public_layers_fetch_gate"`
	PendingTasks                                                             int                `json:"pending_tasks"`
	CFDNSHostname                                                            string             `json:"cf_dns_hostname"`
	VerifyStopCommand                                                        string             `json:"verify_stop_command"`
	VerifyLogCommand                                                         string             `json:"verify_log_command,omitempty"`
	UninstallCommand                                                         string             `json:"uninstall_command"`
	Notes                                                                    []string           `json:"notes"`
	gate                                                                     *ent.Gate
	place                                                                    geoPlace
	taskIDs                                                                  []string
	subscriptionSettings                                                     *ent.Setting
	publicLayersSettings                                                     *ent.Setting
	certificates                                                             []*ent.Certificate
	laya                                                                     *ent.Setting
	Revision                                                                 string `json:"-"`
	nodeIDs, chainIDs, exitIDs, blockedExitIDs, pinnedExitIDs, affectedGates []int
	edgePoolIDs, edgeFeedIDs                                                 []int
	users                                                                    []*ent.User
	links                                                                    []*ent.Link
}

// Keep the preview and commit on the same database snapshot. Only identifiers
// and names leave the server; the encrypted claim also binds the actor and age.
func gateDeletionPlan(ctx context.Context, db *ent.Client, gid int, observed *time.Time) (*gateDeletePlan, error) {
	g, err := db.Gate.Get(ctx, gid)
	if err != nil {
		return nil, err
	}
	p := &gateDeletePlan{Gate: gateDeleteObject{g.ID, g.Name}, Nodes: []gateDeleteObject{}, Chains: []gateDeleteObject{}, Exits: []gateDeleteObject{}, BlockedExits: []gateDeleteObject{}, PinnedExits: []gateDeleteObject{}, Routes: []int{}, Users: []int{}, Links: []int{}, Credentials: []int{}, Certificates: []gateDeleteObject{}}
	p.gate = g
	seen := newestGateSeenAt(g.LastSeenAt, observed)
	p.Online, p.Colocated = g.Status == gate.StatusActive && seen != nil && time.Since(*seen) < gateOnlineTTL, colocated(g)
	p.EverSeen = seen != nil
	p.RequireConfirmName, p.WillRevoke = p.EverSeen, p.EverSeen
	p.Notes, p.SubSources, p.EdgeFeeds = []string{}, []gateDeleteObject{}, []gateDeleteObject{}
	if p.Colocated {
		p.VerifyStopCommand = "systemctl status weir-helper.service --no-pager"
		p.Notes = append(p.Notes, "单机版托管内核运行在 weir-helper.service 进程树内，切勿执行整机卸载以免删掉控制中心与本地数据；需要恢复时可前往「系统设置 → 本机执行端」重新启用本机执行端。")
	} else {
		p.VerifyStopCommand = "systemctl status weir-gate --no-pager"
		p.VerifyLogCommand = "journalctl -u weir-gate -n 20 --no-pager"
		p.UninstallCommand = "curl -fsSL https://raw.githubusercontent.com/shusfun/weir/main/deploy/install-online.sh | bash -s -- uninstall --purge"
		if p.WillRevoke && !p.Online {
			p.Notes = append(p.Notes, "当前无法确认设备停止，设备重连后会自动停止内核。")
		}
	}
	sources, err := db.SubSource.Query().Where(subsource.GateIDEQ(gid)).Select(subsource.FieldID, subsource.FieldName).Order(subsource.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, src := range sources {
		p.SubSources = append(p.SubSources, gateDeleteObject{src.ID, src.Name})
	}
	feeds, err := db.EdgeFeed.Query().Where(edgefeed.FetchGateIDEQ(gid)).Select(edgefeed.FieldID, edgefeed.FieldName).Order(edgefeed.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, feed := range feeds {
		p.EdgeFeeds = append(p.EdgeFeeds, gateDeleteObject{feed.ID, feed.Name})
		p.edgeFeedIDs = append(p.edgeFeedIDs, feed.ID)
	}
	if len(p.EdgeFeeds) > 0 {
		p.Notes = append(p.Notes, "该 VPS 上绑定了 "+itoa(len(p.EdgeFeeds))+" 个优选源抓取出口，删除后将自动停用并解除绑定，不会静默切换回中心直接抓取。")
	}
	if row, err := db.Setting.Query().Where(setting.KeyEQ(subscriptionSettingKey)).Only(ctx); err == nil {
		var cfg SubscriptionSettings
		if err := decodeStrict(row.Value, &cfg); err != nil {
			return nil, err
		}
		if cfg.DefaultGateID == gid {
			p.DefaultFetchGate, p.subscriptionSettings = true, row
		}
	} else if !ent.IsNotFound(err) {
		return nil, err
	}
	if row, err := db.Setting.Query().Where(setting.KeyEQ(publicLayersSettingKey)).Only(ctx); err == nil {
		cfg, err := parsePublicLayersSettingRow(row)
		if err != nil {
			return nil, err
		}
		if cfg.FetchMode == publicLayerFetchGate && cfg.FetchGateID == gid {
			p.PublicLayersFetchGate, p.publicLayersSettings = true, row
			p.Notes = append(p.Notes, "该 VPS 被设为公开数据图层代拉 VPS，删除后将清除绑定并显示「代拉 VPS 已删除」，不会静默切回中心直连。")
		}
	} else if !ent.IsNotFound(err) {
		return nil, err
	}
	p.taskIDs, err = pendingGateTaskIDs(ctx, db, gid)
	if err != nil {
		return nil, err
	}
	p.PendingTasks = len(p.taskIDs)
	nodes, err := db.Node.Query().Where(node.GateIDEQ(gid)).Order(ent.Asc(node.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		p.Nodes = append(p.Nodes, gateDeleteObject{n.ID, n.Name})
		p.nodeIDs = append(p.nodeIDs, n.ID)
		p.edgePoolIDs = append(p.edgePoolIDs, edgeMembershipPoolID(n))
	}
	exits, err := db.Exit.Query().Where(entexit.Or(entexit.GateIDEQ(gid), entexit.ExitNodeIDIn(p.nodeIDs...))).Order(ent.Asc(entexit.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range exits {
		name := e.Remark
		if name == "" {
			name = exitKindLabel(string(e.Kind)) + " #" + itoa(e.ID)
		}
		if exitGateID(e) == gid {
			p.Exits = append(p.Exits, gateDeleteObject{e.ID, name})
			p.exitIDs = append(p.exitIDs, e.ID)
		} else if e.ExitNodeID != nil {
			p.BlockedExits = append(p.BlockedExits, gateDeleteObject{e.ID, name})
			p.blockedExitIDs = append(p.blockedExitIDs, e.ID)
			bound, berr := db.ExitBinding.Query().Where(exitbinding.ExitIDEQ(e.ID)).All(ctx)
			if berr != nil {
				return nil, berr
			}
			for _, b := range bound {
				id := b.GateID
				if id != gid && !slices.Contains(p.affectedGates, id) {
					p.affectedGates = append(p.affectedGates, id)
				}
			}
		}
	}
	pinnedExits, err := db.Exit.Query().Where(entexit.PinnedGateIDEQ(gid)).Order(ent.Asc(entexit.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range pinnedExits {
		if slices.Contains(p.exitIDs, e.ID) || slices.Contains(p.blockedExitIDs, e.ID) {
			continue
		}
		name := e.Remark
		if name == "" {
			name = exitKindLabel(string(e.Kind)) + " #" + itoa(e.ID)
		}
		p.PinnedExits = append(p.PinnedExits, gateDeleteObject{e.ID, name})
		p.pinnedExitIDs = append(p.pinnedExitIDs, e.ID)
	}
	chains, err := db.Chain.Query().Where(chain.Or(chain.EntryNodeIDIn(p.nodeIDs...), chain.ExitIDIn(p.exitIDs...))).Order(ent.Asc(chain.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, ch := range chains {
		p.Chains = append(p.Chains, gateDeleteObject{ch.ID, ch.Name})
		p.chainIDs = append(p.chainIDs, ch.ID)
	}
	p.Routes, err = db.Route.Query().Where(route.Or(route.GateIDEQ(gid), route.NodeIDIn(p.nodeIDs...), route.ExitIDIn(p.exitIDs...))).Order(ent.Asc(route.FieldID)).IDs(ctx)
	if err != nil {
		return nil, err
	}
	if p.Routes == nil {
		p.Routes = []int{}
	}
	internalPreds := []predicate.Credential{
		credential.And(credential.StatsKeyHasPrefix("exitx-"), credential.StatsKeyHasSuffix(uotEntryCredentialSuffix(gid))),
	}
	if len(p.exitIDs) > 0 {
		internalKeys := make([]string, 0, len(p.exitIDs))
		for _, eid := range p.exitIDs {
			internalKeys = append(internalKeys, exitCredentialKey(eid))
			internalPreds = append(internalPreds, credential.StatsKeyHasPrefix(uotExitCredentialPrefix(eid)))
		}
		internalPreds = append(internalPreds, credential.StatsKeyIn(internalKeys...))
	}
	creds, err := db.Credential.Query().Where(credential.Or(
		credential.NodeIDIn(p.nodeIDs...),
		credential.ChainIDIn(p.chainIDs...),
		credential.And(credential.InternalEQ(true), credential.PurposeNEQ("probe"), credential.Or(internalPreds...)),
	)).Order(ent.Asc(credential.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, cr := range creds {
		p.Credentials = append(p.Credentials, cr.ID)
		if !slices.Contains(p.nodeIDs, cr.NodeID) {
			n, e := db.Node.Get(ctx, cr.NodeID)
			if e != nil {
				return nil, e
			}
			if n.GateID != gid && !slices.Contains(p.affectedGates, n.GateID) {
				p.affectedGates = append(p.affectedGates, n.GateID)
			}
		}
	}
	users, err := db.User.Query().All(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if overlapsIDs(u.NodeIds, p.nodeIDs) {
			p.users = append(p.users, u)
			p.Users = append(p.Users, u.ID)
		}
	}
	links, err := db.Link.Query().All(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		if overlapsIDs(l.NodeIds, p.nodeIDs) || overlapsIDs(l.ChainIds, p.chainIDs) {
			p.links = append(p.links, l)
			p.Links = append(p.Links, l.ID)
		}
	}
	certs, err := db.Certificate.Query().Where(certificate.GateIDEQ(gid)).Order(ent.Asc(certificate.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, cert := range certs {
		p.Certificates = append(p.Certificates, gateDeleteObject{cert.ID, cert.Name})
		p.certificates = append(p.certificates, cert)
	}
	laya, err := db.Setting.Query().Where(setting.KeyEQ("laya")).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if laya != nil {
		var config layaSettings
		b, err := json.Marshal(laya.Value)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &config); err != nil {
			return nil, err
		}
		if config.Mode == "gate" && config.GateID == gid {
			p.Laya = true
			p.laya = laya
			p.WillStopLaya = p.Colocated && config.Enabled
		} else if p.Colocated && config.Mode == "center" && config.Enabled {
			p.Laya = true
			p.laya = laya
			p.WillStopLaya = true
		}
	}
	if p.WillStopLaya {
		p.Notes = append(p.Notes, "Laya 将停止并解除绑定。")
	}
	slices.Sort(p.Users)
	slices.Sort(p.Links)
	slices.Sort(p.affectedGates)
	// Include selection contents, not only affected counts, to reject stale
	// confirmations after another administrator changes an authorization.
	selections := map[string]any{}
	for _, u := range p.users {
		selections["user:"+itoa(u.ID)] = u.NodeIds
	}
	for _, l := range p.links {
		selections["link:"+itoa(l.ID)] = []any{l.NodeIds, l.ChainIds}
	}
	// Heartbeats and lease activity can change while the confirmation dialog is open.
	stable := *p
	stable.Online, stable.PendingTasks, stable.Notes = false, 0, nil
	p.Revision = version([]any{stable, g.Status, g.PublicKey, g.ConfigRevision, nodes, exits, pinnedExits, chains, selections, certs, p.laya, p.subscriptionSettings, p.publicLayersSettings})
	return p, nil
}

func pendingGateTaskIDs(ctx context.Context, db *ent.Client, gid int) ([]string, error) {
	rows, err := db.WorkerTask.Query().Where(workertask.StatusIn("pending", "queued", "leased", "running", "cancelling")).
		Select(workertask.FieldID, workertask.FieldStatus, workertask.FieldGateID, workertask.FieldLegacyID, workertask.FieldCandidates).All(ctx)
	if err != nil {
		return nil, err
	}
	legacy, err := db.GateAction.Query().Where(gateaction.GateIDEQ(gid)).IDs(ctx)
	if err != nil {
		return nil, err
	}
	actions := make(map[int]bool, len(legacy))
	for _, id := range legacy {
		actions[id] = true
	}
	var ids []string
	for _, row := range rows {
		var candidates []int
		target := row.GateID == gid
		if row.Status == "pending" || row.Status == "queued" {
			if err := json.Unmarshal([]byte(row.Candidates), &candidates); err != nil { // json-err-tolerated: fall back to row.GateID when pending task candidates JSON is unreadable
				slog.WarnContext(ctx, "decode pending task candidates failed", "task_id", row.ID, "err", sanitizeReasonError(err))
			} else if len(candidates) > 0 {
				target = candidates[0] == gid
			}
		}
		if target || actions[row.LegacyID] {
			ids = append(ids, row.ID)
		}
	}
	return ids, nil
}

func overlapsIDs(values, remove []int) bool {
	for _, id := range values {
		if slices.Contains(remove, id) {
			return true
		}
	}
	return false
}

func withoutIDs(values, remove []int) []int {
	out := make([]int, 0, len(values))
	for _, id := range values {
		if !slices.Contains(remove, id) {
			out = append(out, id)
		}
	}
	return out
}

func gateDeleteFailure(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errGateDeleteName):
		failDetail(c, 422, err.Error(), "请输入与 VPS 名称完全一致的确认名称", nil)
	case errors.Is(err, errGateDeleteStale):
		failDetail(c, 409, err.Error(), "影响范围已变化或预览已过期，请重新预览", nil)
	case ent.IsNotFound(err):
		failure(c, 404, "gate_not_found")
	default:
		failInternal(c, 503, "gate_delete_failed", err)
	}
}

func (s *Server) previewGateDeletion(c *gin.Context) {
	gid, ok := subParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var outcome error
	finish := operationStage(ctx, "gate.delete.preview", "gate_id", gid)
	defer func() { finish(outcome) }()
	observed, err := s.cachedGateSeenAt(ctx, gid)
	if err != nil {
		outcome = err
		gateDeleteFailure(c, err)
		return
	}
	tx, err := s.Store.Ent.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		outcome = err
		gateDeleteFailure(c, err)
		return
	}
	defer tx.Rollback()
	plan, err := gateDeletionPlan(ctx, tx.Client(), gid, observed)
	if err != nil {
		outcome = err
		gateDeleteFailure(c, err)
		return
	}
	_ = tx.Rollback()
	plan.CFDNSHostname = s.gateCFDNSHostname(ctx, gid)
	claim := gateDeleteClaim{GateID: gid, Actor: c.GetInt("user_id"), Revision: plan.Revision, Expires: time.Now().Add(10 * time.Minute)}
	raw, err := json.Marshal(claim)
	var token string
	if err == nil {
		token, err = s.Crypto.Encrypt(string(raw))
	}
	if err != nil {
		outcome = err
		gateDeleteFailure(c, err)
		return
	}
	c.JSON(200, gin.H{"impact": plan, "preview_token": token, "expires_at": claim.Expires})
}

func (s *Server) deleteGate(c *gin.Context) {
	gid, ok := subParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		PreviewToken string  `json:"preview_token"`
		ConfirmName  *string `json:"confirm_name"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		failure(c, 400, "invalid_request")
		return
	}
	ctx := c.Request.Context()
	var outcome error
	finish := operationStage(ctx, "gate.delete", "gate_id", gid, "actor_id", c.GetInt("user_id"))
	ctx = WithRevisionCause(ctx, "gate.delete", c.GetInt("user_id"))
	defer func() { finish(outcome) }()
	var claim gateDeleteClaim
	if req.PreviewToken != "" {
		raw, err := s.Crypto.Decrypt(req.PreviewToken)
		if err != nil {
			outcome = errGateDeleteStale
			gateDeleteFailure(c, outcome)
			return
		}
		if err = json.Unmarshal([]byte(raw), &claim); err != nil || claim.GateID != gid || claim.Actor != c.GetInt("user_id") || !time.Now().Before(claim.Expires) {
			outcome = errGateDeleteStale
			gateDeleteFailure(c, outcome)
			return
		}
	}
	preGate, err := s.Store.Ent.Gate.Get(ctx, gid)
	if err != nil {
		outcome = err
		gateDeleteFailure(c, err)
		return
	}
	// Resolve DNS (s.locate) and flush rollups outside the 5 nested locks.
	place := s.locate(ctx, preGate.PublicHost)
	if err = s.flushGateRollups(ctx, gid, time.Now().UTC()); err != nil {
		outcome = err
		gateDeleteFailure(c, err)
		return
	}
	var plan *gateDeletePlan
	err = s.Store.Lock.Do(ctx, "cred-sync", func(ctx context.Context) error {
		return s.Store.Lock.Do(ctx, "gate-network:"+itoa(gid), func(ctx context.Context) error {
			return s.Store.Lock.Do(ctx, "laya-settings", func(ctx context.Context) error {
				return s.Store.Lock.Do(ctx, "gate-capabilities:"+itoa(gid), func(ctx context.Context) error {
					return s.Store.Lock.Do(ctx, "worker-dispatch", func(ctx context.Context) error {
						observed, err := s.cachedGateSeenAt(ctx, gid)
						if err != nil {
							return err
						}
						tx, err := s.Store.Ent.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
						if err != nil {
							return err
						}
						defer tx.Rollback()
						plan, err = gateDeletionPlan(ctx, tx.Client(), gid, observed)
						if err != nil {
							return err
						}
						plan.place = place
						if plan.RequireConfirmName && (req.ConfirmName == nil || *req.ConfirmName != plan.Gate.Name) {
							return errGateDeleteName
						}
						if (plan.RequireConfirmName || req.PreviewToken != "") && plan.Revision != claim.Revision {
							return errGateDeleteStale
						}
						stage := operationStage(ctx, "gate.delete.references", "gate_id", gid)
						err = s.applyGateDeletion(ctx, tx, plan, c)
						stage(err)
						if err != nil {
							return err
						}
						return tx.Commit()
					})
				})
			})
		})
	})
	outcome = err
	if err != nil {
		gateDeleteFailure(c, err)
		return
	}
	// Invalidate gate and pending probe state only after commit. KV cleanup cannot
	// roll back SQL; missing rows already prevent late results from restoring references.
	s.invalidateGateIPDirectory()
	warnings := []string{}
	if err := s.forgetGateState(ctx, gid); err != nil {
		slog.WarnContext(ctx, "failed to clear Gate KV state", "gate_id", gid, "error", err)
		warnings = append(warnings, "VPS 状态记录清理待重试")
	}
	var exitCleanupErr error
	for _, eid := range plan.exitIDs {
		exitCleanupErr = errors.Join(exitCleanupErr, s.forgetExitState(ctx, eid))
	}
	if exitCleanupErr != nil {
		slog.WarnContext(ctx, "failed to clear Gate exit KV state", "gate_id", gid, "error", exitCleanupErr)
		warnings = append(warnings, "出口实测记录清理待重试")
	}
	plan.CFDNSHostname = s.gateCFDNSHostname(ctx, gid)
	if w := s.cleanupGateCFDNS(ctx, gid); w != "" {
		warnings = append(warnings, w)
	}
	s.reconcileDeletion(ctx)
	for _, id := range plan.nodeIDs {
		if err := s.forgetNodeProbes(ctx, id); err != nil {
			warnings = append(warnings, "节点实测记录清理待重试")
		}
	}
	if _, err := s.pruneGroupMembers(ctx); err != nil {
		warnings = append(warnings, "客户端分组里的失效线路清理待重试")
	}
	for _, id := range append(plan.affectedGates, gid) {
		s.waiters.notify(id)
		if err := s.Store.Notifications.Publish(ctx, "gate:"+itoa(id)); err != nil {
			warnings = append(warnings, "配置已更新，等待 VPS 下次轮询领取")
		}
	}
	s.notifyConsole("gate", itoa(gid))
	s.notifyConsole("exits", "")
	s.notifyConsole("notices", "")
	s.notifyConsole("sync", "")
	if plan.WillStopLaya {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		mode, _ := plan.laya.Value["mode"].(string)
		if err := s.stopDeletedGateLaya(stopCtx, mode); err != nil {
			warnings = append(warnings, "Laya 已解绑，停止未确认")
		}
		cancel()
	}
	c.JSON(200, gin.H{"deleted": true, "impact": plan, "tombstone_id": plan.Gate.ID, "waiting_confirm": plan.EverSeen,
		"warnings": warnings, "verify_stop_command": plan.VerifyStopCommand, "verify_log_command": plan.VerifyLogCommand, "uninstall_command": plan.UninstallCommand})
}

func (s *Server) forgetGateState(ctx context.Context, gid int) error {
	sid := itoa(gid)
	s.restartWindows().forget(gid)
	exact := []string{
		"laya-gate-job:" + sid,
		gateApplyFailAuditKey(gid),
		"gate-kernel-events:" + sid,
		"gate-kernel-events:" + sid + ".corrupt",
		certPushKey(gid),
		executionKey(gid),
		"cf-migrate-fail:" + sid,
		"cf-migrate-wait:" + sid,
		deliveredConfigKey(gid),
		deliveredPendingKey(gid),
		deliveredPendingKey(gid) + ".corrupt",
		restartHoldKey(gid),
		restartAllowKey(gid),
	}
	err := s.Store.KV.Del(ctx, exact...)
	prefixes := []string{
		"cert-grant:" + sid + ":",
		"gate-challenge:" + sid + ":",
		"ops-auto:" + sid + ":",
		alertStatePrefix + alertGateOffline + ":gate:" + sid + "|",
		alertStatePrefix + alertVPSTraffic + ":gate:" + sid + "|",
		alertStatePrefix + alertGateExpiry + ":gate:" + sid + "|",
		alertStatePrefix + alertTrafficLeak + ":gate:" + sid + ":",
	}
	for _, prefix := range prefixes {
		err = errors.Join(err, s.Store.KV.DelPrefix(ctx, prefix))
	}
	gateSuffix := ":gate:" + sid
	for _, prefix := range []string{"exit-probe:", "source-exit:"} {
		err = errors.Join(err, s.deleteKVBySuffix(ctx, prefix, gateSuffix))
	}
	if s.Store.Transient != nil {
		err = errors.Join(err, s.Store.Transient.Del(ctx, "browser-test:"+sid, "worker-resources:"+sid, gateCenterSwitchKeyPrefix+sid))
	}
	return err
}

func (s *Server) forgetExitState(ctx context.Context, exitID int) error {
	owner := exitOwner(exitID)
	err := s.Store.KV.Del(ctx, exitProbeKey(owner), sourceExitKey(owner), concurrencySnapshotKey("exit", exitID))
	prefixes := []string{
		exitProbeKey(owner) + ":",
		sourceExitKey(owner) + ":",
		alertStatePrefix + alertExitExpiry + ":exit:" + itoa(exitID) + "|",
	}
	for _, prefix := range prefixes {
		err = errors.Join(err, s.Store.KV.DelPrefix(ctx, prefix))
	}
	return err
}

func (s *Server) deleteKVBySuffix(ctx context.Context, prefix, suffix string) error {
	cursor := ""
	var outErr error
	for {
		keys, next, err := s.Store.KV.KeysPage(ctx, prefix, cursor, 200)
		if err != nil {
			return errors.Join(outErr, err)
		}
		var matched []string
		for _, k := range keys {
			if strings.HasSuffix(k, suffix) {
				matched = append(matched, k)
			}
		}
		if len(matched) > 0 {
			outErr = errors.Join(outErr, s.Store.KV.Del(ctx, matched...))
		}
		if next == "" {
			return outErr
		}
		if next == cursor {
			return errors.Join(outErr, errors.New("kv pagination cursor did not advance"))
		}
		cursor = next
	}
}

func (s *Server) stopDeletedGateLaya(ctx context.Context, mode string) (err error) {
	finish := operationStage(ctx, "gate.delete.laya.stop", "mode", mode)
	defer func() { finish(err) }()
	if mode == "gate" {
		return gatehost.StopInstalledLaya(ctx)
	}
	doc, err := s.layaHostDeployment()
	if err != nil {
		return err
	}
	_, err = s.layaHostCall(ctx, doc, "stop")
	return err
}

func (s *Server) applyGateDeletion(ctx context.Context, tx *ent.Tx, p *gateDeletePlan, c *gin.Context) error {
	gid := p.Gate.ID
	// A retained identity tombstone distinguishes an explicit deletion from a
	// database outage. The old device must still receive a revocation response.
	at := time.Now().UTC()
	nodeRows, err := tx.Node.Query().Where(node.GateIDEQ(gid)).All(ctx)
	if err != nil {
		return err
	}
	nodeNames := make(map[string]string, len(nodeRows))
	for _, n := range nodeRows {
		nodeNames["node:"+itoa(n.ID)] = n.Name
	}
	for _, ch := range p.Chains {
		nodeNames["chain:"+itoa(ch.ID)] = ch.Name
	}
	g := p.gate
	asset := map[string]any{"expires_at": g.ExpiresAt, "provider_name": g.ProviderName, "provider_url": g.ProviderURL, "renewal_cycle": g.RenewalCycle, "renewal_amount_minor": g.RenewalAmountMinor, "renewal_currency": g.RenewalCurrency, "billing_note": g.BillingNote}
	if len(p.exitIDs) > 0 {
		asset["exit_ids"] = append([]int(nil), p.exitIDs...)
	}
	placeJSON := map[string]any{}
	if raw, marshalErr := json.Marshal(p.place); marshalErr != nil {
		return marshalErr
	} else if err := json.Unmarshal(raw, &placeJSON); err != nil {
		return err
	}
	archive := tx.GateArchive.Create().SetGateID(gid).SetName(g.Name).SetRole(string(g.Role)).SetHostname(g.Hostname).SetPublicHost(g.PublicHost).SetArch(g.Arch).SetVersion(g.Version).SetNodeNamesJSON(nodeNames).SetAssetJSON(asset).SetCreatedAt(g.CreatedAt).SetDeletedAt(at)
	if len(placeJSON) > 0 {
		archive.SetPlaceJSON(placeJSON)
	}
	if err := archive.Exec(ctx); err != nil {
		return err
	}
	err = tx.Resource.Create().SetKind(deletedGateKind).SetKey(itoa(gid)).SetData(map[string]any{
		"gate_id": gid, "name": p.Gate.Name, "center": p.gate.CenterURL, "public_key": p.gate.PublicKey,
		"revoked_at": at, "trace_id": taskTrace(ctx),
	}).Exec(ctx)
	if err != nil {
		return err
	}
	if err := tx.SubSource.Update().Where(subsource.GateIDEQ(gid)).SetGateID(0).Exec(ctx); err != nil {
		return err
	}
	if len(p.edgeFeedIDs) > 0 {
		if err := tx.EdgeFeed.Update().
			Where(edgefeed.IDIn(p.edgeFeedIDs...)).
			SetEnabled(false).
			ClearFetchGateID().
			SetLastStatus("error").
			SetLastError("原抓取 VPS 已删除，已自动停用该优选源，请重新指定抓取出口后再启用").
			Exec(ctx); err != nil {
			return err
		}
	}
	if p.subscriptionSettings != nil {
		values := p.subscriptionSettings.Value
		values["default_gate_id"] = 0
		if err := tx.Setting.UpdateOneID(p.subscriptionSettings.ID).SetValue(values).AddRevision(1).Exec(ctx); err != nil {
			return err
		}
	}
	if p.publicLayersSettings != nil {
		values := p.publicLayersSettings.Value
		values["fetch_gate_id"] = 0
		values["fetch_gate_deleted"] = true
		if err := tx.Setting.UpdateOneID(p.publicLayersSettings.ID).SetValue(values).AddRevision(1).Exec(ctx); err != nil {
			return err
		}
		if err := tx.Audit.Create().
			SetActor(c.GetInt("user_id")).
			SetAction("public_layers.fetch_gate_cleared").
			SetTarget("gate:" + itoa(gid)).
			SetResult("ok").
			SetIP(c.ClientIP()).
			SetDetail(traceDetail(c)).
			Exec(ctx); err != nil {
			return err
		}
	}
	if err := tx.WorkerTask.Update().Where(workertask.IDIn(p.taskIDs...), workertask.StatusIn("pending", "queued", "leased", "running", "cancelling")).
		SetStatus("cancelled").SetProjectionAfter(-1).SetError(`{"code":"gate_revoked","origin":"gate.delete"}`).Exec(ctx); err != nil {
		return err
	}
	if err := tx.WorkerAttempt.Update().Where(workerattempt.IDIn(p.taskIDs...), workerattempt.FinishedAt(0)).
		SetFinishedAt(at.UnixMilli()).SetOutcome("cancelled").Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.WorkerCapability.Delete().Where(workercapability.IDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	// Retain certificate material and IDs used by other nodes. Only the
	// removed device binding and its renewal capability disappear.
	for _, cert := range p.certificates {
		update := tx.Certificate.UpdateOneID(cert.ID).ClearGateID()
		if cert.Source == certificate.SourceAcme || cert.Source == certificate.SourcePanel {
			update.SetStatus(certificate.StatusFailed).SetLastError("VPS 已删除，原设备证书管理不可用；现有证书材料保留")
		}
		if err := update.Exec(ctx); err != nil {
			return err
		}
	}
	if p.laya != nil {
		value := p.laya.Value
		value["enabled"], value["gate_id"] = false, 0
		if err := tx.Setting.UpdateOneID(p.laya.ID).SetValue(value).AddRevision(1).Exec(ctx); err != nil {
			return err
		}
	}
	for _, e := range p.BlockedExits {
		if err := tx.Exit.UpdateOneID(e.ID).SetKind(entexit.KindBlackhole).ClearExitNodeID().SetEnabled(true).SetPinMode(entexit.PinModeUnrestricted).ClearPinnedGateID().SetPinnedGateName("").SetRemark("原落地 VPS 已删除，流量已拦截").Exec(ctx); err != nil {
			return err
		}
	}
	if len(p.pinnedExitIDs) > 0 {
		if _, err := tx.Exit.Update().
			Where(entexit.IDIn(p.pinnedExitIDs...)).
			SetPinMode(entexit.PinModePendingRebind).
			ClearPinnedGateID().
			SetPinnedGateName(p.Gate.Name).
			SetEnabled(false).
			AddPolicyVersion(1).
			Save(ctx); err != nil {
			return err
		}
	}
	if err := pruneNodeGrantsTx(ctx, tx, p.nodeIDs); err != nil {
		return err
	}
	for _, l := range p.links {
		if err := tx.Link.UpdateOneID(l.ID).SetNodeIds(withoutIDs(l.NodeIds, p.nodeIDs)).SetChainIds(withoutIDs(l.ChainIds, p.chainIDs)).Exec(ctx); err != nil {
			return err
		}
	}
	journals, err := tx.Resource.Query().Where(resource.KindEQ("credential-sync")).All(ctx)
	if err != nil {
		return err
	}
	for _, row := range journals {
		var journal struct {
			Gates []int `json:"gates"`
		}
		if err := decodeStrict(row.Data, &journal); err != nil {
			return err
		}
		if slices.Contains(journal.Gates, gid) {
			if err := tx.Resource.UpdateOneID(row.ID).SetData(map[string]any{"gates": withoutIDs(journal.Gates, []int{gid})}).Exec(ctx); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Credential.Delete().Where(credential.IDIn(p.Credentials...)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Chain.Delete().Where(chain.IDIn(p.chainIDs...)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Route.Delete().Where(route.IDIn(p.Routes...)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Node.Delete().Where(node.IDIn(p.nodeIDs...)).Exec(ctx); err != nil {
		return err
	}
	if err := bumpEdgePoolRevisions(ctx, tx.Client(), p.edgePoolIDs...); err != nil {
		return err
	}
	if _, err := tx.ExitBinding.Delete().Where(exitbinding.Or(exitbinding.GateIDEQ(gid), exitbinding.ExitIDIn(p.exitIDs...))).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Exit.Delete().Where(entexit.IDIn(p.exitIDs...)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Budget.Delete().Where(budget.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	actionIDs, err := tx.GateAction.Query().Where(gateaction.GateIDEQ(gid)).IDs(ctx)
	if err != nil {
		return err
	}
	if err := resolveDeletedActions(ctx, tx, actionIDs); err != nil {
		return err
	}
	if _, err := tx.GateAction.Delete().Where(gateaction.GateIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.RateSample.Delete().Where(ratesample.Or(ratesample.NodeIDIn(p.nodeIDs...), ratesample.ChainIDIn(p.chainIDs...))).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Sample.Delete().Where(sample.ScopeEQ(sample.ScopeGate), sample.SubjectIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Resource.Delete().Where(resource.KindIn(gateTrafficKind, gateTrafficConfigKind), resource.KeyEQ(itoa(gid))).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Resource.Delete().Where(resource.KindIn(credTombstoneKind, trafficLeakKind, "gate-meter-epoch"), resource.Or(resource.OwnerIDEQ(gid), resource.KeyHasPrefix(itoa(gid)+":"))).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Resource.Delete().Where(resource.KindIn(ruleMeterKind, ruleDailyKind, domainDailyKind, domainBaselineKind, domainCoverageKind, browserConfigKind, browserSessionKind, exitRevokeKind), resource.OwnerIDEQ(gid)).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.Resource.Delete().Where(resource.KindIn(outboundBridgeKind, domainObserverKind), resource.KeyEQ(itoa(gid))).Exec(ctx); err != nil {
		return err
	}
	uotAffected, err := s.pruneUoTOnGateDeleteTx(ctx, tx, gid, p.nodeIDs, p.exitIDs)
	if err != nil {
		return err
	}
	p.affectedGates = append(p.affectedGates, uotAffected...)
	if err := advanceRevocations(ctx, tx, p.affectedGates); err != nil {
		return err
	}
	if err := tx.Gate.DeleteOneID(gid).Exec(ctx); err != nil {
		return err
	}
	return tx.Audit.Create().SetActor(c.GetInt("user_id")).SetAction("gate.delete").SetTarget("gate:" + itoa(gid)).SetResult("ok").SetIP(c.ClientIP()).SetDetail(traceDetail(c)).Exec(ctx)
}

type gateTombstone struct {
	GateID         int        `json:"gate_id"`
	Name           string     `json:"name"`
	Center         string     `json:"center"`
	PublicKey      string     `json:"public_key"`
	RevokedAt      time.Time  `json:"revoked_at"`
	LastRejectedAt *time.Time `json:"last_rejected_at"`
}

func (s *Server) deletedGate(ctx context.Context, gid int) (*ent.Resource, error) {
	return s.Store.Ent.Resource.Query().Where(resource.KindEQ(deletedGateKind), resource.KeyEQ(itoa(gid))).Only(ctx)
}

func decodeTombstone(row *ent.Resource) (gateTombstone, error) {
	var tomb gateTombstone
	b, err := json.Marshal(row.Data)
	if err == nil {
		err = json.Unmarshal(b, &tomb)
	}
	if tomb.GateID == 0 {
		tomb.GateID = atoiOr(row.Key)
	}
	if tomb.RevokedAt.IsZero() {
		tomb.RevokedAt = row.CreatedAt
	}
	return tomb, err
}

func (s *Server) getGateTombstone(c *gin.Context) {
	id, ok := subParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	row, err := s.deletedGate(ctx, id)
	if ent.IsNotFound(err) {
		failure(c, 404, "gate_tombstone_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "gate_tombstone_unavailable", err)
		return
	}
	t, err := decodeTombstone(row)
	if err != nil {
		failInternal(c, 503, "gate_tombstone_unavailable", err)
		return
	}
	rejected := t.LastRejectedAt != nil
	status := "pending"
	if rejected {
		status = "rejected"
	}
	c.JSON(200, gin.H{"id": id, "gate_id": t.GateID, "name": t.Name, "revoked_at": t.RevokedAt,
		"last_rejected_at": t.LastRejectedAt, "rejected": rejected, "status": status})
}

func (s *Server) noteDeletedGateRejection(ctx context.Context, row *ent.Resource) error {
	finish := operationStage(ctx, "gate.revocation.delivered", "tombstone_id", row.ID, "gate_id", atoiOr(row.Key))
	err := s.Store.Lock.Do(ctx, "gate-tombstone:"+row.Key, func(ctx context.Context) error {
		current, err := s.Store.Ent.Resource.Get(ctx, row.ID)
		if err != nil {
			return err
		}
		current.Data["last_rejected_at"] = time.Now().UTC()
		current.Data["last_rejected_trace_id"] = taskTrace(ctx)
		return s.Store.Ent.Resource.UpdateOneID(row.ID).SetData(current.Data).Exec(ctx)
	})
	finish(err)
	return err
}

func (s *Server) rejectDeletedGate(c *gin.Context, id int) bool {
	ctx := c.Request.Context()
	row, err := s.deletedGate(ctx, id)
	if ent.IsNotFound(err) {
		return false
	}
	if err != nil {
		failInternal(c, 503, "auth_unavailable", err)
		return true
	}
	t, err := decodeTombstone(row)
	if err != nil {
		failInternal(c, 503, "auth_unavailable", fmt.Errorf("decode device revocation: %w", err))
		return true
	}
	s.rejectTombstonedIdentity(c, row, t)
	return true
}

// A no-op update locks the identity until the caller's transaction commits.
// Deletion and creation must not commit a new deployment against a removed VPS.
func lockActiveGates(ctx context.Context, db *ent.Client, ids ...int) error {
	ids = dedupe(ids)
	slices.Sort(ids)
	for _, id := range ids {
		n, err := db.Gate.Update().Where(gate.IDEQ(id), gate.StatusEQ(gate.StatusActive)).SetStatus(gate.StatusActive).Save(ctx)
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("gate_not_active")
		}
	}
	return nil
}

// lockGateAnyStatus 在事务内锁定 Gate 行（无论活跃或已吊销），避免回收分支被已吊销状态阻断。
func lockGateAnyStatus(ctx context.Context, db *ent.Client, id int) (*ent.Gate, error) {
	for range 2 {
		g, err := db.Gate.Get(ctx, id)
		if ent.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		n, err := db.Gate.Update().Where(gate.IDEQ(id), gate.StatusEQ(g.Status)).SetStatus(g.Status).Save(ctx)
		if err != nil {
			return nil, err
		}
		if n == 1 {
			return db.Gate.Get(ctx, id)
		}
	}
	return nil, errors.New("gate_lock_conflict")
}

func lockGatesAnyStatus(ctx context.Context, db *ent.Client, ids ...int) (map[int]*ent.Gate, error) {
	ids = dedupe(ids)
	slices.Sort(ids)
	out := make(map[int]*ent.Gate, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		g, err := lockGateAnyStatus(ctx, db, id)
		if err != nil {
			return nil, err
		}
		if g != nil {
			out[id] = g
		}
	}
	return out, nil
}

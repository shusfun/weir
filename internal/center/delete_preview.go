package center

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/internal/store/ent/credential"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/exitbinding"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/store/ent/subprofile"
	"github.com/shusfun/weir/internal/store/ent/user"
)

const (
	deletePreviewTTL        = 5 * time.Minute
	deletePreviewKindNode   = "node"
	deletePreviewKindSource = "source"
)

var (
	errDeletePreviewRequired = errors.New("delete_preview_required")
	errDeletePreviewStale    = errors.New("delete_preview_stale")
)

type deletePreviewClaim struct {
	Kind        string    `json:"kind"`
	ID          int       `json:"id"`
	Fingerprint string    `json:"fingerprint"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type deletePreviewNodeSummary struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	GateID   int    `json:"gate_id"`
	Protocol string `json:"protocol,omitempty"`
	Role     string `json:"role,omitempty"`
	ExitID   int    `json:"exit_id,omitempty"`
}

type deletePreviewSourceSummary struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type deletePreviewUser struct {
	ID    int    `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
	Scope string `json:"scope"` // explicit / all_nodes
}

type deletePreviewChain struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	UserID      int    `json:"user_id"`
	EntryNodeID int    `json:"entry_node_id"`
	ExitID      int    `json:"exit_id"`
	Enabled     bool   `json:"enabled"`
}

type deletePreviewPolicyGroup struct {
	UserID     int    `json:"user_id"`
	UserEmail  string `json:"user_email"`
	GroupID    int    `json:"group_id"`
	GroupName  string `json:"group_name"`
	WillDelete bool   `json:"will_delete"`
}

type deletePreviewExit struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	GateID     int    `json:"gate_id,omitempty"`
	Kind       string `json:"kind"`
	PolicyType string `json:"policy_type,omitempty"`
}

type deletePreviewProfile struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	ReferenceType string `json:"reference_type"` // explicit / all_sources
	Enabled       bool   `json:"enabled"`
}

type deletePreviewRoute struct {
	ID     int    `json:"id"`
	GateID int    `json:"gate_id"`
	Domain string `json:"domain,omitempty"`
	IP     string `json:"ip,omitempty"`
	ExitID int    `json:"exit_id"`
}

type nodeDeletePlanResult struct {
	Kind             string                     `json:"kind"`
	Node             deletePreviewNodeSummary   `json:"node"`
	Blocked          bool                       `json:"blocked"`
	BlockReason      string                     `json:"block_reason,omitempty"`
	BlockingExits    []deletePreviewExit        `json:"blocking_exits"`
	Users            []deletePreviewUser        `json:"users"`
	AllNodesUsers    []deletePreviewUser        `json:"all_nodes_users"`
	AllNodesCount    int                        `json:"all_nodes_count"`
	AllNodesNote     string                     `json:"all_nodes_note,omitempty"`
	Chains           []deletePreviewChain       `json:"chains"`
	PolicyGroups     []deletePreviewPolicyGroup `json:"policy_groups"`
	Routes           []deletePreviewRoute       `json:"routes"`
	CredentialsCount int                        `json:"credentials_count"`
	Fingerprint      string                     `json:"fingerprint"`
	PreviewToken     string                     `json:"preview_token"`
	ExpiresAt        time.Time                  `json:"expires_at"`
}

type subSourceDeletePlanResult struct {
	Kind          string                     `json:"kind"`
	Source        deletePreviewSourceSummary `json:"source"`
	Blocked       bool                       `json:"blocked"`
	BlockReason   string                     `json:"block_reason,omitempty"`
	Exits         []deletePreviewExit        `json:"exits"`
	ExitBindings  []deletePreviewExit        `json:"exit_bindings"`
	BlockingExits []deletePreviewExit        `json:"blocking_exits"`
	Profiles      []deletePreviewProfile     `json:"profiles"`
	Nodes         []deletePreviewNodeSummary `json:"nodes"`
	Chains        []deletePreviewChain       `json:"chains"`
	PolicyGroups  []deletePreviewPolicyGroup `json:"policy_groups"`
	Routes        []deletePreviewRoute       `json:"routes"`
	Fingerprint   string                     `json:"fingerprint"`
	PreviewToken  string                     `json:"preview_token"`
	ExpiresAt     time.Time                  `json:"expires_at"`
}

func (s *Server) deletePreviewRoutes(admin *gin.RouterGroup) {
	admin.POST("/nodes/:id/delete-preview", s.previewNodeDeletion)
	admin.POST("/subscriptions/sources/:id/delete-preview", s.previewSubSourceDeletion)
}

func (s *Server) issueDeletePreviewToken(kind string, id int, fingerprint string) (string, time.Time, error) {
	expiresAt := time.Now().UTC().Add(deletePreviewTTL)
	claim := deletePreviewClaim{
		Kind:        kind,
		ID:          id,
		Fingerprint: fingerprint,
		ExpiresAt:   expiresAt,
	}
	raw, err := json.Marshal(claim)
	if err != nil {
		return "", time.Time{}, err
	}
	token, err := s.Crypto.Encrypt(string(raw))
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

func (s *Server) verifyDeletePreviewToken(ctx context.Context, kind string, id int, token, currentFingerprint string) error {
	_ = ctx
	if strings.TrimSpace(token) == "" {
		return errDeletePreviewRequired
	}
	if s == nil || s.Crypto == nil {
		return errDeletePreviewStale
	}
	raw, err := s.Crypto.Decrypt(token)
	if err != nil {
		return errDeletePreviewStale
	}
	var claim deletePreviewClaim
	if err := json.Unmarshal([]byte(raw), &claim); err != nil {
		slog.WarnContext(ctx, "decode delete preview claim failed", "kind", kind, "id", id, "err", sanitizeReasonError(err))
		return wrapSentinelCause(errDeletePreviewStale, err)
	}
	if claim.Kind != kind || claim.ID != id || !time.Now().Before(claim.ExpiresAt) {
		return errDeletePreviewStale
	}
	if claim.Fingerprint == "" || claim.Fingerprint != currentFingerprint {
		return errDeletePreviewStale
	}
	return nil
}

func previewExitView(e *ent.Exit) deletePreviewExit {
	name := firstNonEmpty(e.Remark, exitKindLabel(string(e.Kind))+" #"+itoa(e.ID))
	gid := 0
	if e.GateID != nil {
		gid = *e.GateID
	}
	return deletePreviewExit{
		ID:         e.ID,
		Name:       name,
		GateID:     gid,
		Kind:       string(e.Kind),
		PolicyType: e.PolicyType,
	}
}

func collectPolicyGroupsImpact(users []*ent.User, droppedRefs map[string]bool) ([]deletePreviewPolicyGroup, error) {
	out := []deletePreviewPolicyGroup{}
	if len(droppedRefs) == 0 {
		return out, nil
	}
	for _, u := range users {
		p, err := loadPolicy(u)
		if err != nil {
			return nil, err
		}
		for _, g := range p.Groups {
			matched := false
			remaining := 0
			for _, ref := range g.Members {
				if droppedRefs[ref] {
					matched = true
				} else {
					remaining++
				}
			}
			if matched {
				out = append(out, deletePreviewPolicyGroup{
					UserID:     u.ID,
					UserEmail:  u.Email,
					GroupID:    g.ID,
					GroupName:  g.Name,
					WillDelete: remaining == 0,
				})
			}
		}
	}
	return out, nil
}

func (s *Server) nodeDeletePlan(ctx context.Context, db *ent.Client, id int) (*nodeDeletePlanResult, error) {
	n, err := db.Node.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	blockingRows, err := db.Exit.Query().Where(entexit.ExitNodeIDEQ(n.ID)).Order(ent.Asc(entexit.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	blockingExits := make([]deletePreviewExit, 0, len(blockingRows))
	for _, e := range blockingRows {
		blockingExits = append(blockingExits, previewExitView(e))
	}
	chainRows, err := db.Chain.Query().Where(chain.EntryNodeIDEQ(n.ID)).Order(ent.Asc(chain.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	chains := make([]deletePreviewChain, 0, len(chainRows))
	droppedRefs := map[string]bool{"node:" + itoa(n.ID): true}
	for _, ch := range chainRows {
		chains = append(chains, deletePreviewChain{
			ID:          ch.ID,
			Name:        ch.Name,
			UserID:      ch.UserID,
			EntryNodeID: ch.EntryNodeID,
			ExitID:      ch.ExitID,
			Enabled:     ch.Enabled,
		})
		droppedRefs["chain:"+itoa(ch.ID)] = true
	}
	routeRows, err := db.Route.Query().Where(route.NodeIDEQ(n.ID)).Order(ent.Asc(route.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	routes := make([]deletePreviewRoute, 0, len(routeRows))
	for _, rt := range routeRows {
		routes = append(routes, deletePreviewRoute{
			ID:     rt.ID,
			GateID: rt.GateID,
			Domain: rt.Domain,
			IP:     rt.IP,
			ExitID: rt.ExitID,
		})
	}
	credsCount, err := db.Credential.Query().Where(
		credential.NodeIDEQ(n.ID),
		credential.InternalEQ(false),
		credential.ProbeParentIDIsNil(),
	).Count(ctx)
	if err != nil {
		return nil, err
	}
	allUsers, err := db.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	explicitUsers := []deletePreviewUser{}
	allNodesUsers := []deletePreviewUser{}
	for _, u := range allUsers {
		if slices.Contains(u.NodeIds, n.ID) && userCanAccessNode(u, n) {
			explicitUsers = append(explicitUsers, deletePreviewUser{
				ID:    u.ID,
				Email: u.Email,
				Name:  u.Name,
				Scope: "explicit",
			})
		}
		if u.AllNodes && userCanAccessNode(u, n) {
			allNodesUsers = append(allNodesUsers, deletePreviewUser{
				ID:    u.ID,
				Email: u.Email,
				Name:  u.Name,
				Scope: "all_nodes",
			})
		}
	}
	policyGroups, err := collectPolicyGroupsImpact(allUsers, droppedRefs)
	if err != nil {
		return nil, err
	}
	allNodesNote := ""
	if len(allNodesUsers) > 0 {
		allNodesNote = fmt.Sprintf("另有 %d 位开启「全部节点」的用户将自动移除此节点", len(allNodesUsers))
	}
	blocked := len(blockingExits) > 0
	blockReason := ""
	if blocked {
		blockReason = "仍有其他落地代理将此节点作为出口节点，请先修改或删除这些代理"
	}
	res := &nodeDeletePlanResult{
		Kind: deletePreviewKindNode,
		Node: deletePreviewNodeSummary{
			ID:       n.ID,
			Name:     n.Name,
			GateID:   n.GateID,
			Protocol: n.Protocol,
			Role:     string(n.Role),
			ExitID:   n.ExitID,
		},
		Blocked:          blocked,
		BlockReason:      blockReason,
		BlockingExits:    blockingExits,
		Users:            explicitUsers,
		AllNodesUsers:    allNodesUsers,
		AllNodesCount:    len(allNodesUsers),
		AllNodesNote:     allNodesNote,
		Chains:           chains,
		PolicyGroups:     policyGroups,
		Routes:           routes,
		CredentialsCount: credsCount,
	}
	res.Fingerprint = version([]any{
		res.Node,
		res.Blocked,
		res.BlockingExits,
		res.Users,
		res.AllNodesUsers,
		res.Chains,
		res.PolicyGroups,
		res.Routes,
		res.CredentialsCount,
		n.Enabled,
	})
	return res, nil
}

func (s *Server) nodeDeleteFingerprint(ctx context.Context, id int) (string, error) {
	plan, err := s.nodeDeletePlan(ctx, s.Store.Ent, id)
	if err != nil {
		return "", err
	}
	return plan.Fingerprint, nil
}

func (s *Server) previewNodeDeletion(c *gin.Context) {
	id, ok := subParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	tx, err := s.Store.Ent.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	defer tx.Rollback()
	plan, err := s.nodeDeletePlan(ctx, tx.Client(), id)
	if ent.IsNotFound(err) {
		failure(c, 404, "node_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	_ = tx.Rollback()
	token, expiresAt, err := s.issueDeletePreviewToken(deletePreviewKindNode, id, plan.Fingerprint)
	if err != nil {
		failInternal(c, 500, "preview_failed", err)
		return
	}
	plan.PreviewToken = token
	plan.ExpiresAt = expiresAt
	c.JSON(200, plan)
}

func (s *Server) subSourceDeletePlan(ctx context.Context, db *ent.Client, id int) (*subSourceDeletePlanResult, error) {
	src, err := db.SubSource.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	exitRows, err := db.Exit.Query().Where(entexit.KindEQ(entexit.KindSource)).Order(ent.Asc(entexit.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	exits := []deletePreviewExit{}
	exitIDs := []int{}
	exitSeen := map[int]bool{}
	for _, e := range exitRows {
		sp, err := specOf(e.Source)
		if err != nil {
			return nil, fmt.Errorf("出口 #%d 来源规格: %w", e.ID, err)
		}
		if sp.SourceID == id {
			exits = append(exits, previewExitView(e))
			exitIDs = append(exitIDs, e.ID)
			exitSeen[e.ID] = true
		}
	}
	bindingRows, err := db.ExitBinding.Query().Where(exitbinding.KindEQ(exitbinding.KindSource)).Order(ent.Asc(exitbinding.FieldExitID), ent.Asc(exitbinding.FieldGateID)).All(ctx)
	if err != nil {
		return nil, err
	}
	exitBindings := []deletePreviewExit{}
	for _, b := range bindingRows {
		sp, err := specOf(b.Source)
		if err != nil {
			return nil, fmt.Errorf("出口 #%d 绑定来源规格: %w", b.ExitID, err)
		}
		if sp.SourceID == id {
			exitBindings = append(exitBindings, deletePreviewExit{
				ID:     b.ExitID,
				Name:   "出口 #" + itoa(b.ExitID),
				GateID: b.GateID,
				Kind:   "source_binding",
			})
			if !exitSeen[b.ExitID] {
				exitIDs = append(exitIDs, b.ExitID)
				exitSeen[b.ExitID] = true
			}
		}
	}
	profileRows, err := db.SubProfile.Query().Order(ent.Asc(subprofile.FieldPosition), ent.Asc(subprofile.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	profiles := []deletePreviewProfile{}
	for _, p := range profileRows {
		if slices.Contains(p.SourceIds, id) {
			profiles = append(profiles, deletePreviewProfile{
				ID:            p.ID,
				Name:          p.Name,
				ReferenceType: "explicit",
				Enabled:       p.Enabled,
			})
		} else if p.AllSources {
			profiles = append(profiles, deletePreviewProfile{
				ID:            p.ID,
				Name:          p.Name,
				ReferenceType: "all_sources",
				Enabled:       p.Enabled,
			})
		}
	}

	nodes := []deletePreviewNodeSummary{}
	chains := []deletePreviewChain{}
	routes := []deletePreviewRoute{}
	blockingExits := []deletePreviewExit{}
	nodeIDs := []int{}
	droppedRefs := map[string]bool{}
	if len(exitIDs) > 0 {
		nodeRows, err := db.Node.Query().Where(node.ExitIDIn(exitIDs...)).Order(ent.Asc(node.FieldID)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, n := range nodeRows {
			nodes = append(nodes, deletePreviewNodeSummary{
				ID:       n.ID,
				Name:     n.Name,
				GateID:   n.GateID,
				Protocol: n.Protocol,
				Role:     string(n.Role),
				ExitID:   n.ExitID,
			})
			nodeIDs = append(nodeIDs, n.ID)
			droppedRefs["node:"+itoa(n.ID)] = true
		}
		if len(nodeIDs) > 0 {
			blockingRows, err := db.Exit.Query().Where(entexit.ExitNodeIDIn(nodeIDs...), entexit.IDNotIn(exitIDs...)).Order(ent.Asc(entexit.FieldID)).All(ctx)
			if err != nil {
				return nil, err
			}
			for _, be := range blockingRows {
				blockingExits = append(blockingExits, previewExitView(be))
			}
		}
		chainRows, err := db.Chain.Query().Where(chain.Or(chain.EntryNodeIDIn(nodeIDs...), chain.ExitIDIn(exitIDs...))).Order(ent.Asc(chain.FieldID)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, ch := range chainRows {
			chains = append(chains, deletePreviewChain{
				ID:          ch.ID,
				Name:        ch.Name,
				UserID:      ch.UserID,
				EntryNodeID: ch.EntryNodeID,
				ExitID:      ch.ExitID,
				Enabled:     ch.Enabled,
			})
			droppedRefs["chain:"+itoa(ch.ID)] = true
		}
		routeRows, err := db.Route.Query().Where(route.Or(route.ExitIDIn(exitIDs...), route.NodeIDIn(nodeIDs...))).Order(ent.Asc(route.FieldID)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, rt := range routeRows {
			routes = append(routes, deletePreviewRoute{
				ID:     rt.ID,
				GateID: rt.GateID,
				Domain: rt.Domain,
				IP:     rt.IP,
				ExitID: rt.ExitID,
			})
		}
	}

	allUsers, err := db.User.Query().Order(ent.Asc(user.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	policyGroups, err := collectPolicyGroupsImpact(allUsers, droppedRefs)
	if err != nil {
		return nil, err
	}

	blocked := len(exits) > 0 || len(exitBindings) > 0 || len(blockingExits) > 0
	blockReason := ""
	if len(exits) > 0 || len(exitBindings) > 0 {
		blockReason = "仍有落地代理或已下发快照引用此订阅源，请先切换或删除引用它的出口"
	} else if len(blockingExits) > 0 {
		blockReason = "受影响节点仍被其他代理用作出口节点"
	}

	res := &subSourceDeletePlanResult{
		Kind: deletePreviewKindSource,
		Source: deletePreviewSourceSummary{
			ID:      src.ID,
			Name:    src.Name,
			Enabled: src.Enabled,
		},
		Blocked:       blocked,
		BlockReason:   blockReason,
		Exits:         exits,
		ExitBindings:  exitBindings,
		BlockingExits: blockingExits,
		Profiles:      profiles,
		Nodes:         nodes,
		Chains:        chains,
		PolicyGroups:  policyGroups,
		Routes:        routes,
	}
	res.Fingerprint = version([]any{
		res.Source,
		res.Blocked,
		res.Exits,
		res.ExitBindings,
		res.BlockingExits,
		res.Profiles,
		res.Nodes,
		res.Chains,
		res.PolicyGroups,
		res.Routes,
	})
	return res, nil
}

func (s *Server) subSourceDeleteFingerprint(ctx context.Context, id int) (string, error) {
	plan, err := s.subSourceDeletePlan(ctx, s.Store.Ent, id)
	if err != nil {
		return "", err
	}
	return plan.Fingerprint, nil
}

func (s *Server) previewSubSourceDeletion(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	tx, err := s.Store.Ent.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	defer tx.Rollback()
	plan, err := s.subSourceDeletePlan(ctx, tx.Client(), id)
	if ent.IsNotFound(err) {
		failure(c, 404, "source_not_found")
		return
	}
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	_ = tx.Rollback()
	token, expiresAt, err := s.issueDeletePreviewToken(deletePreviewKindSource, id, plan.Fingerprint)
	if err != nil {
		failInternal(c, 500, "preview_failed", err)
		return
	}
	plan.PreviewToken = token
	plan.ExpiresAt = expiresAt
	c.JSON(200, plan)
}

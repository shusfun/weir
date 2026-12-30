package center

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgefeed"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/edgescore"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

const edgePoolLock = "cred-sync"
const edgePoolEffectiveDigestKind = "edge-pool-effective-digest"

var (
	errEdgePoolNotFound           = errors.New("edge_pool_not_found")
	errEdgePoolConflict           = errors.New("edge_pool_conflict")
	errEdgeCandidateNotFound      = errors.New("edge_candidate_not_found")
	errEdgeCandidateConflict      = errors.New("duplicate_edge_candidate_addr")
	errInvalidCandidateState      = errors.New("invalid_candidate_state")
	errInvalidCandidateTransition = errors.New("invalid_candidate_transition")

	edgeCodePattern = regexp.MustCompile(`^[0-9a-f]{8}$`)
)

func (s *Server) withEntTx(ctx context.Context, fn func(*ent.Tx) error) error {
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Server) edgePoolRoutes(admin *gin.RouterGroup) {
	admin.GET("/edge-pools", s.listEdgePools)
	admin.GET("/edge-pools/:id", s.getEdgePool)
	admin.POST("/edge-pools", s.saveEdgePool)
	admin.PATCH("/edge-pools/:id", s.saveEdgePool)
	admin.POST("/edge-pools/:id/delete-preview", s.edgePoolDeletePreview)
	admin.DELETE("/edge-pools/:id", s.deleteEdgePool)
	admin.GET("/edge-pools/:id/candidates", s.listEdgeCandidates)
	admin.POST("/edge-pools/:id/candidates", s.createEdgeCandidate)
	admin.PATCH("/edge-pools/:id/candidates/:code", s.updateEdgeCandidate)
	admin.DELETE("/edge-pools/:id/candidates/:code", s.deleteEdgeCandidate)
	admin.POST("/edge-pools/:id/candidates/:code/transition", s.transitionEdgeCandidate)
	admin.POST("/edge-pools/:id/candidates/import", s.importEdgeCandidates)
	admin.POST("/edge-pools/:id/probe", s.startEdgePoolProbe)
	admin.GET("/edge-pools/:id/feeds", s.listEdgeFeeds)
	admin.POST("/edge-pools/:id/feeds", s.createEdgeFeed)
	admin.PATCH("/edge-pools/:id/feeds/:feed_id", s.updateEdgeFeed)
	admin.DELETE("/edge-pools/:id/feeds/:feed_id", s.deleteEdgeFeed)
	admin.POST("/edge-pools/:id/feeds/:feed_id/sync", s.syncEdgeFeedNow)
	admin.GET("/edge-pools/:id/scores", s.listEdgeScores)
}

func edgePoolPolicyFromEnt(p *ent.EdgePool) contracts.EdgePoolPolicy {
	if p == nil {
		return contracts.DefaultEdgePoolPolicy()
	}
	return contracts.EdgePoolPolicy{
		TopK:            p.TopK,
		ExploreRatioPct: p.ExploreRatioPct,
		MinUsers:        p.MinUsers,
		MinGoodputBps:   p.MinGoodputBps,
		AutoAdoptProbed: p.AutoAdoptProbed,
		AutoPromote:     p.AutoPromote,
		AutoQuarantine:  p.AutoQuarantine,
	}
}

func edgeCandidateDTO(c *ent.EdgeCandidate) contracts.EdgeCandidateDTO {
	return contracts.EdgeCandidateDTO{
		ID:              c.ID,
		PoolID:          c.PoolID,
		Code:            c.Code,
		Addr:            c.Addr,
		Port:            c.Port,
		Label:           c.Label,
		State:           contracts.EdgeCandidateState(c.State),
		Source:          c.Source,
		FeedID:          c.FeedID,
		ColoHint:        c.ColoHint,
		Priority:        c.Priority,
		QuarantineCount: c.QuarantineCount,
		RecommendRetire: contracts.ShouldRecommendRetire(c.QuarantineCount),
		LastStateAt:     c.LastStateAt,
		LastSeenAt:      c.LastSeenAt,
		StateReason:     c.StateReason,
		CreatedAt:       c.CreatedAt,
	}
}

func (s *Server) edgePoolView(ctx context.Context, p *ent.EdgePool) (gin.H, error) {
	views, err := s.buildEdgePoolViews(ctx, s.Store.Ent, []*ent.EdgePool{p})
	if err != nil {
		return nil, err
	}
	if len(views) == 0 {
		return nil, errEdgePoolNotFound
	}
	return views[0], nil
}

// edgeCandidateSummary 聚合某个优选池的候选状态计数，供节点列表和详情摘要使用。
type edgeCandidateSummary struct {
	Total       int            `json:"total"`
	ActiveCount int            `json:"active_count"`
	ShadowCount int            `json:"shadow_count"`
	Counts      map[string]int `json:"counts"`
}

func emptyCandidateCounts() map[string]int {
	return map[string]int{
		string(contracts.EdgeCandidateProposed):    0,
		string(contracts.EdgeCandidateShadow):      0,
		string(contracts.EdgeCandidateActive):      0,
		string(contracts.EdgeCandidateQuarantined): 0,
		string(contracts.EdgeCandidateRetired):     0,
	}
}

func newEdgeCandidateSummary() edgeCandidateSummary {
	return edgeCandidateSummary{Counts: emptyCandidateCounts()}
}

func (s *edgeCandidateSummary) add(state string, n int) {
	if s.Counts == nil {
		s.Counts = emptyCandidateCounts()
	}
	s.Total += n
	s.Counts[state] += n
	switch contracts.EdgeCandidateState(state) {
	case contracts.EdgeCandidateActive:
		s.ActiveCount += n
	case contracts.EdgeCandidateShadow:
		s.ShadowCount += n
	}
}

// computeEdgePoolObjectState 是优选池健康状态的唯一判定源：
// /admin/edge-pools 与 /objects/edge_pool/:id/context 共同复用。
func computeEdgePoolObjectState(nodeCount, edgeOnlyNodeCount, activeCount, shadowCount int) (objectState, int) {
	if nodeCount == 0 {
		return objectState{
			Status: "idle",
			Label:  "未绑定",
			Reason: "尚未有节点绑定到此优选池",
			Next:   []string{"details"},
		}, 0
	}
	if activeCount == 0 {
		extra := ""
		if shadowCount > 0 {
			extra = fmt.Sprintf("；另有 %d 条灰度候选", shadowCount)
		}
		if edgeOnlyNodeCount > 0 {
			return objectState{
				Status: "failed",
				Label:  "无可用 IP",
				Reason: fmt.Sprintf("没有可用 IP，%d 个节点受影响（其中 %d 个仅优选，已无可用路径%s）", nodeCount, edgeOnlyNodeCount, extra),
				Next:   []string{"details"},
			}, nodeCount
		}
		return objectState{
			Status: "warning",
			Label:  "无可用 IP",
			Reason: fmt.Sprintf("没有可用 IP，%d 个节点受影响（当前仅直连回退%s）", nodeCount, extra),
			Next:   []string{"details"},
		}, nodeCount
	}
	return objectState{
		Status: "ok",
		Label:  "正常",
		Reason: fmt.Sprintf("启用 %d 条候选，服务 %d 个节点", activeCount, nodeCount),
		Next:   []string{"details"},
	}, 0
}

func (s *Server) edgePoolNodeUsage(ctx context.Context, db *ent.Client, poolIDs []int) (nodeCounts map[int]int, edgeOnlyCounts map[int]int, err error) {
	nodeCounts = make(map[int]int, len(poolIDs))
	edgeOnlyCounts = make(map[int]int, len(poolIDs))
	if len(poolIDs) == 0 {
		return nodeCounts, edgeOnlyCounts, nil
	}
	nodeRows, err := db.Node.Query().
		Where(node.EdgePoolIDIn(poolIDs...)).
		Select(node.FieldID, node.FieldEdgePoolID, node.FieldEdgeMode).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, n := range nodeRows {
		if n.EdgePoolID == nil {
			continue
		}
		pid := *n.EdgePoolID
		nodeCounts[pid]++
		if effectiveEdgeMode(n.EdgeMode) == "edge" {
			edgeOnlyCounts[pid]++
		}
	}
	return nodeCounts, edgeOnlyCounts, nil
}

func (s *Server) buildEdgePoolViews(ctx context.Context, db *ent.Client, pools []*ent.EdgePool) ([]gin.H, error) {
	if len(pools) == 0 {
		return []gin.H{}, nil
	}
	poolIDs := make([]int, 0, len(pools))
	for _, p := range pools {
		poolIDs = append(poolIDs, p.ID)
	}
	summaries, err := readEdgeCandidateSummariesByPool(ctx, db, poolIDs)
	if err != nil {
		return nil, err
	}
	retireCounts, err := readEdgePoolRetireWarnCounts(ctx, db, poolIDs)
	if err != nil {
		return nil, err
	}
	nodeCounts, edgeOnlyCounts, err := s.edgePoolNodeUsage(ctx, db, poolIDs)
	if err != nil {
		return nil, err
	}
	out := make([]gin.H, 0, len(pools))
	for _, p := range pools {
		sum := summaries[p.ID]
		if sum.Counts == nil {
			sum = newEdgeCandidateSummary()
		}
		nodeCount := nodeCounts[p.ID]
		edgeOnlyCount := edgeOnlyCounts[p.ID]
		objState, affectedCount := computeEdgePoolObjectState(nodeCount, edgeOnlyCount, sum.ActiveCount, sum.ShadowCount)
		policy := edgePoolPolicyFromEnt(p)
		out = append(out, gin.H{
			"id":                     p.ID,
			"name":                   p.Name,
			"revision":               p.Revision,
			"position":               p.Position,
			"top_k":                  policy.TopK,
			"explore_ratio_pct":      policy.ExploreRatioPct,
			"min_users":              policy.MinUsers,
			"min_goodput_bps":        policy.MinGoodputBps,
			"auto_adopt_probed":      policy.AutoAdoptProbed,
			"auto_promote":           policy.AutoPromote,
			"auto_quarantine":        policy.AutoQuarantine,
			"policy":                 policy,
			"candidate_count":        sum.Total,
			"active_count":           sum.ActiveCount,
			"counts":                 sum.Counts,
			"recommend_retire_count": retireCounts[p.ID],
			"node_count":             nodeCount,
			"edge_only_node_count":   edgeOnlyCount,
			"affected_node_count":    affectedCount,
			"object_state":           objState,
			"created_at":             p.CreatedAt,
			"updated_at":             p.UpdatedAt,
		})
	}
	return out, nil
}

func (s *Server) listEdgePools(c *gin.Context) {
	ctx := c.Request.Context()
	pools, err := s.Store.Ent.EdgePool.Query().Order(edgepool.ByPosition(), edgepool.ByID()).All(ctx)
	if err != nil {
		failInternal(c, 500, "list_edge_pools_failed", err)
		return
	}
	items, err := s.buildEdgePoolViews(ctx, s.Store.Ent, pools)
	if err != nil {
		failInternal(c, 500, "list_edge_pools_failed", err)
		return
	}
	c.JSON(200, gin.H{"edge_pools": items})
}

func (s *Server) getEdgePool(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_edge_pool_id")
		return
	}
	ctx := c.Request.Context()
	p, err := s.Store.Ent.EdgePool.Get(ctx, id)
	if err != nil {
		if ent.IsNotFound(err) {
			failure(c, 404, "edge_pool_not_found")
			return
		}
		failInternal(c, 500, "get_edge_pool_failed", err)
		return
	}
	view, err := s.edgePoolView(ctx, p)
	if err != nil {
		failInternal(c, 500, "get_edge_pool_failed", err)
		return
	}
	c.JSON(200, view)
}

func normalizeEdgeAddr(raw string) string {
	return contracts.NormalizeEdgeAddr(raw)
}

func validEdgeCandidateAddr(raw string) (string, bool) {
	norm := normalizeEdgeAddr(raw)
	return norm, norm != ""
}

func formatEdgeAddrPort(addr string, port int) string {
	if port <= 0 {
		return addr
	}
	return net.JoinHostPort(addr, strconv.Itoa(port))
}

// resolveCandidateAddrPort 统一解析并校验候选地址与端口：支持 addr 或 addr:port，显式 port 与 addr 内端口冲突时返回 invalid_edge_candidate_port。
func resolveCandidateAddrPort(rawAddr string, explicitPort *int) (addr string, port int, errCode string) {
	parsedAddr, parsedPort, ok := contracts.ParseEdgeAddrPort(rawAddr)
	if !ok {
		return "", 0, "invalid_edge_candidate_addr"
	}
	if explicitPort != nil {
		if !contracts.ValidEdgeCandidatePort(*explicitPort) {
			return "", 0, "invalid_edge_candidate_port"
		}
		if parsedPort > 0 && *explicitPort > 0 && *explicitPort != parsedPort {
			return "", 0, "invalid_edge_candidate_port"
		}
		if *explicitPort > 0 {
			return parsedAddr, *explicitPort, ""
		}
		return parsedAddr, parsedPort, ""
	}
	return parsedAddr, parsedPort, ""
}

func generateEdgeCandidateCode(ctx context.Context, tx *ent.Tx, poolID int) (string, error) {
	for attempt := 0; attempt < 32; attempt++ {
		var buf [4]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", err
		}
		code := hex.EncodeToString(buf[:])
		exists, err := tx.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.CodeEQ(code)).Exist(ctx)
		if err != nil {
			return "", err
		}
		if !exists {
			return code, nil
		}
	}
	return "", errors.New("edge_candidate_code_exhausted")
}

type edgeCandidateInput struct {
	Code     string `json:"code"`
	Addr     string `json:"addr"`
	Port     *int   `json:"port"`
	Label    string `json:"label"`
	State    string `json:"state"`
	Source   string `json:"source"`
	ColoHint string `json:"colo_hint"`
	Priority int    `json:"priority"`
}

type edgePoolRequest struct {
	Name            *string               `json:"name"`
	Position        *int                  `json:"position"`
	Revision        *int                  `json:"revision"`
	TopK            *int                  `json:"top_k"`
	ExploreRatioPct *int                  `json:"explore_ratio_pct"`
	MinUsers        *int                  `json:"min_users"`
	MinGoodputBps   *int64                `json:"min_goodput_bps"`
	AutoAdoptProbed *bool                 `json:"auto_adopt_probed"`
	AutoPromote     *bool                 `json:"auto_promote"`
	AutoQuarantine  *bool                 `json:"auto_quarantine"`
	Candidates      *[]edgeCandidateInput `json:"candidates"`
}

func applyPoolPolicyPatch(base contracts.EdgePoolPolicy, req edgePoolRequest) (contracts.EdgePoolPolicy, error) {
	if req.TopK != nil {
		base.TopK = *req.TopK
	}
	if req.ExploreRatioPct != nil {
		base.ExploreRatioPct = *req.ExploreRatioPct
	}
	if req.MinUsers != nil {
		base.MinUsers = *req.MinUsers
	}
	if req.MinGoodputBps != nil {
		base.MinGoodputBps = *req.MinGoodputBps
	}
	if req.AutoAdoptProbed != nil {
		base.AutoAdoptProbed = *req.AutoAdoptProbed
	}
	if req.AutoPromote != nil {
		base.AutoPromote = *req.AutoPromote
	}
	if req.AutoQuarantine != nil {
		base.AutoQuarantine = *req.AutoQuarantine
	}
	return base, base.Validate()
}

func (s *Server) saveEdgePool(c *gin.Context) {
	var id int
	if raw := c.Param("id"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			failure(c, 400, "invalid_edge_pool_id")
			return
		}
		id = v
	}
	var req edgePoolRequest
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	var saved *ent.EdgePool
	var status int
	var errCode string
	var errDetail string

	err := s.withEntTx(ctx, func(tx *ent.Tx) error {
		if id == 0 {
			name := ""
			if req.Name != nil {
				name = strings.TrimSpace(*req.Name)
			}
			if name == "" {
				status, errCode = 400, "edge_pool_name_required"
				return errors.New(errCode)
			}
			pos := 0
			if req.Position != nil {
				pos = *req.Position
			}
			policy, err := applyPoolPolicyPatch(contracts.DefaultEdgePoolPolicy(), req)
			if err != nil {
				status, errCode, errDetail = 400, "invalid_edge_pool_policy", err.Error()
				return err
			}
			created, err := tx.EdgePool.Create().
				SetName(name).
				SetPosition(pos).
				SetTopK(policy.TopK).
				SetExploreRatioPct(policy.ExploreRatioPct).
				SetMinUsers(policy.MinUsers).
				SetMinGoodputBps(policy.MinGoodputBps).
				SetAutoAdoptProbed(policy.AutoAdoptProbed).
				SetAutoPromote(policy.AutoPromote).
				SetAutoQuarantine(policy.AutoQuarantine).
				Save(ctx)
			if err != nil {
				return err
			}
			if req.Candidates != nil {
				type candAddrPortKey struct {
					addr string
					port int
				}
				seenAddr := make(map[candAddrPortKey]bool, len(*req.Candidates))
				seenCode := make(map[string]bool, len(*req.Candidates))
				now := time.Now().UTC()
				for _, in := range *req.Candidates {
					addr, port, parseCode := resolveCandidateAddrPort(in.Addr, in.Port)
					if parseCode != "" {
						status, errCode = 400, parseCode
						return errors.New(errCode)
					}
					apKey := candAddrPortKey{addr: addr, port: port}
					if seenAddr[apKey] {
						status, errCode = 409, "duplicate_edge_candidate_addr"
						return errEdgeCandidateConflict
					}
					seenAddr[apKey] = true
					code := strings.ToLower(strings.TrimSpace(in.Code))
					if code != "" {
						if !edgeCodePattern.MatchString(code) {
							status, errCode = 400, "invalid_edge_candidate_code"
							return errors.New(errCode)
						}
						if seenCode[code] {
							status, errCode = 409, "duplicate_edge_candidate_code"
							return errors.New(errCode)
						}
					} else {
						code, err = generateEdgeCandidateCode(ctx, tx, created.ID)
						if err != nil {
							return err
						}
					}
					seenCode[code] = true
					label := strings.TrimSpace(in.Label)
					if label == "" {
						label = formatEdgeAddrPort(addr, port)
					}
					st := contracts.EdgeCandidateProposed
					if strings.TrimSpace(in.State) != "" {
						st = contracts.EdgeCandidateState(strings.TrimSpace(in.State))
					}
					if !contracts.ValidEdgeCandidateState(st) {
						status, errCode = 400, "invalid_candidate_state"
						return errInvalidCandidateState
					}
					src := strings.TrimSpace(in.Source)
					if src == "" {
						src = "manual"
					}
					if err := tx.EdgeCandidate.Create().
						SetPoolID(created.ID).
						SetCode(code).
						SetAddr(addr).
						SetPort(port).
						SetLabel(label).
						SetState(edgecandidate.State(st)).
						SetSource(src).
						SetColoHint(strings.TrimSpace(in.ColoHint)).
						SetPriority(in.Priority).
						SetLastStateAt(now).
						SetStateReason("created").
						Exec(ctx); err != nil {
						return err
					}
				}
			}
			saved = created
			return nil
		}

		p, err := tx.EdgePool.Get(ctx, id)
		if err != nil {
			if ent.IsNotFound(err) {
				status, errCode = 404, "edge_pool_not_found"
				return errEdgePoolNotFound
			}
			return err
		}
		if req.Revision != nil && *req.Revision != p.Revision {
			status, errCode = 409, "edge_pool_conflict"
			return errEdgePoolConflict
		}
		name := p.Name
		if req.Name != nil {
			name = strings.TrimSpace(*req.Name)
			if name == "" {
				status, errCode = 400, "edge_pool_name_required"
				return errors.New(errCode)
			}
		}
		pos := p.Position
		if req.Position != nil {
			pos = *req.Position
		}
		policy, err := applyPoolPolicyPatch(edgePoolPolicyFromEnt(p), req)
		if err != nil {
			status, errCode, errDetail = 400, "invalid_edge_pool_policy", err.Error()
			return err
		}
		n, err := tx.EdgePool.Update().
			Where(edgepool.IDEQ(id), edgepool.RevisionEQ(p.Revision)).
			SetName(name).
			SetPosition(pos).
			SetTopK(policy.TopK).
			SetExploreRatioPct(policy.ExploreRatioPct).
			SetMinUsers(policy.MinUsers).
			SetMinGoodputBps(policy.MinGoodputBps).
			SetAutoAdoptProbed(policy.AutoAdoptProbed).
			SetAutoPromote(policy.AutoPromote).
			SetAutoQuarantine(policy.AutoQuarantine).
			AddRevision(1).
			Save(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			status, errCode = 409, "edge_pool_conflict"
			return errEdgePoolConflict
		}
		saved, err = tx.EdgePool.Get(ctx, id)
		return err
	})
	if err != nil {
		if status != 0 {
			if errDetail != "" {
				failDetail(c, status, errCode, errDetail, nil)
				return
			}
			failure(c, status, errCode)
			return
		}
		failInternal(c, 500, "save_edge_pool_failed", err)
		return
	}

	if id > 0 {
		if err := s.afterEdgePoolMutation(ctx, saved.ID); err != nil {
			failInternal(c, 500, "edge_pool_sync_failed", err)
			return
		}
		// Manual policy edits (e.g. top_k, min_users) affect subscription selection
		// even when the Gate's effective candidate set is unchanged.
		if err := s.invalidateEdgePoolSubCache(ctx); err != nil {
			failInternal(c, 500, "edge_pool_sync_failed", err)
			return
		}
		s.audit(c, "edge_pool.update", "edge_pool:"+itoa(saved.ID), "ok")
	} else {
		s.audit(c, "edge_pool.create", "edge_pool:"+itoa(saved.ID), "ok")
	}
	view, err := s.edgePoolView(ctx, saved)
	if err != nil {
		failInternal(c, 500, "view_edge_pool_failed", err)
		return
	}
	c.JSON(200, view)
}

func (s *Server) listEdgeCandidates(c *gin.Context) {
	poolID, err := strconv.Atoi(c.Param("id"))
	if err != nil || poolID <= 0 {
		failure(c, 400, "invalid_edge_pool_id")
		return
	}
	stateFilter := strings.TrimSpace(c.Query("state"))
	if stateFilter != "" && !contracts.ValidEdgeCandidateState(contracts.EdgeCandidateState(stateFilter)) {
		failure(c, 400, "invalid_candidate_state")
		return
	}
	limit := 50
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 500 {
			failure(c, 400, "invalid_limit")
			return
		}
		limit = v
	}
	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			failure(c, 400, "invalid_offset")
			return
		}
		offset = v
	}
	ctx := c.Request.Context()
	if exists, err := s.Store.Ent.EdgePool.Query().Where(edgepool.IDEQ(poolID)).Exist(ctx); err != nil {
		failInternal(c, 500, "list_candidates_failed", err)
		return
	} else if !exists {
		failure(c, 404, "edge_pool_not_found")
		return
	}
	summary, err := s.readEdgeCandidateSummary(ctx, poolID)
	if err != nil {
		failInternal(c, 500, "list_candidates_failed", err)
		return
	}
	filteredTotal := summary.Total
	q := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID))
	if stateFilter != "" {
		filteredTotal = summary.Counts[stateFilter]
		q = q.Where(edgecandidate.StateEQ(edgecandidate.State(stateFilter)))
	}
	rows, err := q.Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
		Offset(offset).
		Limit(limit).
		All(ctx)
	if err != nil {
		failInternal(c, 500, "list_candidates_failed", err)
		return
	}
	out := make([]contracts.EdgeCandidateDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, edgeCandidateDTO(row))
	}
	c.JSON(200, gin.H{
		"total":          summary.Total,
		"filtered_total": filteredTotal,
		"counts":         summary.Counts,
		"limit":          limit,
		"offset":         offset,
		"candidates":     out,
	})
}

type candidateCreateRequest struct {
	Revision *int   `json:"revision"`
	Code     string `json:"code"`
	Addr     string `json:"addr"`
	Port     *int   `json:"port"`
	Label    string `json:"label"`
	State    string `json:"state"`
	Source   string `json:"source"`
	ColoHint string `json:"colo_hint"`
	Priority int    `json:"priority"`
}

func (s *Server) createEdgeCandidate(c *gin.Context) {
	poolID, err := strconv.Atoi(c.Param("id"))
	if err != nil || poolID <= 0 {
		failure(c, 400, "invalid_edge_pool_id")
		return
	}
	var req candidateCreateRequest
	if !bind(c, &req) {
		return
	}
	addr, port, parseCode := resolveCandidateAddrPort(req.Addr, req.Port)
	if parseCode != "" {
		failure(c, 400, parseCode)
		return
	}
	label := strings.TrimSpace(req.Label)
	if label == "" {
		label = formatEdgeAddrPort(addr, port)
	}
	st := contracts.EdgeCandidateProposed
	if strings.TrimSpace(req.State) != "" {
		st = contracts.EdgeCandidateState(strings.TrimSpace(req.State))
	}
	if !contracts.ValidEdgeCandidateState(st) {
		failure(c, 400, "invalid_candidate_state")
		return
	}
	code := strings.ToLower(strings.TrimSpace(req.Code))
	if code != "" && !edgeCodePattern.MatchString(code) {
		failure(c, 400, "invalid_edge_candidate_code")
		return
	}
	src := strings.TrimSpace(req.Source)
	if src == "" {
		src = "manual"
	}
	ctx := c.Request.Context()
	var created *ent.EdgeCandidate
	var status int
	var errCode string
	err = s.withEntTx(ctx, func(tx *ent.Tx) error {
		p, err := tx.EdgePool.Get(ctx, poolID)
		if err != nil {
			if ent.IsNotFound(err) {
				status, errCode = 404, "edge_pool_not_found"
				return errEdgePoolNotFound
			}
			return err
		}
		if req.Revision != nil && *req.Revision != p.Revision {
			status, errCode = 409, "edge_pool_conflict"
			return errEdgePoolConflict
		}
		if dup, err := tx.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.AddrEQ(addr), edgecandidate.PortEQ(port)).Exist(ctx); err != nil {
			return err
		} else if dup {
			status, errCode = 409, "duplicate_edge_candidate_addr"
			return errEdgeCandidateConflict
		}
		if code == "" {
			code, err = generateEdgeCandidateCode(ctx, tx, poolID)
			if err != nil {
				return err
			}
		} else if dup, err := tx.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.CodeEQ(code)).Exist(ctx); err != nil {
			return err
		} else if dup {
			status, errCode = 409, "duplicate_edge_candidate_code"
			return errors.New(errCode)
		}
		n, err := tx.EdgePool.Update().Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(p.Revision)).AddRevision(1).Save(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			status, errCode = 409, "edge_pool_conflict"
			return errEdgePoolConflict
		}
		now := time.Now().UTC()
		created, err = tx.EdgeCandidate.Create().
			SetPoolID(poolID).
			SetCode(code).
			SetAddr(addr).
			SetPort(port).
			SetLabel(label).
			SetState(edgecandidate.State(st)).
			SetSource(src).
			SetColoHint(strings.TrimSpace(req.ColoHint)).
			SetPriority(req.Priority).
			SetLastStateAt(now).
			SetStateReason("created").
			Save(ctx)
		return err
	})
	if err != nil {
		if status != 0 {
			failure(c, status, errCode)
			return
		}
		failInternal(c, 500, "create_candidate_failed", err)
		return
	}
	if created.State == edgecandidate.StateProposed {
		if err := s.bumpEdgePoolGateConfigs(ctx, poolID); err != nil {
			failInternal(c, 500, "edge_pool_sync_failed", err)
			return
		}
	} else {
		if err := s.afterEdgePoolMutation(ctx, poolID); err != nil {
			failInternal(c, 500, "edge_pool_sync_failed", err)
			return
		}
	}
	s.audit(c, "edge_candidate.create", fmt.Sprintf("edge_pool:%d:cand:%s", poolID, created.Code), "ok")
	c.JSON(200, edgeCandidateDTO(created))
}

func (s *Server) updateEdgeCandidate(c *gin.Context) {
	poolID, err := strconv.Atoi(c.Param("id"))
	if err != nil || poolID <= 0 {
		failure(c, 400, "invalid_edge_pool_id")
		return
	}
	code := strings.ToLower(strings.TrimSpace(c.Param("code")))
	if code == "" {
		failure(c, 400, "invalid_edge_candidate_code")
		return
	}
	var raw map[string]json.RawMessage
	if !bind(c, &raw) {
		return
	}
	if _, hasState := raw["state"]; hasState {
		failure(c, 409, "invalid_candidate_transition")
		return
	}
	type patchReq struct {
		Revision *int    `json:"revision"`
		Addr     *string `json:"addr"`
		Port     *int    `json:"port"`
		Label    *string `json:"label"`
		ColoHint *string `json:"colo_hint"`
		Priority *int    `json:"priority"`
		Source   *string `json:"source"`
	}
	rawBytes, err := json.Marshal(raw)
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	var req patchReq
	if err := json.Unmarshal(rawBytes, &req); err != nil {
		failure(c, 400, "invalid_request")
		return
	}
	if req.Port != nil && !contracts.ValidEdgeCandidatePort(*req.Port) {
		failure(c, 400, "invalid_edge_candidate_port")
		return
	}
	ctx := c.Request.Context()
	var updated *ent.EdgeCandidate
	var status int
	var errCode string
	err = s.withEntTx(ctx, func(tx *ent.Tx) error {
		p, err := tx.EdgePool.Get(ctx, poolID)
		if err != nil {
			if ent.IsNotFound(err) {
				status, errCode = 404, "edge_pool_not_found"
				return errEdgePoolNotFound
			}
			return err
		}
		if req.Revision != nil && *req.Revision != p.Revision {
			status, errCode = 409, "edge_pool_conflict"
			return errEdgePoolConflict
		}
		cand, err := tx.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.CodeEQ(code)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				status, errCode = 404, "edge_candidate_not_found"
				return errEdgeCandidateNotFound
			}
			return err
		}
		addr := cand.Addr
		port := cand.Port
		if req.Addr != nil {
			norm, parsedPort, parseCode := resolveCandidateAddrPort(*req.Addr, req.Port)
			if parseCode != "" {
				status, errCode = 400, parseCode
				return errors.New(errCode)
			}
			addr = norm
			if req.Port != nil || parsedPort > 0 {
				port = parsedPort
			}
		} else if req.Port != nil {
			port = *req.Port
		}
		if addr != cand.Addr || port != cand.Port {
			dup, err := tx.EdgeCandidate.Query().
				Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.AddrEQ(addr), edgecandidate.PortEQ(port), edgecandidate.IDNEQ(cand.ID)).
				Exist(ctx)
			if err != nil {
				return err
			}
			if dup {
				status, errCode = 409, "duplicate_edge_candidate_addr"
				return errEdgeCandidateConflict
			}
		}
		label := cand.Label
		if req.Label != nil {
			label = strings.TrimSpace(*req.Label)
			if label == "" {
				label = formatEdgeAddrPort(addr, port)
			}
		} else if strings.TrimSpace(label) == "" {
			label = formatEdgeAddrPort(addr, port)
		}
		coloHint := cand.ColoHint
		if req.ColoHint != nil {
			coloHint = strings.TrimSpace(*req.ColoHint)
		}
		priority := cand.Priority
		if req.Priority != nil {
			priority = *req.Priority
		}
		src := cand.Source
		if req.Source != nil && strings.TrimSpace(*req.Source) != "" {
			src = strings.TrimSpace(*req.Source)
		}
		n, err := tx.EdgePool.Update().Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(p.Revision)).AddRevision(1).Save(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			status, errCode = 409, "edge_pool_conflict"
			return errEdgePoolConflict
		}
		updated, err = tx.EdgeCandidate.UpdateOneID(cand.ID).
			SetAddr(addr).
			SetPort(port).
			SetLabel(label).
			SetColoHint(coloHint).
			SetPriority(priority).
			SetSource(src).
			Save(ctx)
		return err
	})
	if err != nil {
		if status != 0 {
			failure(c, status, errCode)
			return
		}
		failInternal(c, 500, "update_candidate_failed", err)
		return
	}
	if updated.State == edgecandidate.StateProposed {
		if err := s.bumpEdgePoolGateConfigs(ctx, poolID); err != nil {
			failInternal(c, 500, "edge_pool_sync_failed", err)
			return
		}
	} else {
		if err := s.afterEdgePoolMutation(ctx, poolID); err != nil {
			failInternal(c, 500, "edge_pool_sync_failed", err)
			return
		}
		// Manual candidate edits (e.g. priority/label) affect subscriptions
		// even when the Gate's effective candidate digest is unchanged.
		if err := s.invalidateEdgePoolSubCache(ctx); err != nil {
			failInternal(c, 500, "edge_pool_sync_failed", err)
			return
		}
	}
	s.audit(c, "edge_candidate.update", fmt.Sprintf("edge_pool:%d:cand:%s", poolID, updated.Code), "ok")
	c.JSON(200, edgeCandidateDTO(updated))
}

func (s *Server) deleteEdgeCandidate(c *gin.Context) {
	poolID, err := strconv.Atoi(c.Param("id"))
	if err != nil || poolID <= 0 {
		failure(c, 400, "invalid_edge_pool_id")
		return
	}
	code := strings.ToLower(strings.TrimSpace(c.Param("code")))
	if code == "" {
		failure(c, 400, "invalid_edge_candidate_code")
		return
	}
	var expectedRev int
	if q := strings.TrimSpace(c.Query("revision")); q != "" {
		v, err := strconv.Atoi(q)
		if err != nil || v <= 0 {
			failure(c, 400, "invalid_revision")
			return
		}
		expectedRev = v
	}
	ctx := c.Request.Context()
	var deletedState edgecandidate.State
	var status int
	var errCode string
	err = s.withEntTx(ctx, func(tx *ent.Tx) error {
		p, err := tx.EdgePool.Get(ctx, poolID)
		if err != nil {
			if ent.IsNotFound(err) {
				status, errCode = 404, "edge_pool_not_found"
				return errEdgePoolNotFound
			}
			return err
		}
		if expectedRev > 0 && expectedRev != p.Revision {
			status, errCode = 409, "edge_pool_conflict"
			return errEdgePoolConflict
		}
		cand, err := tx.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.CodeEQ(code)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				status, errCode = 404, "edge_candidate_not_found"
				return errEdgeCandidateNotFound
			}
			return err
		}
		deletedState = cand.State
		n, err := tx.EdgePool.Update().Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(p.Revision)).AddRevision(1).Save(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			status, errCode = 409, "edge_pool_conflict"
			return errEdgePoolConflict
		}
		return tx.EdgeCandidate.DeleteOneID(cand.ID).Exec(ctx)
	})
	if err != nil {
		if status != 0 {
			failure(c, status, errCode)
			return
		}
		failInternal(c, 500, "delete_candidate_failed", err)
		return
	}
	if deletedState == edgecandidate.StateProposed {
		if err := s.bumpEdgePoolGateConfigs(ctx, poolID); err != nil {
			failInternal(c, 500, "edge_pool_sync_failed", err)
			return
		}
	} else {
		if err := s.afterEdgePoolMutation(ctx, poolID); err != nil {
			failInternal(c, 500, "edge_pool_sync_failed", err)
			return
		}
	}
	s.audit(c, "edge_candidate.delete", fmt.Sprintf("edge_pool:%d:cand:%s", poolID, code), "ok")
	c.Status(204)
}

type transitionCandidateRequest struct {
	Revision         *int   `json:"revision"`
	ExpectedRevision *int   `json:"expected_revision"`
	ToState          string `json:"to_state"`
	Reason           string `json:"reason"`
}

func (s *Server) transitionEdgeCandidate(c *gin.Context) {
	poolID, err := strconv.Atoi(c.Param("id"))
	if err != nil || poolID <= 0 {
		failure(c, 400, "invalid_edge_pool_id")
		return
	}
	code := strings.ToLower(strings.TrimSpace(c.Param("code")))
	if code == "" {
		failure(c, 400, "invalid_edge_candidate_code")
		return
	}
	var req transitionCandidateRequest
	if !bind(c, &req) {
		return
	}
	toState := contracts.EdgeCandidateState(strings.TrimSpace(req.ToState))
	expectedRev := 0
	if req.ExpectedRevision != nil {
		expectedRev = *req.ExpectedRevision
	} else if req.Revision != nil {
		expectedRev = *req.Revision
	}
	actor := "admin"
	if u := s.viewer(c); u != nil {
		actor = "admin:" + itoa(u.ID)
	}
	ctx := c.Request.Context()
	var updated *ent.EdgeCandidate
	var newRev int
	err = s.withEntTx(ctx, func(tx *ent.Tx) error {
		var txErr error
		updated, txErr = transitionCandidateStateTx(ctx, tx, poolID, expectedRev, code, toState, req.Reason, actor)
		if txErr != nil {
			return txErr
		}
		p, txErr := tx.EdgePool.Get(ctx, poolID)
		if txErr != nil {
			return txErr
		}
		newRev = p.Revision
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, errEdgePoolNotFound):
			failure(c, 404, "edge_pool_not_found")
		case errors.Is(err, errEdgeCandidateNotFound):
			failure(c, 404, "edge_candidate_not_found")
		case errors.Is(err, errInvalidCandidateState):
			failure(c, 400, "invalid_candidate_state")
		case errors.Is(err, errInvalidCandidateTransition):
			failure(c, 409, "invalid_candidate_transition")
		case errors.Is(err, errEdgePoolConflict):
			failure(c, 409, "edge_pool_conflict")
		default:
			failInternal(c, 500, "transition_candidate_failed", err)
		}
		return
	}
	if err := s.afterEdgePoolMutation(ctx, poolID); err != nil {
		failInternal(c, 500, "edge_pool_sync_failed", err)
		return
	}
	s.audit(c, "edge_candidate.transition", fmt.Sprintf("edge_pool:%d:cand:%s", poolID, updated.Code), string(updated.State))
	c.JSON(200, gin.H{"candidate": edgeCandidateDTO(updated), "revision": newRev})
}

// transitionCandidateStateTx 是候选状态变更的唯一事务入口，强制校验合法状态流转、隔离计数与 EdgePool 乐观 CAS。
func transitionCandidateStateTx(ctx context.Context, tx *ent.Tx, poolID, expectedRev int, code string, toState contracts.EdgeCandidateState, reason, actor string) (*ent.EdgeCandidate, error) {
	if !contracts.ValidEdgeCandidateState(toState) {
		return nil, errInvalidCandidateState
	}
	p, err := tx.EdgePool.Get(ctx, poolID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, errEdgePoolNotFound
		}
		return nil, err
	}
	if expectedRev > 0 && p.Revision != expectedRev {
		return nil, errEdgePoolConflict
	}
	cand, err := tx.EdgeCandidate.Query().
		Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.CodeEQ(code)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, errEdgeCandidateNotFound
		}
		return nil, err
	}
	fromState := contracts.EdgeCandidateState(cand.State)
	if !contracts.CanTransitionEdgeCandidate(fromState, toState) {
		return nil, errInvalidCandidateTransition
	}
	n, err := tx.EdgePool.Update().
		Where(edgepool.IDEQ(poolID), edgepool.RevisionEQ(p.Revision)).
		AddRevision(1).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errEdgePoolConflict
	}
	qCount := cand.QuarantineCount
	switch {
	case toState == contracts.EdgeCandidateQuarantined:
		qCount++
	case fromState == contracts.EdgeCandidateShadow && toState == contracts.EdgeCandidateActive:
		qCount = 0
	case fromState == contracts.EdgeCandidateRetired && toState == contracts.EdgeCandidateShadow:
		qCount = 0
	}
	stateReason := strings.TrimSpace(reason)
	if stateReason == "" {
		stateReason = strings.TrimSpace(actor)
	}
	now := time.Now().UTC()
	return tx.EdgeCandidate.UpdateOneID(cand.ID).
		SetState(edgecandidate.State(toState)).
		SetQuarantineCount(qCount).
		SetLastStateAt(now).
		SetStateReason(stateReason).
		Save(ctx)
}

func (s *Server) edgePoolChanged(ctx context.Context, id int) error {
	return s.bumpEdgePoolGates(ctx, id)
}

func edgePoolEffectiveDigest(ctx context.Context, db *ent.Client, poolID int) (string, int, error) {
	pool, err := db.EdgePool.Get(ctx, poolID)
	if err != nil {
		return "", 0, err
	}
	cands, err := db.EdgeCandidate.Query().
		Where(
			edgecandidate.PoolIDEQ(poolID),
			edgecandidate.StateIn(edgecandidate.StateActive, edgecandidate.StateShadow, edgecandidate.StateProposed),
		).
		Select(edgecandidate.FieldCode, edgecandidate.FieldAddr, edgecandidate.FieldPort, edgecandidate.FieldState).
		All(ctx)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	if len(cands) == 0 {
		_, _ = h.Write([]byte("empty"))
		return hex.EncodeToString(h.Sum(nil)), 0, nil
	}
	slices.SortFunc(cands, func(a, b *ent.EdgeCandidate) int {
		if c := strings.Compare(a.Code, b.Code); c != 0 {
			return c
		}
		if c := strings.Compare(a.Addr, b.Addr); c != 0 {
			return c
		}
		if a.Port != b.Port {
			if a.Port < b.Port {
				return -1
			}
			return 1
		}
		return strings.Compare(string(a.State), string(b.State))
	})
	fmt.Fprintf(h, "min_goodput=%d\n", pool.MinGoodputBps)
	for _, cd := range cands {
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00%s\n", cd.Code, cd.Addr, cd.Port, cd.State)
	}
	return hex.EncodeToString(h.Sum(nil)), len(cands), nil
}

func saveEdgePoolEffectiveDigest(ctx context.Context, db *ent.Client, existing *ent.Resource, poolID int, digest string, count int) error {
	data := map[string]any{"digest": digest, "count": count}
	if existing != nil {
		return db.Resource.UpdateOneID(existing.ID).SetData(data).Exec(ctx)
	}
	return db.Resource.Create().
		SetKind(edgePoolEffectiveDigestKind).
		SetKey(itoa(poolID)).
		SetOwnerID(poolID).
		SetData(data).
		Exec(ctx)
}

func (s *Server) bumpEdgePoolGates(ctx context.Context, poolID int) error {
	_, err := s.bumpEdgePoolGatesWithChange(ctx, poolID)
	return err
}

func (s *Server) bumpEdgePoolGatesWithChange(ctx context.Context, poolID int) (bool, error) {
	if poolID <= 0 || s == nil || s.Store == nil || s.Store.Ent == nil {
		return false, nil
	}
	var changed bool
	err := s.Store.Lock.Do(ctx, "edge-pool-digest:"+itoa(poolID), func(lockCtx context.Context) error {
		digest, count, err := edgePoolEffectiveDigest(lockCtx, s.Store.Ent, poolID)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil
			}
			return err
		}
		key := itoa(poolID)
		existing, err := s.Store.Ent.Resource.Query().
			Where(resource.KindEQ(edgePoolEffectiveDigestKind), resource.KeyEQ(key)).
			Only(lockCtx)
		if err != nil && !ent.IsNotFound(err) {
			return err
		}
		if existing != nil {
			prev, _ := existing.Data["digest"].(string)
			if prev == digest {
				return nil
			}
		} else if count == 0 {
			// Record initial empty state without bumping Gates or emitting config.revision.
			return saveEdgePoolEffectiveDigest(lockCtx, s.Store.Ent, nil, poolID, digest, 0)
		}
		nodes, err := s.Store.Ent.Node.Query().Where(node.EdgePoolIDEQ(poolID)).All(lockCtx)
		if err != nil {
			return err
		}
		seen := map[int]bool{}
		var gateIDs []int
		for _, n := range nodes {
			if !seen[n.GateID] {
				seen[n.GateID] = true
				gateIDs = append(gateIDs, n.GateID)
			}
		}
		if len(gateIDs) == 1 {
			if _, err = s.bumpGate(lockCtx, gateIDs[0]); err != nil {
				return err
			}
		} else if len(gateIDs) > 1 {
			if err = s.bumpGates(lockCtx, gateIDs); err != nil {
				return err
			}
		}
		if err := saveEdgePoolEffectiveDigest(lockCtx, s.Store.Ent, existing, poolID, digest, count); err != nil {
			return err
		}
		changed = true
		return nil
	})
	return changed, err
}

func (s *Server) bumpEdgePoolGateConfigs(ctx context.Context, poolID int) error {
	return s.bumpEdgePoolGates(context.WithoutCancel(ctx), poolID)
}

func (s *Server) invalidateEdgePoolSubCache(ctx context.Context) error {
	return s.Store.InvalidateSubscriptionCache(context.WithoutCancel(ctx))
}

func (s *Server) afterEdgePoolMutation(ctx context.Context, poolID int) error {
	if s.edgePoolAfterMutateHook != nil {
		return s.edgePoolAfterMutateHook(ctx, poolID)
	}
	cleanup := context.WithoutCancel(ctx)
	changed, err := s.bumpEdgePoolGatesWithChange(cleanup, poolID)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return s.invalidateEdgePoolSubCache(cleanup)
}

func (s *Server) edgePoolDeletePreview(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_edge_pool_id")
		return
	}
	ctx := c.Request.Context()
	p, err := s.Store.Ent.EdgePool.Get(ctx, id)
	if err != nil {
		if ent.IsNotFound(err) {
			failure(c, 404, "edge_pool_not_found")
			return
		}
		failInternal(c, 500, "preview_edge_pool_failed", err)
		return
	}
	ns, err := s.Store.Ent.Node.Query().Where(node.EdgePoolIDEQ(id)).Order(node.ByID()).All(ctx)
	if err != nil {
		failInternal(c, 500, "preview_edge_pool_failed", err)
		return
	}
	refs := make([]gin.H, 0, len(ns))
	for _, n := range ns {
		refs = append(refs, gin.H{"id": n.ID, "name": n.Name, "gate_id": n.GateID, "edge_mode": effectiveEdgeMode(n.EdgeMode)})
	}
	candCount, err := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(id)).Count(ctx)
	if err != nil {
		failInternal(c, 500, "preview_edge_pool_failed", err)
		return
	}
	feedCount, err := s.Store.Ent.EdgeFeed.Query().Where(edgefeed.PoolIDEQ(id)).Count(ctx)
	if err != nil {
		failInternal(c, 500, "preview_edge_pool_failed", err)
		return
	}
	c.JSON(200, gin.H{
		"id":                p.ID,
		"name":              p.Name,
		"revision":          p.Revision,
		"candidate_count":   candCount,
		"feed_count":        feedCount,
		"node_count":        len(refs),
		"referencing_nodes": refs,
		"can_delete":        len(refs) == 0,
	})
}

func (s *Server) deleteEdgePool(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_edge_pool_id")
		return
	}
	ctx := c.Request.Context()
	var status int
	var errCode string
	err = s.Store.Lock.Do(ctx, "edge-feed-pool:"+itoa(id), func(lockCtx context.Context) error {
		return s.withEntTx(lockCtx, func(tx *ent.Tx) error {
			if exists, err := tx.EdgePool.Query().Where(edgepool.IDEQ(id)).Exist(lockCtx); err != nil {
				return err
			} else if !exists {
				status, errCode = 404, "edge_pool_not_found"
				return errEdgePoolNotFound
			}
			if used, err := tx.Node.Query().Where(node.EdgePoolIDEQ(id)).Exist(lockCtx); err != nil {
				return err
			} else if used {
				status, errCode = 409, "edge_pool_in_use"
				return errors.New(errCode)
			}
			if _, err := tx.EdgeFeed.Delete().Where(edgefeed.PoolIDEQ(id)).Exec(lockCtx); err != nil {
				return err
			}
			if _, err := tx.EdgeCandidate.Delete().Where(edgecandidate.PoolIDEQ(id)).Exec(lockCtx); err != nil {
				return err
			}
			if _, err := tx.Resource.Delete().Where(resource.KindEQ(edgePoolEffectiveDigestKind), resource.KeyEQ(itoa(id))).Exec(lockCtx); err != nil {
				return err
			}
			return tx.EdgePool.DeleteOneID(id).Exec(lockCtx)
		})
	})
	if err != nil {
		if status != 0 {
			failure(c, status, errCode)
			return
		}
		failInternal(c, 500, "delete_edge_pool_failed", err)
		return
	}
	cleanup := context.WithoutCancel(ctx)
	_ = s.Store.KV.Del(cleanup, edgeNoSpareAlertKey(id))
	_ = s.Store.InvalidateSubscriptionCache(cleanup)
	s.audit(c, "edge_pool.delete", "edge_pool:"+itoa(id), "ok")
	c.Status(204)
}

func effectiveEdgeMode(mode string) string {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		return "off"
	}
	return mode
}

func supportsNodeEdge(n *ent.Node) bool {
	return !isRelayNode(n) && supportsEdgeTransport(n.Protocol, n.Network, n.Security)
}

func supportsEdgeTransport(protocol, network, security string) bool {
	switch protocol {
	case "vless", "vmess", "trojan":
	default:
		return false
	}
	switch network {
	case "ws", "xhttp", "grpc", "httpupgrade":
	default:
		return false
	}
	return security == "tls"
}

func hasNodeEdgePool(n *ent.Node) bool {
	return n.EdgePoolID != nil && n.EdgeMode != "" && n.EdgeMode != "off"
}

func edgeMembershipPoolID(n *ent.Node) int {
	if !hasNodeEdgePool(n) {
		return 0
	}
	return *n.EdgePoolID
}

func bumpEdgePoolRevisions(ctx context.Context, db *ent.Client, ids ...int) error {
	seen := map[int]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		if err := db.EdgePool.UpdateOneID(id).AddRevision(1).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func validateNodeEdge(ctx context.Context, db *ent.Client, n *ent.Node) error {
	mode := effectiveEdgeMode(n.EdgeMode)
	n.EdgeMode = mode
	if mode == "off" {
		n.EdgePoolID = nil
		return nil
	}
	if mode != "edge" && mode != "edge+direct" {
		return errors.New("edge_invalid_mode")
	}
	if !supportsNodeEdge(n) {
		return errors.New("edge_unsupported_transport")
	}
	if mode == "edge+direct" && nodeEdgeDirectRootForbidden(n) {
		return errors.New("edge_direct_root_path_forbidden")
	}
	if !isCFEdgePort(nodePort(n)) {
		return errors.New("edge_invalid_port")
	}
	if n.CertID != nil && *n.CertID > 0 {
		cert, err := db.Certificate.Get(ctx, *n.CertID)
		if err != nil {
			return err
		}
		if cert.Source == "self_signed" {
			return errors.New("edge_self_signed_forbidden")
		}
	}
	host := normalizeEdgeAddr(nodeSetting(n.Settings, "cdn_host"))
	if host == "" || net.ParseIP(host) != nil {
		return errors.New("edge_invalid_cdn_host")
	}
	if n.Settings == nil {
		n.Settings = map[string]any{}
	}
	n.Settings["cdn_host"] = host
	if n.EdgePoolID == nil || *n.EdgePoolID <= 0 {
		return errors.New("edge_pool_required")
	}
	if _, err := db.EdgePool.Get(ctx, *n.EdgePoolID); err != nil {
		if ent.IsNotFound(err) {
			return errors.New("edge_pool_not_found")
		}
		return err
	}
	return nil
}

func nodeEdgeOrigTransport(n *ent.Node) (origPath, origServiceName string) {
	if n == nil {
		return "", ""
	}
	switch n.Network {
	case contracts.EdgeTransportWS:
		origPath = firstNonEmpty(strings.TrimSpace(nodeSetting(n.Settings, "ws_path")), "/")
	case contracts.EdgeTransportHTTPUpgrade:
		origPath = firstNonEmpty(strings.TrimSpace(nodeSetting(n.Settings, "httpupgrade_path")), strings.TrimSpace(nodeSetting(n.Settings, "ws_path")), "/")
	case contracts.EdgeTransportXHTTP:
		origPath = firstNonEmpty(strings.TrimSpace(nodeSetting(n.Settings, "xhttp_path")), "/")
	case contracts.EdgeTransportGRPC:
		origServiceName = firstNonEmpty(strings.TrimSpace(nodeSetting(n.Settings, "grpc_service_name")), "weir")
	}
	return origPath, origServiceName
}

func nodeEdgeDirectRootForbidden(n *ent.Node) bool {
	if n == nil || effectiveEdgeMode(n.EdgeMode) != "edge+direct" {
		return false
	}
	switch n.Network {
	case contracts.EdgeTransportWS, contracts.EdgeTransportHTTPUpgrade, contracts.EdgeTransportXHTTP:
		origPath, _ := nodeEdgeOrigTransport(n)
		if i := strings.IndexAny(origPath, "?#"); i >= 0 {
			origPath = origPath[:i]
		}
		origPath = strings.TrimSpace(origPath)
		if origPath == "" {
			return true
		}
		if !strings.HasPrefix(origPath, "/") {
			origPath = "/" + origPath
		}
		return path.Clean(origPath) == "/"
	default:
		return false
	}
}

// nodeHasEffectiveDirectRoute 是中心配置下发、订阅输出、实测、对象状态与观测判断直连回源是否实际可用的唯一真源。
// 非优选（off）返回 true；edge+direct 仅在非根路径时返回 true；其余（包括尚未绑定入口池的纯 edge 模式）一律返回 false。
func nodeHasEffectiveDirectRoute(n *ent.Node) bool {
	if n == nil {
		return false
	}
	switch effectiveEdgeMode(n.EdgeMode) {
	case "off":
		return true
	case "edge+direct":
		return !nodeEdgeDirectRootForbidden(n)
	default:
		return false
	}
}

// effectiveAutoTransitionEdgeMode 返回自动升降级评估应采信的节点边缘模式：
// 被跳过直连路由的存量根路径 edge+direct 节点在隔离保护上等价于 "edge"，防止误删池内最后一条可用活跃候选。
func effectiveAutoTransitionEdgeMode(n *ent.Node) string {
	if n == nil {
		return "off"
	}
	mode := effectiveEdgeMode(n.EdgeMode)
	if mode == "edge+direct" && nodeEdgeDirectRootForbidden(n) {
		return "edge"
	}
	return mode
}

func (s *Server) nodeEdgePool(ctx context.Context, n *ent.Node) (*ent.EdgePool, error) {
	if !hasNodeEdgePool(n) {
		return nil, nil
	}
	return s.Store.Ent.EdgePool.Get(ctx, *n.EdgePoolID)
}

func (s *Server) nodeEdgeCandidates(ctx context.Context, poolID int) ([]*ent.EdgeCandidate, error) {
	if poolID <= 0 {
		return nil, nil
	}
	return s.Store.Ent.EdgeCandidate.Query().
		Where(edgecandidate.PoolIDEQ(poolID)).
		Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
		All(ctx)
}

// nodeEdgeDialWithSalt 使用全中心盐与 contracts.EdgeCandidateRoutePrefix 生成拨号参数；
// 仅当真正经由 EdgeFront 优选候选回源（cand != nil）时剥离自签指纹并派生不透明前缀，
// 普通非优选节点（edge_mode == "off"）绝不覆写 SNI/Host 也不剥离自签证书指纹。
func nodeEdgeDialWithSalt(salt string, n *ent.Node, g *ent.Gate, cand *ent.EdgeCandidate, linkTag string) (subscriptionDial, error) {
	server := ""
	port := 0
	if cand != nil {
		server = cand.Addr
		if cand.Port > 0 {
			port = cand.Port
		}
	} else if g != nil {
		server = g.PublicHost
	}
	if cand == nil && effectiveEdgeMode(n.EdgeMode) == "off" {
		return subscriptionDial{server: server}, nil
	}
	host := normalizeEdgeAddr(nodeSetting(n.Settings, "cdn_host"))
	d := subscriptionDial{server: server, port: port, sni: host, host: host, stripPin: cand != nil}
	if cand == nil {
		return d, nil
	}
	pathPrefix, linkTagPrefix := contracts.EdgeCandidateRoutePrefix(salt, int64(n.ID), cand.Code, n.Network)
	if n.Network == contracts.EdgeTransportGRPC {
		if linkTagPrefix == "" {
			return subscriptionDial{}, fmt.Errorf("无法派生 gRPC 优选路由前缀")
		}
		if linkTag != "" {
			d.serviceName = linkTagPrefix + linkTag
		} else {
			d.serviceName = strings.TrimSuffix(linkTagPrefix, "-")
		}
		return d, nil
	}
	if pathPrefix == "" {
		return subscriptionDial{}, fmt.Errorf("无法派生优选路径前缀")
	}
	if linkTag != "" {
		d.path = pathPrefix + "/" + linkTag
	} else {
		d.path = pathPrefix + "/"
	}
	return d, nil
}

const edgeScoreMaxAge = 24 * time.Hour

func edgeScoreFreshAt(sc *ent.EdgeScore, now time.Time) bool {
	if sc == nil || sc.ComputedAt.IsZero() {
		return false
	}
	return now.Sub(sc.ComputedAt) <= edgeScoreMaxAge
}

// edgeScoreProjection 是 EdgeScore 向控制台与 AI/dsh 导出的唯一隐私过滤投影结构。
type edgeScoreProjection struct {
	KAnonReady           bool
	SourceBucketID       string
	DistinctUsers        *int
	TrafficConns         *int64
	Reachability         *float64
	GoodputP50Bps        *float64
	LowGoodputRatio      *float64
	ErrRate              *float64
	LocalProbeOKRate     *float64
	LocalProbeGoodputBps *float64
	OriginCheckOK        *bool
	CompositeScore       *float64
}

// projectEdgeScore 为所有内部/外部视图统一执行 24 小时新鲜度校验与 k-匿名分层：
// 超过 24 小时未重新物化的评分视作失效返回空；forModel=true 时严格要求当前桶自带原生 k-匿名（SourceBucketID==BucketID）且永不暴露 distinct_users；
// 管理后台视图（forModel=false）保留新鲜观测并附 k_anon_ready 字段。
func projectEdgeScore(sc *ent.EdgeScore, forModel bool) edgeScoreProjection {
	if sc == nil || !edgeScoreFreshAt(sc, time.Now().UTC()) {
		return edgeScoreProjection{}
	}
	if forModel && (!sc.KAnonReady || sc.BucketID == "" || sc.SourceBucketID != sc.BucketID) {
		return edgeScoreProjection{KAnonReady: false}
	}
	tc := sc.TrafficConns
	p := edgeScoreProjection{
		KAnonReady:           sc.KAnonReady,
		SourceBucketID:       sc.SourceBucketID,
		TrafficConns:         &tc,
		Reachability:         sc.Reachability,
		GoodputP50Bps:        sc.GoodputP50Bps,
		LowGoodputRatio:      sc.LowGoodputRatio,
		ErrRate:              sc.ErrRate,
		LocalProbeOKRate:     sc.LocalProbeOkRate,
		LocalProbeGoodputBps: sc.LocalProbeGoodputBps,
		OriginCheckOK:        sc.OriginCheckOk,
		CompositeScore:       sc.CompositeScore,
	}
	if !forModel {
		du := sc.DistinctUsers
		p.DistinctUsers = &du
	}
	return p
}

func (s *Server) attachEdgeView(ctx context.Context, n *ent.Node, v gin.H) {
	s.liveNodeViewReader(ctx).attachEdgeView(n, v)
}

func (s *Server) readNodeEdgePools(ctx context.Context, nodes []*ent.Node) (map[int]*ent.EdgePool, error) {
	ids := []int{}
	for _, n := range nodes {
		if id := edgeMembershipPoolID(n); id > 0 {
			ids = append(ids, id)
		}
	}
	rows, err := nodeViewRows(ids, func(ids []int) ([]*ent.EdgePool, error) {
		return s.Store.Ent.EdgePool.Query().Where(edgepool.IDIn(ids...)).All(ctx)
	})
	if err != nil {
		return nil, err
	}
	pools := make(map[int]*ent.EdgePool, len(rows))
	for _, p := range rows {
		pools[p.ID] = p
	}
	return pools, nil
}

func readEdgeCandidateSummariesByPool(ctx context.Context, db *ent.Client, poolIDs []int) (map[int]edgeCandidateSummary, error) {
	out := make(map[int]edgeCandidateSummary, len(poolIDs))
	if len(poolIDs) == 0 {
		return out, nil
	}
	ids := make([]int, 0, len(poolIDs))
	for _, id := range poolIDs {
		if id > 0 {
			ids = append(ids, id)
			out[id] = newEdgeCandidateSummary()
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	for chunk := range slices.Chunk(dedupeSortedInts(ids), 500) {
		var rows []struct {
			PoolID int    `json:"pool_id"`
			State  string `json:"state"`
			Count  int    `json:"count"`
		}
		err := db.EdgeCandidate.Query().
			Where(edgecandidate.PoolIDIn(chunk...)).
			GroupBy(edgecandidate.FieldPoolID, edgecandidate.FieldState).
			Aggregate(ent.Count()).
			Scan(ctx, &rows)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			sum := out[row.PoolID]
			sum.add(row.State, row.Count)
			out[row.PoolID] = sum
		}
	}
	return out, nil
}

func readEdgePoolRetireWarnCounts(ctx context.Context, db *ent.Client, poolIDs []int) (map[int]int, error) {
	out := make(map[int]int, len(poolIDs))
	if len(poolIDs) == 0 {
		return out, nil
	}
	threshold := contracts.DefaultEdgeScoreThresholds().RetireQuarantineCount
	for chunk := range slices.Chunk(dedupeSortedInts(poolIDs), 500) {
		var rows []struct {
			PoolID int `json:"pool_id"`
			Count  int `json:"count"`
		}
		err := db.EdgeCandidate.Query().
			Where(
				edgecandidate.PoolIDIn(chunk...),
				edgecandidate.StateNEQ(edgecandidate.StateRetired),
				edgecandidate.QuarantineCountGTE(threshold),
			).
			GroupBy(edgecandidate.FieldPoolID).
			Aggregate(ent.Count()).
			Scan(ctx, &rows)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.PoolID] = row.Count
		}
	}
	return out, nil
}

func (s *Server) readNodeEdgeCandidateSummaries(ctx context.Context, pools map[int]*ent.EdgePool) (map[int]edgeCandidateSummary, error) {
	if len(pools) == 0 {
		return map[int]edgeCandidateSummary{}, nil
	}
	ids := make([]int, 0, len(pools))
	for id := range pools {
		if id > 0 {
			ids = append(ids, id)
		}
	}
	return readEdgeCandidateSummariesByPool(ctx, s.Store.Ent, ids)
}

func (s *Server) readEdgeCandidateSummary(ctx context.Context, poolID int) (edgeCandidateSummary, error) {
	if poolID <= 0 {
		return newEdgeCandidateSummary(), nil
	}
	m, err := s.readNodeEdgeCandidateSummaries(ctx, map[int]*ent.EdgePool{poolID: {ID: poolID}})
	if err != nil {
		return newEdgeCandidateSummary(), err
	}
	return m[poolID], nil
}

func edgeCandidateItemView(c *ent.EdgeCandidate, res *nodeTestResult, sc *ent.EdgeScore) gin.H {
	dto := edgeCandidateDTO(c)
	status, latency, bps, why, at := candidateProbeView(res)
	proj := projectEdgeScore(sc, false)
	return gin.H{
		"id":                      dto.ID,
		"pool_id":                 dto.PoolID,
		"code":                    dto.Code,
		"addr":                    dto.Addr,
		"port":                    dto.Port,
		"label":                   dto.Label,
		"state":                   dto.State,
		"source":                  dto.Source,
		"feed_id":                 dto.FeedID,
		"colo_hint":               dto.ColoHint,
		"priority":                dto.Priority,
		"quarantine_count":        dto.QuarantineCount,
		"recommend_retire":        dto.RecommendRetire,
		"last_state_at":           dto.LastStateAt,
		"last_seen_at":            dto.LastSeenAt,
		"state_reason":            dto.StateReason,
		"created_at":              dto.CreatedAt,
		"probe_status":            status,
		"probe_why":               why,
		"probe_latency_ms":        latency,
		"probe_bps":               bps,
		"probe_at":                at,
		"k_anon_ready":            proj.KAnonReady,
		"traffic_conns":           proj.TrafficConns,
		"reachability":            proj.Reachability,
		"goodput_p50_bps":         proj.GoodputP50Bps,
		"low_goodput_ratio":       proj.LowGoodputRatio,
		"err_rate":                proj.ErrRate,
		"local_probe_ok_rate":     proj.LocalProbeOKRate,
		"local_probe_goodput_bps": proj.LocalProbeGoodputBps,
		"origin_check_ok":         proj.OriginCheckOK,
		"composite_score":         proj.CompositeScore,
		"distinct_users":          proj.DistinctUsers,
		"source_bucket_id":        proj.SourceBucketID,
	}
}

func candidateProbeView(res *nodeTestResult) (status string, latency *int64, bps *float64, why string, at *time.Time) {
	if res == nil {
		return "unknown", nil, nil, "", nil
	}
	status = firstNonEmpty(res.Status, "unknown")
	why = res.Why
	if res.TCP.LatencyMS > 0 {
		v := res.TCP.LatencyMS
		latency = &v
	}
	if res.TCP.Bytes > 0 && res.TCP.LatencyMS > 0 {
		bps = nodeprobe.ProbeBps(res.TCP.Bytes, res.TCP.LatencyMS)
	} else if res.UDP.Bytes > 0 && res.UDP.LatencyMS > 0 {
		bps = nodeprobe.ProbeBps(res.UDP.Bytes, res.UDP.LatencyMS)
	}
	if !res.At.IsZero() {
		t := res.At
		at = &t
	}
	return status, latency, bps, why, at
}

func (r nodeViewReader) attachEdgeView(n *ent.Node, v gin.H) {
	summary := newEdgeCandidateSummary()
	v["edge_mode"], v["edge_pool_id"], v["edge_pool_name"] = effectiveEdgeMode(n.EdgeMode), n.EdgePoolID, ""
	v["edge_summary"] = summary
	if nodeEdgeDirectRootForbidden(n) {
		v["edge_direct_warning"] = "edge_direct_root_path_skipped"
	} else {
		v["edge_direct_warning"] = ""
	}
	pool, err := r.edgePool(n)
	if err != nil || pool == nil {
		return
	}
	v["edge_pool_name"] = pool.Name
	if sum, ok := r.edgeCandidateSummary(pool.ID); ok {
		v["edge_summary"] = sum
	}
}

// listNodeEdgeCandidates 按需分页返回节点关联优选池的候选明细（附带该节点实测与全局评分）。
func (s *Server) listNodeEdgeCandidates(c *gin.Context) {
	n, ok := s.nodeParam(c)
	if !ok {
		return
	}
	stateFilter := strings.TrimSpace(c.Query("state"))
	if stateFilter != "" && !contracts.ValidEdgeCandidateState(contracts.EdgeCandidateState(stateFilter)) {
		failure(c, 400, "invalid_candidate_state")
		return
	}
	limit := 50
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 500 {
			failure(c, 400, "invalid_limit")
			return
		}
		limit = v
	}
	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			failure(c, 400, "invalid_offset")
			return
		}
		offset = v
	}
	hasProbeOnly := c.Query("has_probe") == "1" || strings.EqualFold(c.Query("has_probe"), "true")

	ctx := c.Request.Context()
	pool, err := s.nodeEdgePool(ctx, n)
	if err != nil {
		failInternal(c, 500, "list_node_edge_candidates_failed", err)
		return
	}
	if pool == nil {
		c.JSON(200, gin.H{
			"edge_pool_id":    nil,
			"edge_pool_name":  "",
			"total":           0,
			"filtered_total":  0,
			"counts":          emptyCandidateCounts(),
			"limit":           limit,
			"offset":          offset,
			"edge_candidates": []gin.H{},
		})
		return
	}
	summary, err := s.readEdgeCandidateSummary(ctx, pool.ID)
	if err != nil {
		failInternal(c, 500, "list_node_edge_candidates_failed", err)
		return
	}
	q := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(pool.ID))
	if stateFilter != "" {
		q = q.Where(edgecandidate.StateEQ(edgecandidate.State(stateFilter)))
	}
	filteredTotal := summary.Total
	if stateFilter != "" {
		filteredTotal = summary.Counts[stateFilter]
	}
	probeBase := s.liveNodeViewReader(ctx).candidateTestBase(n)

	var rows []*ent.EdgeCandidate
	if hasProbeOnly {
		allRows, err := q.Order(edgecandidate.ByPriority(), edgecandidate.ByID()).All(ctx)
		if err != nil {
			failInternal(c, 500, "list_node_edge_candidates_failed", err)
			return
		}
		probeKeys := make([]string, 0, len(allRows))
		for _, cand := range allRows {
			probeKeys = append(probeKeys, nodeEdgeTestKey(n.ID, cand.Code))
		}
		kvMap := map[string]string{}
		if len(probeKeys) > 0 {
			if got, mErr := s.Store.KV.MGet(ctx, probeKeys...); mErr == nil {
				kvMap = got
			}
		}
		probedRows := make([]*ent.EdgeCandidate, 0)
		for _, cand := range allRows {
			res := candidateNodeTestFrom(ctx, n, cand, probeBase, kvMap[nodeEdgeTestKey(n.ID, cand.Code)])
			if res == nil || res.Status == "" || res.Status == "unknown" {
				continue
			}
			probedRows = append(probedRows, cand)
		}
		filteredTotal = len(probedRows)
		if offset < len(probedRows) {
			end := min(offset+limit, len(probedRows))
			rows = probedRows[offset:end]
		}
	} else {
		rows, err = q.Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
			Offset(offset).
			Limit(limit).
			All(ctx)
		if err != nil {
			failInternal(c, 500, "list_node_edge_candidates_failed", err)
			return
		}
	}

	// 只为当前页的候选读取 KV 探测结果与全局评分。
	probeByCode := make(map[string]*nodeTestResult, len(rows))
	scoreByCode := make(map[string]*ent.EdgeScore, len(rows))
	if len(rows) > 0 {
		keys := make([]string, 0, len(rows))
		codes := make([]string, 0, len(rows))
		for _, cand := range rows {
			keys = append(keys, nodeEdgeTestKey(n.ID, cand.Code))
			codes = append(codes, cand.Code)
		}
		if kvMap, mErr := s.Store.KV.MGet(ctx, keys...); mErr == nil {
			for _, cand := range rows {
				if res := candidateNodeTestFrom(ctx, n, cand, probeBase, kvMap[nodeEdgeTestKey(n.ID, cand.Code)]); res != nil {
					probeByCode[cand.Code] = res
				}
			}
		}
		nowUTC := time.Now().UTC()
		if scoreRows, sErr := s.Store.Ent.EdgeScore.Query().
			Where(
				edgescore.NodeIDEQ(n.ID),
				edgescore.BucketIDEQ(netbucket.BucketGlobal),
				edgescore.CandidateCodeIn(codes...),
				edgescore.ComputedAtGTE(nowUTC.Add(-edgeScoreMaxAge)),
			).All(ctx); sErr == nil {
			for _, sc := range scoreRows {
				scoreByCode[sc.CandidateCode] = sc
			}
		}
	}

	items := make([]gin.H, 0, len(rows))
	for _, cand := range rows {
		items = append(items, edgeCandidateItemView(cand, probeByCode[cand.Code], scoreByCode[cand.Code]))
	}
	c.JSON(200, gin.H{
		"edge_pool_id":    pool.ID,
		"edge_pool_name":  pool.Name,
		"total":           summary.Total,
		"filtered_total":  filteredTotal,
		"counts":          summary.Counts,
		"limit":           limit,
		"offset":          offset,
		"edge_candidates": items,
	})
}

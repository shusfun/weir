package center

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

const edgePoolLock = "cred-sync"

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
	admin.GET("/edge-pools/:id/scores", s.listEdgeScores)
}

func edgePoolPolicyFromEnt(p *ent.EdgePool) contracts.EdgePoolPolicy {
	if p == nil {
		return contracts.DefaultEdgePoolPolicy()
	}
	return contracts.EdgePoolPolicy{
		TopK:            p.TopK,
		ExploreRatioPct: p.ExploreRatioPct,
		ShadowMinUsers:  p.ShadowMinUsers,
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
		Label:           c.Label,
		State:           contracts.EdgeCandidateState(c.State),
		Source:          c.Source,
		ColoHint:        c.ColoHint,
		Priority:        c.Priority,
		QuarantineCount: c.QuarantineCount,
		RecommendRetire: contracts.ShouldRecommendRetire(c.QuarantineCount),
		LastStateAt:     c.LastStateAt,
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

func (s *Server) buildEdgePoolViews(ctx context.Context, db *ent.Client, pools []*ent.EdgePool) ([]gin.H, error) {
	if len(pools) == 0 {
		return []gin.H{}, nil
	}
	poolIDs := make([]int, 0, len(pools))
	for _, p := range pools {
		poolIDs = append(poolIDs, p.ID)
	}
	cands, err := db.EdgeCandidate.Query().
		Where(edgecandidate.PoolIDIn(poolIDs...)).
		Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
		All(ctx)
	if err != nil {
		return nil, err
	}
	byPool := make(map[int][]contracts.EdgeCandidateDTO, len(pools))
	activeCounts := make(map[int]int, len(pools))
	for _, c := range cands {
		dto := edgeCandidateDTO(c)
		byPool[c.PoolID] = append(byPool[c.PoolID], dto)
		if dto.State == contracts.EdgeCandidateActive {
			activeCounts[c.PoolID]++
		}
	}
	nodeRows, err := db.Node.Query().Where(node.EdgePoolIDIn(poolIDs...)).Select(node.FieldID, node.FieldEdgePoolID).All(ctx)
	if err != nil {
		return nil, err
	}
	nodeCounts := make(map[int]int, len(pools))
	for _, n := range nodeRows {
		if n.EdgePoolID != nil {
			nodeCounts[*n.EdgePoolID]++
		}
	}
	out := make([]gin.H, 0, len(pools))
	for _, p := range pools {
		list := byPool[p.ID]
		if list == nil {
			list = []contracts.EdgeCandidateDTO{}
		}
		policy := edgePoolPolicyFromEnt(p)
		out = append(out, gin.H{
			"id":                p.ID,
			"name":              p.Name,
			"revision":          p.Revision,
			"position":          p.Position,
			"top_k":             policy.TopK,
			"explore_ratio_pct": policy.ExploreRatioPct,
			"shadow_min_users":  policy.ShadowMinUsers,
			"auto_promote":      policy.AutoPromote,
			"auto_quarantine":   policy.AutoQuarantine,
			"policy":            policy,
			"candidates":        list,
			"candidate_count":   len(list),
			"active_count":      activeCounts[p.ID],
			"node_count":        nodeCounts[p.ID],
			"created_at":        p.CreatedAt,
			"updated_at":        p.UpdatedAt,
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
	v := strings.TrimSpace(raw)
	if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
		v = strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
	}
	if ip := net.ParseIP(v); ip != nil {
		if publicAddr(ip) {
			return ip.String()
		}
		return ""
	}
	if strings.ContainsAny(v, "/:@?#[]") {
		return ""
	}
	v = normalizePublicHost(v)
	if net.ParseIP(v) != nil || v == "" {
		return ""
	}
	for _, label := range strings.Split(v, ".") {
		if !cfDNSLabel(label) {
			return ""
		}
	}
	return v
}

func validEdgeCandidateAddr(raw string) (string, bool) {
	norm := normalizeEdgeAddr(raw)
	return norm, norm != ""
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
	ShadowMinUsers  *int                  `json:"shadow_min_users"`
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
	if req.ShadowMinUsers != nil {
		base.ShadowMinUsers = *req.ShadowMinUsers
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
				SetShadowMinUsers(policy.ShadowMinUsers).
				SetAutoPromote(policy.AutoPromote).
				SetAutoQuarantine(policy.AutoQuarantine).
				Save(ctx)
			if err != nil {
				return err
			}
			if req.Candidates != nil {
				seenAddr := make(map[string]bool, len(*req.Candidates))
				seenCode := make(map[string]bool, len(*req.Candidates))
				now := time.Now().UTC()
				for _, in := range *req.Candidates {
					addr, ok := validEdgeCandidateAddr(in.Addr)
					if !ok {
						status, errCode = 400, "invalid_edge_candidate_addr"
						return errors.New(errCode)
					}
					if seenAddr[addr] {
						status, errCode = 409, "duplicate_edge_candidate_addr"
						return errEdgeCandidateConflict
					}
					seenAddr[addr] = true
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
						label = addr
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
			SetShadowMinUsers(policy.ShadowMinUsers).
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
	ctx := c.Request.Context()
	if exists, err := s.Store.Ent.EdgePool.Query().Where(edgepool.IDEQ(poolID)).Exist(ctx); err != nil {
		failInternal(c, 500, "list_candidates_failed", err)
		return
	} else if !exists {
		failure(c, 404, "edge_pool_not_found")
		return
	}
	q := s.Store.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID))
	if st := strings.TrimSpace(c.Query("state")); st != "" {
		cs := contracts.EdgeCandidateState(st)
		if !contracts.ValidEdgeCandidateState(cs) {
			failure(c, 400, "invalid_candidate_state")
			return
		}
		q = q.Where(edgecandidate.StateEQ(edgecandidate.State(cs)))
	}
	rows, err := q.Order(edgecandidate.ByPriority(), edgecandidate.ByID()).All(ctx)
	if err != nil {
		failInternal(c, 500, "list_candidates_failed", err)
		return
	}
	out := make([]contracts.EdgeCandidateDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, edgeCandidateDTO(row))
	}
	c.JSON(200, gin.H{"candidates": out})
}

type candidateCreateRequest struct {
	Revision *int   `json:"revision"`
	Code     string `json:"code"`
	Addr     string `json:"addr"`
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
	addr, ok := validEdgeCandidateAddr(req.Addr)
	if !ok {
		failure(c, 400, "invalid_edge_candidate_addr")
		return
	}
	label := strings.TrimSpace(req.Label)
	if label == "" {
		label = addr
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
		if dup, err := tx.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.AddrEQ(addr)).Exist(ctx); err != nil {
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
	if err := s.afterEdgePoolMutation(ctx, poolID); err != nil {
		failInternal(c, 500, "edge_pool_sync_failed", err)
		return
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
		Label    *string `json:"label"`
		ColoHint *string `json:"colo_hint"`
		Priority *int    `json:"priority"`
		Source   *string `json:"source"`
	}
	rawBytes, _ := json.Marshal(raw)
	var req patchReq
	if err := json.Unmarshal(rawBytes, &req); err != nil {
		failure(c, 400, "invalid_request")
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
		if req.Addr != nil {
			norm, ok := validEdgeCandidateAddr(*req.Addr)
			if !ok {
				status, errCode = 400, "invalid_edge_candidate_addr"
				return errors.New(errCode)
			}
			if norm != cand.Addr {
				dup, err := tx.EdgeCandidate.Query().
					Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.AddrEQ(norm), edgecandidate.IDNEQ(cand.ID)).
					Exist(ctx)
				if err != nil {
					return err
				}
				if dup {
					status, errCode = 409, "duplicate_edge_candidate_addr"
					return errEdgeCandidateConflict
				}
			}
			addr = norm
		}
		label := cand.Label
		if req.Label != nil {
			label = strings.TrimSpace(*req.Label)
			if label == "" {
				label = addr
			}
		} else if strings.TrimSpace(label) == "" {
			label = addr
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
	if err := s.afterEdgePoolMutation(ctx, poolID); err != nil {
		failInternal(c, 500, "edge_pool_sync_failed", err)
		return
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
	if err := s.afterEdgePoolMutation(ctx, poolID); err != nil {
		failInternal(c, 500, "edge_pool_sync_failed", err)
		return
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

func (s *Server) bumpEdgePoolGates(ctx context.Context, poolID int) error {
	if poolID <= 0 {
		return nil
	}
	nodes, err := s.Store.Ent.Node.Query().Where(node.EdgePoolIDEQ(poolID)).All(ctx)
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
	if len(gateIDs) == 0 {
		return nil
	}
	if len(gateIDs) == 1 {
		_, err = s.bumpGate(ctx, gateIDs[0])
		return err
	}
	return s.bumpGates(ctx, gateIDs)
}

func (s *Server) afterEdgePoolMutation(ctx context.Context, poolID int) error {
	cleanup := context.WithoutCancel(ctx)
	err := s.Store.InvalidateSubscriptionCache(cleanup)
	err = errors.Join(err, s.bumpEdgePoolGates(cleanup, poolID))
	return err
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
	c.JSON(200, gin.H{
		"id":                p.ID,
		"name":              p.Name,
		"revision":          p.Revision,
		"candidate_count":   candCount,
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
	err = s.withEntTx(ctx, func(tx *ent.Tx) error {
		if exists, err := tx.EdgePool.Query().Where(edgepool.IDEQ(id)).Exist(ctx); err != nil {
			return err
		} else if !exists {
			status, errCode = 404, "edge_pool_not_found"
			return errEdgePoolNotFound
		}
		if used, err := tx.Node.Query().Where(node.EdgePoolIDEQ(id)).Exist(ctx); err != nil {
			return err
		} else if used {
			status, errCode = 409, "edge_pool_in_use"
			return errors.New(errCode)
		}
		if _, err := tx.EdgeCandidate.Delete().Where(edgecandidate.PoolIDEQ(id)).Exec(ctx); err != nil {
			return err
		}
		return tx.EdgePool.DeleteOneID(id).Exec(ctx)
	})
	if err != nil {
		if status != 0 {
			failure(c, status, errCode)
			return
		}
		failInternal(c, 500, "delete_edge_pool_failed", err)
		return
	}
	_ = s.Store.InvalidateSubscriptionCache(context.WithoutCancel(ctx))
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

func nodeEdgeDial(n *ent.Node, g *ent.Gate, cand *ent.EdgeCandidate, linkTag string) subscriptionDial {
	host := normalizeEdgeAddr(nodeSetting(n.Settings, "cdn_host"))
	server := ""
	if cand != nil {
		server = cand.Addr
	} else if g != nil {
		server = g.PublicHost
	}
	d := subscriptionDial{server: server, sni: host, host: host, stripPin: true}
	if cand != nil && linkTag != "" {
		if n.Network == "grpc" {
			d.serviceName = fmt.Sprintf("w-%d-%s-%s", n.ID, cand.Code, linkTag)
		} else {
			d.path = fmt.Sprintf("/w/%d/%s/%s", n.ID, cand.Code, linkTag)
		}
	}
	return d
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

func (s *Server) readNodeEdgeCandidates(ctx context.Context, pools map[int]*ent.EdgePool) (map[int][]*ent.EdgeCandidate, error) {
	if len(pools) == 0 {
		return map[int][]*ent.EdgeCandidate{}, nil
	}
	ids := make([]int, 0, len(pools))
	for id := range pools {
		if id > 0 {
			ids = append(ids, id)
		}
	}
	rows, err := nodeViewRows(ids, func(ids []int) ([]*ent.EdgeCandidate, error) {
		return s.Store.Ent.EdgeCandidate.Query().
			Where(edgecandidate.PoolIDIn(ids...)).
			Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
			All(ctx)
	})
	if err != nil {
		return nil, err
	}
	out := make(map[int][]*ent.EdgeCandidate, len(pools))
	for _, c := range rows {
		out[c.PoolID] = append(out[c.PoolID], c)
	}
	return out, nil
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
	v["edge_mode"], v["edge_pool_id"], v["edge_pool_name"] = effectiveEdgeMode(n.EdgeMode), n.EdgePoolID, ""
	v["edge_candidates"] = []gin.H{}
	pool, err := r.edgePool(n)
	if err != nil || pool == nil {
		return
	}
	v["edge_pool_name"] = pool.Name
	cands, err := r.edgeCandidates(pool.ID)
	if err != nil {
		return
	}
	scores := r.edgeScores(n.ID)
	items := make([]gin.H, 0, len(cands))
	for _, c := range cands {
		dto := edgeCandidateDTO(c)
		status, latency, bps, why, at := candidateProbeView(r.loadCandidateNodeTest(n, c))
		var reach, goodput, errRate, composite *float64
		var distinctUsers *int
		var sourceBucket string
		if sc := scores[c.Code]; sc != nil {
			reach = sc.Reachability
			goodput = sc.GoodputP50Bps
			errRate = sc.ErrRate
			composite = sc.CompositeScore
			du := sc.DistinctUsers
			distinctUsers = &du
			sourceBucket = sc.SourceBucketID
		}
		items = append(items, gin.H{
			"id":               dto.ID,
			"pool_id":          dto.PoolID,
			"code":             dto.Code,
			"addr":             dto.Addr,
			"label":            dto.Label,
			"state":            dto.State,
			"source":           dto.Source,
			"colo_hint":        dto.ColoHint,
			"priority":         dto.Priority,
			"quarantine_count": dto.QuarantineCount,
			"recommend_retire": dto.RecommendRetire,
			"last_state_at":    dto.LastStateAt,
			"state_reason":     dto.StateReason,
			"created_at":       dto.CreatedAt,
			"probe_status":     status,
			"probe_why":        why,
			"probe_latency_ms": latency,
			"probe_bps":        bps,
			"probe_at":         at,
			"reachability":     reach,
			"goodput_p50_bps":  goodput,
			"err_rate":         errRate,
			"composite_score":  composite,
			"distinct_users":   distinctUsers,
			"source_bucket_id": sourceBucket,
		})
	}
	v["edge_candidates"] = items
	slices.SortStableFunc(items, func(a, b gin.H) int {
		pa, _ := a["priority"].(int)
		pb, _ := b["priority"].(int)
		if pa != pb {
			return pa - pb
		}
		ida, _ := a["id"].(int)
		idb, _ := b["id"].(int)
		return ida - idb
	})
}

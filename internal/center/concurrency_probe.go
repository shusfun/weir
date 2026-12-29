package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	concurrencyGrantPrefix    = "concurrency-probe-grant:"
	concurrencyHitsPrefix     = "concurrency-probe-hits:"
	concurrencySnapshotPrefix = "concurrency-probe:"
	concurrencySnapshotTTL    = 7 * 24 * time.Hour
	concurrencyGrantTTL       = 3 * time.Minute
	maxConcurrencyProbeSlots  = 2
	maxAdminActiveJobs        = 2
	maxUserActiveJobs         = 1
)

type concurrencyGrant struct {
	MaxHits int64 `json:"max_hits"`
}

type concurrencyProbeState struct {
	mu           sync.Mutex
	slots        chan struct{}
	activeByUser map[int]int
}

func (s *Server) concurrencyProbeSlots() chan struct{} {
	s.concurrencyProbes.mu.Lock()
	defer s.concurrencyProbes.mu.Unlock()
	if s.concurrencyProbes.slots == nil {
		s.concurrencyProbes.slots = make(chan struct{}, maxConcurrencyProbeSlots)
	}
	return s.concurrencyProbes.slots
}

func (s *Server) acquireUserProbeQuota(uid int, admin bool) (func(), bool) {
	limit := maxUserActiveJobs
	if admin {
		limit = maxAdminActiveJobs
	}
	s.concurrencyProbes.mu.Lock()
	defer s.concurrencyProbes.mu.Unlock()
	if s.concurrencyProbes.activeByUser == nil {
		s.concurrencyProbes.activeByUser = map[int]int{}
	}
	if s.concurrencyProbes.activeByUser[uid] >= limit {
		return nil, false
	}
	s.concurrencyProbes.activeByUser[uid]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.concurrencyProbes.mu.Lock()
			if s.concurrencyProbes.activeByUser[uid] > 0 {
				s.concurrencyProbes.activeByUser[uid]--
			}
			if s.concurrencyProbes.activeByUser[uid] == 0 {
				delete(s.concurrencyProbes.activeByUser, uid)
			}
			s.concurrencyProbes.mu.Unlock()
		})
	}, true
}

func (s *Server) concurrencyProbeRoutes(auth, admin *gin.RouterGroup) {
	admin.POST("/exits/:eid/concurrency-probe", func(c *gin.Context) { s.startExitConcurrencyProbe(c, true) })
	admin.GET("/exits/:eid/concurrency-probe", func(c *gin.Context) { s.getExitConcurrencyProbe(c, true) })
	admin.POST("/exits/batch-probe", func(c *gin.Context) { s.startBatchExitProbe(c, true) })

	auth.POST("/me/exits/:eid/concurrency-probe", func(c *gin.Context) { s.startExitConcurrencyProbe(c, false) })
	auth.GET("/me/exits/:eid/concurrency-probe", func(c *gin.Context) { s.getExitConcurrencyProbe(c, false) })
	auth.POST("/me/exits/batch-probe", func(c *gin.Context) { s.startBatchExitProbe(c, false) })

	admin.POST("/nodes/:id/concurrency-probe", func(c *gin.Context) { s.startNodeConcurrencyProbe(c, true) })
	admin.GET("/nodes/:id/concurrency-probe", func(c *gin.Context) { s.getNodeConcurrencyProbe(c, true) })
	admin.POST("/nodes/batch-probe", func(c *gin.Context) { s.startBatchNodeProbe(c, true) })

	auth.POST("/me/nodes/:id/concurrency-probe", func(c *gin.Context) { s.startNodeConcurrencyProbe(c, false) })
	auth.GET("/me/nodes/:id/concurrency-probe", func(c *gin.Context) { s.getNodeConcurrencyProbe(c, false) })
	auth.POST("/me/nodes/batch-probe", func(c *gin.Context) { s.startBatchNodeProbe(c, false) })
}

// issueConcurrencyGrant 为单次并发压测签发有界多请求令牌，按总预算上限限制命中次数。
func (s *Server) issueConcurrencyGrant(ctx context.Context, maxHits int) (string, func(), error) {
	token := randomHex(24)
	h := digest(token)
	grantKey := concurrencyGrantPrefix + h
	hitsKey := concurrencyHitsPrefix + h
	raw, err := json.Marshal(concurrencyGrant{MaxHits: int64(maxHits)})
	if err != nil {
		return "", func() {}, err
	}
	if err := s.Store.KV.Set(ctx, grantKey, string(raw), concurrencyGrantTTL); err != nil {
		return "", func() {}, err
	}
	return token, func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = s.Store.KV.Del(cleanup, grantKey, hitsKey)
	}, nil
}

// concurrencyProbeEndpoint 是中心提供的有界并发压测目标端点，只做 0 负载回显并返回观测到的源 IP。
func (s *Server) concurrencyProbeEndpoint(c *gin.Context) {
	token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
	if !validTraceHex(token, 48) {
		failure(c, 404, "not_found")
		return
	}
	h := digest(token)
	raw, found, err := s.Store.KV.Get(c.Request.Context(), concurrencyGrantPrefix+h)
	if err != nil {
		failure(c, 503, "probe_grant_unavailable")
		return
	}
	if !found {
		failure(c, 404, "not_found")
		return
	}
	var grant concurrencyGrant
	if err := json.Unmarshal([]byte(raw), &grant); err != nil {
		slog.ErrorContext(c.Request.Context(), "concurrency grant decode failed", "err", sanitizeReasonError(err))
		failure(c, 404, "not_found")
		return
	}
	if grant.MaxHits <= 0 {
		failure(c, 404, "not_found")
		return
	}
	hits, err := s.Store.KV.Incr(c.Request.Context(), concurrencyHitsPrefix+h, concurrencyGrantTTL)
	if err != nil {
		failure(c, 503, "probe_grant_unavailable")
		return
	}
	if hits > grant.MaxHits {
		failure(c, 404, "not_found")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header(nodeprobe.ConcurrencyHeaderIP, c.ClientIP())
	c.Data(http.StatusOK, "application/octet-stream", []byte(nodeprobe.ConcurrencyPingPayload))
}

type concurrencyProbeRequest struct {
	Location        string   `json:"location"`
	GateID          int      `json:"gate_id"`
	CandidateCode   string   `json:"candidate_code"`
	Mode            string   `json:"mode"`
	Levels          []int    `json:"levels"`
	Concurrency     int      `json:"concurrency"`
	Rounds          int      `json:"rounds"`
	PayloadBytes    *int     `json:"payload_bytes"`
	StopOnDegrade   *bool    `json:"stop_on_degrade"`
	Stage           string   `json:"stage"`
	ThroughputBytes int      `json:"throughput_bytes"`
	ThroughputConns int      `json:"throughput_conns"`
	ByteBudget      int64    `json:"byte_budget"`
	CDNTargets      []string `json:"cdn_targets"`
}

type parsedConcurrencyParams struct {
	Mode          string
	Levels        []int
	Rounds        int
	PayloadBytes  int
	StopOnDegrade bool
	TotalRequests int
	Plan          contracts.ProbeStagePlan
}

func parseConcurrencyParams(req concurrencyProbeRequest, admin bool) (parsedConcurrencyParams, error) {
	maxConc := contracts.MaxUserConcurrency
	maxTotal := contracts.MaxUserTotalRequests
	defaultLevels := []int{1, 2, 4, 8}
	if admin {
		maxConc = contracts.MaxAdminConcurrency
		maxTotal = contracts.MaxAdminTotalRequests
		defaultLevels = []int{1, 4, 8, 16}
	}

	payloadBytes := contracts.ConcurrencyPayloadNone
	if req.PayloadBytes != nil {
		payloadBytes = *req.PayloadBytes
	}
	if !contracts.ValidConcurrencyPayload(payloadBytes) {
		return parsedConcurrencyParams{}, errors.New("invalid_concurrency_params")
	}

	plan, err := contracts.ResolveProbeStagePlan(req.Stage, req.ThroughputBytes, req.ThroughputConns, req.ByteBudget, req.CDNTargets)
	if err != nil {
		return parsedConcurrencyParams{}, errors.New("invalid_concurrency_params")
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		if req.Concurrency > 0 && len(req.Levels) == 0 {
			mode = "fixed"
		} else {
			mode = "step"
		}
	}
	if mode != "step" && mode != "fixed" {
		return parsedConcurrencyParams{}, errors.New("invalid_concurrency_params")
	}

	stopOnDegrade := true
	if req.StopOnDegrade != nil {
		stopOnDegrade = *req.StopOnDegrade
	}

	if !plan.RunsConcurrency() {
		return parsedConcurrencyParams{
			Mode:          mode,
			Levels:        nil,
			Rounds:        0,
			PayloadBytes:  payloadBytes,
			StopOnDegrade: stopOnDegrade,
			TotalRequests: 0,
			Plan:          plan,
		}, nil
	}

	var levels []int
	var rounds int
	if mode == "step" {
		if req.Concurrency > 0 {
			return parsedConcurrencyParams{}, errors.New("invalid_concurrency_params")
		}
		if len(req.Levels) == 0 {
			levels = append([]int(nil), defaultLevels...)
		} else {
			if len(req.Levels) > contracts.MaxConcurrencyLevels {
				return parsedConcurrencyParams{}, errors.New("invalid_concurrency_params")
			}
			levels = append([]int(nil), req.Levels...)
		}
		rounds = req.Rounds
		if rounds == 0 {
			rounds = 1
		}
	} else {
		if len(req.Levels) > 1 {
			return parsedConcurrencyParams{}, errors.New("invalid_concurrency_params")
		}
		conc := req.Concurrency
		if conc == 0 && len(req.Levels) == 1 {
			conc = req.Levels[0]
		}
		if conc == 0 {
			conc = 4
		}
		levels = []int{conc}
		rounds = req.Rounds
		if rounds == 0 {
			rounds = 2
		}
	}

	if rounds < 1 || rounds > contracts.MaxConcurrencyRounds {
		return parsedConcurrencyParams{}, errors.New("invalid_concurrency_params")
	}
	total := 0
	for _, lv := range levels {
		if lv < 1 || lv > maxConc {
			return parsedConcurrencyParams{}, errors.New("invalid_concurrency_params")
		}
		total += lv * rounds
	}
	if total <= 0 || total > maxTotal {
		return parsedConcurrencyParams{}, errors.New("invalid_concurrency_params")
	}

	return parsedConcurrencyParams{
		Mode:          mode,
		Levels:        levels,
		Rounds:        rounds,
		PayloadBytes:  payloadBytes,
		StopOnDegrade: stopOnDegrade,
		TotalRequests: total,
		Plan:          plan,
	}, nil
}

func concurrencySnapshotKey(kind string, id int) string {
	return concurrencySnapshotPrefix + kind + ":" + itoa(id)
}

func (s *Server) saveConcurrencySnapshot(ctx context.Context, kind string, id int, res contracts.ConcurrencyProbeResult) {
	if s == nil || s.Store == nil || s.Store.KV == nil {
		return
	}
	raw, err := json.Marshal(res)
	if err != nil { // json-err-tolerated: snapshot cache write is best-effort and does not affect probe result
		slog.WarnContext(ctx, "concurrency snapshot encode failed", "kind", kind, "id", id, "err", sanitizeReasonError(err))
		return
	}
	_ = s.Store.KV.Set(ctx, concurrencySnapshotKey(kind, id), string(raw), concurrencySnapshotTTL)
}

func (s *Server) loadConcurrencySnapshot(ctx context.Context, kind string, id int) (*contracts.ConcurrencyProbeResult, bool) {
	if s == nil || s.Store == nil || s.Store.KV == nil {
		return nil, false
	}
	raw, ok, err := s.Store.KV.Get(ctx, concurrencySnapshotKey(kind, id))
	if err != nil || !ok {
		return nil, false
	}
	var res contracts.ConcurrencyProbeResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil { // json-err-tolerated: treat corrupt snapshot cache as cache miss
		slog.ErrorContext(ctx, "concurrency snapshot decode failed", "kind", kind, "id", id, "err", sanitizeReasonError(err))
		return nil, false
	}
	return &res, true
}

func stripNodeConcurrencyAdminFields(res *contracts.ConcurrencyProbeResult) {
	if res == nil {
		return
	}
	res.IPDrift = nil
	res.ExitIPs = nil
	res.ExecutionGateID = 0
	for i := range res.Stages {
		res.Stages[i].ExitIPs = nil
	}
}

func (s *Server) getExitConcurrencyProbe(c *gin.Context, admin bool) {
	e, ok := s.exitParam(c, admin)
	if !ok {
		return
	}
	res, found := s.loadConcurrencySnapshot(c.Request.Context(), "exit", e.ID)
	if !found {
		c.JSON(200, gin.H{"result": nil})
		return
	}
	c.JSON(200, gin.H{"result": res})
}

func (s *Server) getNodeConcurrencyProbe(c *gin.Context, admin bool) {
	var n *ent.Node
	if admin {
		var ok bool
		n, ok = s.nodeParam(c)
		if !ok {
			return
		}
	} else {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil || id <= 0 {
			failure(c, 400, "invalid_id")
			return
		}
		var accessErr error
		n, accessErr = userNodeAccess(c.Request.Context(), s.Store.Ent, c.GetInt("user_id"), id)
		if accessErr != nil {
			failure(c, 403, "node_forbidden")
			return
		}
	}
	res, found := s.loadConcurrencySnapshot(c.Request.Context(), "node", n.ID)
	if !found {
		c.JSON(200, gin.H{"result": nil})
		return
	}
	if !admin {
		stripNodeConcurrencyAdminFields(res)
	}
	c.JSON(200, gin.H{"result": res})
}

type probeGateError struct {
	status int
	code   string
}

func (e *probeGateError) Error() string { return e.code }

// pickConcurrencyProbeGate 为出口压测自动选择带宽最高的合格入口 Gate；
// 在线与日常资格统一走 gateEligibilityBatch，无合格 Gate 时返回 nil, nil 以回退中心检查。
// pinned 出口只能经绑定 Gate 出去，只要求它在线，不再按日常质量排除。
func (s *Server) pickConcurrencyProbeGate(ctx context.Context, e *ent.Exit, admin bool, actor int) (*ent.Gate, error) {
	if e.PinMode == entexit.PinModePendingRebind {
		return nil, checkExitPinPolicy(e, 0)
	}
	if e.PinMode == entexit.PinModePinned {
		if e.PinnedGateID == nil || *e.PinnedGateID <= 0 {
			return nil, &probeGateError{status: http.StatusUnprocessableEntity, code: "probe_gate_unavailable"}
		}
		g, err := s.Store.Ent.Gate.Get(ctx, *e.PinnedGateID)
		if err != nil || g.Status != gate.StatusActive {
			return nil, &probeGateError{status: http.StatusUnprocessableEntity, code: "probe_gate_unavailable"}
		}
		elig, eligErr := s.gateEligibilityBatch(ctx, []*ent.Gate{g}, gatePurposeDaily, 0, time.Now())
		if eligErr != nil {
			return nil, eligErr
		}
		if !elig[g.ID].Facts.Online {
			return nil, &probeGateError{status: http.StatusUnprocessableEntity, code: "probe_gate_unavailable"}
		}
		supported, capErr := s.gateSupportsTask(ctx, g, contracts.TaskConcurrencyProbe)
		if capErr != nil || !supported {
			return nil, &probeGateError{status: http.StatusUnprocessableEntity, code: "probe_gate_unavailable"}
		}
		if !admin {
			if err := s.userMayProbeGate(ctx, actor, g.ID); err != nil {
				return nil, &probeGateError{status: http.StatusForbidden, code: err.Error()}
			}
		}
		return g, nil
	}

	gateIDs, err := s.referencingGates(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	type gateCandidate struct {
		gate  *ent.Gate
		hasBM bool
		mbps  float64
	}
	seen := map[int]bool{}
	active := make([]*ent.Gate, 0, len(gateIDs))
	for _, gid := range gateIDs {
		if gid <= 0 || seen[gid] {
			continue
		}
		seen[gid] = true
		g, gerr := s.Store.Ent.Gate.Get(ctx, gid)
		if gerr != nil || g.Status != gate.StatusActive {
			continue
		}
		active = append(active, g)
	}
	elig, err := s.gateEligibilityBatch(ctx, active, gatePurposeDaily, 0, time.Now())
	if err != nil {
		return nil, err
	}
	candidates := make([]gateCandidate, 0, len(active))
	for _, g := range active {
		if elig[g.ID].Excluded || elig[g.ID].hasWarnings() {
			continue
		}
		if checkExitPinPolicy(e, g.ID) != nil {
			continue
		}
		supported, capErr := s.gateSupportsTask(ctx, g, contracts.TaskConcurrencyProbe)
		if capErr != nil || !supported {
			continue
		}
		if !admin {
			if s.userMayProbeGate(ctx, actor, g.ID) != nil {
				continue
			}
		}
		cand := gateCandidate{gate: g}
		if bm, bmErr := s.cachedGateBenchmark(ctx, g.ID); bmErr == nil && bm != nil && bm.DownloadMbps != nil {
			cand.hasBM = true
			cand.mbps = *bm.DownloadMbps
		}
		candidates = append(candidates, cand)
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].hasBM != candidates[j].hasBM {
			return candidates[i].hasBM
		}
		if candidates[i].hasBM && candidates[i].mbps != candidates[j].mbps {
			return candidates[i].mbps > candidates[j].mbps
		}
		return candidates[i].gate.ID < candidates[j].gate.ID
	})
	return candidates[0].gate, nil
}

// centerDownloadMbps 读取在线同机 Gate 的基准下行带宽（Mbps）；缺失时返回 nil，不猜测。
func (s *Server) centerDownloadMbps(ctx context.Context) *float64 {
	if s == nil || s.Store == nil || s.Store.Ent == nil {
		return nil
	}
	gates, err := s.Store.Ent.Gate.Query().
		Where(gate.StatusEQ(gate.StatusActive)).
		Order(ent.Asc(gate.FieldID)).
		All(ctx)
	if err != nil {
		return nil
	}
	for _, g := range gates {
		if !gateOnline(g) || !colocated(g) {
			continue
		}
		bm, bmErr := s.cachedGateBenchmark(ctx, g.ID)
		if bmErr != nil || bm == nil || bm.DownloadMbps == nil || *bm.DownloadMbps <= 0 {
			continue
		}
		v := *bm.DownloadMbps
		return &v
	}
	return nil
}

// applyCenterBottleneck 在实测速率逼近中心基准带宽（>= 80%）时标记结果不可信并清空极值字段。
func applyCenterBottleneck(res *contracts.ConcurrencyProbeResult, centerDownloadMbps *float64) {
	if res == nil || centerDownloadMbps == nil || *centerDownloadMbps <= 0 {
		return
	}
	var measuredBps *float64
	if res.Throughput != nil && res.Throughput.AggregateBps != nil {
		measuredBps = res.Throughput.AggregateBps
	} else if res.PeakAggregateBps != nil {
		measuredBps = res.PeakAggregateBps
	}
	if measuredBps == nil || *measuredBps <= 0 {
		return
	}
	centerBps := *centerDownloadMbps * 1e6 / 8
	if *measuredBps < 0.8*centerBps {
		return
	}
	measuredMbps := *measuredBps * 8 / 1e6
	res.CenterBottleneck = true
	res.BottleneckReason = fmt.Sprintf("受中心带宽限制（中心基准 %.1f Mbps，实测 %.1f Mbps），结果不可信", *centerDownloadMbps, measuredMbps)
	res.MaxStableConcurrency = nil
	res.PeakAggregateBps = nil
}

func (s *Server) startExitConcurrencyProbe(c *gin.Context, admin bool) {
	e, ok := s.exitParam(c, admin)
	if !ok {
		return
	}
	var req concurrencyProbeRequest
	if !bind(c, &req) {
		return
	}
	params, err := parseConcurrencyParams(req, admin)
	if err != nil {
		failDetail(c, 400, "invalid_concurrency_params", "并发测试参数无效或超出权限上限", nil)
		return
	}

	if req.GateID < 0 ||
		((req.Location == "center" || req.Location == "auto") && req.GateID > 0) ||
		(req.Location != "" && req.Location != "auto" && req.Location != "center" && req.Location != "gate") ||
		(req.Location == "gate" && req.GateID <= 0) {
		failure(c, 400, "invalid_probe_location")
		return
	}
	autoLoc := (req.Location == "" || req.Location == "auto") && req.GateID == 0
	centerLoc := req.Location == "center"

	ctx := c.Request.Context()
	spec, err := s.exitSpec(e)
	if err != nil {
		failInternal(c, 500, "decrypt_failed", err)
		return
	}
	if spec.Kind == "freedom" || spec.Kind == "blackhole" {
		failure(c, 400, "probe_unsupported")
		return
	}

	actor := c.GetInt("user_id")
	ip := c.ClientIP()
	publicOnly := !admin || e.OwnerUserID != nil

	var targetGate *ent.Gate
	if autoLoc {
		targetGate, err = s.pickConcurrencyProbeGate(ctx, e, admin, actor)
		if err != nil {
			var ge *probeGateError
			if errors.As(err, &ge) {
				failure(c, ge.status, ge.code)
				return
			}
			var pinErr *exitPinError
			if errors.As(err, &pinErr) {
				failWithPinError(c, 409, pinErr)
				return
			}
			failInternal(c, 503, "probe_gate_unavailable", err)
			return
		}
		if targetGate == nil {
			centerLoc = true
		}
	}

	if centerLoc {
		if spec.Kind == "node" {
			failDetail(c, 400, "probe_unsupported", "VPS 中转出口只能从入口 VPS 发起压测", nil)
			return
		}
		if policyErr := checkExitPinPolicy(e, 0); policyErr != nil {
			failWithPinError(c, 409, policyErr)
			return
		}
		if !s.externalProbeSupportedFn()() {
			failure(c, 503, "probe_unavailable")
			return
		}
	} else if targetGate == nil {
		if !admin {
			if err = s.userMayProbeGate(ctx, actor, req.GateID); err != nil {
				failErr(c, 403, err)
				return
			}
		}
		g, gerr := s.Store.Ent.Gate.Get(ctx, req.GateID)
		if gerr != nil || g.Status != gate.StatusActive {
			failure(c, 404, "gate_not_found")
			return
		}
		if !gateOnline(g) {
			failure(c, 422, "probe_gate_unavailable")
			return
		}
		if policyErr := checkExitPinPolicy(e, g.ID); policyErr != nil {
			failWithPinError(c, 409, policyErr)
			return
		}
		supported, capErr := s.gateSupportsTask(ctx, g, contracts.TaskConcurrencyProbe)
		if capErr != nil {
			failInternal(c, 503, "capabilities_unavailable", capErr)
			return
		}
		if !supported {
			failure(c, 409, "agent_upgrade_required")
			return
		}
		targetGate = g
	}

	origin := s.centerOrigin(ctx)
	if !strings.HasPrefix(origin, "https://") {
		failDetail(c, 422, "probe_unavailable", "中心尚未记录 HTTPS 公共地址，无法执行并发压测", nil)
		return
	}

	releaseQuota, ok := s.acquireUserProbeQuota(actor, admin)
	if !ok {
		failDetail(c, 429, "probe_quota_exceeded", "已有正在运行的并发压测或批量任务，请稍候", nil)
		return
	}

	ht, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	if ht.ID == "" {
		ht = newHTTPTrace(c.GetString("request_id"))
	}
	reqID := c.GetString("request_id")
	jobID := "exit-conc:" + itoa(e.ID) + ":" + randomHex(6)

	j := s.jobs.StartWith(jobSpec{
		ID:        jobID,
		Kind:      "action",
		Title:     "并发压测代理「" + firstNonEmpty(e.Remark, e.Address, "#"+itoa(e.ID)) + "」",
		Owner:     actor,
		Trace:     ht.ID,
		CancelMsg: "并发压测已取消",
	}, func(runCtx context.Context, job JobRun) (map[string]any, error) {
		defer releaseQuota()
		runCtx = context.WithValue(withTrace(runCtx, reqID), httpTraceKey{}, ht)
		runCtx = context.WithValue(runCtx, jobCtxKey{}, &job)

		job.StepFor("正在排队获取并发压测资源", 2*time.Minute)
		select {
		case s.concurrencyProbeSlots() <- struct{}{}:
			defer func() { <-s.concurrencyProbeSlots() }()
		case <-runCtx.Done():
			return nil, runCtx.Err()
		}

		res, runErr := s.executeExitConcurrencyProbe(runCtx, e, spec, targetGate, origin, publicOnly, admin, actor, params, job, ht.ID, jobID)
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(runCtx), 3*time.Second)
		defer cancel()

		res.At = time.Now().UTC()
		res.TraceID = ht.ID
		res.JobID = jobID
		if runCtx.Err() != nil {
			res.Status = "unknown"
			res.Why = "并发压测已取消"
		} else if runErr != nil && res.Status == "unknown" && res.Why == "" {
			res.Why = safeCheckOutput(runErr.Error())
		}
		if runCtx.Err() == nil && res.Status != "unknown" {
			s.saveConcurrencySnapshot(cleanup, "exit", e.ID, res)
		}
		_, _ = s.Store.Ent.Audit.Create().
			SetActor(actor).
			SetAction("exit.concurrency_probe").
			SetTarget(exitOwner(e.ID)).
			SetResult(res.Status).
			SetIP(ip).
			SetDetail(map[string]any{"trace_id": ht.ID, "job_id": jobID, "mode": params.Mode, "levels": params.Levels, "location": res.Location, "gate_id": res.ExecutionGateID}).
			Save(cleanup)

		body := map[string]any{"result": res}
		job.SetOutput(body)
		if runCtx.Err() != nil {
			return map[string]any{"status": 200, "body": body}, runCtx.Err()
		}
		if runErr != nil && res.Status == "unknown" {
			return map[string]any{"status": 200, "body": body}, runErr
		}
		return map[string]any{"status": 200, "body": body}, nil
	})
	c.JSON(202, gin.H{"job": j})
}

func (s *Server) executeExitConcurrencyProbe(
	ctx context.Context,
	e *ent.Exit,
	spec ExitSpec,
	targetGate *ent.Gate,
	origin string,
	publicOnly, admin bool,
	actor int,
	params parsedConcurrencyParams,
	job JobRun,
	traceID, jobID string,
) (contracts.ConcurrencyProbeResult, error) {
	out := contracts.ConcurrencyProbeResult{
		Status:          "unknown",
		Mode:            params.Mode,
		PayloadBytes:    params.PayloadBytes,
		Location:        "center",
		At:              time.Now().UTC(),
		TraceID:         traceID,
		JobID:           jobID,
		Stage:           params.Plan.Stage,
		ByteBudgetLimit: params.Plan.ByteBudget,
		Stages:          []contracts.ConcurrencyStageResult{},
	}
	if targetGate != nil {
		out.Location = "gate"
		out.ExecutionGateID = targetGate.ID
	}

	probeTarget := strings.TrimRight(origin, "/") + "/api/v1/probe/concurrency"
	maxHits := params.TotalRequests
	if maxHits < 1 {
		// 仅吞吐段无并发阶梯，但 ConcurrencyProbeTask.Validate 仍要求合法 Credentials；按 1 次最小配额签发。
		maxHits = 1
	}
	token, revokeGrant, err := s.issueConcurrencyGrant(ctx, maxHits)
	if err != nil {
		return out, err
	}
	defer revokeGrant()

	cc := chainCtx{admin: admin, gate: targetGate, exitID: e.ID}
	if e.OwnerUserID != nil {
		cc.userID = *e.OwnerUserID
	} else if !admin {
		cc.userID = actor
	}

	if targetGate == nil {
		probeCtx, stopProbe, policyErr := beginCenterExitProbe(ctx, s.Store.Lock, s.Store.Ent, e.ID, s.exitCenterProbeTTLDuration())
		if policyErr != nil {
			return out, policyErr
		}
		defer stopProbe()

		ex, err := s.resolveExitSpec(probeCtx, 0, spec, publicOnly, cc)
		if err != nil {
			return out, err
		}
		if len(ex.Links) == 0 || ex.Links[0] == "" {
			return out, errors.New("出口缺少可实测的客户端配置")
		}
		clientOutboundMap, err := clientOutbound(ex.Links[0])
		if err != nil {
			return out, err
		}
		clientOutboundMap["name"] = "exit-1"
		client := contracts.NodeTestClient{Proxies: []map[string]any{clientOutboundMap}, Target: "exit-1"}
		bin, _, driver, err := s.deployedProbeBinaryFn()(s, probeCtx, "mihomo")
		if err != nil {
			return out, err
		}

		stagesLive := make([]contracts.ConcurrencyStageResult, 0, len(params.Levels))
		job.StepFor(fmt.Sprintf("正在控制中心执行并发压测（共 %d 级）", len(params.Levels)), 2*time.Minute)
		res, runErr := s.runConcurrencyProbeFn()(probeCtx, nodeprobe.ConcurrencyOptions{
			Binary:        bin,
			Run:           driver.Run,
			Check:         driver.Check,
			Client:        client,
			Target:        probeTarget,
			Token:         token,
			Traceparent:   traceID,
			Engine:        "mihomo",
			PublicOnly:    publicOnly,
			Mode:          params.Mode,
			Levels:        params.Levels,
			Rounds:        params.Rounds,
			PayloadBytes:  params.PayloadBytes,
			StopOnDegrade: params.StopOnDegrade,
			MaxDuration:   time.Duration(contracts.DefaultConcurrencyDuration) * time.Second,
			Plan:          params.Plan,
			OnStageDone: func(stage contracts.ConcurrencyStageResult, idx, total int) {
				stagesLive = append(stagesLive, stage)
				job.SetOutput(map[string]any{
					"result": contracts.ConcurrencyProbeResult{
						Status:          "running",
						Mode:            params.Mode,
						PayloadBytes:    params.PayloadBytes,
						Location:        "center",
						Stage:           params.Plan.Stage,
						ByteBudgetLimit: params.Plan.ByteBudget,
						Stages:          append([]contracts.ConcurrencyStageResult(nil), stagesLive...),
						At:              time.Now().UTC(),
						TraceID:         traceID,
						JobID:           jobID,
					},
				})
				job.StepFor(fmt.Sprintf("已完成并发 %d 级（%d/%d）", stage.Concurrency, idx+1, total), 2*time.Minute)
			},
		})
		res.Location = "center"
		if res.Stage == "" {
			res.Stage = params.Plan.Stage
		}
		applyCenterBottleneck(&res, s.centerDownloadMbps(probeCtx))
		return res, runErr
	}

	// Gate 远程执行分支
	if err := checkExitPinPolicy(e, targetGate.ID); err != nil {
		return out, err
	}
	ex, err := s.resolveExitSpec(ctx, 0, spec, publicOnly, cc)
	if err != nil {
		return out, err
	}
	var nativeOB *contracts.Outbound
	var client contracts.NodeTestClient
	kernelNeed := "mihomo"

	if ex.TestNodeID != 0 {
		// UoT 中转出口：通过 sing-box 桥接配置与目标 Gate 建立原生 SS2022 UoT。
		kernelNeed = "sing-box"
		targetNode, err := s.Store.Ent.Node.Get(ctx, ex.TestNodeID)
		if err != nil || !targetNode.Enabled {
			return out, errors.New("出口节点不可用")
		}
		targetHostGate, err := s.Store.Ent.Gate.Get(ctx, targetNode.GateID)
		if err != nil || targetHostGate.Status != gate.StatusActive || targetHostGate.PublicHost == "" {
			return out, errors.New("出口 VPS 不可用")
		}
		// 优先复用已就绪正式 UoT，缺失则阻断提示
		ob, uotErr := s.uotOutboundForEntry(ctx, e, targetGate.ID)
		if uotErr != nil {
			return out, uotErr
		}
		nativeOB = &ob
	} else {
		if len(ex.Links) == 0 || ex.Links[0] == "" {
			return out, errors.New("出口缺少可实测的客户端配置")
		}
		clientOutboundMap, err := clientOutbound(ex.Links[0])
		if err != nil {
			return out, err
		}
		clientOutboundMap["name"] = "exit-1"
		client = contracts.NodeTestClient{Proxies: []map[string]any{clientOutboundMap}, Target: "exit-1"}
	}

	kernels, drivers, err := s.gateKernels(ctx, targetGate, map[string]bool{kernelNeed: true})
	if err != nil {
		return out, err
	}
	taskReq := contracts.ConcurrencyProbeTask{
		Client:          client,
		Native:          nativeOB,
		PublicOnly:      publicOnly,
		Credentials:     contracts.FetchSecrets{URL: probeTarget, Authorization: "Bearer " + token},
		Levels:          params.Levels,
		Rounds:          params.Rounds,
		PayloadBytes:    params.PayloadBytes,
		StopOnDegrade:   params.StopOnDegrade,
		MaxDurationSec:  contracts.DefaultConcurrencyDuration,
		Kernels:         kernels,
		Drivers:         drivers,
		Stage:           params.Plan.Stage,
		ThroughputBytes: params.Plan.ThroughputBytes,
		ThroughputConns: params.Plan.ThroughputConns,
		ByteBudget:      params.Plan.ByteBudget,
		CDNTargets:      append([]string(nil), params.Plan.CDNTargets...),
	}
	job.StepFor("正在 "+targetGate.Name+" 上执行并发压测", 3*time.Minute)
	raw, _, err := s.dispatchWorkerTask(ctx, contracts.TaskConcurrencyProbe, taskReq, contracts.TaskRequirements{TargetGateID: targetGate.ID}, []int{targetGate.ID})
	if err != nil {
		return out, err
	}
	var res contracts.ConcurrencyProbeResult
	if err := contracts.DecodeStrict(raw, &res, 256<<10); err != nil {
		return out, err
	}
	if err := res.Validate(); err != nil {
		return out, err
	}
	res.Location = "gate"
	res.ExecutionGateID = targetGate.ID
	if colocated(targetGate) {
		applyCenterBottleneck(&res, s.centerDownloadMbps(ctx))
	}
	return res, nil
}

func (s *Server) startNodeConcurrencyProbe(c *gin.Context, admin bool) {
	var n *ent.Node
	var ok bool
	actor := c.GetInt("user_id")
	if admin {
		n, ok = s.nodeParam(c)
		if !ok {
			return
		}
	} else {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil || id <= 0 {
			failure(c, 400, "invalid_id")
			return
		}
		var accessErr error
		n, accessErr = userNodeAccess(c.Request.Context(), s.Store.Ent, actor, id)
		if accessErr != nil {
			failure(c, 403, "node_forbidden")
			return
		}
	}
	if !n.Enabled {
		failDetail(c, 422, "node_test_failed", "节点已停用", nil)
		return
	}
	if isRelayNode(n) {
		failDetail(c, 400, "relay_node_no_public_probe", "中转节点没有公网客户端入口，请通过落地代理并发压测验证链路", nil)
		return
	}

	var req concurrencyProbeRequest
	if !bind(c, &req) {
		return
	}
	params, err := parseConcurrencyParams(req, admin)
	if err != nil {
		failDetail(c, 400, "invalid_concurrency_params", "并发测试参数无效或超出权限上限", nil)
		return
	}

	ctx := c.Request.Context()
	if !admin {
		if req.GateID != 0 || strings.TrimSpace(req.CandidateCode) != "" {
			failure(c, 403, "node_forbidden")
			return
		}
	} else {
		if req.GateID < 0 {
			failure(c, 400, "invalid_gate_id")
			return
		}
	}

	hostGate, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
	if err != nil {
		failure(c, 404, "gate_not_found")
		return
	}
	candCode := strings.ToLower(strings.TrimSpace(req.CandidateCode))
	if req.GateID == 0 && candCode == "" && colocated(hostGate) {
		failDetail(c, 422, "node_colocated_probe_unsupported", "中心与这台 VPS 在同一台机器上，无法验证外部并发连接", nil)
		return
	}

	var targetGate *ent.Gate
	if req.GateID > 0 {
		g, gerr := s.Store.Ent.Gate.Get(ctx, req.GateID)
		if gerr != nil || g.Status != gate.StatusActive {
			failure(c, 404, "gate_not_found")
			return
		}
		if !gateOnline(g) {
			failure(c, 422, "probe_gate_unavailable")
			return
		}
		supported, capErr := s.gateSupportsTask(ctx, g, contracts.TaskConcurrencyProbe)
		if capErr != nil {
			failInternal(c, 503, "capabilities_unavailable", capErr)
			return
		}
		if !supported {
			failure(c, 409, "agent_upgrade_required")
			return
		}
		targetGate = g
	} else if !s.externalProbeSupportedFn()() {
		failure(c, 503, "probe_unavailable")
		return
	}

	origin := s.centerOrigin(ctx)
	if !strings.HasPrefix(origin, "https://") {
		failDetail(c, 422, "probe_unavailable", "中心尚未记录 HTTPS 公共地址，无法执行并发压测", nil)
		return
	}

	releaseQuota, ok := s.acquireUserProbeQuota(actor, admin)
	if !ok {
		failDetail(c, 429, "probe_quota_exceeded", "已有正在运行的并发压测或批量任务，请稍候", nil)
		return
	}

	ip := c.ClientIP()
	ht, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	if ht.ID == "" {
		ht = newHTTPTrace(c.GetString("request_id"))
	}
	reqID := c.GetString("request_id")
	jobID := "node-conc:" + itoa(n.ID) + ":" + randomHex(6)

	titleNodeName := n.Name
	if !admin {
		reader := s.liveNodeViewReader(ctx)
		ex, _ := reader.exit(n.ExitID)
		titleNodeName = reader.memberNodeName(n, hostGate, ex)
	}
	j := s.jobs.StartWith(jobSpec{
		ID:        jobID,
		Kind:      "action",
		Title:     "并发压测节点「" + titleNodeName + "」",
		Owner:     actor,
		Trace:     ht.ID,
		CancelMsg: "并发压测已取消",
	}, func(runCtx context.Context, job JobRun) (map[string]any, error) {
		defer releaseQuota()
		runCtx = context.WithValue(withTrace(runCtx, reqID), httpTraceKey{}, ht)
		runCtx = context.WithValue(runCtx, jobCtxKey{}, &job)

		job.StepFor("正在排队获取并发压测资源", 2*time.Minute)
		select {
		case s.concurrencyProbeSlots() <- struct{}{}:
			defer func() { <-s.concurrencyProbeSlots() }()
		case <-runCtx.Done():
			return nil, runCtx.Err()
		}

		res, runErr := s.executeNodeConcurrencyProbe(runCtx, n, hostGate, targetGate, candCode, origin, admin, params, job, ht.ID, jobID)
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(runCtx), 3*time.Second)
		defer cancel()

		res.At = time.Now().UTC()
		res.TraceID = ht.ID
		res.JobID = jobID
		if runCtx.Err() != nil {
			res.Status = "unknown"
			res.Why = "并发压测已取消"
		} else if runErr != nil && res.Status == "unknown" && res.Why == "" {
			res.Why = safeCheckOutput(runErr.Error())
		}
		if runCtx.Err() == nil && res.Status != "unknown" {
			s.saveConcurrencySnapshot(cleanup, "node", n.ID, res)
		}
		if !admin {
			stripNodeConcurrencyAdminFields(&res)
		}

		_, _ = s.Store.Ent.Audit.Create().
			SetActor(actor).
			SetAction("node.concurrency_probe").
			SetTarget("node:" + itoa(n.ID)).
			SetResult(res.Status).
			SetIP(ip).
			SetDetail(map[string]any{"trace_id": ht.ID, "job_id": jobID, "mode": params.Mode, "levels": params.Levels, "location": res.Location, "gate_id": res.ExecutionGateID}).
			Save(cleanup)

		body := map[string]any{"result": res}
		job.SetOutput(body)
		if runCtx.Err() != nil {
			return map[string]any{"status": 200, "body": body}, runCtx.Err()
		}
		if runErr != nil && res.Status == "unknown" {
			return map[string]any{"status": 200, "body": body}, runErr
		}
		return map[string]any{"status": 200, "body": body}, nil
	})
	c.JSON(202, gin.H{"job": j})
}

func (s *Server) executeNodeConcurrencyProbe(
	ctx context.Context,
	n *ent.Node,
	hostGate, targetGate *ent.Gate,
	candCode, origin string,
	admin bool,
	params parsedConcurrencyParams,
	job JobRun,
	traceID, jobID string,
) (contracts.ConcurrencyProbeResult, error) {
	out := contracts.ConcurrencyProbeResult{
		Status:          "unknown",
		Mode:            params.Mode,
		PayloadBytes:    params.PayloadBytes,
		Location:        "center",
		At:              time.Now().UTC(),
		TraceID:         traceID,
		JobID:           jobID,
		Stage:           params.Plan.Stage,
		ByteBudgetLimit: params.Plan.ByteBudget,
		Stages:          []contracts.ConcurrencyStageResult{},
	}
	if targetGate != nil {
		out.Location = "gate"
		out.ExecutionGateID = targetGate.ID
	}

	prep, err := s.prepareNodeProbeClient(ctx, n, hostGate, candCode)
	if err != nil {
		return out, err
	}

	probeTarget := strings.TrimRight(origin, "/") + "/api/v1/probe/concurrency"
	maxHits := params.TotalRequests
	if maxHits < 1 {
		maxHits = 1
	}
	token, revokeGrant, err := s.issueConcurrencyGrant(ctx, maxHits)
	if err != nil {
		return out, err
	}
	defer revokeGrant()

	if targetGate == nil {
		bin, kernelVersion, driver, err := s.deployedProbeBinaryFn()(s, ctx, prep.Client.Kernel())
		if err != nil {
			return out, err
		}
		stagesLive := make([]contracts.ConcurrencyStageResult, 0, len(params.Levels))
		job.StepFor(fmt.Sprintf("正在控制中心执行节点并发压测（共 %d 级）", len(params.Levels)), 2*time.Minute)
		res, runErr := s.runConcurrencyProbeFn()(ctx, nodeprobe.ConcurrencyOptions{
			Binary:        bin,
			KernelVersion: kernelVersion,
			Run:           driver.Run,
			Check:         driver.Check,
			Client:        prep.Client,
			Target:        probeTarget,
			Token:         token,
			Traceparent:   traceID,
			Engine:        prep.Client.Kernel(),
			PublicOnly:    false,
			Mode:          params.Mode,
			Levels:        params.Levels,
			Rounds:        params.Rounds,
			PayloadBytes:  params.PayloadBytes,
			StopOnDegrade: params.StopOnDegrade,
			MaxDuration:   time.Duration(contracts.DefaultConcurrencyDuration) * time.Second,
			Plan:          params.Plan,
			OnStageDone: func(stage contracts.ConcurrencyStageResult, idx, total int) {
				if !admin {
					stage.ExitIPs = nil
				}
				stagesLive = append(stagesLive, stage)
				liveRes := contracts.ConcurrencyProbeResult{
					Status:          "running",
					Mode:            params.Mode,
					PayloadBytes:    params.PayloadBytes,
					Location:        "center",
					Stage:           params.Plan.Stage,
					ByteBudgetLimit: params.Plan.ByteBudget,
					Stages:          append([]contracts.ConcurrencyStageResult(nil), stagesLive...),
					At:              time.Now().UTC(),
					TraceID:         traceID,
					JobID:           jobID,
				}
				job.SetOutput(map[string]any{"result": liveRes})
				job.StepFor(fmt.Sprintf("已完成并发 %d 级（%d/%d）", stage.Concurrency, idx+1, total), 2*time.Minute)
			},
		})
		res.Location = "center"
		if res.Stage == "" {
			res.Stage = params.Plan.Stage
		}
		applyCenterBottleneck(&res, s.centerDownloadMbps(ctx))
		if !admin {
			stripNodeConcurrencyAdminFields(&res)
		}
		return res, runErr
	}

	kernels, drivers, err := s.gateKernels(ctx, targetGate, map[string]bool{prep.Client.Kernel(): true})
	if err != nil {
		return out, err
	}
	taskReq := contracts.ConcurrencyProbeTask{
		Client:          prep.Client,
		PublicOnly:      false,
		Credentials:     contracts.FetchSecrets{URL: probeTarget, Authorization: "Bearer " + token},
		Levels:          params.Levels,
		Rounds:          params.Rounds,
		PayloadBytes:    params.PayloadBytes,
		StopOnDegrade:   params.StopOnDegrade,
		MaxDurationSec:  contracts.DefaultConcurrencyDuration,
		Kernels:         kernels,
		Drivers:         drivers,
		Stage:           params.Plan.Stage,
		ThroughputBytes: params.Plan.ThroughputBytes,
		ThroughputConns: params.Plan.ThroughputConns,
		ByteBudget:      params.Plan.ByteBudget,
		CDNTargets:      append([]string(nil), params.Plan.CDNTargets...),
	}
	job.StepFor("正在 "+targetGate.Name+" 上执行节点并发压测", 3*time.Minute)
	raw, _, err := s.dispatchWorkerTask(ctx, contracts.TaskConcurrencyProbe, taskReq, contracts.TaskRequirements{TargetGateID: targetGate.ID}, []int{targetGate.ID})
	if err != nil {
		return out, err
	}
	var res contracts.ConcurrencyProbeResult
	if err := contracts.DecodeStrict(raw, &res, 256<<10); err != nil {
		return out, err
	}
	if err := res.Validate(); err != nil {
		return out, err
	}
	res.Location = "gate"
	res.ExecutionGateID = targetGate.ID
	if colocated(targetGate) {
		applyCenterBottleneck(&res, s.centerDownloadMbps(ctx))
	}
	return res, nil
}

type batchExitProbeReq struct {
	ExitIDs     []int  `json:"exit_ids"`
	Location    string `json:"location"` // auto | center | gate
	GateID      int    `json:"gate_id"`
	Concurrency int    `json:"concurrency"`
}

type batchExitProbeItem struct {
	ExitID    int    `json:"exit_id"`
	Name      string `json:"name"`
	Status    string `json:"status"` // pending | running | passed | failed | skipped | unknown
	Location  string `json:"location,omitempty"`
	GateID    int    `json:"gate_id,omitempty"`
	GateName  string `json:"gate_name,omitempty"`
	LatencyMS *int64 `json:"latency_ms,omitempty"`
	RateBps   *int64 `json:"rate_bps,omitempty"`
	ExitIP    string `json:"exit_ip,omitempty"`
	Why       string `json:"why,omitempty"`
}

func (s *Server) startBatchExitProbe(c *gin.Context, admin bool) {
	var req batchExitProbeReq
	if c.Request.ContentLength != 0 && !bind(c, &req) {
		return
	}
	maxConc := 3
	if admin {
		maxConc = 6
	}
	conc := req.Concurrency
	if conc == 0 {
		conc = 2
		if admin {
			conc = 3
		}
	}
	if conc < 1 || conc > maxConc {
		failDetail(c, 400, "invalid_concurrency_params", "批量巡检并发数超出允许范围", nil)
		return
	}

	loc := strings.TrimSpace(req.Location)
	if loc == "" {
		if req.GateID > 0 {
			loc = "gate"
		} else {
			loc = "auto"
		}
	}
	if (loc != "auto" && loc != "center" && loc != "gate") || (loc == "gate" && req.GateID <= 0) || (loc != "gate" && req.GateID > 0) {
		failure(c, 400, "invalid_probe_location")
		return
	}

	ctx := c.Request.Context()
	actor := c.GetInt("user_id")
	var fixedGate *ent.Gate
	if loc == "gate" {
		if !admin {
			if err := s.userMayProbeGate(ctx, actor, req.GateID); err != nil {
				failErr(c, 403, err)
				return
			}
		}
		g, gerr := s.Store.Ent.Gate.Get(ctx, req.GateID)
		if gerr != nil || g.Status != gate.StatusActive {
			failure(c, 404, "gate_not_found")
			return
		}
		if !gateOnline(g) {
			failure(c, 422, "probe_gate_unavailable")
			return
		}
		fixedGate = g
	}

	q := s.Store.Ent.Exit.Query().Order(ent.Asc(entexit.FieldID))
	if !admin {
		q = q.Where(entexit.OwnerUserIDEQ(actor))
	}
	if len(req.ExitIDs) > 0 {
		q = q.Where(entexit.IDIn(dedupeSortedInts(req.ExitIDs)...))
	}
	rows, err := q.All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if len(req.ExitIDs) > 0 {
		wantIDs := dedupeSortedInts(req.ExitIDs)
		if len(rows) != len(wantIDs) {
			failure(c, 404, "exit_not_found")
			return
		}
	}
	var targets []*ent.Exit
	for _, e := range rows {
		if e.Kind == entexit.KindFreedom || e.Kind == entexit.KindBlackhole {
			continue
		}
		if !admin && e.Kind == entexit.KindNode {
			continue
		}
		if admin && e.Kind == entexit.KindNode && len(req.ExitIDs) == 0 {
			// 自动过滤无 VPS 绑定意义的纯系统记录以外的节点出口保留
		}
		targets = append(targets, e)
	}
	if len(targets) == 0 {
		failDetail(c, 422, "no_probeable_targets", "没有可批量巡检的落地代理", nil)
		return
	}

	releaseQuota, ok := s.acquireUserProbeQuota(actor, admin)
	if !ok {
		failDetail(c, 429, "probe_quota_exceeded", "已有正在运行的并发压测或批量任务，请稍候", nil)
		return
	}

	ht, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	if ht.ID == "" {
		ht = newHTTPTrace(c.GetString("request_id"))
	}
	reqID := c.GetString("request_id")
	ip := c.ClientIP()
	jobID := "exit-batch:" + itoa(actor) + ":" + randomHex(6)

	gatesList, _ := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).All(ctx)
	gateByID := make(map[int]*ent.Gate, len(gatesList))
	for _, g := range gatesList {
		gateByID[g.ID] = g
	}

	j := s.jobs.StartWith(jobSpec{
		ID:        jobID,
		Kind:      "action",
		Title:     fmt.Sprintf("批量并发实测 %d 条落地代理", len(targets)),
		Owner:     actor,
		Trace:     ht.ID,
		CancelMsg: "批量巡检已取消",
	}, func(runCtx context.Context, job JobRun) (map[string]any, error) {
		defer releaseQuota()
		runCtx = context.WithValue(withTrace(runCtx, reqID), httpTraceKey{}, ht)
		runCtx = context.WithValue(runCtx, jobCtxKey{}, &job)

		items := make([]batchExitProbeItem, len(targets))
		for i, e := range targets {
			items[i] = batchExitProbeItem{
				ExitID: e.ID,
				Name:   firstNonEmpty(e.Remark, e.Address, "#"+itoa(e.ID)),
				Status: "pending",
			}
		}

		var mu sync.Mutex
		publish := func(done, passed, failed, skipped int) {
			snapshot := make([]batchExitProbeItem, len(items))
			copy(snapshot, items)
			job.SetOutput(map[string]any{
				"total":   len(items),
				"done":    done,
				"passed":  passed,
				"failed":  failed,
				"skipped": skipped,
				"items":   snapshot,
			})
		}

		doneCount, passedCount, failedCount, skippedCount := 0, 0, 0, 0
		publish(0, 0, 0, 0)
		job.StepFor(fmt.Sprintf("正在并发巡检 %d 条代理（并发 %d）", len(targets), conc), 5*time.Minute)

		sem := make(chan struct{}, conc)
		var wg sync.WaitGroup
		for idx, e := range targets {
			if runCtx.Err() != nil {
				break
			}
			wg.Add(1)
			// 归属：单次批量代理巡检任务（jobManager）；退出前由 wg.Wait() 回收。
			go func(i int, ex *ent.Exit) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-runCtx.Done():
					return
				}

				mu.Lock()
				items[i].Status = "running"
				mu.Unlock()

				resItem := s.runOneBatchExitProbe(runCtx, ex, loc, fixedGate, gateByID, admin, actor)
				mu.Lock()
				items[i].Status = resItem.Status
				items[i].Location = resItem.Location
				items[i].GateID = resItem.GateID
				items[i].GateName = resItem.GateName
				items[i].LatencyMS = resItem.LatencyMS
				items[i].RateBps = resItem.RateBps
				items[i].ExitIP = resItem.ExitIP
				items[i].Why = resItem.Why
				doneCount++
				switch resItem.Status {
				case "passed":
					passedCount++
				case "skipped":
					skippedCount++
				default:
					failedCount++
				}
				d, p, f, sk := doneCount, passedCount, failedCount, skippedCount
				publish(d, p, f, sk)
				mu.Unlock()
			}(idx, e)
		}
		wg.Wait()

		cleanup, cancel := context.WithTimeout(context.WithoutCancel(runCtx), 3*time.Second)
		defer cancel()
		_, _ = s.Store.Ent.Audit.Create().
			SetActor(actor).
			SetAction("exit.batch_probe").
			SetTarget("exit:batch").
			SetResult(ternaryStr(runCtx.Err() == nil, "ok", "cancelled")).
			SetIP(ip).
			SetDetail(map[string]any{"trace_id": ht.ID, "job_id": jobID, "total": len(items), "passed": passedCount, "failed": failedCount, "skipped": skippedCount}).
			Save(cleanup)

		body := map[string]any{
			"total":   len(items),
			"done":    doneCount,
			"passed":  passedCount,
			"failed":  failedCount,
			"skipped": skippedCount,
			"items":   items,
		}
		if runCtx.Err() != nil {
			return map[string]any{"status": 200, "body": body}, runCtx.Err()
		}
		return map[string]any{"status": 200, "body": body}, nil
	})
	c.JSON(202, gin.H{"job": j})
}

func (s *Server) runOneBatchExitProbe(
	ctx context.Context,
	e *ent.Exit,
	loc string,
	fixedGate *ent.Gate,
	gateByID map[int]*ent.Gate,
	admin bool,
	actor int,
) batchExitProbeItem {
	item := batchExitProbeItem{
		ExitID: e.ID,
		Name:   firstNonEmpty(e.Remark, e.Address, "#"+itoa(e.ID)),
	}
	if e.PinMode == entexit.PinModePendingRebind {
		item.Status = "skipped"
		item.Why = "已锁定单源入口待重绑，跳过发包"
		return item
	}

	var runGate *ent.Gate
	switch loc {
	case "center":
		if e.PinMode == entexit.PinModePinned {
			item.Status = "skipped"
			item.Why = "已锁定单源入口，禁止经控制中心发包"
			return item
		}
		if e.Kind == entexit.KindNode {
			item.Status = "skipped"
			item.Why = "VPS 中转出口需由入口 VPS 实测"
			return item
		}
	case "gate":
		if policyErr := checkExitPinPolicy(e, fixedGate.ID); policyErr != nil {
			item.Status = "skipped"
			item.Why = "已锁定单源入口，当前所选 VPS 不匹配"
			return item
		}
		runGate = fixedGate
	default: // auto
		if e.PinMode == entexit.PinModePinned {
			if e.PinnedGateID == nil || *e.PinnedGateID <= 0 {
				item.Status = "skipped"
				item.Why = "单源入口绑定无效"
				return item
			}
			g := gateByID[*e.PinnedGateID]
			if g == nil || !gateOnline(g) {
				item.Status = "skipped"
				item.Why = "已锁定的单源入口 VPS 离线"
				return item
			}
			if !admin {
				if err := s.userMayProbeGate(ctx, actor, g.ID); err != nil {
					item.Status = "skipped"
					item.Why = "无权在该单源入口 VPS 发起实测"
					return item
				}
			}
			runGate = g
		} else if e.Kind == entexit.KindNode {
			gates, _ := s.referencingGates(ctx, e.ID)
			for _, gid := range gates {
				if g := gateByID[gid]; g != nil && gateOnline(g) {
					runGate = g
					break
				}
			}
			if runGate == nil {
				item.Status = "skipped"
				item.Why = "没有在线的入口 VPS 可测此中转出口"
				return item
			}
		}
	}

	spec, err := s.exitSpec(e)
	if err != nil {
		item.Status = "failed"
		item.Why = "读取代理配置失败"
		return item
	}

	var p *exitProbe
	location := "center"
	gid := 0
	if runGate == nil {
		probeCtx, stopProbe, policyErr := beginCenterExitProbe(ctx, s.Store.Lock, s.Store.Ent, e.ID, s.exitCenterProbeTTLDuration())
		if policyErr != nil {
			item.Status = "skipped"
			item.Why = safeCheckOutput(policyErr.Error())
			return item
		}
		p, err = s.probeExitFromCenter(probeCtx, spec, e.OwnerUserID != nil)
		stopProbe()
	} else {
		location = "gate"
		gid = runGate.ID
		if admin {
			item.GateID = runGate.ID
			item.GateName = runGate.Name
		}
		p, err = s.verifyExitOnGate(ctx, runGate, e.ID, e.OwnerUserID, spec, admin, true, "")
	}
	item.Location = location
	if err != nil {
		item.Status = "failed"
		item.Why = safeCheckOutput(err.Error())
		return item
	}
	if p == nil || !p.OK {
		item.Status = "failed"
		if p != nil {
			item.Why = safeCheckOutput(p.Error)
		}
		return item
	}
	item.Status = "passed"
	lat := p.LatencyMS
	item.LatencyMS = &lat
	item.RateBps = p.RateBps
	item.ExitIP = p.ExitIP

	saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	_ = s.saveLocatedProbe(saveCtx, exitOwner(e.ID), location, gid, p)
	s.noteProbeResult(saveCtx, p)
	s.notifyConsole("exits", itoa(e.ID))
	cancelSave()
	return item
}

type batchNodeProbeReq struct {
	NodeIDs     []int `json:"node_ids"`
	GateID      int   `json:"gate_id"`
	Concurrency int   `json:"concurrency"`
}

type batchNodeProbeItem struct {
	NodeID    int      `json:"node_id"`
	Name      string   `json:"name"`
	Status    string   `json:"status"` // pending | running | passed | failed | skipped | unknown
	Location  string   `json:"location,omitempty"`
	GateID    int      `json:"gate_id,omitempty"`
	GateName  string   `json:"gate_name,omitempty"`
	TCPStatus string   `json:"tcp_status,omitempty"`
	UDPStatus string   `json:"udp_status,omitempty"`
	LatencyMS *int64   `json:"latency_ms,omitempty"`
	ProbeBps  *float64 `json:"probe_bps,omitempty"`
	Why       string   `json:"why,omitempty"`
}

func (s *Server) startBatchNodeProbe(c *gin.Context, admin bool) {
	var req batchNodeProbeReq
	if c.Request.ContentLength != 0 && !bind(c, &req) {
		return
	}
	maxConc := 2
	if admin {
		maxConc = 4
	}
	conc := req.Concurrency
	if conc == 0 {
		conc = 2
	}
	if conc < 1 || conc > maxConc {
		failDetail(c, 400, "invalid_concurrency_params", "批量巡检并发数超出允许范围", nil)
		return
	}

	ctx := c.Request.Context()
	actor := c.GetInt("user_id")
	if !admin && req.GateID != 0 {
		failure(c, 403, "node_forbidden")
		return
	}
	if req.GateID < 0 {
		failure(c, 400, "invalid_gate_id")
		return
	}

	var executorGate *ent.Gate
	if req.GateID > 0 {
		g, gerr := s.Store.Ent.Gate.Get(ctx, req.GateID)
		if gerr != nil || g.Status != gate.StatusActive {
			failure(c, 404, "gate_not_found")
			return
		}
		if !gateOnline(g) {
			failure(c, 422, "probe_gate_unavailable")
			return
		}
		executorGate = g
	}

	var targets []*ent.Node
	wantIDs := dedupeSortedInts(req.NodeIDs)
	if admin {
		q := s.Store.Ent.Node.Query().Where(node.EnabledEQ(true), node.RoleNEQ(node.RoleRelay)).Order(ent.Asc(node.FieldID))
		if len(wantIDs) > 0 {
			q = q.Where(node.IDIn(wantIDs...))
		}
		rows, err := q.All(ctx)
		if err != nil {
			failInternal(c, 503, "query_failed", err)
			return
		}
		if len(wantIDs) > 0 && len(rows) != len(wantIDs) {
			failure(c, 404, "node_not_found")
			return
		}
		targets = rows
	} else {
		u, err := s.Store.Ent.User.Get(ctx, actor)
		if err != nil {
			failure(c, 403, "node_forbidden")
			return
		}
		if len(wantIDs) > 0 {
			for _, nid := range wantIDs {
				n, accessErr := userNodeAccess(ctx, s.Store.Ent, actor, nid)
				if accessErr != nil {
					failure(c, 403, "node_forbidden")
					return
				}
				if isRelayNode(n) {
					continue
				}
				targets = append(targets, n)
			}
		} else {
			allowed, err := s.userNodeIDs(ctx, u)
			if err != nil {
				failInternal(c, 503, "query_failed", err)
				return
			}
			for _, n := range allowed {
				if n.Enabled && !isRelayNode(n) && userCanAccessNode(u, n) {
					targets = append(targets, n)
				}
			}
		}
	}
	if len(targets) == 0 {
		failDetail(c, 422, "no_probeable_targets", "没有可批量巡检的节点", nil)
		return
	}

	origin := s.centerOrigin(ctx)
	if !strings.HasPrefix(origin, "https://") {
		failDetail(c, 422, "probe_unavailable", "中心尚未记录 HTTPS 公共地址，无法执行节点批量巡检", nil)
		return
	}

	releaseQuota, ok := s.acquireUserProbeQuota(actor, admin)
	if !ok {
		failDetail(c, 429, "probe_quota_exceeded", "已有正在运行的并发压测或批量任务，请稍候", nil)
		return
	}

	gatesList, _ := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).All(ctx)
	gateByID := make(map[int]*ent.Gate, len(gatesList))
	for _, g := range gatesList {
		gateByID[g.ID] = g
	}

	ip := c.ClientIP()
	ht, _ := ctx.Value(httpTraceKey{}).(httpTrace)
	if ht.ID == "" {
		ht = newHTTPTrace(c.GetString("request_id"))
	}
	reqID := c.GetString("request_id")
	jobID := "node-batch:" + itoa(actor) + ":" + randomHex(6)

	j := s.jobs.StartWith(jobSpec{
		ID:        jobID,
		Kind:      "action",
		Title:     fmt.Sprintf("批量并发实测 %d 个节点", len(targets)),
		Owner:     actor,
		Trace:     ht.ID,
		CancelMsg: "批量节点实测已取消",
	}, func(runCtx context.Context, job JobRun) (map[string]any, error) {
		defer releaseQuota()
		runCtx = context.WithValue(withTrace(runCtx, reqID), httpTraceKey{}, ht)
		runCtx = context.WithValue(runCtx, jobCtxKey{}, &job)

		items := make([]batchNodeProbeItem, len(targets))
		reader := s.liveNodeViewReader(runCtx)
		for i, n := range targets {
			name := n.Name
			if !admin {
				ex, _ := reader.exit(n.ExitID)
				name = reader.memberNodeName(n, gateByID[n.GateID], ex)
			}
			items[i] = batchNodeProbeItem{
				NodeID: n.ID,
				Name:   name,
				Status: "pending",
			}
		}
		var mu sync.Mutex
		publish := func(done, passed, failed, skipped int) {
			snapshot := make([]batchNodeProbeItem, len(items))
			copy(snapshot, items)
			job.SetOutput(map[string]any{
				"total":   len(items),
				"done":    done,
				"passed":  passed,
				"failed":  failed,
				"skipped": skipped,
				"items":   snapshot,
			})
		}
		doneCount, passedCount, failedCount, skippedCount := 0, 0, 0, 0
		publish(0, 0, 0, 0)
		job.StepFor(fmt.Sprintf("正在并发实测 %d 个节点（并发 %d）", len(targets), conc), 5*time.Minute)

		sem := make(chan struct{}, conc)
		var wg sync.WaitGroup
		for idx, nd := range targets {
			if runCtx.Err() != nil {
				break
			}
			wg.Add(1)
			// 归属：单次批量节点实测任务（jobManager）；退出前由 wg.Wait() 回收。
			go func(i int, n *ent.Node) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-runCtx.Done():
					return
				}
				mu.Lock()
				items[i].Status = "running"
				mu.Unlock()

				resItem := s.runOneBatchNodeProbe(runCtx, n, gateByID[n.GateID], executorGate, origin, admin, actor, ht, jobID)
				mu.Lock()
				items[i].Status = resItem.Status
				items[i].Location = resItem.Location
				items[i].GateID = resItem.GateID
				items[i].GateName = resItem.GateName
				items[i].TCPStatus = resItem.TCPStatus
				items[i].UDPStatus = resItem.UDPStatus
				items[i].LatencyMS = resItem.LatencyMS
				items[i].ProbeBps = resItem.ProbeBps
				items[i].Why = resItem.Why
				doneCount++
				switch resItem.Status {
				case "passed":
					passedCount++
				case "skipped":
					skippedCount++
				default:
					failedCount++
				}
				d, p, f, sk := doneCount, passedCount, failedCount, skippedCount
				publish(d, p, f, sk)
				mu.Unlock()
			}(idx, nd)
		}
		wg.Wait()

		cleanup, cancel := context.WithTimeout(context.WithoutCancel(runCtx), 3*time.Second)
		defer cancel()
		_, _ = s.Store.Ent.Audit.Create().
			SetActor(actor).
			SetAction("node.batch_probe").
			SetTarget("node:batch").
			SetResult(ternaryStr(runCtx.Err() == nil, "ok", "cancelled")).
			SetIP(ip).
			SetDetail(map[string]any{"trace_id": ht.ID, "job_id": jobID, "total": len(items), "passed": passedCount, "failed": failedCount, "skipped": skippedCount}).
			Save(cleanup)

		body := map[string]any{
			"total":   len(items),
			"done":    doneCount,
			"passed":  passedCount,
			"failed":  failedCount,
			"skipped": skippedCount,
			"items":   items,
		}
		if runCtx.Err() != nil {
			return map[string]any{"status": 200, "body": body}, runCtx.Err()
		}
		return map[string]any{"status": 200, "body": body}, nil
	})
	c.JSON(202, gin.H{"job": j})
}

func (s *Server) runOneBatchNodeProbe(
	ctx context.Context,
	n *ent.Node,
	hostGate, executorGate *ent.Gate,
	origin string,
	admin bool,
	actor int,
	ht httpTrace,
	jobID string,
) batchNodeProbeItem {
	name := n.Name
	if !admin {
		reader := s.liveNodeViewReader(ctx)
		ex, _ := reader.exit(n.ExitID)
		name = reader.memberNodeName(n, hostGate, ex)
	}
	item := batchNodeProbeItem{
		NodeID: n.ID,
		Name:   name,
	}
	if executorGate == nil {
		if hostGate != nil && colocated(hostGate) {
			item.Status = "skipped"
			item.Why = "同机节点无法从中心外部实测"
			return item
		}
		if !s.externalProbeSupportedFn()() {
			item.Status = "skipped"
			item.Why = "当前中心平台不支持直接实测"
			return item
		}
	}
	prep, err := s.prepareNodeProbeClient(ctx, n, hostGate, "")
	if err != nil {
		item.Status = "failed"
		item.Why = safeCheckOutput(err.Error())
		return item
	}
	token, revoke, err := s.issueProbeGrant(ctx)
	if err != nil {
		item.Status = "failed"
		item.Why = "申请实测凭据失败"
		return item
	}
	defer revoke()

	probeTarget := strings.TrimRight(origin, "/") + "/api/v1/node-test/download"
	var res nodeprobe.Result
	var probeErr error
	location := "center"
	execGateID := 0
	if executorGate != nil {
		location = "gate"
		execGateID = executorGate.ID
		if admin {
			item.GateID = executorGate.ID
			item.GateName = executorGate.Name
		}
		kind := contracts.TaskNodeProbe
		if prep.Client.XHTTP != nil {
			kind = contracts.TaskNodeProbeXray
		}
		supported, capErr := s.gateSupportsTask(ctx, executorGate, kind)
		if capErr != nil || !supported {
			item.Status = "skipped"
			item.Why = "指定 VPS 不支持此节点实测"
			return item
		}
		kernels, drivers, kerr := s.gateKernels(ctx, executorGate, map[string]bool{prep.Client.Kernel(): true})
		if kerr != nil {
			item.Status = "failed"
			item.Why = safeCheckOutput(kerr.Error())
			return item
		}
		reqPayload := contracts.NodeProbeTask{
			Client:      prep.Client,
			UDP:         prep.UDP,
			Credentials: contracts.FetchSecrets{URL: probeTarget, Authorization: token},
			Kernels:     kernels,
			Drivers:     drivers,
		}
		raw, _, derr := s.dispatchWorkerTask(ctx, kind, reqPayload, contracts.TaskRequirements{TargetGateID: executorGate.ID}, []int{executorGate.ID})
		if derr != nil {
			probeErr = derr
		} else if derr = contracts.DecodeStrict(raw, &res, 64<<10); derr != nil {
			probeErr = derr
		} else {
			res.TCP.Why, res.UDP.Why = probeReasonText(res.TCP.Why), probeReasonText(res.UDP.Why)
		}
	} else {
		bin, kernelVersion, driver, berr := s.deployedProbeBinaryFn()(s, ctx, prep.Client.Kernel())
		if berr != nil {
			item.Status = "failed"
			item.Why = safeCheckOutput(berr.Error())
			return item
		}
		res, probeErr = s.runBatchSingleNodeProbeFn()(ctx, nodeprobe.Options{
			Binary:        bin,
			KernelVersion: kernelVersion,
			Run:           driver.Run,
			Check:         driver.Check,
			Client:        prep.Client,
			UDP:           prep.UDP,
			Target:        probeTarget,
			Token:         token,
			Traceparent:   ht.parent(),
		})
	}
	item.Location = location

	r := nodeTestResult{
		Status:          "unknown",
		TCP:             res.TCP,
		UDP:             res.UDP,
		At:              time.Now().UTC(),
		JobID:           jobID,
		TraceID:         ht.ID,
		Location:        location,
		ExecutionGateID: execGateID,
		External:        "unknown",
		CredentialID:    prep.Selected.ID,
		Binding:         prep.Binding,
	}
	switch {
	case r.TCP.Status == "failed" || r.UDP.Status == "failed":
		r.Status = "failed"
		if r.TCP.Why != "" {
			r.Why = safeCheckOutput(r.TCP.Why)
		} else {
			r.Why = safeCheckOutput(r.UDP.Why)
		}
	case r.TCP.Status == "passed" && (r.UDP.Status == "passed" || r.UDP.Status == "not_applicable"):
		r.Status = "passed"
	default:
		if probeErr != nil {
			r.Why = safeCheckOutput(probeErr.Error())
		}
	}
	if executorGate == nil || executorGate.ID != n.GateID {
		r.External = r.Status
	}
	_, _, r.ProbeBps, _, _ = candidateProbeView(&r)

	item.Status = r.Status
	item.TCPStatus = r.TCP.Status
	item.UDPStatus = r.UDP.Status
	if r.TCP.LatencyMS > 0 {
		lat := r.TCP.LatencyMS
		item.LatencyMS = &lat
	}
	item.ProbeBps = r.ProbeBps
	item.Why = r.Why

	// 普通用户批量巡检严禁写入管理员观测与触发运维告警，且剥离非管理员敏感信息。
	if !admin {
		item.GateID = 0
		item.GateName = ""
		return item
	}

	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := s.storeNodeTest(cleanup, n.ID, r); err == nil {
		s.tasks.note("observe-path-probes", s.recordPathProbe(cleanup, n, "", r.Binding, r))
		s.tasks.note("node-probe-history", s.recordNodeProbeHistory(cleanup, n, r))
	}
	s.notifyConsole("gate", itoa(n.GateID))
	return item
}

func ternaryStr(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

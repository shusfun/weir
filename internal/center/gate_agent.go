package center

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/packages/contracts"
)

func (s *Server) gateRoutes(ready, auth, admin *gin.RouterGroup) {
	ready.POST("/agent/pair", s.agentPair)
	ready.POST("/agent/challenge", s.agentChallenge)
	ready.POST("/agent/auth", s.captureGateProof, s.agentAuthenticate)
	a := ready.Group("/agent")
	a.Use(s.agentAuth)
	a.Use(s.agentCommunication)
	a.POST("/state", s.agentState)
	a.POST("/heartbeat/v2", s.agentHeartbeat)
	a.POST("/meter", s.agentMeter)
	a.GET("/country-networks", s.agentCountryNetworks)
	a.GET("/geoip/manifest", s.agentGeoIPManifest)
	a.GET("/geoip/:kind", s.agentGeoIPAsset)
	a.POST("/client-geo", s.agentClientGeo)
	a.POST("/live", s.agentLive)
	a.POST("/browser-tests", s.agentBrowserTests)
	a.POST("/poll", s.agentPoll)
	a.POST("/tasks/:id/:operation", s.agentTaskUpdate)
	a.GET("/kernels/:kernel/:version", s.agentKernel)
	a.GET("/kernel-assets/:kernel/:version", s.agentKernelArchive)
	a.GET("/release/:version", s.agentRelease)
	a.GET("/netbucket/:family", s.agentNetbucket)
	a.GET("/certs/:id", s.agentCert)
	a.POST("/panel-secret", s.agentPanelSecret)
	a.GET("/uploads/:id", s.agentUploadState)
	a.PUT("/uploads/:id", s.agentUploadChunk)
	a.POST("/uploads/:id/progress", s.agentUploadProgress)
	a.POST("/self-update", s.agentSelfUpdate)
	s.gateAdminRoutes(admin)
	admin.GET("/gates/tombstones/:id", s.getGateTombstone)
	s.browserTestRoutes(auth, admin)
	s.workerObservationRoutes(admin)
	s.certRoutes(admin)
	s.nodeCertRoutes(admin)
	s.nodeRoutes(admin)
	s.exitRoutes(auth, admin)
	s.aiRoutes(admin)
	s.routingRoutes(admin)
	s.domainRoutes(admin)
	s.kernelAdminRoutes(admin)
}

// gateApplyFailAuditKey 持久记录每台 Gate 最近一次已写审计的失败指纹，中心重启后同一失败也不重复写。
func gateApplyFailAuditKey(gid int) string { return "gate-apply-fail-audit:" + itoa(gid) }

func gateApplyFailFingerprint(st contracts.GateState) string {
	reason := ""
	if st.Apply != nil {
		reason = st.Apply.Reason
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%d\x00%s\x00%s", st.FailedRevision, st.ConflictPort, reason, st.Error)))
	return hex.EncodeToString(sum[:])
}

// agentState 记录应用结果；新版本生效后确认对应额度，释放的额度分给其他 Gate。
func (s *Server) agentState(c *gin.Context) {
	var st contracts.GateState
	if !bindWorker(c, &st, contracts.MaxTaskPayload) {
		return
	}
	g, ctx := gateFrom(c), c.Request.Context()
	if st.Apply != nil && !validKernelEvents(st.Apply.Events) {
		failure(c, 400, "invalid_gate_state")
		return
	}
	if st.AppliedRevision < 0 || st.AppliedRevision > g.ConfigRevision || st.FailedRevision < 0 || st.FailedRevision > g.ConfigRevision || len(st.Error) > 8192 || st.ConflictPort < 0 || st.ConflictPort > 65535 {
		failure(c, 400, "invalid_gate_state")
		return
	}
	isFailure := st.FailedRevision > 0 || st.ConflictPort > 0
	failFP := ""
	duplicateFailure := false
	if isFailure {
		failFP = gateApplyFailFingerprint(st)
		prevFP, hasPrev, kvErr := s.Store.KV.Get(ctx, gateApplyFailAuditKey(g.ID))
		if kvErr != nil {
			failInternal(c, 500, "save_failed", kvErr)
			return
		}
		duplicateFailure = hasPrev && prevFP == failFP
	}
	prevFailed := g.FailedRevision
	stale := (g.AppliedRevision > 0 && st.AppliedRevision < g.AppliedRevision) ||
		(g.FailedRevision > 0 && st.FailedRevision == 0 && st.AppliedRevision < g.FailedRevision)
	upd := g.Update()
	gateChanged := false
	if !stale && !(st.Error == "" && st.FailedRevision == 0 && g.FailedRevision > st.AppliedRevision) && st.Error != g.LastError {
		upd.SetLastError(st.Error)
		gateChanged = true
	}
	advanced := st.AppliedRevision > g.AppliedRevision
	if advanced {
		upd.SetAppliedRevision(st.AppliedRevision)
		gateChanged = true
	}
	if st.FailedRevision > 0 && st.FailedRevision >= g.AppliedRevision && st.FailedRevision >= g.FailedRevision {
		if st.FailedRevision != g.FailedRevision {
			upd.SetFailedRevision(st.FailedRevision)
			gateChanged = true
		}
	} else if st.FailedRevision == 0 && st.Error == "" && st.ConflictPort == 0 && g.FailedRevision > 0 && (advanced || st.AppliedRevision >= g.FailedRevision) {
		upd.SetFailedRevision(0)
		gateChanged = true
	}
	// 远端 VPS 的服务日志不在中心这台机器上：被拒绝的版本在中心也记一次（同一版本只记一次）。
	if st.FailedRevision > prevFailed {
		slog.Error("gate rejected revision", "gate", g.ID, "revision", st.FailedRevision, "applied", st.AppliedRevision, "err", redact(st.Error))
		_, observeErr := s.enqueueObservation(ctx, observationInput{Point: "gate.kernel", Resource: "gate:" + itoa(g.ID), Text: st.Error, Origin: "center.agentState"})
		s.tasks.note("observation-producer", observeErr)
	}
	if gateChanged {
		var err error
		g, err = upd.Save(ctx)
		if err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
	}
	var err error
	if !stale && st.AppliedRevision > 0 && st.FailedRevision == 0 && st.ConflictPort == 0 && st.Error == "" {
		if err = s.confirmDeliveredConfig(ctx, g.ID, st.AppliedRevision); err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
	}
	if advanced || (!isFailure && g.AppliedRevision > 0) {
		if err = clearExitRevokeOnAck(ctx, s.Store.Ent, g.ID, g.AppliedRevision); err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
		s.tasks.note("tombstone-applied", s.markTombstonesApplied(ctx, g.ID, g.AppliedRevision, time.Now().UTC()))
	}
	if st.ConflictPort > 0 && !duplicateFailure {
		if err = s.resolvePortConflict(ctx, g, st.ConflictPort); err != nil {
			_ = g.Update().SetLastError("端口冲突无法自动解决：" + err.Error()).Exec(ctx)
		}
		s.waiters.notify(g.ID)
		_ = s.Store.Notifications.Publish(ctx, "gate:"+itoa(g.ID))
	}
	if st.ExecutionSeq > 0 && st.FailedRevision == 0 && st.Error == "" {
		if err = s.confirmExecution(ctx, g.ID, st.ExecutionSeq); err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
	}
	if st.AppliedRevision > 0 && st.FailedRevision == 0 && st.ConflictPort == 0 && st.Error == "" {
		if err = s.acknowledgeUoT(ctx, g.ID, st.AppliedRevision); err != nil {
			failInternal(c, 500, "uot_ack_failed", err)
			return
		}
	}
	if advanced {
		s.refreshGateReachability(g.ID)
		users, confirmErr := s.confirmBudgets(ctx, g.ID, st.AppliedRevision)
		s.tasks.note("gate-confirm-budgets", confirmErr)
		var rebalanceErr error
		for _, uid := range users {
			if _, rbErr := s.rebalanceUser(ctx, uid); rbErr != nil {
				rebalanceErr = errors.Join(rebalanceErr, rbErr)
			}
		}
		s.tasks.note("gate-rebalance-user", rebalanceErr)
	}
	if st.CertSynced {
		if err = s.Store.KV.Del(ctx, certPushKey(g.ID)); err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
	}
	if st.Apply != nil {
		trace := st.Apply.TraceID
		if trace == "" {
			if id, _ := traceDetail(c)["trace_id"].(string); id != "" {
				trace = id
			}
		}
		if err = s.appendKernelEvents(ctx, g.ID, st.Apply.Revision, trace, st.Apply.Events); err != nil {
			if errors.Is(err, errEncodeFailed) {
				failInternal(c, 500, "encode_failed", err)
			} else {
				failInternal(c, 500, "save_failed", err)
			}
			return
		}
		for _, ev := range st.Apply.Events {
			if ev.Kind == "crash" || ev.Kind == "recover" {
				s.notifyConsole("gate", itoa(g.ID))
				s.notifyConsole("notices", "")
				break
			}
		}
	}
	// 纯记账回执（ApplyUnchanged）没有改动内核配置，不写入配置应用审计，避免 30 秒周期刷屏。
	// 同一失败（failed_revision + conflict_port + reason + error 相同）只写入首条审计，状态变化或恢复后再写。
	shouldAudit := advanced || isFailure || (st.Apply != nil && st.Apply.Mode != "" && st.Apply.Mode != contracts.ApplyUnchanged)
	if shouldAudit && !(isFailure && duplicateFailure) {
		result := "ok"
		if isFailure {
			result = "failed"
		}
		detail := traceDetail(c)
		detail["origin"], detail["applied_revision"], detail["failed_revision"], detail["conflict_port"] = "center.agentState", st.AppliedRevision, st.FailedRevision, st.ConflictPort
		if st.Apply != nil {
			detail["mode"], detail["reason"] = st.Apply.Mode, st.Apply.Reason
			if st.Apply.TraceID != "" {
				detail["trace_id"] = st.Apply.TraceID
			}
		}
		_, recordErr := s.Store.Ent.Audit.Create().SetAction("gate.config.apply").SetTarget(itoa(g.ID)).SetResult(result).SetDetail(detail).Save(ctx)
		s.tasks.note("gate-config-record", recordErr)
		if recordErr == nil {
			var kvErr error
			if isFailure {
				kvErr = s.Store.KV.Set(ctx, gateApplyFailAuditKey(g.ID), failFP, 0)
			} else {
				kvErr = s.Store.KV.Del(ctx, gateApplyFailAuditKey(g.ID))
			}
			s.tasks.note("gate-config-audit-dedupe", kvErr)
		}
	}
	if advanced || (isFailure && !duplicateFailure) || st.CertSynced {
		s.notifyConsole("gate", itoa(g.ID))
		s.notifyConsole("sync", "")
	}
	c.JSON(200, gin.H{"ok": true})
}

// recordCompileFailure 将 compileGateConfig 失败原因经脱敏写入 LastError，相同原因不重复写库。
func (s *Server) recordCompileFailure(ctx context.Context, g *ent.Gate, err error) {
	if g == nil || err == nil {
		return
	}
	msg := "配置编译失败：" + redact(err.Error())
	if len(msg) > 8192 {
		msg = msg[:8192]
	}
	if g.LastError == msg {
		return
	}
	if saveErr := s.Store.Ent.Gate.UpdateOneID(g.ID).SetLastError(msg).Exec(ctx); saveErr != nil {
		slog.Error("record gate compile failure", "gate", g.ID, "err", redact(saveErr.Error()))
	}
}

func publicAddress(ip string) string {
	if !publicAddr(net.ParseIP(ip)) {
		return ""
	}
	return ip
}

// agentHeartbeat 记录版本、实际监听端口、运行中的内核与主机观测；统计端口被其他程序占用时换端口。
func validSelfUpdate(su *contracts.SelfUpdateStatus) bool {
	return su != nil && len(su.Error) <= 2000 && len(su.Source) <= 200 && len(su.Version) <= 40 && validUpdateState(su.State)
}

func selfUpdateFields(su *contracts.SelfUpdateStatus) map[string]any {
	return map[string]any{"version": su.Version, "state": su.State, "done": su.Done, "total": su.Total, "speed": su.Speed, "source": su.Source, "error": su.Error, "at": su.At}
}

// agentSelfUpdate 接收 Gate 自更新的进度：心跳 30 秒一次太慢，下载期间单独上报，只写这一个字段。
func (s *Server) agentSelfUpdate(c *gin.Context) {
	var su contracts.SelfUpdateStatus
	if !bind(c, &su) {
		return
	}
	if !validSelfUpdate(&su) {
		failure(c, 400, "invalid_request")
		return
	}
	if err := s.Store.Ent.Gate.UpdateOneID(gateFrom(c).ID).SetSelfUpdate(selfUpdateFields(&su)).Exec(c.Request.Context()); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (s *Server) cachedGateSeenAt(ctx context.Context, gid int) (*time.Time, error) {
	obs, err := s.Store.GateObservation(ctx, gid)
	if err != nil || obs == nil || obs.SeenAt.IsZero() {
		return nil, err
	}
	return &obs.SeenAt, nil
}

func (s *Server) effectiveGateSeenAt(ctx context.Context, g *ent.Gate) (*time.Time, error) {
	seen, err := s.cachedGateSeenAt(ctx, g.ID)
	return newestGateSeenAt(g.LastSeenAt, seen), err
}

func newestGateSeenAt(persisted, observed *time.Time) *time.Time {
	if observed != nil && (persisted == nil || observed.After(*persisted)) {
		return observed
	}
	return persisted
}

type gateProof struct {
	Challenge string `json:"challenge"`
	Signature string `json:"signature"`
}

func (s *Server) captureGateProof(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var proof gateProof
	if err := c.ShouldBindBodyWithJSON(&proof); err != nil {
		failure(c, 400, "invalid_request")
		c.Abort()
		return
	}
	c.Set("gate-proof", proof)
	c.Request.Body = io.NopCloser(bytes.NewReader(c.MustGet(gin.BodyBytesKey).([]byte)))
}

func (s *Server) rejectTombstonedIdentity(c *gin.Context, row *ent.Resource, t gateTombstone) {
	ctx := c.Request.Context()
	switch c.FullPath() {
	case "/api/v1/agent/challenge":
		if public, err := base64.StdEncoding.DecodeString(t.PublicKey); err == nil && len(public) == ed25519.PublicKeySize {
			challenge := randomToken(32)
			if err := s.Store.KV.Set(ctx, "gate-challenge:"+itoa(t.GateID)+":"+challenge, "1", time.Minute); err != nil {
				failInternal(c, 503, "auth_unavailable", err)
				return
			}
			c.JSON(200, gin.H{"challenge": challenge})
			return
		}
		failure(c, 403, "gate_revoked")
		return
	case "/api/v1/agent/auth":
		raw, _ := c.Get("gate-proof")
		proof, _ := raw.(gateProof)
		pub, keyErr := base64.StdEncoding.DecodeString(t.PublicKey)
		sig, sigErr := base64.StdEncoding.DecodeString(proof.Signature)
		if keyErr != nil || sigErr != nil || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, []byte(proof.Challenge), sig) {
			failure(c, 401, "signature_invalid")
			return
		}
	}
	// This time records delivery of the revocation response, not a stop receipt.
	if err := s.noteDeletedGateRejection(ctx, row); err != nil {
		slog.Error("record device revocation delivery", "gate_id", t.GateID, "err", redact(err.Error()))
	}
	failure(c, 403, "gate_revoked")
}

func (s *Server) agentHeartbeat(c *gin.Context) {
	var hb contracts.Heartbeat
	if !bindWorker(c, &hb, contracts.MaxTaskPayload) {
		return
	}
	s.agentHeartbeatV2(c, hb)
}

// 空状态表示当前没有更新操作。
func validUpdateState(v string) bool {
	return v == "" || v == "downloading" || v == "replacing" || v == "failed"
}

// unexpiredActions 用绝对时间丢掉已过期动作。SQLite 的时间比较不是时区感知的。
func unexpiredActions(items []*ent.GateAction, now time.Time) []*ent.GateAction {
	out := make([]*ent.GateAction, 0, len(items))
	for _, a := range items {
		if a.ExpiresAt.After(now) {
			out = append(out, a)
		}
	}
	return out
}

// enqueueAction retains the operation ID while the leased task is its only execution path.
func (s *Server) enqueueAction(ctx context.Context, gid int, kind string, payload map[string]any, ttl time.Duration) (*ent.GateAction, error) {
	caps, err := s.Store.Tasks.Capabilities(ctx, gid)
	if err != nil {
		return nil, err
	}
	if caps.Tasks[kind] != contracts.TaskSchemaVersion(kind) {
		return nil, errNoWorker
	}
	return s.enqueueWorkerTask(ctx, gid, kind, payload, ttl)
}

// waitAction 等待动作完成（探测类动作在请求内同步返回结果），超时返回当前状态。
func (s *Server) waitAction(ctx context.Context, id int, timeout time.Duration) (*ent.GateAction, error) {
	deadline := time.Now().Add(timeout)
	for {
		wait := s.actionDone.wait(id)
		a, err := s.Store.Ent.GateAction.Get(ctx, id)
		if err != nil || a.Status == gateaction.StatusDone || a.Status == gateaction.StatusFailed || a.Status == gateaction.StatusExpired || time.Now().After(deadline) {
			return a, err
		}
		select {
		case <-wait:
		case <-time.After(time.Until(deadline)):
		case <-ctx.Done():
			return a, ctx.Err()
		}
	}
}

func (s *Server) agentKernel(c *gin.Context) {
	g := gateFrom(c)
	kernel := c.Param("kernel")
	if !validKernel(kernel) {
		failure(c, 404, "kernel_not_found")
		return
	}
	s.distributeContentScope(c, distScopeKernel, func(context.Context) (*os.File, error) {
		file, sum, err := s.kernelCache().OpenVerified(kernel, c.Param("version"), g.Arch)
		if err != nil {
			failure(c, 404, "kernel_not_found")
			return nil, nil
		}
		c.Header("X-Kernel-SHA256", sum)
		return file, nil
	})
}

var selfDigest struct {
	once sync.Once
	sum  string
	err  error
}

// selfSHA256 计算中心自身程序的摘要（Gate 自更新时核对）。
func selfSHA256() (string, string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	selfDigest.once.Do(func() {
		f, err := os.Open(exe)
		if err != nil {
			selfDigest.err = err
			return
		}
		defer f.Close()
		h := sha256.New()
		_, selfDigest.err = io.Copy(h, f)
		selfDigest.sum = hex.EncodeToString(h.Sum(nil))
	})
	return exe, selfDigest.sum, selfDigest.err
}

// agentRelease 把与中心同版本的程序提供给 Gate 自更新；异构未就绪立即返 503 asset_preparing（不进分发槽）。
func (s *Server) agentRelease(c *gin.Context) {
	g := gateFrom(c)
	if c.Param("version") != buildinfo.Version {
		failure(c, 404, "release_unavailable")
		return
	}
	exe, sum, _, err := s.ensurePreparedGateProgram(c.Request.Context(), g.Arch)
	if err != nil {
		if errors.Is(err, errAssetPreparing) {
			respondAssetPreparing(c)
			return
		}
		failDetail(c, 503, "release_unavailable", err.Error(), nil)
		return
	}
	s.distributeContentScope(c, distScopeRelease, func(context.Context) (*os.File, error) {
		f, err := os.Open(exe)
		if err != nil {
			return nil, err
		}
		c.Header("X-Release-SHA256", sum)
		return f, nil
	})
}

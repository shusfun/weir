package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/store/ent/workertask"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/publicnet"
)

func bindWorker(c *gin.Context, out any, limit int) bool {
	raw, err := publicnet.ReadBody(&http.Response{Body: c.Request.Body, Header: c.Request.Header}, int64(min(limit, 4<<20)), int64(limit))
	if err == nil {
		err = contracts.DecodeStrict(raw, out, limit)
	}
	if err != nil {
		failure(c, 400, "invalid_worker_payload")
		return false
	}
	return true
}

func (s *Server) agentPoll(c *gin.Context) {
	var req contracts.AgentPoll
	if !bindWorker(c, &req, contracts.MaxTaskPayload) {
		return
	}
	if req.Protocol != contracts.AgentProtocol || req.Resources.Validate() != nil || req.ExecutionSeq < 0 {
		failure(c, 400, "unsupported_agent_protocol")
		return
	}
	g, ctx := gateFrom(c), c.Request.Context()
	_, budget, err := s.workerPolicy(ctx)
	if err != nil {
		failInternal(c, 503, "worker_policy_unavailable", err)
		return
	}
	req.Resources.Concurrency = min(req.Resources.Concurrency, budget.Concurrency)
	if err := s.recordWorkerResources(ctx, g.ID, req.Resources); err != nil {
		failInternal(c, 503, "worker_resources_unavailable", err)
		return
	}
	if req.Capabilities != nil {
		validated := operationStage(ctx, "worker.capabilities.validate", "gate_id", g.ID)
		err := req.Capabilities.Validate()
		validated(err)
		if err != nil {
			failure(c, 400, "invalid_worker_payload")
			return
		}
		if err := s.Store.Lock.Do(ctx, "gate-capabilities:"+itoa(g.ID), func(ctx context.Context) (err error) {
			current, err := s.Store.Ent.Gate.Get(ctx, g.ID)
			if err != nil {
				return err
			}
			if current.Status != gate.StatusActive {
				return errors.New("gate_revoked")
			}
			previous, err := s.Store.Tasks.Capabilities(ctx, g.ID)
			invalid := errors.Is(err, taskqueue.ErrInvalidCapabilities)
			finished := operationStage(ctx, "worker.capabilities.refresh", "gate_id", g.ID, "previous_invalid", invalid)
			defer func() { finished(err) }()
			if err != nil && !errors.Is(err, taskqueue.ErrNotFound) && !invalid {
				return err
			}
			// 建连准入能力变化同样改变下发内容：限流出口在不支持的 Gate 上编译为阻断，升级后要重新下发。
			if invalid || previous.ConfigFeatures[contracts.ConfigDomainObservation] != req.Capabilities.ConfigFeatures[contracts.ConfigDomainObservation] ||
				previous.ConfigFeatures[contracts.ConfigExitShaper] != req.Capabilities.ConfigFeatures[contracts.ConfigExitShaper] {
				// Advance first: a failed capability write can safely retry, whereas
				// publishing the capability first could permanently skip deployment.
				// An invalid cache has no trustworthy features to compare.
				if _, err := s.bumpGate(ctx, g.ID); err != nil {
					return err
				}
			}
			return s.Store.Tasks.SetCapabilities(ctx, g.ID, *req.Capabilities)
		}); err != nil {
			failInternal(c, 503, "capabilities_update_failed", err)
			return
		}
	}
	caps, err := s.Store.Tasks.Capabilities(ctx, g.ID)
	if err != nil {
		failure(c, 409, "capabilities_required")
		return
	}
	wake, unsubscribe := s.Store.Notifications.Subscribe("gate:" + itoa(g.ID))
	defer unsubscribe()
	all, unsubAll := s.Store.Notifications.Subscribe("workers")
	defer unsubAll()
	timer := time.NewTimer(25 * time.Second)
	defer timer.Stop()
	for {
		_, budget, err = s.workerPolicy(ctx)
		if err != nil {
			failInternal(c, 503, "worker_policy_unavailable", err)
			return
		}
		req.Resources.Concurrency = min(req.Resources.Concurrency, budget.Concurrency)
		configWake := s.waiters.wait(g.ID)
		taskWake := s.actionWaiters.wait(g.ID)
		cur, err := s.Store.Ent.Gate.Get(ctx, g.ID)
		if ent.IsNotFound(err) && s.rejectDeletedGate(c, g.ID) {
			return
		}
		if err != nil {
			failInternal(c, 503, "worker_unavailable", err)
			return
		}
		if cur.Status != gate.StatusActive {
			failure(c, 403, "gate_revoked")
			return
		}
		reply := contracts.AgentPollReply{Protocol: contracts.AgentProtocol, WorkerBudget: &budget, MeterProtocol: 2, HeartbeatProtocol: contracts.HeartbeatProtocol, PayloadEncodings: []string{"gzip"}}
		execution, err := s.loadExecution(ctx, g.ID)
		if err != nil {
			failInternal(c, 503, "execution_unavailable", err)
			return
		}
		deliverRev, hold, dErr := s.deliverableRevision(ctx, cur)
		if dErr != nil {
			var ce *restartCompileError
			if errors.As(dErr, &ce) {
				s.recordCompileFailure(ctx, cur, ce.err)
				failInternal(c, 409, "config_unavailable", ce.err)
				return
			}
			failInternal(c, 503, "restart_window_unavailable", dErr)
			return
		}
		if hold == nil && deliverRev != req.ConfigRevision {
			cfg, e := s.compileGateConfig(ctx, cur)
			if e != nil {
				s.recordCompileFailure(ctx, cur, e)
				failInternal(c, 409, "config_unavailable", e)
				return
			}
			cfg.ExecutionSeq = execution.Seq
			cfg.TraceID = s.configRevisionTrace(ctx, cur)
			if e = s.recordPendingDelivery(ctx, cur.ID, cfg); e != nil {
				failInternal(c, 503, "restart_window_unavailable", e)
				return
			}
			reply.Config = &cfg
		} else if execution.Seq > req.ExecutionSeq {
			reply.Config = &contracts.GateConfig{Revision: deliverRev, TraceID: taskTrace(ctx), ExecutionOnly: true, ExecutionSeq: execution.Seq, Budgets: execution.Budgets, ForceDisconnect: execution.ForceDisconnect}
		} else if raw, ok, e := s.Store.KV.Get(ctx, certPushKey(g.ID)); e != nil {
			failInternal(c, 503, "cert_sync_unavailable", e)
			return
		} else if ok && raw != "" {
			// 续签只换证书文件，不推进配置版本。新轮询通道也要把这次下发带上，否则 Gate 一直用旧文件。
			cfg, e := s.compileGateConfig(ctx, cur)
			if e != nil {
				failInternal(c, 503, "cert_sync_unavailable", e)
				return
			}
			cfg.Revision = deliverRev
			cfg.CertOnly = true
			reply.Config = &cfg
		}
		cancel, e := s.Store.Tasks.Cancellations(ctx, g.ID)
		if e != nil {
			failInternal(c, 503, "tasks_unavailable", e)
			return
		}
		reply.Cancel = cancel
		rs, e := s.Store.Tasks.Claim(ctx, g.ID, caps, req.Resources, time.Now())
		if e != nil {
			failInternal(c, 503, "tasks_unavailable", e)
			return
		}
		for _, r := range rs {
			body, e := s.Crypto.Decrypt(r.Ciphertext)
			if e != nil {
				s.failCorruptClaimedTask(ctx, g.ID, r, "task_decryption_failed", e)
				continue
			}
			r.Task.Payload = json.RawMessage(body)
			if e = contracts.ValidateTaskPayload(r.Task.Kind, r.Task.Version, r.Task.Payload); e != nil {
				s.failCorruptClaimedTask(ctx, g.ID, r, "task_schema_invalid", e)
				continue
			}
			reply.Tasks = append(reply.Tasks, r.Task)
		}
		if reply.Config != nil || len(reply.Tasks) > 0 || len(reply.Cancel) > 0 {
			c.JSON(200, reply)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			c.JSON(200, reply)
			return
		case <-wake:
		case <-all:
		case <-configWake:
		case <-taskWake:
		}
	}
}

func (s *Server) agentTaskUpdate(c *gin.Context) {
	var u contracts.TaskUpdate
	if !bindWorker(c, &u, contracts.MaxTaskResult+65536) {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	gid := gateFrom(c).ID
	var err error
	if c.Param("operation") == "renew" {
		var until time.Time
		until, err = s.Store.Tasks.Renew(ctx, id, gid, u, time.Now())
		if err == nil {
			c.JSON(200, gin.H{"lease_until": until})
			return
		}
	} else if c.Param("operation") == "progress" {
		if u.Progress == nil || u.Progress.Validate() != nil || len(u.Result) > 0 || u.Error != nil {
			failure(c, 400, "invalid_task_progress")
			return
		}
		err = s.Store.Tasks.Progress(ctx, id, gid, u, time.Now())
		if err == nil {
			c.Status(204)
			return
		}
	} else if c.Param("operation") == "result" {
		resultBytes := int64(len(u.Result))
		if u.Error != nil && u.Error.Validate() != nil {
			failure(c, 400, "invalid_task_error")
			return
		}
		if len(u.Result) > contracts.MaxTaskResult || (u.Error != nil && len(u.Result) > 0) || (u.Error == nil && len(u.Result) == 0) {
			failure(c, 400, "invalid_task_result")
			return
		}
		r, e := s.Store.Tasks.Get(ctx, id)
		if e != nil || r.GateID != gid {
			failure(c, 409, "task_lease_lost")
			return
		}
		if len(u.Result) > 0 {
			var result map[string]json.RawMessage
			if err := json.Unmarshal(u.Result, &result); err != nil || result == nil {
				failure(c, 400, "invalid_task_result")
				return
			}
			if r.Task.Kind == contracts.TaskSubscriptionFetch || r.Task.Kind == contracts.TaskReleaseQuery {
				if e = s.validateNetworkResult(ctx, r, u.Result); e != nil {
					failure(c, 400, "invalid_network_result")
					return
				}
			}
			if r.Task.Kind == contracts.TaskLayaClassify {
				if e = s.validateLayaResult(ctx, r, u.Result); e != nil {
					failure(c, 400, "invalid_laya_result")
					return
				}
			}
			if r.Task.Kind == contracts.ActionAssetFetch {
				if e = s.validateRelayResult(ctx, r, u.Result); e != nil {
					failure(c, 400, "invalid_relay_result")
					return
				}
			}
			if r.Task.Kind == contracts.TaskCoreInstall {
				if e = s.validateKernelInstallResult(ctx, r.Task.ID, u.Result); e != nil {
					failure(c, 400, "invalid_kernel_result")
					return
				}
			}
			if r.Task.Kind == contracts.TaskLayaPrepare || r.Task.Kind == contracts.TaskLayaInstall || r.Task.Kind == contracts.TaskLayaRemove {
				if e = s.validateLayaDeploymentResult(ctx, r, u.Result); e != nil {
					failure(c, 400, "invalid_laya_result")
					return
				}
			}
			if r.Task.Kind == contracts.TaskTraceRead {
				if e = s.validateTraceReadResult(ctx, r, u.Result); e != nil {
					failure(c, 400, "invalid_trace_result")
					return
				}
			}
			if r.Task.Kind == contracts.TaskNodeProbe || r.Task.Kind == contracts.TaskNodeProbeXray || r.Task.Kind == contracts.TaskSubscriptionProbe || r.Task.Kind == contracts.TaskConcurrencyProbe {
				if e = s.validateProbeResult(ctx, r, u.Result); e != nil {
					failure(c, 400, "invalid_probe_result")
					return
				}
			}
			if r.Task.Kind == contracts.TaskReleaseQuery {
				trimmed, e := trimReleaseQueryResult(u.Result)
				if e != nil {
					failInternal(c, 500, "task_result_trim_failed", e)
					return
				}
				u.Result = trimmed
			}
			sealed, e := s.Crypto.Encrypt(string(u.Result))
			if e != nil {
				failInternal(c, 500, "task_encryption_failed", e)
				return
			}
			u.Result, e = json.Marshal(struct {
				Sealed string `json:"sealed"`
			}{sealed})
			if e != nil {
				failInternal(c, 500, "encode_failed", e)
				return
			}
		}
		err = s.Store.Tasks.FinishMeasured(ctx, id, gid, u, time.Now(), resultBytes)
		if err == nil {
			err = s.projectLegacyTask(s.hotspotContext(ctx), id)
		}
		if err == nil {
			_ = s.Store.Notifications.Publish(ctx, "workers")
			_ = s.Store.Notifications.Publish(ctx, "task:"+id)
			c.Status(204)
			return
		}
	} else if c.Param("operation") == "cancelled" {
		err = s.Store.Tasks.AcknowledgeCancel(ctx, id, gid, u, time.Now())
		if err == nil {
			_ = s.projectLegacyTask(s.hotspotContext(ctx), id)
			_ = s.Store.Notifications.Publish(ctx, "workers")
			_ = s.Store.Notifications.Publish(ctx, "task:"+id)
			c.Status(204)
			return
		}
	} else {
		failure(c, 404, "task_operation_unknown")
		return
	}
	if errors.Is(err, taskqueue.ErrLease) {
		failure(c, 409, "task_lease_lost")
		return
	}
	failInternal(c, 503, "task_update_failed", err)
}

// GateAction rows retain stable business operation IDs. They project durable
// task results and are never a second delivery source.
func (s *Server) projectLegacyTask(ctx context.Context, id string) error {
	return s.Store.Lock.Do(ctx, "worker-projection:"+id, func(ctx context.Context) error {
		pending, err := s.Store.Tasks.NeedsProjection(ctx, id)
		if err != nil || !pending {
			return err
		}
		if err = s.applyWorkerProjection(ctx, id); err != nil {
			var permanent *projectionError
			if errors.As(err, &permanent) {
				return s.recordProjectionFailure(ctx, id, permanent)
			}
			return errors.Join(err, s.Store.Tasks.ResolveProjection(ctx, id, time.Now().Add(time.Minute)))
		}
		return s.Store.Tasks.ResolveProjection(ctx, id, time.Time{})
	})
}

func (s *Server) applyWorkerProjection(ctx context.Context, id string) error {
	r, err := s.Store.Tasks.Get(ctx, id)
	if err != nil {
		return err
	}
	if r.LegacyID == 0 {
		if r.Task.Kind == contracts.TaskLayaPrepare || r.Task.Kind == contracts.TaskLayaInstall || r.Task.Kind == contracts.TaskLayaRemove {
			return s.auditGateLayaTask(ctx, r)
		}
		return nil
	}
	if r.Status != "succeeded" && r.Status != "failed" && r.Status != "expired" && r.Status != "unknown" && r.Status != "cancelled" {
		return nil
	}
	legacy, err := s.Store.Ent.GateAction.Get(ctx, r.LegacyID)
	if ent.IsNotFound(err) {
		return s.Store.Tasks.ResolveProjection(ctx, id, time.Time{})
	}
	if err != nil {
		return err
	}
	if legacy.Status == gateaction.StatusDone || legacy.Status == gateaction.StatusFailed || legacy.Status == gateaction.StatusExpired {
		return nil
	}
	status := gateaction.StatusDone
	message := ""
	if r.Status != "succeeded" {
		status = gateaction.StatusFailed
		message = "task_" + r.Status
		if r.Error != nil {
			message = r.Error.Code
		}
	}
	var result map[string]any
	if r.Task.Kind == contracts.ActionNodeTest && r.Error != nil {
		switch r.Error.Code {
		case "node_test_build_failed", "node_test_check_failed", "node_test_client_build_failed", "node_test_client_check_failed", "node_test_target_failed", "node_test_connect_failed", "node_test_start_failed":
			stage := strings.TrimSuffix(strings.TrimPrefix(r.Error.Code, "node_test_"), "_failed")
			result = map[string]any{"stage": stage}
		}
	}
	if len(r.Result) > 0 {
		body, e := s.workerResult(r.Result)
		if e != nil {
			return &projectionError{code: e.Error(), legacyID: r.LegacyID}
		}
		if err = json.Unmarshal(body, &result); err != nil || result == nil {
			return &projectionError{code: "task_result_not_object", legacyID: r.LegacyID}
		}
	}
	err = s.Store.Ent.GateAction.UpdateOneID(r.LegacyID).SetStatus(status).SetError(message).SetResult(result).SetFinishedAt(time.Now()).Exec(ctx)
	if ent.IsNotFound(err) {
		return s.Store.Tasks.ResolveProjection(ctx, id, time.Time{})
	}
	if err == nil {
		s.actionDone.notify(r.LegacyID)
	}
	return err
}

type projectionError struct {
	code     string
	legacyID int
}

func (e *projectionError) Error() string { return e.code }

func (s *Server) recordProjectionFailure(ctx context.Context, id string, fault *projectionError) error {
	key := "worker-projection-failures:" + id
	attempts, err := s.Store.KV.Incr(ctx, key, 24*time.Hour)
	if err != nil {
		return err
	}
	if attempts < 3 {
		return s.Store.Tasks.ResolveProjection(ctx, id, time.Now().Add(time.Minute))
	}

	ctx = s.hotspotContext(ctx)
	finish := operationStage(ctx, projectionDeadLetterOperation, "task_id", id, "legacy_id", fault.legacyID, "reason", fault.code, "attempts", attempts)
	err = s.deadLetterProjection(ctx, id, fault)
	finish(err)
	return err
}

func (s *Server) deadLetterProjection(ctx context.Context, id string, fault *projectionError) error {
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	raw, err := json.Marshal(contracts.TaskError{Code: fault.code, Origin: "worker.projection"})
	if err != nil {
		return err
	}
	changed, err := tx.WorkerTask.Update().Where(workertask.ID(id), taskqueue.ProjectionPending()).
		SetProjectionAfter(-2).SetError(string(raw)).Save(ctx)
	if err != nil || changed == 0 {
		return err
	}
	if err := tx.GateAction.Update().Where(gateaction.IDEQ(fault.legacyID),
		gateaction.StatusIn(gateaction.StatusPending, gateaction.StatusRunning)).
		SetStatus(gateaction.StatusFailed).SetError(fault.code).SetFinishedAt(time.Now()).Exec(ctx); err != nil {
		return err
	}
	if err := tx.Audit.Create().SetAction("worker.projection.dead_letter").SetTarget("task:" + id).
		SetResult("failed").SetDetail(map[string]any{"reason": fault.code, "trace_id": taskTrace(ctx)}).Exec(ctx); err != nil {
		return fmt.Errorf("record worker projection observation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.actionDone.notify(fault.legacyID)
	return nil
}

func (s *Server) workerResult(raw json.RawMessage) (json.RawMessage, error) {
	var envelope struct {
		Sealed string `json:"sealed"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Sealed == "" {
		return nil, errors.New("task_result_not_sealed")
	}
	body, err := s.Crypto.Decrypt(envelope.Sealed)
	if err != nil {
		return nil, errors.New("task_result_decrypt_failed")
	}
	return json.RawMessage(body), nil
}

func (s *Server) enqueueWorkerTask(ctx context.Context, gid int, kind string, payload map[string]any, ttl time.Duration) (*ent.GateAction, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if err = contracts.ValidateTaskPayload(kind, contracts.TaskSchemaVersion(kind), raw); err != nil {
		return nil, err
	}
	sealed, err := s.Crypto.Encrypt(string(raw))
	if err != nil {
		return nil, err
	}
	var action *ent.GateAction
	err = s.Store.Lock.Do(ctx, "gate-capabilities:"+itoa(gid), func(ctx context.Context) error {
		active, err := s.Store.Ent.Gate.Query().Where(gate.IDEQ(gid), gate.StatusEQ(gate.StatusActive)).Exist(ctx)
		if err != nil {
			return err
		}
		if !active {
			return errors.New("gate_not_active")
		}
		action, err = s.createWorkerAction(ctx, gid, kind, raw, sealed, ttl)
		return err
	})
	return action, err
}

func (s *Server) createWorkerAction(ctx context.Context, gid int, kind string, raw json.RawMessage, sealed string, ttl time.Duration) (*ent.GateAction, error) {
	// The operation row keeps its stable ID and never contains the task body or credentials.
	meta := map[string]any{"protocol": contracts.AgentProtocol}
	if eid := probeExitIDFrom(ctx); eid > 0 {
		meta["exit_id"] = eid
	}
	a, err := s.Store.Ent.GateAction.Create().SetGateID(gid).SetKind(kind).SetPayload(meta).SetStatus(gateaction.StatusRunning).SetExpiresAt(time.Now().Add(ttl)).Save(ctx)
	if err != nil {
		return nil, err
	}
	_, err = s.Store.Tasks.Enqueue(ctx, taskqueue.Request{Kind: kind, TraceID: taskTrace(ctx), Key: "legacy:" + itoa(a.ID), Payload: raw, Requirements: contracts.TaskRequirements{TargetGateID: gid}, Candidates: []int{gid}, Deadline: a.ExpiresAt, LegacyID: a.ID}, sealed, time.Now())
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.Store.Ent.GateAction.UpdateOneID(a.ID).SetStatus(gateaction.StatusFailed).SetError("task_enqueue_failed").Exec(cleanupCtx)
		return nil, err
	}
	_ = s.Store.Notifications.Publish(ctx, "gate:"+itoa(gid))
	s.actionWaiters.notify(gid)
	return a, nil
}

func (s *Server) failCorruptClaimedTask(ctx context.Context, gateID int, r taskqueue.Record, code string, cause error) {
	slog.WarnContext(ctx, "worker task isolated after decode/schema failure", "task_id", r.Task.ID, "gate_id", gateID, "code", code, "err", redact(cause.Error()))
	failCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	update := contracts.TaskUpdate{
		Attempt:    r.Task.Attempt,
		LeaseToken: r.Task.LeaseToken,
		Error:      &contracts.TaskError{Code: code, Origin: "center.agentPoll", Retryable: false},
	}
	if err := s.Store.Tasks.Finish(failCtx, r.Task.ID, gateID, update, time.Now()); err != nil {
		slog.ErrorContext(failCtx, "failed to isolate corrupt worker task", "task_id", r.Task.ID, "err", redact(err.Error()))
		return
	}
	if err := s.projectLegacyTask(s.hotspotContext(failCtx), r.Task.ID); err != nil {
		slog.WarnContext(failCtx, "failed to project isolated worker task", "task_id", r.Task.ID, "err", redact(err.Error()))
	}
	_ = s.Store.Notifications.Publish(failCtx, "workers")
	_ = s.Store.Notifications.Publish(failCtx, "task:"+r.Task.ID)
}

func (s *Server) workerMaintenance(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	// 各类保留期清理每 10 分钟执行一次；启动后延迟约 3 分钟，与冷启动及 maintenance 全量对账错峰。
	lastPrune := time.Now().Add(-7 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			st, ready := s.storeSnapshot()
			if !ready || st == nil {
				continue
			}
			runCtx := s.hotspotContext(ctx)
			candidates, projected := 0, 0
			steps := maintenanceSteps{report: &s.tasks}
			finish := s.maintenanceStage(runCtx, "worker.maintenance", &steps,
				"projection_candidates", stageValue(func() slog.Value { return slog.IntValue(candidates) }),
				"projected", stageValue(func() slog.Value { return slog.IntValue(projected) }))
			note := steps.note
			if time.Since(lastPrune) >= 10*time.Minute {
				doc, policyErr := s.retentionPolicy(runCtx)
				note("retention-policy", policyErr)
				if policyErr == nil {
					note("worker-retention", st.Tasks.PruneObservations(runCtx, time.Now(), time.Duration(doc.Policy.TaskDays)*24*time.Hour, doc.Policy.MaxRecords))
					note("observation-analysis-retention", s.pruneObservationAnalyses(runCtx, time.Now(), time.Duration(doc.Policy.ObservationDays)*24*time.Hour, doc.Policy.MaxRecords))
					note("audit-retention", s.pruneAudit(runCtx, time.Now(), doc.Policy))
				}
				note("subscription-cache-retention", st.PruneSubscriptionCacheReservations(runCtx, s.Config.Store.Maintenance.Effective().RecordBatch))
				note("laya-host-retention", s.maintainLayaHosting(runCtx, time.Now()))
				note("asset-relay-retention", s.pruneRelaySessions(runCtx, time.Now()))
				cacheCtx, cancelCache := context.WithTimeout(runCtx, 5*time.Second)
				err := st.Lock.Do(cacheCtx, kernelArchiveCacheLock, func(ctx context.Context) error {
					return s.pruneKernelArchives(ctx, 0, "", time.Now())
				})
				cancelCache()
				note("kernel-archive-retention", err)
				note("observation-text-retention", s.pruneTextObservations(runCtx, time.Now()))
				note("ai-usage-retention", s.pruneAIUsageDays(runCtx, time.Now()))
				note("object-health-retention", s.pruneObjectHealthHourly(runCtx, time.Now()))
				lastPrune = time.Now()
			}
			note("worker-communication", s.flushCommunication(runCtx, time.Now(), false))
			_, expireErr := st.Ent.GateAction.Update().Where(gateaction.StatusEQ(gateaction.StatusPending), gateaction.ExpiresAtLT(time.Now())).SetStatus(gateaction.StatusExpired).Save(runCtx)
			note("legacy-action-expiry", expireErr)
			note("legacy-running-orphan-reconcile", s.reconcileOrphanRunningActions(runCtx, time.Now()))
			changed, err := st.Tasks.SweepTransitions(runCtx, time.Now())
			note("worker-leases", err)
			if len(changed) > 0 {
				_ = st.Notifications.Publish(runCtx, "workers")
				for _, id := range changed {
					_ = st.Notifications.Publish(runCtx, "task:"+id)
				}
			}
			ids, projectionErr := st.Tasks.PendingProjections(runCtx, time.Now())
			candidates = len(ids)
			for _, id := range ids {
				if applyErr := s.projectLegacyTask(runCtx, id); applyErr != nil {
					projectionErr = errors.Join(projectionErr, applyErr)
				} else {
					projected++
				}
			}
			note("worker-projection", projectionErr)
			if ctx.Err() == nil {
				var workerErr error
				if steps.err != nil {
					workerErr = fmt.Errorf("%s: %w", strings.Join(steps.failed, ", "), steps.err)
				}
				s.tasks.note("worker.maintenance", workerErr)
			}
			finish()
		}
	}
}

// reconcileOrphanRunningActions 核对已超期但仍为 running 的 GateAction 与 WorkerTask，防止无主孤儿持续阻塞出口换绑。
func (s *Server) reconcileOrphanRunningActions(ctx context.Context, now time.Time) error {
	rows, err := s.Store.Ent.GateAction.Query().
		Where(gateaction.StatusEQ(gateaction.StatusRunning), gateaction.ExpiresAtLT(now)).
		All(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}
	var outErr error
	for _, a := range rows {
		rec, lErr := s.Store.Tasks.Legacy(ctx, a.ID)
		if errors.Is(lErr, taskqueue.ErrNotFound) {
			if uErr := s.Store.Ent.GateAction.UpdateOneID(a.ID).SetStatus(gateaction.StatusExpired).SetError("orphan_task_missing").Exec(ctx); uErr != nil {
				outErr = errors.Join(outErr, uErr)
			}
			continue
		}
		if lErr != nil {
			outErr = errors.Join(outErr, lErr)
			continue
		}
		switch rec.Status {
		case "succeeded", "failed", "expired", "unknown", "cancelled":
			if pErr := s.projectLegacyTask(ctx, rec.Task.ID); pErr != nil {
				outErr = errors.Join(outErr, pErr)
			}
			fresh, gErr := s.Store.Ent.GateAction.Get(ctx, a.ID)
			if gErr == nil && fresh.Status == gateaction.StatusRunning {
				if uErr := s.Store.Ent.GateAction.UpdateOneID(a.ID).SetStatus(gateaction.StatusExpired).SetError("orphan_terminal_task").Exec(ctx); uErr != nil {
					outErr = errors.Join(outErr, uErr)
				}
			}
		}
	}
	return outErr
}

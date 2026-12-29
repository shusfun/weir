package center

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
)

var errNoWorker = errors.New("no_capable_gate")

func (s *Server) workerCandidates(ctx context.Context, kind string, preferred int) ([]int, error) {
	return s.workerCandidatesFor(ctx, kind, contracts.TaskRequirements{PreferredGateID: preferred})
}

func (s *Server) workerCandidatesFor(ctx context.Context, kind string, requirements contracts.TaskRequirements) ([]int, error) {
	if err := requirements.Validate(); err != nil {
		return nil, err
	}
	if !contracts.KnownTask(kind) {
		return nil, errors.New("unknown_task_type")
	}
	if s == nil || s.Store == nil {
		return nil, errNoWorker
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).All(ctx)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		id     int
		load   *float64
		active int
	}
	var ranked []candidate
	for _, g := range gates {
		if !gateOnline(g) || requirements.TargetGateID != 0 && requirements.TargetGateID != g.ID {
			continue
		}
		if kind == contracts.TaskEdgeDiscover && g.Role != gate.RoleScout {
			continue
		}
		caps, e := s.Store.Tasks.Capabilities(ctx, g.ID)
		if errors.Is(e, taskqueue.ErrNotFound) {
			continue
		}
		if e != nil {
			return nil, e
		}
		if caps.Tasks[kind] == contracts.TaskSchemaVersion(kind) {
			active, e := s.Store.Tasks.ActiveCount(ctx, g.ID)
			if e != nil {
				return nil, e
			}
			resource, e := s.workerResources(ctx, g.ID)
			if e != nil {
				return nil, e
			}
			var load *float64
			var resources contracts.WorkerResources
			if resource != nil {
				load = resource.Resources.Load
				resources = resource.Resources
			}
			if !requirements.Matches(g.ID, kind, contracts.TaskSchemaVersion(kind), caps, resources) {
				continue
			}
			ranked = append(ranked, candidate{g.ID, load, active})
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].id == ranked[j].id {
			return false
		}
		if ranked[i].id == requirements.PreferredGateID {
			return true
		}
		if ranked[j].id == requirements.PreferredGateID {
			return false
		}
		if ranked[i].active != ranked[j].active {
			return ranked[i].active < ranked[j].active
		}
		if ranked[i].load != nil && ranked[j].load != nil && *ranked[i].load != *ranked[j].load {
			return *ranked[i].load < *ranked[j].load
		}
		if (ranked[i].load == nil) != (ranked[j].load == nil) {
			return ranked[i].load != nil
		}
		return ranked[i].id < ranked[j].id
	})
	var out []int
	for _, c := range ranked {
		out = append(out, c.id)
	}
	if len(out) == 0 {
		return nil, errNoWorker
	}
	return out, nil
}

func (s *Server) dispatchNetwork(ctx context.Context, kind string, payload any, preferred int) (contracts.SubscriptionFetchResult, int, error) {
	var out contracts.SubscriptionFetchResult
	candidates, err := s.workerCandidates(ctx, kind, preferred)
	if err != nil {
		return out, 0, err
	}
	body, gid, err := s.dispatchWorkerTask(ctx, kind, payload, contracts.TaskRequirements{PreferredGateID: preferred}, candidates)
	if err == nil {
		if uErr := json.Unmarshal(body, &out); uErr != nil {
			err = errors.New("task_result_invalid")
		}
	}
	return out, gid, err
}

func (s *Server) dispatchScoutTask(ctx context.Context, kind string, payload any, preferredScout int) (json.RawMessage, int, error) {
	req := contracts.TaskRequirements{PreferredGateID: preferredScout}
	candidates, err := s.workerCandidatesFor(ctx, kind, req)
	if err != nil {
		return nil, 0, err
	}
	// edge.discover 在 taskqueue 中非可重定位：选定最优在线 scout 后锁定 TargetGateID 与单候选队列入队。
	req.TargetGateID = candidates[0]
	return s.dispatchWorkerTask(ctx, kind, payload, req, candidates[:1])
}

func (s *Server) dispatchEdgeDiscover(ctx context.Context, payload contracts.EdgeDiscoverTask, preferredScout int) (contracts.EdgeDiscoverResult, int, error) {
	var out contracts.EdgeDiscoverResult
	if err := payload.Validate(); err != nil {
		return out, 0, err
	}
	raw, gid, err := s.dispatchScoutTask(ctx, contracts.TaskEdgeDiscover, payload, preferredScout)
	if err != nil {
		return out, gid, err
	}
	if err := contracts.DecodeStrict(raw, &out, 256<<10); err != nil {
		return out, gid, errors.New("edge_discover_result_invalid")
	}
	return out, gid, nil
}

func (s *Server) dispatchWorkerTask(ctx context.Context, kind string, payload any, requirements contracts.TaskRequirements, candidates []int) (json.RawMessage, int, error) {
	var out json.RawMessage
	leased := false
	timeoutError := func() error {
		if kind == contracts.TaskLayaClassify {
			code := "queue_timeout"
			if leased {
				code = "inference_timeout"
			}
			return &contracts.TaskError{Code: code, Origin: "center.dispatchWorkerTask"}
		}
		return context.DeadlineExceeded
	}
	if requirements.Source == "" {
		requirements.Source = networkTaskSource(kind, payload)
	}
	eligible, err := s.workerCandidatesFor(ctx, kind, requirements)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return out, 0, timeoutError()
		}
		return out, 0, err
	}
	allowed := make(map[int]bool, len(eligible))
	for _, id := range eligible {
		allowed[id] = true
	}
	filtered := make([]int, 0, len(candidates))
	for _, id := range candidates {
		if allowed[id] {
			filtered = append(filtered, id)
			delete(allowed, id)
		}
	}
	if len(filtered) == 0 {
		return out, 0, errNoWorker
	}
	candidates = filtered
	raw, err := json.Marshal(payload)
	if err != nil {
		return out, 0, err
	}
	sealed, err := s.Crypto.Encrypt(string(raw))
	if err != nil {
		return out, 0, err
	}
	deadline := time.Now().Add(2 * time.Minute)
	if kind == contracts.TaskLayaClassify {
		if d, ok := ctx.Deadline(); ok {
			deadline = d
		}
	}
	if kind == contracts.TaskLayaInstall || kind == contracts.TaskLayaPrepare {
		deadline = time.Now().Add(30 * time.Minute)
	}
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	now := time.Now()
	if !deadline.After(now) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return out, 0, timeoutError()
	}
	r, err := s.Store.Tasks.Enqueue(ctx, taskqueue.Request{Kind: kind, TraceID: taskTrace(ctx), Key: "worker:" + randomHex(16), Payload: raw, Requirements: requirements, Candidates: candidates, Deadline: deadline}, sealed, now)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return out, 0, timeoutError()
		}
		return out, 0, err
	}
	_ = s.Store.Notifications.Publish(ctx, "workers")
	check := time.NewTicker(time.Second)
	defer check.Stop()
	wake, unsubscribe := s.Store.Notifications.Subscribe("task:" + r.Task.ID)
	defer unsubscribe()
	lastStage := ""
	for {
		current, e := s.Store.Tasks.Get(ctx, r.Task.ID)
		if e != nil {
			if ctx.Err() != nil {
				if time.Now().Before(deadline) {
					_ = s.Store.Tasks.Cancel(context.WithoutCancel(ctx), r.Task.ID)
				}
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					return out, 0, timeoutError()
				}
			}
			return out, 0, e
		}
		if kind == contracts.TaskLayaClassify {
			stage := "等待 VPS 领取 Laya 任务"
			if current.Status == "leased" {
				leased = true
				stage = "VPS 执行 Laya 推理"
				if current.Progress != nil && current.Progress.Stage != "" {
					stage = current.Progress.Stage
				}
			}
			if stage != lastStage {
				jobStep(ctx, stage, time.Until(deadline))
				lastStage = stage
			}
		}
		switch current.Status {
		case "succeeded":
			body, e := s.workerResult(current.Result)
			if e != nil {
				return out, current.GateID, e
			}
			return json.RawMessage(body), current.GateID, nil
		case "failed", "expired", "cancelled", "unknown":
			if current.Status == "expired" {
				return out, current.GateID, timeoutError()
			}
			if kind == contracts.TaskReleaseQuery && current.Error != nil {
				switch current.Error.Code {
				case "release_not_found":
					return out, current.GateID, ghrelease.ErrNotFound
				case "release_rate_limited":
					return out, current.GateID, ghrelease.ErrRateLimited
				default:
					return out, current.GateID, releaseQueryError(current.Error)
				}
			}
			if current.Error != nil {
				return out, current.GateID, current.Error
			}
			return out, current.GateID, errors.New("network_task_" + current.Status)
		}
		select {
		case <-ctx.Done():
			if time.Now().Before(deadline) {
				_ = s.Store.Tasks.Cancel(context.WithoutCancel(ctx), r.Task.ID)
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return out, 0, timeoutError()
			}
			return out, 0, ctx.Err()
		case <-time.After(time.Until(deadline)):
			if time.Now().Before(deadline) {
				_ = s.Store.Tasks.Cancel(context.WithoutCancel(ctx), r.Task.ID)
			}
			return out, 0, timeoutError()
		case <-wake:
		case <-check.C:
		}
	}
}

type releaseTaskError struct {
	msg string
	err *contracts.TaskError
}

func (e releaseTaskError) Error() string { return e.msg }
func (e releaseTaskError) Unwrap() error { return e.err }

func releaseQueryError(taskErr *contracts.TaskError) error {
	labels := map[string]string{
		"release_redirect_rejected":        "发布源重定向被拒绝",
		"release_timeout":                  "发布源请求超时",
		"release_dns_failed":               "发布源域名解析失败",
		"release_address_private":          "发布源地址指向非公网被拒绝",
		"release_tls_failed":               "发布源 TLS 校验失败",
		"release_connection_failed":        "连接发布源失败",
		"release_http_unauthorized":        "发布源鉴权失败（HTTP 401）",
		"release_http_server_error":        "发布源服务异常（HTTP 5xx）",
		"release_http_rejected":            "发布源拒绝请求",
		"release_read_failed":              "读取发布源响应失败",
		"release_response_too_large":       "发布源响应超出大小限制",
		"release_response_invalid":         "发布源响应格式无效",
		"release_query_failed":             "查询发布版本失败",
		"release_query_invalid":            "发布查询参数无效",
		"release_result_invalid":           "发布结果校验失败",
		"release_result_ownership_invalid": "发布结果归属校验失败",
		"release_asset_invalid":            "发布资源校验失败",
		"release_digest_invalid":           "发布校验和无效",
		"release_latest_invalid":           "最新版本信息无效",
		"release_result_too_large":         "发布结果超出大小限制",
		"task_cancelled":                   "任务已取消",
		"task_timeout":                     "任务执行超时",
	}
	if label, ok := labels[taskErr.Code]; ok {
		return releaseTaskError{msg: label + "（" + taskErr.Code + "）", err: taskErr}
	}
	return taskErr
}

// Only registered origins can add a reachability constraint. URLs stay in the
// encrypted payload; scheduling records retain the category, never the URL.
func networkTaskSource(kind string, payload any) string {
	if kind == contracts.TaskReleaseQuery {
		return "github"
	}
	var raw string
	switch request := payload.(type) {
	case contracts.SubscriptionFetchTask:
		raw = request.Credentials.URL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	for _, source := range []struct{ domain, name string }{{"github.com", "github"}, {"githubusercontent.com", "github"}, {"huggingface.co", "huggingface"}, {"hf-mirror.com", "hf_mirror"}, {"modelscope.cn", "modelscope"}} {
		if host == source.domain || strings.HasSuffix(host, "."+source.domain) {
			return source.name
		}
	}
	return ""
}

func (s *Server) fetchSubscription(ctx context.Context, raw, ua string) (subgroup.Response, error) {
	// 草稿解析不创建 Gate 任务，也不与会持久化任务的后台刷新合并。
	if isPreview(ctx) {
		response, err := (subgroup.Fetcher{AllowPrivate: s.AllowPrivateSources}).Get(ctx, raw, ua)
		response.Location = "center-preview"
		return response, err
	}
	// 同一订阅源、同一 UA 的并发拉取合并；不同源即便地址相同也各按自己的首选 Gate 拉取。
	sourceID := subgroup.SourceIDFrom(ctx)
	key := digest(raw + "\x00" + ua + "\x00" + itoa(sourceID))
	started := time.Now().UTC()
	ch := s.sourceFetches.DoChan(key, func() (any, error) {
		// 合并后的拉取不随单个请求取消（保留请求里的值），但随中心关闭取消，避免关闭后仍访问已释放的存储。
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		bg := s.initBGRuntime()
		if bg == nil {
			return nil, context.Canceled
		}
		defer context.AfterFunc(bg, cancel)()
		s.sourceFetchOnce.Do(func() { s.sourceFetchSlots = make(chan struct{}, s.Config.Subscriptions.effective().FetchConcurrency) })
		select {
		case s.sourceFetchSlots <- struct{}{}:
			defer func() { <-s.sourceFetchSlots }()
		case <-work.Done():
			return nil, work.Err()
		}
		route, err := s.sourceFetchRoute(work, sourceID)
		if err != nil {
			return nil, err
		}
		return s.fetchSubscriptionRouted(work, raw, ua, route)
	})
	select {
	case <-ctx.Done():
		return subgroup.Response{}, ctx.Err()
	case result := <-ch:
		recordSubscriptionStage(ctx, 0, subgroup.Stage{Operation: "subscription.fetch_shared", Started: started, Finished: time.Now().UTC()}, "center.fetchSubscription")
		response, _ := result.Val.(subgroup.Response)
		response.Body = append([]byte(nil), response.Body...)
		return response, result.Err
	}
}

func (s *Server) validateNetworkResult(ctx context.Context, r taskqueue.Record, raw json.RawMessage) error {
	var result contracts.SubscriptionFetchResult
	if err := contracts.DecodeStrict(raw, &result, contracts.MaxTaskResult); err != nil {
		return err
	}
	body, err := s.Crypto.Decrypt(r.Ciphertext)
	if err != nil {
		return err
	}
	var limit int64
	switch r.Task.Kind {
	case contracts.TaskSubscriptionFetch:
		var req contracts.SubscriptionFetchTask
		if err = json.Unmarshal([]byte(body), &req); err != nil {
			return err
		}
		limit = req.MaxBytes
	case contracts.TaskReleaseQuery:
		var req contracts.ReleaseQueryTask
		if err = json.Unmarshal([]byte(body), &req); err != nil {
			return err
		}
		limit = req.MaxBytes
		var releases contracts.ReleaseQueryResult
		if err = contracts.DecodeStrict(result.Body, &releases, int(limit)); err != nil {
			return err
		}
		if err = releases.Validate(req); err != nil {
			return err
		}
	default:
		return errors.New("network_task_type_invalid")
	}
	if limit < 1 || limit > 10<<20 || int64(len(result.Body)) > limit || len(result.ContentType) > 256 || len(result.UserInfo) > 4096 || len(result.Title) > 4096 {
		return errors.New("network_result_size_invalid")
	}
	sum := sha256.Sum256(result.Body)
	if hex.EncodeToString(sum[:]) != result.SHA256 {
		return errors.New("network_result_digest_invalid")
	}
	return nil
}

func (s *Server) queryReleases(ctx context.Context, repo, tag string, perPage, page int) (out []ghrelease.Release, err error) {
	finish := operationStage(ctx, "update.releases.query", "repository", repo, "page", page)
	defer func() { finish(err) }()
	query := contracts.ReleaseQueryTask{Repository: repo, Tag: tag, PerPage: perPage, Page: page, MaxBytes: 8 << 20}
	if err := query.Validate(); err != nil {
		return nil, err
	}
	result, _, err := s.dispatchNetwork(ctx, contracts.TaskReleaseQuery, query, 0)
	if err != nil {
		return nil, err
	}
	var response contracts.ReleaseQueryResult
	if err = contracts.DecodeStrict(result.Body, &response, 8<<20); err != nil {
		return nil, err
	}
	if err = response.Validate(query); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(response.Releases)
	if err != nil {
		return nil, err
	}
	var releases []ghrelease.Release
	if err = json.Unmarshal(raw, &releases); err != nil {
		return nil, err
	}
	if repo == "XTLS/Xray-core" || repo == "MetaCubeX/mihomo" || repo == "SagerNet/sing-box" || repo == "shusfun/weir" {
		for _, release := range releases {
			if repo == "shusfun/weir" && !strings.HasPrefix(release.Tag, "sing-box-v") {
				continue
			}
			_, observeErr := s.enqueueObservation(ctx, observationInput{Point: "kernel.release", Resource: repo, Identity: release.Tag, Text: release.Body, Origin: "center.queryReleases"})
			s.tasks.note("observation-producer", observeErr)
		}
	}
	return releases, nil
}

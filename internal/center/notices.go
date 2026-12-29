package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/internal/layahost"
	"github.com/shusfun/weir/internal/selfupdate"
	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"
)

// 管理员通知：中心按当前状态算出要处理的问题，只给管理员看。问题解决后自然消失；
// 忽略按问题 id 记在该管理员名下，同一问题不再提示（问题变了 id 也变，会重新提示）。

const maxDismissedNotices = 500

// Notice 是一条通知。Action 是页面上的处理按钮。
type Notice struct {
	ID          string         `json:"id"`
	Level       string         `json:"level"` // warn / info
	Title       string         `json:"title"`
	Detail      string         `json:"detail,omitempty"`
	Action      *NoticeAction  `json:"action,omitempty"`
	Extra       map[string]any `json:"extra,omitempty"`
	Dismissed   bool           `json:"dismissed,omitempty"`
	DismissedAt *time.Time     `json:"dismissed_at,omitempty"`
}

// NoticeAction：kind 为 fetch_kernel（下载推荐版本）、open（跳转页面）、update（打开版本更新）、renew（就地续费）。
type NoticeAction struct {
	Kind              string  `json:"kind"`
	Label             string  `json:"label"`
	Kernel            string  `json:"kernel,omitempty"`
	Version           string  `json:"version,omitempty"`
	To                string  `json:"to,omitempty"`
	TargetType        string  `json:"target_type,omitempty"`
	TargetID          *int    `json:"target_id,omitempty"`
	ExpectedExpiresAt *string `json:"expected_expires_at,omitempty"`
	RenewalCycle      *string `json:"renewal_cycle,omitempty"`
	CanQuickRenew     *bool   `json:"can_quick_renew,omitempty"`
}

func (s *Server) noticeRoutes(admin *gin.RouterGroup) {
	s.onboardingRoutes(admin)
	admin.GET("/notices", s.listNotices)
	admin.POST("/notices/:id/dismiss", s.dismissNotice)
	admin.POST("/notices/:id/undismiss", s.undismissNotice)
	admin.GET("/kernels/:kernel/recommended", s.recommendedHandler)
}

func dismissKey(uid int) string { return fmt.Sprintf("notice-dismissed:%d", uid) }

func parseTimestampMillis(raw any) int64 {
	switch v := raw.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
	case string:
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			return t.UTC().UnixMilli()
		}
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t.UTC().UnixMilli()
		}
	}
	return 0
}

func parseDismissedTimestamps(value map[string]any) map[string]int64 {
	out := make(map[string]int64, len(value))
	for k, raw := range value {
		out[k] = parseTimestampMillis(raw)
	}
	return out
}

func evictOldestTimestampEntries(entries map[string]int64, limit int, keepKey string) {
	if len(entries) <= limit {
		return
	}
	type item struct {
		key string
		ts  int64
	}
	list := make([]item, 0, len(entries))
	for k, ts := range entries {
		if k == keepKey {
			continue
		}
		list = append(list, item{key: k, ts: ts})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].ts != list[j].ts {
			return list[i].ts < list[j].ts
		}
		return list[i].key < list[j].key
	})
	removeCount := len(entries) - limit
	for i := 0; i < removeCount && i < len(list); i++ {
		delete(entries, list[i].key)
	}
}

func (s *Server) dismissedRecords(ctx context.Context, uid int) (map[string]int64, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(dismissKey(uid))).Only(ctx)
	if ent.IsNotFound(err) {
		return map[string]int64{}, nil
	}
	if err != nil {
		return nil, err
	}
	return parseDismissedTimestamps(row.Value), nil
}

func (s *Server) dismissed(ctx context.Context, uid int) map[string]bool {
	out := map[string]bool{}
	records, err := s.dismissedRecords(ctx, uid)
	if err != nil {
		return out
	}
	for k := range records {
		out[k] = true
	}
	return out
}

func (s *Server) dismissNotice(c *gin.Context) {
	id := c.Param("id")
	if id == "" || len(id) > 200 {
		failure(c, 400, "invalid_id")
		return
	}
	ctx := c.Request.Context()
	uid := c.GetInt("user_id")
	nowMillis := time.Now().UTC().UnixMilli()
	err := s.Store.Lock.Do(ctx, "notice-dismiss:"+itoa(uid), func(ctx context.Context) error {
		records, err := s.dismissedRecords(ctx, uid)
		if err != nil {
			return err
		}
		records[id] = nowMillis
		evictOldestTimestampEntries(records, maxDismissedNotices, id)
		value := make(map[string]any, len(records))
		for k, ts := range records {
			value[k] = ts
		}
		return s.Store.Ent.Setting.Create().SetKey(dismissKey(uid)).SetValue(value).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
	})
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "notice.dismiss", "notice:"+id, "ok")
	c.JSON(200, gin.H{"ok": true, "id": id, "dismissed": true})
}

func (s *Server) undismissNotice(c *gin.Context) {
	id := c.Param("id")
	if id == "" || len(id) > 200 {
		failure(c, 400, "invalid_id")
		return
	}
	ctx := c.Request.Context()
	uid := c.GetInt("user_id")
	err := s.Store.Lock.Do(ctx, "notice-dismiss:"+itoa(uid), func(ctx context.Context) error {
		records, err := s.dismissedRecords(ctx, uid)
		if err != nil {
			return err
		}
		if _, exists := records[id]; !exists {
			return nil
		}
		delete(records, id)
		value := make(map[string]any, len(records))
		for k, ts := range records {
			value[k] = ts
		}
		return s.Store.Ent.Setting.Create().SetKey(dismissKey(uid)).SetValue(value).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
	})
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "notice.undismiss", "notice:"+id, "ok")
	c.JSON(200, gin.H{"ok": true, "id": id, "dismissed": false})
}

func (s *Server) listNotices(c *gin.Context) {
	ctx := c.Request.Context()
	finish := operationStage(s.hotspotContext(ctx), "admin.notices")
	defer finish(nil)
	skip, _ := s.dismissedRecords(ctx, c.GetInt("user_id"))
	includeDismissed := c.Query("include_dismissed") == "1" || strings.EqualFold(c.Query("include_dismissed"), "true")
	all := s.notices(ctx)
	out := []Notice{}
	dismissedCount := 0
	for _, n := range all {
		if ts, ok := skip[n.ID]; ok {
			dismissedCount++
			if includeDismissed {
				n.Dismissed = true
				if ts > 0 {
					at := time.UnixMilli(ts).UTC()
					n.DismissedAt = &at
				}
				out = append(out, n)
			}
			continue
		}
		out = append(out, n)
	}
	c.JSON(200, gin.H{"notices": out, "dismissed": dismissedCount})
}

type recommendationSnapshot struct {
	Rec          Recommendation `json:"rec"`
	CheckedAt    time.Time      `json:"checked_at"`
	Error        string         `json:"error,omitempty"`
	Code         string         `json:"code,omitempty"`
	NonRetryable bool           `json:"non_retryable,omitempty"`
}

const (
	recommendationInterval   = 30 * time.Minute
	retryableRecommendErrTTL = 10 * time.Minute
	nonRetryableRecommendTTL = 6 * time.Hour
)

// recommendErrTTL 决定查询失败后多久再查：暂态错误与「还没有能执行查询的 VPS」都短（接入 VPS 后很快恢复），
// 其余确定性错误（响应超限、格式无效等）长，避免后台空转。
func recommendErrTTL(code string, retryable bool) time.Duration {
	if retryable || code == "no_capable_gate" {
		return retryableRecommendErrTTL
	}
	return nonRetryableRecommendTTL
}

// releaseErrDetail 给出错误详情；底层错误只是错误码本身时不重复，控制台按错误码显示中文说明即可。
func releaseErrDetail(prefix string, err error, code string) string {
	msg := redact(err.Error())
	if msg == code {
		return ""
	}
	return prefix + msg
}

type recommendedErrorCache struct {
	Message   string `json:"message"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

type cachedReleaseError struct {
	message   string
	code      string
	retryable bool
}

func (e cachedReleaseError) Error() string { return e.message }

// classifyReleaseErr 将上游版本查询错误归一到固定错误码与可重试标记，
// 使确定性错误（响应超限、格式无效、未找到等）不会再被当成暂态故障无限重试。
func classifyReleaseErr(err error) (code string, retryable bool) {
	if err == nil {
		return "upstream_unavailable", true
	}
	var cached cachedReleaseError
	if errors.As(err, &cached) {
		if cached.code == "" {
			return "upstream_unavailable", cached.retryable
		}
		return cached.code, cached.retryable
	}
	var taskErr *contracts.TaskError
	if errors.As(err, &taskErr) && taskErr.Code != "" {
		return taskErr.Code, taskErr.Retryable
	}
	switch {
	case errors.Is(err, errNoWorker):
		return "no_capable_gate", false
	case errors.Is(err, ghrelease.ErrResponseTooLarge):
		return "release_response_too_large", false
	case errors.Is(err, ghrelease.ErrResponseInvalid):
		return "release_response_invalid", false
	case errors.Is(err, ghrelease.ErrNotFound):
		return "release_not_found", false
	case errors.Is(err, ghrelease.ErrRateLimited):
		return "release_rate_limited", true
	case errors.Is(err, ghrelease.ErrReadFailed):
		return "release_read_failed", true
	case errors.Is(err, context.DeadlineExceeded):
		return "release_timeout", true
	case errors.Is(err, context.Canceled):
		return "task_cancelled", false
	}
	var statusErr ghrelease.StatusError
	if errors.As(err, &statusErr) {
		switch {
		case statusErr.Code == 401:
			return "release_http_unauthorized", false
		case statusErr.Code >= 500 && statusErr.Code <= 599:
			return "release_http_server_error", true
		default:
			return "release_http_rejected", false
		}
	}
	return "upstream_unavailable", true
}

type recommendationRuntime struct {
	mu             sync.Mutex
	snapshots      map[string]recommendationSnapshot
	running        map[string]bool
	lifetime       context.Context
	layaKey        string
	layaAt         time.Time
	layaRun        bool
	layaWait       chan struct{}
	layaGeneration uint64
}

var recommendationRuntimes sync.Map // weak.Pointer[Server] -> *recommendationRuntime

func (s *Server) recommendationRuntime() *recommendationRuntime {
	key := weak.Make(s)
	if existing, ok := recommendationRuntimes.Load(key); ok {
		return existing.(*recommendationRuntime)
	}
	state := &recommendationRuntime{snapshots: map[string]recommendationSnapshot{}, running: map[string]bool{}}
	actual, loaded := recommendationRuntimes.LoadOrStore(key, state)
	if !loaded {
		runtime.AddCleanup(s, func(key weak.Pointer[Server]) { recommendationRuntimes.Delete(key) }, key)
	}
	return actual.(*recommendationRuntime)
}

// StartRecommendationRefresher ties periodic refresh to the center lifetime.
func (s *Server) StartRecommendationRefresher(ctx context.Context) {
	state := s.recommendationRuntime()
	state.mu.Lock()
	if state.lifetime != nil {
		state.mu.Unlock()
		return
	}
	state.lifetime = ctx
	state.mu.Unlock()
	if !s.startBG(func(bg context.Context) {
		loopCtx, cancel := context.WithCancel(bg)
		stopAfter := context.AfterFunc(ctx, cancel)
		defer func() {
			stopAfter()
			cancel()
		}()
		tick := time.NewTicker(recommendationInterval)
		defer tick.Stop()
		for loopCtx.Err() == nil {
			for _, kernel := range kernels.Names {
				s.triggerRecommendation(kernel)
			}
			select {
			case <-loopCtx.Done():
				return
			case <-tick.C:
			}
		}
	}) {
		state.mu.Lock()
		state.lifetime = nil
		state.mu.Unlock()
	}
}

func (s *Server) triggerRecommendation(kernel string) {
	state := s.recommendationRuntime()
	state.mu.Lock()
	if state.running[kernel] {
		state.mu.Unlock()
		return
	}
	if snap, has := state.snapshots[kernel]; has && snap.NonRetryable && time.Since(snap.CheckedAt) < recommendErrTTL(snap.Code, false) {
		state.mu.Unlock()
		return
	}
	state.running[kernel] = true
	parent := state.lifetime
	state.mu.Unlock()
	if !s.startBG(func(bg context.Context) {
		defer func() {
			state.mu.Lock()
			delete(state.running, kernel)
			state.mu.Unlock()
		}()
		base := bg
		var stopParent func() bool
		var cancelBase context.CancelFunc
		if parent != nil {
			base, cancelBase = context.WithCancel(bg)
			stopParent = context.AfterFunc(parent, cancelBase)
			defer func() {
				stopParent()
				cancelBase()
			}()
		}
		timeoutCtx, cancel := context.WithTimeout(base, 45*time.Second)
		defer cancel()
		runCtx, stopWatch := cancelOnStop(timeoutCtx, s.events.stopped())
		defer stopWatch()
		if _, ready := s.storeSnapshot(); !ready || runCtx.Err() != nil {
			return
		}
		rec, err := s.recommended(runCtx, kernel)
		snap := recommendationSnapshot{Rec: rec, CheckedAt: time.Now().UTC()}
		state.mu.Lock()
		if err != nil {
			code, retryable := classifyReleaseErr(err)
			snap.Rec = state.snapshots[kernel].Rec
			snap.Error = redact(err.Error())
			snap.Code = code
			snap.NonRetryable = !retryable
		}
		state.snapshots[kernel] = snap
		state.mu.Unlock()
	}) {
		state.mu.Lock()
		delete(state.running, kernel)
		state.mu.Unlock()
	}
}

func (s *Server) readRecommendation(kernel string) (Recommendation, error) {
	state := s.recommendationRuntime()
	state.mu.Lock()
	snap, available := state.snapshots[kernel]
	state.mu.Unlock()
	due := !available ||
		(!snap.NonRetryable && time.Since(snap.CheckedAt) >= recommendationInterval) ||
		(snap.NonRetryable && time.Since(snap.CheckedAt) >= recommendErrTTL(snap.Code, false))
	if due {
		s.triggerRecommendation(kernel)
	}
	if !available {
		return Recommendation{}, errChecking
	}
	if snap.Error != "" {
		if snap.NonRetryable {
			return snap.Rec, cachedReleaseError{message: snap.Error, code: snap.Code, retryable: false}
		}
		return snap.Rec, errors.New(snap.Error)
	}
	return snap.Rec, nil
}

var errChecking = errors.New("推荐版本尚未查询")

// notices 计算当前要处理的问题。
func (s *Server) notices(ctx context.Context) []Notice {
	var out []Notice
	rules, alertErr := s.alertRules(ctx)
	if alertErr == nil {
		var conditions []alertCondition
		conditions, alertErr = s.alertConditions(ctx, time.Now(), rules)
		if alertErr == nil {
			alertItems := alertNotices(conditions, rules)
			s.enrichExpiryNoticeActions(ctx, alertItems)
			out = append(out, alertItems...)
		}
	}
	if alertErr != nil {
		out = append(out, Notice{ID: "alerts-unavailable", Level: "warn", Title: "运维提醒状态未知", Detail: "暂时无法读取提醒状态。"})
	}
	d, driverErr := s.drivers(ctx)
	if driverErr != nil {
		s.tasks.note("driver-read", driverErr)
		slog.WarnContext(ctx, "read drivers for notices failed", "err", sanitizeReasonError(driverErr))
		out = append(out, Notice{ID: "drivers-unavailable", Level: "warn", Title: "内核驱动状态未知", Detail: "无法读取已保存的内核驱动。"})
	} else {
		s.tasks.note("driver-read", nil)
	}
	arches := s.kernelArches(ctx, "")
	defaults := s.kernelDefaults(ctx)
	for _, kernel := range kernels.Names {
		versions, catalogErr := s.kernelVersions(ctx, kernel)
		if catalogErr != nil {
			out = append(out, Notice{ID: "kernel-catalog:" + kernel, Level: "warn", Title: kernelTitle(kernel) + " 发行档案状态未知", Detail: "无法读取已保存的版本档案。", Action: &NoticeAction{Kind: "open", Label: "去内核页", To: "/kernels"}})
			continue
		}
		for _, arch := range arches {
			prepared := false
			for _, version := range versions {
				if s.kernelPrepared(ctx, kernel, version, arch) == nil {
					prepared = true
					break
				}
			}
			if prepared {
				continue
			}
			n := Notice{ID: "kernel-missing:" + kernel + ":" + arch, Level: "warn", Title: fmt.Sprintf("%s 还没有 %s 版本", kernelTitle(kernel), arch)}
			switch kernel {
			case "mihomo":
				n.Detail = "中心用它检查生成的 Clash 订阅；没有时订阅检查显示「未知」。"
			default:
				n.Detail = "建节点和实测需要固定的发行来源与摘要；VPS 下载并校验成功后才能应用配置。"
			}
			rec, err := s.readRecommendation(kernel)
			if err == nil && rec.Version != "" {
				n.Action = &NoticeAction{Kind: "fetch_kernel", Label: "下载推荐版本 " + rec.Version, Kernel: kernel, Version: rec.Version}
				n.Extra = map[string]any{"reason": rec.Reason}
			} else {
				n.Action = &NoticeAction{Kind: "open", Label: "去内核页", To: "/kernels"}
				if err == errChecking {
					n.Extra = map[string]any{"reason": "推荐版本尚未查询"}
				} else if err != nil {
					n.Extra = map[string]any{"reason": "无法读取推荐版本：" + err.Error()}
				} else if rec.Reason != "" {
					n.Extra = map[string]any{"reason": rec.Reason}
				}
			}
			out = append(out, n)
		}
		// 有默认版本、推荐版本更新时提示一条（升级会切换 VPS 上的内核，只建议、不自动做）
		if cur := defaults[kernel]; cur != "" {
			rec, err := s.readRecommendation(kernel)
			if err == nil && rec.Version != "" {
				if cmp, cmpErr := kernels.CompareVersionsStrict(rec.Version, cur); cmpErr != nil {
					slog.WarnContext(ctx, "skipping kernel update notice with invalid version", "kernel", kernel, "recommended", rec.Version, "current", cur, "err", sanitizeReasonError(cmpErr))
				} else if cmp > 0 {
					out = append(out, Notice{ID: "kernel-update:" + kernel + ":" + rec.Version, Level: "info", Title: fmt.Sprintf("%s 建议更新到 %s", kernelTitle(kernel), rec.Version),
						Detail: "当前默认 " + cur + "。" + rec.Reason + "。", Action: &NoticeAction{Kind: "open", Label: "去内核页", To: "/kernels"}})
				}
			}
		}
		if kernel == "mihomo" || driverErr != nil {
			continue
		}
		for _, v := range versions {
			if _, _, err := d.Select(kernel, v); err != nil {
				out = append(out, Notice{ID: "driver-missing:" + kernel + ":" + v, Level: "warn", Title: fmt.Sprintf("%s %s 没有适用的驱动", kernelTitle(kernel), v),
					Detail: "这个版本不能设为默认，也不能给 VPS 用；可以在驱动页新增，或让 dsh 起草一份。", Action: &NoticeAction{Kind: "open", Label: "去驱动页", To: "/kernels?tab=drivers"}})
			}
		}
	}
	check := s.updateCheckSnapshot()
	for _, r := range check.Releases {
		if r.Unavailable != "" {
			continue
		}
		if buildinfo.Release() && selfupdate.Compare(r.Version, buildinfo.Version) > 0 {
			detail := "当前 " + buildinfo.Version + "。"
			if check.Stale {
				detail += "检查结果已过期，请重新检查。"
			}
			out = append(out, Notice{ID: "weir-update:" + r.Version, Level: "info", Title: "Weir 有新版本 " + r.Version, Detail: detail, Action: &NoticeAction{Kind: "update", Label: "查看并更新"}})
		}
		break
	}
	out = append(out, s.layaIdleNotices(ctx)...)
	out = append(out, s.edgeNoSpareNotices(ctx)...)
	if free, ok := diskFree(s.dataDir()); ok && free < 1<<30 {
		out = append(out, Notice{ID: fmt.Sprintf("disk-low:%d", free>>28), Level: "warn", Title: "数据目录剩余空间不足 1 GB", Detail: fmt.Sprintf("%s 还剩 %.1f GB；内核缓存与备份需要空间。", s.dataDir(), float64(free)/(1<<30))})
	}
	return out
}

func (s *Server) edgeNoSpareNotices(ctx context.Context) []Notice {
	alerts := s.activeEdgeNoSpareAlerts(ctx)
	if len(alerts) == 0 {
		return nil
	}
	out := make([]Notice, 0, len(alerts))
	for _, a := range alerts {
		name := firstNonEmpty(a.PoolName, "入口池 #"+itoa(a.PoolID))
		out = append(out, Notice{
			ID:     edgeNoSpareAlertKey(a.PoolID),
			Level:  "warn",
			Title:  fmt.Sprintf("优选入口池「%s」仅剩唯一活跃候选且已劣化", name),
			Detail: fmt.Sprintf("候选 %s 触发自动隔离条件，但池内暂无健康影子备胎；已维持当前通路不断流，请尽快补充或晋升健康候选。", a.CandidateCode),
			Action: &NoticeAction{Kind: "open", Label: "去优选入口池", To: "/edge-pools"},
			Extra:  map[string]any{"kind": "edge_no_spare", "edge_pool_id": a.PoolID, "candidate_code": a.CandidateCode},
		})
	}
	return out
}

func (s *Server) certExpiryNotices(ctx context.Context) []Notice {
	conditions, err := s.certificateAlertConditions(ctx, time.Now())
	if err != nil {
		return nil
	}
	return alertNotices(conditions, defaultAlertRules())
}

func (s *Server) enrichExpiryNoticeActions(ctx context.Context, items []Notice) {
	var gateIDs, exitIDs []int
	for _, n := range items {
		kind, _ := n.Extra["kind"].(string)
		objID, ok := n.Extra["object_id"].(int)
		if !ok || objID <= 0 {
			continue
		}
		switch kind {
		case alertGateExpiry:
			gateIDs = append(gateIDs, objID)
		case alertExitExpiry:
			exitIDs = append(exitIDs, objID)
		}
	}
	gates := map[int]*ent.Gate{}
	if len(gateIDs) > 0 {
		if rows, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(dedupe(gateIDs)...)).
			Select(gate.FieldID, gate.FieldExpiresAt, gate.FieldRenewalCycle).All(ctx); err == nil {
			for _, g := range rows {
				gates[g.ID] = g
			}
		}
	}
	exits := map[int]*ent.Exit{}
	if len(exitIDs) > 0 {
		if rows, err := s.Store.Ent.Exit.Query().Where(entexit.IDIn(dedupe(exitIDs)...)).
			Select(entexit.FieldID, entexit.FieldExpiresAt, entexit.FieldRenewalCycle).All(ctx); err == nil {
			for _, e := range rows {
				exits[e.ID] = e
			}
		}
	}
	buildRenewAction := func(targetType string, id int, expiresAt *time.Time, cycle, to string) *NoticeAction {
		expStr := ""
		if expiresAt != nil {
			expStr = expiresAt.UTC().Format(time.RFC3339Nano)
		}
		canQuick := cycle != ""
		targetID := id
		return &NoticeAction{
			Kind:              "renew",
			Label:             "续费",
			To:                to,
			TargetType:        targetType,
			TargetID:          &targetID,
			ExpectedExpiresAt: &expStr,
			RenewalCycle:      &cycle,
			CanQuickRenew:     &canQuick,
		}
	}
	for i := range items {
		kind, _ := items[i].Extra["kind"].(string)
		objID, ok := items[i].Extra["object_id"].(int)
		if !ok || objID <= 0 {
			continue
		}
		to := ""
		if items[i].Action != nil {
			to = items[i].Action.To
		}
		switch kind {
		case alertGateExpiry:
			if g := gates[objID]; g != nil {
				items[i].Action = buildRenewAction("gate", g.ID, g.ExpiresAt, g.RenewalCycle, to)
			}
		case alertExitExpiry:
			if e := exits[objID]; e != nil {
				items[i].Action = buildRenewAction("exit", e.ID, e.ExpiresAt, e.RenewalCycle, to)
			}
		}
	}
}

func (s *Server) layaIdleNotices(ctx context.Context) []Notice {
	configured, _, err := s.readLayaSettings(ctx)
	if err != nil || configured.Enabled {
		return nil
	}
	now := time.Now()
	var readyNames []string
	var firstGateID int
	centerRunning := false
	if doc, err := s.layaHostDeployment(); err == nil {
		centerRunning = s.centerLayaRunning(ctx, doc)
		if centerRunning {
			readyNames = append(readyNames, "中心本机")
		}
	}
	if gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).All(ctx); err == nil {
		for _, g := range gates {
			if !gateOnline(g) || colocated(g) {
				continue
			}
			obs, obsErr := s.gateLayaObservation(ctx, g.ID)
			if obsErr == nil && freshObservation(obs.ObservedAt, now, 2*time.Minute) && obs.State == "available" {
				readyNames = append(readyNames, "VPS「"+g.Name+"」")
				if firstGateID == 0 {
					firstGateID = g.ID
				}
			}
		}
	}
	if len(readyNames) == 0 {
		return nil
	}
	level := "info"
	detail := fmt.Sprintf("检测到 %s 已有运行中的 Laya，但尚未在接入设置中实测启用。", strings.Join(readyNames, "、"))
	if s.dshSettings(ctx).AutoAnalyze {
		level = "warn"
		detail = fmt.Sprintf("检测到 %s 已有运行中的 Laya，但尚未实测启用；dsh 自动分析正在等待 Laya 初筛结果。", strings.Join(readyNames, "、"))
	}
	to := "/system?setting=laya"
	label := "去实测启用"
	if !centerRunning && firstGateID > 0 {
		to = fmt.Sprintf("/gates?gate=%d&detail_tab=laya", firstGateID)
		label = "去 VPS 实测启用"
	}
	return []Notice{{
		ID:     "laya-deployed-disabled",
		Level:  level,
		Title:  "Laya 已部署运行，但尚未启用",
		Detail: detail,
		Action: &NoticeAction{Kind: "open", Label: label, To: to},
	}}
}

func (s *Server) centerLayaRunning(ctx context.Context, doc layahost.Deployment) bool {
	state := s.recommendationRuntime()
	key := strings.Join([]string{s.Config.LayaHost.Directory, s.Config.LayaHost.Socket, doc.Version, doc.Spec.Digest}, "\x00")
	for {
		state.mu.Lock()
		if state.layaKey == key && state.layaAt.After(time.Time{}) && time.Since(state.layaAt) < 30*time.Second {
			running := state.layaRun
			state.mu.Unlock()
			return running
		}
		if wait := state.layaWait; wait != nil {
			state.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return false
			}
		}
		wait := make(chan struct{})
		state.layaWait = wait
		generation := state.layaGeneration
		state.mu.Unlock()
		probeCtx, cancel := context.WithTimeout(ctx, time.Second)
		status, err := s.layaHostCall(probeCtx, doc, "status")
		cancel()
		running := err == nil && status.Status.State == laya.StateRunning
		state.mu.Lock()
		if err == nil && ctx.Err() == nil && state.layaGeneration == generation {
			state.layaKey, state.layaAt, state.layaRun = key, time.Now(), running
		}
		if state.layaWait == wait {
			state.layaWait = nil
		}
		close(wait)
		state.mu.Unlock()
		return running
	}
}

type Recommendation struct {
	Version string `json:"version"`
	Reason  string `json:"reason"`
	Latest  string `json:"latest"`
	// LatestDriver 是最新版有没有适用驱动（没有时为空）。
	LatestDriver string `json:"latest_driver"`
}

const recommendAge = 14 * 24 * time.Hour

// recommended：只在「有适用驱动、样例配置能生成」的版本里选，比较发布满 14 天的版本，
// 按需要的架构的下载量排序，并避开驱动声明不兼容的搭配。
func (s *Server) recommended(ctx context.Context, kernel string) (Recommendation, error) {
	key := "kernel-recommend:" + kernel
	if raw, ok, _ := s.Store.KV.Get(ctx, key); ok {
		var r Recommendation
		if err := json.Unmarshal([]byte(raw), &r); err != nil { // json-err-tolerated: treat corrupt kernel recommendation cache as cache miss
			slog.WarnContext(ctx, "decode cached kernel recommendation failed", "kernel", kernel, "err", sanitizeReasonError(err))
		} else {
			return r, nil
		}
	}
	if raw, ok, _ := s.Store.KV.Get(ctx, key+":error"); ok {
		var cached recommendedErrorCache
		if err := json.Unmarshal([]byte(raw), &cached); err != nil { // json-err-tolerated: treat corrupt kernel recommendation error cache as cache miss
			slog.WarnContext(ctx, "decode cached kernel recommendation error failed", "kernel", kernel, "err", sanitizeReasonError(err))
		} else if cached.Message != "" {
			return Recommendation{}, cachedReleaseError{message: cached.Message, code: cached.Code, retryable: cached.Retryable}
		}
	}
	list, err := s.fetcher().Releases(ctx, kernel)
	if err != nil {
		code, retryable := classifyReleaseErr(err)
		entry, marshalErr := json.Marshal(recommendedErrorCache{Message: redact(err.Error()), Code: code, Retryable: retryable})
		if marshalErr != nil { // json-err-tolerated: best-effort recommendation error cache write; original error is still returned
			slog.WarnContext(ctx, "encode kernel recommendation error cache failed", "kernel", kernel, "err", sanitizeReasonError(marshalErr))
		} else {
			_ = s.Store.KV.Set(ctx, key+":error", string(entry), recommendErrTTL(code, retryable))
		}
		return Recommendation{}, err
	}
	d, err := s.drivers(ctx)
	if err != nil {
		return Recommendation{}, err
	}
	arches := s.kernelArches(ctx, kernel)
	var rec Recommendation
	if len(list) > 0 {
		rec.Latest = list[0].Version
		if drv, _, err := d.Select(kernel, list[0].Version); err == nil || kernel == "mihomo" {
			rec.LatestDriver = drv.Name
		}
	}
	type cand struct {
		v         string
		downloads int64
	}
	var cands []cand
	for _, r := range list {
		if time.Since(r.PublishedAt) < recommendAge {
			continue
		}
		if kernel != "mihomo" {
			drv, full, err := d.Select(kernel, r.Version)
			if err != nil || !sampleRenders(drv, full) {
				continue
			}
			why, incErr := s.incompatible(ctx, drv, kernel, r.Version)
			if incErr != nil {
				return Recommendation{}, incErr
			}
			if why != "" {
				continue
			}
		}
		var n int64
		for _, a := range arches {
			n += r.Downloads[a]
		}
		cands = append(cands, cand{r.Version, n})
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].downloads > cands[j].downloads })
	if len(cands) == 0 && len(list) > 0 {
		rec.Reason = "没有发布满 14 天、有适用驱动的版本，请在内核页手动选择"
	}
	if len(cands) > 0 {
		rec.Version = cands[0].v
		rec.Reason = fmt.Sprintf("发布满 14 天、有适用驱动的版本里下载量最高（%s：%d 次）", strings.Join(arches, "+"), cands[0].downloads)
		if kernel == "sing-box" {
			rec.Reason += "；下载量取上游 SagerNet/sing-box"
		}
	}
	if b, err := json.Marshal(rec); err == nil {
		_ = s.Store.KV.Set(ctx, key, string(b), recommendationInterval)
	}
	return rec, nil
}

// sampleRenders：驱动的每个方案都能生成样例配置（不调用内核程序）。
func sampleRenders(drv kernelconf.Driver, full string) bool {
	if len(drv.Presets) == 0 {
		return false
	}
	for _, p := range drv.Presets {
		if _, err := samplePreset(drv, full, Preset{Preset: p, Kernel: drv.Kernel}, "/weir-sample-certs"); err != nil {
			return false
		}
	}
	return true
}

func (s *Server) recommendedHandler(c *gin.Context) {
	kernel := c.Param("kernel")
	if !validKernel(kernel) {
		failure(c, 404, "kernel_not_found")
		return
	}
	rec, err := s.recommended(c.Request.Context(), kernel)
	if err != nil {
		_ = c.Error(err)
		code, retryable := classifyReleaseErr(err)
		failDetail(c, 502, code, releaseErrDetail("无法读取上游版本：", err, code), gin.H{"retryable": retryable})
		return
	}
	ctx := c.Request.Context()
	base := s.explicitDefault(ctx, kernel)
	if base == "" {
		base = s.newestAnyArch(ctx, kernel)
	}
	cached := rec.Version != ""
	for _, arch := range s.kernelArches(ctx, kernel) {
		if err := s.kernelPrepared(ctx, kernel, rec.Version, arch); err != nil {
			cached = false
		}
	}
	update := false
	if base != "" && rec.Version != "" {
		if cmp, cmpErr := kernels.CompareVersionsStrict(rec.Version, base); cmpErr != nil {
			slog.WarnContext(ctx, "invalid version comparing kernel recommendation", "kernel", kernel, "recommended", rec.Version, "current", base, "err", sanitizeReasonError(cmpErr))
		} else {
			update = cmp > 0
		}
	}
	c.JSON(200, gin.H{"recommended": rec, "arch": runtime.GOARCH, "current": base, "cached": cached,
		"update": update})
}

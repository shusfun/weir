package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/internal/layahost"
	"github.com/shusfun/weir/internal/selfupdate"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/laya"
)

// 管理员通知：中心按当前状态算出要处理的问题，只给管理员看。问题解决后自然消失；
// 忽略按问题 id 记在该管理员名下，同一问题不再提示（问题变了 id 也变，会重新提示）。

// Notice 是一条通知。Action 是页面上的处理按钮。
type Notice struct {
	ID     string         `json:"id"`
	Level  string         `json:"level"` // warn / info
	Title  string         `json:"title"`
	Detail string         `json:"detail,omitempty"`
	Action *NoticeAction  `json:"action,omitempty"`
	Extra  map[string]any `json:"extra,omitempty"`
}

// NoticeAction：kind 为 fetch_kernel（下载推荐版本）、open（跳转页面）、update（打开版本更新）。
type NoticeAction struct {
	Kind    string `json:"kind"`
	Label   string `json:"label"`
	Kernel  string `json:"kernel,omitempty"`
	Version string `json:"version,omitempty"`
	To      string `json:"to,omitempty"`
}

func (s *Server) noticeRoutes(admin *gin.RouterGroup) {
	s.onboardingRoutes(admin)
	admin.GET("/notices", s.listNotices)
	admin.POST("/notices/:id/dismiss", s.dismissNotice)
	admin.GET("/kernels/:kernel/recommended", s.recommendedHandler)
}

func dismissKey(uid int) string { return fmt.Sprintf("notice-dismissed:%d", uid) }

func (s *Server) dismissed(ctx context.Context, uid int) map[string]bool {
	out := map[string]bool{}
	if row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(dismissKey(uid))).Only(ctx); err == nil {
		for k := range row.Value {
			out[k] = true
		}
	}
	return out
}

func (s *Server) dismissNotice(c *gin.Context) {
	ctx := c.Request.Context()
	uid := c.GetInt("user_id")
	value := map[string]any{}
	if row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(dismissKey(uid))).Only(ctx); err == nil {
		value = row.Value
	}
	id := c.Param("id")
	if len(id) > 200 {
		failure(c, 400, "invalid_id")
		return
	}
	value[id] = time.Now().UTC().Format(time.RFC3339)
	if len(value) > 500 {
		value = map[string]any{id: value[id]}
	}
	if err := s.Store.Ent.Setting.Create().SetKey(dismissKey(uid)).SetValue(value).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (s *Server) listNotices(c *gin.Context) {
	ctx := c.Request.Context()
	finish := operationStage(s.hotspotContext(ctx), "admin.notices")
	defer finish(nil)
	skip := s.dismissed(ctx, c.GetInt("user_id"))
	all := s.notices(ctx)
	out := []Notice{}
	for _, n := range all {
		if !skip[n.ID] {
			out = append(out, n)
		}
	}
	c.JSON(200, gin.H{"notices": out, "dismissed": len(all) - len(out)})
}

type recommendationSnapshot struct {
	Rec       Recommendation `json:"rec"`
	CheckedAt time.Time      `json:"checked_at"`
	Error     string         `json:"error,omitempty"`
}

const recommendationInterval = 30 * time.Minute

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
	go func() {
		tick := time.NewTicker(recommendationInterval)
		defer tick.Stop()
		for ctx.Err() == nil {
			for _, kernel := range kernels.Names {
				s.triggerRecommendation(kernel)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

func (s *Server) triggerRecommendation(kernel string) {
	state := s.recommendationRuntime()
	state.mu.Lock()
	if state.running[kernel] {
		state.mu.Unlock()
		return
	}
	state.running[kernel] = true
	parent := state.lifetime
	if parent == nil {
		parent = context.Background()
	}
	state.mu.Unlock()
	go func() {
		defer func() {
			state.mu.Lock()
			delete(state.running, kernel)
			state.mu.Unlock()
		}()
		bg, cancel := context.WithTimeout(parent, 45*time.Second)
		defer cancel()
		go func() {
			select {
			case <-s.events.stopped():
				cancel()
			case <-bg.Done():
			}
		}()
		s.state.RLock()
		defer s.state.RUnlock()
		if s.Store == nil || bg.Err() != nil {
			return
		}
		rec, err := s.recommended(bg, kernel)
		snap := recommendationSnapshot{Rec: rec, CheckedAt: time.Now().UTC()}
		state.mu.Lock()
		if err != nil {
			snap.Rec = state.snapshots[kernel].Rec
			snap.Error = redact(err.Error())
		}
		state.snapshots[kernel] = snap
		state.mu.Unlock()
	}()
}

func (s *Server) readRecommendation(kernel string) (Recommendation, error) {
	state := s.recommendationRuntime()
	state.mu.Lock()
	snap, available := state.snapshots[kernel]
	state.mu.Unlock()
	if !available || time.Since(snap.CheckedAt) >= recommendationInterval {
		s.triggerRecommendation(kernel)
	}
	if !available {
		return Recommendation{}, errChecking
	}
	if snap.Error != "" {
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
			out = append(out, alertNotices(conditions, rules)...)
		}
	}
	if alertErr != nil {
		out = append(out, Notice{ID: "alerts-unavailable", Level: "warn", Title: "运维提醒状态未知", Detail: "暂时无法读取提醒状态。"})
	}
	d := s.drivers(ctx)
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
			if err == nil && rec.Version != "" && kernels.CompareVersions(rec.Version, cur) > 0 {
				out = append(out, Notice{ID: "kernel-update:" + kernel + ":" + rec.Version, Level: "info", Title: fmt.Sprintf("%s 建议更新到 %s", kernelTitle(kernel), rec.Version),
					Detail: "当前默认 " + cur + "。" + rec.Reason + "。", Action: &NoticeAction{Kind: "open", Label: "去内核页", To: "/kernels"}})
			}
		}
		if kernel == "mihomo" {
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
	if free, ok := diskFree(s.dataDir()); ok && free < 1<<30 {
		out = append(out, Notice{ID: fmt.Sprintf("disk-low:%d", free>>28), Level: "warn", Title: "数据目录剩余空间不足 1 GB", Detail: fmt.Sprintf("%s 还剩 %.1f GB；内核缓存与备份需要空间。", s.dataDir(), float64(free)/(1<<30))})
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
		if json.Unmarshal([]byte(raw), &r) == nil {
			return r, nil
		}
	}
	if msg, ok, _ := s.Store.KV.Get(ctx, key+":error"); ok {
		return Recommendation{}, errors.New(msg)
	}
	list, err := s.fetcher().Releases(ctx, kernel)
	if err != nil {
		_ = s.Store.KV.Set(ctx, key+":error", err.Error(), 10*time.Minute)
		return Recommendation{}, err
	}
	d := s.drivers(ctx)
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
			if err != nil || !sampleRenders(drv, full) || s.incompatible(ctx, drv, kernel, r.Version) != "" {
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

// incompatible 检查与另一个内核正在用的版本是否有驱动声明的不兼容。
func (s *Server) incompatible(ctx context.Context, drv kernelconf.Driver, kernel, version string) string {
	d := s.drivers(ctx)
	other := "sing-box"
	if kernel == "sing-box" {
		other = "xray"
	}
	ov := s.explicitDefault(ctx, other)
	if ov == "" {
		ov = s.newestAnyArch(ctx, other)
	}
	if ov == "" {
		return ""
	}
	for _, p := range []string{"vless", "vmess", "trojan"} {
		if why := drv.Incompatible(other, ov, p, "reality"); why != "" {
			return why
		}
	}
	if od, _, err := d.Select(other, ov); err == nil {
		for _, p := range []string{"vless", "vmess", "trojan"} {
			if why := od.Incompatible(kernel, version, p, "reality"); why != "" {
				return why
			}
		}
	}
	return ""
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
		failDetail(c, 502, "upstream_unavailable", "无法读取上游版本："+err.Error(), nil)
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
	c.JSON(200, gin.H{"recommended": rec, "arch": runtime.GOARCH, "current": base, "cached": cached,
		"update": base != "" && rec.Version != "" && kernels.CompareVersions(rec.Version, base) > 0})
}

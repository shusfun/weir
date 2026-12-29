package center

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/publicsuffix"

	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/dsh"
)

// 托管的 dsh（DeepSeek Harness）：中心像内核一样下载、校验、切换版本，但不运行它。dsh 由独立的管理进程
// （系统用户 weir-dsh，生产环境是 systemd 单元 weir-dsh）启动，只监听回环，读不到中心的配置、数据库与密钥；
// 中心与它只通过 control/、status/ 两个目录交换文件（见 packages/dsh/agent.go）。
// 浏览器只能经 Weir 的 dsh 子域名网关、从控制台的 dsh 窗口里打开它（见 dsh_gateway.go）。
// DeepSeek 的 Key 只在 dsh 自己的设置里填写，Weir 不保存也不读取。

const dshSettingKey = "dsh"

// DSHSettings 保存在设置键 dsh 下。
type DSHSettings struct {
	Enabled     bool   `json:"enabled"`
	Domain      string `json:"domain"`  // dsh 子域名（可带端口），反代把它转发到中心
	Version     string `json:"version"` // 当前使用的版本
	Previous    string `json:"previous,omitempty"`
	AutoAnalyze bool   `json:"auto_analyze"` // Laya 判定可疑的事件自动交给 dsh 后台分析
}

// dshHost 是中心这一侧的 dsh 状态：期望状态、管理进程（开发环境由中心启动）与状态缓存。
type dshHost struct {
	mu          sync.Mutex
	domain      string // 生效中的子域名（未启用时为空）
	domainErr   string // 存量非法域名阻塞原因（拒绝启动并暴露迁移提示）
	consoleHost string // 最近一次已鉴权管理请求所见的控制台主机名
	desired     dsh.Desired
	force       bool // 下次对账时换一个 Generation（手动重启）
	agent       *exec.Cmd
	started     time.Time
	mcp         *mcpServer
	wake        chan struct{}
	cache       dsh.AgentStatus
	cacheAt     time.Time
	// pluginNote 是插件没有加载的原因（版本未验证等）；verified 为真表示当前 dsh 版本在插件的已验证范围内。
	pluginNote string
	verified   bool
	// log 记录对账失败：同一原因只记一次，恢复时再记一次（链路「中心 → dsh」）。
	log taskLog
	// endpoint / jobRunner 只在测试中替换（发起请求或启动后台任务前注入，运行期只读）：假 dsh 的地址与启动令牌、假的任务执行。
	endpoint           func() (string, string, bool)
	jobRunner          func(context.Context, dsh.JobRequest) (dsh.JobResult, error)
	nextDispatchHookID uint64
	jobDispatchHooks   []dshJobDispatchHook
}

type dshJobDispatchHook struct {
	id uint64
	fn func(dsh.JobRequest, string)
}

func (h *dshHost) addJobDispatchHook(fn func(dsh.JobRequest, string)) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextDispatchHookID++
	id := h.nextDispatchHookID
	h.jobDispatchHooks = append(h.jobDispatchHooks, dshJobDispatchHook{id: id, fn: fn})
	return id
}

func (h *dshHost) removeJobDispatchHook(id uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, hook := range h.jobDispatchHooks {
		if hook.id == id {
			h.jobDispatchHooks = append(h.jobDispatchHooks[:i], h.jobDispatchHooks[i+1:]...)
			return
		}
	}
}

func (h *dshHost) notifyJobDispatched(req dsh.JobRequest, path string) {
	h.mu.Lock()
	if len(h.jobDispatchHooks) == 0 {
		h.mu.Unlock()
		return
	}
	hooks := make([]func(dsh.JobRequest, string), len(h.jobDispatchHooks))
	for i, hook := range h.jobDispatchHooks {
		hooks[i] = hook.fn
	}
	h.mu.Unlock()
	for _, fn := range hooks {
		fn(req, path)
	}
}

type dshRuntimeMeta struct {
	Generation        int64
	DesiredGeneration int64
	Verified          bool
	PluginLabel       string
	PluginNote        string
}

func (s *Server) dshRuntimeMeta(agent dsh.AgentStatus) dshRuntimeMeta {
	s.dsh.mu.Lock()
	defer s.dsh.mu.Unlock()
	return dshRuntimeMeta{
		Generation:        agent.Generation,
		DesiredGeneration: s.dsh.desired.Generation,
		Verified:          s.dsh.verified,
		PluginLabel:       s.dsh.desired.PluginLabel,
		PluginNote:        s.dsh.pluginNote,
	}
}

// dshLogger 记录对账失败（taskLog 自己加锁，测试会直接调用对账）。
type dshLogger struct{ s *Server }

func (l dshLogger) note(task string, err error) {
	l.s.dsh.log.note(task, err)
}

func (s *Server) dshLogNote() dshLogger { return dshLogger{s} }

// dshDir 是中心与 dsh 管理进程共用的托管目录；生产环境由安装脚本设置 WEIR_DSH_DIR（/var/lib/weir/dsh）。
func (s *Server) dshDir() string {
	if v := os.Getenv("WEIR_DSH_DIR"); v != "" {
		return v
	}
	return filepath.Join(s.dataDir(), "dsh")
}

func (s *Server) dshLayout() dsh.Layout { return dsh.Layout{Root: s.dshDir()} }

func (s *Server) dshInstaller() dsh.Installer {
	in := dsh.DefaultInstaller(s.dshLayout().Runtime())
	in.Namespace = "weir"
	for _, item := range strings.Split(os.Getenv("WEIR_NPM_REGISTRIES"), ",") {
		if item = strings.TrimRight(strings.TrimSpace(item), "/"); strings.HasPrefix(item, "https://") {
			in.Registries = append(in.Registries, item)
		}
	}
	for _, item := range strings.Split(os.Getenv("WEIR_NODE_MIRRORS"), ",") {
		if item = strings.TrimRight(strings.TrimSpace(item), "/"); strings.HasPrefix(item, "https://") {
			in.NodeMirrors = append(in.NodeMirrors, item)
		}
	}
	in.Download = func(ctx context.Context, req dsh.DownloadRequest) error {
		client, err := s.pacedHTTPClient(ctx, req.HTTP)
		if err != nil {
			return err
		}
		return fetch.Download(ctx, fetch.Request{URLs: req.URLs, Dest: req.Dest, SHA256: req.SHA256,
			MaxSize: req.MaxSize, HTTP: client, OnStep: req.OnStep, Log: req.Log,
			OnProgress: func(p fetch.Progress) {
				if req.OnProgress != nil {
					req.OnProgress(dsh.Progress{Done: p.Done, Total: p.Total, Speed: float64(p.Speed)})
				}
			}})
	}
	in.Observe = dshObservation
	return in
}

func dshObservation(ctx context.Context, event dsh.Event) {
	slog.InfoContext(ctx, "dsh operation", "trace", event.TraceID, "operation", event.Operation,
		"status", event.Status, "code", event.Code, "ms", event.Finished.Sub(event.Started).Milliseconds())
}

// dshExternal 表示管理进程由 systemd 单元 weir-dsh 托管，中心不自己启动它。
func dshExternal() bool { return os.Getenv("WEIR_DSH_AGENT") == "systemd" }

func dshEnvironment() map[string]string {
	if value := os.Getenv("WEIR_DSH_DEEPSEEK_BASE_URL"); value != "" {
		return map[string]string{"DEEPSEEK_BASE_URL": value}
	}
	return nil
}

func (s *Server) dshSettings(ctx context.Context) DSHSettings {
	var out DSHSettings
	if row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(dshSettingKey)).Only(ctx); err == nil {
		b, marshalErr := json.Marshal(row.Value)
		if marshalErr != nil { // json-err-tolerated: legacy single-return dshSettings API keeps zero value and logs WARN
			slog.WarnContext(ctx, "encode dsh settings row failed", "err", sanitizeReasonError(marshalErr))
		} else if unmarshalErr := json.Unmarshal(b, &out); unmarshalErr != nil { // json-err-tolerated: legacy single-return dshSettings API keeps zero value and logs WARN
			slog.WarnContext(ctx, "decode dsh settings row failed", "err", sanitizeReasonError(unmarshalErr))
		}
	}
	return out
}

func (s *Server) saveDSHSettings(ctx context.Context, v DSHSettings) error {
	var value map[string]any
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &value); err != nil {
		return err
	}
	err = s.Store.Ent.Setting.Create().SetKey(dshSettingKey).SetValue(value).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
	if err == nil {
		s.wakeDSH()
		s.notifyConsole("dsh", "")
	}
	return err
}

// dshDomain 返回生效中的 dsh 子域名；网关按它分流，控制台 CSP 据此允许嵌入。
func (s *Server) dshDomain() string {
	s.dsh.mu.Lock()
	defer s.dsh.mu.Unlock()
	return s.dsh.domain
}

// agentStatus 读取管理进程写回的状态（缓存 1 秒，网关每个请求都会用到）。
func (s *Server) agentStatus() dsh.AgentStatus {
	s.dsh.mu.Lock()
	defer s.dsh.mu.Unlock()
	if time.Since(s.dsh.cacheAt) < time.Second {
		return s.dsh.cache
	}
	var st dsh.AgentStatus
	if err := dsh.ReadJSON(filepath.Join(s.dshLayout().Status(), "status.json"), &st); err != nil {
		st = dsh.AgentStatus{}
	}
	s.dsh.cache, s.dsh.cacheAt = st, time.Now()
	return st
}

// dshEndpoint 返回 dsh 的回环地址与启动令牌：只认心跳新鲜、与当前期望状态一致且域名无冲突的运行中进程。
func (s *Server) dshEndpoint() (string, string, bool) {
	s.dsh.mu.Lock()
	blocked := s.dsh.domainErr != ""
	s.dsh.mu.Unlock()
	if blocked {
		return "", "", false
	}
	if s.dsh.endpoint != nil {
		return s.dsh.endpoint()
	}
	st := s.agentStatus()
	s.dsh.mu.Lock()
	want, domain, blocked := s.dsh.desired, s.dsh.domain, s.dsh.domainErr != ""
	s.dsh.mu.Unlock()
	if blocked || st.State != "running" || st.Port <= 0 || st.Port > 65535 || st.Token == "" || time.Since(st.Heartbeat) > 30*time.Second ||
		want.Generation == 0 || st.Generation != want.Generation || st.TrustedHost != domain {
		return "", "", false
	}
	return fmt.Sprintf("127.0.0.1:%d", st.Port), st.Token, true
}

func (s *Server) wakeDSH() {
	s.dsh.mu.Lock()
	if s.dsh.wake == nil {
		s.dsh.wake = make(chan struct{}, 1)
	}
	w := s.dsh.wake
	s.dsh.mu.Unlock()
	select {
	case w <- struct{}{}:
	default:
	}
}

const (
	dshActivePollInterval = 60 * time.Second
	defaultDSHNodeOptions = "--max-old-space-size=256"
)

func (s *Server) dshActive(ctx context.Context) bool {
	s.dsh.mu.Lock()
	active := s.dsh.desired.Version != "" || s.dsh.agent != nil
	s.dsh.mu.Unlock()
	if active {
		return true
	}
	return s.dshSettings(ctx).Enabled
}

// superviseDSH 仅在 dsh 启用或有托管运行态时以 60 秒 ticker 周期兜底；关闭态停止 ticker，只响应 ctx 取消或 wakeDSH 唤醒。
func (s *Server) superviseDSH(ctx context.Context) {
	s.wakeDSH()
	defer s.stopAgent()
	s.superviseDSHLoop(ctx, dshActivePollInterval, func(ctx context.Context) bool {
		s.state.RLock()
		ready := s.Config.Installed && s.Store != nil
		s.state.RUnlock()
		if !ready {
			return false
		}
		s.reconcileDSH(ctx)
		return s.dshActive(ctx)
	})
}

func (s *Server) superviseDSHLoop(ctx context.Context, pollInterval time.Duration, reconcile func(context.Context) bool) {
	var tick *time.Ticker
	var tickC <-chan time.Time
	stopTick := func() {
		if tick != nil {
			tick.Stop()
			tick = nil
			tickC = nil
		}
	}
	defer stopTick()
	startTick := func() {
		if tick == nil && pollInterval > 0 {
			tick = time.NewTicker(pollInterval)
			tickC = tick.C
		}
	}
	for {
		s.dsh.mu.Lock()
		if s.dsh.wake == nil {
			s.dsh.wake = make(chan struct{}, 1)
		}
		wake := s.dsh.wake
		s.dsh.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tickC:
		case <-wake:
		}
		if reconcile(ctx) {
			startTick()
		} else {
			stopTick()
		}
	}
}

// reconcileDSH 把期望状态写给管理进程：启用、有合规子域名且版本已下载时运行 dsh，否则停止。
// 期望状态变化（或手动重启）时换一个 Generation，管理进程据此重启 dsh；失败重试由管理进程负责。
func (s *Server) reconcileDSH(ctx context.Context) {
	set := s.dshSettings(ctx)
	domain := ""
	var domainErr error
	if set.Enabled {
		domainErr = s.dshSavedDomainError(ctx, set.Domain, "")
		if domainErr == nil {
			domain = strings.ToLower(strings.TrimSpace(set.Domain))
		}
	}
	s.dshLogNote().note("dsh-domain", domainErr)
	s.dsh.mu.Lock()
	s.dsh.domain = domain
	if domainErr != nil {
		s.dsh.domainErr = domainErr.Error()
	} else {
		s.dsh.domainErr = ""
	}
	s.dsh.mu.Unlock()
	if s.dsh.endpoint != nil || dsh.Supported() != nil {
		return // 测试替身，或本机不能托管
	}
	want, note := dsh.Desired{}, ""
	if domain != "" && set.Version != "" && s.dshInstaller().Has(set.Version) {
		m, err := s.ensureMCP()
		if err != nil {
			s.dshLogNote().note("dsh-reconcile", fmt.Errorf("MCP 无法监听：%w", err))
			return
		}
		url := "http://" + m.addr + "/mcp"
		profile, profileErr := s.aiProfile(ctx)
		if profileErr != nil {
			s.pauseDSHAnalysis("AI 外置配置无效，后台分析暂停")
			s.dshLogNote().note("dsh-profile", profileErr)
			return
		}
		want = dsh.Desired{Namespace: "weir", Environment: dshEnvironment(), Version: set.Version, TrustedHost: domain, WebPatch: basePatch(url, m.webToken), AnalystPatch: analystPatch(m.addr, dsh.BackgroundTokenPlaceholder),
			BackgroundProfiles: map[string]string{
				"observation":             analystPatch(m.addr, m.observationToken),
				"automatic-observe":       analystPatch(m.addr, dsh.BackgroundTokenPlaceholder),
				"edge-optimize":           edgeOptimizePatch(m.addr, m.observationToken),
				"automatic-edge-optimize": edgeOptimizePatch(m.addr, dsh.BackgroundTokenPlaceholder),
				// auto_optimize 接线
				"automatic-optimize": analystPatch(m.addr, dsh.BackgroundTokenPlaceholder),
				// auto_optimize 接线
			},
			Timezone:     *profile.Effective.Timezone,
			Instructions: *profile.Effective.Instructions, MCPURL: url, MCPToken: m.webToken}
		if meta, err := validatePlugin(profile.Effective.Plugin); err == nil {
			want.Compatibility = &dsh.Compatibility{VerifiedRange: meta.Weir.DSH, OutOfRange: dsh.DegradeBaseOnly}
		}
		var verified bool
		want.PluginDir, want.PluginLabel, note, verified = s.activePlugin(set.Version)
		if verified {
			want.SkillsDir, err = s.writeDSHSkills(profile)
			if err != nil {
				s.pauseDSHAnalysis("无法生成生效 skills，后台分析暂停")
				s.dshLogNote().note("dsh-skills", err)
				return
			}
		}
		s.dsh.mu.Lock()
		s.dsh.verified = verified
		s.dsh.mu.Unlock()
	}
	if err := s.prepareDSHDirs(); err != nil {
		s.dshLogNote().note("dsh-reconcile", fmt.Errorf("准备 dsh 目录失败：%w", err))
		return
	}
	if want.Version != "" {
		s.ensureAgent()
	}
	s.dsh.mu.Lock()
	cur, force := s.dsh.desired, s.dsh.force
	s.dsh.pluginNote = note
	s.dsh.mu.Unlock()
	prev := cur
	prev.Generation = 0
	if cur.Generation != 0 && reflect.DeepEqual(prev, want) && !force {
		return
	}
	// 用时间作 Generation：中心重启后不会与上一次撞号（MCP 的端口与令牌每次启动都会换，dsh 必须跟着重启）。
	want.Generation = time.Now().UnixNano()
	if err := dsh.WriteShared(filepath.Join(s.dshLayout().Control(), "desired.json"), want); err != nil {
		s.dshLogNote().note("dsh-reconcile", fmt.Errorf("写期望状态失败：%w", err))
		return
	}
	s.dshLogNote().note("dsh-reconcile", nil)
	why := "settings changed"
	switch {
	case force:
		why = "manual restart"
	case cur.Generation == 0:
		why = "center started"
	}
	slog.Info("dsh desired state written", "generation", want.Generation, "version", want.Version, "why", why)
	s.dsh.mu.Lock()
	s.dsh.desired, s.dsh.force = want, false
	s.dsh.mu.Unlock()
	s.notifyConsole("dsh", "")
}

func (s *Server) pauseDSHAnalysis(reason string) {
	s.dsh.mu.Lock()
	s.dsh.verified = false
	s.dsh.pluginNote = reason
	s.dsh.mu.Unlock()
}

// prepareDSHDirs 建好托管目录：runtime/、control/ 归中心（control/ 对 dsh 组只读），status/、state/ 归管理进程。
// 生产环境由安装脚本建好并设置属主；开发容器里中心以 root 运行，这里把 status/、state/ 交给 weir-dsh。
func (s *Server) prepareDSHDirs() error {
	l := s.dshLayout()
	for _, d := range []string{l.Root, l.Runtime()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		_ = os.Chmod(d, 0o755) // 生产环境 Root 归 root 所有，这里失败无妨
	}
	control := []string{l.Control(), filepath.Join(l.Control(), "jobs")}
	for _, d := range control {
		if err := dsh.SharedDir(d); err != nil {
			return err
		}
	}
	uid, gid, drop := dsh.AgentUser("weir-dsh")
	for d, mode := range map[string]os.FileMode{l.Status(): 0o750, l.State(): 0o700} {
		if err := os.MkdirAll(d, mode); err != nil {
			return err
		}
		if drop {
			_ = os.Chown(d, uid, gid)
		}
	}
	if drop {
		for _, d := range control {
			_ = os.Chown(d, os.Getuid(), gid)
		}
	}
	return nil
}

func dshAgentEnv(getenv func(string) string) []string {
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	if v := getenv("WEIR_DSH_DEEPSEEK_BASE_URL"); v != "" {
		env = append(env, "WEIR_DSH_DEEPSEEK_BASE_URL="+v)
	}
	if v := getenv("NODE_OPTIONS"); v != "" {
		env = append(env, "NODE_OPTIONS="+v)
	} else {
		env = append(env, "NODE_OPTIONS="+defaultDSHNodeOptions)
	}
	return env
}

// ensureAgent 在没有 systemd 单元时由中心启动管理进程（以 root 运行且有 weir-dsh 用户时切换到该用户）。
// 管理进程退出后 10 秒内不重复拉起；它自己负责 dsh 的失败退避。
func (s *Server) ensureAgent() {
	if dshExternal() {
		return
	}
	s.dsh.mu.Lock()
	defer s.dsh.mu.Unlock()
	if s.dsh.agent != nil || time.Since(s.dsh.started) < 10*time.Second {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, "dsh", "agent", "--dir", s.dshDir())
	cmd.Dir = s.dshDir()
	cmd.Env = dshAgentEnv(os.Getenv)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	procAttr, err := dsh.AgentProcAttr("weir-dsh")
	if err != nil {
		slog.Error("cannot start dsh agent without isolated identity", "err", sanitizeReasonError(err))
		return
	}
	cmd.SysProcAttr = procAttr
	s.dsh.started = time.Now()
	if err = cmd.Start(); err != nil {
		return
	}
	s.dsh.agent = cmd
	// 归属：ensureAgent / stopAgent（由已纳入 s.startBG 的 superviseDSH defer stopAgent 终止并等待退出）。
	go func() {
		_ = cmd.Wait()
		s.dsh.mu.Lock()
		if s.dsh.agent == cmd {
			s.dsh.agent = nil
		}
		s.dsh.mu.Unlock()
	}()
}

// stopAgent 结束中心启动的管理进程（它会先停掉 dsh），最多等 15 秒。
func (s *Server) stopAgent() {
	s.dsh.mu.Lock()
	cmd := s.dsh.agent
	s.dsh.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	dsh.Terminate(cmd)
	for i := 0; i < 75; i++ {
		time.Sleep(200 * time.Millisecond)
		s.dsh.mu.Lock()
		gone := s.dsh.agent != cmd
		s.dsh.mu.Unlock()
		if gone {
			return
		}
	}
	dsh.Kill(cmd)
}

// errUnverifiedDSH：后台分析只在已验证的 dsh 版本上运行（它按工具 id 禁用工具，新版本改了 id 时禁用会悄悄失效）。
var errUnverifiedDSH = errors.New("这个 dsh 版本还没验证，后台分析暂停；请更新并确认外置兼容配置")
var errDSHAnalysisBusy = errors.New("background analysis capacity is occupied")
var errDSHJobNotDispatched = errors.New("dsh job was not dispatched")

const (
	dshStagePreDispatch  = "pre_dispatch"
	dshStagePostDispatch = "post_dispatch"
)

var (
	errDSHPreDispatchTimeout  = errors.New("dsh_pre_dispatch_timeout")
	errDSHPostDispatchTimeout = errors.New("dsh_post_dispatch_timeout")
)

// dshTimeoutError 区分派发前超时（任务未送到 dsh，可退回配额）与派发后超时（任务已送到 dsh，结果未知且保留配额）。
type dshTimeoutError struct {
	Stage string
	Code  string
	Err   error
}

func (e *dshTimeoutError) Error() string {
	if e.Stage == dshStagePreDispatch {
		return "dsh 派发前超时（任务未送到 dsh）：" + e.Err.Error()
	}
	return "dsh 派发后超时（任务已送到 dsh，结果未知）：" + e.Err.Error()
}

func (e *dshTimeoutError) Unwrap() []error {
	if e.Stage == dshStagePreDispatch {
		return []error{errDSHPreDispatchTimeout, e.Err}
	}
	return []error{errDSHPostDispatchTimeout, e.Err}
}

func wrapDSHTimeout(stage string, err error) error {
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var existing *dshTimeoutError
	if errors.As(err, &existing) {
		return err
	}
	code := "dsh_post_dispatch_timeout"
	if stage == dshStagePreDispatch {
		code = "dsh_pre_dispatch_timeout"
	}
	return &dshTimeoutError{Stage: stage, Code: code, Err: err}
}

// runDSHJob 把一次后台分析交给管理进程。
func (s *Server) runDSHJob(ctx context.Context, task string) (dsh.Result, error) {
	return s.runDSHProfile(ctx, task, "")
}

func (s *Server) runDSHProfile(ctx context.Context, task, profile string) (dsh.Result, error) {
	res, _, err := s.runDSHProfileDispatch(ctx, task, profile)
	return res, err
}

// dsh 分析任务的执行上限；占用标记多留 1 分钟，避免在超时边界过期后被新请求抢占、与仍在收尾的旧任务重叠。
const (
	dshAnalysisTimeout  = 6 * time.Minute
	dshAnalysisClaimTTL = dshAnalysisTimeout + time.Minute
)

func (s *Server) runDSHProfileDispatch(ctx context.Context, task, profile string) (res dsh.Result, dispatched bool, err error) {
	label := "dsh.dispatch"
	if profile != "" {
		label += ":" + profile
	}
	ctx, leaveBG, ok := s.enterBG(ctx, label)
	if !ok {
		return dsh.Result{}, false, errStoreClosed
	}
	defer leaveBG()
	stage := dshStagePreDispatch
	errCode := ""
	finish := operationStage(ctx, "dsh.dispatch",
		"profile", profile,
		"stage", stageValue(func() slog.Value { return slog.StringValue(stage) }),
		"dispatched", stageValue(func() slog.Value { return slog.BoolValue(dispatched) }),
		"error_code", stageValue(func() slog.Value { return slog.StringValue(errCode) }),
	)
	defer func() {
		var te *dshTimeoutError
		if errors.As(err, &te) {
			errCode = te.Code
		}
		finish(err)
	}()
	automatic := ctx.Value(automaticDraftKey{}) != nil
	if automatic && profile == "observation" {
		profile = "automatic-observe"
	}
	if automatic && profile == "edge-optimize" {
		profile = "automatic-edge-optimize"
	}
	// auto_optimize 接线
	if automatic && profile == "optimize" {
		profile = "automatic-optimize"
	}
	// auto_optimize 接线
	if _, err := s.aiProfile(ctx); err != nil {
		s.pauseDSHAnalysis("AI 外置配置无效，后台分析暂停")
		return dsh.Result{}, false, errors.New("AI 外置配置无效，后台分析暂停")
	}
	s.dsh.mu.Lock()
	verified := s.dsh.verified || s.dsh.jobRunner != nil
	s.dsh.mu.Unlock()
	if !verified {
		return dsh.Result{}, false, errUnverifiedDSH
	}
	releaseBudget, dayKey, err := s.checkAndReserveAIRun(ctx, automatic, profile)
	if err != nil {
		return dsh.Result{}, false, err
	}
	reserved := true
	defer func() {
		if reserved {
			releaseBudget()
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, dshAnalysisTimeout)
	defer cancel()
	identity := randomHex(16)
	const capacityKey = "dsh-analysis-capacity"
	st, ready := s.storeSnapshot()
	if !ready || st == nil {
		return dsh.Result{}, false, errStoreClosed
	}
	err = st.Lock.Do(ctx, capacityKey, func(ctx context.Context) error {
		acquired, err := st.KV.SetNX(ctx, capacityKey, identity, dshAnalysisClaimTTL)
		if err == nil && !acquired {
			return errDSHAnalysisBusy
		}
		return err
	})
	if err != nil {
		return dsh.Result{}, false, wrapDSHTimeout(dshStagePreDispatch, err)
	}
	defer func() {
		cleanup, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cleanupCancel()
		if cur, ok := s.storeSnapshot(); ok && cur != nil && cur.KV != nil {
			if _, err := cur.KV.DelIfValue(cleanup, capacityKey, identity); err != nil {
				slog.WarnContext(cleanup, "dsh capacity key cleanup failed", "key", capacityKey, "err", sanitizeReasonError(err))
			}
		} else {
			slog.WarnContext(cleanup, "dsh capacity key cleanup skipped: store closed", "key", capacityKey, "err", sanitizeReasonError(errStoreClosed))
		}
	}()
	req := dsh.JobRequest{Kind: "analysis", Profile: profile, Task: task}
	// auto_optimize 接线
	if profile == "automatic-optimize" {
		tok, cleanup, mintErr := s.mintOptimizeGrant(ctx, st, identity)
		if mintErr != nil {
			return dsh.Result{}, false, wrapDSHTimeout(dshStagePreDispatch, mintErr)
		}
		defer cleanup()
		req.ToolToken = tok
	} else if profile == "" || automatic {
		// auto_optimize 接线
		grant, _ := ctx.Value(securityRunKey{}).(securityRunGrant)
		if grant.EventID > 0 || automatic {
			grant.RunID, grant.TraceID, grant.Until = identity, taskTrace(ctx), time.Now().UTC().Add(6*time.Minute)
			grant.Automatic = automatic
			if profile == "automatic-observe" || profile == "automatic-edge-optimize" {
				grant.Observation = true
			}
			req.ToolToken = randomHex(32)
			encoded, err := json.Marshal(grant)
			if err != nil {
				return dsh.Result{}, false, wrapDSHTimeout(dshStagePreDispatch, fmt.Errorf("编码分析授权失败: %w", err))
			}
			key := "security-run:" + digest(req.ToolToken)
			if err = st.KV.Set(ctx, key, string(encoded), 6*time.Minute); err != nil {
				return dsh.Result{}, false, wrapDSHTimeout(dshStagePreDispatch, err)
			}
			defer func() {
				cleanup, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cleanupCancel()
				if cur, ok := s.storeSnapshot(); ok && cur != nil && cur.KV != nil {
					if err := cur.KV.Del(cleanup, key); err != nil {
						slog.WarnContext(cleanup, "dsh security-run key cleanup failed", "key", key, "err", sanitizeReasonError(err))
					}
				} else {
					slog.WarnContext(cleanup, "dsh security-run key cleanup skipped: store closed", "key", key, "err", sanitizeReasonError(errStoreClosed))
				}
			}()
		}
	}
	if err := ctx.Err(); err != nil {
		return dsh.Result{}, false, wrapDSHTimeout(dshStagePreDispatch, err)
	}
	jobRes, jobDispatched, jobErr := s.dispatchDSHJob(ctx, req)
	if !jobDispatched {
		return dsh.Result{}, false, wrapDSHTimeout(dshStagePreDispatch, jobErr)
	}
	stage = dshStagePostDispatch
	reserved = false
	jobErr = wrapDSHTimeout(dshStagePostDispatch, jobErr)
	s.recordDSHRunUsage(ctx, dayKey, jobRes.Result, jobErr)
	return jobRes.Result, true, jobErr
}

// dispatchDSHJob 把一个任务交给管理进程：写 control/jobs/<id>.json，等 status/jobs/<id>.json（最多 6 分钟或 ctx 结束）。
// dispatched 表示任务是否已真正交付（测试替身未返回 errDSHJobNotDispatched，或控制文件已成功写出）。
func (s *Server) dispatchDSHJob(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, bool, error) {
	if req.TraceID == "" {
		req.TraceID = taskTrace(ctx)
	}
	if s.dsh.jobRunner != nil {
		res, err := s.dsh.jobRunner(ctx, req)
		if errors.Is(err, errDSHJobNotDispatched) {
			return dsh.JobResult{}, false, err
		}
		return res, true, err
	}
	l := s.dshLayout()
	req.ID = randomToken(16)
	path := filepath.Join(l.Control(), "jobs", req.ID+".json")
	if err := dsh.WriteShared(path, req); err != nil {
		return dsh.JobResult{}, false, fmt.Errorf("%w: %w", errDSHJobNotDispatched, err)
	}
	defer os.Remove(path)
	s.dsh.notifyJobDispatched(req, path)
	out := filepath.Join(l.Status(), "jobs", req.ID+".json")
	deadline := time.Now().Add(6 * time.Minute)
	for time.Now().Before(deadline) {
		var res dsh.JobResult
		if dsh.ReadJSON(out, &res) == nil && res.ID == req.ID {
			return res, true, nil
		}
		select {
		case <-ctx.Done():
			return dsh.JobResult{}, true, wrapDSHTimeout(dshStagePostDispatch, ctx.Err())
		case <-time.After(time.Second):
		}
	}
	return dsh.JobResult{}, true, wrapDSHTimeout(dshStagePostDispatch, context.DeadlineExceeded)
}

// mcpPatch 是接入 Weir 工具的 dsh 补丁层（dsh 窗口与后台分析共用这一行）。
func mcpPatch(addr, token string) string {
	return fmt.Sprintf(`# 由 Weir 生成，每次启动覆盖。
- insert:
    - id: mcp-weir
      name: '@deepseek-ai/dsh-mcp-client'
      config:
        serverName: weir
        transport: streamable-http
        url: http://%s/mcp
        headers:
          Authorization: 'Bearer %s'
        toolCallTimeoutMs: 180000
`, addr, token)
}

// basePatch 是 Weir 的基础预设：只有人设与 Weir 工具，只用 dsh 最稳定的几个组合包，插件不可用时也在。
// dsh 的 MCP 工具只作用于所在的预设，所以 Weir 工具必须放在预设里；插件加载时它的「Weir 助手」会取代这里的默认。
func basePatch(url, token string) string {
	return fmt.Sprintf(`# 由 Weir 生成，每次启动覆盖。
- insert:
    - id: preset-weir-basic
      name: '@deepseek-ai/dsh-agent-preset'
      config:
        id: weir-basic
        order: 0
        plugins:
          - id: persona
            name: '@deepseek-ai/dsh-persona'
            config:
              prefix: 你是 Weir 的运维助手。通过 Weir 工具读取脱敏状态、提交草稿；业务修改须通过预演和管理员确认。绑定安全事件的后台任务可请求单项临时收紧，是否自动生效仅由宿主护栏决定；放宽、永久处置和自身规则修改始终需管理员确认。请用中文回答。
          - id: mcp-weir
            name: '@deepseek-ai/dsh-mcp-client'
            config:
              serverName: weir
              transport: streamable-http
              url: %q
              headers:
                Authorization: %q
              toolCallTimeoutMs: 180000
- id: agent-preset-registry
  config:
    default: weir-basic
`, url, "Bearer "+token)
}

// dshInstructions 写入 $DSH_HOME/AGENTS.md（每次启动 dsh 时覆盖）：只写每次会话都要遵守的规则。
// 工具说明在 MCP 工具描述里，做事流程在 Weir 生成的 skill 里（skill 目录见 writeDSHSkills），这里不重复。
const dshInstructions = `# Weir

这个 dsh 由 Weir 托管，帮管理员管理代理：VPS（即 Gate，Weir 的执行端）、节点（VPS 上的一个入站）、出口与分流规则、用户与订阅链接（「订阅链接」页：链接、生效时间、拉取统计）、代理页（按类型开关、类型出口、分流、自动选择）、订阅源（订阅源、订阅组、规则模板、手动节点）、内核（Xray、sing-box）与内核驱动、证书，并研判安全事件。

## 每次都要做

- 回答前先调用 get_console_context，知道管理员正在看哪个页面或对象，不要让管理员复述。
- 查状态只用只读工具；改动一律提交草稿。草稿由 Weir 试运行，通过后由 Weir 弹窗、管理员确认才生效，你无法确认。草稿被拒时按返回的原因修改后重新提交。
- 做具体任务前看有没有对应的 skill：建节点、调节点、推荐协议用 weir-node；开用户、订阅链接与生效时间、拉取统计、代理页（类型、分流、自动选择、类型出口）、VPS 上的出口与分流、订阅源、内核与证书等日常操作，或一句话要做好几件事，用 weir-ops；写内核驱动用 weir-driver；研判安全事件用 weir-security；Cloudflare 优选排障用 weir-edge；删机或同机重启用核对用 weir-gate-retire。
- 管理员让你「帮我做」时，就用草稿去做：查清楚后提交草稿，不要只给步骤让管理员自己点。能力目录里确实没有的操作，说明没有，并告诉管理员在控制台哪里手动完成。
- 推荐协议、方案、版本前先用工具查 Weir 实际支持什么（如 list_presets），不要凭通用知识推断。

## 不要做

- 不要猜测或修改 <redacted>：那是隐藏的密码、UUID、密钥。
- 不要编造状态、版本号或更新说明；工具拿不到的就说「未知」，并说明缺什么。
- 不要建议管理员登录服务器执行命令来绕过草稿。
- 不要向管理员要密码、订阅地址这类机密：它们在确认窗里填。管理员已经贴进对话时，不要写进草稿，并提醒：这段内容已经发给模型，建议更换。

## 草稿

- 一件事只提交一份草稿，步骤用 "$名字" 互相引用；不要拆成几份让管理员按顺序点。
- 方案变了就用 withdraw_draft 撤回旧草稿，再提交新的。
- 对管理员用草稿的标题称呼它，不要报编号。
- 每轮从 get_console_context 的 drafts 看结果，不要问「确认了吗」。「已生效」只代表配置已写入：看 nodes 的 state，不是 ready 就如实说明卡在哪，并用 get_kernel_diagnostics 查。
`

// analystPatch 是后台分析 profile：复用 Web 里保存的 Key，去掉一切能执行命令、写文件、联网的工具。
func analystPatch(addr, token string) string {
	return backgroundAnalystPatch(addr, token, false)
}

// edgeOptimizePatch 专供优选/直连优化后台分析使用，在保留命令/文件禁用的前提下放开原生 tool-web。
func edgeOptimizePatch(addr, token string) string {
	return backgroundAnalystPatch(addr, token, true)
}

func backgroundAnalystPatch(addr, token string, allowWeb bool) string {
	disabled := []string{"tool-bash", "tool-pwsh", "tool-jobs", "tool-fs", "tool-fs-search", "tool-plugin-manager", "tool-working-directory", "tool-skill", "tool-subagent", "tool-subagent-fork", "tool-subagent-control", "tool-subagent-list-agents", "tool-workflow"}
	if !allowWeb {
		disabled = append(disabled, "tool-web")
	}
	var b strings.Builder
	b.WriteString("# 由 Weir 生成：后台分析只用 Weir 的工具。\n")
	for _, id := range []string{"credentials", "authorization", "deepseek-account"} {
		fmt.Fprintf(&b, "- id: %s\n  disabled: false\n", id)
	}
	for _, id := range disabled {
		fmt.Fprintf(&b, "- id: %s\n  disabled: true\n", id)
	}
	if allowWeb {
		b.WriteString("- id: tool-web\n  disabled: false\n  config:\n    search: true\n    fetch: true\n    searchTimeoutMs: 60000\n    fetchTimeoutMs: 30000\n")
	}
	b.WriteString(strings.Replace(mcpPatch(addr, token), "# 由 Weir 生成，每次启动覆盖。\n", "", 1))
	return b.String()
}

func (s *Server) dshRoutes(admin *gin.RouterGroup) {
	s.aiProfileRoutes(admin)
	s.aiOptimizationRoutes(admin)
	s.aiCostRoutes(admin)
	s.autoOptimizeRoutes(admin)
	admin.GET("/dsh", s.dshStatus)
	admin.PUT("/dsh/settings", s.putDSHSettings)
	admin.POST("/dsh/cf-dns", s.syncDSHCFDNS)
	admin.GET("/dsh/releases", s.dshReleases)
	admin.POST("/dsh/fetch", s.fetchDSH)
	admin.PUT("/dsh/version", s.setDSHVersion)
	admin.DELETE("/dsh/versions/:version", s.removeDSHVersion)
	admin.POST("/dsh/restart", s.restartDSH)
	admin.POST("/dsh/ticket", s.dshTicket)
	admin.GET("/dsh/ticket-check", s.dshTicketCheck)
}

// dshStatus 返回设置、管理进程报告的状态（不含启动令牌）与已下载的版本。
func (s *Server) dshStatus(c *gin.Context) {
	ctx := c.Request.Context()
	set := s.dshSettings(ctx)
	reqHost := requestHost(c.Request)
	if reqHost != "" && reqHost != strings.ToLower(strings.TrimSpace(set.Domain)) {
		s.dsh.mu.Lock()
		s.dsh.consoleHost = reqHost
		s.dsh.mu.Unlock()
	}
	var domainErr error
	if set.Enabled {
		domainErr = s.dshSavedDomainError(ctx, set.Domain, reqHost)
	}
	if domainErr != nil {
		s.dsh.mu.Lock()
		changed := s.dsh.domainErr != domainErr.Error() || s.dsh.domain != ""
		s.dsh.domain = ""
		s.dsh.domainErr = domainErr.Error()
		s.dsh.mu.Unlock()
		if changed {
			s.wakeDSH()
		}
	}
	_, _, running := s.dshEndpoint()
	agent := s.agentStatus()
	st := agent.Status
	if st.State == "" {
		st.State = "stopped"
	}
	if st.Logs == nil {
		st.Logs = []string{}
	}
	switch {
	case domainErr != nil:
		running = false
		st.State, st.Error = "failed", domainErr.Error()
	case running:
		st.State = "running"
	case s.dsh.endpoint == nil && set.Enabled && set.Version != "" && time.Since(agent.Heartbeat) > 3*time.Minute:
		st.State, st.Error = "failed", "dsh 管理进程没有在运行"
		if dshExternal() {
			st.Error += "，请检查 systemd 单元 weir-dsh"
		}
	case st.State == "running":
		st.State = "starting" // 进程在跑，但还是上一份期望状态
		if agent.Waiting == "" {
			agent.Waiting = "dsh 正在按中心的新设置重启（中心升级或重启后会这样，通常不到一分钟）"
		}
	}
	supported := ""
	if err := dsh.Supported(); err != nil {
		supported = err.Error()
	}
	installed := s.dshInstaller().List()
	if installed == nil {
		installed = []dsh.Installed{}
	}
	meta := s.dshRuntimeMeta(agent)
	plugin := gin.H{"label": meta.PluginLabel, "note": meta.PluginNote, "loaded": agent.Plugin, "error": agent.PluginError, "verified": meta.Verified}
	waiting := ""
	if !running && domainErr == nil {
		waiting = agent.Waiting
	}
	c.JSON(200, gin.H{
		"settings":           set,
		"status":             st,
		"waiting":            waiting,
		"installed":          installed,
		"unsupported":        supported,
		"ready":              domainErr == nil && running && s.dshDomain() != "",
		"plugin":             plugin,
		"generation":         meta.Generation,
		"desired_generation": meta.DesiredGeneration,
	})
}

// putDSHSettings 保存 dsh 的启用状态、地址与后台分析开关。
// 地址必须与当前控制台同站、不同源，且生产域名不允许同主机不同端口。
func (s *Server) putDSHSettings(c *gin.Context) {
	var req struct {
		Enabled     bool   `json:"enabled"`
		Domain      string `json:"domain"`
		AutoAnalyze bool   `json:"auto_analyze"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	domain := strings.ToLower(strings.TrimSpace(req.Domain))
	if domain != "" {
		if err := s.validateDSHDomainAgainstConsole(ctx, domain, requestHost(c.Request)); err != nil {
			failDetail(c, 400, "invalid_dsh_domain", err.Error(), nil)
			return
		}
	}
	if req.Enabled && domain == "" {
		failDetail(c, 400, "invalid_dsh_domain", "启用前请填写 dsh 子域名", nil)
		return
	}
	set := s.dshSettings(ctx)
	set.Enabled, set.Domain, set.AutoAnalyze = req.Enabled, domain, req.AutoAnalyze
	if err := s.saveDSHSettings(ctx, set); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.dsh.mu.Lock()
	s.dsh.domainErr = ""
	if h := requestHost(c.Request); h != "" && h != domain {
		s.dsh.consoleHost = h
	}
	s.dsh.mu.Unlock()
	s.audit(c, "dsh.settings", domain, "ok")
	c.JSON(200, gin.H{"settings": set})
}

func dshHostOnly(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if h == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.Trim(h, "[]")
	return strings.TrimRight(h, ".")
}

func isProductionDSHHost(host string) bool {
	h := dshHostOnly(host)
	return h != "" && net.ParseIP(h) == nil && h != "localhost" && !strings.HasSuffix(h, ".localhost")
}

func dshSite(h string) string {
	h = dshHostOnly(h)
	if net.ParseIP(h) != nil || !strings.Contains(h, ".") {
		return h
	}
	if s, err := publicsuffix.EffectiveTLDPlusOne(h); err == nil {
		return s
	}
	return h
}

// checkDSHDomain：合法主机名（可带端口），与控制台不同源但同站；非 IP 且非 localhost/.localhost 的生产域名禁止同主机不同端口。
func checkDSHDomain(domain, console string) error {
	domain = strings.ToLower(strings.TrimSpace(domain))
	console = strings.ToLower(strings.TrimSpace(console))
	if !validHost(domain) || strings.ContainsAny(domain, "[]") {
		return errors.New("子域名格式无效")
	}
	if domain == console {
		return errors.New("dsh 子域名不能与控制台地址相同")
	}
	a, b := dshHostOnly(domain), dshHostOnly(console)
	if a == "" || b == "" {
		return errors.New("子域名格式无效")
	}
	if isProductionDSHHost(a) && a == b {
		return fmt.Errorf("生产域名不支持同主机不同端口（浏览器按主机名共享 Cookie，无法隔离会话）；请改用独立子域名（例如 dsh.%s）", dshSite(b))
	}
	if dshSite(a) != dshSite(b) {
		return fmt.Errorf("dsh 子域名必须与控制台 %s 属于同一站点（例如 k3f9x2.%s）", b, dshSite(b))
	}
	return nil
}

func (s *Server) validateDSHDomainAgainstConsole(ctx context.Context, domain, reqHost string) error {
	if err := checkDSHDomain(domain, reqHost); err != nil {
		return err
	}
	if origin := s.centerOrigin(ctx); origin != "" {
		if u, err := url.Parse(origin); err == nil && u.Host != "" {
			if err := checkDSHDomain(domain, u.Host); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) dshSavedDomainError(ctx context.Context, domain, reqHost string) error {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return nil
	}
	a := dshHostOnly(domain)
	if !isProductionDSHHost(a) {
		return nil
	}
	var candidates []string
	if origin := s.centerOrigin(ctx); origin != "" {
		if u, err := url.Parse(origin); err == nil && u.Host != "" {
			candidates = append(candidates, u.Host)
		}
	}
	if reqHost != "" {
		candidates = append(candidates, reqHost)
	}
	s.dsh.mu.Lock()
	ch := s.dsh.consoleHost
	s.dsh.mu.Unlock()
	if ch != "" {
		candidates = append(candidates, ch)
	}
	for _, cand := range candidates {
		b := dshHostOnly(cand)
		if b != "" && a == b {
			return fmt.Errorf("当前保存的 dsh 地址 %s 与控制台共用同一生产域名 %s（同主机不同端口会共享 Cookie，无法隔离会话），已拒绝启动 dsh；请改为独立子域名（例如 dsh.%s）后保存", domain, b, dshSite(b))
		}
	}
	return nil
}

var errCenterPublicIPUnavailable = errors.New("center_public_ip_unavailable")

func (s *Server) resolveCenterPublicIP(ctx context.Context, reqHost string) (string, error) {
	var candidates []string
	if origin := s.centerOrigin(ctx); origin != "" {
		if u, err := url.Parse(origin); err == nil && u.Host != "" {
			candidates = append(candidates, u.Host)
		}
	}
	if reqHost != "" {
		candidates = append(candidates, reqHost)
	}
	for _, cand := range candidates {
		h := dshHostOnly(cand)
		if h == "" || isLoopbackOrUnspecifiedHost(h) {
			continue
		}
		if ip, err := s.resolveCFOriginIP(ctx, "", h); err == nil {
			return ip.String(), nil
		}
	}
	if s.Store != nil {
		if gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Order(gate.ByID()).All(ctx); err == nil {
			for _, g := range gates {
				if !colocated(g) || strings.TrimSpace(g.PublicHost) == "" {
					continue
				}
				if ip, err := s.resolveCFOriginIP(ctx, "", g.PublicHost); err == nil {
					return ip.String(), nil
				}
			}
		}
	}
	if addrs, err := s.localInterfaceAddrsFn()(); err == nil {
		var v4, v6 string
		multiV4, multiV6 := false, false
		for _, addr := range addrs {
			ipn, ok := addr.(*net.IPNet)
			if !ok || !publicAddr(ipn.IP) || cloudflareIP(ipn.IP) {
				continue
			}
			ipStr := ipn.IP.String()
			if ipn.IP.To4() != nil {
				if v4 == "" {
					v4 = ipStr
				} else if v4 != ipStr {
					multiV4 = true
				}
			} else {
				if v6 == "" {
					v6 = ipStr
				} else if v6 != ipStr {
					multiV6 = true
				}
			}
		}
		if v4 != "" && !multiV4 {
			return v4, nil
		}
		if v6 != "" && !multiV6 {
			return v6, nil
		}
	}
	return "", errCenterPublicIPUnavailable
}

// syncDSHCFDNS 为 dsh 域名在 Cloudflare 上创建/更新 Proxied:false 灰云解析记录（CF 严格可选）。
func (s *Server) syncDSHCFDNS(c *gin.Context) {
	var req struct {
		Domain string `json:"domain"`
	}
	const maxBody = 32 << 10
	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBody+1))
	if err != nil || len(rawBody) > maxBody {
		failure(c, 400, "invalid_request")
		return
	}
	if trimmed := bytes.TrimSpace(rawBody); len(trimmed) > 0 {
		if err := contracts.DecodeStrict(trimmed, &req, maxBody); err != nil {
			failure(c, 400, "invalid_request")
			return
		}
	}
	ctx := c.Request.Context()
	a, err := s.readCFAccount(ctx)
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	if !a.Enabled || a.ZoneID == "" || a.ZoneName == "" {
		failDetail(c, 422, "cf_not_enabled", "Cloudflare DNS 托管未启用（可继续手动配置 DNS）", nil)
		return
	}
	domain := strings.ToLower(strings.TrimSpace(req.Domain))
	if domain == "" {
		domain = strings.ToLower(strings.TrimSpace(s.dshSettings(ctx).Domain))
	}
	if domain == "" {
		failDetail(c, 400, "invalid_dsh_domain", "请先填写或保存 dsh 子域名", nil)
		return
	}
	reqHost := requestHost(c.Request)
	if err := s.validateDSHDomainAgainstConsole(ctx, domain, reqHost); err != nil {
		failDetail(c, 400, "invalid_dsh_domain", err.Error(), nil)
		return
	}
	host := dshHostOnly(domain)
	zoneName := normalizeEdgeAddr(a.ZoneName)
	label, inZone := strings.CutSuffix(host, "."+zoneName)
	validSub := inZone && label != "" && len(host) <= 253
	if validSub {
		for _, part := range strings.Split(label, ".") {
			if !cfDNSLabel(part) {
				validSub = false
				break
			}
		}
	}
	if !validSub {
		failDetail(c, 422, "cf_domain_out_of_zone", fmt.Sprintf("域名 %s 不在当前 Cloudflare Zone（%s）范围内", host, a.ZoneName), nil)
		return
	}
	ip, err := s.resolveCenterPublicIP(ctx, reqHost)
	if err != nil {
		failDetail(c, 422, "center_public_ip_unavailable", "无法解析中心公网 IP，请在 Cloudflare 手动添加灰云解析记录", nil)
		return
	}
	record, err := s.ensureCFGreyHostRecord(ctx, host, ip)
	if err != nil {
		switch {
		case errors.Is(err, errCFUnconfigured):
			failDetail(c, 422, "cf_not_enabled", "Cloudflare DNS 托管未启用（可继续手动配置 DNS）", nil)
		case errors.Is(err, errCFHostOutOfZone):
			failDetail(c, 422, "cf_domain_out_of_zone", fmt.Sprintf("域名 %s 不在当前 Cloudflare Zone（%s）范围内", host, a.ZoneName), nil)
		case errors.Is(err, errCFRecordConflict):
			failure(c, 409, "cf_record_conflict")
		default:
			failCF(c, err)
		}
		return
	}
	s.audit(c, "dsh.cf-dns", host, "ok")
	proxied := false
	if record.Proxied != nil {
		proxied = *record.Proxied
	}
	c.JSON(200, gin.H{
		"record_id": record.ID,
		"hostname":  firstNonEmpty(record.Name, host),
		"type":      record.Type,
		"ip":        firstNonEmpty(record.Content, ip),
		"proxied":   proxied,
	})
}

// frameSite 是控制台 CSP frame-src 允许的来源：控制台所在站点的全部子域名（如 https://*.example.com:*）。
// IP 与 localhost 没有子域名，改为同主机任意端口（本地开发）。
func frameSite(r *http.Request) string {
	scheme, host := requestScheme(r), requestHost(r)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		if ip.To4() == nil {
			host = "[" + host + "]"
		}
		return scheme + "://" + host + ":*"
	}
	if !strings.Contains(host, ".") || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return scheme + "://localhost:* " + scheme + "://*.localhost:*"
	}
	site, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		site = host
	}
	return scheme + "://*." + site + ":*"
}

func (s *Server) dshReleases(c *gin.Context) {
	profile, err := s.aiProfile(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "ai_profile_unavailable", err)
		return
	}
	meta, err := validatePlugin(profile.Effective.Plugin)
	if err != nil {
		failInternal(c, 503, "ai_profile_unavailable", err)
		return
	}
	list, err := s.dshInstaller().Releases(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		c.AbortWithStatusJSON(502, gin.H{"error": gin.H{"code": "upstream_unavailable", "message": "无法获取 dsh 版本：" + err.Error()}})
		return
	}
	// verified：在 Weir 插件已验证的版本范围内（「Weir 助手」预设与后台分析可用）
	out := make([]gin.H, 0, len(list))
	for _, r := range list {
		verified, _ := dsh.InRange(r.Version, meta.Weir.DSH)
		out = append(out, gin.H{"version": r.Version, "published_at": r.PublishedAt, "tags": r.Tags, "verified": verified})
	}
	c.JSON(200, gin.H{"releases": out})
}

// fetchDSH 在后台下载并校验一个版本（任务：进度、日志、可取消，见 jobs.go）。
func (s *Server) fetchDSH(c *gin.Context) {
	var req struct {
		Version string `json:"version"`
	}
	if !bind(c, &req) {
		return
	}
	if !dsh.ValidVersion(req.Version) {
		failure(c, 400, "invalid_version")
		return
	}
	if err := dsh.Supported(); err != nil {
		failDetail(c, 409, "dsh_unsupported", err.Error(), nil)
		return
	}
	actor, ip := c.GetInt("user_id"), c.ClientIP()
	traced := inheritTrace(context.Background(), c.Request.Context())
	job := s.jobs.Start("dsh:"+req.Version, "dsh", "dsh "+req.Version, func(bg context.Context, run JobRun) (map[string]any, error) {
		in := s.dshInstaller()
		in.Progress = func(p dsh.Progress) {
			run.Progress(fetch.Progress{Done: p.Done, Total: p.Total, Speed: int64(p.Speed)})
		}
		in.Step, in.Log = run.Stage, run.Log
		meta, err := in.Install(bg, req.Version)
		res := "ok"
		if err != nil {
			res = "failed"
		}
		finCtx, finCancel := s.jobFinishContext(bg, traced, jobFinishTimeout)
		defer finCancel()
		_, _ = s.Store.Ent.Audit.Create().SetActor(actor).SetAction("dsh.fetch").SetTarget(req.Version).SetResult(res).SetIP(ip).Save(finCtx)
		if err != nil {
			return nil, err
		}
		// 还没有当前版本时，下载完的这一个就是当前版本：首次配置不用再去点「设为当前」
		if set := s.dshSettings(finCtx); set.Version == "" {
			set.Version = req.Version
			if err := s.saveDSHSettings(finCtx, set); err != nil {
				return nil, err
			}
			run.Log("已设为当前版本")
		}
		return map[string]any{"integrity": meta.Integrity, "registry": meta.Registry}, nil
	})
	c.JSON(202, gin.H{"job": job})
}

// setDSHVersion 切换版本：记下上一版本以便回退；管理进程据新的期望状态停掉旧版本、备份 dsh 的会话与设置，再按新版本启动。
func (s *Server) setDSHVersion(c *gin.Context) {
	var req struct {
		Version string `json:"version"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	if !dsh.ValidVersion(req.Version) || !s.dshInstaller().Has(req.Version) {
		failure(c, 409, "dsh_not_installed")
		return
	}
	set := s.dshSettings(ctx)
	if set.Version != req.Version {
		if set.Version != "" {
			set.Previous = set.Version
		}
		set.Version = req.Version
		if err := s.saveDSHSettings(ctx, set); err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
	}
	s.audit(c, "dsh.version", req.Version, "ok")
	c.JSON(200, gin.H{"settings": set})
}

func (s *Server) removeDSHVersion(c *gin.Context) {
	v := c.Param("version")
	if set := s.dshSettings(c.Request.Context()); v == set.Version {
		failure(c, 409, "dsh_version_in_use")
		return
	}
	if err := s.dshInstaller().Remove(v); err != nil {
		failure(c, 400, "invalid_version")
		return
	}
	s.audit(c, "dsh.remove", v, "ok")
	c.Status(204)
}

// restartDSH 换一个 Generation，管理进程据此重启 dsh。
func (s *Server) restartDSH(c *gin.Context) {
	s.dsh.mu.Lock()
	s.dsh.force = true
	s.dsh.mu.Unlock()
	s.wakeDSH()
	s.audit(c, "dsh.restart", "", "ok")
	c.Status(202)
}

// dshTicket 给 dsh 窗口签发一次性票据（60 秒），绑定当前管理员会话与控制台来源。
func (s *Server) dshTicket(c *gin.Context) {
	var req struct {
		Drawer string `json:"drawer"`
	}
	const maxTicketBody = 4 << 10
	rawBody, readErr := io.ReadAll(io.LimitReader(c.Request.Body, maxTicketBody+1))
	if readErr != nil || len(rawBody) > maxTicketBody {
		failure(c, 400, "invalid_request")
		return
	}
	if trimmed := bytes.TrimSpace(rawBody); len(trimmed) > 0 {
		if err := contracts.DecodeStrict(trimmed, &req, maxTicketBody); err != nil {
			failure(c, 400, "invalid_request")
			return
		}
	}
	drawer := strings.TrimSpace(req.Drawer)
	if drawer != "" && !drawerIDPattern.MatchString(drawer) {
		failure(c, 400, "invalid_drawer")
		return
	}
	ctx := c.Request.Context()
	traceID := c.GetString("trace_id")
	if traceID == "" {
		traceID = taskTrace(ctx)
	}
	meta := s.dshRuntimeMeta(s.agentStatus())
	domain := s.dshDomain()
	if domain == "" {
		slog.Warn("dsh ticket issue failed",
			"trace_id", traceID,
			"drawer", drawer,
			"generation", meta.Generation,
			"desired_generation", meta.DesiredGeneration,
			"ready", false,
			"reason", "dsh_not_enabled",
		)
		failure(c, 409, "dsh_not_enabled")
		return
	}
	if _, _, ok := s.dshEndpoint(); !ok {
		slog.Warn("dsh ticket issue failed",
			"trace_id", traceID,
			"drawer", drawer,
			"generation", meta.Generation,
			"desired_generation", meta.DesiredGeneration,
			"ready", false,
			"reason", "dsh_not_running",
		)
		failure(c, 503, "dsh_not_running")
		return
	}
	t := randomToken(32)
	ticketHash := digest(t)
	now := time.Now().UTC()
	sessKey := c.GetString("session_key")
	b, err := json.Marshal(dshGrant{
		UserID:     c.GetInt("user_id"),
		SessionKey: sessKey,
		Origin:     requestOrigin(c.Request),
		TraceID:    traceID,
		Drawer:     drawer,
		IssuedAt:   now,
		TicketHash: ticketHash,
	})
	if err != nil {
		failInternal(c, 500, "dsh_ticket_unavailable", err)
		return
	}
	if err := s.Store.KV.Set(ctx, "dsh-ticket:"+ticketHash, string(b), time.Minute); err != nil {
		failInternal(c, 503, "dsh_ticket_unavailable", err)
		return
	}
	s.saveDSHDiag(ctx, ticketHash, dshTicketDiag{
		SessionKey: sessKey,
		TraceID:    traceID,
		Drawer:     drawer,
		IssuedAt:   now,
		Reached:    false,
		Stage:      "issued",
	})
	slog.Info("dsh ticket issued",
		"trace_id", traceID,
		"drawer", drawer,
		"generation", meta.Generation,
		"desired_generation", meta.DesiredGeneration,
		"ready", true,
	)
	s.audit(c, "dsh.open", "", "ok")
	c.JSON(200, gin.H{"url": requestScheme(c.Request) + "://" + domain + dshOpenPath + "?t=" + t, "trace_id": traceID})
}

// dshTicketCheck 检查当前管理员刚签发的一次性票据是否已通过浏览器 iframe 抵达 dsh 子域名网关并返回阶段诊断。
func (s *Server) dshTicketCheck(c *gin.Context) {
	t := c.Query("t")
	if len(t) != 64 {
		failure(c, 400, "invalid_ticket")
		return
	}
	raw, ok, err := s.Store.KV.Get(c.Request.Context(), dshDiagKey(digest(t)))
	if err != nil {
		failInternal(c, 503, "dsh_ticket_unavailable", err)
		return
	}
	if !ok {
		c.JSON(200, gin.H{"reached": false})
		return
	}
	var diag dshTicketDiag
	if err := json.Unmarshal([]byte(raw), &diag); err != nil {
		slog.WarnContext(c.Request.Context(), "decode dsh ticket diag failed", "err", sanitizeReasonError(err))
		c.JSON(200, gin.H{"reached": false})
		return
	}
	if diag.SessionKey != c.GetString("session_key") {
		c.JSON(200, gin.H{"reached": false})
		return
	}
	c.JSON(200, gin.H{
		"reached":     diag.Reached,
		"trace_id":    diag.TraceID,
		"stage":       diag.Stage,
		"reason":      diag.Reason,
		"ms":          diag.MS,
		"status_code": diag.StatusCode,
	})
}

//go:embed dshskills
var dshSkillsFS embed.FS

// writeDSHSkills 把随程序发布的 skill 写到 control/skills/（dsh 只读），返回目录。
func (s *Server) writeDSHSkills(profile aiProfileView) (string, error) {
	root := filepath.Join(s.dshLayout().Control(), "skills")
	var err error
	if err = dsh.SharedDir(root); err != nil {
		return "", err
	}
	b, err := json.Marshal(profile.Effective.Skills)
	if err != nil {
		return "", fmt.Errorf("编码有效技能列表失败：%w", err)
	}
	sum := sha256.Sum256(b)
	name := hex.EncodeToString(sum[:])
	dir := filepath.Join(root, name)
	if st, e := os.Lstat(dir); e == nil {
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("effective skills directory is invalid")
		}
		if err := verifyEffectiveSkills(dir, profile.Effective.Skills); err != nil {
			return "", err
		}
		return dir, nil
	} else if !os.IsNotExist(e) {
		return "", e
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer r.Close()
	if err = r.RemoveAll(name + ".new"); err != nil {
		return "", err
	}
	tmp := filepath.Join(root, name+".new")
	if err = dsh.SharedDir(tmp); err != nil {
		return "", err
	}
	for file, body := range profile.Effective.Skills {
		dest := filepath.Join(tmp, filepath.FromSlash(file))
		if err = dsh.SharedDir(filepath.Dir(dest)); err != nil {
			return "", err
		}
		if err = dsh.WriteSharedBytes(dest, []byte(body)); err != nil {
			return "", err
		}
	}
	if err = os.Rename(tmp, dir); err != nil {
		return "", err
	}
	return dir, nil
}

func verifyEffectiveSkills(dir string, expected map[string]string) error {
	found := 0
	err := filepath.WalkDir(dir, func(name string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return errors.New("effective skill symlink is not allowed")
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		want, ok := expected[filepath.ToSlash(rel)]
		info, err := entry.Info()
		if !ok || err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(want)) {
			return errors.New("effective skills content mismatch")
		}
		b, err := os.ReadFile(name)
		if err != nil || string(b) != want {
			return errors.New("effective skills content mismatch")
		}
		found++
		return nil
	})
	if err != nil {
		return err
	}
	if found != len(expected) {
		return errors.New("effective skill file is missing")
	}
	return nil
}

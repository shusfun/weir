package dsh

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Paths 是一次运行用到的目录与程序。
type Paths struct {
	Node        string // node 程序
	Bin         string // dsh 的 lib/bin.js
	Dir         string // 托管根目录
	Environment map[string]string
	Observe     Observer
}

func (p Paths) Home() string { return filepath.Join(p.Dir, "home") }
func (p Paths) Work() string { return filepath.Join(p.Dir, "work") }

// env 是 dsh 进程的完整环境：只给运行需要的变量，不继承中心的任何环境变量（数据库、加密密钥等）。
// 宿主显式允许的服务端配置由 Paths.Environment 提供。
func (p Paths) env() []string {
	env := []string{
		"PATH=" + filepath.Dir(p.Node) + ":/usr/local/bin:/usr/bin:/bin",
		"HOME=" + filepath.Join(p.Dir, "user"),
		"DSH_HOME=" + p.Home(),
		"LANG=C.UTF-8",
	}
	for key, value := range p.Environment {
		if allowedEnvironment(key) {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// prepare 建好目录；宿主负责在调用前切换到受限运行身份。
func (p Paths) prepare() error {
	for _, d := range []string{p.Home(), p.Work(), filepath.Join(p.Dir, "user")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// FreePort 取一个本机回环上的空闲端口。
func FreePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// WebOptions 是 dsh Web 服务的启动参数。
type WebOptions struct {
	Paths
	Version     string
	Port        int
	TrustedHost string // 浏览器看到的 dsh 子域名（含端口时一并写上）
	PublicURL   string
	Patches     []string // 工作区、基础预设、宿主插件，后层覆盖前层
}

// Status 是 dsh Web 进程的状态。
type Status struct {
	State     string    `json:"state"` // stopped / starting / running / failed
	Version   string    `json:"version,omitempty"`
	Error     string    `json:"error,omitempty"`
	StartedAt time.Time `json:"started_at,omitempty"`
	Logs      []string  `json:"logs"`
}

// Runner 管理一个 dsh Web 进程。启动令牌只保存在内存里，从不写进日志或返回给页面。
type Runner struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	opts    WebOptions
	status  Status
	token   string
	stopped bool
	done    chan struct{}
}

var launchLine = regexp.MustCompile(`dsh web: (\S+)`)
var tokenParam = regexp.MustCompile(`token=[A-Za-z0-9_-]+`)

// Start 启动 dsh Web 并等待它打印启动地址（最多 2 分钟）；已有进程时先停止。
func (r *Runner) Start(ctx context.Context, o WebOptions) (err error) {
	end := observe(ctx, "dsh.start", o.Observe)
	defer func() { end(err) }()
	if err = Supported(); err != nil {
		return err
	}
	r.Stop()
	if err := o.prepare(); err != nil {
		return err
	}
	args := []string{o.Bin, "--profile", "web"}
	for _, p := range o.Patches {
		args = append(args, "--patch", p)
	}
	args = append(args, "--no-open", "--port", fmt.Sprint(o.Port), "--trusted-host", o.TrustedHost)
	if o.PublicURL != "" {
		args = append(args, "--public-url", o.PublicURL)
	}
	cmd := exec.Command(o.Node, args...)
	cmd.Dir, cmd.Env = o.Work(), o.env()
	setProcAttr(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err = cmd.Start(); err != nil {
		return err
	}
	ready := make(chan string, 1)
	done := make(chan struct{})
	r.mu.Lock()
	r.cmd, r.opts, r.token, r.stopped, r.done = cmd, o, "", false, done
	r.status = Status{State: "starting", Version: o.Version, StartedAt: time.Now().UTC()}
	r.mu.Unlock()
	go r.read(stdout, ready)
	go func() {
		err := cmd.Wait()
		r.mu.Lock()
		if r.cmd == cmd {
			r.token = ""
			if r.stopped {
				r.status.State = "stopped"
			} else {
				r.status.State = "failed"
				r.status.Error = "dsh 进程已退出"
				if err != nil {
					r.status.Error += "：" + err.Error()
				}
			}
		}
		r.mu.Unlock()
		close(done)
	}()
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	select {
	case token := <-ready:
		r.mu.Lock()
		r.token, r.status.State = token, "running"
		r.mu.Unlock()
		return nil
	case <-done:
		return errors.New(r.Status().Error)
	case <-timer.C:
	case <-ctx.Done():
	}
	r.Stop()
	r.mu.Lock()
	r.status.State, r.status.Error = "failed", "dsh 启动超时"
	r.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return context.DeadlineExceeded
}

// read 收集输出：识别启动地址取出令牌；日志里的令牌一律打码。
func (r *Runner) read(out io.Reader, ready chan<- string) {
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	sent := false
	for sc.Scan() {
		line := sc.Text()
		if m := launchLine.FindStringSubmatch(line); m != nil && !sent {
			if u, err := url.Parse(m[1]); err == nil && u.Query().Get("token") != "" {
				ready <- u.Query().Get("token")
				sent = true
			}
		}
		line = tokenParam.ReplaceAllString(line, "token=<已隐藏>")
		r.mu.Lock()
		r.status.Logs = append(r.status.Logs, line)
		if len(r.status.Logs) > 80 {
			r.status.Logs = r.status.Logs[len(r.status.Logs)-80:]
		}
		r.mu.Unlock()
	}
}

// Stop 结束进程（连同它启动的子进程）。
func (r *Runner) Stop() {
	r.mu.Lock()
	cmd, done := r.cmd, r.done
	r.stopped = true
	r.mu.Unlock()
	if cmd == nil || cmd.Process == nil || done == nil {
		return
	}
	select {
	case <-done:
		return
	default:
	}
	terminate(cmd)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		kill(cmd)
		<-done
	}
}

// Status 返回当前状态（日志已打码）。
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.status
	if s.State == "" {
		s.State = "stopped"
	}
	s.Logs = append([]string(nil), r.status.Logs...)
	return s
}

// Endpoint 返回正在运行的 dsh 的回环地址与启动令牌。
func (r *Runner) Endpoint() (addr, token string, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status.State != "running" || r.token == "" {
		return "", "", false
	}
	return fmt.Sprintf("127.0.0.1:%d", r.opts.Port), r.token, true
}

// Options 返回当前进程的启动参数（判断是否需要重启）。
func (r *Runner) Options() WebOptions {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.opts
}

// EnsureProfile 确保 DSH_HOME 下有名为 name 的 profile（从官方模板复制），并写入中心维护的补丁层。
func EnsureProfile(ctx context.Context, p Paths, name, template string, patch []byte) error {
	if err := Supported(); err != nil {
		return err
	}
	if !namespacePattern.MatchString(name) || (template != "headless" && template != "web") {
		return errors.New("invalid profile or template")
	}
	if err := p.prepare(); err != nil {
		return err
	}
	dir := filepath.Join(p.Home(), "profiles", name)
	if _, err := os.Stat(filepath.Join(dir, "cordis.yml")); err != nil {
		cmd := exec.CommandContext(ctx, p.Node, p.Bin, "--profile", name, "--from-default-profile", template, "--help")
		cmd.Dir, cmd.Env = p.Work(), p.env()
		setProcAttr(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("创建 dsh profile 失败：%s", tail(string(out), 300))
		}
	}
	return os.WriteFile(filepath.Join(dir, "cordis.patch.yml"), patch, 0o600)
}

// Usage 是一次 headless 运行从 --json 事件流中实测汇总的 token 用量。
// 上游 dsh-llm 的 inputTokens 为未命中缓存输入（disjoint），UncachedInputTokens/PromptTokens 统一归一化口径。
type Usage struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	ReasoningTokens  int64 `json:"reasoning_tokens"`
	Steps            int   `json:"steps"`
	Complete         bool  `json:"complete"`
}

// UncachedInputTokens 返回未命中缓存且不含缓存写入的纯输入 token（兼容上游 disjoint 与包含型输入口径）。
func (u Usage) UncachedInputTokens() int64 {
	cached := max(int64(0), u.CacheReadTokens) + max(int64(0), u.CacheWriteTokens)
	if u.TotalTokens > 0 && cached > 0 && u.InputTokens >= cached && u.InputTokens+u.OutputTokens == u.TotalTokens {
		return u.InputTokens - cached
	}
	return max(int64(0), u.InputTokens)
}

// PromptTokens 返回总输入 token（未命中输入 + 缓存命中 + 缓存写入）。
func (u Usage) PromptTokens() int64 {
	return u.UncachedInputTokens() + max(int64(0), u.CacheReadTokens) + max(int64(0), u.CacheWriteTokens)
}

// EffectiveTotalTokens 返回总 token（缺省按总输入+输出计算）。
func (u Usage) EffectiveTotalTokens() int64 {
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.PromptTokens() + u.OutputTokens
}

// Result 是一次 headless 运行的结果（来自 --json 事件流）。
type Result struct {
	State     string   `json:"state,omitempty"`
	SessionID string   `json:"session_id,omitempty"`
	Model     string   `json:"model,omitempty"`
	ToolCalls []string `json:"tool_calls"`
	Final     string   `json:"final"`
	Completed bool     `json:"completed"`
	Error     string   `json:"error,omitempty"`
	Usage     *Usage   `json:"usage,omitempty"`
}

// RunHeadless 用指定 profile 跑一个任务。dsh 在工具连不上时仍可能以 0 退出，所以结果以事件流为准。
func RunHeadless(ctx context.Context, p Paths, profile, task string) (result Result, err error) {
	end := observe(ctx, "dsh.task", p.Observe)
	defer func() { end(err) }()
	if err = Supported(); err != nil {
		return Result{State: "failed"}, err
	}
	if !namespacePattern.MatchString(profile) {
		return Result{State: "failed"}, errors.New("invalid profile name")
	}
	cmd := exec.CommandContext(ctx, p.Node, p.Bin, "--profile", profile, "--json", task)
	cmd.Dir, cmd.Env = p.Work(), p.env()
	setProcAttr(cmd)
	cmd.Cancel = func() error { kill(cmd); return nil }
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	var stderr strings.Builder
	cmd.Stderr = &limited{w: &stderr, n: 4096}
	if err = cmd.Start(); err != nil {
		return Result{}, err
	}
	res := parseEvents(out)
	if err = cmd.Wait(); err != nil && res.Error == "" {
		res.Error = strings.TrimSpace(tail(stderr.String(), 300))
		if res.Error == "" {
			res.Error = err.Error()
		}
	}
	if ctx.Err() != nil {
		res.State = "cancelled"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			res.State = "timeout"
		}
		return res, ctx.Err()
	}
	if err != nil {
		res.State = "failed"
		return res, errors.New("dsh process exited unsuccessfully")
	}
	if res.Error != "" {
		res.State = "failed"
		return res, errors.New("dsh task failed")
	}
	if !res.Completed {
		res.State = "unknown"
		return res, errors.New("dsh task completion unknown")
	}
	res.State = "succeeded"
	return res, nil
}

type rawStepUsage struct {
	InputTokens      *int64 `json:"inputTokens"`
	OutputTokens     *int64 `json:"outputTokens"`
	TotalTokens      *int64 `json:"totalTokens"`
	CacheReadTokens  *int64 `json:"cacheReadTokens"`
	CacheWriteTokens *int64 `json:"cacheWriteTokens"`
	ReasoningTokens  *int64 `json:"reasoningTokens"`
}

func parseEvents(r io.Reader) Result {
	var res Result
	var usage Usage
	allStepsComplete := true
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var e struct {
			Type      string        `json:"type"`
			SessionID string        `json:"sessionId"`
			Model     string        `json:"model"`
			Tool      string        `json:"tool"`
			Text      string        `json:"text"`
			Phase     string        `json:"phase"`
			Message   string        `json:"message"`
			Usage     *rawStepUsage `json:"usage"`
			Reason    struct {
				Kind string `json:"kind"`
			} `json:"reason"`
		}
		// json-err-tolerated: skip malformed JSONL event line from subprocess stdout stream
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			slog.Warn("dsh: skip invalid event json line", "err", err)
			continue
		}
		if e.SessionID != "" && res.SessionID == "" {
			res.SessionID = e.SessionID
		}
		if e.Model != "" {
			res.Model = e.Model
		}
		switch e.Type {
		case "session":
			if e.SessionID != "" {
				res.SessionID = e.SessionID
			}
		case "tool_call":
			res.ToolCalls = append(res.ToolCalls, e.Tool)
		case "final":
			res.Final = e.Text
			if e.SessionID != "" {
				res.SessionID = e.SessionID
			}
		case "status":
			switch e.Phase {
			case "step_end":
				usage.Steps++
				if e.Usage == nil || e.Usage.InputTokens == nil || e.Usage.OutputTokens == nil || *e.Usage.InputTokens < 0 || *e.Usage.OutputTokens < 0 {
					allStepsComplete = false
				} else {
					usage.InputTokens += *e.Usage.InputTokens
					usage.OutputTokens += *e.Usage.OutputTokens
					if e.Usage.TotalTokens != nil && *e.Usage.TotalTokens >= 0 {
						usage.TotalTokens += *e.Usage.TotalTokens
					}
					if e.Usage.CacheReadTokens != nil && *e.Usage.CacheReadTokens >= 0 {
						usage.CacheReadTokens += *e.Usage.CacheReadTokens
					}
					if e.Usage.CacheWriteTokens != nil && *e.Usage.CacheWriteTokens >= 0 {
						usage.CacheWriteTokens += *e.Usage.CacheWriteTokens
					}
					if e.Usage.ReasoningTokens != nil && *e.Usage.ReasoningTokens >= 0 {
						usage.ReasoningTokens += *e.Usage.ReasoningTokens
					}
				}
			case "turn_end":
				res.Completed = e.Reason.Kind == "completed"
			}
		case "error":
			res.Error = e.Message
		}
	}
	if usage.Steps > 0 {
		usage.Complete = allStepsComplete
		res.Usage = &usage
	}
	return res
}

type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		l.n -= k
		_, _ = l.w.Write(p[:k])
	}
	return len(p), nil
}

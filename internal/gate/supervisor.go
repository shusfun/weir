package gate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
)

// defaultArgs 是驱动没有给出参数时（旧状态文件）的运行与自检参数。
func defaultArgs(name string) kernelconf.KernelArgs {
	if name == "mihomo" {
		return kernelconf.KernelArgs{Run: []string{"-f", "{config}"}, Check: []string{"-t", "-f", "{config}"}}
	}
	if name == "sing-box" {
		return kernelconf.KernelArgs{Run: []string{"run", "-c", "{config}"}, Check: []string{"check", "-c", "{config}"}}
	}
	return kernelconf.KernelArgs{Run: []string{"run", "-config", "{config}"}, Check: []string{"run", "-test", "-config", "{config}"}}
}

// kernelArgs 返回内核的运行参数与配置自检参数（{config} 已换成路径）。参数来自驱动，必须通过校验。
func kernelArgs(name string, a kernelconf.KernelArgs, config string) (run, test []string, err error) {
	if len(a.Run) == 0 && len(a.Check) == 0 {
		a = defaultArgs(name)
	}
	if err = kernelconf.CheckArgs(a); err != nil {
		return nil, nil, err
	}
	return kernelconf.Args(a.Run, config), kernelconf.Args(a.Check, config), nil
}

// kernelEnv 继承当前环境。sing-box 1.14 把未写域名解析器当成致命错误；
// 钉死某一个 DoH 会让出站拨号跳过 DNS 规则，失败时到不了 UDP。这个变量只放开该检查。
func kernelEnv(name string) []string {
	env := os.Environ()
	if name == "sing-box" {
		env = append(env, "ENABLE_DEPRECATED_MISSING_DOMAIN_RESOLVER=true")
	}
	return env
}

// args 读取某内核已应用的参数（与配置文件放在一起）；没有时用默认参数。
func (s *Supervisor) args(name string) (kernelconf.KernelArgs, error) {
	var a kernelconf.KernelArgs
	b, err := os.ReadFile(filepath.Join(s.p.CoresDir, name+".args.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return a, nil
		}
		return a, fmt.Errorf("read %s args: %w", name, err)
	}
	if err = json.Unmarshal(b, &a); err != nil {
		return a, fmt.Errorf("decode %s args: %w", name, err)
	}
	return a, nil
}

// SetArgs 保存某内核的运行参数（切换配置时写入，Start 时读取）。
func (s *Supervisor) SetArgs(name string, a kernelconf.KernelArgs) error {
	if err := kernelconf.CheckArgs(a); err != nil {
		return err
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.p.CoresDir, name+".args.json"), b, 0640)
}

// proc 是一个被托管的内核进程。
type proc struct {
	instance string
	name     string
	cmd      *exec.Cmd
	done     chan struct{}
	stopCh   chan struct{}
	stopped  bool
	running  bool
	logs     []string
}

// Supervisor 以子进程托管内核：崩溃后按退避重启；停止时不再拉起；保留最近 200 行输出供诊断。
type Supervisor struct {
	p     Paths
	mu    sync.Mutex
	procs map[string]*proc
	// onLife 在进程异常退出（crash）、无错退出（stop）或自动拉起（recover）时调用。调用方不得再锁 supervisor。
	onLife func(name, kind string, pid *int)
	// shuttingDown 在辅助程序受控关停期间为真：内核退出不记 crash、也不再拉起。
	shuttingDown bool
	// stopGrace / killWait / stableResetAfter / terminate 供测试覆盖，默认先 SIGTERM 等 2 秒再 SIGKILL 兜底，稳定运行 60 秒后重置退避。
	stopGrace        time.Duration
	killWait         time.Duration
	stableResetAfter time.Duration
	terminate        func(*os.Process) bool
}

const (
	defaultStopGrace        = 2 * time.Second
	defaultKillWait         = 8 * time.Second
	defaultStableResetAfter = 60 * time.Second
	maxSupervisorLineBytes  = 8192
)

func NewSupervisor(p Paths) *Supervisor { return &Supervisor{p: p, procs: map[string]*proc{}} }

func (s *Supervisor) binary(name string) (string, error) {
	v, err := os.ReadFile(filepath.Join(s.p.KernelsDir, name+".version"))
	if err != nil {
		return "", errors.New(name + " is not installed")
	}
	return filepath.Join(s.p.KernelsDir, name+"-"+strings.TrimSpace(string(v))), nil
}

func (s *Supervisor) config(name string) string { return filepath.Join(s.p.CoresDir, name+".json") }

// BeginShutdown 标记辅助程序进入受控关停：关停期间内核退出不记 crash、也不再启动或拉起。
func (s *Supervisor) BeginShutdown() {
	s.mu.Lock()
	s.shuttingDown = true
	s.mu.Unlock()
}

// Start 启动（或重启）某个内核，并持续守护直到 Stop。
func (s *Supervisor) Start(name string) error {
	s.mu.Lock()
	shuttingDown := s.shuttingDown
	s.mu.Unlock()
	if shuttingDown {
		return errors.New(name + " supervisor shutting down")
	}
	s.Stop(name)
	bin, err := s.binary(name)
	if err != nil {
		return err
	}
	pr := &proc{name: name, done: make(chan struct{}), stopCh: make(chan struct{})}
	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return errors.New(name + " supervisor shutting down")
	}
	s.procs[name] = pr
	s.mu.Unlock()
	started := make(chan error, 1)
	go s.keep(pr, bin, started)
	return <-started
}

func (s *Supervisor) keep(pr *proc, bin string, started chan<- error) {
	defer close(pr.done)
	s.mu.Lock()
	if pr.stopCh == nil {
		pr.stopCh = make(chan struct{})
	}
	stopCh := pr.stopCh
	stableAfter := s.stableResetAfter
	if stableAfter <= 0 {
		stableAfter = defaultStableResetAfter
	}
	s.mu.Unlock()
	backoff := time.Second
	first := true
	for {
		s.mu.Lock()
		stopped := pr.stopped || s.shuttingDown
		s.mu.Unlock()
		if stopped {
			if first {
				started <- errors.New(pr.name + " stopped before start")
			}
			return
		}
		loadedArgs, err := s.args(pr.name)
		var run []string
		if err == nil {
			run, _, err = kernelArgs(pr.name, loadedArgs, s.config(pr.name))
		}
		if err != nil {
			if first {
				started <- err
			}
			return
		}
		cmd := exec.Command(bin, run...)
		cmd.Env = kernelEnv(pr.name)
		dropPrivileges(cmd, s.p.RunAs)
		var out io.ReadCloser
		var pipeErr error
		out, pipeErr = cmd.StdoutPipe()
		if pipeErr != nil {
			err = pipeErr
		} else {
			cmd.Stderr = cmd.Stdout
			err = cmd.Start()
		}
		// 先记下进程再通知已启动：紧接着的下一次应用要据此认出端口是自己的内核占着，不当成别的程序。
		runStart := time.Time{}
		if err == nil {
			runStart = time.Now()
			s.mu.Lock()
			pr.cmd = cmd
			pr.running = true
			pr.instance = newEpoch()
			s.mu.Unlock()
		}
		// 首次启动不算恢复：先记下是否首启，再清标记。
		wasFirst := first
		if first {
			started <- err
			first = false
		}
		var startedPID *int
		if err == nil && cmd.Process != nil {
			pid := cmd.Process.Pid
			startedPID = &pid
			if !wasFirst {
				s.emitLife(pr.name, "recover", startedPID)
			}
		}
		if err == nil {
			s.collect(pr, out)
			err = cmd.Wait()
			s.mu.Lock()
			pr.running = false
			s.mu.Unlock()
		}
		s.mu.Lock()
		stopped = pr.stopped || s.shuttingDown
		last := ""
		if n := len(pr.logs); n > 0 {
			last = pr.logs[n-1]
		}
		s.mu.Unlock()
		if stopped {
			return
		}
		if !runStart.IsZero() && time.Since(runStart) >= stableAfter {
			backoff = time.Second
		}
		kind := "crash"
		if err == nil {
			kind = "stop"
		}
		s.emitLife(pr.name, kind, startedPID)
		// 内核输出只留在内存（重启辅助程序就没了），退出原因要写进服务日志；IP 与诊断接口一样遮盖。
		log.Printf("%s exited (%v), restarting in %s; last output: %s", pr.name, err, backoff, maskIPs(last))
		timer := time.NewTimer(backoff)
		select {
		case <-stopCh:
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (s *Supervisor) appendLogLine(pr *proc, line string) {
	s.mu.Lock()
	pr.logs = append(pr.logs, line)
	if len(pr.logs) > 200 {
		pr.logs = pr.logs[len(pr.logs)-200:]
	}
	s.mu.Unlock()
}

func (s *Supervisor) collect(pr *proc, r io.Reader) {
	if r == nil {
		return
	}
	br := bufio.NewReaderSize(r, 4096)
	var line []byte
	truncated := false
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			if !truncated {
				rem := maxSupervisorLineBytes - len(line)
				if rem > 0 {
					if len(chunk) > rem {
						line = append(line, chunk[:rem]...)
						truncated = true
					} else {
						line = append(line, chunk...)
					}
				} else {
					truncated = true
				}
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			// 超长单行持续排空到换行，避免内核 stdout/stderr 管道写满阻塞。
			continue
		}
		if err == nil || len(line) > 0 || truncated {
			text := strings.TrimRight(string(line), "\r\n")
			if truncated {
				text += "...(truncated)"
			}
			if err == nil || text != "" {
				s.appendLogLine(pr, text)
			}
			line = line[:0]
			truncated = false
		}
		if err != nil {
			return
		}
	}
}

// Stop 停止内核且不再自动拉起。先发 SIGTERM 给内核宽限时间发送关闭帧，超时再 SIGKILL 兜底。
func (s *Supervisor) Stop(name string) {
	s.mu.Lock()
	pr := s.procs[name]
	var proc *os.Process
	if pr != nil {
		if !pr.stopped {
			pr.stopped = true
			if pr.stopCh != nil {
				close(pr.stopCh)
			}
		}
		if pr.cmd != nil {
			proc = pr.cmd.Process
		}
		delete(s.procs, name)
	}
	grace := s.stopGrace
	if grace <= 0 {
		grace = defaultStopGrace
	}
	killWait := s.killWait
	if killWait <= 0 {
		killWait = defaultKillWait
	}
	terminate := s.terminate
	if terminate == nil {
		terminate = signalTerminate
	}
	s.mu.Unlock()
	if pr == nil {
		return
	}
	if proc != nil {
		if terminate(proc) {
			select {
			case <-pr.done:
				return
			case <-time.After(grace):
			}
		}
		_ = proc.Kill()
	}
	select {
	case <-pr.done:
	case <-time.After(killWait):
	}
}

// Running 返回正在运行的内核及其 PID。
func (s *Supervisor) Running() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for name, pr := range s.procs {
		if pr.running && pr.cmd != nil && pr.cmd.Process != nil {
			out[name] = pr.cmd.Process.Pid
		}
	}
	return out
}

// Instances change on every actual process start, including crash recovery and
// host reboot. Unlike PIDs they cannot accidentally reuse a persisted baseline.
func (s *Supervisor) Instances() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for name, pr := range s.procs {
		if pr.cmd != nil && pr.cmd.Process != nil && !pr.stopped {
			out[name] = pr.instance
		}
	}
	return out
}

func (s *Supervisor) emitLife(name, kind string, pid *int) {
	if s == nil || s.onLife == nil {
		return
	}
	s.onLife(name, kind, pid)
}

func (s *Supervisor) Logs(name string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pr := s.procs[name]; pr != nil {
		return append([]string(nil), pr.logs...)
	}
	return nil
}

// Test 用指定版本内核自身的自检命令检查配置文件（版本切换前先检查，未通过不切换）。
func (s *Supervisor) Test(ctx context.Context, name, version, config string, a kernelconf.KernelArgs) error {
	bin := filepath.Join(s.p.KernelsDir, name+"-"+version)
	if _, err := os.Stat(bin); err != nil {
		return errors.New(name + " " + version + " is not installed")
	}
	_, test, err := kernelArgs(name, a, config)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, test...)
	cmd.Env = kernelEnv(name)
	dropPrivileges(cmd, s.p.RunAs)
	out, err := cmd.CombinedOutput()
	if err != nil {
		text := strings.TrimSpace(string(out))
		if len(text) > 800 {
			text = text[len(text)-800:]
		}
		if text == "" {
			text = err.Error() // 内核没能启动（如降权失败）时没有输出，交回启动错误本身
		}
		return errors.New(name + " 配置自检失败：" + text)
	}
	return nil
}

package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

// shaperConfigFile 是 <CoresDir>/shaper.json：辅助程序写入，降权的准入器子进程读取。
type shaperConfigFile struct {
	ExitShapers []contracts.ExitShaperSpec `json:"exit_shapers"`
}

func readShaperConfig(path string) ([]contracts.ExitShaperSpec, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc shaperConfigFile
	if err = contracts.DecodeStrict(body, &doc, 1<<20); err != nil {
		return nil, fmt.Errorf("exit shaper config: %w", err)
	}
	if len(doc.ExitShapers) == 0 {
		return nil, errors.New("exit shaper config has no shapers")
	}
	if err = contracts.ValidateExitShapers(doc.ExitShapers); err != nil {
		return nil, err
	}
	return doc.ExitShapers, nil
}

// RunShaper 是 `weir gate shaper --config <path>`：以 weir-gate 身份运行准入器，收到 SIGHUP 时
// 重读配置、原地换配额不断连。端口集变了无法原地换，退出交给辅助程序按新端口重启。
func RunShaper(ctx context.Context, path string) error {
	specs, err := readShaperConfig(path)
	if err != nil {
		return err
	}
	// 先登记 SIGHUP 再监听：辅助程序看到端口可连后可能立刻发热重载，未登记时 SIGHUP 会直接结束进程。
	reload, stop := shaperReloadSignals()
	defer stop()
	svc := newShaperService()
	if err = svc.Start(specs); err != nil {
		return err
	}
	defer svc.Close()
	log.Printf("exit shaper listening on %v", contracts.ExitShaperPorts(specs))
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-reload:
			next, err := readShaperConfig(path)
			if err != nil {
				log.Printf("exit shaper reload rejected, keeping current limits: %v", err)
				continue
			}
			if err = svc.Reload(next); err != nil {
				return err
			}
			log.Printf("exit shaper reloaded")
		}
	}
}

// shaperRunner 是辅助程序托管准入器的方式；正式安装是降权子进程，测试注入进程内实现。
type shaperRunner interface {
	Start(path string) error
	Reload() error
	Stop()
	PID() int
}

// shaperProcess 托管 `weir gate shaper` 子进程：以 root 运行时强制降权到 account，
// 意外退出时退避重启，Stop 时随辅助程序一起结束。
type shaperProcess struct {
	account string
	command func(path string) (*exec.Cmd, error)

	mu     sync.Mutex
	cmd    *exec.Cmd
	stop   chan struct{}
	exited chan struct{}
}

func newShaperProcess(account string) *shaperProcess {
	return &shaperProcess{account: account, command: shaperCommand}
}

func shaperCommand(path string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return exec.Command(exe, "gate", "shaper", "--config", path), nil
}

func (p *shaperProcess) spawn(path string) (*exec.Cmd, error) {
	cmd, err := p.command(path)
	if err != nil {
		return nil, err
	}
	if err = shaperCredential(cmd, p.account); err != nil {
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.cmd = cmd
	p.mu.Unlock()
	return cmd, nil
}

func (p *shaperProcess) Start(path string) error {
	cmd, err := p.spawn(path)
	if err != nil {
		return err
	}
	p.stop, p.exited = make(chan struct{}), make(chan struct{})
	go p.keep(path, cmd)
	return nil
}

func (p *shaperProcess) keep(path string, cmd *exec.Cmd) {
	defer close(p.exited)
	backoff := time.Second
	for {
		err := cmd.Wait()
		select {
		case <-p.stop:
			return
		default:
		}
		log.Printf("exit shaper exited unexpectedly, restarting: %v", err)
		for {
			select {
			case <-p.stop:
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
			next, err := p.spawn(path)
			if err == nil {
				cmd = next
				break
			}
			log.Printf("exit shaper restart failed: %v", err)
		}
	}
}

func (p *shaperProcess) Reload() error {
	p.mu.Lock()
	cmd := p.cmd
	p.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return errors.New("exit shaper not running")
	}
	return signalShaperReload(cmd.Process)
}

func (p *shaperProcess) Stop() {
	if p.stop == nil {
		return
	}
	close(p.stop)
	p.mu.Lock()
	cmd := p.cmd
	p.mu.Unlock()
	if cmd != nil && cmd.Process != nil && !signalTerminate(cmd.Process) {
		_ = cmd.Process.Kill()
	}
	select {
	case <-p.exited:
	case <-time.After(3 * time.Second):
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-p.exited
	}
}

func (p *shaperProcess) PID() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd == nil || p.cmd.Process == nil || p.cmd.ProcessState != nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (h *Helper) shaperPath() string { return filepath.Join(h.P.CoresDir, "shaper.json") }

func (h *Helper) newShaper() shaperRunner {
	if h.shaperFactory != nil {
		return h.shaperFactory()
	}
	return newShaperProcess(h.P.RunAs)
}

func (h *Helper) shaperPID() int {
	if h.shaper == nil {
		return 0
	}
	return h.shaper.PID()
}

// applyShaper 让准入器与本批配置一致：没有计划时停掉；端口集不变只换参数时原子替换配置并热重载，
// 不断开既有连接；端口变化或尚未运行时重启并等全部回环端口可连。调用方持有 h.mu。
func (h *Helper) applyShaper(specs []contracts.ExitShaperSpec) error {
	path := h.shaperPath()
	if len(specs) == 0 {
		h.closeShaper()
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := contracts.ValidateExitShapers(specs); err != nil {
		return err
	}
	body, err := json.MarshalIndent(shaperConfigFile{ExitShapers: specs}, "", "  ")
	if err != nil {
		return err
	}
	running := h.shaperPID() > 0
	if current, err := os.ReadFile(path); err == nil && running && string(current) == string(body) {
		h.shaperSpecs = slices.Clone(specs)
		return nil
	}
	if err = writeAtomic(path, body); err != nil {
		return err
	}
	h.shareWithAgent(path)
	if running && sameShaperPorts(h.shaperSpecs, specs) {
		if err = h.shaper.Reload(); err == nil {
			h.shaperSpecs = slices.Clone(specs)
			return nil
		}
		log.Printf("exit shaper hot reload failed, restarting: %v", err)
	}
	h.closeShaper()
	r := h.newShaper()
	if err = r.Start(path); err != nil {
		return fmt.Errorf("建连准入器启动失败：%w", err)
	}
	h.shaper = r
	if port := waitLoopbackPorts(contracts.ExitShaperPorts(specs), 5*time.Second); port != 0 {
		h.closeShaper()
		return &shaperBindError{port: port}
	}
	h.shaperSpecs = slices.Clone(specs)
	return nil
}

type shaperBindError struct{ port int }

func (e *shaperBindError) Error() string {
	return fmt.Sprintf("建连准入器没有在 5 秒内监听 127.0.0.1:%d", e.port)
}

// waitLoopbackPorts 等待全部回环端口可连，返回第一个超时仍不可连的端口；全部就绪返回 0。
func waitLoopbackPorts(ports []int, wait time.Duration) int {
	deadline := time.Now().Add(wait)
	for _, port := range ports {
		for {
			c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 300*time.Millisecond)
			if err == nil {
				_ = c.Close()
				break
			}
			if time.Now().After(deadline) {
				return port
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return 0
}

func (h *Helper) closeShaper() {
	if h.shaper != nil {
		h.shaper.Stop()
		h.shaper = nil
	}
	h.shaperSpecs = nil
}

// bootShaper 在辅助程序启动时按磁盘上已生效的计划拉起准入器。
func (h *Helper) bootShaper() error {
	specs, err := readShaperConfig(h.shaperPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return h.applyShaper(specs)
}

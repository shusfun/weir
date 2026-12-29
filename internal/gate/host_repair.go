package gate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/hoststats"
	"github.com/shusfun/weir/packages/contracts"
)

const defaultSysctlDropIn = "/etc/sysctl.d/99-weir-host-repair.conf"

type netCmdFunc func(ctx context.Context, name string, args ...string) (string, error)

// 测试可替换以下包级变量以注入假命令执行器、网卡路由/MTU 与体检读取，不真跑 tc/iptables。
var (
	netCmdRunner     netCmdFunc = execNetCmd
	hostNetRoutePath            = "/proc/net/route"
	hostSysNetRoot              = "/sys/class/net"
	readHostHealth              = func() *contracts.HealthCheck { return hoststats.ReadHealth("/proc") }
)

func execNetCmd(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return stdout.String(), fmt.Errorf("%w (%s)", err, msg)
		}
		return stdout.String(), err
	}
	return stdout.String(), nil
}

func normalizeSysctlValue(v string) string {
	return strings.Join(strings.Fields(v), " ")
}

type qdiscBackup struct {
	iface    string
	rootType string
	wasMQ    bool
	children []hoststats.MQChild
}

type tcpmssBackup struct {
	mode        string // clamp | off
	addedChains []string
	removedFrom []string
}

type tcpmssNotNeededError struct {
	iface string
	mtu   int
}

func (e *tcpmssNotNeededError) Error() string {
	return fmt.Sprintf("不需要 TCPMSS 钳制：主网卡 %s MTU=%d", e.iface, e.mtu)
}

var tcpmssChains = []string{"FORWARD", "OUTPUT"}

func tcpmssRuleArgs(chain string) []string {
	return []string{
		chain, "-p", "tcp", "--tcp-flags", "SYN,RST", "SYN",
		"-j", "TCPMSS", "--clamp-mss-to-pmtu",
		"-m", "comment", "--comment", "weir-tcpmss",
	}
}

func (h *Helper) primaryNetIface() (string, error) {
	raw, err := os.ReadFile(hostNetRoutePath)
	if err != nil {
		return "", fmt.Errorf("读不到默认路由表：%w", err)
	}
	iface := hoststats.ParseDefaultRouteIface(string(raw))
	if iface == "" {
		return "", errors.New("找不到物理主网卡")
	}
	return iface, nil
}

func ifaceMTU(iface string) (int, error) {
	raw, err := os.ReadFile(filepath.Join(hostSysNetRoot, iface, "mtu"))
	if err != nil {
		return 0, fmt.Errorf("读不到主网卡 %s 的 MTU：%w", iface, err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("主网卡 %s 的 MTU 无效：%q", iface, strings.TrimSpace(string(raw)))
	}
	return n, nil
}

func (h *Helper) applyQdisc(ctx context.Context, value string) (prev, after string, backup qdiscBackup, stage string, err error) {
	iface, err := h.primaryNetIface()
	if err != nil {
		return "", "", qdiscBackup{}, "apply", err
	}
	showOut, err := netCmdRunner(ctx, "tc", "qdisc", "show", "dev", iface)
	if err != nil {
		return "", "", qdiscBackup{}, "apply", fmt.Errorf("读取当前 qdisc 失败：%w", err)
	}
	prev = hoststats.ParseRootQdisc(showOut)
	isMQ, children := hoststats.ParseQdiscMQ(showOut)
	backup = qdiscBackup{
		iface:    iface,
		rootType: prev,
		wasMQ:    isMQ,
		children: children,
	}
	if value == "fq" {
		_ = h.loadKernelModule(ctx, "sch_fq")
	}
	// mq 根下目标为 fq 时保留 mq 多队列调度避免多核网卡性能回退。
	// Linux 启动默认创建的匿名 mq（handle 0:，子队列 parent :1..:N）不能直接对 parent 0:k 调 replace，
	// 须先用 root handle 1: mq 赋予可寻址主句柄（内核会按 default_qdisc 重建子队列），再对非 fq 子队列逐个替换。
	if isMQ && value == "fq" && len(children) > 0 {
		hasAnonParent := false
		for _, c := range children {
			if strings.HasPrefix(c.Parent, "0:") {
				hasAnonParent = true
				break
			}
		}
		if hasAnonParent {
			if _, err := netCmdRunner(ctx, "tc", "qdisc", "replace", "dev", iface, "root", "handle", "1:", "mq"); err != nil {
				return prev, "", backup, "apply", fmt.Errorf("升级匿名 mq 句柄失败：%w", err)
			}
			// 备份里的子队列句柄同步改为 1:<minor>，回退时可恢复原始子队列类型。
			for i := range backup.children {
				if strings.HasPrefix(backup.children[i].Parent, "0:") {
					backup.children[i].Parent = "1:" + strings.TrimPrefix(backup.children[i].Parent, "0:")
				}
			}
			promotedOut, err := netCmdRunner(ctx, "tc", "qdisc", "show", "dev", iface)
			if err != nil {
				_ = rollbackQdisc(ctx, backup)
				return prev, "", backup, "apply", fmt.Errorf("重读 mq 子队列失败：%w", err)
			}
			_, children = hoststats.ParseQdiscMQ(promotedOut)
		}
		var changed []hoststats.MQChild
		for _, c := range children {
			if c.Type == "fq" {
				continue
			}
			if _, err := netCmdRunner(ctx, "tc", "qdisc", "replace", "dev", iface, "parent", c.Parent, "fq"); err != nil {
				for i := len(changed) - 1; i >= 0; i-- {
					_, _ = netCmdRunner(ctx, "tc", "qdisc", "replace", "dev", iface, "parent", changed[i].Parent, changed[i].Type)
				}
				return prev, "", backup, "apply", fmt.Errorf("替换子队列 %s 失败：%w", c.Parent, err)
			}
			changed = append(changed, c)
		}
	} else {
		if _, err := netCmdRunner(ctx, "tc", "qdisc", "replace", "dev", iface, "root", value); err != nil {
			return prev, "", backup, "apply", fmt.Errorf("替换 root qdisc 失败：%w", err)
		}
	}
	afterOut, err := netCmdRunner(ctx, "tc", "qdisc", "show", "dev", iface)
	if err != nil {
		_ = rollbackQdisc(ctx, backup)
		return prev, "", backup, "verify", fmt.Errorf("复读 qdisc 失败，已回退：%w", err)
	}
	after = hoststats.ParseRootQdisc(afterOut)
	if after != value {
		_ = rollbackQdisc(ctx, backup)
		return prev, after, backup, "verify", fmt.Errorf("复测仍是 %s，期望 %s，已回退", after, value)
	}
	return prev, after, backup, "", nil
}

func rollbackQdisc(ctx context.Context, backup qdiscBackup) error {
	if backup.iface == "" {
		return nil
	}
	if backup.wasMQ && len(backup.children) > 0 {
		var errs error
		for _, c := range backup.children {
			if c.Type == "" {
				continue
			}
			if _, err := netCmdRunner(ctx, "tc", "qdisc", "replace", "dev", backup.iface, "parent", c.Parent, c.Type); err != nil {
				errs = errors.Join(errs, err)
			}
		}
		return errs
	}
	if backup.rootType == "" {
		return nil
	}
	_, err := netCmdRunner(ctx, "tc", "qdisc", "replace", "dev", backup.iface, "root", backup.rootType)
	return err
}

func (h *Helper) applyTCPMSS(ctx context.Context, value string) (prev, after string, backup tcpmssBackup, stage string, err error) {
	backup = tcpmssBackup{mode: value}
	if value == "clamp" {
		iface, err := h.primaryNetIface()
		if err != nil {
			return "", "", backup, "apply", err
		}
		mtu, err := ifaceMTU(iface)
		if err != nil {
			return "", "", backup, "apply", err
		}
		if mtu >= 1500 {
			return "", "", backup, "apply", &tcpmssNotNeededError{iface: iface, mtu: mtu}
		}
		existed := make(map[string]bool, len(tcpmssChains))
		existCount := 0
		for _, chain := range tcpmssChains {
			args := append([]string{"-t", "mangle", "-C"}, tcpmssRuleArgs(chain)...)
			if _, err := netCmdRunner(ctx, "iptables", args...); err == nil {
				existed[chain] = true
				existCount++
			}
		}
		switch existCount {
		case len(tcpmssChains):
			prev = "clamp"
		case 0:
			prev = "off"
		default:
			prev = "partial"
		}
		for _, chain := range tcpmssChains {
			if existed[chain] {
				continue
			}
			args := append([]string{"-t", "mangle", "-A"}, tcpmssRuleArgs(chain)...)
			if _, err := netCmdRunner(ctx, "iptables", args...); err != nil {
				_ = rollbackTCPMSS(ctx, backup)
				return prev, "", backup, "apply", fmt.Errorf("添加 %s TCPMSS 规则失败：%w", chain, err)
			}
			backup.addedChains = append(backup.addedChains, chain)
		}
		for _, chain := range tcpmssChains {
			args := append([]string{"-t", "mangle", "-C"}, tcpmssRuleArgs(chain)...)
			if _, err := netCmdRunner(ctx, "iptables", args...); err != nil {
				_ = rollbackTCPMSS(ctx, backup)
				return prev, "", backup, "verify", fmt.Errorf("复测 %s TCPMSS 规则缺失，已回退：%w", chain, err)
			}
		}
		return prev, "clamp", backup, "", nil
	}
	if value != "off" {
		return "", "", backup, "apply", fmt.Errorf("不允许修改 net.tcpmss=%s", value)
	}
	existCount := 0
	for _, chain := range tcpmssChains {
		checkArgs := append([]string{"-t", "mangle", "-C"}, tcpmssRuleArgs(chain)...)
		if _, err := netCmdRunner(ctx, "iptables", checkArgs...); err != nil {
			continue
		}
		existCount++
		delArgs := append([]string{"-t", "mangle", "-D"}, tcpmssRuleArgs(chain)...)
		if _, err := netCmdRunner(ctx, "iptables", delArgs...); err != nil {
			_ = rollbackTCPMSS(ctx, backup)
			return "", "", backup, "apply", fmt.Errorf("删除 %s TCPMSS 规则失败：%w", chain, err)
		}
		backup.removedFrom = append(backup.removedFrom, chain)
	}
	switch existCount {
	case len(tcpmssChains):
		prev = "clamp"
	case 0:
		prev = "off"
	default:
		prev = "partial"
	}
	for _, chain := range tcpmssChains {
		checkArgs := append([]string{"-t", "mangle", "-C"}, tcpmssRuleArgs(chain)...)
		if _, err := netCmdRunner(ctx, "iptables", checkArgs...); err == nil {
			_ = rollbackTCPMSS(ctx, backup)
			return prev, "clamp", backup, "verify", fmt.Errorf("复测 %s 仍存在 weir-tcpmss 规则，已回退", chain)
		}
	}
	return prev, "off", backup, "", nil
}

func rollbackTCPMSS(ctx context.Context, backup tcpmssBackup) error {
	var errs error
	for i := len(backup.addedChains) - 1; i >= 0; i-- {
		args := append([]string{"-t", "mangle", "-D"}, tcpmssRuleArgs(backup.addedChains[i])...)
		if _, err := netCmdRunner(ctx, "iptables", args...); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for i := len(backup.removedFrom) - 1; i >= 0; i-- {
		args := append([]string{"-t", "mangle", "-A"}, tcpmssRuleArgs(backup.removedFrom[i])...)
		if _, err := netCmdRunner(ctx, "iptables", args...); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

func (h *Helper) repairHost(ctx context.Context, key, value string) (string, error) {
	kind, ok := contracts.HostRepairKindOf(key)
	if !ok || !contracts.HostRepairAllowed(key, value) {
		return "", fmt.Errorf("不允许修改 %s", key)
	}
	if kind == contracts.HostRepairRead {
		status, ok := hoststats.CompareDNS(ctx)
		if !ok {
			return "", fmt.Errorf("复测结果未知")
		}
		return status, nil
	}
	if kind == contracts.HostRepairDNS {
		return h.repairDNS(ctx, value)
	}
	h.sysctlMu.Lock()
	defer h.sysctlMu.Unlock()
	if key == "tc.qdisc" {
		prev, _, _, _, err := h.applyQdisc(ctx, value)
		return prev, err
	}
	if key == "net.tcpmss" {
		prev, _, _, _, err := h.applyTCPMSS(ctx, value)
		return prev, err
	}
	if key == "net.ipv4.tcp_congestion_control" && value == "bbr" {
		avail, err := os.ReadFile(h.sysctlPath("net.ipv4.tcp_available_congestion_control"))
		if err != nil || !slices.Contains(strings.Fields(string(avail)), "bbr") {
			if modErr := h.loadKernelModule(ctx, "tcp_bbr"); modErr != nil {
				return "", fmt.Errorf("加载内核模块 tcp_bbr 失败：%w", modErr)
			}
		}
	}
	if key == "net.core.default_qdisc" && value == "fq" {
		// 内核可能已内置 sch_fq 或依赖按需装载，真实支持情况由后续 sysctl 写后复测判定。
		_ = h.loadKernelModule(ctx, "sch_fq")
	}

	sysFile := h.sysctlPath(key)
	current, err := os.ReadFile(sysFile)
	if err != nil {
		return "", fmt.Errorf("读不到当前值：%w", err)
	}
	backup := filepath.Join(h.P.Data, "sysctl-backup-"+strings.ReplaceAll(key, ".", "-"))
	if err = os.MkdirAll(h.P.Data, 0750); err != nil {
		return "", err
	}
	if err = os.WriteFile(backup, current, 0600); err != nil {
		return "", err
	}
	if err = os.WriteFile(sysFile, []byte(value+"\n"), 0644); err != nil {
		_ = os.WriteFile(sysFile, current, 0644)
		return "", err
	}
	time.Sleep(50 * time.Millisecond)
	got, err := os.ReadFile(sysFile)
	if err != nil || normalizeSysctlValue(string(got)) != normalizeSysctlValue(value) {
		_ = os.WriteFile(sysFile, current, 0644)
		if err == nil {
			err = fmt.Errorf("复测仍是 %s", strings.TrimSpace(string(got)))
		}
		return "", fmt.Errorf("没有改善，已回退：%w", err)
	}
	if err = h.persistSysctl(key, value); err != nil {
		_ = os.WriteFile(sysFile, current, 0644)
		return "", fmt.Errorf("写入持久配置失败，已回退：%w", err)
	}
	return strings.TrimSpace(string(current)), nil
}

func (h *Helper) loadKernelModule(ctx context.Context, mod string) error {
	if mod != "tcp_bbr" && mod != "sch_fq" {
		return fmt.Errorf("不允许加载内核模块 %s", mod)
	}
	if h.modprobeFn != nil {
		return h.modprobeFn(ctx, mod)
	}
	out, err := exec.CommandContext(ctx, "modprobe", mod).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w (%s)", err, msg)
		}
		return err
	}
	return nil
}

func (h *Helper) persistSysctl(key, value string) error {
	return h.persistSysctlBatch([]contracts.HostRepairTask{{Key: key, Value: value}})
}

func (h *Helper) persistSysctlBatch(items []contracts.HostRepairTask) error {
	if len(items) == 0 {
		return nil
	}
	dropIn := h.sysctlDropIn
	if dropIn == "" {
		dropIn = defaultSysctlDropIn
	}
	if err := os.MkdirAll(filepath.Dir(dropIn), 0755); err != nil {
		return err
	}
	var lines []string
	if raw, err := os.ReadFile(dropIn); err == nil {
		text := strings.ReplaceAll(string(raw), "\r\n", "\n")
		lines = strings.Split(strings.TrimRight(text, "\n"), "\n")
		if len(lines) == 1 && lines[0] == "" {
			lines = nil
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	for _, item := range items {
		entry := item.Key + " = " + item.Value
		replaced := false
		for i, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
				continue
			}
			if k, _, ok := strings.Cut(trimmed, "="); ok && strings.TrimSpace(k) == item.Key {
				lines[i] = entry
				replaced = true
				break
			}
		}
		if !replaced {
			if len(lines) == 0 {
				lines = []string{"# Managed by weir-helper host repair"}
			}
			lines = append(lines, entry)
		}
	}
	body := []byte(strings.Join(lines, "\n") + "\n")
	tmpFile, err := os.CreateTemp(filepath.Dir(dropIn), "."+filepath.Base(dropIn)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := tmpFile.Write(body); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Chmod(0644); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, dropIn); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (h *Helper) repairDNS(ctx context.Context, value string) (string, error) {
	if value != "public" {
		return "", fmt.Errorf("不允许修改 dns.resolvers")
	}
	compareDNS := h.dnsCompareFn
	if compareDNS == nil {
		compareDNS = hoststats.CompareDNS
	}
	resolvPath := h.resolvConfPath
	if resolvPath == "" {
		resolvPath = "/etc/resolv.conf"
	}
	before, beforeOK := compareDNS(ctx)
	current, err := os.ReadFile(resolvPath)
	if err != nil {
		return "", fmt.Errorf("读不到当前解析配置：%w", err)
	}
	backup := filepath.Join(h.P.Data, "resolv.conf.backup")
	if err = os.MkdirAll(h.P.Data, 0750); err != nil {
		return "", err
	}
	if err = os.WriteFile(backup, current, 0600); err != nil {
		return "", err
	}
	dropInPath := filepath.Join(h.resolvedDir(), "weir.conf")
	prevDropIn, dropInReadErr := os.ReadFile(dropInPath)
	hadDropIn := dropInReadErr == nil
	if dropInReadErr != nil && !os.IsNotExist(dropInReadErr) {
		return "", fmt.Errorf("读不到当前 resolved 配置：%w", dropInReadErr)
	}
	next := []byte("# weir host repair\nnameserver 1.1.1.1\nnameserver 8.8.8.8\n")
	if err = os.WriteFile(resolvPath, next, 0644); err != nil {
		return "", err
	}
	dropInWritten, _ := h.repairResolvedDropIn()
	status, ok := compareDNS(ctx)
	if !ok || status != "clean" || (beforeOK && before == "clean" && status != "clean") {
		restoreErr := os.WriteFile(resolvPath, current, 0644)
		if dropInWritten {
			if hadDropIn {
				if e := os.WriteFile(dropInPath, prevDropIn, 0644); e != nil {
					restoreErr = errors.Join(restoreErr, e)
				}
			} else {
				if e := os.Remove(dropInPath); e != nil && !os.IsNotExist(e) {
					restoreErr = errors.Join(restoreErr, e)
				}
			}
		}
		if restoreErr != nil {
			if !ok {
				return "", fmt.Errorf("复测结果未知，回退未完成：%w", restoreErr)
			}
			return "", fmt.Errorf("复测仍是 %s，回退未完成：%w", status, restoreErr)
		}
		if !ok {
			return "", fmt.Errorf("复测结果未知，已回退")
		}
		return "", fmt.Errorf("复测仍是 %s，已回退", status)
	}
	return "resolv.conf", nil
}

func (h *Helper) resolvedDir() string {
	if h.resolvedDropInDir != "" {
		return h.resolvedDropInDir
	}
	return "/etc/systemd/resolved.conf.d"
}

func (h *Helper) repairResolvedDropIn() (bool, error) {
	dir := h.resolvedDir()
	bins := h.resolvectlPaths
	if len(bins) == 0 {
		bins = []string{"/usr/bin/resolvectl", "/bin/resolvectl"}
	}
	found := false
	for _, bin := range bins {
		if _, err := os.Stat(bin); err == nil {
			found = true
			break
		}
	}
	if !found {
		return false, nil
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return false, err
	}
	body := []byte("[Resolve]\nDNS=1.1.1.1 8.8.8.8\nFallbackDNS=8.8.8.8\n")
	if err := os.WriteFile(filepath.Join(dir, "weir.conf"), body, 0644); err != nil {
		return true, err
	}
	return true, nil
}

func (h *Helper) sysctlPath(key string) string {
	root := h.sysctlRoot
	if root == "" {
		root = "/proc/sys"
	}
	return filepath.Join(root, strings.ReplaceAll(key, ".", "/"))
}

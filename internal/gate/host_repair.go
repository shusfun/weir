package gate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/hoststats"
	"github.com/shusfun/weir/packages/contracts"
)

const defaultSysctlDropIn = "/etc/sysctl.d/99-weir-host-repair.conf"

func (h *Helper) repairHost(ctx context.Context, key, value string) (string, error) {
	if !contracts.HostRepairAllowed(key, value) {
		return "", fmt.Errorf("不允许修改 %s", key)
	}
	if key == "dns.recheck" {
		status, ok := hoststats.CompareDNS(ctx)
		if !ok {
			return "", fmt.Errorf("复测结果未知")
		}
		return status, nil
	}
	if key == "dns.resolvers" {
		return h.repairDNS(ctx, value)
	}
	h.sysctlMu.Lock()
	defer h.sysctlMu.Unlock()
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
	if err != nil || strings.TrimSpace(string(got)) != value {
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
	entry := key + " = " + value
	replaced := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if k, _, ok := strings.Cut(trimmed, "="); ok && strings.TrimSpace(k) == key {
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

//go:build linux

package hoststats

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func runHealthCmd(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func readHealth(procRoot string) *contracts.HealthCheck {
	if procRoot == "" {
		procRoot = "/proc"
	}
	h := &contracts.HealthCheck{}
	if text, err := os.ReadFile(filepath.Join(procRoot, "sys/net/core/rmem_max")); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(text))); err == nil {
			h.UDPBuffer = &n
		}
	}
	if text, err := os.ReadFile(filepath.Join(procRoot, "sys/net/netfilter/nf_conntrack_count")); err == nil {
		count, err1 := strconv.ParseFloat(strings.TrimSpace(string(text)), 64)
		maxText, err2 := os.ReadFile(filepath.Join(procRoot, "sys/net/netfilter/nf_conntrack_max"))
		max, err3 := strconv.ParseFloat(strings.TrimSpace(string(maxText)), 64)
		if err1 == nil && err2 == nil && err3 == nil && max > 0 {
			free := (max - count) / max
			h.Conntrack = &free
		}
	}
	if text, err := os.ReadFile(filepath.Join(procRoot, "sys/fs/file-nr")); err == nil {
		fields := strings.Fields(string(text))
		if len(fields) >= 3 {
			used, err1 := strconv.ParseFloat(fields[0], 64)
			max, err2 := strconv.ParseFloat(fields[2], 64)
			if err1 == nil && err2 == nil && max > 0 {
				free := (max - used) / max
				h.FileHandles = &free
			}
		}
	}
	if ipv6, known := ipv6Usable(procRoot); known {
		h.IPv6 = &ipv6
	}

	iface := ""
	if routeBytes, err := os.ReadFile(filepath.Join(procRoot, "net/route")); err == nil {
		iface = parseDefaultRouteIface(string(routeBytes))
	}
	if iface != "" {
		if raw, err := os.ReadFile(filepath.Join("/sys/class/net", iface, "mtu")); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && n > 0 {
				h.MTU = &n
			}
		}
		if out, err := runHealthCmd("tc", "qdisc", "show", "dev", iface); err == nil {
			if q := parseRootQdisc(out); q != "" {
				h.ActualQdisc = &q
			}
		}
		if raw, err := os.ReadFile(filepath.Join(procRoot, "sys/net/ipv4/tcp_rmem")); err == nil {
			if n, ok := parseTCPMemMax(string(raw)); ok {
				h.TCPRmemMax = &n
			}
		}
		if raw, err := os.ReadFile(filepath.Join(procRoot, "sys/net/ipv4/tcp_wmem")); err == nil {
			if n, ok := parseTCPMemMax(string(raw)); ok {
				h.TCPWmemMax = &n
			}
		}
		if out, err := runHealthCmd("iptables-save", "-t", "mangle"); err == nil {
			clamped := parseTCPMSSClamped(out)
			h.TCPMSSClamped = &clamped
		}
		if procs := sampleTopNonProxyProcs(procRoot, 200*time.Millisecond); len(procs) > 0 {
			h.TopNonProxyProcs = procs
		}
	}

	// 不再把 sysctl default_qdisc 拼进 Congestion，避免实际根 qdisc 仍是 fq_codel 时假绿。
	if text, err := os.ReadFile(filepath.Join(procRoot, "sys/net/ipv4/tcp_congestion_control")); err == nil {
		cc := strings.TrimSpace(string(text))
		if cc != "" {
			if h.ActualQdisc != nil && *h.ActualQdisc != "" {
				cc = cc + "+" + *h.ActualQdisc
			}
			h.Congestion = &cc
		}
	}
	return h
}

func sampleTopNonProxyProcs(procRoot string, interval time.Duration) []contracts.ProcUsage {
	stat1, err := os.ReadFile(filepath.Join(procRoot, "stat"))
	if err != nil {
		return nil
	}
	total1, ok := parseCPUStatTotal(string(stat1))
	if !ok {
		return nil
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	prev := make(map[int]procStatSample)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "stat"))
		if err != nil {
			continue
		}
		ps, ok := parseProcStat(string(raw))
		if !ok || isProxyProc(ps.comm) {
			continue
		}
		prev[pid] = ps
	}
	if len(prev) == 0 {
		return nil
	}
	time.Sleep(interval)
	stat2, err := os.ReadFile(filepath.Join(procRoot, "stat"))
	if err != nil {
		return nil
	}
	total2, ok := parseCPUStatTotal(string(stat2))
	if !ok || total2 <= total1 {
		return nil
	}
	curr := make(map[int]procStatSample, len(prev))
	for pid := range prev {
		raw, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
		if err != nil {
			continue
		}
		ps, ok := parseProcStat(string(raw))
		if !ok {
			continue
		}
		curr[pid] = ps
	}
	return topNonProxyProcs(prev, curr, total2-total1, os.Getpagesize())
}

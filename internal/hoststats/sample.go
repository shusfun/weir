// Package hoststats reads host and supervised-process observations without
// executing commands. A sampler belongs to one host and must not be shared.
package hoststats

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

type counter struct {
	ticks, start uint64
	pid          int
}

type Sampler struct {
	mu                              sync.Mutex
	ProcRoot                        string
	SysRoot                         string
	EtcRoot                         string
	prevTotal, prevBusy, prevSteal  uint64
	prevAt                          time.Time
	prevRxBytes, prevTxBytes        uint64
	hasPrevNet                      bool
	prevNetAt                       time.Time
	processes                       map[string]counter
	CertDir                         string
	DNS                             func(context.Context) (string, bool)
	dnsValue                        *string
	dnsAt                           time.Time
}

func ptr[T any](v T) *T { return &v }

func (s *Sampler) Sample(disk string, pids map[string]int) *contracts.HostSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	root := s.ProcRoot
	sysRoot := s.SysRoot
	etcRoot := s.EtcRoot
	if root == "" {
		root = "/proc"
		if sysRoot == "" {
			sysRoot = "/sys"
		}
		if etcRoot == "" {
			etcRoot = "/etc"
		}
	}
	now := time.Now().UTC()
	h := &contracts.HostSample{ObservedAt: now, Processes: map[string]contracts.ProcessSample{}, Health: readHealth(root)}
	if b, err := os.ReadFile(filepath.Join(root, "sys/kernel/random/boot_id")); err == nil {
		h.BootID = strings.TrimSpace(string(b))
	}
	if h.Health != nil && s.CertDir != "" {
		if days, ok := certRemainingDays(s.CertDir, now); ok {
			h.Health.CertDays = &days
		}
	}
	if h.Health != nil && s.dnsValue != nil {
		v := *s.dnsValue
		h.Health.DNS = &v
	}
	read := func(name string) ([]byte, error) { return os.ReadFile(filepath.Join(root, name)) }
	h.CPUCores, h.CPUModel = readCPUInfo(root)
	h.Virtualization = readVirtualization(root, sysRoot)
	h.OSName = readOSName(etcRoot)
	h.KernelVersion = readKernelVersion(root)
	var total, busy, steal uint64
	if b, err := read("stat"); err == nil {
		line, _, _ := strings.Cut(string(b), "\n")
		f := strings.Fields(line)
		if len(f) >= 9 && f[0] == "cpu" {
			v := make([]uint64, 8)
			valid := true
			for i := range v {
				var err error
				v[i], err = strconv.ParseUint(f[i+1], 10, 64)
				valid = valid && err == nil
			}
			if valid {
				for _, n := range v {
					total += n
				}
				busy = total - v[3] - v[4]
				steal = v[7]
			}
		}
	}
	interval := now.Sub(s.prevAt)
	validCPU := s.prevTotal > 0 && !s.prevAt.IsZero() && interval > 0 && interval <= time.Minute && total > s.prevTotal && busy >= s.prevBusy
	if validCPU {
		h.CPUPercent = ptr(float64(busy-s.prevBusy) * 100 / float64(total-s.prevTotal))
		if steal >= s.prevSteal {
			if h.Health == nil {
				h.Health = &contracts.HealthCheck{}
			}
			h.Health.CPUSteal = ptr(float64(steal-s.prevSteal) * 100 / float64(total-s.prevTotal))
		}
	}
	if b, err := read("meminfo"); err == nil {
		mem := map[string]uint64{}
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			if n, err := strconv.ParseUint(f[1], 10, 64); err == nil {
				mem[strings.TrimSuffix(f[0], ":")] = n * 1024
			}
		}
		t, tok := mem["MemTotal"]
		a, aok := mem["MemAvailable"]
		if tok && aok && t > 0 && a <= t {
			h.MemTotal, h.MemUsed = ptr(t), ptr(t-a)
		}
		st, stok := mem["SwapTotal"]
		sf, sfok := mem["SwapFree"]
		if stok && sfok && sf <= st {
			h.SwapTotal, h.SwapUsed = ptr(st), ptr(st-sf)
		}
	}
	if b, err := read("loadavg"); err == nil {
		f := strings.Fields(string(b))
		parseLoad := func(idx int) *float64 {
			if len(f) <= idx {
				return nil
			}
			n, err := strconv.ParseFloat(f[idx], 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
				return nil
			}
			return ptr(n)
		}
		h.Load1 = parseLoad(0)
		h.Load5 = parseLoad(1)
		h.Load15 = parseLoad(2)
	}
	if b, err := read("uptime"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			if n, err := strconv.ParseFloat(f[0], 64); err == nil && n >= 0 {
				h.UptimeSecs = ptr(uint64(n))
			}
		}
	}
	if b, err := read("net/dev"); err == nil {
		var rx, tx uint64
		valid := true
		for _, line := range strings.Split(string(b), "\n") {
			name, rest, ok := strings.Cut(line, ":")
			if !ok || strings.TrimSpace(name) == "lo" {
				continue
			}
			f := strings.Fields(rest)
			if len(f) < 9 {
				valid = false
				break
			}
			r, e1 := strconv.ParseUint(f[0], 10, 64)
			t, e2 := strconv.ParseUint(f[8], 10, 64)
			if e1 != nil || e2 != nil {
				valid = false
				break
			}
			rx += r
			tx += t
		}
		if valid {
			h.NetRxBytes, h.NetTxBytes = ptr(rx), ptr(tx)
			netInterval := now.Sub(s.prevNetAt)
			if s.hasPrevNet && !s.prevNetAt.IsZero() && netInterval > 0 && netInterval <= 5*time.Minute && rx >= s.prevRxBytes && tx >= s.prevTxBytes {
				secs := netInterval.Seconds()
				h.NetRxBps = ptr(float64(rx-s.prevRxBytes) / secs)
				h.NetTxBps = ptr(float64(tx-s.prevTxBytes) / secs)
			}
			s.prevRxBytes, s.prevTxBytes, s.prevNetAt, s.hasPrevNet = rx, tx, now, true
		} else {
			s.hasPrevNet = false
		}
	}
	h.TCPConns, h.UDPConns = readSockstat(root)
	h.DiskTotal, h.DiskUsed = diskUsage(disk)
	next := map[string]counter{}
	for name, pid := range pids {
		p := contracts.ProcessSample{ObservedAt: now, State: "unknown"}
		if pid == 0 {
			p.State = "stopped"
			h.Processes[name] = p
			continue
		}
		b, err := read(fmt.Sprintf("%d/stat", pid))
		if err != nil {
			p.Error = "读取进程统计失败：" + err.Error()
			h.Processes[name] = p
			continue
		}
		// comm is parenthesized and may itself contain spaces and ')'.
		end := strings.LastIndexByte(string(b), ')')
		if end < 0 {
			p.Error = "进程统计格式无效"
			h.Processes[name] = p
			continue
		}
		f := strings.Fields(string(b[end+1:]))
		if len(f) < 22 {
			p.Error = "进程统计字段不足"
			h.Processes[name] = p
			continue
		}
		if f[0] == "Z" || f[0] == "X" {
			p.State = "stopped"
			h.Processes[name] = p
			continue
		}
		user, e1 := strconv.ParseUint(f[11], 10, 64)
		sys, e2 := strconv.ParseUint(f[12], 10, 64)
		start, e3 := strconv.ParseUint(f[19], 10, 64)
		rss, e4 := strconv.ParseUint(f[21], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			p.Error = "进程统计数值无效"
			h.Processes[name] = p
			continue
		}
		p.State = "running"
		p.MemoryRSS = ptr(rss * uint64(os.Getpagesize()))
		cur := counter{ticks: user + sys, start: start, pid: pid}
		prev, ok := s.processes[name]
		if validCPU && ok && prev.pid == pid && prev.start == start && cur.ticks >= prev.ticks {
			p.CPUPercent = ptr(float64(cur.ticks-prev.ticks) * 100 / float64(total-s.prevTotal))
		}
		next[name] = cur
		h.Processes[name] = p
	}
	s.processes = next
	s.prevTotal, s.prevBusy, s.prevSteal, s.prevAt = total, busy, steal, now
	return h
}

func readCPUInfo(procRoot string) (*int, *string) {
	var cores int
	var model string
	if b, err := os.ReadFile(filepath.Join(procRoot, "cpuinfo")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			switch k {
			case "processor":
				cores++
			case "model name":
				if model == "" && v != "" {
					model = v
				}
			}
		}
	}
	if cores <= 0 {
		if n := runtime.NumCPU(); n > 0 {
			cores = n
		}
	}
	var coresPtr *int
	if cores > 0 {
		coresPtr = ptr(cores)
	}
	var modelPtr *string
	if model != "" {
		modelPtr = ptr(model)
	}
	return coresPtr, modelPtr
}

func readVirtualization(procRoot, sysRoot string) *string {
	if sysRoot != "" {
		if b, err := os.ReadFile(filepath.Join(sysRoot, "hypervisor/type")); err == nil {
			v := strings.ToLower(strings.TrimSpace(string(b)))
			switch {
			case strings.Contains(v, "xen"):
				return ptr("xen")
			case strings.Contains(v, "kvm"):
				return ptr("kvm")
			}
		}
		product := ""
		vendor := ""
		if b, err := os.ReadFile(filepath.Join(sysRoot, "class/dmi/id/product_name")); err == nil {
			product = strings.ToLower(strings.TrimSpace(string(b)))
		}
		if b, err := os.ReadFile(filepath.Join(sysRoot, "class/dmi/id/sys_vendor")); err == nil {
			vendor = strings.ToLower(strings.TrimSpace(string(b)))
		}
		combined := product + " " + vendor
		switch {
		case strings.Contains(combined, "kvm") || strings.Contains(combined, "qemu") || strings.Contains(combined, "standard pc") || strings.Contains(combined, "bochs") || strings.Contains(combined, "openstack") || strings.Contains(combined, "proxmox") || strings.Contains(combined, "ovirt") || strings.Contains(combined, "rhev"):
			return ptr("kvm")
		case strings.Contains(combined, "vmware"):
			return ptr("vmware")
		case strings.Contains(combined, "virtualbox") || strings.Contains(combined, "vbox"):
			return ptr("virtualbox")
		case strings.Contains(combined, "hyper-v") || (strings.Contains(product, "virtual machine") && strings.Contains(vendor, "microsoft")):
			return ptr("hyper-v")
		case strings.Contains(combined, "xen") || strings.Contains(product, "hvm domu"):
			return ptr("xen")
		case strings.Contains(combined, "bhyve"):
			return ptr("bhyve")
		case strings.Contains(combined, "parallels"):
			return ptr("parallels")
		}
	}
	if _, err := os.Stat(filepath.Join(procRoot, "vz")); err == nil {
		if _, err := os.Stat(filepath.Join(procRoot, "bc")); err != nil {
			return ptr("openvz")
		}
	}
	if _, err := os.Stat(filepath.Join(procRoot, "xen")); err == nil {
		return ptr("xen")
	}
	return nil
}

func readOSName(etcRoot string) *string {
	if etcRoot == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(etcRoot, "os-release"))
	if err != nil {
		return nil
	}
	kv := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		kv[strings.TrimSpace(k)] = v
	}
	if pretty := strings.TrimSpace(kv["PRETTY_NAME"]); pretty != "" {
		return ptr(pretty)
	}
	name := strings.TrimSpace(kv["NAME"])
	if name == "" {
		return nil
	}
	if ver := strings.TrimSpace(kv["VERSION_ID"]); ver != "" {
		return ptr(name + " " + ver)
	}
	return ptr(name)
}

func readKernelVersion(procRoot string) *string {
	b, err := os.ReadFile(filepath.Join(procRoot, "sys/kernel/osrelease"))
	if err != nil {
		return nil
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return nil
	}
	return ptr(v)
}

func readSockstat(procRoot string) (*int, *int) {
	b, err := os.ReadFile(filepath.Join(procRoot, "net/sockstat"))
	if err != nil {
		return nil, nil
	}
	var tcpConns, udpConns *int
	parseInuse := func(fields []string) *int {
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "inuse" {
				if n, err := strconv.Atoi(fields[i+1]); err == nil && n >= 0 {
					return ptr(n)
				}
			}
		}
		return nil
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "TCP:":
			tcpConns = parseInuse(f[1:])
		case "UDP:":
			udpConns = parseInuse(f[1:])
		}
	}
	return tcpConns, udpConns
}

// RefreshDNS 最多每 5 分钟查一次。查不到就保持未知，不把失败写成正常。
func (s *Sampler) RefreshDNS(ctx context.Context) {
	if s == nil || s.DNS == nil {
		return
	}
	s.mu.Lock()
	fresh := !s.dnsAt.IsZero() && time.Since(s.dnsAt) < 5*time.Minute
	s.mu.Unlock()
	if fresh {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	status, ok := s.DNS(cctx)
	cancel()
	s.mu.Lock()
	s.dnsAt = time.Now()
	s.dnsValue = nil
	if ok && (status == "clean" || status == "polluted" || status == "answers_differ") {
		s.dnsValue = &status
	}
	s.mu.Unlock()
}

// Run samples even when no console is open; cancellation releases its ticker.
func (s *Sampler) Run(ctx context.Context, disk string, pids func() map[string]int, accept func(*contracts.HostSample)) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		s.RefreshDNS(ctx)
		accept(s.Sample(disk, pids()))
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

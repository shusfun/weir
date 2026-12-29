package hoststats

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSamplerProcessIdentityAndUnknown(t *testing.T) {
	root := t.TempDir()
	s := Sampler{ProcRoot: root}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stat := func(ticks, start uint64) string {
		f := make([]string, 22)
		for i := range f {
			f[i] = "0"
		}
		f[0] = "S"
		f[11] = strconv.FormatUint(ticks, 10)
		f[19] = strconv.FormatUint(start, 10)
		f[21] = "10"
		return "42 (core with ) name) " + strings.Join(f, " ")
	}
	write("stat", "cpu 100 0 0 700 0 0 0 0 50 0\n")
	write("meminfo", "MemTotal: 1000 kB\nMemAvailable: 600 kB\n")
	write("42/stat", stat(100, 10))
	first := s.Sample("", map[string]int{"xray": 42, "sing-box": 0})
	if first.CPUPercent != nil || first.Processes["xray"].CPUPercent != nil || first.Processes["sing-box"].State != "stopped" {
		t.Fatalf("first=%+v", first)
	}
	write("stat", "cpu 200 0 0 800 0 0 0 0 100 0\n")
	write("42/stat", stat(150, 10))
	h := s.Sample("", map[string]int{"xray": 42})
	p := h.Processes["xray"]
	if h.CPUPercent == nil || *h.CPUPercent != 50 || p.CPUPercent == nil || *p.CPUPercent != 25 || p.MemoryRSS == nil || *p.MemoryRSS != uint64(10*os.Getpagesize()) {
		t.Fatalf("host=%+v process=%+v", h, p)
	}
	if h.MemUsed == nil || *h.MemUsed != 400*1024 {
		t.Fatalf("memory=%+v", h)
	}
	write("stat", "cpu 300 0 0 900 0 0 0 0 100 0\n")
	write("42/stat", stat(160, 20))
	if p := s.Sample("", map[string]int{"xray": 42}).Processes["xray"]; p.CPUPercent != nil || p.State != "running" {
		t.Fatalf("PID reuse=%+v", p)
	}
	if err := os.Remove(filepath.Join(root, "42/stat")); err != nil {
		t.Fatal(err)
	}
	if p := s.Sample("", map[string]int{"xray": 42}).Processes["xray"]; p.State != "unknown" || p.MemoryRSS != nil || p.Error == "" {
		t.Fatalf("unreadable=%+v", p)
	}
	s.prevAt = time.Now().Add(-2 * time.Minute)
	if h := s.Sample("", nil); h.CPUPercent != nil {
		t.Fatal("stale CPU reported")
	}
	write("meminfo", "MemTotal: 1000 kB\n")
	if h := s.Sample("", nil); h.MemUsed != nil {
		t.Fatal("missing available memory became zero")
	}
}

func TestSamplerExtendedSpecsTelemetryAndDeltaCPUSteal(t *testing.T) {
	base := t.TempDir()
	procRoot := filepath.Join(base, "proc")
	sysRoot := filepath.Join(base, "sys")
	etcRoot := filepath.Join(base, "etc")
	s := Sampler{ProcRoot: procRoot, SysRoot: sysRoot, EtcRoot: etcRoot}
	write := func(root, name, text string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}

	write(procRoot, "cpuinfo", "processor\t: 0\nmodel name\t: AMD EPYC 7763\n\nprocessor\t: 1\nmodel name\t: AMD EPYC 7763\n")
	write(sysRoot, "class/dmi/id/product_name", "Standard PC (Q35 + ICH9, 2009)\n")
	write(etcRoot, "os-release", "NAME=\"Debian GNU/Linux\"\nVERSION_ID=\"12\"\nPRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\n")
	write(procRoot, "sys/kernel/osrelease", "6.1.0-21-amd64\n")
	write(procRoot, "loadavg", "0.25 0.50 0.75 1/120 4321\n")
	write(procRoot, "meminfo", "MemTotal: 2048 kB\nMemAvailable: 1024 kB\nSwapTotal: 1000 kB\nSwapFree: 250 kB\n")
	write(procRoot, "net/sockstat", "sockets: used 88\nTCP: inuse 17 orphan 0 tw 3 alloc 20 mem 2\nUDP: inuse 6 mem 1\n")
	write(procRoot, "net/dev", "Inter-|   Receive\n face |bytes    packets errs drop fifo frame compressed multicast|bytes\n    lo: 99999 0 0 0 0 0 0 0 99999\n  eth0: 1000 0 0 0 0 0 0 0 2000\n")
	write(procRoot, "stat", "cpu 100 0 0 800 0 0 0 100 0 0\n")

	first := s.Sample("", nil)
	if first.CPUCores == nil || *first.CPUCores != 2 || first.CPUModel == nil || *first.CPUModel != "AMD EPYC 7763" {
		t.Fatalf("cpu info mismatch: %+v", first)
	}
	if first.Virtualization == nil || *first.Virtualization != "kvm" {
		t.Fatalf("virt mismatch: %+v", first.Virtualization)
	}
	if first.OSName == nil || *first.OSName != "Debian GNU/Linux 12 (bookworm)" || first.KernelVersion == nil || *first.KernelVersion != "6.1.0-21-amd64" {
		t.Fatalf("os/kernel mismatch: %+v", first)
	}
	if first.Load5 == nil || *first.Load5 != 0.5 || first.Load15 == nil || *first.Load15 != 0.75 {
		t.Fatalf("loads mismatch: %+v", first)
	}
	if first.SwapTotal == nil || *first.SwapTotal != 1000*1024 || first.SwapUsed == nil || *first.SwapUsed != 750*1024 {
		t.Fatalf("swap mismatch: %+v", first)
	}
	if first.TCPConns == nil || *first.TCPConns != 17 || first.UDPConns == nil || *first.UDPConns != 6 {
		t.Fatalf("sockstat mismatch: %+v", first)
	}
	if first.NetRxBps != nil || first.NetTxBps != nil {
		t.Fatalf("first net bps must be nil: rx=%v tx=%v", first.NetRxBps, first.NetTxBps)
	}
	if first.Health == nil || first.Health.CPUSteal != nil {
		t.Fatalf("first cpu_steal must be nil (no cumulative boot avg): %+v", first.Health)
	}

	// Simulate 10 seconds elapsed for deterministic delta CPU steal and net bps.
	s.prevAt = time.Now().UTC().Add(-10 * time.Second)
	s.prevNetAt = s.prevAt
	write(procRoot, "stat", "cpu 150 0 0 830 0 0 0 120 0 0\n") // +50 user, +30 idle, +20 steal -> total +100, steal=20%
	write(procRoot, "net/dev", "    lo: 1 0 0 0 0 0 0 0 1\n  eth0: 11000 0 0 0 0 0 0 0 22000\n")

	second := s.Sample("", nil)
	if second.Health == nil || second.Health.CPUSteal == nil || math.Abs(*second.Health.CPUSteal-20) > 0.01 {
		t.Fatalf("delta cpu_steal mismatch: %+v", second.Health)
	}
	if second.NetRxBps == nil || second.NetTxBps == nil || *second.NetRxBps <= 0 || *second.NetTxBps <= 0 {
		t.Fatalf("net bps mismatch: rx=%v tx=%v", second.NetRxBps, second.NetTxBps)
	}

	// Counter rollback or unknown virtualization should omit values (nil).
	write(procRoot, "net/dev", "  eth0: 500 0 0 0 0 0 0 0 500\n")
	write(sysRoot, "class/dmi/id/product_name", "BareMetal-XYZ\n")
	third := s.Sample("", nil)
	if third.NetRxBps != nil || third.NetTxBps != nil || third.Virtualization != nil {
		t.Fatalf("rollback/unknown virt must be nil: rx=%v tx=%v virt=%v", third.NetRxBps, third.NetTxBps, third.Virtualization)
	}
}

func TestSamplerCPUPercentExcludesSteal(t *testing.T) {
	root := t.TempDir()
	s := Sampler{ProcRoot: root}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("stat", "cpu 100 0 0 800 0 0 0 100 0 0\n")
	if first := s.Sample("", nil); first.CPUPercent != nil {
		t.Fatalf("first sample CPUPercent must be nil, got %v", *first.CPUPercent)
	}
	// +20 user, +30 idle, +50 steal -> delta total = 100, busy = 20%, steal = 50%.
	s.prevAt = time.Now().UTC().Add(-10 * time.Second)
	write("stat", "cpu 120 0 0 830 0 0 0 150 0 0\n")
	second := s.Sample("", nil)
	if second.CPUPercent == nil {
		t.Fatalf("CPUPercent must exclude steal: got nil, want 20")
	}
	if math.Abs(*second.CPUPercent-20) > 0.01 {
		t.Fatalf("CPUPercent must exclude steal: got %v, want 20", *second.CPUPercent)
	}
	if second.Health == nil || second.Health.CPUSteal == nil || math.Abs(*second.Health.CPUSteal-50) > 0.01 {
		t.Fatalf("CPUSteal mismatch: got %+v, want 50", second.Health)
	}
}

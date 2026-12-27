package hoststats

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// legacySumAllExceptLo replicates the pre-change behavior of summing every interface except lo.
func legacySumAllExceptLo(netDev string) (uint64, uint64) {
	var rx, tx uint64
	for _, line := range strings.Split(netDev, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, e1 := strconv.ParseUint(f[0], 10, 64)
		t, e2 := strconv.ParseUint(f[8], 10, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		rx += r
		tx += t
	}
	return rx, tx
}

func makeProcReader(files map[string]string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		v, ok := files[name]
		if !ok {
			return nil, errors.New("not found: " + name)
		}
		return []byte(v), nil
	}
}

func TestPhysicalIfaceExcludesVirtualAndFollowsDefaultRoute(t *testing.T) {
	netDev := strings.Join([]string{
		"Inter-|   Receive                                                |  Transmit",
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed",
		"    lo: 900000 0 0 0 0 0 0 0 900000 0 0 0 0 0 0 0",
		" ens17: 1000000 0 0 0 0 0 0 0 2000000 0 0 0 0 0 0 0",
		" ens18: 50000 0 0 0 0 0 0 0 60000 0 0 0 0 0 0 0",
		"docker0: 300000 0 0 0 0 0 0 0 400000 0 0 0 0 0 0 0",
		"br-abc123: 150000 0 0 0 0 0 0 0 250000 0 0 0 0 0 0 0",
		"veth9a1b: 200000 0 0 0 0 0 0 0 300000 0 0 0 0 0 0 0",
		"   wg0: 500000 0 0 0 0 0 0 0 600000 0 0 0 0 0 0 0",
		"  tun0: 10000 0 0 0 0 0 0 0 20000 0 0 0 0 0 0 0",
		"  tap0: 11000 0 0 0 0 0 0 0 21000 0 0 0 0 0 0 0",
		"tailscale0: 12000 0 0 0 0 0 0 0 22000 0 0 0 0 0 0 0",
		"virbr0: 13000 0 0 0 0 0 0 0 23000 0 0 0 0 0 0 0",
		"  cni0: 14000 0 0 0 0 0 0 0 24000 0 0 0 0 0 0 0",
		"flannel.1: 15000 0 0 0 0 0 0 0 25000 0 0 0 0 0 0 0",
		"calico1: 16000 0 0 0 0 0 0 0 26000 0 0 0 0 0 0 0",
		"vxlan.1: 17000 0 0 0 0 0 0 0 27000 0 0 0 0 0 0 0",
		"kube-ipvs0: 18000 0 0 0 0 0 0 0 28000 0 0 0 0 0 0 0",
	}, "\n")
	// wg0 has a lower-metric default route, which must be ignored in favor of physical ens17.
	netRoute := strings.Join([]string{
		"Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT",
		"wg0\t00000000\t00000000\t0003\t0\t0\t10\t00000000\t0\t0\t0",
		"ens18\t00000000\t0101A8C0\t0003\t0\t0\t200\t00000000\t0\t0\t0",
		"ens17\t00000000\t0100A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0",
	}, "\n")

	oldRx, oldTx := legacySumAllExceptLo(netDev)
	res, ok := ReadNetCounters(makeProcReader(map[string]string{
		"net/dev":   netDev,
		"net/route": netRoute,
	}))
	if !ok {
		t.Fatal("expected ReadNetCounters to succeed")
	}
	if res.PhysicalIface != "ens17" {
		t.Fatalf("expected physical_iface=ens17, got %q", res.PhysicalIface)
	}
	if res.RxBytes != 1000000 || res.TxBytes != 2000000 {
		t.Fatalf("unexpected physical counters: rx=%d tx=%d", res.RxBytes, res.TxBytes)
	}
	if len(res.ExcludedVirtualIfaces) != 13 {
		t.Fatalf("expected 13 excluded virtual ifaces (excluding lo), got %d: %v", len(res.ExcludedVirtualIfaces), res.ExcludedVirtualIfaces)
	}
	for _, ex := range res.ExcludedVirtualIfaces {
		if ex == "lo" || ex == "ens17" || ex == "ens18" {
			t.Fatalf("unexpected interface in excluded_virtual_ifaces: %q (%v)", ex, res.ExcludedVirtualIfaces)
		}
	}
	t.Logf("BEFORE (all non-lo): rx=%d tx=%d total=%d | AFTER (%s): rx=%d tx=%d total=%d | excluded=%d",
		oldRx, oldTx, oldRx+oldTx, res.PhysicalIface, res.RxBytes, res.TxBytes, res.RxBytes+res.TxBytes, len(res.ExcludedVirtualIfaces))
}

func TestPhysicalIfaceNoDefaultRouteSumsSortedPhysical(t *testing.T) {
	netDev := strings.Join([]string{
		"    lo: 100 0 0 0 0 0 0 0 100",
		"  eth1: 300 0 0 0 0 0 0 0 400",
		"  eth0: 100 0 0 0 0 0 0 0 200",
		"docker0: 99999 0 0 0 0 0 0 0 99999",
		"veth12: 88888 0 0 0 0 0 0 0 88888",
		"   wg0: 77777 0 0 0 0 0 0 0 77777",
	}, "\n")
	// Route table has no default route (only link-local/private subnet).
	netRoute := strings.Join([]string{
		"Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask",
		"eth0\t0000A8C0\t00000000\t0001\t0\t0\t0\t00FFFFFF",
	}, "\n")

	res, ok := ReadNetCounters(makeProcReader(map[string]string{
		"net/dev":   netDev,
		"net/route": netRoute,
	}))
	if !ok {
		t.Fatal("expected ReadNetCounters to succeed")
	}
	if res.PhysicalIface != "eth0,eth1" {
		t.Fatalf("expected sorted physical_iface=eth0,eth1, got %q", res.PhysicalIface)
	}
	if res.RxBytes != 400 || res.TxBytes != 600 {
		t.Fatalf("expected rx=400 tx=600, got rx=%d tx=%d", res.RxBytes, res.TxBytes)
	}
	if strings.Join(res.ExcludedVirtualIfaces, ",") != "docker0,veth12,wg0" {
		t.Fatalf("unexpected excluded list: %v", res.ExcludedVirtualIfaces)
	}
}

func TestPhysicalIfaceReadFailureAndOnlyVirtualReturnFalse(t *testing.T) {
	// net/dev unreadable
	if _, ok := ReadNetCounters(makeProcReader(map[string]string{})); ok {
		t.Fatal("expected ok=false when net/dev cannot be read")
	}
	// Only virtual interfaces present -> must NOT fall back to summing them
	onlyVirt := "    lo: 100 0 0 0 0 0 0 0 100\ndocker0: 500 0 0 0 0 0 0 0 600\n   wg0: 700 0 0 0 0 0 0 0 800\n"
	if _, ok := ReadNetCounters(makeProcReader(map[string]string{"net/dev": onlyVirt})); ok {
		t.Fatal("expected ok=false when only virtual interfaces exist")
	}
	// Malformed physical interface line
	bad := "  eth0: 100 200\n"
	if _, ok := ReadNetCounters(makeProcReader(map[string]string{"net/dev": bad})); ok {
		t.Fatal("expected ok=false on malformed net/dev")
	}

	// Sampler should emit nil NetRxBytes/NetTxBytes when net/dev cannot be read.
	s := Sampler{ProcRoot: t.TempDir()}
	h := s.Sample("", nil)
	if h.NetRxBytes != nil || h.NetTxBytes != nil || h.NetRxBps != nil || h.NetTxBps != nil || h.PhysicalIface != "" {
		t.Fatalf("expected nil network observations on missing net/dev, got %+v", h)
	}
}

func TestSamplerSuppressesRateOnPhysicalIfaceSwitch(t *testing.T) {
	root := t.TempDir()
	s := Sampler{ProcRoot: root}
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	netDev := strings.Join([]string{
		"    lo: 1 0 0 0 0 0 0 0 1",
		" ens17: 1000 0 0 0 0 0 0 0 2000",
		" ens18: 50000 0 0 0 0 0 0 0 60000",
		"docker0: 999999 0 0 0 0 0 0 0 999999",
	}, "\n")
	write("net/dev", netDev)
	write("net/route", "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\nens17\t00000000\t0100A8C0\t0003\t0\t0\t100\n")

	first := s.Sample("", nil)
	if first.PhysicalIface != "ens17" || *first.NetRxBytes != 1000 || *first.NetTxBytes != 2000 {
		t.Fatalf("unexpected first sample: %+v", first)
	}
	if first.NetRxBps != nil || first.NetTxBps != nil {
		t.Fatalf("expected nil bps on first sample, got rx=%v tx=%v", first.NetRxBps, first.NetTxBps)
	}
	if len(first.ExcludedVirtualIfaces) != 1 || first.ExcludedVirtualIfaces[0] != "docker0" {
		t.Fatalf("unexpected excluded_virtual_ifaces: %v", first.ExcludedVirtualIfaces)
	}

	// Switch default route from ens17 to ens18 -> rate MUST be nil on the transition sample.
	s.prevNetAt = time.Now().UTC().Add(-10 * time.Second)
	write("net/route", "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\nens18\t00000000\t0101A8C0\t0003\t0\t0\t50\n")
	second := s.Sample("", nil)
	if second.PhysicalIface != "ens18" || *second.NetRxBytes != 50000 || *second.NetTxBytes != 60000 {
		t.Fatalf("unexpected second sample after switch: %+v", second)
	}
	if second.NetRxBps != nil || second.NetTxBps != nil {
		t.Fatalf("expected nil bps on interface switch, got rx=%v tx=%v", second.NetRxBps, second.NetTxBps)
	}

	// Next sample on ens18 computes normal delta rate.
	s.prevNetAt = time.Now().UTC().Add(-10 * time.Second)
	write("net/dev", strings.Join([]string{
		"    lo: 1 0 0 0 0 0 0 0 1",
		" ens17: 1000 0 0 0 0 0 0 0 2000",
		" ens18: 60000 0 0 0 0 0 0 0 80000",
		"docker0: 999999 0 0 0 0 0 0 0 999999",
	}, "\n"))
	third := s.Sample("", nil)
	if third.NetRxBps == nil || third.NetTxBps == nil || *third.NetRxBps <= 0 || *third.NetTxBps <= 0 {
		t.Fatalf("expected positive bps after stabilizing on ens18, got rx=%v tx=%v", third.NetRxBps, third.NetTxBps)
	}
}

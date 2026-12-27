package hoststats

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// virtualIfacePrefixes lists interface name prefixes excluded from host physical
// network counters so Docker, VPN, bridge, and overlay traffic is not double-counted.
var virtualIfacePrefixes = []string{
	"lo",
	"docker",
	"br-",
	"veth",
	"wg",
	"tun",
	"tap",
	"tailscale",
	"virbr",
	"cni",
	"flannel",
	"calico",
	"vxlan",
	"kube",
}

// NetCountersResult holds cumulative rx/tx byte counters aggregated strictly over
// selected physical network interfaces.
type NetCountersResult struct {
	PhysicalIface         string
	ExcludedVirtualIfaces []string
	RxBytes               uint64
	TxBytes               uint64
}

type ifaceCounters struct {
	rx uint64
	tx uint64
}

func isVirtualIface(name string) bool {
	for _, prefix := range virtualIfacePrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// ReadHostNetCounters reads physical network counters from procRoot (e.g. "/proc").
// Returns ok=false when net/dev cannot be read, is malformed, or has no physical interfaces.
func ReadHostNetCounters(procRoot string) (NetCountersResult, bool) {
	if procRoot == "" {
		procRoot = "/proc"
	}
	read := func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(procRoot, name))
	}
	return ReadNetCounters(read)
}

// ReadNetCounters reads net/dev and net/route through the injected reader.
// Failure or absence of net/route falls back to all non-virtual interfaces in net/dev,
// never to virtual interfaces. Failure of net/dev returns ok=false.
func ReadNetCounters(read func(string) ([]byte, error)) (NetCountersResult, bool) {
	netDev, err := read("net/dev")
	if err != nil {
		return NetCountersResult{}, false
	}
	netRoute, _ := read("net/route")
	return ParseNetDevCounters(netDev, netRoute)
}

// ParseNetDevCounters selects physical interface(s) from /proc/net/dev and optional
// /proc/net/route content. Priority: non-virtual default-route interface(s) with the
// lowest metric; otherwise all non-virtual interfaces sorted by name.
func ParseNetDevCounters(netDev, netRoute []byte) (NetCountersResult, bool) {
	physical := map[string]ifaceCounters{}
	var excluded []string
	seenExcluded := map[string]bool{}

	for _, line := range strings.Split(string(netDev), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if isVirtualIface(name) {
			if name != "lo" && !seenExcluded[name] {
				seenExcluded[name] = true
				excluded = append(excluded, name)
			}
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			return NetCountersResult{}, false
		}
		r, e1 := strconv.ParseUint(f[0], 10, 64)
		t, e2 := strconv.ParseUint(f[8], 10, 64)
		if e1 != nil || e2 != nil {
			return NetCountersResult{}, false
		}
		physical[name] = ifaceCounters{rx: r, tx: t}
	}

	if len(physical) == 0 {
		return NetCountersResult{}, false
	}
	sort.Strings(excluded)

	selected := defaultRoutePhysicalIfaces(netRoute, physical)
	if len(selected) == 0 {
		selected = make([]string, 0, len(physical))
		for name := range physical {
			selected = append(selected, name)
		}
		sort.Strings(selected)
	}

	var rx, tx uint64
	for _, name := range selected {
		c := physical[name]
		if math.MaxUint64-rx < c.rx || math.MaxUint64-tx < c.tx {
			return NetCountersResult{}, false
		}
		rx += c.rx
		tx += c.tx
	}

	return NetCountersResult{
		PhysicalIface:         strings.Join(selected, ","),
		ExcludedVirtualIfaces: excluded,
		RxBytes:               rx,
		TxBytes:               tx,
	}, true
}

// defaultRoutePhysicalIfaces returns sorted non-virtual physical interface names
// carrying the lowest-metric default route (destination 00000000) that are up.
func defaultRoutePhysicalIfaces(netRoute []byte, physical map[string]ifaceCounters) []string {
	if len(netRoute) == 0 {
		return nil
	}
	const rtfUp = 0x1
	bestMetric := uint64(math.MaxUint64)
	best := map[string]bool{}
	for _, line := range strings.Split(string(netRoute), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] == "Iface" {
			continue
		}
		name := f[0]
		if f[1] != "00000000" {
			continue
		}
		if _, ok := physical[name]; !ok {
			// Skip virtual/tunnel default routes (e.g. wg0/tun0) and unknown interfaces.
			continue
		}
		if len(f) >= 4 {
			flags, err := strconv.ParseUint(f[3], 16, 64)
			if err != nil || flags&rtfUp == 0 {
				continue
			}
		}
		var metric uint64
		if len(f) >= 7 {
			m, err := strconv.ParseUint(f[6], 10, 64)
			if err != nil {
				continue
			}
			metric = m
		}
		if metric < bestMetric {
			bestMetric = metric
			best = map[string]bool{name: true}
		} else if metric == bestMetric {
			best[name] = true
		}
	}
	if len(best) == 0 {
		return nil
	}
	out := make([]string, 0, len(best))
	for name := range best {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

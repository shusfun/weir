package hoststats

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/shusfun/weir/packages/contracts"
)

// MQChild 表示 mq 根队列下的一个子队列，Parent 为归一化后的 <handle>:<n>（如 0:1、1:2）。
type MQChild struct {
	Parent string
	Type   string
}

type procStatSample struct {
	pid   int
	comm  string
	ticks uint64
	start uint64
	rss   uint64
}

// ReadHealth 读取一次宿主网络体检。非 Linux 平台返回空 HealthCheck（所有字段为 nil）。
func ReadHealth(procRoot string) *contracts.HealthCheck {
	return readHealth(procRoot)
}

// ParseDefaultRouteIface 是 parseDefaultRouteIface 的导出封装，供 gate 复用同一解析规则。
func ParseDefaultRouteIface(procNetRoute string) string {
	return parseDefaultRouteIface(procNetRoute)
}

// ParseRootQdisc 是 parseRootQdisc 的导出封装，供 gate 复用同一解析规则。
func ParseRootQdisc(tcOutput string) string {
	return parseRootQdisc(tcOutput)
}

// ParseQdiscMQ 解析 tc qdisc show 输出：返回根是否为 mq 及归一化后的子队列列表。
func ParseQdiscMQ(tcOutput string) (bool, []MQChild) {
	return parseQdiscMQ(tcOutput)
}

func isExcludedIface(name string) bool {
	if name == "" || name == "lo" {
		return true
	}
	for _, prefix := range []string{"docker", "br-", "veth", "virbr", "cni", "flannel", "tun", "wg"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// parseDefaultRouteIface 解析 /proc/net/route 里 Destination=00000000 的物理主网卡。
// 多条候选默认路由时优先 Metric 最小者；全被排除或缺失时返回空串。
func parseDefaultRouteIface(procNetRoute string) string {
	bestIface := ""
	bestMetric := 0
	for i, line := range strings.Split(procNetRoute, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if i == 0 && strings.EqualFold(fields[0], "Iface") {
			continue
		}
		if len(fields) < 2 {
			continue
		}
		iface := fields[0]
		dest := fields[1]
		if dest != "00000000" || isExcludedIface(iface) {
			continue
		}
		metric := 0
		if len(fields) >= 7 {
			if m, err := strconv.Atoi(fields[6]); err == nil && m >= 0 {
				metric = m
			}
		}
		if bestIface == "" || metric < bestMetric {
			bestIface = iface
			bestMetric = metric
		}
	}
	return bestIface
}

func parseQdiscMQ(tcOutput string) (bool, []MQChild) {
	var rootType, rootHandle string
	type rawChild struct {
		parent string
		qType  string
	}
	var rawChildren []rawChild
	for _, line := range strings.Split(tcOutput, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] != "qdisc" {
			continue
		}
		qType := fields[1]
		handle := fields[2]
		isRoot := false
		parent := ""
		for i := 3; i < len(fields); i++ {
			if fields[i] == "root" {
				isRoot = true
			} else if fields[i] == "parent" && i+1 < len(fields) {
				parent = fields[i+1]
				i++
			}
		}
		if isRoot && rootType == "" {
			rootType = qType
			rootHandle = handle
			continue
		}
		if parent != "" {
			rawChildren = append(rawChildren, rawChild{parent: parent, qType: qType})
		}
	}
	if rootType != "mq" {
		return false, nil
	}
	rootMajor := strings.TrimSuffix(rootHandle, ":")
	children := make([]MQChild, 0, len(rawChildren))
	for _, rc := range rawChildren {
		maj, min, ok := strings.Cut(rc.parent, ":")
		if !ok || min == "" {
			continue
		}
		// 忽略 ingress/clsact 等挂在 ffff:* 下的伪队列，只收挂在 root mq 下的子队列。
		if maj != "" && maj != rootMajor {
			continue
		}
		normMajor := maj
		if normMajor == "" {
			normMajor = rootMajor
		}
		if normMajor == "" {
			normMajor = "0"
		}
		children = append(children, MQChild{
			Parent: normMajor + ":" + min,
			Type:   rc.qType,
		})
	}
	sort.SliceStable(children, func(i, j int) bool {
		_, minI, _ := strings.Cut(children[i].Parent, ":")
		_, minJ, _ := strings.Cut(children[j].Parent, ":")
		ni, ei := strconv.ParseUint(minI, 16, 64)
		nj, ej := strconv.ParseUint(minJ, 16, 64)
		if ei == nil && ej == nil && ni != nj {
			return ni < nj
		}
		return children[i].Parent < children[j].Parent
	})
	return true, children
}

// parseRootQdisc 解析 tc qdisc show dev <iface> 输出里 root 队列的实际类型。
// mq 根下若所有子队列都是 fq 则返回 "fq"，否则返回 "mq+<子队列类型>"（如 "mq+fq_codel"）。
func parseRootQdisc(tcOutput string) string {
	rootType := ""
	for _, line := range strings.Split(tcOutput, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] != "qdisc" {
			continue
		}
		if slices.Contains(fields[3:], "root") {
			rootType = fields[1]
			break
		}
	}
	if rootType == "" {
		return ""
	}
	if rootType != "mq" {
		return rootType
	}
	_, children := parseQdiscMQ(tcOutput)
	if len(children) == 0 {
		return "mq"
	}
	var types []string
	allFQ := true
	for _, c := range children {
		if c.Type != "fq" {
			allFQ = false
		}
		if !slices.Contains(types, c.Type) {
			types = append(types, c.Type)
		}
	}
	if allFQ {
		return "fq"
	}
	return "mq+" + strings.Join(types, ",")
}

// parseTCPMemMax 解析 tcp_rmem / tcp_wmem 三元组（min default max）中的第三个值（max）。
func parseTCPMemMax(raw string) (int, bool) {
	fields := strings.Fields(raw)
	if len(fields) != 3 {
		return 0, false
	}
	n, err := strconv.Atoi(fields[2])
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// parseTCPMSSClamped 判断 iptables-save -t mangle 输出是否已配置 TCPMSS 钳制或定值规则。
func parseTCPMSSClamped(iptablesSave string) bool {
	for _, line := range strings.Split(iptablesSave, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ":") || strings.HasPrefix(trimmed, "*") || trimmed == "COMMIT" {
			continue
		}
		fields := strings.Fields(trimmed)
		hasTCPMSS := false
		hasClampOrSet := false
		for i := 0; i < len(fields); i++ {
			if fields[i] == "-j" && i+1 < len(fields) && fields[i+1] == "TCPMSS" {
				hasTCPMSS = true
				i++
				continue
			}
			if fields[i] == "--clamp-mss-to-pmtu" || fields[i] == "--set-mss" {
				hasClampOrSet = true
			}
		}
		if hasTCPMSS && hasClampOrSet {
			return true
		}
	}
	return false
}

func isProxyProc(comm string) bool {
	name := strings.ToLower(strings.TrimSpace(comm))
	return name == "xray" || name == "sing-box" || name == "weir" || strings.HasPrefix(name, "weir-") || name == "mihomo"
}

func parseCPUStatTotal(procStat string) (uint64, bool) {
	line, _, _ := strings.Cut(procStat, "\n")
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return 0, false
	}
	var total uint64
	for i := 1; i <= 8; i++ {
		n, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			return 0, false
		}
		total += n
	}
	return total, true
}

func parseProcStat(raw string) (procStatSample, bool) {
	open := strings.IndexByte(raw, '(')
	closeIdx := strings.LastIndexByte(raw, ')')
	if open < 0 || closeIdx <= open {
		return procStatSample{}, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(raw[:open]))
	if err != nil || pid <= 0 {
		return procStatSample{}, false
	}
	comm := raw[open+1 : closeIdx]
	fields := strings.Fields(raw[closeIdx+1:])
	if len(fields) < 22 {
		return procStatSample{}, false
	}
	if fields[0] == "Z" || fields[0] == "X" {
		return procStatSample{}, false
	}
	utime, e1 := strconv.ParseUint(fields[11], 10, 64)
	stime, e2 := strconv.ParseUint(fields[12], 10, 64)
	start, e3 := strconv.ParseUint(fields[19], 10, 64)
	rss, e4 := strconv.ParseUint(fields[21], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
		return procStatSample{}, false
	}
	return procStatSample{
		pid:   pid,
		comm:  comm,
		ticks: utime + stime,
		start: start,
		rss:   rss,
	}, true
}

// topNonProxyProcs 根据两次 /proc/<pid>/stat 与 /proc/stat 总 jiffies 差值计算非代理高占用进程。
// totalDelta 来自 /proc/stat 首行 cpu（已累加所有核），因此 procDelta*100/totalDelta 即占整机百分比。
func topNonProxyProcs(prev, curr map[int]procStatSample, totalDelta uint64, pageSize int) []contracts.ProcUsage {
	if totalDelta == 0 || pageSize <= 0 {
		return nil
	}
	var out []contracts.ProcUsage
	for pid, c := range curr {
		p, ok := prev[pid]
		if !ok || p.start != c.start || c.ticks < p.ticks {
			continue
		}
		if isProxyProc(c.comm) {
			continue
		}
		pct := float64(c.ticks-p.ticks) * 100 / float64(totalDelta)
		if pct <= 15 {
			continue
		}
		memMB := float64(c.rss) * float64(pageSize) / (1024 * 1024)
		out = append(out, contracts.ProcUsage{
			Name:   c.comm,
			CPUPct: math.Round(pct*10) / 10,
			MemMB:  math.Round(memMB*10) / 10,
		})
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CPUPct != out[j].CPUPct {
			return out[i].CPUPct > out[j].CPUPct
		}
		if out[i].MemMB != out[j].MemMB {
			return out[i].MemMB > out[j].MemMB
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

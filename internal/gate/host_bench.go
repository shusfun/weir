package gate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

const (
	benchRTTAttempts    = 3
	benchRTTDialTimeout = 2 * time.Second
	benchTraceTimeout   = 8 * time.Second
	benchHTTPTimeout    = 4 * time.Second
	benchMaxIPBodyBytes = 128
	benchGoogle204URL   = "https://www.google.com/generate_204"
)

var (
	benchSpeedURLs = []string{
		"https://speed.cloudflare.com/__down?bytes=%d",
		"https://proof.ovh.net/files/10Mb.dat",
	}
	benchPublicIPURLs = []string{
		"https://api.ipify.org",
		"https://ifconfig.me/ip",
	}
	// 三网固定回程探测目标（电信 / 联通 / 移动公共域名）。
	benchDefaultTraceTargets = returnRouteTargets{
		CT: "gd.189.cn",
		CU: "www.10010.com",
		CM: "gd.10086.cn",
	}
	// 托管商关键词表（与 internal/center/gate_benchmark.go 保持同逻辑，Gate 不能依赖 center）。
	benchHostingKeywords = []string{
		"amazon", "aws", "google", "microsoft", "azure", "digitalocean", "linode", "akamai",
		"vultr", "ovh", "hetzner", "oracle", "alibaba", "aliyun", "tencent", "choopa",
		"leaseweb", "contabo", "bandwagon", "it7", "dmit", "racknerd", "colocrossing",
		"cloudflare", "m247", "datacamp", "hostinger", "kamatera", "zenlayer", "psychz",
		"multacom", "cogent", "equinix", "gcore", "packethub", "quadranet", "sharktech",
		"buyvm", "frantech", "upcloud", "scaleway", "ionos", "fastly", "bunny",
	}
)

type returnRouteTargets struct {
	CT string
	CU string
	CM string
}

type hostBenchDeps struct {
	httpClient     *http.Client
	speedURLs      []string
	traceTargets   returnRouteTargets
	runTraceroute  func(ctx context.Context, target string) ([]string, error)
	dialTCP        func(ctx context.Context, addr string) error
	publicIPURLs   []string
	googleProbeURL string
	geoLookup      func(ip string) (asn uint, org string, known bool)
}

func (a *Agent) defaultHostBenchDeps() hostBenchDeps {
	tr := &http.Transport{
		Proxy:                 nil,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}
	client := &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return hostBenchDeps{
		httpClient:     client,
		speedURLs:      benchSpeedURLs,
		traceTargets:   benchDefaultTraceTargets,
		runTraceroute:  defaultRunTraceroute,
		dialTCP:        defaultDialTCP,
		publicIPURLs:   benchPublicIPURLs,
		googleProbeURL: benchGoogle204URL,
		geoLookup: func(ip string) (uint, string, bool) {
			if a == nil {
				return 0, "", false
			}
			db := a.ensureGeoDB()
			key, _, ok := db.LookupAndHash(ip)
			if !ok || (key.ASN == 0 && strings.TrimSpace(key.Org) == "") {
				return 0, "", false
			}
			return uint(key.ASN), key.Org, true
		},
	}
}

func fillHostBenchDeps(d *hostBenchDeps, a *Agent) {
	def := a.defaultHostBenchDeps()
	if d.httpClient == nil {
		d.httpClient = def.httpClient
	}
	if len(d.speedURLs) == 0 {
		d.speedURLs = def.speedURLs
	}
	if d.traceTargets == (returnRouteTargets{}) {
		d.traceTargets = def.traceTargets
	}
	if d.runTraceroute == nil {
		d.runTraceroute = def.runTraceroute
	}
	if d.dialTCP == nil {
		d.dialTCP = def.dialTCP
	}
	if len(d.publicIPURLs) == 0 {
		d.publicIPURLs = def.publicIPURLs
	}
	if d.googleProbeURL == "" {
		d.googleProbeURL = def.googleProbeURL
	}
	if d.geoLookup == nil {
		d.geoLookup = def.geoLookup
	}
}

// hostBench 在 Agent 侧（非 root）做有界基准体检，返回 contracts.GateBenchmark 的 map 形式。
func (a *Agent) hostBench(ctx context.Context, p map[string]any) (map[string]any, error) {
	var task contracts.HostBenchTask
	if len(p) > 0 {
		if err := convert(p, &task); err != nil {
			return nil, fmt.Errorf("invalid host.bench task: %w", err)
		}
	}
	res := a.runHostBench(ctx, task, hostBenchDeps{})
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *Agent) runHostBench(ctx context.Context, task contracts.HostBenchTask, deps hostBenchDeps) contracts.GateBenchmark {
	fillHostBenchDeps(&deps, a)

	maxBytes := task.MaxBytes
	if maxBytes <= 0 || maxBytes > contracts.HostBenchMaxBytes {
		maxBytes = contracts.HostBenchMaxBytes
	}
	seconds := task.Seconds
	if seconds <= 0 || seconds > contracts.HostBenchMaxSeconds {
		seconds = contracts.HostBenchMaxSeconds
	}
	targets := task.Targets
	if len(targets) > contracts.HostBenchMaxTargets {
		targets = targets[:contracts.HostBenchMaxTargets]
	}

	benchCtx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()

	res := contracts.GateBenchmark{
		MeasuredAt: time.Now().UTC(),
		ExitRTTs:   make([]contracts.ExitRTT, len(targets)),
	}
	var errMu sync.Mutex
	addErr := func(msg string) {
		msg = strings.TrimSpace(msg)
		if msg == "" {
			return
		}
		errMu.Lock()
		res.Errors = append(res.Errors, msg)
		errMu.Unlock()
	}

	// 测速先单独跑，避免与 RTT / 回程并发互相抢带宽；最多占用总预算的 2/3（至少 1s），给后续探测留出时间。
	speedBudget := time.Duration(seconds) * time.Second * 2 / 3
	if speedBudget < time.Second {
		speedBudget = time.Second
	}
	speedCtx, stopSpeed := context.WithTimeout(benchCtx, speedBudget)
	mbps, _, speedErr := measureDownloadSpeed(speedCtx, deps.httpClient, deps.speedURLs, maxBytes)
	stopSpeed()
	if speedErr != nil {
		addErr("download: " + speedErr.Error())
	} else {
		res.DownloadMbps = mbps
	}

	var wg sync.WaitGroup

	// 三网回程探测并行执行；命令不存在或解析不到时省略对应字段。
	wg.Add(1)
	go func() {
		defer wg.Done()
		res.ReturnRoutes = probeReturnRoutes(benchCtx, deps.traceTargets, deps.runTraceroute)
	}()

	// 到落地出口的 RTT：每个目标 3 次 TCP 建连取中位数。
	for i, t := range targets {
		wg.Add(1)
		go func(i int, target contracts.HostBenchTarget) {
			defer wg.Done()
			res.ExitRTTs[i] = contracts.ExitRTT{
				ExitID: target.ExitID,
				Label:  target.Label,
				RTTMS:  measureTargetRTT(benchCtx, deps.dialTCP, target.Addr),
			}
		}(i, t)
	}

	// 本机出口 IP 纯净度与 Google 204 连通性。
	wg.Add(1)
	go func() {
		defer wg.Done()
		res.IPPurity = probeLocalIPPurity(benchCtx, deps)
	}()

	wg.Wait()

	hasRTT := false
	for _, r := range res.ExitRTTs {
		if r.RTTMS != nil {
			hasRTT = true
			break
		}
	}
	res.OK = res.DownloadMbps != nil ||
		res.ReturnRoutes.CT != "" ||
		res.ReturnRoutes.CU != "" ||
		res.ReturnRoutes.CM != "" ||
		hasRTT ||
		(res.IPPurity != nil && res.IPPurity.GoogleOK != nil)
	return res
}

func measureDownloadSpeed(ctx context.Context, client *http.Client, urls []string, maxBytes int64) (*float64, int64, error) {
	if maxBytes <= 0 {
		return nil, 0, errors.New("invalid max_bytes")
	}
	var lastErr error
	var lastBytes int64
	for _, raw := range urls {
		if ctx.Err() != nil {
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			break
		}
		target := raw
		if strings.Contains(raw, "%d") {
			target = fmt.Sprintf(raw, maxBytes)
		}
		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			lastErr = err
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("status %d", resp.StatusCode)
			continue
		}
		n, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, maxBytes))
		_ = resp.Body.Close()
		lastBytes = n
		if copyErr != nil {
			lastErr = copyErr
			continue
		}
		if n <= 0 {
			lastErr = errors.New("empty response")
			continue
		}
		elapsed := time.Since(start).Seconds()
		if elapsed <= 0 {
			elapsed = 1e-6
		}
		mbps := math.Round(float64(n)*8/elapsed/1e6*100) / 100
		return &mbps, n, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no speed url available")
	}
	return nil, lastBytes, lastErr
}

func defaultRunTraceroute(ctx context.Context, target string) ([]string, error) {
	bin, err := exec.LookPath("traceroute")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "-n", "-q", "1", "-w", "1", "-m", "20", target)
	out, err := cmd.Output()
	hops := parseTracerouteHops(string(out))
	if len(hops) == 0 && err != nil {
		return nil, err
	}
	return hops, nil
}

// parseTracerouteHops 只解析以跳序号开头的行，避免把首行目标地址误当作回程跳。
func parseTracerouteHops(raw string) []string {
	var hops []string
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		if _, err := strconv.Atoi(fields[0]); err != nil {
			continue
		}
		for _, tok := range fields[1:] {
			cand := strings.Trim(tok, "(),")
			if ip := net.ParseIP(cand); ip != nil {
				hops = append(hops, ip.String())
				break
			}
		}
	}
	return hops
}

// classifyReturnRoute 根据回程跳 IP 归类线路特征；无法识别返回空串。
func classifyReturnRoute(hops []string) string {
	var has5943, has20297, has9929, hasCMI, has4837 bool
	for _, raw := range hops {
		h := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(h, "59.43."):
			has5943 = true
		case strings.HasPrefix(h, "202.97."):
			has20297 = true
		case strings.HasPrefix(h, "210.14.") || strings.HasPrefix(h, "218.105."):
			has9929 = true
		case strings.HasPrefix(h, "223.120."):
			hasCMI = true
		case strings.HasPrefix(h, "219.158."):
			has4837 = true
		}
	}
	switch {
	case has5943 && has20297:
		return "CN2 GT"
	case has5943:
		return "CN2 GIA"
	case has9929:
		return "9929"
	case hasCMI:
		return "CMI"
	case has4837:
		return "4837"
	case has20297:
		return "163"
	default:
		return ""
	}
}

func probeReturnRoutes(ctx context.Context, targets returnRouteTargets, run func(context.Context, string) ([]string, error)) contracts.ReturnRoutes {
	type carrierProbe struct {
		target string
		out    string
	}
	probes := []*carrierProbe{
		{target: targets.CT},
		{target: targets.CU},
		{target: targets.CM},
	}
	var wg sync.WaitGroup
	for _, p := range probes {
		if p.target == "" || ctx.Err() != nil {
			continue
		}
		wg.Add(1)
		go func(p *carrierProbe) {
			defer wg.Done()
			tctx, cancel := context.WithTimeout(ctx, benchTraceTimeout)
			defer cancel()
			hops, err := run(tctx, p.target)
			if err != nil || len(hops) == 0 {
				return
			}
			p.out = classifyReturnRoute(hops)
		}(p)
	}
	wg.Wait()
	return contracts.ReturnRoutes{
		CT: probes[0].out,
		CU: probes[1].out,
		CM: probes[2].out,
	}
}

func defaultDialTCP(ctx context.Context, addr string) error {
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return c.Close()
}

func measureTargetRTT(ctx context.Context, dial func(context.Context, string) error, addr string) *float64 {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || host == "" || port == "" {
		return nil
	}
	if _, err := strconv.Atoi(port); err != nil {
		return nil
	}
	samples := make([]float64, 0, benchRTTAttempts)
	for i := 0; i < benchRTTAttempts; i++ {
		if ctx.Err() != nil {
			break
		}
		dctx, cancel := context.WithTimeout(ctx, benchRTTDialTimeout)
		start := time.Now()
		derr := dial(dctx, addr)
		elapsed := time.Since(start)
		cancel()
		if derr != nil {
			continue
		}
		samples = append(samples, math.Round(float64(elapsed.Microseconds())/10)/100)
	}
	if len(samples) == 0 {
		return nil
	}
	sort.Float64s(samples)
	var med float64
	if len(samples)%2 == 1 {
		med = samples[len(samples)/2]
	} else {
		med = math.Round((samples[len(samples)/2-1]+samples[len(samples)/2])/2*100) / 100
	}
	return &med
}

func classifyBenchIPType(asn uint, org string, known bool) (typ, risk string) {
	if !known || (asn == 0 && strings.TrimSpace(org) == "") {
		return "unknown", "unknown"
	}
	lower := strings.ToLower(org)
	for _, kw := range benchHostingKeywords {
		if strings.Contains(lower, kw) {
			return "hosting", "medium"
		}
	}
	return "isp", "low"
}

func fetchBenchPublicIP(ctx context.Context, client *http.Client, urls []string) string {
	for _, u := range urls {
		if ctx.Err() != nil {
			return ""
		}
		rctx, cancel := context.WithTimeout(ctx, benchHTTPTimeout)
		req, err := http.NewRequestWithContext(rctx, http.MethodGet, u, nil)
		if err != nil {
			cancel()
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, benchMaxIPBodyBytes))
		_ = resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		s := strings.TrimSpace(string(body))
		if ip := net.ParseIP(s); ip != nil && publicIP(ip) {
			return ip.String()
		}
	}
	return ""
}

func probeGoogle204(ctx context.Context, client *http.Client, probeURL string) *bool {
	if ctx.Err() != nil {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, benchHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, probeURL, nil)
	if err != nil {
		ok := false
		return &ok
	}
	resp, err := client.Do(req)
	if err != nil {
		ok := false
		return &ok
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	ok := resp.StatusCode == http.StatusNoContent
	return &ok
}

func probeLocalIPPurity(ctx context.Context, deps hostBenchDeps) *contracts.IPPurity {
	typ, risk := "unknown", "unknown"
	var googleOK *bool
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		ip := fetchBenchPublicIP(ctx, deps.httpClient, deps.publicIPURLs)
		if ip == "" || deps.geoLookup == nil {
			return
		}
		asn, org, known := deps.geoLookup(ip)
		typ, risk = classifyBenchIPType(asn, org, known)
	}()
	go func() {
		defer wg.Done()
		googleOK = probeGoogle204(ctx, deps.httpClient, deps.googleProbeURL)
	}()
	wg.Wait()
	return &contracts.IPPurity{
		Type:     typ,
		Risk:     risk,
		GoogleOK: googleOK,
	}
}

package gate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/publicnet"
	"github.com/shusfun/weir/packages/contracts"
)

// storedConfig 扩展持久化配置文件读写以保留不可变 Role，避免直接改 config.go。
type storedConfig struct {
	Center     string `json:"center"`
	GateID     int64  `json:"gate_id"`
	PrivateKey string `json:"private_key"`
	CAFile     string `json:"ca_file,omitempty"`
	Role       string `json:"role,omitempty"`
}

func loadStoredConfig(path string) (storedConfig, error) {
	if _, err := os.Stat(path + ".pairing"); err == nil {
		return storedConfig{}, errors.New("device pairing is incomplete; retry pairing before starting the agent")
	} else if !errors.Is(err, os.ErrNotExist) {
		return storedConfig{}, err
	}
	var c storedConfig
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if err = validCenter(c.Center); err != nil {
		return c, err
	}
	if c.GateID <= 0 || c.PrivateKey == "" {
		return c, errors.New("device configuration incomplete; pair again")
	}
	if !contracts.ValidGateRole(c.Role) {
		return c, fmt.Errorf("invalid gate role %q", c.Role)
	}
	return c, nil
}

func saveStoredConfig(path string, c storedConfig, group string) error {
	if !contracts.ValidGateRole(c.Role) {
		return fmt.Errorf("invalid gate role %q", c.Role)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	if os.Geteuid() == 0 && group != "" {
		if g, err := user.LookupGroup(group); err == nil {
			gid, _ := strconv.Atoi(g.Gid)
			if err = os.Chown(tmp, 0, gid); err != nil {
				return err
			}
			if err = os.Chmod(tmp, 0640); err != nil {
				return err
			}
		}
	}
	return os.Rename(tmp, path)
}

// LoadRole 读取设备持久化角色（缺省兼容为空并规范化为 "gate"）。
func LoadRole(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return contracts.GateRoleGate, nil
	}
	c, err := loadStoredConfig(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return contracts.GateRoleGate, nil
		}
		return "", err
	}
	return contracts.EffectiveGateRole(c.Role), nil
}

// DefaultScoutPaths 返回适用于本地/独立 Scout 运行时的默认路径。
func DefaultScoutPaths() Paths {
	home, err := os.UserHomeDir()
	if err == nil && strings.TrimSpace(home) != "" && runtime.GOOS != "linux" {
		base := filepath.Join(home, ".weir", "scout")
		return Paths{
			Config: filepath.Join(base, "scout.json"),
			Data:   filepath.Join(base, "data"),
		}
	}
	if os.Geteuid() != 0 {
		if home != "" {
			base := filepath.Join(home, ".weir", "scout")
			return Paths{
				Config: filepath.Join(base, "scout.json"),
				Data:   filepath.Join(base, "data"),
			}
		}
	}
	return Paths{
		Config: "/etc/weir/scout/agent.json",
		Data:   "/var/lib/weir/scout",
		Root:   "/opt/weir",
		RunAs:  "weir-gate",
	}
}

// PairWithRole 执行带不可变 Role 的设备配对。
// 同一配置文件非 replace 重配时若请求切换 Role 直接拒绝；Role 随身份一并落盘不可变。
func PairWithRole(ctx context.Context, p Paths, center, token, name, caFile, role string, replace bool) error {
	if !contracts.ValidGateRole(role) {
		return fmt.Errorf("invalid gate role %q", role)
	}
	effectiveRole := contracts.EffectiveGateRole(role)
	center = strings.TrimRight(center, "/")
	if err := validCenter(center); err != nil {
		return err
	}
	marker := p.Config + ".pairing"
	if _, err := os.Stat(marker); err == nil && !replace {
		return errors.New("device pairing is incomplete; retry pairing before starting the agent")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(p.Config); err == nil {
		existing, loadErr := loadStoredConfig(p.Config)
		if loadErr == nil {
			existingRole := contracts.EffectiveGateRole(existing.Role)
			if existingRole != effectiveRole {
				return fmt.Errorf("gate role %q is immutable (cannot switch to %q)", existingRole, effectiveRole)
			}
		}
		if !replace {
			return nil
		}
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	cfg := Config{Center: center, PrivateKey: base64.StdEncoding.EncodeToString(priv), CAFile: caFile}
	client, err := httpClient(cfg, 15*time.Second)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(contracts.PairRequest{
		Name:      name,
		PublicKey: base64.StdEncoding.EncodeToString(pub),
		Token:     token,
		Role:      effectiveRole,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", center+"/api/v1/agent/pair", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	var trace [24]byte
	if _, err = rand.Read(trace[:]); err != nil {
		return err
	}
	req.Header.Set("traceparent", "00-"+hex.EncodeToString(trace[:16])+"-"+hex.EncodeToString(trace[16:])+"-01")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	log.Printf("pair response: status=%d role=%s request=%q trace=%q", resp.StatusCode, effectiveRole, resp.Header.Get("X-Request-Id"), resp.Header.Get("X-Trace-Id"))
	if resp.StatusCode != http.StatusCreated {
		var problem struct {
			Error struct{ Code string } `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&problem)
		code := problem.Error.Code
		if len(code) > 80 || strings.IndexFunc(code, func(r rune) bool { return r != '_' && (r < 'a' || r > 'z') && (r < '0' || r > '9') }) >= 0 {
			code = ""
		}
		return fmt.Errorf("pair rejected: %w code=%q request=%q trace=%q", statusError{code: resp.StatusCode}, code, resp.Header.Get("X-Request-Id"), resp.Header.Get("X-Trace-Id"))
	}
	var res contracts.PairResult
	if err = json.NewDecoder(resp.Body).Decode(&res); err != nil || res.GateID <= 0 {
		return errors.New("invalid pair response")
	}
	stored := storedConfig{
		Center:     center,
		GateID:     res.GateID,
		PrivateKey: cfg.PrivateKey,
		CAFile:     caFile,
		Role:       effectiveRole,
	}
	if replace {
		if err := os.MkdirAll(filepath.Dir(p.Config), 0750); err != nil {
			return fmt.Errorf("cannot prepare device identity replacement: %w", err)
		}
		if err := os.WriteFile(marker, nil, 0600); err != nil {
			return fmt.Errorf("cannot protect device identity replacement: %w", err)
		}
	}
	if err := saveStoredConfig(p.Config, stored, p.RunAs); err != nil {
		return err
	}
	if replace {
		if err := os.Remove(filepath.Join(p.Data, "state.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("new identity saved but old agent state could not be cleared: %w", err)
		}
		if err := os.Remove(marker); err != nil {
			return fmt.Errorf("new identity saved but replacement barrier could not be cleared: %w", err)
		}
	}
	return nil
}

func isScoutAllowedTask(kind string) bool {
	switch kind {
	case contracts.TaskEdgeDiscover, contracts.TaskEdgeMeasure, contracts.TaskTraceRead, contracts.ActionReleaseReplace:
		return true
	default:
		return false
	}
}

// ScoutOptions 控制 edge.discover 与 edge.measure 的拨号与测试注入。
type ScoutOptions struct {
	AllowLoopback bool
	DiscoverPort  int
	DiscoverHost  string
	DiscoverPath  string
	TLSConfig     *tls.Config
	Resolver      func(context.Context, string) ([]netip.Addr, error)
	BucketCache   *netbucket.VIndexCache
	Now           func() time.Time
}

func (o ScoutOptions) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func (o ScoutOptions) cloneTLS(serverName string) *tls.Config {
	var cfg *tls.Config
	if o.TLSConfig != nil {
		cfg = o.TLSConfig.Clone()
	} else {
		cfg = &tls.Config{}
	}
	if cfg.MinVersion == 0 {
		cfg.MinVersion = tls.VersionTLS12
	}
	if serverName != "" {
		cfg.ServerName = serverName
	}
	return cfg
}

// RunEdgeDiscover 对目标域名/IP 发起受控 TCP + TLS + CF-Ray 探测。
func RunEdgeDiscover(ctx context.Context, req contracts.EdgeDiscoverTask, opts ScoutOptions) (contracts.EdgeDiscoverResult, error) {
	if err := req.Validate(); err != nil {
		return contracts.EdgeDiscoverResult{}, err
	}
	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = 8
	}
	timeout := time.Duration(req.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	port := opts.DiscoverPort
	if port <= 0 {
		port = 443
	}
	defaultHost := strings.TrimSpace(opts.DiscoverHost)
	if defaultHost == "" {
		defaultHost = "cp.cloudflare.com"
	}
	if len(req.Domains) > 0 && opts.DiscoverHost == "" {
		defaultHost = strings.TrimSpace(req.Domains[0])
	}
	probePath := opts.DiscoverPath
	if probePath == "" {
		probePath = "/cdn-cgi/trace"
	}

	resolveFn := opts.Resolver
	if resolveFn == nil {
		resolveFn = func(rctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(rctx, "ip", host)
		}
	}

	type targetSpec struct {
		ip  string
		sni string
	}
	seen := map[string]bool{}
	var targets []targetSpec
	addTarget := func(ip, sni string) {
		if len(targets) >= 512 {
			return
		}
		if addr, err := netip.ParseAddr(strings.TrimSpace(ip)); err == nil && addr.IsValid() {
			ip = addr.Unmap().String()
		}
		if seen[ip] {
			return
		}
		seen[ip] = true
		targets = append(targets, targetSpec{ip: ip, sni: sni})
	}

	for _, domain := range req.Domains {
		rctx, cancel := context.WithTimeout(ctx, timeout)
		ips, err := resolveFn(rctx, strings.TrimSpace(domain))
		cancel()
		if err != nil {
			continue
		}
		for _, ip := range ips {
			addTarget(ip.String(), strings.TrimSpace(domain))
		}
	}
	for _, rawIP := range req.IPs {
		addTarget(strings.TrimSpace(rawIP), defaultHost)
	}

	candidates := make([]contracts.EdgeDiscoverCandidate, len(targets))
	var bucketMu sync.Mutex
	var bucketID string
	setBucketFromRawIP := func(rawIP string) {
		if opts.BucketCache == nil || strings.TrimSpace(rawIP) == "" {
			return
		}
		b := opts.BucketCache.Lookup(rawIP)
		if b != "" && b != netbucket.BucketUnknown {
			bucketMu.Lock()
			if bucketID == "" {
				bucketID = b
			}
			bucketMu.Unlock()
		}
	}

	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, tgt := range targets {
		wg.Add(1)
		go func(idx int, target targetSpec) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				candidates[idx] = contracts.EdgeDiscoverCandidate{IP: target.ip, OK: false, Error: "cancelled"}
				return
			}
			defer func() { <-sem }()

			cand, traceIP := discoverSingleIP(ctx, target.ip, port, target.sni, probePath, timeout, opts)
			candidates[idx] = cand
			if traceIP != "" {
				setBucketFromRawIP(traceIP)
			}
		}(i, tgt)
	}
	wg.Wait()

	return contracts.EdgeDiscoverResult{
		ObservedAt: opts.now().UTC(),
		BucketID:   bucketID,
		Candidates: candidates,
	}, nil
}

func discoverSingleIP(ctx context.Context, ip string, port int, sni, probePath string, timeout time.Duration, opts ScoutOptions) (contracts.EdgeDiscoverCandidate, string) {
	out := contracts.EdgeDiscoverCandidate{IP: ip}
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.IsValid() {
		out.Error = "invalid_ip"
		return out, ""
	}
	addr = addr.Unmap()
	if !opts.AllowLoopback && !publicnet.Public(addr) {
		out.Error = "non_public_ip"
		return out, ""
	}

	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	started := time.Now()
	dialer := &net.Dialer{Timeout: timeout}
	rawConn, err := dialer.DialContext(pctx, "tcp", net.JoinHostPort(addr.String(), strconv.Itoa(port)))
	if err != nil {
		out.Error = "tcp_connect_failed"
		return out, ""
	}

	tlsCfg := opts.cloneTLS(sni)
	tlsCfg.NextProtos = []string{"http/1.1"}
	tlsConn := tls.Client(rawConn, tlsCfg)
	if err := tlsConn.HandshakeContext(pctx); err != nil {
		_ = tlsConn.Close()
		out.Error = "tls_handshake_failed"
		return out, ""
	}
	defer func() { _ = tlsConn.Close() }()
	handshakeMS := time.Since(started).Milliseconds()

	var usedConn atomicBoolFlag
	tr := &http.Transport{
		Proxy:              nil,
		DisableKeepAlives:  true,
		DisableCompression: true,
		DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
			if usedConn.SwapTrue() {
				return nil, errors.New("unexpected_redial")
			}
			return tlsConn, nil
		},
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport:     tr,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	reqURL := (&url.URL{Scheme: "https", Host: net.JoinHostPort(sni, strconv.Itoa(port)), Path: probePath}).String()
	httpReq, err := http.NewRequestWithContext(pctx, http.MethodGet, reqURL, nil)
	if err != nil {
		_ = tlsConn.Close()
		out.Error = "http_request_invalid"
		return out, ""
	}
	httpReq.Host = sni
	resp, err := client.Do(httpReq)
	if err != nil {
		_ = tlsConn.Close()
		out.Error = "http_probe_failed"
		return out, ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	resp.Body.Close()

	totalMS := time.Since(started).Milliseconds()
	if totalMS < handshakeMS {
		totalMS = handshakeMS
	}
	cfRay := strings.TrimSpace(resp.Header.Get("CF-Ray"))
	if cfRay == "" {
		out.Error = "cf_ray_missing"
		return out, ""
	}
	if resp.StatusCode >= 500 || resp.StatusCode < 200 {
		out.Error = fmt.Sprintf("http_%d", resp.StatusCode)
		return out, ""
	}
	colo := parseCFRayColo(cfRay)
	traceColo, traceIP := parseTraceFields(string(body))
	if colo == "" && coloPattern.MatchString(traceColo) {
		colo = traceColo
	}
	out.OK = true
	out.Colo = colo
	out.LatencyMS = totalMS
	return out, traceIP
}

type atomicBoolFlag struct {
	mu  sync.Mutex
	set bool
}

func (f *atomicBoolFlag) SwapTrue() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	prev := f.set
	f.set = true
	return prev
}

func parseTraceFields(body string) (colo, ip string) {
	for _, line := range strings.Split(body, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "colo":
			colo = strings.ToUpper(strings.TrimSpace(v))
		case "ip":
			ip = strings.TrimSpace(v)
		}
	}
	return colo, ip
}

// RunEdgeMeasure 向指定 CF 边缘 IP 发起经 TLS + HMAC 签名的 /__weir/probe/down 测速请求。
func RunEdgeMeasure(ctx context.Context, req contracts.EdgeMeasureTask, opts ScoutOptions) (contracts.EdgeMeasureResult, error) {
	if err := req.Validate(); err != nil {
		return contracts.EdgeMeasureResult{}, err
	}
	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	timeout := time.Duration(req.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	samples := make([]contracts.EdgeMeasureSample, len(req.Targets))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, tgt := range req.Targets {
		wg.Add(1)
		go func(idx int, target contracts.EdgeMeasureTarget) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				samples[idx] = contracts.EdgeMeasureSample{
					NodeID:        target.NodeID,
					CandidateCode: target.CandidateCode,
					IP:            target.IP,
					Status:        "failed",
					Stage:         "connect",
					Error:         "cancelled",
				}
				return
			}
			defer func() { <-sem }()
			samples[idx] = measureSingleTarget(ctx, target, timeout, opts)
		}(i, tgt)
	}
	wg.Wait()

	return contracts.EdgeMeasureResult{
		ObservedAt: opts.now().UTC(),
		Samples:    samples,
	}, nil
}

func measureSingleTarget(ctx context.Context, target contracts.EdgeMeasureTarget, timeout time.Duration, opts ScoutOptions) contracts.EdgeMeasureSample {
	sample := contracts.EdgeMeasureSample{
		NodeID:        target.NodeID,
		CandidateCode: target.CandidateCode,
		IP:            target.IP,
		Status:        "failed",
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(target.IP))
	if err != nil || !addr.IsValid() {
		sample.Stage = "connect"
		sample.Error = "invalid_ip"
		return sample
	}
	addr = addr.Unmap()
	if !opts.AllowLoopback && !publicnet.Public(addr) {
		sample.Stage = "connect"
		sample.Error = "non_public_ip"
		return sample
	}

	downloadBytes := target.DownloadBytes
	if downloadBytes <= 0 {
		downloadBytes = defaultScoutProbeBytes
	}
	if downloadBytes > maxScoutProbeBytes {
		downloadBytes = maxScoutProbeBytes
	}

	mctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var stageMu sync.Mutex
	stage := "connect"
	setStage := func(s string) {
		stageMu.Lock()
		stage = s
		stageMu.Unlock()
	}
	getStage := func() string {
		stageMu.Lock()
		defer stageMu.Unlock()
		return stage
	}

	started := time.Now()
	var ttfbTime time.Time
	setTTFB := func(t time.Time) {
		stageMu.Lock()
		ttfbTime = t
		stageMu.Unlock()
	}
	getTTFB := func() time.Time {
		stageMu.Lock()
		defer stageMu.Unlock()
		return ttfbTime
	}
	trace := &httptrace.ClientTrace{
		ConnectDone:          func(_, _ string, err error) { if err == nil { setStage("tls") } },
		TLSHandshakeDone:     func(_ tls.ConnectionState, err error) { if err == nil { setStage("http") } },
		GotFirstResponseByte: func() { setTTFB(time.Now()) },
	}
	tctx := httptrace.WithClientTrace(mctx, trace)

	dialAddr := net.JoinHostPort(addr.String(), strconv.Itoa(target.Port))
	dialer := &net.Dialer{Timeout: timeout}
	tr := &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		DisableCompression:    true,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		TLSClientConfig:       opts.cloneTLS(target.SNI),
		DialContext: func(dctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(dctx, network, dialAddr)
		},
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport:     tr,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	reqURL := fmt.Sprintf("https://%s%s?bytes=%d", net.JoinHostPort(target.SNI, strconv.Itoa(target.Port)), edgeFrontProbePath, downloadBytes)
	httpReq, err := http.NewRequestWithContext(tctx, http.MethodGet, reqURL, nil)
	if err != nil {
		sample.Stage = "http"
		sample.Error = "probe_request_invalid"
		return sample
	}
	httpReq.Host = target.SNI
	SignScoutProbeRequest(httpReq, target.ProbeSecret, downloadBytes, opts.now())

	resp, err := client.Do(httpReq)
	if err != nil {
		sample.Stage = getStage()
		switch sample.Stage {
		case "tls":
			sample.Error = "tls_handshake_failed"
		case "http":
			sample.Error = "http_probe_failed"
		default:
			sample.Error = "tcp_connect_failed"
		}
		return sample
	}
	defer resp.Body.Close()

	ttfb := getTTFB()
	if ttfb.IsZero() {
		ttfb = time.Now()
	}
	sample.LatencyMS = ttfb.Sub(started).Milliseconds()
	sample.Colo = parseCFRayColo(resp.Header.Get("CF-Ray"))

	if resp.StatusCode != http.StatusOK {
		sample.Stage = "http"
		sample.Error = fmt.Sprintf("http_%d", resp.StatusCode)
		return sample
	}

	setStage("download")
	dlStart := time.Now()
	n, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, downloadBytes))
	dlDur := time.Since(dlStart)
	sample.Bytes = n
	if copyErr != nil || n < downloadBytes {
		sample.Stage = "download"
		sample.Error = "probe_download_incomplete"
		return sample
	}

	bps := float64(n) / max(dlDur, time.Millisecond).Seconds()
	sample.Status = "ok"
	sample.Stage = ""
	sample.ProbeBps = &bps
	return sample
}

func (a *Agent) scoutOptions() ScoutOptions {
	a.netbucketMu.Lock()
	cache := a.netbucket
	a.netbucketMu.Unlock()
	return ScoutOptions{BucketCache: cache}
}

func (a *Agent) runEdgeDiscoverTask(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var req contracts.EdgeDiscoverTask
	if err := contracts.DecodeStrict(raw, &req, contracts.MaxTaskPayload); err != nil {
		return nil, &contracts.TaskError{Code: "edge_discover_payload_invalid", Origin: "gate.scout"}
	}
	res, err := RunEdgeDiscover(ctx, req, a.scoutOptions())
	if err != nil {
		return nil, &contracts.TaskError{Code: "edge_discover_failed", Origin: "gate.scout"}
	}
	return json.Marshal(res)
}

func (a *Agent) runEdgeMeasureTask(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var req contracts.EdgeMeasureTask
	if err := contracts.DecodeStrict(raw, &req, contracts.MaxTaskPayload); err != nil {
		return nil, &contracts.TaskError{Code: "edge_measure_payload_invalid", Origin: "gate.scout"}
	}
	res, err := RunEdgeMeasure(ctx, req, a.scoutOptions())
	if err != nil {
		return nil, &contracts.TaskError{Code: "edge_measure_failed", Origin: "gate.scout"}
	}
	return json.Marshal(res)
}

// RunScoutOnce 执行一次性本地探测并直报中心：仅限 role=scout，发送一次心跳、拉取并执行一次任务后退出。
func (a *Agent) RunScoutOnce(ctx context.Context) error {
	if !a.isScout() {
		return errors.New("RunScoutOnce requires role=scout")
	}
	defer a.closeNetbucket()
	a.loadExistingNetbucket()
	if err := a.heartbeat(ctx); err != nil {
		return fmt.Errorf("scout heartbeat: %w", err)
	}
	caps := a.effectiveCapabilities()
	resources := sampleWorkerResources()
	resources.Concurrency = 32
	req := contracts.AgentPoll{
		Protocol:       contracts.AgentProtocol,
		ConfigRevision: 0,
		Capabilities:   &caps,
		Resources:      resources,
	}
	var reply contracts.AgentPollReply
	if _, err := a.center.call(ctx, "POST", "/agent/poll", req, &reply); err != nil {
		return fmt.Errorf("scout poll: %w", err)
	}
	if reply.Protocol != 0 && reply.Protocol != contracts.AgentProtocol {
		return fmt.Errorf("scout poll: unsupported protocol %d", reply.Protocol)
	}
	if reply.WorkerBudget != nil {
		_ = a.setWorkerBudget(*reply.WorkerBudget)
	}
	var wg sync.WaitGroup
	for _, task := range reply.Tasks {
		t := task
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.executeTask(ctx, t)
		}()
	}
	wg.Wait()
	return nil
}

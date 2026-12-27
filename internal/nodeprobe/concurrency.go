package nodeprobe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/publicnet"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	// ConcurrencyHeaderIP 是中心并发测速端点返回的出口地址观测响应头。
	ConcurrencyHeaderIP = "X-Weir-Probe-IP"
	// ConcurrencyPingPayload 是 0 负载（仅握手与回显）模式下的校验响应体。
	ConcurrencyPingPayload = "weir-probe-ok!!\n"

	// ConcurrencyStopSuccessRateThreshold 是阶段成功率早停阈值（低于 50% 视为严重失效）。
	ConcurrencyStopSuccessRateThreshold = 0.5
	// ConcurrencyStopP95Multiplier 是 step 模式 P95 劣化早停倍率阈值（达到首档有效基线的 3 倍）。
	ConcurrencyStopP95Multiplier int64 = 3
	// ConcurrencyStopP95MinDeltaMS 是 step 模式 P95 劣化早停最小绝对增量（毫秒），避免低延迟基线因抖动误触发。
	ConcurrencyStopP95MinDeltaMS int64 = 500
)

func latencyDegraded(baselineMS, currentMS int64) bool {
	if baselineMS <= 0 || currentMS <= 0 {
		return false
	}
	return currentMS-baselineMS >= ConcurrencyStopP95MinDeltaMS &&
		currentMS >= baselineMS*ConcurrencyStopP95Multiplier
}

// PayloadSized 生成固定长度的确定性压测响应字节切片，用于流式收端和首段校验。
func PayloadSized(token string, size int) []byte {
	if size <= 0 {
		return []byte(ConcurrencyPingPayload)
	}
	sum := sha256.Sum256([]byte(token))
	rep := (size + len(sum) - 1) / len(sum)
	buf := bytes.Repeat(sum[:], rep)
	return buf[:size]
}

// ConcurrencyOptions 定义单对象多路并发压测引擎所需的全部配置与回调。
type ConcurrencyOptions struct {
	Binary, KernelVersion, Target, Token, Traceparent string
	Run, Check                                        []string
	Client                                            contracts.NodeTestClient
	PrebuiltConfig                                    []byte
	PrebuiltSOCKS                                     int
	ProxyUser, ProxyPass                              string
	Engine                                            string
	PublicOnly                                        bool
	Mode                                              string
	Levels                                            []int
	Rounds                                            int
	PayloadBytes                                      int
	StopOnDegrade                                     bool
	MaxDuration                                       time.Duration
	Timeouts                                          *stagedTimeouts
	OnStageDone                                       func(stage contracts.ConcurrencyStageResult, index, total int)
	// Plan 是分段与吞吐预算，调用方经 contracts.ResolveProbeStagePlan 得到；零值 Stage 按 both 处理。
	Plan contracts.ProbeStagePlan
	// 未导出测试钩子：生产路径为 nil 时分别使用 contracts.ResolveProbeCDNTarget 与 contracts.AllowedProbeCDNHost。
	cdnResolve     func(key string, bytes int) (string, string, string, bool)
	cdnHostAllowed func(host string) bool
}

type stageRequestOutcome struct {
	ok        bool
	latencyMS int64
	bytes     int64
	errKey    string
	exitIP    string
}

func normalizeConcurrencyOptions(o ConcurrencyOptions) (ConcurrencyOptions, error) {
	plan, err := contracts.ResolveProbeStagePlan(o.Plan.Stage, o.Plan.ThroughputBytes, o.Plan.ThroughputConns, o.Plan.ByteBudget, o.Plan.CDNTargets)
	if err != nil {
		return o, err
	}
	o.Plan = plan
	if !contracts.ValidConcurrencyPayload(o.PayloadBytes) {
		return o, errors.New("并发测试负载大小无效")
	}
	if o.Plan.RunsConcurrency() {
		if o.Target == "" {
			return o, errors.New("并发测试端点地址无效")
		}
		if _, err := url.Parse(o.Target); err != nil {
			return o, errors.New("并发测试端点地址无效")
		}
		if len(o.Levels) == 0 || len(o.Levels) > contracts.MaxConcurrencyLevels {
			return o, errors.New("并发阶梯数量无效")
		}
		if o.Rounds < 1 {
			o.Rounds = 1
		}
	} else {
		if o.Target != "" {
			if _, err := url.Parse(o.Target); err != nil {
				return o, errors.New("并发测试端点地址无效")
			}
		}
		if len(o.Levels) > contracts.MaxConcurrencyLevels {
			return o, errors.New("并发阶梯数量无效")
		}
	}
	if o.Rounds < 0 || o.Rounds > contracts.MaxConcurrencyRounds {
		return o, errors.New("并发测试轮数超出上限")
	}
	totalReq := 0
	for _, lv := range o.Levels {
		if lv < 1 || lv > contracts.MaxAdminConcurrency {
			return o, errors.New("并发阶梯数值无效")
		}
		totalReq += lv * o.Rounds
	}
	if (o.Plan.RunsConcurrency() && totalReq <= 0) || totalReq > contracts.MaxAdminTotalRequests {
		return o, errors.New("并发总请求数超出上限")
	}
	if o.Mode != "fixed" && o.Mode != "step" {
		if o.Plan.RunsConcurrency() && len(o.Levels) > 1 {
			o.Mode = "step"
		} else {
			o.Mode = "fixed"
		}
	}
	if o.MaxDuration <= 0 {
		o.MaxDuration = time.Duration(contracts.DefaultConcurrencyDuration) * time.Second
	}
	if o.MaxDuration > time.Duration(contracts.MaxConcurrencyDurationSec)*time.Second {
		o.MaxDuration = time.Duration(contracts.MaxConcurrencyDurationSec) * time.Second
	}
	return o, nil
}

func publicProxyHosts(ctx context.Context, proxies []map[string]any) (map[string]any, error) {
	hosts := map[string]any{}
	for _, proxy := range proxies {
		host, ok := proxy["server"].(string)
		if !ok || host == "" || proxy["dialer-proxy"] != nil || proxy["interface-name"] != nil {
			return nil, errors.New("probe_endpoint_invalid")
		}
		ips, err := publicnet.Resolve(ctx, host, nil)
		if err != nil {
			return nil, err
		}
		if net.ParseIP(host) == nil {
			addresses := make([]string, len(ips))
			for i, ip := range ips {
				addresses[i] = ip.String()
			}
			hosts[host] = addresses
		}
	}
	return hosts, nil
}

// RunConcurrency 启动单个临时内核进程，按阶梯或固定并发发起多路独立请求并汇总统计。
func RunConcurrency(ctx context.Context, o ConcurrencyOptions) (contracts.ConcurrencyProbeResult, error) {
	var err error
	o, err = normalizeConcurrencyOptions(o)
	if err != nil {
		return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
	}
	usePrebuilt := len(o.PrebuiltConfig) > 0 && o.PrebuiltSOCKS > 0
	xray := !usePrebuilt && o.Client.XHTTP != nil
	if !usePrebuilt {
		if err := o.Client.Validate(); err != nil {
			return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
		}
	}

	dir, err := os.MkdirTemp("", "weir-concurrency-")
	if err != nil {
		return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
	}
	defer os.RemoveAll(dir)

	socks := o.PrebuiltSOCKS
	var body []byte
	if usePrebuilt {
		body = o.PrebuiltConfig
	} else {
		socks, err = freePort("tcp")
		if err != nil {
			return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
		}
		cfg, err := buildClientConfig(o.Client, socks, o.KernelVersion)
		if err != nil {
			return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
		}
		setHosts := func(hosts map[string]any) {
			if xray {
				cfg["dns"] = map[string]any{"hosts": hosts}
			} else {
				cfg["hosts"] = hosts
			}
		}
		if o.PublicOnly {
			proxies := o.Client.Proxies
			if xray {
				proxies = []map[string]any{{"server": o.Client.XHTTP.Server, "port": o.Client.XHTTP.Port}}
			}
			var hosts map[string]any
			if o.Target != "" {
				hosts, err = PublicHosts(ctx, proxies, o.Target)
			} else {
				hosts, err = publicProxyHosts(ctx, proxies)
			}
			if err != nil {
				return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
			}
			setHosts(hosts)
			if xray {
				if ips, ok := hosts[o.Client.XHTTP.Server].([]string); ok && len(ips) > 0 {
					if err := setXrayOutboundAddress(cfg, ips[0]); err != nil {
						return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
					}
				}
			}
		} else if o.Target != "" {
			endpoint, err := url.Parse(o.Target)
			if err != nil || endpoint.Hostname() == "" {
				return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: "测试端点地址无效"}, errors.New("测试端点地址无效")
			}
			if net.ParseIP(endpoint.Hostname()) == nil {
				addresses, err := net.DefaultResolver.LookupHost(ctx, endpoint.Hostname())
				if err != nil {
					return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, fmt.Errorf("无法解析测试端点：%w", err)
				}
				setHosts(map[string]any{endpoint.Hostname(): addresses})
			}
		}
		body, err = json.Marshal(cfg)
		if err != nil {
			return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
		}
	}

	path := filepath.Join(dir, "client.json")
	if err = os.WriteFile(path, body, 0600); err != nil {
		return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
	}

	withDataDir := !xray && strings.ToLower(o.Engine) != "sing-box"
	runCtx, cancel := context.WithTimeout(ctx, o.MaxDuration+15*time.Second)
	defer cancel()

	checkCtx, stopCheck := context.WithTimeout(runCtx, 12*time.Second)
	logs := &tail{}
	checkCmd := exec.CommandContext(checkCtx, o.Binary, args(o.Check, path, withDataDir)...)
	checkCmd.Stdout, checkCmd.Stderr, checkCmd.Dir = logs, logs, dir
	err = checkCmd.Run()
	stopCheck()
	if err != nil {
		msg := fmt.Sprintf("测试客户端自检失败：%s", logs.String())
		return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: msg}, errors.New(msg)
	}

	logs = &tail{}
	cmd := exec.CommandContext(runCtx, o.Binary, args(o.Run, path, withDataDir)...)
	cmd.Stdout, cmd.Stderr, cmd.Dir = logs, logs, dir
	if err = cmd.Start(); err != nil {
		return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() { _ = cmd.Process.Kill(); <-done }()

	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(socks))
	ready := time.NewTimer(6 * time.Second)
	defer ready.Stop()
	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()
wait:
	for {
		c, err := (&net.Dialer{Timeout: 100 * time.Millisecond}).DialContext(runCtx, "tcp", addr)
		if err == nil {
			_ = c.Close()
			break wait
		}
		select {
		case <-runCtx.Done():
			return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: runCtx.Err().Error()}, runCtx.Err()
		case <-ready.C:
			msg := fmt.Sprintf("测试客户端没有就绪：%s", logs.String())
			return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: msg}, errors.New(msg)
		case err := <-done:
			done <- err
			msg := fmt.Sprintf("测试客户端退出：%v；%s", err, logs.String())
			return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: msg}, errors.New(msg)
		case <-tick.C:
		}
	}

	proxyURL := &url.URL{Scheme: "socks5", Host: addr}
	if o.ProxyUser != "" {
		proxyURL.User = url.UserPassword(o.ProxyUser, o.ProxyPass)
	}
	return runConcurrencyOverProxy(ctx, proxyURL, o, logs.String)
}

func runConcurrencyOverProxy(ctx context.Context, proxyURL *url.URL, o ConcurrencyOptions, logSnapshot func() string) (contracts.ConcurrencyProbeResult, error) {
	var err error
	o, err = normalizeConcurrencyOptions(o)
	if err != nil {
		return contracts.ConcurrencyProbeResult{Status: "unknown", Mode: o.Mode, PayloadBytes: o.PayloadBytes, Why: err.Error()}, err
	}
	runCtx, cancel := context.WithTimeout(ctx, o.MaxDuration)
	defer cancel()

	var to stagedTimeouts
	if o.Timeouts != nil {
		to = normalizeTimeouts(o.Timeouts.dial, o.Timeouts.tls, o.Timeouts.transfer)
	} else {
		to = normalizeTimeouts(0, 0, 0)
	}
	result := contracts.ConcurrencyProbeResult{
		Status:          "unknown",
		Mode:            o.Mode,
		PayloadBytes:    o.PayloadBytes,
		Stage:           o.Plan.Stage,
		ByteBudgetLimit: o.Plan.ByteBudget,
		At:              time.Now().UTC(),
		Stages:          make([]contracts.ConcurrencyStageResult, 0, len(o.Levels)),
	}

	allIPSeen := map[string]bool{}
	var allIPs []string
	var bestStable *int
	var bestP50 *int64
	var baselineP95 *int64
	anySuccess := false
	anyFailure := false

	if o.Plan.RunsConcurrency() {
		expectedSize := int64(len(ConcurrencyPingPayload))
		expectedPrefix := []byte(ConcurrencyPingPayload)

		transport := newStagedTransport(proxyURL, to)
		defer transport.CloseIdleConnections()
		hc := &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}

		for idx, level := range o.Levels {
			if runCtx.Err() != nil {
				result.StoppedEarly = true
				if errors.Is(ctx.Err(), context.Canceled) {
					result.StopReason = contracts.ConcurrencyStopCancelled
				} else {
					result.StopReason = contracts.ConcurrencyStopMaxDuration
				}
				break
			}

			stageStart := time.Now()
			outcomes := make([]stageRequestOutcome, 0, level*o.Rounds)
			for round := 0; round < o.Rounds; round++ {
				if runCtx.Err() != nil {
					break
				}
				roundOutcomes := make([]stageRequestOutcome, level)
				var wg sync.WaitGroup
				for i := 0; i < level; i++ {
					wg.Add(1)
					go func(slot int) {
						defer wg.Done()
						roundOutcomes[slot] = executeSingleConcurrencyRequest(runCtx, hc, to, o.Target, o.Token, o.Traceparent, expectedSize, expectedPrefix, logSnapshot)
					}(i)
				}
				wg.Wait()
				outcomes = append(outcomes, roundOutcomes...)
			}
			stageDurMS := max(1, time.Since(stageStart).Milliseconds())
			if len(outcomes) == 0 {
				result.StoppedEarly = true
				result.StopReason = contracts.ConcurrencyStopMaxDuration
				break
			}

			stage := summarizeStage(level, outcomes, stageDurMS, o.PayloadBytes)
			result.Stages = append(result.Stages, stage)

			for _, ip := range stage.ExitIPs {
				if !allIPSeen[ip] && len(allIPs) < contracts.MaxConcurrencyExitIPs {
					allIPSeen[ip] = true
					allIPs = append(allIPs, ip)
				}
			}
			if stage.Succeeded > 0 {
				anySuccess = true
			}
			if stage.Failed > 0 {
				anyFailure = true
			}
			if stage.SuccessRate != nil && *stage.SuccessRate >= 0.9 {
				if bestStable == nil || stage.Concurrency > *bestStable {
					v := stage.Concurrency
					bestStable = &v
				}
			}
			if stage.LatencyP50MS != nil {
				if bestP50 == nil || *stage.LatencyP50MS < *bestP50 {
					v := *stage.LatencyP50MS
					bestP50 = &v
				}
			}
			if o.Mode == "step" && baselineP95 == nil && stage.LatencyP95MS != nil && *stage.LatencyP95MS > 0 {
				v := *stage.LatencyP95MS
				baselineP95 = &v
			}
			if o.OnStageDone != nil {
				o.OnStageDone(stage, idx, len(o.Levels))
			}
			if runCtx.Err() != nil {
				result.StoppedEarly = true
				if errors.Is(ctx.Err(), context.Canceled) {
					result.StopReason = contracts.ConcurrencyStopCancelled
				} else {
					result.StopReason = contracts.ConcurrencyStopMaxDuration
				}
				break
			}
			if o.StopOnDegrade && idx < len(o.Levels)-1 {
				if stage.SuccessRate != nil && *stage.SuccessRate < ConcurrencyStopSuccessRateThreshold {
					result.StoppedEarly = true
					result.StopReason = contracts.ConcurrencyStopHighFailureRate
					break
				}
				if o.Mode == "step" && baselineP95 != nil && stage.LatencyP95MS != nil && latencyDegraded(*baselineP95, *stage.LatencyP95MS) {
					result.StoppedEarly = true
					result.StopReason = contracts.ConcurrencyStopLatencyDegraded
					break
				}
			}
		}

		if ctx.Err() != nil {
			result.Status = "unknown"
			result.Why = "并发压测已取消"
			return result, ctx.Err()
		}

		if len(allIPs) > 0 {
			result.ExitIPs = allIPs
			drift := len(allIPs) > 1
			result.IPDrift = &drift
		}
		if len(result.Stages) > 0 {
			if bestStable == nil {
				zero := 0
				bestStable = &zero
			}
			result.MaxStableConcurrency = bestStable
		}
		result.BestP50MS = bestP50
	}

	if o.Plan.RunsThroughput() {
		tp, budgetUsed := runThroughputStage(runCtx, proxyURL, to, o.Plan, o.cdnResolve, o.cdnHostAllowed)
		result.Throughput = &tp
		result.ByteBudgetUsed = budgetUsed
		result.ByteBudgetLimit = o.Plan.ByteBudget
		if ctx.Err() != nil {
			result.Status = "unknown"
			result.Why = "并发压测已取消"
			return result, ctx.Err()
		}
		if tp.Status == contracts.ThroughputStatusOK {
			result.PeakAggregateBps = tp.AggregateBps
		}
	}

	switch o.Plan.Stage {
	case contracts.ProbeStageConcurrency:
		switch {
		case len(result.Stages) == 0:
			result.Status = "unknown"
			result.Why = "未完成任何有效并发阶段"
		case !anySuccess:
			result.Status = "failed"
			result.Why = "所有并发请求均失败"
		case anyFailure || result.StoppedEarly:
			result.Status = "degraded"
		default:
			result.Status = "passed"
		}
	case contracts.ProbeStageThroughput:
		if result.Throughput != nil && result.Throughput.Status == contracts.ThroughputStatusOK {
			result.Status = "passed"
		} else {
			result.Status = "failed"
			if result.Throughput != nil && result.Throughput.Why != "" {
				result.Why = result.Throughput.Why
			} else {
				result.Why = "吞吐段探测失败"
			}
		}
	default: // both
		concOK := len(result.Stages) > 0 && anySuccess && !anyFailure && !result.StoppedEarly
		concFailed := len(result.Stages) == 0 || !anySuccess
		tpOK := result.Throughput != nil && result.Throughput.Status == contracts.ThroughputStatusOK
		switch {
		case concFailed && !tpOK:
			result.Status = "failed"
			if result.Throughput != nil && result.Throughput.Why != "" {
				result.Why = truncateUTF8Bytes("并发段与吞吐段均失败："+result.Throughput.Why, 512)
			} else {
				result.Why = "并发段与吞吐段均失败"
			}
		case concOK && tpOK:
			result.Status = "passed"
		default:
			result.Status = "degraded"
			if !tpOK && result.Throughput != nil && result.Throughput.Why != "" {
				result.Why = result.Throughput.Why
			} else if concFailed {
				result.Why = "所有并发请求均失败"
			}
		}
	}
	return result, nil
}

func executeSingleConcurrencyRequest(
	ctx context.Context,
	hc *http.Client,
	to stagedTimeouts,
	target, token, traceparent string,
	expectedSize int64,
	expectedPrefix []byte,
	logSnapshot func() string,
) stageRequestOutcome {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return stageRequestOutcome{errKey: "unknown"}
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if traceparent != "" {
		req.Header.Set("traceparent", traceparent)
	}

	reqCtx, cancelReq := context.WithTimeout(ctx, to.dial+to.tls+to.transfer)
	defer cancelReq()

	start := time.Now()
	resp, err := hc.Do(req.Clone(reqCtx))
	if err != nil {
		return stageRequestOutcome{errKey: classifyConcurrencyErr(ctx, reqCtx, err, logSnapshot)}
	}
	defer resp.Body.Close()

	ip := strings.TrimSpace(resp.Header.Get(ConcurrencyHeaderIP))
	if net.ParseIP(ip) == nil {
		ip = ""
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return stageRequestOutcome{errKey: "http", exitIP: ip}
	}

	// 流式校验读取字节数与前缀摘要，避免高并发场景按请求分配大缓冲区。
	prefixLen := len(expectedPrefix)
	prefixBuf := make([]byte, prefixLen)
	nPrefix, prefixErr := io.ReadFull(resp.Body, prefixBuf)
	if prefixErr != nil && !errors.Is(prefixErr, io.EOF) && !errors.Is(prefixErr, io.ErrUnexpectedEOF) {
		return stageRequestOutcome{errKey: classifyConcurrencyErr(ctx, reqCtx, prefixErr, logSnapshot), exitIP: ip}
	}
	if nPrefix != prefixLen || !bytes.Equal(prefixBuf, expectedPrefix) {
		return stageRequestOutcome{errKey: "verify", exitIP: ip}
	}
	copied, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, expectedSize-int64(nPrefix)+1))
	if copyErr != nil {
		return stageRequestOutcome{errKey: classifyConcurrencyErr(ctx, reqCtx, copyErr, logSnapshot), exitIP: ip}
	}
	totalRead := int64(nPrefix) + copied
	if totalRead != expectedSize {
		return stageRequestOutcome{errKey: "verify", exitIP: ip}
	}
	lat := max(1, time.Since(start).Milliseconds())
	return stageRequestOutcome{
		ok:        true,
		latencyMS: lat,
		bytes:     totalRead,
		exitIP:    ip,
	}
}

func classifyConcurrencyErr(parentCtx, reqCtx context.Context, err error, logSnapshot func() string) string {
	if errors.Is(parentCtx.Err(), context.Canceled) {
		return "cancelled"
	}
	if errors.Is(reqCtx.Err(), context.DeadlineExceeded) || errors.Is(parentCtx.Err(), context.DeadlineExceeded) {
		return "timeout"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "timeout") {
		return "timeout"
	}
	f := ClassifyFailure("", err, snapshotLog(logSnapshot))
	if contracts.ValidConcurrencyErrorKey(f.Stage) {
		return f.Stage
	}
	return "unknown"
}

func summarizeStage(level int, outcomes []stageRequestOutcome, durationMS int64, payloadBytes int) contracts.ConcurrencyStageResult {
	stage := contracts.ConcurrencyStageResult{
		Concurrency: level,
		Requests:    len(outcomes),
		DurationMS:  durationMS,
	}
	if len(outcomes) == 0 {
		return stage
	}
	latencies := make([]int64, 0, len(outcomes))
	perConnBpsList := make([]float64, 0, len(outcomes))
	breakdown := map[string]int{}
	ipSeen := map[string]bool{}
	var ips []string
	var totalBytes int64

	for _, out := range outcomes {
		if out.exitIP != "" && !ipSeen[out.exitIP] && len(ips) < contracts.MaxConcurrencyExitIPs {
			ipSeen[out.exitIP] = true
			ips = append(ips, out.exitIP)
		}
		if out.ok {
			stage.Succeeded++
			latencies = append(latencies, out.latencyMS)
			totalBytes += out.bytes
			if payloadBytes > 0 && out.bytes > 0 && out.latencyMS > 0 {
				perConnBpsList = append(perConnBpsList, float64(out.bytes)*1000.0/float64(out.latencyMS))
			}
		} else {
			stage.Failed++
			key := out.errKey
			if !contracts.ValidConcurrencyErrorKey(key) {
				key = "unknown"
			}
			breakdown[key]++
		}
	}
	stage.TotalBytes = totalBytes
	rate := float64(stage.Succeeded) / float64(stage.Requests)
	stage.SuccessRate = &rate
	if len(breakdown) > 0 {
		stage.ErrorBreakdown = breakdown
	}
	if len(ips) > 0 {
		stage.ExitIPs = ips
	}
	if len(latencies) > 0 {
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p50 := percentileNearest(latencies, 0.50)
		p95 := percentileNearest(latencies, 0.95)
		mx := latencies[len(latencies)-1]
		stage.LatencyP50MS = &p50
		stage.LatencyP95MS = &p95
		stage.LatencyMaxMS = &mx
	}
	if payloadBytes > 0 && totalBytes > 0 && durationMS > 0 {
		agg := float64(totalBytes) * 1000.0 / float64(durationMS)
		stage.AggregateBps = &agg
	}
	if len(perConnBpsList) > 0 {
		sum := 0.0
		for _, v := range perConnBpsList {
			sum += v
		}
		avg := sum / float64(len(perConnBpsList))
		stage.PerConnBps = &avg
	}
	return stage
}

func percentileNearest(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(p*float64(len(sorted))+0.999999) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

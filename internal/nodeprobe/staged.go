package nodeprobe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/proxy"
)

const (
	DefaultDialTimeout     = 8 * time.Second
	DefaultTLSTimeout      = 8 * time.Second
	DefaultTransferTimeout = 10 * time.Second
	MaxBatchConcurrency    = 4
)

// Failure 描述节点探测过程中分阶段的结构化失败原因。
type Failure struct {
	Stage   string `json:"stage"`
	Summary string `json:"summary"`
	RawLog  string `json:"raw_log,omitempty"`
}

func (f Failure) Error() string {
	if f.Summary != "" {
		return f.Summary
	}
	if f.Stage != "" {
		return f.Stage
	}
	return "probe_failed"
}

// ProbeBps 计算给定传输字节数与耗时（毫秒）对应的吞吐率（字节/秒）；任意非正值返回 nil。
func ProbeBps(bytes, latencyMS int64) *float64 {
	if bytes <= 0 || latencyMS <= 0 {
		return nil
	}
	bps := float64(bytes) * 1000.0 / float64(latencyMS)
	return &bps
}

type stagedTimeouts struct {
	dial     time.Duration
	tls      time.Duration
	transfer time.Duration
}

func normalizeTimeouts(dial, tlsDur, transfer time.Duration) stagedTimeouts {
	if dial <= 0 {
		dial = DefaultDialTimeout
	}
	if tlsDur <= 0 {
		tlsDur = DefaultTLSTimeout
	}
	if transfer <= 0 {
		transfer = DefaultTransferTimeout
	}
	return stagedTimeouts{dial: dial, tls: tlsDur, transfer: transfer}
}

func newStagedTransport(proxyURL *url.URL, t stagedTimeouts) *http.Transport {
	return newProbeTransport(proxyURL, t, false, 0)
}

func newProbeTransport(proxyURL *url.URL, t stagedTimeouts, keepAlive bool, maxConns int) *http.Transport {
	t = normalizeTimeouts(t.dial, t.tls, t.transfer)
	baseDialer := &net.Dialer{Timeout: t.dial}
	tr := &http.Transport{
		DialContext:           baseDialer.DialContext,
		TLSHandshakeTimeout:   t.tls,
		ResponseHeaderTimeout: t.transfer,
		DisableKeepAlives:     !keepAlive,
	}
	if keepAlive && maxConns > 0 {
		tr.MaxConnsPerHost = maxConns
		tr.MaxIdleConnsPerHost = maxConns
	}
	if proxyURL == nil {
		return tr
	}
	scheme := strings.ToLower(proxyURL.Scheme)
	if scheme == "socks5" || scheme == "socks5h" {
		var auth *proxy.Auth
		if proxyURL.User != nil {
			pwd, _ := proxyURL.User.Password()
			auth = &proxy.Auth{User: proxyURL.User.Username(), Password: pwd}
		}
		dialer, err := proxy.SOCKS5("tcp", proxyURL.Host, auth, baseDialer)
		if err == nil {
			tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				dctx, cancel := context.WithTimeout(ctx, t.dial)
				defer cancel()
				if cd, ok := dialer.(proxy.ContextDialer); ok {
					return cd.DialContext(dctx, network, addr)
				}
				return dialer.Dial(network, addr)
			}
			return tr
		}
	}
	tr.Proxy = http.ProxyURL(proxyURL)
	return tr
}

func isRetryableReset(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, net.ErrClosed) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection reset by peer") || strings.Contains(s, "wsarecv: an existing connection was forcibly closed")
}

// ClassifyFailure 根据当前探测阶段、错误与内核日志构造结构化失败信息。
// 经本机测试代理访问时，本地建连成功（ConnectDone）只说明测试内核接受了连接，不代表远端节点已连上：
// 内核远端拨号超时或被拒后会直接断流，客户端此时多半正处在 TLS 阶段并只看到 EOF / 重置。
// 因此只要内核日志里有远端拨号失败、且客户端错误不是证书或 TLS 告警这类真握手错误，就按拨号阶段报告。
func ClassifyFailure(stage string, err error, rawLog string) Failure {
	rawLog = strings.TrimSpace(rawLog)
	if len(rawLog) > 2048 {
		rawLog = rawLog[len(rawLog)-2048:]
	}
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	if detail, timeout := remoteDialFailure(rawLog); detail != "" && !genuineTLSError(errMsg) {
		prefix := "连接节点失败"
		if timeout {
			prefix = "连接节点超时"
		}
		return Failure{Stage: "dial", Summary: prefix + "：" + detail, RawLog: rawLog}
	}
	lower := strings.ToLower(errMsg + "\n" + rawLog)

	detected := stage
	switch {
	case detected == "tls" || strings.Contains(lower, "tls") || strings.Contains(lower, "x509") || strings.Contains(lower, "handshake") || strings.Contains(lower, "certificate"):
		detected = "tls"
	case detected == "dial":
		detected = "dial"
	case strings.Contains(lower, "connection refused") || strings.Contains(lower, "network is unreachable") || strings.Contains(lower, "no route to host") || strings.Contains(lower, "dial tcp") || strings.Contains(lower, "dial udp") || strings.Contains(lower, "socks"):
		detected = "dial"
	case detected == "":
		detected = "transfer"
	}

	var prefix string
	switch detected {
	case "dial":
		prefix = "连接节点失败"
	case "tls":
		prefix = "TLS 握手失败"
	case "transfer":
		prefix = "传输阶段失败"
	case "http":
		prefix = "测试端点响应异常"
	case "verify":
		prefix = "响应校验失败"
	default:
		detected = "unknown"
		prefix = "经代理请求失败"
	}
	summary := prefix
	if errMsg != "" {
		summary += "：" + errMsg
	}
	return Failure{
		Stage:   detected,
		Summary: summary,
		RawLog:  rawLog,
	}
}

type stagedResult struct {
	statusCode int
	body       []byte
	latencyMS  int64
}

var (
	remoteDialMarkers    = []string{"dial ", "dial:", "connect error", "failed to dial", "failed to open connection", "dialing"}
	remoteTimeoutMarkers = []string{"context deadline exceeded", "i/o timeout", "timed out", "timeout"}
	remoteRefusedMarkers = []string{"connection refused", "no route to host", "network is unreachable", "host is unreachable"}
)

// remoteDialFailure 从内核日志末尾往前找最近一条远端拨号失败，返回其原因与是否为超时。
func remoteDialFailure(rawLog string) (string, bool) {
	lines := strings.Split(rawLog, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		lower := strings.ToLower(lines[i])
		if !containsAny(lower, remoteDialMarkers...) {
			continue
		}
		timeout := containsAny(lower, remoteTimeoutMarkers...)
		if !timeout && !containsAny(lower, remoteRefusedMarkers...) {
			continue
		}
		if detail := logLineDetail(lines[i]); detail != "" {
			return detail, timeout
		}
	}
	return "", false
}

// genuineTLSError 判断客户端错误本身是否携带证书或 TLS 告警，这类错误说明握手确实到达了对端。
func genuineTLSError(errMsg string) bool {
	return containsAny(strings.ToLower(errMsg), "x509", "certificate", "tls: ", "remote error")
}

func doStagedRequest(ctx context.Context, client *http.Client, req *http.Request, transferTimeout time.Duration, maxBody int64, onRetry func(), logSnapshot func() string) (stagedResult, *Failure, error) {
	if transferTimeout <= 0 {
		transferTimeout = DefaultTransferTimeout
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			f := ClassifyFailure("dial", err, snapshotLog(logSnapshot))
			return stagedResult{}, &f, err
		}

		var stageVal atomic.Value
		stageVal.Store("dial")
		trace := &httptrace.ClientTrace{
			ConnectStart: func(string, string) { stageVal.Store("dial") },
			ConnectDone: func(_, _ string, err error) {
				if err == nil {
					stageVal.Store("transfer")
				}
			},
			TLSHandshakeStart: func() { stageVal.Store("tls") },
			TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
				if err == nil {
					stageVal.Store("transfer")
				}
			},
			WroteHeaders:         func() { stageVal.Store("transfer") },
			GotFirstResponseByte: func() { stageVal.Store("transfer") },
		}

		attemptCtx, cancelAttempt := context.WithCancel(httptrace.WithClientTrace(ctx, trace))
		cloned := req.Clone(attemptCtx)
		start := time.Now()
		resp, err := client.Do(cloned)
		if err != nil {
			cancelAttempt()
			if ctx.Err() != nil {
				f := ClassifyFailure(stageVal.Load().(string), ctx.Err(), snapshotLog(logSnapshot))
				return stagedResult{}, &f, ctx.Err()
			}
			if attempt == 0 && isRetryableReset(err) {
				if onRetry != nil {
					onRetry()
				}
				if sleepErr := sleepBrief(ctx, 50*time.Millisecond); sleepErr != nil {
					f := ClassifyFailure(stageVal.Load().(string), sleepErr, snapshotLog(logSnapshot))
					return stagedResult{}, &f, sleepErr
				}
				continue
			}
			stage := stageVal.Load().(string)
			var netErr net.Error
			if stage == "dial" && errors.As(err, &netErr) && netErr.Timeout() {
				stage = "dial"
			}
			f := ClassifyFailure(stage, err, snapshotLog(logSnapshot))
			return stagedResult{}, &f, f
		}

		// 读响应体阶段受独立 transferTimeout 约束，避免挂死在半开流上。
		timer := time.AfterFunc(transferTimeout, cancelAttempt)
		var body []byte
		var readErr error
		if maxBody > 0 {
			body, readErr = io.ReadAll(io.LimitReader(resp.Body, maxBody))
		} else {
			_, readErr = io.Copy(io.Discard, io.LimitReader(resp.Body, 1025))
		}
		timer.Stop()
		_ = resp.Body.Close()
		cancelAttempt()

		latency := max(1, time.Since(start).Milliseconds())
		if readErr != nil {
			if ctx.Err() != nil {
				f := ClassifyFailure("transfer", ctx.Err(), snapshotLog(logSnapshot))
				return stagedResult{}, &f, ctx.Err()
			}
			if attempt == 0 && isRetryableReset(readErr) {
				if onRetry != nil {
					onRetry()
				}
				if sleepErr := sleepBrief(ctx, 50*time.Millisecond); sleepErr != nil {
					f := ClassifyFailure("transfer", sleepErr, snapshotLog(logSnapshot))
					return stagedResult{}, &f, sleepErr
				}
				continue
			}
			if errors.Is(attemptCtx.Err(), context.Canceled) && ctx.Err() == nil {
				readErr = fmt.Errorf("传输超时（超过 %s）", transferTimeout)
			}
			f := ClassifyFailure("transfer", readErr, snapshotLog(logSnapshot))
			return stagedResult{}, &f, f
		}
		return stagedResult{statusCode: resp.StatusCode, body: body, latencyMS: latency}, nil, nil
	}
	f := ClassifyFailure("unknown", errors.New("probe attempts exhausted"), snapshotLog(logSnapshot))
	return stagedResult{}, &f, f
}

func snapshotLog(fn func() string) string {
	if fn == nil {
		return ""
	}
	return fn()
}

func sleepBrief(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

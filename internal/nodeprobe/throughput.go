package nodeprobe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/shusfun/weir/packages/contracts"
)

const throughputChunkBytes = 32 << 10

type throughputConnOutcome struct {
	bytes int64
	err   error
}

// runThroughputStage 按 plan.CDNTargets 顺序执行多连接 keep-alive 下载吞吐探测。
// 所有连接与靶点回退共享同一个硬字节预算计数器，保证返回的使用量绝不超过 plan.ByteBudget。
func runThroughputStage(
	ctx context.Context,
	proxyURL *url.URL,
	to stagedTimeouts,
	plan contracts.ProbeStagePlan,
	resolveFn func(key string, bytes int) (string, string, string, bool),
	hostAllowedFn func(host string) bool,
) (contracts.ThroughputStageResult, int64) {
	conns := plan.ThroughputConns
	if conns < 1 {
		return contracts.ThroughputStageResult{
			Status: contracts.ThroughputStatusFailed,
			Why:    "吞吐段连接数无效",
		}, 0
	}
	resolve := resolveFn
	if resolve == nil {
		resolve = contracts.ResolveProbeCDNTarget
	}
	hostAllowed := hostAllowedFn
	if hostAllowed == nil {
		hostAllowed = contracts.AllowedProbeCDNHost
	}

	transport := newProbeTransport(proxyURL, to, true, conns)
	defer transport.CloseIdleConnections()

	var budgetUsed atomic.Int64
	var truncated atomic.Bool
	reserveBytes := func(want int64) (int64, bool) {
		if want <= 0 {
			return 0, false
		}
		for {
			used := budgetUsed.Load()
			remain := plan.ByteBudget - used
			if remain <= 0 {
				return 0, true
			}
			grant := want
			hitLimit := false
			if grant > remain {
				grant = remain
				hitLimit = true
			}
			if budgetUsed.CompareAndSwap(used, used+grant) {
				return grant, hitLimit
			}
		}
	}

	var reasons []string
	for _, key := range plan.CDNTargets {
		if ctx.Err() != nil {
			reasons = append(reasons, fmt.Sprintf("%s: %s", key, ctx.Err().Error()))
			break
		}
		if budgetUsed.Load() >= plan.ByteBudget {
			truncated.Store(true)
			reasons = append(reasons, fmt.Sprintf("%s: 已达字节预算上限", key))
			break
		}

		rawURL, rangeHeader, host, ok := resolve(key, plan.ThroughputBytes)
		if !ok {
			reasons = append(reasons, fmt.Sprintf("靶点解析失败：%s", key))
			continue
		}
		parsedURL, err := url.Parse(rawURL)
		if err != nil || parsedURL.Hostname() == "" || (parsedURL.Scheme != "https" && parsedURL.Scheme != "http") {
			reasons = append(reasons, fmt.Sprintf("靶点地址无效：%s", key))
			continue
		}
		// 执行端双拦：发请求前再核一次白名单主机名，防止任何非白名单地址被拨号。
		if !hostAllowed(host) || !hostAllowed(parsedURL.Hostname()) {
			reasons = append(reasons, fmt.Sprintf("靶点不在白名单：%s", host))
			continue
		}

		initialHost := parsedURL.Host
		hc := &http.Client{
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if !strings.EqualFold(req.URL.Host, initialHost) {
					return errors.New("吞吐段拒绝跨主机或跨端口跳转")
				}
				if !hostAllowed(req.URL.Hostname()) {
					return errors.New("跳转目标主机不在白名单")
				}
				if len(via) >= 3 {
					return errors.New("跳转次数过多")
				}
				return nil
			},
		}

		attemptCtx, cancelAttempt := context.WithCancel(ctx)
		outcomes := make([]throughputConnOutcome, conns)
		targetBytes := int64(plan.ThroughputBytes)

		start := time.Now()
		var wg sync.WaitGroup
		for i := 0; i < conns; i++ {
			wg.Add(1)
			go func(slot int) {
				defer wg.Done()
				outcomes[slot] = downloadThroughputConn(
					attemptCtx,
					ctx,
					hc,
					rawURL,
					rangeHeader,
					targetBytes,
					reserveBytes,
					func(delta int64) { budgetUsed.Add(delta) },
					&truncated,
					cancelAttempt,
				)
			}(i)
		}
		wg.Wait()
		cancelAttempt()
		durMS := max(1, time.Since(start).Milliseconds())

		var totalBytes int64
		successConns := 0
		var firstErr error
		for _, out := range outcomes {
			if out.bytes > 0 {
				totalBytes += out.bytes
				successConns++
			}
			if out.err != nil && firstErr == nil {
				firstErr = out.err
			}
		}

		if totalBytes > 0 && successConns > 0 {
			agg := ProbeBps(totalBytes, durMS)
			var perConn *float64
			if agg != nil {
				v := *agg / float64(successConns)
				perConn = &v
			}
			return contracts.ThroughputStageResult{
				Status:       contracts.ThroughputStatusOK,
				CDN:          key,
				Connections:  conns,
				TotalBytes:   totalBytes,
				DurationMS:   durMS,
				AggregateBps: agg,
				PerConnBps:   perConn,
				Truncated:    truncated.Load(),
			}, budgetUsed.Load()
		}

		if firstErr != nil {
			reasons = append(reasons, fmt.Sprintf("%s: %s", key, firstErr.Error()))
		} else {
			reasons = append(reasons, fmt.Sprintf("%s: 未收到有效响应字节", key))
		}
	}

	why := strings.Join(reasons, "；")
	if why == "" {
		why = "吞吐段探测失败"
	}
	return contracts.ThroughputStageResult{
		Status:      contracts.ThroughputStatusFailed,
		Connections: conns,
		Truncated:   truncated.Load(),
		Why:         truncateUTF8Bytes(why, 512),
	}, budgetUsed.Load()
}

func downloadThroughputConn(
	attemptCtx context.Context,
	parentCtx context.Context,
	hc *http.Client,
	rawURL string,
	rangeHeader string,
	targetBytes int64,
	reserveBytes func(want int64) (int64, bool),
	adjustBudget func(delta int64),
	truncated *atomic.Bool,
	cancelAttempt context.CancelFunc,
) throughputConnOutcome {
	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return throughputConnOutcome{err: err}
	}
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}

	resp, err := hc.Do(req)
	if err != nil {
		if truncated.Load() && errors.Is(attemptCtx.Err(), context.Canceled) && parentCtx.Err() == nil {
			return throughputConnOutcome{}
		}
		return throughputConnOutcome{err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return throughputConnOutcome{err: fmt.Errorf("HTTP %d", resp.StatusCode)}
	}

	limited := io.LimitReader(resp.Body, targetBytes)
	buf := make([]byte, throughputChunkBytes)
	var readTotal int64

	for readTotal < targetBytes {
		want := targetBytes - readTotal
		if want > int64(len(buf)) {
			want = int64(len(buf))
		}
		grant, exhausted := reserveBytes(want)
		if grant == 0 {
			if exhausted {
				truncated.Store(true)
				cancelAttempt()
			}
			break
		}

		n, readErr := limited.Read(buf[:grant])
		if int64(n) < grant {
			adjustBudget(-(grant - int64(n)))
		}
		if n > 0 {
			readTotal += int64(n)
		}
		if exhausted && int64(n) == grant {
			truncated.Store(true)
			cancelAttempt()
			break
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if truncated.Load() && errors.Is(attemptCtx.Err(), context.Canceled) && parentCtx.Err() == nil {
				break
			}
			return throughputConnOutcome{bytes: readTotal, err: readErr}
		}
	}

	return throughputConnOutcome{bytes: readTotal}
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

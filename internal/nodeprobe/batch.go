package nodeprobe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

type BatchOptions struct {
	Binary, Target  string
	Run, Check      []string
	Proxies         []map[string]any
	PublicOnly      bool
	Concurrency     int
	DialTimeout     time.Duration
	TLSTimeout      time.Duration
	TransferTimeout time.Duration
}

func clampConcurrency(c int) int {
	if c <= 0 || c > MaxBatchConcurrency {
		return MaxBatchConcurrency
	}
	return c
}

// Batch 一轮共用一个临时 mihomo；每条线路由内核完成协议握手并请求指定地址。
func Batch(ctx context.Context, o BatchOptions) (map[string]Check, error) {
	results := map[string]Check{}
	if len(o.Proxies) == 0 {
		return results, nil
	}
	dir, err := os.MkdirTemp("", "weir-reach-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	port, err := freePort("tcp")
	if err != nil {
		return nil, err
	}
	var secretBytes [24]byte
	if _, err = rand.Read(secretBytes[:]); err != nil {
		return nil, err
	}
	secret := hex.EncodeToString(secretBytes[:])
	address := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
	slots := min(len(o.Proxies), clampConcurrency(o.Concurrency))
	usedPorts := map[int]bool{port: true}
	slotPorts := make([]int, slots)
	for i := 0; i < slots; i++ {
		for {
			p, err := freePort("tcp")
			if err != nil {
				return nil, err
			}
			if !usedPorts[p] {
				usedPorts[p] = true
				slotPorts[i] = p
				break
			}
		}
	}
	names := make([]string, 0, len(o.Proxies))
	for _, proxy := range o.Proxies {
		name, _ := proxy["name"].(string)
		if name == "" || strings.HasPrefix(name, "weir-probe-selection") {
			return nil, fmt.Errorf("probe_name_invalid")
		}
		names = append(names, name)
	}
	listeners := make([]map[string]any, slots)
	groups := make([]any, slots)
	for i := 0; i < slots; i++ {
		groupName := fmt.Sprintf("weir-probe-selection-%d", i)
		listeners[i] = map[string]any{
			"name":   fmt.Sprintf("weir-probe-in-%d", i),
			"type":   "socks",
			"listen": "127.0.0.1",
			"port":   slotPorts[i],
			"proxy":  groupName,
		}
		groups[i] = map[string]any{
			"name":    groupName,
			"type":    "select",
			"proxies": names,
		}
	}
	cfg := map[string]any{
		"allow-lan":           false,
		"bind-address":        "127.0.0.1",
		"external-controller": address,
		"secret":              secret,
		"log-level":           "debug",
		"mode":                "rule",
		"listeners":           listeners,
		"proxies":             o.Proxies,
		"proxy-groups":        groups,
		"rules":               []string{"MATCH,weir-probe-selection-0"},
	}
	if o.PublicOnly {
		hosts, err := PublicHosts(ctx, o.Proxies, o.Target)
		if err != nil {
			return nil, err
		}
		cfg["hosts"] = hosts
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "client.json")
	if err = os.WriteFile(path, body, 0600); err != nil {
		return nil, err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	logs := &tail{}
	check := exec.CommandContext(checkCtx, o.Binary, args(o.Check, path)...)
	check.Stdout, check.Stderr, check.Dir = logs, logs, dir
	if err = check.Run(); err != nil {
		return nil, fmt.Errorf("mihomo 配置检查失败：%s", logs.String())
	}
	cmd := exec.CommandContext(ctx, o.Binary, args(o.Run, path)...)
	cmd.Stdout, cmd.Stderr, cmd.Dir = logs, logs, dir
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() { _ = cmd.Process.Kill(); <-done }()
	ready := time.NewTimer(5 * time.Second)
	defer ready.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
wait:
	for {
		conn, err := (&net.Dialer{Timeout: 100 * time.Millisecond}).DialContext(ctx, "tcp", address)
		if err == nil {
			_ = conn.Close()
			break wait
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ready.C:
			return nil, fmt.Errorf("mihomo 未就绪：%s", logs.String())
		case err := <-done:
			done <- err
			return nil, fmt.Errorf("mihomo 已退出：%v；%s", err, logs.String())
		case <-tick.C:
		}
	}
	hc := &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: slots + 2}}
	defer hc.CloseIdleConnections()
	return mixedBatch(ctx, o, results, address, secret, slotPorts, hc, logs)
}

func latestLogDetail(before, after string) string {
	delta := after
	if strings.HasPrefix(after, before) {
		delta = after[len(before):]
	}
	lines := strings.Split(strings.TrimSpace(delta), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error:") || strings.Contains(lower, "level=warning") || strings.Contains(lower, "level=error") || strings.Contains(lower, "err=") || strings.Contains(lower, "timeout") || strings.Contains(lower, "x509") || strings.Contains(lower, "handshake") {
			return logLineDetail(line)
		}
	}
	return ""
}

// logLineDetail 从一行内核日志里取出原因：去掉 msg= 前缀与「error:」之前的路由描述，最长 200 字节。
func logLineDetail(line string) string {
	line = strings.TrimSpace(line)
	if idx := strings.Index(line, "msg="); idx >= 0 {
		line = strings.Trim(strings.TrimSpace(line[idx+4:]), `"`)
	}
	if idx := strings.Index(strings.ToLower(line), "error:"); idx >= 0 {
		if trimmed := strings.TrimSpace(line[idx+6:]); trimmed != "" {
			line = trimmed
		}
	}
	if len(line) > 200 {
		line = line[:200]
	}
	return line
}

func runBoundedBatch(ctx context.Context, names []string, concurrency int, probe func(ctx context.Context, slot int, name string) (Check, error)) (map[string]Check, error) {
	results := make(map[string]Check, len(names))
	if len(names) == 0 {
		return results, nil
	}
	slots := min(len(names), clampConcurrency(concurrency))
	slotCh := make(chan int, slots)
	for i := 0; i < slots; i++ {
		slotCh <- i
	}
	var mu sync.Mutex
	eg, gctx := errgroup.WithContext(ctx)
	eg.SetLimit(slots)
	for _, name := range names {
		name := name
		eg.Go(func() error {
			if err := gctx.Err(); err != nil {
				return err
			}
			var slot int
			select {
			case slot = <-slotCh:
			case <-gctx.Done():
				return gctx.Err()
			}
			defer func() { slotCh <- slot }()
			check, err := probe(gctx, slot, name)
			if err != nil {
				return err
			}
			mu.Lock()
			results[name] = check
			mu.Unlock()
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return results, err
	}
	return results, nil
}

func mixedBatch(ctx context.Context, o BatchOptions, results map[string]Check, controller, secret string, slotPorts []int, hc *http.Client, logs *tail) (map[string]Check, error) {
	timeouts := normalizeTimeouts(o.DialTimeout, o.TLSTimeout, o.TransferTimeout)
	probeClients := make([]*http.Client, len(slotPorts))
	transports := make([]*http.Transport, len(slotPorts))
	for i, p := range slotPorts {
		proxyURL, _ := url.Parse(fmt.Sprintf("socks5://127.0.0.1:%d", p))
		tr := newStagedTransport(proxyURL, timeouts)
		transports[i] = tr
		probeClients[i] = &http.Client{
			Transport:     tr,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	defer func() {
		for _, tr := range transports {
			tr.CloseIdleConnections()
		}
	}()

	names := make([]string, 0, len(o.Proxies))
	for _, node := range o.Proxies {
		name, _ := node["name"].(string)
		names = append(names, name)
	}

	out, err := runBoundedBatch(ctx, names, len(slotPorts), func(gctx context.Context, slot int, name string) (Check, error) {
		body, _ := json.Marshal(map[string]string{"name": name})
		groupName := fmt.Sprintf("weir-probe-selection-%d", slot)
		req, err := http.NewRequestWithContext(gctx, http.MethodPut, "http://"+controller+"/proxies/"+groupName, bytes.NewReader(body))
		if err != nil {
			return Check{}, err
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			return Check{}, fmt.Errorf("probe_selection_failed")
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			return Check{}, fmt.Errorf("probe_selection_failed")
		}
		beforeLogs := logs.String()
		request, err := http.NewRequestWithContext(gctx, http.MethodGet, o.Target, nil)
		if err != nil {
			return Check{}, err
		}
		res, failure, reqErr := doStagedRequest(gctx, probeClients[slot], request, timeouts.transfer, 0, nil, func() string {
			return latestLogDetail(beforeLogs, logs.String())
		})
		check := Check{Status: "failed"}
		if reqErr != nil {
			reason := reqErr.Error()
			if detail := latestLogDetail(beforeLogs, logs.String()); detail != "" {
				reason = detail
			} else if failure != nil && failure.Summary != "" {
				reason = failure.Summary
			}
			check.Why = Diagnostic(reason)
			return check, nil
		}
		if res.statusCode == http.StatusNoContent || res.statusCode == http.StatusOK {
			check.Status = "passed"
			check.LatencyMS = res.latencyMS
		} else {
			check.Why = fmt.Sprintf("测试端点返回 HTTP %d", res.statusCode)
		}
		return check, nil
	})
	for k, v := range out {
		results[k] = v
	}
	return results, err
}

// 只分类内核实际报告的阶段；超时不推断防火墙或云安全组。
func Diagnostic(reason string) string {
	s := strings.ToLower(reason)
	stage := "经代理请求失败"
	switch {
	case strings.Contains(s, "handshake"), strings.Contains(s, "x509"), strings.Contains(s, "authentication"), strings.Contains(s, "certificate"):
		stage = "协议握手失败"
	case strings.Contains(s, "connection refused"), strings.Contains(s, "network is unreachable"), strings.Contains(s, "no route to host"), strings.Contains(s, "dial tcp"), strings.Contains(s, "dial udp"):
		stage = "连接节点失败"
	case strings.Contains(s, "timeout"), strings.Contains(s, "deadline"):
		stage = "请求超时"
	}
	return stage + "：" + reason
}

package nodeprobe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type BatchOptions struct {
	Binary, Target string
	Run, Check     []string
	Proxies        []map[string]any
	PublicOnly     bool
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
	cfg := map[string]any{"allow-lan": false, "bind-address": "127.0.0.1", "external-controller": address, "secret": secret,
		"log-level": "warning", "mode": "rule", "proxies": o.Proxies, "rules": []string{"MATCH,REJECT"}}
	if o.PublicOnly {
		hosts, err := PublicHosts(ctx, o.Proxies, o.Target)
		if err != nil { return nil, err }
		cfg["hosts"] = hosts
		mixed, err := freePort("tcp")
		if err != nil {return nil,err}
		for mixed==port {mixed,err=freePort("tcp");if err!=nil{return nil,err}}
		cfg["mixed-port"] = mixed
		names:=make([]string,0,len(o.Proxies))
		for _,proxy:=range o.Proxies { name,_:=proxy["name"].(string);if name=="" || name=="weir-probe-selection" {return nil,fmt.Errorf("probe_name_invalid")}; names=append(names,name) }
		cfg["proxy-groups"]=[]any{map[string]any{"name":"weir-probe-selection","type":"select","proxies":names}}
		cfg["rules"]=[]string{"MATCH,weir-probe-selection"}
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
	hc := &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{Proxy: nil}}
	defer hc.CloseIdleConnections()
	if o.PublicOnly {
		return publicBatch(ctx,o,results,address,secret,cfg["mixed-port"].(int),hc)
	}
	for _, proxy := range o.Proxies {
		name, _ := proxy["name"].(string)
		beforeLogs := logs.String()
		query := url.Values{"url": {o.Target}, "timeout": {"8000"}}
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+address+"/proxies/"+url.PathEscape(name)+"/delay?"+query.Encode(), nil)
		if err != nil {
			return results, err
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := hc.Do(req)
		if err != nil {
			results[name] = Check{Status: "failed", Why: Diagnostic(err.Error())}
			continue
		}
		b, readErr := io.ReadAll(io.LimitReader(resp.Body, 8192))
		_ = resp.Body.Close()
		var result struct {
			Delay   *int64 `json:"delay"`
			Message string `json:"message"`
		}
		if readErr != nil || json.Unmarshal(b, &result) != nil {
			results[name] = Check{Status: "unknown", Why: "无法读取 mihomo 延迟结果"}
			continue
		}
		if resp.StatusCode == 200 && result.Delay != nil {
			results[name] = Check{Status: "passed", LatencyMS: *result.Delay}
		} else {
			why := result.Message
			if detail := latestLogDetail(beforeLogs, logs.String()); detail != "" && (why == "" || strings.EqualFold(strings.TrimSpace(why), "An error occurred in the delay test")) {
				why = detail
			}
			if why == "" {
				why = fmt.Sprintf("mihomo 返回 HTTP %d", resp.StatusCode)
			}
			results[name] = Check{Status: "failed", Why: Diagnostic(why)}
		}
	}
	return results, nil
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
		if strings.Contains(lower, "level=warning") || strings.Contains(lower, "level=error") || strings.Contains(lower, "err=") || strings.Contains(lower, "error") {
			if idx := strings.Index(line, "msg="); idx >= 0 {
				line = strings.Trim(strings.TrimSpace(line[idx+4:]), `"`)
			}
			if len(line) > 200 {
				line = line[:200]
			}
			return line
		}
	}
	return ""
}

func publicBatch(ctx context.Context, o BatchOptions, results map[string]Check, controller, secret string, mixed int, hc *http.Client) (map[string]Check,error) {
	proxy,_:=url.Parse(fmt.Sprintf("socks5://127.0.0.1:%d",mixed))
	transport:=&http.Transport{Proxy:http.ProxyURL(proxy),DisableKeepAlives:true}
	defer transport.CloseIdleConnections()
	probe:=&http.Client{Timeout:10*time.Second,Transport:transport,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
	for _,node:=range o.Proxies {
		if err:=ctx.Err();err!=nil{return results,err}
		name,_:=node["name"].(string)
		body,_:=json.Marshal(map[string]string{"name":name})
		req,err:=http.NewRequestWithContext(ctx,http.MethodPut,"http://"+controller+"/proxies/weir-probe-selection",bytes.NewReader(body))
		if err!=nil{return results,err}
		req.Header.Set("Authorization","Bearer "+secret)
		req.Header.Set("Content-Type","application/json")
		resp,err:=hc.Do(req)
		if err!=nil{return results,fmt.Errorf("probe_selection_failed")}
		_ = resp.Body.Close()
		if resp.StatusCode!=http.StatusNoContent{return results,fmt.Errorf("probe_selection_failed")}
		request,err:=http.NewRequestWithContext(ctx,http.MethodGet,o.Target,nil)
		if err!=nil{return results,err}
		started:=time.Now()
		response,err:=probe.Do(request)
		check:=Check{Status:"failed"}
		if err!=nil {check.Why=Diagnostic(err.Error())} else {
			_,readErr:=io.Copy(io.Discard,io.LimitReader(response.Body,1025))
			_ = response.Body.Close()
			if readErr==nil && (response.StatusCode==http.StatusNoContent || response.StatusCode==http.StatusOK) {check.Status="passed";check.LatencyMS=max(1,time.Since(started).Milliseconds())} else {check.Why=fmt.Sprintf("测试端点返回 HTTP %d",response.StatusCode)}
		}
		results[name]=check
	}
	return results,nil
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

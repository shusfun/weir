package center

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/subout"
)

// 订阅检查：中心生成的 Clash 订阅交给 mihomo -t、sing-box 订阅交给 sing-box check，用对应内核检查能否被客户端加载。
// 检查不阻塞订阅输出：结果按内容摘要缓存，最近一次结果按订阅记下，在控制台提示。内核尚未下载或中心不是 Linux 时为「未知」。

type SubCheck struct {
	Status  string    `json:"status"` // passed / failed / unknown
	Kernel  string    `json:"kernel"`
	Version string    `json:"version,omitempty"`
	Error   string    `json:"error,omitempty"`
	At      time.Time `json:"at"`
	// 以下由记录时填写：哪个订阅、哪种格式。
	Ref       string `json:"ref,omitempty"`
	Name      string `json:"name,omitempty"`
	Target    string `json:"target,omitempty"`
	TraceID   string `json:"trace_id,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

// checkKernel 返回某个订阅格式由哪个内核检查；其他格式不检查。
func checkKernel(target string) string {
	switch strings.ToLower(target) {
	case "clash", "mihomo", "clash-meta", "clashmeta", "meta", "stash":
		return "mihomo"
	case "singbox", "sing-box":
		return "sing-box"
	}
	return ""
}

func defaultSubCheckBinary(s *Server, ctx context.Context, kernel string) (string, string, error) {
	version, err := s.subCheckVersion(ctx, kernel)
	if err != nil {
		return "", "", err
	}
	// 格式与架构只在进缓存时（下载、导入）校验一次；这里只比对摘要，篡改照样被 Verify 拒绝。
	bin, _, err := s.kernelCache().Verify(kernel, version, runtime.GOARCH)
	if err != nil {
		return "", "", err
	}
	return bin, version, nil
}

func (s *Server) subCheckVersion(ctx context.Context, kernel string) (string, error) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return "", errors.New("中心不是 Linux amd64 / arm64，无法运行内核检查")
	}
	v := s.defaultKernelVersion(ctx, kernel, runtime.GOARCH)
	if v == "" {
		return "", errors.New(kernel + " 尚未下载，请先在内核页面拉取")
	}
	return v, nil
}

// subCheckSem 限制同时运行的检查数；subCheckDropped 记录因队列已满而跳过的后台检查数。
var subCheckSem = make(chan struct{}, 2)
var subCheckBgSlots = make(chan struct{}, 2)
var subCheckDropped atomic.Int64

type freshSubCheckKey struct{}

var checkSecret = regexp.MustCompile(`(?i)(password|private[_-]?key|public[_-]?key|short[_-]?id|psk|auth|token|uuid|client[_-]?id|user[_-]?id|server)(["']?\s*[:=]\s*)("[^"\r\n]*"|'[^'\r\n]*'|[^\s,}]+)`)
var checkUUID = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)

func safeCheckOutput(s string) string {
	return checkUUID.ReplaceAllString(checkSecret.ReplaceAllString(redact(s), "$1$2[redacted]"), "[redacted]")
}

// checkSubscription 检查一份生成的订阅；同一内容与内核版本 24 小时内只检查一次。
func (s *Server) checkSubscription(ctx context.Context, target string, body []byte) SubCheck {
	kernel := checkKernel(target)
	res := SubCheck{Status: "unknown", Kernel: kernel, At: time.Now().UTC()}
	started := time.Now()
	defer func() {
		trace, _ := ctx.Value(httpTraceKey{}).(httpTrace)
		slog.Info("subscription kernel check", "trace", trace.ID, "request", traceOf(ctx), "kernel", kernel, "version", res.Version, "status", res.Status, "ms", time.Since(started).Milliseconds(), "detail", safeCheckOutput(res.Error))
	}()
	if kernel == "" {
		res.Error = "这种格式不做内核检查"
		return res
	}
	var bin, version string
	var err error
	useDefault := s.usingDefaultSubCheckBinary()
	if useDefault {
		version, err = s.subCheckVersion(ctx, kernel)
	} else {
		bin, version, err = s.subCheckBinaryFn()(s, ctx, kernel)
	}
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Version = version
	sum := sha256.Sum256(body)
	contentHash := hex.EncodeToString(sum[:])
	readCached := func(version string) (SubCheck, bool) {
		key := "subcheck:" + kernel + ":" + version + ":" + contentHash
		raw, ok, _ := s.Store.KV.Get(ctx, key)
		if !ok {
			return SubCheck{}, false
		}
		var cached SubCheck
		if err := json.Unmarshal([]byte(raw), &cached); err != nil { // json-err-tolerated: treat corrupt subcheck cache entry as cache miss
			slog.WarnContext(ctx, "decode cached subcheck failed", "key", key, "err", sanitizeReasonError(err))
		} else if cached.Status == "passed" || ctx.Value(freshSubCheckKey{}) != true {
			return cached, true
		}
		return SubCheck{}, false
	}
	if cached, ok := readCached(version); ok {
		res = cached
		return res
	}
	if useDefault {
		bin, version, err = defaultSubCheckBinary(s, ctx, kernel)
		if err != nil {
			res.Error = err.Error()
			return res
		}
		res.Version = version
		if cached, ok := readCached(version); ok {
			res = cached
			return res
		}
	}
	key := "subcheck:" + kernel + ":" + version + ":" + contentHash
	select {
	case subCheckSem <- struct{}{}:
		defer func() { <-subCheckSem }()
	case <-ctx.Done():
		res.Error = "检查被取消"
		return res
	}
	out, err := s.subCheckRunFn()(ctx, s.dataDir(), kernel, bin, body)
	res.At = time.Now().UTC()
	switch {
	case err == nil:
		res.Status = "passed"
	case errors.Is(err, context.DeadlineExceeded):
		res.Error = "检查超时"
		if detail := tail(out, 2000); detail != "" {
			res.Error += "：" + safeCheckOutput(detail)
		}
	case errors.Is(err, context.Canceled):
		res.Error = "检查被取消"
	default:
		res.Status, res.Error = "failed", safeCheckOutput(tail(out, 2000))
		if res.Error == "" {
			res.Error = safeCheckOutput(err.Error())
		}
	}
	if res.Status != "unknown" {
		if b, err := json.Marshal(res); err == nil {
			_ = s.writeBoundedAuxCache(ctx, key, string(b), 24*time.Hour)
		}
	}
	return res
}

// runSubCheck 把订阅写到临时目录，用 mihomo -t / sing-box check 检查，限时 30 秒。
// mihomo 的工作目录固定在中心数据目录下（GEOIP 等数据只下载一次）。
func runSubCheck(ctx context.Context, dataDir, kernel, bin string, body []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tmp, err := os.MkdirTemp("", "weir-subcheck-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	var cmd *exec.Cmd
	switch kernel {
	case "mihomo":
		file := filepath.Join(tmp, "config.yaml")
		if err = os.WriteFile(file, body, 0600); err != nil {
			return nil, err
		}
		home := filepath.Join(dataDir, "subcheck", "mihomo")
		if err = os.MkdirAll(home, 0700); err != nil {
			return nil, err
		}
		if err = seedMihomoCNRuleSet(home); err != nil {
			return nil, err
		}
		cmd = exec.CommandContext(ctx, bin, "-t", "-d", home, "-f", file)
	default:
		file := filepath.Join(tmp, "config.json")
		if err = os.WriteFile(file, body, 0600); err != nil {
			return nil, err
		}
		cmd = exec.CommandContext(ctx, bin, "check", "-c", file)
	}
	cmd.Dir = tmp
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	return out, err
}

// seedMihomoCNRuleSet writes the embedded CN domain list to mihomo's rule-provider cache path
// so `mihomo -t` validates remote rule-provider references offline without touching the network
// or rewriting the subscription body.
func seedMihomoCNRuleSet(home string) error {
	body, _, _, err := subout.RenderCNDomainsRuleSet("clash")
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "ruleset")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	target := filepath.Join(dir, subout.CNDomainsRuleSetTag+".txt")
	if existing, err := os.ReadFile(target); err == nil && string(existing) == string(body) {
		return nil
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, body, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func tail(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	if n <= 0 || len(s) <= n {
		return s
	}
	cut := len(s) - n
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return "…" + s[cut:]
}

// recordSubCheck 在后台检查一份已输出的订阅，并记下这个订阅最近一次的结果（保留 30 天）。
func (s *Server) recordSubCheck(parent context.Context, ref, name, target string, body []byte) {
	if checkKernel(target) == "" {
		return
	}
	select {
	case subCheckBgSlots <- struct{}{}:
	default:
		subCheckDropped.Add(1)
		return
	}
	st, ready := s.storeSnapshot()
	if !ready {
		<-subCheckBgSlots
		return
	}
	traced := parent
	if !s.startBG(func(bg context.Context) {
		defer func() { <-subCheckBgSlots }()
		ctx, cancel := context.WithTimeout(inheritTrace(bg, traced), time.Minute)
		defer cancel()
		cur, ok := s.storeSnapshot()
		if !ok || cur != st {
			return
		}
		res := s.checkSubscription(ctx, target, body)
		res.Ref, res.Name, res.Target = ref, name, checkKernel(target)
		trace, _ := ctx.Value(httpTraceKey{}).(httpTrace)
		res.TraceID, res.RequestID = trace.ID, traceOf(ctx)
		if b, err := json.Marshal(res); err == nil {
			_ = s.writeBoundedAuxCacheTo(ctx, st, "subcheck-last:"+ref+":"+res.Target, string(b), 30*24*time.Hour)
		}
	}) {
		<-subCheckBgSlots
	}
}

// subChecks 列出各订阅最近一次检查结果（失败的在前）与检查内核是否可用。
func (s *Server) subChecks(c *gin.Context) {
	ctx := c.Request.Context()
	keys, err := s.Store.KV.Keys(ctx, "subcheck-last:", 500)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	items := []SubCheck{}
	for _, k := range keys {
		raw, ok, err := s.Store.KV.Get(ctx, k)
		var v SubCheck
		if err != nil || !ok {
			continue
		}
		if unmarshalErr := json.Unmarshal([]byte(raw), &v); unmarshalErr != nil { // json-err-tolerated: skip corrupt subcheck list item while listing valid items
			slog.WarnContext(ctx, "decode subcheck list item failed", "key", k, "err", sanitizeReasonError(unmarshalErr))
			continue
		}
		items = append(items, v)
	}
	rank := map[string]int{"failed": 0, "unknown": 1, "passed": 2}
	sort.SliceStable(items, func(i, j int) bool {
		if rank[items[i].Status] != rank[items[j].Status] {
			return rank[items[i].Status] < rank[items[j].Status]
		}
		return items[i].At.After(items[j].At)
	})
	kernels := gin.H{}
	for _, k := range []string{"mihomo", "sing-box"} {
		var v string
		var err error
		if s.usingDefaultSubCheckBinary() {
			v, err = s.subCheckVersion(ctx, k)
			if err == nil {
				_, _, err = s.kernelCache().Get(k, v, runtime.GOARCH)
			}
		} else {
			_, v, err = s.subCheckBinaryFn()(s, ctx, k)
		}
		if err != nil {
			kernels[k] = gin.H{"available": false, "error": err.Error()}
		} else {
			kernels[k] = gin.H{"available": true, "version": v}
		}
	}
	c.JSON(200, gin.H{"kernels": kernels, "items": items})
}

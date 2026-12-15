package gate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shusfun/weir/internal/releasefiles"
	"github.com/shusfun/weir/packages/contracts"
)

// centerClient 封装与中心的通信：用设备私钥签名一次性挑战换取 15 分钟访问令牌，过期或 401 时自动重新认证。
// 中心地址可在运行中切换（见 Agent.switchCenter），由 mu 保护。
type centerClient struct {
	revoked             atomic.Bool
	gzipPayload         atomic.Bool
	cfg                 Config
	http                *http.Client
	long                *http.Client // 长轮询与下载使用更长超时
	downloadBackoff     time.Duration
	downloadMaxAttempts int
	retryWait           func(context.Context, time.Duration) error
	mu                  sync.Mutex
	center              string
	token               string
	until               time.Time
}

func newCenterClient(cfg Config) (*centerClient, error) {
	short, err := httpClient(cfg, 30*time.Second)
	if err != nil {
		return nil, err
	}
	long, err := httpClient(cfg, 10*time.Minute)
	if err != nil {
		return nil, err
	}
	return &centerClient{cfg: cfg, http: short, long: long, center: cfg.Center}, nil
}

// origin 返回当前连接的中心地址。
func (c *centerClient) origin() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.center
}

// setOrigin 改用新的中心地址；旧令牌作废，下次请求在新地址重新认证。
func (c *centerClient) setOrigin(center string) {
	c.mu.Lock()
	c.center, c.token, c.until = center, "", time.Time{}
	c.mu.Unlock()
}

func (c *centerClient) raw(ctx context.Context, client *http.Client, method, path string, body any, auth bool) (*http.Response, error) {
	var rd io.Reader
	ctype := "application/json"
	compressed := false
	if rb, ok := body.(rawBody); ok {
		rd, ctype = rb.r, rb.ctype
	} else if body != nil {
		if hb, ok := body.(contracts.Heartbeat); ok && hb.Host != nil {
			copyHost := *hb.Host
			var id [16]byte
			if _, err := rand.Read(id[:]); err != nil {
				return nil, err
			}
			copyHost.ObservationID = hex.EncodeToString(id[:])
			hb.Host = &copyHost
			body = hb
		}
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		if c.gzipPayload.Load() && len(b) >= 32<<10 && (path == "/agent/meter" || strings.HasPrefix(path, "/agent/tasks/")) {
			var zipped bytes.Buffer
			writer := gzip.NewWriter(&zipped)
			if _, err = writer.Write(b); err != nil {
				return nil, err
			}
			if err = writer.Close(); err != nil {
				return nil, err
			}
			if zipped.Len() < len(b) {
				b = zipped.Bytes()
				compressed = true
			}
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin()+"/api/v1"+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", ctype)
	if compressed {
		req.Header.Set("Content-Encoding", "gzip")
	}
	var traceBytes [24]byte
	if _, err := rand.Read(traceBytes[:]); err != nil {
		return nil, err
	}
	traceID := hex.EncodeToString(traceBytes[:16])
	if updateTrace := releasefiles.Trace(ctx); updateTrace != "" {
		traceID = updateTrace
	}
	if hb, ok := body.(contracts.Heartbeat); ok && hb.Host != nil {
		traceID = hb.Host.ObservationID
	}
	req.Header.Set("traceparent", "00-"+traceID+"-"+hex.EncodeToString(traceBytes[16:])+"-01")
	if lease, ok := ctx.Value(taskLeaseKey{}).(taskLease); ok && strings.HasPrefix(path, "/agent/uploads/") {
		req.Header.Set("X-Weir-Task-ID", lease.id)
		req.Header.Set("X-Weir-Task-Attempt", strconv.Itoa(lease.attempt))
		req.Header.Set("X-Weir-Task-Lease", lease.token)
	}
	if auth {
		token, err := c.bearer(ctx)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 401 && auth {
		c.mu.Lock()
		c.until = time.Time{}
		c.mu.Unlock()
	}
	return resp, nil
}

// call 发送请求并把 2xx 响应解码到 out；204 视为成功但无内容。
func (c *centerClient) call(ctx context.Context, method, path string, body, out any) (int, error) {
	client := c.http
	if path == "/agent/poll" {
		client = c.long
	}
	resp, err := c.raw(ctx, client, method, path, body, true)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := centerError(resp)
		if errors.Is(err, errGateRevoked) {
			c.revoked.Store(true)
		}
		return resp.StatusCode, err
	}
	if out != nil && resp.StatusCode != 204 {
		return resp.StatusCode, json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
	}
	return resp.StatusCode, nil
}

// rawBody 是不经 JSON 编码的请求体（如上传的数据块）。
type rawBody struct {
	r     io.Reader
	ctype string
}

// centerError 取中心错误回复里的 message；没有时报 HTTP 状态码。
func centerError(resp *http.Response) error {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&e)
	if resp.StatusCode == http.StatusForbidden && e.Error.Code == "gate_revoked" {
		return errGateRevoked
	}
	if e.Error.Message != "" {
		return errors.New(e.Error.Message)
	}
	return statusError{code: resp.StatusCode}
}

const (
	defaultDownloadBackoff     = 5 * time.Second
	defaultDownloadMaxAttempts = 6
	downloadRetryAfterMin      = time.Second
	downloadRetryAfterMax      = 60 * time.Second
	downloadBackoffMax         = 30 * time.Second
)

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func isTransientDownloadStatus(code int) bool {
	return code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable || code == http.StatusGatewayTimeout
}

func readDownloadErrorDetail(body io.Reader) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Detail  string `json:"detail"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<16)).Decode(&e); err != nil {
		return ""
	}
	if d := strings.TrimSpace(e.Error.Detail); d != "" {
		return d
	}
	return strings.TrimSpace(e.Error.Message)
}

func clampRetryAfter(d time.Duration) time.Duration {
	if d < downloadRetryAfterMin {
		return downloadRetryAfterMin
	}
	if d > downloadRetryAfterMax {
		return downloadRetryAfterMax
	}
	return d
}

func parseRetryAfter(raw string, now time.Time) (time.Duration, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	isDigits := true
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			isDigits = false
			break
		}
	}
	if isDigits {
		secs, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			if errors.Is(err, strconv.ErrRange) {
				return downloadRetryAfterMax, true
			}
			return 0, false
		}
		if secs >= 60 {
			return downloadRetryAfterMax, true
		}
		return clampRetryAfter(time.Duration(secs) * time.Second), true
	}
	t, err := http.ParseTime(raw)
	if err != nil {
		return 0, false
	}
	return clampRetryAfter(t.Sub(now)), true
}

func computeDownloadBackoff(base time.Duration, attempt int) time.Duration {
	if base <= 0 {
		base = defaultDownloadBackoff
	}
	d := base
	for i := 0; i < attempt; i++ {
		if d >= downloadBackoffMax/2 {
			return downloadBackoffMax
		}
		d <<= 1
	}
	if d > downloadBackoffMax {
		return downloadBackoffMax
	}
	return d
}

func addDownloadJitter(d time.Duration) time.Duration {
	maxJitter := d / 4
	if maxJitter <= 0 {
		return d
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return d
	}
	n := binary.LittleEndian.Uint64(b[:]) % uint64(maxJitter+1)
	return d + time.Duration(n)
}

// download 下载内核或程序，返回内容与中心给出的摘要头。大小上限 256 MiB。
// 对 429/503/504 瞬时故障按 Retry-After 或指数退避重试，并在等待前显式关闭响应体。
func (c *centerClient) download(ctx context.Context, path, sumHeader string) ([]byte, string, error) {
	attempts := c.downloadMaxAttempts
	if attempts <= 0 {
		attempts = defaultDownloadMaxAttempts
	}
	base := c.downloadBackoff
	if base <= 0 {
		base = defaultDownloadBackoff
	}
	waitFn := c.retryWait
	if waitFn == nil {
		waitFn = sleepContext
	}
	for attempt := 0; attempt < attempts; attempt++ {
		resp, err := c.raw(ctx, c.long, "GET", path, nil, true)
		if err != nil {
			return nil, "", err
		}
		if resp.StatusCode == http.StatusOK {
			data, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<20+1))
			_ = resp.Body.Close()
			if readErr != nil || len(data) > 256<<20 {
				return nil, "", errors.New("download too large or interrupted")
			}
			return data, resp.Header.Get(sumHeader), nil
		}
		detail := readDownloadErrorDetail(resp.Body)
		retryAfter := resp.Header.Get("Retry-After")
		_ = resp.Body.Close()
		se := statusError{code: resp.StatusCode, detail: detail}
		if !isTransientDownloadStatus(resp.StatusCode) || attempt == attempts-1 {
			return nil, "", se
		}
		delay, ok := parseRetryAfter(retryAfter, time.Now())
		if !ok {
			delay = computeDownloadBackoff(base, attempt)
		}
		if err := waitFn(ctx, addDownloadJitter(delay)); err != nil {
			return nil, "", err
		}
	}
	return nil, "", errors.New("download attempts exhausted")
}

// uploadState 读取中心已收到的上传字节数。
func (c *centerClient) uploadState(ctx context.Context, id string) (contracts.UploadState, error) {
	var st contracts.UploadState
	_, err := c.call(ctx, "GET", "/agent/uploads/"+id, nil, &st)
	return st, err
}

// uploadChunk 把一块数据写到 offset 处。中心在成功与 409（位置不符）时都回复 UploadState，
// 409 时调用方按其中的 Received 续传。
func (c *centerClient) uploadChunk(ctx context.Context, id string, offset int64, chunk []byte) (int, contracts.UploadState, error) {
	var st contracts.UploadState
	resp, err := c.raw(ctx, c.long, "PUT", "/agent/uploads/"+id+"?offset="+strconv.FormatInt(offset, 10), rawBody{bytes.NewReader(chunk), "application/octet-stream"}, true)
	if err != nil {
		return 0, st, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 || resp.StatusCode == 409 {
		if err = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&st); err != nil {
			return 0, st, fmt.Errorf("中心的上传回复无法解析（HTTP %d）：%w", resp.StatusCode, err)
		}
		if resp.StatusCode == 409 {
			return 409, st, fmt.Errorf("中心已收到 %d 字节，与上传位置 %d 不符", st.Received, offset)
		}
		return 200, st, nil
	}
	return resp.StatusCode, st, centerError(resp)
}

func (c *centerClient) bearer(ctx context.Context) (string, error) {
	c.mu.Lock()
	if time.Now().Before(c.until) {
		t := c.token
		c.mu.Unlock()
		return t, nil
	}
	c.mu.Unlock()
	priv, err := base64.StdEncoding.DecodeString(c.cfg.PrivateKey)
	if err != nil || len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("invalid device key")
	}
	var ch struct {
		Challenge string `json:"challenge"`
	}
	if err = c.plain(ctx, "/agent/challenge", map[string]int64{"gate_id": c.cfg.GateID}, &ch); err != nil {
		if errors.Is(err, errGateRevoked) {
			c.revoked.Store(true)
		}
		return "", err
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(priv), []byte(ch.Challenge)))
	var res struct {
		Token string `json:"token"`
	}
	if err = c.plain(ctx, "/agent/auth", map[string]any{"gate_id": c.cfg.GateID, "challenge": ch.Challenge, "signature": sig}, &res); err != nil {
		if errors.Is(err, errGateRevoked) {
			c.revoked.Store(true)
		}
		return "", err
	}
	c.mu.Lock()
	c.token, c.until = res.Token, time.Now().Add(14*time.Minute)
	c.mu.Unlock()
	return res.Token, nil
}

func (c *centerClient) plain(ctx context.Context, path string, body, out any) error {
	resp, err := c.raw(ctx, c.http, "POST", path, body, false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return centerError(resp)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(out)
}

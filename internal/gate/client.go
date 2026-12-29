package gate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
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
	revoked     atomic.Bool
	gzipPayload atomic.Bool
	cfg         Config
	http        *http.Client
	long        *http.Client // 长轮询与下载使用更长超时
	mu          sync.Mutex
	center      string
	token       string
	until       time.Time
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

type centerHTTPError struct {
	status  int
	code    string
	message string
}

func (e centerHTTPError) Error() string {
	if e.message != "" {
		return e.message
	}
	return statusError{code: e.status}.Error()
}

func (e centerHTTPError) Unwrap() error {
	return statusError{code: e.status}
}

func centerErrorCode(err error) string {
	var ce centerHTTPError
	if errors.As(err, &ce) {
		return ce.code
	}
	return ""
}

// centerError 取中心错误回复里的 message 与 code；没有时报 HTTP 状态码。
func centerError(resp *http.Response) error {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&e)
	if decodeErr != nil && !errors.Is(decodeErr, io.EOF) {
		log.Printf("operation=gate.center_error.decode outcome=failed status=%d reason=%q", resp.StatusCode, decodeErr.Error())
		return fmt.Errorf("center error response decode failed (%w): %w", statusError{code: resp.StatusCode}, decodeErr)
	}
	if resp.StatusCode == http.StatusForbidden && e.Error.Code == "gate_revoked" {
		return errGateRevoked
	}
	if e.Error.Code != "" || e.Error.Message != "" {
		return centerHTTPError{status: resp.StatusCode, code: e.Error.Code, message: e.Error.Message}
	}
	return statusError{code: resp.StatusCode}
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

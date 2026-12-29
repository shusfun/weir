package gate

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// PanelConfig 是保存在 Gate 本机的 1Panel 连接信息。
type PanelConfig struct {
	Port   int    `json:"port"`
	HTTPS  bool   `json:"https"`
	APIKey string `json:"api_key"`
}

func (c PanelConfig) base() string {
	scheme := "http"
	if c.HTTPS {
		scheme = "https"
	}
	return scheme + "://127.0.0.1:" + strconv.Itoa(c.Port)
}

type panelClient struct {
	cfg  PanelConfig
	http *http.Client
}

func newPanelClient(cfg PanelConfig) *panelClient {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	// 只连本机回环；1Panel 默认用自签证书提供 HTTPS，回环上不校验证书。
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec
	tr.Proxy = nil
	return &panelClient{cfg: cfg, http: &http.Client{Transport: tr, Timeout: 30 * time.Second}}
}

// do 按 1Panel API 的签名方式调用：1Panel-Token = md5("1panel" + 密钥 + 时间戳)。
func (p *panelClient) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.cfg.base()+path, rd)
	if err != nil {
		return err
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sum := md5.Sum([]byte("1panel" + p.cfg.APIKey + ts))
	req.Header.Set("1Panel-Token", hex.EncodeToString(sum[:]))
	req.Header.Set("1Panel-Timestamp", ts)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接本机 1Panel：%w", err)
	}
	defer resp.Body.Close()
	var env struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&env); err != nil {
		return fmt.Errorf("1Panel 返回了无法识别的内容（HTTP %d）: %w", resp.StatusCode, err)
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 || env.Code == 401 || env.Code == 403 {
		return errors.New("1Panel 拒绝了 API 密钥：请确认密钥正确，且 API 接口白名单包含 127.0.0.1")
	}
	if resp.StatusCode != 200 || env.Code != 200 && env.Code != 0 {
		return fmt.Errorf("1Panel 返回错误：%s", strings.TrimSpace(env.Message))
	}
	if out != nil && len(env.Data) > 0 {
		return json.Unmarshal(env.Data, out)
	}
	return nil
}

// version 用于测试连接；返回 1Panel 版本号。
func (p *panelClient) version(ctx context.Context) (string, error) {
	var v struct {
		SystemVersion string `json:"systemVersion"`
	}
	if err := p.do(ctx, "POST", "/api/v2/settings/search", map[string]any{}, &v); err != nil {
		return "", err
	}
	return v.SystemVersion, nil
}

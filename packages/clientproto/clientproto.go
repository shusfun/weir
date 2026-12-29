package clientproto

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Protocol is the current client channel protocol version.
const Protocol = 1

// Supported subscription output formats for connected clients.
const (
	FormatMihomo  = "mihomo"  // 中心渲染 target "clash"
	FormatSingbox = "singbox" // 中心渲染 target "singbox"
)

// Push event kinds delivered over POST /client/events.
const (
	PushConfigChanged = "config_changed"
	PushDiagnose      = "diagnose"
	PushRevoked       = "revoked" // 保留：撤销后长轮询直接 401，不发此事件
)

// Pair registers a client device using a one-time console pair code and Ed25519 keypair.
type Pair struct {
	Code      string `json:"code"`       // 控制台生成的一次性配对码
	PublicKey string `json:"public_key"` // base64(std) Ed25519 公钥，32 字节
	Name      string `json:"name"`       // 1..64 字符，去首尾空白
	Platform  string `json:"platform"`   // "macos"|"windows"|"linux"|"ios"|"android"
	Signature string `json:"signature"`  // base64(std) ed25519.Sign(priv, PairSigningString(Code, PublicKey))
}

// ValidFormat reports whether format is supported by the client channel.
func ValidFormat(format string) bool {
	return format == FormatMihomo || format == FormatSingbox
}

func validPlatform(platform string) bool {
	switch platform {
	case "macos", "windows", "linux", "ios", "android":
		return true
	default:
		return false
	}
}

func decodeBase64Strict(raw string, wantLen int) ([]byte, error) {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return nil, errors.New("invalid base64")
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	if len(b) != wantLen {
		return nil, fmt.Errorf("unexpected decoded length %d", len(b))
	}
	return b, nil
}

// Validate checks Pair field lengths, platform allowlist, and base64 key/signature lengths without verifying the signature.
func (p Pair) Validate() error {
	if p.Code == "" || len(p.Code) > 128 || strings.TrimSpace(p.Code) != p.Code {
		return errors.New("invalid code")
	}
	name := strings.TrimSpace(p.Name)
	if len(name) < 1 || len(name) > 64 {
		return errors.New("invalid name")
	}
	if !validPlatform(p.Platform) {
		return errors.New("invalid platform")
	}
	if _, err := decodeBase64Strict(p.PublicKey, ed25519.PublicKeySize); err != nil {
		return errors.New("invalid public_key")
	}
	if _, err := decodeBase64Strict(p.Signature, ed25519.SignatureSize); err != nil {
		return errors.New("invalid signature")
	}
	return nil
}

// PairResult is returned by POST /client/pair on success.
type PairResult struct {
	DeviceID int64 `json:"device_id"`
}

// Hello announces the client's protocol version, format, and current configuration digest.
type Hello struct {
	Protocol      int    `json:"protocol"`       // 必须 == Protocol
	Format        string `json:"format"`         // mihomo|singbox
	Digest        string `json:"digest"`         // 设备当前配置摘要；首次为空；非空时 64 位小写 hex
	ClientVersion string `json:"client_version"` // ≤64
}

func isLowerHex(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Validate checks Hello protocol version, format, digest format, and client version length.
func (h Hello) Validate() error {
	if h.Protocol != Protocol {
		return errors.New("unsupported protocol")
	}
	if !ValidFormat(h.Format) {
		return errors.New("invalid format")
	}
	if h.Digest != "" && !isLowerHex(h.Digest, 64) {
		return errors.New("invalid digest")
	}
	if len(h.ClientVersion) > 64 {
		return errors.New("invalid client_version")
	}
	return nil
}

// HelloReply is returned by POST /client/hello.
type HelloReply struct {
	Protocol         int             `json:"protocol"`
	Changed          bool            `json:"changed"`
	Config           *ConfigEnvelope `json:"config,omitempty"` // Changed=false 时为 nil
	PollAfterSeconds int             `json:"poll_after_seconds"`
}

// ProtectedHost mirrors subout.ProtectedHost for client-side route protection.
type ProtectedHost struct {
	Host   string `json:"host"`
	Source string `json:"source"`
}

// ConfigEnvelope carries a rendered client subscription body and metadata.
type ConfigEnvelope struct {
	Version        int             `json:"version"` // == Protocol
	Digest         string          `json:"digest"`  // = center.subContentDigest(target, Body)
	Format         string          `json:"format"`
	ProtectedHosts []ProtectedHost `json:"protected_hosts"`
	Body           string          `json:"body"` // 原样配置文本（mihomo YAML / sing-box JSON）
}

// PushEvent represents a server-initiated hint delivered by long polling.
type PushEvent struct {
	Kind     string          `json:"kind"`
	Digest   string          `json:"digest,omitempty"`   // config_changed 时为中心当前摘要
	Diagnose *DiagnoseAction `json:"diagnose,omitempty"` // diagnose 时
	At       time.Time       `json:"at"`
}

// EventsReply is returned by POST /client/events.
type EventsReply struct {
	Events []PushEvent `json:"events"` // 长轮询超时返回空数组
}

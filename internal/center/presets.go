package center

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/predicate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

// Preset 是建节点方案：来自内核驱动（kernelconf.Preset），加上它属于哪个内核。
// 管理员只选方案，伪装与传输参数按驱动里的 settings 固定生成；高级字段也由驱动声明。
type Preset struct {
	kernelconf.Preset
	Kernel string `json:"kernel"`
}

// PresetField 是高级字段的说明（与驱动一致）。
type PresetField = kernelconf.PresetField

// presets 列出全部方案，按驱动里的 order 排序。
func (s *Server) presets(ctx context.Context) []Preset {
	return s.readPresets(ctx, nil)
}

func (s *Server) collectPresets(ctx context.Context, versionFor func(string) string) []Preset {
	drivers := s.drivers(ctx)
	var out []Preset
	for _, kernel := range kernelconf.Kernels {
		var d kernelconf.Driver
		var ok bool
		if version := versionFor(kernel); version != "" {
			selected, _, err := drivers.Select(kernel, version)
			d, ok = selected, err == nil
		}
		if !ok {
			d, ok = drivers.Newest(kernel)
		}
		if !ok {
			continue
		}
		for _, p := range d.SortedPresets() {
			if p.Fields == nil {
				p.Fields = []kernelconf.PresetField{}
			}
			out = append(out, Preset{Preset: p, Kernel: kernel})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

func (s *Server) readPresets(ctx context.Context, paths func([]predicate.Resource) ([]*ent.Resource, error)) []Preset {
	defaults, _ := s.Store.Ent.Setting.Query().Where(setting.KeyEQ("kernel-defaults")).Only(ctx)
	var predicates []predicate.Resource
	for _, kernel := range kernelconf.Kernels {
		if defaults == nil {
			predicates = append(predicates, resource.KeyHasPrefix(kernel+":"))
		} else if v, _ := defaults.Value[kernel].(string); v == "" {
			predicates = append(predicates, resource.KeyHasPrefix(kernel+":"))
		}
	}
	if len(predicates) != 0 {
		predicates = []predicate.Resource{resource.And(resource.KindEQ(kernelArtifactKind), resource.Or(predicates...))}
	}
	var artifacts []*ent.Resource
	var artifactErr error
	if paths != nil {
		artifacts, artifactErr = paths(predicates)
	} else if len(predicates) != 0 {
		artifacts, artifactErr = s.Store.Ent.Resource.Query().Where(predicates...).All(ctx)
	}
	versions := func(kernel string) string {
		if defaults != nil {
			if v, _ := defaults.Value[kernel].(string); v != "" {
				return v
			}
		}
		if artifactErr != nil {
			return ""
		}
		best := ""
		pick := func(v string) {
			if best == "" {
				if _, err := kernels.ParseVersion(v); err != nil {
					slog.WarnContext(ctx, "skipping kernel version with invalid format in presets", "kernel", kernel, "version", v, "err", err)
					return
				}
				best = v
				return
			}
			cmp, err := kernels.CompareVersionsStrict(v, best)
			if err != nil {
				slog.WarnContext(ctx, "skipping kernel version with invalid format in presets", "kernel", kernel, "version", v, "err", err)
				return
			}
			if cmp > 0 {
				best = v
			}
		}
		for _, arch := range []string{"amd64", "arm64"} {
			for _, v := range s.kernelCache().Versions(kernel, arch) {
				pick(v)
			}
		}
		for _, row := range artifacts {
			if !strings.HasPrefix(row.Key, kernel+":") {
				continue
			}
			var a contracts.KernelArtifact
			if decodeStrict(row.Data, &a) != nil || a.Validate(kernel, a.Version, a.Arch) != nil || row.Key != kernelArtifactKey(kernel, a.Version, a.Arch) {
				return ""
			}
			pick(a.Version)
		}
		return best
	}
	return s.collectPresets(ctx, versions)
}

func (s *Server) presetMap(ctx context.Context, paths func([]predicate.Resource) ([]*ent.Resource, error)) map[string]Preset {
	out := map[string]Preset{}
	for _, p := range s.readPresets(ctx, paths) {
		if _, exists := out[p.ID]; !exists {
			out[p.ID] = p
		}
	}
	return out
}

func (s *Server) presetByID(ctx context.Context, id string) (Preset, bool) {
	for _, p := range s.presets(ctx) {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

func (p Preset) advancedAllowed(key string) bool { return p.Advanced(key) }

// realityTargets 是 REALITY 伪装候选：Gate 实测 TLS 1.3 + h2 + 不跨域跳转后取延迟最低者。
var realityTargets = []string{
	"www.microsoft.com", "www.apple.com", "itunes.apple.com", "www.amazon.com", "aws.amazon.com",
	"www.cloudflare.com", "www.nvidia.com", "www.amd.com", "www.samsung.com", "www.tesla.com",
	"gateway.icloud.com", "dl.google.com", "www.yahoo.com", "www.lovelive-anime.jp",
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ss2022Method 固定使用 128 位方法：密钥 16 字节，客户端支持最广。
const ss2022Method = "2022-blake3-aes-128-gcm"

func ss2022Key() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// presetSettings 按驱动里的 settings 生成节点创建时固定下来的参数（设置键与驱动模板里的入站字段一致）。
// 值里的 "$gen:名称" 换成生成的密钥或随机值；REALITY 公私钥同一次生成。REALITY 目标、证书等由调用方填入。
func presetSettings(p Preset) (map[string]any, error) {
	st := map[string]any{}
	var realityPriv, realityPub string
	gen := func(name string) (string, error) {
		switch name {
		case "reality.private", "reality.public":
			if realityPriv == "" {
				var err error
				if realityPriv, realityPub, err = realityKeyPair(); err != nil {
					return "", err
				}
			}
			if name == "reality.private" {
				return realityPriv, nil
			}
			return realityPub, nil
		case "hex8":
			return randomHex(4), nil
		case "hex12":
			return randomHex(6), nil
		case "hex24":
			return randomHex(12), nil
		case "ss2022":
			return ss2022Key(), nil
		case "wg.private":
			priv, _, err := wgKeyPair()
			return priv, err
		}
		return "", fmt.Errorf("unknown generator %s", name)
	}
	for k, v := range p.Settings {
		text, ok := v.(string)
		if !ok {
			st[k] = v
			continue
		}
		var err error
		st[k] = kernelconf.GenPattern.ReplaceAllStringFunc(text, func(m string) string {
			out, e := gen(strings.TrimPrefix(m, "$gen:"))
			if e != nil {
				err = e
			}
			return out
		})
		if err != nil {
			return nil, err
		}
	}
	return st, nil
}

// newSecret 为某协议生成一份客户端凭据（UUID / 密码）。
func newSecret(protocol string) (id, password string) {
	switch protocol {
	case "vless", "vmess":
		return uuid.NewString(), ""
	case "tuic":
		return uuid.NewString(), randomHex(12)
	case "shadowsocks", "shadowtls":
		return "", ss2022Key()
	case "socks", "http":
		return "u" + randomHex(5), randomHex(12)
	case "wireguard":
		priv, _, _ := wgKeyPair()
		return "", priv
	default:
		return "", randomHex(16)
	}
}

// wgKeyPair 生成 WireGuard 密钥对（标准 base64，与 wg genkey 一致）。
func wgKeyPair() (string, string, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(key.Bytes()), base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

// wgPublicKey 由私钥算出公钥；私钥无效时返回空。
func wgPublicKey(priv string) string {
	raw, err := base64.StdEncoding.DecodeString(priv)
	if err != nil {
		return ""
	}
	key, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
}

// realityKeyPair 生成 REALITY 使用的 X25519 密钥对（base64url 无填充，与 Xray 一致）。
func realityKeyPair() (string, string, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(key.Bytes()), enc.EncodeToString(key.PublicKey().Bytes()), nil
}

// GatePreset 是一个协议方案在某台 VPS 上现在能不能用。
type GatePreset struct {
	Preset
	Available     bool   `json:"available"`
	Why           string `json:"why,omitempty"`
	EdgeSupported bool   `json:"edge_supported"`
}

// presetsForGate 不做任何写入与申请，只按已有状态判断；REALITY 能否握手要实测，这里不算不可用。
func (s *Server) presetsForGate(ctx context.Context, g *ent.Gate) []GatePreset {
	base := s.presets(ctx)
	out := make([]GatePreset, 0, len(base))
	certWhy, certKnown := "", false
	for _, p := range base {
		item := GatePreset{Preset: p, Available: true, EdgeSupported: supportsEdgeTransport(p.Protocol, p.Network, p.Security)}
		switch {
		case g.PublicHost == "":
			item.Available, item.Why = false, "请先确认并保存这台 VPS 的节点连接地址"
		case p.Cert == "required":
			if !certKnown {
				certWhy, certKnown = s.certBlocker(ctx, g), true
			}
			if certWhy != "" {
				item.Available, item.Why = false, certWhy
			}
		}
		out = append(out, item)
	}
	return out
}

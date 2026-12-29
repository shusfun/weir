package center

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"slices"
	"sort"

	"github.com/google/uuid"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

// 订阅预演的候选输入构造：解析生效策略、生成占位凭据与克隆候选对象。

// effectivePolicy 返回用户当前生效的 ProxyPolicy：快照覆盖 > 候选值 > 库里现值。
// ignoreOverride 为 true 时跳过快照覆盖（用于保存后必然清除覆盖的预演候选态）。
func (s *Server) effectivePolicy(ctx context.Context, u *ent.User, cand *contracts.ProxyPolicy, ignoreOverride bool) (contracts.ProxyPolicy, bool, error) {
	if !ignoreOverride {
		overrideSnap, err := s.activeSubOverride(ctx, u.ID)
		if err != nil {
			return contracts.ProxyPolicy{}, false, err
		}
		if overrideSnap != nil {
			snapPol, err := decodeSubSnapshotPolicy(overrideSnap)
			if err != nil {
				return contracts.ProxyPolicy{}, false, err
			}
			return snapPol, true, nil
		}
	}
	if cand != nil {
		return clonePolicyForSnapshot(*cand), false, nil
	}
	pol, err := loadPolicy(u)
	if err != nil {
		return contracts.ProxyPolicy{}, false, err
	}
	return pol, false, nil
}

// previewPlaceholderCredential 为预演中新增授权、尚无数据库凭据的自建节点生成确定性内存占位凭据。
// 仅用于渲染和计算差异，绝不落盘或外露。
func previewPlaceholderCredential(l *ent.Link, n *ent.Node) (*ent.Credential, error) {
	seed := fmt.Sprintf("weir-preview:%d:%d:%s", l.ID, n.ID, n.Protocol)
	sum := sha256.Sum256([]byte(seed))
	uid := uuid.NewSHA1(uuid.NameSpaceOID, sum[:]).String()
	lid := l.ID
	uidVal := l.UserID
	cred := &ent.Credential{
		ID:       0,
		NodeID:   n.ID,
		LinkID:   &lid,
		UserID:   &uidVal,
		StatsKey: "preview-" + itoa(l.ID) + "-" + itoa(n.ID),
		UUID:     uid,
	}
	switch n.Protocol {
	case "vless", "vmess":
		cred.Password = ""
	case "tuic":
		cred.Password = fmt.Sprintf("%x", sum[:12])
	case "shadowsocks", "shadowtls":
		cred.Password = base64.StdEncoding.EncodeToString(sum[:16])
	case "socks", "http":
		cred.UUID = fmt.Sprintf("u%x", sum[:5])
		cred.Password = fmt.Sprintf("%x", sum[5:17])
	case "wireguard":
		var priv [32]byte
		copy(priv[:], sum[:])
		priv[0] &= 248
		priv[31] &= 127
		priv[31] |= 64
		cred.Password = base64.StdEncoding.EncodeToString(priv[:])
	case "trojan", "hysteria2", "anytls":
		// 与 newSecret 默认分支 randomHex(16) 格式一致（32 位十六进制密码）。
		cred.Password = fmt.Sprintf("%x", sum[:16])
	default:
		return nil, fmt.Errorf("预演不支持协议 %q，无法生成占位凭据", n.Protocol)
	}
	return cred, nil
}

func cloneUserWithGrantChange(u *ent.User, ch GrantChange) *ent.User {
	if u == nil {
		return nil
	}
	cp := *u
	cp.AllNodes = ch.AllNodesAfter
	next := make([]int, 0, len(u.NodeIds)+len(ch.NodesAdded))
	removed := make(map[int]bool, len(ch.NodesRemoved))
	for _, id := range ch.NodesRemoved {
		removed[id] = true
	}
	seen := make(map[int]bool, len(u.NodeIds)+len(ch.NodesAdded))
	for _, id := range u.NodeIds {
		if !removed[id] && !seen[id] {
			seen[id] = true
			next = append(next, id)
		}
	}
	for _, id := range ch.NodesAdded {
		if !seen[id] {
			seen[id] = true
			next = append(next, id)
		}
	}
	sort.Ints(next)
	cp.NodeIds = next
	return &cp
}

func cloneUserCopy(u *ent.User) *ent.User {
	if u == nil {
		return nil
	}
	cp := *u
	if u.NodeIds != nil {
		cp.NodeIds = slices.Clone(u.NodeIds)
	}
	return &cp
}

func clonePolicyPtr(p contracts.ProxyPolicy) *contracts.ProxyPolicy {
	cp := clonePolicyForSnapshot(p)
	return &cp
}

func refSetFromSlice(refs []string) map[string]bool {
	out := make(map[string]bool, len(refs))
	for _, r := range refs {
		out[r] = true
	}
	return out
}

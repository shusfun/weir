package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"

	entgo "entgo.io/ent"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/hook"
	_ "github.com/shusfun/weir/internal/store/ent/runtime"
)

// newEdgeLinkTag 使用 crypto/rand 生成 16 字节（32 位小写 hex）随机不透明分流标签，零密钥依赖。
func newEdgeLinkTag() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// registerLinkHooks 注册 Link mutation hook：新建 Link 或显式更新 Token 时自动签发新的
// edge_link_tag；若遇到唯一约束冲突由数据库报错返回，绝不自动篡改或轮换 Link.Token。
func registerLinkHooks(client *ent.Client) {
	if client == nil {
		return
	}
	client.Link.Use(hook.On(func(next entgo.Mutator) entgo.Mutator {
		return hook.LinkFunc(func(ctx context.Context, m *ent.LinkMutation) (entgo.Value, error) {
			op := m.Op()
			if op.Is(entgo.OpCreate) {
				tag, hasTag := m.EdgeLinkTag()
				if !hasTag || strings.TrimSpace(tag) == "" {
					generated, err := newEdgeLinkTag()
					if err != nil {
						return nil, err
					}
					m.SetEdgeLinkTag(generated)
				}
				return next.Mutate(ctx, m)
			}
			if op.Is(entgo.OpUpdate | entgo.OpUpdateOne) {
				if m.EdgeLinkTagCleared() {
					return nil, errors.New("edge_link_tag_cannot_be_cleared")
				}
				tag, hasTag := m.EdgeLinkTag()
				if hasTag && strings.TrimSpace(tag) == "" {
					return nil, errors.New("edge_link_tag_cannot_be_empty")
				}
				_, tokenSet := m.Token()
				if tokenSet && !hasTag {
					generated, err := newEdgeLinkTag()
					if err != nil {
						return nil, err
					}
					m.SetEdgeLinkTag(generated)
				}
			}
			return next.Mutate(ctx, m)
		})
	}, entgo.OpCreate|entgo.OpUpdate|entgo.OpUpdateOne))
}

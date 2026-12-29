package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

// 订阅源与机场节点出口的来源规格：解析、校验、读取链接与授权检查。

type sourceSpec struct {
	SourceID           int      `json:"source_id,omitempty"`
	Ref                string   `json:"ref,omitempty"`
	Mode               string   `json:"mode"`
	Match              string   `json:"match"`
	Identity           string   `json:"identity,omitempty"`
	InsecureIdentities []string `json:"insecure_identities,omitempty"`
	// legacyProfile 标记解码到旧 profile_id 的记录；不序列化，保存时不会再写回。
	legacyProfile bool
}

const legacyProfileSourceError = "来源订阅组已删除，请重新选择机场节点"

func specOf(m map[string]any) (sourceSpec, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return sourceSpec{}, fmt.Errorf("encode source spec: %w", err)
	}
	var sp sourceSpec
	if err := json.Unmarshal(b, &sp); err != nil {
		return sourceSpec{}, fmt.Errorf("decode source spec: %w", err)
	}
	var legacy struct {
		ProfileID int `json:"profile_id"`
	}
	if err := json.Unmarshal(b, &legacy); err != nil {
		return sourceSpec{}, fmt.Errorf("decode legacy source spec: %w", err)
	}
	sp.legacyProfile = legacy.ProfileID > 0
	return sp, nil
}

func (sp sourceSpec) toMap() (map[string]any, error) {
	b, err := json.Marshal(sp)
	if err != nil {
		return nil, fmt.Errorf("encode source spec: %w", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("decode source spec map: %w", err)
	}
	return m, nil
}

func (sp sourceSpec) check() error {
	if sp.legacyProfile {
		return errors.New(legacyProfileSourceError)
	}
	if (sp.SourceID > 0) == (sp.Ref != "") {
		return errors.New("请选择一个订阅源或机场节点")
	}
	if len(sp.InsecureIdentities) > contracts.MaxGroupMembers {
		return errors.New("证书确认的节点过多")
	}
	for _, id := range sp.InsecureIdentities {
		if !validSourceIdentity(id) {
			return errors.New("证书确认的节点身份无效")
		}
	}
	if sp.Ref != "" {
		if !subout.IsAirportRef(sp.Ref) {
			return errors.New("机场节点引用无效")
		}
		if sp.Mode == "filter" {
			return errors.New("机场节点已是单个节点，不需要筛选")
		}
		if sp.Mode != "node" || sp.Identity != "" && !validSourceIdentity(sp.Identity) {
			return errors.New("请选择单个机场节点")
		}
		return nil
	}
	if sp.Mode != "node" && sp.Mode != "filter" || strings.TrimSpace(sp.Match) == "" && sp.Identity == "" || len(sp.Match) > 200 || sp.Identity != "" && (sp.Mode != "node" || !validSourceIdentity(sp.Identity)) {
		return errors.New("请选择单个节点或按名称筛选一组，并填写名称")
	}
	if sp.Mode == "filter" {
		if _, err := regexp.Compile(sp.Match); err != nil {
			return errors.New("筛选条件不是有效的正则")
		}
	}
	return nil
}

// specLinks 是订阅源（缓存的节点）或单个机场节点的链接。
func (s *Server) specLinks(ctx context.Context, sp sourceSpec) ([]string, error) {
	if sp.legacyProfile {
		return nil, errors.New(legacyProfileSourceError)
	}
	if sp.Ref != "" {
		link, err := s.catalogRefLink(ctx, sp.Ref)
		if err != nil {
			return nil, err
		}
		return []string{link}, nil
	}
	links, ok := kvCache{s}.Load(ctx, sp.SourceID)
	if !ok || len(links) == 0 {
		return nil, errors.New("订阅源还没有成功拉取过节点")
	}
	return links, nil
}

// catalogRefLink 读取机场节点当前的连接链接；节点被取消选入、停用、删除或订阅源停用时报不可用。
// 授权检查在 checkSourceAccess，这里只判断节点本身是否还能用。
func (s *Server) catalogRefLink(ctx context.Context, ref string) (string, error) {
	unavailable := errors.New("授权的机场节点已不可用，请重新选择")
	kind, rawID, _ := strings.Cut(ref, ":")
	id, err := strconv.Atoi(rawID)
	if err != nil || id <= 0 || itoa(id) != rawID {
		return "", errors.New("机场节点引用无效")
	}
	switch kind {
	case "source":
		row, err := s.Store.Ent.Resource.Query().Where(resource.IDEQ(id), resource.KindEQ(catalogSourceKind)).Only(ctx)
		if ent.IsNotFound(err) {
			return "", unavailable
		}
		if err != nil {
			return "", err
		}
		record, err := catalogRecord(row)
		if err != nil {
			return "", err
		}
		if !record.Selected || !record.Available {
			return "", unavailable
		}
		src, err := s.Store.Ent.SubSource.Get(ctx, record.SourceID)
		if ent.IsNotFound(err) {
			return "", unavailable
		}
		if err != nil {
			return "", err
		}
		if !src.Enabled {
			return "", unavailable
		}
		return s.Crypto.Decrypt(record.Ciphertext)
	case "manual":
		n, err := s.Store.Ent.SubNode.Get(ctx, id)
		if ent.IsNotFound(err) {
			return "", unavailable
		}
		if err != nil {
			return "", err
		}
		if !n.Enabled {
			return "", unavailable
		}
		return n.URL, nil
	}
	return "", errors.New("机场节点引用无效")
}

func (s *Server) checkSourceAccess(ctx context.Context, sp sourceSpec, cc chainCtx) error {
	if err := sp.check(); err != nil {
		return fmt.Errorf("invalid_chain: %v", err)
	}
	if sp.SourceID > 0 && !cc.admin {
		return errors.New("exit_not_allowed: 只能选择授权给你的机场节点")
	}
	if sp.Ref != "" {
		if cc.userID <= 0 {
			return errors.New("invalid_chain: 机场节点只用于用户自建链式代理，管理员出口请选择订阅源")
		}
		if _, err := s.catalogLinkSelections(ctx, cc.userID, []string{sp.Ref}); err != nil {
			if err.Error() == "node_not_allowed" {
				return errors.New("exit_not_allowed: 只能选择授权给你的机场节点")
			}
			return err
		}
	}
	return nil
}

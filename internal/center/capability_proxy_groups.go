package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/packages/contracts"
)

func proxyGroupParams(existing bool) []Param {
	ps := []Param{{Key: "user_id", Label: "用户", Kind: "ref", Ref: "user", Required: true}}
	if existing {
		ps = append(ps, Param{Key: "group_id", Label: "分组编号", Kind: "int", Required: true, Min: num(1), Hint: "该用户内的稳定编号，见 get_proxy.groups"})
	}
	ps = append(ps, Param{Key: "name", Label: "名称", Kind: "string", Required: !existing},
		Param{Key: "revision", Label: "并发版本", Kind: "int", Required: true},
		Param{Key: "kind", Label: "方式", Kind: "enum", Options: [][2]string{{"fallback", "掉线自动切换"}, {"url-test", "选延迟最低的"}, {"select", "自己选择"}}},
		Param{Key: "members", Label: "有序线路", Kind: "string", Required: !existing, MemberRefs: true, Hint: "用英文逗号分隔 node:编号、chain:编号（也可用 node:$别名、chain:$别名 引用同草稿新建线路），只能引用已授权且启用的具体线路；不能引用其他组；1 至 50 个，主用在前"},
		Param{Key: "tolerance_ms", Label: "延迟容差", Kind: "int", Min: num(0), Max: num(10000), Unit: "毫秒", Hint: "默认50，仅延迟最低使用"},
		Param{Key: "interval_seconds", Label: "探测间隔", Kind: "int", Min: num(30), Max: num(86400), Unit: "秒", Hint: "默认 60 秒"})
	if existing {
		ps = append(ps, Param{Key: "selector", Label: "AI 选择器", Kind: "object", Hint: "AI 专线组的选择器 {exit_ids}；只用于原样回传，不能通过草稿修改；不传表示保留"})
	}
	return ps
}

func proxyGroupPath(_ context.Context, _ *Server, args map[string]any) (gin.Params, error) {
	return pathOf("uid", itoa(numberOf(args["user_id"])), "group", itoa(numberOf(args["group_id"]))), nil
}
func proxyGroupBody(args map[string]any) map[string]any {
	body := map[string]any{}
	for _, k := range []string{"name", "revision", "kind", "tolerance_ms", "interval_seconds", "selector"} {
		if v, ok := args[k]; ok {
			body[k] = v
		}
	}
	if raw, ok := args["members"].(string); ok {
		members := []string{}
		for _, m := range strings.Split(raw, ",") {
			if m = strings.TrimSpace(m); m != "" {
				members = append(members, m)
			}
		}
		if body["selector"] == nil || len(members) > 0 {
			body["members"] = members
		}
	}
	return body
}
func loadProxyGroup(ctx context.Context, s *Server, args map[string]any) (map[string]any, error) {
	u, err := s.Store.Ent.User.Get(ctx, numberOf(args["user_id"]))
	if err != nil {
		return nil, err
	}
	pol, err := loadPolicy(u)
	if err != nil {
		return nil, err
	}
	for _, g := range pol.Groups {
		if g.ID == numberOf(args["group_id"]) {
			out := map[string]any{"name": g.Name, "revision": float64(pol.Revision), "kind": g.Kind, "members": strings.Join(g.Members, ","), "tolerance_ms": float64(g.ToleranceMS), "interval_seconds": float64(g.IntervalSeconds)}
			if g.Selector != nil {
				out["members"] = ""
				ids := make([]any, len(g.Selector.ExitIDs))
				for i, eid := range g.Selector.ExitIDs {
					ids[i] = float64(eid)
				}
				out["selector"] = map[string]any{"exit_ids": ids}
			}
			return out, nil
		}
	}
	return nil, errors.New("分组不存在")
}

// proxyGroupUpdateDraftHandler 校验草稿回传的 selector 与当前组完全一致，随后剥离该字段再交给 writeProxyGroup 保留原选择器。
func (s *Server) proxyGroupUpdateDraftHandler(c *gin.Context) {
	u, ok := s.proxySubject(c, true)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("group"))
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	raw, err := io.ReadAll(c.Request.Body)
	_ = c.Request.Body.Close()
	if err != nil {
		failure(c, 400, "invalid_request")
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		failure(c, 400, "invalid_request")
		return
	}
	if rawSel, has := fields["selector"]; has {
		trimmed := bytes.TrimSpace(rawSel)
		if !bytes.Equal(trimmed, []byte("null")) {
			pol, err := loadPolicy(u)
			if err != nil {
				failInternal(c, 500, "policy_invalid", err)
				return
			}
			idx := slices.IndexFunc(pol.Groups, func(g contracts.ProxyGroup) bool { return g.ID == id })
			if idx < 0 {
				failure(c, 404, "proxy_group_not_found")
				return
			}
			curSel := pol.Groups[idx].Selector
			var reqSel contracts.ProxyGroupSelector
			var curNorm, reqNorm []int
			curMsg, reqMsg := "", ""
			if curSel != nil {
				curNorm, curMsg = normalizeSelectorExitIDs(curSel.ExitIDs)
			}
			decErr := contracts.DecodeStrict(trimmed, &reqSel, 512)
			if decErr == nil {
				reqNorm, reqMsg = normalizeSelectorExitIDs(reqSel.ExitIDs)
			}
			if curSel == nil || curMsg != "" || decErr != nil || reqMsg != "" || !slices.Equal(reqNorm, curNorm) {
				failDetail(c, 422, "invalid_group_selector", "分组的 AI 选择器不能通过草稿修改", gin.H{"field": "selector"})
				return
			}
		}
		delete(fields, "selector")
		clean, err := json.Marshal(fields)
		if err != nil {
			failInternal(c, 500, "encode_failed", err)
			return
		}
		raw = clean
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	c.Request.ContentLength = int64(len(raw))
	s.writeProxyGroup(c, true)
}

var _ = func() bool {
	opDraftCaps = append(opDraftCaps,
		Capability{Name: "proxy.group_create", Title: "新建我的分组", Purpose: "为用户新建分组，最多 20 个。成员只能是已授权且启用的 node / chain 具体线路，不能引用其他组；默认延迟最低，主备切换时按成员顺序使用首个可用线路。先读 get_proxy。", Kind: "draft", Risk: "normal", Object: "user", Params: proxyGroupParams(false), op: &opSpec{kind: "create", method: "POST", handler: func(s *Server) gin.HandlerFunc { return func(c *gin.Context) { s.writeProxyGroup(c, true) } }, path: userPath, pathKeys: []string{"user_id"}, body: proxyGroupBody, undo: "proxy.group_delete", idKey: "group_id"}},
		Capability{Name: "proxy.group_update", Title: "修改我的分组", Purpose: "修改用户自己的分组及主备顺序；成员只能是具体 node / chain 线路，不能引用组，未给的字段保留。", Kind: "draft", Risk: "normal", Object: "user", Params: proxyGroupParams(true), op: &opSpec{kind: "update", method: "PUT", handler: func(s *Server) gin.HandlerFunc { return s.proxyGroupUpdateDraftHandler }, path: proxyGroupPath, pathKeys: []string{"user_id", "group_id"}, self: "user_id", load: loadProxyGroup, full: true, body: proxyGroupBody}},
		Capability{Name: "proxy.group_delete", Title: "删除我的分组", Purpose: "删除用户的分组；成员恢复原有单独显示偏好。只能作为最后一步。", Kind: "draft", Risk: "normal", Object: "user", Last: true, Params: []Param{{Key: "revision", Label: "并发版本", Kind: "int", Required: true}, {Key: "user_id", Label: "用户", Kind: "ref", Ref: "user", Required: true}, {Key: "group_id", Label: "分组编号", Kind: "int", Required: true, Min: num(1)}}, op: &opSpec{kind: "delete", method: "DELETE", handler: func(s *Server) gin.HandlerFunc { return func(c *gin.Context) { s.writeProxyGroup(c, true) } }, path: proxyGroupPath, pathKeys: []string{"user_id", "group_id"}, self: "user_id", body: proxyGroupBody}})
	return true
}()

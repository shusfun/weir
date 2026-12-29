package gate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

// singboxInboundUsers 是一个入站的完整新用户表；shadowtls 的 "<tag>-ss" 内层并入外层这一项。
type singboxInboundUsers struct {
	Tag         string
	Type        string
	Users       json.RawMessage // newBody 里该入站 users 数组原样（无 users 键时为 "[]"）
	PairedTag   string          // shadowtls 有内层时为 "<tag>-ss"，否则空
	PairedUsers json.RawMessage
	Added       []string // 新有旧无，或同名对象变化（凭据轮换）的 name，已排序
	Removed     []string // 旧有新无，或同名对象变化的 name，已排序
}

type singboxUserPlan struct {
	Inbounds   []singboxInboundUsers // 只含有变化的入站，按 Tag 排序
	StatsUsers []string              // newBody 的 experimental.v2ray_api.stats.users 原样顺序；配置里没有 v2ray_api 时为 nil
}

type singboxInboundSlot struct {
	tag      string
	typ      string
	obj      map[string]any
	rawUsers json.RawMessage
	users    []any
}

type singboxStatsState struct {
	hasAPI bool
	users  []string
}

var singboxHotUserTypes = map[string]bool{
	"vless":       true,
	"vmess":       true,
	"trojan":      true,
	"shadowsocks": true,
	"hysteria2":   true,
	"tuic":        true,
	"anytls":      true,
	"shadowtls":   true,
}

// singboxUserDelta：only=true 表示两份配置除用户外逐字相同且全部用户变化都能热更新（无变化时 only=true、plan 为空）。
// only=false 时 reason 为空表示「不是纯用户变化」（普通改配置）；非空表示「是用户变化但不能热更新」，给出可读中文原因（会写进 KernelEvent）。
func singboxUserDelta(oldBody, newBody []byte) (plan singboxUserPlan, only bool, reason string, err error) {
	var oldDoc, newDoc map[string]any
	if err = json.Unmarshal(oldBody, &oldDoc); err != nil {
		return singboxUserPlan{}, false, "", fmt.Errorf("decode old sing-box config: %w", err)
	}
	if err = json.Unmarshal(newBody, &newDoc); err != nil {
		return singboxUserPlan{}, false, "", fmt.Errorf("decode new sing-box config: %w", err)
	}
	if oldDoc == nil || newDoc == nil {
		return singboxUserPlan{}, false, "", nil
	}

	newRawUsers, err := extractRawInboundUsers(newBody)
	if err != nil {
		return singboxUserPlan{}, false, "", err
	}
	oldInbounds, ok := takeSingboxInbounds(oldDoc, nil)
	if !ok {
		return singboxUserPlan{}, false, "", nil
	}
	newInbounds, ok := takeSingboxInbounds(newDoc, newRawUsers)
	if !ok {
		return singboxUserPlan{}, false, "", nil
	}

	oldStats, ok, statsReason := takeSingboxStats(oldDoc)
	if !ok {
		return singboxUserPlan{}, false, statsReason, nil
	}
	newStats, ok, statsReason := takeSingboxStats(newDoc)
	if !ok {
		return singboxUserPlan{}, false, statsReason, nil
	}
	if oldStats.hasAPI != newStats.hasAPI {
		return singboxUserPlan{}, false, "", nil
	}

	oldRest, err := json.Marshal(oldDoc)
	if err != nil {
		return singboxUserPlan{}, false, "", fmt.Errorf("encode old sing-box config rest: %w", err)
	}
	newRest, err := json.Marshal(newDoc)
	if err != nil {
		return singboxUserPlan{}, false, "", fmt.Errorf("encode new sing-box config rest: %w", err)
	}
	if !bytes.Equal(oldRest, newRest) || len(oldInbounds) != len(newInbounds) {
		return singboxUserPlan{}, false, "", nil
	}

	pairedInner := map[int]int{}
	pairedOuter := map[int]int{}
	for i, slot := range newInbounds {
		if slot.typ != "shadowtls" || slot.tag == "" {
			continue
		}
		wantTag := slot.tag + "-ss"
		for j, cand := range newInbounds {
			if j != i && cand.typ == "shadowsocks" && cand.tag == wantTag {
				pairedInner[i] = j
				pairedOuter[j] = i
				break
			}
		}
	}

	allAdded := map[string]bool{}
	allRemoved := map[string]bool{}

	for i := range newInbounds {
		if _, isInner := pairedOuter[i]; isInner {
			continue
		}
		if j, hasPair := pairedInner[i]; hasPair {
			item, changed, errReason, err := buildPairedShadowTLSChange(oldInbounds[i], newInbounds[i], oldInbounds[j], newInbounds[j])
			if err != nil {
				return singboxUserPlan{}, false, "", err
			}
			if errReason != "" {
				return singboxUserPlan{}, false, errReason, nil
			}
			if !changed {
				continue
			}
			plan.Inbounds = append(plan.Inbounds, item)
			markAll(allAdded, item.Added)
			markAll(allRemoved, item.Removed)
			continue
		}

		item, changed, errReason, err := buildInboundUserChange(oldInbounds[i], newInbounds[i])
		if err != nil {
			return singboxUserPlan{}, false, "", err
		}
		if errReason != "" {
			return singboxUserPlan{}, false, errReason, nil
		}
		if !changed {
			continue
		}
		plan.Inbounds = append(plan.Inbounds, item)
		markAll(allAdded, item.Added)
		markAll(allRemoved, item.Removed)
	}

	if oldStats.hasAPI {
		oldSet := stringSet(oldStats.users)
		newSet := stringSet(newStats.users)
		for name := range newSet {
			if !oldSet[name] && !allAdded[name] {
				return singboxUserPlan{}, false, "v2ray_api 统计用户与入站用户不一致", nil
			}
		}
		for name := range oldSet {
			if !newSet[name] && !allRemoved[name] {
				return singboxUserPlan{}, false, "v2ray_api 统计用户与入站用户不一致", nil
			}
		}
	}

	if len(plan.Inbounds) == 0 {
		return singboxUserPlan{}, true, "", nil
	}

	slices.SortFunc(plan.Inbounds, func(a, b singboxInboundUsers) int {
		if a.Tag < b.Tag {
			return -1
		}
		if a.Tag > b.Tag {
			return 1
		}
		if a.Type < b.Type {
			return -1
		}
		if a.Type > b.Type {
			return 1
		}
		return 0
	})
	if newStats.hasAPI {
		if newStats.users == nil {
			plan.StatsUsers = []string{}
		} else {
			plan.StatsUsers = slices.Clone(newStats.users)
		}
	}
	return plan, true, "", nil
}

func buildInboundUserChange(oldSlot, newSlot singboxInboundSlot) (singboxInboundUsers, bool, string, error) {
	if sameRawUserList(oldSlot.users, newSlot.users) {
		return singboxInboundUsers{}, false, "", nil
	}
	if !singboxHotUserTypes[newSlot.typ] {
		return singboxInboundUsers{}, false, fmt.Sprintf("%s 入站 %s 不支持热更新用户", newSlot.typ, newSlot.tag), nil
	}
	oldMap, errReason := indexSingboxUsers(newSlot.tag, oldSlot.users)
	if errReason != "" {
		return singboxInboundUsers{}, false, errReason, nil
	}
	newMap, errReason := indexSingboxUsers(newSlot.tag, newSlot.users)
	if errReason != "" {
		return singboxInboundUsers{}, false, errReason, nil
	}
	added, removed, err := diffSingboxUsers(oldMap, newMap)
	if err != nil {
		return singboxInboundUsers{}, false, "", err
	}
	if len(added) == 0 && len(removed) == 0 {
		return singboxInboundUsers{}, false, "", nil
	}
	if newSlot.typ == "shadowsocks" && (len(oldMap) == 0 || len(newMap) == 0) {
		return singboxInboundUsers{}, false, fmt.Sprintf("shadowsocks 入站 %s 涉及 0 用户（单用户模式），需重启", newSlot.tag), nil
	}
	if newSlot.typ == "shadowtls" && len(newMap) == 0 {
		return singboxInboundUsers{}, false, fmt.Sprintf("shadowtls 入站 %s 新用户数为 0，需重启", newSlot.tag), nil
	}
	if newSlot.typ == "vless" {
		oldKTLS, err := vlessKTLS(oldSlot.obj, oldMap)
		if err != nil {
			return singboxInboundUsers{}, false, "", err
		}
		newKTLS, err := vlessKTLS(newSlot.obj, newMap)
		if err != nil {
			return singboxInboundUsers{}, false, "", err
		}
		if oldKTLS != newKTLS {
			return singboxInboundUsers{}, false, fmt.Sprintf("vless 入站 %s kTLS 条件翻转，需重启", newSlot.tag), nil
		}
	}
	return singboxInboundUsers{
		Tag:     newSlot.tag,
		Type:    newSlot.typ,
		Users:   newSlot.rawUsers,
		Added:   added,
		Removed: removed,
	}, true, "", nil
}

func buildPairedShadowTLSChange(oldOuter, newOuter, oldInner, newInner singboxInboundSlot) (singboxInboundUsers, bool, string, error) {
	if sameRawUserList(oldOuter.users, newOuter.users) && sameRawUserList(oldInner.users, newInner.users) {
		return singboxInboundUsers{}, false, "", nil
	}
	outerOld, errReason := indexSingboxUsers(newOuter.tag, oldOuter.users)
	if errReason != "" {
		return singboxInboundUsers{}, false, errReason, nil
	}
	outerNew, errReason := indexSingboxUsers(newOuter.tag, newOuter.users)
	if errReason != "" {
		return singboxInboundUsers{}, false, errReason, nil
	}
	innerOld, errReason := indexSingboxUsers(newInner.tag, oldInner.users)
	if errReason != "" {
		return singboxInboundUsers{}, false, errReason, nil
	}
	innerNew, errReason := indexSingboxUsers(newInner.tag, newInner.users)
	if errReason != "" {
		return singboxInboundUsers{}, false, errReason, nil
	}

	outerAdded, outerRemoved, err := diffSingboxUsers(outerOld, outerNew)
	if err != nil {
		return singboxInboundUsers{}, false, "", err
	}
	innerAdded, innerRemoved, err := diffSingboxUsers(innerOld, innerNew)
	if err != nil {
		return singboxInboundUsers{}, false, "", err
	}
	outerChanged := len(outerAdded) > 0 || len(outerRemoved) > 0
	innerChanged := len(innerAdded) > 0 || len(innerRemoved) > 0
	if !outerChanged && !innerChanged {
		return singboxInboundUsers{}, false, "", nil
	}
	if !outerChanged && innerChanged {
		return singboxInboundUsers{}, false, fmt.Sprintf("shadowtls 入站 %s 仅内层 %s 用户变化，需重启", newOuter.tag, newInner.tag), nil
	}
	if outerChanged && !innerChanged {
		return singboxInboundUsers{}, false, fmt.Sprintf("shadowtls 入站 %s 与内层 %s 变化不一致，需重启", newOuter.tag, newInner.tag), nil
	}
	if !sameNameSet(outerOld, innerOld) || !sameNameSet(outerNew, innerNew) {
		return singboxInboundUsers{}, false, fmt.Sprintf("shadowtls 入站 %s 与内层 %s 用户名集合不一致，需重启", newOuter.tag, newInner.tag), nil
	}
	if len(outerNew) == 0 {
		return singboxInboundUsers{}, false, fmt.Sprintf("shadowtls 入站 %s 新用户数为 0，需重启", newOuter.tag), nil
	}
	if len(innerOld) == 0 || len(innerNew) == 0 {
		return singboxInboundUsers{}, false, fmt.Sprintf("shadowsocks 入站 %s 涉及 0 用户（单用户模式），需重启", newInner.tag), nil
	}
	return singboxInboundUsers{
		Tag:         newOuter.tag,
		Type:        "shadowtls",
		Users:       newOuter.rawUsers,
		PairedTag:   newInner.tag,
		PairedUsers: newInner.rawUsers,
		Added:       mergeSorted(outerAdded, innerAdded),
		Removed:     mergeSorted(outerRemoved, innerRemoved),
	}, true, "", nil
}

func extractRawInboundUsers(body []byte) ([]json.RawMessage, error) {
	var rawDoc struct {
		Inbounds []map[string]json.RawMessage `json:"inbounds"`
	}
	if err := json.Unmarshal(body, &rawDoc); err != nil {
		return nil, fmt.Errorf("decode sing-box raw inbound users: %w", err)
	}
	out := make([]json.RawMessage, len(rawDoc.Inbounds))
	for i, in := range rawDoc.Inbounds {
		if in == nil {
			out[i] = json.RawMessage("[]")
			continue
		}
		raw, ok := in["users"]
		if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			out[i] = json.RawMessage("[]")
			continue
		}
		out[i] = raw
	}
	return out, nil
}

func takeSingboxInbounds(doc map[string]any, rawUsers []json.RawMessage) ([]singboxInboundSlot, bool) {
	rawInbounds, exists := doc["inbounds"]
	if !exists || rawInbounds == nil {
		return nil, true
	}
	items, ok := rawInbounds.([]any)
	if !ok {
		return nil, false
	}
	slots := make([]singboxInboundSlot, len(items))
	for i, item := range items {
		in, ok := item.(map[string]any)
		if !ok {
			if item == nil {
				slots[i] = singboxInboundSlot{rawUsers: json.RawMessage("[]")}
				continue
			}
			return nil, false
		}
		tag, _ := in["tag"].(string)
		typ, _ := in["type"].(string)
		var users []any
		if u, hasUsers := in["users"]; hasUsers && u != nil {
			list, ok := u.([]any)
			if !ok {
				return nil, false
			}
			users = list
		}
		delete(in, "users")
		raw := json.RawMessage("[]")
		if i < len(rawUsers) && len(rawUsers[i]) > 0 {
			raw = rawUsers[i]
		}
		slots[i] = singboxInboundSlot{
			tag:      tag,
			typ:      typ,
			obj:      in,
			rawUsers: raw,
			users:    users,
		}
	}
	return slots, true
}

func takeSingboxStats(doc map[string]any) (singboxStatsState, bool, string) {
	exp, ok := doc["experimental"].(map[string]any)
	if !ok {
		return singboxStatsState{}, true, ""
	}
	apiRaw, hasAPI := exp["v2ray_api"]
	if !hasAPI || apiRaw == nil {
		return singboxStatsState{}, true, ""
	}
	api, ok := apiRaw.(map[string]any)
	if !ok {
		return singboxStatsState{}, false, ""
	}
	state := singboxStatsState{hasAPI: true}
	stats, ok := api["stats"].(map[string]any)
	if !ok {
		return state, true, ""
	}
	usersRaw, hasUsers := stats["users"]
	if !hasUsers || usersRaw == nil {
		return state, true, ""
	}
	list, ok := usersRaw.([]any)
	if !ok {
		return singboxStatsState{}, false, "v2ray_api 统计用户格式无效"
	}
	users := make([]string, 0, len(list))
	for _, item := range list {
		name, ok := item.(string)
		if !ok {
			return singboxStatsState{}, false, "v2ray_api 统计用户格式无效"
		}
		users = append(users, name)
	}
	delete(stats, "users")
	state.users = users
	return state, true, ""
}

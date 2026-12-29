package gate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

func sameRawUserList(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ab, err1 := json.Marshal(a[i])
		bb, err2 := json.Marshal(b[i])
		if err1 != nil || err2 != nil || !bytes.Equal(ab, bb) {
			return false
		}
	}
	return true
}

func indexSingboxUsers(tag string, list []any) (map[string]json.RawMessage, string) {
	out := make(map[string]json.RawMessage, len(list))
	for _, item := range list {
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("入站 %s 存在非对象用户项", tag)
		}
		name, ok := obj["name"].(string)
		if !ok || name == "" {
			return nil, fmt.Sprintf("入站 %s 存在缺少 name 的用户", tag)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Sprintf("入站 %s 存在重名用户 %s", tag, name)
		}
		raw, err := json.Marshal(obj)
		if err != nil {
			return nil, fmt.Sprintf("入站 %s 用户 %s 序列化失败：%v", tag, name, err)
		}
		out[name] = raw
	}
	return out, ""
}

func diffSingboxUsers(oldMap, newMap map[string]json.RawMessage) (added, removed []string, err error) {
	for name, newRaw := range newMap {
		oldRaw, exists := oldMap[name]
		if !exists {
			added = append(added, name)
			continue
		}
		same, sameErr := sameJSON(oldRaw, newRaw)
		if sameErr != nil {
			return nil, nil, sameErr
		}
		if !same {
			removed = append(removed, name)
			added = append(added, name)
		}
	}
	for name := range oldMap {
		if _, exists := newMap[name]; !exists {
			removed = append(removed, name)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)
	return added, removed, nil
}

func vlessKTLS(in map[string]any, users map[string]json.RawMessage) (bool, error) {
	if t, ok := in["transport"]; ok && t != nil {
		return false, nil
	}
	if m, ok := in["multiplex"].(map[string]any); ok {
		if enabled, _ := m["enabled"].(bool); enabled {
			return false, nil
		}
	}
	for _, raw := range users {
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			return false, fmt.Errorf("decode vless user for kTLS check: %w", err)
		}
		if flow, _ := fields["flow"].(string); flow != "" {
			return false, nil
		}
	}
	return true, nil
}

func sameNameSet(a, b map[string]json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for name := range a {
		if _, ok := b[name]; !ok {
			return false
		}
	}
	return true
}

func mergeSorted(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make([]string, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	slices.Sort(out)
	return slices.Compact(out)
}

func stringSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

func markAll(dst map[string]bool, items []string) {
	for _, item := range items {
		dst[item] = true
	}
}

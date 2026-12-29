package gate

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// userChange 描述一份内核配置里，相对上一份发生的用户增减或同 email 凭据变化。
type userChange struct {
	Tag      string
	Protocol string
	Email    string
	Add      json.RawMessage
}

// userDelta 判断两份已生成的内核配置是否只有入站用户不同。
// 其余字段逐字相同才返回 true。同 email 的 UUID、密码、flow 等变化记成先删再加。
// sing-box 的用户不走这条路径。
func userDelta(oldBody, newBody []byte) (added, removed []userChange, only bool, err error) {
	var oldDoc, newDoc map[string]any
	if err = json.Unmarshal(oldBody, &oldDoc); err != nil {
		return nil, nil, false, fmt.Errorf("decode old config: %w", err)
	}
	if err = json.Unmarshal(newBody, &newDoc); err != nil {
		return nil, nil, false, fmt.Errorf("decode new config: %w", err)
	}
	oldUsers, err := takeClients(oldDoc)
	if err != nil {
		return nil, nil, false, fmt.Errorf("read old clients: %w", err)
	}
	newUsers, err := takeClients(newDoc)
	if err != nil {
		return nil, nil, false, fmt.Errorf("read new clients: %w", err)
	}
	oldRest, err := json.Marshal(oldDoc)
	if err != nil {
		return nil, nil, false, fmt.Errorf("encode old config rest: %w", err)
	}
	newRest, err := json.Marshal(newDoc)
	if err != nil {
		return nil, nil, false, fmt.Errorf("encode new config rest: %w", err)
	}
	if !bytes.Equal(oldRest, newRest) {
		return nil, nil, false, nil
	}
	for tag, users := range newUsers {
		for email, raw := range users {
			old, exists := oldUsers[tag][email]
			if !exists {
				added = append(added, userChange{Tag: tag, Protocol: protocolOf(newDoc, tag), Email: email, Add: raw})
				continue
			}
			same, sameErr := sameJSON(old, raw)
			if sameErr != nil {
				return nil, nil, false, sameErr
			}
			if !same {
				removed = append(removed, userChange{Tag: tag, Email: email})
				added = append(added, userChange{Tag: tag, Protocol: protocolOf(newDoc, tag), Email: email, Add: raw})
			}
		}
	}
	for tag, users := range oldUsers {
		for email := range users {
			if _, ok := newUsers[tag][email]; !ok {
				removed = append(removed, userChange{Tag: tag, Email: email})
			}
		}
	}
	return added, removed, true, nil
}

func protocolOf(doc map[string]any, tag string) string {
	inbounds, _ := doc["inbounds"].([]any)
	for _, item := range inbounds {
		in, _ := item.(map[string]any)
		if got, _ := in["tag"].(string); got == tag {
			protocol, _ := in["protocol"].(string)
			return protocol
		}
	}
	return ""
}

func sameJSON(a, b json.RawMessage) (bool, error) {
	var left, right any
	if err := json.Unmarshal(a, &left); err != nil {
		return false, fmt.Errorf("decode left json: %w", err)
	}
	if err := json.Unmarshal(b, &right); err != nil {
		return false, fmt.Errorf("decode right json: %w", err)
	}
	ab, err := json.Marshal(left)
	if err != nil {
		return false, fmt.Errorf("encode left json: %w", err)
	}
	bb, err := json.Marshal(right)
	if err != nil {
		return false, fmt.Errorf("encode right json: %w", err)
	}
	return bytes.Equal(ab, bb), nil
}

func takeClients(doc map[string]any) (map[string]map[string]json.RawMessage, error) {
	out := map[string]map[string]json.RawMessage{}
	inbounds, _ := doc["inbounds"].([]any)
	for _, item := range inbounds {
		in, _ := item.(map[string]any)
		tag, _ := in["tag"].(string)
		settings, _ := in["settings"].(map[string]any)
		if tag == "" || settings == nil {
			continue
		}
		clients, _ := settings["clients"].([]any)
		if clients == nil {
			continue
		}
		out[tag] = map[string]json.RawMessage{}
		for _, client := range clients {
			raw, err := json.Marshal(client)
			if err != nil {
				return nil, fmt.Errorf("encode client in %s: %w", tag, err)
			}
			var fields map[string]any
			if err := json.Unmarshal(raw, &fields); err != nil {
				return nil, fmt.Errorf("decode client in %s: %w", tag, err)
			}
			email, _ := fields["email"].(string)
			if email == "" {
				continue
			}
			out[tag][email] = raw
		}
		delete(settings, "clients")
	}
	return out, nil
}

func handlerUser(protocol string, client json.RawMessage) ([]byte, error) {
	var fields map[string]any
	if err := json.Unmarshal(client, &fields); err != nil {
		return nil, err
	}
	email, _ := fields["email"].(string)
	if email == "" {
		return nil, fmt.Errorf("user has no email")
	}
	account := map[string]any{}
	switch protocol {
	case "vless", "vmess":
		account["id"] = fields["id"]
		if flow, ok := fields["flow"]; ok {
			account["flow"] = flow
		}
	case "trojan", "shadowsocks":
		account["password"] = fields["password"]
	default:
		if id, ok := fields["id"]; ok {
			account["id"] = id
		}
		if password, ok := fields["password"]; ok {
			account["password"] = password
		}
		if flow, ok := fields["flow"]; ok {
			account["flow"] = flow
		}
	}
	return json.Marshal(map[string]any{
		"email":   email,
		"level":   0,
		"account": account,
	})
}

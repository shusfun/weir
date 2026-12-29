package gate

import (
	"slices"
	"strings"
	"testing"
)

func TestSingboxUserDelta(t *testing.T) {
	tests := []struct {
		name            string
		oldBody         string
		newBody         string
		wantOnly        bool
		wantErr         bool
		wantReasonEmpty bool
		wantReasonPart  string
		wantInbounds    []singboxInboundUsers
		wantStatsNil    bool
		wantStats       []string
	}{
		{
			name:            "unchanged config returns empty plan",
			oldBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["a"]}}},"inbounds":[{"type":"vless","tag":"in1","listen_port":443,"users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["a"]}}},"inbounds":[{"type":"vless","tag":"in1","listen_port":443,"users":[{"name":"a","uuid":"u1"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds:    nil,
			wantStatsNil:    true,
		},
		{
			name:            "add single user",
			oldBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["a"]}}},"inbounds":[{"type":"vmess","tag":"vm1","listen_port":8443,"users":[{"name":"a","uuid":"u1","alterId":0}]}]}`,
			newBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["a","b"]}}},"inbounds":[{"type":"vmess","tag":"vm1","listen_port":8443,"users":[{"name":"a","uuid":"u1","alterId":0},{"name":"b","uuid":"u2","alterId":0}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:     "vm1",
					Type:    "vmess",
					Users:   []byte(`[{"name":"a","uuid":"u1","alterId":0},{"name":"b","uuid":"u2","alterId":0}]`),
					Added:   []string{"b"},
					Removed: nil,
				},
			},
			wantStats: []string{"a", "b"},
		},
		{
			name:            "remove first user A B C to B C",
			oldBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["A","B","C"]}}},"inbounds":[{"type":"trojan","tag":"tr1","listen_port":443,"users":[{"name":"A","password":"p1"},{"name":"B","password":"p2"},{"name":"C","password":"p3"}]}]}`,
			newBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["B","C"]}}},"inbounds":[{"type":"trojan","tag":"tr1","listen_port":443,"users":[{"name":"B","password":"p2"},{"name":"C","password":"p3"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:     "tr1",
					Type:    "trojan",
					Users:   []byte(`[{"name":"B","password":"p2"},{"name":"C","password":"p3"}]`),
					Added:   nil,
					Removed: []string{"A"},
				},
			},
			wantStats: []string{"B", "C"},
		},
		{
			name:            "remove all users omits users key defaults raw to empty array",
			oldBody:         `{"inbounds":[{"type":"trojan","tag":"tr1","listen_port":443,"users":[{"name":"a","password":"p1"}]}]}`,
			newBody:         `{"inbounds":[{"type":"trojan","tag":"tr1","listen_port":443}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:     "tr1",
					Type:    "trojan",
					Users:   []byte(`[]`),
					Removed: []string{"a"},
				},
			},
			wantStatsNil: true,
		},
		{
			name:            "same name password rotation marks both added and removed",
			oldBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["u1"]}}},"inbounds":[{"type":"hysteria2","tag":"hy1","listen_port":443,"users":[{"name":"u1","password":"old"}]}]}`,
			newBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["u1"]}}},"inbounds":[{"type":"hysteria2","tag":"hy1","listen_port":443,"users":[{"name":"u1","password":"new"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:     "hy1",
					Type:    "hysteria2",
					Users:   []byte(`[{"name":"u1","password":"new"}]`),
					Added:   []string{"u1"},
					Removed: []string{"u1"},
				},
			},
			wantStats: []string{"u1"},
		},
		{
			name:            "multiple inbounds sorted by tag and users sorted",
			oldBody:         `{"inbounds":[{"type":"anytls","tag":"z-in","users":[{"name":"u2","password":"p2"}]},{"type":"tuic","tag":"a-in","users":[{"name":"u3","uuid":"id3","password":"p3"}]}]}`,
			newBody:         `{"inbounds":[{"type":"anytls","tag":"z-in","users":[{"name":"u2","password":"p2"},{"name":"u9","password":"p9"},{"name":"u1","password":"p1"}]},{"type":"tuic","tag":"a-in","users":[{"name":"u4","uuid":"id4","password":"p4"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:     "a-in",
					Type:    "tuic",
					Users:   []byte(`[{"name":"u4","uuid":"id4","password":"p4"}]`),
					Added:   []string{"u4"},
					Removed: []string{"u3"},
				},
				{
					Tag:     "z-in",
					Type:    "anytls",
					Users:   []byte(`[{"name":"u2","password":"p2"},{"name":"u9","password":"p9"},{"name":"u1","password":"p1"}]`),
					Added:   []string{"u1", "u9"},
					Removed: nil,
				},
			},
			wantStatsNil: true,
		},
		{
			name:            "reordered same users treated as unchanged",
			oldBody:         `{"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"},{"name":"b","password":"2"}]}]}`,
			newBody:         `{"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"b","password":"2"},{"name":"a","password":"1"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds:    nil,
			wantStatsNil:    true,
		},
		{
			name:            "port change returns not only with empty reason",
			oldBody:         `{"inbounds":[{"type":"vless","tag":"in1","listen_port":443,"users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:         `{"inbounds":[{"type":"vless","tag":"in1","listen_port":8443,"users":[{"name":"a","uuid":"u1"}]}]}`,
			wantOnly:        false,
			wantReasonEmpty: true,
		},
		{
			name:            "tls change returns not only with empty reason",
			oldBody:         `{"inbounds":[{"type":"vless","tag":"in1","tls":{"enabled":true,"server_name":"a.example"},"users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:         `{"inbounds":[{"type":"vless","tag":"in1","tls":{"enabled":true,"server_name":"b.example"},"users":[{"name":"a","uuid":"u1"}]}]}`,
			wantOnly:        false,
			wantReasonEmpty: true,
		},
		{
			name:            "route rule change returns not only with empty reason",
			oldBody:         `{"route":{"rules":[{"outbound":"direct"}]},"inbounds":[{"type":"vless","tag":"in1","users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:         `{"route":{"rules":[{"outbound":"block"}]},"inbounds":[{"type":"vless","tag":"in1","users":[{"name":"a","uuid":"u1"}]}]}`,
			wantOnly:        false,
			wantReasonEmpty: true,
		},
		{
			name:            "endpoints wireguard peer change returns not only with empty reason",
			oldBody:         `{"endpoints":[{"type":"wireguard","tag":"wg1","peers":[{"public_key":"k1","allowed_ips":["10.77.0.2/32"]}]}],"inbounds":[{"type":"vless","tag":"in1","users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:         `{"endpoints":[{"type":"wireguard","tag":"wg1","peers":[{"public_key":"k2","allowed_ips":["10.77.0.3/32"]}]}],"inbounds":[{"type":"vless","tag":"in1","users":[{"name":"a","uuid":"u1"}]}]}`,
			wantOnly:        false,
			wantReasonEmpty: true,
		},
		{
			name:            "v2ray_api present only in one config returns not only with empty reason",
			oldBody:         `{"inbounds":[{"type":"vless","tag":"in1","users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["a"]}}},"inbounds":[{"type":"vless","tag":"in1","users":[{"name":"a","uuid":"u1"}]}]}`,
			wantOnly:        false,
			wantReasonEmpty: true,
		},
		{
			name:           "stats.users extra name not in any Added rejected",
			oldBody:        `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["a"]}}},"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"}]}]}`,
			newBody:        `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["a","ghost"]}}},"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "v2ray_api 统计用户与入站用户不一致",
		},
		{
			name:           "stats.users missing name not in any Removed rejected",
			oldBody:        `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["a","b"]}}},"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"},{"name":"b","password":"2"}]}]}`,
			newBody:        `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["a"]}}},"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"},{"name":"b","password":"2"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "v2ray_api 统计用户与入站用户不一致",
		},
		{
			name:            "stats.users keeps original order and supports empty after delete",
			oldBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["z","a"]}}},"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"}]}]}`,
			newBody:         `{"experimental":{"v2ray_api":{"stats":{"enabled":true,"users":["z"]}}},"inbounds":[{"type":"trojan","tag":"tr1","users":[]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:     "tr1",
					Type:    "trojan",
					Users:   []byte(`[]`),
					Removed: []string{"a"},
				},
			},
			wantStats: []string{"z"},
		},
		{
			name:           "socks user change rejected with reason",
			oldBody:        `{"inbounds":[{"type":"socks","tag":"sk1","users":[{"username":"u1","password":"p1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"socks","tag":"sk1","users":[{"username":"u2","password":"p2"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "socks 入站 sk1 不支持热更新用户",
		},
		{
			name:           "http user change rejected with reason",
			oldBody:        `{"inbounds":[{"type":"http","tag":"ht1","users":[{"username":"u1","password":"p1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"http","tag":"ht1","users":[{"username":"u1","password":"p2"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "http 入站 ht1 不支持热更新用户",
		},
		{
			name:            "unchanged socks does not block trojan hot update",
			oldBody:         `{"inbounds":[{"type":"socks","tag":"sk1","users":[{"username":"u1","password":"p1"}]},{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"}]}]}`,
			newBody:         `{"inbounds":[{"type":"socks","tag":"sk1","users":[{"username":"u1","password":"p1"}]},{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"},{"name":"b","password":"2"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:   "tr1",
					Type:  "trojan",
					Users: []byte(`[{"name":"a","password":"1"},{"name":"b","password":"2"}]`),
					Added: []string{"b"},
				},
			},
			wantStatsNil: true,
		},
		{
			name:           "missing name rejected",
			oldBody:        `{"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"trojan","tag":"tr1","users":[{"password":"1"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "缺少 name",
		},
		{
			name:           "duplicate name rejected",
			oldBody:        `{"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"trojan","tag":"tr1","users":[{"name":"a","password":"1"},{"name":"a","password":"2"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "重名",
		},
		{
			name:           "shadowsocks 0 to 1 rejected",
			oldBody:        `{"inbounds":[{"type":"shadowsocks","tag":"ss1","method":"2022-blake3-aes-128-gcm","password":"srv","users":[]}]}`,
			newBody:        `{"inbounds":[{"type":"shadowsocks","tag":"ss1","method":"2022-blake3-aes-128-gcm","password":"srv","users":[{"name":"a","password":"k1"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "shadowsocks",
		},
		{
			name:           "shadowsocks 1 to 0 rejected",
			oldBody:        `{"inbounds":[{"type":"shadowsocks","tag":"ss1","method":"2022-blake3-aes-128-gcm","password":"srv","users":[{"name":"a","password":"k1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"shadowsocks","tag":"ss1","method":"2022-blake3-aes-128-gcm","password":"srv","users":[]}]}`,
			wantOnly:       false,
			wantReasonPart: "shadowsocks",
		},
		{
			name:            "shadowsocks 1 to 2 allowed",
			oldBody:         `{"inbounds":[{"type":"shadowsocks","tag":"ss1","method":"2022-blake3-aes-128-gcm","password":"srv","users":[{"name":"a","password":"k1"}]}]}`,
			newBody:         `{"inbounds":[{"type":"shadowsocks","tag":"ss1","method":"2022-blake3-aes-128-gcm","password":"srv","users":[{"name":"a","password":"k1"},{"name":"b","password":"k2"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:   "ss1",
					Type:  "shadowsocks",
					Users: []byte(`[{"name":"a","password":"k1"},{"name":"b","password":"k2"}]`),
					Added: []string{"b"},
				},
			},
			wantStatsNil: true,
		},
		{
			name:            "shadowtls paired with -ss merges into one item",
			oldBody:         `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[{"name":"a","password":"p1"}]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[{"name":"a","password":"p1"}]}]}`,
			newBody:         `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[{"name":"a","password":"p1"},{"name":"b","password":"p2"}]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[{"name":"a","password":"p1"},{"name":"b","password":"p2"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:         "st1",
					Type:        "shadowtls",
					Users:       []byte(`[{"name":"a","password":"p1"},{"name":"b","password":"p2"}]`),
					PairedTag:   "st1-ss",
					PairedUsers: []byte(`[{"name":"a","password":"p1"},{"name":"b","password":"p2"}]`),
					Added:       []string{"b"},
				},
			},
			wantStatsNil: true,
		},
		{
			name:           "shadowtls only inner -ss changed rejected",
			oldBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[{"name":"a","password":"p1"}]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[{"name":"a","password":"p1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[{"name":"a","password":"p1"}]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[{"name":"a","password":"p1"},{"name":"b","password":"p2"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "仅内层",
		},
		{
			name:           "shadowtls paired mismatched name sets rejected",
			oldBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[{"name":"a","password":"p1"}]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[{"name":"a","password":"p1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[{"name":"a","password":"p1"},{"name":"b","password":"p2"}]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[{"name":"a","password":"p1"},{"name":"c","password":"p3"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "用户名集合不一致",
		},
		{
			name:           "shadowtls paired only outer changed rejected",
			oldBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[{"name":"a","password":"p1"}]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[{"name":"a","password":"p1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[{"name":"a","password":"p2"}]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[{"name":"a","password":"p1"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "变化不一致",
		},
		{
			name:           "shadowtls new user count zero rejected",
			oldBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[{"name":"a","password":"p1"}]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[{"name":"a","password":"p1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"detour":"st1-ss","users":[]},{"type":"shadowsocks","tag":"st1-ss","listen":"127.0.0.1","password":"srv","users":[]}]}`,
			wantOnly:       false,
			wantReasonPart: "新用户数为 0",
		},
		{
			name:            "standalone shadowtls 0 to 1 allowed",
			oldBody:         `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"users":[]}]}`,
			newBody:         `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"users":[{"name":"a","password":"p1"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:   "st1",
					Type:  "shadowtls",
					Users: []byte(`[{"name":"a","password":"p1"}]`),
					Added: []string{"a"},
				},
			},
			wantStatsNil: true,
		},
		{
			name:           "standalone shadowtls 1 to 0 rejected",
			oldBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"users":[{"name":"a","password":"p1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"shadowtls","tag":"st1","version":3,"users":[]}]}`,
			wantOnly:       false,
			wantReasonPart: "新用户数为 0",
		},
		{
			name:           "vless without transport adding vision user flips kTLS",
			oldBody:        `{"inbounds":[{"type":"vless","tag":"vl1","users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"vless","tag":"vl1","users":[{"name":"a","uuid":"u1"},{"name":"b","uuid":"u2","flow":"xtls-rprx-vision"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "kTLS",
		},
		{
			name:           "vless without transport removing last vision user flips kTLS",
			oldBody:        `{"inbounds":[{"type":"vless","tag":"vl1","users":[{"name":"a","uuid":"u1"},{"name":"b","uuid":"u2","flow":"xtls-rprx-vision"}]}]}`,
			newBody:        `{"inbounds":[{"type":"vless","tag":"vl1","users":[{"name":"a","uuid":"u1"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "kTLS",
		},
		{
			name:           "vless with multiplex disabled adding vision user flips kTLS",
			oldBody:        `{"inbounds":[{"type":"vless","tag":"vl1","multiplex":{"enabled":false},"users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:        `{"inbounds":[{"type":"vless","tag":"vl1","multiplex":{"enabled":false},"users":[{"name":"a","uuid":"u1"},{"name":"b","uuid":"u2","flow":"xtls-rprx-vision"}]}]}`,
			wantOnly:       false,
			wantReasonPart: "kTLS",
		},
		{
			name:            "vless with transport adding vision user allowed",
			oldBody:         `{"inbounds":[{"type":"vless","tag":"vl1","transport":{"type":"ws","path":"/"},"users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:         `{"inbounds":[{"type":"vless","tag":"vl1","transport":{"type":"ws","path":"/"},"users":[{"name":"a","uuid":"u1"},{"name":"b","uuid":"u2","flow":"xtls-rprx-vision"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:   "vl1",
					Type:  "vless",
					Users: []byte(`[{"name":"a","uuid":"u1"},{"name":"b","uuid":"u2","flow":"xtls-rprx-vision"}]`),
					Added: []string{"b"},
				},
			},
			wantStatsNil: true,
		},
		{
			name:            "vless with multiplex enabled adding vision user allowed",
			oldBody:         `{"inbounds":[{"type":"vless","tag":"vl1","multiplex":{"enabled":true},"users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:         `{"inbounds":[{"type":"vless","tag":"vl1","multiplex":{"enabled":true},"users":[{"name":"a","uuid":"u1"},{"name":"b","uuid":"u2","flow":"xtls-rprx-vision"}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:   "vl1",
					Type:  "vless",
					Users: []byte(`[{"name":"a","uuid":"u1"},{"name":"b","uuid":"u2","flow":"xtls-rprx-vision"}]`),
					Added: []string{"b"},
				},
			},
			wantStatsNil: true,
		},
		{
			name:            "vless without transport keeping empty flow allowed",
			oldBody:         `{"inbounds":[{"type":"vless","tag":"vl1","users":[{"name":"a","uuid":"u1"}]}]}`,
			newBody:         `{"inbounds":[{"type":"vless","tag":"vl1","users":[{"name":"a","uuid":"u1"},{"name":"b","uuid":"u2","flow":""}]}]}`,
			wantOnly:        true,
			wantReasonEmpty: true,
			wantInbounds: []singboxInboundUsers{
				{
					Tag:   "vl1",
					Type:  "vless",
					Users: []byte(`[{"name":"a","uuid":"u1"},{"name":"b","uuid":"u2","flow":""}]`),
					Added: []string{"b"},
				},
			},
			wantStatsNil: true,
		},
		{
			name:            "invalid old json returns not only",
			oldBody:         `{not json`,
			newBody:         `{"inbounds":[]}`,
			wantOnly:        false,
			wantErr:         true,
			wantReasonEmpty: true,
		},
		{
			name:            "invalid new json returns not only",
			oldBody:         `{"inbounds":[]}`,
			newBody:         `{not json`,
			wantOnly:        false,
			wantErr:         true,
			wantReasonEmpty: true,
		},
		{
			name:            "json null returns not only",
			oldBody:         `null`,
			newBody:         `{"inbounds":[]}`,
			wantOnly:        false,
			wantReasonEmpty: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan, only, reason, err := singboxUserDelta([]byte(tc.oldBody), []byte(tc.newBody))
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if only != tc.wantOnly {
				t.Fatalf("only = %v, want %v (reason=%q plan=%+v)", only, tc.wantOnly, reason, plan)
			}
			if tc.wantReasonEmpty && reason != "" {
				t.Fatalf("reason = %q, want empty", reason)
			}
			if tc.wantReasonPart != "" && !strings.Contains(reason, tc.wantReasonPart) {
				t.Fatalf("reason = %q, want substring %q", reason, tc.wantReasonPart)
			}
			if !tc.wantOnly {
				return
			}
			if tc.wantStatsNil {
				if plan.StatsUsers != nil {
					t.Fatalf("StatsUsers = %#v, want nil", plan.StatsUsers)
				}
			} else if !slices.Equal(plan.StatsUsers, tc.wantStats) {
				t.Fatalf("StatsUsers = %#v, want %#v", plan.StatsUsers, tc.wantStats)
			}
			if len(plan.Inbounds) != len(tc.wantInbounds) {
				t.Fatalf("len(Inbounds) = %d, want %d: %+v", len(plan.Inbounds), len(tc.wantInbounds), plan.Inbounds)
			}
			for i, want := range tc.wantInbounds {
				got := plan.Inbounds[i]
				if got.Tag != want.Tag || got.Type != want.Type || got.PairedTag != want.PairedTag {
					t.Fatalf("Inbounds[%d] header = (%q,%q,%q), want (%q,%q,%q)", i, got.Tag, got.Type, got.PairedTag, want.Tag, want.Type, want.PairedTag)
				}
				if string(got.Users) != string(want.Users) {
					t.Fatalf("Inbounds[%d].Users = %s, want %s", i, got.Users, want.Users)
				}
				if string(got.PairedUsers) != string(want.PairedUsers) {
					t.Fatalf("Inbounds[%d].PairedUsers = %s, want %s", i, got.PairedUsers, want.PairedUsers)
				}
				if !slices.Equal(got.Added, want.Added) {
					t.Fatalf("Inbounds[%d].Added = %v, want %v", i, got.Added, want.Added)
				}
				if !slices.Equal(got.Removed, want.Removed) {
					t.Fatalf("Inbounds[%d].Removed = %v, want %v", i, got.Removed, want.Removed)
				}
			}
		})
	}
}

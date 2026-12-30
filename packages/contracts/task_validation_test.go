package contracts

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTaskPayloadRejectsSemanticBoundsBeforeDispatch(t *testing.T) {
	for _, item := range []struct{ kind, body string }{
		{ActionCoreRestart, `{"kernel":"../../bin/sh"}`},
		{ActionLiveStart, `{"seconds":301}`},
		{ActionRealityProbe, `{"targets":[]}`},
		{ActionRealityProbe, `{"targets":["example.org/path"]}`},
		{ActionPanelConfigure, `{"nonce":"one-time","port":0,"https":false}`},
		{ActionPanelCert, `{"cert_id":-1,"ip":"1.1.1.1"}`},
		{ActionACMEHTTP01, `{"token":"token","key_auth":"other.thumbprint","seconds":150,"host":"example.org"}`},
		{ActionAssetFetch, `{"upload_id":"../credential","urls":["https://github.com/a/b"],"sha256":"` + strings.Repeat("a", 64) + `","size":1,"max_size":1}`},
		{ActionHostRepair, `{"key":"net.ipv4.ip_forward","value":"1"}`},
		{TaskSubscriptionFetch, `{"credentials":{"url":"https://user:secret@example.org"},"max_bytes":100}`},
		{TaskTraceRead, `{"trace_id":"` + strings.Repeat("0", 32) + `","limit":10}`},
		{TaskCoreInstall, `{"kernel":"../../bin/sh","version":"1.0.0","arch":"amd64","artifact":{"version":"1.0.0","arch":"amd64","urls":["https://github.com/a/b"],"sha256":"` + strings.Repeat("a", 64) + `"}}`},
	} {
		if err := ValidateTaskPayload(item.kind, 1, json.RawMessage(item.body)); err == nil {
			t.Fatalf("accepted invalid %s", item.kind)
		}
	}
	for _, item := range []struct{ kind, body string }{
		{ActionLiveStart, `{"seconds":60}`},
		{ActionPanelConfigure, `{"nonce":"one-time","port":18276,"https":false}`},
		{ActionACMEHTTP01, `{"token":"token","key_auth":"token.thumbprint","seconds":150,"host":"1.1.1.1"}`},
		{ActionHostRepair, `{"key":"dns.recheck","value":"read"}`},
		{TaskSubscriptionFetch, `{"credentials":{"url":"https://example.org/sub?token=secret"},"max_bytes":1024}`},
		{TaskTraceRead, `{"trace_id":"0123456789abcdef0123456789abcdef","limit":10}`},
	} {
		if err := ValidateTaskPayload(item.kind, 1, json.RawMessage(item.body)); err != nil {
			t.Fatalf("rejected valid %s: %v", item.kind, err)
		}
	}
}

func TestHostRepairTaskValidation(t *testing.T) {
	if err := validateTaskRequest((*HostRepairTask)(nil)); err == nil {
		t.Fatal("accepted nil *HostRepairTask")
	}

	cases := []struct {
		name    string
		key     string
		value   string
		wantErr bool
	}{
		// 既有与新增 TCP 调优白名单正例
		{name: "valid tcp_congestion_control bbr", key: "net.ipv4.tcp_congestion_control", value: "bbr"},
		{name: "valid tcp_congestion_control cubic", key: "net.ipv4.tcp_congestion_control", value: "cubic"},
		{name: "valid default_qdisc fq", key: "net.core.default_qdisc", value: "fq"},
		{name: "valid default_qdisc fq_codel", key: "net.core.default_qdisc", value: "fq_codel"},
		{name: "valid rmem_max 16777216", key: "net.core.rmem_max", value: "16777216"},
		{name: "valid rmem_max 8388608", key: "net.core.rmem_max", value: "8388608"},
		{name: "valid rmem_max 212992", key: "net.core.rmem_max", value: "212992"},
		{name: "valid wmem_max 16777216", key: "net.core.wmem_max", value: "16777216"},
		{name: "valid wmem_max 8388608", key: "net.core.wmem_max", value: "8388608"},
		{name: "valid wmem_max 212992", key: "net.core.wmem_max", value: "212992"},
		{name: "valid tcp_slow_start_after_idle 0", key: "net.ipv4.tcp_slow_start_after_idle", value: "0"},
		{name: "valid tcp_slow_start_after_idle 1", key: "net.ipv4.tcp_slow_start_after_idle", value: "1"},
		{name: "valid tcp_mtu_probing 1", key: "net.ipv4.tcp_mtu_probing", value: "1"},
		{name: "valid tcp_fastopen 3", key: "net.ipv4.tcp_fastopen", value: "3"},
		{name: "valid tcp_notsent_lowat 16384", key: "net.ipv4.tcp_notsent_lowat", value: "16384"},
		{name: "valid tcp_notsent_lowat 4294967295", key: "net.ipv4.tcp_notsent_lowat", value: "4294967295"},
		{name: "valid tcp_tw_reuse 1", key: "net.ipv4.tcp_tw_reuse", value: "1"},
		{name: "valid tcp_tw_reuse 2", key: "net.ipv4.tcp_tw_reuse", value: "2"},
		{name: "valid dns.resolvers public", key: "dns.resolvers", value: "public"},
		{name: "valid dns.recheck read", key: "dns.recheck", value: "read"},

		// 空键 / 空值
		{name: "empty key with valid value", key: "", value: "bbr", wantErr: true},
		{name: "empty key and value", key: "", value: "", wantErr: true},
		{name: "empty value for dns.recheck", key: "dns.recheck", value: "", wantErr: true},
		{name: "empty value for default_qdisc", key: "net.core.default_qdisc", value: "", wantErr: true},

		// 非白名单键与路径穿越
		{name: "unlisted sysctl key", key: "net.ipv4.ip_forward", value: "1", wantErr: true},
		{name: "core_pattern key", key: "kernel.core_pattern", value: "|/bin/sh", wantErr: true},
		{name: "path traversal key", key: "../etc/passwd", value: "read", wantErr: true},
		{name: "slash in key", key: "net.ipv4/tcp_congestion_control", value: "bbr", wantErr: true},
		{name: "double dot in key", key: "dns..recheck", value: "read", wantErr: true},
		{name: "backslash in key", key: `dns.\recheck`, value: "read", wantErr: true},

		// 跨键错配值与非法值
		{name: "mismatched value for tcp_congestion_control", key: "net.ipv4.tcp_congestion_control", value: "fq", wantErr: true},
		{name: "mismatched value for dns.recheck", key: "dns.recheck", value: "public", wantErr: true},
		{name: "mismatched value for dns.resolvers", key: "dns.resolvers", value: "read", wantErr: true},
		{name: "invalid rmem_max", key: "net.core.rmem_max", value: "33554432", wantErr: true},
		{name: "zero wmem_max", key: "net.core.wmem_max", value: "0", wantErr: true},
		{name: "invalid tcp_slow_start_after_idle", key: "net.ipv4.tcp_slow_start_after_idle", value: "2", wantErr: true},
		{name: "invalid tcp_mtu_probing", key: "net.ipv4.tcp_mtu_probing", value: "3", wantErr: true},
		{name: "invalid tcp_fastopen", key: "net.ipv4.tcp_fastopen", value: "2", wantErr: true},
		{name: "invalid tcp_notsent_lowat", key: "net.ipv4.tcp_notsent_lowat", value: "1024", wantErr: true},
		{name: "invalid tcp_tw_reuse", key: "net.ipv4.tcp_tw_reuse", value: "3", wantErr: true},

		// 脏值（含 \r / \n / \x00）
		{name: "newline in value", key: "net.ipv4.tcp_congestion_control", value: "bbr\n", wantErr: true},
		{name: "carriage return in value", key: "net.ipv4.tcp_congestion_control", value: "bbr\r", wantErr: true},
		{name: "nul byte in value", key: "net.ipv4.tcp_congestion_control", value: "bbr\x00", wantErr: true},
		{name: "crlf in dns.recheck value", key: "dns.recheck", value: "read\r\n", wantErr: true},
		{name: "nul byte in key", key: "dns.recheck\x00", value: "read", wantErr: true},
		{name: "newline in key", key: "dns.recheck\n", value: "read", wantErr: true},

		// 空白填充与大小写不匹配
		{name: "leading space in key", key: " dns.recheck", value: "read", wantErr: true},
		{name: "leading space in value", key: "dns.recheck", value: " read", wantErr: true},
		{name: "trailing space in value", key: "dns.recheck", value: "read ", wantErr: true},
		{name: "uppercase value read", key: "dns.recheck", value: "READ", wantErr: true},
		{name: "uppercase value bbr", key: "net.ipv4.tcp_congestion_control", value: "BBR", wantErr: true},

		// 超长边界
		{name: "overlong key", key: strings.Repeat("a", 65), value: "bbr", wantErr: true},
		{name: "overlong value", key: "dns.recheck", value: strings.Repeat("r", 65), wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &HostRepairTask{Key: tc.key, Value: tc.value}
			err := validateTaskRequest(req)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateTaskRequest(%+v) err = %v, wantErr = %v", req, err, tc.wantErr)
			}
			raw, marshalErr := json.Marshal(req)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			payloadErr := ValidateTaskPayload(ActionHostRepair, TaskVersion, raw)
			if (payloadErr != nil) != tc.wantErr {
				t.Fatalf("ValidateTaskPayload(%s) err = %v, wantErr = %v", raw, payloadErr, tc.wantErr)
			}
		})
	}

	for _, raw := range []string{
		`null`,
		`{}`,
		`{"key":"dns.recheck","value":"read","extra":1}`,
	} {
		if err := ValidateTaskPayload(ActionHostRepair, TaskVersion, json.RawMessage(raw)); err == nil {
			t.Fatalf("ValidateTaskPayload accepted malformed host.repair json: %s", raw)
		}
	}
}

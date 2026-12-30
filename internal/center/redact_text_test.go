package center

import (
	"strings"
	"testing"
)

func TestRedactTextSecretsAndStats(t *testing.T) {
	parallelTest(t)

	secretCases := []struct {
		name   string
		input  string
		secret string
		want   string
	}{
		{
			name:   "json_password",
			input:  `{"password":"p@ss"}`,
			secret: "p@ss",
			want:   `{"password":"<redacted>"}`,
		},
		{
			name:   "json_nested_spaced",
			input:  `{"node_password": "secret-val", "count": 3}`,
			secret: "secret-val",
			want:   `{"node_password": "<redacted>", "count": 3}`,
		},
		{
			name:   "node_password_eq",
			input:  `node_password=abc`,
			secret: "abc",
			want:   `node_password=<redacted>`,
		},
		{
			name:   "socks5_password_colon",
			input:  `socks5_password: abc`,
			secret: "abc",
			want:   `socks5_password: <redacted>`,
		},
		{
			name:   "sub_token_eq",
			input:  `sub_token=xyz`,
			secret: "xyz",
			want:   `sub_token=<redacted>`,
		},
		{
			name:   "api_key_eq",
			input:  `api_key=sk-1`,
			secret: "sk-1",
			want:   `api_key=<redacted>`,
		},
		{
			name:   "authorization_bearer",
			input:  `Authorization: Bearer abc.def`,
			secret: "abc.def",
			want:   `Authorization: Bearer <redacted>`,
		},
		{
			name:   "bare_bearer",
			input:  `Bearer tok-98765`,
			secret: "tok-98765",
			want:   `Bearer <redacted>`,
		},
		{
			name:   "uuid_eq",
			input:  `uuid=550e8400-e29b-41d4-a716-446655440000`,
			secret: "550e8400-e29b-41d4-a716-446655440000",
			want:   `uuid=<redacted>`,
		},
		{
			name:   "private_key_quoted",
			input:  `private_key="my-priv-key"`,
			secret: "my-priv-key",
			want:   `private_key="<redacted>"`,
		},
	}

	for _, tc := range secretCases {
		t.Run(tc.name, func(t *testing.T) {
			got := redactText(tc.input)
			if strings.Contains(got, tc.secret) {
				t.Fatalf("secret %q leaked in %q (input=%q)", tc.secret, got, tc.input)
			}
			if tc.want != "" && got != tc.want {
				t.Fatalf("redactText(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}

	statCases := []string{
		`prompt_tokens=12`,
		`pass_rate=0.9`,
		`tokens: 34`,
		`{"prompt_tokens":12,"pass_rate":0.9,"tokens":34}`,
	}
	for _, input := range statCases {
		t.Run("preserve_stat_"+input, func(t *testing.T) {
			if got := redactText(input); got != input {
				t.Fatalf("stat field altered: redactText(%q) = %q", input, got)
			}
		})
	}

	t.Run("judge_message_strips_raw_key_before_redact", func(t *testing.T) {
		rawKey := "token=full-secret-suffix-999"
		event := "upstream echoed " + rawKey + " in error"
		msg := buildJudgeUserMessage(event, rawKey)
		if strings.Contains(msg, "full-secret-suffix-999") || strings.Contains(msg, "token=<redacted>") {
			t.Fatalf("expected raw key stripped before redactText, got %q", msg)
		}
		if !strings.Contains(msg, `\u003credacted\u003e`) {
			t.Fatalf("expected JSON-escaped <redacted> marker in %q", msg)
		}
	})
}

func TestRedactTextCamelCaseAndBearerColon(t *testing.T) {
	parallelTest(t)

	secretCases := []struct {
		name    string
		input   string
		secrets []string
		want    string
	}{
		{
			name:    "nodePassword_eq",
			input:   `nodePassword=abc`,
			secrets: []string{"abc"},
			want:    `nodePassword=<redacted>`,
		},
		{
			name:    "subToken_colon",
			input:   `subToken: abc`,
			secrets: []string{"abc"},
			want:    `subToken: <redacted>`,
		},
		{
			name:    "json_accessToken",
			input:   `"accessToken":"abc"`,
			secrets: []string{"abc"},
			want:    `"accessToken":"<redacted>"`,
		},
		{
			name:    "socks5Password_eq",
			input:   `socks5Password=abc`,
			secrets: []string{"abc"},
			want:    `socks5Password=<redacted>`,
		},
		{
			name:    "clientSecret_colon",
			input:   `clientSecret: abc`,
			secrets: []string{"abc"},
			want:    `clientSecret: <redacted>`,
		},
		{
			name:    "json_apiKey",
			input:   `"apiKey": "abc"`,
			secrets: []string{"abc"},
			want:    `"apiKey": "<redacted>"`,
		},
		{
			name:    "privateKey_eq",
			input:   `privateKey=abc`,
			secrets: []string{"abc"},
			want:    `privateKey=<redacted>`,
		},
		{
			name:    "authorization_bearer_colon",
			input:   `Authorization: Bearer id:secret`,
			secrets: []string{"id", "secret"},
			want:    `Authorization: Bearer <redacted>`,
		},
		{
			name:    "acronym_DBPassword_eq",
			input:   `DBPassword=abc`,
			secrets: []string{"abc"},
			want:    `DBPassword=<redacted>`,
		},
		{
			name:    "prefixed_myApiKey_colon",
			input:   `myApiKey: abc`,
			secrets: []string{"abc"},
			want:    `myApiKey: <redacted>`,
		},
		{
			name:    "prefixed_underscore_node_accessToken",
			input:   `node_accessToken=abc`,
			secrets: []string{"abc"},
			want:    `node_accessToken=<redacted>`,
		},
		{
			name:    "acronym_DBApiKey_eq",
			input:   `DBApiKey=abc`,
			secrets: []string{"abc"},
			want:    `DBApiKey=<redacted>`,
		},
	}

	for _, tc := range secretCases {
		t.Run(tc.name, func(t *testing.T) {
			got := redactText(tc.input)
			for _, secret := range tc.secrets {
				if strings.Contains(got, secret) {
					t.Fatalf("secret %q leaked in %q (input=%q)", secret, got, tc.input)
				}
			}
			if got != tc.want {
				t.Fatalf("redactText(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}

	negativeCases := []string{
		`prompt_tokens: 12`,
		`total_tokens=30`,
		`max_tokens: 100`,
		`pass_rate=0.9`,
		`passed: true`,
		`author: x`,
		`bypass_count=3`,
		`tokenizer: cl100k`,
		`promptTokens: 12`,
		`bypass=1`,
		`BYPASS=1`,
		`compass: north`,
		`oauth: false`,
	}
	for _, input := range negativeCases {
		t.Run("preserve_"+input, func(t *testing.T) {
			if got := redactText(input); got != input {
				t.Fatalf("non-secret field altered: redactText(%q) = %q", input, got)
			}
		})
	}
}

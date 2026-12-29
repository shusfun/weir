package protection

import (
	"encoding/json"
	"testing"

	"github.com/shusfun/weir/internal/accountsecurity"
)

func TestTightenRejectsCorruptJSONValues(t *testing.T) {
	policy := Default()

	cases := []struct {
		name  string
		field string
		old   string
		raw   string
	}{
		{"lower_is_stricter_bad_old", "mail_ip_hour", "{bad", "10"},
		{"lower_is_stricter_bad_raw", "mail_ip_hour", "30", "{bad"},
		{"higher_is_stricter_bad_old", "human_pow_cost", "{bad", "4000"},
		{"higher_is_stricter_bad_raw", "human_pow_cost", "2000", "{bad"},
		{"deny_list_bad_old", "email_deny_suffixes", "{bad", `["@abuse.example"]`},
		{"deny_list_bad_raw", "email_deny_suffixes", `[]`, "{bad"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vals := accountsecurity.DefaultPolicy().Values()
			vals[tc.field] = json.RawMessage(tc.old)
			if _, err := Tighten(vals, tc.field, json.RawMessage(tc.raw), policy); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

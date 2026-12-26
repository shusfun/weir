package model_test

import (
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/kernelconf/model"
)

func TestValidateOutboundProfileRequiresEndpointForVMessAndAnyTLS(t *testing.T) {
	cases := []struct {
		name    string
		out     model.Outbound
		wantErr string
	}{
		{"vmess-empty-address", model.Outbound{Protocol: "vmess", Address: "", Port: 443, Username: sampleUUID}, "vmess outbound requires address"},
		{"vmess-blank-address", model.Outbound{Protocol: "vmess", Address: "  ", Port: 443, Username: sampleUUID}, "vmess outbound requires address"},
		{"vmess-port-zero", model.Outbound{Protocol: "vmess", Address: "a.example", Port: 0, Username: sampleUUID}, "vmess outbound requires valid port"},
		{"vmess-port-high", model.Outbound{Protocol: "vmess", Address: "a.example", Port: 65536, Username: sampleUUID}, "vmess outbound requires valid port"},
		{"anytls-empty-address", model.Outbound{Protocol: "anytls", Address: "", Port: 443, Password: "pw"}, "anytls outbound requires address"},
		{"anytls-blank-address", model.Outbound{Protocol: "anytls", Address: "  ", Port: 443, Password: "pw"}, "anytls outbound requires address"},
		{"anytls-port-zero", model.Outbound{Protocol: "anytls", Address: "a.example", Port: 0, Password: "pw"}, "anytls outbound requires valid port"},
		{"anytls-port-high", model.Outbound{Protocol: "anytls", Address: "a.example", Port: 65536, Password: "pw"}, "anytls outbound requires valid port"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := model.ValidateOutboundProfile(tc.out)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ValidateOutboundProfile(%+v) err = %v, want substring %q", tc.out, err, tc.wantErr)
			}
		})
	}
}

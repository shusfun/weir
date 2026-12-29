package contracts

import (
	"strings"
	"testing"
)

func TestDecodeCertificateBindingRejectsInvalidJSON(t *testing.T) {
	_, err := DecodeCertificateBinding(map[string]any{
		"certificate_id": 1,
		"inbounds":       "not-a-slice",
	})
	if err == nil {
		t.Fatal("expected error for invalid certificate binding payload")
	}
	if !strings.Contains(err.Error(), "invalid_certificate_binding") {
		t.Fatalf("unexpected error: %v", err)
	}
}

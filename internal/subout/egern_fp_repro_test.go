package subout

import (
	"strings"
	"testing"
)

func TestEgernDefaultChromeFingerprintAllowedWithWarning(t *testing.T) {
	items := []Item{
		{Link: "trojan://secret@198.51.100.1:443?security=tls&sni=example.com&fp=chrome#TR-Chrome", Ref: "node:1", Direct: true, Auto: true},
	}
	b, _, report, err := RenderPlanDetailed(items, "egern", &Plan{})
	if err != nil {
		t.Fatalf("default fp=chrome must not exclude node in Egern: err=%v report=%+v", err, report)
	}
	if len(report.ExcludedNodes) != 0 || report.IncludedNodes != 1 {
		t.Fatalf("expected node included, got report=%+v body=%s", report, b)
	}
	if strings.Contains(string(b), "fingerprint") {
		t.Fatalf("Egern output must not emit unsupported client fingerprint field: %s", b)
	}
	foundWarn := false
	for _, w := range report.Warnings {
		if strings.Contains(w.Reason, "Egern 不支持 TLS 指纹") {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("expected warning mentioning 'Egern 不支持 TLS 指纹', got %+v", report.Warnings)
	}
}

func TestEgernExplicitNonDefaultFingerprintRejected(t *testing.T) {
	items := []Item{
		{Link: "trojan://secret@198.51.100.1:443?security=tls&sni=example.com&fp=firefox#TR-Firefox", Ref: "node:1", Direct: true, Auto: true},
	}
	_, _, report, err := RenderPlanDetailed(items, "egern", &Plan{})
	if err == nil || len(report.ExcludedNodes) != 1 {
		t.Fatalf("explicit non-default fp=firefox must be rejected in Egern: err=%v report=%+v", err, report)
	}
}

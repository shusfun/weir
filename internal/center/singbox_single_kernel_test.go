package center

import (
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/certificate"
)

func TestSingboxSingleKernelConvergence(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	gid := int(g.id)

	// 常规协议节点默认落在 sing-box，单 Gate 全部启用节点均在 sing-box 上时只起 sing-box 且无 Bridge。
	for _, preset := range []string{"vless-reality", "hysteria2", "ss2022"} {
		p, ok, pErr := s.findPresetByID(ctx, preset)
		if pErr != nil || !ok {
			t.Fatalf("preset %s not found: ok=%v err=%v", preset, ok, pErr)
		}
		if p.Kernel != "sing-box" {
			t.Fatalf("preset %s kernel = %q, want sing-box", preset, p.Kernel)
		}
		n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
			"gate_id":    gid,
			"preset":     preset,
			"skip_probe": true,
		}, 200)
		if n["kernel"] != "sing-box" {
			t.Fatalf("created node for preset %s has kernel = %v, want sing-box", preset, n["kernel"])
		}
	}

	gate := s.Store.Ent.Gate.GetX(ctx, gid)
	cfg, err := s.compileGateConfig(ctx, gate)
	if err != nil {
		t.Fatalf("compileGateConfig failed: %v", err)
	}
	if len(cfg.Kernels) != 1 {
		t.Fatalf("expected only sing-box kernel, got %+v", cfg.Kernels)
	}
	if _, ok := cfg.Kernels["sing-box"]; !ok {
		t.Fatalf("expected sing-box in cfg.Kernels, got %+v", cfg.Kernels)
	}
	if len(cfg.Bridges) != 0 {
		t.Fatalf("expected no bridges for single sing-box kernel, got %+v", cfg.Bridges)
	}

	// Xray 独占能力（xhttp）仍落在 xray。
	xp, ok, xErr := s.findPresetByID(ctx, "vless-xhttp-tls")
	if xErr != nil || !ok {
		t.Fatalf("preset vless-xhttp-tls not found: ok=%v err=%v", ok, xErr)
	}
	if xp.Kernel != "xray" {
		t.Fatalf("preset vless-xhttp-tls kernel = %q, want xray", xp.Kernel)
	}
	cert := s.Store.Ent.Certificate.Create().SetName("xhttp cert").SetDomain("xhttp.example.test").SetSource(certificate.SourceUpload).SetCertPem("").SetKeyPem("").SetNotAfter(time.Now().Add(time.Hour)).SaveX(ctx)
	xn := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id":    gid,
		"preset":     "vless-xhttp-tls",
		"cert_id":    cert.ID,
		"skip_probe": true,
	}, 200)
	if xn["kernel"] != "xray" {
		t.Fatalf("created node for vless-xhttp-tls has kernel = %v, want xray", xn["kernel"])
	}
}

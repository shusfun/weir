package center

import "testing"

func TestPresetFieldsAlwaysAnArray(t *testing.T) {
	parallelTest(t)
	_, admin, _ := setupGate(t)
	list := mustJSON(t, admin, "GET", "/api/v1/admin/presets", nil, 200)["items"].([]any)
	if len(list) != 15 {
		t.Fatalf("expected 15 presets, got %d", len(list))
	}
	foundHU := false
	for _, v := range list {
		p := v.(map[string]any)
		if _, ok := p["fields"].([]any); !ok {
			t.Errorf("%s fields is not an array", p["id"])
		}
		if p["id"] == "vless-httpupgrade-tls" {
			foundHU = true
		}
	}
	if !foundHU {
		t.Fatal("missing vless-httpupgrade-tls preset")
	}
}

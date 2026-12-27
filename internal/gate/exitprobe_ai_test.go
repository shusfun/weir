package gate

import "testing"

func TestExitProbeAIProbeRequested(t *testing.T) {
	cases := []struct {
		name    string
		payload map[string]any
		want    bool
	}{
		{"bool true", map[string]any{"ai_probe": true}, true},
		{"bool false", map[string]any{"ai_probe": false}, false},
		{"string true", map[string]any{"ai_probe": "true"}, false},
		{"int 1", map[string]any{"ai_probe": 1}, false},
		{"float 1", map[string]any{"ai_probe": float64(1)}, false},
		{"nil value", map[string]any{"ai_probe": nil}, false},
		{"missing key", map[string]any{"address": "203.0.113.1"}, false},
		{"nil map", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := aiProbeRequested(tc.payload); got != tc.want {
				t.Fatalf("aiProbeRequested(%v) = %v, want %v", tc.payload, got, tc.want)
			}
		})
	}
}

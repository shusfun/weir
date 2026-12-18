package center

import (
	"testing"
	"time"
)

func TestOnboardingPersistsValidatedProgress(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)
	path := "/api/v1/admin/onboarding"
	initial := mustJSON(t, admin, "GET", path, nil, 200)
	if initial["dismissed"] != false || len(initial["completed"].([]any)) != 0 || initial["updated_at"] != "" {
		t.Fatal(initial)
	}
	mustJSON(t, admin, "PUT", path, map[string]any{"dismissed": nil}, 422)
	mustJSON(t, admin, "PUT", path, map[string]any{"dismissed": true}, 200)
	mustJSON(t, admin, "PUT", path, map[string]any{"completed": []string{"gate", "brand", "gate", "unknown"}, "updated_at": "ignored"}, 200)
	saved := mustJSON(t, admin, "GET", path, nil, 200)
	steps := saved["completed"].([]any)
	_, err := time.Parse(time.RFC3339Nano, saved["updated_at"].(string))
	if saved["dismissed"] != true || len(steps) != 2 || steps[0] != "brand" || steps[1] != "gate" || err != nil {
		t.Fatal(saved, err)
	}
	reset := mustJSON(t, admin, "PUT", path, map[string]any{"completed": []string{}}, 200)
	if len(reset["completed"].([]any)) != 0 {
		t.Fatal(reset)
	}
}

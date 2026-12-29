package center

import (
	"context"
	"errors"
	"testing"
)

func TestCustomEntriesRevisionUnchangedOnCheckFailed(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	setTestCenterOrigin(t, s, testCenterOrigin)
	ctx := t.Context()
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "vless-reality", "skip_probe": true}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "revcheck@example.test", "password": "RevCheck2026", "all_nodes": true}, 200)
	uid := int(u["id"].(float64))
	owner := login(t, s, "revcheck@example.test", "RevCheck2026")
	s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) { return "checker", "rev-test", nil }
	fail := false
	s.hooks.subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) {
		if fail {
			return []byte("invalid candidate test"), errors.New("exit status 1")
		}
		return nil, nil
	}

	root := "/api/v1/proxy/custom"
	view := mustJSON(t, owner, "POST", root+"/append", map[string]any{"revision": 0, "source": "example.com", "target": "direct"}, 200)
	rows := view["custom"].(map[string]any)["entries"].([]any)
	entryID := rows[0].(map[string]any)["id"].(string)

	before := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
	if before.Revision != 1 || before.Custom.Revision != 1 {
		t.Fatalf("unexpected initial revisions: policy=%d custom=%d", before.Revision, before.Custom.Revision)
	}

	fail = true
	mustJSON(t, owner, "PATCH", root+"/entries/"+entryID, map[string]any{"revision": before.Revision, "value": "failed.example"}, 422)

	after := mustLoadPolicy(t, s.Store.Ent.User.GetX(ctx, uid))
	if after.Custom.Pending == nil {
		t.Fatalf("expected Pending to be stored when check fails")
	}
	if after.Custom.Check == nil || after.Custom.Check.Status != "failed" {
		t.Fatalf("expected failed check status, got %+v", after.Custom.Check)
	}
	if after.Revision != before.Revision {
		t.Fatalf("Policy.Revision incremented on check failure: before=%d after=%d", before.Revision, after.Revision)
	}
	if after.Custom.Revision != before.Custom.Revision {
		t.Fatalf("Custom.Revision incremented on check failure: before=%d after=%d", before.Custom.Revision, after.Custom.Revision)
	}
}

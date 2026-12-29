package center

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestRestartWindowApplyNowContractFixture 校验 POST /api/v1/admin/gates/:id/restart-window/apply-now
// 的真实 JSON 响应与控制台共享夹具 apps/console/test/fixtures/restart-window-apply-now.json 结构一致。
//
// 重新生成夹具方式：
//
//	UPDATE_RESTART_WINDOW_FIXTURE=1 GOMEMLIMIT=8GiB GOTOOLCHAIN=local \
//	  go test ./internal/center/ -run '^TestRestartWindowApplyNowContractFixture$'
func TestRestartWindowApplyNowContractFixture(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	g := pairFakeGate(t, admin)
	gid := int(g.id)
	rev, err := s.bumpGate(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := s.saveRestartHold(ctx, gid, restartHold{
		Revision:   rev,
		Since:      now.Add(-time.Minute),
		Deadline:   now.Add(10 * time.Minute),
		Kind:       gateChangeRestart,
		Reason:     restartHoldReason,
		Observable: true,
	}); err != nil {
		t.Fatal(err)
	}

	w := admin.do("POST", "/api/v1/admin/gates/"+itoa(gid)+"/restart-window/apply-now", nil, nil)
	if w.Code != 200 {
		t.Fatalf("apply-now status = %d body = %s", w.Code, w.Body.String())
	}

	var got restartWindowApplyNowResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode apply-now response: %v raw=%s", err, w.Body.String())
	}
	if got.GateID != gid || got.Revision != rev || !got.Released {
		t.Fatalf("unexpected apply-now response: %+v", got)
	}

	fixturePath := filepath.Join("..", "..", "apps", "console", "test", "fixtures", "restart-window-apply-now.json")
	formatted, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	formatted = append(formatted, '\n')

	if os.Getenv("UPDATE_RESTART_WINDOW_FIXTURE") == "1" {
		if err := os.MkdirAll(filepath.Dir(fixturePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fixturePath, formatted, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	wantRaw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture %s: %v (run with UPDATE_RESTART_WINDOW_FIXTURE=1 to generate)", fixturePath, err)
	}
	var gotMap, wantMap map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &gotMap); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(wantRaw, &wantMap); err != nil {
		t.Fatalf("decode fixture %s: %v", fixturePath, err)
	}
	gotKeys := sortedAnyMapKeys(gotMap)
	wantKeys := sortedAnyMapKeys(wantMap)
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("apply-now response keys = %v, fixture keys = %v", gotKeys, wantKeys)
	}
	if string(formatted) != string(wantRaw) {
		t.Fatalf("apply-now response fixture drifted:\ngot:\n%s\nwant:\n%s\n(run with UPDATE_RESTART_WINDOW_FIXTURE=1 to update)", formatted, wantRaw)
	}
}

func sortedAnyMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

package center

import (
	"context"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

func TestBatch2EPurityTypeRankUnknownAfterHosting(t *testing.T) {
	hosting := purityTypeRank("hosting")
	for _, unknown := range []string{"", "unknown", "datacenter_custom"} {
		if got := purityTypeRank(unknown); got <= hosting {
			t.Fatalf("purityTypeRank(%q) = %d, want > hosting (%d)", unknown, got, hosting)
		}
	}
}

func TestBatch2EPurityFormatSummaryUsesChineseUnknown(t *testing.T) {
	ei := advisorExitInfo{
		exit:   &ent.Exit{ID: 1, Kind: "socks5"},
		purity: &contracts.ExitPurity{Risk: "", Type: "unknown"},
	}
	summary := formatExitSummary(ei)
	if strings.Contains(summary, "unknown") || !strings.Contains(summary, "未知") {
		t.Fatalf("formatExitSummary = %q, want 未知 instead of unknown", summary)
	}
}

func TestBatch2ECustomEntryUnknownTargetReturns422(t *testing.T) {
	s, admin, g := setupGate(t)
	setTestCenterOrigin(t, s, testCenterOrigin)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": int(g.id), "preset": "vless-reality", "skip_probe": true}, 200)
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "repro-target@example.test", "password": "Target2026", "all_nodes": true}, 200)
	_ = u
	owner := login(t, s, "repro-target@example.test", "Target2026")
	s.hooks.subCheckBinary = func(*Server, context.Context, string) (string, string, error) { return "checker", "repro", nil }
	s.hooks.subCheckRun = func(context.Context, string, string, string, []byte) ([]byte, error) { return nil, nil }

	view := mustJSON(t, owner, "POST", "/api/v1/proxy/custom/append", map[string]any{"revision": 0, "source": "example.com", "target": "direct"}, 200)
	entryID := view["custom"].(map[string]any)["entries"].([]any)[0].(map[string]any)["id"].(string)
	resp := owner.do("PATCH", "/api/v1/proxy/custom/entries/"+entryID, map[string]any{"revision": 1, "target": "bogus-target"}, nil)
	if resp.Code != 422 {
		t.Fatalf("PATCH unknown target status = %d body=%s, want 422", resp.Code, resp.Body.String())
	}
	body := resp.Body.String()
	if !strings.Contains(body, "invalid_rule_target") || !strings.Contains(body, "不支持") {
		t.Fatalf("PATCH unknown target body = %s, want invalid_rule_target with Chinese detail", body)
	}
}

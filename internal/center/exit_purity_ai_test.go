package center

import (
	"reflect"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/geoip"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAIProbeApplyProbeFields(t *testing.T) {
	t.Run("filters unknown providers and keeps valid statuses", func(t *testing.T) {
		var p exitProbe
		applyProbeFields(&p, map[string]any{
			"ai": map[string]any{
				"openai":    "reachable",
				"anthropic": "geo_blocked",
				"google":    "cf_challenge",
				"evil":      "reachable",
			},
		})
		want := map[string]string{
			contracts.AIProviderOpenAI:    contracts.AIProbeReachable,
			contracts.AIProviderAnthropic: contracts.AIProbeGeoBlocked,
			contracts.AIProviderGoogle:    contracts.AIProbeCFChallenge,
		}
		if !reflect.DeepEqual(p.AI, want) {
			t.Fatalf("p.AI = %v, want %v", p.AI, want)
		}
	})

	t.Run("drops invalid status values and non-string entries", func(t *testing.T) {
		var p exitProbe
		applyProbeFields(&p, map[string]any{
			"ai": map[string]any{
				"openai":    "unreachable",
				"anthropic": "bogus",
				"google":    123,
				"extra":     "unknown",
			},
		})
		want := map[string]string{
			contracts.AIProviderOpenAI: contracts.AIProbeUnreachable,
		}
		if !reflect.DeepEqual(p.AI, want) {
			t.Fatalf("p.AI = %v, want %v", p.AI, want)
		}
	})

	t.Run("leaves AI nil when missing or all invalid", func(t *testing.T) {
		for _, res := range []map[string]any{
			{},
			{"ai": "not-a-map"},
			{"ai": map[string]any{"anthropic": "invalid", "evil": "reachable"}},
		} {
			var p exitProbe
			applyProbeFields(&p, res)
			if p.AI != nil {
				t.Fatalf("res=%v: p.AI = %v, want nil", res, p.AI)
			}
		}
	})
}

func TestAIProbeExitPurityWithResults(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	s.GeoDB = fakeGeo{
		"198.51.100.88": geoip.Location{IP: "198.51.100.88", Country: "JP", ASN: 16509, Org: "Amazon Data Services"},
	}
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "address": "203.0.113.9", "port": 1080, "password": "secret"}, 200)
	eid := int(ex["id"].(float64))

	var seenPayload map[string]any
	g.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(a contracts.Action) contracts.ActionResult {
			seenPayload = a.Payload
			return contracts.ActionResult{OK: true, Result: map[string]any{
				"latency_ms": 11,
				"exit_ip":    "198.51.100.88",
				"udp":        true,
				"ai": map[string]any{
					"openai":    contracts.AIProbeReachable,
					"anthropic": contracts.AIProbeGeoBlocked,
					"google":    contracts.AIProbeCFChallenge,
					"evil":      contracts.AIProbeReachable,
				},
			}}
		},
	})

	res := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/purity", nil, 200)
	if seenPayload["ai_probe"] != true {
		t.Fatalf("gate payload ai_probe = %v, want true (full payload: %v)", seenPayload["ai_probe"], seenPayload)
	}
	if res["openai_ok"] != true || res["claude_ok"] != false || res["google_ok"] != false {
		t.Fatalf("purity AI ok = (openai:%v claude:%v google:%v), want (true false false)", res["openai_ok"], res["claude_ok"], res["google_ok"])
	}
	if res["openai_status"] != contracts.AIProbeReachable || res["claude_status"] != contracts.AIProbeGeoBlocked || res["google_status"] != contracts.AIProbeCFChallenge {
		t.Fatalf("purity AI status = (openai:%v claude:%v google:%v)", res["openai_status"], res["claude_status"], res["google_status"])
	}
	if errs, _ := res["errors"].([]any); len(errs) != 0 {
		t.Fatalf("purity errors = %v, want empty", errs)
	}

	cached, err := s.cachedExitPurity(t.Context(), eid)
	if err != nil || cached == nil {
		t.Fatalf("cachedExitPurity = %+v, %v", cached, err)
	}
	if cached.OpenAIOK == nil || !*cached.OpenAIOK ||
		cached.ClaudeOK == nil || *cached.ClaudeOK ||
		cached.GoogleOK == nil || *cached.GoogleOK {
		t.Fatalf("cached AI ok = (%v, %v, %v), want (true, false, false)", cached.OpenAIOK, cached.ClaudeOK, cached.GoogleOK)
	}
	if cached.OpenAIStatus != contracts.AIProbeReachable ||
		cached.ClaudeStatus != contracts.AIProbeGeoBlocked ||
		cached.GoogleStatus != contracts.AIProbeCFChallenge {
		t.Fatalf("cached AI status = (%q, %q, %q)", cached.OpenAIStatus, cached.ClaudeStatus, cached.GoogleStatus)
	}
	if len(cached.Errors) != 0 {
		t.Fatalf("cached errors = %v, want empty", cached.Errors)
	}
}

func TestAIProbeExitPurityPartialResult(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "address": "203.0.113.10", "port": 1080, "password": "secret"}, 200)
	eid := int(ex["id"].(float64))

	g.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(a contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: true, Result: map[string]any{
				"latency_ms": 12,
				"ai": map[string]any{
					"openai": contracts.AIProbeReachable,
				},
			}}
		},
	})

	res := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/purity", nil, 200)
	if res["openai_ok"] != true || res["claude_ok"] != nil || res["google_ok"] != nil {
		t.Fatalf("partial purity AI ok = (openai:%v claude:%v google:%v)", res["openai_ok"], res["claude_ok"], res["google_ok"])
	}
	if res["openai_status"] != contracts.AIProbeReachable || res["claude_status"] != contracts.AIProbeUnknown || res["google_status"] != contracts.AIProbeUnknown {
		t.Fatalf("partial purity AI status = (openai:%v claude:%v google:%v)", res["openai_status"], res["claude_status"], res["google_status"])
	}
	if errs, _ := res["errors"].([]any); len(errs) != 0 {
		t.Fatalf("partial purity errors = %v, want empty", errs)
	}
}

func TestAIProbeExitPurityMissingAI(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "address": "203.0.113.11", "port": 1080, "password": "secret"}, 200)
	eid := int(ex["id"].(float64))

	var seenPayload map[string]any
	g.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(a contracts.Action) contracts.ActionResult {
			seenPayload = a.Payload
			return contracts.ActionResult{OK: true, Result: map[string]any{
				"latency_ms": 9,
				"exit_ip":    "198.51.100.90",
			}}
		},
	})

	res := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/purity", nil, 200)
	if seenPayload["ai_probe"] != true {
		t.Fatalf("gate payload ai_probe = %v, want true", seenPayload["ai_probe"])
	}
	if res["openai_ok"] != nil || res["claude_ok"] != nil || res["google_ok"] != nil {
		t.Fatalf("missing AI ok must be nil, got %v", res)
	}
	if res["openai_status"] != contracts.AIProbeUnknown || res["claude_status"] != contracts.AIProbeUnknown || res["google_status"] != contracts.AIProbeUnknown {
		t.Fatalf("missing AI status must be unknown, got (openai:%v claude:%v google:%v)", res["openai_status"], res["claude_status"], res["google_status"])
	}
	errs, _ := res["errors"].([]any)
	if len(errs) == 0 {
		t.Fatalf("missing AI must record a reason in errors, got %v", res)
	}
	msg, _ := errs[0].(string)
	if msg == "" || strings.Contains(msg, "AI 连通探测未执行") {
		t.Fatalf("unexpected error reason: %q", msg)
	}

	cached, err := s.cachedExitPurity(t.Context(), eid)
	if err != nil || cached == nil {
		t.Fatalf("cachedExitPurity = %+v, %v", cached, err)
	}
	if cached.OpenAIOK != nil || cached.ClaudeOK != nil || cached.GoogleOK != nil {
		t.Fatalf("cached missing AI ok must be nil, got %+v", cached)
	}
	if cached.OpenAIStatus != contracts.AIProbeUnknown || cached.ClaudeStatus != contracts.AIProbeUnknown || cached.GoogleStatus != contracts.AIProbeUnknown {
		t.Fatalf("cached missing AI status must be unknown, got %+v", cached)
	}
	if len(cached.Errors) == 0 || strings.Contains(cached.Errors[0], "AI 连通探测未执行") {
		t.Fatalf("cached errors = %v", cached.Errors)
	}
}

func TestAIProbeRegularExitProbeDoesNotRequestAI(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{"kind": "socks5", "address": "203.0.113.12", "port": 1080, "password": "secret"}, 200)
	eid := int(ex["id"].(float64))

	var seenPayload map[string]any
	g.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(a contracts.Action) contracts.ActionResult {
			seenPayload = a.Payload
			return contracts.ActionResult{OK: true, Result: map[string]any{"latency_ms": 9, "exit_ip": "198.51.100.91"}}
		},
	})

	_ = mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/probe", map[string]any{"gate_id": int(g.id)}, 200)
	if _, exists := seenPayload["ai_probe"]; exists {
		t.Fatalf("regular exit probe must not set ai_probe, got payload %v", seenPayload)
	}
}

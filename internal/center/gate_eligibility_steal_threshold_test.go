package center

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestGateEligibilityStealThreshold(t *testing.T) {
	now := time.Now().UTC()
	onlineAt := now.Add(-10 * time.Second)
	const (
		publicCenter = "https://center.example.test"
		aiExitID     = 42
	)

	cases := []struct {
		name               string
		steal              float64
		wantExcluded       bool
		wantStealWarn      bool
		wantStealSustained bool
		wantWarnParts      []string
	}{
		{
			name:               "below_warn_4_9",
			steal:              4.9,
			wantExcluded:       false,
			wantStealWarn:      false,
			wantStealSustained: false,
		},
		{
			name:               "warn_only_10_3",
			steal:              10.3,
			wantExcluded:       false,
			wantStealWarn:      true,
			wantStealSustained: false,
		},
		{
			name:               "warn_only_11_2",
			steal:              11.2,
			wantExcluded:       false,
			wantStealWarn:      true,
			wantStealSustained: false,
		},
		{
			name:               "warn_only_29_9",
			steal:              29.9,
			wantExcluded:       false,
			wantStealWarn:      true,
			wantStealSustained: false,
		},
		{
			name:               "warn_sustained_at_30_0",
			steal:              30.0,
			wantExcluded:       false,
			wantStealWarn:      true,
			wantStealSustained: true,
			wantWarnParts:      []string{"CPU steal", "阈值 30%"},
		},
		{
			name:               "warn_sustained_above_35_0",
			steal:              35.0,
			wantExcluded:       false,
			wantStealWarn:      true,
			wantStealSustained: true,
			wantWarnParts:      []string{"CPU steal", "阈值 30%"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := evaluateGateEligibility(gateEligibilityInput{
				Gate:       makeTestGate(1, tc.name, gate.StatusActive, publicCenter, &onlineAt, nil),
				Bench:      makeTestBench(floatPtr(300), aiExitID, floatPtr(120)),
				Forecast:   gateTrafficForecast{QuotaRisk: forecastRiskNone},
				StealAvg1h: floatPtr(tc.steal),
			})
			if res.Excluded != tc.wantExcluded {
				t.Errorf("Excluded = %v, want %v (reasons=%v warnings=%v)", res.Excluded, tc.wantExcluded, res.Reasons, res.Warnings)
			}
			if res.Facts.StealWarn != tc.wantStealWarn {
				t.Errorf("StealWarn = %v, want %v", res.Facts.StealWarn, tc.wantStealWarn)
			}
			if res.Facts.StealSustained != tc.wantStealSustained {
				t.Errorf("StealSustained = %v, want %v", res.Facts.StealSustained, tc.wantStealSustained)
			}
			if len(tc.wantWarnParts) == 0 && len(res.Warnings) != 0 {
				t.Errorf("Warnings = %v, want empty", res.Warnings)
			}
			joined := strings.Join(res.Warnings, "；")
			for _, part := range tc.wantWarnParts {
				if !strings.Contains(joined, part) {
					t.Errorf("Warnings %q missing %q", joined, part)
				}
			}
		})
	}
}

func TestGateEligibilityStealThresholdScenarioAdvisor(t *testing.T) {
	cases := []struct {
		name         string
		steal        float64
		wantEligible bool
		wantWarn     bool
	}{
		{name: "steal-4-9", steal: 4.9, wantEligible: true, wantWarn: false},
		{name: "steal-10-3", steal: 10.3, wantEligible: true, wantWarn: true},
		{name: "steal-11-2", steal: 11.2, wantEligible: true, wantWarn: true},
		{name: "steal-29-9", steal: 29.9, wantEligible: true, wantWarn: true},
		{name: "steal-30-0", steal: 30.0, wantEligible: true, wantWarn: true},
		{name: "steal-35-0", steal: 35.0, wantEligible: true, wantWarn: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Each case runs in isolation so advisorMaxAIEntryGates (2) does not cap eligible gates.
			s, _ := newInstalledServer(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Minute)

			adminU, err := s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin)).First(ctx)
			if err != nil {
				t.Fatal(err)
			}

			exitAI := s.Store.Ent.Exit.Create().
				SetRemark("steal-ai-exit").
				SetTag("steal-ai-exit").
				SetKind(entexit.KindSocks5).
				SetAddress("198.51.100.20").
				SetPort(1080).
				SetEnabled(true).
				SaveX(ctx)

			g := s.Store.Ent.Gate.Create().
				SetName(tc.name).
				SetPublicKey("pk-" + tc.name).
				SetStatus(gate.StatusActive).
				SetCenterURL("https://center.example.test").
				SetPublicHost("203.0.113.10").
				SetLastSeenAt(now).
				SetHost(map[string]any{}).
				SaveX(ctx)

			s.Store.Ent.Sample.Create().
				SetScope(sample.ScopeGate).
				SetSubjectID(g.ID).
				SetAt(now.Add(-15 * time.Minute)).
				SetCPUSteal(tc.steal).
				ExecX(ctx)

			s.Store.Ent.Node.Create().
				SetGateID(g.ID).
				SetRole(node.RoleClient).
				SetName(g.Name + "-ai-sb").
				SetPreset("hysteria2").
				SetKernel("sing-box").
				SetProtocol("hysteria2").
				SetNetwork("udp").
				SetSecurity("tls").
				SetPort(24443).
				SetExitID(exitAI.ID).
				SetEnabled(true).
				SaveX(ctx)

			benches := map[int]*contracts.GateBenchmark{
				g.ID: makeTestBench(floatPtr(300), exitAI.ID, floatPtr(120)),
			}
			forecasts := map[int]gateTrafficForecast{
				g.ID: {QuotaRisk: forecastRiskNone},
			}
			googleOK := true
			purities := map[int]*contracts.ExitPurity{
				exitAI.ID: {
					OK:         true,
					ExitID:     exitAI.ID,
					MeasuredAt: now,
					Risk:       "low",
					Type:       "residential",
					GoogleOK:   &googleOK,
				},
			}
			installScenarioHooks(t, s, benches, purities, map[int]contracts.PeakCompare{}, nil)
			s.hooks.advisorGateTrafficForecast = func(_ context.Context, gateID int, _ time.Time) (gateTrafficForecast, error) {
				return forecasts[gateID], nil
			}

			adv, err := s.buildScenarioAdvisor(ctx, adminU, "global")
			if err != nil {
				t.Fatalf("buildScenarioAdvisor err: %v", err)
			}

			var asset contracts.ScenarioAsset
			var foundAsset bool
			for _, a := range adv.Assets {
				if a.Kind == "gate" && a.ID == g.ID {
					asset = a
					foundAsset = true
					break
				}
			}
			if !foundAsset {
				t.Fatalf("gate %s (id=%d) missing from assets", tc.name, g.ID)
			}
			hasBadge := slices.Contains(asset.Badges, "CPU 争抢")
			if hasBadge != tc.wantWarn {
				t.Errorf("gate %s badge CPU 争抢 = %v, want %v (badges=%v)", tc.name, hasBadge, tc.wantWarn, asset.Badges)
			}
			optID := fmt.Sprintf("gate-%d-optimize", g.ID)
			var advItem contracts.ScenarioAdvice
			var hasOptAdvice bool
			for _, a := range adv.Advice {
				if a.ID == optID {
					advItem = a
					hasOptAdvice = true
					break
				}
			}
			if hasOptAdvice != tc.wantWarn {
				t.Errorf("gate %s optimize advice present = %v, want %v", tc.name, hasOptAdvice, tc.wantWarn)
			}
			if tc.wantWarn && hasOptAdvice && !strings.Contains(advItem.Reason, "阈值 5%") {
				t.Errorf("gate %s optimize advice reason = %q, want containing %q", tc.name, advItem.Reason, "阈值 5%")
			}

			inDaily := slices.Contains(adv.RecommendedPlan.DailyGateIDs, g.ID)
			inAI := slices.Contains(adv.RecommendedPlan.AIEntryGateIDs, g.ID)
			inExcluded := slices.Contains(adv.RecommendedPlan.ExcludedGateIDs, g.ID)
			if inDaily != tc.wantEligible {
				t.Errorf("gate %s in daily_gate_ids = %v, want %v", tc.name, inDaily, tc.wantEligible)
			}
			if inAI != tc.wantEligible {
				t.Errorf("gate %s in ai_entry_gate_ids = %v, want %v", tc.name, inAI, tc.wantEligible)
			}
			if inExcluded == tc.wantEligible {
				t.Errorf("gate %s in excluded_gate_ids = %v, want %v", tc.name, inExcluded, !tc.wantEligible)
			}
		})
	}
}

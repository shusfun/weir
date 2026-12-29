package center

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/packages/dsh"
	"github.com/shusfun/weir/packages/laya"
)

func loadOpsRecordForTest(t *testing.T, s *Server, id string) opsRecord {
	t.Helper()
	raw, ok, err := s.Store.KV.Get(t.Context(), opsRecordPrefix+id)
	if err != nil {
		t.Fatalf("load ops record %s: %v", id, err)
	}
	if !ok {
		t.Fatalf("ops record %s not found", id)
	}
	var r opsRecord
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatalf("unmarshal ops record %s: %v", id, err)
	}
	return r
}

func TestAutoOptimizeConcurrentRevokeCAS(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	now := time.Now().UTC()

	if err := s.saveAutoOptimizeRun(ctx, &autoOptimizeRun{
		ID:        "cas-revoke-1",
		Mode:      autoOptimizeModeAuto,
		Status:    autoOptimizeStatusApplied,
		Target:    "gate:1",
		CreatedAt: now,
		Inverse:   []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": 1}}},
	}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	entered := make(chan int32, 2)
	release := make(chan struct{})
	s.hooks.autoOptimizeRevoke = func(ctx context.Context, c *gin.Context, run *autoOptimizeRun) error {
		n := calls.Add(1)
		entered <- n
		<-release
		return nil
	}

	type resp struct {
		code int
		body string
	}
	results := make(chan resp, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	for range 2 {
		go func() {
			defer wg.Done()
			w := admin.do("POST", "/api/v1/admin/auto-optimize/runs/cas-revoke-1/revoke", nil, nil)
			results <- resp{code: w.Code, body: w.Body.String()}
		}()
	}

	// 等待首个请求进入逆操作；如果存在并发竞态，第二个请求也会进入逆操作；修复后第二个请求会先返回 409。
	<-entered
	var gotFirst resp
	hasFirst := false
	timer := time.NewTimer(250 * time.Millisecond)
	select {
	case <-entered:
		// 复现并发穿透：第二个请求也进入了逆操作，立即放行让两者收尾。
	case gotFirst = <-results:
		hasFirst = true
	case <-timer.C:
	}
	timer.Stop()
	close(release)
	wg.Wait()

	collected := make([]resp, 0, 2)
	if hasFirst {
		collected = append(collected, gotFirst)
	}
	for len(collected) < 2 {
		collected = append(collected, <-results)
	}

	if gotCalls := calls.Load(); gotCalls != 1 {
		t.Fatalf("autoOptimizeRevoke called %d times, want 1 (responses=%+v)", gotCalls, collected)
	}
	var c200, c409 int
	for _, r := range collected {
		switch r.code {
		case 200:
			c200++
		case 409:
			c409++
			if !strings.Contains(r.body, "auto_optimize_not_revocable") {
				t.Fatalf("409 response missing auto_optimize_not_revocable: %s", r.body)
			}
		default:
			t.Fatalf("unexpected status %d: %s", r.code, r.body)
		}
	}
	if c200 != 1 || c409 != 1 {
		t.Fatalf("status counts = (200:%d, 409:%d), want (200:1, 409:1), responses=%+v", c200, c409, collected)
	}
	loaded, err := s.loadAutoOptimizeRun(ctx, "cas-revoke-1")
	if err != nil || loaded.Status != autoOptimizeStatusRevoked {
		t.Fatalf("final run = %+v err=%v, want status=%q", loaded, err, autoOptimizeStatusRevoked)
	}
}

func TestAutoOptimizeOpsRecordExits(t *testing.T) {
	cases := []struct {
		name       string
		mode       string
		setup      func(t *testing.T, s *Server, admin *testClient, gid int)
		steps      func(gid int) []DraftStep
		wantStatus string
		wantReason string
	}{
		{
			name: "mode_off_stays_pending",
			mode: autoOptimizeModeOff,
			steps: func(gid int) []DraftStep {
				return []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "dns.resolvers", "value": "public"}}}
			},
			wantStatus: "pending",
			wantReason: "管理员确认",
		},
		{
			name: "shadow_records_shadow_status",
			mode: autoOptimizeModeShadow,
			steps: func(gid int) []DraftStep {
				return []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}
			},
			wantStatus: autoOptimizeStatusShadowRecorded,
			wantReason: "影子模式",
		},
		{
			name: "precheck_blocked_four_steps",
			mode: autoOptimizeModeAuto,
			steps: func(gid int) []DraftStep {
				st := DraftStep{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "dns.resolvers", "value": "public"}}
				return []DraftStep{st, st, st, st}
			},
			wantStatus: autoOptimizeStatusBlocked,
			wantReason: "超过 3 步",
		},
		{
			name: "quota_circuit_open_blocked",
			mode: autoOptimizeModeAuto,
			setup: func(t *testing.T, s *Server, admin *testClient, gid int) {
				if err := s.saveAutoOptimizeCircuit(t.Context(), autoOptimizeCircuitState{Open: true, ConsecutiveFailures: 2, Reason: "熔断测试"}); err != nil {
					t.Fatal(err)
				}
			},
			steps: func(gid int) []DraftStep {
				return []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "dns.resolvers", "value": "public"}}}
			},
			wantStatus: autoOptimizeStatusBlocked,
			wantReason: "熔断",
		},
		{
			name: "auto_applied",
			mode: autoOptimizeModeAuto,
			setup: func(t *testing.T, s *Server, admin *testClient, gid int) {
				var ok atomic.Bool
				srv := opsLayaByFlag(t, &ok)
				saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": srv.URL, "model": "observer"})
				stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
					ok.Store(true)
					return func(context.Context) error { ok.Store(false); return nil }, nil
				})
			},
			steps: func(gid int) []DraftStep {
				return []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}
			},
			wantStatus: autoOptimizeStatusApplied,
			wantReason: "已自动执行",
		},
		{
			name: "auto_rolled_back",
			mode: autoOptimizeModeAuto,
			setup: func(t *testing.T, s *Server, admin *testClient, gid int) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch {
					case strings.Contains(r.URL.Path, "/api/version"):
						_, _ = w.Write([]byte(`{"version":"` + strings.TrimPrefix(laya.OllayaVersion, "v") + `"}`))
					case strings.Contains(r.URL.Path, "/api/show"):
						_, _ = w.Write([]byte(`{"digest":"` + laya.ModelManifestSHA256 + `"}`))
					default:
						_, _ = w.Write([]byte(`{"answers":{"category":{"choice":"suspicious","confidence":0.9}}}`))
					}
				}))
				t.Cleanup(srv.Close)
				saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": srv.URL, "model": "observer"})
				stubHostRepairCap(t, func(ctx context.Context, s *Server, x *execCtx, st *DraftStep) (func(context.Context) error, error) {
					return func(context.Context) error { return nil }, nil
				})
			},
			steps: func(gid int) []DraftStep {
				return []DraftStep{{Action: "host.repair", Args: map[string]any{"gate_id": float64(gid), "key": "net.ipv4.tcp_congestion_control", "value": "bbr"}}}
			},
			wantStatus: autoOptimizeStatusRolledBack,
			wantReason: "回退",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, admin := newInstalledServer(t)
			ctx := t.Context()
			layaSrv := opsLaya(t, "suspicious")
			saveVerifiedLayaFixture(t, s, admin, map[string]any{"url": layaSrv.URL, "model": "observer"})
			if err := s.saveDSHSettings(ctx, DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
				t.Fatal(err)
			}
			g := pairFakeGate(t, admin)
			seedGateCongestion(t, s, int(g.id), "cubic+fq")
			setAutoOptimizeMode(t, s, tc.mode, func(c *autoOptimizeSettings) {
				c.HourlyLimit = 10
				c.TargetCooldownMinutes = 5
			})
			if tc.setup != nil {
				tc.setup(t, s, admin, int(g.id))
			}

			mcp := s.mcpHandler(&mcpServer{})
			steps := tc.steps(int(g.id))
			s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
				rawSteps := make([]any, 0, len(steps))
				for _, st := range steps {
					rawSteps = append(rawSteps, map[string]any{"action": st.Action, "args": st.Args})
				}
				body, failed := toolText(t, mcp, req.ToolToken, "submit_draft", map[string]any{
					"explain": "ops exit test " + tc.name,
					"steps":   rawSteps,
				})
				if failed {
					t.Errorf("submit_draft failed: %s", body)
				}
				return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "done", ToolCalls: []string{"mcp__weir__submit_draft"}}}, nil
			}

			now := time.Now().UTC()
			r := &opsRecord{
				ID:        randomHex(8),
				GateID:    int(g.id),
				Gate:      "test-gate",
				Origin:    "host.health",
				Detail:    "test exit " + tc.name,
				TraceID:   randomHex(16),
				Status:    "judging",
				CreatedAt: now,
				UpdatedAt: now,
			}
			if err := s.saveOpsRecord(ctx, r); err != nil {
				t.Fatal(err)
			}
			s.runOpsAuto(withTrace(ctx, r.TraceID), r)

			got := loadOpsRecordForTest(t, s, r.ID)
			if got.Status != tc.wantStatus {
				t.Fatalf("opsRecord.Status = %q, want %q (reason=%q)", got.Status, tc.wantStatus, got.Reason)
			}
			if tc.wantReason != "" && !strings.Contains(got.Reason, tc.wantReason) {
				t.Fatalf("opsRecord.Reason = %q, want substring %q", got.Reason, tc.wantReason)
			}
		})
	}
}

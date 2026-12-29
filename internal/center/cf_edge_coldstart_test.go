package center

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

func TestCFEdgeColdStartGateIPsUnavailable(t *testing.T) {
	restoreGlobalCFRanges(t)
	s, admin := newInstalledServer(t)
	ctx := t.Context()

	g := pairFakeGate(t, admin)
	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).SetPublicHost("203.0.113.55").SetStatus(gate.StatusActive).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	s.cfEdgeHostsFn = func(context.Context) ([]string, error) {
		return []string{"weir.example.test"}, nil
	}
	s.invalidateCFEdge()

	var failQuery atomic.Bool
	var queries atomic.Int32
	s.Store.Ent.Gate.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			queries.Add(1)
			if failQuery.Load() {
				return nil, errors.New("gate db down")
			}
			return next.Query(ctx, q)
		})
	}))

	router := s.Router()
	doReq := func(peerIP string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "https://weir.example.test/api/v1/ip", nil)
		req.Host = "weir.example.test"
		req.RemoteAddr = "127.0.0.1:42001"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-For", peerIP)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	t.Run("cold_start_db_error_allows_gate_ip", func(t *testing.T) {
		logs := captureLog(t)
		failQuery.Store(true)
		queries.Store(0)
		w := doReq("203.0.113.55")
		if w.Code != http.StatusOK {
			t.Fatalf("cold start gate IP blocked: status=%d body=%s", w.Code, w.Body.String())
		}
		logText := logs.String()
		if !strings.Contains(logText, "cf.edge.gates_unavailable") || !strings.Contains(logText, "weir.example.test") {
			t.Fatalf("expected cf.edge.gates_unavailable with host in logs, got %s", logText)
		}
	})

	t.Run("cold_start_db_error_backoff_allows_non_cf_non_gate_ip", func(t *testing.T) {
		// 冷启动从未成功加载过 Gate IP 列表时无法区分合法 Gate 与其他地址；
		// 与读不到主机名列表一致采用失败开放，以免短暂数据库故障锁死全部 Gate 心跳。
		// 该子用例同时处于退避窗口内，不应重复查询数据库。
		logs := captureLog(t)
		w := doReq("198.51.100.7")
		if w.Code != http.StatusOK {
			t.Fatalf("cold start non-gate IP blocked during fail-open: status=%d body=%s", w.Code, w.Body.String())
		}
		if got := queries.Load(); got != 1 {
			t.Fatalf("expected 1 DB query during cold-start backoff window, got %d", got)
		}
		logText := logs.String()
		if !strings.Contains(logText, "cf.edge.gates_unavailable") || !strings.Contains(logText, "weir.example.test") {
			t.Fatalf("expected cf.edge.gates_unavailable with host in logs during backoff, got %s", logText)
		}
	})

	t.Run("loaded_then_db_error_keeps_snapshot_and_blocks_non_gate", func(t *testing.T) {
		failQuery.Store(false)
		s.cfEdge.mu.Lock()
		s.cfEdge.gateLoaded = false
		s.cfEdge.gateDir = nil
		s.cfEdge.gateAt = time.Time{}
		s.cfEdge.gateRetryAt = time.Time{}
		s.cfEdge.gateFailCount = 0
		s.cfEdge.mu.Unlock()

		// 先完成一次成功加载。
		if w := doReq("203.0.113.55"); w.Code != http.StatusOK {
			t.Fatalf("warm gate IP status=%d body=%s", w.Code, w.Body.String())
		}
		if w := doReq("198.51.100.7"); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "edge_origin_forbidden") {
			t.Fatalf("warm non-gate IP expected 403, got %d %s", w.Code, w.Body.String())
		}

		// 缓存过期后数据库失败：应沿用上次快照，放行旧 Gate IP，继续拦截非 Gate IP。
		s.cfEdge.mu.Lock()
		s.cfEdge.gateAt = time.Now().Add(-cfEdgeGateIPsCacheTTL - time.Second)
		s.cfEdge.mu.Unlock()
		failQuery.Store(true)

		if w := doReq("203.0.113.55"); w.Code != http.StatusOK {
			t.Fatalf("stale snapshot gate IP status=%d body=%s", w.Code, w.Body.String())
		}
		if w := doReq("198.51.100.7"); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "edge_origin_forbidden") {
			t.Fatalf("stale snapshot non-gate IP expected 403, got %d %s", w.Code, w.Body.String())
		}
	})
}

func TestCFCenterPutAccountDisableBlockedWhenActive(t *testing.T) {
	activeCases := []struct {
		name  string
		state cfCenterAccess
	}{
		{"main_proxied", cfCenterAccess{Main: &cfCenterRecordState{Hostname: "panel.example.test", RecordID: "r1", Proxied: true}}},
		{"test_proxied", cfCenterAccess{Test: &cfCenterRecordState{Hostname: "cf-test.example.test", RecordID: "r2", Proxied: true}}},
		{"waf_installed", cfCenterAccess{WAF: &cfWAFSkipState{RulesetID: "rs-1", RuleID: "rule-1"}}},
	}
	for _, tc := range activeCases {
		t.Run(tc.name, func(t *testing.T) {
			s, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
				writeCFJSON(w, 500, map[string]any{"success": false})
			})
			if err := s.saveCFCenterAccess(t.Context(), tc.state); err != nil {
				t.Fatal(err)
			}
			out := mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare", map[string]any{
				"enabled":   false,
				"zone_id":   "zone-center",
				"zone_name": "example.test",
			}, http.StatusConflict)
			e := errorObj(out)
			if e["code"] != "cf_center_access_active" || !strings.Contains(e["detail"].(string), "先关闭中心接入") {
				t.Fatalf("expected 409 cf_center_access_active with Chinese reason, got %v", out)
			}
			// 仅轮换 api_token（保持 enabled: true、同 zone）仍应放行。
			mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare", map[string]any{
				"enabled":   true,
				"api_token": "cf-token-rotated-1234567890",
				"zone_id":   "zone-center",
				"zone_name": "example.test",
			}, http.StatusOK)
		})
	}

	t.Run("inactive_allows_disable", func(t *testing.T) {
		s, admin, _, _ := newCFCenterTestEnv(t, "https://panel.example.test", func(w http.ResponseWriter, r *http.Request, _ []byte) {
			writeCFJSON(w, 500, map[string]any{"success": false})
		})
		if err := s.saveCFCenterAccess(t.Context(), cfCenterAccess{}); err != nil {
			t.Fatal(err)
		}
		mustJSON(t, admin, "PUT", "/api/v1/admin/settings/cloudflare", map[string]any{
			"enabled":   false,
			"zone_id":   "zone-center",
			"zone_name": "example.test",
		}, http.StatusOK)
	})
}

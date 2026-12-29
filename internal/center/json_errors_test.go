package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/subscription"
	"github.com/shusfun/weir/packages/contracts"
)

func captureWarnLogs(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	fn()
	return buf.String()
}

func newJSONTestGinContext(method, target, body string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	return c, rec
}

func TestCenterJSONErrors(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := context.Background()

	t.Run("addon_announcement decodeAnnouncement", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, err := decodeAnnouncement([]byte("{bad-json")); err == nil {
				t.Fatal("expected error")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("addon_client_catalog putClientCatalog", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			c, rec := newJSONTestGinContext(http.MethodPut, "/", "{bad-json")
			s.putClientCatalog(c)
			if rec.Code != 400 {
				t.Fatalf("expected 400, got %d", rec.Code)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("ai settingsHash", func(t *testing.T) {
		h1, err1 := settingsHash(map[string]any{"bad": math.NaN()})
		h2, err2 := settingsHash(map[string]any{"bad": math.NaN()})
		if err1 == nil || err2 == nil || h1 != "" || h2 != "" {
			t.Fatalf("settingsHash on marshal error = (%q, %v) / (%q, %v), want empty string and error", h1, err1, h2, err2)
		}
		var uErr *json.UnsupportedValueError
		if !errors.As(err1, &uErr) {
			t.Fatalf("settingsHash err = %T (%v), want *json.UnsupportedValueError", err1, err1)
		}
	})

	t.Run("alerts alertRules returns decode error", func(t *testing.T) {
		s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(alertRulesKey)).ExecX(ctx)
		s.Store.Ent.Setting.Create().
			SetKey(alertRulesKey).
			SetValue(map[string]any{"vps_traffic_warn_percent": "not-an-int"}).
			ExecX(ctx)
		t.Cleanup(func() {
			s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(alertRulesKey)).ExecX(ctx)
		})
		if _, err := s.alertRules(ctx); err == nil {
			t.Fatal("expected decode error from alertRules on invalid field type")
		}
	})

	t.Run("alerts alertRules returns marshal error", func(t *testing.T) {
		s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(alertRulesKey)).ExecX(ctx)
		// 直接写入含 NaN 的内存 map 无法经 SQLite JSON 落库；改用 Ent 钩子在查询后注入 NaN 覆盖 json.Marshal(row.Value) 分支。
		s.Store.Ent.Setting.Create().
			SetKey(alertRulesKey).
			SetValue(map[string]any{}).
			ExecX(ctx)
		s.Store.Ent.Setting.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				v, err := next.Query(ctx, q)
				if err != nil {
					return v, err
				}
				if rows, ok := v.([]*ent.Setting); ok {
					for _, r := range rows {
						if r.Key == alertRulesKey {
							r.Value = map[string]any{"bad": math.NaN()}
						}
					}
				}
				return v, nil
			})
		}))
		t.Cleanup(func() {
			s.Store.Ent.Setting.Delete().Where(setting.KeyEQ(alertRulesKey)).ExecX(ctx)
		})
		_, err := s.alertRules(ctx)
		var uErr *json.UnsupportedValueError
		if !errors.As(err, &uErr) {
			t.Fatalf("alertRules marshal err = %T (%v), want *json.UnsupportedValueError", err, err)
		}
	})

	t.Run("alerts sendActiveAlertWithNotify returns marshal error", func(t *testing.T) {
		s2, admin2 := newInstalledServer(t)
		tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
		}))
		t.Cleanup(tg.Close)
		mustJSON(t, admin2, "PUT", "/api/v1/admin/settings/notify", map[string]any{
			"enabled":   true,
			"bot_token": "123:ABC",
			"chat_id":   "42",
			"api_base":  tg.URL,
		}, 200)
		outOfRange := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
		err := s2.sendActiveAlertWithNotify(ctx, outOfRange, NotifySettings{
			Enabled:  true,
			BotToken: "123:ABC",
			ChatID:   "42",
			APIBase:  tg.URL,
		}, alertCondition{
			ID:       "marshal-err-test",
			Kind:     "test",
			Severity: "warn",
		}, 0, "")
		var mErr *json.MarshalerError
		if !errors.As(err, &mErr) {
			t.Fatalf("sendActiveAlertWithNotify marshal err = %T (%v), want *json.MarshalerError", err, err)
		}
	})

	t.Run("asset_renew parseAssetFields", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, _, err := parseAssetFields(map[string]json.RawMessage{"provider_name": json.RawMessage("123")}, assetFields{}); err == nil {
				t.Fatal("expected error")
			}
			if _, _, err := parseAssetFields(map[string]json.RawMessage{"renewal_amount_minor": json.RawMessage(`"oops"`)}, assetFields{}); err == nil {
				t.Fatal("expected error")
			}
		})
		if strings.Count(logs, "level=WARN") < 2 {
			t.Fatalf("expected 2 WARN logs, got: %s", logs)
		}
	})

	t.Run("backup importSubscriptionsLocked", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, err := s.importSubscriptionsLocked(ctx, []byte("{bad-json")); err == nil || err.Error() != "not_a_backup" {
				t.Fatalf("expected not_a_backup, got %v", err)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("backup_preview confirmBackup", func(t *testing.T) {
		tok, err := s.Crypto.Encrypt("{bad-json")
		if err != nil {
			t.Fatal(err)
		}
		logs := captureWarnLogs(t, func() {
			if _, err := s.confirmBackup(ctx, 1, []byte("{}"), tok, "test"); !errors.Is(err, errBackupPreviewStale) {
				t.Fatalf("expected errBackupPreviewStale, got %v", err)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("capabilities version", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			_ = version(math.NaN())
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("capability_ops toModel", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if got := toModel(math.NaN()); got != nil {
				t.Fatalf("expected nil, got %v", got)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("cloudflare readCFOriginRequest", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			c, rec := newJSONTestGinContext(http.MethodPut, "/", "{bad-json")
			if _, _, ok := readCFOriginRequest(c); ok || rec.Code != 400 {
				t.Fatalf("expected ok=false code=400, got ok=%v code=%d", ok, rec.Code)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("cloudflare_waf extractCreatedCFWAFRuleID", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if got := extractCreatedCFWAFRuleID(json.RawMessage("{bad-json"), "r1"); got != "" {
				t.Fatalf("expected empty id, got %q", got)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("defense listBlocks warns on corrupt block entry", func(t *testing.T) {
		if err := s.Store.KV.Set(ctx, blockPrefix+strings.Repeat("a", 64), "{bad-json", time.Minute); err != nil {
			t.Fatal(err)
		}
		logs := captureWarnLogs(t, func() {
			c, rec := newJSONTestGinContext(http.MethodGet, "/", "")
			s.listBlocks(c)
			if rec.Code != 200 {
				t.Fatalf("expected 200, got %d", rec.Code)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("delete_preview verifyDeletePreviewToken", func(t *testing.T) {
		tok, err := s.Crypto.Encrypt("{bad-json")
		if err != nil {
			t.Fatal(err)
		}
		logs := captureWarnLogs(t, func() {
			if err := s.verifyDeletePreviewToken(ctx, "exit", 1, tok, "fp"); !errors.Is(err, errDeletePreviewStale) {
				t.Fatalf("expected errDeletePreviewStale, got %v", err)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("dsh_gateway loadDSHDiag", func(t *testing.T) {
		hash := "bad-diag-hash"
		if err := s.Store.KV.Set(ctx, dshDiagKey(hash), "{bad-json", time.Minute); err != nil {
			t.Fatal(err)
		}
		logs := captureWarnLogs(t, func() {
			if _, ok := s.loadDSHDiag(ctx, hash); ok {
				t.Fatal("expected ok=false")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("dsh_mcp argShape", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if got := argShape(json.RawMessage("{bad-json")); got != "(不是 JSON 对象)" {
				t.Fatalf("unexpected argShape: %q", got)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("dsh_plugin validatePlugin", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, err := validatePlugin(map[string]string{"package.json": "{bad-json"}); err == nil {
				t.Fatal("expected error")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("edge_feed_parser parseEdgeFeedJSON", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if err := parseEdgeFeedJSON([]byte("{bad-json"), nil, &parsedEdgeFeed{}); err == nil {
				t.Fatal("expected error")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("edge_score activeEdgeNoSpareAlerts", func(t *testing.T) {
		pool, err := s.Store.Ent.EdgePool.Create().SetName("json-err-pool").Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Store.KV.Set(ctx, edgeNoSpareAlertKey(pool.ID), "{bad-json", time.Minute); err != nil {
			t.Fatal(err)
		}
		logs := captureWarnLogs(t, func() {
			_ = s.activeEdgeNoSpareAlerts(ctx)
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("exit_shaper_quota parseExitShaperInput", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, err := parseExitShaperInput(map[string]json.RawMessage{"max_concurrency": json.RawMessage("{bad")}, exitShaperFields{}, "socks5"); err == nil {
				t.Fatal("expected error")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("exit_spec linkOutbound", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, err := linkOutbound(subscription.ParsedLink{SettingsJSON: "{bad-json"}); err == nil {
				t.Fatal("expected error")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("expiry parseExpiryInput", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, _, err := parseExpiryInput(map[string]json.RawMessage{"expires_at": json.RawMessage("123")}, "expires_at"); err == nil {
				t.Fatal("expected error")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("github_sources putGitHubSources", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			c, rec := newJSONTestGinContext(http.MethodPut, "/", "{bad-json")
			s.putGitHubSources(c)
			if rec.Code != 400 {
				t.Fatalf("expected 400, got %d", rec.Code)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("link_window optionalTime", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, _, err := optionalTime(json.RawMessage("{bad-json")); err == nil {
				t.Fatal("expected error")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("logo putLogo", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			c, rec := newJSONTestGinContext(http.MethodPut, "/", "{bad-json")
			s.putLogo(c)
			if rec.Code != 400 {
				t.Fatalf("expected 400, got %d", rec.Code)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("dsh dshTicketCheck warns on corrupt diag json", func(t *testing.T) {
		tok := strings.Repeat("b", 64)
		if err := s.Store.KV.Set(ctx, dshDiagKey(digest(tok)), "{bad-json", time.Minute); err != nil {
			t.Fatal(err)
		}
		logs := captureWarnLogs(t, func() {
			c, rec := newJSONTestGinContext(http.MethodGet, "/?t="+tok, "")
			s.dshTicketCheck(c)
			if rec.Code != 200 {
				t.Fatalf("expected 200, got %d", rec.Code)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("concurrency_probe saveConcurrencySnapshot", func(t *testing.T) {
		nan := math.NaN()
		logs := captureWarnLogs(t, func() {
			s.saveConcurrencySnapshot(ctx, "node", 1, contracts.ConcurrencyProbeResult{
				PeakAggregateBps: &nan,
			})
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("ops kernelDiagnosticText", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, err := kernelDiagnosticText(map[string]any{"tail": math.NaN()}); err == nil {
				t.Fatal("expected error")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("ops_rejudge aiRouteBeforeResolved", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if resolved, _ := aiRouteBeforeResolved("{bad-json"); resolved {
				t.Fatal("expected resolved=false")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("protection_actions automaticBlocked", func(t *testing.T) {
		ip := "203.0.113.77"
		if err := s.Store.KV.Set(ctx, autoBlockPrefix+digest(ip), "{bad-json", time.Minute); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = ip + ":12345"
		logs := captureWarnLogs(t, func() {
			if _, err := s.automaticBlocked(req); err == nil {
				t.Fatal("expected error")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("source_draft applyInspectionLocked", func(t *testing.T) {
		if err := s.Store.KV.Set(ctx, sourceInspectionKey("s1"), "{bad-json", time.Minute); err != nil {
			t.Fatal(err)
		}
		logs := captureWarnLogs(t, func() {
			ok, err := s.applyInspectionLocked(ctx, "s1", &ent.SubSource{})
			if ok || err != nil {
				t.Fatalf("expected (false, nil), got (%v, %v)", ok, err)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("sub_digest canonicalWeirBody", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			_ = canonicalWeirBody([]byte("{bad-json"))
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("subcheck subChecks", func(t *testing.T) {
		if err := s.Store.KV.Set(ctx, "subcheck-last:bad", "{bad-json", time.Minute); err != nil {
			t.Fatal(err)
		}
		logs := captureWarnLogs(t, func() {
			c, rec := newJSONTestGinContext(http.MethodGet, "/", "")
			s.subChecks(c)
			if rec.Code != 200 {
				t.Fatalf("expected 200, got %d", rec.Code)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("subscriptions decodeCachedSourceNodes", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if _, ok := decodeCachedSourceNodes("{bad-json", 1024); ok {
				t.Fatal("expected ok=false")
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})

	t.Run("vps_advisor hostHealth", func(t *testing.T) {
		logs := captureWarnLogs(t, func() {
			if got := hostHealth(&ent.Gate{ID: 1, Host: map[string]any{"health": math.NaN()}}); got != nil {
				t.Fatalf("expected nil, got %+v", got)
			}
		})
		if !strings.Contains(logs, "level=WARN") {
			t.Fatalf("expected WARN log, got: %s", logs)
		}
	})
}

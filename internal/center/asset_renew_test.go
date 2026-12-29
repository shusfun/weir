package center

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestAssetRenewMonthEndClamping(t *testing.T) {
	parallelTest(t)
	loc := time.Local
	cases := []struct {
		name   string
		base   time.Time
		months int
		want   time.Time
	}{
		{
			name:   "common_year_jan31_plus_1m",
			base:   time.Date(2025, 1, 31, 10, 15, 0, 0, loc),
			months: 1,
			want:   time.Date(2025, 2, 28, 23, 59, 59, 0, loc),
		},
		{
			name:   "leap_year_jan31_plus_1m",
			base:   time.Date(2024, 1, 31, 8, 0, 0, 0, loc),
			months: 1,
			want:   time.Date(2024, 2, 29, 23, 59, 59, 0, loc),
		},
		{
			name:   "leap_day_plus_12m",
			base:   time.Date(2024, 2, 29, 23, 59, 59, 0, loc),
			months: 12,
			want:   time.Date(2025, 2, 28, 23, 59, 59, 0, loc),
		},
		{
			name:   "nov30_plus_quarterly_3m",
			base:   time.Date(2025, 11, 30, 12, 0, 0, 0, loc),
			months: 3,
			want:   time.Date(2026, 2, 28, 23, 59, 59, 0, loc),
		},
		{
			name:   "aug31_plus_semiannual_6m_common",
			base:   time.Date(2025, 8, 31, 23, 59, 59, 0, loc),
			months: 6,
			want:   time.Date(2026, 2, 28, 23, 59, 59, 0, loc),
		},
		{
			name:   "aug31_plus_semiannual_6m_leap",
			base:   time.Date(2023, 8, 31, 1, 2, 3, 0, loc),
			months: 6,
			want:   time.Date(2024, 2, 29, 23, 59, 59, 0, loc),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := addMonthsClamped(tc.base, tc.months)
			if !got.Equal(tc.want) || got.Location() != loc {
				t.Fatalf("addMonthsClamped(%v, %d) = %v (%v), want %v (%v)", tc.base, tc.months, got, got.Location(), tc.want, loc)
			}
		})
	}
}

func TestAssetValidationAndPairedPricing(t *testing.T) {
	parallelTest(t)
	// 1. parseAssetFields: nil vs 0 严格区分，成对校验，URL/周期/长度/币种白名单。
	validCases := []map[string]any{
		{"provider_name": "  Bandwagon  ", "provider_url": "https://bwh81.net/billing?a=1", "renewal_cycle": "annual", "renewal_amount_minor": 0, "renewal_currency": "usd"},
		{"provider_name": "", "provider_url": "", "renewal_cycle": "", "renewal_amount_minor": nil, "renewal_currency": ""},
		{"renewal_amount_minor": 1000000000000, "renewal_currency": "JPY"},
		{"renewal_amount_minor": 1990, "renewal_currency": "CNY"},
	}
	for i, payload := range validCases {
		rawBytes, _ := json.Marshal(payload)
		var req map[string]json.RawMessage
		_ = json.Unmarshal(rawBytes, &req)
		got, _, err := parseAssetFields(req, assetFields{})
		if err != nil {
			t.Fatalf("valid case %d failed: %v", i, err)
		}
		if i == 0 {
			if got.ProviderName != "Bandwagon" || got.RenewalAmountMinor == nil || *got.RenewalAmountMinor != 0 || got.RenewalCurrency != "USD" {
				t.Fatalf("unexpected parsed fields: %+v", got)
			}
		}
	}

	// 全 11 个 ISO 4217 币种白名单及小数位校验。
	wantDecimals := map[string]int{
		"CNY": 2, "USD": 2, "EUR": 2, "GBP": 2, "HKD": 2,
		"TWD": 2, "SGD": 2, "JPY": 0, "KRW": 0, "CAD": 2, "AUD": 2,
	}
	if len(currencyDecimals) != len(wantDecimals) {
		t.Fatalf("currencyDecimals len = %d, want %d", len(currencyDecimals), len(wantDecimals))
	}
	for cur, dec := range wantDecimals {
		if got, ok := currencyDecimals[cur]; !ok || got != dec {
			t.Fatalf("currencyDecimals[%q] = %d (%v), want %d", cur, got, ok, dec)
		}
	}

	invalidCases := []map[string]any{
		{"provider_name": strings.Repeat("a", 121)},
		{"provider_url": "javascript:alert(1)"},
		{"provider_url": "ftp://example.com/file"},
		{"provider_url": "not-a-url"},
		{"provider_url": "https://" + strings.Repeat("a", 495)},
		{"renewal_cycle": "weekly"},
		{"renewal_amount_minor": 0}, // 仅填 0 不填币种必须拒绝
		{"renewal_amount_minor": 100},
		{"renewal_currency": "USD"}, // 仅填币种不填金额必须拒绝
		{"renewal_amount_minor": -1, "renewal_currency": "USD"},
		{"renewal_amount_minor": 1000000000001, "renewal_currency": "USD"},
		{"renewal_amount_minor": 100, "renewal_currency": "BTC"},
		{"renewal_amount_minor": 12.5, "renewal_currency": "USD"},
	}
	for i, payload := range invalidCases {
		rawBytes, _ := json.Marshal(payload)
		var req map[string]json.RawMessage
		_ = json.Unmarshal(rawBytes, &req)
		if _, _, err := parseAssetFields(req, assetFields{}); err == nil {
			t.Fatalf("invalid case %d unexpectedly succeeded: %v", i, payload)
		}
	}

	// PATCH 增量保留：已有 1990 CNY，单改金额为 0 通过；单清空币种失败。
	cur := assetFields{RenewalAmountMinor: int64Ptr(1990), RenewalCurrency: "CNY"}
	reqZero, _ := json.Marshal(map[string]any{"renewal_amount_minor": 0})
	var mZero map[string]json.RawMessage
	_ = json.Unmarshal(reqZero, &mZero)
	parsedZero, _, err := parseAssetFields(mZero, cur)
	if err != nil || parsedZero.RenewalAmountMinor == nil || *parsedZero.RenewalAmountMinor != 0 || parsedZero.RenewalCurrency != "CNY" {
		t.Fatalf("patch amount=0 with existing currency failed: %+v err=%v", parsedZero, err)
	}
	reqClearCur, _ := json.Marshal(map[string]any{"renewal_currency": ""})
	var mClearCur map[string]json.RawMessage
	_ = json.Unmarshal(reqClearCur, &mClearCur)
	if _, _, err := parseAssetFields(mClearCur, cur); err == nil {
		t.Fatalf("clearing currency while keeping amount must fail")
	}
}

func int64Ptr(v int64) *int64 { return &v }

func TestAssetRenewGateAndExitLifecycleAndZeroReload(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	var probeCalls atomic.Int32
	g.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			probeCalls.Add(1)
			return contracts.ActionResult{OK: true, Result: map[string]any{"mode": "proxy", "latency_ms": 10, "exit_ip": "198.51.100.70"}}
		},
	})

	gid := int(g.id)
	revBefore := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision

	// 1. 强制 CAS：缺少 expected_expires_at 返回 400 missing_expected_expires_at；
	// expires_at 为空且无 target_date 时（含显式 base=today / base=expiry / 无 cycle）均返回 400 missing_expires_at。
	missingCAS := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{}, 400)
	if missingCAS["error"].(map[string]any)["code"] != "missing_expected_expires_at" {
		t.Fatalf("expected missing_expected_expires_at, got %v", missingCAS)
	}
	for _, body := range []map[string]any{
		{"expected_expires_at": nil},
		{"expected_expires_at": nil, "cycle": "monthly"},
		{"expected_expires_at": nil, "base": "today", "cycle": "monthly"},
		{"expected_expires_at": nil, "base": "expiry", "cycle": "monthly"},
	} {
		missExp := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", body, 400)
		if missExp["error"].(map[string]any)["code"] != "missing_expires_at" {
			t.Fatalf("body=%v expected missing_expires_at, got %v", body, missExp)
		}
	}

	// 2. PATCH 更新 5 个新资产字段（含 0 金额 + JPY），零 ConfigRevision 递增。
	gPatched := mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"provider_name":        "SakuraVPS",
		"provider_url":         "https://secure.sakura.ad.jp/panel",
		"renewal_cycle":        "monthly",
		"renewal_amount_minor": 0,
		"renewal_currency":     "jpy",
	}, 200)
	if gPatched["provider_name"] != "SakuraVPS" || gPatched["renewal_currency"] != "JPY" || gPatched["renewal_amount_minor"] != float64(0) {
		t.Fatalf("patched gate asset fields = %v", gPatched)
	}
	if got := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision; got != revBefore {
		t.Fatalf("gate asset patch bumped ConfigRevision: %d -> %d", revBefore, got)
	}

	// 3. 未设置到期时必须显式传 expected_expires_at: null 与 target_date；先设置初始到期日，再测 default base=expiry。
	futureBase := addMonthsClamped(time.Now(), 1)
	gRenew1 := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{
		"expected_expires_at": nil,
		"target_date":         futureBase.Format("2006-01-02"),
	}, 200)
	if gRenew1["expires_date"] != futureBase.Format("2006-01-02") {
		t.Fatalf("first renew expires_date = %v, want %s", gRenew1["expires_date"], futureBase.Format("2006-01-02"))
	}
	// CAS 冲突返回 409 expiry_conflict；缺 expected_expires_at 返回 400 missing_expected_expires_at。
	missingCAS2 := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{
		"target_date": "2029-02-28",
	}, 400)
	if missingCAS2["error"].(map[string]any)["code"] != "missing_expected_expires_at" {
		t.Fatalf("expected missing_expected_expires_at when omitted, got %v", missingCAS2)
	}
	conflict := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{
		"expected_expires_at": "2020-01-01",
	}, 409)
	if conflict["error"].(map[string]any)["code"] != "expiry_conflict" {
		t.Fatalf("expected expiry_conflict, got %v", conflict)
	}
	conflictNull := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{
		"expected_expires_at": nil,
	}, 409)
	if conflictNull["error"].(map[string]any)["code"] != "expiry_conflict" {
		t.Fatalf("expected expiry_conflict on null expected, got %v", conflictNull)
	}

	// 未过期时默认 base=expiry：从当前 expires_at 再加 1 月。
	wantNext := addMonthsClamped(futureBase, 1)
	gRenew2 := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{
		"expected_expires_at": gRenew1["expires_at"],
	}, 200)
	if gRenew2["expires_date"] != wantNext.Format("2006-01-02") {
		t.Fatalf("unexpired default base=expiry got %v, want %s", gRenew2["expires_date"], wantNext.Format("2006-01-02"))
	}

	// 已过期时默认 base=today；显式 base=expiry 从旧到期日推算。
	// 同时覆盖亚秒级 CAS 截断：DB 纳秒/微秒 vs JS 毫秒同一秒应匹配；相差 1 秒必须返回 409 expiry_conflict。
	oldExp := time.Now().In(time.Local).AddDate(0, -2, 0).Truncate(time.Second).Add(987654321 * time.Nanosecond)
	s.Store.Ent.Gate.UpdateOneID(gid).SetExpiresAt(oldExp).ExecX(ctx)
	conflictSec := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{
		"expected_expires_at": oldExp.Add(time.Second).UTC().Format(time.RFC3339Nano),
	}, 409)
	if conflictSec["error"].(map[string]any)["code"] != "expiry_conflict" {
		t.Fatalf("expected 409 expiry_conflict for +1s CAS mismatch, got %v", conflictSec)
	}
	gRenewToday := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{
		"expected_expires_at": oldExp.UTC().Truncate(time.Millisecond).Format(time.RFC3339Nano),
	}, 200)
	wantToday := addMonthsClamped(time.Now(), 1).Format("2006-01-02")
	if gRenewToday["expires_date"] != wantToday {
		t.Fatalf("expired default base=today got %v, want %s", gRenewToday["expires_date"], wantToday)
	}

	// target_date 显式续费到指定日期（当地 23:59:59）。
	gRenewTarget := mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/renew", map[string]any{
		"expected_expires_at": gRenewToday["expires_at"],
		"target_date":         "2029-02-28",
	}, 200)
	if gRenewTarget["expires_date"] != "2029-02-28" {
		t.Fatalf("target_date renew got %v", gRenewTarget["expires_date"])
	}
	if got := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision; got != revBefore {
		t.Fatalf("gate renew bumped ConfigRevision: %d -> %d", revBefore, got)
	}

	// 4. 不可续费出口类型（freedom / blackhole / node / source）均返回 400 invalid_expiry_target。
	directExit := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(gid), entexit.TagEQ("direct")).OnlyX(ctx)
	bhExit := s.Store.Ent.Exit.Create().SetKind(entexit.KindBlackhole).SetTag("bh-renew-test").SaveX(ctx)
	nodeRow := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "ss2022", "name": "n-exit", "skip_probe": true}, 200)
	nodeExit := s.Store.Ent.Exit.Create().SetKind(entexit.KindNode).SetExitNodeID(int(nodeRow["id"].(float64))).SetTag("node-renew-test").SaveX(ctx)
	src := s.Store.Ent.SubSource.Create().SetName("src-1").SetURL("https://sub.example.test/api").SaveX(ctx)
	srcExit := s.Store.Ent.Exit.Create().SetKind(entexit.KindSource).SetTag("src-renew-test").SetSource(map[string]any{"source_id": src.ID, "mode": "filter", "match": "HK"}).SaveX(ctx)
	for _, bad := range []*struct {
		name string
		id   int
	}{
		{"freedom", directExit.ID},
		{"blackhole", bhExit.ID},
		{"node", nodeExit.ID},
		{"source", srcExit.ID},
	} {
		badRes := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(bad.id)+"/renew", map[string]any{
			"expected_expires_at": nil,
			"cycle":               "monthly",
		}, 400)
		if badRes["error"].(map[string]any)["code"] != "invalid_expiry_target" {
			t.Fatalf("bad exit %s expected invalid_expiry_target, got %v", bad.name, badRes)
		}
	}

	// 5. 可续费外部出口：PATCH 资产字段 + POST /renew，零 ConfigRevision 递增，零探活触发，写审计。
	ex := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":                 "socks5",
		"remark":               "HomeISP",
		"address":              "203.0.113.88",
		"port":                 1080,
		"username":             "u",
		"password":             "p",
		"provider_name":        "ISP-Provider",
		"provider_url":         "https://isp.example.test",
		"renewal_cycle":        "quarterly",
		"renewal_amount_minor": 4500,
		"renewal_currency":     "USD",
		"expires_at":           "2026-11-30",
	}, 200)
	eid := int(ex["id"].(float64))
	mustJSON(t, admin, "POST", "/api/v1/admin/gates/"+itoa(gid)+"/routes", map[string]any{"exit_id": eid, "domain": "domain:renew.test", "priority": 1}, 200)
	s.Store.Ent.ExitBinding.Delete().ExecX(ctx)

	revBeforeExit := s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision
	probesBeforeExit := probeCalls.Load()

	// 纯元数据 PATCH 出口资产字段，不触发探活或重载。
	exPatched := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"provider_name": "ISP-Provider-V2",
	}, 200)
	if exPatched["provider_name"] != "ISP-Provider-V2" || exPatched["renewal_amount_minor"] != float64(4500) {
		t.Fatalf("exit metadata patch = %v", exPatched)
	}

	// 续费 11/30 + quarterly -> 2/28（严格月末夹取，base=expiry）。
	exRenewed := mustJSON(t, admin, "POST", "/api/v1/admin/exits/"+itoa(eid)+"/renew", map[string]any{
		"base":                "expiry",
		"expected_expires_at": "2026-11-30",
	}, 200)
	if exRenewed["expires_date"] != "2027-02-28" {
		t.Fatalf("exit renew 2026-11-30 + quarterly = %v, want 2027-02-28", exRenewed["expires_date"])
	}
	if probeCalls.Load() != probesBeforeExit || s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision != revBeforeExit {
		t.Fatalf("exit renew/patch triggered probes (%d->%d) or bumped rev (%d->%d)", probesBeforeExit, probeCalls.Load(), revBeforeExit, s.Store.Ent.Gate.GetX(ctx, gid).ConfigRevision)
	}

	// 校验审计日志写入 gate.renew 与 exit.renew。
	audits := s.Store.Ent.Audit.Query().AllX(ctx)
	var hasGateRenew, hasExitRenew bool
	for _, a := range audits {
		if a.Action == "gate.renew" && a.Target == "gate:"+itoa(gid) && a.Result == "ok" {
			hasGateRenew = true
		}
		if a.Action == "exit.renew" && a.Target == exitOwner(eid) && a.Result == "ok" {
			hasExitRenew = true
		}
	}
	if !hasGateRenew || !hasExitRenew {
		t.Fatalf("missing renew audits: gate=%v exit=%v", hasGateRenew, hasExitRenew)
	}
}

func TestAssetSummaryOriginalCurrencyAndUnsetCount(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()

	// Gate 1 (setupGate): 设置过期日期、CNY 月付 3000 分（30.00 CNY/月）。
	soon := time.Now().In(time.Local).AddDate(0, 0, 2).Format("2006-01-02")
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(g.id)), map[string]any{
		"expires_at":           soon,
		"renewal_cycle":        "monthly",
		"renewal_amount_minor": 3000,
		"renewal_currency":     "CNY",
	}, 200)

	// Gate 2 (active): 年付 12000 USD 分（1000 USD 分/月），未到期。
	g2 := pairFakeGate(t, admin)
	far := time.Now().In(time.Local).AddDate(0, 6, 0).Format("2006-01-02")
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(g2.id)), map[string]any{
		"expires_at":           far,
		"renewal_cycle":        "annual",
		"renewal_amount_minor": 12000,
		"renewal_currency":     "USD",
	}, 200)

	// Gate 3 (active): 显式 0 JPY 半年付 -> 算作已填金额（0），不计入 unset_amount_count！
	g3 := pairFakeGate(t, admin)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(int(g3.id)), map[string]any{
		"renewal_cycle":        "semiannual",
		"renewal_amount_minor": 0,
		"renewal_currency":     "JPY",
	}, 200)

	// Gate 4 (active): 未填金额 -> unset_amount_count +1。
	_ = pairFakeGate(t, admin)

	// Gate 5 (revoked): 已吊销，不计入成本或未填计数。
	g5 := pairFakeGate(t, admin)
	s.Store.Ent.Gate.UpdateOneID(int(g5.id)).SetStatus(gate.StatusRevoked).SetExpiresAt(time.Now().AddDate(0, 0, -1)).ExecX(ctx)

	// 系统外部出口 1：即将到期，季度付 900 USD 分 -> 300 USD 分/月（与 Gate 2 合计 1300 USD 分/月）。
	mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":                 "socks5",
		"remark":               "AdminExpiringExit",
		"address":              "203.0.113.21",
		"port":                 1080,
		"expires_at":           soon,
		"renewal_cycle":        "quarterly",
		"renewal_amount_minor": 900,
		"renewal_currency":     "USD",
	}, 200)

	// 系统外部出口 2：未填金额，已过期 -> expiring_exits +1，unset_amount_count +1。
	mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":       "http",
		"remark":     "AdminUnsetExpiredExit",
		"address":    "203.0.113.22",
		"port":       8080,
		"expires_at": time.Now().In(time.Local).AddDate(0, 0, -1).Format("2006-01-02"),
	}, 200)

	// 普通用户自有出口：必须被管理员汇总排除！
	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "sumuser@example.test", "password": "Passw0rd"}, 200)
	uid := int(u["id"].(float64))
	s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).
		SetKind(entexit.KindSocks5).
		SetRemark("UserOwnedIgnored").
		SetAddress("203.0.113.23").
		SetPort(1080).
		SetTag("user-ignored").
		SetExpiresAt(time.Now().AddDate(0, 0, -1)).
		SetRenewalCycle("monthly").
		SetRenewalAmountMinor(99999).
		SetRenewalCurrency("EUR").
		SetEnabled(true).
		SaveX(ctx)

	// 非管理员禁止访问 /admin/assets/summary。
	norm := &testClient{t: t, router: admin.router}
	mustJSON(t, norm, "POST", "/api/v1/auth/login", map[string]any{"email": "sumuser@example.test", "password": "Passw0rd"}, 200)
	mustJSON(t, norm, "GET", "/api/v1/admin/assets/summary", nil, 403)

	sum := mustJSON(t, admin, "GET", "/api/v1/admin/assets/summary", nil, 200)
	expGates := sum["expiring_gates"].([]any)
	expExits := sum["expiring_exits"].([]any)
	if len(expGates) != 1 || len(expExits) != 2 {
		t.Fatalf("expiring gates=%d exits=%d, full=%v", len(expGates), len(expExits), sum)
	}
	if int(sum["unset_amount_count"].(float64)) != 2 {
		t.Fatalf("unset_amount_count = %v, want 2 (Gate4 + Exit2; zero-amount Gate3 must not count)", sum["unset_amount_count"])
	}

	totalsRaw := sum["monthly_totals"].([]any)
	byCur := map[string]map[string]any{}
	for _, item := range totalsRaw {
		m := item.(map[string]any)
		byCur[m["currency"].(string)] = m
	}
	if _, hasEUR := byCur["EUR"]; hasEUR {
		t.Fatalf("user-owned EUR exit leaked into admin summary: %v", byCur)
	}
	if byCur["CNY"]["amount_minor"] != float64(3000) || byCur["CNY"]["decimals"] != float64(2) {
		t.Fatalf("CNY monthly total = %v", byCur["CNY"])
	}
	if byCur["USD"]["amount_minor"] != float64(1300) || byCur["USD"]["decimals"] != float64(2) {
		t.Fatalf("USD monthly total = %v", byCur["USD"])
	}
	if byCur["JPY"]["amount_minor"] != float64(0) || byCur["JPY"]["decimals"] != float64(0) {
		t.Fatalf("JPY monthly total = %v", byCur["JPY"])
	}
}

func TestSubInfoAndGateTrafficBackendStatusFields(t *testing.T) {
	parallelTest(t)
	loc := time.Local
	now := time.Date(2026, 6, 10, 14, 0, 0, 0, loc)

	// 1. subscriptionStatusFields: 用户 NULL -> unlimited；quota==0 && !unlimited -> idle（与 patterns.md:20 零额度中性态一致）；warning/critical/ok；reset_in_days。
	resetAnchor := time.Date(2026, 6, 5, 0, 0, 0, 0, loc)

	s, admin, g := setupGate(t)
	ctx := t.Context()

	// 直接测试 subscriptionStatusFields 各种边界。
	uUnlim := s.Store.Ent.User.Create().SetEmail("st-unlim@example.test").SetPasswordHash("x").SetUnlimited(true).SetQuota(0).SetMonthlyReset(false).SaveX(ctx)
	f1 := subscriptionStatusFields(uUnlim, nil, now)
	if f1["expiry_status"] != "unlimited" || f1["days_left"].(*int) != nil || f1["reset_in_days"].(*int) != nil || f1["traffic_state"] != "unlimited" {
		t.Fatalf("unlimited user status = %v", f1)
	}

	uZero := s.Store.Ent.User.Create().SetEmail("st-zero@example.test").SetPasswordHash("x").SetUnlimited(false).SetQuota(0).SetMonthlyReset(true).SetUsageResetAt(resetAnchor).SaveX(ctx)
	expSoon := time.Date(2026, 6, 15, 23, 59, 59, 0, loc)
	f2 := subscriptionStatusFields(uZero, &expSoon, now)
	if f2["expiry_status"] != "expiring" || *f2["days_left"].(*int) != 5 || *f2["reset_in_days"].(*int) != 25 || f2["traffic_state"] != "idle" {
		t.Fatalf("zero-quota user status = %v", f2)
	}

	uWarn := s.Store.Ent.User.Create().SetEmail("st-warn@example.test").SetPasswordHash("x").SetUnlimited(false).SetQuota(1000).SetUsed(850).SaveX(ctx)
	f3 := subscriptionStatusFields(uWarn, &expSoon, now)
	if f3["traffic_state"] != "warning" {
		t.Fatalf("85%% user traffic_state = %v, want warning", f3["traffic_state"])
	}
	uOK := s.Store.Ent.User.Create().SetEmail("st-ok@example.test").SetPasswordHash("x").SetUnlimited(false).SetQuota(1000).SetUsed(200).SaveX(ctx)
	expFar := time.Date(2026, 7, 10, 23, 59, 59, 0, loc)
	f4 := subscriptionStatusFields(uOK, &expFar, now)
	if f4["expiry_status"] != "ok" || *f4["days_left"].(*int) != 30 || f4["traffic_state"] != "ok" {
		t.Fatalf("ok user status = %v", f4)
	}

	// 2. /sub-info/:token 接入状态字段（先测 quota==0 && !unlimited -> idle，再更新 quota=10000 -> ok）。
	uSub := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "substatus@example.test", "password": "Passw0rd", "quota": 0, "unlimited": false, "monthly_reset": true,
	}, 200)
	uid := int(uSub["id"].(float64))
	subUser := s.Store.Ent.User.GetX(ctx, uid)
	if subUser.Role != user.RoleUser {
		t.Fatalf("expected user role")
	}
	lnk := s.Store.Ent.Link.Query().AllX(ctx)
	var tok string
	for _, l := range lnk {
		if l.UserID == uid {
			tok = l.Token
		}
	}
	subInfoZero := mustJSON(t, admin, "GET", "/api/v1/sub-info/"+tok, nil, 200)
	if subInfoZero["expiry_status"] != "unlimited" || subInfoZero["traffic_state"] != "idle" || subInfoZero["reset_in_days"] == nil {
		t.Fatalf("/sub-info zero-quota status fields = %v", subInfoZero)
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/users/"+itoa(uid), map[string]any{"quota": 10000, "unlimited": false}, 200)
	subInfo := mustJSON(t, admin, "GET", "/api/v1/sub-info/"+tok, nil, 200)
	if subInfo["expiry_status"] != "unlimited" || subInfo["traffic_state"] != "ok" || subInfo["reset_in_days"] == nil {
		t.Fatalf("/sub-info ok status fields = %v", subInfo)
	}

	// 3. gateTrafficState 与 /admin/gates 列表及详情接入。
	gid := int(g.id)
	// 未设置额度 -> unset，reset_in_days == nil
	gList1 := mustJSON(t, admin, "GET", "/api/v1/admin/gates", nil, 200)
	gItem1 := gList1["items"].([]any)[0].(map[string]any)
	if gItem1["traffic_state"] != "unset" || gItem1["reset_in_days"] != nil {
		t.Fatalf("unset gate traffic state = %v", gItem1)
	}
	// 设置额度但无观测 -> unknown，reset_in_days != nil
	curTraffic := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid)+"/traffic", nil, 200)
	mustJSON(t, admin, "PUT", "/api/v1/admin/gates/"+itoa(gid)+"/traffic", map[string]any{
		"quota": 1000, "mode": "sum", "reset_day": 15, "revision": curTraffic["revision"],
	}, 200)
	gDetail := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid), nil, 200)
	if gDetail["traffic_state"] != "unknown" || gDetail["reset_in_days"] == nil {
		t.Fatalf("unobserved gate traffic state = %v", gDetail)
	}
	// 上报 850 bytes -> warning
	g.sendHeartbeat(contracts.Heartbeat{Host: &contracts.HostSample{ObservedAt: time.Now(), NetRxBytes: uint64Ptr(400), NetTxBytes: uint64Ptr(450)}})
	// 确认至少有流量样本：直接再发一次递增到 850 字节。
	g.sendHeartbeat(contracts.Heartbeat{Host: &contracts.HostSample{ObservedAt: time.Now().Add(time.Second), NetRxBytes: uint64Ptr(800), NetTxBytes: uint64Ptr(900)}})
	gDetailWarn := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid), nil, 200)
	if gDetailWarn["traffic_state"] != "warning" {
		t.Fatalf("850/1000 gate traffic_state = %v, want warning", gDetailWarn["traffic_state"])
	}
	gListWarn := mustJSON(t, admin, "GET", "/api/v1/admin/gates", nil, 200)["items"].([]any)[0].(map[string]any)
	if gListWarn["traffic_state"] != "warning" || gListWarn["reset_in_days"] == nil {
		t.Fatalf("listGates traffic_state = %v", gListWarn)
	}
}

func uint64Ptr(v uint64) *uint64 { return &v }

func TestAssetWhitelistAntiLeakageAcrossAllNonAdminAndAIVews(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	ctx := t.Context()
	gid := int(g.id)

	sensitiveKeys := []string{
		"billing_note", "provider_name", "provider_url", "renewal_cycle", "renewal_amount_minor", "renewal_currency",
	}
	sensitiveMarkers := []string{
		"SECRET_GATE_NOTE_99", "SECRET_GATE_PROVIDER", "https://secret-gate.example.test/bill",
		"SECRET_EXIT_NOTE_88", "SECRET_EXIT_PROVIDER", "https://secret-exit.example.test/bill",
		"987654", "765432",
	}

	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"expires_at":           "2028-04-15",
		"billing_note":         "SECRET_GATE_NOTE_99",
		"provider_name":        "SECRET_GATE_PROVIDER",
		"provider_url":         "https://secret-gate.example.test/bill",
		"renewal_cycle":        "annual",
		"renewal_amount_minor": 987654,
		"renewal_currency":     "USD",
	}, 200)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "leakcheck@example.test", "password": "Passw0rd", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	norm := &testClient{t: t, router: admin.router}
	mustJSON(t, norm, "POST", "/api/v1/auth/login", map[string]any{"email": "leakcheck@example.test", "password": "Passw0rd"}, 200)

	// 普通用户禁止设置任何资产或备注字段。
	for _, field := range []string{"billing_note", "provider_name", "provider_url", "renewal_cycle", "renewal_amount_minor", "renewal_currency"} {
		body := map[string]any{"kind": "socks5", "address": "198.51.100.88", "port": 1080}
		switch field {
		case "renewal_amount_minor":
			body[field] = 100
		case "renewal_currency":
			body[field] = "USD"
		case "renewal_cycle":
			body[field] = "monthly"
		case "provider_url":
			body[field] = "https://example.test"
		default:
			body[field] = "forbidden"
		}
		mustJSON(t, norm, "POST", "/api/v1/me/exits", body, 403)
	}

	// 节点 + 用户出口 + 管理员出口（均填入敏感资产字段）。
	nodeRow := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "ss2022", "name": "node-leak", "skip_probe": true,
	}, 200)
	nid := int(nodeRow["id"].(float64))

	uExit := s.Store.Ent.Exit.Create().
		SetOwnerUserID(uid).
		SetKind(entexit.KindSocks5).
		SetRemark("UserExitClean").
		SetAddress("203.0.113.120").
		SetPort(1080).
		SetTag("u-leak-test").
		SetPolicyType("ss2022").
		SetExpiresAt(time.Now().AddDate(0, 1, 0)).
		SetBillingNote("SECRET_EXIT_NOTE_88").
		SetProviderName("SECRET_EXIT_PROVIDER").
		SetProviderURL("https://secret-exit.example.test/bill").
		SetRenewalCycle("monthly").
		SetRenewalAmountMinor(765432).
		SetRenewalCurrency("CNY").
		SetEnabled(true).
		SaveX(ctx)
	s.Store.Ent.Chain.Create().SetUserID(uid).SetName("ss2022").SetEntryNodeID(nid).SetExitID(uExit.ID).SetEnabled(true).SaveX(ctx)

	adminExit := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":                 "socks5",
		"remark":               "AdminExitLeak",
		"address":              "203.0.113.121",
		"port":                 1080,
		"billing_note":         "SECRET_EXIT_NOTE_88",
		"provider_name":        "SECRET_EXIT_PROVIDER",
		"provider_url":         "https://secret-exit.example.test/bill",
		"renewal_cycle":        "monthly",
		"renewal_amount_minor": 765432,
		"renewal_currency":     "CNY",
	}, 200)
	adminExitEnt := s.Store.Ent.Exit.GetX(ctx, int(adminExit["id"].(float64)))
	gateEnt := s.Store.Ent.Gate.GetX(ctx, gid)

	assertClean := func(label, raw string) {
		t.Helper()
		for _, k := range sensitiveKeys {
			if strings.Contains(raw, `"`+k+`"`) {
				t.Fatalf("%s leaked key %q: %s", label, k, raw)
			}
		}
		for _, m := range sensitiveMarkers {
			if strings.Contains(raw, m) {
				t.Fatalf("%s leaked value %q: %s", label, m, raw)
			}
		}
	}

	// 1. 基础 gateView 与 exitResourceView 自身从根源不输出敏感字段。
	assertClean("gateView", mustString(s.gateView(gateEnt)))
	ev, err := s.exitResourceView(ctx, adminExitEnt)
	if err != nil {
		t.Fatal(err)
	}
	assertClean("exitResourceView", mustString(ev))

	// 2. dsh 工具与草稿上下文视图。
	m, _ := s.ensureMCP()
	h := s.mcpHandler(m)
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"list_gates", map[string]any{}},
		{"get_gate", map[string]any{"gate_id": gid}},
		{"list_exits", map[string]any{}},
		{"get_proxy", map[string]any{"user_id": uid}},
	} {
		text, isErr := toolText(t, h, m.webToken, call.tool, call.args)
		if isErr {
			t.Fatalf("%s failed: %s", call.tool, text)
		}
		assertClean("mcp:"+call.tool, text)
	}

	// 模拟已生效草稿在 draftsForModel 中的输出（draft_results.go）。
	s.recordDraft(ctx, &Draft{
		ID:     "d-leak-check",
		Origin: DraftOriginAdminChat,
		Drawer: "drawer-leak",
		Steps:  []DraftStep{{Title: "检查 VPS"}},
	}, draftApplied, "", []int{nid}, []int{gid})
	assertClean("draftsForModel", mustString(s.draftsForModel(ctx, "drawer-leak")))

	// 3. 普通用户端点（/me/exits, /me/exits/:eid, /proxy, /me/nodes, /sub-info/:token）。
	assertClean("/me/exits", mustString(mustJSON(t, norm, "GET", "/api/v1/me/exits", nil, 200)))
	assertClean("/me/exits/:eid", mustString(mustJSON(t, norm, "GET", "/api/v1/me/exits/"+itoa(uExit.ID), nil, 200)))
	assertClean("/api/v1/proxy", mustString(mustJSON(t, norm, "GET", "/api/v1/proxy", nil, 200)))
	assertClean("/api/v1/me/nodes", mustString(mustJSON(t, norm, "GET", "/api/v1/me/nodes", nil, 200)))
	var userTok string
	for _, l := range s.Store.Ent.Link.Query().AllX(ctx) {
		if l.UserID == uid {
			userTok = l.Token
		}
	}
	assertClean("/api/v1/sub-info/:token", mustString(mustJSON(t, norm, "GET", "/api/v1/sub-info/"+userTok, nil, 200)))

	// 4. 管理员直出接口必须包含白名单注入的资产字段。
	adminGateGet := mustJSON(t, admin, "GET", "/api/v1/admin/gates/"+itoa(gid), nil, 200)
	if adminGateGet["billing_note"] != "SECRET_GATE_NOTE_99" || adminGateGet["provider_name"] != "SECRET_GATE_PROVIDER" || adminGateGet["renewal_amount_minor"] != float64(987654) {
		t.Fatalf("admin getGate missing asset fields: %v", adminGateGet)
	}
	adminGateList := mustJSON(t, admin, "GET", "/api/v1/admin/gates", nil, 200)["items"].([]any)[0].(map[string]any)
	if adminGateList["provider_url"] != "https://secret-gate.example.test/bill" || adminGateList["renewal_currency"] != "USD" {
		t.Fatalf("admin listGates missing asset fields: %v", adminGateList)
	}
	adminExitGet := mustJSON(t, admin, "GET", "/api/v1/admin/exits/"+itoa(adminExitEnt.ID), nil, 200)
	if adminExitGet["billing_note"] != "SECRET_EXIT_NOTE_88" || adminExitGet["provider_name"] != "SECRET_EXIT_PROVIDER" || adminExitGet["renewal_amount_minor"] != float64(765432) {
		t.Fatalf("admin getExit missing asset fields: %v", adminExitGet)
	}
	adminExitList := mustJSON(t, admin, "GET", "/api/v1/admin/exits", nil, 200)["items"].([]any)
	foundAdminExit := false
	for _, raw := range adminExitList {
		it := raw.(map[string]any)
		if int(it["id"].(float64)) == adminExitEnt.ID {
			foundAdminExit = true
			if it["provider_url"] != "https://secret-exit.example.test/bill" || it["renewal_currency"] != "CNY" {
				t.Fatalf("admin listExits missing asset fields: %v", it)
			}
		}
	}
	if !foundAdminExit {
		t.Fatalf("admin exit not found in listExits")
	}

	// 5. modelSafe 必须剥离 billing_note 与全部 5 个资产元信息字段。
	safe := modelSafe(map[string]any{
		"id":                   1,
		"name":                 "ok",
		"billing_note":         "SECRET_EXIT_NOTE_88",
		"provider_name":        "SECRET_EXIT_PROVIDER",
		"provider_url":         "https://secret-exit.example.test/bill",
		"renewal_cycle":        "monthly",
		"renewal_amount_minor": 765432,
		"renewal_currency":     "CNY",
	})
	assertClean("modelSafe", mustString(safe))
}

func TestCheckExpectedExpiresAtSubSecondCAS(t *testing.T) {
	parallelTest(t)
	cur := time.Date(2026, 11, 30, 23, 59, 59, 987654321, time.UTC)
	matchInputs := []string{
		"2026-11-30T23:59:59Z",
		"2026-11-30T23:59:59.987Z",
		"2026-11-30T23:59:59.987654Z",
		"2026-11-30T23:59:59.123456789Z",
		"2026-12-01T07:59:59.5+08:00",
	}
	for _, raw := range matchInputs {
		v := raw
		if err := checkExpectedExpiresAt(&cur, assetRenewRequest{hasExpected: true, ExpectedExpiresAt: &v}); err != nil {
			t.Fatalf("expected sub-second CAS match for %s, got err=%v", raw, err)
		}
	}

	mismatchInputs := []string{
		"2026-12-01T00:00:00Z",
		"2026-11-30T23:59:58.999999999Z",
	}
	for _, raw := range mismatchInputs {
		v := raw
		err := checkExpectedExpiresAt(&cur, assetRenewRequest{hasExpected: true, ExpectedExpiresAt: &v})
		re, ok := err.(*assetRenewError)
		if !ok || re.Status != 409 || re.Code != "expiry_conflict" {
			t.Fatalf("expected 409 expiry_conflict for %s, got %#v", raw, err)
		}
	}
}

func TestSourceExitRejectsExpiryAssetsAndSkipsExpiryAlerts(t *testing.T) {
	parallelTest(t)
	s, admin, _ := setupGate(t)
	ctx := t.Context()

	src := s.Store.Ent.SubSource.Create().SetName("src-expiry-guard").SetURL("https://sub.example.test/guard").SaveX(ctx)
	kvCache{s}.Store(ctx, src.ID, []string{"trojan://pass@203.0.113.17:443?sni=fixture.example#HK-Node"})

	assertInvalidExpiryTarget := func(label string, res map[string]any) {
		t.Helper()
		errObj, _ := res["error"].(map[string]any)
		if errObj["code"] != "invalid_expiry_target" {
			t.Fatalf("%s expected invalid_expiry_target, got %v", label, res)
		}
		if detail, _ := errObj["detail"].(string); !strings.Contains(detail, "订阅源") {
			t.Fatalf("%s expected detail containing 订阅源, got %q (err=%v)", label, detail, errObj)
		}
	}

	// 1. 新建 source 出口携带到期、财务备注或资产字段（含空值/null），必须返回 400 invalid_expiry_target。
	for i, badPayload := range []map[string]any{
		{"kind": "source", "source_id": src.ID, "mode": "filter", "match": "HK", "expires_at": "2027-01-01"},
		{"kind": "source", "source_id": src.ID, "mode": "filter", "match": "HK", "expires_at": ""},
		{"kind": "source", "source_id": src.ID, "mode": "filter", "match": "HK", "billing_note": "SrcSecret"},
		{"kind": "source", "source_id": src.ID, "mode": "filter", "match": "HK", "provider_name": "ShouldFail"},
		{"kind": "source", "source_id": src.ID, "mode": "filter", "match": "HK", "provider_url": "https://sub.example.test"},
		{"kind": "source", "source_id": src.ID, "mode": "filter", "match": "HK", "renewal_cycle": "monthly"},
		{"kind": "source", "source_id": src.ID, "mode": "filter", "match": "HK", "renewal_amount_minor": 1000, "renewal_currency": "USD"},
	} {
		res := mustJSON(t, admin, "POST", "/api/v1/admin/exits", badPayload, 400)
		assertInvalidExpiryTarget("create source exit case "+itoa(i), res)
	}

	// 2. 正常创建 source 出口后：
	//    - 纯元数据 PATCH（不含到期/财务/资产字段）与通用 PATCH（仅改 remark/source/enabled）必须成功；
	//    - 纯元数据 PATCH 与通用 PATCH（同时改 remark/source/enabled/pin_mode）携带到期、财务备注或资产字段一律返回 400 invalid_expiry_target。
	created := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":      "source",
		"remark":    "SrcClean",
		"source_id": src.ID,
		"mode":      "filter",
		"match":     "HK",
	}, 200)
	eid := int(created["id"].(float64))

	renamed := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"remark": "SrcRenamed",
	}, 200)
	if renamed["remark"] != "SrcRenamed" {
		t.Fatalf("pure remark patch on source exit failed: %v", renamed)
	}
	generalOK := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{
		"remark":    "SrcGeneralOK",
		"source_id": src.ID,
		"mode":      "filter",
		"match":     "HK",
		"enabled":   true,
	}, 200)
	if generalOK["remark"] != "SrcGeneralOK" {
		t.Fatalf("general patch without expiry/asset fields on source exit failed: %v", generalOK)
	}

	for i, patchBody := range []map[string]any{
		{"expires_at": "2027-05-01"},
		{"expires_at": nil},
		{"billing_note": "BadNote"},
		{"provider_name": "BadProvider"},
		{"provider_url": "https://sub.example.test"},
		{"renewal_cycle": "annual"},
		{"enabled": true, "expires_at": "2027-05-01"},
		{"enabled": true, "billing_note": "BadNoteGeneral"},
		{"enabled": true, "renewal_amount_minor": 500, "renewal_currency": "CNY"},
		{"remark": "SrcWithSourceAndExpiry", "source_id": src.ID, "mode": "filter", "match": "HK", "expires_at": "2027-05-01"},
		{"remark": "SrcWithSourceAndNote", "source_id": src.ID, "mode": "filter", "match": "HK", "billing_note": "BadNoteWithSource"},
		{"remark": "SrcWithSourceAndProvider", "source_id": src.ID, "mode": "filter", "match": "HK", "provider_name": "BadProviderWithSource"},
		{"remark": "SrcWithSourceAndCycle", "source_id": src.ID, "mode": "filter", "match": "HK", "renewal_cycle": "monthly"},
		{"pin_mode": "unrestricted", "renewal_amount_minor": 0, "renewal_currency": "JPY"},
	} {
		res := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), patchBody, 400)
		assertInvalidExpiryTarget("patch source exit case "+itoa(i), res)
	}

	// 可续费出口切换为 source：带到期/资产字段拦截；不带则允许并清理旧到期/财务/资产字段。
	socks := mustJSON(t, admin, "POST", "/api/v1/admin/exits", map[string]any{
		"kind":                 "socks5",
		"remark":               "ToSource",
		"address":              "203.0.113.88",
		"port":                 1080,
		"expires_at":           "2027-06-01",
		"billing_note":         "OldNote",
		"provider_name":        "OldProvider",
		"renewal_cycle":        "monthly",
		"renewal_amount_minor": 1000,
		"renewal_currency":     "USD",
	}, 200)
	socksID := int(socks["id"].(float64))
	assertInvalidExpiryTarget("convert socks5 to source with billing_note", mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(socksID), map[string]any{
		"kind":         "source",
		"source_id":    src.ID,
		"mode":         "filter",
		"match":        "HK",
		"billing_note": "ShouldReject",
	}, 400))
	converted := mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(socksID), map[string]any{
		"kind":      "source",
		"source_id": src.ID,
		"mode":      "filter",
		"match":     "HK",
	}, 200)
	if converted["kind"] != "source" || converted["expires_at"] != nil || converted["billing_note"] != "" || converted["provider_name"] != "" || converted["renewal_cycle"] != "" || converted["renewal_amount_minor"] != nil || converted["renewal_currency"] != "" {
		t.Fatalf("expected converting socks5->source to clear expiry/asset fields, got %v", converted)
	}

	// 3. 即使历史数据中 source 出口残留 expires_at，alertConditions 也不得为其触发 alertExitExpiry；
	//    同时纯改 remark 仍不受历史残留字段阻断。
	soon := time.Now().Add(24 * time.Hour)
	s.Store.Ent.Exit.UpdateOneID(eid).SetExpiresAt(soon).SetRenewalCycle("monthly").ExecX(ctx)
	mustJSON(t, admin, "PATCH", "/api/v1/admin/exits/"+itoa(eid), map[string]any{"remark": "SrcLegacyRemark"}, 200)
	conditions, err := s.alertConditions(ctx, time.Now(), defaultAlertRules())
	if err != nil {
		t.Fatalf("alertConditions failed: %v", err)
	}
	for _, cond := range conditions {
		if cond.Kind == alertExitExpiry && cond.ObjectID == eid {
			t.Fatalf("alertConditions emitted alertExitExpiry for source exit #%d: %+v", eid, cond)
		}
	}
}

func TestAgentStateMarksTombstonesApplied(t *testing.T) {
	parallelTest(t)
	s, _, fg := setupGate(t)
	ctx := t.Context()
	gid := int(fg.id)

	s.Store.Ent.Gate.UpdateOneID(gid).SetConfigRevision(5).ExecX(ctx)
	tombKey := "cred:test:1"
	tomb := credTombstone{
		GateID:          gid,
		NodeID:          1,
		UserID:          1,
		LinkID:          1,
		StatsKey:        "u1-n1",
		Reason:          credRevokeUserDisabled,
		RevokedAt:       time.Now().UTC().Add(-time.Minute),
		RevokedRevision: 4,
	}
	if _, err := s.Store.Ent.Resource.Create().
		SetKind(credTombstoneKind).
		SetKey(tombKey).
		SetOwnerID(gid).
		SetData(mustToMap(t, tomb)).
		Save(ctx); err != nil {
		t.Fatal(err)
	}

	code, body := fg.call("POST", "/api/v1/agent/state", contracts.GateState{
		AppliedRevision: 4,
	})
	if code != 200 {
		t.Fatalf("agent/state status=%d body=%v", code, body)
	}

	row, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(credTombstoneKind), resource.KeyEQ(tombKey)).
		Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var updated credTombstone
	if err := decodeResourceData(row.Data, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.AppliedAt == nil {
		t.Fatalf("expected agentState applied_revision=4 to mark tombstone applied_at, got %+v", updated)
	}
}

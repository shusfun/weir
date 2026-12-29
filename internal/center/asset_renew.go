package center

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

const (
	maxProviderNameLen          = 120
	maxProviderURLLen           = 500
	maxRenewalAmountMinor int64 = 1_000_000_000_000
)

// currencyDecimals 为固定 ISO 4217 币种白名单及其最小货币单位小数位数。
var currencyDecimals = map[string]int{
	"CNY": 2,
	"USD": 2,
	"EUR": 2,
	"GBP": 2,
	"HKD": 2,
	"TWD": 2,
	"SGD": 2,
	"JPY": 0,
	"KRW": 0,
	"CAD": 2,
	"AUD": 2,
}

var renewalCycleMonths = map[string]int{
	"monthly":    1,
	"quarterly":  3,
	"semiannual": 6,
	"annual":     12,
}

type assetFields struct {
	ProviderName       string
	ProviderURL        string
	RenewalCycle       string
	RenewalAmountMinor *int64
	RenewalCurrency    string
}

func (a assetFields) hasAny() bool {
	return a.ProviderName != "" ||
		a.ProviderURL != "" ||
		a.RenewalCycle != "" ||
		a.RenewalAmountMinor != nil ||
		a.RenewalCurrency != ""
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func gateAssetFieldsOf(g *ent.Gate) assetFields {
	if g == nil {
		return assetFields{}
	}
	return assetFields{
		ProviderName:       g.ProviderName,
		ProviderURL:        g.ProviderURL,
		RenewalCycle:       g.RenewalCycle,
		RenewalAmountMinor: cloneInt64Ptr(g.RenewalAmountMinor),
		RenewalCurrency:    g.RenewalCurrency,
	}
}

func exitAssetFieldsOf(e *ent.Exit) assetFields {
	if e == nil {
		return assetFields{}
	}
	return assetFields{
		ProviderName:       e.ProviderName,
		ProviderURL:        e.ProviderURL,
		RenewalCycle:       e.RenewalCycle,
		RenewalAmountMinor: cloneInt64Ptr(e.RenewalAmountMinor),
		RenewalCurrency:    e.RenewalCurrency,
	}
}

func hasAnyAdminAssetKey(req map[string]json.RawMessage) bool {
	for _, k := range []string{"billing_note", "provider_name", "provider_url", "renewal_cycle", "renewal_amount_minor", "renewal_currency"} {
		if _, ok := req[k]; ok {
			return true
		}
	}
	return false
}

func hasAnyExpiryOrAssetKey(req map[string]json.RawMessage) bool {
	if _, ok := req["expires_at"]; ok {
		return true
	}
	return hasAnyAdminAssetKey(req)
}

// parseAssetFields 对 5 个资产元信息字段执行三态解析与白名单校验：未传键沿用 cur，传 null 或空串清空。
// renewal_amount_minor 与 renewal_currency 强成对校验（同填或同空），严格区分 nil 与 0。
func parseAssetFields(req map[string]json.RawMessage, cur assetFields) (assetFields, bool, error) {
	out := assetFields{
		ProviderName:       cur.ProviderName,
		ProviderURL:        cur.ProviderURL,
		RenewalCycle:       cur.RenewalCycle,
		RenewalAmountMinor: cloneInt64Ptr(cur.RenewalAmountMinor),
		RenewalCurrency:    cur.RenewalCurrency,
	}
	present := false

	parseOptString := func(key string) (bool, string, error) {
		raw, ok := req[key]
		if !ok {
			return false, "", nil
		}
		present = true
		if strings.TrimSpace(string(raw)) == "null" {
			return true, "", nil
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			slog.Warn("parse asset renew string field failed", "field", key, "err", sanitizeReasonError(err))
			return true, "", wrapErrCause("invalid_"+key+": 字段格式须为字符串", err)
		}
		return true, strings.TrimSpace(s), nil
	}

	if ok, v, err := parseOptString("provider_name"); err != nil {
		return out, present, err
	} else if ok {
		if len(v) > maxProviderNameLen {
			return out, present, errors.New("invalid_provider_name: 供应商名称最多 120 字符")
		}
		out.ProviderName = v
	}

	if ok, v, err := parseOptString("provider_url"); err != nil {
		return out, present, err
	} else if ok {
		if len(v) > maxProviderURLLen {
			return out, present, errors.New("invalid_provider_url: 供应商网址最多 500 字符")
		}
		if v != "" {
			if strings.IndexFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
				return out, present, errors.New("invalid_provider_url: 供应商网址格式无效")
			}
			u, uerr := url.Parse(v)
			if uerr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
				return out, present, errors.New("invalid_provider_url: 供应商网址仅支持 http:// 或 https://")
			}
		}
		out.ProviderURL = v
	}

	if ok, v, err := parseOptString("renewal_cycle"); err != nil {
		return out, present, err
	} else if ok {
		if v != "" {
			if _, valid := renewalCycleMonths[v]; !valid {
				return out, present, errors.New("invalid_renewal_cycle: 续费周期仅支持 monthly / quarterly / semiannual / annual")
			}
		}
		out.RenewalCycle = v
	}

	if raw, ok := req["renewal_amount_minor"]; ok {
		present = true
		if strings.TrimSpace(string(raw)) == "null" {
			out.RenewalAmountMinor = nil
		} else {
			var amt int64
			if err := json.Unmarshal(raw, &amt); err != nil {
				slog.Warn("parse asset renew amount failed", "err", sanitizeReasonError(err))
				return out, present, wrapErrCause("invalid_renewal_amount: 续费金额须为最小货币单位整数", err)
			}
			if amt < 0 || amt > maxRenewalAmountMinor {
				return out, present, errors.New("invalid_renewal_amount: 续费金额须在 0 至 1000000000000 之间")
			}
			out.RenewalAmountMinor = &amt
		}
	}

	if ok, v, err := parseOptString("renewal_currency"); err != nil {
		return out, present, err
	} else if ok {
		v = strings.ToUpper(v)
		if v != "" {
			if _, allowed := currencyDecimals[v]; !allowed {
				return out, present, errors.New("invalid_renewal_currency: 不支持的币种")
			}
		}
		out.RenewalCurrency = v
	}

	if present || out.RenewalAmountMinor != nil || out.RenewalCurrency != "" {
		if (out.RenewalAmountMinor != nil) != (out.RenewalCurrency != "") {
			return out, present, errors.New("invalid_renewal_pricing: 续费金额与币种必须同时填写或同时留空")
		}
	}
	return out, present, nil
}

func applyAssetFieldsToGateUpdate(upd *ent.GateUpdateOne, a assetFields) {
	upd.SetProviderName(a.ProviderName).
		SetProviderURL(a.ProviderURL).
		SetRenewalCycle(a.RenewalCycle).
		SetRenewalCurrency(a.RenewalCurrency)
	if a.RenewalAmountMinor != nil {
		upd.SetRenewalAmountMinor(*a.RenewalAmountMinor)
	} else {
		upd.ClearRenewalAmountMinor()
	}
}

func applyAssetFieldsToExitUpdate(upd *ent.ExitUpdateOne, a assetFields) {
	upd.SetProviderName(a.ProviderName).
		SetProviderURL(a.ProviderURL).
		SetRenewalCycle(a.RenewalCycle).
		SetRenewalCurrency(a.RenewalCurrency)
	if a.RenewalAmountMinor != nil {
		upd.SetRenewalAmountMinor(*a.RenewalAmountMinor)
	} else {
		upd.ClearRenewalAmountMinor()
	}
}

func applyAssetAdminFields(v gin.H, billingNote string, a assetFields) {
	v["billing_note"] = billingNote
	v["provider_name"] = a.ProviderName
	v["provider_url"] = a.ProviderURL
	v["renewal_cycle"] = a.RenewalCycle
	v["renewal_amount_minor"] = cloneInt64Ptr(a.RenewalAmountMinor)
	v["renewal_currency"] = a.RenewalCurrency
}

// gateAssetAdminFields 仅在管理员直出接口注入 VPS 敏感财务与资产字段。
func gateAssetAdminFields(v gin.H, g *ent.Gate) {
	if g == nil {
		return
	}
	applyAssetAdminFields(v, g.BillingNote, gateAssetFieldsOf(g))
}

// exitAssetAdminFields 仅在管理员直出接口注入出口敏感财务与资产字段。
func exitAssetAdminFields(v gin.H, e *ent.Exit) {
	if e == nil {
		return
	}
	applyAssetAdminFields(v, e.BillingNote, exitAssetFieldsOf(e))
}

type assetRenewRequest struct {
	Base              string  `json:"base"`
	Cycle             string  `json:"cycle"`
	TargetDate        string  `json:"target_date"`
	ExpectedExpiresAt *string `json:"expected_expires_at"`
	hasExpected       bool
}

func (r *assetRenewRequest) UnmarshalJSON(data []byte) error {
	type alias struct {
		Base              string  `json:"base"`
		Cycle             string  `json:"cycle"`
		TargetDate        string  `json:"target_date"`
		ExpectedExpiresAt *string `json:"expected_expires_at"`
	}
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		_, r.hasExpected = raw["expected_expires_at"]
	}
	r.Base = a.Base
	r.Cycle = a.Cycle
	r.TargetDate = a.TargetDate
	r.ExpectedExpiresAt = a.ExpectedExpiresAt
	return nil
}

type assetRenewError struct {
	Status  int
	Code    string
	Message string
}

func (e *assetRenewError) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

func newAssetRenewError(status int, code, msg string) error {
	return &assetRenewError{Status: status, Code: code, Message: msg}
}

// addMonthsClamped 在 time.Local 下按日历月加周期并严格执行月末夹取（如 1/31 + 1 月 -> 2/28 或闰年 2/29），固定置当地 23:59:59。
func addMonthsClamped(base time.Time, months int) time.Time {
	loc := time.Local
	b := base.In(loc)
	y, m, d := b.Date()
	totalMonths := (y*12 + int(m) - 1) + months
	newY := totalMonths / 12
	newM := time.Month(totalMonths%12 + 1)
	lastDay := time.Date(newY, newM+1, 0, 0, 0, 0, 0, loc).Day()
	if d > lastDay {
		d = lastDay
	}
	return time.Date(newY, newM, d, 23, 59, 59, 0, loc)
}

func checkExpectedExpiresAt(current *time.Time, req assetRenewRequest) error {
	if !req.hasExpected {
		return newAssetRenewError(http.StatusBadRequest, "missing_expected_expires_at", "请显式传入 expected_expires_at（未设置到期时间请传 null）")
	}
	expected := ""
	if req.ExpectedExpiresAt != nil {
		expected = strings.TrimSpace(*req.ExpectedExpiresAt)
	}
	if expected == "" {
		if current != nil {
			return newAssetRenewError(http.StatusConflict, "expiry_conflict", "当前到期时间已变化，请刷新后重试")
		}
		return nil
	}
	if len(expected) == len("2006-01-02") {
		d, err := time.ParseInLocation("2006-01-02", expected, time.Local)
		if err != nil {
			return newAssetRenewError(http.StatusBadRequest, "invalid_expected_expires_at", "expected_expires_at 日期格式应为 YYYY-MM-DD")
		}
		if current == nil || current.In(time.Local).Format("2006-01-02") != d.Format("2006-01-02") {
			return newAssetRenewError(http.StatusConflict, "expiry_conflict", "当前到期时间已变化，请刷新后重试")
		}
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, expected)
	if err != nil {
		return newAssetRenewError(http.StatusBadRequest, "invalid_expected_expires_at", "expected_expires_at 请使用 YYYY-MM-DD 或 RFC3339 格式")
	}
	if current == nil || !current.UTC().Truncate(time.Second).Equal(parsed.UTC().Truncate(time.Second)) {
		return newAssetRenewError(http.StatusConflict, "expiry_conflict", "当前到期时间已变化，请刷新后重试")
	}
	return nil
}

func computeRenewedExpiry(current *time.Time, defaultCycle string, req assetRenewRequest, now time.Time) (time.Time, error) {
	base := strings.TrimSpace(req.Base)
	if base != "" && base != "today" && base != "expiry" {
		return time.Time{}, newAssetRenewError(http.StatusBadRequest, "invalid_renew_base", "续费基准仅支持 today 或 expiry")
	}
	reqCycle := strings.TrimSpace(req.Cycle)
	if reqCycle != "" {
		if _, ok := renewalCycleMonths[reqCycle]; !ok {
			return time.Time{}, newAssetRenewError(http.StatusBadRequest, "invalid_renewal_cycle", "续费周期仅支持 monthly / quarterly / semiannual / annual")
		}
	}
	if targetDate := strings.TrimSpace(req.TargetDate); targetDate != "" {
		if len(targetDate) != len("2006-01-02") {
			return time.Time{}, newAssetRenewError(http.StatusBadRequest, "invalid_target_date", "目标到期日期格式应为 YYYY-MM-DD")
		}
		d, err := time.ParseInLocation("2006-01-02", targetDate, time.Local)
		if err != nil {
			return time.Time{}, newAssetRenewError(http.StatusBadRequest, "invalid_target_date", "目标到期日期格式应为 YYYY-MM-DD")
		}
		return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 0, time.Local), nil
	}

	if current == nil {
		return time.Time{}, newAssetRenewError(http.StatusBadRequest, "missing_expires_at", "当前未设置到期时间，请显式传入 target_date")
	}

	effectiveCycle := reqCycle
	if effectiveCycle == "" {
		effectiveCycle = strings.TrimSpace(defaultCycle)
	}
	if effectiveCycle == "" {
		return time.Time{}, newAssetRenewError(http.StatusBadRequest, "missing_renewal_cycle", "续费周期为空，请指定 cycle 或 target_date")
	}
	months, ok := renewalCycleMonths[effectiveCycle]
	if !ok {
		return time.Time{}, newAssetRenewError(http.StatusBadRequest, "invalid_renewal_cycle", "续费周期仅支持 monthly / quarterly / semiannual / annual")
	}

	if base == "" {
		if st, _ := computeExpiry(current, now); st == "expired" {
			base = "today"
		} else {
			base = "expiry"
		}
	}

	var anchor time.Time
	switch base {
	case "today":
		anchor = now
	case "expiry":
		if current == nil {
			return time.Time{}, newAssetRenewError(http.StatusBadRequest, "missing_expires_at", "当前未设置到期时间，无法以到期日为基准续费")
		}
		anchor = *current
	default:
		return time.Time{}, newAssetRenewError(http.StatusBadRequest, "invalid_renew_base", "续费基准仅支持 today 或 expiry")
	}
	return addMonthsClamped(anchor, months), nil
}

func (s *Server) recordAssetAudit(ctx context.Context, actorID int, ip, action, target, result string) {
	if s.Store == nil || isPreview(ctx) {
		return
	}
	_, _ = s.Store.Ent.Audit.Create().
		SetActor(actorID).
		SetAction(action).
		SetTarget(target).
		SetResult(result).
		SetIP(ip).
		Save(ctx)
}

// renewGateByID 对 VPS 执行 CAS 保护下的续费更新：只改 expires_at 并记审计，绝不递增 ConfigRevision 或下发重载。
func (s *Server) renewGateByID(ctx context.Context, actorID int, ip string, gateID int, req assetRenewRequest) (*ent.Gate, error) {
	var saved *ent.Gate
	err := s.Store.Lock.Do(ctx, "gate-network:"+itoa(gateID), func(lockCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(lockCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()

		g, getErr := tx.Gate.Get(lockCtx, gateID)
		if getErr != nil {
			if ent.IsNotFound(getErr) {
				return newAssetRenewError(http.StatusNotFound, "gate_not_found", "VPS 不存在")
			}
			return getErr
		}
		if casErr := checkExpectedExpiresAt(g.ExpiresAt, req); casErr != nil {
			return casErr
		}
		nextExp, calcErr := computeRenewedExpiry(g.ExpiresAt, g.RenewalCycle, req, time.Now())
		if calcErr != nil {
			return calcErr
		}
		updated, saveErr := tx.Gate.UpdateOneID(g.ID).SetExpiresAt(nextExp).Save(lockCtx)
		if saveErr != nil {
			return saveErr
		}
		if cErr := tx.Commit(); cErr != nil {
			return cErr
		}
		saved = updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.recordAssetAudit(ctx, actorID, ip, "gate.renew", "gate:"+itoa(saved.ID), "ok")
	return saved, nil
}

func exitKindRenewable(kind entexit.Kind) bool {
	return kind != entexit.KindFreedom &&
		kind != entexit.KindBlackhole &&
		kind != entexit.KindNode &&
		kind != entexit.KindSource
}

// renewExitByID 对外部出口执行 CAS 保护下的续费更新：拒绝 freedom/blackhole/node/source，只改 expires_at，绝不触发重验或下发重载。
func (s *Server) renewExitByID(ctx context.Context, actorID int, ip string, exitID int, req assetRenewRequest) (*ent.Exit, error) {
	var saved *ent.Exit
	err := s.Store.Lock.Do(ctx, exitPolicyLockKey(exitID), func(lockCtx context.Context) error {
		tx, txErr := s.Store.Ent.Tx(lockCtx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()

		e, getErr := tx.Exit.Get(lockCtx, exitID)
		if getErr != nil {
			if ent.IsNotFound(getErr) {
				return newAssetRenewError(http.StatusNotFound, "exit_not_found", "出口不存在")
			}
			return getErr
		}
		if !exitKindRenewable(e.Kind) {
			return newAssetRenewError(http.StatusBadRequest, "invalid_expiry_target", "直连、拦截、内部节点与订阅源出口不支持续费")
		}
		if casErr := checkExpectedExpiresAt(e.ExpiresAt, req); casErr != nil {
			return casErr
		}
		nextExp, calcErr := computeRenewedExpiry(e.ExpiresAt, e.RenewalCycle, req, time.Now())
		if calcErr != nil {
			return calcErr
		}
		updated, saveErr := tx.Exit.UpdateOneID(e.ID).SetExpiresAt(nextExp).Save(lockCtx)
		if saveErr != nil {
			return saveErr
		}
		if cErr := tx.Commit(); cErr != nil {
			return cErr
		}
		saved = updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.recordAssetAudit(ctx, actorID, ip, "exit.renew", exitOwner(saved.ID), "ok")
	return saved, nil
}

func bindRenewRequest(c *gin.Context) (assetRenewRequest, bool) {
	var req assetRenewRequest
	if c.Request.ContentLength == 0 {
		return req, true
	}
	if !bind(c, &req) {
		return req, false
	}
	return req, true
}

func failRenewError(c *gin.Context, err error) {
	var re *assetRenewError
	if errors.As(err, &re) {
		failDetail(c, re.Status, re.Code, re.Message, nil)
		return
	}
	failInternal(c, 500, "save_failed", err)
}

func (s *Server) renewGate(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		failure(c, 400, "invalid_id")
		return
	}
	req, ok := bindRenewRequest(c)
	if !ok {
		return
	}
	g, err := s.renewGateByID(c.Request.Context(), c.GetInt("user_id"), c.ClientIP(), id, req)
	if err != nil {
		failRenewError(c, err)
		return
	}
	s.notifyConsole("gate", itoa(id))
	s.notifyConsole("notices", "")
	view := s.gateView(g)
	gateAssetAdminFields(view, g)
	c.JSON(200, view)
}

func (s *Server) renewExit(c *gin.Context) {
	id, ok := subParam(c, "eid")
	if !ok {
		return
	}
	req, ok := bindRenewRequest(c)
	if !ok {
		return
	}
	e, err := s.renewExitByID(c.Request.Context(), c.GetInt("user_id"), c.ClientIP(), id, req)
	if err != nil {
		failRenewError(c, err)
		return
	}
	s.notifyConsole("exits", itoa(id))
	s.notifyConsole("notices", "")
	v, err := s.exitResourceView(c.Request.Context(), e)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	exitAssetAdminFields(v, e)
	if err = s.exitShaperAdminFields(c.Request.Context(), v, e); err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, v)
}

type assetExpiringItem struct {
	ID                 int        `json:"id"`
	Name               string     `json:"name"`
	Kind               string     `json:"kind,omitempty"`
	ExpiresAt          *time.Time `json:"expires_at"`
	ExpiresDate        string     `json:"expires_date"`
	ExpiryStatus       string     `json:"expiry_status"`
	ExpiryDaysLeft     *int       `json:"expiry_days_left"`
	ProviderName       string     `json:"provider_name"`
	ProviderURL        string     `json:"provider_url"`
	RenewalCycle       string     `json:"renewal_cycle"`
	RenewalAmountMinor *int64     `json:"renewal_amount_minor"`
	RenewalCurrency    string     `json:"renewal_currency"`
	BillingNote        string     `json:"billing_note"`
}

type assetCurrencyTotal struct {
	Currency    string `json:"currency"`
	AmountMinor int64  `json:"amount_minor"`
	Decimals    int    `json:"decimals"`
	AssetCount  int    `json:"asset_count"`
}

type assetSummaryResponse struct {
	ExpiringGates    []assetExpiringItem  `json:"expiring_gates"`
	ExpiringExits    []assetExpiringItem  `json:"expiring_exits"`
	MonthlyTotals    []assetCurrencyTotal `json:"monthly_totals"`
	UnsetAmountCount int                  `json:"unset_amount_count"`
}

// adminAssetSummary 统计管理员视角下的即将到期/已过期 VPS 与系统外部出口、按原币种折算月均成本（不跨币种换算）与未填金额台数。
func (s *Server) adminAssetSummary(ctx context.Context) (*assetSummaryResponse, error) {
	gates, err := s.Store.Ent.Gate.Query().
		Where(gate.StatusEQ(gate.StatusActive)).
		Order(ent.Asc(gate.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	exits, err := s.Store.Ent.Exit.Query().
		Where(
			entexit.EnabledEQ(true),
			entexit.OwnerUserIDIsNil(),
			entexit.KindNotIn(entexit.KindFreedom, entexit.KindBlackhole, entexit.KindNode, entexit.KindSource),
		).
		Order(ent.Asc(entexit.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	out := &assetSummaryResponse{
		ExpiringGates: []assetExpiringItem{},
		ExpiringExits: []assetExpiringItem{},
		MonthlyTotals: []assetCurrencyTotal{},
	}

	annualizedByCurrency := map[string]int64{}
	countByCurrency := map[string]int{}

	accumulateCost := func(a assetFields) {
		if a.RenewalAmountMinor == nil {
			out.UnsetAmountCount++
			return
		}
		if a.RenewalCurrency == "" {
			return
		}
		months := renewalCycleMonths[a.RenewalCycle]
		if months <= 0 {
			return
		}
		weight := int64(12 / months)
		annualizedByCurrency[a.RenewalCurrency] += (*a.RenewalAmountMinor) * weight
		countByCurrency[a.RenewalCurrency]++
	}

	for _, g := range gates {
		a := gateAssetFieldsOf(g)
		accumulateCost(a)
		st, left := computeExpiry(g.ExpiresAt, now)
		if st == "expired" || st == "expiring" {
			out.ExpiringGates = append(out.ExpiringGates, assetExpiringItem{
				ID:                 g.ID,
				Name:               g.Name,
				ExpiresAt:          g.ExpiresAt,
				ExpiresDate:        formatExpiryDate(g.ExpiresAt),
				ExpiryStatus:       st,
				ExpiryDaysLeft:     left,
				ProviderName:       g.ProviderName,
				ProviderURL:        g.ProviderURL,
				RenewalCycle:       g.RenewalCycle,
				RenewalAmountMinor: cloneInt64Ptr(g.RenewalAmountMinor),
				RenewalCurrency:    g.RenewalCurrency,
				BillingNote:        g.BillingNote,
			})
		}
	}

	for _, e := range exits {
		a := exitAssetFieldsOf(e)
		accumulateCost(a)
		st, left := computeExpiry(e.ExpiresAt, now)
		if st == "expired" || st == "expiring" {
			out.ExpiringExits = append(out.ExpiringExits, assetExpiringItem{
				ID:                 e.ID,
				Name:               firstNonEmpty(e.Remark, e.Tag),
				Kind:               string(e.Kind),
				ExpiresAt:          e.ExpiresAt,
				ExpiresDate:        formatExpiryDate(e.ExpiresAt),
				ExpiryStatus:       st,
				ExpiryDaysLeft:     left,
				ProviderName:       e.ProviderName,
				ProviderURL:        e.ProviderURL,
				RenewalCycle:       e.RenewalCycle,
				RenewalAmountMinor: cloneInt64Ptr(e.RenewalAmountMinor),
				RenewalCurrency:    e.RenewalCurrency,
				BillingNote:        e.BillingNote,
			})
		}
	}

	sortExpiring := func(items []assetExpiringItem) {
		sort.Slice(items, func(i, j int) bool {
			if !items[i].ExpiresAt.Equal(*items[j].ExpiresAt) {
				return items[i].ExpiresAt.Before(*items[j].ExpiresAt)
			}
			return items[i].ID < items[j].ID
		})
	}
	sortExpiring(out.ExpiringGates)
	sortExpiring(out.ExpiringExits)

	currencies := make([]string, 0, len(annualizedByCurrency))
	for cur := range annualizedByCurrency {
		currencies = append(currencies, cur)
	}
	sort.Strings(currencies)
	for _, cur := range currencies {
		out.MonthlyTotals = append(out.MonthlyTotals, assetCurrencyTotal{
			Currency:    cur,
			AmountMinor: (annualizedByCurrency[cur] + 6) / 12,
			Decimals:    currencyDecimals[cur],
			AssetCount:  countByCurrency[cur],
		})
	}

	return out, nil
}

func (s *Server) assetSummaryHandler(c *gin.Context) {
	summary, err := s.adminAssetSummary(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, summary)
}

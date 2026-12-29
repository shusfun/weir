package center

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"math/big"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/dsh"
)

const (
	aiCostPolicyKey         = "ai-cost-policy"
	aiUsageDayKind          = "ai-usage-day"
	aiCostGateLockKey       = "ai-cost-gate"
	aiUsageMissingStreakKey = "ai-usage-missing-streak"
	aiAutoCooldownKey       = "ai-auto-cooldown"

	defaultDailyAutoRunsLimit = 10
	defaultAIRetentionDays    = 90
	costScaleDenom            = int64(10_000_000_000) // 1e6 tokens * 1e4 最小货币单位比例
	costScaleHalf             = int64(5_000_000_000)
	maxModelPricePerMillion   = int64(1_000_000_000_000_000)
)

var (
	errAIBudgetExceeded = errors.New("ai_budget_exceeded")
	errAIAutoCooldown   = errors.New("ai_auto_cooldown")
)

// aiModelPrice 保存单个模型按每百万 token 计、精确到 1e-4 最小货币单位的单价。
type aiModelPrice struct {
	InputPerMillion      *int64 `json:"input_per_million"`
	CacheReadPerMillion  *int64 `json:"cache_read_per_million"`
	CacheWritePerMillion *int64 `json:"cache_write_per_million"`
	OutputPerMillion     *int64 `json:"output_per_million"`
}

// aiCostPolicy 保存在设置键 ai-cost-policy 下，控制 AI 费用估算与硬预算闸门。
type aiCostPolicy struct {
	Currency               string                  `json:"currency"`
	Prices                 map[string]aiModelPrice `json:"prices"`
	DailyBudgetMinor       *int64                  `json:"daily_budget_minor"`
	MonthlyBudgetMinor     *int64                  `json:"monthly_budget_minor"`
	DailyAutoRunsLimit     int                     `json:"daily_auto_runs_limit"`
	AutoRunCooldownSeconds int                     `json:"auto_run_cooldown_seconds"`
	UsageRetentionDays     int                     `json:"usage_retention_days"`
}

type aiCostPolicyView struct {
	aiCostPolicy
	CurrencyDecimals    int      `json:"currency_decimals"`
	SupportedCurrencies []string `json:"supported_currencies"`
}

type aiHeadlessDayUsage struct {
	ByModel          map[string]dsh.ModelTokenCounters `json:"by_model"`
	Calls            int64                             `json:"calls"`
	AutoRuns         int64                             `json:"auto_runs"`
	EdgeOptAutoRuns  int64                             `json:"edge_opt_auto_runs"`
	UsageMissingRuns int64                             `json:"usage_missing_runs"`
}

type aiLayaDayUsage struct {
	LocalCalls     int64 `json:"local_calls"`
	LocalNoAPICost bool  `json:"local_no_api_cost"`
}

type aiUsageDayRecord struct {
	Day      string             `json:"day"`
	Timezone string             `json:"timezone"`
	Headless aiHeadlessDayUsage `json:"headless"`
	Laya     aiLayaDayUsage     `json:"laya"`
}

type aiCostSummary struct {
	Currency         string   `json:"currency"`
	CurrencyDecimals int      `json:"currency_decimals"`
	CostStatus       string   `json:"cost_status"` // known / unknown
	CostMinor        *int64   `json:"cost_minor"`
	PricedCostMinor  int64    `json:"priced_cost_minor"`
	UnpricedModels   []string `json:"unpriced_models"`
}

type aiHeadlessUsageView struct {
	aiHeadlessDayUsage
	Tokens dsh.ModelTokenCounters `json:"tokens"`
	aiCostSummary
}

type aiWebUsageView struct {
	Status  string                            `json:"status"` // ready / unknown
	ByModel map[string]dsh.ModelTokenCounters `json:"by_model"`
	Tokens  dsh.ModelTokenCounters            `json:"tokens"`
	aiCostSummary
}

type aiUsageDayView struct {
	Day      string              `json:"day"`
	Timezone string              `json:"timezone,omitempty"`
	Headless aiHeadlessUsageView `json:"headless"`
	Web      aiWebUsageView      `json:"web"`
	Laya     aiLayaDayUsage      `json:"laya"`
	aiCostSummary
}

func defaultAICostPolicy() aiCostPolicy {
	return aiCostPolicy{
		Currency:               "CNY",
		Prices:                 map[string]aiModelPrice{},
		DailyAutoRunsLimit:     defaultDailyAutoRunsLimit,
		AutoRunCooldownSeconds: 0,
		UsageRetentionDays:     defaultAIRetentionDays,
	}
}

func supportedCurrencyList() []string {
	out := make([]string, 0, len(currencyDecimals))
	for code := range currencyDecimals {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

func normalizeAndValidateAICostPolicy(p aiCostPolicy) (aiCostPolicy, error) {
	p.Currency = strings.ToUpper(strings.TrimSpace(p.Currency))
	if _, ok := currencyDecimals[p.Currency]; !ok {
		return p, errors.New("unsupported currency")
	}
	if p.DailyBudgetMinor != nil && (*p.DailyBudgetMinor < 0 || *p.DailyBudgetMinor > maxRenewalAmountMinor) {
		return p, errors.New("invalid daily_budget_minor")
	}
	if p.MonthlyBudgetMinor != nil && (*p.MonthlyBudgetMinor < 0 || *p.MonthlyBudgetMinor > maxRenewalAmountMinor) {
		return p, errors.New("invalid monthly_budget_minor")
	}
	if p.DailyAutoRunsLimit < 0 || p.DailyAutoRunsLimit > 500 {
		return p, errors.New("invalid daily_auto_runs_limit")
	}
	if p.AutoRunCooldownSeconds < 0 || p.AutoRunCooldownSeconds > 86400 {
		return p, errors.New("invalid auto_run_cooldown_seconds")
	}
	if p.UsageRetentionDays < 7 || p.UsageRetentionDays > 365 {
		return p, errors.New("invalid usage_retention_days")
	}
	cleanPrices := make(map[string]aiModelPrice, len(p.Prices))
	for rawName, pr := range p.Prices {
		name := strings.TrimSpace(rawName)
		if name == "" || len(name) > 120 || strings.ContainsAny(name, "\r\n\t") {
			return p, errors.New("invalid model name")
		}
		for _, ptr := range []*int64{pr.InputPerMillion, pr.CacheReadPerMillion, pr.CacheWritePerMillion, pr.OutputPerMillion} {
			if ptr != nil && (*ptr < 0 || *ptr > maxModelPricePerMillion) {
				return p, errors.New("invalid model price")
			}
		}
		if _, dup := cleanPrices[name]; dup {
			return p, errors.New("duplicate model price")
		}
		cleanPrices[name] = pr
	}
	p.Prices = cleanPrices
	return p, nil
}

func readAICostPolicy(ctx context.Context, client *ent.SettingClient) (aiCostPolicy, error) {
	p := defaultAICostPolicy()
	row, err := client.Query().Where(setting.KeyEQ(aiCostPolicyKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err := decodeStrict(row.Value, &p); err != nil {
		return p, err
	}
	return normalizeAndValidateAICostPolicy(p)
}

func (s *Server) aiCostPolicy(ctx context.Context) (aiCostPolicy, error) {
	return readAICostPolicy(ctx, s.Store.Ent.Setting)
}

func (s *Server) saveAICostPolicy(ctx context.Context, p aiCostPolicy) error {
	norm, err := normalizeAndValidateAICostPolicy(p)
	if err != nil {
		return err
	}
	normMap, encErr := toMap(norm)
	if encErr != nil {
		return encErr
	}
	return s.Store.Lock.Do(ctx, aiCostGateLockKey, func(ctx context.Context) error {
		return s.Store.Ent.Setting.Create().
			SetKey(aiCostPolicyKey).
			SetValue(normMap).
			OnConflictColumns(setting.FieldKey).
			UpdateNewValues().
			Exec(ctx)
	})
}

func (s *Server) aiCostRoutes(admin *gin.RouterGroup) {
	admin.GET("/ai/cost-policy", s.getAICostPolicy)
	admin.PUT("/ai/cost-policy", s.putAICostPolicy)
	admin.GET("/ai/usage", s.getAIUsage)
}

func (s *Server) getAICostPolicy(c *gin.Context) {
	p, err := s.aiCostPolicy(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "ai_cost_policy_unavailable", err)
		return
	}
	c.JSON(200, aiCostPolicyView{
		aiCostPolicy:        p,
		CurrencyDecimals:    currencyDecimals[p.Currency],
		SupportedCurrencies: supportedCurrencyList(),
	})
}

func (s *Server) putAICostPolicy(c *gin.Context) {
	req := defaultAICostPolicy()
	if !bindAdminSettings(c, &req) {
		return
	}
	norm, err := normalizeAndValidateAICostPolicy(req)
	if err != nil {
		failure(c, 422, "invalid_ai_cost_policy")
		return
	}
	ctx := c.Request.Context()
	if err := s.Store.Lock.Do(ctx, aiCostGateLockKey, func(ctx context.Context) error {
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		normMap, encErr := toMap(norm)
		if encErr != nil {
			return encErr
		}
		if err := tx.Setting.Create().SetKey(aiCostPolicyKey).SetValue(normMap).
			OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
			return err
		}
		if err := tx.Audit.Create().
			SetActor(c.GetInt("user_id")).
			SetAction("settings.ai-cost-policy").
			SetTarget(aiCostPolicyKey).
			SetResult("ok").
			SetDetail(map[string]any{"trace_id": c.GetString("trace_id"), "currency": norm.Currency, "daily_auto_runs_limit": norm.DailyAutoRunsLimit}).
			Exec(ctx); err != nil {
			return err
		}
		return tx.Commit()
	}); err != nil {
		failInternal(c, 503, "save_failed", err)
		return
	}
	c.JSON(200, aiCostPolicyView{
		aiCostPolicy:        norm,
		CurrencyDecimals:    currencyDecimals[norm.Currency],
		SupportedCurrencies: supportedCurrencyList(),
	})
}

func (s *Server) aiBusinessLocation(ctx context.Context) (*time.Location, string) {
	tz := "UTC"
	if p, err := s.aiProfile(ctx); err == nil && p.Effective.Timezone != nil && strings.TrimSpace(*p.Effective.Timezone) != "" {
		tz = strings.TrimSpace(*p.Effective.Timezone)
	}
	if tz == "Local" {
		return time.UTC, "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC, "UTC"
	}
	return loc, tz
}

// calcModelUsageCostNum 计算单模型在 1e10 分母下的精确费用分子；任意非零 disjoint token 缺单价则返回 ok=false（不算 0）。
func calcModelUsageCostNum(c dsh.ModelTokenCounters, model string, policy aiCostPolicy) (*big.Int, bool) {
	input := max(int64(0), c.InputTokens)
	cacheRead := max(int64(0), c.CacheReadTokens)
	cacheWrite := max(int64(0), c.CacheWriteTokens)
	output := max(int64(0), c.OutputTokens)
	total := max(int64(0), c.TotalTokens)
	if input == 0 && cacheRead == 0 && cacheWrite == 0 && output == 0 {
		if total > 0 {
			// 仅上报 total_tokens 但缺明细，保守标未知而非误计为 0。
			return nil, false
		}
		return big.NewInt(0), true
	}
	price, hasModel := policy.Prices[model]
	if !hasModel {
		return nil, false
	}
	num := big.NewInt(0)
	addTerm := func(tokens int64, rate *int64) bool {
		if tokens <= 0 {
			return true
		}
		if rate == nil || *rate < 0 {
			return false
		}
		num.Add(num, new(big.Int).Mul(big.NewInt(tokens), big.NewInt(*rate)))
		return true
	}
	if !addTerm(input, price.InputPerMillion) ||
		!addTerm(cacheRead, price.CacheReadPerMillion) ||
		!addTerm(cacheWrite, price.CacheWritePerMillion) ||
		!addTerm(output, price.OutputPerMillion) {
		return nil, false
	}
	return num, true
}

func roundMinorHalfUp(num *big.Int) int64 {
	if num == nil || num.Sign() <= 0 {
		return 0
	}
	sum := new(big.Int).Add(num, big.NewInt(costScaleHalf))
	q := new(big.Int).Div(sum, big.NewInt(costScaleDenom))
	if !q.IsInt64() {
		return maxRenewalAmountMinor
	}
	return q.Int64()
}

func summarizeUsageSetCost(byModel map[string]dsh.ModelTokenCounters, policy aiCostPolicy) aiCostSummary {
	dec := currencyDecimals[policy.Currency]
	totalNum := big.NewInt(0)
	unpriced := []string{}
	for model, counters := range byModel {
		num, ok := calcModelUsageCostNum(counters, model, policy)
		if !ok {
			unpriced = append(unpriced, model)
			continue
		}
		totalNum.Add(totalNum, num)
	}
	sort.Strings(unpriced)
	pricedMinor := roundMinorHalfUp(totalNum)
	out := aiCostSummary{
		Currency:         policy.Currency,
		CurrencyDecimals: dec,
		CostStatus:       "known",
		PricedCostMinor:  pricedMinor,
		UnpricedModels:   unpriced,
	}
	if len(unpriced) > 0 {
		out.CostStatus = "unknown"
		out.CostMinor = nil
	} else {
		val := pricedMinor
		out.CostMinor = &val
	}
	return out
}

func markCostUnknown(s aiCostSummary) aiCostSummary {
	s.CostStatus = "unknown"
	s.CostMinor = nil
	return s
}

func isEdgeOptimizeProfile(profile string) bool {
	switch strings.TrimSpace(profile) {
	case "edge-optimize", "automatic-edge-optimize":
		return true
	default:
		return false
	}
}

func addCounters(dst, add dsh.ModelTokenCounters) dsh.ModelTokenCounters {
	dst.InputTokens += max(int64(0), add.InputTokens)
	dst.OutputTokens += max(int64(0), add.OutputTokens)
	dst.TotalTokens += max(int64(0), add.TotalTokens)
	dst.CacheReadTokens += max(int64(0), add.CacheReadTokens)
	dst.CacheWriteTokens += max(int64(0), add.CacheWriteTokens)
	dst.ReasoningTokens += max(int64(0), add.ReasoningTokens)
	dst.Calls += max(int64(0), add.Calls)
	return dst
}

func mergeModelCounters(dst map[string]dsh.ModelTokenCounters, src map[string]dsh.ModelTokenCounters) map[string]dsh.ModelTokenCounters {
	if dst == nil {
		dst = map[string]dsh.ModelTokenCounters{}
	}
	for model, counters := range src {
		dst[model] = addCounters(dst[model], counters)
	}
	return dst
}

func sumAllModelCounters(byModel map[string]dsh.ModelTokenCounters) dsh.ModelTokenCounters {
	var total dsh.ModelTokenCounters
	for _, c := range byModel {
		total = addCounters(total, c)
	}
	return total
}

func emptyAIUsageDay(day, tz string) aiUsageDayRecord {
	return aiUsageDayRecord{
		Day:      day,
		Timezone: tz,
		Headless: aiHeadlessDayUsage{ByModel: map[string]dsh.ModelTokenCounters{}},
		Laya:     aiLayaDayUsage{LocalNoAPICost: true},
	}
}

func decodeAIUsageDay(row *ent.Resource, fallbackTZ string) (aiUsageDayRecord, error) {
	rec := emptyAIUsageDay(row.Key, fallbackTZ)
	if err := decodeStrict(row.Data, &rec); err != nil {
		return rec, err
	}
	if rec.Day == "" {
		rec.Day = row.Key
	}
	if rec.Timezone == "" {
		rec.Timezone = fallbackTZ
	}
	if rec.Headless.ByModel == nil {
		rec.Headless.ByModel = map[string]dsh.ModelTokenCounters{}
	}
	rec.Laya.LocalNoAPICost = true
	return rec, nil
}

func loadAIUsageDayTx(ctx context.Context, tx *ent.Tx, dayKey, tz string) (aiUsageDayRecord, bool, error) {
	row, err := tx.Resource.Query().Where(resource.KindEQ(aiUsageDayKind), resource.KeyEQ(dayKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return emptyAIUsageDay(dayKey, tz), false, nil
	}
	if err != nil {
		return aiUsageDayRecord{}, false, err
	}
	rec, err := decodeAIUsageDay(row, tz)
	return rec, true, err
}

func saveAIUsageDayTx(ctx context.Context, tx *ent.Tx, dayKey string, rec aiUsageDayRecord, exists bool) error {
	rec.Day = dayKey
	rec.Laya.LocalNoAPICost = true
	if rec.Headless.ByModel == nil {
		rec.Headless.ByModel = map[string]dsh.ModelTokenCounters{}
	}
	data, encErr := toMap(rec)
	if encErr != nil {
		return encErr
	}
	if exists {
		_, err := tx.Resource.Update().Where(resource.KindEQ(aiUsageDayKind), resource.KeyEQ(dayKey)).SetData(data).Save(ctx)
		return err
	}
	return tx.Resource.Create().SetKind(aiUsageDayKind).SetKey(dayKey).SetOwnerID(0).SetData(data).Exec(ctx)
}

func (s *Server) readDSHWebUsage() dsh.WebUsageSummary {
	out := dsh.WebUsageSummary{
		SchemaVersion:  1,
		WebUsageStatus: "unknown",
		DefaultModel:   dsh.ReadDefaultWebModel(s.dshLayout().State()),
		Days:           map[string]dsh.WebUsageDay{},
	}
	path := filepath.Join(s.dshLayout().Status(), "usage.json")
	var parsed dsh.WebUsageSummary
	if err := dsh.ReadJSON(path, &parsed); err != nil {
		return out
	}
	if parsed.WebUsageStatus != "ready" {
		if parsed.DefaultModel != "" {
			out.DefaultModel = parsed.DefaultModel
		}
		if parsed.Error != "" {
			out.Error = parsed.Error
		}
		return out
	}
	if parsed.Days == nil {
		parsed.Days = map[string]dsh.WebUsageDay{}
	}
	if parsed.DefaultModel == "" {
		parsed.DefaultModel = out.DefaultModel
	}
	return parsed
}

func currentPeriodAIUsageTx(ctx context.Context, client *ent.ResourceClient, tz string, nowInTZ time.Time) (today aiUsageDayRecord, monthHeadless map[string]dsh.ModelTokenCounters, todayExists bool, err error) {
	todayKey := nowInTZ.Format(time.DateOnly)
	monthPrefix := nowInTZ.Format("2006-01-")
	today = emptyAIUsageDay(todayKey, tz)
	monthHeadless = map[string]dsh.ModelTokenCounters{}
	rows, err := client.Query().Where(resource.KindEQ(aiUsageDayKind), resource.KeyHasPrefix(monthPrefix)).All(ctx)
	if err != nil {
		return today, nil, false, err
	}
	for _, row := range rows {
		rec, decErr := decodeAIUsageDay(row, tz)
		if decErr != nil {
			return today, nil, false, decErr
		}
		monthHeadless = mergeModelCounters(monthHeadless, rec.Headless.ByModel)
		if row.Key == todayKey {
			today = rec
			todayExists = true
		}
	}
	return today, monthHeadless, todayExists, nil
}

func (s *Server) todayAIUsage(ctx context.Context, now time.Time) (aiUsageDayRecord, error) {
	loc, tz := s.aiBusinessLocation(ctx)
	if now.IsZero() {
		now = time.Now()
	}
	dayKey := now.In(loc).Format(time.DateOnly)
	row, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(aiUsageDayKind), resource.KeyEQ(dayKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return emptyAIUsageDay(dayKey, tz), nil
	}
	if err != nil {
		return aiUsageDayRecord{}, err
	}
	return decodeAIUsageDay(row, tz)
}

// checkAndReserveAIRun 在单点闸门内校验日/月费用上限、自动执行次数（含优选单日次数）与冷却时间，并对自动任务原子预占配额。
func (s *Server) checkAndReserveAIRun(ctx context.Context, automatic bool, profile string) (release func(), dayKey string, err error) {
	release = func() {}
	loc, tz := s.aiBusinessLocation(ctx)
	isEdgeOptAuto := automatic && isEdgeOptimizeProfile(profile)
	var cooldownToken string
	var reservedAuto bool
	err = s.Store.Lock.Do(ctx, aiCostGateLockKey, func(ctx context.Context) error {
		nowInTZ := time.Now().In(loc)
		dayKey = nowInTZ.Format(time.DateOnly)
		monthPrefix := nowInTZ.Format("2006-01-")

		// SQLite 测试库单连接下，持有 Ent 事务时再调用 Store.KV 会争抢连接池；冷却读写置于 tx 外且仍在 aiCostGateLockKey 锁内串行。
		var cooldownActive bool
		if automatic {
			var kvErr error
			if _, cooldownActive, kvErr = s.Store.KV.Get(ctx, aiAutoCooldownKey); kvErr != nil {
				return kvErr
			}
		}

		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()

		policy, err := readAICostPolicy(ctx, tx.Setting)
		if err != nil {
			return err
		}
		var opt aiOptimizationSettings
		if isEdgeOptAuto {
			opt, err = readAIOptimizationSettings(ctx, tx.Setting)
			if err != nil {
				return err
			}
		}
		today, monthHeadless, todayExists, err := currentPeriodAIUsageTx(ctx, tx.Resource, tz, nowInTZ)
		if err != nil {
			return err
		}
		todayModels := mergeModelCounters(nil, today.Headless.ByModel)
		monthModels := mergeModelCounters(nil, monthHeadless)
		web := s.readDSHWebUsage()
		if web.WebUsageStatus == "ready" {
			if wd, ok := web.Days[dayKey]; ok {
				todayModels = mergeModelCounters(todayModels, wd.ByModel)
			}
			for dKey, wd := range web.Days {
				if strings.HasPrefix(dKey, monthPrefix) {
					monthModels = mergeModelCounters(monthModels, wd.ByModel)
				}
			}
		}
		todayCost := summarizeUsageSetCost(todayModels, policy)
		monthCost := summarizeUsageSetCost(monthModels, policy)
		if policy.DailyBudgetMinor != nil && todayCost.PricedCostMinor >= *policy.DailyBudgetMinor {
			return errAIBudgetExceeded
		}
		if policy.MonthlyBudgetMinor != nil && monthCost.PricedCostMinor >= *policy.MonthlyBudgetMinor {
			return errAIBudgetExceeded
		}
		if !automatic {
			return nil
		}
		if today.Headless.AutoRuns >= int64(policy.DailyAutoRunsLimit) {
			return errAIBudgetExceeded
		}
		if isEdgeOptAuto && today.Headless.EdgeOptAutoRuns >= int64(opt.MaxDailyRuns) {
			return errAIBudgetExceeded
		}
		if policy.AutoRunCooldownSeconds > 0 && cooldownActive {
			return errAIAutoCooldown
		}
		today.Headless.AutoRuns++
		if isEdgeOptAuto {
			today.Headless.EdgeOptAutoRuns++
		}
		if err := saveAIUsageDayTx(ctx, tx, dayKey, today, todayExists); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		reservedAuto = true
		if policy.AutoRunCooldownSeconds > 0 {
			cooldownToken = randomHex(12)
			_ = s.Store.KV.Set(ctx, aiAutoCooldownKey, cooldownToken, time.Duration(policy.AutoRunCooldownSeconds)*time.Second)
		}
		return nil
	})
	if err != nil || !reservedAuto {
		return func() {}, dayKey, err
	}
	targetDay := dayKey
	var releaseOnce sync.Once
	return func() {
		releaseOnce.Do(func() {
			st, ready := s.storeSnapshot()
			if !ready || st == nil || st.Lock == nil || st.Ent == nil {
				slog.WarnContext(ctx, "ai budget release skipped: store closed", "day", targetDay, "err", sanitizeReasonError(errStoreClosed))
				return
			}
			relCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := st.Lock.Do(relCtx, aiCostGateLockKey, func(ctx context.Context) error {
				if err := func() error {
					tx, err := st.Ent.Tx(ctx)
					if err != nil {
						return err
					}
					defer tx.Rollback()
					rec, exists, err := loadAIUsageDayTx(ctx, tx, targetDay, tz)
					if err != nil || !exists {
						return err
					}
					changed := false
					if rec.Headless.AutoRuns > 0 {
						rec.Headless.AutoRuns--
						changed = true
					}
					if isEdgeOptAuto && rec.Headless.EdgeOptAutoRuns > 0 {
						rec.Headless.EdgeOptAutoRuns--
						changed = true
					}
					if !changed {
						return nil
					}
					if err := saveAIUsageDayTx(ctx, tx, targetDay, rec, true); err != nil {
						return err
					}
					return tx.Commit()
				}(); err != nil {
					return err
				}
				if cooldownToken != "" && st.KV != nil {
					if cur, ok, err := st.KV.Get(ctx, aiAutoCooldownKey); err == nil && ok && cur == cooldownToken {
						_ = st.KV.Del(ctx, aiAutoCooldownKey)
					}
				}
				return nil
			}); err != nil {
				slog.WarnContext(relCtx, "ai budget release failed", "day", targetDay, "err", sanitizeReasonError(err))
			}
		})
	}, targetDay, nil
}

// recordDSHRunUsage 在同把账本锁内记入单次 headless 调用的 token、调用次数与缺失计数。
func (s *Server) recordDSHRunUsage(ctx context.Context, dayKey string, res dsh.Result, callErr error) {
	executed := callErr == nil || res.Completed || res.SessionID != "" || res.Usage != nil || res.Final != ""
	if !executed {
		return
	}
	loc, tz := s.aiBusinessLocation(ctx)
	if dayKey == "" {
		dayKey = time.Now().In(loc).Format(time.DateOnly)
	}
	st, ready := s.storeSnapshot()
	if !ready || st.Lock == nil || st.Ent == nil {
		return
	}
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = st.Lock.Do(recCtx, aiCostGateLockKey, func(ctx context.Context) error {
		tx, err := st.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		rec, exists, err := loadAIUsageDayTx(ctx, tx, dayKey, tz)
		if err != nil {
			return err
		}
		rec.Headless.Calls++
		if res.Usage != nil && res.Usage.Complete {
			model := strings.TrimSpace(res.Model)
			if model == "" {
				model = firstNonEmpty(dsh.ReadDefaultWebModel(s.dshLayout().State()), "unknown")
			}
			c := rec.Headless.ByModel[model]
			c.InputTokens += max(int64(0), res.Usage.UncachedInputTokens())
			c.OutputTokens += max(int64(0), res.Usage.OutputTokens)
			c.TotalTokens += max(int64(0), res.Usage.EffectiveTotalTokens())
			c.CacheReadTokens += max(int64(0), res.Usage.CacheReadTokens)
			c.CacheWriteTokens += max(int64(0), res.Usage.CacheWriteTokens)
			c.ReasoningTokens += max(int64(0), res.Usage.ReasoningTokens)
			c.Calls++
			rec.Headless.ByModel[model] = c
			if err := saveAIUsageDayTx(ctx, tx, dayKey, rec, exists); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			if st.KV != nil {
				_ = st.KV.Del(ctx, aiUsageMissingStreakKey)
			}
			return nil
		}
		rec.Headless.UsageMissingRuns++
		if err := saveAIUsageDayTx(ctx, tx, dayKey, rec, exists); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if st.KV != nil {
			_, _ = st.KV.Incr(ctx, aiUsageMissingStreakKey, 7*24*time.Hour)
		}
		return nil
	})
}

// recordLayaLocalCall 记录 Laya 本地小模型的推理次数，固定标记为不计入云端 API 费用。
func (s *Server) recordLayaLocalCall(ctx context.Context, attempts int) {
	if attempts <= 0 {
		return
	}
	loc, tz := s.aiBusinessLocation(ctx)
	dayKey := time.Now().In(loc).Format(time.DateOnly)
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.Store.Lock.Do(recCtx, aiCostGateLockKey, func(ctx context.Context) error {
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		rec, exists, err := loadAIUsageDayTx(ctx, tx, dayKey, tz)
		if err != nil {
			return err
		}
		rec.Laya.LocalCalls += int64(attempts)
		rec.Laya.LocalNoAPICost = true
		if err := saveAIUsageDayTx(ctx, tx, dayKey, rec, exists); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (s *Server) aiUsageMissingStreak(ctx context.Context) int64 {
	raw, ok, err := s.Store.KV.Get(ctx, aiUsageMissingStreakKey)
	if err != nil || !ok {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func (s *Server) pruneAIUsageDays(ctx context.Context, now time.Time) error {
	policy, err := s.aiCostPolicy(ctx)
	if err != nil {
		return err
	}
	loc, _ := s.aiBusinessLocation(ctx)
	cutoffDay := now.In(loc).AddDate(0, 0, -policy.UsageRetentionDays).Format(time.DateOnly)
	return s.pruneResources(ctx, resource.KindEQ(aiUsageDayKind), resource.KeyLT(cutoffDay))
}

func (s *Server) getAIUsage(c *gin.Context) {
	days := 30
	if raw := strings.TrimSpace(c.Query("days")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 365 {
			failure(c, 400, "invalid_request")
			return
		}
		days = n
	}
	ctx := c.Request.Context()
	policy, err := s.aiCostPolicy(ctx)
	if err != nil {
		failInternal(c, 503, "ai_cost_policy_unavailable", err)
		return
	}
	opt, err := s.aiOptimizationSettings(ctx)
	if err != nil {
		failInternal(c, 503, "ai_optimization_unavailable", err)
		return
	}
	loc, tz := s.aiBusinessLocation(ctx)
	nowInTZ := time.Now().In(loc)
	todayKey := nowInTZ.Format(time.DateOnly)
	startKey := nowInTZ.AddDate(0, 0, -(days - 1)).Format(time.DateOnly)

	rows, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(aiUsageDayKind), resource.KeyGTE(startKey), resource.KeyLTE(todayKey)).
		Order(ent.Desc(resource.FieldKey)).
		All(ctx)
	if err != nil {
		failInternal(c, 503, "ai_usage_unavailable", err)
		return
	}
	dayMap := map[string]aiUsageDayRecord{}
	for _, row := range rows {
		rec, decErr := decodeAIUsageDay(row, tz)
		if decErr != nil {
			failInternal(c, 503, "ai_usage_unavailable", decErr)
			return
		}
		dayMap[row.Key] = rec
	}
	web := s.readDSHWebUsage()
	allKeysMap := map[string]bool{}
	for k := range dayMap {
		allKeysMap[k] = true
	}
	if web.WebUsageStatus == "ready" {
		for k := range web.Days {
			if k >= startKey && k <= todayKey {
				allKeysMap[k] = true
			}
		}
	}
	keys := make([]string, 0, len(allKeysMap))
	for k := range allKeysMap {
		keys = append(keys, k)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(keys)))

	items := make([]aiUsageDayView, 0, len(keys))
	totalHeadless := aiHeadlessDayUsage{ByModel: map[string]dsh.ModelTokenCounters{}}
	totalWebModels := map[string]dsh.ModelTokenCounters{}
	totalLaya := aiLayaDayUsage{LocalNoAPICost: true}

	for _, k := range keys {
		rec, ok := dayMap[k]
		if !ok {
			rec = emptyAIUsageDay(k, tz)
		}
		totalHeadless.Calls += rec.Headless.Calls
		totalHeadless.AutoRuns += rec.Headless.AutoRuns
		totalHeadless.EdgeOptAutoRuns += rec.Headless.EdgeOptAutoRuns
		totalHeadless.UsageMissingRuns += rec.Headless.UsageMissingRuns
		totalHeadless.ByModel = mergeModelCounters(totalHeadless.ByModel, rec.Headless.ByModel)
		totalLaya.LocalCalls += rec.Laya.LocalCalls

		hCost := summarizeUsageSetCost(rec.Headless.ByModel, policy)
		if rec.Headless.UsageMissingRuns > 0 {
			hCost = markCostUnknown(hCost)
		}
		hView := aiHeadlessUsageView{
			aiHeadlessDayUsage: rec.Headless,
			Tokens:             sumAllModelCounters(rec.Headless.ByModel),
			aiCostSummary:      hCost,
		}
		wView := aiWebUsageView{
			Status:        web.WebUsageStatus,
			ByModel:       map[string]dsh.ModelTokenCounters{},
			aiCostSummary: aiCostSummary{Currency: policy.Currency, CurrencyDecimals: currencyDecimals[policy.Currency], CostStatus: "unknown", UnpricedModels: []string{}},
		}
		combinedModels := mergeModelCounters(nil, rec.Headless.ByModel)
		if web.WebUsageStatus == "ready" {
			wd := web.Days[k]
			byModel := maps.Clone(wd.ByModel)
			if byModel == nil {
				byModel = map[string]dsh.ModelTokenCounters{}
			}
			wView.ByModel = byModel
			wView.Tokens = sumAllModelCounters(byModel)
			wView.aiCostSummary = summarizeUsageSetCost(byModel, policy)
			totalWebModels = mergeModelCounters(totalWebModels, byModel)
			combinedModels = mergeModelCounters(combinedModels, byModel)
		}
		itemCost := summarizeUsageSetCost(combinedModels, policy)
		if rec.Headless.UsageMissingRuns > 0 || web.WebUsageStatus != "ready" {
			itemCost = markCostUnknown(itemCost)
		}
		items = append(items, aiUsageDayView{
			Day:           k,
			Timezone:      rec.Timezone,
			Headless:      hView,
			Web:           wView,
			Laya:          rec.Laya,
			aiCostSummary: itemCost,
		})
	}

	totalHeadlessCost := summarizeUsageSetCost(totalHeadless.ByModel, policy)
	if totalHeadless.UsageMissingRuns > 0 {
		totalHeadlessCost = markCostUnknown(totalHeadlessCost)
	}
	totalWebCost := aiCostSummary{Currency: policy.Currency, CurrencyDecimals: currencyDecimals[policy.Currency], CostStatus: "unknown", UnpricedModels: []string{}}
	totalCombined := mergeModelCounters(nil, totalHeadless.ByModel)
	if web.WebUsageStatus == "ready" {
		totalWebCost = summarizeUsageSetCost(totalWebModels, policy)
		totalCombined = mergeModelCounters(totalCombined, totalWebModels)
	}
	combinedSummary := summarizeUsageSetCost(totalCombined, policy)
	if totalHeadless.UsageMissingRuns > 0 || web.WebUsageStatus != "ready" {
		combinedSummary = markCostUnknown(combinedSummary)
	}

	todayItem := dayMap[todayKey]
	if todayItem.Day == "" {
		todayItem = emptyAIUsageDay(todayKey, tz)
	}

	c.JSON(200, gin.H{
		"currency":                  policy.Currency,
		"currency_decimals":         currencyDecimals[policy.Currency],
		"timezone":                  tz,
		"days":                      days,
		"start_day":                 startKey,
		"today_day":                 todayKey,
		"today_auto_runs":           todayItem.Headless.AutoRuns,
		"daily_auto_runs_limit":     policy.DailyAutoRunsLimit,
		"today_edge_opt_auto_runs":  todayItem.Headless.EdgeOptAutoRuns,
		"daily_edge_opt_runs_limit": opt.MaxDailyRuns,
		"daily_budget_minor":        policy.DailyBudgetMinor,
		"monthly_budget_minor":      policy.MonthlyBudgetMinor,
		"web_usage_status":          web.WebUsageStatus,
		"web_usage_error":           web.Error,
		"web_default_model":         web.DefaultModel,
		"usage_missing_streak":      s.aiUsageMissingStreak(ctx),
		"totals": gin.H{
			"headless": aiHeadlessUsageView{
				aiHeadlessDayUsage: totalHeadless,
				Tokens:             sumAllModelCounters(totalHeadless.ByModel),
				aiCostSummary:      totalHeadlessCost,
			},
			"web": aiWebUsageView{
				Status:        web.WebUsageStatus,
				ByModel:       totalWebModels,
				Tokens:        sumAllModelCounters(totalWebModels),
				aiCostSummary: totalWebCost,
			},
			"laya":              totalLaya,
			"currency":          combinedSummary.Currency,
			"currency_decimals": combinedSummary.CurrencyDecimals,
			"cost_status":       combinedSummary.CostStatus,
			"cost_minor":        combinedSummary.CostMinor,
			"priced_cost_minor": combinedSummary.PricedCostMinor,
			"unpriced_models":   slices.Clone(combinedSummary.UnpricedModels),
		},
		"items": items,
	})
}

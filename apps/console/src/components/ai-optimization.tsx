// CF 优选持续自动优化、模型费用预算策略与近 30 天用量费用展示（系统设置「AI」弹窗与摘要复用）。
// 所有单价均按纯字符串定点换算为「每百万 token 的 1e-4 最小货币单位整数」，杜绝浮点误差并兼容 JPY/KRW 等 0 小数币种；
// 费用按未命中输入、缓存命中、缓存写入、输出 4 分项互斥（disjoint）口径计算，任一非零项缺单价、缺用量回执或 Web 用量状态未知时严格展示「未知」，绝不以 0 冒充。
import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionGroup,
  Badge,
  Button,
  Field,
  Form,
  FormGrid,
  Input,
  InsetRow,
  InsetRows,
  MetricStrip,
  Notice,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  StatusLamp,
  SwitchField,
  SwitchGroup,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  useToast,
} from "@weir/ui";
import { Plus, Sparkles, Trash2 } from "lucide-react";
import { api } from "../api";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { date } from "../lib/models";
import { useQuery } from "../lib/query";
import {
  formatMinorInput,
  formatMinorMoney,
  getCurrencyDecimals,
  parseMinorAmount,
  RENEWAL_CURRENCIES,
} from "./expiry-fields";
import { State } from "./feedback";
import { Section } from "./system-settings";

const MAX_MODEL_PRICE_PER_MILLION = 1_000_000_000_000_000n;

export interface AIOptimizationSettings {
  enabled: boolean;
  interval_minutes: number;
  cooldown_minutes: number;
  probe_standby: boolean;
  max_standby_probes: number;
  max_daily_runs: number;
  auto_draft: boolean;
}

export interface AIOptimizationReadiness {
  ready: boolean;
  dsh_enabled: boolean;
  auto_analyze: boolean;
  edge_observation_enabled: boolean;
  cost_limit_configured: boolean;
  laya_enabled: boolean;
  standby_entries_count: number;
}

export interface AIOptimizationView {
  settings: AIOptimizationSettings;
  readiness: AIOptimizationReadiness;
  last_run_at: string | null;
}

export interface AIModelPrice {
  input_per_million: number | null;
  cache_read_per_million: number | null;
  cache_write_per_million: number | null;
  output_per_million: number | null;
}

export interface AICostPolicy {
  currency: string;
  prices: Record<string, AIModelPrice>;
  daily_budget_minor: number | null;
  monthly_budget_minor: number | null;
  daily_auto_runs_limit: number;
  auto_run_cooldown_seconds: number;
  usage_retention_days: number;
}

export interface AICostPolicyView extends AICostPolicy {
  currency_decimals: number;
  supported_currencies: string[];
}

export interface ModelTokenCounters {
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  reasoning_tokens: number;
  calls: number;
}

export interface AICostSummary {
  currency: string;
  currency_decimals: number;
  cost_status: "known" | "unknown";
  cost_minor: number | null;
  priced_cost_minor: number;
  unpriced_models: string[];
}

export interface AIHeadlessUsageView extends AICostSummary {
  by_model: Record<string, ModelTokenCounters>;
  calls: number;
  auto_runs: number;
  usage_missing_runs: number;
  tokens: ModelTokenCounters;
}

export interface AIWebUsageView extends AICostSummary {
  status: "ready" | "unknown";
  by_model: Record<string, ModelTokenCounters>;
  tokens: ModelTokenCounters;
}

export interface AILayaUsageView {
  local_calls: number;
  local_no_api_cost: boolean;
}

export interface AIUsageDayView extends AICostSummary {
  day: string;
  timezone?: string;
  headless: AIHeadlessUsageView;
  web: AIWebUsageView;
  laya: AILayaUsageView;
}

export interface AIUsageResponse {
  currency: string;
  currency_decimals: number;
  timezone: string;
  days: number;
  start_day: string;
  today_day: string;
  today_auto_runs: number;
  daily_auto_runs_limit: number;
  today_edge_opt_auto_runs?: number;
  daily_edge_opt_runs_limit?: number;
  daily_budget_minor: number | null;
  monthly_budget_minor: number | null;
  web_usage_status: "ready" | "unknown";
  web_usage_error?: string;
  web_default_model?: string;
  usage_missing_streak: number;
  totals: {
    headless: AIHeadlessUsageView;
    web: AIWebUsageView;
    laya: AILayaUsageView;
    currency: string;
    currency_decimals: number;
    cost_status: "known" | "unknown";
    cost_minor: number | null;
    priced_cost_minor: number;
    unpriced_models: string[];
  };
  items: AIUsageDayView[];
}

export function useAIOptimization(enabled = true) {
  return useQuery({
    queryKey: ["ai-optimization"],
    queryFn: () => api("/admin/ai/optimization") as Promise<AIOptimizationView>,
    enabled,
  });
}

export function useAICostPolicy(enabled = true) {
  return useQuery({
    queryKey: ["ai-cost-policy"],
    queryFn: () => api("/admin/ai/cost-policy") as Promise<AICostPolicyView>,
    enabled,
  });
}

export function useAIUsage(days = 30, enabled = true) {
  return useQuery({
    queryKey: ["ai-usage", days],
    queryFn: () => api(`/admin/ai/usage?days=${days}`) as Promise<AIUsageResponse>,
    enabled,
  });
}

export function missingOptimizationPrereqs(r?: AIOptimizationReadiness | null): string[] {
  if (!r) return [];
  const missing: string[] = [];
  if (!r.dsh_enabled) missing.push("启用 dsh");
  if (!r.laya_enabled) missing.push("启用 Laya 自动初筛");
  if (!r.auto_analyze) missing.push("开启可疑事件自动交给 dsh 分析");
  if (!r.edge_observation_enabled) missing.push("开启 edge.entry 观察点");
  if (!r.cost_limit_configured) missing.push("配置日或月费用预算上限");
  return missing;
}

export function formatTokens(n?: number | null): string {
  if (n == null || !Number.isFinite(n)) return "未知";
  return Math.trunc(n).toLocaleString("en-US");
}

/** 严格未知闸门：任意来源未知、缺单价或存在缺失用量回执时，总费用必须返回「未知」。 */
export function resolveAICostDisplay(opts: {
  summary: AICostSummary;
  webStatus?: "ready" | "unknown";
  usageMissingRuns?: number;
}): { known: boolean; text: string; pricedHint: string } {
  const { summary, webStatus, usageMissingRuns = 0 } = opts;
  const reasons: string[] = [];
  if (webStatus !== undefined && webStatus !== "ready") {
    reasons.push("Web 对话用量未知");
  }
  if (usageMissingRuns > 0) {
    reasons.push(`存在 ${usageMissingRuns} 次缺用量回执`);
  }
  if ((summary.unpriced_models?.length ?? 0) > 0) {
    reasons.push(`缺单价模型：${summary.unpriced_models.join("、")}`);
  }
  if (summary.cost_status !== "known" || summary.cost_minor == null) {
    if (reasons.length === 0) reasons.push("单价或统计未完整");
  }
  if (reasons.length > 0) {
    const priced =
      summary.priced_cost_minor > 0
        ? `已计价部分 ${formatMinorMoney(summary.priced_cost_minor, summary.currency, summary.currency_decimals)} · `
        : "";
    return {
      known: false,
      text: "未知",
      pricedHint: `${priced}${reasons.join("；")}`,
    };
  }
  return {
    known: true,
    text: formatMinorMoney(summary.cost_minor, summary.currency, summary.currency_decimals),
    pricedHint: "",
  };
}

/** 查今日条目（可能尚无记录，此时后台调用与 Laya 均为 0，仍需校验 web_usage_status）。 */
export function resolveTodayUsageSummary(usage: AIUsageResponse): {
  autoRuns: number;
  autoLimit: number;
  edgeOptRuns: number | null;
  edgeOptLimit: number | null;
  edgeOptQuotaText: string;
  cost: { known: boolean; text: string; pricedHint: string };
} {
  const edgeOptRuns =
    usage.today_edge_opt_auto_runs != null && Number.isFinite(usage.today_edge_opt_auto_runs)
      ? usage.today_edge_opt_auto_runs
      : null;
  const edgeOptLimit =
    usage.daily_edge_opt_runs_limit != null && Number.isFinite(usage.daily_edge_opt_runs_limit)
      ? usage.daily_edge_opt_runs_limit
      : null;
  const edgeOptQuotaText =
    edgeOptRuns != null && edgeOptLimit != null ? `优选 ${edgeOptRuns} / ${edgeOptLimit} 次` : "";
  const todayRow = usage.items.find((item) => item.day === usage.today_day);
  if (todayRow) {
    return {
      autoRuns: usage.today_auto_runs,
      autoLimit: usage.daily_auto_runs_limit,
      edgeOptRuns,
      edgeOptLimit,
      edgeOptQuotaText,
      cost: resolveAICostDisplay({
        summary: todayRow,
        webStatus: todayRow.web.status,
        usageMissingRuns: todayRow.headless.usage_missing_runs,
      }),
    };
  }
  const emptySummary: AICostSummary = {
    currency: usage.currency,
    currency_decimals: usage.currency_decimals,
    cost_status: usage.web_usage_status === "ready" ? "known" : "unknown",
    cost_minor: usage.web_usage_status === "ready" ? 0 : null,
    priced_cost_minor: 0,
    unpriced_models: [],
  };
  return {
    autoRuns: usage.today_auto_runs,
    autoLimit: usage.daily_auto_runs_limit,
    edgeOptRuns,
    edgeOptLimit,
    edgeOptQuotaText,
    cost: resolveAICostDisplay({
      summary: emptySummary,
      webStatus: usage.web_usage_status,
      usageMissingRuns: 0,
    }),
  };
}

/** 将后端每百万 token 的 1e-4 最小货币单位整数换算为人类友好的主货币单位字符串（如 2、0.2、40）。 */
export function formatScaledPricePerMillion(scaled: number | null | undefined, decimals: number): string {
  if (scaled == null || !Number.isFinite(scaled)) return "";
  const val = BigInt(Math.trunc(scaled));
  if (val === 0n) return "0";
  const exp = decimals + 4;
  const scale = 10n ** BigInt(exp);
  const whole = val / scale;
  const frac = val % scale;
  if (frac === 0n) return whole.toString();
  const fracStr = frac.toString().padStart(exp, "0").replace(/0+$/, "");
  return `${whole.toString()}.${fracStr}`;
}

/** 纯字符串定点解析主货币单位/百万 token -> 后端 1e-4 最小货币单位整数。 */
export function parseScaledPricePerMillion(
  raw: string,
  decimals: number,
): { valid: true; value: number | null } | { valid: false; error: string } {
  const trimmed = raw.trim();
  if (!trimmed) return { valid: true, value: null };
  const match = trimmed.match(/^(\d+)(?:\.(\d+))?$/);
  if (!match) {
    return { valid: false, error: trimmed.startsWith("-") ? "单价不能为负数" : "请输入有效的非负数字单价" };
  }
  const exp = decimals + 4;
  const intPart = match[1];
  const fracPart = match[2] ?? "";
  if (fracPart.length > exp && !/^0+$/.test(fracPart.slice(exp))) {
    return { valid: false, error: `最多支持 ${exp} 位小数` };
  }
  const paddedFrac = fracPart.slice(0, exp).padEnd(exp, "0");
  const scaled = BigInt(intPart) * 10n ** BigInt(exp) + BigInt(paddedFrac || "0");
  if (scaled < 0n || scaled > MAX_MODEL_PRICE_PER_MILLION) {
    return { valid: false, error: "单价超出允许范围" };
  }
  return { valid: true, value: Number(scaled) };
}

function currencyLabel(code: string): string {
  const found = RENEWAL_CURRENCIES.find((c) => c.code === code);
  return found ? found.label : code;
}

interface PriceDraftRow {
  key: string;
  model: string;
  input: string;
  cacheRead: string;
  cacheWrite: string;
  output: string;
}

function buildPriceDraftRows(prices: Record<string, AIModelPrice>, decimals: number): PriceDraftRow[] {
  const entries = Object.entries(prices ?? {}).sort(([a], [b]) => a.localeCompare(b));
  return entries.map(([model, pr], idx) => ({
    key: `m-${idx}-${model}`,
    model,
    input: formatScaledPricePerMillion(pr.input_per_million, decimals),
    cacheRead: formatScaledPricePerMillion(pr.cache_read_per_million, decimals),
    cacheWrite: formatScaledPricePerMillion(pr.cache_write_per_million, decimals),
    output: formatScaledPricePerMillion(pr.output_per_million, decimals),
  }));
}

// DeepSeek 常见参考价（按官方公开定价估算，缓存写入默认与未命中输入同价；仅作快捷填充，可随时修改，实际以官网账单为准）
const DEEPSEEK_REFERENCE_PRICES: Record<
  string,
  Record<string, { input: string; cacheRead: string; cacheWrite: string; output: string }>
> = {
  CNY: {
    "deepseek-chat": { input: "2", cacheRead: "0.2", cacheWrite: "2", output: "3" },
    "deepseek-reasoner": { input: "2", cacheRead: "0.2", cacheWrite: "2", output: "3" },
  },
  USD: {
    "deepseek-chat": { input: "0.28", cacheRead: "0.028", cacheWrite: "0.28", output: "0.42" },
    "deepseek-reasoner": { input: "0.28", cacheRead: "0.028", cacheWrite: "0.28", output: "0.42" },
  },
};

export function AIOptimizationCard() {
  const opt = useAIOptimization(true);
  const policy = useAICostPolicy(true);
  const usage = useAIUsage(30, true);

  useConsoleContext({
    notices: ["CF 优选持续自动优化、模型费用预算与近 30 天用量统计；修改单价与预算即刻生效。"],
  });

  return (
    <div className="stack">
      <Section
        sub
        title="A. CF 优选持续自动优化"
        description="按巡检间隔自动探测停用热备入口并生成待确认优化草稿；所有变更仍走 Laya 复判、实测验证与管理员确认闭环。"
      >
        {opt.isPending || opt.error || !opt.data ? (
          <State loading={opt.isPending} error={opt.error} onRetry={() => void opt.refetch()} />
        ) : (
          <OptimizationSettingsForm view={opt.data} />
        )}
      </Section>

      <Section
        sub
        title="B. 模型费用与预算策略"
        description="配置币种、各模型每百万 Token 四分项单价（未命中输入 / 缓存命中 / 缓存写入 / 输出）及日/月费用预算与自动执行闸门；预算超限后自动分析与手动分析均会被安全拦下。"
      >
        {policy.isPending || policy.error || !policy.data ? (
          <State loading={policy.isPending} error={policy.error} onRetry={() => void policy.refetch()} />
        ) : (
          <CostPolicyForm
            view={policy.data}
            defaultWebModel={usage.data?.web_default_model}
            unpricedModels={usage.data?.totals.unpriced_models ?? []}
          />
        )}
      </Section>

      <Section
        sub
        title="C. 近 30 天用量与费用"
        description="合并统计中心后台（headless）调用、Web 对话用量与 Laya 本地推理；按未命中输入 / 缓存命中 / 缓存写入 / 输出 4 分项互斥（disjoint）口径整数计费，缺任一非零项单价或用量回执时严格显示「未知」，绝不以 0 冒充。"
      >
        {usage.isPending || usage.error || !usage.data ? (
          <State loading={usage.isPending} error={usage.error} onRetry={() => void usage.refetch()} />
        ) : (
          <UsageSummaryPanel usage={usage.data} onRefresh={() => void usage.refetch()} />
        )}
      </Section>
    </div>
  );
}

function OptimizationSettingsForm({ view }: { view: AIOptimizationView }) {
  const client = useQueryClient();
  const initialMaxDailyRuns = view.settings.max_daily_runs ?? 4;
  const [form, setForm] = useState<AIOptimizationSettings>(view.settings);
  const [maxDailyRuns, setMaxDailyRuns] = useState(() => String(initialMaxDailyRuns));
  const [localError, setLocalError] = useState("");

  useEffect(() => {
    setForm(view.settings);
    setMaxDailyRuns(String(view.settings.max_daily_runs ?? 4));
    setLocalError("");
  }, [view.settings]);

  useConsoleContext({
    form: [
      field("enabled", "启用 CF 优选持续自动优化", form.enabled ? "已开启" : "已关闭"),
      field("interval_minutes", "巡检间隔（分钟）", String(form.interval_minutes)),
      field("cooldown_minutes", "单节点冷却（分钟）", String(form.cooldown_minutes)),
      field("probe_standby", "探测停用热备入口", form.probe_standby ? "是" : "否"),
      field("max_standby_probes", "每轮每节点最多实测热备数", String(form.max_standby_probes)),
      field("max_daily_runs", "持续优选单日次数上限", maxDailyRuns.trim()),
      field("auto_draft", "发现改善自动起草", form.auto_draft ? "是" : "否"),
    ],
  });

  const dirty =
    form.enabled !== view.settings.enabled ||
    form.interval_minutes !== view.settings.interval_minutes ||
    form.cooldown_minutes !== view.settings.cooldown_minutes ||
    form.probe_standby !== view.settings.probe_standby ||
    form.max_standby_probes !== view.settings.max_standby_probes ||
    maxDailyRuns.trim() !== String(initialMaxDailyRuns) ||
    form.auto_draft !== view.settings.auto_draft;

  const save = useFormAction(
    async () => {
      setLocalError("");
      const trimmedMaxDaily = maxDailyRuns.trim();
      const parsedMaxDaily = /^\d+$/.test(trimmedMaxDaily) ? Number(trimmedMaxDaily) : NaN;
      if (!Number.isInteger(parsedMaxDaily) || parsedMaxDaily < 0 || parsedMaxDaily > 100) {
        const msg = "持续优选单日次数上限须为 0–100 的整数";
        setLocalError(msg);
        throw new Error(msg);
      }
      return api("/admin/ai/optimization", "PUT", {
        enabled: form.enabled,
        interval_minutes: Math.trunc(Number(form.interval_minutes) || 0),
        cooldown_minutes: Math.trunc(Number(form.cooldown_minutes) || 0),
        probe_standby: form.probe_standby,
        max_standby_probes: Math.trunc(Number(form.max_standby_probes) || 0),
        max_daily_runs: parsedMaxDaily,
        auto_draft: form.auto_draft,
      }) as Promise<AIOptimizationView>;
    },
    {
      ok: "持续优化设置已保存",
      onSuccess: async () => {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["ai-optimization"] }),
          client.invalidateQueries({ queryKey: ["ai-usage"] }),
        ]);
      },
    },
  );

  const r = view.readiness;
  const readinessItems: { label: string; ok: boolean; detail: string }[] = [
    { label: "dsh 服务已启用", ok: r.dsh_enabled, detail: r.dsh_enabled ? "已开启" : "需在 AI 设置中启用 dsh" },
    { label: "Laya 自动初筛已启用", ok: r.laya_enabled, detail: r.laya_enabled ? "已开启" : "需启用 Laya 初筛与执行前复判" },
    { label: "可疑事件自动交给 dsh 分析", ok: r.auto_analyze, detail: r.auto_analyze ? "已开启" : "需在 AI 设置中开启自动分析开关" },
    { label: "CF 优选入口观察点（edge.entry）", ok: r.edge_observation_enabled, detail: r.edge_observation_enabled ? "已开启" : "需在「AI 偏好与观察点」开启" },
    { label: "模型费用日/月预算上限", ok: r.cost_limit_configured, detail: r.cost_limit_configured ? "已配置" : "请在下方设置至少一项日或月预算上限" },
  ];

  return (
    <div className="stack">
      <InsetRows className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-4)]">
        <InsetRow className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <strong className="text-body">前置就绪状态</strong>
            <small className="block text-[var(--weir-ink-3)]">
              最近一次定时巡检：{view.last_run_at ? date(view.last_run_at) : "尚未运行"} · 当前热备入口总数{" "}
              <span className="font-[family-name:var(--weir-mono)] tabular-nums">{r.standby_entries_count}</span> 条
            </small>
          </div>
          <Badge variant="status" tone={r.ready ? "ok" : "warn"}>
            <StatusLamp size="sm" tone={r.ready ? "ok" : "warn"} />
            {r.ready ? "已就绪" : "缺少前置条件"}
          </Badge>
        </InsetRow>
        {readinessItems.map((item) => (
          <InsetRow key={item.label} className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-meta text-[var(--weir-ink-2)]">{item.label}</span>
            <Badge variant="status" tone={item.ok ? "ok" : "neutral"}>
              <StatusLamp size="sm" tone={item.ok ? "ok" : "off"} />
              {item.detail}
            </Badge>
          </InsetRow>
        ))}
      </InsetRows>

      <Form
        busy={save.busy}
        errors={localError ? { ...save.errors, max_daily_runs: localError } : save.errors}
        onSubmit={() => void save.submit()}
      >
        <SwitchGroup>
          <SwitchField
            placement="end"
            label="启用 CF 优选持续自动优化"
            description="开启后中心按巡检间隔执行热备入口探测与可证实改善检查；缺少上方前置项时不会自动外呼模型。"
            checked={form.enabled}
            onCheckedChange={(enabled) => setForm((prev) => ({ ...prev, enabled }))}
          />
          <SwitchField
            placement="end"
            label="巡检时自动实测停用热备入口"
            description="针对启用了 CF 优选的节点，按上限轮询实测其入口池中停用（enabled=false）的热备候选。"
            checked={form.probe_standby}
            onCheckedChange={(probe_standby) => setForm((prev) => ({ ...prev, probe_standby }))}
          />
          <SwitchField
            placement="end"
            label="发现可证实改善时自动提交观察与起草"
            description="关闭后仅收集热备实测数据，不自动进入 Laya/dsh 起草流程。"
            checked={form.auto_draft}
            onCheckedChange={(auto_draft) => setForm((prev) => ({ ...prev, auto_draft }))}
          />
        </SwitchGroup>

        <FormGrid>
          <Field label="巡检间隔（分钟）" name="interval_minutes" hint="允许范围 10–1440 分钟，默认 60 分钟。">
            <Input
              type="number"
              min={10}
              max={1440}
              value={form.interval_minutes}
              onChange={(e) => setForm((prev) => ({ ...prev, interval_minutes: Number(e.target.value) }))}
            />
          </Field>
          <Field label="单节点冷却时间（分钟）" name="cooldown_minutes" hint="同一节点触发优化观察后的冷却期，10–10080 分钟。">
            <Input
              type="number"
              min={10}
              max={10080}
              value={form.cooldown_minutes}
              onChange={(e) => setForm((prev) => ({ ...prev, cooldown_minutes: Number(e.target.value) }))}
            />
          </Field>
          <Field label="每轮每节点热备实测上限" name="max_standby_probes" hint="0–10 条；0 表示本轮不额外触发热备实测。">
            <Input
              type="number"
              min={0}
              max={10}
              value={form.max_standby_probes}
              onChange={(e) => setForm((prev) => ({ ...prev, max_standby_probes: Number(e.target.value) }))}
            />
          </Field>
          <Field
            label="持续优选单日次数上限"
            name="max_daily_runs"
            hint="0–100 次/日，默认 4 次；计入全局每日自动次数上限，0 表示仅探测停用热备而不自动外呼模型。"
          >
            <Input
              type="number"
              min={0}
              max={100}
              step={1}
              value={maxDailyRuns}
              onChange={(e) => {
                setMaxDailyRuns(e.target.value);
                setLocalError("");
                if (save.error) save.reset();
              }}
            />
          </Field>
        </FormGrid>

        <ActionGroup>
          <Button type="submit" disabled={save.busy || !dirty} busy={save.busy} busyText="正在保存…">
            保存持续优化设置
          </Button>
          {dirty && (
            <Button
              type="button"
              variant="ghost"
              disabled={save.busy}
              onClick={() => {
                setForm(view.settings);
                setMaxDailyRuns(String(initialMaxDailyRuns));
                setLocalError("");
                save.reset();
              }}
            >
              放弃修改
            </Button>
          )}
        </ActionGroup>
        {!localError && save.error && <Notice tone="bad">{save.error}</Notice>}
      </Form>
    </div>
  );
}

function CostPolicyForm({
  view,
  defaultWebModel,
  unpricedModels,
}: {
  view: AICostPolicyView;
  defaultWebModel?: string;
  unpricedModels: string[];
}) {
  const client = useQueryClient();
  const toast = useToast();

  const [currency, setCurrency] = useState(view.currency);
  const decimals = getCurrencyDecimals(currency);
  const [dailyBudget, setDailyBudget] = useState(() =>
    formatMinorInput(view.daily_budget_minor, view.currency, view.currency_decimals),
  );
  const [monthlyBudget, setMonthlyBudget] = useState(() =>
    formatMinorInput(view.monthly_budget_minor, view.currency, view.currency_decimals),
  );
  const [dailyAutoLimit, setDailyAutoLimit] = useState(String(view.daily_auto_runs_limit));
  const [cooldownSeconds, setCooldownSeconds] = useState(String(view.auto_run_cooldown_seconds));
  const [retentionDays, setRetentionDays] = useState(String(view.usage_retention_days));
  const [rows, setRows] = useState<PriceDraftRow[]>(() =>
    buildPriceDraftRows(view.prices, view.currency_decimals),
  );
  const [localError, setLocalError] = useState("");
  const [rowSeq, setRowSeq] = useState(1);

  useEffect(() => {
    setCurrency(view.currency);
    setDailyBudget(formatMinorInput(view.daily_budget_minor, view.currency, view.currency_decimals));
    setMonthlyBudget(formatMinorInput(view.monthly_budget_minor, view.currency, view.currency_decimals));
    setDailyAutoLimit(String(view.daily_auto_runs_limit));
    setCooldownSeconds(String(view.auto_run_cooldown_seconds));
    setRetentionDays(String(view.usage_retention_days));
    setRows(buildPriceDraftRows(view.prices, view.currency_decimals));
    setLocalError("");
  }, [view]);

  const currencies = view.supported_currencies?.length
    ? view.supported_currencies
    : RENEWAL_CURRENCIES.map((c) => c.code);

  const unitHint = `${currency} / 百万 token`;

  const applyDeepSeekReference = () => {
    const preset = DEEPSEEK_REFERENCE_PRICES[currency];
    if (!preset) {
      toast("当前币种暂无内置参考价，请按 DeepSeek 官网账单换算填写", { tone: "warn" });
      return;
    }
    setRows((prev) => {
      const next = [...prev];
      const existing = new Map(next.map((r, i) => [r.model.trim(), i]));
      let seq = rowSeq;
      const targets: [string, { input: string; cacheRead: string; cacheWrite: string; output: string }][] =
        Object.entries(preset);
      if (defaultWebModel && defaultWebModel.startsWith("deepseek-") && !preset[defaultWebModel]) {
        targets.push([defaultWebModel, preset["deepseek-chat"]]);
      }
      for (const [modelName, vals] of targets) {
        const idx = existing.get(modelName);
        if (idx !== undefined) {
          next[idx] = { ...next[idx], ...vals };
        } else {
          next.push({
            key: `ref-${seq++}-${modelName}`,
            model: modelName,
            ...vals,
          });
        }
      }
      setRowSeq(seq);
      return next;
    });
    setLocalError("");
    toast("已填入 DeepSeek 参考价（缓存写入默认与未命中输入同价，可自行修改），请核对官网账单并保存", { tone: "ok" });
  };

  const addModelRow = (initialName = "") => {
    setRows((prev) => [
      ...prev,
      { key: `new-${rowSeq}`, model: initialName, input: "", cacheRead: "", cacheWrite: "", output: "" },
    ]);
    setRowSeq((n) => n + 1);
  };

  const updateRow = (key: string, patch: Partial<PriceDraftRow>) => {
    setRows((prev) => prev.map((r) => (r.key === key ? { ...r, ...patch } : r)));
    setLocalError("");
  };

  const removeRow = (key: string) => {
    setRows((prev) => prev.filter((r) => r.key !== key));
    setLocalError("");
  };

  const save = useFormAction(
    async () => {
      setLocalError("");
      const dailyParsed = parseMinorAmount(dailyBudget, currency);
      if (!dailyParsed.valid) {
        setLocalError(`日预算上限：${dailyParsed.error}`);
        throw new Error(`日预算上限：${dailyParsed.error}`);
      }
      const monthlyParsed = parseMinorAmount(monthlyBudget, currency);
      if (!monthlyParsed.valid) {
        setLocalError(`月预算上限：${monthlyParsed.error}`);
        throw new Error(`月预算上限：${monthlyParsed.error}`);
      }
      const autoLimit = Number(dailyAutoLimit);
      if (!Number.isInteger(autoLimit) || autoLimit < 0 || autoLimit > 500) {
        const msg = "每日自动执行次数上限须为 0–500 的整数";
        setLocalError(msg);
        throw new Error(msg);
      }
      const coolSec = Number(cooldownSeconds);
      if (!Number.isInteger(coolSec) || coolSec < 0 || coolSec > 86400) {
        const msg = "自动执行全局冷却须为 0–86400 秒的整数";
        setLocalError(msg);
        throw new Error(msg);
      }
      const retDays = Number(retentionDays);
      if (!Number.isInteger(retDays) || retDays < 7 || retDays > 365) {
        const msg = "用量明细保留天数须为 7–365 天的整数";
        setLocalError(msg);
        throw new Error(msg);
      }

      const prices: Record<string, AIModelPrice> = {};
      for (let i = 0; i < rows.length; i++) {
        const r = rows[i];
        const modelName = r.model.trim();
        if (!modelName && !r.input.trim() && !r.cacheRead.trim() && !r.cacheWrite.trim() && !r.output.trim()) {
          continue;
        }
        if (!modelName || modelName.length > 120 || /[\r\n\t]/.test(modelName)) {
          const msg = `第 ${i + 1} 行模型名称无效`;
          setLocalError(msg);
          throw new Error(msg);
        }
        if (Object.hasOwn(prices, modelName)) {
          const msg = `模型「${modelName}」存在重复单价行`;
          setLocalError(msg);
          throw new Error(msg);
        }
        const pIn = parseScaledPricePerMillion(r.input, decimals);
        if (!pIn.valid) {
          const msg = `${modelName} 未命中输入单价：${pIn.error}`;
          setLocalError(msg);
          throw new Error(msg);
        }
        const pCache = parseScaledPricePerMillion(r.cacheRead, decimals);
        if (!pCache.valid) {
          const msg = `${modelName} 缓存命中单价：${pCache.error}`;
          setLocalError(msg);
          throw new Error(msg);
        }
        const pCacheWrite = parseScaledPricePerMillion(r.cacheWrite, decimals);
        if (!pCacheWrite.valid) {
          const msg = `${modelName} 缓存写入单价：${pCacheWrite.error}`;
          setLocalError(msg);
          throw new Error(msg);
        }
        const pOut = parseScaledPricePerMillion(r.output, decimals);
        if (!pOut.valid) {
          const msg = `${modelName} 输出单价：${pOut.error}`;
          setLocalError(msg);
          throw new Error(msg);
        }
        prices[modelName] = {
          input_per_million: pIn.value,
          cache_read_per_million: pCache.value,
          cache_write_per_million: pCacheWrite.value,
          output_per_million: pOut.value,
        };
      }

      return api("/admin/ai/cost-policy", "PUT", {
        currency,
        prices,
        daily_budget_minor: dailyParsed.minor,
        monthly_budget_minor: monthlyParsed.minor,
        daily_auto_runs_limit: autoLimit,
        auto_run_cooldown_seconds: coolSec,
        usage_retention_days: retDays,
      }) as Promise<AICostPolicyView>;
    },
    {
      ok: "模型费用与预算策略已保存",
      onSuccess: async () => {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["ai-cost-policy"] }),
          client.invalidateQueries({ queryKey: ["ai-optimization"] }),
          client.invalidateQueries({ queryKey: ["ai-usage"] }),
        ]);
      },
    },
  );

  const missingInDraft = unpricedModels.filter(
    (m) => !rows.some((r) => r.model.trim() === m),
  );

  return (
    <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
      <FormGrid>
        <Field label="计费币种" name="currency" hint={decimals === 0 ? `${currency} 为 0 位小数整数币种` : `按 ${decimals} 位小数精确到最小货币单位存储`}>
          <Select value={currency} onValueChange={(v) => setCurrency(String(v))}>
            <SelectTrigger aria-label="计费币种">
              <SelectValue>{currencyLabel(currency)}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {currencies.map((code) => (
                <SelectItem key={code} value={code}>
                  {currencyLabel(code)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>

        <Field
          label={`日预算上限（${currency}）`}
          name="daily_budget_minor"
          hint={decimals === 0 ? "留空不限制；填整数，0 表示立即阻止外呼" : "留空不限制；可填小数（如 5.00），0 表示立即阻止外呼"}
        >
          <Input
            inputMode={decimals === 0 ? "numeric" : "decimal"}
            className="font-[family-name:var(--weir-mono)]"
            placeholder={decimals === 0 ? "例如 500（留空不限）" : "例如 5.00（留空不限）"}
            value={dailyBudget}
            onChange={(e) => {
              setDailyBudget(e.target.value);
              setLocalError("");
            }}
          />
        </Field>

        <Field
          label={`月预算上限（${currency}）`}
          name="monthly_budget_minor"
          hint="按站点业务时区自然月汇总；留空不限制。"
        >
          <Input
            inputMode={decimals === 0 ? "numeric" : "decimal"}
            className="font-[family-name:var(--weir-mono)]"
            placeholder={decimals === 0 ? "例如 5000（留空不限）" : "例如 50.00（留空不限）"}
            value={monthlyBudget}
            onChange={(e) => {
              setMonthlyBudget(e.target.value);
              setLocalError("");
            }}
          />
        </Field>

        <Field label="每日自动执行次数上限" name="daily_auto_runs_limit" hint="0–500 次/日；仅限制自动后台分析，不影响手动分析。">
          <Input
            type="number"
            min={0}
            max={500}
            value={dailyAutoLimit}
            onChange={(e) => setDailyAutoLimit(e.target.value)}
          />
        </Field>

        <Field label="自动执行全局冷却（秒）" name="auto_run_cooldown_seconds" hint="0–86400 秒；0 表示不设全局冷却。">
          <Input
            type="number"
            min={0}
            max={86400}
            value={cooldownSeconds}
            onChange={(e) => setCooldownSeconds(e.target.value)}
          />
        </Field>

        <Field label="用量记录保留天数" name="usage_retention_days" hint="7–365 天，默认 90 天。">
          <Input
            type="number"
            min={7}
            max={365}
            value={retentionDays}
            onChange={(e) => setRetentionDays(e.target.value)}
          />
        </Field>
      </FormGrid>

      <div className="stack-tight">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <strong className="text-body">模型单价表（{unitHint}）</strong>
            <small className="block text-[var(--weir-ink-3)]">
              按未命中输入 / 缓存命中 / 缓存写入 / 输出 4 分项互斥（disjoint）口径分别计费；填入参考价后可自行修改（缓存写入默认与未命中输入同价），实际费用以官网账单为准；缺任一非零项单价均严显「未知」。
            </small>
          </div>
          <ActionGroup>
            <Button type="button" size="sm" variant="outline" onClick={applyDeepSeekReference}>
              <Sparkles />
              填入 DeepSeek 参考价
            </Button>
            <Button type="button" size="sm" variant="outline" onClick={() => addModelRow("")}>
              <Plus />
              添加模型
            </Button>
          </ActionGroup>
        </div>

        {missingInDraft.length > 0 && (
          <Notice tone="warn">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span>近 30 天出现以下未定价模型：{missingInDraft.join("、")}</span>
              <Button
                type="button"
                size="xs"
                variant="outline"
                onClick={() => {
                  missingInDraft.forEach((m) => addModelRow(m));
                }}
              >
                加入单价表
              </Button>
            </div>
          </Notice>
        )}

        {rows.length === 0 ? (
          <Notice tone="info">
            尚未配置任何模型单价；可点击上方「填入 DeepSeek 参考价」（填入后可自行修改）或手动添加模型。未配置或缺少任一非零分项（未命中输入 / 缓存命中 / 缓存写入 / 输出）单价时，所有估算费用均严格显示「未知」。
          </Notice>
        ) : (
          <div className="w-full min-w-0 overflow-x-auto">
            <Table className="min-w-[705px]">
              <TableHeader>
                <TableRow>
                  <TableHead className="min-w-[225px] px-[9px]">模型名</TableHead>
                  <TableHead className="w-[107px] min-w-[105px] px-[9px]">未命中输入</TableHead>
                  <TableHead className="w-[107px] min-w-[105px] px-[9px]">缓存命中</TableHead>
                  <TableHead className="w-[107px] min-w-[105px] px-[9px]">缓存写入</TableHead>
                  <TableHead className="w-[107px] min-w-[105px] px-[9px]">输出</TableHead>
                  <TableHead className="w-[47px] min-w-[47px] px-[9px] text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((r, idx) => (
                  <TableRow key={r.key}>
                    <TableCell className="min-w-[225px] px-[9px]">
                      <Input
                        aria-label={`第 ${idx + 1} 行模型名`}
                        className="min-w-[205px] font-[family-name:var(--weir-mono)]"
                        placeholder="例如 deepseek-chat"
                        value={r.model}
                        onChange={(e) => updateRow(r.key, { model: e.target.value })}
                      />
                    </TableCell>
                    <TableCell className="w-[107px] min-w-[105px] px-[9px]">
                      <Input
                        aria-label={`${r.model || `第 ${idx + 1} 行`} 未命中输入单价`}
                        inputMode="decimal"
                        className="min-w-[87px] font-[family-name:var(--weir-mono)] tabular-nums"
                        placeholder="留空=未知"
                        value={r.input}
                        onChange={(e) => updateRow(r.key, { input: e.target.value })}
                      />
                    </TableCell>
                    <TableCell className="w-[107px] min-w-[105px] px-[9px]">
                      <Input
                        aria-label={`${r.model || `第 ${idx + 1} 行`} 缓存命中单价`}
                        inputMode="decimal"
                        className="min-w-[87px] font-[family-name:var(--weir-mono)] tabular-nums"
                        placeholder="留空=未知"
                        value={r.cacheRead}
                        onChange={(e) => updateRow(r.key, { cacheRead: e.target.value })}
                      />
                    </TableCell>
                    <TableCell className="w-[107px] min-w-[105px] px-[9px]">
                      <Input
                        aria-label={`${r.model || `第 ${idx + 1} 行`} 缓存写入单价`}
                        inputMode="decimal"
                        className="min-w-[87px] font-[family-name:var(--weir-mono)] tabular-nums"
                        placeholder="留空=未知"
                        value={r.cacheWrite}
                        onChange={(e) => updateRow(r.key, { cacheWrite: e.target.value })}
                      />
                    </TableCell>
                    <TableCell className="w-[107px] min-w-[105px] px-[9px]">
                      <Input
                        aria-label={`${r.model || `第 ${idx + 1} 行`} 输出单价`}
                        inputMode="decimal"
                        className="min-w-[87px] font-[family-name:var(--weir-mono)] tabular-nums"
                        placeholder="留空=未知"
                        value={r.output}
                        onChange={(e) => updateRow(r.key, { output: e.target.value })}
                      />
                    </TableCell>
                    <TableCell className="w-[47px] min-w-[47px] px-[9px] text-right">
                      <Button
                        type="button"
                        size="icon-sm"
                        variant="ghost"
                        aria-label={`删除模型 ${r.model || idx + 1}`}
                        onClick={() => removeRow(r.key)}
                      >
                        <Trash2 />
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </div>

      <ActionGroup>
        <Button type="submit" disabled={save.busy} busy={save.busy} busyText="正在保存…">
          保存费用与预算策略
        </Button>
      </ActionGroup>
      {(localError || save.error) && <Notice tone="bad">{localError || save.error}</Notice>}
    </Form>
  );
}

function UsageSummaryPanel({ usage, onRefresh }: { usage: AIUsageResponse; onRefresh: () => void }) {
  const totalCost = resolveAICostDisplay({
    summary: usage.totals,
    webStatus: usage.web_usage_status,
    usageMissingRuns: usage.totals.headless.usage_missing_runs,
  });
  const headlessCost = resolveAICostDisplay({
    summary: usage.totals.headless,
    usageMissingRuns: usage.totals.headless.usage_missing_runs,
  });
  const webCost = resolveAICostDisplay({
    summary: usage.totals.web,
    webStatus: usage.web_usage_status,
  });
  const todaySummary = resolveTodayUsageSummary(usage);

  return (
    <div className="stack">
      {usage.usage_missing_streak > 0 && (
        <Notice tone="warn">
          最近连续 {usage.usage_missing_streak} 次后台 dsh 调用未收到完整 Token 用量回执；为防止低估，相关估算费用显示为「未知」。
        </Notice>
      )}
      {usage.web_usage_status !== "ready" && (
        <Notice tone="warn">
          Web 对话窗口用量状态为「未知」{usage.web_usage_error ? `（${usage.web_usage_error}）` : ""}；合并总费用已按未知处理，绝不以 0 冒充。
        </Notice>
      )}
      {usage.totals.unpriced_models?.length > 0 && (
        <Notice tone="warn">
          存在缺少单价的模型（{usage.totals.unpriced_models.join("、")}）；按未命中输入 / 缓存命中 / 缓存写入 / 输出 4 分项互斥（disjoint）口径，任一非零用量分项缺单价时总费用均严格显示「未知」。
        </Notice>
      )}

      <MetricStrip
        items={[
          {
            label: "今日自动次数",
            value: `${todaySummary.autoRuns} / ${todaySummary.autoLimit}`,
            caption: `时区 ${usage.timezone}（${usage.today_day}）${todaySummary.edgeOptQuotaText ? ` · ${todaySummary.edgeOptQuotaText}` : ""}`,
          },
          {
            label: "今日估算费用",
            value: todaySummary.cost.known ? todaySummary.cost.text : null,
            caption: todaySummary.cost.pricedHint || (usage.daily_budget_minor != null ? `日上限 ${formatMinorMoney(usage.daily_budget_minor, usage.currency, usage.currency_decimals)}` : "未设日上限"),
          },
          {
            label: "近 30 天估算总费用",
            value: totalCost.known ? totalCost.text : null,
            caption: totalCost.pricedHint || `后台 ${headlessCost.text} · Web ${webCost.text}`,
          },
          {
            label: "近 30 天后台 Token",
            value: formatTokens(usage.totals.headless.tokens.total_tokens),
            caption: `共 ${usage.totals.headless.calls} 次调用（自动 ${usage.totals.headless.auto_runs} 次）${usage.totals.headless.tokens.cache_write_tokens > 0 ? ` · 缓存写入 ${formatTokens(usage.totals.headless.tokens.cache_write_tokens)}` : ""}`,
          },
          {
            label: "近 30 天 Web Token",
            value: usage.web_usage_status === "ready" ? formatTokens(usage.totals.web.tokens.total_tokens) : null,
            caption:
              usage.web_usage_status === "ready"
                ? `默认模型 ${usage.web_default_model || "未知"}${usage.totals.web.tokens.cache_write_tokens > 0 ? ` · 缓存写入 ${formatTokens(usage.totals.web.tokens.cache_write_tokens)}` : ""}`
                : "Web 用量状态未知",
          },
          {
            label: "Laya 本地推理",
            value: `${usage.totals.laya.local_calls}`,
            unit: "次",
            caption: "本地推理，无外呼 API 费用",
          },
        ]}
      />

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0 stack-tight">
          <small className="block text-[var(--weir-ink-3)]">
            统计窗口：{usage.start_day} 至 {usage.today_day}（按业务时区 {usage.timezone} 切分日界线）
          </small>
          <small className="block text-[var(--weir-ink-3)]">
            计费口径：按未命中输入 / 缓存命中 / 缓存写入 / 输出 4 分项互斥（disjoint）精确计费，缺任一非零项单价均严显「未知」。
          </small>
        </div>
        <Button type="button" size="sm" variant="outline" onClick={onRefresh}>
          刷新统计
        </Button>
      </div>

      {usage.items.length === 0 ? (
        <State empty="近 30 天暂无 AI 用量记录" detail="触发 Laya 观察、后台分析或 Web 对话后会在此按天汇总。" />
      ) : (
        <div className="w-full min-w-0 overflow-x-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>日期</TableHead>
                <TableHead className="text-right">后台（headless）</TableHead>
                <TableHead className="text-right">Web 对话</TableHead>
                <TableHead className="text-right">Laya 本地</TableHead>
                <TableHead className="text-right">当日总费用</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {usage.items.map((row) => {
                const hCost = resolveAICostDisplay({
                  summary: row.headless,
                  usageMissingRuns: row.headless.usage_missing_runs,
                });
                const wCost = resolveAICostDisplay({
                  summary: row.web,
                  webStatus: row.web.status,
                });
                const dayTotal = resolveAICostDisplay({
                  summary: row,
                  webStatus: row.web.status,
                  usageMissingRuns: row.headless.usage_missing_runs,
                });
                return (
                  <TableRow key={row.day}>
                    <TableCell className="font-[family-name:var(--weir-mono)] whitespace-nowrap tabular-nums">
                      {row.day}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      <div className="font-[family-name:var(--weir-mono)]">
                        {formatTokens(row.headless.tokens.total_tokens)} tok · {hCost.text}
                      </div>
                      <small className="text-[var(--weir-ink-3)]">
                        {row.headless.calls} 次（自动 {row.headless.auto_runs}）
                        {row.headless.tokens.cache_write_tokens > 0
                          ? ` · 缓存写入 ${formatTokens(row.headless.tokens.cache_write_tokens)}`
                          : ""}
                        {row.headless.usage_missing_runs > 0 ? ` · 缺回执 ${row.headless.usage_missing_runs}` : ""}
                      </small>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      {row.web.status !== "ready" ? (
                        <Badge variant="soft" tone="neutral">
                          未知
                        </Badge>
                      ) : (
                        <>
                          <div className="font-[family-name:var(--weir-mono)]">
                            {formatTokens(row.web.tokens.total_tokens)} tok · {wCost.text}
                          </div>
                          {row.web.tokens.cache_write_tokens > 0 && (
                            <small className="text-[var(--weir-ink-3)]">
                              缓存写入 {formatTokens(row.web.tokens.cache_write_tokens)}
                            </small>
                          )}
                        </>
                      )}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      <div className="font-[family-name:var(--weir-mono)]">{row.laya.local_calls} 次</div>
                      <small className="text-[var(--weir-ink-3)]">无外呼 API 费用</small>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      {dayTotal.known ? (
                        <span className="font-[family-name:var(--weir-mono)] font-medium">{dayTotal.text}</span>
                      ) : (
                        <Badge variant="soft" tone="neutral" title={dayTotal.pricedHint}>
                          未知
                        </Badge>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}

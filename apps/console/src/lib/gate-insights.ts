// VPS 流量去向、真实体检扩展、基准体检、晚高峰对比与角色建议的类型与纯函数。
// 不修改 lib/core.ts，扩展类型在此继承声明；全部函数严格区分「缺失/未知」与真实 0。
import type { GateHealth, GateTrafficView } from "./core.ts";
import { formatByteRate, UNKNOWN_TEXT } from "./format-rate.ts";

export const TCP_BUFFER_WARN_BYTES = 16 * 1024 * 1024;
export const NON_PROXY_CPU_WARN_PCT = 30;
export const PEAK_DROP_WARN_PCT = 30;

export interface GateNonProxyProc {
  name: string;
  cpu_pct: number;
  mem_mb: number;
}

export interface GateHealthEx extends GateHealth {
  actual_qdisc?: string | null;
  tcp_rmem_max?: number | null;
  tcp_wmem_max?: number | null;
  tcpmss_clamped?: boolean | null;
  top_non_proxy_procs?: GateNonProxyProc[] | null;
}

export interface GateTrafficRelayEntry {
  gate_id: number;
  gate_name: string;
  bytes: number;
}

export interface GateTrafficRelayUser {
  user_id: number;
  user_name: string;
  bytes: number;
}

export interface GateTrafficBreakdown {
  direct_proxy_bytes?: number | null;
  relay_landing_bytes?: number | null;
  non_proxy_bytes?: number | null;
  relay_by_entry?: GateTrafficRelayEntry[] | null;
  relay_by_user?: GateTrafficRelayUser[] | null;
}

export type QuotaRisk = "none" | "warn" | "critical" | "unknown";

export interface GateTrafficForecast {
  daily_avg_bytes?: number | null;
  projected_monthly_bytes?: number | null;
  estimated_days_left?: number | null;
  quota_risk?: QuotaRisk | string | null;
}

export interface GateTrafficInsight extends GateTrafficView {
  physical_iface?: string | null;
  excluded_virtual_ifaces?: string[] | null;
  breakdown?: GateTrafficBreakdown | null;
  forecast?: GateTrafficForecast | null;
}

export interface OptimizeAppliedItem {
  key: string;
  before: string;
  after: string;
  live: boolean;
}

export interface OptimizeNetworkResult {
  ok: boolean;
  applied?: OptimizeAppliedItem[] | null;
  rolled_back?: string[] | null;
  health?: GateHealthEx | null;
}

export interface BenchmarkExitRtt {
  exit_id: number;
  label: string;
  rtt_ms: number | null;
}

export interface BenchmarkResult {
  ok?: boolean;
  measured?: boolean;
  gate_id?: number;
  measured_at?: string | null;
  download_mbps?: number | null;
  return_routes?: { ct?: string | null; cu?: string | null; cm?: string | null } | null;
  exit_rtts?: BenchmarkExitRtt[] | null;
  ip_purity?: { risk?: string | null; type?: string | null; google_ok?: boolean | null } | null;
}

export interface PeakCompareNode {
  node_id: number;
  name: string;
  exit_id?: number | null;
  daytime_p90_bps: number | null;
  peak_p90_bps: number | null;
  daytime_max_bps: number | null;
  peak_max_bps: number | null;
  drop_pct: number | null;
  samples_day: number;
  samples_peak: number;
}

export interface PeakCompareResult {
  range_days?: number;
  daytime_window?: string | null;
  peak_window?: string | null;
  nodes?: PeakCompareNode[] | null;
}

export type AdvisorRole =
  | "ai_fixed_exit"
  | "primary_entry"
  | "high_bandwidth"
  | "center_only"
  | "quota_protected"
  | "idle_cleanup";

export interface AdvisorAction {
  id: string;
  label: string;
  kind: "optimize_network" | "benchmark" | "open_detail" | string;
}

export interface AdvisorAsset {
  kind: string;
  id: number;
  role: AdvisorRole | string;
  badges?: string[] | null;
  summary?: string | null;
  reasons?: string[] | null;
  warnings?: string[] | null;
  actions?: AdvisorAction[] | null;
}

export interface AdvisorAdvice {
  severity: "critical" | "warn" | "info" | string;
  target_kind?: string;
  target_id?: number;
  title: string;
  reason?: string | null;
  action_label?: string | null;
  action_kind?: string | null;
}

export interface ScenarioAdvisorResponse {
  assets?: AdvisorAsset[] | null;
  advice?: AdvisorAdvice[] | null;
}

export type InsightHealthStatus = "ok" | "warn" | "bad" | "info" | "unknown";

export interface HealthEvalResult {
  present: boolean;
  status: InsightHealthStatus;
  label: string;
  detail?: string;
}

function isNonNegativeFinite(v: unknown): v is number {
  return typeof v === "number" && Number.isFinite(v) && v >= 0;
}

function formatBytesFallback(n: number): string {
  if (n === 0) return "0 B";
  const i = Math.min(4, Math.floor(Math.log(Math.abs(n)) / Math.log(1024)));
  return (
    (n / 1024 ** i).toLocaleString("zh-CN", { maximumFractionDigits: 2 }) +
    " " +
    ["B", "KiB", "MiB", "GiB", "TiB"][i]
  );
}

/** 判定实际 qdisc：fq/cake 正常；fq_codel 在 BBR 生效时提醒未换成 fq；其他非最优队列标 warn；缺失为未知。 */
export function evalQdisc(
  actualQdisc?: string | null,
  congestion?: string | null,
): HealthEvalResult {
  const q = typeof actualQdisc === "string" ? actualQdisc.trim() : "";
  if (!q) {
    return { present: false, status: "unknown", label: UNKNOWN_TEXT, detail: "这次没有读到" };
  }
  const qLower = q.toLowerCase();
  const cLower = typeof congestion === "string" ? congestion.toLowerCase() : "";
  if (qLower === "fq" || qLower === "cake") {
    return { present: true, status: "ok", label: "正常", detail: q };
  }
  if (qLower === "fq_codel") {
    if (cLower.includes("bbr")) {
      return {
        present: true,
        status: "warn",
        label: "未换成 fq",
        detail: "fq_codel 未换成 fq（BBR 建议搭配 fq）",
      };
    }
    return { present: true, status: "ok", label: "正常", detail: q };
  }
  return {
    present: true,
    status: "warn",
    label: "非最优队列",
    detail: `${q}（建议切到 fq）`,
  };
}

/** 判定 TCP 读写缓冲区上限：任意已知项小于 16 MiB 标 warn；全部缺失为未知。 */
export function evalTcpBuffer(
  rmemMax?: number | null,
  wmemMax?: number | null,
  fmtBytes: (n: number) => string = formatBytesFallback,
): HealthEvalResult {
  const hasR = isNonNegativeFinite(rmemMax);
  const hasW = isNonNegativeFinite(wmemMax);
  if (!hasR && !hasW) {
    return { present: false, status: "unknown", label: UNKNOWN_TEXT, detail: "这次没有读到" };
  }
  const rText = hasR ? fmtBytes(rmemMax) : UNKNOWN_TEXT;
  const wText = hasW ? fmtBytes(wmemMax) : UNKNOWN_TEXT;
  const detail = `rmem ${rText} / wmem ${wText}`;
  const tooSmall =
    (hasR && rmemMax < TCP_BUFFER_WARN_BYTES) ||
    (hasW && wmemMax < TCP_BUFFER_WARN_BYTES);
  if (tooSmall) {
    return { present: true, status: "warn", label: "偏小", detail: `${detail}（建议至少 16 MiB）` };
  }
  if (!hasR || !hasW) {
    return { present: true, status: "unknown", label: "部分未知", detail };
  }
  return { present: true, status: "ok", label: "正常", detail };
}

/** 判定 TCPMSS 钳制状态：false 标 warn；缺失为未知。 */
export function evalTcpMssClamped(clamped?: boolean | null): HealthEvalResult {
  if (typeof clamped !== "boolean") {
    return { present: false, status: "unknown", label: UNKNOWN_TEXT, detail: "这次没有读到" };
  }
  if (!clamped) {
    return {
      present: true,
      status: "warn",
      label: "未钳制",
      detail: "未钳制 MSS，PPPoE/隧道下可能分片",
    };
  }
  return { present: true, status: "ok", label: "正常", detail: "已钳制 TCPMSS" };
}

/** 判定非代理高占进程 TOP3：任一 cpu_pct >= 30 标 warn；缺失为未知。 */
export function evalNonProxyProcs(procs?: GateNonProxyProc[] | null): HealthEvalResult {
  if (!Array.isArray(procs)) {
    return { present: false, status: "unknown", label: UNKNOWN_TEXT, detail: "这次没有读到" };
  }
  if (procs.length === 0) {
    return { present: true, status: "ok", label: "正常", detail: "无明显非代理高占进程" };
  }
  const top = [...procs]
    .sort((a, b) => {
      const ca = typeof a.cpu_pct === "number" && Number.isFinite(a.cpu_pct) ? a.cpu_pct : -1;
      const cb = typeof b.cpu_pct === "number" && Number.isFinite(b.cpu_pct) ? b.cpu_pct : -1;
      return cb - ca;
    })
    .slice(0, 3);
  const highCpu = top.some(
    (p) => typeof p.cpu_pct === "number" && Number.isFinite(p.cpu_pct) && p.cpu_pct >= NON_PROXY_CPU_WARN_PCT,
  );
  const detail = top
    .map((p) => {
      const name = p.name?.trim() || UNKNOWN_TEXT;
      const cpu =
        typeof p.cpu_pct === "number" && Number.isFinite(p.cpu_pct)
          ? `${p.cpu_pct.toFixed(1)}%`
          : UNKNOWN_TEXT;
      const mem =
        typeof p.mem_mb === "number" && Number.isFinite(p.mem_mb) && p.mem_mb >= 0
          ? `${Math.round(p.mem_mb)} MB`
          : UNKNOWN_TEXT;
      return `${name} (${cpu} / ${mem})`;
    })
    .join("、");
  return {
    present: true,
    status: highCpu ? "warn" : "ok",
    label: highCpu ? "高占用" : "正常",
    detail,
  };
}

export interface QuotaRiskMeta {
  risk: QuotaRisk;
  label: string;
  tone: "ok" | "warn" | "bad" | "unknown";
}

export function quotaRiskMeta(raw?: string | null): QuotaRiskMeta {
  switch (raw) {
    case "none":
      return { risk: "none", label: "风险低", tone: "ok" };
    case "warn":
      return { risk: "warn", label: "配额偏紧", tone: "warn" };
    case "critical":
      return { risk: "critical", label: "配额告急", tone: "bad" };
    default:
      return { risk: "unknown", label: UNKNOWN_TEXT, tone: "unknown" };
  }
}

export interface AdvisorRoleMeta {
  role: AdvisorRole;
  label: string;
  tone: "info" | "ok" | "neutral" | "warn" | "bad";
}

const ROLE_META_MAP: Record<AdvisorRole, Omit<AdvisorRoleMeta, "role">> = {
  ai_fixed_exit: { label: "AI 固定落地", tone: "info" },
  primary_entry: { label: "主力入口", tone: "ok" },
  high_bandwidth: { label: "大带宽", tone: "info" },
  center_only: { label: "仅中心", tone: "neutral" },
  quota_protected: { label: "保配额", tone: "warn" },
  idle_cleanup: { label: "闲置待清理", tone: "bad" },
};

export function advisorRoleMeta(role?: string | null): AdvisorRoleMeta | null {
  if (!role || !Object.prototype.hasOwnProperty.call(ROLE_META_MAP, role)) return null;
  const typed = role as AdvisorRole;
  return { role: typed, ...ROLE_META_MAP[typed] };
}

export interface GateTrafficPayloadInput {
  quotaGiB: string;
  mode: "sum" | "outbound" | "max";
  resetDay: string;
  overageBilling: boolean;
  revision: string;
  meterRevision: string;
  calibrationGiB?: string;
}

export interface GateTrafficPayload {
  quota: number;
  mode: "sum" | "outbound" | "max";
  reset_day: number;
  overage_billing: boolean;
  revision: string;
  meter_revision: string;
  calibration?: number;
}

const GIB_BYTES = 1073741824;

export function buildGateTrafficPayload(input: GateTrafficPayloadInput): GateTrafficPayload {
  const payload: GateTrafficPayload = {
    quota: Math.round(Number(input.quotaGiB) * GIB_BYTES),
    mode: input.mode,
    reset_day: Number(input.resetDay),
    overage_billing: Boolean(input.overageBilling),
    revision: input.revision,
    meter_revision: input.meterRevision,
  };
  const cal = input.calibrationGiB?.trim();
  if (cal) {
    payload.calibration = Math.round(Number(cal) * GIB_BYTES);
  }
  return payload;
}

export interface GateEligibilityView {
  reasons?: readonly string[] | null;
  warnings?: readonly string[] | null;
}

export interface GateEligibilitySummary {
  reasons: string[];
  warnings: string[];
  removed: boolean;
  label: string;
  tone: "bad" | "warn" | "none";
}

function normalizeEligibilityItems(items?: readonly string[] | null): string[] {
  if (!Array.isArray(items)) return [];
  const out: string[] = [];
  for (const raw of items) {
    if (typeof raw !== "string") continue;
    const text = raw.trim();
    if (text && !out.includes(text)) out.push(text);
  }
  return out;
}

/**
 * 统一格式化 VPS 资格结果：
 * - reasons 非空才视为「已移出」（硬剔除）；
 * - warnings 非空只显示为排序提醒（如「排在后面：晚高峰偏慢」），不说「已移出」或「已排除」。
 * 普通用户场景可传入 redactGateName 做纵深脱敏，避免提醒文本携带 VPS 名称。
 */
export function formatGateEligibility(
  input?: GateEligibilityView | null,
  options?: { redactGateName?: string | null },
): GateEligibilitySummary {
  const redact = typeof options?.redactGateName === "string" ? options.redactGateName.trim() : "";
  const clean = (list: string[]) =>
    redact ? list.map((item) => item.split(redact).join("该线路")) : list;
  const reasons = clean(normalizeEligibilityItems(input?.reasons));
  const warnings = clean(normalizeEligibilityItems(input?.warnings));
  if (reasons.length > 0) {
    return {
      reasons,
      warnings,
      removed: true,
      label: `已移出：${reasons.join("、")}`,
      tone: "bad",
    };
  }
  if (warnings.length > 0) {
    return {
      reasons: [],
      warnings,
      removed: false,
      label: `排在后面：${warnings.join("、")}`,
      tone: "warn",
    };
  }
  return { reasons: [], warnings: [], removed: false, label: "", tone: "none" };
}

export interface BreakdownSegment {
  key: "direct" | "relay" | "non_proxy";
  label: string;
  shortLabel: string;
  bytes: number | null;
  pct: number | null;
  widthPct: number;
}

export interface BreakdownSummary {
  totalBytes: number;
  allZero: boolean;
  partialMissing: boolean;
  segments: BreakdownSegment[];
}

/** 计算三段流量占比；字段全缺时返回 null（调用方显示「未知」，绝不显示 0%）。 */
export function computeTrafficBreakdown(
  breakdown?: GateTrafficBreakdown | null,
): BreakdownSummary | null {
  if (!breakdown) return null;
  const direct = isNonNegativeFinite(breakdown.direct_proxy_bytes)
    ? breakdown.direct_proxy_bytes
    : null;
  const relay = isNonNegativeFinite(breakdown.relay_landing_bytes)
    ? breakdown.relay_landing_bytes
    : null;
  const nonProxy = isNonNegativeFinite(breakdown.non_proxy_bytes)
    ? breakdown.non_proxy_bytes
    : null;
  if (direct === null && relay === null && nonProxy === null) return null;

  const partialMissing = direct === null || relay === null || nonProxy === null;
  const totalBytes = (direct ?? 0) + (relay ?? 0) + (nonProxy ?? 0);
  const allZero = totalBytes === 0;

  const make = (
    key: BreakdownSegment["key"],
    label: string,
    shortLabel: string,
    value: number | null,
  ): BreakdownSegment => {
    if (value === null) {
      return { key, label, shortLabel, bytes: null, pct: null, widthPct: 0 };
    }
    if (totalBytes <= 0) {
      return { key, label, shortLabel, bytes: value, pct: 0, widthPct: 0 };
    }
    const pct = (value / totalBytes) * 100;
    return { key, label, shortLabel, bytes: value, pct, widthPct: pct };
  };

  return {
    totalBytes,
    allZero,
    partialMissing,
    segments: [
      make("direct", "直连代理", "直连代理", direct),
      make("relay", "承接中转落地", "中转落地", relay),
      make("non_proxy", "非代理业务", "非代理", nonProxy),
    ],
  };
}

export function hasTrafficInsight(data?: Partial<GateTrafficInsight> | null): boolean {
  if (!data) return false;
  if (typeof data.physical_iface === "string" && data.physical_iface.trim() !== "") return true;
  if (Array.isArray(data.excluded_virtual_ifaces) && data.excluded_virtual_ifaces.length > 0) return true;
  if (computeTrafficBreakdown(data.breakdown) !== null) return true;
  const f = data.forecast;
  if (!f) return false;
  if (isNonNegativeFinite(f.daily_avg_bytes)) return true;
  if (isNonNegativeFinite(f.projected_monthly_bytes)) return true;
  if (isNonNegativeFinite(f.estimated_days_left)) return true;
  if (quotaRiskMeta(f.quota_risk).risk !== "unknown") return true;
  return false;
}

export function formatEstimatedDaysLeft(days?: number | null): string {
  if (!isNonNegativeFinite(days)) return UNKNOWN_TEXT;
  const rounded = Math.floor(days);
  if (rounded === 0) return "预计今日耗尽";
  return `预计 ${rounded} 天后耗尽`;
}

/** 预计耗尽卡片主值（如 "4 天" / "今日"）；未知时返回 null 交由 Readout 展示「未知」。 */
export function formatEstimatedDaysShort(days?: number | null): string | null {
  if (!isNonNegativeFinite(days)) return null;
  const rounded = Math.floor(days);
  if (rounded === 0) return "今日";
  return `${rounded} 天`;
}

/** 判断一键网络优化结果是否全部生效且体检关键项（队列、TCP 缓冲、TCPMSS）均正常。 */
export function isNetworkFullyOptimized(
  result?: OptimizeNetworkResult | null,
  health?: GateHealthEx | null,
): boolean {
  if (!result || !Array.isArray(result.applied) || result.applied.length === 0) {
    return false;
  }
  if (
    Array.isArray(result.rolled_back) &&
    result.rolled_back.some((x) => typeof x === "string" && x.trim() !== "")
  ) {
    return false;
  }
  if (!result.applied.every((item) => item && item.live === true)) {
    return false;
  }
  if (!health) return false;
  const qdisc = evalQdisc(health.actual_qdisc, health.congestion);
  const tcpBuf = evalTcpBuffer(health.tcp_rmem_max, health.tcp_wmem_max);
  const tcpmss = evalTcpMssClamped(health.tcpmss_clamped);
  return qdisc.status === "ok" && tcpBuf.status === "ok" && tcpmss.status === "ok";
}

const SCOUT_HIDDEN_TABS = new Set(["nodes", "routes", "kernels", "certs", "laya"]);

/** 解析 VPS 详情 Tab 参数：旧的 peak 映射到 traffic 并展开「白天 vs 晚高峰」折叠区。 */
export function resolveGateDetailTab(
  rawTab: string | null | undefined,
  opts: { scout: boolean; isAdmin: boolean },
): { tab: string; expandPeak: boolean } {
  const t = typeof rawTab === "string" && rawTab.trim() !== "" ? rawTab.trim() : "overview";
  if (t === "peak") {
    if (opts.scout || !opts.isAdmin) {
      return { tab: "overview", expandPeak: false };
    }
    return { tab: "traffic", expandPeak: true };
  }
  if (opts.scout && SCOUT_HIDDEN_TABS.has(t)) {
    return { tab: "overview", expandPeak: false };
  }
  return { tab: t, expandPeak: false };
}

const SEVERITY_RANK: Record<string, number> = {
  critical: 3,
  warn: 2,
  info: 1,
};

export function findAdvisorForGate(
  data: ScenarioAdvisorResponse | null | undefined,
  gateId: number,
): { asset: AdvisorAsset | null; advices: AdvisorAdvice[] } {
  if (!data) return { asset: null, advices: [] };
  const asset =
    (data.assets ?? []).find((a) => a.kind === "gate" && a.id === gateId) ?? null;
  const advices = (data.advice ?? [])
    .filter((a) => a.target_kind === "gate" && a.target_id === gateId)
    .sort((a, b) => (SEVERITY_RANK[b.severity] ?? 0) - (SEVERITY_RANK[a.severity] ?? 0));
  return { asset, advices };
}

export interface PeakCompareRowView {
  nodeId: number;
  name: string;
  daytimeP90Text: string;
  peakP90Text: string;
  daytimeMaxText: string;
  peakMaxText: string;
  dropPctText: string;
  dropWarn: boolean;
  samplesDayText: string;
  samplesPeakText: string;
  samplesDayInsufficient: boolean;
  samplesPeakInsufficient: boolean;
}

export function formatPeakCompareRow(node: PeakCompareNode): PeakCompareRowView {
  const dayCount =
    typeof node.samples_day === "number" && Number.isFinite(node.samples_day)
      ? Math.max(0, Math.floor(node.samples_day))
      : 0;
  const peakCount =
    typeof node.samples_peak === "number" && Number.isFinite(node.samples_peak)
      ? Math.max(0, Math.floor(node.samples_peak))
      : 0;
  const samplesDayInsufficient = dayCount === 0;
  const samplesPeakInsufficient = peakCount === 0;

  const hasDrop =
    typeof node.drop_pct === "number" &&
    Number.isFinite(node.drop_pct) &&
    !samplesDayInsufficient &&
    !samplesPeakInsufficient;
  const dropWarn = hasDrop && (node.drop_pct as number) >= PEAK_DROP_WARN_PCT;

  return {
    nodeId: node.node_id,
    name: node.name || `节点 ${node.node_id}`,
    daytimeP90Text: samplesDayInsufficient
      ? "样本不足"
      : node.daytime_p90_bps != null && node.daytime_p90_bps > 0
        ? formatByteRate(node.daytime_p90_bps)
        : UNKNOWN_TEXT,
    peakP90Text: samplesPeakInsufficient
      ? "样本不足"
      : node.peak_p90_bps != null && node.peak_p90_bps > 0
        ? formatByteRate(node.peak_p90_bps)
        : UNKNOWN_TEXT,
    daytimeMaxText: samplesDayInsufficient
      ? "样本不足"
      : node.daytime_max_bps != null && node.daytime_max_bps > 0
        ? formatByteRate(node.daytime_max_bps)
        : UNKNOWN_TEXT,
    peakMaxText: samplesPeakInsufficient
      ? "样本不足"
      : node.peak_max_bps != null && node.peak_max_bps > 0
        ? formatByteRate(node.peak_max_bps)
        : UNKNOWN_TEXT,
    dropPctText: hasDrop ? `${(node.drop_pct as number).toFixed(1)}%` : UNKNOWN_TEXT,
    dropWarn,
    samplesDayText: String(dayCount),
    samplesPeakText: String(peakCount),
    samplesDayInsufficient,
    samplesPeakInsufficient,
  };
}

export function formatRouteLabel(value?: string | null): string {
  const s = typeof value === "string" ? value.trim() : "";
  return s || UNKNOWN_TEXT;
}

export function formatRttMs(rttMs?: number | null): string {
  if (!isNonNegativeFinite(rttMs)) return UNKNOWN_TEXT;
  return `${Math.round(rttMs)} ms`;
}

export function formatPurityRisk(risk?: string | null): {
  label: string;
  tone: "ok" | "warn" | "bad" | "neutral" | "unknown";
} {
  const s = typeof risk === "string" ? risk.trim().toLowerCase() : "";
  if (!s) return { label: UNKNOWN_TEXT, tone: "unknown" };
  if (s === "low" || s === "clean") return { label: "低风险", tone: "ok" };
  if (s === "medium" || s === "warn" || s === "moderate") return { label: "中风险", tone: "warn" };
  if (s === "high" || s === "critical" || s === "bad") return { label: "高风险", tone: "bad" };
  return { label: risk!.trim(), tone: "neutral" };
}

/** 内核事件断连数文案：null/undefined 显示未知，hot_users_succeeded 仅在明确上报 0 时显示「未中断连接」。 */
export function formatKernelEventDrops(event: { kind?: string; disconnects?: number | null }): string {
  if (event.kind === "hot_users_succeeded") {
    if (event.disconnects == null) return "断连数未知";
    if (event.disconnects === 0) return "未中断连接";
    return `仅断开被撤权用户 ${event.disconnects} 条`;
  }
  return event.disconnects == null ? "断连数未知" : `断开 ${event.disconnects}`;
}

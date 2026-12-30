// 订阅改动预演与分组机场节点纯函数（零运行时依赖，供 node --test 直接导入校验）。
import { subscriptionTargetLabel } from "./distribution-view.ts";

export type SubCheckStatus = "passed" | "failed" | "unknown" | "skipped";
export type GateRestartStatus = "hot" | "restart" | "unknown";

export interface SubImpactFormat {
  target: string;
  changed: boolean;
  check: SubCheckStatus;
  error?: string;
}

export interface SubImpactUser {
  user_id: number;
  name?: string;
  groups_added: string[];
  groups_removed: string[];
  groups_changed: string[];
  nodes_added: string[];
  nodes_removed: string[];
  formats: SubImpactFormat[];
  skipped_empty_links?: number;
  notice?: string;
}

export interface SubImpactGate {
  gate_id: number;
  name: string;
  reason: string;
  restart: GateRestartStatus;
}

export interface SubImpact {
  users: SubImpactUser[];
  gates?: SubImpactGate[];
}

export interface DryRunResult {
  pin?: Record<string, unknown>;
  preview?: string[];
  result?: Record<string, unknown>;
  impact?: SubImpact;
}

export interface DryRunResponse {
  dry_run?: DryRunResult;
}

export const AIRPORT_AUTO_GROUP_REF = "airport-auto";
export const AIRPORT_AUTO_GROUP_NAME = "机场 · 自动";
export const AIRPORT_AUTO_GROUP_NOTE = "机场节点自动测速选择，不参与自动选择";
export const AIRPORT_EXIT_DISABLED_TIP = "机场节点不能加出口";
export const EMPTY_IMPACT_TEXT = "不影响任何订阅";
export const FAILED_IMPACT_WARNING = "有格式检查失败，仍要保存？";

/** 给写接口路径安全附加 dryRun=true 查询参数，保留已有查询参数。 */
export function withDryRun(path: string): string {
  const hashIdx = path.indexOf("#");
  const base = hashIdx >= 0 ? path.slice(0, hashIdx) : path;
  const hash = hashIdx >= 0 ? path.slice(hashIdx) : "";
  if (/[?&]dryRun=/.test(base)) {
    return `${base.replace(/([?&])dryRun=[^&]*/, "$1dryRun=true")}${hash}`;
  }
  return `${base}${base.includes("?") ? "&" : "?"}dryRun=true${hash}`;
}

export function extractDryRun(res: unknown): DryRunResult {
  if (!res || typeof res !== "object") return {};
  const payload = (res as DryRunResponse).dry_run;
  if (!payload || typeof payload !== "object") return {};
  return {
    pin: payload.pin,
    preview: Array.isArray(payload.preview) ? payload.preview : undefined,
    result: payload.result,
    impact: payload.impact && typeof payload.impact === "object" ? payload.impact : undefined,
  };
}

export interface SubCheckDisplay {
  tone: "ok" | "bad" | "neutral";
  label: string;
  detail: string;
  targetLabel: string;
  isUnknown: boolean;
  isFailed: boolean;
}

/** 将单个订阅格式检查结果映射为展示状态与文案；缺失或未执行一律显「未知」，不落到通过。 */
export function formatSubCheck(fmt: SubImpactFormat): SubCheckDisplay {
  const targetLabel = subscriptionTargetLabel(fmt.target);
  const rawError = typeof fmt.error === "string" ? fmt.error.trim() : "";
  if (fmt.check === "passed") {
    return {
      tone: "ok",
      label: "检查通过",
      detail: "",
      targetLabel,
      isUnknown: false,
      isFailed: false,
    };
  }
  if (fmt.check === "failed") {
    return {
      tone: "bad",
      label: rawError ? `检查失败：${rawError}` : "检查失败",
      detail: rawError,
      targetLabel,
      isUnknown: false,
      isFailed: true,
    };
  }
  if (fmt.check === "skipped") {
    return {
      tone: "neutral",
      label: "未检查",
      detail: rawError || (fmt.changed ? "已跳过" : "未变化"),
      targetLabel,
      isUnknown: false,
      isFailed: false,
    };
  }
  return {
    tone: "neutral",
    label: "未知",
    detail: rawError || (fmt.changed ? "未检查" : "未变化，未检查"),
    targetLabel,
    isUnknown: true,
    isFailed: false,
  };
}

export function formatSubImpactClientCount(count: number): string {
  return `共 ${count} 个客户端`;
}

/** 将 formatSubCheck 结果拼成单行展示文案。 */
export function formatSubCheckText(
  info: Pick<SubCheckDisplay, "tone" | "label" | "detail">,
): string {
  if (info.tone !== "neutral" || !info.detail) return info.label;
  return `${info.label} · ${info.detail}`;
}

export interface GateRestartDisplay {
  tone: "ok" | "warn" | "neutral";
  label: string;
}

/** 将 VPS 重启状态映射为展示文案。 */
export function formatGateRestart(restart?: string | null): GateRestartDisplay {
  if (restart === "hot") return { tone: "ok", label: "热更新，不重启" };
  if (restart === "restart") return { tone: "warn", label: "需要重启内核" };
  return { tone: "neutral", label: "未知" };
}

export function hasUserSubDiff(user: SubImpactUser): boolean {
  return (
    user.groups_added.length > 0 ||
    user.groups_removed.length > 0 ||
    user.groups_changed.length > 0 ||
    user.nodes_added.length > 0 ||
    user.nodes_removed.length > 0
  );
}

export interface SubImpactSummary {
  isEmpty: boolean;
  emptyText: string;
  hasFailed: boolean;
  hasUnknown: boolean;
  hasAnyDiff: boolean;
  confirmVariant: "default" | "outline";
  failedWarning: string;
}

export function summarizeSubImpact(impact?: SubImpact | null): SubImpactSummary {
  const users = Array.isArray(impact?.users) ? impact!.users : [];
  const isEmpty = users.length === 0;
  let hasFailed = false;
  let hasUnknown = false;
  let hasAnyDiff = false;
  for (const u of users) {
    if (hasUserSubDiff(u)) hasAnyDiff = true;
    for (const f of u.formats ?? []) {
      if (f.check === "failed") hasFailed = true;
      else if (f.check !== "passed" && f.check !== "skipped") hasUnknown = true;
    }
  }
  return {
    isEmpty,
    emptyText: EMPTY_IMPACT_TEXT,
    hasFailed,
    hasUnknown,
    hasAnyDiff,
    confirmVariant: hasFailed ? "outline" : "default",
    failedWarning: hasFailed ? FAILED_IMPACT_WARNING : "",
  };
}

/** 预演失败或格式检查失败时，确认按钮降为 outline 描边按钮。 */
export function impactConfirmVariant(
  impact?: SubImpact | null,
  previewError?: string | null,
): "default" | "outline" {
  if (previewError) return "outline";
  return summarizeSubImpact(impact).confirmVariant;
}

export function isAirportLine(line: { ref: string }): boolean {
  return line.ref.startsWith("source:") || line.ref.startsWith("manual:");
}

export function isExternalProxyType(key?: string | null): boolean {
  return typeof key === "string" && key.trim().toLowerCase().startsWith("external:");
}

export function formatProxyTypeLabel(key: string, fallbackLabel?: string | null): string {
  if (isExternalProxyType(key)) {
    const proto = key.trim().slice("external:".length).trim();
    if (proto) return proto.toUpperCase();
  }
  const label = typeof fallbackLabel === "string" ? fallbackLabel.trim() : "";
  return label || key;
}

export interface PartitionedGroupLines<T> {
  directBuckets: { key: string; lines: T[] }[];
  chained: T[];
  airport: T[];
}

/** 将分组成员可选线路拆分为「自建节点」（按 VPS 分桶）、「链式」、「机场节点」（单独一桶）。 */
export function partitionGroupMemberLines<
  T extends { ref: string; chained?: boolean; gate_id?: number | null; entry_group?: string | null },
>(
  lines: readonly T[],
  bucketKeyFn: (line: { gate_id?: number | null; entry_group?: string | null }) => string,
): PartitionedGroupLines<T> {
  const bucketMap = new Map<string, T[]>();
  const chained: T[] = [];
  const airport: T[] = [];
  for (const line of lines) {
    if (isAirportLine(line)) {
      airport.push(line);
    } else if (line.chained) {
      chained.push(line);
    } else {
      const key = bucketKeyFn(line);
      const list = bucketMap.get(key);
      if (list) list.push(line);
      else bucketMap.set(key, [line]);
    }
  }
  const directBuckets = [...bucketMap.entries()].map(([key, bucketLines]) => ({
    key,
    lines: bucketLines,
  }));
  return { directBuckets, chained, airport };
}

const HEALTH_TEXT: Record<string, string> = { ok: "可用", down: "不可用", unknown: "未知" };

/** 格式化机场节点说明：缺失健康或速率时一律显示「未知」，不落到 0。 */
export function formatAirportLineMeta(line: {
  health?: string | null;
  why?: string | null;
  rate_bps?: number | null;
}): string {
  const health = line.health ? (HEALTH_TEXT[line.health] ?? "未知") : "未知";
  const rateText =
    typeof line.rate_bps === "number" && Number.isFinite(line.rate_bps) && line.rate_bps > 0
      ? "已测速"
      : "速率未知";
  const parts = ["机场节点", `健康${health}`, rateText];
  const why = typeof line.why === "string" ? line.why.trim() : "";
  if (why) parts.push(why);
  return parts.join(" · ");
}

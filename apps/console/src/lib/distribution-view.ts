// 分发与分流视图纯函数（零运行时依赖，供 node --test 直接导入校验）。

export type TicketDay = "ok" | "warn" | "none" | "unknown";

const TICKET_DAYS = 21;

function normalizeDayState(raw: unknown): TicketDay {
  return raw === "ok" || raw === "warn" || raw === "none" ? raw : "unknown";
}

function countToDayState(raw: unknown): TicketDay {
  if (typeof raw !== "number" || !Number.isFinite(raw) || raw < 0) return "unknown";
  return raw === 0 ? "none" : "ok";
}

// toTicketDays 将 link-stats 的 21 天拉取统计映射为 Ticket.days；缺失返回 null（整排渲染为「未知」）。
// 后端按从旧到新返回 21 天；若长度不足 21，前置补 unknown 以保证最后一格对齐当天。
export function toTicketDays(
  stats?: { pull_days?: readonly (number | null)[] | null; pull_day_states?: readonly (string | null | undefined)[] | null } | null,
): TicketDay[] | null {
  if (!stats) return null;
  const states = Array.isArray(stats.pull_day_states) && stats.pull_day_states.length > 0 ? stats.pull_day_states : null;
  if (states) {
    const sliced = states.length > TICKET_DAYS ? states.slice(states.length - TICKET_DAYS) : states;
    const pad = TICKET_DAYS - sliced.length;
    return Array.from({ length: TICKET_DAYS }, (_, i) => (i < pad ? "unknown" : normalizeDayState(sliced[i - pad])));
  }
  const counts = Array.isArray(stats.pull_days) && stats.pull_days.length > 0 ? stats.pull_days : null;
  if (counts) {
    const sliced = counts.length > TICKET_DAYS ? counts.slice(counts.length - TICKET_DAYS) : counts;
    const pad = TICKET_DAYS - sliced.length;
    return Array.from({ length: TICKET_DAYS }, (_, i) => (i < pad ? "unknown" : countToDayState(sliced[i - pad])));
  }
  return null;
}

export function sortServerRoutes<T extends { id: number; priority: number }>(items: readonly T[]): T[] {
  return [...items].sort((a, b) => a.priority - b.priority || a.id - b.id);
}

export interface LaneEntry {
  id: string;
  from: string;
  to: string;
}

// buildCustomRuleLanes 构建网站分流 LaneMap 数据：停用规则不画轨道，但启用规则保留含停用位在内的真实序号。
export function buildCustomRuleLanes(
  entries: readonly { id: string; value: string; target: string; effective_target?: string; enabled: boolean }[],
  targetText: (target: string) => string,
): LaneEntry[] {
  const usedFrom = new Set<string>();
  const lanes: LaneEntry[] = [];
  entries.forEach((entry, index) => {
    if (!entry.enabled) return;
    const baseFrom = `#${index + 1} ${entry.value || "未命名规则"}`;
    let from = baseFrom;
    if (usedFrom.has(from)) from = `${baseFrom} (${entry.id.slice(0, 4)})`;
    usedFrom.add(from);
    lanes.push({
      id: entry.id,
      from,
      to: targetText(entry.effective_target || entry.target),
    });
  });
  return lanes;
}

// buildServerRouteLanes 构建服务端分流 LaneMap 数据：按 priority ASC, id ASC 排序，仅启用规则绘出轨道。
export function buildServerRouteLanes<
  T extends { id: number; priority: number; domain: string; ip: string; enabled: boolean },
>(routes: readonly T[], exitLabel: (route: T) => string): LaneEntry[] {
  const sorted = sortServerRoutes(routes);
  const usedFrom = new Set<string>();
  const lanes: LaneEntry[] = [];
  for (const r of sorted) {
    if (!r.enabled) continue;
    const match = [r.domain, r.ip].filter((s) => Boolean(s && s.trim())).join(" · ") || `规则 #${r.id}`;
    const baseFrom = `#${1000 + r.priority} ${match}`;
    const from = usedFrom.has(baseFrom) ? `${baseFrom} (r${r.id})` : baseFrom;
    usedFrom.add(from);
    lanes.push({
      id: String(r.id),
      from,
      to: exitLabel(r) || "未知出口",
    });
  }
  return lanes;
}

export interface SubscriptionPipelineInputs {
  sources?: readonly unknown[] | null;
  manualNodes?: readonly unknown[] | null;
  settings?: {
    default_operators?: readonly unknown[] | null;
    flag_emoji?: boolean;
    prepend_manual?: boolean;
    prepend_sources?: boolean;
    prepend_group_name?: boolean;
    traffic_nodes?: boolean;
    disguise?: boolean;
  } | null;
  templates?: { builtin?: readonly unknown[] | null; custom?: readonly unknown[] | null } | null;
  profiles?: readonly unknown[] | null;
  checks?: readonly unknown[] | null;
}

// buildSubscriptionPipelineCounts 计算机场订阅 7 步流水线的真实计数；任一步数据未就绪返回 null（显示「未知」）。
export const SUBSCRIPTION_TARGETS = [
  ["clash", "Clash"],
  ["singbox", "sing-box"],
  ["surge", "Surge"],
  ["loon", "Loon"],
  ["quanx", "QuanX"],
  ["egern", "Egern"],
  ["shadowrocket", "Shadowrocket"],
  ["base64", "Base64"],
] as const;

const SUBSCRIPTION_TARGET_MAP = new Map<string, string>(SUBSCRIPTION_TARGETS);

export function subscriptionTargetLabel(target?: string | null): string {
  const key = (target ?? "").trim().toLowerCase();
  if (!key) return "订阅";
  return SUBSCRIPTION_TARGET_MAP.get(key) ?? target!.trim();
}

export function pullStatusMeta(status?: string | null): { label: string; tone: "ok" | "warn" | "bad" | "neutral" } {
  switch ((status ?? "").trim()) {
    case "ok":
      return { label: "拉取成功", tone: "ok" };
    case "failed":
      return { label: "生成失败", tone: "bad" };
    case "expired":
      return { label: "已到期", tone: "warn" };
    case "not_started":
      return { label: "尚未生效", tone: "warn" };
    case "disabled":
      return { label: "已停用", tone: "neutral" };
    default:
      return { label: "未知", tone: "neutral" };
  }
}

export function buildSubscriptionPipelineCounts(data: SubscriptionPipelineInputs) {
  const defaultsCount = data.settings
    ? [
        data.settings.flag_emoji,
        data.settings.prepend_manual,
        data.settings.prepend_sources,
        data.settings.prepend_group_name,
        data.settings.traffic_nodes,
        data.settings.disguise,
      ].filter(Boolean).length
    : null;
  const templatesCount =
    data.templates && Array.isArray(data.templates.builtin) && Array.isArray(data.templates.custom)
      ? data.templates.builtin.length + data.templates.custom.length
      : null;
  return {
    sources: Array.isArray(data.sources) ? data.sources.length : null,
    nodes: Array.isArray(data.manualNodes) ? data.manualNodes.length : null,
    operators: data.settings ? (Array.isArray(data.settings.default_operators) ? data.settings.default_operators.length : 0) : null,
    defaults: defaultsCount,
    templates: templatesCount,
    profiles: Array.isArray(data.profiles) ? data.profiles.length : null,
    checks: Array.isArray(data.checks) ? data.checks.length : null,
  };
}

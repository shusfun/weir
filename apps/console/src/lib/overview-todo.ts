// 概览页「N 件事要处理」业务待办纯聚合逻辑（D3，严守 ADR 0030 / 0046 分界）。
// 仅纳入业务待办：流量泄漏、即将到期资产、账户异常、节点业务状态（排除从 VPS 继承的 blocked_by_gate）、订阅源异常。
// 不混入任何运行基础设施故障（离线 VPS、证书异常、失败任务、更新失败等）。
import type { ObjectRef } from "./objects-core.ts";

export type OverviewTodoCategory = "leak" | "asset" | "node" | "user" | "source";

export interface OverviewWorkItem {
  key: string;
  category: OverviewTodoCategory;
  kindLabel: string;
  object?: ObjectRef & { name: string };
  title?: string;
  href?: string;
  label: string;
  reason: string;
  rank: number;
}

export interface OverviewTodoSummary {
  actionable: number;
  unobserved: number;
  incomplete: number;
  empty: boolean;
  allClear: boolean;
  headline: string;
  detail: string;
  checkedAtMs: number;
}

export interface OverviewTodoInput {
  leakCount: number;
  items: readonly OverviewWorkItem[];
  incompleteQueries: number;
  emptyInventory: boolean;
  checkedAtMs: number;
}

export function summarizeOverviewTodos(input: OverviewTodoInput): OverviewTodoSummary {
  const actionable = input.leakCount + input.items.filter((item) => item.rank < 2).length;
  const unobserved = input.items.filter((item) => item.rank >= 2).length;
  const incomplete = Math.max(0, input.incompleteQueries);
  const allClear = actionable === 0 && unobserved === 0 && incomplete === 0 && !input.emptyInventory;

  const headline = actionable > 0
    ? `${actionable} 件事要处理`
    : incomplete > 0
      ? "待办尚未核对完整"
      : input.emptyInventory
        ? "还没有添加 VPS 或节点"
        : unobserved > 0
          ? "部分状态未知"
          : "都正常";

  const detail = [
    unobserved > 0 ? `${unobserved} 项还没有观测结论，不算正常` : "",
    incomplete > 0 ? `${incomplete} 个分类读取失败或仍在读取` : "",
  ]
    .filter(Boolean)
    .join(" · ");

  return {
    actionable,
    unobserved,
    incomplete,
    empty: input.emptyInventory,
    allClear,
    headline,
    detail,
    checkedAtMs: input.checkedAtMs,
  };
}

export interface ConsoleAttentionInput {
  /** 概览业务待办数（未加载时传 null） */
  businessActionable?: number | null;
  /** 概览未观测项数（rank >= 2；未加载时传 null） */
  businessUnobserved?: number | null;
  /** 运行观测待办条数（来自 buildObserveTodos；未加载时传 null） */
  observeActionable?: number | null;
  /** 通知中心未忽略条数（来自 /admin/notices，不含草稿；未加载时传 null） */
  noticeCount?: number | null;
  /** 待确认 AI 草稿数（来自 /admin/ai/drafts；未加载时传 null） */
  draftCount?: number | null;
  /** 是否存在尚未加载完成或读取不完整的分类 */
  incompleteQueries?: number;
  /** 是否存在读取失败的分类 */
  failedQueries?: number;
  /** 是否为空库存（尚无 VPS 与节点） */
  emptyInventory?: boolean;
  /** 运行观测健康告警类别数（如 VPS / 证书 / 热点） */
  healthAlerts?: number;
  /** 运行观测未覆盖/未知类别数 */
  healthUnknown?: number;
  /** 是否含严重/紧急项（rank === 0 或告警级别） */
  critical?: boolean;
}

export interface ConsoleAttentionSummary {
  /** 唯一对外展示的「待处理」数字：概览、运行观测、铃铛、顶栏全部读取同一值 */
  pending: number;
  overviewCount: number;
  observeCount: number;
  bellCount: number;
  topbarCount: number;
  /** 分域原始计数（用于详情解释，严格保持 ADR 0030 / 0046 / 0069 业务与运行分界） */
  business: number | null;
  observe: number | null;
  notices: number | null;
  drafts: number | null;
  bellDirect: number | null;
  unobserved: number;
  incomplete: number;
  failed: number;
  allClear: boolean;
  headline: string;
  detail: string;
  tone: "ok" | "warn" | "bad" | "unknown";
}

function nonNegOrNull(value: number | null | undefined): number | null {
  if (value == null || !Number.isFinite(value)) return null;
  return Math.max(0, Math.trunc(value));
}

// summarizeConsoleAttention：全站待处理状态的唯一计算来源。
// 各域明细（business / observe / notices + drafts）仍保持 ADR 0030 / 0046 / 0069 分界；
// 对外总计数取各已知域最大值作为保守统一下界，既避免跨源重复累加虚报，又杜绝任一域有待办时其它位置误报「都正常」。
export function summarizeConsoleAttention(input: ConsoleAttentionInput): ConsoleAttentionSummary {
  const business = nonNegOrNull(input.businessActionable);
  const observe = nonNegOrNull(input.observeActionable);
  const notices = nonNegOrNull(input.noticeCount);
  const drafts = nonNegOrNull(input.draftCount);
  const bellDirect = notices == null && drafts == null ? null : (notices ?? 0) + (drafts ?? 0);
  const unobserved = Math.max(0, Math.trunc(input.businessUnobserved ?? 0)) + Math.max(0, Math.trunc(input.healthUnknown ?? 0));
  const incomplete = Math.max(0, Math.trunc(input.incompleteQueries ?? 0));
  const failed = Math.max(0, Math.trunc(input.failedQueries ?? 0));
  const healthAlerts = Math.max(0, Math.trunc(input.healthAlerts ?? 0));

  const pending = Math.max(business ?? 0, observe ?? 0, bellDirect ?? 0);
  const allClear =
    pending === 0 &&
    unobserved === 0 &&
    incomplete === 0 &&
    failed === 0 &&
    healthAlerts === 0 &&
    !input.emptyInventory;

  const headline =
    pending > 0
      ? `${pending} 件事要处理`
      : healthAlerts > 0
        ? `${healthAlerts} 类运行告警`
        : failed > 0
          ? "部分状态读取失败"
          : incomplete > 0
            ? "待办尚未核对完整"
            : input.emptyInventory
              ? "还没有添加 VPS 或节点"
              : unobserved > 0
                ? "部分状态未知"
                : "都正常";

  const detail = [
    business != null && pending > 0 ? `业务 ${business} 项` : "",
    observe != null && pending > 0 ? `运行 ${observe} 项` : "",
    notices != null && pending > 0 && notices > 0 ? `通知 ${notices} 条` : "",
    drafts != null && pending > 0 && drafts > 0 ? `草稿 ${drafts} 份` : "",
    unobserved > 0 ? `${unobserved} 项还没有观测结论，不算正常` : "",
    failed > 0 ? `${failed} 个分类读取失败` : "",
    incomplete > 0 ? `${incomplete} 个分类仍在读取或未完整` : "",
  ]
    .filter(Boolean)
    .join(" · ");

  const tone: ConsoleAttentionSummary["tone"] =
    pending > 0
      ? input.critical
        ? "bad"
        : "warn"
      : healthAlerts > 0
        ? "warn"
        : failed > 0 || incomplete > 0 || unobserved > 0 || input.emptyInventory
          ? "unknown"
          : "ok";

  return {
    pending,
    overviewCount: pending,
    observeCount: pending,
    bellCount: pending,
    topbarCount: pending,
    business,
    observe,
    notices,
    drafts,
    bellDirect,
    unobserved,
    incomplete,
    failed,
    allClear,
    headline,
    detail,
    tone,
  };
}

// filterOverviewTodos 过滤待办列表：仅返回需要动手的项（rank < 2），按优先级排序。
export function filterOverviewTodos(
  items: readonly OverviewWorkItem[],
  category: "all" | OverviewTodoCategory,
): OverviewWorkItem[] {
  return items
    .filter((item) => item.rank < 2 && (category === "all" || item.category === category))
    .sort((a, b) => a.rank - b.rank);
}

// shouldIncludeUserTodo：仅启用且非 ok / 非 idle（待分配额度为中性态）的用户进入待办。
export function shouldIncludeUserTodo(u: {
  enabled?: boolean;
  object_state?: { status: string };
}): boolean {
  if (!u.enabled || !u.object_state) return false;
  return u.object_state.status !== "ok" && u.object_state.status !== "idle";
}

// shouldIncludeNodeTodo：仅启用且非 blocked_by_gate（VPS 离线归运行观测，守 ADR 0030）且非 ok 的节点进入待办。
export function shouldIncludeNodeTodo(n: {
  enabled?: boolean;
  object_state?: { status: string; blocked_by_gate?: boolean };
  test?: { external?: string; udp?: { status?: string } };
}): boolean {
  const state = n.object_state;
  if (!n.enabled || state?.blocked_by_gate || state?.status === "ok") return false;
  if (state?.status === "partial" && n.test?.external === "passed" && n.test.udp?.status === "not_applicable") {
    return false;
  }
  return true;
}

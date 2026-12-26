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
  const allClear = actionable === 0 && incomplete === 0 && !input.emptyInventory;

  const headline = actionable > 0
    ? `${actionable} 件事要处理`
    : incomplete > 0
      ? "待办尚未核对完整"
      : input.emptyInventory
        ? "还没有添加 VPS 或节点"
        : "都正常";

  const detail = [
    unobserved > 0 ? `${unobserved} 项还没有观测结论，不算待办` : "",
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

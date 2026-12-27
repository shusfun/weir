// 运行观测、草稿确认、审计导出与 TraceSheet 的纯逻辑（C4a）。
// 保持零 React / 外部依赖，方便 node --test 直接导入验证边界条件。
import { isCertExpiring } from "../../lib/lines-view.ts";
import { objectHref, type ObjectRef } from "../../lib/objects-core.ts";

export interface ObserveTodoItem {
  key: string;
  category: "gate" | "node" | "exit" | "task" | "draft" | "event" | "cert";
  kindLabel: string;
  title: string;
  reason: string;
  href: string | null;
  object?: ObjectRef & { name: string };
  rank: number; // 0 = 故障/严重，1 = 警告/待处理
}

export interface ObserveGateInput {
  id: number;
  name?: string;
  status?: string;
  online?: boolean;
  state?: string;
  last_seen_at?: string;
  last_error?: string;
}

export interface ObserveNodeInput {
  id: number;
  name?: string;
  gate_id?: number;
  enabled?: boolean;
  object_state?: { status?: string; blocked_by_gate?: boolean; reason?: string };
  test?: { status?: string; why?: string };
  reach?: { status?: string; why?: string };
}

export interface ObserveExitInput {
  id: number;
  label?: string;
  tag?: string;
  enabled?: boolean;
  applications?: { gate_id: number; name?: string; status: string; reason?: string }[];
  uses?: { gate_id: number; name?: string; status: string; reason?: string }[];
}

export interface ObserveTaskInput {
  task: { id: string; kind: string; trace_id?: string };
  status: string;
  gate_id?: number;
  error?: { code?: string; origin?: string };
}

export interface ObserveDraftInput {
  id: string;
  explain?: string;
  steps?: { title?: string }[] | null;
}

export interface ObserveDefenseEventInput {
  status?: string;
}

export interface ObserveCertInput {
  id: number;
  name?: string;
  domain?: string;
  not_after?: string;
  degraded?: boolean;
  source?: string;
  expiring?: boolean;
  short_lived?: boolean;
}

function validTimestampMs(value?: string): number {
  if (!value || value.startsWith("0001-")) return NaN;
  return Date.parse(value);
}

export function isTaskProblemStatus(status?: string): boolean {
  return status === "failed" || status === "timed_out" || status === "timeout" || status === "expired";
}

// buildObserveTodos：严守 ADR 0030 / 0046 分界，仅归集运行基础设施待办。
// 业务待办（账户、订阅源、流量泄漏、资产到期）归概览页，绝不在此混入。
export function buildObserveTodos(input: {
  gates?: readonly ObserveGateInput[] | null;
  nodes?: readonly ObserveNodeInput[] | null;
  exits?: readonly ObserveExitInput[] | null;
  tasks?: readonly ObserveTaskInput[] | null;
  drafts?: readonly ObserveDraftInput[] | null;
  defenseEvents?: readonly ObserveDefenseEventInput[] | null;
  certs?: readonly ObserveCertInput[] | null;
  showLaya?: boolean;
  nowMs?: number;
}): ObserveTodoItem[] {
  const now = input.nowMs ?? Date.now();
  const items: ObserveTodoItem[] = [];

  for (const g of input.gates ?? []) {
    if (g.status && g.status !== "active") continue;
    const name = g.name?.trim() || `VPS #${g.id}`;
    const ref: ObjectRef & { name: string } = { type: "gate", id: g.id, name };
    if (g.state === "failed") {
      items.push({
        key: `gate:${g.id}`,
        category: "gate",
        kindLabel: "配置失败 VPS",
        title: name,
        reason: g.last_error?.trim() || "配置应用失败",
        href: objectHref(ref, { admin: true }),
        object: ref,
        rank: 0,
      });
    } else if (Number.isFinite(validTimestampMs(g.last_seen_at)) && g.online === false) {
      items.push({
        key: `gate:${g.id}`,
        category: "gate",
        kindLabel: "离线 VPS",
        title: name,
        reason: "控制通道离线",
        href: objectHref(ref, { admin: true }),
        object: ref,
        rank: 0,
      });
    }
  }

  for (const n of input.nodes ?? []) {
    if (!n.enabled || n.object_state?.blocked_by_gate) continue;
    const testFailed = n.test?.status === "failed";
    const reachFailed = n.reach?.status === "failed";
    if (!testFailed && !reachFailed) continue;
    const name = n.name?.trim() || `节点 #${n.id}`;
    const ref: ObjectRef & { name: string } = { type: "node", id: n.id, name };
    items.push({
      key: `node:${n.id}`,
      category: "node",
      kindLabel: "实测失败节点",
      title: name,
      reason: n.test?.why?.trim() || n.reach?.why?.trim() || n.object_state?.reason?.trim() || "最近一次实测未通过",
      href: objectHref(ref, { admin: true }),
      object: ref,
      rank: 0,
    });
  }

  for (const e of input.exits ?? []) {
    if (e.enabled === false) continue;
    const failedApp = (e.applications ?? []).find((a) => a.status === "failed") ?? (e.uses ?? []).find((u) => u.status === "failed");
    if (!failedApp) continue;
    const name = e.label?.trim() || e.tag?.trim() || `出口 #${e.id}`;
    const ref: ObjectRef & { name: string } = { type: "exit", id: e.id, name };
    items.push({
      key: `exit:${e.id}`,
      category: "exit",
      kindLabel: "下发失败出口",
      title: name,
      reason: failedApp.reason?.trim() || (failedApp.name ? `${failedApp.name} 下发失败` : "下发失败"),
      href: objectHref(ref, { admin: true }),
      object: ref,
      rank: 0,
    });
  }

  const failedTasks = (input.tasks ?? []).filter((t) => isTaskProblemStatus(t.status) || Boolean(t.error));
  if (failedTasks.length > 0) {
    items.push({
      key: "tasks:failed",
      category: "task",
      kindLabel: "失败任务",
      title: `${failedTasks.length} 个后台任务异常`,
      reason: "点击定位到系统与任务列表核对时间线",
      href: "/ops/observe?tab=system#observe-tasks",
      rank: 0,
    });
  }

  const draftList = input.drafts ?? [];
  if (draftList.length > 0) {
    items.push({
      key: "drafts:pending",
      category: "draft",
      kindLabel: "待确认草稿",
      title: `${draftList.length} 份 AI 草稿待确认`,
      reason: draftList[0].steps?.[0]?.title?.trim() || draftList[0].explain?.trim() || "需管理员核对后执行",
      href: input.showLaya ? "/ops/observe?tab=laya#drafts-section" : null,
      rank: 1,
    });
  }

  const newEvents = (input.defenseEvents ?? []).filter((e) => e.status === "new");
  if (newEvents.length > 0) {
    items.push({
      key: "events:new",
      category: "event",
      kindLabel: "安全事件",
      title: `${newEvents.length} 条待处理安全事件`,
      reason: "前往安全与防御分区查看处置建议",
      href: "/ops/observe?tab=security",
      rank: 0,
    });
  }

  const problemCerts = (input.certs ?? []).filter((c) => {
    const expiry = validTimestampMs(c.not_after);
    if (!Number.isFinite(expiry)) return false;
    return isCertExpiring(c, now) || Boolean(c.degraded);
  });
  if (problemCerts.length > 0) {
    const expiredCount = problemCerts.filter((c) => validTimestampMs(c.not_after) <= now).length;
    items.push({
      key: "certs:risk",
      category: "cert",
      kindLabel: "证书异常",
      title: `${problemCerts.length} 张证书需关注`,
      reason: expiredCount > 0 ? `含 ${expiredCount} 张已过期` : "即将到期或状态降级",
      href: "/system?tab=domain&setting=certs-manage",
      rank: expiredCount > 0 ? 0 : 1,
    });
  }

  return items.sort((a, b) => a.rank - b.rank);
}

export function summarizeObserveTodos(input: {
  items: readonly ObserveTodoItem[];
  incompleteQueries: number;
  failedQueries: number;
  checkedAtMs: number;
}): {
  actionable: number;
  allClear: boolean;
  headline: string;
  tone: "ok" | "warn" | "bad" | "unknown";
  incomplete: number;
  failed: number;
} {
  const actionable = input.items.length;
  const incomplete = Math.max(0, input.incompleteQueries);
  const failed = Math.max(0, input.failedQueries);
  const hasCritical = input.items.some((i) => i.rank === 0);
  const allClear = actionable === 0 && incomplete === 0 && failed === 0;
  const headline =
    actionable > 0
      ? `${actionable} 件事要处理`
      : failed > 0
        ? "部分运行状态读取失败"
        : incomplete > 0
          ? "正在核对运行状态"
          : "都正常";
  const tone =
    actionable > 0
      ? hasCritical
        ? "bad"
        : "warn"
      : failed > 0 || incomplete > 0
        ? "unknown"
        : "ok";
  return { actionable, allClear, headline, tone, incomplete, failed };
}

// V19：各任务类型在 internal/gate 中的真实阶段清单，用于与 timeline.records[].stage 对比缺环节。
export const knownTaskStagesByKind: Record<string, readonly string[]> = {
  "core.install": ["kernel.install", "kernel.download", "kernel.verify", "execute"],
  "core.restart": ["kernel.apply", "config.apply", "execute"],
  "laya.classify": ["laya.configuration.check", "laya.model.prepare", "laya.model.inference", "execute"],
  "laya.install": ["laya.host.prepare", "laya.container.install", "execute"],
  "laya.remove": ["laya.container.remove", "execute"],
};

export function computeMissingStages(
  kind: string | undefined,
  records: readonly { stage?: string }[] | null | undefined,
): {
  expected: string[];
  present: string[];
  missing: string[];
  knownKind: boolean;
  complete: boolean;
} {
  const recorded = Array.from(
    new Set((records ?? []).map((r) => (r.stage ?? "").trim()).filter(Boolean)),
  );
  const preset = kind ? knownTaskStagesByKind[kind] : undefined;
  if (!preset) {
    const expected = ["execute"];
    const missing = expected.filter((s) => !recorded.includes(s));
    return {
      expected,
      present: recorded,
      missing,
      knownKind: false,
      complete: missing.length === 0,
    };
  }
  const expected = [...preset];
  const missing = expected.filter((stage) => {
    if (recorded.includes(stage)) return false;
    if (stage.startsWith("laya.container.")) {
      return !recorded.some((r) => r.startsWith("laya.container."));
    }
    return true;
  });
  return {
    expected,
    present: recorded,
    missing,
    knownKind: true,
    complete: missing.length === 0,
  };
}

// V10：草稿影响摘要 3 张小卡与「查看对话」显示判断。
export interface DraftImpactData {
  restarts_kernel?: boolean | null;
  scope?: string | null;
  rollback?: string | null;
}

export interface DraftImpactCard {
  key: "restarts" | "scope" | "rollback";
  label: string;
  value: string;
  tone: "neutral" | "warn" | "ok";
}

export function resolveDraftImpactCards(impact?: DraftImpactData | null): DraftImpactCard[] {
  const restarts =
    impact?.restarts_kernel === true
      ? { value: "会重启内核", tone: "warn" as const }
      : impact?.restarts_kernel === false
        ? { value: "不会重启内核", tone: "ok" as const }
        : { value: "未知", tone: "neutral" as const };
  const scopeText = impact?.scope?.trim() || "未知";
  const rollbackText = impact?.rollback?.trim() || "未知";
  return [
    { key: "restarts", label: "会不会重启内核", value: restarts.value, tone: restarts.tone },
    { key: "scope", label: "影响范围", value: scopeText, tone: scopeText === "未知" ? "neutral" : "ok" },
    { key: "rollback", label: "怎么回退", value: rollbackText, tone: "neutral" },
  ];
}

export function canViewDraftConversation(draft?: { origin?: string; drawer?: string | null } | null): boolean {
  return draft?.origin === "admin_chat" && Boolean(draft?.drawer?.trim());
}

// V12：审计导出查询参数与截断响应头解析。
export function buildAuditExportQuery(filters: {
  kind?: string;
  result?: string;
  q?: string;
  scope?: string;
}): string {
  const params = new URLSearchParams();
  if (filters.kind) params.set("kind", filters.kind);
  if (filters.result && filters.result !== "all") params.set("result", filters.result);
  const q = filters.q?.trim();
  if (q) params.set("q", q);
  if (filters.scope) params.set("scope", filters.scope);
  return params.toString();
}

export function parseAuditExportHeaders(headers: { get(name: string): string | null }): {
  truncated: boolean;
  total: number | null;
  limit: number | null;
} {
  const rawTrunc = (headers.get("X-Export-Truncated") ?? "").trim().toLowerCase();
  const truncated = rawTrunc === "true" || rawTrunc === "1";
  const parseNum = (raw: string | null) => {
    if (!raw || !/^\d+$/.test(raw.trim())) return null;
    const n = Number(raw.trim());
    return Number.isSafeInteger(n) && n >= 0 ? n : null;
  };
  return {
    truncated,
    total: parseNum(headers.get("X-Export-Total")),
    limit: parseNum(headers.get("X-Export-Limit")),
  };
}

export function shortTraceId(traceId?: string | null): string {
  const trimmed = traceId?.trim() ?? "";
  if (!trimmed) return "";
  if (trimmed.length <= 12) return trimmed;
  return `${trimmed.slice(0, 4)}…${trimmed.slice(-4)}`;
}

// 草稿队列会话级「稍后」状态：收起整个队列后，本次会话不再自动弹旧草稿，仅新到达的交互草稿自动提示一次。
export function parseSnoozedDraftIds(raw: string | null | undefined): string[] {
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const item of parsed) {
      if (typeof item !== "string") continue;
      const id = item.trim();
      if (!id || seen.has(id)) continue;
      seen.add(id);
      out.push(id);
    }
    return out;
  } catch {
    return [];
  }
}

export function mergeSnoozedDraftIds(current: readonly string[], addIds: readonly string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const id of [...current, ...addIds]) {
    if (typeof id !== "string") continue;
    const trimmed = id.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

export function pruneSnoozedDraftIds(snoozed: readonly string[], activeIds: readonly string[]): string[] {
  const active = new Set(activeIds);
  return snoozed.filter((id) => active.has(id));
}

export function pickAutoOpenDraft<T extends { id: string; origin?: string }>(
  drafts: readonly T[],
  snoozedIds: readonly string[],
  isInteractive: (draft: T) => boolean,
): T | null {
  const snoozed = new Set(snoozedIds);
  return drafts.find((d) => isInteractive(d) && !snoozed.has(d.id)) ?? null;
}

// 客户端分组与自动测速池的统计与排序纯逻辑：分子严格对齐后端 available===true，排序保持正常 → 未知 → 不可用。
export type ProxyMemberStatus = "ok" | "unknown" | "down";
export type ProxyMemberBadgeTone = "neutral" | "warn" | "bad";

export function proxyMemberStatusTone(status: ProxyMemberStatus): ProxyMemberBadgeTone {
  if (status === "down") return "bad";
  if (status === "unknown") return "warn";
  return "neutral";
}

export function proxyMemberStatusTextClass(status: ProxyMemberStatus): string {
  if (status === "down") return "text-[var(--weir-bad-ink)]";
  if (status === "unknown") return "text-[var(--weir-warn-ink)]";
  return "text-[var(--weir-ink-3)]";
}

export function resolveAutoMemberBadgeTone(
  status: ProxyMemberStatus,
  eligTone: "none" | "warn" | "bad",
): ProxyMemberBadgeTone {
  if (status === "down" || eligTone === "bad") return "bad";
  if (status === "unknown" || eligTone === "warn") return "warn";
  return "neutral";
}

export interface ProxyMemberEntry {
  ref: string;
  name: string;
  available?: boolean | null;
  health?: string | null;
}

export interface ClassifiedProxyMember<T extends ProxyMemberEntry> {
  item: T;
  status: ProxyMemberStatus;
  suffix: string;
}

export interface ProxyGroupSummary<T extends ProxyMemberEntry> {
  available: number;
  ok: number;
  unknown: number;
  down: number;
  total: number;
  okItems: ClassifiedProxyMember<T>[];
  unknownItems: ClassifiedProxyMember<T>[];
  downItems: ClassifiedProxyMember<T>[];
  ordered: ClassifiedProxyMember<T>[];
}

export function classifyProxyMemberHealth(input: {
  available?: boolean | null;
  health?: string | null;
}): ProxyMemberStatus {
  if (input.available === false) return "down";
  if (input.available === true) {
    return input.health === "ok" ? "ok" : "unknown";
  }
  // 仅在后端未下发 available 时才按 health 兜底，不重算后端可用口径。
  if (input.health === "down") return "down";
  return "unknown";
}

export function formatProxyMemberStatusSuffix(status: ProxyMemberStatus): string {
  if (status === "down") return "（不可用）";
  if (status === "unknown") return "（未知）";
  return "";
}

export function summarizeProxyGroupMembers<T extends ProxyMemberEntry>(
  items: readonly T[],
): ProxyGroupSummary<T> {
  const okItems: ClassifiedProxyMember<T>[] = [];
  const unknownItems: ClassifiedProxyMember<T>[] = [];
  const downItems: ClassifiedProxyMember<T>[] = [];
  let available = 0;
  for (const item of items) {
    if (item.available === true) available += 1;
    const status = classifyProxyMemberHealth(item);
    const entry: ClassifiedProxyMember<T> = {
      item,
      status,
      suffix: formatProxyMemberStatusSuffix(status),
    };
    if (status === "ok") okItems.push(entry);
    else if (status === "unknown") unknownItems.push(entry);
    else downItems.push(entry);
  }
  return {
    available,
    ok: okItems.length,
    unknown: unknownItems.length,
    down: downItems.length,
    total: items.length,
    okItems,
    unknownItems,
    downItems,
    ordered: [...okItems, ...unknownItems, ...downItems],
  };
}

export function formatGroupAvailability(available: number, total: number, unknown = 0): string {
  const base = `可用 ${available}/${total}`;
  return unknown > 0 ? `${base} · ${unknown} 未知` : base;
}

export interface GroupSummaryLine {
  key: ProxyMemberStatus;
  text: string;
  className: string;
}

export function buildGroupSummaryLines<T extends ProxyMemberEntry>(
  summary: ProxyGroupSummary<T>,
): GroupSummaryLine[] {
  const lines: GroupSummaryLine[] = [];
  if (summary.okItems.length > 0) {
    lines.push({
      key: "ok",
      text: `成员：${summary.okItems.map((e) => e.item.name).join("、")}`,
      className: proxyMemberStatusTextClass("ok"),
    });
  }
  if (summary.unknownItems.length > 0) {
    lines.push({
      key: "unknown",
      text: summary.unknownItems.map((e) => `${e.item.name}${e.suffix}`).join("、"),
      className: proxyMemberStatusTextClass("unknown"),
    });
  }
  if (summary.downItems.length > 0) {
    lines.push({
      key: "down",
      text: summary.downItems.map((e) => `${e.item.name}${e.suffix}`).join("、"),
      className: proxyMemberStatusTextClass("down"),
    });
  }
  return lines;
}

export function formatAutoMemberBadgeLabel(
  name: string,
  suffix: string,
  elig: { removed: boolean; warnings: readonly string[] },
): string {
  const eligSuffix = elig.removed ? " · 已移出" : elig.warnings.length > 0 ? " · 排在后面" : "";
  return `${name}${suffix}${eligSuffix}`;
}

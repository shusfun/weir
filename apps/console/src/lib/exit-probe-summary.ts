import type { LampTone } from "@weir/ui";
import type { ExitItem, ExitProbe, ExitUse, Gate } from "./core.ts";
import { pickExitProbe } from "./exit-probe-pick.ts";
import { gateBlockStatus, getGateBlockLampClass } from "./gate-block.ts";

function isCorruptExitProbe(probe?: ExitProbe): boolean {
  return Boolean(probe && probe.corrupt === true);
}

export type ExitProbeOutcome = "ok" | "bad" | "unknown";
export type ExitProbeTone = "ok" | "bad" | "neutral";

export interface ExitProbeStatusMeta {
  outcome: ExitProbeOutcome;
  label: "通过" | "失败" | "未知";
  tone: ExitProbeTone;
}

export interface ExitProbeSummaryItem {
  key: string;
  sourceLabel: string;
  outcome: ExitProbeOutcome;
  tone: ExitProbeTone;
  badgeLabel: "通过" | "失败" | "未知";
  text: string;
  reason?: string;
  probe?: ExitProbe;
}

export interface ExitOptionSummary {
  status: ExitProbeStatusMeta;
  sourceLabel: string;
  detail: string;
  detailParts: string[];
}

type ExitProbeCarrierInput = Pick<ExitItem, "probe" | "probes" | "uses">;
type GateNameRef = Pick<Gate, "id" | "name">;

export function exitUseKey(use: Pick<ExitUse, "id" | "gate_id" | "name">, index: number): string {
  return String(use.id ?? use.gate_id ?? `use-${index}`);
}

export function probeStatusMeta(probe?: ExitProbe): ExitProbeStatusMeta {
  if (!probe || isCorruptExitProbe(probe)) return { outcome: "unknown", label: "未知", tone: "neutral" };
  if (probe.ok) return { outcome: "ok", label: "通过", tone: "ok" };
  return { outcome: "bad", label: "失败", tone: "bad" };
}

export function probeSourceLabel(probe?: ExitProbe): string {
  if (!probe) return "";
  const gateName = probe.probe_source_gate_name?.trim();
  if (gateName) return gateName;
  if (probe.location === "center") return "控制中心";
  return "来源未知";
}

function resolveGateLabel(
  gateId: number | undefined,
  fallbackName: string | undefined,
  gates: readonly GateNameRef[],
): string {
  const explicit = fallbackName?.trim();
  if (explicit) return explicit;
  if (gateId != null) {
    const matched = gates.find((g) => g.id === gateId)?.name?.trim();
    if (matched) return matched;
    return `VPS #${gateId}`;
  }
  return "未知 VPS";
}

interface ResolvedScopedProbe {
  probe?: ExitProbe;
  corrupt?: boolean;
  unknownReason?: string;
}

function resolveScopedProbe(scoped: ExitProbe[], gateId?: number): ResolvedScopedProbe {
  if (scoped.length === 0) return {};
  const corrupt = scoped.find((p) => isCorruptExitProbe(p));
  if (corrupt) {
    return {
      corrupt: true,
      unknownReason: corrupt.error?.trim() || "实测记录损坏",
    };
  }
  const valid = pickExitProbe({ probes: scoped }, gateId);
  if (valid) return { probe: valid };
  return {};
}

function probeForGate(
  exit: ExitProbeCarrierInput,
  gateId: number | undefined,
  useProbe?: ExitProbe,
): ResolvedScopedProbe {
  const scoped: ExitProbe[] = [];
  if (gateId != null && gateId > 0) {
    for (const p of exit.probes ?? []) {
      if (p.location === "gate" && p.gate_id === gateId) scoped.push(p);
    }
    if (exit.probe?.location === "gate" && exit.probe.gate_id === gateId) {
      scoped.push(exit.probe);
    }
  }
  if (useProbe) {
    const matchesGate =
      gateId == null ||
      (useProbe.location !== "center" && (useProbe.gate_id == null || useProbe.gate_id === gateId));
    if (matchesGate) scoped.push(useProbe);
  }
  return resolveScopedProbe(scoped, gateId);
}

function probeForCenter(exit: ExitProbeCarrierInput): ResolvedScopedProbe {
  const scoped: ExitProbe[] = [];
  for (const p of exit.probes ?? []) {
    if (p.location === "center") scoped.push(p);
  }
  if (exit.probe?.location === "center") scoped.push(exit.probe);
  for (const u of exit.uses ?? []) {
    if (u?.probe?.location === "center") scoped.push(u.probe);
  }
  return resolveScopedProbe(scoped);
}

function formatProbeBrief(
  sourceLabel: string,
  probe: ExitProbe | undefined,
  formatAt?: (at: string) => string,
  corrupt?: boolean,
): string {
  if (corrupt || isCorruptExitProbe(probe)) return `${sourceLabel} 未知（记录损坏）`;
  if (!probe) return `${sourceLabel} 未知`;
  const when = probe.at && formatAt ? formatAt(probe.at) : "";
  if (probe.ok) {
    return [
      `${sourceLabel} 实测通过`,
      probe.latency_ms ? `${probe.latency_ms} ms` : "",
      when,
    ].filter(Boolean).join(" · ");
  }
  const rawErr = probe.error?.trim() || "连接失败";
  const brief = rawErr.length > 48 ? `${rawErr.slice(0, 47)}…` : rawErr;
  return [`${sourceLabel} 实测失败`, when, brief].filter(Boolean).join(" · ");
}

export function buildExitProbeSummaryItems(
  exit: ExitProbeCarrierInput,
  gates: readonly GateNameRef[] = [],
  formatAt?: (at: string) => string,
): ExitProbeSummaryItem[] {
  const items: ExitProbeSummaryItem[] = [];
  const seenGateIds = new Set<number>();

  (exit.uses ?? []).forEach((use, idx) => {
    const gateId = use.gate_id ?? use.id;
    if (typeof gateId === "number" && gateId > 0) seenGateIds.add(gateId);
    const sourceLabel = resolveGateLabel(gateId, use.name ?? use.probe?.probe_source_gate_name, gates);
    const resolved = probeForGate(exit, gateId, use.probe);
    const status = probeStatusMeta(resolved.probe);
    items.push({
      key: `gate:${exitUseKey(use, idx)}`,
      sourceLabel,
      outcome: status.outcome,
      tone: status.tone,
      badgeLabel: status.label,
      text: formatProbeBrief(sourceLabel, resolved.probe, formatAt, resolved.corrupt),
      ...(resolved.unknownReason ? { reason: resolved.unknownReason } : {}),
      probe: resolved.probe,
    });
  });

  const extraGateIds: number[] = [];
  const allGateProbes: ExitProbe[] = [
    ...(exit.probes ?? []),
    ...(exit.probe ? [exit.probe] : []),
  ];
  for (const p of allGateProbes) {
    if (p.location !== "gate" || typeof p.gate_id !== "number" || p.gate_id <= 0) continue;
    if (seenGateIds.has(p.gate_id) || extraGateIds.includes(p.gate_id)) continue;
    extraGateIds.push(p.gate_id);
  }
  for (const gateId of extraGateIds) {
    const sample = allGateProbes.find((p) => p.location === "gate" && p.gate_id === gateId);
    const sourceLabel = resolveGateLabel(gateId, sample?.probe_source_gate_name, gates);
    const resolved = probeForGate(exit, gateId);
    const status = probeStatusMeta(resolved.probe);
    items.push({
      key: `gate:${gateId}`,
      sourceLabel,
      outcome: status.outcome,
      tone: status.tone,
      badgeLabel: status.label,
      text: formatProbeBrief(sourceLabel, resolved.probe, formatAt, resolved.corrupt),
      ...(resolved.unknownReason ? { reason: resolved.unknownReason } : {}),
      probe: resolved.probe,
    });
  }

  const centerResolved = probeForCenter(exit);
  if (centerResolved.probe || centerResolved.corrupt) {
    const status = probeStatusMeta(centerResolved.probe);
    items.push({
      key: "center",
      sourceLabel: "控制中心",
      outcome: status.outcome,
      tone: status.tone,
      badgeLabel: status.label,
      text: formatProbeBrief("控制中心", centerResolved.probe, formatAt, centerResolved.corrupt),
      ...(centerResolved.unknownReason ? { reason: centerResolved.unknownReason } : {}),
      probe: centerResolved.probe,
    });
  }

  return items;
}

export type ExitBadgeTone = "ok" | "warn" | "bad" | "info" | "neutral";

export interface ExitStateBadgeMeta {
  label: string;
  tone: ExitBadgeTone;
}

function normalizeExitBadgeTone(statusTone: string): ExitBadgeTone {
  if (statusTone === "ok" || statusTone === "warn" || statusTone === "bad" || statusTone === "info") {
    return statusTone;
  }
  return "neutral";
}

export function exitStateBadgeMeta(
  exit: ExitProbeCarrierInput,
  statusLabel: string,
  statusTone = "unknown",
): ExitStateBadgeMeta {
  const baseTone = normalizeExitBadgeTone(statusTone);
  if (statusLabel !== "未知") return { label: statusLabel, tone: baseTone };
  const items = buildExitProbeSummaryItems(exit);
  const hasVpsProbe = items.some((i) => i.key !== "center" && i.outcome !== "unknown");
  const centerItem = items.find((i) => i.key === "center");
  if (!hasVpsProbe && centerItem) {
    if (centerItem.outcome === "bad") return { label: "中心实测未通过", tone: "bad" };
    if (centerItem.outcome === "ok") return { label: "VPS 实测未知", tone: baseTone };
  }
  return { label: statusLabel, tone: baseTone };
}

export function exitStateBadgeLabel(
  exit: ExitProbeCarrierInput,
  statusLabel: string,
): string {
  return exitStateBadgeMeta(exit, statusLabel).label;
}

export interface ExitGateLampMeta {
  tone: Exclude<LampTone, "active">;
  label: string;
  className?: string;
}

/** 落地页引用 VPS 状态点：有 VPS 对象时只认后端 object_state.gate_block，无 VPS 对象才回退 online 布尔。 */
export function exitGateLampMeta(
  online: boolean | undefined,
  gate?: Pick<Gate, "object_state">,
): ExitGateLampMeta {
  if (gate) {
    const block = gate.object_state?.gate_block;
    if (block) {
      const [label, tone] = gateBlockStatus(block, gate.object_state?.reason);
      const className = getGateBlockLampClass(block);
      return className ? { tone, label, className } : { tone, label };
    }
    return { tone: "ok", label: "VPS 在线" };
  }
  if (online === true) return { tone: "ok", label: "VPS 在线" };
  if (online === false) {
    const [label, tone] = gateBlockStatus("offline");
    const className = getGateBlockLampClass("offline");
    return className ? { tone, label, className } : { tone, label };
  }
  return { tone: "unknown", label: "VPS 未知" };
}

export function buildExitOptionSummary(
  exit?: Partial<ExitItem>,
  gateId?: number | null,
): ExitOptionSummary {
  const probe = exit ? pickExitProbe(exit, gateId) : undefined;
  const status = probeStatusMeta(probe);
  const sourceLabel = probe ? probeSourceLabel(probe) : "";
  const region = exit?.summary?.region || "地区未知";
  const parts = [
    region,
    probe?.ok && probe.mode === "proxy" && probe.exit_ip ? probe.exit_ip : "",
    probe?.at ? `实测 ${new Date(probe.at).toLocaleString()}` : "尚无有效实测",
    sourceLabel ? `来源 ${sourceLabel}` : "",
  ].filter(Boolean);
  return {
    status,
    sourceLabel,
    detail: parts.join(" · "),
    detailParts: parts,
  };
}

import type { ExitProbe } from "./core.ts";

export interface ExitProbeCarrier {
  probes?: ExitProbe[];
  uses?: { gate_id?: number; probe?: ExitProbe }[];
  probe?: ExitProbe;
}

function validProbeAtMs(value?: string): number {
  if (!value || typeof value !== "string") return NaN;
  const trimmed = value.trim();
  if (!trimmed || trimmed.startsWith("0001-")) return NaN;
  const ms = Date.parse(trimmed);
  if (!Number.isFinite(ms) || ms <= 0) return NaN;
  return ms;
}

function newestProbe(list: readonly ExitProbe[]): ExitProbe | undefined {
  let best: ExitProbe | undefined;
  let bestMs = -Infinity;
  for (const p of list) {
    const ms = validProbeAtMs(p?.at);
    if (!Number.isFinite(ms)) continue;
    if (ms > bestMs) {
      bestMs = ms;
      best = p;
    }
  }
  return best;
}

// pickExitProbe 是落地实测选择的唯一入口：
// 优先返回 location==="gate" 且 gate_id===gateId 的有效实测；否则返回全部有效实测中 at 最新的一条。
// 有效 = at 可解析且非零时间；不过滤 ok（失败也是需要展示的实测结果）。
export function pickExitProbe(exit: ExitProbeCarrier, gateId?: number | null): ExitProbe | undefined {
  if (!exit) return undefined;
  const all: ExitProbe[] = [
    ...(exit.probes ?? []),
    ...(exit.probe ? [exit.probe] : []),
    ...(exit.uses ?? []).flatMap((u) => (u?.probe ? [u.probe] : [])),
  ];
  const valid = all.filter((p) => Number.isFinite(validProbeAtMs(p?.at)));
  if (valid.length === 0) return undefined;
  if (typeof gateId === "number" && Number.isFinite(gateId) && gateId > 0) {
    const onGate = valid.filter((p) => p.location === "gate" && p.gate_id === gateId);
    if (onGate.length > 0) return newestProbe(onGate);
  }
  return newestProbe(valid);
}

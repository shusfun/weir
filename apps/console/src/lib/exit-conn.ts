import type { ExitConnections, ExitConnGate, ExitSpec } from "./core";

export type AdmissionKey = "max_concurrency" | "queue_ms" | "idle_evict_sec";
export type AdmissionDraft = Record<AdmissionKey, string>;

export const ADMISSION_LIMITS: Record<AdmissionKey, readonly [number, number]> = {
  max_concurrency: [0, 512],
  queue_ms: [100, 2500],
  idle_evict_sec: [30, 3600],
};

export const ADMISSION_DEFAULTS: Record<AdmissionKey, number> = {
  max_concurrency: 0,
  queue_ms: 1500,
  idle_evict_sec: 120,
};

export const admissionErrorFields: Record<string, AdmissionKey> = {
  invalid_shaper_config: "max_concurrency",
  shaper_unsupported_kind: "max_concurrency",
};

const ADMISSION_KEYS: readonly AdmissionKey[] = ["max_concurrency", "queue_ms", "idle_evict_sec"];

function isValidCount(v: unknown): v is number {
  return typeof v === "number" && Number.isFinite(v) && Number.isInteger(v) && v >= 0;
}

function parseStrictInt(raw: string | undefined): number | null {
  if (raw === undefined || raw === null) return null;
  const trimmed = String(raw).trim();
  if (!/^-?\d+$/.test(trimmed)) return null;
  const n = Number(trimmed);
  return Number.isSafeInteger(n) ? n : null;
}

export type ConnCountValue = number | "未知";
export type ConnSummaryLabel = "活跃 TCP" | "空闲 TCP" | "UDP" | "累计回收";
export interface ConnSummaryItem {
  label: ConnSummaryLabel;
  value: ConnCountValue;
}
export type ConnSummary = { known: false; text: "未知" } | { known: true; items: ConnSummaryItem[] };

export function connSummary(c: ExitConnections | null | undefined): ConnSummary {
  if (!c || typeof c !== "object") return { known: false, text: "未知" };
  return {
    known: true,
    items: [
      { label: "活跃 TCP", value: isValidCount(c.active_tcp) ? c.active_tcp : "未知" },
      { label: "空闲 TCP", value: isValidCount(c.idle_tcp) ? c.idle_tcp : "未知" },
      { label: "UDP", value: isValidCount(c.udp) ? c.udp : "未知" },
      { label: "累计回收", value: isValidCount(c.reaped_total) ? c.reaped_total : "未知" },
    ],
  };
}

export interface ConnGateRow {
  gate_id: number;
  gate_name: string;
  active_tcp: ConnCountValue;
  idle_tcp: ConnCountValue;
  udp: ConnCountValue;
  reaped_total: ConnCountValue;
  quota: number | "不限" | "未知";
}

function normalizeGateRow(g: ExitConnGate): ConnGateRow {
  const quota: ConnGateRow["quota"] =
    g.shaper_quota === undefined || g.shaper_quota === null
      ? "不限"
      : isValidCount(g.shaper_quota)
        ? g.shaper_quota
        : "未知";
  return {
    gate_id: g.gate_id,
    gate_name: g.gate_name,
    active_tcp: isValidCount(g.active_tcp) ? g.active_tcp : "未知",
    idle_tcp: isValidCount(g.idle_tcp) ? g.idle_tcp : "未知",
    udp: isValidCount(g.udp) ? g.udp : "未知",
    reaped_total: isValidCount(g.reaped_total) ? g.reaped_total : "未知",
    quota,
  };
}

export function connByGate(c: ExitConnections | null | undefined): ConnGateRow[] {
  if (!c?.by_gate?.length) return [];
  return [...c.by_gate]
    .sort((a, b) => (a.gate_name ?? "").localeCompare(b.gate_name ?? "", "zh-Hans-CN") || a.gate_id - b.gate_id)
    .map(normalizeGateRow);
}

export function admissionDraftFromExit(old?: Pick<ExitSpec, AdmissionKey> | null): AdmissionDraft {
  return {
    max_concurrency: String(isValidCount(old?.max_concurrency) ? old.max_concurrency : ADMISSION_DEFAULTS.max_concurrency),
    queue_ms: String(isValidCount(old?.queue_ms) ? old.queue_ms : ADMISSION_DEFAULTS.queue_ms),
    idle_evict_sec: String(isValidCount(old?.idle_evict_sec) ? old.idle_evict_sec : ADMISSION_DEFAULTS.idle_evict_sec),
  };
}

export function isAdmissionOff(raw: string | undefined): boolean {
  return parseStrictInt(raw) === 0;
}

export function validateAdmission(draft: Partial<Record<AdmissionKey, string>>): Partial<Record<AdmissionKey, string>> {
  const errors: Partial<Record<AdmissionKey, string>> = {};
  const [mMin, mMax] = ADMISSION_LIMITS.max_concurrency;
  const maxVal = parseStrictInt(draft.max_concurrency);
  if (maxVal === null || maxVal < mMin || maxVal > mMax) {
    errors.max_concurrency = `请输入 ${mMin}–${mMax} 的整数`;
  }
  if (maxVal === 0) return errors;

  const [qMin, qMax] = ADMISSION_LIMITS.queue_ms;
  const queueVal = parseStrictInt(draft.queue_ms);
  if (queueVal === null || queueVal < qMin || queueVal > qMax) {
    errors.queue_ms = `请输入 ${qMin}–${qMax} 的整数`;
  }
  const [iMin, iMax] = ADMISSION_LIMITS.idle_evict_sec;
  const idleVal = parseStrictInt(draft.idle_evict_sec);
  if (idleVal === null || idleVal < iMin || idleVal > iMax) {
    errors.idle_evict_sec = `请输入 ${iMin}–${iMax} 的整数`;
  }
  return errors;
}

function resolveInRange(raw: number | string | undefined, key: AdmissionKey, fallback: number): number {
  const [min, max] = ADMISSION_LIMITS[key];
  const parsed = typeof raw === "number" ? (Number.isSafeInteger(raw) ? raw : null) : parseStrictInt(raw);
  if (parsed !== null && parsed >= min && parsed <= max) return parsed;
  return fallback;
}

export function admissionPayload(
  kind: string,
  draft?: Partial<Record<AdmissionKey, number | string>>,
  old?: Partial<Record<AdmissionKey, number>>,
): Partial<Record<AdmissionKey, number>> {
  if (kind !== "socks5") return {};
  const fallbackMax = resolveInRange(old?.max_concurrency, "max_concurrency", ADMISSION_DEFAULTS.max_concurrency);
  const fallbackQueue = resolveInRange(old?.queue_ms, "queue_ms", ADMISSION_DEFAULTS.queue_ms);
  const fallbackIdle = resolveInRange(old?.idle_evict_sec, "idle_evict_sec", ADMISSION_DEFAULTS.idle_evict_sec);
  const max_concurrency = resolveInRange(draft?.max_concurrency, "max_concurrency", fallbackMax);
  // 准入关闭时界面禁用并展示默认值；不透传草稿里可能越界的队列/回收值。
  if (max_concurrency === 0) {
    return {
      max_concurrency: 0,
      queue_ms: fallbackQueue,
      idle_evict_sec: fallbackIdle,
    };
  }
  return {
    max_concurrency,
    queue_ms: resolveInRange(draft?.queue_ms, "queue_ms", fallbackQueue),
    idle_evict_sec: resolveInRange(draft?.idle_evict_sec, "idle_evict_sec", fallbackIdle),
  };
}

export function admissionChanged(
  old: Partial<Record<AdmissionKey, number>> | undefined,
  next: Partial<Record<AdmissionKey, number>>,
): boolean {
  if (!old) return Object.keys(next).length > 0;
  for (const key of ADMISSION_KEYS) {
    if (next[key] === undefined) continue;
    const prevVal = old[key] ?? ADMISSION_DEFAULTS[key];
    if (next[key] !== prevVal) return true;
  }
  return false;
}

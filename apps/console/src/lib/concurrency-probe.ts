import type { Job } from "./jobs";

export interface ConcurrencyStageResult {
  concurrency: number;
  requests: number;
  succeeded: number;
  failed: number;
  success_rate?: number | null;
  duration_ms: number;
  latency_p50_ms?: number | null;
  latency_p95_ms?: number | null;
  latency_max_ms?: number | null;
  total_bytes: number;
  aggregate_bps?: number | null;
  per_conn_bps?: number | null;
  error_breakdown?: Record<string, number>;
  exit_ips?: string[];
}

export type ConcurrencyProbeStatus = "passed" | "degraded" | "failed" | "unknown";

export interface ConcurrencyProbeResult {
  status: ConcurrencyProbeStatus;
  mode: "step" | "fixed";
  payload_bytes: number;
  max_stable_concurrency?: number | null;
  peak_aggregate_bps?: number | null;
  best_p50_ms?: number | null;
  ip_drift?: boolean | null;
  exit_ips?: string[];
  stopped_early?: boolean;
  stop_reason?: string;
  stages: ConcurrencyStageResult[];
  location?: string;
  execution_gate_id?: number;
  at: string;
  trace_id?: string;
  job_id?: string;
  why?: string;
}

export interface ConcurrencyProbeRequest {
  location?: "center" | "gate";
  gate_id?: number;
  candidate_code?: string;
  mode: "step" | "fixed";
  levels?: number[];
  concurrency?: number;
  rounds: number;
  payload_bytes: 0 | 65536 | 262144;
  stop_on_degrade: boolean;
}

export type BatchProbeItemStatus = "pending" | "running" | "passed" | "failed" | "skipped" | "unknown";

export interface BatchExitProbeItem {
  exit_id: number;
  name: string;
  status: BatchProbeItemStatus;
  location?: string;
  gate_id?: number;
  gate_name?: string;
  latency_ms?: number | null;
  rate_bps?: number | null;
  exit_ip?: string;
  why?: string;
}

export interface BatchExitProbeOutput {
  total: number;
  done: number;
  passed: number;
  failed: number;
  skipped: number;
  items: BatchExitProbeItem[];
}

export interface BatchNodeProbeItem {
  node_id: number;
  name: string;
  status: BatchProbeItemStatus;
  location?: string;
  gate_id?: number;
  gate_name?: string;
  tcp_status?: string;
  udp_status?: string;
  latency_ms?: number | null;
  probe_bps?: number | null;
  why?: string;
}

export interface BatchNodeProbeOutput {
  total: number;
  done: number;
  passed: number;
  failed: number;
  skipped: number;
  items: BatchNodeProbeItem[];
}

export type StepPresetKey = "light" | "standard" | "extreme";

export interface StepPreset {
  key: StepPresetKey;
  label: string;
  levels: number[];
}

export const adminStepPresets: readonly StepPreset[] = [
  { key: "light", label: "轻压 1-4", levels: [1, 2, 4] },
  { key: "standard", label: "标准 1-16", levels: [1, 4, 8, 16] },
  { key: "extreme", label: "极限 1-32", levels: [1, 4, 8, 16, 32] },
];

export const userStepPresets: readonly StepPreset[] = [
  { key: "light", label: "轻压 1-4", levels: [1, 2, 4] },
  { key: "standard", label: "标准 1-8", levels: [1, 2, 4, 8] },
];

export const payloadOptions: readonly (readonly ["0" | "65536" | "262144", string])[] = [
  ["0", "仅握手"],
  ["65536", "64 KiB"],
  ["262144", "256 KiB"],
];

export const errorBreakdownLabels: Record<string, string> = {
  dial: "建连失败",
  tls: "TLS 握手",
  transfer: "传输中断",
  http: "HTTP 异常",
  verify: "内容校验",
  timeout: "请求超时",
  cancelled: "已取消",
  unknown: "其他错误",
};

export const concurrencyStopReasonLabels: Record<string, string> = {
  high_failure_rate: "阶段成功率低于 50%",
  latency_degraded: "延迟 P95 显著劣化（≥ 基线 3 倍且增加 ≥ 500 ms）",
  max_duration: "达到单次压测时长上限",
  cancelled: "压测已取消",
};

export function formatStopReason(reason?: string | null): string {
  const key = (reason ?? "").trim();
  if (!key) return "原因未知";
  return concurrencyStopReasonLabels[key] ?? key;
}

/** 按角色与发起位置生成并发压测错误提示，避免普通用户看到「改选 VPS」等管理员专属指引。 */
export function formatConcurrencyProbeError(
  code: string | undefined,
  fallbackMessage: string | null | undefined,
  role: "admin" | "user",
  location?: "center" | "gate",
): string {
  if (code === "probe_unavailable") {
    if (role === "user") {
      return "当前控制中心暂不支持发起外部并发压测，请联系管理员处理。";
    }
    if (location === "gate") {
      return "所选 VPS 暂不支持执行外部并发压测，请检查其运行环境或改选其他在线 VPS。";
    }
    return "当前控制中心暂不支持执行外部并发压测（需 Linux amd64/arm64），请改选在线 VPS 执行。";
  }
  if (code === "node_colocated_probe_unsupported") {
    if (role === "user") {
      return "同机节点暂不支持从控制中心发起外部并发压测，请联系管理员处理。";
    }
    return "同机节点无法从控制中心直接发起外部并发压测，请改选其他在线 VPS 执行。";
  }
  const trimmed = (fallbackMessage ?? "").trim();
  return trimmed || "并发压测失败，原因未知。";
}

export function formatMaxStableConcurrency(value?: number | null): { value: string | number; unit?: string } {
  if (typeof value !== "number" || !Number.isFinite(value) || !Number.isInteger(value) || value < 0) {
    return { value: "未知" };
  }
  if (value === 0) {
    return { value: "无稳定档位" };
  }
  return { value, unit: "路" };
}

export function concurrencyStatusMeta(status?: string | null): { label: string; tone: "ok" | "warn" | "bad" | "neutral" } {
  switch (status) {
    case "passed":
      return { label: "压测通过", tone: "ok" };
    case "degraded":
      return { label: "并发降级", tone: "warn" };
    case "failed":
      return { label: "压测失败", tone: "bad" };
    default:
      return { label: "状态未知", tone: "neutral" };
  }
}

export function batchItemStatusMeta(status?: string | null): { label: string; tone: "ok" | "warn" | "bad" | "info" | "neutral" } {
  switch (status) {
    case "pending":
      return { label: "排队中", tone: "neutral" };
    case "running":
      return { label: "实测中", tone: "info" };
    case "passed":
      return { label: "通过", tone: "ok" };
    case "failed":
      return { label: "失败", tone: "bad" };
    case "skipped":
      return { label: "已跳过", tone: "warn" };
    default:
      return { label: "未知", tone: "neutral" };
  }
}

export function formatRateBps(bps?: number | null): string {
  if (typeof bps !== "number" || !Number.isFinite(bps) || bps <= 0) return "未知";
  const mb = bps / (1024 * 1024);
  if (mb >= 1) return `${mb.toFixed(1)} MB/s`;
  const kb = bps / 1024;
  if (kb >= 1) return `${kb.toFixed(kb >= 100 ? 0 : 1)} KB/s`;
  return `${Math.round(bps)} B/s`;
}

export function formatLatencyMs(ms?: number | null): string {
  if (typeof ms !== "number" || !Number.isFinite(ms) || ms < 0) return "未知";
  return `${Math.round(ms)} ms`;
}

export function formatSuccessRate(rate?: number | null): string {
  if (typeof rate !== "number" || !Number.isFinite(rate) || rate < 0) return "未知";
  return `${Math.round(rate * 100)}%`;
}

export function formatErrorBreakdown(breakdown?: Record<string, number> | null): string {
  if (!breakdown) return "";
  const parts = Object.entries(breakdown)
    .filter(([, count]) => typeof count === "number" && count > 0)
    .sort(([, a], [, b]) => b - a)
    .map(([key, count]) => `${errorBreakdownLabels[key] ?? key}×${count}`);
  return parts.join(" · ");
}

export function extractConcurrencyResult(raw: unknown): ConcurrencyProbeResult | null {
  if (!raw || typeof raw !== "object") return null;
  const obj = raw as Record<string, unknown>;
  const body = obj.body && typeof obj.body === "object" ? (obj.body as Record<string, unknown>) : obj;
  const res = body.result && typeof body.result === "object" ? body.result : body;
  if (!res || typeof res !== "object") return null;
  const candidate = res as Partial<ConcurrencyProbeResult>;
  if (typeof candidate.status !== "string" || !Array.isArray(candidate.stages)) return null;
  return candidate as ConcurrencyProbeResult;
}

export function extractJobBody<T>(job: Job | null | undefined, errExtraBody?: unknown): T | null {
  if (job?.output && typeof job.output === "object") {
    return job.output as T;
  }
  const res = job?.result as { body?: unknown } | undefined;
  if (res?.body && typeof res.body === "object") {
    return res.body as T;
  }
  if (errExtraBody && typeof errExtraBody === "object") {
    return errExtraBody as T;
  }
  return null;
}

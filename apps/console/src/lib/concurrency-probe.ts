import type { Job } from "./jobs";
import { formatByteRate } from "./format-rate.ts";

export type ProbeStage = "both" | "concurrency" | "throughput";
export type ProbeLocationMode = "auto" | "center" | "gate";
export type ThroughputStatus = "ok" | "failed" | "skipped";

export const MIN_THROUGHPUT_CONNS = 1;
export const DEFAULT_THROUGHPUT_CONNS = 2;
export const MAX_THROUGHPUT_CONNS = 4;
export const MIN_THROUGHPUT_MIB = 1;
export const DEFAULT_THROUGHPUT_MIB = 5;
export const MAX_THROUGHPUT_MIB = 10;
export const MIB_BYTES = 1024 * 1024;
export const THROUGHPUT_BYTE_BUDGET = 20 * MIB_BYTES;

export interface ThroughputStageResult {
  status: ThroughputStatus | (string & {});
  cdn?: string;
  connections: number;
  total_bytes: number;
  duration_ms: number;
  aggregate_bps?: number | null;
  per_conn_bps?: number | null;
  truncated?: boolean;
  why?: string;
}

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
  stage?: ProbeStage;
  throughput?: ThroughputStageResult | null;
  byte_budget_used?: number;
  byte_budget_limit?: number;
  center_bottleneck?: boolean;
  bottleneck_reason?: string;
}

export interface ConcurrencyProbeRequest {
  location?: ProbeLocationMode;
  gate_id?: number;
  candidate_code?: string;
  mode?: "step" | "fixed";
  levels?: number[];
  concurrency?: number;
  rounds?: number;
  payload_bytes: 0;
  stop_on_degrade?: boolean;
  stage?: ProbeStage;
  throughput_bytes?: number;
  throughput_conns?: number;
  byte_budget?: number;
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

export const probeStageOptions: readonly (readonly [ProbeStage, string])[] = [
  ["both", "并发+吞吐"],
  ["concurrency", "仅并发"],
  ["throughput", "仅吞吐"],
];

export function stageCopy(stage: ProbeStage): { start: string; busy: string; empty: string } {
  switch (stage) {
    case "concurrency":
      return { start: "开始并发压测", busy: "正在并发压测…", empty: "尚未执行并发压测" };
    case "throughput":
      return { start: "开始吞吐测试", busy: "正在测吞吐…", empty: "尚未执行吞吐测试" };
    default:
      return { start: "开始压测", busy: "正在压测…", empty: "尚未执行压测" };
  }
}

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

export interface ThroughputValidation {
  ok: boolean;
  connsError: string;
  sizeError: string;
  budgetError: string;
  estimatedMiB: number | null;
  estimatedBytes: number | null;
}

/** 校验吞吐段长连接数、单连接下载量（MiB）与固定 20 MiB 硬预算。 */
export function validateThroughputParams(conns: number, perConnMiB: number): ThroughputValidation {
  const validConns = Number.isInteger(conns) && conns >= MIN_THROUGHPUT_CONNS && conns <= MAX_THROUGHPUT_CONNS;
  const validSize = Number.isInteger(perConnMiB) && perConnMiB >= MIN_THROUGHPUT_MIB && perConnMiB <= MAX_THROUGHPUT_MIB;
  const connsError = validConns ? "" : `长连接数须为 ${MIN_THROUGHPUT_CONNS} 至 ${MAX_THROUGHPUT_CONNS} 的整数`;
  const sizeError = validSize ? "" : `单连接下载量须为 ${MIN_THROUGHPUT_MIB} 至 ${MAX_THROUGHPUT_MIB} MiB 的整数`;
  const estimatedMiB = Number.isInteger(conns) && conns > 0 && Number.isInteger(perConnMiB) && perConnMiB > 0
    ? conns * perConnMiB
    : null;
  const estimatedBytes = estimatedMiB != null ? estimatedMiB * MIB_BYTES : null;
  const budgetError = estimatedBytes != null && estimatedBytes > THROUGHPUT_BYTE_BUDGET
    ? `预计消耗约 ${estimatedMiB} MiB，超过硬预算 20 MiB，请降低连接数或单连接下载量`
    : "";
  return {
    ok: validConns && validSize && !budgetError,
    connsError,
    sizeError,
    budgetError,
    estimatedMiB,
    estimatedBytes,
  };
}

export interface BuildConcurrencyProbeRequestInput {
  stage?: ProbeStage;
  mode?: "step" | "fixed";
  levels?: number[];
  concurrency?: number;
  rounds?: number;
  stopOnDegrade?: boolean;
  throughputConns?: number;
  throughputMiB?: number;
  throughputBytes?: number;
  location?: ProbeLocationMode;
  gateId?: number;
  candidateCode?: string;
}

/**
 * 构造并发压测请求体：
 * - 并发段 payload_bytes 恒为 0；
 * - stage 缺省 "both"；仅并发时省略吞吐三字段；仅吞吐时省略并发阶梯/模式/轮次/早停字段；
 * - location 为空或 "auto" 时省略 location 与 gate_id；"center" 时不带 gate_id。
 */
export function buildConcurrencyProbeRequest(input: BuildConcurrencyProbeRequestInput): ConcurrencyProbeRequest {
  const stage: ProbeStage = input.stage ?? "both";
  const runsConcurrency = stage === "both" || stage === "concurrency";
  const runsThroughput = stage === "both" || stage === "throughput";

  const req: ConcurrencyProbeRequest = {
    stage,
    payload_bytes: 0,
  };

  if (runsConcurrency) {
    const mode = input.mode ?? "step";
    req.mode = mode;
    req.rounds = input.rounds ?? (mode === "fixed" ? 2 : 1);
    req.stop_on_degrade = input.stopOnDegrade ?? true;
    if (mode === "step" && input.levels && input.levels.length > 0) {
      req.levels = [...input.levels];
    } else if (mode === "fixed" && typeof input.concurrency === "number") {
      req.concurrency = input.concurrency;
    }
  }

  if (runsThroughput) {
    const conns = input.throughputConns ?? DEFAULT_THROUGHPUT_CONNS;
    const perConnBytes = typeof input.throughputBytes === "number"
      ? input.throughputBytes
      : (input.throughputMiB ?? DEFAULT_THROUGHPUT_MIB) * MIB_BYTES;
    req.throughput_conns = conns;
    req.throughput_bytes = perConnBytes;
    req.byte_budget = THROUGHPUT_BYTE_BUDGET;
  }

  if (input.location === "center") {
    req.location = "center";
  } else if (input.location === "gate") {
    req.location = "gate";
    if (typeof input.gateId === "number" && input.gateId > 0) {
      req.gate_id = input.gateId;
    }
  }

  const candidate = input.candidateCode?.trim();
  if (candidate) {
    req.candidate_code = candidate;
  }

  return req;
}

/** 按角色与发起位置生成并发压测错误提示，避免普通用户看到「改选 VPS」等管理员专属指引。 */
export function formatConcurrencyProbeError(
  code: string | undefined,
  fallbackMessage: string | null | undefined,
  role: "admin" | "user",
  location?: ProbeLocationMode,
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

export function formatMaxStableConcurrency(
  value?: number | null,
  centerBottleneck?: boolean,
): { value: string | number; unit?: string } {
  if (centerBottleneck) {
    return { value: "未知" };
  }
  if (typeof value !== "number" || !Number.isFinite(value) || !Number.isInteger(value) || value < 0) {
    return { value: "未知" };
  }
  if (value === 0) {
    return { value: "无稳定档位" };
  }
  return { value, unit: "路" };
}

export function formatPeakRate(
  result?: Pick<ConcurrencyProbeResult, "peak_aggregate_bps" | "center_bottleneck"> | null,
): string {
  if (!result || result.center_bottleneck) return "未知";
  const bps = result.peak_aggregate_bps;
  if (typeof bps !== "number" || !Number.isFinite(bps) || bps <= 0) return "未知";
  return formatByteRate(bps);
}

function formatByteAmount(bytes: number): string {
  if (bytes === 0) return "0 MiB";
  const mib = bytes / MIB_BYTES;
  if (mib >= 0.1) {
    return Number.isInteger(mib) ? `${mib} MiB` : `${mib.toFixed(1)} MiB`;
  }
  const kib = bytes / 1024;
  if (kib >= 0.1) {
    return Number.isInteger(kib) ? `${kib} KiB` : `${kib.toFixed(1)} KiB`;
  }
  return `${Math.round(bytes)} B`;
}

function formatTransferBytes(bytes?: number | null): string {
  if (typeof bytes !== "number" || !Number.isFinite(bytes) || bytes < 0) return "未知";
  if (bytes === 0) return "0 B";
  return formatByteAmount(bytes);
}

function formatDurationMs(ms?: number | null): string {
  if (typeof ms !== "number" || !Number.isFinite(ms) || ms < 0) return "未知";
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)} s`;
  return `${Math.round(ms)} ms`;
}

function formatRateOrUnknown(bps?: number | null): string {
  if (typeof bps !== "number" || !Number.isFinite(bps) || bps <= 0) return "未知";
  return formatByteRate(bps);
}

export interface ThroughputSummary {
  statusLabel: string;
  statusTone: "ok" | "warn" | "bad" | "neutral";
  cdnLabel: string;
  aggregateRate: string;
  perConnRate: string;
  connectionsText: string;
  totalBytesText: string;
  durationText: string;
  truncated: boolean;
  truncatedText?: string;
  why?: string;
}

export function throughputSummary(tp?: ThroughputStageResult | null): ThroughputSummary | null {
  if (!tp) return null;

  const truncated = Boolean(tp.truncated);

  let statusLabel = "未知";
  let statusTone: "ok" | "warn" | "bad" | "neutral" = "neutral";
  switch (tp.status) {
    case "ok":
      statusLabel = truncated ? "部分完成" : "完成";
      statusTone = truncated ? "warn" : "ok";
      break;
    case "failed":
      statusLabel = "失败";
      statusTone = "bad";
      break;
    case "skipped":
      statusLabel = "已跳过";
      statusTone = "warn";
      break;
    default:
      break;
  }

  const cdnKey = (tp.cdn ?? "").trim().toLowerCase();
  const cdnLabel = cdnKey === "cloudflare" ? "Cloudflare" : cdnKey === "ovh" ? "OVH" : "未知";

  return {
    statusLabel,
    statusTone,
    cdnLabel,
    aggregateRate: formatRateOrUnknown(tp.aggregate_bps),
    perConnRate: formatRateOrUnknown(tp.per_conn_bps),
    connectionsText: typeof tp.connections === "number" && Number.isFinite(tp.connections) && tp.connections > 0
      ? `${tp.connections} 条`
      : "未知",
    totalBytesText: formatTransferBytes(tp.total_bytes),
    durationText: formatDurationMs(tp.duration_ms),
    truncated,
    truncatedText: truncated ? "已达字节预算，提前截断" : undefined,
    why: tp.why?.trim() || undefined,
  };
}

export function byteBudgetText(used?: number | null, limit?: number | null): string {
  if (typeof limit !== "number" || !Number.isFinite(limit) || limit <= 0) return "未知";
  const usedText = typeof used === "number" && Number.isFinite(used) && used >= 0
    ? formatByteAmount(used)
    : "未知";
  return `已用 ${usedText} / 预算 ${formatByteAmount(limit)}`;
}

export function formatExecutionLocation(
  result: Pick<ConcurrencyProbeResult, "location" | "execution_gate_id"> | null | undefined,
  opts?: {
    gateName?: string;
    gateId?: number;
    gates?: ReadonlyArray<{ id: number; name: string }>;
  },
): string | null {
  if (!result) return null;
  if (result.location === "gate") {
    const execId = result.execution_gate_id;
    if (execId && opts?.gateName && execId === opts.gateId) {
      return opts.gateName;
    }
    if (execId && opts?.gates) {
      const found = opts.gates.find((g) => g.id === execId);
      if (found?.name) return found.name;
    }
    return execId ? `VPS #${execId}` : "VPS";
  }
  if (result.location === "center") return "控制中心";
  return "执行位置未知";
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

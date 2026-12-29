// 自优化（影子 / 自动）的类型、常量、基础谓词、接口调用与查询键。
// 后端契约见 internal/center/auto_optimize_policy.go 与 auto_optimize_http.go。
import { ApiError, api, errorMessage } from "../api";
import type { ObjectRef } from "./objects-core";

export const AUTO_OPTIMIZE_MODES = ["off", "shadow", "auto"] as const;
export type AutoOptimizeMode = (typeof AUTO_OPTIMIZE_MODES)[number];

export const AUTO_OPTIMIZE_STATUSES = [
  "shadow_recorded",
  "blocked",
  "applied",
  "rolled_back",
  "rollback_failed",
  "revoking",
  "revoked",
  "revoke_failed",
] as const;
export type AutoOptimizeRunStatus = (typeof AUTO_OPTIMIZE_STATUSES)[number];

export type AutoOptimizeTone = "neutral" | "ok" | "warn" | "bad" | "info";

export type AutoOptimizeRunFilter =
  "all" | "shadow" | "executed" | "rollback" | "blocked";

export interface AutoOptimizeSettings {
  mode: AutoOptimizeMode;
  hourly_limit: number;
  target_cooldown_minutes: number;
  circuit_threshold: number;
  min_independent_gates: number;
  revision: string;
}

export interface AutoOptimizeCircuitState {
  open: boolean;
  consecutive_failures: number;
  opened_at: string | null;
  reason: string;
  last_run_id: string;
}

export interface AutoOptimizeStep {
  action: string;
  title: string;
  args: Record<string, unknown> | null;
  verified?: "measured" | "unmeasured" | "";
}

export const STEP_UNMEASURED_TOOLTIP =
  "只进 shadow 探索池，不承载流量，晋升为活跃时才实测";

export interface AutoOptimizeRun {
  id: string;
  mode: string;
  status: string;
  draft_id: string;
  origin: string;
  explain: string;
  target: string;
  steps: AutoOptimizeStep[] | null;
  inverse?: unknown[];
  reason: string;
  trace_id: string;
  created_at: string;
  finished_at?: string | null;
  revoked_at?: string | null;
  revoked_by?: number;
}

export interface PoolGroupCount {
  key: string;
  name: string;
  purpose: "daily" | "ai" | string;
  exit_id: number;
  eligible_gates: number | null;
  candidate_gates: number | null;
  eligible_lines: number | null;
  candidate_lines: number | null;
  single_point: boolean;
  low_redundancy: boolean;
  min_independent_gates: number;
  observed_at: string;
}

export interface AutoOptimizeCounts24h {
  shadow?: number | null;
  applied?: number | null;
  rolled_back?: number | null;
  rollback_failed?: number | null;
  blocked?: number | null;
  revoking?: number | null;
  revoked?: number | null;
  revoke_failed?: number | null;
  unknown?: number | null;
}

export interface AutoOptimizeOverviewResponse {
  pools: PoolGroupCount[] | null;
  pools_error: string;
  runs: {
    shadow: AutoOptimizeRun[] | null;
    executed: AutoOptimizeRun[] | null;
  } | null;
  runs_error: string;
  counts_24h: AutoOptimizeCounts24h | null;
  circuit: AutoOptimizeCircuitState | null;
  circuit_error: string;
  mode: string | null;
  min_independent_gates: number | null;
  settings_error: string;
  pending_drafts: number | null;
  pending_drafts_error: string;
}

export type AutoOptimizeRowState = {
  text: string;
  tone?: "plain" | "warn" | "bad" | "ok";
};

export type ParsedAutoOptimizeTarget =
  | { kind: "object"; ref: ObjectRef }
  | { kind: "text"; text: string }
  | { kind: "unknown"; text: "未知" };

export type AutoOptimizeCountKey =
  | "shadow"
  | "executed"
  | "rolledBack"
  | "blocked"
  | "revokeFailed"
  | "revoking"
  | "revoked"
  | "unknown";

export type AutoOptimizeCountsSummary = Record<
  AutoOptimizeCountKey,
  number | null
>;
export type AutoOptimizeCountItem = {
  label: string;
  value: number | null;
  text: string;
};

export const AUTO_OPTIMIZE_QUERY_KEYS = {
  overview: ["auto-optimize-overview"] as const,
  runs: ["auto-optimize-runs"] as const,
  settings: ["auto-optimize-settings"] as const,
};

export const AUTO_OPTIMIZE_RUN_FILTERS: readonly (readonly [
  AutoOptimizeRunFilter,
  string,
])[] = [
  ["all", "全部"],
  ["shadow", "影子"],
  ["executed", "已执行"],
  ["rollback", "回退"],
  ["blocked", "拦下"],
];

const AUTO_OPTIMIZE_REVOKE_UNSAVED_CODES = new Set([
  "auto_optimize_revoke_done_unsaved",
  "auto_optimize_revoke_failed_unsaved",
]);

export function isAutoOptimizeMode(value: unknown): value is AutoOptimizeMode {
  return (
    typeof value === "string" &&
    (AUTO_OPTIMIZE_MODES as readonly string[]).includes(value)
  );
}

export function isAutoOptimizeRunStatus(
  value: unknown,
): value is AutoOptimizeRunStatus {
  return (
    typeof value === "string" &&
    (AUTO_OPTIMIZE_STATUSES as readonly string[]).includes(value)
  );
}

export function canRevokeAutoOptimizeRun(
  run?: Pick<AutoOptimizeRun, "status"> | null,
): boolean {
  return run?.status === "applied";
}

export function isAutoOptimizeForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

export function isAutoOptimizeRevokeUnsaved(error: unknown): error is ApiError {
  return (
    error instanceof ApiError &&
    AUTO_OPTIMIZE_REVOKE_UNSAVED_CODES.has(error.code)
  );
}

export function getAutoOptimizeSettings(): Promise<AutoOptimizeSettings> {
  return api("/admin/auto-optimize/settings") as Promise<AutoOptimizeSettings>;
}

export function updateAutoOptimizeSettings(
  settings: AutoOptimizeSettings,
): Promise<AutoOptimizeSettings> {
  return api(
    "/admin/auto-optimize/settings",
    "PUT",
    settings,
  ) as Promise<AutoOptimizeSettings>;
}

export async function getAutoOptimizeRuns(
  limit = 50,
): Promise<AutoOptimizeRun[]> {
  const data = (await api(`/admin/auto-optimize/runs?limit=${limit}`)) as {
    runs?: AutoOptimizeRun[] | null;
  } | null;
  if (!data || !Array.isArray(data.runs)) {
    throw new ApiError(
      errorMessage("invalid_response"),
      "invalid_response",
      200,
    );
  }
  return data.runs;
}

export function revokeAutoOptimizeRun(id: string): Promise<AutoOptimizeRun> {
  return api(
    `/admin/auto-optimize/runs/${encodeURIComponent(id)}/revoke`,
    "POST",
    {},
  ) as Promise<AutoOptimizeRun>;
}

export function resetAutoOptimizeCircuit(): Promise<AutoOptimizeCircuitState> {
  return api(
    "/admin/auto-optimize/circuit/reset",
    "POST",
    {},
  ) as Promise<AutoOptimizeCircuitState>;
}

export function getAutoOptimizeOverview(): Promise<AutoOptimizeOverviewResponse> {
  return api(
    "/admin/auto-optimize/overview",
  ) as Promise<AutoOptimizeOverviewResponse>;
}

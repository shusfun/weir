// 待确认 AI 草稿的共享类型、响应校验、读取函数与查询 hook（唯一真源）。
import { ApiError, api, errorMessage } from "../api";
import { useLiveRefetch, useQuery } from "./query";

export interface DiffLine {
  op: " " | "+" | "-" | "…";
  text: string;
}

export interface DraftImpactData {
  restarts_kernel?: boolean | null;
  scope?: string | null;
  rollback?: string | null;
}

export interface DraftStepField {
  key: string;
  label: string;
  kind: string;
  unit?: string;
  ref?: string;
  options?: [string, string][];
  hint?: string;
  secret?: boolean;
  required?: boolean;
  value: unknown;
  display: string;
  before?: string;
  changed?: boolean;
}

export interface DraftStep {
  action: string;
  title: string;
  risk: "normal" | "danger";
  fields: DraftStepField[];
  result?: { latency_ms?: number; stage?: string };
  preview?: string[];
  edited?: string[];
  diff?: DiffLine[];
}

export type DraftOrigin =
  | "admin_chat"
  | "console"
  | "security_event"
  | "ops_analysis"
  | "laya_remediation"
  | "auto_optimize";

export interface Draft {
  id: string;
  kind: "actions";
  origin: DraftOrigin;
  explain: string;
  created_at: string;
  steps: DraftStep[] | null;
  danger?: boolean;
  // Laya 置信度（0–1）；自动起草时由中心写入，没有时为空，页面写未知
  confidence?: number;
  gate_id?: number;
  trace_id?: string;
  ops_status?: string;
  auto_run_id?: string;
  drawer?: string;
  impact?: DraftImpactData | null;
}

export interface DraftsQueryResult {
  drafts: Draft[];
  unreadableCount: number;
}

export const AI_DRAFTS_QUERY_KEY = ["ai-drafts"] as const;

export function parseDraftsResponse(res: unknown): DraftsQueryResult {
  if (!res || typeof res !== "object") {
    throw new ApiError(errorMessage("invalid_response"), "invalid_response", 200);
  }
  const body = res as { drafts?: unknown; unreadable_count?: unknown };
  if (!Array.isArray(body.drafts)) {
    throw new ApiError(errorMessage("invalid_response"), "invalid_response", 200);
  }
  let unreadableCount = 0;
  if (body.unreadable_count !== undefined) {
    if (
      typeof body.unreadable_count !== "number" ||
      !Number.isInteger(body.unreadable_count) ||
      body.unreadable_count < 0
    ) {
      throw new ApiError(errorMessage("invalid_response"), "invalid_response", 200);
    }
    unreadableCount = body.unreadable_count;
  }
  return {
    drafts: body.drafts as Draft[],
    unreadableCount,
  };
}

export async function fetchDrafts(signal?: AbortSignal): Promise<DraftsQueryResult> {
  const res = await api("/admin/ai/drafts", "GET", undefined, { signal });
  return parseDraftsResponse(res);
}

// 草稿读取失败文案的唯一真源，供 DraftsUnreadableNotice 与各次级计数入口复用。
export function unreadableDraftsText(unreadableCount: number): string {
  return unreadableCount > 0 ? `另有 ${unreadableCount} 份草稿读取失败` : "";
}

export function formatDraftCountLabel(draftCount: number, unreadableCount = 0): string {
  const unreadable = unreadableDraftsText(unreadableCount);
  return unreadable ? `${draftCount}（${unreadable}）` : String(draftCount);
}

// 待确认的草稿：事件流连着时 dsh 一提交就收到提醒，不轮询；断开时只在页面可见时每 4 秒查一次。
export function useDrafts(options?: { enabled?: boolean; retry?: boolean | number }) {
  const refetchInterval = useLiveRefetch(4000);
  return useQuery({
    queryKey: AI_DRAFTS_QUERY_KEY,
    queryFn: ({ signal }) => fetchDrafts(signal),
    refetchInterval,
    refetchIntervalInBackground: false,
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
    ...(options?.retry !== undefined ? { retry: options.retry } : {}),
  });
}

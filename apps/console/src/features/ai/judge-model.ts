// 判断模型的共享契约、Verdict code 映射、用量格式化与表单校验（唯一真源）。
import { errorMessage, translateErrorCode } from "../../api";
import {
  isJudgeBaseURLChanged,
  isJudgeProtocol,
  judgePathHasEndpoint,
  normalizeJudgeBaseURL,
  parseValidJudgeBaseURL,
  resolveJudgeProtocolInput,
} from "./judge-protocol";

export { isJudgeBaseURLChanged, normalizeJudgeBaseURL } from "./judge-protocol";

export interface JudgeSettings {
  enabled: boolean;
  protocol: string;
  base_url: string;
  model: string;
  key_set: boolean;
  timeout_seconds: number;
  verified: boolean;
  health?: JudgeHealthComponent | null;
}

export interface JudgePutPayload {
  enabled: boolean;
  protocol: string;
  base_url: string;
  model: string;
  key: string;
  clear_key: boolean;
  timeout_seconds: number;
}

export interface JudgeTestPayload {
  protocol: string;
  base_url: string;
  model: string;
  key: string;
  clear_key: boolean;
  timeout_seconds: number;
}

export type JudgeVerdictOutcome = "needed" | "not_needed" | "unknown";
export type JudgeVerdictCategory = "normal" | "suspicious" | "unknown";

export interface JudgeVerdict {
  model: string;
  profile_version: string;
  question: string;
  threshold: number;
  outcome: JudgeVerdictOutcome;
  category: JudgeVerdictCategory;
  confidence: number;
  code?: string;
  attempts: number;
  latency_ms?: number;
}

export interface JudgeTestResult {
  ok: boolean;
  verdict: JudgeVerdict;
  latency_ms: number;
}

export interface JudgeUsageView {
  calls: number;
  failures: number;
  prompt_tokens: number;
  completion_tokens: number;
  usage_reported_calls: number;
}

export interface JudgeHealthComponent {
  state: "disabled" | "ok" | "failed" | "unknown" | string;
  code?: string;
  observed_at?: string;
  model?: string;
  version?: string;
}

export interface JudgeFormDraft {
  protocol: string;
  base_url: string;
  model: string;
  key: string;
  clear_key: boolean;
  timeout_seconds: number;
}

export const JUDGE_DEFAULT_TIMEOUT_SECONDS = 15;
export const JUDGE_MIN_TIMEOUT_SECONDS = 3;
export const JUDGE_MAX_TIMEOUT_SECONDS = 60;
export const JUDGE_COST_UNKNOWN_TEXT = "按接口计费，金额未知";
export const JUDGE_DRAFT_TEST_HINT = "本次用未保存的改动试判，不影响当前已启用的配置";

export const EMPTY_JUDGE_SETTINGS: JudgeSettings = {
  enabled: false, protocol: "", base_url: "", model: "", key_set: false,
  timeout_seconds: JUDGE_DEFAULT_TIMEOUT_SECONDS, verified: false,
};

export function judgeSettingsToDraft(settings: JudgeSettings): JudgeFormDraft {
  return {
    protocol: resolveJudgeProtocolInput(settings),
    base_url: settings.base_url ?? "", model: settings.model ?? "", key: "",
    clear_key: false, timeout_seconds: settings.timeout_seconds || JUDGE_DEFAULT_TIMEOUT_SECONDS,
  };
}

export function isJudgeFormDirty(form: JudgeFormDraft, settings: JudgeSettings): boolean {
  return form.protocol.trim() !== resolveJudgeProtocolInput(settings) ||
    normalizeJudgeBaseURL(form.base_url) !== normalizeJudgeBaseURL(settings.base_url) ||
    form.model.trim() !== settings.model.trim() ||
    form.timeout_seconds !== (settings.timeout_seconds || JUDGE_DEFAULT_TIMEOUT_SECONDS) ||
    form.key !== "" || form.clear_key;
}

export const JUDGE_VERDICT_CODE_LABELS: Readonly<Record<string, string>> = {
  not_configured: "未配置",
  observation_disabled: "观察点已关闭",
  judge_unreachable: "连不上接口",
  judge_auth_failed: "密钥被拒",
  judge_rate_limited: "接口限流",
  judge_http_error: "接口返回错误",
  invalid_response: "模型输出不合格（已按未知处理）",
  inference_timeout: "超时",
  cancelled: "已取消",
  low_confidence: "把握不足",
  insufficient_evidence: "证据不足",
};

export function formatJudgeVerdictCode(code?: string | null): {
  code: string;
  label: string;
  known: boolean;
} {
  const raw = typeof code === "string" ? code.trim() : "";
  if (!raw) return { code: "", label: "未知", known: false };
  const mapped = Object.hasOwn(JUDGE_VERDICT_CODE_LABELS, raw) ? JUDGE_VERDICT_CODE_LABELS[raw] : undefined;
  if (mapped) return { code: raw, label: mapped, known: true };
  const translated = translateErrorCode(raw);
  if (translated !== raw) return { code: raw, label: translated, known: true };
  return { code: raw, label: `未知（${raw}）`, known: false };
}

export function judgeVerdictCodeText(code?: string | null): string {
  return formatJudgeVerdictCode(code).label;
}

export function judgeVerdictCategoryMeta(category?: string | null): {
  label: string;
  tone: "ok" | "warn" | "neutral";
} {
  switch (category) {
    case "normal":
      return { label: "正常", tone: "ok" };
    case "suspicious":
      return { label: "可疑", tone: "warn" };
    default:
      return { label: "未知", tone: "neutral" };
  }
}

const CONFIDENCE_REPORTING_CODES = new Set([
  "low_confidence",
  "insufficient_evidence",
]);

// 仅在真正完成判断（空 code）或因把握/证据不足未过阈值时展示百分比；异常与未知 code 一律显「未知」。
export function formatJudgeConfidence(
  verdict?: Pick<JudgeVerdict, "code" | "confidence"> | null,
): string {
  if (!verdict) return "未知";
  const code = typeof verdict.code === "string" ? verdict.code.trim() : "";
  if (code !== "" && !CONFIDENCE_REPORTING_CODES.has(code)) {
    return "未知";
  }
  const conf = verdict.confidence;
  if (typeof conf !== "number" || !Number.isFinite(conf) || conf < 0 || conf > 1) {
    return "未知";
  }
  return `${Math.round(conf * 100)}%`;
}

export function formatJudgeUsageSummary(usage?: JudgeUsageView | null): {
  tokensKnown: boolean;
  tokensText: string;
  costText: string;
  callsText: string;
} {
  if (!usage) {
    return {
      tokensKnown: false,
      tokensText: "未知",
      costText: JUDGE_COST_UNKNOWN_TEXT,
      callsText: "未知",
    };
  }
  const reported =
    typeof usage.usage_reported_calls === "number" &&
    Number.isFinite(usage.usage_reported_calls)
      ? usage.usage_reported_calls
      : 0;
  const calls =
    typeof usage.calls === "number" && Number.isFinite(usage.calls) ? usage.calls : 0;
  const failures =
    typeof usage.failures === "number" && Number.isFinite(usage.failures) ? usage.failures : 0;
  const callsText = failures > 0 ? `${calls} 次（失败 ${failures}）` : `${calls} 次`;
  if (reported <= 0) {
    return {
      tokensKnown: false,
      tokensText: "未知",
      costText: JUDGE_COST_UNKNOWN_TEXT,
      callsText,
    };
  }
  const prompt = Number.isFinite(usage.prompt_tokens) ? usage.prompt_tokens : 0;
  const completion = Number.isFinite(usage.completion_tokens) ? usage.completion_tokens : 0;
  const total = prompt + completion;
  return {
    tokensKnown: true,
    tokensText: `${total.toLocaleString("en-US")} tok`,
    costText: JUDGE_COST_UNKNOWN_TEXT,
    callsText,
  };
}

export function validateJudgeForm(
  form: JudgeFormDraft,
  saved?: Pick<JudgeSettings, "base_url" | "key_set"> | null,
  options?: { requireKeyOnUrlChange?: boolean },
): { valid: boolean; errors: Record<string, string>; errorCode?: string } {
  const errors: Record<string, string> = {};
  let errorCode: string | undefined;
  const baseUrl = form.base_url.trim();
  const model = form.model.trim();
  const key = form.key.trim();
  const requireKey = options?.requireKeyOnUrlChange ?? true;

  if (!isJudgeProtocol(form.protocol.trim())) {
    errors.protocol = errorMessage("invalid_judge_protocol");
    errorCode = errorCode ?? "invalid_judge_protocol";
  }

  const parsedUrl = baseUrl ? parseValidJudgeBaseURL(baseUrl) : null;
  if (!baseUrl) {
    errors.base_url = "请填写接口地址";
    errorCode = errorCode ?? "invalid_judge_settings";
  } else if (!parsedUrl) {
    errors.base_url = "接口地址须为 HTTPS（本机回环可用 HTTP），且不能带账号或参数";
    errorCode = errorCode ?? "invalid_judge_url";
  } else if (judgePathHasEndpoint(parsedUrl.pathname)) {
    errors.base_url = errorMessage("judge_base_url_has_endpoint");
    errorCode = errorCode ?? "judge_base_url_has_endpoint";
  }

  if (!model) {
    errors.model = "请填写模型名称";
    errorCode = errorCode ?? "invalid_judge_settings";
  }

  if (
    !Number.isInteger(form.timeout_seconds) ||
    form.timeout_seconds < JUDGE_MIN_TIMEOUT_SECONDS ||
    form.timeout_seconds > JUDGE_MAX_TIMEOUT_SECONDS
  ) {
    errors.timeout_seconds = `单次超时须为 ${JUDGE_MIN_TIMEOUT_SECONDS}–${JUDGE_MAX_TIMEOUT_SECONDS} 秒的整数`;
    errorCode = errorCode ?? "invalid_judge_settings";
  }

  if (form.clear_key && key !== "") {
    errors.key = "不能同时填写新密钥并清除密钥，请选择一种操作";
    errorCode = errorCode ?? "invalid_secret_replacement";
  } else if (
    requireKey &&
    saved?.key_set &&
    !form.clear_key &&
    saved.base_url &&
    isJudgeBaseURLChanged(baseUrl, saved.base_url) &&
    key === ""
  ) {
    errors.key = "更换接口地址时须重新填写 API Key";
    errorCode = errorCode ?? "judge_key_required";
  }

  return { valid: Object.keys(errors).length === 0, errors, errorCode };
}

export function buildJudgePutPayload(form: JudgeFormDraft, enabled: boolean): JudgePutPayload {
  return {
    enabled,
    protocol: form.protocol.trim(),
    base_url: normalizeJudgeBaseURL(form.base_url),
    model: form.model.trim(),
    key: form.clear_key ? "" : form.key.trim(),
    clear_key: form.clear_key,
    timeout_seconds: form.timeout_seconds,
  };
}

export function buildJudgeTogglePayload(settings: JudgeSettings, enabled: boolean): JudgePutPayload {
  return buildJudgePutPayload(
    {
      protocol: settings.protocol ?? "",
      base_url: settings.base_url,
      model: settings.model,
      key: "",
      clear_key: false,
      timeout_seconds: settings.timeout_seconds,
    },
    enabled,
  );
}

export function buildJudgeTestPayload(form: JudgeFormDraft): JudgeTestPayload {
  return {
    protocol: form.protocol.trim(),
    base_url: normalizeJudgeBaseURL(form.base_url),
    model: form.model.trim(),
    key: form.clear_key ? "" : form.key.trim(),
    clear_key: form.clear_key,
    timeout_seconds: form.timeout_seconds,
  };
}

export function judgeHealthRowMeta(component?: JudgeHealthComponent | null): {
  badgeLabel: string;
  tone: "ok" | "bad" | "warn" | "neutral";
  reasonText: string | null;
} {
  const codeInfo = component?.code ? formatJudgeVerdictCode(component.code) : null;
  if (component?.state === "disabled") {
    return { badgeLabel: "未启用", tone: "neutral", reasonText: null };
  }
  if (component?.state === "ok") {
    return { badgeLabel: "在线", tone: "ok", reasonText: null };
  }
  if (component?.state === "failed") {
    return { badgeLabel: "异常", tone: "bad", reasonText: codeInfo ? codeInfo.label : null };
  }
  return { badgeLabel: "未知", tone: "warn", reasonText: codeInfo ? codeInfo.label : null };
}

export function judgeHealthCapsuleMeta(component?: JudgeHealthComponent | null): {
  visible: boolean;
  tone: "ok" | "bad" | "unknown";
  text: string;
  detail: string;
} {
  if (component?.state === "disabled") {
    return { visible: false, tone: "unknown", text: "", detail: "" };
  }
  const row = judgeHealthRowMeta(component);
  const text = `判断模型 ${row.badgeLabel}`;
  if (row.tone === "ok") {
    return {
      visible: true,
      tone: "ok",
      text,
      detail: component?.model ? `模型 ${component.model}` : "判断模型在线",
    };
  }
  if (row.tone === "bad") {
    return {
      visible: true,
      tone: "bad",
      text,
      detail: row.reasonText ?? "判断模型调用异常",
    };
  }
  return {
    visible: true,
    tone: "unknown",
    text,
    detail: row.reasonText ?? "判断模型状态未知",
  };
}

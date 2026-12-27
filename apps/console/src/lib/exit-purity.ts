export type AIReachStatus =
  | "reachable"
  | "geo_blocked"
  | "cf_challenge"
  | "unreachable"
  | "unknown";

export type ExitPurityRiskTone = "ok" | "warn" | "bad" | "neutral";

export type AIReachTone = "ok" | "warn" | "bad" | "neutral";

export interface ExitPurityResult {
  risk: string | null;
  type: string | null;
  udpOk: boolean | null;
  googleOk: boolean | null;
  openaiOk: boolean | null;
  claudeOk: boolean | null;
  ai: {
    openai: AIReachStatus;
    anthropic: AIReachStatus;
    gemini: AIReachStatus;
  };
  errors: string[];
  measuredAt: string | null;
  raw: unknown;
}

function asNonEmptyString(value: unknown): string | null {
  return typeof value === "string" && value.trim() !== "" ? value.trim() : null;
}

function asNullableBool(value: unknown): boolean | null {
  return typeof value === "boolean" ? value : null;
}

function asNonEmptyStringList(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  const out: string[] = [];
  for (const item of value) {
    const trimmed = asNonEmptyString(item);
    if (trimmed) out.push(trimmed);
  }
  return out;
}

/** 严格解析后端 AI 探测状态枚举；缺失或非法值一律归为 unknown，不从布尔字段推断。 */
export function parseAIReachStatus(value: unknown): AIReachStatus {
  switch (value) {
    case "reachable":
    case "geo_blocked":
    case "cf_challenge":
    case "unreachable":
    case "unknown":
      return value;
    default:
      return "unknown";
  }
}

export function aiReachBadge(status: unknown): {
  label: string;
  tone: AIReachTone;
  hint?: string;
} {
  switch (parseAIReachStatus(status)) {
    case "reachable":
      return { label: "可达", tone: "ok" };
    case "geo_blocked":
      return {
        label: "地区受限",
        tone: "bad",
        hint: "服务商按出口 IP 所在地区拒绝访问",
      };
    case "cf_challenge":
      return {
        label: "风控质询",
        tone: "warn",
        hint: "Cloudflare 要求人机验证，客户端可能被拦",
      };
    case "unreachable":
      return {
        label: "不可达",
        tone: "bad",
        hint: "连接失败或超时",
      };
    default:
      return { label: "未知", tone: "neutral" };
  }
}

export function exitPurityRiskBadge(risk?: string | null): {
  label: string;
  tone: ExitPurityRiskTone;
} {
  const trimmed = asNonEmptyString(risk);
  if (!trimmed) return { label: "未知", tone: "neutral" };
  const lower = trimmed.toLowerCase();
  if (
    lower.includes("高") ||
    lower.includes("high") ||
    lower.includes("severe") ||
    lower.includes("critical")
  ) {
    return { label: trimmed, tone: "bad" };
  }
  if (
    lower.includes("中") ||
    lower.includes("medium") ||
    lower.includes("moderate") ||
    lower.includes("warn")
  ) {
    return { label: trimmed, tone: "warn" };
  }
  if (lower.includes("低") || lower.includes("low")) {
    return { label: trimmed, tone: "ok" };
  }
  return { label: trimmed, tone: "neutral" };
}

export function parseExitPurity(raw: unknown): ExitPurityResult {
  const obj = raw && typeof raw === "object" && !Array.isArray(raw)
    ? (raw as Record<string, unknown>)
    : null;
  return {
    risk: asNonEmptyString(obj?.risk),
    type: asNonEmptyString(obj?.type),
    udpOk: asNullableBool(obj?.udp_ok),
    googleOk: asNullableBool(obj?.google_ok),
    openaiOk: asNullableBool(obj?.openai_ok),
    claudeOk: asNullableBool(obj?.claude_ok),
    ai: {
      openai: parseAIReachStatus(obj?.openai_status),
      anthropic: parseAIReachStatus(obj?.claude_status),
      gemini: parseAIReachStatus(obj?.google_status),
    },
    errors: asNonEmptyStringList(obj?.errors),
    measuredAt: asNonEmptyString(obj?.measured_at),
    raw,
  };
}

export function summarizePurityErrors(
  errors: readonly string[] | null | undefined,
  limit = 5,
): { visible: string[]; extra: number } {
  const list = asNonEmptyStringList(errors);
  const cap = Number.isInteger(limit) && limit > 0 ? limit : 5;
  if (list.length <= cap) return { visible: list, extra: 0 };
  return { visible: list.slice(0, cap), extra: list.length - cap };
}

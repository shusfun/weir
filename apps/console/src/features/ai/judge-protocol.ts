// 判断模型接口协议的唯一前端真源：有序枚举、协议联动元数据、地址规则、模型列表契约与草稿快照。
// JUDGE_PROTOCOLS 必须与 internal/center/judge_protocol.go 的 judgeProtocols 逐项同序一致（由同步测试校验）。

export const JUDGE_PROTOCOLS = [
  "openai_chat",
  "openai_responses",
  "anthropic",
  "gemini",
] as const;

export type JudgeProtocol = (typeof JUDGE_PROTOCOLS)[number];

export const DEFAULT_JUDGE_PROTOCOL: JudgeProtocol = "openai_chat";

export interface JudgeProtocolMeta {
  label: string;
  baseUrlPlaceholder: string;
  baseUrlHint: string;
  modelPlaceholder: string;
  keyPlaceholder: string;
}

export const JUDGE_PROTOCOL_META: Readonly<Record<JudgeProtocol, JudgeProtocolMeta>> = {
  openai_chat: {
    label: "OpenAI Chat Completions",
    baseUrlPlaceholder: "https://api.openai.com/v1",
    baseUrlHint: "/v1，自动拼 /chat/completions",
    modelPlaceholder: "gpt-4o-mini",
    keyPlaceholder: "sk-...",
  },
  openai_responses: {
    label: "OpenAI Responses",
    baseUrlPlaceholder: "https://api.openai.com/v1",
    baseUrlHint: "/v1，自动拼 /responses",
    modelPlaceholder: "gpt-4.1-mini",
    keyPlaceholder: "sk-...",
  },
  anthropic: {
    label: "Anthropic Messages",
    baseUrlPlaceholder: "https://api.anthropic.com/v1",
    baseUrlHint: "/v1，自动拼 /messages",
    modelPlaceholder: "claude-haiku-4-5",
    keyPlaceholder: "sk-ant-...",
  },
  gemini: {
    label: "Google Gemini",
    baseUrlPlaceholder: "https://generativelanguage.googleapis.com/v1beta",
    baseUrlHint: "/v1beta，拼 /models/<模型>:generateContent",
    modelPlaceholder: "gemini-2.5-flash",
    keyPlaceholder: "AIza...",
  },
};

export interface JudgeModelItem {
  id: string;
  name?: string;
}

export interface JudgeModelsResponse {
  models: JudgeModelItem[];
  truncated?: boolean;
}

export interface JudgeModelsPayload {
  protocol: string;
  base_url: string;
  key: string;
  clear_key: boolean;
}

export interface JudgeDraftSnapshot {
  protocol: string;
  base_url: string;
  model: string;
  has_key: boolean;
  clear_key: boolean;
  timeout_seconds: number;
}

export function isJudgeProtocol(raw: unknown): raw is JudgeProtocol {
  return (
    typeof raw === "string" &&
    (JUDGE_PROTOCOLS as readonly string[]).includes(raw)
  );
}

export function getJudgeProtocolMeta(raw: unknown): JudgeProtocolMeta | null {
  return isJudgeProtocol(raw) ? JUDGE_PROTOCOL_META[raw] : null;
}

// 未配置的新增态默认 openai_chat；已存配置若 protocol 为空或不在枚举内，保留为空串要求管理员重选，不静默兜底。
export function resolveJudgeProtocolInput(settings: {
  protocol?: string | null;
  base_url?: string | null;
  model?: string | null;
  key_set?: boolean;
}): JudgeProtocol | "" {
  const raw = typeof settings.protocol === "string" ? settings.protocol.trim() : "";
  if (isJudgeProtocol(raw)) return raw;
  const configured = Boolean(
    settings.base_url?.trim() || settings.model?.trim() || settings.key_set,
  );
  if (!configured && raw === "") return DEFAULT_JUDGE_PROTOCOL;
  return "";
}

export function isJudgeLoopbackHost(hostname: string): boolean {
  const host = hostname.toLowerCase().replace(/^\[|\]$/g, "");
  return (
    host === "localhost" ||
    /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(host) ||
    host === "::1"
  );
}

export function normalizeJudgeBaseURL(raw: string): string {
  return raw.trim().replace(/\/+$/, "");
}

export function isJudgeBaseURLChanged(
  nextUrl: string,
  savedUrl?: string | null,
): boolean {
  const prev = normalizeJudgeBaseURL(savedUrl ?? "");
  if (!prev) return false;
  return normalizeJudgeBaseURL(nextUrl) !== prev;
}

export function parseValidJudgeBaseURL(raw: string): URL | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  const protocol = parsed.protocol.toLowerCase();
  const validProto =
    protocol === "https:" || (protocol === "http:" && isJudgeLoopbackHost(parsed.hostname));
  if (!validProto || parsed.username || parsed.password || parsed.search || parsed.hash) {
    return null;
  }
  return parsed;
}

// 必须与 internal/center/judge_client.go 的 judgePathHasEndpoint 逐项一致（由同步测试校验）。
export const JUDGE_ENDPOINT_SUBSTRING = ":generateContent";
export const JUDGE_ENDPOINT_SUFFIXES = [
  "/chat/completions",
  "/responses",
  "/messages",
  "/models",
] as const;

export function judgePathHasEndpoint(pathname: string): boolean {
  const path = pathname.replace(/\/+$/, "");
  if (path.includes(JUDGE_ENDPOINT_SUBSTRING)) return true;
  return JUDGE_ENDPOINT_SUFFIXES.some((suffix) => path.endsWith(suffix));
}

export function isValidJudgeBaseURL(raw: string): boolean {
  const parsed = parseValidJudgeBaseURL(raw);
  return parsed !== null && !judgePathHasEndpoint(parsed.pathname);
}

export function isJudgeLoopbackURL(raw: string): boolean {
  const parsed = parseValidJudgeBaseURL(raw);
  return parsed !== null && isJudgeLoopbackHost(parsed.hostname);
}

export function buildJudgeModelsPayload(form: {
  protocol: string;
  base_url: string;
  key: string;
  clear_key: boolean;
}): JudgeModelsPayload {
  return {
    protocol: form.protocol.trim(),
    base_url: normalizeJudgeBaseURL(form.base_url),
    key: form.clear_key ? "" : form.key.trim(),
    clear_key: form.clear_key,
  };
}

// 仅记录 Key 是否非空（has_key），不保存 Key 原文，用于判断保存的 payload 是否与最近试判草稿一致。
export function judgeDraftSnapshot(form: {
  protocol: string;
  base_url: string;
  model: string;
  key: string;
  clear_key: boolean;
  timeout_seconds: number;
}): JudgeDraftSnapshot {
  return {
    protocol: form.protocol.trim(),
    base_url: normalizeJudgeBaseURL(form.base_url),
    model: form.model.trim(),
    has_key: form.clear_key ? false : form.key.trim() !== "",
    clear_key: form.clear_key,
    timeout_seconds: form.timeout_seconds,
  };
}

export function isSameJudgeDraftSnapshot(
  a: JudgeDraftSnapshot | null,
  b: JudgeDraftSnapshot,
): boolean {
  if (!a) return false;
  return (
    a.protocol === b.protocol &&
    a.base_url === b.base_url &&
    a.model === b.model &&
    a.has_key === b.has_key &&
    a.clear_key === b.clear_key &&
    a.timeout_seconds === b.timeout_seconds
  );
}

// 拆分提示文案里的 URL 路径片段（如 /v1beta、/models/<模型>:generateContent），供视图层用 whitespace-nowrap 包裹避免断行。
export function splitJudgeHintSegments(text: string): Array<{ text: string; isCode: boolean }> {
  const re = /\/[^\s，,。；;]+/g;
  const out: Array<{ text: string; isCode: boolean }> = [];
  let last = 0;
  for (const match of text.matchAll(re)) {
    const start = match.index ?? 0;
    if (start > last) out.push({ text: text.slice(last, start), isCode: false });
    out.push({ text: match[0], isCode: true });
    last = start + match[0].length;
  }
  if (last < text.length) out.push({ text: text.slice(last), isCode: false });
  return out;
}

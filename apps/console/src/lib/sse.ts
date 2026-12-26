// SSE 帧 JSON 解析容错：避免单帧残缺 JSON 抛出未捕获 SyntaxError 中断后续处理或跳过 heardAt 更新。
let parseErrors = 0;

export function getSSEParseErrors(): number {
  return parseErrors;
}

export function parseEventJson<T = unknown>(raw: unknown): T | null {
  if (typeof raw !== "string" || !raw) {
    parseErrors++;
    return null;
  }
  try {
    return JSON.parse(raw) as T;
  } catch {
    parseErrors++;
    return null;
  }
}

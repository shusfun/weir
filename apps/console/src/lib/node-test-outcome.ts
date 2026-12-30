// 节点详情页「最近实测」卡的状态文案、原因与色调判定（零运行时依赖，供 node --test 直接导入校验）。

export interface NodeTestOutcomeInput {
  busy?: boolean;
  directBusy?: boolean;
  directError?: string;
  error?: string;
  result?: {
    status?: string;
    at?: string;
    location?: string;
    why?: string;
  } | null;
  masked?: boolean;
  maskText?: (text: string, masked: boolean) => string;
  formatTime?: (at: string) => string;
}

export interface NodeTestOutcome {
  rawErr: string;
  isBusy: boolean;
  isTimeout: boolean;
  isError: boolean;
  isFailedOrError: boolean;
  isPassed: boolean;
  headText: string;
  headClass: string;
  showReason: boolean;
  reasonText: string;
  reasonTone: string;
  dotFill: string;
}

const TIMEOUT_PATTERN = /超时|timeout|timed_out|deadline/i;

function defaultFormatTime(at: string): string {
  return new Date(at).toLocaleTimeString("zh-CN", {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

export function resolveNodeTestOutcome(input: NodeTestOutcomeInput): NodeTestOutcome {
  const t = input.result ?? undefined;
  const rawErr = input.directError || input.error || "";
  const rawWhy = rawErr || t?.why || "";
  const isTimeout = TIMEOUT_PATTERN.test(rawWhy);
  const isBusy = Boolean(input.directBusy || input.busy || t?.status === "running");
  const isError = Boolean(rawErr);
  const isFailedOrError = Boolean(rawErr || t?.status === "failed");
  const isPassed = t?.status === "passed" && !rawErr;

  let headText: string;
  if (isBusy) {
    headText = "正在实测…";
  } else if (rawErr) {
    headText = isTimeout ? "本次实测：超时" : "本次实测：失败";
  } else if (t?.status === "unknown") {
    headText = isTimeout ? "本次实测：超时" : "本次实测：未知";
  } else if (t) {
    const fmtTime = input.formatTime ?? defaultFormatTime;
    const where = t.location === "gate" ? "在 VPS 上" : "在中心";
    headText = `${fmtTime(t.at ?? "")} · ${where}`;
  } else {
    headText = "还没有实测";
  }

  const showReason = Boolean(rawErr || t?.status === "unknown" || t?.status === "failed");
  const maskText = input.maskText ?? ((text: string) => text);
  const reasonText = showReason ? maskText(rawWhy || "未返回原因", Boolean(input.masked)) : "";
  const reasonTone = isFailedOrError ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-warn-ink)]";
  const headClass = isError ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-ink-3)]";
  const dotFill = isFailedOrError ? "var(--weir-bad)" : "var(--weir-dot-line)";

  return {
    rawErr,
    isBusy,
    isTimeout,
    isError,
    isFailedOrError,
    isPassed,
    headText,
    headClass,
    showReason,
    reasonText,
    reasonTone,
    dotFill,
  };
}

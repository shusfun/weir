import type { Gate } from "./core";
import type { GateRestartWindow, RestartWindowSettings } from "./restart-window";

export const RESTART_WINDOW_MIN_WAIT_MINUTES = 1;
export const RESTART_WINDOW_MAX_WAIT_MINUTES = 240;
export const RESTART_WINDOW_MIN_THRESHOLD = 0;
export const RESTART_WINDOW_MAX_THRESHOLD = 100000;

export type RestartThresholdMode = "auto" | "fixed";

export interface RestartWindowFormValue {
  enabled: boolean;
  maxWaitMinutes: string;
  thresholdMode: RestartThresholdMode;
  threshold: string;
}

export interface RestartWindowFormErrors {
  maxWaitMinutes: string;
  threshold: string;
}

export type GateWithRestartWindow = Pick<Gate, "id" | "name" | "status" | "state"> & {
  restart_window?: GateRestartWindow | null;
};

export type RestartWindowRowState = {
  text: string;
  tone?: "plain" | "warn" | "bad" | "ok";
};

function parseStrictNonNegativeInt(raw: string): number | null {
  const trimmed = raw.trim();
  if (!trimmed || !/^\d+$/.test(trimmed)) return null;
  const num = Number(trimmed);
  if (!Number.isSafeInteger(num)) return null;
  return num;
}

/** 将后端重启等待窗口设置转为受控表单值；threshold 为 null 时映射为自动模式，不回填 0。 */
export function restartWindowSettingsToForm(settings: RestartWindowSettings): RestartWindowFormValue {
  const isFixed =
    typeof settings.threshold === "number" && Number.isFinite(settings.threshold);
  return {
    enabled: Boolean(settings.enabled),
    maxWaitMinutes:
      typeof settings.max_wait_minutes === "number" && Number.isFinite(settings.max_wait_minutes)
        ? String(settings.max_wait_minutes)
        : "",
    thresholdMode: isFixed ? "fixed" : "auto",
    threshold: isFixed ? String(settings.threshold) : "",
  };
}

export function validateRestartWindowForm(form: RestartWindowFormValue): RestartWindowFormErrors {
  let maxWaitMinutes = "";
  const rawWait = form.maxWaitMinutes.trim();
  if (!rawWait) {
    maxWaitMinutes = "请输入最长等待分钟数";
  } else {
    const parsedWait = parseStrictNonNegativeInt(rawWait);
    if (parsedWait === null) {
      maxWaitMinutes = `最长等待须为 ${RESTART_WINDOW_MIN_WAIT_MINUTES}–${RESTART_WINDOW_MAX_WAIT_MINUTES} 之间的整数`;
    } else if (
      parsedWait < RESTART_WINDOW_MIN_WAIT_MINUTES ||
      parsedWait > RESTART_WINDOW_MAX_WAIT_MINUTES
    ) {
      maxWaitMinutes = `最长等待须在 ${RESTART_WINDOW_MIN_WAIT_MINUTES}–${RESTART_WINDOW_MAX_WAIT_MINUTES} 分钟之间`;
    }
  }

  let threshold = "";
  if (form.thresholdMode === "fixed") {
    const rawThreshold = form.threshold.trim();
    if (!rawThreshold) {
      threshold = "请输入固定连接数阈值";
    } else {
      const parsedThreshold = parseStrictNonNegativeInt(rawThreshold);
      if (parsedThreshold === null) {
        threshold = `固定连接数须为 ${RESTART_WINDOW_MIN_THRESHOLD}–${RESTART_WINDOW_MAX_THRESHOLD} 之间的整数`;
      } else if (
        parsedThreshold < RESTART_WINDOW_MIN_THRESHOLD ||
        parsedThreshold > RESTART_WINDOW_MAX_THRESHOLD
      ) {
        threshold = `固定连接数须在 ${RESTART_WINDOW_MIN_THRESHOLD}–${RESTART_WINDOW_MAX_THRESHOLD} 之间`;
      }
    }
  }

  return { maxWaitMinutes, threshold };
}

export function hasRestartWindowFormErrors(errors: RestartWindowFormErrors): boolean {
  return Boolean(errors.maxWaitMinutes || errors.threshold);
}

/** 将表单值校验并转换为后端 PUT 请求体；自动模式强制提交 threshold: null。 */
export function restartWindowFormToSettings(form: RestartWindowFormValue): RestartWindowSettings {
  const errors = validateRestartWindowForm(form);
  if (errors.maxWaitMinutes) throw new Error(errors.maxWaitMinutes);
  if (errors.threshold) throw new Error(errors.threshold);
  const maxWaitMinutes = parseStrictNonNegativeInt(form.maxWaitMinutes);
  if (maxWaitMinutes === null) {
    throw new Error(`最长等待须在 ${RESTART_WINDOW_MIN_WAIT_MINUTES}–${RESTART_WINDOW_MAX_WAIT_MINUTES} 分钟之间`);
  }
  const threshold =
    form.thresholdMode === "auto" ? null : parseStrictNonNegativeInt(form.threshold);
  if (form.thresholdMode === "fixed" && threshold === null) {
    throw new Error(`固定连接数须在 ${RESTART_WINDOW_MIN_THRESHOLD}–${RESTART_WINDOW_MAX_THRESHOLD} 之间`);
  }
  return {
    enabled: Boolean(form.enabled),
    max_wait_minutes: maxWaitMinutes,
    threshold,
  };
}

export function isPendingRestartWindowGate(
  gate: GateWithRestartWindow,
): gate is GateWithRestartWindow & { restart_window: GateRestartWindow } {
  return gate.status === "active" && gate.state === "pending" && gate.restart_window != null;
}

export function getPendingRestartWindowGates<T extends GateWithRestartWindow>(
  gates: readonly T[] | undefined | null,
): Array<T & { restart_window: GateRestartWindow }> {
  if (!Array.isArray(gates)) return [];
  return gates.filter((g): g is T & { restart_window: GateRestartWindow } => isPendingRestartWindowGate(g));
}

export function formatRestartWindowSummary(
  settings: RestartWindowSettings,
  pendingCount: number | null,
): RestartWindowRowState {
  if (!settings.enabled) {
    return { text: "立即下发", tone: "plain" };
  }
  const waitText =
    typeof settings.max_wait_minutes === "number" && Number.isFinite(settings.max_wait_minutes)
      ? String(settings.max_wait_minutes)
      : "未知";
  const base = `等待低峰，最长 ${waitText} 分钟`;
  if (pendingCount === null || !Number.isInteger(pendingCount) || pendingCount < 0) {
    return { text: `${base} · 待生效台数未知`, tone: "plain" };
  }
  if (pendingCount === 0) {
    return { text: `${base} · 0 台待生效`, tone: "plain" };
  }
  return { text: `${base} · ${pendingCount} 台待生效`, tone: "warn" };
}

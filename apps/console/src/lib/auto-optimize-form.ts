// 自优化护栏设置表单的值类型、范围常量、互转与校验。
import { ApiError, clause } from "../api";
import {
  isAutoOptimizeMode,
  type AutoOptimizeMode,
  type AutoOptimizeSettings,
} from "./auto-optimize";

export interface AutoOptimizeFormValue {
  mode: AutoOptimizeMode | "";
  hourlyLimit: string;
  targetCooldownMinutes: string;
  circuitThreshold: string;
  minIndependentGates: string;
}

export interface AutoOptimizeFormErrors {
  mode: string;
  hourlyLimit: string;
  targetCooldownMinutes: string;
  circuitThreshold: string;
  minIndependentGates: string;
}

export const AUTO_OPTIMIZE_HOURLY_MIN = 1;
export const AUTO_OPTIMIZE_HOURLY_MAX = 10;
export const AUTO_OPTIMIZE_COOLDOWN_MIN = 5;
export const AUTO_OPTIMIZE_COOLDOWN_MAX = 1440;
export const AUTO_OPTIMIZE_CIRCUIT_MIN = 1;
export const AUTO_OPTIMIZE_CIRCUIT_MAX = 10;
export const AUTO_OPTIMIZE_MIN_GATES_MIN = 1;
export const AUTO_OPTIMIZE_MIN_GATES_MAX = 10;

const AUTO_OPTIMIZE_FIELD_NAMES = new Set([
  "mode",
  "hourly_limit",
  "target_cooldown_minutes",
  "circuit_threshold",
  "min_independent_gates",
]);

export function resolveAutoOptimizeServerField(
  extra?: Record<string, unknown>,
): string | undefined {
  const field = extra?.field;
  return typeof field === "string" && AUTO_OPTIMIZE_FIELD_NAMES.has(field)
    ? field
    : undefined;
}

export async function saveAutoOptimizeSettingsWithConflictRefresh({
  save,
  refetch,
  onRefreshed,
  onConflict,
}: {
  save: () => Promise<AutoOptimizeSettings>;
  refetch: () => Promise<AutoOptimizeSettings>;
  onRefreshed: (fresh: AutoOptimizeSettings) => void | Promise<void>;
  onConflict?: (notice: string) => void;
}): Promise<AutoOptimizeSettings> {
  try {
    return await save();
  } catch (err) {
    if (
      err instanceof ApiError &&
      err.status === 409 &&
      err.code === "auto_optimize_conflict"
    ) {
      let msg = "设置已被别人改过，已重新读取";
      try {
        const fresh = await refetch();
        await onRefreshed(fresh);
      } catch (refreshErr) {
        msg = `设置已被别人改过，自动重新读取失败：${clause(refreshErr)}`;
      }
      onConflict?.(msg);
    }
    throw err;
  }
}

function parseStrictInt(raw: string): number | null {
  const trimmed = raw.trim();
  if (!trimmed || !/^\d+$/.test(trimmed)) return null;
  const num = Number(trimmed);
  return Number.isSafeInteger(num) ? num : null;
}

function validateIntRange(
  raw: string,
  label: string,
  min: number,
  max: number,
): string {
  const trimmed = raw.trim();
  if (!trimmed) return `请输入${label}`;
  const value = parseStrictInt(trimmed);
  if (value === null) return `${label}须为 ${min}–${max} 之间的整数`;
  if (value < min || value > max) return `${label}须在 ${min}–${max} 之间`;
  return "";
}

export function autoOptimizeSettingsToForm(
  settings: AutoOptimizeSettings,
): AutoOptimizeFormValue {
  return {
    mode: isAutoOptimizeMode(settings.mode) ? settings.mode : "",
    hourlyLimit: Number.isFinite(settings.hourly_limit)
      ? String(settings.hourly_limit)
      : "",
    targetCooldownMinutes: Number.isFinite(settings.target_cooldown_minutes)
      ? String(settings.target_cooldown_minutes)
      : "",
    circuitThreshold: Number.isFinite(settings.circuit_threshold)
      ? String(settings.circuit_threshold)
      : "",
    minIndependentGates: Number.isFinite(settings.min_independent_gates)
      ? String(settings.min_independent_gates)
      : "",
  };
}

export function validateAutoOptimizeForm(
  form: AutoOptimizeFormValue,
): AutoOptimizeFormErrors {
  const mode = isAutoOptimizeMode(form.mode) ? "" : "请选择有效的运行模式";
  return {
    mode,
    hourlyLimit: validateIntRange(
      form.hourlyLimit,
      "每小时上限",
      AUTO_OPTIMIZE_HOURLY_MIN,
      AUTO_OPTIMIZE_HOURLY_MAX,
    ),
    targetCooldownMinutes: validateIntRange(
      form.targetCooldownMinutes,
      "单目标冷却",
      AUTO_OPTIMIZE_COOLDOWN_MIN,
      AUTO_OPTIMIZE_COOLDOWN_MAX,
    ),
    circuitThreshold: validateIntRange(
      form.circuitThreshold,
      "连续失败熔断阈值",
      AUTO_OPTIMIZE_CIRCUIT_MIN,
      AUTO_OPTIMIZE_CIRCUIT_MAX,
    ),
    minIndependentGates: validateIntRange(
      form.minIndependentGates,
      "池最少独立 VPS",
      AUTO_OPTIMIZE_MIN_GATES_MIN,
      AUTO_OPTIMIZE_MIN_GATES_MAX,
    ),
  };
}

export function hasAutoOptimizeFormErrors(
  errors: AutoOptimizeFormErrors,
): boolean {
  return Boolean(
    errors.mode ||
    errors.hourlyLimit ||
    errors.targetCooldownMinutes ||
    errors.circuitThreshold ||
    errors.minIndependentGates,
  );
}

export function autoOptimizeFormToSettings(
  form: AutoOptimizeFormValue,
  revision: string,
): AutoOptimizeSettings {
  const errors = validateAutoOptimizeForm(form);
  const firstError =
    errors.mode ||
    errors.hourlyLimit ||
    errors.targetCooldownMinutes ||
    errors.circuitThreshold ||
    errors.minIndependentGates;
  if (firstError) throw new Error(firstError);
  if (!isAutoOptimizeMode(form.mode)) throw new Error("请选择有效的运行模式");
  return {
    mode: form.mode,
    hourly_limit: parseStrictInt(form.hourlyLimit)!,
    target_cooldown_minutes: parseStrictInt(form.targetCooldownMinutes)!,
    circuit_threshold: parseStrictInt(form.circuitThreshold)!,
    min_independent_gates: parseStrictInt(form.minIndependentGates)!,
    revision,
  };
}

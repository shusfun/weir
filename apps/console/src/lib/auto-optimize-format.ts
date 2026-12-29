// 自优化状态元信息、24 小时统计与格式化纯函数。
import {
  STEP_UNMEASURED_TOOLTIP,
  isAutoOptimizeMode,
  isAutoOptimizeRunStatus,
  type AutoOptimizeCircuitState,
  type AutoOptimizeCountItem,
  type AutoOptimizeCounts24h,
  type AutoOptimizeCountsSummary,
  type AutoOptimizeMode,
  type AutoOptimizeOverviewResponse,
  type AutoOptimizeRowState,
  type AutoOptimizeRun,
  type AutoOptimizeRunFilter,
  type AutoOptimizeRunStatus,
  type AutoOptimizeSettings,
  type AutoOptimizeStep,
  type AutoOptimizeTone,
  type ParsedAutoOptimizeTarget,
  type PoolGroupCount,
} from "./auto-optimize";

const AUTO_OPTIMIZE_MODE_LABELS: Record<AutoOptimizeMode, string> = {
  off: "关闭",
  shadow: "影子",
  auto: "自动",
};

const AUTO_OPTIMIZE_STATUS_META: Record<
  AutoOptimizeRunStatus,
  { label: string; tone: AutoOptimizeTone }
> = {
  shadow_recorded: { label: "影子记录", tone: "neutral" },
  blocked: { label: "已拦下", tone: "warn" },
  applied: { label: "已执行", tone: "ok" },
  rolled_back: { label: "已回退", tone: "bad" },
  rollback_failed: { label: "回退失败", tone: "bad" },
  revoking: { label: "撤销中", tone: "info" },
  revoked: { label: "已撤销", tone: "neutral" },
  revoke_failed: { label: "撤销失败", tone: "bad" },
};

// 筛选规则：revoking / revoke_failed 属于「已执行」后的撤销流程，不归入「回退」（rolled_back / rollback_failed）。
const AUTO_OPTIMIZE_STATUS_FILTER: Record<
  AutoOptimizeRunStatus,
  Exclude<AutoOptimizeRunFilter, "all">
> = {
  shadow_recorded: "shadow",
  blocked: "blocked",
  applied: "executed",
  rolled_back: "rollback",
  rollback_failed: "rollback",
  revoking: "executed",
  revoked: "executed",
  revoke_failed: "executed",
};

export function autoOptimizeModeLabel(mode?: string | null): string {
  return isAutoOptimizeMode(mode) ? AUTO_OPTIMIZE_MODE_LABELS[mode] : "未知";
}

export function autoOptimizeStatusMeta(status?: string | null): {
  label: string;
  tone: AutoOptimizeTone;
} {
  return isAutoOptimizeRunStatus(status)
    ? AUTO_OPTIMIZE_STATUS_META[status]
    : { label: "未知", tone: "neutral" };
}

export function autoOptimizePendingDraftsText(
  count: number | null | undefined,
): string {
  if (typeof count !== "number" || !Number.isInteger(count) || count < 0) {
    return "未知";
  }
  return `${count} 份`;
}

export function autoOptimizeMinGatesText(
  minGates: number | null | undefined,
  fallback?: number | null,
): string {
  if (typeof minGates === "number" && Number.isFinite(minGates)) {
    return String(minGates);
  }
  if (typeof fallback === "number" && Number.isFinite(fallback)) {
    return String(fallback);
  }
  return "未知";
}

export function autoOptimizeModeDisplay(
  mode: string | null | undefined,
  settingsError?: string | null,
) {
  const known = isAutoOptimizeMode(mode);
  return {
    label: known ? AUTO_OPTIMIZE_MODE_LABELS[mode] : "未知",
    tone: known && mode === "auto" ? ("info" as const) : ("neutral" as const),
    unknown: !known,
    error: settingsError?.trim() || "",
  };
}

export function autoOptimizeCircuitDisplay(
  circuit: AutoOptimizeCircuitState | null | undefined,
  circuitError?: string | null,
) {
  const error = circuitError?.trim() || "";
  if (!circuit || typeof circuit.open !== "boolean") {
    return {
      status: "unknown" as const,
      label: "未知",
      tone: "neutral" as const,
      lamp: "unknown" as const,
      error,
    };
  }
  if (circuit.open) {
    return {
      status: "open" as const,
      label: "熔断中",
      tone: "bad" as const,
      lamp: "bad" as const,
      error,
    };
  }
  return {
    status: "closed" as const,
    label: "未熔断",
    tone: "neutral" as const,
    lamp: "ok" as const,
    error,
  };
}

export function isPoolsUnknown(
  pools: PoolGroupCount[] | null | undefined,
): boolean {
  return !Array.isArray(pools);
}

export function formatPoolCount(value: number | null | undefined): string {
  return typeof value === "number" && Number.isFinite(value)
    ? String(value)
    : "未知";
}

export function describeAutoOptimizeOverview(
  data: AutoOptimizeOverviewResponse,
) {
  const runsUnknown = data.runs == null;
  const poolsUnknown = isPoolsUnknown(data.pools);
  return {
    mode: autoOptimizeModeDisplay(data.mode, data.settings_error),
    minIndependentGatesText: autoOptimizeMinGatesText(
      data.min_independent_gates,
    ),
    settingsError: data.settings_error?.trim() || "",
    poolsUnknown,
    pools: Array.isArray(data.pools) ? data.pools : [],
    poolsError: data.pools_error?.trim() || "",
    circuit: autoOptimizeCircuitDisplay(data.circuit, data.circuit_error),
    runsUnknown,
    shadowRuns: data.runs?.shadow ?? null,
    executedRuns: data.runs?.executed ?? null,
    runsError: data.runs_error?.trim() || "",
    counts: data.counts_24h,
    pendingDraftsText: autoOptimizePendingDraftsText(data.pending_drafts),
    pendingDraftsError: data.pending_drafts_error?.trim() || "",
  };
}

function asNonNegativeInt(value: unknown): number | null {
  return typeof value === "number" && Number.isInteger(value) && value >= 0
    ? value
    : null;
}

export function summarizeAutoOptimizeCounts24h(
  counts?: AutoOptimizeCounts24h | null,
): AutoOptimizeCountsSummary {
  if (!counts) {
    return {
      shadow: null,
      executed: null,
      rolledBack: null,
      blocked: null,
      revokeFailed: null,
      revoking: null,
      revoked: null,
      unknown: null,
    };
  }
  const rolledBackOnly = asNonNegativeInt(counts.rolled_back);
  const rollbackFailed = asNonNegativeInt(counts.rollback_failed);
  return {
    shadow: asNonNegativeInt(counts.shadow),
    executed: asNonNegativeInt(counts.applied),
    rolledBack:
      rolledBackOnly !== null && rollbackFailed !== null
        ? rolledBackOnly + rollbackFailed
        : null,
    blocked: asNonNegativeInt(counts.blocked),
    revokeFailed: asNonNegativeInt(counts.revoke_failed),
    revoking: asNonNegativeInt(counts.revoking),
    revoked: asNonNegativeInt(counts.revoked),
    unknown: asNonNegativeInt(counts.unknown),
  };
}

export function autoOptimizeCounts24hItems(
  counts?: AutoOptimizeCounts24h | null,
): AutoOptimizeCountItem[] {
  const s = summarizeAutoOptimizeCounts24h(counts);
  const toItem = (
    label: string,
    value: number | null,
  ): AutoOptimizeCountItem => ({
    label,
    value,
    text: `${label} ${value === null ? "未知" : value}`,
  });
  const items = [
    toItem("影子", s.shadow),
    toItem("执行", s.executed),
    toItem("回退", s.rolledBack),
    toItem("拦下", s.blocked),
    toItem("撤销失败", s.revokeFailed),
  ];
  const conditional = [
    ["撤销中", s.revoking],
    ["已撤销", s.revoked],
    ["未知状态", s.unknown],
  ] as const;
  for (const [label, value] of conditional) {
    if (value === null || value > 0) items.push(toItem(label, value));
  }
  return items;
}

export function formatAutoOptimizeCounts24h(
  counts?: AutoOptimizeCounts24h | null,
): string {
  return autoOptimizeCounts24hItems(counts)
    .map((item) => item.text)
    .join(" · ");
}

export function filterAutoOptimizeRuns(
  runs: readonly AutoOptimizeRun[] | null | undefined,
  filter: AutoOptimizeRunFilter,
): AutoOptimizeRun[] {
  if (!Array.isArray(runs)) return [];
  const list: readonly AutoOptimizeRun[] = runs;
  switch (filter) {
    case "all":
      return [...list];
    case "shadow":
      return list.filter(
        (r) =>
          r.mode === "shadow" ||
          (isAutoOptimizeRunStatus(r.status) &&
            AUTO_OPTIMIZE_STATUS_FILTER[r.status] === "shadow"),
      );
    case "executed":
    case "rollback":
    case "blocked":
      return list.filter(
        (r) =>
          isAutoOptimizeRunStatus(r.status) &&
          AUTO_OPTIMIZE_STATUS_FILTER[r.status] === filter,
      );
    default:
      return [...list];
  }
}

export function parseAutoOptimizeTarget(
  target?: string | null,
): ParsedAutoOptimizeTarget {
  const trimmed = typeof target === "string" ? target.trim() : "";
  if (!trimmed) {
    return { kind: "unknown", text: "未知" };
  }
  const match = /^(gate|node):([1-9]\d*)$/.exec(trimmed);
  if (match) {
    const id = Number(match[2]);
    if (Number.isSafeInteger(id) && id > 0) {
      return { kind: "object", ref: { type: match[1] as "gate" | "node", id } };
    }
  }
  return { kind: "text", text: trimmed };
}

export function stepVerificationMeta(
  step?: Pick<AutoOptimizeStep, "verified"> | null,
): {
  label: string;
  tone: "ok" | "neutral";
  tooltip?: string;
} {
  if (step?.verified === "measured") {
    return { label: "已实测", tone: "ok" };
  }
  if (step?.verified === "unmeasured") {
    return {
      label: "未实测",
      tone: "neutral",
      tooltip: STEP_UNMEASURED_TOOLTIP,
    };
  }
  return { label: "未知", tone: "neutral" };
}

export function stepVerificationLabel(
  step?: Pick<AutoOptimizeStep, "verified"> | null,
): string {
  return stepVerificationMeta(step).label;
}

export function stepKindLabel(
  step?: Pick<AutoOptimizeStep, "action" | "title" | "verified"> | null,
): string {
  if (step?.action === "edge.pool.adopt_candidate") {
    // 实测与否由旁边的 AutoOptimizeStepBadge 表达，这里只给动作名，避免同一状态出现两次。
    if (step.verified === "unmeasured") return "shadow 采纳";
    if (step.verified === "measured") return "晋升";
  }
  return step?.title?.trim() || step?.action?.trim() || "未知";
}

export function formatAutoOptimizeStepTitles(
  steps?: readonly AutoOptimizeStep[] | null,
): string {
  if (!Array.isArray(steps)) return "未知";
  if (steps.length === 0) return "无步骤";
  const titles = steps
    .map((step) => step.title?.trim() || step.action?.trim() || "")
    .filter(Boolean);
  return titles.length > 0 ? titles.join(" · ") : "未知";
}

export function formatAutoOptimizeSettingsSummary(
  settings: Pick<AutoOptimizeSettings, "mode">,
  circuit?: Pick<AutoOptimizeCircuitState, "open"> | null,
): AutoOptimizeRowState {
  const modeLabel = autoOptimizeModeLabel(settings.mode);
  if (circuit?.open) {
    return { text: `熔断中 · ${modeLabel}`, tone: "bad" };
  }
  const summaryByMode: Record<AutoOptimizeMode, AutoOptimizeRowState> = {
    auto: { text: "自动执行", tone: "warn" },
    shadow: { text: "影子模式", tone: "plain" },
    off: { text: "关闭", tone: "plain" },
  };
  return isAutoOptimizeMode(settings.mode)
    ? summaryByMode[settings.mode]
    : { text: "未知", tone: "plain" };
}

// 分段占比条：上方彩色轨道按 widthPct 分配（钳制到 0–100），下方三列图例卡显示数值与百分比。
// 缺失值统一显示「未知」不落 0；图例文字允许换行不省略截断；色调统一映射 --weir-* 语义变量。
import type { ComponentProps, JSX, ReactNode } from "react";
import { cn } from "cn";

export type BreakdownTone = "accent" | "ok" | "warn" | "bad" | "neutral";

export interface BreakdownSegmentItem {
  key: string;
  label: string;
  shortLabel?: string;
  tone: BreakdownTone;
  value?: string | null;
  pct?: number | null;
  widthPct: number;
}

export interface BreakdownBarProps extends Omit<ComponentProps<"div">, "children"> {
  segments: readonly BreakdownSegmentItem[];
  allZero?: boolean;
  emptyText?: string;
  note?: ReactNode;
  ariaLabel?: string;
}

const toneBgClass: Record<BreakdownTone, string> = {
  accent: "bg-[var(--weir-accent)]",
  ok: "bg-[var(--weir-ok)]",
  warn: "bg-[var(--weir-warn)]",
  bad: "bg-[var(--weir-bad)]",
  neutral: "bg-[var(--weir-ink-3)]",
};

function clampPct(value: number): number {
  if (typeof value !== "number" || !Number.isFinite(value)) return 0;
  return Math.min(100, Math.max(0, value));
}

function formatPct(pct: number | null | undefined): string {
  return typeof pct === "number" && Number.isFinite(pct) ? `${pct.toFixed(1)}%` : "未知";
}

function formatValue(value: string | null | undefined): string {
  return value == null || value === "" ? "未知" : value;
}

export function BreakdownBar({
  segments,
  allZero = false,
  emptyText,
  note,
  ariaLabel,
  className,
  ...props
}: BreakdownBarProps): JSX.Element {
  const resolvedAriaLabel =
    ariaLabel ??
    (segments.length === 0
      ? emptyText || "未知"
      : segments.map((s) => `${s.label} ${formatPct(s.pct)}`).join("，"));

  return (
    <div data-slot="breakdown-bar" className={cn("stack-tight", className)} {...props}>
      <div
        role="img"
        aria-label={resolvedAriaLabel}
        data-all-zero={allZero || undefined}
        className="flex h-[11px] w-full overflow-hidden rounded-full border border-[var(--weir-line-soft)] bg-[var(--weir-panel)]"
      >
        {allZero
          ? null
          : segments.map((seg) => {
              const width = clampPct(seg.widthPct);
              if (width <= 0) return null;
              const valueText = formatValue(seg.value);
              const pctText = formatPct(seg.pct);
              return (
                <div
                  key={seg.key}
                  data-segment={seg.key}
                  data-tone={seg.tone}
                  className={cn(
                    toneBgClass[seg.tone],
                    "h-full transition-[width] duration-[var(--weir-mid)] ease-[var(--weir-ease)]",
                  )}
                  style={{ width: `${width}%` }}
                  title={`${seg.label}：${valueText}${pctText === "未知" ? "" : ` (${pctText})`}`}
                />
              );
            })}
      </div>

      {segments.length > 0 && (
        <div className="grid gap-2 sm:grid-cols-3">
          {segments.map((seg) => (
            <div
              key={seg.key}
              data-legend={seg.key}
              data-tone={seg.tone}
              title={seg.label}
              className="flex min-w-0 flex-wrap items-center justify-between gap-x-2 gap-y-1 rounded-[var(--weir-radius-9)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] px-2.5 py-2 text-meta"
            >
              <span className="inline-flex min-w-0 items-center gap-1.5 break-words text-[var(--weir-ink-2)]">
                <span
                  className={cn("size-[9px] shrink-0 rounded-full", toneBgClass[seg.tone])}
                  aria-hidden
                />
                <span className="min-w-0 break-words">{seg.shortLabel || seg.label}</span>
              </span>
              <span className="shrink-0 whitespace-nowrap font-mono tabular-nums text-[var(--weir-ink)]">
                {formatValue(seg.value)}
                <span className="ml-1 text-[var(--weir-ink-3)]">{formatPct(seg.pct)}</span>
              </span>
            </div>
          ))}
        </div>
      )}

      {(segments.length === 0 || allZero) && emptyText && (
        <p className="m-0 text-meta text-[var(--weir-ink-3)]">{emptyText}</p>
      )}

      {note != null && note !== false && (
        <div className="text-meta text-[var(--weir-ink-3)]">{note}</div>
      )}
    </div>
  );
}

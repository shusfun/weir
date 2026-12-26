// Weir 分段控件（iOS UISegmentedControl）：单选筛选、指标切换。填充底座，当前项是连续弹性滑动指示块。
// 所有“几个按钮里选一个”的场景都用它，不要用 Button + aria-pressed 手拼。
// 交互参考 LeiBox / iOS 分段滑块，实现为自写。
import { ToggleGroup } from "@base-ui/react/toggle-group";
import { Toggle } from "@base-ui/react/toggle";
import { cn } from "cn";
import { useRef, type ReactNode } from "react";
import { useSlidingIndicator } from "./sliding-indicator";
import { Tooltip } from "./tooltip";

export interface SegmentedOptionMeta {
  disabled?: boolean;
  title?: string;
}

export type SegmentedOption<T extends string> =
  | readonly [T, ReactNode]
  | readonly [T, ReactNode, SegmentedOptionMeta];

function Segmented<T extends string>({
  value,
  onValueChange,
  options,
  size = "default",
  fullWidth = false,
  overflow = "scroll",
  orientation = "horizontal",
  disabled = false,
  className,
  id,
  "aria-label": ariaLabel,
}: {
  value: T;
  onValueChange: (value: T) => void;
  options: readonly SegmentedOption<T>[];
  size?: "sm" | "default";
  // true：始终撑满；"mobile"：仅窄屏撑满（工具栏里的筛选）
  fullWidth?: boolean | "mobile";
  // scroll：单行横向滚动（默认，避免多选项挤压重叠）；wrap：允许换行（所有选项立即可见）
  overflow?: "scroll" | "wrap";
  orientation?: "horizontal" | "vertical";
  disabled?: boolean;
  className?: string;
  id?: string;
  "aria-label": string;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const indicatorRef = useRef<HTMLSpanElement>(null);
  const hasIndicator = useSlidingIndicator({
    containerRef,
    indicatorRef,
    activeSelector: ".weir-key.is-pressed",
    mode: "pill",
    orientation,
    triggerKey: value,
  });

  return (
    <ToggleGroup
      ref={containerRef}
      id={id}
      data-slot="segmented"
      data-has-indicator={hasIndicator ? "true" : undefined}
      orientation={orientation}
      aria-label={ariaLabel}
      disabled={disabled}
      value={[value]}
      onValueChange={(next) => {
        if (disabled) return;
        // 单选：不允许取消当前项
        const picked = next.find((v) => v !== value) ?? value;
        if (picked !== value) onValueChange(picked as T);
      }}
      data-full-width={fullWidth === true ? "always" : fullWidth === "mobile" ? "mobile" : undefined}
      data-overflow={overflow === "wrap" ? "wrap" : undefined}
      className={cn("weir-segmented", disabled && "pointer-events-none opacity-60", className)}
    >
      <span ref={indicatorRef} aria-hidden className="weir-segmented-indicator" style={{ opacity: 0 }} />
      {options.map(([key, label, meta]) => {
        const optDisabled = disabled || Boolean(meta?.disabled);
        const toggle = (
          <Toggle
            key={key}
            value={key}
            disabled={optDisabled}
            aria-label={meta?.title && typeof label === "string" ? label : undefined}
            className={(state) =>
              cn(
                "weir-key inline-flex shrink-0 items-center justify-center gap-[var(--weir-gap-7)] px-[var(--weir-space-3)] font-medium whitespace-nowrap text-[var(--weir-ink-2)] hover:text-[var(--weir-ink)] [&_svg]:size-[var(--weir-icon-sm)]",
                // 保留分段控件的紧凑档位，触屏单项的命中区至少 45。
                size === "sm" ? "h-[var(--weir-gap-21)] text-meta touch:h-[var(--weir-tap-touch)] touch:min-w-[var(--weir-tap-touch)]" : "h-[var(--weir-gap-25)] text-meta touch:h-[var(--weir-tap-touch)] touch:min-w-[var(--weir-tap-touch)] touch:text-body",
                state.pressed && "is-pressed font-semibold text-[var(--weir-ink)]",
                optDisabled && "cursor-not-allowed opacity-45",
              )
            }
          >
            {label}
          </Toggle>
        );
        // 禁用态 button 不触发原生 hover 事件，外包 span 承载 Tooltip 与 title 提示原因
        if (meta?.title) {
          if (optDisabled) {
            return (
              <Tooltip key={key} content={meta.title} side="top">
                <span title={meta.title} tabIndex={0} className="inline-flex shrink-0 cursor-not-allowed focus-visible:outline-2 focus-visible:outline-[var(--weir-focus)] rounded-[var(--weir-radius-9)]">
                  {toggle}
                </span>
              </Tooltip>
            );
          }
          return (
            <Tooltip key={key} content={meta.title} side="top">
              {toggle}
            </Tooltip>
          );
        }
        return toggle;
      })}
    </ToggleGroup>
  );
}

export { Segmented };

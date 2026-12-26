"use client";

import { useLayoutEffect, useRef } from "react";

// third-party
import { Progress as ProgressPrimitive } from "@base-ui/react/progress";
import { cn } from "cn";

// value 为 null：进度未知，显示流动动画（不是静止的空条，否则看起来像卡死）。结束后没有进度的任务传 0。
// tone="bad"：失败。
function Progress({
  className,
  children,
  value,
  tone,
  ref: outerRef,
  ...props
}: ProgressPrimitive.Root.Props & { tone?: "bad" }) {
  const rootRef = useRef<HTMLDivElement>(null);

  // @base-ui/react 的 ProgressRoot 会无条件插入 <span role="presentation">x</span> 作为视觉隐藏占位，
  // 部分读屏与无障碍树抓取仍会读出「x」；标记 aria-hidden 将其移出无障碍树。
  useLayoutEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    for (const node of el.querySelectorAll(':scope > span[role="presentation"]')) {
      if (node.textContent === "x") node.setAttribute("aria-hidden", "true");
    }
  });

  return (
    <ProgressPrimitive.Root
      ref={(el) => {
        rootRef.current = el;
        if (typeof outerRef === "function") outerRef(el);
        else if (outerRef) outerRef.current = el;
      }}
      value={value}
      data-slot="progress"
      data-tone={tone}
      className={cn("flex flex-wrap gap-3", className)}
      {...props}
    >
      {children}
      <ProgressTrack>
        <ProgressIndicator />
      </ProgressTrack>
    </ProgressPrimitive.Root>
  );
}

function ProgressTrack({ className, ...props }: ProgressPrimitive.Track.Props) {
  return (
    <ProgressPrimitive.Track
      className={cn(
        "relative flex h-1 w-full items-center overflow-x-hidden rounded-full bg-[var(--weir-fill-2)]",
        className,
      )}
      data-slot="progress-track"
      {...props}
    />
  );
}

function ProgressIndicator({
  className,
  ...props
}: ProgressPrimitive.Indicator.Props) {
  return (
    <ProgressPrimitive.Indicator
      data-slot="progress-indicator"
      className={cn("weir-progress-indicator h-full rounded-full bg-[var(--weir-blue)] transition-[width] duration-[var(--weir-mid)] ease-[var(--weir-ease)]", className)}
      {...props}
    />
  );
}

function ProgressLabel({ className, ...props }: ProgressPrimitive.Label.Props) {
  return (
    <ProgressPrimitive.Label
      className={cn("text-body font-medium", className)}
      data-slot="progress-label"
      {...props}
    />
  );
}

function ProgressValue({ className, ...props }: ProgressPrimitive.Value.Props) {
  return (
    <ProgressPrimitive.Value
      className={cn(
        "ml-auto text-body text-[var(--weir-ink-3)] tabular-nums",
        className,
      )}
      data-slot="progress-value"
      {...props}
    />
  );
}

export {
  Progress,
  ProgressTrack,
  ProgressIndicator,
  ProgressLabel,
  ProgressValue,
};

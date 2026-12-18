// 极细边框流光包裹器（BorderBeam）：纯 CSS conic-gradient 沿圆角边缘缓行。
// 严格仅在 full 档且 active 为 true 时启用流光；balanced 与 lite 档只渲染无开销静态容器或 1px 微亮边。
// 交互参考 LeiBox 边框流光，实现为自写。
import type { CSSProperties, ReactNode } from "react";
import { cn } from "cn";
import { useMotionTier } from "./motion-tier";

type BorderBeamProps = {
  active?: boolean;
  tone?: "accent" | "ok" | "warn";
  radius?: "card" | "surface" | "stage" | "full";
  children?: ReactNode;
  className?: string;
};

const radiusMap = {
  card: "rounded-[var(--weir-radius-card)]",
  surface: "rounded-[var(--weir-radius-surface)]",
  stage: "rounded-[var(--weir-radius-stage)]",
  full: "rounded-full",
} as const;

const toneColor = {
  accent: "var(--weir-accent)",
  ok: "var(--weir-ok)",
  warn: "var(--weir-warn)",
} as const;

function BorderBeam({
  active = true,
  tone = "accent",
  radius = "surface",
  children,
  className,
}: BorderBeamProps) {
  const tier = useMotionTier();
  const showBeam = active && tier === "full";

  return (
    <div
      data-slot="border-beam"
      data-active={active ? "true" : undefined}
      style={{ "--weir-beam-color": toneColor[tone] } as CSSProperties}
      className={cn(
        "weir-border-beam",
        radiusMap[radius],
        active && !showBeam && "ring-1 ring-[var(--weir-line)]",
        className,
      )}
    >
      {children}
      {showBeam && <span aria-hidden className="weir-border-beam-layer" />}
    </div>
  );
}

export { BorderBeam };
export type { BorderBeamProps };

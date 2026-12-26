// 404 / 未找到空状态页面组件（OrbitNotFound）：克制的同心轨道圆环视觉与返回入口插槽。
// 仅在 full 档启用轨道圆环节点缓行，balanced 与 lite 档保持静止几何图形。
// 交互参考 LeiBox 组件环游 404 版式思路，实现为自写。
import type { ReactNode } from "react";
import { cn } from "cn";
import { ActionGroup } from "./overlay-layout";

type OrbitNotFoundProps = {
  code?: ReactNode;
  title?: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
  secondaryAction?: ReactNode;
  className?: string;
};

function OrbitNotFound({
  code = "404",
  title = "找不到这个页面",
  description = "链接可能已失效，或对应对象已被移除。",
  action,
  secondaryAction,
  className,
}: OrbitNotFoundProps) {
  return (
    <section
      data-slot="orbit-not-found"
      className={cn(
        "flex min-w-0 flex-col items-center justify-center gap-[var(--weir-space-5)] px-[var(--weir-space-4)] py-[var(--weir-space-8)] text-center",
        className,
      )}
    >
      <div className="weir-orbit-404 relative grid size-[181px] max-w-full place-items-center">
        <svg viewBox="0 0 181 181" className="size-full overflow-visible" aria-hidden>
          <circle
            cx="90.5"
            cy="90.5"
            r="83"
            fill="none"
            stroke="var(--weir-line-soft)"
            strokeWidth="1"
            strokeDasharray="3 5"
          />
          <circle
            cx="90.5"
            cy="90.5"
            r="61"
            fill="none"
            stroke="var(--weir-line)"
            strokeWidth="1"
          />
          <g className="weir-orbit-ring" data-speed="slow">
            <circle cx="90.5" cy="7.5" r="4.5" fill="var(--weir-accent)" />
            <circle cx="173.5" cy="90.5" r="2.5" fill="var(--weir-ink-3)" />
          </g>
          <g className="weir-orbit-ring" data-speed="mid">
            <circle cx="90.5" cy="29.5" r="3.5" fill="var(--weir-ink-2)" />
            <circle cx="29.5" cy="90.5" r="2.5" fill="var(--weir-line)" />
          </g>
        </svg>
        <div className="absolute inset-0 grid place-items-center">
          <span className="font-mono text-detail font-bold tracking-tight text-[var(--weir-ink)]">
            {code}
          </span>
        </div>
      </div>

      <div className="grid max-w-[385px] gap-[var(--weir-gap-7)]">
        <h2 className="m-0 text-title font-semibold text-[var(--weir-ink)]">{title}</h2>
        {description && <p className="m-0 text-body text-[var(--weir-ink-3)]">{description}</p>}
      </div>

      {(action || secondaryAction) && (
        <ActionGroup className="justify-center">
          {action}
          {secondaryAction}
        </ActionGroup>
      )}
    </section>
  );
}

export { OrbitNotFound };
export type { OrbitNotFoundProps };

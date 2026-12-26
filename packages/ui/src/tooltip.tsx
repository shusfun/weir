// 流态胶囊提示：支持 TooltipProvider 同组快速切换时的位置 FLIP 过渡与柔和入场；
// 支持纯文本与标题+说明+快捷键的富信息提示；不遮挡主要交互。
// 交互参考 LeiBox 流体提示框，实现为自写。
import { createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Tooltip as TooltipPrimitive } from "@base-ui/react/tooltip";
import { cn } from "cn";
import { Kbd } from "./page";
import { useMotionTier } from "./motion-tier";

type LastTooltip = { rect: DOMRect; at: number } | null;
const TooltipGroupContext = createContext<{ current: LastTooltip } | null>(null);

function TooltipProvider({ children, delay = 300, timeout = 400, ...props }: TooltipPrimitive.Provider.Props) {
  const lastRef = useRef<LastTooltip>(null);
  return (
    <TooltipGroupContext.Provider value={lastRef}>
      <TooltipPrimitive.Provider delay={delay} timeout={timeout} {...props}>
        {children}
      </TooltipPrimitive.Provider>
    </TooltipGroupContext.Provider>
  );
}

type TooltipProps = {
  content: ReactNode;
  title?: ReactNode;
  shortcut?: string;
  children: TooltipPrimitive.Trigger.Props["render"];
  side?: "top" | "right" | "bottom" | "left";
  align?: "start" | "center" | "end";
  disabled?: boolean;
  className?: string;
};

function Tooltip({
  content,
  title,
  shortcut,
  children,
  side = "right",
  align = "center",
  disabled,
  className,
}: TooltipProps) {
  const group = useContext(TooltipGroupContext);
  const tier = useMotionTier();
  const [open, setOpen] = useState(false);
  const [popup, setPopup] = useState<HTMLDivElement | null>(null);
  const rich = Boolean(title || shortcut);

  useLayoutEffect(() => {
    if (!open || !popup) return;
    if (tier !== "lite" && group?.current && performance.now() - group.current.at < 450 && typeof popup.animate === "function") {
      const prev = group.current.rect;
      const next = popup.getBoundingClientRect();
      const dx = prev.left - next.left;
      const dy = prev.top - next.top;
      const sx = next.width > 0 ? prev.width / next.width : 1;
      const sy = next.height > 0 ? prev.height / next.height : 1;
      if (Math.abs(dx) > 1 || Math.abs(dy) > 1) {
        const cs = getComputedStyle(popup);
        const rawDur = cs.getPropertyValue("--weir-spring-dur").trim();
        const duration = rawDur.endsWith("ms") ? parseFloat(rawDur) : parseFloat(rawDur) * 1000 || 400;
        const easing = cs.getPropertyValue("--weir-spring").trim() || "cubic-bezier(0.2, 0.8, 0.2, 1)";
        popup.animate(
          [
            { transform: `translate3d(${dx}px, ${dy}px, 0) scale(${sx}, ${sy})` },
            { transform: "translate3d(0, 0, 0) scale(1, 1)" },
          ],
          { duration, easing },
        );
      }
    }
    return () => {
      if (group && popup) {
        group.current = { rect: popup.getBoundingClientRect(), at: performance.now() };
      }
    };
  }, [open, popup, group, tier]);

  return (
    <TooltipPrimitive.Root open={open} onOpenChange={setOpen} disabled={disabled}>
      <TooltipPrimitive.Trigger render={children} />
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Positioner side={side} align={align} sideOffset={8} collisionPadding={9} className="pointer-events-none z-[var(--weir-z-tooltip)]">
          <TooltipPrimitive.Popup
            ref={setPopup}
            data-slot="tooltip-popup"
            className={cn(
              "weir-tooltip-popup max-w-[261px] rounded-[var(--weir-radius-sm)] bg-[var(--weir-ink)] text-[var(--weir-panel)] shadow-[0_4px_12px_-4px_var(--weir-shade-strong)]",
              rich ? "px-[var(--weir-gap-13)] py-[var(--weir-gap-9)]" : "px-[var(--weir-gap-9)] py-[var(--weir-gap-5)] text-meta",
              className,
            )}
          >
            {rich ? (
              <div className="grid gap-[var(--weir-gap-3)]">
                {(title || shortcut) && (
                  <div className="flex items-center justify-between gap-[var(--weir-gap-9)]">
                    {title && <strong className="text-meta font-semibold">{title}</strong>}
                    {shortcut && <Kbd className="bg-[var(--weir-fill)] text-[var(--weir-panel)]">{shortcut}</Kbd>}
                  </div>
                )}
                <div className="text-fine opacity-85">{content}</div>
              </div>
            ) : (
              content
            )}
          </TooltipPrimitive.Popup>
        </TooltipPrimitive.Positioner>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  );
}

export { Tooltip, TooltipProvider };
export type { TooltipProps };

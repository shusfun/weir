// 折叠区：基于 @base-ui/react collapsible，使用纯 CSS grid-template-rows: 0fr -> 1fr + 内部 overflow: hidden
// 实现无跳变高度展开/收起；lite 档瞬切。section 用于功能分区，收起时保留状态摘要。
import type { ComponentProps, ReactNode } from "react";
import { Collapsible as CollapsiblePrimitive } from "@base-ui/react/collapsible";
import { ChevronRight } from "lucide-react";
import { cn } from "cn";

function Collapsible({
  title,
  summary,
  children,
  defaultOpen,
  open,
  onOpenChange,
  variant = "inline",
  className,
  panelClassName,
  ...props
}: Omit<
  ComponentProps<typeof CollapsiblePrimitive.Root>,
  "title" | "children" | "className" | "onOpenChange"
> & {
  title: ReactNode;
  summary?: string;
  children: ReactNode;
  onOpenChange?: (open: boolean) => void;
  variant?: "inline" | "card" | "section";
  className?: string;
  panelClassName?: string;
}) {
  return (
    <CollapsiblePrimitive.Root
      data-slot="collapsible"
      data-variant={variant}
      defaultOpen={defaultOpen}
      open={open}
      onOpenChange={onOpenChange ? (v) => onOpenChange(v) : undefined}
      className={cn("min-w-0", variant === "card" && "rounded-[var(--weir-radius)] border border-[var(--weir-line)]", className)}
      {...props}
    >
      <CollapsiblePrimitive.Trigger
        data-slot="collapsible-trigger"
        className={cn(
          // 行内标题视觉紧凑，触屏下行高做到 44；card 变体整行可点，按下叠填充色
          "group/collapsible weir-press relative flex max-w-full min-h-7 cursor-pointer items-center gap-1 rounded-[var(--weir-radius-xs)] text-left text-body text-[var(--weir-accent-text)] touch:min-h-11",
          variant === "card" && "w-full rounded-[var(--weir-radius-9)] px-3 py-1 text-[var(--weir-ink)]",
          variant === "section" && "weir-collapsible-section-trigger",
        )}
      >
        <ChevronRight data-slot="collapsible-chevron" className="size-4 shrink-0 transition-[rotate] duration-[var(--weir-spring-dur)] ease-[var(--weir-spring)] group-data-[panel-open]/collapsible:rotate-90" aria-hidden />
        <span data-slot="collapsible-title" className="flex min-w-0 flex-wrap items-center gap-2">{title}</span>
        {variant === "section" && summary && <span data-slot="collapsible-summary" title={summary}>{summary}</span>}
      </CollapsiblePrimitive.Trigger>
      <CollapsiblePrimitive.Panel
        data-slot="collapsible-panel"
        className={cn("weir-collapsible-panel", panelClassName)}
      >
        <div className="weir-collapsible-inner">
          <div className={cn(variant === "section" ? "weir-collapsible-section-body" : variant === "card" ? "px-3 pb-3" : "pt-2")}>{children}</div>
        </div>
      </CollapsiblePrimitive.Panel>
    </CollapsiblePrimitive.Root>
  );
}

export { Collapsible };

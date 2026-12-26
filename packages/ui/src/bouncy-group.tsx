// 可折叠公告 / 草稿弹跳提示栈（BouncyGroup）：支持多条叠放展开与单个/全部清除动效。
// full/balanced 档在展开叠放与清除时呈现轻弹跳节奏；lite 档静默瞬切。
// 交互参考 LeiBox 弹跳提示栈，实现为自写。
import { useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, X } from "lucide-react";
import { cn } from "cn";
import { Badge } from "./badge";
import { Button } from "./button";
import { StatusLamp, type LampTone } from "./lamp";
import { useMotionTier } from "./motion-tier";

type BouncyGroupItem = {
  id: string;
  title: ReactNode;
  description?: ReactNode;
  tone?: "info" | "ok" | "warn" | "bad" | "neutral";
  meta?: ReactNode;
  action?: ReactNode;
};

type BouncyGroupProps = {
  items: readonly BouncyGroupItem[];
  onDismiss?: (id: string) => void;
  onDismissAll?: () => void;
  defaultExpanded?: boolean;
  expanded?: boolean;
  onExpandedChange?: (expanded: boolean) => void;
  title?: ReactNode;
  empty?: ReactNode;
  clearLabel?: string;
  className?: string;
};

const toneMap: Record<NonNullable<BouncyGroupItem["tone"]>, LampTone> = {
  info: "info",
  ok: "ok",
  warn: "warn",
  bad: "bad",
  neutral: "off",
};

function BouncyGroup({
  items,
  onDismiss,
  onDismissAll,
  defaultExpanded = false,
  expanded: controlledExpanded,
  onExpandedChange,
  title = "待处理提醒",
  empty = null,
  clearLabel = "全部清除",
  className,
}: BouncyGroupProps) {
  const tier = useMotionTier();
  const [innerExpanded, setInnerExpanded] = useState(defaultExpanded);
  const [dismissingIds, setDismissingIds] = useState<string[]>([]);
  const timersRef = useRef<ReturnType<typeof setTimeout>[]>([]);

  const isExpanded = controlledExpanded ?? innerExpanded;
  const setExpanded = (next: boolean) => {
    if (controlledExpanded === undefined) setInnerExpanded(next);
    onExpandedChange?.(next);
  };

  useEffect(() => () => {
    for (const t of timersRef.current) clearTimeout(t);
  }, []);

  if (items.length === 0) return <>{empty}</>;

  const handleDismiss = (id: string) => {
    if (!onDismiss) return;
    if (tier === "lite") {
      onDismiss(id);
      return;
    }
    setDismissingIds((prev) => (prev.includes(id) ? prev : [...prev, id]));
    const t = setTimeout(() => {
      setDismissingIds((prev) => prev.filter((x) => x !== id));
      onDismiss(id);
    }, 155);
    timersRef.current.push(t);
  };

  const handleDismissAll = () => {
    if (!onDismissAll) return;
    if (tier === "lite") {
      onDismissAll();
      return;
    }
    setDismissingIds(items.map((it) => it.id));
    const t = setTimeout(() => {
      setDismissingIds([]);
      onDismissAll();
    }, 155);
    timersRef.current.push(t);
  };

  const visibleItems = isExpanded ? items : items.slice(0, 3);
  const canToggle = items.length > 1;

  return (
    <section data-slot="bouncy-group" data-expanded={isExpanded ? "true" : "false"} className={cn("grid min-w-0 gap-[var(--weir-gap-9)]", className)}>
      <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
        <div className="flex min-w-0 items-center gap-[var(--weir-gap-7)]">
          <strong className="truncate text-body font-semibold text-[var(--weir-ink)]">{title}</strong>
          <Badge variant="soft" tone="neutral" className="weir-digits">{items.length}</Badge>
        </div>
        <div className="flex shrink-0 items-center gap-[var(--weir-gap-5)]">
          {canToggle && (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              aria-expanded={isExpanded}
              onClick={() => setExpanded(!isExpanded)}
            >
              <ChevronDown
                className={cn(
                  "transition-transform duration-[var(--weir-mid)] ease-[var(--weir-spring)]",
                  isExpanded && "rotate-180",
                )}
              />
              {isExpanded ? "收起叠放" : `展开全部 (${items.length})`}
            </Button>
          )}
          {onDismissAll && items.length > 1 && (
            <Button type="button" variant="ghost" size="xs" onClick={handleDismissAll}>
              {clearLabel}
            </Button>
          )}
        </div>
      </div>

      {isExpanded ? (
        <div className="grid min-w-0 gap-[var(--weir-gap-7)]">
          {visibleItems.map((item) => {
            const dismissing = dismissingIds.includes(item.id);
            return (
              <div
                key={item.id}
                data-dismissing={dismissing ? "true" : undefined}
                className="weir-bouncy-item flex min-w-0 max-w-full items-start gap-[var(--weir-gap-13)] overflow-hidden rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] p-[var(--weir-space-3)] shadow-[var(--weir-highlight),var(--weir-shadow-card)]"
              >
                <StatusLamp tone={toneMap[item.tone ?? "info"]} className="mt-[6px]" />
                <div className="min-w-0 flex-1 grid gap-[var(--weir-gap-3)]">
                  <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-[var(--weir-gap-7)]">
                    <span className="min-w-0 max-w-full truncate text-body font-semibold text-[var(--weir-ink)]">{item.title}</span>
                    {item.meta && <span className="text-fine text-[var(--weir-ink-3)]">{item.meta}</span>}
                  </div>
                  {item.description && <div className="text-meta text-[var(--weir-ink-2)]">{item.description}</div>}
                  {item.action && <div className="pt-[var(--weir-gap-3)]">{item.action}</div>}
                </div>
                {onDismiss && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="关闭此条"
                    onClick={() => handleDismiss(item.id)}
                    className="-mt-1 -mr-1 shrink-0 rounded-full text-[var(--weir-ink-3)] hover:text-[var(--weir-ink)]"
                  >
                    <X />
                  </Button>
                )}
              </div>
            );
          })}
        </div>
      ) : (
        <div
          className="relative grid min-w-0"
          style={{ paddingBottom: `${Math.max(0, visibleItems.length - 1) * 9}px` }}
        >
          {[...visibleItems].reverse().map((item, revIdx) => {
            const stackIdx = visibleItems.length - 1 - revIdx;
            const dismissing = dismissingIds.includes(item.id);
            const y = stackIdx * 7;
            const scale = tier === "lite" ? 1 : 1 - stackIdx * 0.03;
            return (
              <div
                key={item.id}
                data-dismissing={dismissing ? "true" : undefined}
                aria-hidden={stackIdx > 0 || undefined}
                style={{
                  gridArea: "1 / 1",
                  zIndex: visibleItems.length - stackIdx,
                  transform: `translateY(${y}px) scale(${scale})`,
                }}
                className={cn(
                  "weir-bouncy-item flex min-w-0 max-w-full items-start gap-[var(--weir-gap-13)] overflow-hidden rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] p-[var(--weir-space-3)] shadow-[var(--weir-highlight),var(--weir-shadow-card)]",
                  stackIdx > 0 && "pointer-events-none bg-[var(--weir-well)]",
                )}
              >
                <StatusLamp tone={toneMap[item.tone ?? "info"]} className={cn("mt-[6px]", stackIdx > 0 && "invisible")} />
                <div
                  className={cn(
                    "min-w-0 flex-1 grid gap-[var(--weir-gap-3)]",
                    stackIdx === 0 && canToggle && "cursor-pointer",
                    stackIdx > 0 && "invisible",
                  )}
                  onClick={stackIdx === 0 && canToggle ? () => setExpanded(true) : undefined}
                >
                  <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-[var(--weir-gap-7)]">
                    <span className="min-w-0 max-w-full truncate text-body font-semibold text-[var(--weir-ink)]">{item.title}</span>
                    {item.meta && <span className="text-fine text-[var(--weir-ink-3)]">{item.meta}</span>}
                  </div>
                  {item.description && <div className="truncate text-meta text-[var(--weir-ink-2)]">{item.description}</div>}
                </div>
                {stackIdx === 0 && onDismiss && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="关闭此条"
                    onClick={() => handleDismiss(item.id)}
                    className="-mt-1 -mr-1 shrink-0 rounded-full text-[var(--weir-ink-3)] hover:text-[var(--weir-ink)]"
                  >
                    <X />
                  </Button>
                )}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}

export { BouncyGroup };
export type { BouncyGroupProps, BouncyGroupItem };

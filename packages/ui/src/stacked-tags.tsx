// 叠放标签（StackedTags）：紧凑叠放的一组元数据胶囊，默认负 margin 轻微重叠节省行宽；
// hover、focus-within 或点击时平滑展开（纯 transform FLIP，不撑高表格行高）；超过 maxVisible 自动折叠为 +N。
// 交互参考 LeiBox 标签叠放展开，实现为自写。
import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { cn } from "cn";
import { Badge } from "./badge";
import { useMotionTier } from "./motion-tier";

type StackedTagTone = "neutral" | "ok" | "warn" | "bad" | "info";

type StackedTagItem = {
  id?: string;
  label: ReactNode;
  tone?: StackedTagTone;
  title?: string;
};

type StackedTagsProps = {
  items: readonly (StackedTagItem | string)[];
  maxVisible?: number;
  /** 是否允许独立聚焦与点击锁定展开；嵌在 GlassFolder 按钮内时可设为 false */
  interactive?: boolean;
  className?: string;
  "aria-label"?: string;
};

function normalizeItem(item: StackedTagItem | string, index: number): StackedTagItem & { key: string } {
  if (typeof item === "string") {
    return { key: `${index}:${item}`, label: item, tone: "neutral", title: item };
  }
  return { ...item, key: item.id ?? `${index}:${typeof item.label === "string" ? item.label : index}` };
}

function StackedTags({
  items,
  maxVisible = 3,
  interactive = true,
  className,
  "aria-label": ariaLabel = "标签列表",
}: StackedTagsProps) {
  const tier = useMotionTier();
  const rootRef = useRef<HTMLSpanElement>(null);
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  const [pinned, setPinned] = useState(false);
  const expanded = hovered || focused || pinned;
  const prevPositions = useRef<Map<string, number>>(new Map());
  const wasExpanded = useRef(expanded);

  const normalized = items.map(normalizeItem);
  const visible = normalized.slice(0, Math.max(1, maxVisible));
  const hiddenCount = Math.max(0, normalized.length - visible.length);
  const hiddenSummary = normalized
    .slice(visible.length)
    .map((it) => (typeof it.label === "string" ? it.label : it.title ?? ""))
    .filter(Boolean)
    .join("、");

  useLayoutEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const children = [...root.querySelectorAll<HTMLElement>("[data-stack-key]")];
    const nextPositions = new Map<string, number>();
    for (const el of children) {
      nextPositions.set(el.dataset.stackKey!, el.getBoundingClientRect().left);
    }

    if (wasExpanded.current !== expanded && tier !== "lite" && prevPositions.current.size > 0) {
      const cs = getComputedStyle(root);
      const rawDur = cs.getPropertyValue("--weir-spring-dur").trim();
      const duration = rawDur.endsWith("ms") ? parseFloat(rawDur) : parseFloat(rawDur) * 1000 || 400;
      const easing = cs.getPropertyValue("--weir-spring").trim() || "cubic-bezier(0.2, 0.8, 0.2, 1)";
      for (const el of children) {
        const key = el.dataset.stackKey!;
        const oldLeft = prevPositions.current.get(key);
        const newLeft = nextPositions.get(key);
        if (oldLeft != null && newLeft != null && Math.abs(oldLeft - newLeft) > 0.5 && typeof el.animate === "function") {
          el.animate(
            [
              { transform: `translateX(${oldLeft - newLeft}px)` },
              { transform: "translateX(0px)" },
            ],
            { duration, easing },
          );
        }
      }
    }
    prevPositions.current = nextPositions;
    wasExpanded.current = expanded;
  }, [expanded, tier, items.length, maxVisible]);

  if (normalized.length === 0) return null;

  return (
    <span
      ref={rootRef}
      data-slot="stacked-tags"
      data-expanded={expanded ? "true" : "false"}
      role="group"
      aria-label={ariaLabel}
      tabIndex={interactive ? 0 : undefined}
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      onFocus={() => setFocused(true)}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
          setFocused(false);
          setPinned(false);
        }
      }}
      onClick={
        interactive
          ? (e) => {
              e.stopPropagation();
              setPinned((v) => !v);
            }
          : undefined
      }
      onKeyDown={
        interactive
          ? (e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                setPinned((v) => !v);
              } else if (e.key === "Escape" && pinned) {
                e.stopPropagation();
                setPinned(false);
              }
            }
          : undefined
      }
      className={cn("weir-stacked-tags", interactive && "weir-hit cursor-pointer", className)}
    >
      {visible.map((item, i) => (
        <Badge
          key={item.key}
          data-stack-key={item.key}
          variant="soft"
          tone={item.tone ?? "neutral"}
          title={item.title}
          style={{ zIndex: visible.length + 1 - i }}
          className="weir-stacked-tag"
        >
          {item.label}
        </Badge>
      ))}
      {hiddenCount > 0 && (
        <Badge
          data-stack-key="__overflow__"
          variant="soft"
          tone="neutral"
          title={hiddenSummary || `另有 ${hiddenCount} 项`}
          style={{ zIndex: 1 }}
          className="weir-stacked-tag weir-digits"
        >
          +{hiddenCount}
        </Badge>
      )}
    </span>
  );
}

export { StackedTags };
export type { StackedTagsProps, StackedTagItem, StackedTagTone };

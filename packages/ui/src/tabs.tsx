// Weir 页内标签：底部（或垂直左侧）细分隔线 + 连续弹性滑动指示条；lite 档直接切位。
// 交互参考 LeiBox / Base UI Tabs Indicator，实现为自写。
import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState } from "react";
import { Tabs as TabsPrimitive } from "@base-ui/react/tabs";
import { cn } from "cn";
import { useMotionTier } from "./motion-tier";
import { useSlidingIndicator } from "./sliding-indicator";

const TabsContext = createContext<{ orientation: "horizontal" | "vertical"; value?: TabsPrimitive.Tab.Value }>({
  orientation: "horizontal",
});

function Tabs({ className, orientation = "horizontal", value, ...props }: TabsPrimitive.Root.Props) {
  return (
    <TabsContext.Provider value={{ orientation, value }}>
      <TabsPrimitive.Root
        data-slot="tabs"
        orientation={orientation}
        value={value}
        className={cn(
          "flex min-w-0 gap-4",
          orientation === "vertical" ? "flex-row items-start" : "flex-col",
          className,
        )}
        {...props}
      />
    </TabsContext.Provider>
  );
}

// 标签条与标签项的样式同时导出：路由型标签（每项是一个链接）复用同一外观，不另写一套 CSS。
// 底部分隔线用内阴影绘制、标签不再用 -mb-px 压线：否则内容比容器高 1px，overflow 会冒出纵向滚动条。
// 窄屏标签过多时仍可横向滑动，但不显示滚动条。标签条横向可滚动，焦点环画在标签内侧，免得被裁。
export const tabListClass =
  "weir-tabs-list flex min-w-0 items-end overflow-x-auto overflow-y-hidden shadow-[inset_0_-1px_0_var(--weir-line-soft)] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden";

function TabsList({ className, children, style, ...props }: TabsPrimitive.List.Props) {
  const { orientation, value } = useContext(TabsContext);
  const tier = useMotionTier();
  const listRef = useRef<HTMLDivElement>(null);
  const indicatorRef = useRef<HTMLSpanElement>(null);
  const didMountRef = useRef(false);
  const [fade, setFade] = useState({ left: false, right: false });
  const hasIndicator = useSlidingIndicator({
    containerRef: listRef,
    indicatorRef,
    activeSelector: "[aria-selected='true'], [aria-current='page']",
    mode: "bar",
    orientation,
    triggerKey: value,
  });

  useLayoutEffect(() => {
    const el = listRef.current;
    if (!el || orientation !== "horizontal") {
      setFade((prev) => (prev.left || prev.right ? { left: false, right: false } : prev));
      return;
    }
    const updateFade = () => {
      const left = el.scrollLeft > 1;
      const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 1;
      setFade((prev) => (prev.left === left && prev.right === right ? prev : { left, right }));
    };
    updateFade();
    el.addEventListener("scroll", updateFade, { passive: true });
    const ro = new ResizeObserver(updateFade);
    ro.observe(el);
    for (const child of Array.from(el.children)) ro.observe(child);
    const mo = new MutationObserver(() => {
      for (const child of Array.from(el.children)) ro.observe(child);
      updateFade();
    });
    mo.observe(el, { childList: true });
    return () => {
      el.removeEventListener("scroll", updateFade);
      ro.disconnect();
      mo.disconnect();
    };
  }, [orientation, value]);

  useEffect(() => {
    const el = listRef.current;
    if (!el || orientation !== "horizontal") {
      didMountRef.current = true;
      return;
    }
    const active = el.querySelector<HTMLElement>("[aria-selected='true'], [aria-current='page']");
    if (active && el.scrollWidth > el.clientWidth + 1) {
      const reduced =
        tier === "lite" ||
        (typeof window !== "undefined" &&
          typeof window.matchMedia === "function" &&
          window.matchMedia("(prefers-reduced-motion: reduce)").matches);
      const behavior: ScrollBehavior = !didMountRef.current || reduced ? "auto" : "smooth";
      if (typeof active.scrollIntoView === "function") {
        active.scrollIntoView({ inline: "nearest", block: "nearest", behavior });
      }
    }
    didMountRef.current = true;
  }, [orientation, value, tier]);

  const maskImage =
    orientation === "horizontal" && (fade.left || fade.right)
      ? `linear-gradient(to right, ${fade.left ? "transparent, black 29px" : "black 0px"}, ${fade.right ? "black calc(100% - 29px), transparent" : "black 100%"})`
      : undefined;

  return (
    <TabsPrimitive.List
      ref={listRef}
      data-slot="tabs-list"
      data-has-indicator={hasIndicator ? "true" : undefined}
      data-overflow-left={fade.left ? "true" : undefined}
      data-overflow-right={fade.right ? "true" : undefined}
      className={cn(tabListClass, className)}
      style={maskImage ? { ...style, maskImage, WebkitMaskImage: maskImage } : style}
      {...props}
    >
      {children}
      <span ref={indicatorRef} aria-hidden className="weir-tabs-indicator" style={{ opacity: 0 }} />
    </TabsPrimitive.List>
  );
}

export const tabTriggerClass =
  "weir-tabs-tab weir-press relative inline-flex shrink-0 items-center justify-center gap-2 border-b-2 border-transparent text-body whitespace-nowrap text-[var(--weir-ink-3)] no-underline hover:text-[var(--weir-ink)] focus-visible:outline-offset-[-2px] aria-selected:border-[var(--weir-accent)] aria-selected:font-semibold aria-selected:text-[var(--weir-ink)] aria-[current=page]:border-[var(--weir-accent)] aria-[current=page]:font-semibold aria-[current=page]:text-[var(--weir-ink)] [&_svg]:size-4";

function TabsTab({ className, ...props }: TabsPrimitive.Tab.Props) {
  return <TabsPrimitive.Tab data-slot="tabs-tab" className={cn(tabTriggerClass, className)} {...props} />;
}

// 面板保留 Base UI 默认的 tabindex=0：面板里没有可聚焦元素时，键盘用户靠它进入内容、用方向键滚动。
// 聚焦时画主色内描边（外描边会被页面或滚动区裁掉）。
function TabsPanel({ className, ...props }: TabsPrimitive.Panel.Props) {
  return (
    <TabsPrimitive.Panel
      data-slot="tabs-panel"
      data-tour="tab-panel"
      className={cn("min-w-0 flex-1 rounded-[var(--weir-radius-sm)] focus-visible:outline-offset-[-2px]", className)}
      {...props}
    />
  );
}

export { Tabs, TabsList, TabsTab, TabsPanel };

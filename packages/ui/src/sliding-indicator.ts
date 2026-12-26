// 连续弹性滑动指示条共享 hook：测量当前激活项相对容器的几何位置，并用纯 transform FLIP 物理弹簧跟随。
// 支持水平/垂直方向、容器横向滚动、ResizeObserver 与异步挂载（MutationObserver）；lite 档直接切位。
// 交互参考 LeiBox / Base UI Tabs Indicator，实现为自写。
import { useLayoutEffect, useRef, useState, type RefObject } from "react";
import { useMotionTier } from "./motion-tier";

type Box = { left: number; top: number; width: number; height: number };

function readSpring(el: HTMLElement): { duration: number; easing: string } {
  const cs = getComputedStyle(el);
  const rawDur = cs.getPropertyValue("--weir-spring-dur").trim();
  const duration = rawDur.endsWith("ms") ? parseFloat(rawDur) : parseFloat(rawDur) * 1000;
  const easing = cs.getPropertyValue("--weir-spring").trim() || "cubic-bezier(0.2, 0.8, 0.2, 1)";
  return {
    duration: Number.isFinite(duration) && duration > 0 ? duration : 400,
    easing,
  };
}

export function useSlidingIndicator({
  containerRef,
  indicatorRef,
  activeSelector,
  mode,
  orientation = "horizontal",
  triggerKey,
}: {
  containerRef: RefObject<HTMLElement | null>;
  indicatorRef: RefObject<HTMLElement | null>;
  activeSelector: string;
  mode: "pill" | "bar";
  orientation?: "horizontal" | "vertical";
  triggerKey?: unknown;
}) {
  const tier = useMotionTier();
  const [ready, setReady] = useState(false);
  const readyRef = useRef(false);
  const animRef = useRef<Animation | null>(null);
  const lastTriggerRef = useRef<unknown>(triggerKey);
  const lastActiveElRef = useRef<Element | null>(null);

  useLayoutEffect(() => {
    const container = containerRef.current;
    const indicator = indicatorRef.current;
    if (!container || !indicator) return;

    const measure = (allowAnimate: boolean) => {
      const active = container.querySelector<HTMLElement>(activeSelector);
      if (!active) {
        readyRef.current = false;
        setReady(false);
        indicator.style.opacity = "0";
        lastActiveElRef.current = null;
        return;
      }

      const shouldFlip =
        allowAnimate &&
        tier !== "lite" &&
        readyRef.current &&
        lastActiveElRef.current !== null &&
        typeof indicator.animate === "function";

      const prevVisual = shouldFlip ? indicator.getBoundingClientRect() : null;

      if (animRef.current) {
        animRef.current.cancel();
        animRef.current = null;
      }

      const cr = container.getBoundingClientRect();
      const ar = active.getBoundingClientRect();
      const box: Box =
        mode === "pill"
          ? {
              left: ar.left - cr.left + container.scrollLeft,
              top: ar.top - cr.top + container.scrollTop,
              width: ar.width,
              height: ar.height,
            }
          : orientation === "vertical"
            ? {
                left: 0,
                top: ar.top - cr.top + container.scrollTop,
                width: 2,
                height: ar.height,
              }
            : {
                left: ar.left - cr.left + container.scrollLeft,
                top: Math.max(0, container.clientHeight - 2),
                width: ar.width,
                height: 2,
              };

      indicator.style.left = `${box.left}px`;
      indicator.style.top = `${box.top}px`;
      indicator.style.width = `${box.width}px`;
      indicator.style.height = `${box.height}px`;
      indicator.style.opacity = "1";

      readyRef.current = true;
      setReady(true);

      const changedEl = lastActiveElRef.current !== active;
      lastActiveElRef.current = active;

      if (shouldFlip && prevVisual && box.width > 0 && box.height > 0 && (changedEl || lastTriggerRef.current !== triggerKey)) {
        const nextVisual = indicator.getBoundingClientRect();
        const dx = prevVisual.left - nextVisual.left;
        const dy = prevVisual.top - nextVisual.top;
        const sx = prevVisual.width > 0 ? prevVisual.width / nextVisual.width : 1;
        const sy = prevVisual.height > 0 ? prevVisual.height / nextVisual.height : 1;
        if (Math.abs(dx) > 0.5 || Math.abs(dy) > 0.5 || Math.abs(sx - 1) > 0.01 || Math.abs(sy - 1) > 0.01) {
          const { duration, easing } = readSpring(container);
          animRef.current = indicator.animate(
            [
              { transform: `translate3d(${dx}px, ${dy}px, 0) scale(${sx}, ${sy})` },
              { transform: "translate3d(0, 0, 0) scale(1, 1)" },
            ],
            { duration, easing },
          );
          animRef.current.onfinish = () => {
            animRef.current = null;
          };
          animRef.current.oncancel = () => {
            animRef.current = null;
          };
        }
      }
    };

    const triggerChanged = lastTriggerRef.current !== triggerKey;
    measure(triggerChanged);
    lastTriggerRef.current = triggerKey;

    const ro = new ResizeObserver(() => measure(false));
    ro.observe(container);
    const active = container.querySelector<HTMLElement>(activeSelector);
    if (active) ro.observe(active);

    const mo = new MutationObserver(() => {
      const nextActive = container.querySelector<HTMLElement>(activeSelector);
      if (nextActive) ro.observe(nextActive);
      measure(nextActive !== lastActiveElRef.current);
    });
    mo.observe(container, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ["aria-selected", "aria-pressed", "data-pressed", "aria-current", "hidden"],
    });

    return () => {
      ro.disconnect();
      mo.disconnect();
      animRef.current?.cancel();
      animRef.current = null;
    };
  }, [containerRef, indicatorRef, activeSelector, mode, orientation, triggerKey, tier]);

  return ready;
}

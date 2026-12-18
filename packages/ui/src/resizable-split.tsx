// 双栏弹性分隔容器（ResizableSplit）：水平/垂直可配，拖拽调整比例并在 min/max 边界提供物理阻尼回弹感；
// 支持方向键步进与双击分隔条复位默认比例；窄屏自动退化为上下堆叠流式布局。
// 交互参考 LeiBox 弹性面板缩放，实现为自写。
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { cn } from "cn";
import { useMotionTier } from "./motion-tier";

type ResizableSplitProps = {
  first: ReactNode;
  second: ReactNode;
  orientation?: "horizontal" | "vertical";
  defaultRatio?: number;
  ratio?: number;
  onRatioChange?: (ratio: number) => void;
  minRatio?: number;
  maxRatio?: number;
  step?: number;
  /** 容器宽度小于该像素值时退化为上下堆叠（仅 horizontal 生效，默认 768） */
  collapseBelow?: number;
  className?: string;
  "aria-label"?: string;
};

function clamp(v: number, min: number, max: number) {
  return Math.min(max, Math.max(min, v));
}

function ResizableSplit({
  first,
  second,
  orientation = "horizontal",
  defaultRatio = 0.5,
  ratio: controlledRatio,
  onRatioChange,
  minRatio = 0.2,
  maxRatio = 0.8,
  step = 0.05,
  collapseBelow = 768,
  className,
  "aria-label": ariaLabel = "调整分栏比例",
}: ResizableSplitProps) {
  const tier = useMotionTier();
  const rootRef = useRef<HTMLDivElement>(null);
  const [innerRatio, setInnerRatio] = useState(() => clamp(defaultRatio, minRatio, maxRatio));
  const [visualRatio, setVisualRatio] = useState(() => clamp(controlledRatio ?? defaultRatio, minRatio, maxRatio));
  const [dragging, setDragging] = useState(false);
  const [stacked, setStacked] = useState(false);
  const bounceRafRef = useRef(0);

  const committed = clamp(controlledRatio ?? innerRatio, minRatio, maxRatio);

  useEffect(() => {
    if (!dragging) setVisualRatio(committed);
  }, [committed, dragging]);

  useEffect(() => () => cancelAnimationFrame(bounceRafRef.current), []);

  useLayoutEffect(() => {
    const el = rootRef.current;
    if (!el || orientation !== "horizontal") {
      setStacked(false);
      return;
    }
    const update = () => {
      setStacked(el.clientWidth > 0 && el.clientWidth < collapseBelow);
    };
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, [orientation, collapseBelow]);

  const commit = (next: number) => {
    const clamped = clamp(next, minRatio, maxRatio);
    if (controlledRatio === undefined) setInnerRatio(clamped);
    onRatioChange?.(clamped);
    return clamped;
  };

  const animateSnap = (from: number, to: number) => {
    cancelAnimationFrame(bounceRafRef.current);
    if (tier === "lite" || Math.abs(from - to) < 0.001) {
      setVisualRatio(to);
      return;
    }
    const t0 = performance.now();
    const dur = 200;
    const tick = (now: number) => {
      const p = Math.min(1, (now - t0) / dur);
      const eased = 1 - (1 - p) ** 3;
      setVisualRatio(from + (to - from) * eased);
      if (p < 1) bounceRafRef.current = requestAnimationFrame(tick);
      else bounceRafRef.current = 0;
    };
    bounceRafRef.current = requestAnimationFrame(tick);
  };

  const onPointerDown = (e: ReactPointerEvent<HTMLButtonElement>) => {
    if (stacked || e.button !== 0) return;
    const root = rootRef.current;
    if (!root) return;
    cancelAnimationFrame(bounceRafRef.current);
    setDragging(true);
    e.currentTarget.setPointerCapture(e.pointerId);

    const rect = root.getBoundingClientRect();
    let lastVisual = committed;
    let lastClamped = committed;

    const onMove = (ev: PointerEvent) => {
      const raw =
        orientation === "horizontal"
          ? (ev.clientX - rect.left) / Math.max(1, rect.width)
          : (ev.clientY - rect.top) / Math.max(1, rect.height);
      const clamped = clamp(raw, minRatio, maxRatio);
      lastClamped = clamped;

      // 触及极值时产生柔和阻尼超调（lite 档直接硬夹紧）
      let damped = clamped;
      if (tier !== "lite") {
        if (raw < minRatio) {
          damped = minRatio - Math.tanh((minRatio - raw) * 4) * 0.03;
        } else if (raw > maxRatio) {
          damped = maxRatio + Math.tanh((raw - maxRatio) * 4) * 0.03;
        }
      }
      lastVisual = damped;
      setVisualRatio(damped);
      commit(clamped);
    };

    const onUp = () => {
      setDragging(false);
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      animateSnap(lastVisual, lastClamped);
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLButtonElement>) => {
    if (stacked) return;
    const dec = orientation === "horizontal" ? "ArrowLeft" : "ArrowUp";
    const inc = orientation === "horizontal" ? "ArrowRight" : "ArrowDown";
    if (e.key === dec) {
      e.preventDefault();
      const next = commit(committed - step);
      setVisualRatio(next);
    } else if (e.key === inc) {
      e.preventDefault();
      const next = commit(committed + step);
      setVisualRatio(next);
    } else if (e.key === "Home") {
      e.preventDefault();
      const next = commit(minRatio);
      setVisualRatio(next);
    } else if (e.key === "End") {
      e.preventDefault();
      const next = commit(maxRatio);
      setVisualRatio(next);
    }
  };

  const firstTrack = `${(visualRatio * 100).toFixed(2)}%`;
  const secondTrack = `minmax(0, 1fr)`;
  const gridStyle = stacked
    ? undefined
    : orientation === "horizontal"
      ? { gridTemplateColumns: `minmax(0, calc(${firstTrack} - 5.5px)) 11px ${secondTrack}` }
      : { gridTemplateRows: `minmax(0, calc(${firstTrack} - 5.5px)) 11px ${secondTrack}` };

  return (
    <div
      ref={rootRef}
      data-slot="resizable-split"
      data-orientation={orientation}
      data-stacked={stacked ? "true" : undefined}
      style={gridStyle}
      className={cn("weir-split", className)}
    >
      <div className="weir-split-pane">{first}</div>
      {!stacked && (
        <button
          type="button"
          role="separator"
          aria-orientation={orientation === "horizontal" ? "vertical" : "horizontal"}
          aria-label={ariaLabel}
          aria-valuemin={Math.round(minRatio * 100)}
          aria-valuemax={Math.round(maxRatio * 100)}
          aria-valuenow={Math.round(committed * 100)}
          data-dragging={dragging ? "true" : undefined}
          className="weir-split-handle"
          onPointerDown={onPointerDown}
          onKeyDown={onKeyDown}
          onDoubleClick={() => {
            const next = commit(defaultRatio);
            animateSnap(visualRatio, next);
          }}
        />
      )}
      <div className="weir-split-pane">{second}</div>
    </div>
  );
}

export { ResizableSplit };
export type { ResizableSplitProps };

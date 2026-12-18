// 防误触滑动确认（SlideToConfirm）：专为删机、清理归档、高危草稿执行等不可逆操作设计。
// 右滑到位触发 onConfirm，未到位松手物理回弹；拖动中在 full/balanced 显示克制轨道流光；
// 支持完整键盘访问（焦点后右箭头步进至终点或长按 Space/Enter 推进并确认），支持禁用与忙碌态。
// 交互参考 LeiBox 转账光雾确认，实现为自写。
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { Check, ChevronRight, LoaderCircle } from "lucide-react";
import { cn } from "cn";
import { useMotionTier } from "./motion-tier";

type SlideToConfirmProps = {
  onConfirm: () => void | Promise<void>;
  label?: ReactNode;
  confirmedLabel?: ReactNode;
  busyLabel?: ReactNode;
  tone?: "danger" | "default";
  disabled?: boolean;
  busy?: boolean;
  /** 确认后是否保持已确认态；默认 false（若配合 busy 或外部状态，触发后短暂停留即复位或由 busy 接管） */
  stayConfirmed?: boolean;
  className?: string;
  "aria-label"?: string;
};

const THUMB_PX = 37;
const TRACK_PAD = 3;

function SlideToConfirm({
  onConfirm,
  label = "向右滑动确认执行",
  confirmedLabel = "已确认",
  busyLabel = "正在执行…",
  tone = "danger",
  disabled = false,
  busy = false,
  stayConfirmed = false,
  className,
  "aria-label": ariaLabel,
}: SlideToConfirmProps) {
  const tier = useMotionTier();
  const trackRef = useRef<HTMLDivElement>(null);
  const [maxTravel, setMaxTravel] = useState(0);
  const [progress, setProgress] = useState(0);
  const [dragging, setDragging] = useState(false);
  const [settling, setSettling] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const dragOriginRef = useRef<{ x: number; startProgress: number } | null>(null);
  const holdRafRef = useRef(0);
  const resetTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const locked = disabled || busy || confirmed;

  useLayoutEffect(() => {
    const el = trackRef.current;
    if (!el) return;
    const measure = () => {
      setMaxTravel(Math.max(0, el.clientWidth - THUMB_PX - TRACK_PAD * 2 - 2));
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useEffect(() => {
    return () => {
      cancelAnimationFrame(holdRafRef.current);
      if (resetTimerRef.current) clearTimeout(resetTimerRef.current);
    };
  }, []);

  useEffect(() => {
    if (disabled) {
      cancelAnimationFrame(holdRafRef.current);
      holdRafRef.current = 0;
      setDragging(false);
      setSettling(false);
      setProgress(0);
    }
  }, [disabled]);

  const triggerConfirm = () => {
    cancelAnimationFrame(holdRafRef.current);
    holdRafRef.current = 0;
    setDragging(false);
    setSettling(false);
    setProgress(1);
    setConfirmed(true);
    void Promise.resolve(onConfirm()).finally(() => {
      if (!stayConfirmed) {
        resetTimerRef.current = setTimeout(() => {
          setConfirmed(false);
          setSettling(tier !== "lite");
          setProgress(0);
        }, 550);
      }
    });
  };

  const springBack = () => {
    setDragging(false);
    setSettling(tier !== "lite");
    setProgress(0);
  };

  const onPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (locked || e.button !== 0 || maxTravel <= 0) return;
    setSettling(false);
    setDragging(true);
    dragOriginRef.current = { x: e.clientX, startProgress: progress };
    e.currentTarget.setPointerCapture(e.pointerId);
  };

  const onPointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    const origin = dragOriginRef.current;
    if (!dragging || !origin || locked || maxTravel <= 0) return;
    const dx = e.clientX - origin.x;
    const next = Math.min(1, Math.max(0, origin.startProgress + dx / maxTravel));
    setProgress(next);
    if (next >= 0.96) {
      dragOriginRef.current = null;
      triggerConfirm();
    }
  };

  const onPointerUp = () => {
    if (!dragging) return;
    dragOriginRef.current = null;
    if (progress >= 0.9) {
      triggerConfirm();
    } else {
      springBack();
    }
  };

  const startHoldKey = () => {
    if (locked || holdRafRef.current) return;
    setSettling(false);
    setDragging(true);
    const t0 = performance.now();
    const startP = progress;
    const dur = 600;
    const step = (now: number) => {
      if (document.visibilityState === "hidden") {
        holdRafRef.current = 0;
        springBack();
        return;
      }
      const next = Math.min(1, startP + (now - t0) / dur);
      setProgress(next);
      if (next >= 1) {
        holdRafRef.current = 0;
        triggerConfirm();
        return;
      }
      holdRafRef.current = requestAnimationFrame(step);
    };
    holdRafRef.current = requestAnimationFrame(step);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (locked) return;
    if (e.key === "ArrowRight" || e.key === "ArrowUp") {
      e.preventDefault();
      setSettling(tier !== "lite");
      const next = Math.min(1, progress + 0.2);
      if (next >= 0.99) triggerConfirm();
      else setProgress(next);
    } else if (e.key === "ArrowLeft" || e.key === "ArrowDown") {
      e.preventDefault();
      setSettling(tier !== "lite");
      setProgress(Math.max(0, progress - 0.2));
    } else if (e.key === "Home") {
      e.preventDefault();
      springBack();
    } else if ((e.key === " " || e.key === "Enter") && !e.repeat) {
      e.preventDefault();
      startHoldKey();
    }
  };

  const onKeyUp = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === " " || e.key === "Enter") {
      if (holdRafRef.current) {
        cancelAnimationFrame(holdRafRef.current);
        holdRafRef.current = 0;
        if (!confirmed) springBack();
      }
    }
  };

  const translateX = progress * maxTravel;
  const textOpacity = busy || confirmed ? 1 : Math.max(0.2, 1 - progress * 1.35);

  return (
    <div
      ref={trackRef}
      role="slider"
      tabIndex={disabled || busy ? -1 : 0}
      data-slot="slide-to-confirm"
      data-tone={tone}
      data-dragging={dragging ? "true" : undefined}
      data-settling={settling ? "true" : undefined}
      data-busy={busy ? "true" : undefined}
      aria-label={ariaLabel ?? (typeof label === "string" ? label : "滑动确认")}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(progress * 100)}
      aria-valuetext={busy ? "正在执行" : confirmed ? "已确认" : `已滑动 ${Math.round(progress * 100)}%`}
      aria-disabled={disabled || busy || undefined}
      className={cn("weir-slide-confirm", className)}
      onKeyDown={onKeyDown}
      onKeyUp={onKeyUp}
      onBlur={() => {
        if (holdRafRef.current) {
          cancelAnimationFrame(holdRafRef.current);
          holdRafRef.current = 0;
        }
        if (!confirmed && progress > 0 && progress < 1) springBack();
      }}
    >
      <span
        aria-hidden
        className="weir-slide-fill"
        style={{ transform: `scaleX(${busy ? 1 : progress})` }}
      />
      {dragging && tier !== "lite" && <span aria-hidden className="weir-slide-shimmer" />}
      <div
        className="weir-slide-thumb"
        style={{ transform: `translate3d(${busy ? maxTravel : translateX}px, 0, 0)` }}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
      >
        {busy ? (
          <LoaderCircle className="size-[var(--weir-icon-sm)] animate-spin motion-reduce:animate-none" aria-hidden />
        ) : confirmed ? (
          <Check className="size-[var(--weir-icon-sm)]" aria-hidden />
        ) : (
          <ChevronRight className="size-[var(--weir-icon-sm)]" aria-hidden />
        )}
      </div>
      <span
        aria-hidden
        style={{ opacity: textOpacity }}
        className={cn(
          "pointer-events-none absolute inset-x-12 truncate text-center text-body font-medium",
          tone === "danger" ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-ink-2)]",
        )}
      >
        {busy ? busyLabel : confirmed ? confirmedLabel : label}
      </span>
    </div>
  );
}

export { SlideToConfirm };
export type { SlideToConfirmProps };

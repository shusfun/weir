import { useLayoutEffect, useState, type RefObject } from "react";

export type ScrollMetrics = {
  scrollHeight: number;
  clientHeight: number;
  scrollTop: number;
};

export type DialogOverflow = {
  top: boolean;
  bottom: boolean;
};

// 保留 1px 容差，避免亚像素取整导致回到顶部或滚到底后仍残留分隔线与底部渐隐。
export function computeOverflowTop(el: ScrollMetrics): boolean {
  return el.scrollTop > 1;
}

export function computeOverflowBottom(el: ScrollMetrics): boolean {
  return el.scrollHeight - el.clientHeight - el.scrollTop > 1;
}

export function computeDialogOverflow(el: ScrollMetrics): DialogOverflow {
  return {
    top: computeOverflowTop(el),
    bottom: computeOverflowBottom(el),
  };
}

export function useDialogOverflow(
  viewportRef: RefObject<HTMLDivElement | null>,
  resetKey: unknown,
): DialogOverflow {
  const [overflow, setOverflow] = useState<DialogOverflow>({ top: false, bottom: false });

  useLayoutEffect(() => {
    const el = viewportRef.current;
    if (!el) return;
    el.scrollTop = 0;
    const sync = () => {
      const next = computeDialogOverflow(el);
      setOverflow((prev) =>
        prev.top === next.top && prev.bottom === next.bottom ? prev : next,
      );
    };
    sync();
    el.addEventListener("scroll", sync, { passive: true });
    const ro = new ResizeObserver(sync);
    ro.observe(el);
    if (el.firstElementChild) ro.observe(el.firstElementChild);
    const mo = new MutationObserver(sync);
    mo.observe(el, { childList: true, subtree: true });
    return () => {
      el.removeEventListener("scroll", sync);
      ro.disconnect();
      mo.disconnect();
    };
  }, [viewportRef, resetKey]);

  return overflow;
}

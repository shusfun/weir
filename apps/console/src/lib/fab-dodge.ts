// dsh 关闭态悬浮按钮避让 DOM 收集与挂载器：
// 纯几何计算与常量位于 ./fab-dodge-geometry.ts；本文件仅负责候选区内的可见遮挡物扫描、
// 避让状态写回，以及在窄屏（<= 900px）时同步主内容区底部预留标记（宽屏不预留）。
import {
  DEFAULT_FAB_PAD,
  FAB_NARROW_BREAKPOINT,
  clipRect,
  computeCandidateZones,
  computeFabDodge,
  rectsIntersect,
  type FabDodgeResult,
  type FabPreviousPlacement,
  type FabRect,
  type FabViewport,
} from "./fab-dodge-geometry";

export * from "./fab-dodge-geometry";

export const FAB_BLOCKER_SELECTOR = [
  "button",
  "a[href]",
  "input",
  "select",
  "textarea",
  'label:has(input, [role="checkbox"], [role="radio"], [role="switch"])',
  '[data-slot="input-group"]',
  '[data-slot="search-input"]',
  '[data-slot="notice"]',
  '[data-slot="insight-banner"]',
  '[data-slot="card-action"]',
  '[role="alert"]',
  '[role="button"]',
  '[role="tab"]',
  '[role="combobox"]',
  '[role="switch"]',
  '[role="checkbox"]',
  '[role="radio"]',
].join(", ");

const IGNORED_CONTAINER_SELECTOR =
  ".topbar, .rail, [data-slot='dialog-content'], [data-slot='sheet-content'], [data-slot='drawer-content'], [aria-hidden='true']";

const CLIP_OVERFLOWS = new Set(["hidden", "clip", "auto", "scroll"]);
const COMPACT_SCALE = "0.78";
const COMPACT_OPACITY = "0.55";

export function collectVisibleBlockers(
  fab: HTMLButtonElement,
  vp: FabViewport,
  pad = DEFAULT_FAB_PAD,
): FabRect[] {
  const doc = fab.ownerDocument;
  const win = doc.defaultView;
  if (!win) return [];
  const zones = computeCandidateZones(vp, pad);
  if (zones.length === 0) return [];
  const vpRect: FabRect = { left: 0, top: 0, right: vp.width, bottom: vp.height };
  const out: FabRect[] = [];
  const nodes = doc.querySelectorAll(FAB_BLOCKER_SELECTOR);
  for (const node of nodes) {
    if (!(node instanceof win.HTMLElement) || node === fab || fab.contains(node)) continue;
    const raw = node.getBoundingClientRect();
    if (raw.width <= 0 || raw.height <= 0) continue;
    const rawRect: FabRect = { left: raw.left, top: raw.top, right: raw.right, bottom: raw.bottom };
    if (!zones.some((z) => rectsIntersect(rawRect, z, 0))) continue;
    if (node.closest(IGNORED_CONTAINER_SELECTOR)) continue;
    const cs = win.getComputedStyle(node);
    if (cs.display === "none" || cs.visibility === "hidden" || parseFloat(cs.opacity) === 0) continue;
    let rect: FabRect | null = clipRect(rawRect, vpRect);
    let parent = node.parentElement;
    while (rect && parent && parent !== doc.body && parent !== doc.documentElement) {
      const pcs = win.getComputedStyle(parent);
      if (CLIP_OVERFLOWS.has(pcs.overflowX) || CLIP_OVERFLOWS.has(pcs.overflowY)) {
        const pr = parent.getBoundingClientRect();
        if (pr.width > 0 && pr.height > 0) {
          rect = clipRect(rect, { left: pr.left, top: pr.top, right: pr.right, bottom: pr.bottom });
        }
      }
      parent = parent.parentElement;
    }
    if (rect) out.push(rect);
  }
  return out;
}

export function attachFabDodge(
  fab: HTMLButtonElement,
  options: { reducedMotion?: boolean } = {},
): () => void {
  const doc = fab.ownerDocument;
  const win = doc.defaultView;
  if (!win) return () => {};

  const mql =
    typeof win.matchMedia === "function"
      ? win.matchMedia("(prefers-reduced-motion: reduce)")
      : null;
  let rafId = 0;
  let focused = false;
  let lastResult: FabDodgeResult | null = null;
  let prevPlacement: FabPreviousPlacement | null = null;

  const syncReducedMotion = () => {
    fab.style.transition = options.reducedMotion || mql?.matches ? "none" : "";
  };

  const syncBottomReserve = () => {
    const mainEl = doc.querySelector<HTMLElement>(".shell-main");
    if (!mainEl) return;
    if (win.innerWidth <= FAB_NARROW_BREAKPOINT) {
      mainEl.dataset.fabBottomReserve = "true";
    } else {
      delete mainEl.dataset.fabBottomReserve;
    }
  };

  const applyCompactVisual = (compact: boolean) => {
    if (compact && !focused) {
      fab.style.scale = COMPACT_SCALE;
      fab.style.opacity = COMPACT_OPACITY;
      fab.style.transformOrigin = "bottom right";
      fab.dataset.fabCompact = "true";
    } else if (compact) {
      fab.style.scale = "";
      fab.style.opacity = "";
      fab.style.transformOrigin = "bottom right";
      fab.dataset.fabCompact = "true";
    } else {
      fab.style.scale = "";
      fab.style.opacity = "";
      fab.style.transformOrigin = "";
      delete fab.dataset.fabCompact;
    }
  };

  const apply = () => {
    rafId = 0;
    syncReducedMotion();
    syncBottomReserve();
    const cs = win.getComputedStyle(fab);
    const marginBottom = parseFloat(cs.bottom) || 0;
    const marginRight = parseFloat(cs.right) || 0;
    const fabWidth = fab.offsetWidth || 45;
    const fabHeight = fab.offsetHeight || 45;
    const topbarBottom = doc.querySelector(".topbar")?.getBoundingClientRect().bottom ?? 0;
    const railRect = doc.querySelector(".rail")?.getBoundingClientRect();
    const railRight = railRect && railRect.width > 0 && railRect.left <= 0 ? railRect.right : 0;
    const vp: FabViewport = {
      width: win.innerWidth,
      height: win.innerHeight,
      minTop: Math.max(9, topbarBottom + 9),
      minLeft: Math.max(9, railRight + 9),
      marginRight,
      marginBottom,
      fabWidth,
      fabHeight,
    };
    const blockers = collectVisibleBlockers(fab, vp);
    const result = computeFabDodge(vp, blockers, { prev: prevPlacement });
    lastResult = result;
    prevPlacement = {
      placement: result.placement,
      translateX: result.translateX,
      translateY: result.translateY,
    };
    if (result.translateX !== 0 || result.translateY !== 0) {
      fab.style.translate = `${result.translateX}px ${result.translateY}px`;
    } else {
      fab.style.translate = "";
    }
    if (result.dodged) {
      fab.dataset.dodged = "true";
    } else {
      delete fab.dataset.dodged;
    }
    fab.dataset.fabPlacement = result.placement;
    applyCompactVisual(result.compact);
  };

  const schedule = () => {
    if (rafId) return;
    rafId = win.requestAnimationFrame(apply);
  };

  const onEnter = () => {
    focused = true;
    if (lastResult) applyCompactVisual(lastResult.compact);
  };
  const onLeave = () => {
    focused = false;
    if (lastResult) applyCompactVisual(lastResult.compact);
  };

  syncBottomReserve();
  schedule();
  doc.addEventListener("scroll", schedule, { passive: true, capture: true });
  win.addEventListener("resize", schedule, { passive: true });
  fab.addEventListener("pointerenter", onEnter);
  fab.addEventListener("pointerleave", onLeave);
  fab.addEventListener("focusin", onEnter);
  fab.addEventListener("focusout", onLeave);
  mql?.addEventListener?.("change", syncReducedMotion);
  const main = doc.querySelector(".shell-main");
  const mo = main && typeof win.MutationObserver !== "undefined" ? new win.MutationObserver(schedule) : null;
  if (main && mo) mo.observe(main, { childList: true, subtree: true });

  return () => {
    if (rafId) win.cancelAnimationFrame(rafId);
    doc.removeEventListener("scroll", schedule, { capture: true });
    win.removeEventListener("resize", schedule);
    fab.removeEventListener("pointerenter", onEnter);
    fab.removeEventListener("pointerleave", onLeave);
    fab.removeEventListener("focusin", onEnter);
    fab.removeEventListener("focusout", onLeave);
    mql?.removeEventListener?.("change", syncReducedMotion);
    mo?.disconnect();
    fab.style.translate = "";
    fab.style.scale = "";
    fab.style.opacity = "";
    fab.style.transformOrigin = "";
    fab.style.transition = "";
    delete fab.dataset.dodged;
    delete fab.dataset.fabCompact;
    delete fab.dataset.fabPlacement;
    const mainEl = doc.querySelector<HTMLElement>(".shell-main");
    if (mainEl) delete mainEl.dataset.fabBottomReserve;
  };
}

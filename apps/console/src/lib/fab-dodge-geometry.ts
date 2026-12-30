// dsh 悬浮按钮避让纯几何计算：
// 无 DOM 依赖。默认停靠右下角（translate 0, 0）；仅在默认停靠位被遮挡（或间距 < DEFAULT_FAB_PAD）时，
// 依次尝试右缘上移、左下停靠、左缘上移，并保证与遮挡物至少保留 DEFAULT_FAB_GAP（17px，>=16px）净距。

export interface FabRect {
  left: number;
  top: number;
  right: number;
  bottom: number;
}

export interface FabViewport {
  width: number;
  height: number;
  minTop: number;
  minLeft: number;
  marginRight: number;
  marginBottom: number;
  fabWidth: number;
  fabHeight: number;
}

export type FabPlacement = "base" | "lift" | "bottom-left" | "lift-left" | "compact";

export interface FabPreviousPlacement {
  placement: FabPlacement;
  translateX: number;
  translateY: number;
}

export interface FabDodgeOptions {
  pad?: number;
  gap?: number;
  prev?: FabPreviousPlacement | null;
}

export interface FabDodgeResult {
  translateX: number;
  translateY: number;
  dodged: boolean;
  compact: boolean;
  placement: FabPlacement;
  rect: FabRect;
}

// 与 shell.css 的窄屏媒体查询（@media (max-width: 900px)）保持单一真源对齐。
export const FAB_NARROW_BREAKPOINT = 900;
// 奇数刻度 17px（对应 --weir-gap-17），满足「避让净距至少 16px」且贴合设计变量体系。
export const DEFAULT_FAB_PAD = 17;
export const DEFAULT_FAB_GAP = 17;
const MAX_LIFT_ITERATIONS = 16;

export function rectsIntersect(a: FabRect, b: FabRect, pad = 0): boolean {
  return !(
    b.right + pad <= a.left ||
    b.left - pad >= a.right ||
    b.bottom + pad <= a.top ||
    b.top - pad >= a.bottom
  );
}

export function clipRect(rect: FabRect, clip: FabRect): FabRect | null {
  const left = Math.max(rect.left, clip.left);
  const top = Math.max(rect.top, clip.top);
  const right = Math.min(rect.right, clip.right);
  const bottom = Math.min(rect.bottom, clip.bottom);
  if (right <= left || bottom <= top) return null;
  return { left, top, right, bottom };
}

function makeRect(left: number, top: number, width: number, height: number): FabRect {
  return { left, top, right: left + width, bottom: top + height };
}

function findHighestBlocker(
  candidate: FabRect,
  blockers: readonly FabRect[],
  pad: number,
): FabRect | null {
  let highest: FabRect | null = null;
  for (const b of blockers) {
    if (!rectsIntersect(candidate, b, pad)) continue;
    if (!highest || b.top < highest.top) highest = b;
  }
  return highest;
}

function tryLiftAtX(
  left: number,
  baseTop: number,
  baseBottom: number,
  fabWidth: number,
  fabHeight: number,
  maxLift: number,
  blockers: readonly FabRect[],
  pad: number,
  gap: number,
): number | null {
  let lift = 0;
  for (let i = 0; i < MAX_LIFT_ITERATIONS; i += 1) {
    const candidate = makeRect(left, baseTop - lift, fabWidth, fabHeight);
    const blocker = findHighestBlocker(candidate, blockers, pad);
    if (!blocker) return lift;
    const nextLift = Math.ceil(baseBottom - (blocker.top - gap));
    if (nextLift <= lift) return null;
    if (nextLift > maxLift) return null;
    lift = nextLift;
  }
  return null;
}

function withinViewport(rect: FabRect, vp: FabViewport): boolean {
  return (
    rect.left >= vp.minLeft - 0.5 &&
    rect.right <= vp.width - vp.marginRight + 0.5 &&
    rect.top >= vp.minTop - 0.5 &&
    rect.bottom <= vp.height - vp.marginBottom + 0.5
  );
}

export function computeMaxLift(vp: FabViewport): number {
  const baseBottom = vp.height - vp.marginBottom;
  const baseTop = baseBottom - vp.fabHeight;
  const availableLift = Math.max(0, baseTop - vp.minTop);
  return Math.min(
    availableLift,
    vp.width <= 640 ? Math.floor(vp.height * 0.45) : Math.floor(vp.height * 0.4),
  );
}

// 预计算右下与左下候选停靠竖条（含 pad），供 DOM 扫描先做矩形初筛再读计算样式。
export function computeCandidateZones(vp: FabViewport, pad = DEFAULT_FAB_PAD): FabRect[] {
  const usableWidth = vp.width - vp.marginRight - vp.minLeft;
  const usableHeight = vp.height - vp.marginBottom - vp.minTop;
  if (usableWidth < vp.fabWidth || usableHeight < vp.fabHeight) return [];
  const baseRight = vp.width - vp.marginRight;
  const baseLeft = baseRight - vp.fabWidth;
  const baseBottom = vp.height - vp.marginBottom;
  const baseTop = baseBottom - vp.fabHeight;
  const maxLift = computeMaxLift(vp);
  const zones: FabRect[] = [
    {
      left: baseLeft - pad,
      top: baseTop - maxLift - pad,
      right: baseRight + pad,
      bottom: baseBottom + pad,
    },
  ];
  const leftDock = Math.max(vp.minLeft, vp.marginRight);
  if (leftDock + vp.fabWidth <= baseRight && leftDock < baseLeft) {
    zones.push({
      left: leftDock - pad,
      top: baseTop - maxLift - pad,
      right: leftDock + vp.fabWidth + pad,
      bottom: baseBottom + pad,
    });
  }
  return zones;
}

export function computeFabDodge(
  viewport: FabViewport,
  blockers: readonly FabRect[],
  options: FabDodgeOptions = {},
): FabDodgeResult {
  const pad = options.pad ?? DEFAULT_FAB_PAD;
  const gap = options.gap ?? DEFAULT_FAB_GAP;
  const baseRight = viewport.width - viewport.marginRight;
  const baseLeft = baseRight - viewport.fabWidth;
  const baseBottom = viewport.height - viewport.marginBottom;
  const baseTop = baseBottom - viewport.fabHeight;
  const baseRect = makeRect(baseLeft, baseTop, viewport.fabWidth, viewport.fabHeight);

  const usableWidth = viewport.width - viewport.marginRight - viewport.minLeft;
  const usableHeight = viewport.height - viewport.marginBottom - viewport.minTop;
  if (usableWidth < viewport.fabWidth || usableHeight < viewport.fabHeight) {
    return {
      translateX: 0,
      translateY: 0,
      dodged: true,
      compact: true,
      placement: "compact",
      rect: baseRect,
    };
  }

  const vpClip: FabRect = { left: 0, top: 0, right: viewport.width, bottom: viewport.height };
  const activeBlockers: FabRect[] = [];
  for (const raw of blockers) {
    if (raw.right <= raw.left || raw.bottom <= raw.top) continue;
    const clipped = clipRect(raw, vpClip);
    if (clipped) activeBlockers.push(clipped);
  }

  // 无遮挡（距离 >= pad）时始终回到默认贴底停靠位。
  if (!findHighestBlocker(baseRect, activeBlockers, pad)) {
    return {
      translateX: 0,
      translateY: 0,
      dodged: false,
      compact: false,
      placement: "base",
      rect: baseRect,
    };
  }

  // 若原位仍被遮挡，但上一停靠位仍在视口内且保持净距，则沿用以避免滚动抖动。
  const prev = options.prev;
  if (prev && prev.placement !== "base" && prev.placement !== "compact") {
    const prevRect = makeRect(
      baseLeft + prev.translateX,
      baseTop + prev.translateY,
      viewport.fabWidth,
      viewport.fabHeight,
    );
    if (withinViewport(prevRect, viewport) && !findHighestBlocker(prevRect, activeBlockers, pad)) {
      return {
        translateX: prev.translateX,
        translateY: prev.translateY,
        dodged: true,
        compact: false,
        placement: prev.placement,
        rect: prevRect,
      };
    }
  }

  const maxLift = computeMaxLift(viewport);

  const rightLift = tryLiftAtX(
    baseLeft,
    baseTop,
    baseBottom,
    viewport.fabWidth,
    viewport.fabHeight,
    maxLift,
    activeBlockers,
    pad,
    gap,
  );
  if (rightLift !== null && rightLift > 0) {
    const ty = -rightLift;
    return {
      translateX: 0,
      translateY: ty,
      dodged: true,
      compact: false,
      placement: "lift",
      rect: makeRect(baseLeft, baseTop + ty, viewport.fabWidth, viewport.fabHeight),
    };
  }

  const leftDock = Math.max(viewport.minLeft, viewport.marginRight);
  if (leftDock + viewport.fabWidth <= baseRight && leftDock < baseLeft) {
    const tx = Math.round(leftDock - baseLeft);
    const leftBaseRect = makeRect(leftDock, baseTop, viewport.fabWidth, viewport.fabHeight);
    if (!findHighestBlocker(leftBaseRect, activeBlockers, pad)) {
      return {
        translateX: tx,
        translateY: 0,
        dodged: true,
        compact: false,
        placement: "bottom-left",
        rect: leftBaseRect,
      };
    }
    const leftLift = tryLiftAtX(
      leftDock,
      baseTop,
      baseBottom,
      viewport.fabWidth,
      viewport.fabHeight,
      maxLift,
      activeBlockers,
      pad,
      gap,
    );
    if (leftLift !== null && leftLift > 0) {
      const ty = -leftLift;
      return {
        translateX: tx,
        translateY: ty,
        dodged: true,
        compact: false,
        placement: "lift-left",
        rect: makeRect(leftDock, baseTop + ty, viewport.fabWidth, viewport.fabHeight),
      };
    }
  }

  return {
    translateX: 0,
    translateY: 0,
    dodged: true,
    compact: true,
    placement: "compact",
    rect: baseRect,
  };
}

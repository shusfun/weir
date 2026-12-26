// dsh 浮动窗口的纯几何与标题栏页面名计算，便于脱离 DOM 单测。
export interface DshWindowGeometry {
  x: number;
  y: number;
  w: number;
  h: number;
  max?: boolean;
}

export const DSH_MIN_WIDTH = 360;
export const DSH_MIN_HEIGHT = 320;
const VIEW_PAD = 9;

export function clampDshWindowGeometry(
  g: DshWindowGeometry,
  viewportWidth: number,
  viewportHeight: number,
  minW = DSH_MIN_WIDTH,
  minH = DSH_MIN_HEIGHT,
): DshWindowGeometry {
  const vw = Number.isFinite(viewportWidth) && viewportWidth > 0 ? viewportWidth : 1280;
  const vh = Number.isFinite(viewportHeight) && viewportHeight > 0 ? viewportHeight : 800;
  const maxW = Math.max(121, vw - VIEW_PAD * 2);
  const maxH = Math.max(121, vh - VIEW_PAD * 2);
  const safeMinW = Math.min(minW, maxW);
  const safeMinH = Math.min(minH, maxH);
  const rawW = typeof g.w === "number" && Number.isFinite(g.w) ? g.w : 720;
  const rawH = typeof g.h === "number" && Number.isFinite(g.h) ? g.h : 820;
  const w = Math.max(safeMinW, Math.min(rawW, maxW));
  const h = Math.max(safeMinH, Math.min(rawH, maxH));
  const rawX = typeof g.x === "number" && Number.isFinite(g.x) ? g.x : vw - w - VIEW_PAD;
  const rawY = typeof g.y === "number" && Number.isFinite(g.y) ? g.y : VIEW_PAD;
  const x = Math.max(VIEW_PAD, Math.min(rawX, vw - w - VIEW_PAD));
  const y = Math.max(VIEW_PAD, Math.min(rawY, Math.max(VIEW_PAD, vh - h - VIEW_PAD)));
  return g.max ? { x, y, w, h, max: true } : { x, y, w, h };
}

export function defaultDshWindowGeometry(
  viewportWidth: number,
  viewportHeight: number,
  minW = DSH_MIN_WIDTH,
  minH = DSH_MIN_HEIGHT,
): DshWindowGeometry {
  const vw = Number.isFinite(viewportWidth) && viewportWidth > 0 ? viewportWidth : 1280;
  const vh = Number.isFinite(viewportHeight) && viewportHeight > 0 ? viewportHeight : 800;
  const w = Math.min(720, Math.max(121, vw - 32));
  const h = Math.min(820, Math.max(121, vh - 48));
  return clampDshWindowGeometry({ x: vw - w - 24, y: vh - h - 24, w, h }, vw, vh, minW, minH);
}

export function parseDshWindowGeometry(
  raw: string | null | undefined,
  viewportWidth: number,
  viewportHeight: number,
  minW = DSH_MIN_WIDTH,
  minH = DSH_MIN_HEIGHT,
): DshWindowGeometry {
  if (!raw) return defaultDshWindowGeometry(viewportWidth, viewportHeight, minW, minH);
  try {
    const parsed = JSON.parse(raw) as Partial<DshWindowGeometry> | null;
    if (!parsed || typeof parsed !== "object") {
      return defaultDshWindowGeometry(viewportWidth, viewportHeight, minW, minH);
    }
    if (![parsed.x, parsed.y, parsed.w, parsed.h].every((n) => typeof n === "number" && Number.isFinite(n))) {
      return defaultDshWindowGeometry(viewportWidth, viewportHeight, minW, minH);
    }
    return clampDshWindowGeometry(
      {
        x: parsed.x!,
        y: parsed.y!,
        w: parsed.w!,
        h: parsed.h!,
        ...(parsed.max === true ? { max: true } : {}),
      },
      viewportWidth,
      viewportHeight,
      minW,
      minH,
    );
  } catch {
    return defaultDshWindowGeometry(viewportWidth, viewportHeight, minW, minH);
  }
}

export function resolveDshPageLabel(input: {
  snapshotPage?: string | null;
  navLabel?: string | null;
  pathname?: string | null;
}): string | null {
  for (const candidate of [input.snapshotPage, input.navLabel, input.pathname]) {
    if (typeof candidate === "string") {
      const trimmed = candidate.trim();
      if (trimmed) return trimmed;
    }
  }
  return null;
}

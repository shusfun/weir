// 全球客户端地图布局纯模型（无 React/DOM/JSON 依赖，可直接由 node --test 覆盖）。
// 负责：重合点扇形展开、同端点弧线错开、二次贝塞尔几何、空间网格索引与标签防压盖。
import type { LabelBox, MapMarkerInput, Pt, SpreadMarker, ViewTransform } from "./geo-map-model.ts";

// spreadCoincidentPoints：解决重合点放大到上限仍分不开的问题。
// 将屏幕像素距离小于 thresholdPx 的点分为同组，按黄金角多环扇形确定性散开，保留原坐标 stemFrom 画引导线。
export function spreadCoincidentPoints(
  markers: readonly MapMarkerInput[],
  view: ViewTransform,
  opts: { thresholdPx?: number; ringStepPx?: number; force?: boolean } = {},
): SpreadMarker[] {
  const threshold = opts.thresholdPx ?? 18;
  const ringStep = opts.ringStepPx ?? 24;
  const shouldSpread = opts.force === true || view.k >= 2.2;

  const toScreen = (p: Pt): Pt => ({ x: p.x * view.k + view.x, y: p.y * view.k + view.y });
  const items = markers.map((m) => ({
    m,
    screen: toScreen(m.base),
    group: -1,
  }));

  if (!shouldSpread) {
    return items.map((it) => ({
      ...it.m,
      screen: it.screen,
      spreadIndex: 0,
      spreadGroupSize: 1,
    }));
  }

  const groups: number[][] = [];
  for (let i = 0; i < items.length; i++) {
    if (items[i].group !== -1) continue;
    const gid = groups.length;
    const members: number[] = [i];
    items[i].group = gid;
    for (let j = i + 1; j < items.length; j++) {
      if (items[j].group !== -1) continue;
      const d = Math.hypot(items[i].screen.x - items[j].screen.x, items[i].screen.y - items[j].screen.y);
      if (d <= threshold) {
        items[j].group = gid;
        members.push(j);
      }
    }
    groups.push(members);
  }

  const result: SpreadMarker[] = new Array(items.length);
  for (const members of groups) {
    if (members.length === 1) {
      const idx = members[0];
      result[idx] = {
        ...items[idx].m,
        screen: items[idx].screen,
        spreadIndex: 0,
        spreadGroupSize: 1,
      };
      continue;
    }
    // 组内按优先级降序 + id 字典序稳定排列，确保拖动缩放时不乱跳
    members.sort((a, b) => items[b].m.priority - items[a].m.priority || items[a].m.id.localeCompare(items[b].m.id));
    let cx = 0;
    let cy = 0;
    for (const idx of members) {
      cx += items[idx].screen.x;
      cy += items[idx].screen.y;
    }
    cx /= members.length;
    cy /= members.length;

    // 环分布：第 0 项放在中心（如 VPS），外环每环最多 6 / 12 / 18... 均匀排列
    members.forEach((idx, rank) => {
      if (rank === 0) {
        const origin = { x: cx, y: cy };
        result[idx] = {
          ...items[idx].m,
          screen: origin,
          spreadIndex: 0,
          spreadGroupSize: members.length,
        };
        return;
      }
      let ring = 1;
      let offset = rank - 1;
      let cap = 6;
      while (offset >= cap) {
        offset -= cap;
        ring++;
        cap = ring * 6;
      }
      const inRing = Math.min(cap, members.length - 1 - (ring - 1) * ring * 3);
      const angle = -Math.PI / 2 + (offset / Math.max(1, inRing)) * Math.PI * 2 + (ring % 2 === 0 ? Math.PI / Math.max(1, inRing) : 0);
      const r = ring * ringStep;
      const sx = cx + Math.cos(angle) * r;
      const sy = cy + Math.sin(angle) * r;
      result[idx] = {
        ...items[idx].m,
        screen: { x: sx, y: sy },
        stemFrom: { x: cx, y: cy },
        spreadIndex: rank,
        spreadGroupSize: members.length,
      };
    });
  }

  return result;
}

// bundleArcs：把同端点（无序对，区分方向稳定排序）的多条弧线分配 bundleIndex / bundleCount，避免完全重叠。
export function bundleArcs<T extends { fromKey: string; toKey: string }>(arcs: readonly T[]): (T & { bundleIndex: number; bundleCount: number })[] {
  const groups = new Map<string, number[]>();
  arcs.forEach((a, idx) => {
    const pairKey = a.fromKey < a.toKey ? `${a.fromKey}||${a.toKey}` : `${a.toKey}||${a.fromKey}`;
    let list = groups.get(pairKey);
    if (!list) {
      list = [];
      groups.set(pairKey, list);
    }
    list.push(idx);
  });

  const out = new Array<T & { bundleIndex: number; bundleCount: number }>(arcs.length);
  for (const list of groups.values()) {
    const n = list.length;
    list.forEach((idx, rank) => {
      out[idx] = { ...arcs[idx], bundleIndex: rank, bundleCount: n };
    });
  }
  return out;
}

// computeArcControl：按屏幕坐标计算二次贝塞尔控制点，同端点多条弧线沿法向量对称错开。
export function computeArcControl(
  a: Pt,
  b: Pt,
  bundleIndex = 0,
  bundleCount = 1,
  spreadStepPx = 22,
): Pt {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  const d = Math.hypot(dx, dy);
  if (d < 4) {
    // 两点近乎重合时画向上的小环，并按序号微旋错开
    const angle = -Math.PI / 2 + (bundleIndex - (bundleCount - 1) / 2) * 0.65;
    const loopR = 26 + Math.abs(bundleIndex) * 10;
    return { x: a.x + Math.cos(angle) * loopR, y: a.y + Math.sin(angle) * loopR };
  }
  // 基准法向量始终朝屏幕上方偏左/右统一，避免来回反向抵消
  let nx = -dy / d;
  let ny = dx / d;
  if (ny > 0) {
    nx = -nx;
    ny = -ny;
  }
  const baseBend = Math.min(Math.max(d * 0.24, 18), 115);
  const spreadOffset = bundleCount > 1 ? (bundleIndex - (bundleCount - 1) / 2) * spreadStepPx : 0;
  const totalBend = baseBend + spreadOffset;
  return {
    x: (a.x + b.x) / 2 + nx * totalBend,
    y: (a.y + b.y) / 2 + ny * totalBend,
  };
}

export function pointOnQuad(a: Pt, c: Pt, b: Pt, t: number): Pt {
  const u = 1 - t;
  return {
    x: u * u * a.x + 2 * u * t * c.x + t * t * b.x,
    y: u * u * a.y + 2 * u * t * c.y + t * t * b.y,
  };
}

export function distanceToQuad(a: Pt, c: Pt, b: Pt, p: Pt, samples = 20): number {
  let best = Infinity;
  for (let i = 0; i <= samples; i++) {
    const q = pointOnQuad(a, c, b, i / samples);
    const dist = Math.hypot(q.x - p.x, q.y - p.y);
    if (dist < best) best = dist;
  }
  return best;
}

// SpatialGrid：一次性构建的屏幕空间网格索引（用于 O(1) 邻近命中检测，避免 600+ 客户端悬停扫全表）
export class SpatialGrid<T extends { id: string; screen: Pt; radiusPx: number }> {
  private readonly cellSize: number;
  private readonly cells = new Map<string, T[]>();

  constructor(items: readonly T[], cellSize = 48) {
    this.cellSize = Math.max(16, cellSize);
    for (const item of items) {
      const key = this.cellKey(item.screen.x, item.screen.y);
      let list = this.cells.get(key);
      if (!list) {
        list = [];
        this.cells.set(key, list);
      }
      list.push(item);
    }
  }

  private cellKey(x: number, y: number): string {
    return `${Math.floor(x / this.cellSize)}:${Math.floor(y / this.cellSize)}`;
  }

  findNearest(x: number, y: number, extraPadPx = 6): T | null {
    const cx = Math.floor(x / this.cellSize);
    const cy = Math.floor(y / this.cellSize);
    let best: T | null = null;
    let bestScore = Infinity;
    for (let dx = -1; dx <= 1; dx++) {
      for (let dy = -1; dy <= 1; dy++) {
        const bucket = this.cells.get(`${cx + dx}:${cy + dy}`);
        if (!bucket) continue;
        for (const item of bucket) {
          const dist = Math.hypot(item.screen.x - x, item.screen.y - y);
          const hitR = item.radiusPx + extraPadPx;
          if (dist <= hitR) {
            // 距离近且优先级高者胜出
            const score = dist - hitR * 0.1;
            if (score < bestScore) {
              bestScore = score;
              best = item;
            }
          }
        }
      }
    }
    return best;
  }
}

// cullOverlappingLabels：按优先级保留不相互碰撞的文字标签盒，防止拥挤城市重叠糊成一团。
export function cullOverlappingLabels(candidates: readonly LabelBox[], padPx = 4): LabelBox[] {
  const sorted = candidates.slice().sort((a, b) => b.priority - a.priority || a.id.localeCompare(b.id));
  const kept: LabelBox[] = [];
  for (const cand of sorted) {
    const overlaps = kept.some(
      (k) =>
        cand.x < k.x + k.w + padPx &&
        cand.x + cand.w + padPx > k.x &&
        cand.y < k.y + k.h + padPx &&
        cand.y + cand.h + padPx > k.y,
    );
    if (!overlaps) kept.push(cand);
  }
  return kept;
}

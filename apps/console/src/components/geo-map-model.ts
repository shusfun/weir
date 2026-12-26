// 全球客户端地图纯模型（无 React/DOM/JSON 依赖，可直接由 node --test 覆盖）。
// 负责：稳定地点键、国家级↔城市级聚合、重合点扇形展开、同端点弧线错开、健康判定、分城市未知汇总、空间网格索引与标签防压盖。
import type { ClientGeoCoverage, MapClientPlace, MapClientPlaceLiveDelta } from "../lib/linkmap";

export interface Pt {
  x: number;
  y: number;
}

export type MapHealth = "ok" | "warn" | "bad" | "unknown";
export type AggregationLevel = "country" | "city";
export type CarrierCode = "ct" | "cu" | "cm" | "other";

export const CARRIER_LABELS: Record<CarrierCode, string> = {
  ct: "电信",
  cu: "联通",
  cm: "移动",
  other: "其他",
};

export interface AsnStat {
  asn: number;
  org: string;
  count: number;
}

export interface NamedCount {
  key: string;
  label: string;
  count: number;
}

export interface ClientCluster {
  id: string; // country:CN 或 city:CN:上海
  selKey: string; // place:country:CN 或 place:city:CN:上海
  level: AggregationLevel;
  country: string;
  countryName: string;
  city?: string;
  province?: string;
  label: string;
  lat: number;
  lon: number;
  base: Pt;
  clientCount: number;
  userCount: number;
  nodeScopedCount: number;
  conns: number | null;
  rate: number | null; // 仅全部 exact 时有效；存在 unsplit 时保留 exactRateSum
  exactRateSum: number;
  hasExactRate: boolean;
  hasUnsplit: boolean;
  unsplitCount: number;
  bytes: number | null;
  errors: number | null;
  lowGoodput: number | null;
  health: MapHealth;
  places: MapClientPlace[];
  gateIds: number[];
  exitIds: string[];
  hasEdge: boolean;
  hasDirect: boolean;
  topAsns: AsnStat[];
  carriers: NamedCount[];
  provinces: NamedCount[];
  colos: NamedCount[];
}

export interface MapMarkerInput {
  id: string; // place:... / g:... / x:...
  kind: "client" | "gate" | "exit";
  base: Pt;
  priority: number; // 越高越靠中心 / 不被挤出
  radiusPx: number;
}

export interface SpreadMarker extends MapMarkerInput {
  /** 屏幕坐标（应用缩放变换后的最终位置，已做重合点扇形展开） */
  screen: Pt;
  /** 若发生了扇形展开，指向原聚合中心屏幕坐标 */
  stemFrom?: Pt;
  spreadIndex: number;
  spreadGroupSize: number;
}

export interface MapArcBundleItem {
  id: string;
  fromKey: string;
  toKey: string;
  from: Pt;
  to: Pt;
  kind: "client-gate" | "gate-exit" | "relay";
  via?: "direct" | "edge";
  rate: number | null;
  unsplit?: boolean;
  health: MapHealth;
  clientCount: number;
  bundleIndex: number;
  bundleCount: number;
}

export interface LabelBox {
  id: string;
  text: string;
  x: number;
  y: number;
  w: number;
  h: number;
  priority: number;
}

export interface ViewTransform {
  k: number;
  x: number;
  y: number;
}

// 统一最大缩放阈值与城市聚合阈值
export const CITY_ZOOM_THRESHOLD = 1.75;
export const MAP_MIN_ZOOM = 1;
export const MAP_MAX_ZOOM = 14;

export const UNKNOWN_PLACE_RELOAD_INTERVAL_MS = 10_000;

export function isNodeScopedPlace(p: Pick<MapClientPlace, "scope" | "user_id" | "link_id">): boolean {
  return (
    p.scope === "node" ||
    p.user_id === null ||
    typeof p.user_id !== "number" ||
    !Number.isFinite(p.user_id) ||
    p.user_id <= 0 ||
    p.link_id === null ||
    typeof p.link_id !== "number" ||
    !Number.isFinite(p.link_id) ||
    p.link_id <= 0
  );
}

// mergePlaceLiveDeltas 用最新 live 帧覆盖快照中同 id 的动态字段；快照中不存在的 id 只上报 unknownIds 触发节流刷新，不凭增量画点。
export function mergePlaceLiveDeltas(
  places: readonly MapClientPlace[],
  placeLive: ReadonlyMap<string, MapClientPlaceLiveDelta>,
): { places: MapClientPlace[]; unknownIds: string[] } {
  if (placeLive.size === 0) {
    return { places: places as MapClientPlace[], unknownIds: [] };
  }
  const snapshotIds = new Set<string>();
  let changed = false;
  const merged = places.map((cp) => {
    snapshotIds.add(cp.id);
    const delta = placeLive.get(cp.id);
    if (!delta) return cp;
    changed = true;
    return {
      ...cp,
      conns: delta.conns,
      rate: delta.rate,
      rate_split: delta.rate_split,
      errors: delta.errors !== undefined ? delta.errors : cp.errors,
      low_goodput: delta.low_goodput !== undefined ? delta.low_goodput : cp.low_goodput,
      last_seen_at: delta.last_seen_at || cp.last_seen_at,
    };
  });
  const unknownIds: string[] = [];
  for (const id of placeLive.keys()) {
    if (!snapshotIds.has(id)) unknownIds.push(id);
  }
  return {
    places: changed ? merged : (places as MapClientPlace[]),
    unknownIds,
  };
}

export function shouldTriggerUnknownReload(
  unknownIds: readonly string[],
  lastReloadAt: number | null,
  now: number,
  minIntervalMs = UNKNOWN_PLACE_RELOAD_INTERVAL_MS,
): boolean {
  if (unknownIds.length === 0) return false;
  if (lastReloadAt === null) return true;
  return now - lastReloadAt >= minIntervalMs;
}

export function geoCoverageStatusLabel(status: string): string {
  switch (status) {
    case "supported":
      return "支持";
    case "unsupported_kernel_version":
      return "内核版本不支持";
    case "unsupported_protocol":
      return "协议不支持";
    case "db_unready":
      return "定位库未就绪";
    case "unavailable":
      return "采集不可用";
    default:
      return status || "未知";
  }
}

export function geoCoverageSourceLabel(source: string): string {
  switch (source) {
    case "xray":
      return "Xray";
    case "sing-box":
      return "sing-box";
    case "edgefront":
      return "EdgeFront";
    default:
      return source || "未知来源";
  }
}

export function mergeGeoCoverage(
  snapshot?: readonly ClientGeoCoverage[] | null,
  live?: ReadonlyMap<string, ClientGeoCoverage> | null,
): ClientGeoCoverage[] {
  const byKey = new Map<string, ClientGeoCoverage>();
  for (const c of snapshot ?? []) {
    byKey.set(`${c.source}:${c.node_id ?? 0}`, c);
  }
  if (live) {
    for (const [k, c] of live) {
      byKey.set(k, c);
    }
  }
  return [...byKey.values()];
}

export function unsupportedGeoCoverage<T extends Pick<ClientGeoCoverage, "status">>(
  coverage?: readonly T[] | null,
): T[] {
  if (!coverage || coverage.length === 0) return [];
  return coverage.filter((c) => c.status !== "supported");
}

// computeHeroUsage 让普通用户 hero「今日用量」与「本月已用」同源（meter），演示模式下不混用真实 /me/subscription。
export function computeHeroUsage(
  paths: readonly { today_bytes: number | null }[],
  usedBytes: number | null | undefined,
  opts: { isDemo?: boolean } = {},
): { todayBytes: number | null; monthBytes: number | null } {
  const pathVals = paths
    .map((p) => p.today_bytes)
    .filter((v): v is number => typeof v === "number" && Number.isFinite(v) && v >= 0);
  const todayBytes = pathVals.length > 0 ? pathVals.reduce((a, b) => a + b, 0) : null;
  if (opts.isDemo) {
    return { todayBytes, monthBytes: todayBytes };
  }
  const monthBytes = typeof usedBytes === "number" && Number.isFinite(usedBytes) && usedBytes >= 0 ? usedBytes : null;
  return { todayBytes, monthBytes };
}

export function hasCoords(
  p: { known?: boolean; lat?: number | null; lon?: number | null } | null | undefined,
): p is { known?: boolean; lat: number; lon: number } {
  if (!p || p.known === false) return false;
  return (
    typeof p.lat === "number" &&
    Number.isFinite(p.lat) &&
    p.lat >= -90 &&
    p.lat <= 90 &&
    typeof p.lon === "number" &&
    Number.isFinite(p.lon) &&
    p.lon >= -180 &&
    p.lon <= 180
  );
}

export function countUnknownInfraPlaces(
  gates: readonly { place?: { known?: boolean; lat?: number | null; lon?: number | null } | null }[],
  exits: readonly { kind: string; to_gate?: number | null; place?: { known?: boolean; lat?: number | null; lon?: number | null } | null }[],
): { gates: number; exits: number } {
  let unknownGates = 0;
  for (const g of gates) {
    if (!hasCoords(g.place)) unknownGates++;
  }
  let unknownExits = 0;
  for (const x of exits) {
    if (x.kind === "direct" || x.kind === "block" || x.to_gate) continue;
    if (!hasCoords(x.place)) unknownExits++;
  }
  return { gates: unknownGates, exits: unknownExits };
}

export function formatUnknownInfraLabel(unknown: { gates: number; exits: number }, userMode = false): string {
  const parts: string[] = [];
  if (unknown.gates > 0) parts.push(userMode ? `${unknown.gates} 台入口` : `${unknown.gates} 台 VPS`);
  if (unknown.exits > 0) parts.push(`${unknown.exits} 个出口`);
  return parts.length > 0 ? `位置未知 · ${parts.join("、")}` : "";
}

// optimalCenterLon：找出经度上的最大空档，把地图左右边界放在空档中间，减少跨图断线。
export function optimalCenterLon(lons: readonly number[], fallback = 105): number {
  const valid = lons.filter((n) => Number.isFinite(n)).map((n) => {
    let v = ((n + 180) % 360 + 360) % 360 - 180;
    if (v === -180) v = 180;
    return v;
  }).sort((a, b) => a - b);
  if (valid.length === 0) return fallback;
  let maxGap = 360 - valid[valid.length - 1] + valid[0];
  let edge = valid[valid.length - 1] + maxGap / 2;
  for (let i = 1; i < valid.length; i++) {
    const g = valid[i] - valid[i - 1];
    if (g > maxGap) {
      maxGap = g;
      edge = valid[i - 1] + g / 2;
    }
  }
  let center = edge + 180;
  while (center > 180) center -= 360;
  while (center < -180) center += 360;
  return center;
}

export function aggregationLevelOf(zoomK: number): AggregationLevel {
  return zoomK >= CITY_ZOOM_THRESHOLD ? "city" : "country";
}

export function clientLocationKey(p: Pick<MapClientPlace, "country" | "country_name" | "city">, level: AggregationLevel): string {
  const cc = (p.country || p.country_name || "UNKNOWN").trim().toUpperCase();
  if (level === "country") return `country:${cc}`;
  const city = (p.city || p.country_name || cc).trim();
  return `city:${cc}:${city}`;
}

export function clientLocationLabel(p: Pick<MapClientPlace, "country" | "country_name" | "city">, level: AggregationLevel): string {
  if (level === "country") return p.country_name || p.country || "未知国家";
  return p.city || p.country_name || p.country || "未知城市";
}

// healthOf：缺失统计返回 unknown，高失败 / 高低吞吐比例返回 bad 或 warn，否则 ok。
export function healthOf(
  errors: number | null | undefined,
  lowGoodput: number | null | undefined,
  conns: number | null | undefined,
  clientCount = 1,
): MapHealth {
  const hasErr = typeof errors === "number" && Number.isFinite(errors);
  const hasLow = typeof lowGoodput === "number" && Number.isFinite(lowGoodput);
  if (!hasErr && !hasLow) return "unknown";
  const e = hasErr ? Math.max(0, errors) : 0;
  const l = hasLow ? Math.max(0, lowGoodput) : 0;
  const denom = Math.max(typeof conns === "number" && conns > 0 ? conns : 0, clientCount, 1);
  const issueRatio = (e + l * 0.7) / denom;
  if (issueRatio >= 0.45 || e >= Math.max(10, clientCount * 5)) return "bad";
  if (issueRatio >= 0.14 || e + l >= Math.max(3, clientCount * 1.5)) return "warn";
  return "ok";
}

export function aggregateClientPlaces(
  places: readonly MapClientPlace[],
  level: AggregationLevel,
  project: (lon: number, lat: number) => Pt | null,
): { clusters: ClientCluster[]; unknown: MapClientPlace[] } {
  const unknown: MapClientPlace[] = [];
  const buckets = new Map<string, MapClientPlace[]>();

  for (const p of places) {
    if (!hasCoords(p)) {
      unknown.push(p);
      continue;
    }
    const key = clientLocationKey(p, level);
    let list = buckets.get(key);
    if (!list) {
      list = [];
      buckets.set(key, list);
    }
    list.push(p);
  }

  const clusters: ClientCluster[] = [];
  for (const [id, items] of buckets) {
    let latSum = 0;
    let lonSum = 0;
    let connsSum = 0;
    let sawConns = false;
    let exactRateSum = 0;
    let sawExactRate = false;
    let hasUnsplit = false;
    let unsplitCount = 0;
    let bytesSum = 0;
    let sawBytes = false;
    let errSum = 0;
    let sawErr = false;
    let lowSum = 0;
    let sawLow = false;
    let hasEdge = false;
    let hasDirect = false;

    const users = new Set<number>();
    let nodeScopedCount = 0;
    const gates = new Set<number>();
    const exits = new Set<string>();
    const asnMap = new Map<number, { org: string; count: number }>();
    const carrierMap = new Map<string, number>();
    const provinceMap = new Map<string, number>();
    const coloMap = new Map<string, number>();

    for (const it of items) {
      latSum += it.lat as number;
      lonSum += it.lon as number;
      if (it.scope !== "node" && typeof it.user_id === "number" && Number.isFinite(it.user_id) && it.user_id > 0) {
        users.add(it.user_id);
      }
      if (isNodeScopedPlace(it)) {
        nodeScopedCount++;
      }
      gates.add(it.gate_id);
      if (it.exit_id) exits.add(it.exit_id);
      if (it.via === "edge") hasEdge = true;
      else hasDirect = true;

      if (typeof it.conns === "number" && Number.isFinite(it.conns)) {
        connsSum += it.conns;
        sawConns = true;
      }
      if (it.rate_split === "unsplit") {
        hasUnsplit = true;
        unsplitCount++;
      } else if (typeof it.rate === "number" && Number.isFinite(it.rate)) {
        exactRateSum += it.rate;
        sawExactRate = true;
      }
      if (typeof it.bytes === "number" && Number.isFinite(it.bytes)) {
        bytesSum += it.bytes;
        sawBytes = true;
      }
      if (typeof it.errors === "number" && Number.isFinite(it.errors)) {
        errSum += it.errors;
        sawErr = true;
      }
      if (typeof it.low_goodput === "number" && Number.isFinite(it.low_goodput)) {
        lowSum += it.low_goodput;
        sawLow = true;
      }
      if (typeof it.asn === "number" && Number.isFinite(it.asn) && it.asn > 0) {
        const cur = asnMap.get(it.asn) ?? { org: it.org || `AS${it.asn}`, count: 0 };
        cur.count++;
        asnMap.set(it.asn, cur);
      }
      if (it.carrier) {
        carrierMap.set(it.carrier, (carrierMap.get(it.carrier) ?? 0) + 1);
      }
      if (it.province) {
        provinceMap.set(it.province, (provinceMap.get(it.province) ?? 0) + 1);
      }
      if (it.colo) {
        coloMap.set(it.colo, (coloMap.get(it.colo) ?? 0) + 1);
      }
    }

    const lat = latSum / items.length;
    const lon = lonSum / items.length;
    const base = project(lon, lat);
    if (!base) {
      unknown.push(...items);
      continue;
    }

    const sample = items[0];
    const conns = sawConns ? connsSum : null;
    const bytes = sawBytes ? bytesSum : null;
    const errors = sawErr ? errSum : null;
    const lowGoodput = sawLow ? lowSum : null;
    const rate = !hasUnsplit && sawExactRate ? exactRateSum : null;

    const topAsns = [...asnMap.entries()]
      .map(([asn, v]) => ({ asn, org: v.org, count: v.count }))
      .sort((a, b) => b.count - a.count || a.asn - b.asn)
      .slice(0, 6);

    const toSortedNamed = (m: Map<string, number>, labelFn: (k: string) => string): NamedCount[] =>
      [...m.entries()]
        .map(([key, count]) => ({ key, label: labelFn(key), count }))
        .sort((a, b) => b.count - a.count || a.key.localeCompare(b.key, "zh-CN"))
        .slice(0, 8);

    clusters.push({
      id,
      selKey: `place:${id}`,
      level,
      country: sample.country || "",
      countryName: sample.country_name || sample.country || "未知",
      city: level === "city" ? sample.city || undefined : undefined,
      province: level === "city" ? sample.province || undefined : undefined,
      label: clientLocationLabel(sample, level),
      lat,
      lon,
      base,
      clientCount: items.length,
      userCount: users.size,
      nodeScopedCount,
      conns,
      rate,
      exactRateSum,
      hasExactRate: sawExactRate,
      hasUnsplit,
      unsplitCount,
      bytes,
      errors,
      lowGoodput,
      health: healthOf(errors, lowGoodput, conns, items.length),
      places: items,
      gateIds: [...gates].sort((a, b) => a - b),
      exitIds: [...exits].sort(),
      hasEdge,
      hasDirect,
      topAsns,
      carriers: toSortedNamed(carrierMap, (k) => CARRIER_LABELS[k as CarrierCode] ?? k),
      provinces: toSortedNamed(provinceMap, (k) => k),
      colos: toSortedNamed(coloMap, (k) => k),
    });
  }

  clusters.sort((a, b) => b.clientCount - a.clientCount || a.label.localeCompare(b.label, "zh-CN"));
  return { clusters, unknown };
}

// formatSplitRate：严格遵守「分城市未知不平摊」口径
export function formatSplitRate(
  info: { rate: number | null; exactRateSum?: number; hasExactRate?: boolean; hasUnsplit?: boolean; rate_split?: "exact" | "unsplit" },
  formatRate: (v: number | null) => string,
  totalGateRate?: number | null,
): string {
  const isUnsplit = info.hasUnsplit === true || info.rate_split === "unsplit";
  if (!isUnsplit) return formatRate(info.rate);
  if (info.hasExactRate && (info.exactRateSum ?? 0) > 0) {
    return `${formatRate(info.exactRateSum ?? 0)} + 分城市未知`;
  }
  if (typeof totalGateRate === "number" && Number.isFinite(totalGateRate) && totalGateRate >= 0) {
    return `合计 ${formatRate(totalGateRate)}，分城市未知`;
  }
  return "分城市未知";
}

export function clientDotRadius(clientCount: number, isHovered = false): number {
  const base = Math.min(18, Math.max(4.5, 3.8 + Math.sqrt(Math.max(1, clientCount)) * 1.45));
  return isHovered ? base + 2 : base;
}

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

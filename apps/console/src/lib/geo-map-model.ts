// 全球客户端地图纯模型（无 React/DOM/JSON 依赖，可直接由 node --test 覆盖）。
// 负责：基础类型与常量、位置覆盖汇总、live 增量合并、坐标与未知位置判定、经度中心计算。
import type { ClientGeoCoverage, MapClientPlace, MapClientPlaceLiveDelta } from "./linkmap";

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

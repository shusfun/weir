// 2D 平面地图与 3D 地球共用的派生场景模型（纯 TS，无 React/DOM/d3 依赖）。
// 统一构建 clusters、gate/exit 节点索引、聚合弧线（直连与 edge 拆分、同端点 bundle）、聚焦判断与 Tooltip 文案。
import type { LinkMap, LiveStore, MapClientPlace, MapExit, MapGate } from "../lib/linkmap";
import { formatByteRate } from "../lib/format-rate";
import { placeText } from "../lib/linkmap";
import { bytes } from "../lib/models";
import {
  hasCoords,
  type AggregationLevel,
  type ClientCluster,
  type MapHealth,
  type MapMarkerInput,
  type Pt,
} from "../lib/geo-map-model";
import { aggregateClientPlaces, clientDotRadius, formatSplitRate } from "../lib/geo-map-cluster";
import { bundleArcs } from "../lib/geo-map-layout";

export interface GeoSceneArc {
  id: string;
  fromKey: string;
  toKey: string;
  kind: "client-gate" | "gate-exit" | "relay";
  via?: "direct" | "edge";
  rate: number | null;
  unsplit?: boolean;
  health: MapHealth;
  clientCount: number;
  gateId?: number;
  exitId?: string;
  clusterId?: string;
  bundleIndex: number;
  bundleCount: number;
}

export interface GeoNodeCoords {
  key: string;
  kind: "client" | "gate" | "exit";
  lat: number;
  lon: number;
}

export interface GeoMapScene {
  clusters: ClientCluster[];
  unknown: MapClientPlace[];
  clusterByKey: Map<string, ClientCluster>;
  gateById: Map<number, MapGate>;
  exitById: Map<string, MapExit>;
  gatePts: Map<number, Pt>;
  exitPts: Map<string, Pt>;
  /** 经纬度索引，供 3D 地球直接按地理坐标定位点与弧线 */
  coordsByKey: Map<string, GeoNodeCoords>;
  markers: MapMarkerInput[];
  arcs: GeoSceneArc[];
}

export interface BuildGeoSceneOptions {
  gates: readonly MapGate[];
  exits: readonly MapExit[];
  places: readonly MapClientPlace[];
  level: AggregationLevel;
  /** 2D 传入 Equal Earth 投影；3D 可传入恒等函数 { x: lon, y: lat }。返回 null 的坐标不上图。 */
  project: (lon: number, lat: number) => Pt | null;
}

export function buildGeoMapScene({
  gates,
  exits,
  places,
  level,
  project,
}: BuildGeoSceneOptions): GeoMapScene {
  const agg = aggregateClientPlaces(places, level, project);
  const clusterByKey = new Map<string, ClientCluster>();
  const gateById = new Map<number, MapGate>();
  const exitById = new Map<string, MapExit>();
  const gatePts = new Map<number, Pt>();
  const exitPts = new Map<string, Pt>();
  const coordsByKey = new Map<string, GeoNodeCoords>();
  const markers: MapMarkerInput[] = [];

  for (const g of gates) {
    gateById.set(g.id, g);
    if (!hasCoords(g.place)) continue;
    const pt = project(g.place.lon, g.place.lat);
    if (!pt) continue;
    const key = `g:${g.id}`;
    gatePts.set(g.id, pt);
    coordsByKey.set(key, { key, kind: "gate", lat: g.place.lat, lon: g.place.lon });
    markers.push({ id: key, kind: "gate", base: pt, priority: 100, radiusPx: 9 });
  }

  for (const x of exits) {
    exitById.set(x.id, x);
    if (x.kind === "direct" || x.kind === "block" || x.to_gate) continue;
    if (!hasCoords(x.place)) continue;
    const pt = project(x.place.lon, x.place.lat);
    if (!pt) continue;
    const key = `x:${x.id}`;
    exitPts.set(x.id, pt);
    coordsByKey.set(key, { key, kind: "exit", lat: x.place.lat, lon: x.place.lon });
    markers.push({ id: key, kind: "exit", base: pt, priority: 70, radiusPx: 7 });
  }

  for (const cl of agg.clusters) {
    clusterByKey.set(cl.selKey, cl);
    coordsByKey.set(cl.selKey, { key: cl.selKey, kind: "client", lat: cl.lat, lon: cl.lon });
    const r = clientDotRadius(cl.clientCount);
    markers.push({
      id: cl.selKey,
      kind: "client",
      base: cl.base,
      priority: 50 + Math.min(20, cl.clientCount),
      radiusPx: r,
    });
  }

  // 客户端城市 → 入口 VPS 弧线（同城市+同入口+同路径合并；直连与 edge 拆成两条以错开显示）
  const c2gMap = new Map<
    string,
    {
      id: string;
      fromKey: string;
      toKey: string;
      via: "direct" | "edge";
      gateId: number;
      clusterId: string;
      rateSum: number;
      sawExact: boolean;
      hasUnsplit: boolean;
      errors: number;
      low: number;
      conns: number;
      count: number;
    }
  >();

  for (const cl of agg.clusters) {
    for (const p of cl.places) {
      if (!gatePts.has(p.gate_id)) continue;
      const k = `${cl.selKey}|g:${p.gate_id}|${p.via}`;
      let row = c2gMap.get(k);
      if (!row) {
        row = {
          id: `cg:${k}`,
          fromKey: cl.selKey,
          toKey: `g:${p.gate_id}`,
          via: p.via,
          gateId: p.gate_id,
          clusterId: cl.id,
          rateSum: 0,
          sawExact: false,
          hasUnsplit: false,
          errors: 0,
          low: 0,
          conns: 0,
          count: 0,
        };
        c2gMap.set(k, row);
      }
      row.count++;
      if (p.rate_split === "unsplit") row.hasUnsplit = true;
      else if (typeof p.rate === "number" && Number.isFinite(p.rate)) {
        row.rateSum += p.rate;
        row.sawExact = true;
      }
      if (typeof p.errors === "number") row.errors += p.errors;
      if (typeof p.low_goodput === "number") row.low += p.low_goodput;
      if (typeof p.conns === "number") row.conns += p.conns;
    }
  }

  const rawArcs: Omit<GeoSceneArc, "bundleIndex" | "bundleCount">[] = [];
  for (const r of c2gMap.values()) {
    const denom = Math.max(r.conns, r.count, 1);
    const ratio = (r.errors + r.low * 0.7) / denom;
    const health: MapHealth = ratio >= 0.45 ? "bad" : ratio >= 0.14 ? "warn" : "ok";
    rawArcs.push({
      id: r.id,
      fromKey: r.fromKey,
      toKey: r.toKey,
      kind: "client-gate",
      via: r.via,
      rate: r.hasUnsplit ? null : r.sawExact ? r.rateSum : null,
      unsplit: r.hasUnsplit,
      health,
      clientCount: r.count,
      gateId: r.gateId,
      clusterId: r.clusterId,
    });
  }

  // 入口 VPS → 出口 / 跨 VPS 中转弧线
  for (const x of exits) {
    if (x.kind === "direct" || x.kind === "block") continue;
    if (!gatePts.has(x.from_gate)) continue;
    const failed = (x.bindings ?? []).some((b) => b.status === "failed");
    if (x.to_gate && gatePts.has(x.to_gate)) {
      rawArcs.push({
        id: `relay:${x.id}`,
        fromKey: `g:${x.from_gate}`,
        toKey: `g:${x.to_gate}`,
        kind: "relay",
        rate: null,
        health: failed ? "bad" : "ok",
        clientCount: 1,
        gateId: x.from_gate,
        exitId: x.id,
      });
    } else if (exitPts.has(x.id)) {
      rawArcs.push({
        id: `gx:${x.id}`,
        fromKey: `g:${x.from_gate}`,
        toKey: `x:${x.id}`,
        kind: "gate-exit",
        rate: null,
        health: failed || x.probe?.ok === false ? "bad" : "ok",
        clientCount: 1,
        gateId: x.from_gate,
        exitId: x.id,
      });
    }
  }

  const arcs = bundleArcs(rawArcs);
  return {
    clusters: agg.clusters,
    unknown: agg.unknown,
    clusterByKey,
    gateById,
    exitById,
    gatePts,
    exitPts,
    coordsByKey,
    markers,
    arcs,
  };
}

export function resolveArcLiveState(
  arc: GeoSceneArc,
  store: LiveStore,
  wall: number,
): { rate: number | null; stale: boolean } {
  let liveRate: number | null = arc.rate;
  let stale = false;
  if (arc.kind === "gate-exit" || arc.kind === "relay") {
    if (arc.gateId !== undefined) stale = store.stale(arc.gateId, wall);
    if (arc.exitId && !stale) liveRate = store.smooth(store.exits.get(arc.exitId), wall);
  } else if (arc.gateId !== undefined) {
    stale = store.stale(arc.gateId, wall);
    if (stale) liveRate = null;
  }
  return { rate: liveRate, stale };
}

export function isFocusedMember(
  focusKey: string | null,
  itemKey: string,
  clusterByKey: Map<string, ClientCluster>,
  arcs: readonly GeoSceneArc[],
): boolean {
  if (!focusKey) return true;
  if (focusKey === itemKey) return true;
  for (const a of arcs) {
    if (a.fromKey === focusKey && a.toKey === itemKey) return true;
    if (a.toKey === focusKey && a.fromKey === itemKey) return true;
  }
  const cl = clusterByKey.get(focusKey);
  if (cl) {
    if (itemKey.startsWith("g:") && cl.gateIds.includes(Number(itemKey.slice(2)))) return true;
    if (itemKey.startsWith("x:") && cl.exitIds.includes(itemKey.slice(2))) return true;
  }
  return false;
}

export function resolveFocusLabel(
  focusKey: string | null,
  clusterByKey: Map<string, ClientCluster>,
  gateById: Map<number, MapGate>,
  exitById: Map<string, MapExit>,
): string | null {
  if (!focusKey) return null;
  if (focusKey.startsWith("place:")) {
    return clusterByKey.get(focusKey)?.label ?? focusKey.slice(6);
  }
  if (focusKey.startsWith("g:")) {
    const g = gateById.get(Number(focusKey.slice(2)));
    return g ? g.name : `VPS #${focusKey.slice(2)}`;
  }
  if (focusKey.startsWith("x:")) {
    const x = exitById.get(focusKey.slice(2));
    return x ? x.label : "出口";
  }
  return focusKey;
}

export function buildGeoTooltipText(
  id: string,
  opts: {
    clusterByKey: Map<string, ClientCluster>;
    gateById: Map<number, MapGate>;
    exitById: Map<string, MapExit>;
    store: LiveStore;
    userMode: boolean;
    rangeLabel: string;
  },
): string {
  if (id.startsWith("place:")) {
    const cl = opts.clusterByKey.get(id);
    if (!cl) return "";
    const lines = [
      `${cl.label}${cl.province && cl.province !== cl.city ? `（${cl.province}）` : ""}`,
      cl.nodeScopedCount > 0
        ? `记录：${cl.clientCount} 条 · ${cl.userCount} 位已知用户（含 ${cl.nodeScopedCount} 条按节点统计）`
        : `客户端：${cl.clientCount} 个 · ${cl.userCount} 位用户`,
      `速率：${formatSplitRate(cl, formatByteRate)}`,
      `流量（${opts.rangeLabel}）：${cl.bytes === null ? "未知" : bytes(cl.bytes)}`,
    ];
    if (!opts.userMode && cl.topAsns.length > 0) {
      lines.push(`主 ASN：AS${cl.topAsns[0].asn} ${cl.topAsns[0].org}`);
    }
    if (cl.errors !== null && cl.errors > 0) lines.push(`失败：${cl.errors} 次`);
    return lines.join("\n");
  }
  if (id.startsWith("g:")) {
    const g = opts.gateById.get(Number(id.slice(2)));
    if (!g) return "";
    const stale = opts.store.stale(g.id);
    const netRate = stale ? null : opts.store.smooth(opts.store.nets.get(g.id));
    return [
      `VPS：${g.name}`,
      `位置：${placeText(g.place)}`,
      `状态：${stale ? "数据中断" : g.online ? "在线" : "离线"}`,
      ...(opts.userMode ? [] : [`总速率：${formatByteRate(netRate)}`]),
    ].join("\n");
  }
  if (id.startsWith("x:")) {
    const x = opts.exitById.get(id.slice(2));
    if (!x) return "";
    const failed = (x.bindings ?? []).some((b) => b.status === "failed");
    return [
      `出口：${x.label}`,
      `地区：${placeText(x.place)}`,
      `状态：${failed ? "验证失败" : x.probe?.ok === false ? "探测异常" : "正常"}`,
    ].join("\n");
  }
  return "";
}

export function extractSceneLongitudes(map: LinkMap, places: readonly MapClientPlace[]): number[] {
  const lons: number[] = [];
  for (const g of map.gates) if (hasCoords(g.place)) lons.push(g.place.lon);
  for (const x of map.exits) if (hasCoords(x.place)) lons.push(x.place.lon);
  for (const p of places) if (hasCoords(p)) lons.push(p.lon);
  return lons;
}

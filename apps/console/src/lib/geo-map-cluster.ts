// 全球客户端地图聚合纯模型（无 React/DOM/JSON 依赖，可直接由 node --test 覆盖）。
// 负责：国家级↔城市级聚合、稳定地点键、健康判定、分城市未知汇总与点半径计算。
import type { MapClientPlace } from "./linkmap";
import {
  CARRIER_LABELS,
  CITY_ZOOM_THRESHOLD,
  hasCoords,
  isNodeScopedPlace,
  type AggregationLevel,
  type CarrierCode,
  type ClientCluster,
  type MapHealth,
  type NamedCount,
  type Pt,
} from "./geo-map-model.ts";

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

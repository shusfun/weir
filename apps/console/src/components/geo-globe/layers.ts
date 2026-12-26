// 3D 地球公开图层注册表、后端响应类型、reason_code 人话翻译与严格归一化（纯 TS，无 React/DOM/three 依赖）。
// 对齐后端 internal/publiclayers 与 internal/center/public_layers.go，缺失值保持 null 不落 0。

export type GeoGlobeLayerId = "daynight" | "atlas" | "tor" | "ooni" | "radar";
export type RemotePublicLayerId = Exclude<GeoGlobeLayerId, "daynight">;

export type PublicLayerStatus = "ready" | "stale" | "error" | "disabled" | "builtin" | "unknown";

export type PublicLayerReasonCode =
  | "disabled"
  | "fetch_gate_deleted"
  | "token_missing"
  | "token_invalid"
  | "radar_gate_unsupported"
  | "empty_snapshot"
  | "snapshot_too_large"
  | "upstream_unauthorized"
  | "public_layer_fetch_gate_offline"
  | "public_layer_fetch_gate_unsupported"
  | "source_unavailable";

export interface PublicLayerItem {
  id: GeoGlobeLayerId;
  enabled: boolean;
  status: PublicLayerStatus;
  updated_at?: string | null;
  checked_at?: string | null;
  attribution: string;
  license: string;
  license_url: string;
  reason_code?: string;
  last_error?: string;
  low_coverage_tests?: string[];
}

export interface PublicLayerListResponse {
  enabled: boolean;
  fetch_mode: "direct" | "gate";
  fetch_gate_deleted: boolean;
  layers: PublicLayerItem[];
}

export interface PublicLayerSettings {
  enabled: boolean;
  layers: Record<RemotePublicLayerId, boolean>;
  fetch_mode: "direct" | "gate";
  fetch_gate_id: number;
  fetch_gate_deleted: boolean;
  radar_token_set: boolean;
}

export interface PublicLayerSnapshot<T> {
  layer: RemotePublicLayerId;
  schema: number;
  generated_at: string;
  attribution: string;
  license: string;
  license_url: string;
  partial?: boolean;
  truncated?: boolean;
  dropped?: number;
  data: T;
  /** 前端从 X-Weir-Layer-Status 响应头附加 */
  stale?: boolean;
}

export interface AtlasPoint {
  lat: number;
  lon: number;
  count: number;
  anchor_count: number;
}

export interface AtlasCountry {
  cc: string;
  probes: number;
  anchors: number;
}

export interface AtlasData {
  probes_total: number;
  anchors_total: number;
  grid_step_deg: number;
  points: AtlasPoint[];
  countries: AtlasCountry[];
  pages_fetched?: number;
}

export interface TorCountry {
  cc: string;
  relays: number;
  bandwidth_bps: number;
}

export interface TorASN {
  asn: string;
  name?: string;
  cc?: string;
  relays: number;
  bandwidth_bps: number;
}

export interface TorData {
  total_relays: number;
  total_bandwidth_bps: number;
  countries: TorCountry[];
  asns: TorASN[];
}

export interface OONICountry {
  cc: string;
  ok: number;
  anomaly: number;
  confirmed: number;
  failure: number;
  total: number;
  anomaly_rate?: number | null;
}

export interface OONITest {
  name: string;
  low_coverage: boolean;
  countries: OONICountry[];
}

export interface OONIData {
  since: string;
  until: string;
  partial_tests?: string[];
  tests: OONITest[];
}

export interface RadarOutage {
  id?: string;
  scope?: string;
  start_date?: string;
  end_date?: string;
  event_type?: string;
  outage_cause?: string;
  outage_type?: string;
  locations?: string[];
  asns?: number[];
}

export interface RadarAnomaly {
  uuid?: string;
  start_date?: string;
  end_date?: string;
  status?: string;
  locations?: string[];
  asns?: number[];
}

export interface RadarData {
  outages: RadarOutage[];
  anomalies: RadarAnomaly[];
  partial?: boolean;
}

export interface GeoGlobeLayerDef {
  id: GeoGlobeLayerId;
  name: string;
  description: string;
  builtin: boolean;
  requiresToken?: boolean;
  defaultVisible: boolean;
  license: string;
  licenseUrl: string;
  attribution: string;
  note?: string;
}

export interface GeoGlobeLayerState {
  id: GeoGlobeLayerId;
  /** 面板本地可见性开关 */
  enabled: boolean;
  status: PublicLayerStatus;
  updatedAt: string | null;
  error: string | null;
}

export const NASA_ATTRIBUTION = "NASA Earth Observatory";
export const REMOTE_LAYER_IDS: readonly RemotePublicLayerId[] = ["atlas", "tor", "ooni", "radar"];

export const LAYER_REASON_TEXT: Readonly<Record<PublicLayerReasonCode, string>> = {
  disabled: "已关闭",
  fetch_gate_deleted: "代拉 VPS 已删除",
  token_missing: "未配置 Radar Token",
  token_invalid: "Radar Token 无效",
  radar_gate_unsupported: "Cloudflare Radar 不允许经 VPS 代拉",
  empty_snapshot: "上游返回空数据，已保留旧快照",
  snapshot_too_large: "上游响应超过大小上限",
  upstream_unauthorized: "上游拒绝访问（凭据无效或无权限）",
  public_layer_fetch_gate_offline: "指定的代拉 VPS 当前离线",
  public_layer_fetch_gate_unsupported: "指定的代拉 VPS 不支持抓取任务",
  source_unavailable: "数据源暂不可用",
};

export function translateLayerReason(code: string | null | undefined, admin: boolean): string {
  if (!code) return admin ? "未知原因" : "数据源暂不可用";
  if (!admin) {
    if (code === "disabled") return "已关闭";
    return "数据源暂不可用";
  }
  return LAYER_REASON_TEXT[code as PublicLayerReasonCode] ?? "数据源暂不可用";
}

export function formatPublicLayerStatusBadge(status: PublicLayerStatus): {
  label: string;
  tone: "ok" | "warn" | "bad" | "neutral" | "info";
} {
  switch (status) {
    case "builtin":
      return { label: "内置", tone: "info" };
    case "ready":
      return { label: "就绪", tone: "ok" };
    case "stale":
      return { label: "已过期", tone: "warn" };
    case "error":
      return { label: "不可用", tone: "bad" };
    case "disabled":
      return { label: "已关闭", tone: "neutral" };
    case "unknown":
    default:
      return { label: "未知", tone: "neutral" };
  }
}

export function resolvePublicLayerStatus(
  item: Pick<PublicLayerItem, "status" | "enabled"> | undefined,
  opts: { masterEnabled: boolean | null; builtin?: boolean },
): PublicLayerStatus {
  if (opts.builtin) return "builtin";
  if (opts.masterEnabled === false) return "disabled";
  if (!item) return "unknown";
  if (item.enabled === false || item.status === "disabled") return "disabled";
  if (
    item.status === "ready" ||
    item.status === "stale" ||
    item.status === "error" ||
    item.status === "builtin"
  ) {
    return item.status;
  }
  return "unknown";
}

export function formatPublicLayerStatusText(
  item: Pick<PublicLayerItem, "status" | "enabled" | "reason_code" | "last_error"> | undefined,
  opts: { admin: boolean; masterEnabled: boolean | null; builtin?: boolean },
): string {
  if (opts.builtin) return "内置底图";
  if (opts.masterEnabled === false) return "管理员已关闭公开数据图层";
  if (!item) return "未获取状态";
  if (item.enabled === false || item.status === "disabled") return "管理员已关闭";
  if (item.status === "ready") return "数据就绪";
  if (item.status === "stale") {
    if (!opts.admin) return "正在使用旧快照";
    const why = translateLayerReason(item.reason_code, true);
    return `数据已过期 · ${why}`;
  }
  if (item.status === "error") {
    if (!opts.admin) return "数据源暂不可用";
    return translateLayerReason(item.reason_code, true);
  }
  return "未知";
}

export const GEO_GLOBE_LAYERS: readonly GeoGlobeLayerDef[] = [
  {
    id: "daynight",
    name: "昼夜与城市灯火",
    description: "日面地形、夜面灯火与实时晨昏线",
    builtin: true,
    defaultVisible: true,
    license: "Public Domain",
    licenseUrl: "https://www.nasa.gov/nasa-brand-center/images-and-media/",
    attribution: NASA_ATTRIBUTION,
  },
  {
    id: "atlas",
    name: "RIPE Atlas 探针",
    description: "全球测量探针与锚点分布热度",
    builtin: false,
    defaultVisible: false,
    license: "RIPE Atlas Service Terms",
    licenseUrl: "https://atlas.ripe.net/docs/apis/rest-api-manual/",
    attribution: "Data provided by RIPE Atlas (RIPE NCC)",
  },
  {
    id: "tor",
    name: "Tor 中继分布",
    description: "按国家聚合的抗审查中继数与带宽光柱",
    builtin: false,
    defaultVisible: false,
    license: "CC0 1.0",
    licenseUrl: "https://metrics.torproject.org/about.html",
    attribution: "Tor Metrics / Onionoo",
  },
  {
    id: "ooni",
    name: "OONI 可达性",
    description: "各国代理协议封锁与异常率着色（无记录标未知）",
    builtin: false,
    defaultVisible: false,
    license: "CC BY-NC-SA 4.0",
    licenseUrl: "https://creativecommons.org/licenses/by-nc-sa/4.0/",
    attribution: "OONI",
    note: "仅个人非商业使用，实例运行时拉取",
  },
  {
    id: "radar",
    name: "Cloudflare Radar",
    description: "区域断网与流量异常标记（需管理员配置 Token）",
    builtin: false,
    requiresToken: true,
    defaultVisible: false,
    license: "CC BY-NC 4.0",
    licenseUrl: "https://developers.cloudflare.com/radar/",
    attribution: "Cloudflare Radar",
    note: "仅中心直连，Token 不离开中心",
  },
];

export function initialLayerStates(): Record<GeoGlobeLayerId, GeoGlobeLayerState> {
  return {
    daynight: {
      id: "daynight",
      enabled: true,
      status: "builtin",
      updatedAt: null,
      error: null,
    },
    atlas: { id: "atlas", enabled: false, status: "disabled", updatedAt: null, error: null },
    tor: { id: "tor", enabled: false, status: "disabled", updatedAt: null, error: null },
    ooni: { id: "ooni", enabled: false, status: "disabled", updatedAt: null, error: null },
    radar: { id: "radar", enabled: false, status: "disabled", updatedAt: null, error: null },
  };
}

export function isRemoteLayerId(id: string): id is RemotePublicLayerId {
  return id === "atlas" || id === "tor" || id === "ooni" || id === "radar";
}

function isFiniteNum(v: unknown): v is number {
  return typeof v === "number" && Number.isFinite(v);
}

function isValidCoord(lat: unknown, lon: unknown): boolean {
  return isFiniteNum(lat) && isFiniteNum(lon) && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180;
}

export function normalizeAtlasPoints(data: AtlasData | null | undefined): AtlasPoint[] {
  if (!data || !Array.isArray(data.points)) return [];
  const out: AtlasPoint[] = [];
  for (const pt of data.points) {
    if (!pt || !isValidCoord(pt.lat, pt.lon)) continue;
    const count = isFiniteNum(pt.count) && pt.count > 0 ? Math.floor(pt.count) : 0;
    const anchors = isFiniteNum(pt.anchor_count) && pt.anchor_count > 0 ? Math.floor(pt.anchor_count) : 0;
    if (count === 0 && anchors === 0) continue;
    out.push({ lat: pt.lat, lon: pt.lon, count, anchor_count: anchors });
  }
  return out;
}

export function normalizeTorCountries(data: TorData | null | undefined): TorCountry[] {
  if (!data || !Array.isArray(data.countries)) return [];
  const out: TorCountry[] = [];
  for (const c of data.countries) {
    if (!c || typeof c.cc !== "string") continue;
    const cc = c.cc.trim().toUpperCase();
    if (cc.length !== 2) continue;
    const relays = isFiniteNum(c.relays) && c.relays > 0 ? Math.floor(c.relays) : 0;
    if (relays === 0) continue;
    const bw = isFiniteNum(c.bandwidth_bps) && c.bandwidth_bps >= 0 ? c.bandwidth_bps : 0;
    out.push({ cc, relays, bandwidth_bps: bw });
  }
  return out;
}

/**
 * 汇总 OONI 各国异常率：仅使用后端真实 anomaly_rate（或 total>0 时的 (anomaly+confirmed)/total）。
 * 没有任何有效记录的国家不出现在 Map 中（视为「未知」，绝不填充 0）。
 */
export function buildOoniCountryRates(data: OONIData | null | undefined): Map<string, { rate: number; total: number; lowCoverageOnly: boolean }> {
  const acc = new Map<string, { num: number; den: number; lowOnly: boolean }>();
  if (!data || !Array.isArray(data.tests)) return new Map();

  for (const test of data.tests) {
    if (!test || !Array.isArray(test.countries)) continue;
    for (const c of test.countries) {
      if (!c || typeof c.cc !== "string") continue;
      const cc = c.cc.trim().toUpperCase();
      if (cc.length !== 2) continue;
      if (!isFiniteNum(c.total) || c.total <= 0) continue;
      const anom = isFiniteNum(c.anomaly) && c.anomaly >= 0 ? c.anomaly : 0;
      const conf = isFiniteNum(c.confirmed) && c.confirmed >= 0 ? c.confirmed : 0;
      const rate = isFiniteNum(c.anomaly_rate)
        ? Math.max(0, Math.min(1, c.anomaly_rate))
        : Math.max(0, Math.min(1, (anom + conf) / c.total));
      const prev = acc.get(cc);
      if (!prev) {
        acc.set(cc, { num: rate * c.total, den: c.total, lowOnly: Boolean(test.low_coverage) });
      } else {
        prev.num += rate * c.total;
        prev.den += c.total;
        prev.lowOnly = prev.lowOnly && Boolean(test.low_coverage);
      }
    }
  }

  const out = new Map<string, { rate: number; total: number; lowCoverageOnly: boolean }>();
  for (const [cc, v] of acc) {
    if (v.den > 0) {
      out.set(cc, { rate: Math.max(0, Math.min(1, v.num / v.den)), total: v.den, lowCoverageOnly: v.lowOnly });
    }
  }
  return out;
}

export interface RadarMarker {
  cc: string;
  outages: number;
  anomalies: number;
}

export function buildRadarCountryMarkers(data: RadarData | null | undefined): RadarMarker[] {
  if (!data) return [];
  const map = new Map<string, RadarMarker>();
  const bump = (ccRaw: string, field: "outages" | "anomalies") => {
    const cc = ccRaw.trim().toUpperCase();
    if (cc.length !== 2) return;
    const prev = map.get(cc) ?? { cc, outages: 0, anomalies: 0 };
    prev[field] += 1;
    map.set(cc, prev);
  };
  if (Array.isArray(data.outages)) {
    for (const o of data.outages) {
      if (!o || !Array.isArray(o.locations)) continue;
      for (const cc of o.locations) if (typeof cc === "string") bump(cc, "outages");
    }
  }
  if (Array.isArray(data.anomalies)) {
    for (const a of data.anomalies) {
      if (!a || !Array.isArray(a.locations)) continue;
      for (const cc of a.locations) if (typeof cc === "string") bump(cc, "anomalies");
    }
  }
  return [...map.values()];
}

// 关系视图数据：快照（结构，经 TanStack Query 共享缓存）+ SSE（实时速率）。
// 背景地球与关系视图共用 useLinkMapSnapshot(scope)（queryKey: ["linkmap", scope]），不再各自重复拉取；
// 速率放在不触发全局渲染的 LiveStore 里，面板每秒刷新一次。没有收到的数据显示「未知」，超过 stale_ms 没有新帧时标「数据中断」，不往后推算。
import { useEffect, useRef, useState } from "react";
import { api } from "../api";
import { shouldTriggerUnknownReload } from "./geo-map-model";
import type { ExitProbe, PortNeed, Reach } from "./core";
import { queryClient, useQuery } from "./query";
import { parseEventJson } from "./sse";
import { linkMapStreamStatusText, resolveLinkMapStreamState, type LinkMapStreamState } from "./linkmap-stream";
export {
  LINKMAP_STREAM_DISCONNECTED, LINKMAP_STREAM_LABELS,
  linkMapStreamStatusText, resolveLinkMapStreamState, type LinkMapStreamState,
} from "./linkmap-stream";

export interface GeoPlace {
  known: boolean;
  ip?: string;
  lat?: number;
  lon?: number;
  city?: string;
  region?: string;
  country?: string;
  asn?: number;
  org?: string;
  why?: string;
}
export interface MapNode {
  id: number;
  role?: "client" | "relay";
  name: string;
  protocol: string;
  network: string;
  security: string;
  port: number | null;
  kernel?: string;
  enabled: boolean;
  ports?: PortNeed[];
  reach?: Reach;
  users?: number;
}
export interface MapGate {
  id: number;
  name: string;
  online: boolean;
  place: GeoPlace;
  host?: Record<string, number | string | undefined>;
  state?: string;
  last_error?: string;
  kernels?: Record<string, string>;
  version?: string;
  last_seen_at?: string;
  entry: boolean;
  nodes: MapNode[];
}
export interface MapExitBinding {
  gate_id: number;
  status: "applied" | "failed" | "waiting";
  reason?: string;
  verified_at?: string;
}
export interface MapExit {
  id: string;
  exit_ref?: number;
  kind: string;
  label: string;
  sub?: string;
  port?: number;
  remark?: string;
  from_gate: number;
  to_gate?: number;
  to_node?: number;
  owner: "admin" | "self";
  address?: string;
  place: GeoPlace;
  probe?: ExitProbe;
  bindings?: MapExitBinding[];
  link?: string;
  members?: string[];
  skipped?: number;
  group?: boolean;
}
export interface MapPath {
  id: string;
  user_id: number;
  user: string;
  link_id?: number;
  link?: string;
  node_id: number;
  node: string;
  gate_id: number;
  chain_id?: number;
  chain?: string;
  route: "chain" | "nodechain" | "direct";
  exit_id: string;
  today_bytes: number | null;
}
export interface MapRule {
  id: number;
  gate_id: number;
  label: string;
  exit_id: string;
  node_id?: number;
  user_id?: number;
  priority?: number;
  domain?: string;
  ip?: string;
  enabled?: boolean;
}
export interface UnusedExit {
  id: number;
  label: string;
  kind: string;
  remark?: string;
}
export type LinkMapRange = "live" | "1h" | "24h";

export interface MapPossibleLink {
  id: number;
  name: string;
  user_id: number;
  user: string;
}

export interface ClientGeoCoverage {
  source: string; // xray | sing-box | edgefront
  node_id?: number;
  status: string; // supported | unsupported_kernel_version | unsupported_protocol | db_unready | unavailable
  reason?: string;
}

export interface MapClientPlaceLiveDelta {
  id: string;
  conns: number | null;
  rate: number | null;
  rate_split: "exact" | "unsplit";
  errors?: number | null;
  low_goodput?: number | null;
  last_seen_at: string;
}

export interface MapClientPlace {
  id: string; // 稳定键：link:<link_id>:... 或 node:<node_id>:...
  scope?: "link" | "node";
  link_id: number | null;
  link: string;
  user_id: number | null;
  user: string;
  possible_links?: MapPossibleLink[];
  gate_id: number;
  node_id: number;
  exit_id: string;
  via: "direct" | "edge"; // 直连 / CF 路径
  country: string;
  country_name: string;
  city?: string;
  lat?: number;
  lon?: number;
  asn?: number; // 仅管理员返回
  org?: string; // 仅管理员返回
  carrier?: "ct" | "cu" | "cm" | "other"; // 仅国内且管理员返回
  province?: string; // 仅国内且管理员返回
  colo?: string; // CF 机房，仅 edge 且管理员返回
  conns: number | null; // null = 未知
  rate: number | null; // 该地点该链接的 B/s；分不到城市时为 null
  rate_split: "exact" | "unsplit"; // unsplit 时界面显示「合计 x，分城市未知」
  bytes: number | null; // 所选时间窗内
  errors: number | null;
  low_goodput: number | null;
  last_seen_at: string;
}

export interface LinkMap {
  admin: boolean;
  version: string;
  geo: { ready: boolean; manifest_ready: boolean; manifest_error?: string; error?: string; built?: string; fetched?: string };
  gates: MapGate[];
  exits: MapExit[];
  paths: MapPath[];
  rules?: MapRule[];
  unused_exits?: UnusedExit[];
  users?: { id: number; name: string; paths: string[] }[];
  hidden_rules?: number;
  client_places?: MapClientPlace[];
  client_places_unknown?: number;
  geo_coverage?: ClientGeoCoverage[];
}

export interface Rate {
  up: number;
  down: number;
}
export type GateLiveStateKind = "receiving" | "requested" | "unsupported" | "offline" | "error";
export interface GateLiveState {
  state: GateLiveStateKind;
  reason: string;
}
interface LiveEvent {
  gate: number;
  at: number;
  net?: Rate;
  paths: Record<string, Rate>;
  exits: Record<string, Rate>;
  active?: Record<string, number>;
  places?: MapClientPlaceLiveDelta[];
  geo_coverage?: ClientGeoCoverage[];
}

// Series 是一个对象最近 5 分钟的速率（每 2 秒一点；null 表示那一帧算不出来）。
export interface Series {
  at: number[];
  v: (number | null)[];
  last?: Rate;
}

const keep = 150;
const maxSeriesKeys = 500;
const maxGateKeys = 200;
const maxPlaceKeys = 500;
const maxActiveKeys = 500;
const maxCoverageKeys = 500;

function touchBounded<K, V>(map: Map<K, V>, key: K, value: V, limit: number) {
  if (map.has(key)) map.delete(key);
  map.set(key, value);
  while (map.size > limit) {
    const oldest = map.keys().next().value;
    if (oldest === undefined) break;
    map.delete(oldest);
  }
}

export class LiveStore {
  paths = new Map<string, Series>();
  exits = new Map<string, Series>();
  nets = new Map<number, Series>();
  active = new Map<string, number>();
  gateAt = new Map<number, number>(); // 每台 Gate 最近一帧的时间
  liveStates = new Map<number, GateLiveState>();
  // 只留最新一帧位置增量与覆盖状态，不进入 keep=150 历史序列
  placeLive = new Map<string, MapClientPlaceLiveDelta>();
  geoCoverage = new Map<string, ClientGeoCoverage>();
  pulses: { gate: number; at: number }[] = [];
  // connected：收到过 hello 且 35 秒内收到过任何消息（中心每 15 秒推一次 ping；反代可能不把断开传给浏览器）。
  private open = false; streamState: LinkMapStreamState = "connecting"; heardAt = 0;
  setStreamState(next: LinkMapStreamState) { this.streamState = next; this.open = next === "live"; if (next === "live") this.heardAt = Date.now(); }
  get connected() { return this.open && Date.now() - this.heardAt < 35_000; }
  set connected(v: boolean) {
    if (v) this.setStreamState("live"); else { this.open = false; if (this.streamState === "live") this.streamState = "disconnected"; }
  }
  staleMs = 10_000;
  everyMs = 2_000;

  reset() {
    this.paths.clear(); this.exits.clear(); this.nets.clear(); this.active.clear();
    this.gateAt.clear(); this.liveStates.clear(); this.placeLive.clear(); this.geoCoverage.clear();
    this.pulses.length = 0; this.open = false; this.heardAt = 0; this.streamState = "connecting";
  }

  private push<K>(map: Map<K, Series>, key: K, at: number, r: Rate | undefined, limit: number) {
    let s = map.get(key);
    if (!s) s = { at: [], v: [] };
    touchBounded(map, key, s, limit);
    s.at.push(at);
    s.v.push(r ? r.up + r.down : null);
    if (r) s.last = r;
    if (s.at.length > keep) {
      s.at.shift();
      s.v.shift();
    }
  }

  setLiveStates(states?: Record<string, GateLiveState> | null) {
    if (!states) return;
    for (const [key, value] of Object.entries(states)) {
      const id = Number(key);
      if (Number.isFinite(id) && value) touchBounded(this.liveStates, id, value, maxGateKeys);
    }
  }

  liveStateOf(gate: number): GateLiveState | undefined {
    return this.liveStates.get(gate);
  }

  // ingest 收一帧；pathIds / exitIds 是这台 Gate 上应该有的对象（没出现的记为 null）。
  ingest(ev: LiveEvent, pathIds: string[], exitIds: string[]) {
    for (const id of pathIds) this.push(this.paths, id, ev.at, ev.paths[id], maxSeriesKeys);
    for (const id of exitIds) this.push(this.exits, id, ev.at, ev.exits[id], maxSeriesKeys);
    if (ev.net !== undefined) this.push(this.nets, ev.gate, ev.at, ev.net, maxGateKeys);
    for (const [k, v] of Object.entries(ev.active ?? {})) touchBounded(this.active, k, v, maxActiveKeys);
    if (ev.places) {
      for (const p of ev.places) {
        if (p && p.id) touchBounded(this.placeLive, p.id, p, maxPlaceKeys);
      }
    }
    if (ev.geo_coverage) {
      for (const c of ev.geo_coverage) {
        if (c && c.source) touchBounded(this.geoCoverage, `${c.source}:${c.node_id ?? 0}`, c, maxCoverageKeys);
      }
    }
    touchBounded(this.gateAt, ev.gate, ev.at, maxGateKeys);
    this.pulses.push({ gate: ev.gate, at: performance.now() });
    if (this.pulses.length > 50) this.pulses.shift();
  }

  // stale：这台 Gate 超过 staleMs 没有新帧（或从没收到过）。
  stale(gate: number, now = Date.now()) {
    const at = this.gateAt.get(gate);
    return at === undefined || now - at > this.staleMs;
  }

  // smooth 在最近两次采样之间按时间插值（只在两个真实值之间过渡，不往后推）。
  smooth(s: Series | undefined, now = Date.now()): number | null {
    if (!s || s.v.length === 0) return null;
    const n = s.v.length;
    const b = s.v[n - 1];
    if (b === null) return null;
    const a = n > 1 ? s.v[n - 2] : null;
    if (a === null) return b;
    const t = Math.min(1, Math.max(0, (now - s.at[n - 1]) / this.everyMs));
    return a + (b - a) * t;
  }
}

// useLinkMapSnapshot 是背景地球与关系视图共用的快照缓存（queryKey: ["linkmap", scope, range]，staleTime 30s）。
export function useLinkMapSnapshot(scope: "admin" | "me", range: LinkMapRange = "live", options: { enabled?: boolean } = {}) {
  const path = `${scope === "admin" ? "/admin/linkmap" : "/me/linkmap"}?range=${range}`;
  return useQuery({
    queryKey: ["linkmap", scope, range] as const,
    queryFn: () => api(path) as Promise<LinkMap>,
    staleTime: 30_000,
    enabled: options.enabled !== false,
  });
}

// useLinkMap 复用共享快照缓存并保持 SSE 连接；结构变了或 live 出现未知地点 id 时节流刷新快照。tick 每秒加一，驱动面板刷新。
export function useLinkMap(admin: boolean, options: { enabled?: boolean; range?: LinkMapRange } = {}) {
  const enabled = options.enabled !== false;
  const range: LinkMapRange = options.range ?? "live";
  const scope: "admin" | "me" = admin ? "admin" : "me";
  const base = admin ? "/api/v1/admin/linkmap" : "/api/v1/me/linkmap";
  const apiPath = `${admin ? "/admin/linkmap" : "/me/linkmap"}?range=${range}`;
  const query = useQuery({
    queryKey: ["linkmap", scope, range] as const,
    queryFn: () => api(apiPath) as Promise<LinkMap>,
    staleTime: 30_000,
    enabled,
  });
  const map = query.data ?? null;
  const error = query.error instanceof Error ? query.error : query.error ? new Error(String(query.error)) : null;
  const [tick, setTick] = useState(0);
  const store = useRef(new LiveStore());
  const mapRef = useRef<LinkMap | null>(null);
  mapRef.current = map;
  const rangeRef = useRef<LinkMapRange>(range);
  rangeRef.current = range;
  const lastUnknownReloadRef = useRef<number | null>(null);
  const reload = async () => {
    await queryClient.invalidateQueries({ queryKey: ["linkmap", scope, rangeRef.current] });
  };
  const reloadRef = useRef(reload);
  reloadRef.current = reload;
  const prevScopeRef = useRef(scope);
  useEffect(() => {
    if (prevScopeRef.current !== scope) {
      prevScopeRef.current = scope;
      store.current.reset();
    }
    if (!enabled || range !== "live") {
      store.current.setStreamState("disconnected");
      return;
    }
    store.current.setStreamState(store.current.heardAt > 0 ? "reconnecting" : "connecting");
    // 浏览器只在网络断开时自动重连；服务端（或反代）回了非 200 时 EventSource 会永久关闭，这里按退避自己重建。
    // 页面隐藏或切到历史窗口（1h/24h）时暂停实时流与每秒刷新，恢复可见时重建并刷新快照。
    let es: EventSource | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let timer: ReturnType<typeof setInterval> | undefined;
    let wait = 2000;
    let stopped = false;
    const stopStream = () => {
      es?.close();
      es = null;
      clearTimeout(retry);
      retry = undefined;
      clearInterval(timer);
      timer = undefined;
      store.current.setStreamState("disconnected");
    };
    const connect = () => {
      if (stopped || document.visibilityState === "hidden") return;
      store.current.heardAt = Date.now();
      es = new EventSource(base + "/live");
      es.addEventListener("hello", (e) => {
        store.current.heardAt = Date.now();
        const h = parseEventJson<{
          version?: string;
          stale_ms?: number;
          every_ms?: number;
          live_states?: Record<string, GateLiveState>;
        }>((e as MessageEvent).data);
        if (!h) return;
        store.current.connected = true;
        store.current.staleMs = h.stale_ms ?? 10_000;
        store.current.everyMs = h.every_ms ?? 2_000;
        if (h.live_states) store.current.setLiveStates(h.live_states);
        setTick((n) => n + 1);
        wait = 2000;
        if (mapRef.current && h.version && h.version !== mapRef.current.version) void reloadRef.current();
      });
      es.addEventListener("state", (e) => {
        store.current.heardAt = Date.now();
        const payload = parseEventJson<{ live_states?: Record<string, GateLiveState> }>((e as MessageEvent).data);
        if (!payload) return;
        store.current.setLiveStates(payload.live_states);
        setTick((n) => n + 1);
      });
      es.addEventListener("frame", (e) => {
        store.current.heardAt = Date.now();
        const ev = parseEventJson<LiveEvent>((e as MessageEvent).data);
        if (!ev || typeof ev.gate !== "number" || !ev.paths || !ev.exits) return;
        const m = mapRef.current;
        const paths = m ? m.paths.filter((p) => p.gate_id === ev.gate).map((p) => p.id) : Object.keys(ev.paths);
        const exits = m ? m.exits.filter((x) => x.from_gate === ev.gate).map((x) => x.id) : Object.keys(ev.exits);
        store.current.ingest(ev, paths, exits);
        if (m && ev.places && ev.places.length > 0 && rangeRef.current === "live") {
          const known = new Set((m.client_places ?? []).map((p) => p.id));
          const unknownIds = ev.places.map((p) => p.id).filter((id) => id && !known.has(id));
          const now = Date.now();
          if (shouldTriggerUnknownReload(unknownIds, lastUnknownReloadRef.current, now)) {
            lastUnknownReloadRef.current = now;
            void reloadRef.current();
          }
        }
      });
      es.addEventListener("topology", () => void reloadRef.current());
      es.addEventListener("ping", () => (store.current.heardAt = Date.now()));
      es.onerror = () => {
        if (es?.readyState === EventSource.CONNECTING) {
          // 服务端 2 分钟正常轮换或浏览器自动重连：保留已有数据不清空，切到重连中。
          store.current.setStreamState("reconnecting");
          setTick((n) => n + 1);
          return;
        }
        store.current.setStreamState("disconnected");
        setTick((n) => n + 1);
        if (es?.readyState === EventSource.CLOSED) reconnect();
      };
    };
    const reconnect = () => {
      if (stopped || retry || document.visibilityState === "hidden") return;
      es?.close();
      es = null;
      retry = setTimeout(() => {
        retry = undefined;
        void reloadRef.current();
        connect();
      }, wait);
      wait = Math.min(wait * 2, 30_000);
    };
    const startTimer = () => {
      if (timer || stopped || document.visibilityState === "hidden") return;
      // 半开的连接（反代没把断开传给浏览器）不会报错：35 秒没收到任何消息（中心每 15 秒推 ping）就重建。
      timer = setInterval(() => {
        setTick((n) => n + 1);
        if (Date.now() - store.current.heardAt > 35_000) {
          store.current.setStreamState("disconnected");
          reconnect();
        }
      }, 1000);
    };
    const onVisibility = () => {
      if (document.visibilityState === "hidden") {
        stopStream();
      } else if (!stopped) {
        wait = 2000;
        store.current.setStreamState(store.current.heardAt > 0 ? "reconnecting" : "connecting");
        connect();
        startTimer();
        void reloadRef.current();
      }
    };
    document.addEventListener("visibilitychange", onVisibility);
    if (document.visibilityState !== "hidden") {
      connect();
      startTimer();
    }
    return () => {
      stopped = true;
      document.removeEventListener("visibilitychange", onVisibility);
      stopStream();
    };
  }, [base, scope, enabled, range]);
  return { map, error, store: store.current, tick, reload };
}

const liveStateLabels: Record<GateLiveStateKind, string> = {
  receiving: "正在接收上报", requested: "正在请求上报…", unsupported: "Gate 不支持实时上报（能力版本不足）", offline: "VPS 离线", error: "实时上报异常",
};
// liveReasonText：把 SSE 下发的 live_states 与连接/超时原因翻译成明确中文提示，与页脚共用同一流状态判定。
export function liveReasonText(store: LiveStore, gate: number, online?: boolean): string {
  const streamState = resolveLinkMapStreamState(store);
  if (streamState !== "live") return linkMapStreamStatusText("live", streamState);
  const st = store.liveStateOf(gate);
  if (st) {
    if (st.reason?.trim()) return st.reason.trim();
    if (st.state !== "receiving") return liveStateLabels[st.state] ?? "等待 VPS 上报";
  }
  if (online === false) return "VPS 离线";
  const at = store.gateAt.get(gate);
  if (at) return `数据中断 ${Math.max(1, Math.round((Date.now() - at) / 1000))} 秒`;
  return "等待 VPS 上报";
}

const regionNames = typeof Intl !== "undefined" && "DisplayNames" in Intl ? new Intl.DisplayNames(["zh-CN"], { type: "region" }) : null;

// placeText：城市 · 国家（国家按代码显示中文名）；不知道位置时给出原因。
export function placeText(p?: Pick<GeoPlace, "known" | "why" | "country" | "city"> | null) {
  if (!p || !p.known) return p?.why ? `位置未知（${p.why}）` : "位置未知";
  let country = p.country ?? "";
  try {
    country = (p.country && regionNames?.of(p.country)) || country;
  } catch {
    // 不认识的代码原样显示
  }
  return [p.city, country].filter(Boolean).join(" · ") || "位置未知";
}

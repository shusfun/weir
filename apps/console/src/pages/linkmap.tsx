// 关系视图（设计稿 ALinkmap + relation-view 职责表达）：保留原有 hero 大字结论、背景点阵地球、三栏关系图与表格视图；
// 默认展示 3D 地球（three.js 懒加载独立 chunk），WebGL 不可用时明确提示并切到平面图（Equal Earth）。
// 管理员看全部（含 ASN / 运营商，绝不显示 IP）并可按用户/VPS/搜索筛选；普通用户（含 embedded）只看本人设备城市与线路状态。
import { Suspense, lazy, useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Badge, Button, Card, ChipLabel, Notice, PageHeader, PageState, SearchInput, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, StatusLamp, useToast } from "@weir/ui";
import { ArrowRight } from "lucide-react";
import { api } from "../api";
import { State } from "../components/feedback";
import { GeoDataAlert, GeoDataStatus, classifyGeoRefreshOutcome, evaluateGeoDataStatus, type GeoRefreshReply } from "../components/geo-data-status";
import { GeoMapCanvas } from "../components/geo-map-canvas";
import { GeoMapDetailDialog } from "../components/geo-map-detail-dialog";
import { probeWebGL } from "../components/geo-globe/webgl";
import {
  CITY_ZOOM_THRESHOLD,
  geoCoverageSourceLabel,
  geoCoverageStatusLabel,
  hasCoords,
  isNodeScopedPlace,
  mergeGeoCoverage,
  mergePlaceLiveDeltas,
  unsupportedGeoCoverage,
} from "../lib/geo-map-model";
import { aggregateClientPlaces, formatSplitRate, healthOf } from "../lib/geo-map-cluster";
import { RelationDetailDialog } from "../components/relation-detail-dialog";
import { RelationGraph, RelationLegend, RelationUnusedExits } from "../components/relation-graph";
import { buildRealtimeRelation, getLinkMapSearchPlaceholder, type RelationRange } from "../components/relation-model";
import { RelationTable } from "../components/relation-table";
import { field, useConsoleContext } from "../lib/console-context";
import type { LinkMapDemoScenario } from "../lib/linkmap-demo";
import { formatByteRate } from "../lib/format-rate";
import {
  linkMapStreamStatusText,
  liveReasonText,
  resolveLinkMapStreamState,
  useLinkMap,
  type LinkMap,
  type LiveStore,
  type MapClientPlace,
} from "../lib/linkmap";
import { bytes } from "../lib/models";

type LinkMapViewMode = "globe" | "map" | "graph" | "table";
type LinkMapDemoMod = typeof import("../lib/linkmap-demo");

const GlobeView = lazy(() => import("../components/geo-globe/globe-view"));
const DevRelationDemoBar = import.meta.env.DEV
  ? lazy(() => import("../components/relation-demo-bar").then((mod) => ({ default: mod.RelationDemoBar })))
  : null;

function parseViewMode(raw: string | null, fallback: LinkMapViewMode): LinkMapViewMode {
  if (raw === "globe" || raw === "map" || raw === "graph" || raw === "table") return raw;
  return fallback;
}

export function LinkMapPage({ admin, embedded = false }: { admin: boolean; embedded?: boolean }) {
  const [params, setParams] = useSearchParams();
  const webgl = useMemo(() => probeWebGL(), []);
  const [webglFallbackReason, setWebglFallbackReason] = useState<string | null>(null);
  const globeUnavailableReason = !webgl.available
    ? webgl.reason || "当前浏览器不支持或已禁用 WebGL"
    : webglFallbackReason;
  const globeDisabled = Boolean(globeUnavailableReason);
  const defaultView: LinkMapViewMode = globeDisabled ? "map" : "globe";
  const requestedView = parseViewMode(params.get("view"), defaultView);
  const view: LinkMapViewMode = globeDisabled && requestedView === "globe" ? "map" : requestedView;
  const isGeoView = view === "globe" || view === "map";
  const [activeOnly, setActiveOnly] = useState(false);
  const [search, setSearch] = useState("");
  const [focusKey, setFocusKey] = useState<string | null>(null);
  const [unknownOpen, setUnknownOpen] = useState(false);
  const [demoMod, setDemoMod] = useState<LinkMapDemoMod | null>(null);
  const rawDemoParam = import.meta.env.DEV ? params.get("demo") : null;
  const [demoScenario, setDemoScenario] = useState<LinkMapDemoScenario | null>(null);

  useEffect(() => {
    if (!import.meta.env.DEV || demoMod) return;
    let alive = true;
    void import("../lib/linkmap-demo").then((mod) => {
      if (!alive) return;
      setDemoMod(mod);
      if (rawDemoParam) {
        const parsed = mod.parseLinkMapDemoScenario(rawDemoParam);
        if (parsed) setDemoScenario(parsed);
      }
    });
    return () => { alive = false; };
  }, [demoMod, rawDemoParam]);

  const rangeParam = params.get("range");
  const range: RelationRange = rangeParam === "1h" || rangeParam === "24h" ? rangeParam : "live";
  const rangeLabel = range === "1h" ? "1 小时" : range === "24h" ? "24 小时" : "实时";

  const isDemo = import.meta.env.DEV && demoScenario !== null && demoMod !== null;
  const live = useLinkMap(admin, { enabled: !isDemo, range });
  const demo = useMemo<{ map: LinkMap; store: LiveStore } | null>(
    () => (isDemo && demoScenario && demoMod ? demoMod.buildLinkMapDemo(demoScenario, { admin }) : null),
    [isDemo, demoScenario, demoMod, admin],
  );

  const m = demo?.map ?? live.map;
  const store = demo?.store ?? live.store;
  const toast = useToast();
  const [geoRefreshing, setGeoRefreshing] = useState(false);
  const error = isDemo ? null : live.error;
  const reload = live.reload;

  async function refreshGeoIP() {
    if (geoRefreshing) return;
    setGeoRefreshing(true);
    try {
      const res = (await api("/admin/geoip/refresh", "POST")) as GeoRefreshReply;
      const outcome = classifyGeoRefreshOutcome(res);
      toast(outcome.title, {
        tone: outcome.tone,
        ...(outcome.description ? { description: outcome.description } : {}),
      });
      if (outcome.shouldReload) await reload();
    } catch (err) {
      toast("刷新国家数据失败", {
        tone: "bad",
        description: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setGeoRefreshing(false);
    }
  }

  const selected = params.get("sel");
  const user = params.get("user") ? Number(params.get("user")) : undefined;
  const gate = params.get("gate") ? Number(params.get("gate")) : undefined;

  const set = (patch: Record<string, string | undefined>) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(patch)) {
      if (v === undefined || v === "") next.delete(k);
      else next.set(k, v);
    }
    setParams(next, { replace: true });
  };

  const onDemoChange = (next: LinkMapDemoScenario | null) => {
    setDemoScenario(next);
    setFocusKey(null);
    setUnknownOpen(false);
    set({ demo: next ?? undefined, sel: undefined });
  };

  const hasFilter = user !== undefined || gate !== undefined || activeOnly || search.trim().length > 0;
  const resetFilters = () => {
    setActiveOnly(false);
    setSearch("");
    setFocusKey(null);
    set({ user: undefined, gate: undefined, sel: undefined });
  };

  const graph = useMemo(() => {
    if (!m) return null;
    return buildRealtimeRelation(m, store, {
      user,
      gate,
      activeOnly,
      search,
      range,
      liveReason: (gid, online) => liveReasonText(store, gid, online),
    });
  }, [m, store, user, gate, activeOnly, search, range, live.tick]);

  const liveMerged = useMemo(() => {
    const base = m?.client_places ?? [];
    if (range !== "live" || isDemo) return { places: base, unknownIds: [] as string[] };
    return mergePlaceLiveDeltas(base, store.placeLive);
  }, [m?.client_places, store.placeLive, range, isDemo, live.tick]);

  const geoCoverage = useMemo(
    () => mergeGeoCoverage(m?.geo_coverage, isDemo || range !== "live" ? null : store.geoCoverage),
    [m?.geo_coverage, store.geoCoverage, isDemo, range, live.tick],
  );
  const unsupportedCoverage = useMemo(
    () => unsupportedGeoCoverage(geoCoverage),
    [geoCoverage],
  );

  // 共用筛选条件过滤全球客户端位置明细
  const filteredPlaces: MapClientPlace[] = useMemo(() => {
    if (!m || liveMerged.places.length === 0) return [];
    const q = search.trim().toLowerCase();
    const gateById = new Map(m.gates.map((g) => [g.id, g]));
    const exitById = new Map(m.exits.map((x) => [x.id, x]));
    return liveMerged.places.filter((cp) => {
      if (user !== undefined && cp.user_id !== user) return false;
      if (gate !== undefined && cp.gate_id !== gate) return false;
      if (activeOnly && range === "live") {
        if ((cp.rate ?? 0) <= 0 && (cp.conns ?? 0) <= 0) return false;
      }
      if (q) {
        const g = gateById.get(cp.gate_id);
        const x = exitById.get(cp.exit_id);
        const nodeScoped = isNodeScopedPlace(cp);
        const hay = [
          nodeScoped ? "未归属 按节点统计" : "",
          cp.user,
          cp.link,
          admin && nodeScoped ? (cp.possible_links ?? []).map((pl) => `${pl.name} ${pl.user}`).join(" ") : "",
          cp.country_name,
          cp.country,
          cp.city,
          admin ? cp.province : "",
          admin ? cp.colo : "",
          admin ? cp.org : "",
          admin && cp.asn ? `AS${cp.asn}` : "",
          g?.name,
          x?.label,
        ]
          .filter(Boolean)
          .join(" ")
          .toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [m, liveMerged.places, user, gate, activeOnly, search, range, admin]);

  const unknownPlaces = useMemo(
    () => filteredPlaces.filter((cp) => !hasCoords(cp)),
    [filteredPlaces],
  );
  const unknownCount = !hasFilter && typeof m?.client_places_unknown === "number"
    ? Math.max(m.client_places_unknown, unknownPlaces.length)
    : unknownPlaces.length;

  // 解析选中的 place:<country|city>:... 详情对象（无需依赖投影坐标）
  const selectedPlaceCluster = useMemo(() => {
    if (!selected || !selected.startsWith("place:")) return null;
    const rawId = selected.slice(6);
    const level = rawId.startsWith("country:") ? "country" : "city";
    const { clusters } = aggregateClientPlaces(filteredPlaces, level, (lon, lat) => ({ x: lon, y: lat }));
    return clusters.find((c) => c.selKey === selected) ?? null;
  }, [selected, filteredPlaces]);

  const geoEval = m ? evaluateGeoDataStatus(m.geo) : null;
  useConsoleContext({
    page: embedded ? "我的节点" : "关系视图",
    tab: embedded ? "关系视图" : undefined,
    notices: m && geoEval
      ? [`${m.gates.length} 台 VPS，${m.paths.length} 条路径`, `国家数据：${geoEval.label}`]
      : [],
    form: [
      field("view", "视角", view),
      field("user", "筛选用户", m?.users?.find((u) => u.id === user)?.name),
      field("gate", "筛选 VPS", m?.gates.find((g) => g.id === gate)?.name),
      field("range", "时间窗", range),
      field("sel", "选中", selected),
    ],
  });

  const activeClientCount = graph
    ? graph.clients.filter((c) => range === "live" && c.rate !== null && c.rate > 0).length
    : 0;
  const activeGateCount = graph
    ? new Set(graph.clients.map((c) => c.gateId).filter((id): id is number => id !== undefined)).size
    : 0;
  const hasUnknown = graph ? range === "live" && graph.clients.some((c) => c.rate === null) : false;

  const mapCityCount = useMemo(() => {
    const s = new Set<string>();
    for (const cp of filteredPlaces) {
      if (hasCoords(cp)) s.add(cp.city || cp.country_name);
    }
    return s.size;
  }, [filteredPlaces]);

  const heroTitle = !m || !graph
    ? "关系视图"
    : isGeoView && filteredPlaces.length > 0
      ? <>{filteredPlaces.length} 个客户端<br />分布 {mapCityCount} 城</>
      : graph.clients.length === 0
        ? hasFilter
          ? "没有匹配的连接"
          : <>暂无活跃<br />客户端</>
        : range !== "live"
          ? <>{graph.clients.length} 条路径<br />速率未知</>
          : activeClientCount > 0
            ? <>{activeClientCount} 个客户端<br />正在使用</>
            : <>{graph.clients.length} 条路径<br />{hasUnknown ? "实时速率未知" : "此刻没有流量"}</>;

  const heroDesc = !m || !graph
    ? "从左到右：客户端（订阅链接）→ VPS · 节点 → 落地代理；可切换 3D 地球与全球平面视角。"
    : isGeoView
      ? `经 ${m.gates.length} 台 VPS、${m.exits.length} 个出口；${view === "globe" ? "拖拽旋转地球、滚轮缩放" : "按缩放级别从国家聚合到城市"}，点击节点查看详情。`
      : range !== "live"
        ? `关系图在${range === "1h" ? " 1 小时" : " 24 小时"}窗口下只显示当天累计流量，路径速率未知；切到地图可看该时间窗的客户端分布与流量。`
        : graph.clients.length > 0
          ? `经 ${activeGateCount} 台 VPS、${graph.exits.length} 个在用出口；悬停高亮完整路径，点击查看详情。`
          : hasFilter
            ? "放宽筛选条件或点击重置查看全部关系。"
            : `${m.gates.length} 台 VPS · ${graph.unusedExits.length} 个未用出口。接入订阅并产生流量后，这里会实时呈现路径关系。`;

  const rangeControl = (
    <Segmented
      size="sm"
      value={range}
      onValueChange={(v) => set({ range: v === "live" ? undefined : String(v) })}
      options={[
        ["live", "实时"],
        ["1h", "1 小时"],
        ["24h", "24 小时"],
      ]}
      aria-label="时间窗"
    />
  );

  const header = embedded ? null : (
    <PageHeader size="hero" title={heroTitle} description={heroDesc} actions={rangeControl} />
  );

  if (!m || !graph) {
    return (
      <div className="stack">
        {import.meta.env.DEV && DevRelationDemoBar && (
          <Suspense fallback={null}>
            <DevRelationDemoBar scenario={demoScenario} onChange={onDemoChange} compact={embedded} />
          </Suspense>
        )}
        {header}
        <State loading={!error} error={error} onRetry={() => void reload()} />
      </div>
    );
  }

  const gateById = new Map(m.gates.map((g) => [g.id, g]));
  const exitById = new Map(m.exits.map((x) => [x.id, x]));
  const nodeNameById = new Map<number, string>();
  for (const g of m.gates) {
    for (const n of g.nodes) nodeNameById.set(n.id, n.name);
  }

  const hasMapData = filteredPlaces.length > 0 || unknownCount > 0;
  const noDataForGraph = graph.clients.length === 0 && graph.edges.filter((e) => e.kind === "rule").length === 0;

  return (
    <div className="stack gap-[var(--weir-gap-17)]">
      {import.meta.env.DEV && DevRelationDemoBar && (
        <Suspense fallback={null}>
          <DevRelationDemoBar scenario={demoScenario} onChange={onDemoChange} compact={embedded} />
        </Suspense>
      )}
      {header}

      {/* 异常摘要胶囊（数据中断、验证失败） */}
      {graph.alerts.length > 0 && (
        <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)]" aria-label="异常摘要">
          {graph.alerts.slice(0, 4).map((a, idx) =>
            a.targetKey ? (
              <Button
                key={`${a.text}-${idx}`}
                variant="outline"
                size="xs"
                onClick={() => set({ sel: a.targetKey })}
              >
                <Badge variant="status" tone={a.tone === "bad" ? "bad" : "warn"}>{a.text}</Badge>
              </Button>
            ) : (
              <Badge key={`${a.text}-${idx}`} variant="status" tone={a.tone === "bad" ? "bad" : "warn"}>{a.text}</Badge>
            ),
          )}
        </div>
      )}

      {/* 视图切换与筛选工具栏（地球 / 平面 / 关系图 / 表格） */}
      <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
        <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)]">
          <Segmented
            size="sm"
            value={view}
            onValueChange={(v) => {
              if (v === "globe" && globeDisabled) return;
              set({ view: v === defaultView ? undefined : String(v), sel: undefined });
            }}
            options={[
              globeDisabled
                ? (["globe", "地球", { disabled: true, title: globeUnavailableReason ?? "WebGL 不可用" }] as const)
                : (["globe", "地球"] as const),
              ["map", "平面"],
              ["graph", "关系图"],
              ["table", "表格"],
            ]}
            aria-label="视图切换"
          />
          {embedded && rangeControl}
          {admin && (m.users?.length || 0) > 0 && (
            <Select value={user === undefined ? "" : String(user)} onValueChange={(v) => set({ user: String(v) || undefined, sel: undefined })}>
              <SelectTrigger aria-label="按用户筛选" className="w-auto min-w-[141px]">
                <SelectValue>{m.users?.find((u) => u.id === user)?.name ?? "全部用户"}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="">全部用户</SelectItem>
                {(m.users ?? []).map((u) => <SelectItem key={u.id} value={String(u.id)}>{u.name}</SelectItem>)}
              </SelectContent>
            </Select>
          )}
          {admin && m.gates.length > 1 && (
            <Select value={gate === undefined ? "" : String(gate)} onValueChange={(v) => set({ gate: String(v) || undefined, sel: undefined })}>
              <SelectTrigger aria-label="按 VPS 筛选" className="w-auto min-w-[141px]">
                <SelectValue>{m.gates.find((g) => g.id === gate)?.name ?? "全部 VPS"}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="">全部 VPS</SelectItem>
                {m.gates.map((g) => <SelectItem key={g.id} value={String(g.id)}>{g.name}</SelectItem>)}
              </SelectContent>
            </Select>
          )}
          <SearchInput
            className="w-[261px] max-sm:w-full"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            onClear={() => setSearch("")}
            placeholder={getLinkMapSearchPlaceholder(admin, isGeoView)}
            aria-label="搜索关系"
          />
          <Button
            size="xs"
            variant={activeOnly ? "secondary" : "outline"}
            aria-pressed={activeOnly}
            onClick={() => setActiveOnly((v) => !v)}
          >
            只看正在用
          </Button>
        </div>
        {hasFilter && (
          <Button size="xs" variant="ghost" onClick={resetFilters}>
            重置筛选
          </Button>
        )}
        <GeoDataStatus
          geo={m.geo}
          admin={admin}
          isDemo={isDemo}
          refreshing={geoRefreshing}
          onRefresh={() => void refreshGeoIP()}
        />
      </div>

      {view === "graph" && <RelationLegend />}

      {globeDisabled && (requestedView === "globe" || view === "map") && (
        <Notice tone="warn">
          <span>当前浏览器不支持或已禁用 WebGL，已切换到平面图（{globeUnavailableReason}）。</span>
        </Notice>
      )}

      {isGeoView ? (
        <div className="stack gap-[var(--weir-gap-17)]">
          {unsupportedCoverage.length > 0 && (
            <Notice tone="warn">
              <div className="stack gap-[var(--weir-gap-5)]">
                <strong className="text-meta font-semibold">部分来源不支持定位或按个人拆分</strong>
                {unsupportedCoverage.map((c, idx) => (
                  <div key={`${c.source}:${c.node_id ?? 0}:${idx}`} className="flex flex-wrap items-center gap-[var(--weir-gap-7)] text-fine">
                    <ChipLabel tone="warn">{geoCoverageStatusLabel(c.status)}</ChipLabel>
                    <span className="font-medium text-[var(--weir-ink)]">
                      {geoCoverageSourceLabel(c.source)}
                      {c.node_id ? ` · ${nodeNameById.get(c.node_id) ?? `节点 #${c.node_id}`}` : ""}
                    </span>
                    {c.reason && <span className="text-[var(--weir-ink-2)]">{c.reason}</span>}
                  </div>
                ))}
              </div>
            </Notice>
          )}
          {!hasMapData && m.gates.length === 0 ? (
            <PageState
              kind="empty"
              title={hasFilter ? "筛选后没有匹配的地点" : admin ? "暂无客户端定位数据" : "暂无设备连接记录"}
              detail={hasFilter
                ? "试试放宽搜索、关闭「只看正在用」或切换用户/VPS 筛选。"
                : import.meta.env.DEV
                  ? "可在上方演示条切换「正常」或「规模 600」体验全球地图原型。"
                  : "客户端产生流量并完成定位后，将在这里实时呈现全球分布。"}
              action={hasFilter ? <Button variant="default" onClick={resetFilters}>重置筛选</Button> : undefined}
            />
          ) : view === "globe" ? (
            <Suspense
              fallback={
                <div className="geo-map-frame">
                  <div className="geo-map-stage geo-globe-loading">
                    <span>正在加载 3D 地球…</span>
                  </div>
                </div>
              }
            >
              <GlobeView
                map={m}
                store={store}
                places={filteredPlaces}
                unknownCount={unknownCount}
                selectedKey={selected}
                onSelect={(key) => set({ sel: key })}
                onOpenUnknown={() => setUnknownOpen(true)}
                focusKey={focusKey}
                onFocusChange={setFocusKey}
                rangeLabel={rangeLabel}
                userMode={!admin}
                isDemo={isDemo}
                softwareRenderer={webgl.software}
                liveTick={live.tick}
                onSwitchToMap={(reason) => {
                  if (reason) setWebglFallbackReason(reason);
                  set({ view: "map" });
                }}
              />
            </Suspense>
          ) : (
            <GeoMapCanvas
              map={m}
              store={store}
              places={filteredPlaces}
              unknownCount={unknownCount}
              selectedKey={selected}
              onSelect={(key) => set({ sel: key })}
              onOpenUnknown={() => setUnknownOpen(true)}
              focusKey={focusKey}
              onFocusChange={setFocusKey}
              rangeLabel={rangeLabel}
              userMode={!admin}
              liveTick={live.tick}
            />
          )}

          {/* 普通用户个人地图下方：每台设备的精致卡片网格（在哪、走哪条线、多快、今天用了多少） */}
          {!admin && filteredPlaces.length > 0 && (
            <section className="stack gap-[var(--weir-gap-9)]" aria-label="我的设备分布明细">
              <strong className="text-meta font-semibold text-[var(--weir-ink-2)]">
                我的设备（{filteredPlaces.length}）
              </strong>
              <div className="user-device-grid">
                {filteredPlaces.map((cp) => {
                  const g = gateById.get(cp.gate_id);
                  const x = exitById.get(cp.exit_id);
                  const h = healthOf(cp.errors, cp.low_goodput, cp.conns, 1);
                  const tone = h === "bad" ? "bad" : h === "warn" ? "warn" : h === "ok" ? "ok" : "unknown";
                  const placeSel = hasCoords(cp)
                    ? `place:city:${(cp.country || cp.country_name || "UNKNOWN").toUpperCase()}:${cp.city || cp.country_name}`
                    : "";
                  const active = Boolean(placeSel && (focusKey === placeSel || selected === placeSel));
                  const gRate = store.stale(cp.gate_id) ? null : store.smooth(store.nets.get(cp.gate_id));
                  const openDeviceCard = () => {
                    if (placeSel) {
                      setFocusKey(active ? null : placeSel);
                      set({ sel: placeSel });
                    } else {
                      setUnknownOpen(true);
                    }
                  };
                  return (
                    <Card
                      key={cp.id}
                      className="user-device-card"
                      role="button"
                      tabIndex={0}
                      aria-pressed={active || undefined}
                      data-active={active || undefined}
                      onClick={openDeviceCard}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" || e.key === " ") {
                          e.preventDefault();
                          openDeviceCard();
                        }
                      }}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="flex min-w-0 items-center gap-[var(--weir-gap-7)]">
                          <StatusLamp tone={tone} />
                          <strong className="truncate text-body font-semibold text-[var(--weir-ink)]">
                            {isNodeScopedPlace(cp) ? "未归属（按节点统计）" : cp.link}
                          </strong>
                        </span>
                        <span className="shrink-0 font-[family-name:var(--weir-mono)] text-fine tabular-nums text-[var(--weir-accent-text)]">
                          {cp.rate_split === "unsplit"
                            ? formatSplitRate({ rate: null, rate_split: "unsplit" }, formatByteRate, gRate)
                            : formatByteRate(cp.rate)}
                        </span>
                      </div>
                      <div className="flex flex-wrap items-center gap-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-2)]">
                        <span>{cp.city || cp.country_name || "位置未知"}</span>
                        <ArrowRight className="size-3 shrink-0 text-[var(--weir-ink-3)]" aria-hidden />
                        <span>{g?.name ?? `VPS #${cp.gate_id}`}</span>
                        <ArrowRight className="size-3 shrink-0 text-[var(--weir-ink-3)]" aria-hidden />
                        <span>{x?.label ?? "地区未知"}</span>
                      </div>
                      <div className="flex flex-wrap items-center gap-[var(--weir-gap-5)]">
                        <ChipLabel tone={cp.via === "edge" ? "info" : undefined}>
                          {cp.via === "edge" ? "优选路径" : "直连"}
                        </ChipLabel>
                        <ChipLabel className="font-[family-name:var(--weir-mono)]">
                          {cp.bytes === null ? `${rangeLabel}未知` : `${rangeLabel} ${bytes(cp.bytes)}`}
                        </ChipLabel>
                      </div>
                    </Card>
                  );
                })}
              </div>
            </section>
          )}
        </div>
      ) : noDataForGraph ? (
        <div className="stack gap-[var(--weir-gap-13)]">
          <PageState
            kind="empty"
            title={hasFilter ? "筛选后没有匹配的路径" : admin ? "还没有客户端在使用" : "你的链接里还没有节点"}
            detail={hasFilter
              ? "试试清空搜索、关闭「只看正在用」或切换用户/VPS 筛选。"
              : admin
                ? "给用户分配节点并接入订阅链接后，这里会按「客户端 → VPS · 节点 → 落地代理」实时呈现。"
                : "管理员给你分配节点后会出现在这里。"}
            action={hasFilter ? <Button variant="default" onClick={resetFilters}>重置筛选</Button> : undefined}
          />
          {!hasFilter && <RelationUnusedExits graph={graph} />}
        </div>
      ) : view === "graph" ? (
        <RelationGraph graph={graph} selectedKey={selected} onSelect={(key) => set({ sel: key })} />
      ) : (
        <RelationTable graph={graph} selectedKey={selected} onSelect={(key) => set({ sel: key })} />
      )}

      <GeoDataAlert
        geo={m.geo}
        admin={admin}
        isDemo={isDemo}
        refreshing={geoRefreshing}
        onRefresh={() => void refreshGeoIP()}
      />

      <p className="m-0 text-fine text-[var(--weir-ink-3)]">
        {admin
          ? "管理员可见国家/城市与 ASN（国内另附运营商与省份），不显示客户端 IP；普通用户只看到本人设备所在城市与地区。"
          : "仅显示你的设备所在城市与线路状态，不显示 IP 与运营商。"}
        {m.geo.ready ? " IP 定位数据来自 DB-IP（CC BY 4.0）。" : ""}
        {view === "globe" && " 底图来自 Natural Earth（公有领域）。"}
        {!isDemo && ` · ${linkMapStreamStatusText(range, resolveLinkMapStreamState(store))}`}
        {view === "map" && ` · 缩放至 ${CITY_ZOOM_THRESHOLD.toFixed(1)}× 自动展开城市聚合`}
      </p>

      {/* 原有 VPS / 节点 / 出口 / 客户端 详情弹窗 */}
      <RelationDetailDialog
        graph={graph}
        store={store}
        selectedKey={selected && !selected.startsWith("place:") ? selected : null}
        onClose={() => set({ sel: undefined })}
        onFilterGate={admin ? (gid) => set({ gate: String(gid) }) : undefined}
      />

      {/* 新增城市 / 国家 / 位置未知 详情弹窗 */}
      <GeoMapDetailDialog
        open={unknownOpen || Boolean(selectedPlaceCluster)}
        mode={unknownOpen ? "unknown" : "cluster"}
        cluster={unknownOpen ? null : selectedPlaceCluster}
        unknownPlaces={unknownPlaces}
        map={m}
        store={store}
        admin={admin}
        rangeLabel={rangeLabel}
        coverage={geoCoverage}
        onClose={() => {
          setUnknownOpen(false);
          if (selected?.startsWith("place:")) set({ sel: undefined });
        }}
        onFocus={isGeoView ? (key) => setFocusKey(key) : undefined}
      />
    </div>
  );
}

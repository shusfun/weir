// 全球客户端地图画布（Canvas + 极少 DOM 叠层控件，打包内置 world-atlas，不请求外网瓦片）。
// 实时帧只更新亮度、线宽和粒子相位，不重算投影/聚合/Path2D；位置索引使用 SpatialGrid O(1) 命中。
// 动效严格跟随三档：full 在有真实流量（rate > 0）时驱动粒子流动；balanced 静止弧线无 rAF 循环；lite/减少动态效果完全静态无光晕。
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Button, useMotionTier } from "@weir/ui";
import { Focus, Maximize2, Minus, Plus, ScatterChart, X } from "lucide-react";
import type { LinkMap, LiveStore, MapClientPlace } from "../lib/linkmap";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { useIsDark } from "../theme";
import {
  MAP_MAX_ZOOM,
  MAP_MIN_ZOOM,
  countUnknownInfraPlaces,
  formatUnknownInfraLabel,
  hasCoords,
  optimalCenterLon,
  type ClientCluster,
  type LabelBox,
  type MapHealth,
  type MapMarkerInput,
  type Pt,
  type SpreadMarker,
  type ViewTransform,
} from "../lib/geo-map-model";
import { aggregationLevelOf, clientDotRadius } from "../lib/geo-map-cluster";
import {
  SpatialGrid,
  computeArcControl,
  cullOverlappingLabels,
  distanceToQuad,
  pointOnQuad,
  spreadCoincidentPoints,
} from "../lib/geo-map-layout";
import {
  buildGeoMapScene,
  buildGeoTooltipText,
  extractSceneLongitudes,
  isFocusedMember,
  resolveArcLiveState,
  resolveFocusLabel,
  type GeoSceneArc,
} from "./geo-map-scene";
import { buildGeoWorld, rateIntensity, readGeoThemeColors, type GeoThemeColors } from "./geo-world";

export interface GeoMapFocusTarget {
  key: string; // place:... / g:... / x:...
  label: string;
}

function healthColor(h: MapHealth, c: GeoThemeColors): string {
  if (h === "bad") return c.bad;
  if (h === "warn") return c.warn;
  if (h === "ok") return c.ok;
  return c.ink3;
}

function clampView(v: ViewTransform, w: number, h: number): ViewTransform {
  const k = Math.min(MAP_MAX_ZOOM, Math.max(MAP_MIN_ZOOM, v.k));
  const maxTx = Math.max(0, w * k - w);
  const maxTy = Math.max(0, h * k - h);
  return {
    k,
    x: Math.min(0, Math.max(-maxTx, v.x)),
    y: Math.min(0, Math.max(-maxTy, v.y)),
  };
}

export function GeoMapCanvas({
  map,
  store,
  places,
  unknownCount,
  selectedKey,
  onSelect,
  onOpenUnknown,
  focusKey,
  onFocusChange,
  rangeLabel,
  userMode = false,
  className,
  liveTick = 0,
}: {
  map: LinkMap;
  store: LiveStore;
  places: readonly MapClientPlace[];
  unknownCount: number;
  selectedKey: string | null;
  onSelect: (selKey: string) => void;
  onOpenUnknown: () => void;
  focusKey: string | null;
  onFocusChange: (next: string | null) => void;
  rangeLabel: string;
  userMode?: boolean;
  className?: string;
  liveTick?: number;
}) {
  const wrapRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const tipRef = useRef<HTMLDivElement>(null);
  const tier = useMotionTier();
  const dark = useIsDark();
  const { masked } = usePrivacy();

  const [size, setSize] = useState({ w: 0, h: 0 });
  const [zoomK, setZoomK] = useState(1);
  const [forceSpread, setForceSpread] = useState(false);
  const [perf, setPerf] = useState<{ layoutMs: number; fps: number | null }>({ layoutMs: 0, fps: null });

  const viewRef = useRef<ViewTransform>({ k: 1, x: 0, y: 0 });
  const hoverRef = useRef<string | null>(null);
  const lastFrameMsRef = useRef<number[]>([]);
  const lastDrawTsRef = useRef<number>(0);
  const redrawRef = useRef<() => void>(() => {});
  const onScreenRef = useRef(true);

  const colors = useMemo(() => readGeoThemeColors(), [dark]);
  const level = aggregationLevelOf(zoomK);

  // 尺寸监听（不触发无意义的每帧 React 状态更新）
  useEffect(() => {
    const el = wrapRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      const w = Math.floor(el.clientWidth);
      const h = Math.floor(el.clientHeight);
      if (w >= 40 && h >= 40) {
        setSize((cur) => (cur.w === w && cur.h === h ? cur : { w, h }));
      }
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // 计算最优中心经度（只在地图版本或点集结构变化时重算）
  const centerLon = useMemo(() => {
    const lons = extractSceneLongitudes(map, places);
    return optimalCenterLon(lons, userMode ? 120 : 105);
  }, [map, places, userMode]);

  // 世界轮廓 Path2D 只在尺寸或中心经度改变时建一次
  const world = useMemo(() => {
    if (size.w < 40 || size.h < 40) return null;
    return buildGeoWorld(size.w, size.h, centerLon, 13);
  }, [size.w, size.h, centerLon]);

  // 聚合与拓扑布局（复用 geo-map-scene 纯模块，测量首帧布局耗时）
  const layout = useMemo(() => {
    const t0 = performance.now();
    if (!world) {
      return {
        clusters: [] as ClientCluster[],
        unknown: [] as MapClientPlace[],
        clusterByKey: new Map<string, ClientCluster>(),
        gateById: new Map(),
        exitById: new Map(),
        gatePts: new Map<number, Pt>(),
        exitPts: new Map<string, Pt>(),
        coordsByKey: new Map(),
        markers: [] as MapMarkerInput[],
        arcs: [] as GeoSceneArc[],
        layoutMs: 0,
      };
    }

    const scene = buildGeoMapScene({
      gates: map.gates,
      exits: map.exits,
      places,
      level,
      project: world.project,
    });
    const layoutMs = Math.round((performance.now() - t0) * 100) / 100;
    return {
      ...scene,
      layoutMs,
    };
  }, [world, places, map.gates, map.exits, level]);

  useEffect(() => {
    setPerf((cur) => (cur.layoutMs === layout.layoutMs ? cur : { ...cur, layoutMs: layout.layoutMs }));
  }, [layout.layoutMs]);

  const gateById = useMemo(() => new Map(map.gates.map((g) => [g.id, g])), [map.gates]);
  const exitById = useMemo(() => new Map(map.exits.map((x) => [x.id, x])), [map.exits]);
  const unknownInfra = useMemo(() => countUnknownInfraPlaces(map.gates, map.exits), [map.gates, map.exits]);
  const unknownInfraLabel = formatUnknownInfraLabel(unknownInfra, userMode);

  const focusLabel = useMemo(
    () => resolveFocusLabel(focusKey, layout.clusterByKey, gateById, exitById),
    [focusKey, layout.clusterByKey, gateById, exitById],
  );

  const liveRef = useRef({
    layout,
    colors,
    tier,
    masked,
    selectedKey,
    focusKey,
    forceSpread,
    gateById,
    exitById,
    store,
    userMode,
    rangeLabel,
    onSelect,
    onFocusChange,
  });
  liveRef.current = {
    layout,
    colors,
    tier,
    masked,
    selectedKey,
    focusKey,
    forceSpread,
    gateById,
    exitById,
    store,
    userMode,
    rangeLabel,
    onSelect,
    onFocusChange,
  };

  // 当前屏幕上展开后的标记与空间索引（hitTest 用）
  const spreadRef = useRef<SpreadMarker[]>([]);
  const gridRef = useRef<SpatialGrid<SpreadMarker>>(new SpatialGrid([]));
  const markerByIdRef = useRef<Map<string, SpreadMarker>>(new Map());

  const buildTooltip = useCallback((id: string): string => {
    const lv = liveRef.current;
    return buildGeoTooltipText(id, {
      clusterByKey: lv.layout.clusterByKey,
      gateById: lv.gateById,
      exitById: lv.exitById,
      store: lv.store,
      userMode: lv.userMode,
      rangeLabel: lv.rangeLabel,
    });
  }, []);

  // 主绘制函数（实时帧仅读最新速率与粒子相位，不重算投影/聚合）
  useEffect(() => {
    const cv = canvasRef.current;
    if (!cv || !world) return;
    const dpr = Math.min(window.devicePixelRatio || 1, tier === "full" ? 1.5 : 1.25);
    cv.width = Math.round(size.w * dpr);
    cv.height = Math.round(size.h * dpr);
    const ctx = cv.getContext("2d");
    if (!ctx) return;

    let raf = 0;
    let alive = true;

    const paint = (now: number) => {
      raf = 0;
      if (!alive) return;
      const lv = liveRef.current;
      const c = lv.colors;
      const v = viewRef.current;
      const isFull = lv.tier === "full";
      const isLite = lv.tier === "lite";
      const wall = Date.now();

      // 采样 FPS（只记录最近 30 帧）
      if (lastDrawTsRef.current > 0) {
        const dt = now - lastDrawTsRef.current;
        if (dt > 0 && dt < 250) {
          const arr = lastFrameMsRef.current;
          arr.push(dt);
          if (arr.length > 30) arr.shift();
        }
      }
      lastDrawTsRef.current = now;

      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, size.w, size.h);

      // 1. 地图底图（使用 world 预构建 Path2D，平移缩放直接走矩阵变换）
      ctx.save();
      ctx.setTransform(dpr * v.k, 0, 0, dpr * v.k, dpr * v.x, dpr * v.y);

      ctx.fillStyle = c.dark ? "rgba(17, 18, 22, 0.58)" : "rgba(227, 227, 223, 0.65)";
      ctx.fill(world.sphere);

      ctx.strokeStyle = c.dark ? "rgba(255, 255, 255, 0.055)" : "rgba(27, 28, 31, 0.06)";
      ctx.lineWidth = 0.6 / v.k;
      ctx.stroke(world.graticule);

      ctx.fillStyle = c.dark ? "#1b1e26" : "#f9f9f7";
      ctx.fill(world.land);

      ctx.strokeStyle = c.dark ? "rgba(255, 255, 255, 0.11)" : "rgba(27, 28, 31, 0.14)";
      ctx.lineWidth = 0.7 / v.k;
      ctx.stroke(world.border);

      ctx.strokeStyle = c.dark ? "rgba(255, 255, 255, 0.13)" : "rgba(27, 28, 31, 0.16)";
      ctx.lineWidth = 0.85 / v.k;
      ctx.stroke(world.sphere);
      ctx.restore();

      // 2. 重合点扇形展开与空间网格索引
      const spread = spreadCoincidentPoints(lv.layout.markers, v, {
        thresholdPx: 18,
        ringStepPx: 25,
        force: lv.forceSpread,
      });
      spreadRef.current = spread;
      const mMap = new Map<string, SpreadMarker>();
      for (const m of spread) mMap.set(m.id, m);
      markerByIdRef.current = mMap;
      gridRef.current = new SpatialGrid(spread, 44);

      const fKey = lv.focusKey;
      const hKey = hoverRef.current;
      const sKey = lv.selectedKey;
      const activeKey = fKey ?? hKey ?? sKey;

      // 3. 弧线层（客户端 → VPS → 出口，同端点自动错开）
      let hasActiveParticles = false;
      const arcLimit = lv.layout.arcs.length;
      for (let i = 0; i < arcLimit; i++) {
        const a = lv.layout.arcs[i];
        const mFrom = mMap.get(a.fromKey);
        const mTo = mMap.get(a.toKey);
        if (!mFrom || !mTo) continue;

        const p0 = mFrom.screen;
        const p2 = mTo.screen;
        const ctrl = computeArcControl(p0, p2, a.bundleIndex, a.bundleCount, 20);

        // 动态读取最新速率（仅实时模式）
        const { rate: liveRate, stale } = resolveArcLiveState(a, lv.store, wall);

        const strength = rateIntensity(liveRate);
        const isLit = !fKey || a.fromKey === fKey || a.toKey === fKey || a.fromKey === hKey || a.toKey === hKey;
        const dim = Boolean(fKey && !isLit);

        const baseColor = a.health === "bad"
          ? c.bad
          : a.health === "warn"
            ? c.warn
            : a.kind === "relay"
              ? c.accentText
              : a.kind === "gate-exit"
                ? c.ok
                : a.via === "edge"
                  ? c.accentText
                  : c.accent;

        ctx.save();
        ctx.globalAlpha = dim
          ? 0.06
          : isLit && (fKey || hKey)
            ? 0.92
            : a.unsplit || liveRate === null
              ? 0.3
              : arcLimit > 80
                ? Math.min(0.56, 0.16 + strength * 0.38)
                : Math.min(0.84, 0.28 + strength * 0.52);

        ctx.beginPath();
        ctx.moveTo(p0.x, p0.y);
        ctx.quadraticCurveTo(ctrl.x, ctrl.y, p2.x, p2.y);

        if (a.via === "edge" || a.kind === "relay") {
          ctx.setLineDash([4, 4]);
        } else if (a.unsplit || stale || liveRate === null) {
          ctx.setLineDash([3, 5]);
        } else {
          ctx.setLineDash([]);
        }

        const width = isLit && (fKey || hKey)
          ? 1.8 + strength * 2.2
          : Math.max(0.9, 0.85 + strength * 2.1 + Math.min(1.2, Math.log10(a.clientCount + 1) * 0.6));
        ctx.strokeStyle = stale ? c.ink3 : baseColor;
        ctx.lineWidth = width;
        ctx.lineCap = "round";

        if (!isLite && strength > 0.15 && !dim && arcLimit < 220) {
          ctx.shadowColor = baseColor;
          ctx.shadowBlur = isFull ? 6 + strength * 8 : 3;
        }
        ctx.stroke();
        ctx.setLineDash([]);
        ctx.shadowBlur = 0;

        // 数据驱动粒子：严格只在极致档 (full) 且存在真实流量 (liveRate > 0) 时流动
        if (isFull && !stale && (liveRate ?? 0) > 0 && !dim) {
          hasActiveParticles = true;
          const speed = 0.14 + strength * 0.34;
          const dotCount = arcLimit > 120 ? 1 : strength > 0.55 ? 2 : 1;
          ctx.fillStyle = baseColor;
          ctx.globalAlpha = Math.min(1, 0.65 + strength * 0.35);
          for (let k = 0; k < dotCount; k++) {
            const phase = ((now / 1000) * speed + (i * 0.17 + k / dotCount)) % 1;
            const pt = pointOnQuad(p0, ctrl, p2, phase);
            ctx.beginPath();
            ctx.arc(pt.x, pt.y, 1.5 + strength * 1.4, 0, Math.PI * 2);
            ctx.fill();
          }
        }
        ctx.restore();
      }

      // 4. 重合点展开的细引导线
      ctx.save();
      ctx.strokeStyle = c.line;
      ctx.lineWidth = 1;
      for (const m of spread) {
        if (!m.stemFrom) continue;
        ctx.globalAlpha = fKey && m.id !== fKey ? 0.15 : 0.65;
        ctx.beginPath();
        ctx.moveTo(m.stemFrom.x, m.stemFrom.y);
        ctx.lineTo(m.screen.x, m.screen.y);
        ctx.stroke();
      }
      ctx.restore();

      // 5. 标记点层（客户端聚合点、VPS 方框节点、出口菱形节点）
      const labelCandidates: LabelBox[] = [];
      ctx.textBaseline = "middle";

      for (const m of spread) {
        const memberLit = isFocusedMember(fKey, m.id, lv.layout.clusterByKey, lv.layout.arcs);
        const dim = Boolean(fKey && !memberLit);
        const isHot = m.id === hKey || m.id === sKey || m.id === fKey;

        ctx.save();
        ctx.globalAlpha = dim ? 0.18 : 1;

        if (m.kind === "client") {
          const cl = lv.layout.clusterByKey.get(m.id);
          if (!cl) {
            ctx.restore();
            continue;
          }
          const r = clientDotRadius(cl.clientCount, isHot);
          const col = healthColor(cl.health, c);
          const str = rateIntensity(cl.rate ?? (cl.hasExactRate ? cl.exactRateSum : null));

          // 速率外光晕（省电档关闭模糊，仅保留半透明平环）
          if (cl.health !== "unknown" && str > 0.05 && !dim) {
            ctx.fillStyle = col;
            ctx.globalAlpha = 0.12 + str * 0.2;
            ctx.beginPath();
            ctx.arc(m.screen.x, m.screen.y, r + 4 + str * 5, 0, Math.PI * 2);
            ctx.fill();
            ctx.globalAlpha = 1;
          }

          if (cl.health === "unknown") {
            ctx.fillStyle = c.well;
            ctx.strokeStyle = c.ink3;
            ctx.lineWidth = 1.5;
            ctx.setLineDash([2.5, 2.5]);
            ctx.beginPath();
            ctx.arc(m.screen.x, m.screen.y, r, 0, Math.PI * 2);
            ctx.fill();
            ctx.stroke();
            ctx.setLineDash([]);
          } else {
            ctx.fillStyle = col;
            ctx.strokeStyle = c.panel;
            ctx.lineWidth = 1.5;
            ctx.beginPath();
            ctx.arc(m.screen.x, m.screen.y, r, 0, Math.PI * 2);
            ctx.fill();
            ctx.stroke();
          }

          if (cl.clientCount > 1 && r >= 8.5) {
            ctx.font = `600 10px ${c.mono}`;
            ctx.fillStyle = c.dark ? "#08090b" : "#ffffff";
            ctx.textAlign = "center";
            ctx.fillText(String(cl.clientCount), m.screen.x, m.screen.y + 0.5);
          }

          if (isHot) {
            ctx.strokeStyle = c.ink;
            ctx.lineWidth = 1.5;
            ctx.beginPath();
            ctx.arc(m.screen.x, m.screen.y, r + 4, 0, Math.PI * 2);
            ctx.stroke();
          }

          const rawText = lv.masked ? maskSensitiveText(cl.label, true) : cl.label;
          const lblText = cl.clientCount > 1 ? `${rawText} (${cl.clientCount})` : rawText;
          if (isHot || cl.clientCount >= 12 || spread.length <= 28 || v.k >= 2.2) {
            ctx.font = `500 11px ${c.font}`;
            const tw = ctx.measureText(lblText).width;
            labelCandidates.push({
              id: m.id,
              text: lblText,
              x: m.screen.x - tw / 2,
              y: m.screen.y + r + 10,
              w: tw,
              h: 14,
              priority: isHot ? 1000 : cl.health === "bad" ? 180 : 40 + cl.clientCount,
            });
          }
        } else if (m.kind === "gate") {
          const g = lv.gateById.get(Number(m.id.slice(2)));
          if (!g) {
            ctx.restore();
            continue;
          }
          const stale = lv.store.stale(g.id, wall);
          const col = stale ? c.warn : g.online ? c.ok : c.off;
          const half = isHot ? 8.5 : 7;

          if (!isLite && !dim) {
            ctx.fillStyle = col;
            ctx.globalAlpha = 0.2;
            ctx.beginPath();
            ctx.arc(m.screen.x, m.screen.y, half + 7, 0, Math.PI * 2);
            ctx.fill();
            ctx.globalAlpha = 1;
          }

          ctx.fillStyle = c.panel;
          ctx.strokeStyle = col;
          ctx.lineWidth = isHot ? 2.5 : 2;
          ctx.beginPath();
          ctx.roundRect(m.screen.x - half, m.screen.y - half, half * 2, half * 2, 4);
          ctx.fill();
          ctx.stroke();

          ctx.fillStyle = col;
          ctx.beginPath();
          ctx.arc(m.screen.x, m.screen.y, 2.5, 0, Math.PI * 2);
          ctx.fill();

          const lblText = lv.masked ? maskSensitiveText(g.name, true) : g.name;
          ctx.font = `600 11px ${c.font}`;
          const tw = ctx.measureText(lblText).width;
          labelCandidates.push({
            id: m.id,
            text: lblText,
            x: m.screen.x - tw / 2,
            y: m.screen.y - half - 11,
            w: tw,
            h: 14,
            priority: isHot ? 1050 : 220,
          });
        } else if (m.kind === "exit") {
          const x = lv.exitById.get(m.id.slice(2));
          if (!x) {
            ctx.restore();
            continue;
          }
          const failed = (x.bindings ?? []).some((b) => b.status === "failed") || x.probe?.ok === false;
          const col = failed ? c.bad : c.accentText;
          const r = isHot ? 7.5 : 5.8;

          ctx.fillStyle = col;
          ctx.strokeStyle = c.panel;
          ctx.lineWidth = 1.4;
          ctx.beginPath();
          ctx.moveTo(m.screen.x, m.screen.y - r);
          ctx.lineTo(m.screen.x + r, m.screen.y);
          ctx.lineTo(m.screen.x, m.screen.y + r);
          ctx.lineTo(m.screen.x - r, m.screen.y);
          ctx.closePath();
          ctx.fill();
          ctx.stroke();

          if (isHot || v.k >= 2) {
            const lblText = lv.masked ? maskSensitiveText(x.label, true) : x.label;
            ctx.font = `500 11px ${c.font}`;
            const tw = ctx.measureText(lblText).width;
            labelCandidates.push({
              id: m.id,
              text: lblText,
              x: m.screen.x - tw / 2,
              y: m.screen.y + r + 10,
              w: tw,
              h: 14,
              priority: isHot ? 990 : 90,
            });
          }
        }
        ctx.restore();
      }

      // 6. 标签防重叠绘制
      const keptLabels = cullOverlappingLabels(labelCandidates, 9);
      ctx.font = `500 11px ${c.font}`;
      ctx.textAlign = "left";
      for (const lb of keptLabels) {
        const isGate = lb.id.startsWith("g:");
        const memberLit = isFocusedMember(fKey, lb.id, lv.layout.clusterByKey, lv.layout.arcs);
        ctx.save();
        ctx.globalAlpha = fKey && !memberLit ? 0.2 : 1;
        ctx.font = `${isGate ? 600 : 500} 11px ${c.font}`;
        ctx.lineWidth = 3;
        ctx.strokeStyle = c.dark ? "rgba(17, 18, 22, 0.9)" : "rgba(249, 249, 247, 0.92)";
        ctx.strokeText(lb.text, lb.x, lb.y);
        ctx.fillStyle = isGate ? c.ink : c.ink2;
        ctx.fillText(lb.text, lb.x, lb.y);
        ctx.restore();
      }

      // 仅极致档 + 有真实活跃流量时继续下一帧 rAF
      if (isFull && hasActiveParticles && onScreenRef.current && !document.hidden) {
        raf = requestAnimationFrame(paint);
      }
    };

    const schedule = () => {
      if (raf || !alive || !onScreenRef.current || document.hidden) return;
      raf = requestAnimationFrame(paint);
    };
    redrawRef.current = schedule;

    const io = new IntersectionObserver(([entry]) => {
      onScreenRef.current = entry?.isIntersecting ?? true;
      if (onScreenRef.current) schedule();
      else {
        cancelAnimationFrame(raf);
        raf = 0;
      }
    });
    io.observe(cv);

    const onVis = () => {
      if (document.hidden) {
        cancelAnimationFrame(raf);
        raf = 0;
      } else {
        schedule();
      }
    };
    document.addEventListener("visibilitychange", onVis);

    const mo = new MutationObserver(() => {
      liveRef.current = { ...liveRef.current, colors: readGeoThemeColors() };
      schedule();
    });
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-motion"] });

    schedule();
    return () => {
      alive = false;
      cancelAnimationFrame(raf);
      raf = 0;
      io.disconnect();
      mo.disconnect();
      document.removeEventListener("visibilitychange", onVis);
      redrawRef.current = () => {};
    };
  }, [world, size.w, size.h, tier]);

  // 数据 / 主题 / 聚焦 / 实时采样更新时触发一次重绘
  useEffect(() => {
    redrawRef.current();
  }, [layout, colors, selectedKey, focusKey, forceSpread, masked, liveTick]);

  // 定期在 DEV 刷新 FPS 读数
  useEffect(() => {
    if (!import.meta.env.DEV) return;
    const id = window.setInterval(() => {
      const arr = lastFrameMsRef.current;
      if (arr.length >= 4) {
        const avg = arr.reduce((a, b) => a + b, 0) / arr.length;
        const fps = Math.min(120, Math.round(1000 / Math.max(1, avg)));
        setPerf((cur) => (cur.fps === fps ? cur : { ...cur, fps }));
      }
    }, 1000);
    return () => window.clearInterval(id);
  }, []);

  const zoomAt = useCallback((factor: number, cx: number, cy: number) => {
    const v = viewRef.current;
    const nextK = Math.min(MAP_MAX_ZOOM, Math.max(MAP_MIN_ZOOM, v.k * factor));
    const next = clampView({ k: nextK, x: cx - ((cx - v.x) * nextK) / v.k, y: cy - ((cy - v.y) * nextK) / v.k }, size.w, size.h);
    viewRef.current = next;
    // 仅在跨聚合阈值或显示值变化明显时更新 React 缩放状态
    if (aggregationLevelOf(next.k) !== aggregationLevelOf(zoomK) || Math.abs(next.k - zoomK) >= 0.08) {
      setZoomK(next.k);
    }
    redrawRef.current();
  }, [size.w, size.h, zoomK]);

  // 滚轮缩放
  useEffect(() => {
    const cv = canvasRef.current;
    if (!cv) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const r = cv.getBoundingClientRect();
      zoomAt(Math.exp(-e.deltaY * 0.0014), e.clientX - r.left, e.clientY - r.top);
    };
    cv.addEventListener("wheel", onWheel, { passive: false });
    return () => cv.removeEventListener("wheel", onWheel);
  }, [zoomAt]);

  // 键盘快捷键：F 聚焦当前对象，Esc 退出聚焦
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.isContentEditable)) return;
      if (e.key === "Escape" && focusKey) {
        onFocusChange(null);
      } else if ((e.key === "f" || e.key === "F") && !e.ctrlKey && !e.metaKey && !e.altKey) {
        const candidate = hoverRef.current ?? selectedKey;
        if (candidate) {
          onFocusChange(candidate === focusKey ? null : candidate);
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [focusKey, selectedKey, onFocusChange]);

  const pointers = useRef(new Map<number, Pt>());
  const dragRef = useRef<{ x: number; y: number; vx: number; vy: number; moved: boolean; pinch?: number } | null>(null);

  const localPt = (e: React.PointerEvent): Pt => {
    const r = canvasRef.current!.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };

  const hitTestAt = (p: Pt): string | null => {
    const hitMarker = gridRef.current.findNearest(p.x, p.y, 7);
    if (hitMarker) return hitMarker.id;
    // 次选：检测弧线（仅中小规模时启用，保证 600 场景悬停顺滑）
    const arcs = liveRef.current.layout.arcs;
    if (arcs.length <= 240) {
      let bestId: string | null = null;
      let bestD = 7;
      for (const a of arcs) {
        const mf = markerByIdRef.current.get(a.fromKey);
        const mt = markerByIdRef.current.get(a.toKey);
        if (!mf || !mt) continue;
        const ctrl = computeArcControl(mf.screen, mt.screen, a.bundleIndex, a.bundleCount, 20);
        const d = distanceToQuad(mf.screen, ctrl, mt.screen, p, 14);
        if (d < bestD) {
          bestD = d;
          bestId = a.kind === "client-gate" ? a.fromKey : a.exitId ? `x:${a.exitId}` : a.toKey;
        }
      }
      return bestId;
    }
    return null;
  };

  const onPointerDown = (e: React.PointerEvent) => {
    canvasRef.current?.setPointerCapture(e.pointerId);
    const p = localPt(e);
    pointers.current.set(e.pointerId, p);
    const pts = [...pointers.current.values()];
    dragRef.current = {
      x: p.x,
      y: p.y,
      vx: viewRef.current.x,
      vy: viewRef.current.y,
      moved: false,
      pinch: pts.length === 2 ? Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y) : undefined,
    };
  };

  const onPointerMove = (e: React.PointerEvent) => {
    const p = localPt(e);
    const d = dragRef.current;
    if (pointers.current.has(e.pointerId)) pointers.current.set(e.pointerId, p);
    if (d && pointers.current.size === 2 && d.pinch) {
      const pts = [...pointers.current.values()];
      const dist = Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y);
      zoomAt(dist / d.pinch, (pts[0].x + pts[1].x) / 2, (pts[0].y + pts[1].y) / 2);
      d.pinch = dist;
      d.moved = true;
      return;
    }
    if (d && pointers.current.size === 1) {
      if (Math.hypot(p.x - d.x, p.y - d.y) > 4) d.moved = true;
      if (d.moved) {
        viewRef.current = clampView({ k: viewRef.current.k, x: d.vx + p.x - d.x, y: d.vy + p.y - d.y }, size.w, size.h);
        redrawRef.current();
      }
    }
    const id = !d?.moved ? hitTestAt(p) : null;
    if (hoverRef.current !== id) {
      hoverRef.current = id;
      redrawRef.current();
    }
    const tip = tipRef.current;
    if (tip) {
      tip.hidden = !id;
      if (id) {
        tip.textContent = maskSensitiveText(buildTooltip(id), masked);
        const tx = Math.min(Math.max(8, p.x + 14), Math.max(8, size.w - 252));
        const ty = Math.min(Math.max(8, p.y + 14), Math.max(8, size.h - 110));
        tip.style.transform = `translate(${tx}px, ${ty}px)`;
      }
    }
    if (canvasRef.current) {
      canvasRef.current.style.cursor = id ? "pointer" : d?.moved ? "grabbing" : "grab";
    }
  };

  const onPointerUp = (e: React.PointerEvent) => {
    const d = dragRef.current;
    pointers.current.delete(e.pointerId);
    if (pointers.current.size > 0) return;
    dragRef.current = null;
    if (!d || d.moved) return;
    const id = hitTestAt(localPt(e));
    if (id) onSelect(id);
  };

  const resetView = () => {
    viewRef.current = { k: 1, x: 0, y: 0 };
    setZoomK(1);
    setForceSpread(false);
    redrawRef.current();
  };

  const focusSelected = () => {
    const target = hoverRef.current ?? selectedKey ?? layout.clusters[0]?.selKey;
    if (target) onFocusChange(target === focusKey ? null : target);
  };

  return (
    <div
      className={className ? `geo-map-frame ${className}` : "geo-map-frame"}
      data-layout-ms={perf.layoutMs}
      data-fps={perf.fps ?? ""}
      data-level={level}
      data-clients={places.length}
      data-clusters={layout.clusters.length}
    >
      <div ref={wrapRef} className="geo-map-stage">
        <canvas
          ref={canvasRef}
          tabIndex={0}
          role="img"
          aria-label={`全球客户端地图：${places.length} 个客户端分布于 ${layout.clusters.length} 个${level === "country" ? "国家" : "城市"}，${map.gates.length} 台 VPS${unknownInfra.gates > 0 ? `（其中 ${unknownInfra.gates} 台位置未知）` : ""}`}
          className="geo-map-canvas"
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerCancel={onPointerUp}
          onPointerLeave={() => {
            hoverRef.current = null;
            if (tipRef.current) tipRef.current.hidden = true;
            redrawRef.current();
          }}
        />

        {/* 左上角：聚合层级 + 位置未知独立入口（不落默认坐标） */}
        <div className="geo-map-top-left">
          <span className="geo-map-badge">
            {level === "country" ? "国家视图" : "城市视图"} · {layout.clusters.length} 处 · {zoomK.toFixed(1)}×
          </span>
          {unknownCount > 0 && (
            <Button size="xs" variant="outline" onClick={onOpenUnknown}>
              位置未知 {unknownCount} 个
            </Button>
          )}
          {unknownInfraLabel && (
            <span className="geo-map-badge" role="status" title="缺少有效经纬度的对象不上图">
              {unknownInfraLabel}
            </span>
          )}
        </div>

        {/* 顶部居中聚焦胶囊（参考 NetBird Control Center） */}
        {focusKey && focusLabel && (
          <div className="geo-focus-pill" role="status" aria-live="polite">
            <Focus className="size-3.5 shrink-0 text-[var(--weir-accent-text)]" aria-hidden />
            <span className="geo-focus-pill-label">正在聚焦：{focusLabel}</span>
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label="退出聚焦"
              className="h-6 w-6"
              onClick={() => onFocusChange(null)}
            >
              <X className="size-3.5" />
            </Button>
          </div>
        )}

        {/* 右上角缩放与操作工具 */}
        <div className="geo-map-controls" aria-label="地图控制">
          <Button size="icon-sm" variant="ghost" aria-label="放大地图" onClick={() => zoomAt(1.5, size.w / 2, size.h / 2)}>
            <Plus />
          </Button>
          <Button size="icon-sm" variant="ghost" aria-label="缩小地图" onClick={() => zoomAt(1 / 1.5, size.w / 2, size.h / 2)}>
            <Minus />
          </Button>
          <Button
            size="icon-sm"
            variant={forceSpread ? "secondary" : "ghost"}
            aria-label="展开重合点"
            aria-pressed={forceSpread}
            title="扇形展开重合点"
            onClick={() => setForceSpread((v) => !v)}
          >
            <ScatterChart />
          </Button>
          <Button
            size="icon-sm"
            variant={focusKey ? "secondary" : "ghost"}
            aria-label="聚焦当前对象"
            aria-pressed={Boolean(focusKey)}
            title="聚焦模式（快捷键 F）"
            onClick={focusSelected}
          >
            <Focus />
          </Button>
          <Button size="icon-sm" variant="ghost" aria-label="回到全球视野" onClick={resetView}>
            <Maximize2 />
          </Button>
        </div>

        <div ref={tipRef} hidden className="geo-map-tip" />
      </div>

      {/* 底部图例与性能角标 */}
      <div className="geo-map-foot">
        <div className="geo-map-legend" aria-label="地图图例">
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="ok" />健康</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="warn" />轻微波动</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="bad" />失败率高</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="unknown" />未知</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="gate" />入口 VPS</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="exit" />出口</span>
          <span className="geo-legend-dot"><span className="geo-legend-line" />直连</span>
          <span className="geo-legend-dot"><span className="geo-legend-line" data-dash="true" />CF / 中转 / 未知</span>
        </div>
        <div className="flex flex-wrap items-center gap-[var(--weir-gap-13)]">
          <span>Equal Earth 投影 · 无外网瓦片 · 按 F 聚焦</span>
          {import.meta.env.DEV && (
            <span className="geo-map-perf">
              布局 {layout.layoutMs}ms{perf.fps !== null ? ` · ${perf.fps} fps` : ""} · {places.length} 客户端
            </span>
          )}
        </div>
      </div>
    </div>
  );
}

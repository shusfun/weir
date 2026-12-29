// 3D 地球视图 React 壳组件（仅经 React.lazy 异步加载，确保 three 不进入主包）。
// 负责：挂载纯 TS GlobeEngine、双层场景（国家束 / 城市展开）、公开数据图层按需拉取与 ETag 缓存、
// IntersectionObserver（320px / 离开 700ms 停帧）、visibilitychange 停 rAF、
// webglcontextlost/restored 恢复与降级、DOM 标签、Tooltip、紧凑控制列与聚焦胶囊。
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Button, Notice, Slider, useMotionTier } from "@weir/ui";
import { Focus, Maximize2, Minus, Plus, RotateCcw, X } from "lucide-react";
import { clause } from "../../api";
import type { LinkMap, LiveStore, MapClientPlace } from "../../lib/linkmap";
import { usePauseGlobeBackground } from "../../lib/globe-bg";
import { maskSensitiveText, usePrivacy } from "../../lib/privacy";
import { useIsDark } from "../../theme";
import { countUnknownInfraPlaces, formatUnknownInfraLabel, optimalCenterLon } from "../../lib/geo-map-model";
import {
  buildGeoMapScene,
  buildGeoTooltipText,
  extractSceneLongitudes,
  resolveFocusLabel,
} from "../geo-map-scene";
import { readGeoThemeColors } from "../geo-world";
import { GlobeEngine, type GlobeLabelItem, type GlobePublicLayersInput } from "./engine";
import { GlobeLayerPanel } from "./layer-panel";
import {
  VECTOR_ATTRIBUTION,
  type AtlasData,
  type GeoGlobeLayerId,
  type OONIData,
  type PublicLayerItem,
  type RadarData,
  type TorData,
} from "./layers";
import { getGlobeRenderProfile } from "./tier";
import { usePublicLayerData, usePublicLayersList } from "./use-public-layers";

export interface GlobeViewProps {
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
  isDemo?: boolean;
  softwareRenderer?: boolean;
  liveTick?: number;
  onSwitchToMap?: (reason?: string) => void;
  className?: string;
}

const TIER_LABELS = {
  full: "极致",
  balanced: "均衡",
  lite: "省电",
} as const;

export default function GlobeView({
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
  isDemo = false,
  softwareRenderer = false,
  liveTick = 0,
  onSwitchToMap,
  className,
}: GlobeViewProps) {
  const wrapRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const tipRef = useRef<HTMLDivElement>(null);
  const engineRef = useRef<GlobeEngine | null>(null);
  const leaveTimerRef = useRef<number | null>(null);

  const tier = useMotionTier();
  const dark = useIsDark();
  const { masked } = usePrivacy();

  // 挂载 3D 地球时暂停工作区背景 2D 地球，避免双上下文重叠
  usePauseGlobeBackground(true);

  const [size, setSize] = useState({ w: 0, h: 0 });
  const [labels, setLabels] = useState<GlobeLabelItem[]>([]);
  const [visibleLayers, setVisibleLayers] = useState<Record<GeoGlobeLayerId, boolean>>({
    atlas: false,
    tor: false,
    ooni: false,
    radar: false,
  });
  const [contextLost, setContextLost] = useState(false);
  const [zoomPct, setZoomPct] = useState(44);
  const [perf, setPerf] = useState<{ fps: number | null; firstFrameMs: number | null }>({
    fps: null,
    firstFrameMs: null,
  });
  const [mountNonce, setMountNonce] = useState(0);

  // 拉取公开图层元信息与按需拉取单层快照（ETag 由浏览器 HTTP 缓存处理）
  const layersListQ = usePublicLayersList(!isDemo);
  const masterEnabled: boolean | null = isDemo
    ? false
    : layersListQ.data
      ? Boolean(layersListQ.data.enabled)
      : null;
  const serverLayersMap = useMemo(() => {
    const m = new Map<GeoGlobeLayerId, PublicLayerItem>();
    for (const item of layersListQ.data?.layers ?? []) {
      m.set(item.id, item);
    }
    return m;
  }, [layersListQ.data?.layers]);

  const canFetch = (id: GeoGlobeLayerId) => {
    if (isDemo || masterEnabled !== true || !visibleLayers[id]) return false;
    const st = serverLayersMap.get(id)?.status;
    return st === "ready" || st === "stale";
  };

  const atlasQ = usePublicLayerData<AtlasData>("atlas", canFetch("atlas"));
  const torQ = usePublicLayerData<TorData>("tor", canFetch("tor"));
  const ooniQ = usePublicLayerData<OONIData>("ooni", canFetch("ooni"));
  const radarQ = usePublicLayerData<RadarData>("radar", canFetch("radar"));

  const publicLayersInput = useMemo<GlobePublicLayersInput>(() => ({
    atlas: canFetch("atlas") ? atlasQ.data?.data ?? null : null,
    tor: canFetch("tor") ? torQ.data?.data ?? null : null,
    ooni: canFetch("ooni") ? ooniQ.data?.data ?? null : null,
    radar: canFetch("radar") ? radarQ.data?.data ?? null : null,
  }), [masterEnabled, isDemo, visibleLayers, serverLayersMap, atlasQ.data, torQ.data, ooniQ.data, radarQ.data]);

  const profile = useMemo(() => getGlobeRenderProfile(tier), [tier]);
  const colors = useMemo(() => readGeoThemeColors(), [dark]);

  const initialLon = useMemo(() => {
    const lons = extractSceneLongitudes(map, places);
    return optimalCenterLon(lons, userMode ? 120 : 105);
  }, [map, places, userMode]);

  // 与 2D 平面图共用同一份派生场景模型：国家簇束用于远视角概览，城市级用于聚焦/拉近展开
  const cityScene = useMemo(
    () =>
      buildGeoMapScene({
        gates: map.gates,
        exits: map.exits,
        places,
        level: "city",
        project: (lon, lat) => ({ x: lon, y: lat }),
      }),
    [map.gates, map.exits, places],
  );
  const countryScene = useMemo(
    () =>
      buildGeoMapScene({
        gates: map.gates,
        exits: map.exits,
        places,
        level: "country",
        project: (lon, lat) => ({ x: lon, y: lat }),
      }),
    [map.gates, map.exits, places],
  );

  const unknownInfra = useMemo(() => countUnknownInfraPlaces(map.gates, map.exits), [map.gates, map.exits]);
  const unknownInfraLabel = formatUnknownInfraLabel(unknownInfra, userMode);
  const focusLabel = useMemo(
    () =>
      resolveFocusLabel(focusKey, cityScene.clusterByKey, cityScene.gateById, cityScene.exitById) ??
      resolveFocusLabel(focusKey, countryScene.clusterByKey, countryScene.gateById, countryScene.exitById),
    [focusKey, cityScene, countryScene],
  );

  const hoverKeyRef = useRef<string | null>(null);
  const liveRef = useRef({
    cityScene,
    countryScene,
    store,
    userMode,
    rangeLabel,
    masked,
    size,
    onSelect,
    onFocusChange,
    selectedKey,
    focusKey,
    publicLayersInput,
  });
  liveRef.current = {
    cityScene,
    countryScene,
    store,
    userMode,
    rangeLabel,
    masked,
    size,
    onSelect,
    onFocusChange,
    selectedKey,
    focusKey,
    publicLayersInput,
  };

  const toggleLayer = useCallback((id: GeoGlobeLayerId, enabled: boolean) => {
    setVisibleLayers((cur) => ({ ...cur, [id]: enabled }));
  }, []);

  useEffect(() => {
    const el = wrapRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const w = Math.floor(el.clientWidth);
      const h = Math.floor(el.clientHeight);
      if (w >= 40 && h >= 40) {
        setSize((cur) => (cur.w === w && cur.h === h ? cur : { w, h }));
      }
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || size.w < 40 || size.h < 40) return;

    let engine: GlobeEngine | null = null;
    try {
      engine = new GlobeEngine(
        canvas,
        {
          scene: liveRef.current.cityScene,
          countryScene: liveRef.current.countryScene,
          store: liveRef.current.store,
          colors,
          profile,
          publicLayers: liveRef.current.publicLayersInput,
          focusKey: liveRef.current.focusKey,
          selectedKey: liveRef.current.selectedKey,
          initialLon,
        },
        size.w,
        size.h,
        {
          onHover: (hit) => {
            hoverKeyRef.current = hit?.id ?? null;
            const tip = tipRef.current;
            if (!tip) return;
            if (!hit) {
              tip.hidden = true;
              return;
            }
            const lv = liveRef.current;
            const clusterByKey = hit.id.startsWith("place:country:")
              ? lv.countryScene.clusterByKey
              : lv.cityScene.clusterByKey;
            const text = buildGeoTooltipText(hit.id, {
              clusterByKey,
              gateById: lv.cityScene.gateById,
              exitById: lv.cityScene.exitById,
              store: lv.store,
              userMode: lv.userMode,
              rangeLabel: lv.rangeLabel,
            });
            if (!text) {
              tip.hidden = true;
              return;
            }
            tip.hidden = false;
            tip.textContent = maskSensitiveText(text, lv.masked);
            const tx = Math.min(Math.max(9, hit.x + 15), Math.max(9, lv.size.w - 251));
            const ty = Math.min(Math.max(9, hit.y + 15), Math.max(9, lv.size.h - 111));
            tip.style.transform = `translate(${tx}px, ${ty}px)`;
          },
          onSelect: (id) => liveRef.current.onSelect(id),
          onLabels: (next) => setLabels(next),
          onPerf: (next) => {
            setPerf((cur) => ({
              fps: next.fps !== null ? next.fps : cur.fps,
              firstFrameMs: next.firstFrameMs !== null ? next.firstFrameMs : cur.firstFrameMs,
            }));
          },
          onZoomChange: (pct) => setZoomPct((cur) => (cur === pct ? cur : pct)),
          onContextLost: () => setContextLost(true),
          onContextRestored: () => setContextLost(false),
        },
      );
      engineRef.current = engine;
      setContextLost(false);
    } catch (err) {
      const msg = err instanceof Error ? err.message : "WebGL 初始化失败";
      onSwitchToMap?.(`3D 地球渲染初始化失败：${msg}`);
      return;
    }

    return () => {
      if (leaveTimerRef.current !== null) {
        window.clearTimeout(leaveTimerRef.current);
        leaveTimerRef.current = null;
      }
      engine?.dispose();
      engineRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [size.w >= 40 && size.h >= 40, mountNonce]);

  useEffect(() => {
    if (size.w >= 40 && size.h >= 40) {
      engineRef.current?.resize(size.w, size.h);
    }
  }, [size.w, size.h]);

  useEffect(() => {
    engineRef.current?.updateConfig({ colors, profile });
  }, [colors, profile]);

  useEffect(() => {
    engineRef.current?.updateSceneData(cityScene, countryScene, store, focusKey, selectedKey);
  }, [cityScene, countryScene, store, focusKey, selectedKey]);

  useEffect(() => {
    engineRef.current?.updatePublicLayers(publicLayersInput);
  }, [publicLayersInput]);

  useEffect(() => {
    if (liveTick > 0) {
      engineRef.current?.updateLiveTick(store);
    }
  }, [liveTick, store]);

  useEffect(() => {
    const el = wrapRef.current;
    if (!el) return;
    let inView = true;

    const applyPause = () => {
      engineRef.current?.setPaused(!inView || document.hidden);
    };

    const io =
      typeof IntersectionObserver !== "undefined"
        ? new IntersectionObserver(
            (entries) => {
              const hit = entries.some((entry) => entry.isIntersecting);
              if (hit) {
                if (leaveTimerRef.current !== null) {
                  window.clearTimeout(leaveTimerRef.current);
                  leaveTimerRef.current = null;
                }
                inView = true;
                applyPause();
              } else {
                if (leaveTimerRef.current !== null) window.clearTimeout(leaveTimerRef.current);
                leaveTimerRef.current = window.setTimeout(() => {
                  leaveTimerRef.current = null;
                  inView = false;
                  applyPause();
                }, 700);
              }
            },
            { rootMargin: "320px 0px" },
          )
        : null;

    io?.observe(el);
    document.addEventListener("visibilitychange", applyPause);
    return () => {
      io?.disconnect();
      document.removeEventListener("visibilitychange", applyPause);
      if (leaveTimerRef.current !== null) {
        window.clearTimeout(leaveTimerRef.current);
        leaveTimerRef.current = null;
      }
    };
  }, [mountNonce]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.isContentEditable)) return;
      if (e.key === "Escape" && focusKey) {
        onFocusChange(null);
      } else if ((e.key === "f" || e.key === "F") && !e.ctrlKey && !e.metaKey && !e.altKey) {
        const candidate = hoverKeyRef.current ?? selectedKey ?? cityScene.clusters[0]?.selKey;
        if (candidate) onFocusChange(candidate === focusKey ? null : candidate);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [focusKey, selectedKey, cityScene.clusters, onFocusChange]);

  const focusSelected = () => {
    const candidate = hoverKeyRef.current ?? selectedKey ?? cityScene.clusters[0]?.selKey;
    if (candidate) onFocusChange(candidate === focusKey ? null : candidate);
  };

  const activeAttributions = useMemo(() => {
    const list = [VECTOR_ATTRIBUTION];
    if (publicLayersInput.atlas) list.push("RIPE Atlas");
    if (publicLayersInput.tor) list.push("Tor Metrics");
    if (publicLayersInput.ooni) list.push("OONI");
    if (publicLayersInput.radar) list.push("Cloudflare Radar");
    return list.join(" · ");
  }, [publicLayersInput]);

  return (
    <div
      className={className ? `geo-map-frame geo-globe-frame ${className}` : "geo-map-frame geo-globe-frame"}
      data-tier={tier}
      data-theme={dark ? "dark" : "light"}
      data-fps={perf.fps ?? ""}
      data-first-frame-ms={perf.firstFrameMs ?? ""}
      data-clients={places.length}
      data-clusters={cityScene.clusters.length}
    >
      <div ref={wrapRef} className="geo-map-stage geo-globe-stage" data-dark={dark || undefined}>
        <canvas
          ref={canvasRef}
          tabIndex={0}
          role="img"
          aria-label={`3D 关系地球：${places.length} 个客户端分布于 ${cityScene.clusters.length} 个城市，${map.gates.length} 台 VPS${unknownInfra.gates > 0 ? `（其中 ${unknownInfra.gates} 台位置未知）` : ""}`}
          className="geo-map-canvas geo-globe-canvas"
        />

        <div className="geo-globe-labels" aria-hidden="true">
          {labels.map((lb) => (
            <span
              key={lb.id}
              className="geo-globe-label"
              data-kind={lb.kind}
              data-health={lb.health}
              data-active={lb.active || undefined}
              style={{ transform: `translate(${lb.x}px, ${lb.y}px) translate(-50%, -50%)` }}
            >
              {maskSensitiveText(lb.text, masked)}
            </span>
          ))}
        </div>

        <div className="geo-map-top-left">
          <span className="geo-map-badge">
            3D 地球 · {TIER_LABELS[tier]} · {cityScene.clusters.length} 城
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
          {softwareRenderer && (
            <span className="geo-map-badge" role="status" title="当前浏览器使用软件渲染，高帧率可能受限">
              软件渲染
            </span>
          )}
        </div>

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

        {/* 右上角统一控制列：紧凑图层按钮并入 .geo-map-controls */}
        <div className="geo-map-controls geo-globe-controls" aria-label="地球控制">
          <GlobeLayerPanel
            visible={visibleLayers}
            onToggle={toggleLayer}
            serverLayers={serverLayersMap}
            masterEnabled={masterEnabled}
            isDemo={isDemo}
            admin={!userMode}
            listError={layersListQ.error ? clause(layersListQ.error) : null}
            disabled={contextLost}
          />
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
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label="回到默认视野"
            title="回到默认视野"
            onClick={() => engineRef.current?.resetView(initialLon)}
          >
            <Maximize2 />
          </Button>
        </div>

        <div className="geo-globe-attr" aria-label="图层署名">
          {activeAttributions}
        </div>

        {contextLost && (
          <div className="geo-globe-fallback">
            <Notice tone="warn">
              <div className="stack gap-[var(--weir-gap-9)]">
                <strong>WebGL 渲染上下文已中断</strong>
                <span>显卡上下文可能被系统回收，可重试恢复 3D 地球或切换到平面图。</span>
                <div className="flex flex-wrap gap-[var(--weir-gap-7)]">
                  <Button size="sm" variant="default" onClick={() => setMountNonce((n) => n + 1)}>
                    <RotateCcw className="size-3.5" aria-hidden />
                    恢复 3D 地球
                  </Button>
                  {onSwitchToMap && (
                    <Button size="sm" variant="outline" onClick={() => onSwitchToMap("WebGL 上下文中断")}>
                      切到平面图
                    </Button>
                  )}
                </div>
              </div>
            </Notice>
          </div>
        )}

        <div ref={tipRef} hidden className="geo-map-tip" />
      </div>

      <div className="geo-map-foot geo-globe-foot">
        <div className="geo-map-legend geo-globe-legend" aria-label="地图图例">
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="ok" />健康</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="warn" />波动</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="bad" />失败</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="unknown" />未知</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="center" />中心</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="anchor" />入口</span>
          <span className="geo-legend-dot"><span className="geo-legend-glyph" data-shape="ring" />出口</span>
          <span className="geo-legend-dot"><span className="geo-legend-line" />实测</span>
          <span className="geo-legend-dot"><span className="geo-legend-line" data-dash="true" />未知速率</span>
        </div>
        <div className="geo-globe-zoom" role="group" aria-label="缩放地球">
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label="拉远地球"
            disabled={contextLost}
            onClick={() => engineRef.current?.zoomBy(1 / 1.28)}
          >
            <Minus />
          </Button>
          <Slider
            value={zoomPct}
            min={0}
            max={100}
            step={1}
            showValue={false}
            disabled={contextLost}
            aria-label="缩放级别"
            className="geo-globe-zoom-slider"
            onValueChange={(next) => {
              const v = Math.round(Number(next));
              setZoomPct(v);
              engineRef.current?.setZoomProgress(v);
            }}
          />
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label="拉近地球"
            disabled={contextLost}
            onClick={() => engineRef.current?.zoomBy(1.28)}
          >
            <Plus />
          </Button>
        </div>
      </div>
    </div>
  );
}

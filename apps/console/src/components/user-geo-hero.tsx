// 普通用户「我的订阅」顶部高质感 Hero 舞台（在原有订阅区块上方新增，不删除现有链接/二维码/下载等内容）。
// 仅用 --weir-* 变量与 @weir/ui 原语；严格不显示 ASN / 运营商 / IP，管理员出口只显示类型与地区。
// 动效规则（全部由真实数据驱动）：
// - 极致档（full）：仅在真实速率 > 0 时驱动弧线上光点流动，数字随采样变更用 InlineMorph/Counter 平滑过渡；
// - 均衡档（balanced）：静止发光弧线（无持续 rAF 循环），仅在数据变化或交互时重绘一帧；
// - 省电档（lite）/ prefers-reduced-motion：完全静态，无光晕模糊，数字直接切换。
import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { Badge, Button, CopyButton, Counter, StatusLamp, useMotionTier, useToast } from "@weir/ui";
import { ArrowRight } from "lucide-react";
import type { LinkMap, LiveStore, MapClientPlace } from "../lib/linkmap";
import { formatByteRate } from "../lib/format-rate";
import { bytes } from "../lib/models";
import { useIsDark } from "../theme";
import {
  computeHeroUsage,
  countUnknownInfraPlaces,
  geoCoverageSourceLabel,
  geoCoverageStatusLabel,
  hasCoords,
  isNodeScopedPlace,
  mergeGeoCoverage,
  mergePlaceLiveDeltas,
  optimalCenterLon,
  unsupportedGeoCoverage,
  type MapHealth,
} from "../lib/geo-map-model";
import { healthOf } from "../lib/geo-map-cluster";
import { bundleArcs, computeArcControl, pointOnQuad } from "../lib/geo-map-layout";
import { buildGeoWorld, rateIntensity, readGeoThemeColors } from "./geo-world";

interface HeroArc {
  id: string;
  fromKey: string;
  toKey: string;
  from: { x: number; y: number };
  to: { x: number; y: number };
  rate: number | null;
  via: "direct" | "edge";
  health: MapHealth;
  kind: "client-gate" | "gate-exit";
  bundleIndex: number;
  bundleCount: number;
  linkId?: number | null;
}

export function UserGeoHero({
  map,
  store,
  usedBytes,
  defaultLink,
  liveTick = 0,
}: {
  map: LinkMap;
  store: LiveStore;
  usedBytes?: number | null;
  defaultLink?: { name?: string | null; url: string; nodes?: number } | null;
  liveTick?: number;
}) {
  const wrapRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const toast = useToast();
  const tier = useMotionTier();
  const dark = useIsDark();
  const [size, setSize] = useState({ w: 0, h: 0 });
  const [activeDeviceId, setActiveDeviceId] = useState<string | null>(null);

  const isDemo = import.meta.env.DEV && map.version.startsWith("demo-");
  const liveMerged = useMemo(
    () => (isDemo ? { places: map.client_places ?? [], unknownIds: [] } : mergePlaceLiveDeltas(map.client_places ?? [], store.placeLive)),
    [map.client_places, store.placeLive, isDemo, liveTick],
  );
  const places: readonly MapClientPlace[] = liveMerged.places;
  const hasUnsplit = places.some((p) => p.rate_split === "unsplit");

  const usage = useMemo(
    () => computeHeroUsage(map.paths, usedBytes, { isDemo }),
    [map.paths, usedBytes, isDemo],
  );
  const unsupportedCoverage = useMemo(
    () => unsupportedGeoCoverage(mergeGeoCoverage(map.geo_coverage, isDemo ? null : store.geoCoverage)),
    [map.geo_coverage, store.geoCoverage, isDemo, liveTick],
  );
  const unknownInfra = useMemo(() => countUnknownInfraPlaces(map.gates, map.exits), [map.gates, map.exits]);
  const unknownPlaceCount = useMemo(() => places.filter((p) => !hasCoords(p)).length, [places]);
  const unknownParts: string[] = [];
  if (unknownPlaceCount > 0) unknownParts.push(`${unknownPlaceCount} 台设备`);
  if (unknownInfra.gates > 0) unknownParts.push(`${unknownInfra.gates} 台入口`);
  if (unknownInfra.exits > 0) unknownParts.push(`${unknownInfra.exits} 个出口`);
  const unknownBadgeText = unknownParts.length > 0 ? `位置未知 · ${unknownParts.join("、")}` : "";

  // 聚合核心指标（缺失一律保持 null 显示「未知」）
  const stats = useMemo(() => {
    const activeDevices = places.filter((p) => (p.rate ?? 0) > 0 || (p.conns ?? 0) > 0);
    const knownRates = places.filter((p) => p.rate_split === "exact" && typeof p.rate === "number" && Number.isFinite(p.rate));
    const totalRate = !hasUnsplit && knownRates.length > 0
      ? knownRates.reduce((sum, p) => sum + (p.rate ?? 0), 0)
      : null;
    const exactRateSum = knownRates.reduce((sum, p) => sum + (p.rate ?? 0), 0);

    const totalErr = places.some((p) => typeof p.errors === "number")
      ? places.reduce((s, p) => s + (p.errors ?? 0), 0)
      : null;
    const totalLow = places.some((p) => typeof p.low_goodput === "number")
      ? places.reduce((s, p) => s + (p.low_goodput ?? 0), 0)
      : null;
    const totalConns = places.some((p) => typeof p.conns === "number")
      ? places.reduce((s, p) => s + (p.conns ?? 0), 0)
      : null;
    const health = places.length === 0 ? "unknown" : healthOf(totalErr, totalLow, totalConns, places.length);

    return {
      deviceCount: places.length,
      activeCount: activeDevices.length,
      totalRate,
      exactRateSum,
      hasExact: knownRates.length > 0,
      health,
      cityCount: new Set(places.filter(hasCoords).map((p) => p.city || p.country_name)).size,
    };
  }, [places, hasUnsplit]);

  // 尺寸监听
  useEffect(() => {
    const el = wrapRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      const w = Math.floor(el.clientWidth);
      const h = Math.floor(el.clientHeight);
      if (w >= 40 && h >= 40) setSize((cur) => (cur.w === w && cur.h === h ? cur : { w, h }));
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const centerLon = useMemo(() => {
    const lons: number[] = [];
    for (const p of places) if (hasCoords(p)) lons.push(p.lon);
    for (const g of map.gates) if (hasCoords(g.place)) lons.push(g.place.lon);
    for (const x of map.exits) if (hasCoords(x.place)) lons.push(x.place.lon);
    return optimalCenterLon(lons, 135);
  }, [map.version, places, map.gates, map.exits]);

  const world = useMemo(() => {
    if (size.w < 40 || size.h < 40) return null;
    return buildGeoWorld(size.w, size.h, centerLon, 11);
  }, [size.w, size.h, centerLon]);

  // 预计算投影点与错开弧线
  const scene = useMemo(() => {
    if (!world) return null;
    const gatePts = new Map<number, { x: number; y: number; name: string; online: boolean; stale: boolean }>();
    for (const g of map.gates) {
      if (!hasCoords(g.place)) continue;
      const pt = world.project(g.place.lon, g.place.lat);
      if (pt) gatePts.set(g.id, { ...pt, name: g.name, online: g.online, stale: store.stale(g.id) });
    }
    const exitPts = new Map<string, { x: number; y: number; label: string; failed: boolean }>();
    for (const x of map.exits) {
      if (x.kind === "direct" || x.kind === "block") continue;
      if (!hasCoords(x.place)) continue;
      const pt = world.project(x.place.lon, x.place.lat);
      if (pt) exitPts.set(x.id, { ...pt, label: x.label, failed: (x.bindings ?? []).some((b) => b.status === "failed") || x.probe?.ok === false });
    }

    const clientPts: { id: string; linkId: number | null; link: string; city: string; x: number; y: number; rate: number | null; health: MapHealth }[] = [];
    const rawArcs: Omit<HeroArc, "bundleIndex" | "bundleCount">[] = [];
    for (const p of places) {
      if (!hasCoords(p)) continue;
      const pt = world.project(p.lon, p.lat);
      const gp = gatePts.get(p.gate_id);
      if (!pt) continue;
      const h = healthOf(p.errors, p.low_goodput, p.conns, 1);
      const linkId = p.link_id !== null && p.link_id > 0 ? p.link_id : null;
      clientPts.push({
        id: p.id,
        linkId,
        link: isNodeScopedPlace(p) ? "未归属（按节点统计）" : p.link,
        city: p.city || p.country_name || "未知",
        x: pt.x,
        y: pt.y,
        rate: p.rate_split === "unsplit" ? null : p.rate,
        health: h,
      });
      if (gp) {
        rawArcs.push({
          id: `cg:${p.id}`,
          fromKey: p.id,
          toKey: `g:${p.gate_id}`,
          from: pt,
          to: gp,
          rate: p.rate_split === "unsplit" ? null : p.rate,
          via: p.via,
          health: h,
          kind: "client-gate",
          linkId,
        });
      }
      const xp = exitPts.get(p.exit_id);
      if (gp && xp) {
        rawArcs.push({
          id: `gx:${p.id}:${p.exit_id}`,
          fromKey: `g:${p.gate_id}`,
          toKey: `x:${p.exit_id}`,
          from: gp,
          to: xp,
          rate: p.rate_split === "unsplit" ? null : p.rate,
          via: "direct",
          health: xp.failed ? "bad" : h,
          kind: "gate-exit",
          linkId,
        });
      }
    }

    return { gatePts, exitPts, clientPts, arcs: bundleArcs(rawArcs) };
  }, [world, places, map.gates, map.exits, store, liveTick]);

  // 绘制 Hero 地图（极致档有流量才跑 rAF；均衡档静态发光；省电档完全静态）
  useEffect(() => {
    const cv = canvasRef.current;
    if (!cv || !world || !scene) return;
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
      const curColors = readGeoThemeColors();
      const curTier = document.documentElement.getAttribute("data-motion") === "lite"
        ? "lite"
        : document.documentElement.getAttribute("data-motion") === "full"
          ? "full"
          : tier;
      const curFull = curTier === "full";
      const curLite = curTier === "lite";
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, size.w, size.h);

      // 大陆轮廓 + 极细经纬线（保持 ALinkmap 精密克制质感）
      ctx.save();
      ctx.fillStyle = curColors.dark ? "rgba(233, 234, 237, 0.035)" : "rgba(27, 28, 31, 0.04)";
      ctx.fill(world.sphere);
      ctx.strokeStyle = curColors.dark ? "rgba(255, 255, 255, 0.055)" : "rgba(27, 28, 31, 0.06)";
      ctx.lineWidth = 0.5;
      ctx.stroke(world.graticule);
      ctx.fillStyle = curColors.dark ? "rgba(233, 234, 237, 0.12)" : "#f9f9f7";
      ctx.fill(world.land);
      ctx.strokeStyle = curColors.dark ? "rgba(255, 255, 255, 0.09)" : "rgba(27, 28, 31, 0.14)";
      ctx.lineWidth = 0.65;
      ctx.stroke(world.border);
      ctx.restore();

      let flowing = false;
      for (let i = 0; i < scene.arcs.length; i++) {
        const a = scene.arcs[i];
        const ctrl = computeArcControl(a.from, a.to, a.bundleIndex, a.bundleCount, 18);
        const lit =
          !activeDeviceId ||
          a.fromKey === activeDeviceId ||
          scene.clientPts.some(
            (c) => c.id === activeDeviceId && c.linkId !== null && a.linkId !== null && c.linkId === a.linkId,
          );
        const col = a.health === "bad" ? curColors.bad : a.health === "warn" ? curColors.warn : a.kind === "gate-exit" ? curColors.ok : curColors.dotLine;
        const str = rateIntensity(a.rate);

        ctx.save();
        ctx.globalAlpha = !lit ? 0.14 : a.rate === null ? 0.45 : Math.min(0.95, 0.42 + str * 0.52);
        ctx.beginPath();
        ctx.moveTo(a.from.x, a.from.y);
        ctx.quadraticCurveTo(ctrl.x, ctrl.y, a.to.x, a.to.y);
        if (a.via === "edge" || a.rate === null) ctx.setLineDash([4, 4]);
        ctx.strokeStyle = col;
        ctx.lineWidth = lit ? 1.4 + str * 2.1 : 1.1;
        ctx.lineCap = "round";
        if (!curLite && lit) {
          ctx.shadowColor = col;
          ctx.shadowBlur = curFull ? 7 + str * 7 : 4;
        }
        ctx.stroke();
        ctx.setLineDash([]);
        ctx.shadowBlur = 0;

        // 仅极致档 + 真实流量 > 0 驱动光点
        if (curFull && lit && (a.rate ?? 0) > 0) {
          flowing = true;
          const speed = 0.16 + str * 0.34;
          const t = ((now / 1000) * speed + i * 0.23) % 1;
          const pt = pointOnQuad(a.from, ctrl, a.to, t);
          ctx.fillStyle = col;
          ctx.shadowColor = col;
          ctx.shadowBlur = 8;
          ctx.beginPath();
          ctx.arc(pt.x, pt.y, 2.1 + str * 1.4, 0, Math.PI * 2);
          ctx.fill();
        }
        ctx.restore();
      }

      // 入口 VPS 节点
      for (const [, g] of scene.gatePts) {
        const col = g.stale ? curColors.warn : g.online ? curColors.ok : curColors.off;
        ctx.save();
        if (!curLite) {
          ctx.fillStyle = col;
          ctx.globalAlpha = 0.22;
          ctx.beginPath();
          ctx.arc(g.x, g.y, 11, 0, Math.PI * 2);
          ctx.fill();
          ctx.globalAlpha = 1;
        }
        ctx.fillStyle = curColors.panel;
        ctx.strokeStyle = col;
        ctx.lineWidth = 2;
        ctx.beginPath();
        ctx.roundRect(g.x - 5.5, g.y - 5.5, 11, 11, 3);
        ctx.fill();
        ctx.stroke();
        ctx.restore();
      }

      // 出口菱形节点
      for (const [, x] of scene.exitPts) {
        const col = x.failed ? curColors.bad : curColors.ok;
        ctx.save();
        ctx.fillStyle = col;
        ctx.strokeStyle = curColors.panel;
        ctx.lineWidth = 1.2;
        ctx.beginPath();
        ctx.moveTo(x.x, x.y - 5);
        ctx.lineTo(x.x + 5, x.y);
        ctx.lineTo(x.x, x.y + 5);
        ctx.lineTo(x.x - 5, x.y);
        ctx.closePath();
        ctx.fill();
        ctx.stroke();
        ctx.restore();
      }

      // 我的设备城市节点与防重叠城市标签（智能错开近距城市，避免深圳/上海/东京互压）
      const labelOffsets: { dx: number; dy: number; align: CanvasTextAlign }[] = [
        { dx: -10, dy: 0, align: "right" },
        { dx: 0, dy: 12, align: "center" },
        { dx: 10, dy: -2, align: "left" },
        { dx: 0, dy: -14, align: "center" },
      ];
      const placedLabels: { x: number; y: number; w: number; h: number }[] = [];
      ctx.font = `600 11px ${curColors.font}`;
      for (const cp of scene.clientPts) {
        const lit = !activeDeviceId || cp.id === activeDeviceId;
        const col = cp.health === "bad" ? curColors.bad : cp.health === "warn" ? curColors.warn : curColors.accentText;
        ctx.save();
        ctx.globalAlpha = lit ? 1 : 0.25;
        if (!curLite) {
          ctx.fillStyle = col;
          ctx.globalAlpha = lit ? 0.28 : 0.08;
          ctx.beginPath();
          ctx.arc(cp.x, cp.y, 13, 0, Math.PI * 2);
          ctx.fill();
          ctx.globalAlpha = lit ? 1 : 0.25;
        }
        ctx.fillStyle = col;
        ctx.strokeStyle = curColors.panel;
        ctx.lineWidth = 1.6;
        ctx.beginPath();
        ctx.arc(cp.x, cp.y, lit ? 5.2 : 4, 0, Math.PI * 2);
        ctx.fill();
        ctx.stroke();

        const tw = ctx.measureText(cp.city).width;
        const th = 14;
        let chosen: { x: number; y: number; align: CanvasTextAlign; box: { x: number; y: number; w: number; h: number } } | null = null;
        for (const off of labelOffsets) {
          const lx = cp.x + off.dx;
          const ly = cp.y + off.dy;
          const bx = off.align === "right" ? lx - tw : off.align === "center" ? lx - tw / 2 : lx;
          const by = ly - th / 2;
          const hit = placedLabels.some(
            (b) => bx < b.x + b.w + 4 && bx + tw + 4 > b.x && by < b.y + b.h + 3 && by + th + 3 > b.y,
          );
          if (!hit) {
            chosen = { x: lx, y: ly, align: off.align, box: { x: bx, y: by, w: tw, h: th } };
            break;
          }
        }
        if (chosen) {
          placedLabels.push(chosen.box);
          ctx.textAlign = chosen.align;
          ctx.textBaseline = "middle";
          ctx.lineWidth = 3;
          ctx.strokeStyle = curColors.dark ? "rgba(17, 18, 22, 0.92)" : "rgba(249, 249, 247, 0.96)";
          ctx.strokeText(cp.city, chosen.x, chosen.y);
          ctx.fillStyle = curColors.ink;
          ctx.fillText(cp.city, chosen.x, chosen.y);
        }
        ctx.restore();
      }

      if (curFull && flowing && !document.hidden) {
        raf = requestAnimationFrame(paint);
      }
    };

    const schedule = () => {
      if (!raf && alive && !document.hidden) raf = requestAnimationFrame(paint);
    };
    schedule();
    const onVis = () => {
      if (document.hidden) {
        cancelAnimationFrame(raf);
        raf = 0;
      } else {
        schedule();
      }
    };
    const mo = new MutationObserver(() => schedule());
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-motion"] });
    document.addEventListener("visibilitychange", onVis);
    return () => {
      alive = false;
      cancelAnimationFrame(raf);
      raf = 0;
      mo.disconnect();
      document.removeEventListener("visibilitychange", onVis);
    };
  }, [world, scene, size.w, size.h, dark, tier, activeDeviceId]);

  const statusTone = stats.health === "bad" ? "bad" : stats.health === "warn" ? "warn" : stats.health === "ok" ? "ok" : "unknown";
  const statusText = stats.health === "bad" ? "部分线路波动" : stats.health === "warn" ? "轻微波动" : stats.health === "ok" ? "全部畅通" : "未知";
  const rateDisplay = hasUnsplit
    ? stats.hasExact
      ? `${formatByteRate(stats.exactRateSum)} + 未知`
      : "分城市未知"
    : stats.totalRate === null
      ? "未知"
      : formatByteRate(stats.totalRate);

  return (
    <section className="user-hero" aria-label="我的全球连接概览">
      <div className="user-hero-copy">
        <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
          <span className="user-hero-eyebrow">
            <StatusLamp tone={statusTone} />
            全球连接 · {statusText}
          </span>
          <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)]">
            {stats.cityCount > 0 && (
              <Badge variant="soft" tone="info">覆盖 {stats.cityCount} 座城市</Badge>
            )}
            {unknownBadgeText && (
              <Badge variant="soft" tone="neutral">{unknownBadgeText}</Badge>
            )}
          </div>
        </div>

        <div className="stack gap-[var(--weir-gap-5)]">
          <h2 className="user-hero-headline">
            {stats.deviceCount === 0 ? (
              "暂无在线设备"
            ) : (
              <>
                <Counter value={stats.activeCount || stats.deviceCount} /> 台设备在用
                {" · "}
                <span className="user-hero-headline-accent">{rateDisplay}</span>
              </>
            )}
          </h2>
          <p className="m-0 text-meta text-[var(--weir-ink-2)]">
            {stats.deviceCount === 0
              ? defaultLink
                ? "直接复制订阅导入客户端，连接产生流量后将在这里实时呈现。"
                : "复制下方订阅导入客户端，连接产生流量后将在这里实时呈现。"
              : "只展示你的设备所在城市与线路状态，不记录或展示 IP 与运营商敏感项。"}
          </p>
        </div>

        {defaultLink && (
          <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)]">
            <CopyButton
              value={defaultLink.url}
              size="sm"
              variant="outline"
              onError={() => toast("复制失败", { description: "浏览器未允许复制，请在下方链接卡片里手动复制。", tone: "warn" })}
            >
              复制订阅
            </CopyButton>
            <span className="min-w-0 truncate text-fine text-[var(--weir-ink-3)]">
              {defaultLink.name || "默认链接"}{typeof defaultLink.nodes === "number" ? ` · ${defaultLink.nodes} 个节点` : ""}
            </span>
          </div>
        )}

        {places.length > 0 && (
          <div className="user-hero-devices" aria-label="我的设备位置快速聚焦">
            {places.slice(0, 4).map((p) => {
              const active = activeDeviceId === p.id;
              const devLabel = isNodeScopedPlace(p) ? "未归属（按节点统计）" : p.link;
              return (
                <Button
                  key={p.id}
                  size="xs"
                  variant={active ? "secondary" : "outline"}
                  aria-pressed={active}
                  onClick={() => setActiveDeviceId(active ? null : p.id)}
                >
                  {devLabel} · {p.city || p.country_name || "未知"}
                </Button>
              );
            })}
          </div>
        )}

        <div className="user-hero-metrics">
          <div className="user-hero-metric">
            <span className="user-hero-metric-label">今日用量</span>
            <strong className="user-hero-metric-val">
              {usage.todayBytes === null ? "未知" : bytes(usage.todayBytes)}
            </strong>
          </div>
          <div className="user-hero-metric">
            <span className="user-hero-metric-label">本月已用</span>
            <strong className="user-hero-metric-val">
              {usage.monthBytes === null ? "未知" : bytes(usage.monthBytes)}
            </strong>
          </div>
          <div className="user-hero-metric">
            <span className="user-hero-metric-label">线路状态</span>
            <strong className="user-hero-metric-val">{statusText}</strong>
          </div>
        </div>
        {unsupportedCoverage.length > 0 && (
          <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)] text-fine text-[var(--weir-ink-2)]" role="status">
            {unsupportedCoverage.map((c, idx) => (
              <span key={`${c.source}:${c.node_id ?? 0}:${idx}`} className="flex flex-wrap items-center gap-[var(--weir-gap-5)]">
                <Badge variant="soft" tone="warn">{geoCoverageStatusLabel(c.status)}</Badge>
                <span>{geoCoverageSourceLabel(c.source)}{c.reason ? `：${c.reason}` : ""}</span>
              </span>
            ))}
          </div>
        )}
        <p className="m-0 text-fine text-[var(--weir-ink-3)]">
          {map.geo.ready ? "IP 定位数据来自 DB-IP（CC BY 4.0）。" : `IP 定位：${map.geo.error ?? "未就绪"}。`}
        </p>
      </div>

      <div ref={wrapRef} className="user-hero-map" aria-hidden={stats.deviceCount === 0}>
        <canvas ref={canvasRef} />
        <div className="user-hero-map-overlay">
          <Button size="xs" variant="outline" render={<Link to="/my/nodes?tab=linkmap" />}>
            <span>查看完整地图</span>
            <ArrowRight className="size-3" aria-hidden />
          </Button>
        </div>
      </div>
    </section>
  );
}

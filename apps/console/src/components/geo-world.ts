// 世界地图投影与主题色读取（浏览器端使用；打包内置 world-atlas/countries-110m.json，不请求外网瓦片）。
// 采用 Equal Earth 等积投影：面积比例真实、高纬度不夸大，适合全球客户端分布密度呈现。
import { geoEqualEarth, geoGraticule10, geoPath, type GeoProjection } from "d3-geo";
import { feature, mesh } from "topojson-client";
import type { GeometryCollection, Topology } from "topojson-specification";
import world from "world-atlas/countries-110m.json";
import type { Pt } from "../lib/geo-map-model";

const topo = world as unknown as Topology<{ countries: GeometryCollection }>;
const countries = feature(topo, topo.objects.countries);
const borders = mesh(topo, topo.objects.countries, (a, b) => a !== b);
const graticule = geoGraticule10();

export interface GeoWorldSurface {
  width: number;
  height: number;
  centerLon: number;
  projection: GeoProjection;
  sphere: Path2D;
  graticule: Path2D;
  land: Path2D;
  border: Path2D;
  project: (lon: number, lat: number) => Pt | null;
}

export function buildGeoWorld(width: number, height: number, centerLon: number, padding = 13): GeoWorldSurface {
  const safeW = Math.max(40, width);
  const safeH = Math.max(40, height);
  const projection = geoEqualEarth()
    .rotate([-centerLon, 0])
    .fitExtent([[padding, padding], [safeW - padding, safeH - padding]], { type: "Sphere" });
  const path = geoPath(projection);
  return {
    width: safeW,
    height: safeH,
    centerLon,
    projection,
    sphere: new Path2D(path({ type: "Sphere" }) ?? ""),
    graticule: new Path2D(path(graticule) ?? ""),
    land: new Path2D(path(countries) ?? ""),
    border: new Path2D(path(borders) ?? ""),
    project: (lon: number, lat: number) => {
      if (!Number.isFinite(lon) || !Number.isFinite(lat)) return null;
      const xy = projection([lon, lat]);
      return xy && Number.isFinite(xy[0]) && Number.isFinite(xy[1]) ? { x: xy[0], y: xy[1] } : null;
    },
  };
}

export interface GeoThemeColors {
  dark: boolean;
  base: string;
  well: string;
  panel: string;
  raised: string;
  line: string;
  lineSoft: string;
  ink: string;
  ink2: string;
  ink3: string;
  accent: string;
  accentText: string;
  accentSoft: string;
  dot: string;
  dotLine: string;
  ok: string;
  warn: string;
  bad: string;
  off: string;
  font: string;
  mono: string;
}

export function readGeoThemeColors(): GeoThemeColors {
  const root = document.documentElement;
  const cs = getComputedStyle(root);
  const v = (name: string, fallback: string) => cs.getPropertyValue(name).trim() || fallback;
  return {
    dark: root.classList.contains("dark"),
    base: v("--weir-base", "#08090b"),
    well: v("--weir-well", "#17181d"),
    panel: v("--weir-panel", "#111216"),
    raised: v("--weir-raised", "#1b1c22"),
    line: v("--weir-line", "rgb(255 255 255 / 0.13)"),
    lineSoft: v("--weir-line-soft", "rgb(255 255 255 / 0.07)"),
    ink: v("--weir-ink", "#e9eaed"),
    ink2: v("--weir-ink-2", "#a3a8b2"),
    ink3: v("--weir-ink-3", "#868b95"),
    accent: v("--weir-accent", "#6c78e8"),
    accentText: v("--weir-accent-text", "#a7b1ff"),
    accentSoft: v("--weir-accent-soft", "rgb(108 120 232 / 0.13)"),
    dot: v("--weir-dot", "rgb(255 255 255 / 0.11)"),
    dotLine: v("--weir-dot-line", "#a7b1ff"),
    ok: v("--weir-ok", "#5fd39b"),
    warn: v("--weir-warn", "#f1bd69"),
    bad: v("--weir-bad", "#ff8f8f"),
    off: v("--weir-off", "#868b95"),
    font: v("--weir-font", "system-ui, sans-serif"),
    mono: v("--weir-mono", "ui-monospace, monospace"),
  };
}

// 统一强度曲线：~10 MB/s 达到满亮度/满线宽
export function rateIntensity(rate: number | null | undefined): number {
  if (typeof rate !== "number" || !Number.isFinite(rate) || rate <= 0) return 0;
  return Math.min(1, Math.log10(1 + rate) / 7);
}

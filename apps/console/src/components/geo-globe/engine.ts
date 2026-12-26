// 3D 地球渲染引擎（纯 Three.js，无 React 依赖）。
// 定稿优化：
// - 贴图经 ES import 打包进 /assets/（仅 2K 双图，无 public/ 依赖）；
// - 弧线合批为少量 LineSegments（实线/虚线各 1 个 draw call），自定义着色器按视线夹角平滑淡出背面（z < -0.05）；
// - 未聚焦且远视角时按国家簇聚合成束，聚焦或镜头拉近过 CITY_ZOOM_THRESHOLD 时展开到城市级；弧高封顶 0.17R；
// - 零全屏 Bloom 后处理：暗色 full 档采用单 pass 加法混合 sprite / 着色器自发光与柔光晕（大气、光柱信标、脉冲环、流动粒子）；
// - SpatialGrid 屏幕空间网格 O(1) 拾取 + hover 轻量高亮层（杜绝鼠标移动时重建场景）；
// - 真实公开图层渲染：atlas 探针点阵热度、tor 国家中继密度光柱、ooni 国家封锁率贴图着色、radar 断网异常信标。
import * as THREE from "three";
import { geoEquirectangular, geoPath } from "d3-geo";
import { feature, mesh } from "topojson-client";
import type { GeometryCollection, Topology } from "topojson-specification";
import worldAtlas from "world-atlas/countries-110m.json";
import dayTextureUrl from "../../assets/textures/earth-day-2k.jpg";
import nightTextureUrl from "../../assets/textures/earth-night-2k.jpg";
import { landDots } from "../../../../../packages/ui/src/land-dots";
import {
  CITY_ZOOM_THRESHOLD,
  SpatialGrid,
  cullOverlappingLabels,
  type LabelBox,
  type MapHealth,
} from "../geo-map-model";
import {
  isFocusedMember,
  resolveArcLiveState,
  type GeoMapScene,
  type GeoSceneArc,
} from "../geo-map-scene";
import { rateIntensity, type GeoThemeColors } from "../geo-world";
import type { LiveStore } from "../../lib/linkmap";
import { getCountryCentroid, numericIdToAlpha2 } from "./country-centroids";
import {
  buildOoniCountryRates,
  buildRadarCountryMarkers,
  normalizeAtlasPoints,
  normalizeTorCountries,
  type AtlasData,
  type OONIData,
  type RadarData,
  type TorData,
} from "./layers";
import {
  GLOBE_BASE_DISTANCE,
  GLOBE_MAX_DISTANCE,
  GLOBE_MIN_DISTANCE,
  cameraDistanceToZoomK,
  cameraPositionFromOrbit,
  cameraTargetForLatLon,
  fibonacciSpherePoints,
  greatCircleSamples,
  latLonToVec3,
  normalizeLon,
  shortestLonDelta,
  spreadCoincidentSphericalMarkers,
  sunVector,
  type OrbitState,
  type Vec3,
} from "./projection";
import {
  ARC_FRAGMENT_SHADER,
  ARC_PARTICLE_FRAGMENT_SHADER,
  ARC_PARTICLE_VERTEX_SHADER,
  ARC_VERTEX_SHADER,
  ATMOSPHERE_FRAGMENT_SHADER,
  ATMOSPHERE_VERTEX_SHADER,
  EARTH_FRAGMENT_SHADER,
  EARTH_VERTEX_SHADER,
  GLOW_HALO_FRAGMENT_SHADER,
  GLOW_HALO_VERTEX_SHADER,
  LAND_DOT_FRAGMENT_SHADER,
  LAND_DOT_VERTEX_SHADER,
  LIGHT_HALO_FRAGMENT_SHADER,
  STARFIELD_FRAGMENT_SHADER,
  STARFIELD_VERTEX_SHADER,
} from "./shaders";
import type { GlobeRenderProfile } from "./tier";

export interface GlobeLabelItem {
  id: string;
  text: string;
  x: number;
  y: number;
  kind: "client" | "gate" | "exit";
  health: MapHealth;
  active: boolean;
}

export interface GlobePublicLayersInput {
  atlas?: AtlasData | null;
  tor?: TorData | null;
  ooni?: OONIData | null;
  radar?: RadarData | null;
}

export interface GlobeEngineCallbacks {
  onHover?: (hit: { id: string; x: number; y: number } | null) => void;
  onSelect?: (id: string) => void;
  onLabels?: (labels: GlobeLabelItem[]) => void;
  onPerf?: (perf: { fps: number | null; firstFrameMs: number | null }) => void;
  onContextLost?: () => void;
  onContextRestored?: () => void;
  onTextureError?: (message: string) => void;
}

export interface GlobeSceneInput {
  /** 城市级场景模型（聚焦 / 近距展开） */
  scene: GeoMapScene;
  /** 国家级聚合场景模型（默认远距概览，防面条弧线） */
  countryScene: GeoMapScene;
  store: LiveStore;
  colors: GeoThemeColors;
  profile: GlobeRenderProfile;
  dayNightEnabled: boolean;
  publicLayers?: GlobePublicLayersInput;
  focusKey: string | null;
  selectedKey: string | null;
  initialLon: number;
}

interface PickTarget {
  id: string;
  kind: "client" | "gate" | "exit";
  label: string;
  health: MapHealth;
  priority: number;
  worldPos: THREE.Vector3;
  screen: { x: number; y: number };
  radiusPx: number;
  visible: boolean;
}

interface ParticleTrack {
  points: Vec3[];
  speed: number;
  phaseOffset: number;
}

interface PulseTrack {
  worldPos: THREE.Vector3;
  normal: THREE.Vector3;
  baseScale: number;
  phase: number;
  speed: number;
  color: THREE.Color;
}

const GLOBE_RADIUS = 1;
const MAX_ARC_LIFT = 0.17; // 封顶约 0.17R：弧线贴着大气层走，长弧中段不会飘到地球轮廓外
const WORLD_TOPO = worldAtlas as unknown as Topology<{ countries: GeometryCollection }>;
const WORLD_COUNTRIES_FC = feature(WORLD_TOPO, WORLD_TOPO.objects.countries);

function disposeMaterial(mat: THREE.Material | THREE.Material[]) {
  if (Array.isArray(mat)) {
    for (const m of mat) m.dispose();
  } else {
    mat.dispose();
  }
}

function disposeObjectTree(root: THREE.Object3D) {
  root.traverse((obj) => {
    const anyObj = obj as THREE.Mesh & THREE.Line & THREE.Points;
    if (anyObj.geometry) {
      anyObj.geometry.dispose();
    }
    if (anyObj.material) {
      disposeMaterial(anyObj.material);
    }
  });
}

function parseColor(css: string, fallback: string): THREE.Color {
  try {
    return new THREE.Color(css || fallback);
  } catch {
    return new THREE.Color(fallback);
  }
}

function easeOutCubic(t: number): number {
  return 1 - Math.pow(1 - t, 3);
}

/** 离屏 canvas 栅格化 world-atlas countries-110m 掩码（只算一次，逐点 O(1) 查表 <5ms） */
let cachedLandMask: { w: number; h: number; data: Uint8Array } | null = null;
function getLandMask(): { w: number; h: number; data: Uint8Array } | null {
  if (cachedLandMask) return cachedLandMask;
  if (typeof document === "undefined") return null;
  const w = 512;
  const h = 256;
  const cv = document.createElement("canvas");
  cv.width = w;
  cv.height = h;
  const ctx = cv.getContext("2d", { willReadFrequently: true });
  if (!ctx) return null;
  ctx.fillStyle = "#000";
  ctx.fillRect(0, 0, w, h);
  ctx.fillStyle = "#fff";
  const proj = geoEquirectangular().fitExtent([[0, 0], [w, h]], { type: "Sphere" });
  const path = geoPath(proj, ctx);
  ctx.beginPath();
  path(WORLD_COUNTRIES_FC);
  ctx.fill();
  const img = ctx.getImageData(0, 0, w, h).data;
  const data = new Uint8Array(w * h);
  for (let i = 0; i < w * h; i++) {
    data[i] = img[i * 4] > 96 ? 1 : 0;
  }
  cachedLandMask = { w, h, data };
  return cachedLandMask;
}

function isOnLand(mask: { w: number; h: number; data: Uint8Array }, lat: number, lon: number): boolean {
  const u = (lon + 180) / 360;
  const v = (90 - lat) / 180;
  const x = Math.max(0, Math.min(mask.w - 1, Math.floor(u * mask.w)));
  const y = Math.max(0, Math.min(mask.h - 1, Math.floor(v * mask.h)));
  return mask.data[y * mask.w + x] === 1;
}

/** 构造球面国界线顶点缓冲 */
let cachedBorderPositions: Float32Array | null = null;
function getCountryBorderPositions(radius: number): Float32Array {
  if (cachedBorderPositions && Math.abs(radius - 1.0025) < 1e-4) {
    return cachedBorderPositions;
  }
  const borders = mesh(WORLD_TOPO, WORLD_TOPO.objects.countries, (a, b) => a !== b);
  const coords: number[] = [];
  const pushLine = (ring: number[][]) => {
    for (let i = 0; i < ring.length - 1; i++) {
      const a = ring[i];
      const b = ring[i + 1];
      if (!a || !b || a.length < 2 || b.length < 2) continue;
      if (Math.abs(a[0] - b[0]) > 180) continue;
      const va = latLonToVec3(a[1], a[0], radius);
      const vb = latLonToVec3(b[1], b[0], radius);
      if (!va || !vb) continue;
      coords.push(va.x, va.y, va.z, vb.x, vb.y, vb.z);
    }
  };
  if (borders.type === "MultiLineString") {
    for (const line of borders.coordinates) pushLine(line as number[][]);
  }
  const arr = new Float32Array(coords);
  if (Math.abs(radius - 1.0025) < 1e-4) cachedBorderPositions = arr;
  return arr;
}

function buildGraticulePositions(radius: number, stepDeg = 30): Float32Array {
  const coords: number[] = [];
  for (let lat = -60; lat <= 60; lat += stepDeg) {
    for (let lon = -180; lon < 180; lon += 6) {
      const a = latLonToVec3(lat, lon, radius);
      const b = latLonToVec3(lat, lon + 6, radius);
      if (a && b) coords.push(a.x, a.y, a.z, b.x, b.y, b.z);
    }
  }
  for (let lon = -180; lon < 180; lon += stepDeg) {
    for (let lat = -78; lat < 78; lat += 6) {
      const a = latLonToVec3(lat, lon, radius);
      const b = latLonToVec3(lat + 6, lon, radius);
      if (a && b) coords.push(a.x, a.y, a.z, b.x, b.y, b.z);
    }
  }
  return new Float32Array(coords);
}

function buildLightShadowTexture(): THREE.CanvasTexture | null {
  if (typeof document === "undefined") return null;
  const size = 256;
  const cv = document.createElement("canvas");
  cv.width = size;
  cv.height = size;
  const ctx = cv.getContext("2d");
  if (!ctx) return null;
  const grad = ctx.createRadialGradient(size / 2, size / 2, size * 0.06, size / 2, size / 2, size * 0.5);
  grad.addColorStop(0, "rgba(28, 48, 92, 0.24)");
  grad.addColorStop(0.5, "rgba(28, 48, 92, 0.09)");
  grad.addColorStop(1, "rgba(28, 48, 92, 0.0)");
  ctx.fillStyle = grad;
  ctx.fillRect(0, 0, size, size);
  const tex = new THREE.CanvasTexture(cv);
  tex.needsUpdate = true;
  return tex;
}

function buildGlowRingTexture(): THREE.CanvasTexture | null {
  if (typeof document === "undefined") return null;
  const size = 64;
  const cv = document.createElement("canvas");
  cv.width = size;
  cv.height = size;
  const ctx = cv.getContext("2d");
  if (!ctx) return null;
  const half = size / 2;
  const g = ctx.createRadialGradient(half, half, half * 0.42, half, half, half);
  g.addColorStop(0, "rgba(255,255,255,0)");
  g.addColorStop(0.45, "rgba(255,255,255,0.45)");
  g.addColorStop(0.68, "rgba(255,255,255,1)");
  g.addColorStop(0.86, "rgba(255,255,255,0.38)");
  g.addColorStop(1, "rgba(255,255,255,0)");
  ctx.fillStyle = g;
  ctx.fillRect(0, 0, size, size);
  const tex = new THREE.CanvasTexture(cv);
  tex.needsUpdate = true;
  return tex;
}

function buildSpriteTexture(): THREE.CanvasTexture | null {
  if (typeof document === "undefined") return null;
  const size = 64;
  const cv = document.createElement("canvas");
  cv.width = size;
  cv.height = size;
  const ctx = cv.getContext("2d");
  if (!ctx) return null;
  const g = ctx.createRadialGradient(size / 2, size / 2, 0, size / 2, size / 2, size / 2);
  g.addColorStop(0, "rgba(255,255,255,1)");
  g.addColorStop(0.35, "rgba(225,232,255,0.65)");
  g.addColorStop(1, "rgba(180,196,255,0)");
  ctx.fillStyle = g;
  ctx.fillRect(0, 0, size, size);
  const tex = new THREE.CanvasTexture(cv);
  tex.needsUpdate = true;
  return tex;
}

function mulberry32(seed: number) {
  let a = seed >>> 0;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function pickHealthColor(h: MapHealth, colors: GeoThemeColors, out: THREE.Color): THREE.Color {
  if (h === "bad") return out.set(colors.bad || "#ff8f8f");
  if (h === "warn") return out.set(colors.warn || "#f1bd69");
  if (h === "ok") return out.set(colors.ok || "#5fd39b");
  return out.set(colors.ink3 || "#868b95");
}

/** 实例网格按与视线的夹角淡出：转到球缘的光柱、信标与脉冲环不再像毛刺一样戳出轮廓 */
function withLimbFade<T extends THREE.Material>(mat: T, lo = 0.16, hi = 0.5): T {
  mat.onBeforeCompile = (shader) => {
    shader.vertexShader = shader.vertexShader
      .replace("#include <common>", "#include <common>\nvarying vec3 vLimbWorld;")
      .replace(
        "#include <project_vertex>",
        `#include <project_vertex>
  vec4 limbPos = vec4(transformed, 1.0);
  #ifdef USE_INSTANCING
    limbPos = instanceMatrix * limbPos;
  #endif
  vLimbWorld = (modelMatrix * limbPos).xyz;`,
      );
    shader.fragmentShader = shader.fragmentShader
      .replace("#include <common>", "#include <common>\nvarying vec3 vLimbWorld;")
      .replace(
        "#include <alphatest_fragment>",
        `diffuseColor.a *= smoothstep(${lo.toFixed(3)}, ${hi.toFixed(3)}, dot(normalize(vLimbWorld), normalize(cameraPosition)));
  #include <alphatest_fragment>`,
      );
  };
  mat.customProgramCacheKey = () => `limb-fade-${lo}-${hi}`;
  return mat;
}

function computeRestDistance(width: number, height: number): number {
  const aspect = height > 0 ? width / height : 1.6;
  if (aspect < 1.05) return 4.45;
  if (aspect < 1.25) return 3.95;
  return GLOBE_BASE_DISTANCE;
}

/** 合批推送一段曲线顶点到 LineSegments 缓冲（支持实线与步进虚线，alpha 交由弧线着色器与背面淡出统一合成） */
function pushArcSegments(
  pts: readonly Vec3[],
  color: THREE.Color,
  alpha: number,
  dashed: boolean,
  outPos: number[],
  outCol: number[],
  outAlpha: number[],
) {
  const r = color.r;
  const g = color.g;
  const b = color.b;
  for (let i = 0; i < pts.length - 1; i++) {
    if (dashed && i % 3 !== 0) continue;
    const a = pts[i];
    const bPt = pts[i + 1];
    outPos.push(a.x, a.y, a.z, bPt.x, bPt.y, bPt.z);
    outCol.push(r, g, b, r, g, b);
    outAlpha.push(alpha, alpha);
  }
}

/** 构造 OONI 等距柱状国家着色纹理（无记录国家透明，低覆盖降低透明度） */
function buildOoniTexture(data: OONIData, dark: boolean): THREE.CanvasTexture | null {
  if (typeof document === "undefined") return null;
  const rates = buildOoniCountryRates(data);
  if (rates.size === 0) return null;
  const w = 1024;
  const h = 512;
  const cv = document.createElement("canvas");
  cv.width = w;
  cv.height = h;
  const ctx = cv.getContext("2d");
  if (!ctx) return null;
  ctx.clearRect(0, 0, w, h);

  const proj = geoEquirectangular().fitExtent([[0, 0], [w, h]], { type: "Sphere" });
  const path = geoPath(proj, ctx);

  for (const feat of WORLD_COUNTRIES_FC.features) {
    const cc = numericIdToAlpha2(feat.id);
    if (!cc) continue;
    const entry = rates.get(cc);
    if (!entry) continue;
    const rate = entry.rate;
    // 绿(低异常) → 琥珀(中异常) → 红(高封锁)
    let fill: string;
    const alphaBase = entry.lowCoverageOnly ? 0.34 : 0.72;
    if (rate >= 0.45) {
      fill = dark ? `rgba(238, 95, 95, ${alphaBase})` : `rgba(204, 48, 54, ${alphaBase})`;
    } else if (rate >= 0.16) {
      fill = dark ? `rgba(241, 189, 105, ${alphaBase})` : `rgba(217, 134, 18, ${alphaBase})`;
    } else {
      fill = dark ? `rgba(74, 199, 145, ${alphaBase * 0.72})` : `rgba(26, 138, 86, ${alphaBase * 0.65})`;
    }
    ctx.beginPath();
    path(feat);
    ctx.fillStyle = fill;
    ctx.fill();
  }

  const tex = new THREE.CanvasTexture(cv);
  tex.colorSpace = THREE.SRGBColorSpace;
  tex.wrapS = THREE.RepeatWrapping;
  tex.wrapT = THREE.ClampToEdgeWrapping;
  tex.needsUpdate = true;
  return tex;
}

export class GlobeEngine {
  private readonly canvas: HTMLCanvasElement;
  private readonly callbacks: GlobeEngineCallbacks;
  private renderer: THREE.WebGLRenderer;
  private scene: THREE.Scene;
  private camera: THREE.PerspectiveCamera;

  private earthMesh: THREE.Mesh<THREE.SphereGeometry, THREE.ShaderMaterial>;
  private graticuleLines: THREE.LineSegments<THREE.BufferGeometry, THREE.LineBasicMaterial>;
  private borderLines: THREE.LineSegments<THREE.BufferGeometry, THREE.LineBasicMaterial>;
  private landPoints: THREE.Points<THREE.BufferGeometry, THREE.ShaderMaterial> | null = null;
  private atmoInner: THREE.Mesh<THREE.SphereGeometry, THREE.ShaderMaterial>;
  private atmoOuter: THREE.Mesh<THREE.SphereGeometry, THREE.ShaderMaterial>;
  private contourRing: THREE.LineLoop<THREE.BufferGeometry, THREE.LineBasicMaterial>;
  private lightShadow: THREE.Mesh<THREE.PlaneGeometry, THREE.MeshBasicMaterial>;
  private starfield: THREE.Points<THREE.BufferGeometry, THREE.ShaderMaterial>;
  private dataGroup: THREE.Group;
  private hoverGroup: THREE.Group;
  private publicLayerGroup: THREE.Group;

  private dayTexture: THREE.Texture | null = null;
  private nightTexture: THREE.Texture | null = null;
  private ooniTexture: THREE.CanvasTexture | null = null;
  private shadowTexture: THREE.CanvasTexture | null = null;
  private particleSpriteTex: THREE.CanvasTexture | null = null;
  private glowRingTex: THREE.CanvasTexture | null = null;
  private texturesLoaded = { day: false, night: false };

  private profile: GlobeRenderProfile;
  private colors: GeoThemeColors;
  private dayNightEnabled = true;
  private cityScene: GeoMapScene | null = null;
  private countryScene: GeoMapScene | null = null;
  private activeDetailMode: "country" | "city" = "country";
  private currentStore: LiveStore | null = null;
  private publicLayers: GlobePublicLayersInput = {};
  private focusKey: string | null = null;
  private selectedKey: string | null = null;
  private hoverKey: string | null = null;

  private pickTargets: PickTarget[] = [];
  private pickGrid: SpatialGrid<PickTarget> | null = null;
  private pickGridDirty = true;
  private particleTracks: ParticleTrack[] = [];
  private particleMesh: THREE.Points<THREE.BufferGeometry, THREE.ShaderMaterial> | null = null;
  private pulseTracks: PulseTrack[] = [];
  private pulseMesh: THREE.InstancedMesh | null = null;

  private width = 640;
  private height = 433;
  private restDistance = GLOBE_BASE_DISTANCE;
  private orbit: OrbitState = { lat: 24, lon: 105, distance: GLOBE_BASE_DISTANCE };
  private velocity = { dLat: 0, dLon: 0 };
  private flyAnim: {
    startMs: number;
    durationMs: number;
    from: OrbitState;
    to: OrbitState;
    dLon: number;
  } | null = null;
  private introDone = false;
  private paused = false;
  private contextLost = false;
  private disposed = false;
  private dirty = true;
  private rafId = 0;
  private lastTickMs = 0;
  private lastRenderMs = 0;
  private lastInteractionMs = 0;
  private lastSunUpdateMs = 0;
  private lastLabelEmitMs = 0;
  private simTimeSec = 0;
  private lastLabelsSignature = "";
  private frameTimes: number[] = [];
  private firstFrameReported = false;
  private createdAtMs = performance.now();
  private sunDir = new THREE.Vector3(1, 0.25, 0.4).normalize();
  private keyDir = new THREE.Vector3(-0.4, 0.55, 0.75).normalize();
  private landDensityBuilt: string | null = null;
  private hoverRingMesh: THREE.Mesh<THREE.RingGeometry, THREE.MeshBasicMaterial> | null = null;

  // 复用临时对象，彻底消除热路径 GC
  private tmpMat = new THREE.Matrix4();
  private tmpQuat = new THREE.Quaternion();
  private tmpScale = new THREE.Vector3();
  private tmpUp = new THREE.Vector3(0, 1, 0);
  private tmpVec = new THREE.Vector3();
  private tmpVec2 = new THREE.Vector3();
  private tmpCamDir = new THREE.Vector3();
  private tmpProj = new THREE.Vector3();
  private tmpColor = new THREE.Color();
  private tmpAccent = new THREE.Color();
  private tmpAccentText = new THREE.Color();
  private tmpOk = new THREE.Color();
  private tmpWarn = new THREE.Color();
  private tmpBad = new THREE.Color();
  private tmpStale = new THREE.Color();
  private tmpWork = new THREE.Color();

  private pointers = new Map<number, { x: number; y: number }>();
  private dragState: {
    startX: number;
    startY: number;
    lastX: number;
    lastY: number;
    lastTime: number;
    moved: boolean;
    pinchDist?: number;
  } | null = null;

  constructor(
    canvas: HTMLCanvasElement,
    initial: GlobeSceneInput,
    width: number,
    height: number,
    callbacks: GlobeEngineCallbacks = {},
  ) {
    this.canvas = canvas;
    this.callbacks = callbacks;
    this.profile = initial.profile;
    this.colors = initial.colors;
    this.dayNightEnabled = initial.dayNightEnabled;
    this.publicLayers = initial.publicLayers ?? {};
    this.width = Math.max(40, width);
    this.height = Math.max(40, height);
    this.restDistance = computeRestDistance(this.width, this.height);
    this.orbit = {
      lat: 23,
      lon: normalizeLon(initial.initialLon) ?? 105,
      distance: this.restDistance,
    };
    this.focusKey = initial.focusKey;
    this.selectedKey = initial.selectedKey;

    const renderer = new THREE.WebGLRenderer({
      canvas,
      alpha: false,
      antialias: initial.profile.antialias,
      powerPreference: "default",
      preserveDrawingBuffer: false,
    });
    renderer.outputColorSpace = THREE.SRGBColorSpace;
    // 风格化配色直接按设计值输出，不经过色调映射压暗与去饱和
    renderer.toneMapping = THREE.NoToneMapping;
    renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, initial.profile.dprCap));
    renderer.setSize(this.width, this.height, false);
    this.renderer = renderer;

    this.scene = new THREE.Scene();
    this.camera = new THREE.PerspectiveCamera(38, this.width / this.height, 0.1, 100);

    // 1. 地球主体
    const earthGeo = new THREE.SphereGeometry(GLOBE_RADIUS, 64, 42);
    const sun = sunVector(new Date());
    this.sunDir.set(sun.x, sun.y, sun.z).normalize();
    const earthMat = new THREE.ShaderMaterial({
      vertexShader: EARTH_VERTEX_SHADER,
      fragmentShader: EARTH_FRAGMENT_SHADER,
      uniforms: {
        uDayMap: { value: null },
        uNightMap: { value: null },
        uOoniMap: { value: null },
        uSunDir: { value: this.sunDir.clone() },
        uKeyDir: { value: this.keyDir.clone() },
        uOceanDeep: { value: new THREE.Color() },
        uOceanLift: { value: new THREE.Color() },
        uLandFill: { value: new THREE.Color() },
        uRimColor: { value: new THREE.Color() },
        uCityColor: { value: new THREE.Color("#ffc47a") },
        uRimMix: { value: 0.5 },
        uNightShade: { value: 0.4 },
        uNightBoost: { value: 1 },
        uHasTextures: { value: 0 },
        uHasOoni: { value: 0 },
        uDayNight: { value: 1 },
      },
    });
    this.earthMesh = new THREE.Mesh(earthGeo, earthMat);
    this.scene.add(this.earthMesh);

    // 2. 经纬网与国界线
    const gratGeo = new THREE.BufferGeometry();
    gratGeo.setAttribute("position", new THREE.BufferAttribute(buildGraticulePositions(GLOBE_RADIUS * 1.0015), 3));
    this.graticuleLines = new THREE.LineSegments(
      gratGeo,
      new THREE.LineBasicMaterial({ color: "#8fa2d6", transparent: true, opacity: 0.08 }),
    );
    this.scene.add(this.graticuleLines);

    const borderGeo = new THREE.BufferGeometry();
    borderGeo.setAttribute("position", new THREE.BufferAttribute(getCountryBorderPositions(GLOBE_RADIUS * 1.0025), 3));
    this.borderLines = new THREE.LineSegments(
      borderGeo,
      new THREE.LineBasicMaterial({ color: "#a7b1ff", transparent: true, opacity: 0.24 }),
    );
    this.scene.add(this.borderLines);

    // 3. 大气壳（内层 + 外层）与 lite 档 1px 轮廓环
    const atmoInnerGeo = new THREE.SphereGeometry(GLOBE_RADIUS * 1.03, 56, 36);
    this.atmoInner = new THREE.Mesh(
      atmoInnerGeo,
      new THREE.ShaderMaterial({
        vertexShader: ATMOSPHERE_VERTEX_SHADER,
        fragmentShader: ATMOSPHERE_FRAGMENT_SHADER,
        uniforms: {
          uColor: { value: new THREE.Color("#7f96ff") },
          uSunDir: { value: this.sunDir.clone() },
          uIntensity: { value: 0.68 },
          uPower: { value: 2.8 },
          uSunBias: { value: 0.12 },
          uEdge: { value: Math.sqrt(1 - 1 / (1.03 * 1.03)) },
        },
        side: THREE.BackSide,
        blending: THREE.AdditiveBlending,
        transparent: true,
        depthWrite: false,
      }),
    );
    this.scene.add(this.atmoInner);

    const atmoOuterGeo = new THREE.SphereGeometry(GLOBE_RADIUS * 1.135, 56, 36);
    this.atmoOuter = new THREE.Mesh(
      atmoOuterGeo,
      new THREE.ShaderMaterial({
        vertexShader: ATMOSPHERE_VERTEX_SHADER,
        fragmentShader: ATMOSPHERE_FRAGMENT_SHADER,
        uniforms: {
          uColor: { value: new THREE.Color("#5268df") },
          uSunDir: { value: this.sunDir.clone() },
          uIntensity: { value: 0.9 },
          uPower: { value: 3.4 },
          uSunBias: { value: 0.18 },
          uEdge: { value: Math.sqrt(1 - 1 / (1.135 * 1.135)) },
        },
        side: THREE.BackSide,
        blending: THREE.AdditiveBlending,
        transparent: true,
        depthWrite: false,
      }),
    );
    this.scene.add(this.atmoOuter);

    const ringPts: THREE.Vector3[] = [];
    const ringSegs = 96;
    for (let i = 0; i < ringSegs; i++) {
      const a = (i / ringSegs) * Math.PI * 2;
      ringPts.push(new THREE.Vector3(Math.cos(a) * GLOBE_RADIUS * 1.015, Math.sin(a) * GLOBE_RADIUS * 1.015, 0));
    }
    this.contourRing = new THREE.LineLoop(
      new THREE.BufferGeometry().setFromPoints(ringPts),
      new THREE.LineBasicMaterial({ color: "#4f5bd5", transparent: true, opacity: 0.35 }),
    );
    this.scene.add(this.contourRing);

    // 4. 亮色悬浮投影盘
    this.shadowTexture = buildLightShadowTexture();
    this.lightShadow = new THREE.Mesh(
      new THREE.PlaneGeometry(GLOBE_RADIUS * 2.4, GLOBE_RADIUS * 0.92),
      new THREE.MeshBasicMaterial({
        map: this.shadowTexture,
        transparent: true,
        depthWrite: false,
        opacity: 0.88,
      }),
    );
    this.scene.add(this.lightShadow);

    // 5. 星空
    this.starfield = this.createStarfield();
    this.scene.add(this.starfield);

    // 6. 公开数据图层、业务数据层与轻量悬停高亮层
    this.publicLayerGroup = new THREE.Group();
    this.scene.add(this.publicLayerGroup);

    this.dataGroup = new THREE.Group();
    this.scene.add(this.dataGroup);

    this.hoverGroup = new THREE.Group();
    const hGeo = new THREE.RingGeometry(0.022, 0.032, 24);
    hGeo.rotateX(-Math.PI / 2);
    this.hoverRingMesh = new THREE.Mesh(
      hGeo,
      new THREE.MeshBasicMaterial({
        color: "#6c78e8",
        transparent: true,
        opacity: 0.9,
        side: THREE.DoubleSide,
        depthWrite: false,
      }),
    );
    this.hoverRingMesh.visible = false;
    this.hoverGroup.add(this.hoverRingMesh);
    this.scene.add(this.hoverGroup);

    this.particleSpriteTex = buildSpriteTexture();
    this.glowRingTex = buildGlowRingTexture();

    this.applyVisualConfig();
    this.rebuildLandPoints();
    this.syncCamera();
    this.updateSceneData(initial.scene, initial.countryScene, initial.store, initial.focusKey, initial.selectedKey);
    this.updatePublicLayers(this.publicLayers);
    this.loadTextures();
    this.bindEvents();

    // 首帧 shader 预热
    try {
      this.renderer.compile(this.scene, this.camera);
    } catch {
      // 无头环境可能抛出非致命告警
    }

    if (this.profile.introDollyMs > 0) {
      const startDist = Math.min(GLOBE_MAX_DISTANCE, this.restDistance * 1.32);
      this.orbit.distance = startDist;
      this.flyAnim = {
        startMs: performance.now(),
        durationMs: this.profile.introDollyMs,
        from: { ...this.orbit },
        to: { ...this.orbit, distance: this.restDistance },
        dLon: 0,
      };
      this.introDone = true;
    }

    this.renderFrame(performance.now());
    this.scheduleLoop();
  }

  private createStarfield(): THREE.Points<THREE.BufferGeometry, THREE.ShaderMaterial> {
    const count = 820;
    const positions = new Float32Array(count * 3);
    const sizes = new Float32Array(count);
    const phases = new Float32Array(count);
    const rand = mulberry32(20261222);
    for (let i = 0; i < count; i++) {
      const u = rand();
      const v = rand();
      const theta = 2 * Math.PI * u;
      const phi = Math.acos(2 * v - 1);
      const r = 10 + rand() * 18;
      positions[i * 3] = r * Math.sin(phi) * Math.cos(theta);
      positions[i * 3 + 1] = r * Math.cos(phi);
      positions[i * 3 + 2] = r * Math.sin(phi) * Math.sin(theta);
      sizes[i] = 1.2 + Math.pow(rand(), 2.4) * 3.0;
      phases[i] = rand() * Math.PI * 2;
    }
    const geo = new THREE.BufferGeometry();
    geo.setAttribute("position", new THREE.BufferAttribute(positions, 3));
    geo.setAttribute("aSize", new THREE.BufferAttribute(sizes, 1));
    geo.setAttribute("aPhase", new THREE.BufferAttribute(phases, 1));
    const mat = new THREE.ShaderMaterial({
      vertexShader: STARFIELD_VERTEX_SHADER,
      fragmentShader: STARFIELD_FRAGMENT_SHADER,
      uniforms: {
        uTime: { value: 0 },
        uDrift: { value: 1 },
        uPixelRatio: { value: Math.min(window.devicePixelRatio || 1, this.profile.dprCap) },
        uColor: { value: new THREE.Color("#cfd8ff") },
        uOpacity: { value: 0.72 },
      },
      transparent: true,
      depthWrite: false,
      blending: THREE.AdditiveBlending,
    });
    return new THREE.Points(geo, mat);
  }

  private loadTextures() {
    const loader = new THREE.TextureLoader();
    const maxAniso = Math.min(4, this.renderer.capabilities.getMaxAnisotropy());

    loader.load(
      dayTextureUrl,
      (tex) => {
        if (this.disposed) {
          tex.dispose();
          return;
        }
        tex.colorSpace = THREE.SRGBColorSpace;
        tex.anisotropy = maxAniso;
        tex.wrapS = THREE.RepeatWrapping;
        tex.wrapT = THREE.ClampToEdgeWrapping;
        this.dayTexture = tex;
        this.texturesLoaded.day = true;
        this.earthMesh.material.uniforms.uDayMap.value = tex;
        this.syncTextureReady();
      },
      undefined,
      () => {
        if (!this.disposed) this.callbacks.onTextureError?.("白天底图加载失败");
      },
    );

    loader.load(
      nightTextureUrl,
      (tex) => {
        if (this.disposed) {
          tex.dispose();
          return;
        }
        tex.colorSpace = THREE.SRGBColorSpace;
        tex.anisotropy = maxAniso;
        tex.wrapS = THREE.RepeatWrapping;
        tex.wrapT = THREE.ClampToEdgeWrapping;
        this.nightTexture = tex;
        this.texturesLoaded.night = true;
        this.earthMesh.material.uniforms.uNightMap.value = tex;
        this.syncTextureReady();
      },
      undefined,
      () => {
        if (!this.disposed) this.callbacks.onTextureError?.("夜光底图加载失败");
      },
    );
  }

  private syncTextureReady() {
    if (this.texturesLoaded.day && this.texturesLoaded.night) {
      this.earthMesh.material.uniforms.uHasTextures.value = 1;
      this.requestRender();
    } else if (this.texturesLoaded.day) {
      this.earthMesh.material.uniforms.uNightMap.value = this.dayTexture;
      this.earthMesh.material.uniforms.uHasTextures.value = 1;
      this.requestRender();
    }
  }

  private rebuildLandPoints() {
    const want = this.profile.landDensity;
    if (this.landDensityBuilt === want && this.landPoints) return;
    this.landDensityBuilt = want;

    if (this.landPoints) {
      this.scene.remove(this.landPoints);
      this.landPoints.geometry.dispose();
      this.landPoints.material.dispose();
      this.landPoints = null;
    }

    const verts: number[] = [];
    const r = GLOBE_RADIUS * 1.0038;
    if (want === "low") {
      for (const [lat, lon] of landDots) {
        const p = latLonToVec3(lat, lon, r);
        if (p) verts.push(p.x, p.y, p.z);
      }
    } else {
      const mask = getLandMask();
      const target = this.profile.landTargetDots;
      const samples = fibonacciSpherePoints(target);
      for (const pt of samples) {
        if (mask && !isOnLand(mask, pt.lat, pt.lon)) continue;
        const p = latLonToVec3(pt.lat, pt.lon, r);
        if (p) verts.push(p.x, p.y, p.z);
      }
    }

    const geo = new THREE.BufferGeometry();
    geo.setAttribute("position", new THREE.BufferAttribute(new Float32Array(verts), 3));
    const mat = new THREE.ShaderMaterial({
      vertexShader: LAND_DOT_VERTEX_SHADER,
      fragmentShader: LAND_DOT_FRAGMENT_SHADER,
      uniforms: {
        uSize: { value: 0.7 },
        uPixelRatio: { value: Math.min(window.devicePixelRatio || 1, this.profile.dprCap) },
        uKeyDir: { value: this.keyDir.clone() },
        uColor: { value: new THREE.Color() },
        uOpacity: { value: 0.6 },
      },
      transparent: true,
      depthWrite: false,
    });
    this.landPoints = new THREE.Points(geo, mat);
    this.scene.add(this.landPoints);
    this.applyVisualConfig();
  }

  private applyVisualConfig() {
    const dark = this.colors.dark;
    this.scene.background = dark
      ? parseColor(this.colors.base, "#07090f")
      : new THREE.Color("#eff2f8");

    const eu = this.earthMesh.material.uniforms;
    const useDayNight = this.dayNightEnabled && this.profile.dayNight !== "off";
    eu.uDayNight.value = useDayNight ? 1 : 0;
    if (dark) {
      eu.uOceanDeep.value.set("#02040b");
      eu.uOceanLift.value.set("#0a1534");
      eu.uLandFill.value.set("#14224d");
      eu.uRimColor.value.set("#6f86ff");
      eu.uRimMix.value = 0.34;
      eu.uNightShade.value = 0.42;
      eu.uNightBoost.value = 1.15;
    } else {
      eu.uOceanDeep.value.set("#dce3f3");
      eu.uOceanLift.value.set("#ffffff");
      eu.uLandFill.value.set("#c9d2ef");
      eu.uRimColor.value.copy(parseColor(this.colors.accent, "#4f5bd5"));
      eu.uRimMix.value = 0.3;
      eu.uNightShade.value = 0.09;
      eu.uNightBoost.value = 0;
    }

    this.graticuleLines.material.color.set(dark ? "#889ce0" : "#4f5bd5");
    this.graticuleLines.material.opacity = dark ? 0.05 : 0.06;

    this.borderLines.material.color.set(dark ? "#8fa0ff" : "#3a47a8");
    this.borderLines.material.opacity = dark ? 0.16 : 0.2;

    if (this.landPoints) {
      const low = this.profile.landDensity === "low";
      const lu = this.landPoints.material.uniforms;
      lu.uColor.value.set(dark ? "#8fa4ff" : "#3442b8");
      lu.uOpacity.value = low ? (dark ? 0.7 : 0.62) : dark ? 0.62 : 0.5;
      lu.uSize.value = low ? 1.2 : this.profile.landDensity === "medium" ? 0.9 : 0.78;
      lu.uPixelRatio.value = Math.min(window.devicePixelRatio || 1, this.profile.dprCap);
    }

    const atmoMode = this.profile.atmosphere;
    if (dark) {
      this.atmoInner.visible = atmoMode === "dual";
      this.atmoOuter.visible = atmoMode === "dual" || atmoMode === "single";
      this.contourRing.visible = atmoMode === "contour";
      this.atmoInner.material.fragmentShader = ATMOSPHERE_FRAGMENT_SHADER;
      this.atmoOuter.material.fragmentShader = ATMOSPHERE_FRAGMENT_SHADER;
      this.atmoInner.material.blending = THREE.AdditiveBlending;
      this.atmoOuter.material.blending = THREE.AdditiveBlending;
      this.atmoInner.material.uniforms.uIntensity.value = atmoMode === "dual" ? 0.42 : 0.34;
      this.atmoInner.material.uniforms.uPower.value = 1.6;
      this.atmoOuter.material.uniforms.uColor.value.set("#4a63f0");
      this.atmoOuter.material.uniforms.uIntensity.value = atmoMode === "dual" ? 0.62 : 0.46;
      this.atmoOuter.material.uniforms.uPower.value = 2.6;
      this.atmoInner.material.needsUpdate = true;
      this.atmoOuter.material.needsUpdate = true;
    } else {
      // 亮色模式：极薄清晰的靛蓝边缘光晕，杜绝宽灰雾
      this.atmoInner.visible = false;
      this.atmoOuter.visible = atmoMode !== "contour";
      this.contourRing.visible = atmoMode === "contour";
      this.atmoOuter.material.fragmentShader = LIGHT_HALO_FRAGMENT_SHADER;
      this.atmoOuter.material.blending = THREE.NormalBlending;
      this.atmoOuter.material.uniforms.uColor.value.copy(parseColor(this.colors.accent, "#4f5bd5"));
      this.atmoOuter.material.uniforms.uIntensity.value = 0.13;
      this.atmoOuter.material.uniforms.uPower.value = 3.8;
      this.atmoOuter.material.needsUpdate = true;
    }
    this.contourRing.material.color.copy(parseColor(dark ? "#7b8cff" : this.colors.accent, "#4f5bd5"));
    this.contourRing.material.opacity = dark ? 0.42 : 0.34;

    this.lightShadow.visible = !dark;

    const showStars = dark && this.profile.starfield !== "off";
    this.starfield.visible = showStars;
    this.starfield.material.uniforms.uDrift.value = this.profile.starfield === "drift" ? 1 : 0;
    this.starfield.material.uniforms.uOpacity.value = this.profile.starfield === "drift" ? 0.78 : 0.45;
    this.starfield.material.uniforms.uPixelRatio.value = Math.min(window.devicePixelRatio || 1, this.profile.dprCap);

    if (this.hoverRingMesh) {
      this.hoverRingMesh.material.color.copy(parseColor(this.colors.accentText, dark ? "#a7b1ff" : "#3d49c1"));
    }

    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, this.profile.dprCap));
    this.renderer.setSize(this.width, this.height, false);
    if (this.particleMesh) {
      this.particleMesh.material.uniforms.uPixelRatio.value = Math.min(window.devicePixelRatio || 1, this.profile.dprCap);
    }
  }

  public updateConfig(next: {
    colors: GeoThemeColors;
    profile: GlobeRenderProfile;
    dayNightEnabled: boolean;
  }) {
    if (this.disposed) return;
    const prevTier = this.profile.tier;
    const prevDark = this.colors.dark;
    this.colors = next.colors;
    this.profile = next.profile;
    this.dayNightEnabled = next.dayNightEnabled;

    this.applyVisualConfig();
    this.rebuildLandPoints();

    if (prevTier !== next.profile.tier || prevDark !== next.colors.dark) {
      this.rebuildActiveDataLayer();
      this.updatePublicLayers(this.publicLayers);
      if (!this.profile.inertia) {
        this.velocity.dLat = 0;
        this.velocity.dLon = 0;
      }
      if (this.profile.frameMode === "demand") {
        this.flyAnim = null;
      }
    }

    if (this.profile.dayNight === "static") {
      const s = sunVector(new Date());
      this.sunDir.set(s.x, s.y, s.z).normalize();
      this.syncSunUniforms();
    }

    this.dirty = true;
    this.renderFrame(performance.now());
    this.scheduleLoop();
  }

  private syncSunUniforms() {
    this.earthMesh.material.uniforms.uSunDir.value.copy(this.sunDir);
    this.atmoInner.material.uniforms.uSunDir.value.copy(this.sunDir);
    this.atmoOuter.material.uniforms.uSunDir.value.copy(this.sunDir);
  }

  private desiredDetailMode(): "country" | "city" {
    if (this.focusKey || this.selectedKey) return "city";
    const zoomK = cameraDistanceToZoomK(this.orbit.distance) ?? 1;
    return zoomK >= CITY_ZOOM_THRESHOLD ? "city" : "country";
  }

  private currentActiveScene(): GeoMapScene | null {
    return this.activeDetailMode === "city" ? this.cityScene : (this.countryScene ?? this.cityScene);
  }

  public updateSceneData(
    cityScene: GeoMapScene,
    countryScene: GeoMapScene,
    store: LiveStore,
    focusKey: string | null,
    selectedKey: string | null,
  ) {
    if (this.disposed) return;
    const prevFocus = this.focusKey;
    this.cityScene = cityScene;
    this.countryScene = countryScene;
    this.currentStore = store;
    this.focusKey = focusKey;
    this.selectedKey = selectedKey;
    this.activeDetailMode = this.desiredDetailMode();

    if (this.profile.dayNight === "static") {
      const s = sunVector(new Date());
      this.sunDir.set(s.x, s.y, s.z).normalize();
      this.syncSunUniforms();
    }

    this.rebuildActiveDataLayer();

    if (focusKey && focusKey !== prevFocus) {
      this.flyToKey(focusKey);
    } else if (!focusKey && prevFocus) {
      this.resetView(this.orbit.lon);
    }

    this.dirty = true;
    this.pickGridDirty = true;
    this.emitLabels(true);
    this.requestRender();
  }

  public updateLiveTick(store: LiveStore) {
    if (this.disposed || !this.cityScene) return;
    this.currentStore = store;
    this.rebuildActiveDataLayer();
    this.requestRender();
  }

  public updatePublicLayers(layers: GlobePublicLayersInput) {
    if (this.disposed) return;
    this.publicLayers = layers;
    while (this.publicLayerGroup.children.length > 0) {
      const child = this.publicLayerGroup.children[0];
      this.publicLayerGroup.remove(child);
      disposeObjectTree(child);
    }

    // 1. OONI 国家封锁率着色（等距柱状贴图叠加）
    if (this.ooniTexture) {
      this.ooniTexture.dispose();
      this.ooniTexture = null;
    }
    if (layers.ooni) {
      const tex = buildOoniTexture(layers.ooni, this.colors.dark);
      if (tex) {
        this.ooniTexture = tex;
        this.earthMesh.material.uniforms.uOoniMap.value = tex;
        this.earthMesh.material.uniforms.uHasOoni.value = 1;
      } else {
        this.earthMesh.material.uniforms.uHasOoni.value = 0;
      }
    } else {
      this.earthMesh.material.uniforms.uHasOoni.value = 0;
    }

    const dark = this.colors.dark;

    // 2. RIPE Atlas 探针点阵热度（单个 Points + 顶点色）
    if (layers.atlas) {
      const pts = normalizeAtlasPoints(layers.atlas);
      if (pts.length > 0) {
        const pos = new Float32Array(pts.length * 3);
        const col = new Float32Array(pts.length * 3);
        const cLow = parseColor(dark ? "#4b9eff" : "#2563eb", "#2563eb");
        const cHigh = parseColor(dark ? "#5fd39b" : "#0d9488", "#0d9488");
        const cAnchor = parseColor(dark ? "#f1bd69" : "#d97706", "#d97706");
        for (let i = 0; i < pts.length; i++) {
          const p = pts[i];
          const v = latLonToVec3(p.lat, p.lon, GLOBE_RADIUS * 1.008);
          if (!v) continue;
          pos[i * 3] = v.x;
          pos[i * 3 + 1] = v.y;
          pos[i * 3 + 2] = v.z;
          if (p.anchor_count > 0) {
            this.tmpColor.copy(cAnchor);
          } else {
            const t = Math.min(1, Math.log10(1 + p.count) / 2.2);
            this.tmpColor.copy(cLow).lerp(cHigh, t);
          }
          col[i * 3] = this.tmpColor.r;
          col[i * 3 + 1] = this.tmpColor.g;
          col[i * 3 + 2] = this.tmpColor.b;
        }
        const geo = new THREE.BufferGeometry();
        geo.setAttribute("position", new THREE.BufferAttribute(pos, 3));
        geo.setAttribute("color", new THREE.BufferAttribute(col, 3));
        const mat = new THREE.PointsMaterial({
          size: dark ? 0.026 : 0.022,
          map: this.particleSpriteTex,
          vertexColors: true,
          transparent: true,
          opacity: dark ? 0.85 : 0.75,
          depthWrite: false,
          blending: dark ? THREE.AdditiveBlending : THREE.NormalBlending,
        });
        this.publicLayerGroup.add(new THREE.Points(geo, mat));
      }
    }

    // 3. Tor 国家中继密度光柱（国家质心 InstancedMesh）
    if (layers.tor) {
      const rows = normalizeTorCountries(layers.tor);
      const valid: { pos: THREE.Vector3; normal: THREE.Vector3; h: number; bwT: number }[] = [];
      let maxRelays = 1;
      let maxBw = 1;
      for (const r of rows) {
        if (r.relays > maxRelays) maxRelays = r.relays;
        if (r.bandwidth_bps > maxBw) maxBw = r.bandwidth_bps;
      }
      for (const r of rows) {
        const ll = getCountryCentroid(r.cc);
        if (!ll) continue;
        const v = latLonToVec3(ll.lat, ll.lon, GLOBE_RADIUS * 1.004);
        if (!v) continue;
        const normal = new THREE.Vector3(v.x, v.y, v.z).normalize();
        const h = 0.018 + (Math.log10(1 + r.relays) / Math.log10(1 + maxRelays)) * 0.14;
        const bwT = Math.min(1, Math.log10(1 + r.bandwidth_bps) / Math.log10(1 + maxBw));
        valid.push({ pos: new THREE.Vector3(v.x, v.y, v.z), normal, h, bwT });
      }
      if (valid.length > 0) {
        const geo = new THREE.CylinderGeometry(0.004, 0.01, 1, 6);
        geo.translate(0, 0.5, 0);
        const mat = new THREE.MeshBasicMaterial({ color: "#ffffff", transparent: true, opacity: dark ? 0.78 : 0.72 });
        const inst = new THREE.InstancedMesh(geo, mat, valid.length);
        const cLow = parseColor(dark ? "#7c5cbf" : "#6d48b8", "#7c5cbf");
        const cHigh = parseColor(dark ? "#c7a6ff" : "#8b5cf6", "#c7a6ff");
        valid.forEach((it, idx) => {
          this.tmpQuat.setFromUnitVectors(this.tmpUp, it.normal);
          this.tmpScale.set(1, it.h, 1);
          this.tmpMat.compose(it.pos, this.tmpQuat, this.tmpScale);
          inst.setMatrixAt(idx, this.tmpMat);
          this.tmpColor.copy(cLow).lerp(cHigh, it.bwT);
          inst.setColorAt(idx, this.tmpColor);
        });
        inst.instanceMatrix.needsUpdate = true;
        if (inst.instanceColor) inst.instanceColor.needsUpdate = true;
        this.publicLayerGroup.add(inst);
      }
    }

    // 4. Cloudflare Radar 断网与异常标记（国家质心信标）
    if (layers.radar) {
      const markers = buildRadarCountryMarkers(layers.radar);
      const valid: { pos: THREE.Vector3; normal: THREE.Vector3; isOutage: boolean; mag: number }[] = [];
      for (const m of markers) {
        const ll = getCountryCentroid(m.cc);
        if (!ll) continue;
        const v = latLonToVec3(ll.lat, ll.lon, GLOBE_RADIUS * 1.032);
        if (!v) continue;
        valid.push({
          pos: new THREE.Vector3(v.x, v.y, v.z),
          normal: new THREE.Vector3(v.x, v.y, v.z).normalize(),
          isOutage: m.outages > 0,
          mag: Math.min(1.6, 0.9 + (m.outages + m.anomalies) * 0.14),
        });
      }
      if (valid.length > 0) {
        const geo = new THREE.OctahedronGeometry(0.022, 0);
        const mat = new THREE.MeshBasicMaterial({ color: "#ffffff", transparent: true, opacity: 0.92 });
        const inst = new THREE.InstancedMesh(geo, mat, valid.length);
        const cOutage = parseColor(this.colors.bad, "#ff6b6b");
        const cAnomaly = parseColor(this.colors.warn, "#f1bd69");
        valid.forEach((it, idx) => {
          this.tmpQuat.setFromUnitVectors(this.tmpUp, it.normal);
          this.tmpScale.setScalar(it.mag);
          this.tmpMat.compose(it.pos, this.tmpQuat, this.tmpScale);
          inst.setMatrixAt(idx, this.tmpMat);
          inst.setColorAt(idx, it.isOutage ? cOutage : cAnomaly);
        });
        inst.instanceMatrix.needsUpdate = true;
        if (inst.instanceColor) inst.instanceColor.needsUpdate = true;
        this.publicLayerGroup.add(inst);
      }
    }

    this.dirty = true;
    this.requestRender();
  }

  private clearDataGroup() {
    while (this.dataGroup.children.length > 0) {
      const child = this.dataGroup.children[0];
      this.dataGroup.remove(child);
      disposeObjectTree(child);
    }
    this.particleMesh = null;
    this.particleTracks = [];
    this.pulseMesh = null;
    this.pulseTracks = [];
    this.pickTargets = [];
    this.pickGrid = null;
    this.pickGridDirty = true;
  }

  private rebuildActiveDataLayer() {
    const activeScene = this.currentActiveScene();
    if (!activeScene || !this.currentStore) return;
    this.rebuildDataLayer(activeScene, this.currentStore);
  }

  private rebuildDataLayer(sceneData: GeoMapScene, store: LiveStore) {
    this.clearDataGroup();
    const dark = this.colors.dark;
    const fKey = this.focusKey;
    const sKey = this.selectedKey;
    const wall = Date.now();
    const isLite = this.profile.tier === "lite";

    // 读取 --weir-* 语义色（克制不发紫过密）
    this.tmpAccent.copy(parseColor(this.colors.accent, dark ? "#6c78e8" : "#3a4fd1"));
    this.tmpAccentText.copy(parseColor(this.colors.accentText, dark ? "#93a3ff" : "#2f44b8"));
    this.tmpOk.copy(parseColor(this.colors.ok, dark ? "#5fd39b" : "#157f4b"));
    this.tmpWarn.copy(parseColor(this.colors.warn, dark ? "#f1bd69" : "#b46809"));
    this.tmpBad.copy(parseColor(this.colors.bad, dark ? "#ff8f8f" : "#c42c32"));
    this.tmpStale.copy(parseColor(this.colors.ink3, dark ? "#7b808a" : "#6c727f"));

    // 计算重合标记球面切向微偏移（VPS > 出口 > 客户端）
    const markerInputs: { id: string; kind: "gate" | "exit" | "client"; lat: number; lon: number; priority: number }[] = [];
    for (const [id] of sceneData.gateById.entries()) {
      const c = sceneData.coordsByKey.get(`g:${id}`);
      if (c) markerInputs.push({ id: `g:${id}`, kind: "gate", lat: c.lat, lon: c.lon, priority: 100 });
    }
    for (const [id] of sceneData.exitById.entries()) {
      const c = sceneData.coordsByKey.get(`x:${id}`);
      if (c) markerInputs.push({ id: `x:${id}`, kind: "exit", lat: c.lat, lon: c.lon, priority: 70 });
    }
    for (const cl of sceneData.clusters) {
      markerInputs.push({ id: cl.selKey, kind: "client", lat: cl.lat, lon: cl.lon, priority: 50 + Math.min(20, cl.clientCount) });
    }
    const spreadList = spreadCoincidentSphericalMarkers(markerInputs, { thresholdDeg: 0.6, ringStepDeg: 0.65 });
    const spreadCoords = new Map<string, { lat: number; lon: number }>();
    for (const sp of spreadList) {
      spreadCoords.set(sp.id, { lat: sp.offsetLat, lon: sp.offsetLon });
    }

    // 1. 弧线全量合批（实线 / 虚线各 1 个 LineSegments，着色器内按视线夹角平滑淡出背面，NormalBlending 防叠加泛白）
    const solidPos: number[] = [];
    const solidCol: number[] = [];
    const solidAlpha: number[] = [];
    const dashedPos: number[] = [];
    const dashedCol: number[] = [];
    const dashedAlpha: number[] = [];
    const particlePositions: number[] = [];
    const particleColors: number[] = [];
    const glowHaloPositions: number[] = [];
    const glowHaloColors: number[] = [];
    const glowHaloSizes: number[] = [];
    const useGlow = dark && this.profile.glowInDark;
    const dpr = Math.min(window.devicePixelRatio || 1, this.profile.dprCap);

    const arcCount = sceneData.arcs.length;
    const segments = isLite ? 18 : arcCount > 45 ? 24 : 34;

    for (let i = 0; i < arcCount; i++) {
      const a: GeoSceneArc = sceneData.arcs[i];
      const cFrom = spreadCoords.get(a.fromKey) ?? sceneData.coordsByKey.get(a.fromKey);
      const cTo = spreadCoords.get(a.toKey) ?? sceneData.coordsByKey.get(a.toKey);
      if (!cFrom || !cTo) continue;

      const pts = greatCircleSamples(
        { lat: cFrom.lat, lon: cFrom.lon },
        { lat: cTo.lat, lon: cTo.lon },
        {
          radius: GLOBE_RADIUS * 1.004,
          segments,
          bundleIndex: a.bundleIndex,
          bundleCount: a.bundleCount,
          maxLift: MAX_ARC_LIFT,
        },
      );
      if (!pts || pts.length < 2) continue;

      const { rate: liveRate, stale } = resolveArcLiveState(a, store, wall);
      const strength = rateIntensity(liveRate);
      const isLit = !fKey || a.fromKey === fKey || a.toKey === fKey;
      const dim = Boolean(fKey && !isLit);

      const baseCol = stale
        ? this.tmpStale
        : a.health === "bad"
          ? this.tmpBad
          : a.health === "warn"
            ? this.tmpWarn
            : a.kind === "gate-exit"
              ? this.tmpOk
              : a.kind === "relay" || a.via === "edge"
                ? this.tmpAccentText
                : this.tmpAccent;

      this.tmpWork.copy(baseCol);

      const dashed = stale || a.via === "edge" || a.kind === "relay" || a.unsplit || liveRate === null;
      const alpha = dim
        ? (dark ? 0.06 : 0.08)
        : isLit && fKey
          ? (dark ? 0.90 : 0.88)
          : stale || a.unsplit || liveRate === null
            ? (dark ? 0.12 : 0.1)
            : dark
              ? Math.min(0.46, 0.14 + strength * 0.32)
              : Math.min(0.4, 0.1 + strength * 0.3);

      if (dashed) {
        pushArcSegments(pts, this.tmpWork, alpha, true, dashedPos, dashedCol, dashedAlpha);
      } else {
        pushArcSegments(pts, this.tmpWork, alpha, false, solidPos, solidCol, solidAlpha);
        // 高人数聚合束加一条略低内侧平行线增强粗细层次（严格不突破 MAX_ARC_LIFT 封顶）
        if (a.clientCount >= 12 && !dim) {
          const offsetPts = pts.map((pt) => ({ x: pt.x * 0.996, y: pt.y * 0.996, z: pt.z * 0.996 }));
          pushArcSegments(offsetPts, this.tmpWork, alpha * 0.52, false, solidPos, solidCol, solidAlpha);
        }
      }

      // 粒子严格只在 full 档 + 非 stale + 真实 rate > 0 时生成
      if (this.profile.arcParticles && !stale && liveRate !== null && liveRate > 0 && !dim) {
        const count = arcCount > 45 ? 1 : Math.max(1, Math.min(this.profile.arcParticleMaxPerArc, strength > 0.65 ? 2 : 1));
        const speed = 0.14 + strength * 0.34;
        this.tmpColor.copy(baseCol);
        if (useGlow) this.tmpColor.multiplyScalar(1.32);
        for (let k = 0; k < count; k++) {
          this.particleTracks.push({
            points: pts,
            speed,
            phaseOffset: (i * 0.173 + k / count) % 1,
          });
          particlePositions.push(pts[0].x, pts[0].y, pts[0].z);
          particleColors.push(this.tmpColor.r, this.tmpColor.g, this.tmpColor.b);
        }
      }
    }

    if (solidPos.length > 0) {
      const geo = new THREE.BufferGeometry();
      geo.setAttribute("position", new THREE.BufferAttribute(new Float32Array(solidPos), 3));
      geo.setAttribute("color", new THREE.BufferAttribute(new Float32Array(solidCol), 3));
      geo.setAttribute("aAlpha", new THREE.BufferAttribute(new Float32Array(solidAlpha), 1));
      const mat = new THREE.ShaderMaterial({
        vertexShader: ARC_VERTEX_SHADER,
        fragmentShader: ARC_FRAGMENT_SHADER,
        uniforms: { uOpacity: { value: dark ? 0.95 : 0.92 } },
        vertexColors: true,
        transparent: true,
        blending: THREE.NormalBlending,
        depthWrite: false,
      });
      this.dataGroup.add(new THREE.LineSegments(geo, mat));
    }

    if (dashedPos.length > 0) {
      const geo = new THREE.BufferGeometry();
      geo.setAttribute("position", new THREE.BufferAttribute(new Float32Array(dashedPos), 3));
      geo.setAttribute("color", new THREE.BufferAttribute(new Float32Array(dashedCol), 3));
      geo.setAttribute("aAlpha", new THREE.BufferAttribute(new Float32Array(dashedAlpha), 1));
      const mat = new THREE.ShaderMaterial({
        vertexShader: ARC_VERTEX_SHADER,
        fragmentShader: ARC_FRAGMENT_SHADER,
        uniforms: { uOpacity: { value: dark ? 0.85 : 0.78 } },
        vertexColors: true,
        transparent: true,
        blending: THREE.NormalBlending,
        depthWrite: false,
      });
      this.dataGroup.add(new THREE.LineSegments(geo, mat));
    }

    if (this.particleTracks.length > 0) {
      const pGeo = new THREE.BufferGeometry();
      pGeo.setAttribute("position", new THREE.BufferAttribute(new Float32Array(particlePositions), 3));
      pGeo.setAttribute("color", new THREE.BufferAttribute(new Float32Array(particleColors), 3));
      const pMat = new THREE.ShaderMaterial({
        vertexShader: ARC_PARTICLE_VERTEX_SHADER,
        fragmentShader: ARC_PARTICLE_FRAGMENT_SHADER,
        uniforms: {
          uSize: { value: dark ? 15 : 12 },
          uPixelRatio: { value: dpr },
          uOpacity: { value: dark ? 0.86 : 0.82 },
          uDark: { value: dark ? 1 : 0 },
        },
        vertexColors: true,
        transparent: true,
        depthWrite: false,
        blending: dark ? THREE.AdditiveBlending : THREE.NormalBlending,
      });
      this.particleMesh = new THREE.Points(pGeo, pMat);
      this.dataGroup.add(this.particleMesh);
    }

    // 2. 客户端光柱 + 微珠（InstancedMesh）
    const clientItems: {
      pos: THREE.Vector3;
      normal: THREE.Vector3;
      height: number;
      radius: number;
      color: THREE.Color;
      dim: boolean;
      hot: boolean;
    }[] = [];

    for (const cl of sceneData.clusters) {
      const sp = spreadCoords.get(cl.selKey) ?? { lat: cl.lat, lon: cl.lon };
      const v = latLonToVec3(sp.lat, sp.lon, GLOBE_RADIUS * 1.003);
      if (!v) continue;
      const normal = new THREE.Vector3(v.x, v.y, v.z).normalize();
      const memberLit = isFocusedMember(fKey, cl.selKey, sceneData.clusterByKey, sceneData.arcs);
      const dim = Boolean(fKey && !memberLit);
      const hot = cl.selKey === sKey || cl.selKey === fKey;
      const rateStr = rateIntensity(cl.rate ?? (cl.hasExactRate ? cl.exactRateSum : null));
      const hBase = isLite
        ? 0.016 + Math.min(0.024, Math.log10(cl.clientCount + 1) * 0.012)
        : 0.016 + Math.min(0.07, Math.log10(cl.clientCount + 1) * 0.03 + rateStr * 0.03);
      const col = pickHealthColor(cl.health, this.colors, new THREE.Color());
      if (useGlow && !dim && cl.health !== "unknown") {
        col.multiplyScalar(hot ? 1.38 : 1.14);
        if (hot || cl.health === "bad" || cl.health === "warn") {
          this.tmpVec.set(v.x, v.y, v.z).addScaledVector(normal, hBase * (hot ? 1.25 : 1));
          glowHaloPositions.push(this.tmpVec.x, this.tmpVec.y, this.tmpVec.z);
          this.tmpColor.copy(pickHealthColor(cl.health, this.colors, this.tmpColor));
          glowHaloColors.push(this.tmpColor.r, this.tmpColor.g, this.tmpColor.b);
          glowHaloSizes.push(hot ? 32 : 20);
        }
      }

      clientItems.push({
        pos: new THREE.Vector3(v.x, v.y, v.z),
        normal,
        height: cl.health === "unknown" ? 0.014 : hBase * (hot ? 1.25 : 1),
        radius: 0.0052 + Math.min(0.007, Math.log10(cl.clientCount + 1) * 0.0036),
        color: col,
        dim,
        hot,
      });

      this.pickTargets.push({
        id: cl.selKey,
        kind: "client",
        label: cl.label,
        health: cl.health,
        priority: (hot ? 200 : 50) + Math.min(30, cl.clientCount),
        worldPos: normal.clone().multiplyScalar(GLOBE_RADIUS + hBase * 0.65),
        screen: { x: -999, y: -999 },
        radiusPx: hot ? 18 : 13,
        visible: false,
      });

      if (this.profile.spikePulse && !dim && (cl.health === "bad" || cl.health === "warn" || hot)) {
        this.pulseTracks.push({
          worldPos: normal.clone().multiplyScalar(GLOBE_RADIUS * 1.006),
          normal,
          baseScale: 0.026 + Math.min(0.022, Math.log10(cl.clientCount + 1) * 0.011),
          phase: (cl.lon + 180) / 360,
          speed: cl.health === "bad" ? 1.2 : 0.72,
          color: pickHealthColor(cl.health, this.colors, new THREE.Color()),
        });
      }
    }

    if (clientItems.length > 0) {
      const geo = new THREE.CylinderGeometry(0.28, 0.92, 1, 8);
      geo.translate(0, 0.5, 0);
      const inst = new THREE.InstancedMesh(geo, withLimbFade(new THREE.MeshBasicMaterial({ color: "#ffffff", transparent: true, opacity: 0.9 })), clientItems.length);
      const capGeo = new THREE.SphereGeometry(1, 8, 6);
      const caps = new THREE.InstancedMesh(capGeo, withLimbFade(new THREE.MeshBasicMaterial({ color: "#ffffff", transparent: true, opacity: 0.95 })), clientItems.length);
      clientItems.forEach((it, idx) => {
        this.tmpQuat.setFromUnitVectors(this.tmpUp, it.normal);
        this.tmpScale.set(it.radius, it.height, it.radius);
        this.tmpMat.compose(it.pos, this.tmpQuat, this.tmpScale);
        inst.setMatrixAt(idx, this.tmpMat);
        this.tmpWork.copy(it.color);
        if (it.dim) this.tmpWork.multiplyScalar(0.26);
        inst.setColorAt(idx, this.tmpWork);

        this.tmpVec.copy(it.pos).addScaledVector(it.normal, it.height);
        const cr = it.radius * (it.hot ? 1.35 : 0.95);
        this.tmpQuat.identity();
        this.tmpScale.set(cr, cr, cr);
        this.tmpMat.compose(this.tmpVec, this.tmpQuat, this.tmpScale);
        caps.setMatrixAt(idx, this.tmpMat);
        caps.setColorAt(idx, this.tmpWork);
      });
      inst.instanceMatrix.needsUpdate = true;
      if (inst.instanceColor) inst.instanceColor.needsUpdate = true;
      caps.instanceMatrix.needsUpdate = true;
      if (caps.instanceColor) caps.instanceColor.needsUpdate = true;
      this.dataGroup.add(inst);
      this.dataGroup.add(caps);
    }

    // 3. VPS 入口方柱
    const gateItems: { pos: THREE.Vector3; normal: THREE.Vector3; height: number; color: THREE.Color; dim: boolean }[] = [];
    for (const [id, g] of sceneData.gateById.entries()) {
      const key = `g:${id}`;
      const coord = spreadCoords.get(key) ?? sceneData.coordsByKey.get(key);
      if (!coord) continue;
      const v = latLonToVec3(coord.lat, coord.lon, GLOBE_RADIUS * 1.003);
      if (!v) continue;
      const normal = new THREE.Vector3(v.x, v.y, v.z).normalize();
      const stale = store.stale(id, wall);
      const h: MapHealth = stale ? "unknown" : !g.online ? "bad" : g.state === "failed" ? "bad" : g.state === "pending" ? "warn" : "ok";
      const memberLit = isFocusedMember(fKey, key, sceneData.clusterByKey, sceneData.arcs);
      const dim = Boolean(fKey && !memberLit);
      const hot = key === sKey || key === fKey;
      const height = isLite ? 0.034 : hot ? 0.105 : 0.078;
      const col = pickHealthColor(h, this.colors, new THREE.Color());
      if (useGlow && !dim && h !== "unknown") {
        col.multiplyScalar(hot ? 1.45 : 1.2);
        this.tmpVec.set(v.x, v.y, v.z).addScaledVector(normal, height);
        glowHaloPositions.push(this.tmpVec.x, this.tmpVec.y, this.tmpVec.z);
        this.tmpColor.copy(pickHealthColor(h, this.colors, this.tmpColor));
        glowHaloColors.push(this.tmpColor.r, this.tmpColor.g, this.tmpColor.b);
        glowHaloSizes.push(hot ? 42 : 30);
      }
      gateItems.push({ pos: new THREE.Vector3(v.x, v.y, v.z), normal, height, color: col, dim });

      this.pickTargets.push({
        id: key,
        kind: "gate",
        label: g.name,
        health: h,
        priority: hot ? 260 : 120,
        worldPos: normal.clone().multiplyScalar(GLOBE_RADIUS + height * 0.7),
        screen: { x: -999, y: -999 },
        radiusPx: 18,
        visible: false,
      });

      if (this.profile.spikePulse && !dim && h !== "unknown") {
        this.pulseTracks.push({
          worldPos: normal.clone().multiplyScalar(GLOBE_RADIUS * 1.006),
          normal,
          baseScale: 0.054,
          phase: (id * 0.31) % 1,
          speed: h === "bad" ? 1.35 : 0.58,
          color: pickHealthColor(h, this.colors, new THREE.Color()),
        });
      }
    }
    if (gateItems.length > 0) {
      const geo = new THREE.BoxGeometry(0.0105, 1, 0.0105);
      geo.translate(0, 0.5, 0);
      const inst = new THREE.InstancedMesh(geo, withLimbFade(new THREE.MeshBasicMaterial({ color: "#ffffff", transparent: true, opacity: 0.96 })), gateItems.length);
      gateItems.forEach((it, idx) => {
        this.tmpQuat.setFromUnitVectors(this.tmpUp, it.normal);
        this.tmpScale.set(1, it.height, 1);
        this.tmpMat.compose(it.pos, this.tmpQuat, this.tmpScale);
        inst.setMatrixAt(idx, this.tmpMat);
        this.tmpWork.copy(it.color);
        if (it.dim) this.tmpWork.multiplyScalar(0.28);
        inst.setColorAt(idx, this.tmpWork);
      });
      inst.instanceMatrix.needsUpdate = true;
      if (inst.instanceColor) inst.instanceColor.needsUpdate = true;
      this.dataGroup.add(inst);
    }

    // 4. 出口菱形信标
    const exitItems: { pos: THREE.Vector3; normal: THREE.Vector3; color: THREE.Color; dim: boolean; hot: boolean }[] = [];
    for (const [id, x] of sceneData.exitById.entries()) {
      const key = `x:${id}`;
      const coord = spreadCoords.get(key) ?? sceneData.coordsByKey.get(key);
      if (!coord) continue;
      const v = latLonToVec3(coord.lat, coord.lon, GLOBE_RADIUS * 1.003);
      if (!v) continue;
      const normal = new THREE.Vector3(v.x, v.y, v.z).normalize();
      const failed = (x.bindings ?? []).some((b) => b.status === "failed") || x.probe?.ok === false;
      const h: MapHealth = failed ? "bad" : "ok";
      const memberLit = isFocusedMember(fKey, key, sceneData.clusterByKey, sceneData.arcs);
      const dim = Boolean(fKey && !memberLit);
      const hot = key === sKey || key === fKey;
      const col = (failed ? this.tmpBad : this.tmpAccentText).clone();
      if (useGlow && !dim) {
        col.multiplyScalar(hot ? 1.42 : 1.18);
        this.tmpVec.set(v.x, v.y, v.z).addScaledVector(normal, isLite ? 0.025 : 0.055);
        glowHaloPositions.push(this.tmpVec.x, this.tmpVec.y, this.tmpVec.z);
        this.tmpColor.copy(failed ? this.tmpBad : this.tmpAccentText);
        glowHaloColors.push(this.tmpColor.r, this.tmpColor.g, this.tmpColor.b);
        glowHaloSizes.push(hot ? 34 : 24);
      }
      exitItems.push({ pos: new THREE.Vector3(v.x, v.y, v.z), normal, color: col, dim, hot });

      this.pickTargets.push({
        id: key,
        kind: "exit",
        label: x.label,
        health: h,
        priority: hot ? 230 : 88,
        worldPos: normal.clone().multiplyScalar(GLOBE_RADIUS + 0.055),
        screen: { x: -999, y: -999 },
        radiusPx: 15,
        visible: false,
      });
    }
    if (exitItems.length > 0) {
      const geo = new THREE.OctahedronGeometry(0.017, 0);
      const inst = new THREE.InstancedMesh(geo, withLimbFade(new THREE.MeshBasicMaterial({ color: "#ffffff", transparent: true, opacity: 0.94 })), exitItems.length);
      exitItems.forEach((it, idx) => {
        this.tmpVec.copy(it.pos).addScaledVector(it.normal, isLite ? 0.025 : 0.055);
        this.tmpQuat.setFromUnitVectors(this.tmpUp, it.normal);
        const sc = it.hot ? 1.35 : 1;
        this.tmpScale.set(sc, sc * 1.25, sc);
        this.tmpMat.compose(this.tmpVec, this.tmpQuat, this.tmpScale);
        inst.setMatrixAt(idx, this.tmpMat);
        this.tmpWork.copy(it.color);
        if (it.dim) this.tmpWork.multiplyScalar(0.28);
        inst.setColorAt(idx, this.tmpWork);
      });
      inst.instanceMatrix.needsUpdate = true;
      if (inst.instanceColor) inst.instanceColor.needsUpdate = true;
      this.dataGroup.add(inst);
    }

    // 5. 脉冲底环（仅 full 档，暗色配柔光环贴图 + AdditiveBlending 模拟辉光）
    if (this.pulseTracks.length > 0) {
      const ringGeo = useGlow ? new THREE.PlaneGeometry(2.15, 2.15) : new THREE.RingGeometry(0.88, 1.0, 40);
      ringGeo.rotateX(-Math.PI / 2);
      const ringMat = withLimbFade(new THREE.MeshBasicMaterial({
        color: "#ffffff",
        map: useGlow ? this.glowRingTex : null,
        transparent: true,
        opacity: dark ? 0.72 : 0.3,
        side: THREE.DoubleSide,
        depthWrite: false,
        blending: dark ? THREE.AdditiveBlending : THREE.NormalBlending,
      }));
      const pulseInst = new THREE.InstancedMesh(ringGeo, ringMat, this.pulseTracks.length);
      this.pulseTracks.forEach((pt, idx) => {
        this.tmpQuat.setFromUnitVectors(this.tmpUp, pt.normal);
        this.tmpScale.setScalar(pt.baseScale);
        this.tmpMat.compose(pt.worldPos, this.tmpQuat, this.tmpScale);
        pulseInst.setMatrixAt(idx, this.tmpMat);
        pulseInst.setColorAt(idx, pt.color);
      });
      pulseInst.instanceMatrix.needsUpdate = true;
      if (pulseInst.instanceColor) pulseInst.instanceColor.needsUpdate = true;
      this.pulseMesh = pulseInst;
      this.dataGroup.add(pulseInst);
    }

    // 6. 单 pass 加法柔光晕（替代全屏 Bloom 后处理，仅 1 个 draw call）
    if (glowHaloPositions.length > 0) {
      const hGeo = new THREE.BufferGeometry();
      hGeo.setAttribute("position", new THREE.BufferAttribute(new Float32Array(glowHaloPositions), 3));
      hGeo.setAttribute("color", new THREE.BufferAttribute(new Float32Array(glowHaloColors), 3));
      hGeo.setAttribute("aSize", new THREE.BufferAttribute(new Float32Array(glowHaloSizes), 1));
      const hMat = new THREE.ShaderMaterial({
        vertexShader: GLOW_HALO_VERTEX_SHADER,
        fragmentShader: GLOW_HALO_FRAGMENT_SHADER,
        uniforms: {
          uPixelRatio: { value: dpr },
          uOpacity: { value: 0.48 },
        },
        vertexColors: true,
        transparent: true,
        depthWrite: false,
        blending: THREE.AdditiveBlending,
      });
      this.dataGroup.add(new THREE.Points(hGeo, hMat));
    }

    this.updateHoverHighlight();
    this.pickGridDirty = true;
  }

  /** 轻量更新 hover 高亮环（不重建整个场景） */
  private updateHoverHighlight() {
    if (!this.hoverRingMesh) return;
    if (!this.hoverKey) {
      this.hoverRingMesh.visible = false;
      return;
    }
    const target = this.pickTargets.find((t) => t.id === this.hoverKey);
    if (!target) {
      this.hoverRingMesh.visible = false;
      return;
    }
    this.tmpVec.copy(target.worldPos).normalize();
    this.hoverRingMesh.position.copy(this.tmpVec).multiplyScalar(GLOBE_RADIUS * 1.008);
    this.hoverRingMesh.quaternion.setFromUnitVectors(this.tmpUp, this.tmpVec);
    this.hoverRingMesh.scale.setScalar(target.kind === "gate" ? 1.5 : target.kind === "exit" ? 1.25 : 1.0);
    this.hoverRingMesh.visible = true;
  }

  private rebuildPickGrid() {
    this.pickGridDirty = false;
    this.tmpCamDir.copy(this.camera.position).normalize();
    const visibleItems: PickTarget[] = [];
    for (const t of this.pickTargets) {
      this.tmpVec.copy(t.worldPos).normalize();
      if (this.tmpVec.dot(this.tmpCamDir) < -0.02) {
        t.visible = false;
        continue;
      }
      this.tmpProj.copy(t.worldPos).project(this.camera);
      if (this.tmpProj.z < -1 || this.tmpProj.z > 1) {
        t.visible = false;
        continue;
      }
      t.screen.x = (this.tmpProj.x * 0.5 + 0.5) * this.width;
      t.screen.y = (-this.tmpProj.y * 0.5 + 0.5) * this.height;
      t.visible = true;
      visibleItems.push(t);
    }
    this.pickGrid = new SpatialGrid(visibleItems, 44);
  }

  public resize(width: number, height: number) {
    if (this.disposed) return;
    const w = Math.max(40, Math.floor(width));
    const h = Math.max(40, Math.floor(height));
    if (w === this.width && h === this.height) return;
    this.width = w;
    this.height = h;
    this.restDistance = computeRestDistance(w, h);
    this.camera.aspect = w / h;
    this.camera.updateProjectionMatrix();
    this.renderer.setSize(w, h, false);
    this.pickGridDirty = true;
    this.dirty = true;
    this.emitLabels(true);
    this.requestRender();
  }

  public setPaused(paused: boolean) {
    if (this.paused === paused || this.disposed) return;
    this.paused = paused;
    if (paused) {
      this.stopLoop();
    } else {
      this.lastTickMs = performance.now();
      this.dirty = true;
      this.scheduleLoop();
    }
  }

  public zoomBy(factor: number) {
    if (this.disposed || !Number.isFinite(factor) || factor <= 0) return;
    const targetDist = Math.max(GLOBE_MIN_DISTANCE, Math.min(GLOBE_MAX_DISTANCE, this.orbit.distance / factor));
    this.startOrbitTransition({ ...this.orbit, distance: targetDist });
  }

  public resetView(centerLon?: number) {
    const targetLon = normalizeLon(centerLon ?? this.orbit.lon) ?? 105;
    this.startOrbitTransition({ lat: 23, lon: targetLon, distance: this.restDistance });
  }

  public flyToKey(key: string) {
    const coord =
      this.cityScene?.coordsByKey.get(key) ?? this.countryScene?.coordsByKey.get(key);
    if (!coord) return;
    const dist = coord.kind === "gate" ? 2.1 : 2.28;
    const target = cameraTargetForLatLon(coord.lat, coord.lon, dist);
    if (target) this.startOrbitTransition(target);
  }

  private startOrbitTransition(target: OrbitState) {
    this.lastInteractionMs = performance.now();
    this.velocity.dLat = 0;
    this.velocity.dLon = 0;
    const dur = this.profile.cameraFlyMs;
    if (dur <= 0) {
      this.flyAnim = null;
      this.orbit = { ...target };
      this.syncCamera();
      this.checkDetailModeSwitch();
      this.dirty = true;
      this.emitLabels(true);
      this.requestRender();
      return;
    }
    const dLon = shortestLonDelta(this.orbit.lon, target.lon) ?? 0;
    this.flyAnim = {
      startMs: performance.now(),
      durationMs: dur,
      from: { ...this.orbit },
      to: { ...target },
      dLon,
    };
    this.scheduleLoop();
  }

  private checkDetailModeSwitch() {
    const want = this.desiredDetailMode();
    if (want !== this.activeDetailMode) {
      this.activeDetailMode = want;
      this.rebuildActiveDataLayer();
    }
  }

  private syncCamera() {
    const pos = cameraPositionFromOrbit(this.orbit);
    if (!pos) return;
    this.camera.position.set(pos.x, pos.y, pos.z);
    this.camera.lookAt(0, 0, 0);
    this.pickGridDirty = true;

    // 主光固定在相机左上方：画面任何朝向都有一致的立体明暗
    this.tmpCamDir.copy(this.camera.position).normalize();
    const kRight = this.tmpVec.set(0, 1, 0).cross(this.tmpCamDir).normalize();
    const kUp = this.tmpVec2.copy(this.tmpCamDir).cross(kRight).normalize();
    this.keyDir.copy(this.tmpCamDir).multiplyScalar(0.78).addScaledVector(kUp, 0.52).addScaledVector(kRight, -0.5).normalize();
    this.earthMesh.material.uniforms.uKeyDir.value.copy(this.keyDir);
    if (this.landPoints) this.landPoints.material.uniforms.uKeyDir.value.copy(this.keyDir);

    this.contourRing.lookAt(this.camera.position);
    if (this.lightShadow.visible) {
      this.tmpCamDir.copy(this.camera.position).normalize();
      const right = this.tmpVec.set(0, 1, 0).cross(this.camera.position).normalize();
      const up = this.tmpVec2.copy(this.tmpCamDir).cross(right).normalize();
      this.lightShadow.position
        .copy(up)
        .multiplyScalar(-1.05)
        .addScaledVector(this.tmpCamDir, -0.58);
      this.lightShadow.lookAt(this.camera.position);
    }
  }

  private updateAnimatedProps(nowMs: number, dtSec: number) {
    this.simTimeSec += dtSec;

    if (this.profile.dayNight === "realtime" && nowMs - this.lastSunUpdateMs > 15_000) {
      this.lastSunUpdateMs = nowMs;
      const s = sunVector(new Date());
      this.sunDir.set(s.x, s.y, s.z).normalize();
      this.syncSunUniforms();
    }

    if (this.starfield.visible && this.profile.starfield === "drift") {
      this.starfield.material.uniforms.uTime.value = this.simTimeSec;
      this.starfield.rotation.y = this.simTimeSec * 0.008;
    }

    if (this.particleMesh && this.particleTracks.length > 0 && this.profile.arcParticles) {
      const attr = this.particleMesh.geometry.getAttribute("position") as THREE.BufferAttribute;
      const arr = attr.array as Float32Array;
      for (let i = 0; i < this.particleTracks.length; i++) {
        const tr = this.particleTracks[i];
        const phase = (this.simTimeSec * tr.speed + tr.phaseOffset) % 1;
        const maxIdx = tr.points.length - 1;
        const fIdx = phase * maxIdx;
        const i0 = Math.floor(fIdx);
        const i1 = Math.min(maxIdx, i0 + 1);
        const frac = fIdx - i0;
        const a = tr.points[i0];
        const b = tr.points[i1];
        arr[i * 3] = a.x + (b.x - a.x) * frac;
        arr[i * 3 + 1] = a.y + (b.y - a.y) * frac;
        arr[i * 3 + 2] = a.z + (b.z - a.z) * frac;
      }
      attr.needsUpdate = true;
    }

    if (this.pulseMesh && this.pulseTracks.length > 0 && this.profile.spikePulse) {
      const boost = this.colors.dark ? 1.4 : 0.92;
      for (let i = 0; i < this.pulseTracks.length; i++) {
        const pt = this.pulseTracks[i];
        const wave = (this.simTimeSec * pt.speed + pt.phase) % 1;
        const sc = pt.baseScale * (0.65 + wave * 2.1);
        const fade = Math.max(0, 1 - wave);
        this.tmpQuat.setFromUnitVectors(this.tmpUp, pt.normal);
        this.tmpScale.set(sc, 1, sc);
        this.tmpMat.compose(pt.worldPos, this.tmpQuat, this.tmpScale);
        this.pulseMesh.setMatrixAt(i, this.tmpMat);
        this.tmpWork.copy(pt.color).multiplyScalar(fade * boost);
        this.pulseMesh.setColorAt(i, this.tmpWork);
      }
      this.pulseMesh.instanceMatrix.needsUpdate = true;
      if (this.pulseMesh.instanceColor) this.pulseMesh.instanceColor.needsUpdate = true;
    }
  }

  private renderFrame(nowMs: number) {
    if (this.disposed || this.contextLost) return;
    this.renderer.render(this.scene, this.camera);

    if (!this.firstFrameReported) {
      this.firstFrameReported = true;
      const firstFrameMs = Math.round((nowMs - this.createdAtMs) * 10) / 10;
      this.callbacks.onPerf?.({ fps: null, firstFrameMs });
    } else if (this.lastRenderMs > 0) {
      const dt = nowMs - this.lastRenderMs;
      if (dt > 0 && dt < 500) {
        this.frameTimes.push(dt);
        if (this.frameTimes.length > 30) this.frameTimes.shift();
        if (this.frameTimes.length % 15 === 0) {
          const avg = this.frameTimes.reduce((s, v) => s + v, 0) / this.frameTimes.length;
          this.callbacks.onPerf?.({ fps: Math.round(1000 / avg), firstFrameMs: null });
        }
      }
    }
    this.lastRenderMs = nowMs;
  }

  private hasActiveMotion(nowMs: number): boolean {
    if (this.flyAnim) return true;
    if (this.profile.inertia && (Math.abs(this.velocity.dLat) > 0.015 || Math.abs(this.velocity.dLon) > 0.015)) {
      return true;
    }
    if (this.profile.continuousAnimation) return true;
    if (this.dirty) return true;
    if (this.profile.autoRotateSpeed > 0 && nowMs - this.lastInteractionMs >= this.profile.autoRotateResumeMs) {
      return true;
    }
    return false;
  }

  private requestRender() {
    if (this.disposed || this.paused || this.contextLost) return;
    this.dirty = true;
    this.scheduleLoop();
  }

  private stopLoop() {
    if (this.rafId) {
      cancelAnimationFrame(this.rafId);
      this.rafId = 0;
    }
  }

  private scheduleLoop() {
    if (this.disposed || this.paused || this.contextLost || this.rafId) return;
    this.rafId = requestAnimationFrame(this.tick);
  }

  private tick = (nowMs: number) => {
    this.rafId = 0;
    if (this.disposed || this.paused || this.contextLost) return;

    if (this.profile.maxFps > 0 && this.lastRenderMs > 0) {
      const minGap = 1000 / this.profile.maxFps;
      if (nowMs - this.lastRenderMs < minGap - 1 && !this.dirty) {
        this.scheduleLoop();
        return;
      }
    }

    const dtSec = this.lastTickMs > 0 ? Math.min(0.1, (nowMs - this.lastTickMs) / 1000) : 0.016;
    this.lastTickMs = nowMs;

    let cameraMoved = false;

    if (this.flyAnim) {
      const t = Math.min(1, (nowMs - this.flyAnim.startMs) / Math.max(1, this.flyAnim.durationMs));
      const e = easeOutCubic(t);
      this.orbit.lat = this.flyAnim.from.lat + (this.flyAnim.to.lat - this.flyAnim.from.lat) * e;
      this.orbit.lon = normalizeLon(this.flyAnim.from.lon + this.flyAnim.dLon * e) ?? this.orbit.lon;
      this.orbit.distance = this.flyAnim.from.distance + (this.flyAnim.to.distance - this.flyAnim.from.distance) * e;
      cameraMoved = true;
      if (t >= 1) this.flyAnim = null;
    } else if (this.pointers.size === 0) {
      if (this.profile.inertia && (Math.abs(this.velocity.dLat) > 0.015 || Math.abs(this.velocity.dLon) > 0.015)) {
        this.orbit.lat = Math.max(-82, Math.min(82, this.orbit.lat + this.velocity.dLat * dtSec * 60));
        this.orbit.lon = normalizeLon(this.orbit.lon + this.velocity.dLon * dtSec * 60) ?? this.orbit.lon;
        const damp = Math.pow(0.91, dtSec * 60);
        this.velocity.dLat *= damp;
        this.velocity.dLon *= damp;
        cameraMoved = true;
      } else {
        this.velocity.dLat = 0;
        this.velocity.dLon = 0;
      }

      if (
        this.profile.autoRotateSpeed > 0 &&
        nowMs - this.lastInteractionMs >= this.profile.autoRotateResumeMs
      ) {
        const degPerSec = this.profile.autoRotateSpeed * (180 / Math.PI);
        this.orbit.lon = normalizeLon(this.orbit.lon + degPerSec * dtSec) ?? this.orbit.lon;
        cameraMoved = true;
      }
    }

    if (cameraMoved) {
      this.syncCamera();
      this.checkDetailModeSwitch();
    }

    if (this.profile.continuousAnimation) {
      this.updateAnimatedProps(nowMs, dtSec);
    }

    this.dirty = false;
    this.renderFrame(nowMs);

    if (cameraMoved && nowMs - this.lastLabelEmitMs > 180) {
      this.emitLabels(false);
    } else if (!cameraMoved && !this.hasActiveMotion(nowMs)) {
      this.emitLabels(true);
    }

    if (this.profile.frameMode === "demand") {
      return;
    }

    if (this.hasActiveMotion(nowMs)) {
      this.scheduleLoop();
    }
  };

  private emitLabels(force: boolean) {
    if (!this.callbacks.onLabels) return;
    const now = performance.now();
    if (!force && now - this.lastLabelEmitMs < 180) return;
    this.lastLabelEmitMs = now;

    this.tmpCamDir.copy(this.camera.position).normalize();
    const candidates: LabelBox[] = [];
    const metaById = new Map<string, { kind: "client" | "gate" | "exit"; health: MapHealth; active: boolean }>();

    for (const t of this.pickTargets) {
      this.tmpVec.copy(t.worldPos).normalize();
      if (this.tmpVec.dot(this.tmpCamDir) < 0.5) continue;
      this.tmpProj.copy(t.worldPos).project(this.camera);
      if (this.tmpProj.z < -1 || this.tmpProj.z > 1) continue;
      const sx = (this.tmpProj.x * 0.5 + 0.5) * this.width;
      const sy = (-this.tmpProj.y * 0.5 + 0.5) * this.height;
      if (sx < 28 || sx > this.width - 54 || sy < 52 || sy > this.height - 28) continue;

      const text = t.label.length > 10 ? `${t.label.slice(0, 9)}…` : t.label;
      const active = t.id === this.focusKey || t.id === this.selectedKey || t.id === this.hoverKey;
      const w = Math.max(36, text.length * 12 + 12);
      candidates.push({
        id: t.id,
        text,
        x: sx - w / 2,
        y: sy - 20,
        w,
        h: 18,
        priority: t.priority,
      });
      metaById.set(t.id, { kind: t.kind, health: t.health, active });
    }

    const kept = cullOverlappingLabels(candidates).slice(0, this.width < 520 ? 6 : 12);
    const items: GlobeLabelItem[] = kept.map((k) => {
      const m = metaById.get(k.id)!;
      return {
        id: k.id,
        text: k.text,
        x: Math.round(k.x + k.w / 2),
        y: Math.round(k.y + k.h / 2),
        kind: m.kind,
        health: m.health,
        active: m.active,
      };
    });
    const sig = items.map((it) => `${it.id}:${Math.round(it.x / 6)}:${Math.round(it.y / 6)}:${it.active ? 1 : 0}`).join("|");
    if (force || sig !== this.lastLabelsSignature) {
      this.lastLabelsSignature = sig;
      this.callbacks.onLabels(items);
    }
  }

  private hitTest(localX: number, localY: number): PickTarget | null {
    if (this.pickGridDirty || !this.pickGrid) {
      this.rebuildPickGrid();
    }
    return this.pickGrid ? this.pickGrid.findNearest(localX, localY, 6) : null;
  }

  private localCoords(e: { clientX: number; clientY: number }) {
    const rect = this.canvas.getBoundingClientRect();
    return { x: e.clientX - rect.left, y: e.clientY - rect.top };
  }

  private onPointerDown = (e: PointerEvent) => {
    this.canvas.setPointerCapture(e.pointerId);
    const p = this.localCoords(e);
    this.pointers.set(e.pointerId, p);
    this.flyAnim = null;
    this.velocity.dLat = 0;
    this.velocity.dLon = 0;
    this.lastInteractionMs = performance.now();
    const pts = [...this.pointers.values()];
    this.dragState = {
      startX: p.x,
      startY: p.y,
      lastX: p.x,
      lastY: p.y,
      lastTime: performance.now(),
      moved: false,
      pinchDist: pts.length === 2 ? Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y) : undefined,
    };
  };

  private onPointerMove = (e: PointerEvent) => {
    const p = this.localCoords(e);
    const d = this.dragState;
    if (this.pointers.has(e.pointerId)) {
      this.pointers.set(e.pointerId, p);
    }

    if (d && this.pointers.size === 2 && d.pinchDist) {
      const pts = [...this.pointers.values()];
      const dist = Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y);
      if (dist > 0) {
        const factor = dist / d.pinchDist;
        this.orbit.distance = Math.max(GLOBE_MIN_DISTANCE, Math.min(GLOBE_MAX_DISTANCE, this.orbit.distance / factor));
        this.syncCamera();
        this.checkDetailModeSwitch();
        this.lastInteractionMs = performance.now();
        d.pinchDist = dist;
        d.moved = true;
        this.emitLabels(false);
        this.requestRender();
      }
      return;
    }

    if (d && this.pointers.size === 1) {
      const dx = p.x - d.lastX;
      const dy = p.y - d.lastY;
      if (Math.hypot(p.x - d.startX, p.y - d.startY) > 4) d.moved = true;
      if (d.moved) {
        const scale = (this.orbit.distance / GLOBE_BASE_DISTANCE) * 0.28;
        const dLon = -dx * scale;
        const dLat = dy * scale;
        this.orbit.lon = normalizeLon(this.orbit.lon + dLon) ?? this.orbit.lon;
        this.orbit.lat = Math.max(-82, Math.min(82, this.orbit.lat + dLat));
        if (this.profile.inertia) {
          const dt = Math.max(12, performance.now() - d.lastTime);
          this.velocity.dLon = (dLon / dt) * 16.6;
          this.velocity.dLat = (dLat / dt) * 16.6;
        }
        d.lastX = p.x;
        d.lastY = p.y;
        d.lastTime = performance.now();
        this.lastInteractionMs = d.lastTime;
        this.syncCamera();
        this.emitLabels(false);
        this.requestRender();
        this.canvas.style.cursor = "grabbing";
        this.callbacks.onHover?.(null);
        return;
      }
    }

    const hit = this.hitTest(p.x, p.y);
    const nextHover = hit?.id ?? null;
    if (nextHover !== this.hoverKey) {
      this.hoverKey = nextHover;
      // 仅更新轻量高亮环，不再重建整个 dataGroup
      this.updateHoverHighlight();
      this.requestRender();
    }
    this.canvas.style.cursor = hit ? "pointer" : "grab";
    this.callbacks.onHover?.(hit ? { id: hit.id, x: p.x, y: p.y } : null);
  };

  private onPointerUp = (e: PointerEvent) => {
    const d = this.dragState;
    this.pointers.delete(e.pointerId);
    if (this.pointers.size > 0) return;
    this.dragState = null;
    this.canvas.style.cursor = "grab";
    this.lastInteractionMs = performance.now();

    if (d && !d.moved) {
      const p = this.localCoords(e);
      const hit = this.hitTest(p.x, p.y);
      if (hit) {
        this.callbacks.onSelect?.(hit.id);
      }
    } else if (this.profile.inertia && this.profile.frameMode !== "demand") {
      this.scheduleLoop();
    }
  };

  private onPointerLeave = () => {
    if (this.hoverKey !== null) {
      this.hoverKey = null;
      this.updateHoverHighlight();
      this.requestRender();
    }
    this.callbacks.onHover?.(null);
  };

  private onWheel = (e: WheelEvent) => {
    e.preventDefault();
    this.flyAnim = null;
    this.lastInteractionMs = performance.now();
    const factor = Math.exp(-e.deltaY * 0.0012);
    this.orbit.distance = Math.max(GLOBE_MIN_DISTANCE, Math.min(GLOBE_MAX_DISTANCE, this.orbit.distance / factor));
    this.syncCamera();
    this.checkDetailModeSwitch();
    this.emitLabels(false);
    this.requestRender();
  };

  private onContextLost = (e: Event) => {
    e.preventDefault();
    this.contextLost = true;
    this.stopLoop();
    this.callbacks.onContextLost?.();
  };

  private onContextRestored = () => {
    this.contextLost = false;
    this.applyVisualConfig();
    this.rebuildActiveDataLayer();
    this.updatePublicLayers(this.publicLayers);
    this.callbacks.onContextRestored?.();
    this.requestRender();
  };

  private bindEvents() {
    this.canvas.addEventListener("pointerdown", this.onPointerDown);
    this.canvas.addEventListener("pointermove", this.onPointerMove);
    this.canvas.addEventListener("pointerup", this.onPointerUp);
    this.canvas.addEventListener("pointercancel", this.onPointerUp);
    this.canvas.addEventListener("pointerleave", this.onPointerLeave);
    this.canvas.addEventListener("wheel", this.onWheel, { passive: false });
    this.canvas.addEventListener("webglcontextlost", this.onContextLost, false);
    this.canvas.addEventListener("webglcontextrestored", this.onContextRestored, false);
  }

  public dispose() {
    if (this.disposed) return;
    this.disposed = true;
    this.stopLoop();

    this.canvas.removeEventListener("pointerdown", this.onPointerDown);
    this.canvas.removeEventListener("pointermove", this.onPointerMove);
    this.canvas.removeEventListener("pointerup", this.onPointerUp);
    this.canvas.removeEventListener("pointercancel", this.onPointerUp);
    this.canvas.removeEventListener("pointerleave", this.onPointerLeave);
    this.canvas.removeEventListener("wheel", this.onWheel);
    this.canvas.removeEventListener("webglcontextlost", this.onContextLost);
    this.canvas.removeEventListener("webglcontextrestored", this.onContextRestored);

    this.clearDataGroup();
    while (this.publicLayerGroup.children.length > 0) {
      const child = this.publicLayerGroup.children[0];
      this.publicLayerGroup.remove(child);
      disposeObjectTree(child);
    }
    disposeObjectTree(this.scene);
    this.dayTexture?.dispose();
    this.nightTexture?.dispose();
    this.ooniTexture?.dispose();
    this.shadowTexture?.dispose();
    this.particleSpriteTex?.dispose();
    this.glowRingTex?.dispose();

    try {
      const gl = this.renderer.getContext();
      gl?.getExtension("WEBGL_lose_context")?.loseContext();
    } catch {
      // 忽略释放阶段异常
    }
    this.renderer.dispose();
    this.canvas.width = 0;
    this.canvas.height = 0;
  }

  public getIntroDone(): boolean {
    return this.introDone;
  }
}

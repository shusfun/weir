// 3D 地球渲染引擎（纯 Three.js，无 React 依赖）。
// 美学架构（极简高对比矢量球体 + 贴面同心双环节点）：
// - 零外部卫星贴图：用 world-atlas/countries-110m.json + topojson-client + d3-geo 在离屏 Canvas 生成高分等距柱状矢量纹理；
//   严格按「海面 → 10° 经纬网 → 陆地填充 → 海岸线 → 国界线」顺序绘制，主题切换只重绘纹理不重建 WebGL 上下文；
// - 贴面同心双环节点：1 个 InstancedMesh + SDF 片元着色器（fwidth 亚像素抗锯齿），无竖直光柱/星空/大气厚雾；
// - 弧线合批为实线/虚线各 1 个 LineSegments，速率缺失/未拆分/中转/中断一律画虚线，不画成实线冒充有数据；
// - 零持续循环呼吸动画：balanced/lite 空闲 0 rAF；full 仅在有真实速率 (>0) 的飞线粒子或过渡/惯性时驱动 rAF；
// - 公开图层：atlas 探针点阵、tor 国家中继贴面圆环、ooni 国家异常率叠加纹理、radar 断网/异常贴面圆环。
import * as THREE from "three";
import { geoEquirectangular, geoGraticule10, geoPath } from "d3-geo";
import { feature, mesh } from "topojson-client";
import type { GeometryCollection, Topology } from "topojson-specification";
import worldAtlas from "world-atlas/countries-110m.json";
import { CITY_ZOOM_THRESHOLD, type MapHealth } from "../../lib/geo-map-model";
import { SpatialGrid } from "../../lib/geo-map-layout";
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
  greatCircleSamples,
  isPointVisibleOnGlobe,
  latLonToVec3,
  normalizeLon,
  selectVisibleGlobeLabels,
  shortestLonDelta,
  spreadCoincidentSphericalMarkers,
  type GlobeLabelCandidate,
  type OrbitState,
  type Vec3,
} from "./projection";
import {
  ARC_FRAGMENT_SHADER,
  ARC_PARTICLE_FRAGMENT_SHADER,
  ARC_PARTICLE_VERTEX_SHADER,
  ARC_VERTEX_SHADER,
  EARTH_FRAGMENT_SHADER,
  EARTH_VERTEX_SHADER,
  NODE_RING_FRAGMENT_SHADER,
  NODE_RING_VERTEX_SHADER,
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
  onZoomChange?: (progressPct: number) => void;
  onContextLost?: () => void;
  onContextRestored?: () => void;
}

export interface GlobeSceneInput {
  /** 城市级场景模型（聚焦 / 近距展开） */
  scene: GeoMapScene;
  /** 国家级聚合场景模型（默认远距概览，防面条弧线） */
  countryScene: GeoMapScene;
  store: LiveStore;
  colors: GeoThemeColors;
  profile: GlobeRenderProfile;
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

interface RingNodeItem {
  pos: THREE.Vector3;
  normal: THREE.Vector3;
  quadRadius: number;
  innerR: number;
  outerR: number;
  ringW: number;
  borderW: number;
  fillColor: THREE.Color;
  ringColor: THREE.Color;
  dim: number;
  nodeType: number; // 0 普通圆/双环, 1 VPS 锚点, 2 未知空心圆
}

const GLOBE_RADIUS = 1;
const MAX_ARC_LIFT = 0.12;
const WORLD_TOPO = worldAtlas as unknown as Topology<{ countries: GeometryCollection }>;
const WORLD_COUNTRIES_FC = feature(WORLD_TOPO, WORLD_TOPO.objects.countries);
const WORLD_BORDERS = mesh(WORLD_TOPO, WORLD_TOPO.objects.countries, (a, b) => a !== b);
const WORLD_GRATICULE = geoGraticule10();

const LOG_ZOOM_SPAN = Math.log(GLOBE_MAX_DISTANCE / GLOBE_MIN_DISTANCE);

export function distanceToZoomProgress(distance: number): number {
  const d = Math.max(GLOBE_MIN_DISTANCE, Math.min(GLOBE_MAX_DISTANCE, distance));
  const raw = (Math.log(GLOBE_MAX_DISTANCE / d) / LOG_ZOOM_SPAN) * 100;
  return Math.max(0, Math.min(100, Math.round(raw)));
}

export function zoomProgressToDistance(progressPct: number): number {
  const p = Math.max(0, Math.min(100, progressPct));
  return GLOBE_MAX_DISTANCE * Math.pow(GLOBE_MIN_DISTANCE / GLOBE_MAX_DISTANCE, p / 100);
}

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

function colorToRgba(c: THREE.Color, alpha: number): string {
  const srgb = { r: 0, g: 0, b: 0 };
  c.getRGB(srgb, THREE.SRGBColorSpace);
  const r = Math.round(Math.max(0, Math.min(1, srgb.r)) * 255);
  const g = Math.round(Math.max(0, Math.min(1, srgb.g)) * 255);
  const b = Math.round(Math.max(0, Math.min(1, srgb.b)) * 255);
  const a = Math.max(0, Math.min(1, alpha));
  return `rgba(${r}, ${g}, ${b}, ${a})`;
}

function easeOutCubic(t: number): number {
  return 1 - Math.pow(1 - t, 3);
}

function pickHealthColor(h: MapHealth, colors: GeoThemeColors, out: THREE.Color): THREE.Color {
  if (h === "bad") return out.copy(parseColor(colors.bad, colors.ink3));
  if (h === "warn") return out.copy(parseColor(colors.warn, colors.ink3));
  if (h === "ok") return out.copy(parseColor(colors.ok, colors.ink3));
  return out.copy(parseColor(colors.ink3, colors.ink2));
}

function computeRestDistance(width: number, height: number): number {
  const aspect = height > 0 ? width / height : 1.6;
  if (aspect < 1.05) return 4.35;
  if (aspect < 1.25) return 3.85;
  return GLOBE_BASE_DISTANCE;
}

/** 构造柔和点贴图（用于 RIPE Atlas 探针点阵） */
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
  g.addColorStop(0.42, "rgba(255,255,255,0.68)");
  g.addColorStop(1, "rgba(255,255,255,0)");
  ctx.fillStyle = g;
  ctx.fillRect(0, 0, size, size);
  const tex = new THREE.CanvasTexture(cv);
  tex.needsUpdate = true;
  return tex;
}

/**
 * 在离屏 Canvas 上绘制程序化矢量等距柱状地球底图。
 * 严格顺序：海面 → 10° 经纬网 → 陆地填充 → 海岸线描边 → 细国界线。
 * 所有颜色均来自 GeoThemeColors（读取 --weir-* CSS 变量）。
 */
function paintVectorGlobeCanvas(canvas: HTMLCanvasElement, colors: GeoThemeColors): {
  oceanColor: THREE.Color;
  landColor: THREE.Color;
  rimColor: THREE.Color;
} {
  const w = canvas.width;
  const h = canvas.height;
  const ctx = canvas.getContext("2d");

  const baseCol = parseColor(colors.base, colors.well);
  const wellCol = parseColor(colors.well, colors.base);
  const panelCol = parseColor(colors.panel, colors.base);
  const inkCol = parseColor(colors.ink, colors.ink2);

  // 暗色：纯黑/深炭海面 + 亮银白陆地 + 极细经纬网 + 细灰国界
  // 亮色：浅灰海面 + 高对比深墨陆地 + 浅经纬网 + 清晰国界
  const oceanColor = colors.dark
    ? baseCol.clone()
    : wellCol.clone().lerp(inkCol, 0.045);
  const landColor = colors.dark
    ? baseCol.clone().lerp(inkCol, 0.96)
    : inkCol.clone();
  const graticuleStyle = colors.dark
    ? colorToRgba(inkCol, 0.16)
    : colorToRgba(inkCol, 0.13);
  const borderStyle = colors.dark
    ? colorToRgba(baseCol, 0.34)
    : colorToRgba(panelCol, 0.36);
  const coastStyle = colors.dark
    ? colorToRgba(landColor, 0.65)
    : colorToRgba(landColor, 0.65);
  const rimColor = colors.dark
    ? inkCol.clone().lerp(baseCol, 0.35)
    : inkCol.clone().lerp(panelCol, 0.42);

  if (!ctx) return { oceanColor, landColor, rimColor };

  ctx.clearRect(0, 0, w, h);
  ctx.fillStyle = colorToRgba(oceanColor, 1);
  ctx.fillRect(0, 0, w, h);

  const proj = geoEquirectangular().fitExtent([[0, 0], [w, h]], { type: "Sphere" });
  const path = geoPath(proj, ctx);

  // 1. 10° 经纬网（画在海面之上、陆地之下，陆地自然遮挡）
  ctx.beginPath();
  path(WORLD_GRATICULE);
  ctx.strokeStyle = graticuleStyle;
  ctx.lineWidth = Math.max(1, w / 2560);
  ctx.stroke();

  // 2. 陆地矢量填充 + 极细海岸线抗锯齿描边
  ctx.beginPath();
  path(WORLD_COUNTRIES_FC);
  ctx.fillStyle = colorToRgba(landColor, 1);
  ctx.fill();
  ctx.strokeStyle = coastStyle;
  ctx.lineWidth = Math.max(0.75, w / 4096);
  ctx.lineJoin = "round";
  ctx.stroke();

  // 3. 国家内部边界线
  ctx.beginPath();
  path(WORLD_BORDERS);
  ctx.strokeStyle = borderStyle;
  ctx.lineWidth = Math.max(1, w / 2400);
  ctx.lineJoin = "round";
  ctx.stroke();

  return { oceanColor, landColor, rimColor };
}

/** 构造 OONI 等距柱状国家着色纹理（无记录国家透明，缺失不着色成 0） */
function buildOoniTexture(data: OONIData, colors: GeoThemeColors): THREE.CanvasTexture | null {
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

  const cOk = parseColor(colors.ok, colors.accent);
  const cWarn = parseColor(colors.warn, colors.accent);
  const cBad = parseColor(colors.bad, colors.accent);

  const proj = geoEquirectangular().fitExtent([[0, 0], [w, h]], { type: "Sphere" });
  const path = geoPath(proj, ctx);

  for (const feat of WORLD_COUNTRIES_FC.features) {
    const cc = numericIdToAlpha2(feat.id);
    if (!cc) continue;
    const entry = rates.get(cc);
    if (!entry) continue;
    const alphaBase = entry.lowCoverageOnly ? 0.34 : 0.72;
    const fillCol = entry.rate >= 0.45 ? cBad : entry.rate >= 0.16 ? cWarn : cOk;
    const fillAlpha = entry.rate >= 0.16 ? alphaBase : alphaBase * 0.7;
    ctx.beginPath();
    path(feat);
    ctx.fillStyle = colorToRgba(fillCol, fillAlpha);
    ctx.fill();
  }

  const tex = new THREE.CanvasTexture(cv);
  tex.colorSpace = THREE.SRGBColorSpace;
  tex.wrapS = THREE.RepeatWrapping;
  tex.wrapT = THREE.ClampToEdgeWrapping;
  tex.needsUpdate = true;
  return tex;
}

/** 合批推送一段曲线顶点到 LineSegments 缓冲（支持实线与步进虚线） */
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
    if (dashed && i % 2 !== 0) continue;
    const a = pts[i];
    const bPt = pts[i + 1];
    outPos.push(a.x, a.y, a.z, bPt.x, bPt.y, bPt.z);
    outCol.push(r, g, b, r, g, b);
    outAlpha.push(alpha, alpha);
  }
}

/** 构建单个贴面同心双环 InstancedMesh（1 个 draw call） */
function createRingNodeMesh(
  items: readonly RingNodeItem[],
  backdropColor: THREE.Color,
  anchorEdgeColor: THREE.Color,
): THREE.InstancedMesh<THREE.PlaneGeometry, THREE.ShaderMaterial> {
  const geo = new THREE.PlaneGeometry(2, 2);
  geo.rotateX(-Math.PI / 2);

  const count = items.length;
  const geomArr = new Float32Array(count * 4);
  const flagsArr = new Float32Array(count * 2);
  const fillArr = new Float32Array(count * 3);
  const ringArr = new Float32Array(count * 3);

  const mat4 = new THREE.Matrix4();
  const quat = new THREE.Quaternion();
  const scale = new THREE.Vector3();
  const up = new THREE.Vector3(0, 1, 0);

  const mat = new THREE.ShaderMaterial({
    vertexShader: NODE_RING_VERTEX_SHADER,
    fragmentShader: NODE_RING_FRAGMENT_SHADER,
    uniforms: {
      uBackdropColor: { value: backdropColor.clone() },
      uAnchorEdgeColor: { value: anchorEdgeColor.clone() },
    },
    transparent: true,
    depthWrite: false,
    side: THREE.DoubleSide,
  });

  const inst = new THREE.InstancedMesh(geo, mat, count);
  inst.frustumCulled = false;

  for (let i = 0; i < count; i++) {
    const it = items[i];
    quat.setFromUnitVectors(up, it.normal);
    scale.set(it.quadRadius, 1, it.quadRadius);
    mat4.compose(it.pos, quat, scale);
    inst.setMatrixAt(i, mat4);

    geomArr[i * 4] = it.innerR;
    geomArr[i * 4 + 1] = it.outerR;
    geomArr[i * 4 + 2] = it.ringW;
    geomArr[i * 4 + 3] = it.borderW;

    flagsArr[i * 2] = it.dim;
    flagsArr[i * 2 + 1] = it.nodeType;

    fillArr[i * 3] = it.fillColor.r;
    fillArr[i * 3 + 1] = it.fillColor.g;
    fillArr[i * 3 + 2] = it.fillColor.b;

    ringArr[i * 3] = it.ringColor.r;
    ringArr[i * 3 + 1] = it.ringColor.g;
    ringArr[i * 3 + 2] = it.ringColor.b;
  }

  geo.setAttribute("aGeom", new THREE.InstancedBufferAttribute(geomArr, 4));
  geo.setAttribute("aFlags", new THREE.InstancedBufferAttribute(flagsArr, 2));
  geo.setAttribute("aFillColor", new THREE.InstancedBufferAttribute(fillArr, 3));
  geo.setAttribute("aRingColor", new THREE.InstancedBufferAttribute(ringArr, 3));
  inst.instanceMatrix.needsUpdate = true;

  return inst;
}

export class GlobeEngine {
  private readonly canvas: HTMLCanvasElement;
  private readonly callbacks: GlobeEngineCallbacks;
  private renderer: THREE.WebGLRenderer;
  private scene: THREE.Scene;
  private camera: THREE.PerspectiveCamera;

  private earthMesh: THREE.Mesh<THREE.SphereGeometry, THREE.ShaderMaterial>;
  private dataGroup: THREE.Group;
  private hoverGroup: THREE.Group;
  private publicLayerGroup: THREE.Group;

  private vectorCanvas: HTMLCanvasElement | null = null;
  private vectorTexture: THREE.CanvasTexture | null = null;
  private vectorTexWidthBuilt = 0;
  private ooniTexture: THREE.CanvasTexture | null = null;
  private particleSpriteTex: THREE.CanvasTexture | null = null;

  private oceanColor = new THREE.Color();
  private landColor = new THREE.Color();

  private profile: GlobeRenderProfile;
  private colors: GeoThemeColors;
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
  private hoverRingMesh: THREE.Mesh<THREE.RingGeometry, THREE.MeshBasicMaterial> | null = null;

  private width = 640;
  private height = 433;
  private restDistance = GLOBE_BASE_DISTANCE;
  private orbit: OrbitState = { lat: 24, lon: 105, distance: GLOBE_BASE_DISTANCE };
  private lastZoomPct = -1;
  private velocity = { dLat: 0, dLon: 0 };
  private flyAnim: {
    startMs: number;
    durationMs: number;
    from: OrbitState;
    to: OrbitState;
    dLon: number;
  } | null = null;
  private paused = false;
  private contextLost = false;
  private disposed = false;
  private dirty = true;
  private rafId = 0;
  private lastTickMs = 0;
  private lastRenderMs = 0;
  private lastLabelEmitMs = 0;
  private simTimeSec = 0;
  private lastLabelsSignature = "";
  private frameTimes: number[] = [];
  private firstFrameReported = false;
  private createdAtMs = performance.now();
  private keyDir = new THREE.Vector3(-0.38, 0.52, 0.76).normalize();

  // 复用临时对象，消除热路径 GC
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
    renderer.toneMapping = THREE.NoToneMapping;
    renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, initial.profile.dprCap));
    renderer.setSize(this.width, this.height, false);
    this.renderer = renderer;

    this.scene = new THREE.Scene();
    this.camera = new THREE.PerspectiveCamera(38, this.width / this.height, 0.1, 100);

    // 1. 高分段矢量球体（边缘圆润无折角）
    const earthGeo = new THREE.SphereGeometry(GLOBE_RADIUS, 96, 64);
    const earthMat = new THREE.ShaderMaterial({
      vertexShader: EARTH_VERTEX_SHADER,
      fragmentShader: EARTH_FRAGMENT_SHADER,
      uniforms: {
        uMapTex: { value: null },
        uOoniMap: { value: null },
        uKeyDir: { value: this.keyDir.clone() },
        uRimColor: { value: new THREE.Color() },
        uRimOpacity: { value: 0.28 },
        uShadeStrength: { value: 0.08 },
        uHasOoni: { value: 0 },
      },
    });
    this.earthMesh = new THREE.Mesh(earthGeo, earthMat);
    this.scene.add(this.earthMesh);

    // 2. 公开图层、业务数据层与悬停高亮环
    this.publicLayerGroup = new THREE.Group();
    this.scene.add(this.publicLayerGroup);

    this.dataGroup = new THREE.Group();
    this.scene.add(this.dataGroup);

    this.hoverGroup = new THREE.Group();
    const hGeo = new THREE.RingGeometry(0.86, 1.0, 36);
    hGeo.rotateX(-Math.PI / 2);
    this.hoverRingMesh = new THREE.Mesh(
      hGeo,
      new THREE.MeshBasicMaterial({
        color: parseColor(this.colors.accentText, this.colors.ink),
        transparent: true,
        opacity: 0.92,
        side: THREE.DoubleSide,
        depthWrite: false,
      }),
    );
    this.hoverRingMesh.visible = false;
    this.hoverGroup.add(this.hoverRingMesh);
    this.scene.add(this.hoverGroup);

    this.particleSpriteTex = buildSpriteTexture();

    this.applyVisualConfig();
    this.syncCamera();
    this.updateSceneData(initial.scene, initial.countryScene, initial.store, initial.focusKey, initial.selectedKey);
    this.updatePublicLayers(this.publicLayers);
    this.bindEvents();

    try {
      this.renderer.compile(this.scene, this.camera);
    } catch {
      // 无头环境可能抛出非致命告警
    }

    if (this.profile.introDollyMs > 0) {
      const startDist = Math.min(GLOBE_MAX_DISTANCE, this.restDistance * 1.18);
      this.orbit.distance = startDist;
      this.flyAnim = {
        startMs: performance.now(),
        durationMs: this.profile.introDollyMs,
        from: { ...this.orbit },
        to: { ...this.orbit, distance: this.restDistance },
        dLon: 0,
      };
    }

    this.emitZoom();
    this.renderFrame(performance.now());
    this.scheduleLoop();
  }

  private ensureVectorTexture() {
    if (typeof document === "undefined") return;
    const maxGpuSize = Math.max(2048, this.renderer.capabilities.maxTextureSize || 4096);
    const wantW = Math.min(this.profile.textureWidth, maxGpuSize);
    const wantH = Math.floor(wantW / 2);

    if (!this.vectorCanvas) {
      this.vectorCanvas = document.createElement("canvas");
    }
    const sizeChanged = this.vectorTexWidthBuilt !== wantW;
    if (sizeChanged) {
      this.vectorCanvas.width = wantW;
      this.vectorCanvas.height = wantH;
      this.vectorTexWidthBuilt = wantW;
    }

    const palette = paintVectorGlobeCanvas(this.vectorCanvas, this.colors);
    this.oceanColor.copy(palette.oceanColor);
    this.landColor.copy(palette.landColor);

    if (!this.vectorTexture || sizeChanged) {
      if (this.vectorTexture) {
        this.vectorTexture.dispose();
      }
      const tex = new THREE.CanvasTexture(this.vectorCanvas);
      tex.colorSpace = THREE.SRGBColorSpace;
      tex.wrapS = THREE.RepeatWrapping;
      tex.wrapT = THREE.ClampToEdgeWrapping;
      tex.minFilter = THREE.LinearMipmapLinearFilter;
      tex.magFilter = THREE.LinearFilter;
      tex.generateMipmaps = true;
      tex.anisotropy = Math.min(8, this.renderer.capabilities.getMaxAnisotropy());
      this.vectorTexture = tex;
      this.earthMesh.material.uniforms.uMapTex.value = tex;
    } else {
      this.vectorTexture.needsUpdate = true;
    }

    const eu = this.earthMesh.material.uniforms;
    eu.uRimColor.value.copy(palette.rimColor);
    eu.uRimOpacity.value = this.colors.dark ? 0.34 : 0.24;
    eu.uShadeStrength.value = this.colors.dark ? 0.06 : 0.07;
  }

  private applyVisualConfig() {
    const dark = this.colors.dark;
    this.scene.background = parseColor(this.colors.base, this.colors.well);

    this.ensureVectorTexture();

    if (this.hoverRingMesh) {
      this.hoverRingMesh.material.color.copy(parseColor(this.colors.accentText, dark ? this.colors.ink : this.colors.accent));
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
  }) {
    if (this.disposed) return;
    const prevTier = this.profile.tier;
    const prevDark = this.colors.dark;
    const prevBase = this.colors.base;
    const prevInk = this.colors.ink;
    this.colors = next.colors;
    this.profile = next.profile;

    this.applyVisualConfig();

    const themeChanged = prevDark !== next.colors.dark || prevBase !== next.colors.base || prevInk !== next.colors.ink;
    if (prevTier !== next.profile.tier || themeChanged) {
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

    this.dirty = true;
    this.renderFrame(performance.now());
    this.scheduleLoop();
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

    // 1. OONI 国家封锁率着色（等距柱状贴图叠加，缺失保持透明）
    if (this.ooniTexture) {
      this.ooniTexture.dispose();
      this.ooniTexture = null;
    }
    if (layers.ooni) {
      const tex = buildOoniTexture(layers.ooni, this.colors);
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

    // 2. RIPE Atlas 探针点阵
    if (layers.atlas) {
      const pts = normalizeAtlasPoints(layers.atlas);
      if (pts.length > 0) {
        const pos = new Float32Array(pts.length * 3);
        const col = new Float32Array(pts.length * 3);
        const cLow = parseColor(this.colors.accent, this.colors.ink2);
        const cHigh = parseColor(this.colors.ok, this.colors.accent);
        const cAnchor = parseColor(this.colors.warn, this.colors.accent);
        for (let i = 0; i < pts.length; i++) {
          const p = pts[i];
          const v = latLonToVec3(p.lat, p.lon, GLOBE_RADIUS * 1.006);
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
          size: 0.022,
          map: this.particleSpriteTex,
          vertexColors: true,
          transparent: true,
          opacity: 0.78,
          depthWrite: false,
          blending: THREE.NormalBlending,
        });
        this.publicLayerGroup.add(new THREE.Points(geo, mat));
      }
    }

    // 3. Tor 国家中继密度贴面圆环（替代光柱）
    if (layers.tor) {
      const rows = normalizeTorCountries(layers.tor);
      const items: RingNodeItem[] = [];
      let maxRelays = 1;
      let maxBw = 1;
      for (const r of rows) {
        if (r.relays > maxRelays) maxRelays = r.relays;
        if (r.bandwidth_bps > maxBw) maxBw = r.bandwidth_bps;
      }
      const cLow = parseColor(this.colors.accent, this.colors.ink2);
      const cHigh = parseColor(this.colors.accentText, this.colors.accent);
      for (const r of rows) {
        const ll = getCountryCentroid(r.cc);
        if (!ll) continue;
        const v = latLonToVec3(ll.lat, ll.lon, GLOBE_RADIUS * 1.0036);
        if (!v) continue;
        const normal = new THREE.Vector3(v.x, v.y, v.z).normalize();
        const relT = Math.log10(1 + r.relays) / Math.log10(1 + maxRelays);
        const bwT = Math.min(1, Math.log10(1 + r.bandwidth_bps) / Math.log10(1 + maxBw));
        const col = cLow.clone().lerp(cHigh, bwT);
        items.push({
          pos: new THREE.Vector3(v.x, v.y, v.z),
          normal,
          quadRadius: 0.024 + relT * 0.044,
          innerR: 0.16,
          outerR: 0.88,
          ringW: 0.2,
          borderW: 0.06,
          fillColor: col,
          ringColor: col,
          dim: 0.72,
          nodeType: 0,
        });
      }
      if (items.length > 0) {
        this.publicLayerGroup.add(createRingNodeMesh(items, this.landColor, this.oceanColor));
      }
    }

    // 4. Cloudflare Radar 断网与异常贴面警示环
    if (layers.radar) {
      const markers = buildRadarCountryMarkers(layers.radar);
      const items: RingNodeItem[] = [];
      const cOutage = parseColor(this.colors.bad, this.colors.ink);
      const cAnomaly = parseColor(this.colors.warn, this.colors.ink);
      for (const m of markers) {
        const ll = getCountryCentroid(m.cc);
        if (!ll) continue;
        const v = latLonToVec3(ll.lat, ll.lon, GLOBE_RADIUS * 1.004);
        if (!v) continue;
        const normal = new THREE.Vector3(v.x, v.y, v.z).normalize();
        const col = m.outages > 0 ? cOutage.clone() : cAnomaly.clone();
        const mag = Math.min(1.5, 0.9 + (m.outages + m.anomalies) * 0.14);
        items.push({
          pos: new THREE.Vector3(v.x, v.y, v.z),
          normal,
          quadRadius: 0.036 * mag,
          innerR: 0.28,
          outerR: 0.92,
          ringW: 0.18,
          borderW: 0.07,
          fillColor: col,
          ringColor: col,
          dim: 0.9,
          nodeType: 0,
        });
      }
      if (items.length > 0) {
        this.publicLayerGroup.add(createRingNodeMesh(items, this.landColor, this.oceanColor));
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

    // 读取 --weir-* 语义色
    this.tmpAccent.copy(parseColor(this.colors.accent, this.colors.ink));
    this.tmpAccentText.copy(parseColor(this.colors.accentText, this.colors.accent));
    this.tmpOk.copy(parseColor(this.colors.ok, this.colors.accent));
    this.tmpWarn.copy(parseColor(this.colors.warn, this.colors.accent));
    this.tmpBad.copy(parseColor(this.colors.bad, this.colors.ink));
    this.tmpStale.copy(parseColor(this.colors.ink3, this.colors.ink2));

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
    const spreadList = spreadCoincidentSphericalMarkers(markerInputs, { thresholdDeg: 0.65, ringStepDeg: 0.8 });
    const spreadCoords = new Map<string, { lat: number; lon: number }>();
    for (const sp of spreadList) {
      spreadCoords.set(sp.id, { lat: sp.offsetLat, lon: sp.offsetLon });
    }

    // 1. 弧线全量合批（实线 / 虚线各 1 个 LineSegments，速率缺失/未拆分/中转/中断一律画虚线）
    const solidPos: number[] = [];
    const solidCol: number[] = [];
    const solidAlpha: number[] = [];
    const dashedPos: number[] = [];
    const dashedCol: number[] = [];
    const dashedAlpha: number[] = [];
    const particlePositions: number[] = [];
    const particleColors: number[] = [];
    const dpr = Math.min(window.devicePixelRatio || 1, this.profile.dprCap);

    const arcCount = sceneData.arcs.length;
    const segments = isLite ? 24 : arcCount > 45 ? 24 : 36;

    // 统计每个节点的关联弧线数（用于承载/中转外环映射）
    const arcDegreeByKey = new Map<string, number>();
    for (const a of sceneData.arcs) {
      arcDegreeByKey.set(a.fromKey, (arcDegreeByKey.get(a.fromKey) ?? 0) + 1);
      arcDegreeByKey.set(a.toKey, (arcDegreeByKey.get(a.toKey) ?? 0) + 1);
    }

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
        ? (dark ? 0.1 : 0.12)
        : isLit && fKey
          ? 0.96
          : stale || a.unsplit || liveRate === null
            ? (dark ? 0.56 : 0.44)
            : dark
              ? Math.min(0.92, 0.52 + strength * 0.4)
              : Math.min(0.78, 0.34 + strength * 0.44);

      if (dashed) {
        pushArcSegments(pts, this.tmpWork, alpha, true, dashedPos, dashedCol, dashedAlpha);
        if (dark && !dim) {
          const offsetPts = pts.map((pt) => ({ x: pt.x * 1.003, y: pt.y * 1.003, z: pt.z * 1.003 }));
          pushArcSegments(offsetPts, this.tmpWork, alpha * 0.58, true, dashedPos, dashedCol, dashedAlpha);
        }
      } else {
        pushArcSegments(pts, this.tmpWork, alpha, false, solidPos, solidCol, solidAlpha);
        if ((dark || a.clientCount >= 12) && !dim) {
          const offsetPts = pts.map((pt) => ({ x: pt.x * 1.003, y: pt.y * 1.003, z: pt.z * 1.003 }));
          pushArcSegments(offsetPts, this.tmpWork, alpha * 0.62, false, solidPos, solidCol, solidAlpha);
        }
      }

      // 速率流粒子仅在 full 档 + 非 stale + 真实 rate > 0 时生成
      if (this.profile.arcParticles && !stale && liveRate !== null && liveRate > 0 && !dim) {
        const count = arcCount > 45 ? 1 : Math.max(1, Math.min(this.profile.arcParticleMaxPerArc, strength > 0.65 ? 2 : 1));
        const speed = 0.14 + strength * 0.32;
        this.tmpColor.copy(baseCol);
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
        uniforms: { uOpacity: { value: dark ? 0.98 : 0.94 } },
        vertexColors: true,
        transparent: true,
        blending: THREE.NormalBlending,
        depthTest: true,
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
        uniforms: { uOpacity: { value: dark ? 0.92 : 0.86 } },
        vertexColors: true,
        transparent: true,
        blending: THREE.NormalBlending,
        depthTest: true,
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
          uSize: { value: 12 },
          uPixelRatio: { value: dpr },
          uOpacity: { value: 0.88 },
        },
        vertexColors: true,
        transparent: true,
        depthWrite: false,
        blending: THREE.NormalBlending,
      });
      this.particleMesh = new THREE.Points(pGeo, pMat);
      this.dataGroup.add(this.particleMesh);
    }

    // 2. 贴面同心双环节点（绘制顺序：出口 → 客户端簇 → VPS 入口锚点，1 个 draw call）
    const ringNodes: RingNodeItem[] = [];

    // 2a. 出口节点：小实心圆 + 清晰外环
    for (const [id, x] of sceneData.exitById.entries()) {
      const key = `x:${id}`;
      const coord = spreadCoords.get(key) ?? sceneData.coordsByKey.get(key);
      if (!coord) continue;
      const v = latLonToVec3(coord.lat, coord.lon, GLOBE_RADIUS * 1.0048);
      if (!v) continue;
      const normal = new THREE.Vector3(v.x, v.y, v.z).normalize();
      const failed = (x.bindings ?? []).some((b) => b.status === "failed") || x.probe?.ok === false;
      const h: MapHealth = failed ? "bad" : "ok";
      const memberLit = isFocusedMember(fKey, key, sceneData.clusterByKey, sceneData.arcs);
      const dim = Boolean(fKey && !memberLit);
      const hot = key === sKey || key === fKey;
      const degree = arcDegreeByKey.get(key) ?? 0;
      const quadRadius = (0.042 + Math.min(0.016, Math.log10(1 + degree) * 0.012)) * (hot ? 1.24 : 1);
      const col = (failed ? this.tmpBad : this.tmpAccentText).clone();

      ringNodes.push({
        pos: new THREE.Vector3(v.x, v.y, v.z),
        normal,
        quadRadius,
        innerR: 0.25,
        outerR: 0.94,
        ringW: Math.min(0.32, 0.24 + Math.min(0.08, degree * 0.01)),
        borderW: 0.08,
        fillColor: col,
        ringColor: col,
        dim: dim ? 0.24 : 1,
        nodeType: 0,
      });

      this.pickTargets.push({
        id: key,
        kind: "exit",
        label: x.label,
        health: h,
        priority: hot ? 230 : 88,
        worldPos: normal.clone().multiplyScalar(GLOBE_RADIUS * 1.006),
        screen: { x: -999, y: -999 },
        radiusPx: hot ? 18 : 14,
        visible: false,
      });
    }

    // 2b. 客户端簇节点：内实心圆映射规模/活跃（对数），外同心环映射中转/承载度；未知画空心圆
    for (const cl of sceneData.clusters) {
      const sp = spreadCoords.get(cl.selKey) ?? { lat: cl.lat, lon: cl.lon };
      const v = latLonToVec3(sp.lat, sp.lon, GLOBE_RADIUS * 1.0056);
      if (!v) continue;
      const normal = new THREE.Vector3(v.x, v.y, v.z).normalize();
      const memberLit = isFocusedMember(fKey, cl.selKey, sceneData.clusterByKey, sceneData.arcs);
      const dim = Boolean(fKey && !memberLit);
      const hot = cl.selKey === sKey || cl.selKey === fKey;
      const rateStr = rateIntensity(cl.rate ?? (cl.hasExactRate ? cl.exactRateSum : null));
      const sizeLog = Math.min(1, Math.log10(1 + cl.clientCount) / 1.9);
      const quadRadius = (0.025 + sizeLog * 0.032 + rateStr * 0.01) * (hot ? 1.24 : 1);

      // 承载/中转度：优先路径、多 VPS 接入、或多人聚合均显示外同心环
      const relayScore =
        (cl.hasEdge ? 0.45 : 0) +
        Math.min(0.4, Math.max(0, cl.gateIds.length - 1) * 0.22) +
        Math.min(0.35, Math.log10(1 + (arcDegreeByKey.get(cl.selKey) ?? 0)) * 0.35);
      const hasOuterRing = cl.clientCount >= 2 || relayScore >= 0.28 || hot;
      const innerR = hasOuterRing ? 0.33 + sizeLog * 0.14 : 0.48 + sizeLog * 0.18;
      const outerR = hasOuterRing ? Math.min(0.94, 0.72 + Math.min(0.22, relayScore * 0.25)) : 0;
      const ringW = hasOuterRing ? Math.min(0.22, 0.13 + Math.min(0.09, relayScore * 0.1)) : 0;

      const healthCol = pickHealthColor(cl.health, this.colors, new THREE.Color());
      const ringCol = cl.hasEdge && cl.health === "ok" ? this.tmpAccentText.clone() : healthCol.clone();

      ringNodes.push({
        pos: new THREE.Vector3(v.x, v.y, v.z),
        normal,
        quadRadius,
        innerR,
        outerR,
        ringW,
        borderW: 0.06,
        fillColor: healthCol,
        ringColor: ringCol,
        dim: dim ? 0.22 : 1,
        nodeType: cl.health === "unknown" ? 2 : 0,
      });

      this.pickTargets.push({
        id: cl.selKey,
        kind: "client",
        label: cl.label,
        health: cl.health,
        priority: (hot ? 200 : 50) + Math.min(30, cl.clientCount),
        worldPos: normal.clone().multiplyScalar(GLOBE_RADIUS * 1.006),
        screen: { x: -999, y: -999 },
        radiusPx: hot ? 18 : 13,
        visible: false,
      });
    }

    // 2c. VPS 入口锚点：高饱和强调色实心内核 + 反色细边 + 健康状态外环（未知画空心）
    for (const [id, g] of sceneData.gateById.entries()) {
      const key = `g:${id}`;
      const coord = spreadCoords.get(key) ?? sceneData.coordsByKey.get(key);
      if (!coord) continue;
      const v = latLonToVec3(coord.lat, coord.lon, GLOBE_RADIUS * 1.0068);
      if (!v) continue;
      const normal = new THREE.Vector3(v.x, v.y, v.z).normalize();
      const stale = store.stale(id, wall);
      const h: MapHealth = stale ? "unknown" : !g.online ? "bad" : g.state === "failed" ? "bad" : g.state === "pending" ? "warn" : "ok";
      const memberLit = isFocusedMember(fKey, key, sceneData.clusterByKey, sceneData.arcs);
      const dim = Boolean(fKey && !memberLit);
      const hot = key === sKey || key === fKey;
      const degree = arcDegreeByKey.get(key) ?? 0;
      const quadRadius = (0.044 + Math.min(0.02, Math.log10(1 + degree) * 0.015)) * (hot ? 1.24 : 1);
      const ringCol = pickHealthColor(h, this.colors, new THREE.Color());
      const fillCol = stale ? this.tmpStale.clone() : this.tmpAccent.clone();

      ringNodes.push({
        pos: new THREE.Vector3(v.x, v.y, v.z),
        normal,
        quadRadius,
        innerR: 0.44,
        outerR: 0.92,
        ringW: Math.min(0.22, 0.16 + Math.min(0.06, degree * 0.008)),
        borderW: 0.085,
        fillColor: fillCol,
        ringColor: ringCol,
        dim: dim ? 0.28 : 1,
        nodeType: stale ? 2 : 1,
      });

      this.pickTargets.push({
        id: key,
        kind: "gate",
        label: g.name,
        health: h,
        priority: hot ? 260 : 120,
        worldPos: normal.clone().multiplyScalar(GLOBE_RADIUS * 1.007),
        screen: { x: -999, y: -999 },
        radiusPx: hot ? 20 : 16,
        visible: false,
      });
    }

    if (ringNodes.length > 0) {
      this.dataGroup.add(createRingNodeMesh(ringNodes, this.landColor, this.oceanColor));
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
    this.hoverRingMesh.position.copy(this.tmpVec).multiplyScalar(GLOBE_RADIUS * 1.0082);
    this.hoverRingMesh.quaternion.setFromUnitVectors(new THREE.Vector3(0, 1, 0), this.tmpVec);
    this.hoverRingMesh.scale.setScalar(target.kind === "gate" ? 0.068 : target.kind === "exit" ? 0.056 : 0.052);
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

  public setZoomProgress(progressPct: number) {
    if (this.disposed || !Number.isFinite(progressPct)) return;
    this.flyAnim = null;
    this.velocity.dLat = 0;
    this.velocity.dLon = 0;
    this.orbit.distance = zoomProgressToDistance(progressPct);
    this.syncCamera();
    this.checkDetailModeSwitch();
    this.emitZoom();
    this.emitLabels(false);
    this.requestRender();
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
    this.velocity.dLat = 0;
    this.velocity.dLon = 0;
    const dur = this.profile.cameraFlyMs;
    if (dur <= 0) {
      this.flyAnim = null;
      this.orbit = { ...target };
      this.syncCamera();
      this.checkDetailModeSwitch();
      this.emitZoom();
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

  private emitZoom() {
    if (!this.callbacks.onZoomChange) return;
    const pct = distanceToZoomProgress(this.orbit.distance);
    if (pct !== this.lastZoomPct) {
      this.lastZoomPct = pct;
      this.callbacks.onZoomChange(pct);
    }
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

    this.tmpCamDir.copy(this.camera.position).normalize();
    const kRight = this.tmpVec.set(0, 1, 0).cross(this.tmpCamDir).normalize();
    const kUp = this.tmpVec2.copy(this.tmpCamDir).cross(kRight).normalize();
    this.keyDir.copy(this.tmpCamDir).multiplyScalar(0.8).addScaledVector(kUp, 0.48).addScaledVector(kRight, -0.45).normalize();
    this.earthMesh.material.uniforms.uKeyDir.value.copy(this.keyDir);
  }

  private updateAnimatedProps(dtSec: number) {
    if (!this.particleMesh || this.particleTracks.length === 0 || !this.profile.arcParticles) return;
    this.simTimeSec += dtSec;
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

  private hasActiveMotion(): boolean {
    if (this.flyAnim) return true;
    if (this.profile.inertia && (Math.abs(this.velocity.dLat) > 0.015 || Math.abs(this.velocity.dLon) > 0.015)) {
      return true;
    }
    // 仅在有真实速率粒子流动时持续驱动 rAF，不做空转呼吸动画
    if (this.profile.continuousAnimation && this.profile.arcParticles && this.particleTracks.length > 0) {
      return true;
    }
    if (this.dirty) return true;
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
    }

    if (cameraMoved) {
      this.syncCamera();
      this.emitZoom();
      this.checkDetailModeSwitch();
    }

    if (this.profile.continuousAnimation && this.profile.arcParticles && this.particleTracks.length > 0) {
      this.updateAnimatedProps(dtSec);
    }

    this.dirty = false;
    this.renderFrame(nowMs);

    if (cameraMoved && nowMs - this.lastLabelEmitMs > 180) {
      this.emitLabels(false);
    } else if (!cameraMoved && !this.hasActiveMotion()) {
      this.emitLabels(true);
    }

    if (this.profile.frameMode === "demand") {
      return;
    }

    if (this.hasActiveMotion()) {
      this.scheduleLoop();
    }
  };

  private emitLabels(force: boolean) {
    if (!this.callbacks.onLabels) return;
    const now = performance.now();
    if (!force && now - this.lastLabelEmitMs < 180) return;
    this.lastLabelEmitMs = now;

    this.tmpCamDir.copy(this.camera.position).normalize();
    const candidates: GlobeLabelCandidate[] = [];
    const metaById = new Map<string, { kind: "client" | "gate" | "exit"; health: MapHealth; active: boolean }>();

    for (const t of this.pickTargets) {
      const active = t.id === this.focusKey || t.id === this.selectedKey || t.id === this.hoverKey;
      if (!isPointVisibleOnGlobe(t.worldPos, this.camera.position, active ? 0.15 : 0.48)) continue;
      this.tmpProj.copy(t.worldPos).project(this.camera);
      if (this.tmpProj.z < -1 || this.tmpProj.z > 1) continue;
      const sx = (this.tmpProj.x * 0.5 + 0.5) * this.width;
      const sy = (-this.tmpProj.y * 0.5 + 0.5) * this.height;
      if (sx < 28 || sx > this.width - 54 || sy < 52 || sy > this.height - 28) continue;

      const text = t.label.length > 10 ? `${t.label.slice(0, 9)}…` : t.label;
      const w = Math.max(40, text.length * 13 + 18);
      const h = 24;
      candidates.push({
        id: t.id,
        text,
        x: sx - w / 2,
        y: sy - 34,
        w,
        h,
        priority: t.priority,
        active,
      });
      metaById.set(t.id, { kind: t.kind, health: t.health, active });
    }

    const kept = selectVisibleGlobeLabels(candidates, {
      compact: this.width < 640,
      padPx: 8,
      maxCount: 10,
    });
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
        this.emitZoom();
        this.checkDetailModeSwitch();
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
    const factor = Math.exp(-e.deltaY * 0.0012);
    this.orbit.distance = Math.max(GLOBE_MIN_DISTANCE, Math.min(GLOBE_MAX_DISTANCE, this.orbit.distance / factor));
    this.syncCamera();
    this.emitZoom();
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
    this.vectorTexWidthBuilt = 0;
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
    this.vectorTexture?.dispose();
    this.ooniTexture?.dispose();
    this.particleSpriteTex?.dispose();
    this.vectorCanvas = null;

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
}

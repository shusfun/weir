// 3D 地球球面投影与太阳向量计算（纯 TS，无 React/DOM/three 依赖，可直接 node --test）。
// 坐标系严格对齐 Three.js SphereGeometry 默认等距柱状贴图 UV（u=0 在 -180°，u=0.5 在 0°，v=1 在北极）：
//   x =  r * cos(lat) * cos(lon)
//   y =  r * sin(lat)
//   z = -r * cos(lat) * sin(lon)
// 所有入口对 NaN / Infinity / 越界经纬度返回 null，不静默兜底。

export interface Vec3 {
  x: number;
  y: number;
  z: number;
}

export interface LatLon {
  lat: number;
  lon: number;
}

const DEG2RAD = Math.PI / 180;
const RAD2DEG = 180 / Math.PI;

export function isValidLatLon(lat: number, lon: number): boolean {
  return (
    Number.isFinite(lat) &&
    Number.isFinite(lon) &&
    lat >= -90 &&
    lat <= 90 &&
    lon >= -180 &&
    lon <= 180
  );
}

/** 规范化任意有限经度至 [-180, 180]，非法值返回 null */
export function normalizeLon(lon: number): number | null {
  if (!Number.isFinite(lon)) return null;
  let v = ((lon + 180) % 360 + 360) % 360 - 180;
  if (v === -180 && lon > 0) v = 180;
  return v;
}

export function latLonToVec3(lat: number, lon: number, radius = 1): Vec3 | null {
  if (!isValidLatLon(lat, lon) || !Number.isFinite(radius) || radius < 0) return null;
  const phi = lat * DEG2RAD;
  const lam = lon * DEG2RAD;
  const cosPhi = Math.cos(phi);
  return {
    x: radius * cosPhi * Math.cos(lam),
    y: radius * Math.sin(phi),
    z: -radius * cosPhi * Math.sin(lam),
  };
}

export function vec3ToLatLon(v: Vec3): LatLon | null {
  if (!Number.isFinite(v.x) || !Number.isFinite(v.y) || !Number.isFinite(v.z)) return null;
  const len = Math.hypot(v.x, v.y, v.z);
  if (len <= 1e-12) return null;
  const nx = v.x / len;
  const ny = Math.max(-1, Math.min(1, v.y / len));
  const nz = v.z / len;
  return {
    lat: Math.asin(ny) * RAD2DEG,
    lon: Math.atan2(-nz, nx) * RAD2DEG,
  };
}

/** 返回归一化太阳方向向量（指向太阳所在的球面法向），与地球贴图坐标系一致 */
export function sunVector(date: Date = new Date()): Vec3 {
  const t = date.getTime();
  const safeMs = Number.isFinite(t) ? t : Date.now();
  const d = new Date(safeMs);
  const yearStart = Date.UTC(d.getUTCFullYear(), 0, 0);
  const doy = Math.floor((safeMs - yearStart) / 86_400_000);
  const declDeg = 23.44 * Math.sin((2 * Math.PI * (284 + doy)) / 365);
  const utcHours = d.getUTCHours() + d.getUTCMinutes() / 60 + d.getUTCSeconds() / 3600;
  const subsolarLon = normalizeLon((12 - utcHours) * 15) ?? 0;
  const v = latLonToVec3(declDeg, subsolarLon, 1);
  if (!v) return { x: 1, y: 0, z: 0 };
  const len = Math.hypot(v.x, v.y, v.z) || 1;
  return { x: v.x / len, y: v.y / len, z: v.z / len };
}

/** 球面夹角（弧度），范围 [0, PI] */
export function greatCircleAngle(a: LatLon, b: LatLon): number | null {
  const va = latLonToVec3(a.lat, a.lon, 1);
  const vb = latLonToVec3(b.lat, b.lon, 1);
  if (!va || !vb) return null;
  const dot = Math.max(-1, Math.min(1, va.x * vb.x + va.y * vb.y + va.z * vb.z));
  return Math.acos(dot);
}

export interface GreatCircleOptions {
  radius?: number;
  segments?: number;
  /** 同端点多条弧线错开索引 */
  bundleIndex?: number;
  bundleCount?: number;
  /** 最大弧顶抬升比例（相对于 radius） */
  maxLift?: number;
}

/** 在单位球/指定半径球面上沿最短大圆路径采样，并按距离抬高弧顶、对同端点 bundle 做横向错开 */
export function greatCircleSamples(
  from: LatLon,
  to: LatLon,
  opts: GreatCircleOptions = {},
): Vec3[] | null {
  const radius = opts.radius ?? 1;
  if (!Number.isFinite(radius) || radius <= 0) return null;
  const va = latLonToVec3(from.lat, from.lon, 1);
  const vb = latLonToVec3(to.lat, to.lon, 1);
  if (!va || !vb) return null;

  const segments = Math.max(2, Math.floor(opts.segments ?? 48));
  const dot = Math.max(-1, Math.min(1, va.x * vb.x + va.y * vb.y + va.z * vb.z));
  const omega = Math.acos(dot);

  // 同端点 bundle 横向错开轴（垂直于起止大圆平面）
  const bundleCount = Math.max(1, Math.floor(opts.bundleCount ?? 1));
  const bundleIndex = Math.max(0, Math.min(bundleCount - 1, Math.floor(opts.bundleIndex ?? 0)));
  const lateralOffset = bundleCount > 1 ? (bundleIndex - (bundleCount - 1) / 2) * 0.042 : 0;

  let nx = va.y * vb.z - va.z * vb.y;
  let ny = va.z * vb.x - va.x * vb.z;
  let nz = va.x * vb.y - va.y * vb.x;
  let nLen = Math.hypot(nx, ny, nz);
  if (nLen < 1e-6) {
    // 重合点或对跖点：选一个稳定的正交轴
    const tx = Math.abs(va.y) < 0.9 ? 0 : 1;
    const ty = Math.abs(va.y) < 0.9 ? 1 : 0;
    const tz = 0;
    nx = va.y * tz - va.z * ty;
    ny = va.z * tx - va.x * tz;
    nz = va.x * ty - va.y * tx;
    nLen = Math.hypot(nx, ny, nz) || 1;
  }
  nx /= nLen;
  ny /= nLen;
  nz /= nLen;

  const maxLift = opts.maxLift ?? 0.18;
  // 距离越远弧顶越高；极近点也有轻微抬起避免贴死球面闪烁
  const liftPeak = Math.min(maxLift, 0.025 + (omega / Math.PI) * maxLift * 1.1);
  const sinOmega = Math.sin(omega);

  const pts: Vec3[] = [];
  for (let i = 0; i <= segments; i++) {
    const t = i / segments;
    let x: number;
    let y: number;
    let z: number;
    if (omega < 1e-4) {
      x = va.x;
      y = va.y;
      z = va.z;
    } else if (sinOmega < 1e-5) {
      // 对跖点：绕选定法轴旋转 t * PI
      const ang = t * Math.PI;
      const cosA = Math.cos(ang);
      const sinA = Math.sin(ang);
      // Rodrigues 公式（va ⊥ n）
      const cx = ny * va.z - nz * va.y;
      const cy = nz * va.x - nx * va.z;
      const cz = nx * va.y - ny * va.x;
      x = va.x * cosA + cx * sinA;
      y = va.y * cosA + cy * sinA;
      z = va.z * cosA + cz * sinA;
    } else {
      const wA = Math.sin((1 - t) * omega) / sinOmega;
      const wB = Math.sin(t * omega) / sinOmega;
      x = va.x * wA + vb.x * wB;
      y = va.y * wA + vb.y * wB;
      z = va.z * wA + vb.z * wB;
    }

    const arch = Math.sin(Math.PI * t);
    if (lateralOffset !== 0) {
      const sway = lateralOffset * arch;
      x += nx * sway;
      y += ny * sway;
      z += nz * sway;
    }
    const len = Math.hypot(x, y, z) || 1;
    const h = radius * (1 + liftPeak * arch);
    pts.push({ x: (x / len) * h, y: (y / len) * h, z: (z / len) * h });
  }
  return pts;
}

/** 球面轨道坐标：yaw 为经度方向弧度（对齐 SphereGeometry），pitch 为纬度仰角弧度 */
export interface OrbitState {
  lat: number;
  lon: number;
  distance: number;
}

export function cameraPositionFromOrbit(orbit: OrbitState): Vec3 | null {
  if (!Number.isFinite(orbit.distance) || orbit.distance <= 0) return null;
  const clampedLat = Math.max(-85, Math.min(85, orbit.lat));
  const normLon = normalizeLon(orbit.lon);
  if (!Number.isFinite(clampedLat) || normLon === null) return null;
  return latLonToVec3(clampedLat, normLon, orbit.distance);
}

/** 计算使目标经纬度位于镜头正前方的轨道目标（非法输入返回 null） */
export function cameraTargetForLatLon(lat: number, lon: number, distance: number): OrbitState | null {
  if (!isValidLatLon(lat, lon) || !Number.isFinite(distance) || distance <= 0) return null;
  return {
    lat: Math.max(-82, Math.min(82, lat)),
    lon: normalizeLon(lon) ?? 0,
    distance,
  };
}

/** 计算两经度之间的最短有符号角度差（范围 [-180, 180]），防止跨越 ±180° 绕远路 */
export function shortestLonDelta(fromLon: number, toLon: number): number | null {
  const a = normalizeLon(fromLon);
  const b = normalizeLon(toLon);
  if (a === null || b === null) return null;
  let d = b - a;
  if (d > 180) d -= 360;
  if (d < -180) d += 360;
  return d;
}

/** 均匀球面 Fibonacci 点阵生成（极点不扎堆），返回 lat/lon 对数组 */
export function fibonacciSpherePoints(count: number): LatLon[] {
  const n = Math.max(0, Math.floor(count));
  if (n === 0) return [];
  const pts: LatLon[] = [];
  const golden = Math.PI * (3 - Math.sqrt(5));
  for (let i = 0; i < n; i++) {
    const y = 1 - (i / Math.max(1, n - 1)) * 2;
    const lat = Math.asin(Math.max(-1, Math.min(1, y))) * RAD2DEG;
    const theta = golden * i;
    const lon = normalizeLon((theta * RAD2DEG) % 360 - 180) ?? 0;
    pts.push({ lat, lon });
  }
  return pts;
}

/** 相机距离常量（与 engine.ts 保持单一来源） */
export const GLOBE_MIN_DISTANCE = 1.65;
export const GLOBE_MAX_DISTANCE = 5.2;
export const GLOBE_BASE_DISTANCE = 3.52;
/** 等于 2D 地图 CITY_ZOOM_THRESHOLD (1.75) 对应的球面相机距离 */
export const GLOBE_CITY_ZOOM_DISTANCE = 2.42;

/**
 * 将球面相机距离映射为单调等效缩放倍率 zoomK（与 2D 地图 CITY_ZOOM_THRESHOLD = 1.75 对齐）：
 * - distance 越大（越远）zoomK 越小；distance 越小（越近）zoomK 越大（严格单调递减）。
 * - distance === GLOBE_BASE_DISTANCE (3.52) 时 zoomK = 1.0。
 * - distance === GLOBE_CITY_ZOOM_DISTANCE (2.42) 时 zoomK = 1.75。
 * - 非法值（NaN / Infinity / ≤0）返回 null。
 */
export function cameraDistanceToZoomK(
  distance: number,
  opts: { baseDistance?: number; cityDistance?: number; minDistance?: number; maxDistance?: number } = {},
): number | null {
  if (!Number.isFinite(distance) || distance <= 0) return null;
  const base = opts.baseDistance ?? GLOBE_BASE_DISTANCE;
  const city = opts.cityDistance ?? GLOBE_CITY_ZOOM_DISTANCE;
  const minD = opts.minDistance ?? GLOBE_MIN_DISTANCE;
  const maxD = opts.maxDistance ?? GLOBE_MAX_DISTANCE;
  if (!Number.isFinite(base) || !Number.isFinite(city) || city <= 0 || base <= city) return null;

  const d = Math.max(minD, Math.min(maxD, distance));
  // 幂曲线 k = (base / d)^p，使 k(base)=1、k(city)=1.75，并在 [minD, maxD] 严格单调。
  const p = Math.log(1.75) / Math.log(base / city);
  return Math.pow(base / d, p);
}

export type SphericalMarkerKind = "gate" | "exit" | "client";

export interface SphericalMarkerInput {
  id: string;
  kind: SphericalMarkerKind;
  lat: number;
  lon: number;
  /** 可选附加优先级（同 kind 内排序） */
  priority?: number;
}

export interface SpreadSphericalMarker extends SphericalMarkerInput {
  /** 偏移后的球面坐标（已归一化到单位球） */
  offsetLat: number;
  offsetLon: number;
  spreadIndex: number;
  spreadGroupSize: number;
  wasSpread: boolean;
}

const KIND_RANK: Record<SphericalMarkerKind, number> = {
  gate: 300,
  exit: 200,
  client: 100,
};

/**
 * 重合标记球面切向微偏移：
 * 将球面夹角小于 thresholdDeg 的标记归为同组，按「VPS > 出口 > 客户端」（同类别看 priority 与 id）稳定排序；
 * 优先级最高者留在原坐标，其余沿球面局部切平面（东/北正交基）按多环均匀微偏移，避免光柱完全重叠。
 */
export function spreadCoincidentSphericalMarkers<T extends SphericalMarkerInput>(
  markers: readonly T[],
  opts: { thresholdDeg?: number; ringStepDeg?: number } = {},
): (T & SpreadSphericalMarker)[] {
  const thresholdRad = (opts.thresholdDeg ?? 0.65) * DEG2RAD;
  const ringStepRad = (opts.ringStepDeg ?? 0.72) * DEG2RAD;

  const units = markers.map((m) => latLonToVec3(m.lat, m.lon, 1));
  const groups: number[][] = [];
  const assigned = new Int32Array(markers.length).fill(-1);

  for (let i = 0; i < markers.length; i++) {
    if (assigned[i] !== -1) continue;
    const u = units[i];
    if (!u) {
      assigned[i] = -2;
      continue;
    }
    const gid = groups.length;
    const members = [i];
    assigned[i] = gid;
    for (let j = i + 1; j < markers.length; j++) {
      if (assigned[j] !== -1) continue;
      const v = units[j];
      if (!v) continue;
      const dot = Math.max(-1, Math.min(1, u.x * v.x + u.y * v.y + u.z * v.z));
      if (Math.acos(dot) <= thresholdRad) {
        assigned[j] = gid;
        members.push(j);
      }
    }
    groups.push(members);
  }

  const out = new Array<T & SpreadSphericalMarker>(markers.length);
  for (let i = 0; i < markers.length; i++) {
    const m = markers[i];
    out[i] = {
      ...m,
      offsetLat: m.lat,
      offsetLon: m.lon,
      spreadIndex: 0,
      spreadGroupSize: 1,
      wasSpread: false,
    };
  }

  for (const members of groups) {
    if (members.length <= 1) continue;
    members.sort((a, b) => {
      const ma = markers[a];
      const mb = markers[b];
      const rankDiff = (KIND_RANK[mb.kind] ?? 0) - (KIND_RANK[ma.kind] ?? 0);
      if (rankDiff !== 0) return rankDiff;
      const prioDiff = (mb.priority ?? 0) - (ma.priority ?? 0);
      if (prioDiff !== 0) return prioDiff;
      return ma.id.localeCompare(mb.id);
    });

    const anchorIdx = members[0];
    const anchor = units[anchorIdx];
    if (!anchor) continue;

    // 构造切平面正交基 (east, north)；极点退化时选取 X 轴作为辅助向量
    const refX = Math.abs(anchor.y) < 0.9 ? 0 : 1;
    const refY = Math.abs(anchor.y) < 0.9 ? 1 : 0;
    const refZ = 0;
    // east = ref × anchor
    let ex = refY * anchor.z - refZ * anchor.y;
    let ey = refZ * anchor.x - refX * anchor.z;
    let ez = refX * anchor.y - refY * anchor.x;
    const eLen = Math.hypot(ex, ey, ez) || 1;
    ex /= eLen;
    ey /= eLen;
    ez /= eLen;
    // north = anchor × east
    const nx = anchor.y * ez - anchor.z * ey;
    const ny = anchor.z * ex - anchor.x * ez;
    const nz = anchor.x * ey - anchor.y * ex;

    members.forEach((idx, rank) => {
      if (rank === 0) {
        out[idx] = {
          ...markers[idx],
          offsetLat: markers[idx].lat,
          offsetLon: markers[idx].lon,
          spreadIndex: 0,
          spreadGroupSize: members.length,
          wasSpread: false,
        };
        return;
      }
      let ring = 1;
      let offset = rank - 1;
      let cap = 6;
      while (offset >= cap) {
        offset -= cap;
        ring++;
        cap = ring * 6;
      }
      const remaining = members.length - 1 - 3 * ring * (ring - 1);
      const inRing = Math.min(cap, Math.max(1, remaining));
      const angle = (offset / inRing) * Math.PI * 2 + (ring % 2 === 0 ? Math.PI / inRing : 0);
      const dist = ring * ringStepRad;
      const dx = Math.cos(angle) * dist;
      const dy = Math.sin(angle) * dist;
      const vx = anchor.x + ex * dx + nx * dy;
      const vy = anchor.y + ey * dx + ny * dy;
      const vz = anchor.z + ez * dx + nz * dy;
      const ll = vec3ToLatLon({ x: vx, y: vy, z: vz });
      out[idx] = {
        ...markers[idx],
        offsetLat: ll ? ll.lat : markers[idx].lat,
        offsetLon: ll ? ll.lon : markers[idx].lon,
        spreadIndex: rank,
        spreadGroupSize: members.length,
        wasSpread: Boolean(ll),
      };
    });
  }

  return out;
}

/**
 * 判断球面/空间点是否在当前相机朝向的可见半球内（防止背面点与飞线片段穿模露出）。
 * 无效向量或零向量一律返回 false。
 */
export function isPointVisibleOnGlobe(point: Vec3, cameraPos: Vec3, minFacing = 0.14): boolean {
  if (
    !Number.isFinite(point.x) || !Number.isFinite(point.y) || !Number.isFinite(point.z) ||
    !Number.isFinite(cameraPos.x) || !Number.isFinite(cameraPos.y) || !Number.isFinite(cameraPos.z) ||
    !Number.isFinite(minFacing)
  ) {
    return false;
  }
  const pLen = Math.hypot(point.x, point.y, point.z);
  const cLen = Math.hypot(cameraPos.x, cameraPos.y, cameraPos.z);
  if (pLen <= 1e-9 || cLen <= 1e-9) return false;
  const facing = (point.x * cameraPos.x + point.y * cameraPos.y + point.z * cameraPos.z) / (pLen * cLen);
  return facing >= minFacing;
}

export interface GlobeLabelCandidate {
  id: string;
  text: string;
  x: number;
  y: number;
  w: number;
  h: number;
  priority: number;
  active: boolean;
}

export interface GlobeLabelSelectionOptions {
  /** 窄屏（< 640px）默认隐藏常驻城市标签，仅保留 hover / 点选 / 聚焦标签 */
  compact?: boolean;
  padPx?: number;
  maxCount?: number;
}

/** 按活跃态与优先级执行屏幕空间矩形碰撞避让，重叠时仅保留优先级更高的一项。 */
export function selectVisibleGlobeLabels(
  candidates: readonly GlobeLabelCandidate[],
  opts: GlobeLabelSelectionOptions = {},
): GlobeLabelCandidate[] {
  const compact = Boolean(opts.compact);
  const padPx = Math.max(0, opts.padPx ?? 8);
  const maxCount = Math.max(0, Math.floor(opts.maxCount ?? 10));
  if (maxCount === 0 || candidates.length === 0) return [];

  const pool = compact ? candidates.filter((c) => c.active) : candidates.slice();
  if (pool.length === 0) return [];

  pool.sort((a, b) => {
    if (a.active !== b.active) return a.active ? -1 : 1;
    if (b.priority !== a.priority) return b.priority - a.priority;
    return a.id.localeCompare(b.id);
  });

  const kept: GlobeLabelCandidate[] = [];
  for (const cand of pool) {
    if (kept.length >= maxCount) break;
    const overlaps = kept.some(
      (k) =>
        cand.x < k.x + k.w + padPx &&
        cand.x + cand.w + padPx > k.x &&
        cand.y < k.y + k.h + padPx &&
        cand.y + cand.h + padPx > k.y,
    );
    if (!overlaps) kept.push(cand);
  }
  return kept;
}

import { test } from "node:test";
import assert from "node:assert/strict";
import { getGlobeRenderProfile } from "../src/components/geo-globe/tier.ts";
import {
  GLOBE_BASE_DISTANCE,
  GLOBE_CITY_ZOOM_DISTANCE,
  GLOBE_MAX_DISTANCE,
  GLOBE_MIN_DISTANCE,
  cameraDistanceToZoomK,
  cameraPositionFromOrbit,
  cameraTargetForLatLon,
  fibonacciSpherePoints,
  greatCircleAngle,
  greatCircleSamples,
  isValidLatLon,
  latLonToVec3,
  normalizeLon,
  shortestLonDelta,
  spreadCoincidentSphericalMarkers,
  sunVector,
  vec3ToLatLon,
} from "../src/components/geo-globe/projection.ts";
import {
  GEO_GLOBE_LAYERS,
  LAYER_REASON_TEXT,
  NASA_ATTRIBUTION,
  buildOoniCountryRates,
  buildRadarCountryMarkers,
  formatPublicLayerStatusText,
  initialLayerStates,
  normalizeAtlasPoints,
  normalizeTorCountries,
  translateLayerReason,
} from "../src/components/geo-globe/layers.ts";

const approx = (a, b, eps = 1e-6, msg) => {
  assert.ok(Math.abs(a - b) <= eps, msg ?? `expected ${a} ≈ ${b} (diff ${Math.abs(a - b)})`);
};

test("tier.ts 锁死三档不变量（full 满血 / balanced 3D 无自转 / lite demand 零持续）", () => {
  const full = getGlobeRenderProfile("full");
  assert.equal(full.frameMode, "continuous");
  assert.equal(full.continuousAnimation, true);
  assert.equal(full.maxFps, 0);
  assert.ok(full.autoRotateSpeed > 0);
  assert.equal(full.autoRotateResumeMs, 3000);
  assert.equal(full.atmosphere, "dual");
  assert.equal(full.bloomInDark, false);
  assert.equal(full.glowInDark, true);
  assert.equal(full.starfield, "drift");
  assert.equal(full.dayNight, "realtime");
  assert.equal(full.arcParticles, true);
  assert.ok(full.arcParticleMaxPerArc >= 1);
  assert.equal(full.spikePulse, true);
  assert.equal(full.cameraFlyMs, 700);
  assert.ok(full.introDollyMs > 0);
  assert.ok(full.dprCap <= 2 && full.dprCap >= 1.5);
  assert.equal(full.antialias, true);

  const balanced = getGlobeRenderProfile("balanced");
  assert.equal(balanced.frameMode, "active");
  assert.equal(balanced.continuousAnimation, false);
  assert.equal(balanced.maxFps, 30);
  assert.equal(balanced.autoRotateSpeed, 0);
  assert.equal(balanced.atmosphere, "single");
  assert.equal(balanced.bloomInDark, false);
  assert.equal(balanced.starfield, "static");
  assert.equal(balanced.dayNight, "static");
  assert.equal(balanced.arcParticles, false);
  assert.equal(balanced.arcParticleMaxPerArc, 0);
  assert.equal(balanced.spikePulse, false);
  assert.equal(balanced.cameraFlyMs, 300);
  assert.equal(balanced.introDollyMs, 0);
  assert.equal(balanced.dprCap, 1.5);

  const lite = getGlobeRenderProfile("lite");
  assert.equal(lite.frameMode, "demand");
  assert.equal(lite.continuousAnimation, false);
  assert.equal(lite.autoRotateSpeed, 0);
  assert.equal(lite.atmosphere, "contour");
  assert.equal(lite.bloomInDark, false);
  assert.equal(lite.starfield, "off");
  assert.equal(lite.dayNight, "off");
  assert.equal(lite.landDensity, "low");
  assert.equal(lite.arcParticles, false);
  assert.equal(lite.arcParticleMaxPerArc, 0);
  assert.equal(lite.spikePulse, false);
  assert.equal(lite.cameraFlyMs, 0);
  assert.equal(lite.introDollyMs, 0);
  assert.ok(lite.dprCap <= 1);
  assert.equal(lite.antialias, false);
  assert.equal(lite.inertia, false);
});

test("projection.ts 单位球模长、反子午线连续性、极点与往返一致", () => {
  const cities = [
    [0, 0],
    [31.23, 121.47],
    [35.68, 139.69],
    [37.77, -122.42],
    [-33.87, 151.21],
    [51.51, -0.13],
    [0, 180],
    [0, -180],
    [90, 0],
    [-90, 0],
  ];

  for (const [lat, lon] of cities) {
    const v = latLonToVec3(lat, lon, 1);
    assert.ok(v !== null, `valid coord (${lat}, ${lon}) should succeed`);
    const len = Math.hypot(v.x, v.y, v.z);
    approx(len, 1, 1e-9, `unit length failed for (${lat}, ${lon})`);
    const back = vec3ToLatLon(v);
    assert.ok(back !== null);
    approx(back.lat, lat, 1e-6);
    if (Math.abs(lat) < 89.9 && Math.abs(lon) < 179.9) {
      approx(back.lon, lon, 1e-6);
    }
  }

  // ±180° 反子午线位置必须连续重合
  const vPos = latLonToVec3(25, 180, 1);
  const vNeg = latLonToVec3(25, -180, 1);
  assert.ok(vPos && vNeg);
  approx(Math.hypot(vPos.x - vNeg.x, vPos.y - vNeg.y, vPos.z - vNeg.z), 0, 1e-9);

  // 三维坐标系与 SphereGeometry UV 对齐验证：0° 经度在 +X，90°E 在 -Z，北极在 +Y
  const zero = latLonToVec3(0, 0, 1);
  const east90 = latLonToVec3(0, 90, 1);
  const north = latLonToVec3(90, 0, 1);
  approx(zero.x, 1); approx(zero.y, 0); approx(zero.z, 0);
  approx(east90.x, 0); approx(east90.y, 0); approx(east90.z, -1);
  approx(north.x, 0); approx(north.y, 1); approx(north.z, 0);

  // 最短经度差跨越反子午线时不绕远路
  approx(shortestLonDelta(170, -170), 20);
  approx(shortestLonDelta(-170, 170), -20);
  approx(normalizeLon(190), -170);
  approx(normalizeLon(-190), 170);
});

test("projection.ts 拒绝 NaN / Infinity / 越界坐标并安全归一化 sunVector", () => {
  const badInputs = [
    [Number.NaN, 0],
    [0, Number.NaN],
    [Number.POSITIVE_INFINITY, 0],
    [0, Number.NEGATIVE_INFINITY],
    [90.1, 0],
    [-90.1, 0],
    [0, 180.1],
    [0, -180.1],
  ];
  for (const [lat, lon] of badInputs) {
    assert.equal(isValidLatLon(lat, lon), false);
    assert.equal(latLonToVec3(lat, lon), null);
    assert.equal(cameraTargetForLatLon(lat, lon, 3), null);
  }
  assert.equal(latLonToVec3(0, 0, -1), null);
  assert.equal(latLonToVec3(0, 0, Number.NaN), null);
  assert.equal(vec3ToLatLon({ x: 0, y: 0, z: 0 }), null);
  assert.equal(vec3ToLatLon({ x: Number.NaN, y: 0, z: 1 }), null);
  assert.equal(cameraPositionFromOrbit({ lat: 0, lon: 0, distance: 0 }), null);

  const sunNoonUtc = sunVector(new Date("2026-06-21T12:00:00Z"));
  approx(Math.hypot(sunNoonUtc.x, sunNoonUtc.y, sunNoonUtc.z), 1, 1e-9);
  assert.ok(sunNoonUtc.x > 0.85, "夏至 12:00 UTC 太阳应正对 0° 经度 (+X)");
  assert.ok(sunNoonUtc.y > 0.35, "夏至太阳直射北回归线 (+Y)");

  const invalidSun = sunVector(new Date("invalid"));
  approx(Math.hypot(invalidSun.x, invalidSun.y, invalidSun.z), 1, 1e-9);
});

test("projection.ts greatCircleSamples 弧高随距离增大且同端点 bundle 分离", () => {
  const shortArc = greatCircleSamples({ lat: 31.23, lon: 121.47 }, { lat: 35.68, lon: 139.69 }, { radius: 1, segments: 24 });
  const longArc = greatCircleSamples({ lat: 31.23, lon: 121.47 }, { lat: 40.71, lon: -74.01 }, { radius: 1, segments: 24 });
  assert.ok(shortArc && longArc);
  const shortPeak = Math.max(...shortArc.map((p) => Math.hypot(p.x, p.y, p.z)));
  const longPeak = Math.max(...longArc.map((p) => Math.hypot(p.x, p.y, p.z)));
  assert.ok(longPeak > shortPeak, `长弧线应更高：long=${longPeak} short=${shortPeak}`);
  approx(shortArc.length, 25);

  const b0 = greatCircleSamples({ lat: 31.23, lon: 121.47 }, { lat: 35.68, lon: 139.69 }, { bundleIndex: 0, bundleCount: 2 });
  const b1 = greatCircleSamples({ lat: 31.23, lon: 121.47 }, { lat: 35.68, lon: 139.69 }, { bundleIndex: 1, bundleCount: 2 });
  assert.ok(b0 && b1);
  const midDiff = Math.hypot(b0[24].x - b1[24].x, b0[24].y - b1[24].y, b0[24].z - b1[24].z);
  assert.ok(midDiff > 0.02, `同端点 bundle 中点应明显错开，实际 ${midDiff}`);

  assert.equal(greatCircleSamples({ lat: Number.NaN, lon: 0 }, { lat: 0, lon: 0 }), null);
  const ang = greatCircleAngle({ lat: 0, lon: 0 }, { lat: 0, lon: 90 });
  approx(ang, Math.PI / 2, 1e-6);

  const fib = fibonacciSpherePoints(100);
  assert.equal(fib.length, 100);
  assert.ok(fib.every((p) => isValidLatLon(p.lat, p.lon)));
});

test("projection.ts cameraDistanceToZoomK 严格单调且对齐 CITY_ZOOM_THRESHOLD (1.75)", () => {
  approx(cameraDistanceToZoomK(GLOBE_BASE_DISTANCE), 1.0, 1e-6);
  approx(cameraDistanceToZoomK(GLOBE_CITY_ZOOM_DISTANCE), 1.75, 1e-6);
  assert.equal(cameraDistanceToZoomK(Number.NaN), null);
  assert.equal(cameraDistanceToZoomK(0), null);
  assert.equal(cameraDistanceToZoomK(-2), null);

  let prev = -Infinity;
  for (let d = GLOBE_MAX_DISTANCE; d >= GLOBE_MIN_DISTANCE - 1e-6; d -= 0.15) {
    const k = cameraDistanceToZoomK(d);
    assert.ok(k !== null && Number.isFinite(k));
    assert.ok(k > prev, `cameraDistanceToZoomK 应随距离减小严格递增: d=${d} k=${k} prev=${prev}`);
    prev = k;
  }
});

test("projection.ts spreadCoincidentSphericalMarkers 按 VPS > 出口 > 客户端 优先级做球面切向微偏移", () => {
  const spread = spreadCoincidentSphericalMarkers([
    { id: "c1", kind: "client", lat: 31.23, lon: 121.47, priority: 10 },
    { id: "x1", kind: "exit", lat: 31.23, lon: 121.47, priority: 5 },
    { id: "g1", kind: "gate", lat: 31.23, lon: 121.47, priority: 1 },
  ]);
  const byId = new Map(spread.map((m) => [m.id, m]));
  // VPS 最高优先级留在原坐标
  assert.equal(byId.get("g1").spreadIndex, 0);
  assert.equal(byId.get("g1").wasSpread, false);
  approx(byId.get("g1").offsetLat, 31.23, 1e-6);
  approx(byId.get("g1").offsetLon, 121.47, 1e-6);
  // 出口次之，客户端再次
  assert.equal(byId.get("x1").spreadIndex, 1);
  assert.equal(byId.get("c1").spreadIndex, 2);
  assert.equal(byId.get("x1").wasSpread, true);
  assert.equal(byId.get("c1").wasSpread, true);
  assert.ok(isValidLatLon(byId.get("x1").offsetLat, byId.get("x1").offsetLon));
  assert.ok(isValidLatLon(byId.get("c1").offsetLat, byId.get("c1").offsetLon));
  const vX = latLonToVec3(byId.get("x1").offsetLat, byId.get("x1").offsetLon, 1);
  const vC = latLonToVec3(byId.get("c1").offsetLat, byId.get("c1").offsetLon, 1);
  assert.ok(Math.hypot(vX.x - vC.x, vX.y - vC.y, vX.z - vC.z) > 0.01, "偏移后出口与客户端应明显分离");
});

test("layers.ts 注册表、reason_code 人话翻译、普通用户脱敏与缺失不落 0", () => {
  const states = initialLayerStates();
  assert.deepEqual(GEO_GLOBE_LAYERS.map((l) => l.id), ["daynight", "atlas", "tor", "ooni", "radar"]);
  assert.equal(GEO_GLOBE_LAYERS[0].attribution, NASA_ATTRIBUTION);
  assert.equal(states.daynight.enabled, true);
  assert.equal(states.daynight.status, "builtin");
  for (const def of GEO_GLOBE_LAYERS) {
    assert.ok(def.licenseUrl.startsWith("https://"), `${def.id} 必须带 https 许可链接`);
    if (def.builtin) continue;
    assert.equal(states[def.id].enabled, false);
    assert.equal(states[def.id].status, "disabled");
  }

  // 所有 reason_code 对管理员有明确中文，对普通用户统一脱敏
  for (const code of Object.keys(LAYER_REASON_TEXT)) {
    const adminText = translateLayerReason(code, true);
    assert.ok(adminText && adminText.length >= 2);
    const userText = translateLayerReason(code, false);
    assert.equal(userText, code === "disabled" ? "已关闭" : "数据源暂不可用");
  }
  assert.equal(
    formatPublicLayerStatusText(undefined, { admin: false, masterEnabled: false }),
    "管理员已关闭公开数据图层",
  );
  assert.equal(
    formatPublicLayerStatusText({ status: "error", reason_code: "token_invalid" }, { admin: false, masterEnabled: true }),
    "数据源暂不可用",
  );
  assert.equal(
    formatPublicLayerStatusText({ status: "error", reason_code: "fetch_gate_deleted" }, { admin: true, masterEnabled: true }),
    "代拉 VPS 已删除",
  );

  // Atlas / Tor 严格过滤脏坐标和 0 计数
  const atlasPts = normalizeAtlasPoints({
    probes_total: 10,
    anchors_total: 1,
    grid_step_deg: 1,
    countries: [],
    points: [
      { lat: 31.2, lon: 121.4, count: 5, anchor_count: 1 },
      { lat: 99, lon: 0, count: 3, anchor_count: 0 },
      { lat: 0, lon: 0, count: 0, anchor_count: 0 },
      { lat: Number.NaN, lon: 10, count: 2, anchor_count: 0 },
    ],
  });
  assert.equal(atlasPts.length, 1);

  const torRows = normalizeTorCountries({
    total_relays: 10,
    total_bandwidth_bps: 1000,
    asns: [],
    countries: [
      { cc: "de", relays: 120, bandwidth_bps: 500 },
      { cc: "INVALID", relays: 50, bandwidth_bps: 200 },
      { cc: "US", relays: 0, bandwidth_bps: 100 },
    ],
  });
  assert.deepEqual(torRows, [{ cc: "DE", relays: 120, bandwidth_bps: 500 }]);

  // OONI 无记录国家不出现在 Map（不落 0），低覆盖测试保留标注
  const ooniMap = buildOoniCountryRates({
    since: "2026-12-15",
    until: "2026-12-22",
    tests: [
      {
        name: "psiphon",
        low_coverage: false,
        countries: [
          { cc: "CN", ok: 2, anomaly: 6, confirmed: 2, failure: 0, total: 10, anomaly_rate: 0.8 },
          { cc: "ZZ", ok: 0, anomaly: 0, confirmed: 0, failure: 0, total: 0 },
        ],
      },
      {
        name: "vanilla_tor",
        low_coverage: true,
        countries: [
          { cc: "IR", ok: 1, anomaly: 3, confirmed: 0, failure: 0, total: 4 },
        ],
      },
    ],
  });
  assert.equal(ooniMap.has("ZZ"), false);
  approx(ooniMap.get("CN").rate, 0.8, 1e-6);
  assert.equal(ooniMap.get("CN").lowCoverageOnly, false);
  approx(ooniMap.get("IR").rate, 0.75, 1e-6);
  assert.equal(ooniMap.get("IR").lowCoverageOnly, true);

  const radarMarkers = buildRadarCountryMarkers({
    outages: [{ locations: ["US", "ir"] }],
    anomalies: [{ locations: ["us", "DE"] }],
  });
  assert.deepEqual(radarMarkers, [
    { cc: "US", outages: 1, anomalies: 1 },
    { cc: "IR", outages: 1, anomalies: 0 },
    { cc: "DE", outages: 0, anomalies: 1 },
  ]);
});

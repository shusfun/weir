import { test } from "node:test";
import assert from "node:assert/strict";
import {
  computeHeroUsage,
  countUnknownInfraPlaces,
  formatUnknownInfraLabel,
  geoCoverageSourceLabel,
  geoCoverageStatusLabel,
  hasCoords,
  isNodeScopedPlace,
  mergeGeoCoverage,
  mergePlaceLiveDeltas,
  optimalCenterLon,
  shouldTriggerUnknownReload,
  unsupportedGeoCoverage,
} from "../src/lib/geo-map-model.ts";
import {
  aggregateClientPlaces,
  aggregationLevelOf,
  clientLocationKey,
  formatSplitRate,
  healthOf,
} from "../src/lib/geo-map-cluster.ts";
import {
  SpatialGrid,
  bundleArcs,
  computeArcControl,
  cullOverlappingLabels,
  distanceToQuad,
  pointOnQuad,
  spreadCoincidentPoints,
} from "../src/lib/geo-map-layout.ts";

const linearProject = (lon, lat) => ({ x: lon + 180, y: 90 - lat });

test("aggregationLevelOf 与 clientLocationKey 按缩放切换国家/城市并保持稳定键", () => {
  assert.equal(aggregationLevelOf(1), "country");
  assert.equal(aggregationLevelOf(1.5), "country");
  assert.equal(aggregationLevelOf(1.75), "city");
  assert.equal(aggregationLevelOf(4), "city");

  const sample = { country: "cn", country_name: "中国", city: "上海" };
  assert.equal(clientLocationKey(sample, "country"), "country:CN");
  assert.equal(clientLocationKey(sample, "city"), "city:CN:上海");
  assert.equal(clientLocationKey({ country: "", country_name: "", city: "" }, "country"), "country:UNKNOWN");
});

test("aggregateClientPlaces 正确汇总国家/城市、剥离未知位置且不平摊 unsplit 速率", () => {
  const places = [
    {
      id: "1", link_id: 1, link: "L1", user_id: 1, user: "a", gate_id: 1, node_id: 10, exit_id: "exit:1@1",
      via: "direct", country: "CN", country_name: "中国", province: "上海", city: "上海", lat: 31.23, lon: 121.47,
      asn: 4134, org: "Chinanet", carrier: "ct", conns: 10, rate: 1000, rate_split: "exact", bytes: 5000, errors: 0, low_goodput: 0, last_seen_at: "2026-12-22T00:00:00Z",
    },
    {
      id: "2", link_id: 2, link: "L2", user_id: 2, user: "b", gate_id: 1, node_id: 10, exit_id: "exit:1@1",
      via: "edge", country: "CN", country_name: "中国", province: "广东", city: "深圳", lat: 22.54, lon: 114.06,
      asn: 9808, org: "CMNET", carrier: "cm", colo: "HKG", conns: 20, rate: null, rate_split: "unsplit", bytes: 8000, errors: 12, low_goodput: 6, last_seen_at: "2026-12-22T00:00:00Z",
    },
    {
      id: "3", link_id: 3, link: "L3", user_id: 3, user: "c", gate_id: 2, node_id: 20, exit_id: "exit:2@2",
      via: "direct", country: "", country_name: "未知", conns: null, rate: null, rate_split: "unsplit", bytes: null, errors: null, low_goodput: null, last_seen_at: "2026-12-22T00:00:00Z",
    },
  ];

  const byCountry = aggregateClientPlaces(places, "country", linearProject);
  assert.equal(byCountry.unknown.length, 1, "缺失坐标的记录必须进入 unknown，不得落默认坐标");
  assert.equal(byCountry.clusters.length, 1);
  const cn = byCountry.clusters[0];
  assert.equal(cn.clientCount, 2);
  assert.equal(cn.userCount, 2);
  assert.equal(cn.rate, null, "存在 unsplit 时总 rate 不得伪装成完整合计");
  assert.equal(cn.exactRateSum, 1000);
  assert.equal(cn.hasUnsplit, true);
  assert.equal(cn.bytes, 13000);
  assert.equal(cn.health, "bad");
  assert.equal(cn.colos[0].key, "HKG");
  assert.equal(cn.carriers.length, 2);

  const byCity = aggregateClientPlaces(places, "city", linearProject);
  assert.equal(byCity.clusters.length, 2);
  assert.equal(byCity.unknown.length, 1);

  const fmt = (v) => (v === null ? "未知" : `${v} B/s`);
  assert.equal(formatSplitRate(cn, fmt, 9999), "1000 B/s + 分城市未知");
  assert.equal(formatSplitRate({ rate: null, hasUnsplit: true }, fmt, 9999), "合计 9999 B/s，分城市未知");
  assert.equal(formatSplitRate({ rate: null, hasUnsplit: true }, fmt, null), "分城市未知");
  assert.equal(formatSplitRate({ rate: 512, hasUnsplit: false }, fmt, 9999), "512 B/s");
});

test("spreadCoincidentPoints 在高缩放或强制展开时把重合点扇形分开并保留引导原点", () => {
  const markers = [
    { id: "g:1", kind: "gate", base: { x: 100, y: 100 }, priority: 10, radiusPx: 7 },
    { id: "x:1", kind: "exit", base: { x: 100, y: 100 }, priority: 8, radiusPx: 6 },
    { id: "place:1", kind: "client", base: { x: 100.5, y: 100.2 }, priority: 5, radiusPx: 6 },
  ];
  const lowZoom = spreadCoincidentPoints(markers, { k: 1, x: 0, y: 0 });
  assert.equal(lowZoom[0].stemFrom, undefined);

  const highZoom = spreadCoincidentPoints(markers, { k: 3, x: 0, y: 0 });
  assert.equal(highZoom.length, 3);
  for (let i = 0; i < highZoom.length; i++) {
    for (let j = i + 1; j < highZoom.length; j++) {
      const dist = Math.hypot(highZoom[i].screen.x - highZoom[j].screen.x, highZoom[i].screen.y - highZoom[j].screen.y);
      assert.ok(dist >= 20, `重合点应至少分开 20px，实际 ${dist.toFixed(1)}`);
    }
  }
  const hasStem = highZoom.filter((m) => m.stemFrom !== undefined).length;
  assert.equal(hasStem, 2, "中心点之外的两个外环点应保留引导线原点");
});

test("bundleArcs 与 computeArcControl 让同端点多条弧线对称错开不重叠", () => {
  const bundled = bundleArcs([
    { id: "a", fromKey: "CN", toKey: "JP" },
    { id: "b", fromKey: "JP", toKey: "CN" },
    { id: "c", fromKey: "CN", toKey: "JP" },
  ]);
  assert.equal(bundled[0].bundleCount, 3);
  assert.equal(bundled[1].bundleIndex, 1);

  const p0 = { x: 0, y: 0 };
  const p1 = { x: 200, y: 0 };
  const c0 = computeArcControl(p0, p1, 0, 3, 24);
  const c1 = computeArcControl(p0, p1, 1, 3, 24);
  const c2 = computeArcControl(p0, p1, 2, 3, 24);
  assert.ok(Math.abs(c1.y - c0.y) >= 20);
  assert.ok(Math.abs(c2.y - c1.y) >= 20);
  const mid0 = pointOnQuad(p0, c0, p1, 0.5);
  assert.ok(distanceToQuad(p0, c0, p1, mid0) < 1);
  assert.ok(distanceToQuad(p0, c2, p1, mid0) > 10, "不同错开层弧线中点应明显分离");
});

test("SpatialGrid 与 cullOverlappingLabels 与 healthOf 与 optimalCenterLon", () => {
  const grid = new SpatialGrid([
    { id: "a", screen: { x: 100, y: 100 }, radiusPx: 8 },
    { id: "b", screen: { x: 240, y: 180 }, radiusPx: 10 },
  ]);
  assert.equal(grid.findNearest(103, 98)?.id, "a");
  assert.equal(grid.findNearest(245, 182)?.id, "b");
  assert.equal(grid.findNearest(500, 500), null);

  const kept = cullOverlappingLabels([
    { id: "high", text: "东京", x: 100, y: 100, w: 40, h: 16, priority: 10 },
    { id: "overlap", text: "横滨", x: 110, y: 104, w: 40, h: 16, priority: 5 },
    { id: "far", text: "大阪", x: 220, y: 100, w: 40, h: 16, priority: 3 },
  ]);
  assert.deepEqual(kept.map((k) => k.id), ["high", "far"]);

  assert.equal(healthOf(null, null, null, 1), "unknown");
  assert.equal(healthOf(0, 0, 10, 1), "ok");
  assert.equal(healthOf(2, 1, 10, 1), "warn");
  assert.equal(healthOf(10, 5, 10, 1), "bad");

  const lon = optimalCenterLon([121, 139, -118, -74]);
  assert.ok(Number.isFinite(lon) && lon >= -180 && lon <= 180);
});

test("null/0 归属与 scope=node 不计入假用户且正确标记节点级记录", () => {
  assert.equal(isNodeScopedPlace({ scope: "node", user_id: null, link_id: null }), true);
  assert.equal(isNodeScopedPlace({ scope: "link", user_id: null, link_id: 2 }), true);
  assert.equal(isNodeScopedPlace({ scope: "link", user_id: 0, link_id: 2 }), true);
  assert.equal(isNodeScopedPlace({ scope: "link", user_id: 2, link_id: 0 }), true);
  assert.equal(isNodeScopedPlace({ scope: "link", user_id: -1, link_id: 2 }), true);
  assert.equal(isNodeScopedPlace({ scope: "link", user_id: 1, link_id: 10 }), false);

  const places = [
    {
      id: "link:1", scope: "link", link_id: 1, link: "L1", user_id: 1, user: "a", gate_id: 1, node_id: 10, exit_id: "exit:1@1",
      via: "direct", country: "JP", country_name: "日本", city: "东京", lat: 35.68, lon: 139.69,
      conns: 5, rate: 1000, rate_split: "exact", bytes: 5000, errors: 0, low_goodput: 0, last_seen_at: "2026-12-22T00:00:00Z",
    },
    {
      id: "node:102:null", scope: "node", link_id: null, link: "", user_id: null, user: "", gate_id: 1, node_id: 102, exit_id: "exit:1@1",
      via: "direct", country: "JP", country_name: "日本", city: "东京", lat: 35.68, lon: 139.69,
      possible_links: [{ id: 1, name: "L1", user_id: 1, user: "a" }],
      conns: 3, rate: 500, rate_split: "exact", bytes: 2000, errors: 0, low_goodput: 0, last_seen_at: "2026-12-22T00:00:00Z",
    },
    {
      id: "node:102:zero", scope: "link", link_id: 0, link: "", user_id: 0, user: "", gate_id: 1, node_id: 102, exit_id: "exit:1@1",
      via: "direct", country: "JP", country_name: "日本", city: "东京", lat: 35.68, lon: 139.69,
      conns: 2, rate: 300, rate_split: "exact", bytes: 1000, errors: 0, low_goodput: 0, last_seen_at: "2026-12-22T00:00:00Z",
    },
  ];

  const agg = aggregateClientPlaces(places, "city", linearProject);
  assert.equal(agg.clusters.length, 1);
  assert.equal(agg.clusters[0].clientCount, 3);
  assert.equal(agg.clusters[0].userCount, 1, "null 与 0 归属不得计为假用户");
  assert.equal(agg.clusters[0].nodeScopedCount, 2);
});

test("mergePlaceLiveDeltas 合并已知 id 且未知 id 只触发节流 reload 不凭增量画点", () => {
  const snapshot = [
    {
      id: "p1", scope: "link", link_id: 1, link: "L1", user_id: 1, user: "a", gate_id: 1, node_id: 10, exit_id: "exit:1@1",
      via: "direct", country: "CN", country_name: "中国", city: "上海", lat: 31.23, lon: 121.47,
      conns: 2, rate: 100, rate_split: "exact", bytes: 1000, errors: 1, low_goodput: 2, last_seen_at: "2026-12-22T00:00:00Z",
    },
  ];

  const empty = mergePlaceLiveDeltas(snapshot, new Map());
  assert.equal(empty.places, snapshot);
  assert.deepEqual(empty.unknownIds, []);

  const liveMap = new Map([
    ["p1", { id: "p1", conns: 9, rate: 4096, rate_split: "exact", last_seen_at: "2026-12-22T00:00:05Z" }],
    ["new-ghost", { id: "new-ghost", conns: 4, rate: 512, rate_split: "exact", errors: 0, low_goodput: 0, last_seen_at: "2026-12-22T00:00:05Z" }],
  ]);
  const merged = mergePlaceLiveDeltas(snapshot, liveMap);
  assert.equal(merged.places.length, 1, "未知 id 不得凭增量插入地图点");
  assert.equal(merged.places[0].conns, 9);
  assert.equal(merged.places[0].rate, 4096);
  assert.equal(merged.places[0].errors, 1, "增量省略 errors 时应保留快照值");
  assert.equal(merged.places[0].low_goodput, 2, "增量省略 low_goodput 时应保留快照值");
  assert.equal(merged.places[0].last_seen_at, "2026-12-22T00:00:05Z");
  assert.deepEqual(merged.unknownIds, ["new-ghost"]);

  const explicitNull = mergePlaceLiveDeltas(snapshot, new Map([
    ["p1", { id: "p1", conns: null, rate: null, rate_split: "unsplit", errors: null, low_goodput: null, last_seen_at: "2026-12-22T00:00:09Z" }],
  ]));
  assert.equal(explicitNull.places[0].conns, null);
  assert.equal(explicitNull.places[0].rate, null);
  assert.equal(explicitNull.places[0].rate_split, "unsplit");
  assert.equal(explicitNull.places[0].errors, null, "增量显式 null 时应覆盖为未知");
  assert.equal(explicitNull.places[0].low_goodput, null);

  const emptySnap = mergePlaceLiveDeltas([], liveMap);
  assert.equal(emptySnap.places.length, 0);
  assert.deepEqual(emptySnap.unknownIds, ["p1", "new-ghost"]);

  assert.equal(shouldTriggerUnknownReload([], null, 1000), false);
  assert.equal(shouldTriggerUnknownReload(["x"], null, 0), true);
  assert.equal(shouldTriggerUnknownReload(["x"], 10_000, 19_999), false);
  assert.equal(shouldTriggerUnknownReload(["x"], 10_000, 20_000), true);
});

test("geo_coverage 状态文案与合并、computeHeroUsage 今日/本月同源口径", () => {
  assert.equal(geoCoverageStatusLabel("unsupported_kernel_version"), "内核版本不支持");
  assert.equal(geoCoverageStatusLabel("unsupported_protocol"), "协议不支持");
  assert.equal(geoCoverageStatusLabel("db_unready"), "定位库未就绪");
  assert.equal(geoCoverageSourceLabel("xray"), "Xray");
  assert.equal(geoCoverageSourceLabel("sing-box"), "sing-box");

  const mergedCov = mergeGeoCoverage(
    [{ source: "xray", status: "supported" }, { source: "sing-box", node_id: 102, status: "unsupported_protocol", reason: "old" }],
    new Map([["sing-box:102", { source: "sing-box", node_id: 102, status: "unsupported_protocol", reason: "new" }]]),
  );
  const unsup = unsupportedGeoCoverage(mergedCov);
  assert.equal(unsup.length, 1);
  assert.equal(unsup[0].reason, "new");

  assert.deepEqual(computeHeroUsage([], null), { todayBytes: null, monthBytes: null });
  assert.deepEqual(computeHeroUsage([{ today_bytes: 100 }, { today_bytes: 250 }], 1000), { todayBytes: 350, monthBytes: 1000 });
  assert.deepEqual(computeHeroUsage([{ today_bytes: 100 }, { today_bytes: null }], undefined), { todayBytes: 100, monthBytes: null });
  assert.deepEqual(computeHeroUsage([{ today_bytes: 12_630_000_000 }], 0, { isDemo: true }), { todayBytes: 12_630_000_000, monthBytes: 12_630_000_000 });
  assert.deepEqual(computeHeroUsage([{ today_bytes: -5 }, { today_bytes: Number.NaN }], -1), { todayBytes: null, monthBytes: null });
});

test("hasCoords 拒绝 known:false 与缺失/越界坐标，保留 known:true 的 (0,0) 赤道真实点", () => {
  assert.equal(hasCoords({ known: false, lat: 0, lon: 0 }), false);
  assert.equal(hasCoords({ known: false, lat: 31.23, lon: 121.47 }), false);
  assert.equal(hasCoords({ known: true, lat: 0, lon: 0 }), true);
  assert.equal(hasCoords({ lat: 0, lon: 0 }), true);
  assert.equal(hasCoords({ lat: 31.23, lon: 121.47 }), true);
  assert.equal(hasCoords({ lat: null, lon: 121.47 }), false);
  assert.equal(hasCoords({ lat: undefined, lon: undefined }), false);
  assert.equal(hasCoords({ lat: Number.NaN, lon: 0 }), false);
  assert.equal(hasCoords({ lat: 0, lon: Number.POSITIVE_INFINITY }), false);
  assert.equal(hasCoords({ lat: 91, lon: 0 }), false);
  assert.equal(hasCoords({ lat: 0, lon: -181 }), false);
  assert.equal(hasCoords(null), false);
  assert.equal(hasCoords(undefined), false);

  const agg = aggregateClientPlaces(
    [
      {
        id: "unknown-zero", link_id: 1, link: "L1", user_id: 1, user: "a", gate_id: 1, node_id: 10, exit_id: "exit:1@1",
        via: "direct", country: "", country_name: "未知", known: false, lat: 0, lon: 0,
        conns: 1, rate: 0, rate_split: "exact", bytes: 0, errors: 0, low_goodput: 0, last_seen_at: "2026-12-22T00:00:00Z",
      },
      {
        id: "real-equator", link_id: 2, link: "L2", user_id: 2, user: "b", gate_id: 1, node_id: 10, exit_id: "exit:1@1",
        via: "direct", country: "GH", country_name: "加纳", known: true, lat: 0, lon: 0,
        conns: 2, rate: 1024, rate_split: "exact", bytes: 4096, errors: 0, low_goodput: 0, last_seen_at: "2026-12-22T00:00:00Z",
      },
    ],
    "country",
    linearProject,
  );
  assert.equal(agg.unknown.length, 1);
  assert.equal(agg.unknown[0].id, "unknown-zero");
  assert.equal(agg.clusters.length, 1);
  assert.equal(agg.clusters[0].places[0].id, "real-equator");

  const infra = countUnknownInfraPlaces(
    [
      { place: { known: false, lat: 0, lon: 0 } },
      { place: { known: true, lat: 0, lon: 0 } },
      { place: null },
    ],
    [
      { kind: "direct", place: { known: false, lat: 0, lon: 0 } },
      { kind: "block", place: { known: false, lat: 0, lon: 0 } },
      { kind: "socks5", to_gate: 2, place: { known: false, lat: 0, lon: 0 } },
      { kind: "socks5", place: { known: false, lat: 0, lon: 0 } },
      { kind: "http", place: { known: true, lat: 35.68, lon: 139.69 } },
    ],
  );
  assert.deepEqual(infra, { gates: 2, exits: 1 });
  assert.equal(formatUnknownInfraLabel(infra, false), "位置未知 · 2 台 VPS、1 个出口");
  assert.equal(formatUnknownInfraLabel(infra, true), "位置未知 · 2 台入口、1 个出口");
  assert.equal(formatUnknownInfraLabel({ gates: 0, exits: 0 }), "");
});

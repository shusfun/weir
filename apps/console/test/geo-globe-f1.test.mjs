import { test } from "node:test";
import assert from "node:assert/strict";
import {
  greatCircleSamples,
  isPointVisibleOnGlobe,
  selectVisibleGlobeLabels,
} from "../src/components/geo-globe/projection.ts";

test("F1 复现：isPointVisibleOnGlobe 严格剔除球背面点与无效向量", () => {
  const cam = { x: 0, y: 0, z: 3.5 };
  assert.equal(isPointVisibleOnGlobe({ x: 0, y: 0, z: 1 }, cam), true, "正对相机的点应可见");
  assert.equal(isPointVisibleOnGlobe({ x: 0, y: 0, z: -1 }, cam), false, "球背面点必须判不可见");
  assert.equal(isPointVisibleOnGlobe({ x: 1, y: 0, z: 0 }, cam), false, "地平线切线点低于默认阈值应判不可见");
  assert.equal(isPointVisibleOnGlobe({ x: 0.4, y: 0, z: 0.92 }, cam), true, "面向相机前方的点应可见");
  assert.equal(isPointVisibleOnGlobe({ x: 0, y: 0, z: 0 }, cam), false, "零向量应判不可见");
  assert.equal(isPointVisibleOnGlobe({ x: Number.NaN, y: 0, z: 1 }, cam), false, "NaN 点应判不可见");
  assert.equal(isPointVisibleOnGlobe({ x: 0, y: 0, z: 1 }, { x: 0, y: 0, z: 0 }), false, "零相机向量应判不可见");
});

test("F1 复现：selectVisibleGlobeLabels 重叠矩形只保留 1 个且窄屏默认隐藏常驻标签", () => {
  const dense = [
    { id: "g:5", text: "法兰克福枢纽", x: 100, y: 100, w: 96, h: 24, priority: 120, active: false },
    { id: "c:it", text: "意大利", x: 112, y: 118, w: 58, h: 24, priority: 80, active: false },
    { id: "c:eg", text: "埃及", x: 260, y: 200, w: 46, h: 24, priority: 70, active: false },
  ];
  const keptDesktop = selectVisibleGlobeLabels(dense, { compact: false, padPx: 8, maxCount: 10 });
  assert.deepEqual(
    keptDesktop.map((x) => x.id),
    ["g:5", "c:eg"],
    "法兰克福枢纽与意大利纵向重叠（间距不足 padPx=8）应只保留优先级更高的法兰克福枢纽",
  );

  // active 标签优先保留，即使原本 priority 较低
  const withActive = [
    { id: "g:5", text: "法兰克福枢纽", x: 100, y: 100, w: 96, h: 24, priority: 120, active: false },
    { id: "c:it", text: "意大利", x: 112, y: 118, w: 58, h: 24, priority: 80, active: true },
  ];
  const keptActive = selectVisibleGlobeLabels(withActive, { compact: false, padPx: 8, maxCount: 10 });
  assert.deepEqual(keptActive.map((x) => x.id), ["c:it"]);

  // 窄屏 compact 模式：默认隐藏常驻标签，仅保留 active（点选/悬停/聚焦）标签
  const keptCompactIdle = selectVisibleGlobeLabels(dense, { compact: true, padPx: 8, maxCount: 10 });
  assert.deepEqual(keptCompactIdle, []);

  const keptCompactActive = selectVisibleGlobeLabels(withActive, { compact: true, padPx: 8, maxCount: 10 });
  assert.deepEqual(keptCompactActive.map((x) => x.id), ["c:it"]);
});

test("F1 复现：大圆飞线最大高度不超过球半径 0.18 倍", () => {
  const radius = 1.004;
  const pts = greatCircleSamples(
    { lat: 51.51, lon: -0.13 },
    { lat: 43.65, lon: -79.38 },
    { radius, segments: 24, maxLift: 0.12 },
  );
  assert.ok(pts);
  const maxR = Math.max(...pts.map((p) => Math.hypot(p.x, p.y, p.z)));
  assert.ok(maxR <= radius * 1.18 + 1e-9, `弧顶 ${maxR} 不应超过 1.18R (${radius * 1.18})`);
  assert.ok(maxR <= radius * 1.12 + 1e-9, `弧顶 ${maxR} 应受限于 maxLift=0.12R`);
});

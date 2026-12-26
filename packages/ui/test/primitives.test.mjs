import { test } from "node:test";
import assert from "node:assert/strict";
import { cn } from "../src/cn.ts";
import { originFor, pressOrigin } from "../src/press-origin.ts";
import { prefersReducedMotion, readMotionTier } from "../src/motion.ts";
import { landDots } from "../src/land-dots.ts";

test("cn 合并冲突类，且不让 Weir 自定义字号类与颜色类互相覆盖", () => {
  assert.equal(cn("px-2 py-1", "px-4"), "py-1 px-4");
  assert.equal(cn("text-body", "text-[var(--weir-ink)]"), "text-body text-[var(--weir-ink)]");
  assert.equal(cn("text-warn", "text-meta", "text-[var(--weir-warn-ink)]"), "text-meta text-[var(--weir-warn-ink)]");
  assert.equal(cn("text-body", "text-meta"), "text-meta");
  assert.equal(cn("a", null, undefined, false, ["b", { c: true, d: false }]), "a b c");
});

test("pressOrigin 在无浏览器环境返回 null，originFor 按布局尺寸居中换算缩放元素的 transform-origin", () => {
  assert.equal(pressOrigin(), null);

  // 模拟 0.96 缩放中的弹窗：外框 left=108, top=104, width=384, height=192，但布局尺寸 400×200
  const scaledEl = {
    offsetWidth: 400,
    offsetHeight: 200,
    getBoundingClientRect: () => ({ left: 108, top: 104, width: 384, height: 192 }),
  };
  // 中心点 (300, 200) → 布局左上角 (100, 100) → 按压点 (150, 120) 对应 (50px 20px)
  assert.equal(originFor(scaledEl, { x: 150, y: 120 }), "50px 20px");

  // offsetWidth / offsetHeight 为 0 时回落 bounding rect
  const fallbackEl = {
    offsetWidth: 0,
    offsetHeight: 0,
    getBoundingClientRect: () => ({ left: 20, top: 40, width: 100, height: 50 }),
  };
  assert.equal(originFor(fallbackEl, { x: 45.4, y: 65.6 }), "25px 26px");
});

test("readMotionTier 与 prefersReducedMotion 处理 SSR、data-motion 与系统偏好", () => {
  const prevDoc = Object.getOwnPropertyDescriptor(globalThis, "document");
  const prevWin = Object.getOwnPropertyDescriptor(globalThis, "window");
  const prevNav = Object.getOwnPropertyDescriptor(globalThis, "navigator");

  const restore = () => {
    if (prevDoc) Object.defineProperty(globalThis, "document", prevDoc);
    else delete globalThis.document;
    if (prevWin) Object.defineProperty(globalThis, "window", prevWin);
    else delete globalThis.window;
    if (prevNav) Object.defineProperty(globalThis, "navigator", prevNav);
    else delete globalThis.navigator;
  };

  try {
    // SSR 默认 balanced / false
    delete globalThis.document;
    delete globalThis.window;
    assert.equal(readMotionTier(), "balanced");
    assert.equal(prefersReducedMotion(), false);

    // 显式 data-motion 优先
    Object.defineProperty(globalThis, "document", {
      value: { documentElement: { dataset: { motion: "full" } } },
      configurable: true,
    });
    assert.equal(readMotionTier(), "full");
    assert.equal(prefersReducedMotion(), false);

    globalThis.document.documentElement.dataset.motion = "lite";
    assert.equal(readMotionTier(), "lite");
    assert.equal(prefersReducedMotion(), true);

    // 无效 data-motion 回落系统偏好（prefers-reduced-motion: reduce → lite）
    globalThis.document.documentElement.dataset.motion = "invalid";
    Object.defineProperty(globalThis, "window", {
      value: { matchMedia: (q) => ({ matches: q.includes("reduce") }) },
      configurable: true,
    });
    Object.defineProperty(globalThis, "navigator", {
      value: { connection: { saveData: false } },
      configurable: true,
    });
    assert.equal(readMotionTier(), "lite");
    assert.equal(prefersReducedMotion(), true);

    // saveData=true → lite
    globalThis.window.matchMedia = () => ({ matches: false });
    globalThis.navigator.connection.saveData = true;
    assert.equal(readMotionTier(), "lite");

    // 均关闭 → balanced
    globalThis.navigator.connection.saveData = false;
    assert.equal(readMotionTier(), "balanced");
    assert.equal(prefersReducedMotion(), false);
  } finally {
    restore();
  }
});

test("landDots 为非空合法经纬度数组", () => {
  assert.ok(Array.isArray(landDots) && landDots.length > 0, "landDots 应为非空数组");
  for (const pair of landDots) {
    assert.equal(pair.length, 2);
    const [lat, lon] = pair;
    assert.ok(Number.isFinite(lat) && lat >= -90 && lat <= 90, `非法纬度: ${lat}`);
    assert.ok(Number.isFinite(lon) && lon >= -180 && lon <= 180, `非法经度: ${lon}`);
  }
});

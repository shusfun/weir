import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (
      (specifier.startsWith("./") || specifier.startsWith("../")) &&
      !/\.[a-z0-9]+$/i.test(specifier) &&
      context.parentURL?.startsWith("file:")
    ) {
      const parentDir = path.dirname(fileURLToPath(context.parentURL));
      for (const ext of [".ts", ".tsx", "/index.ts", "/index.tsx"]) {
        const candidate = path.join(parentDir, specifier + ext);
        if (fs.existsSync(candidate)) {
          return { url: pathToFileURL(candidate).href, shortCircuit: true };
        }
      }
    }
    return nextResolve(specifier, context);
  },
});

const {
  FAB_BLOCKER_SELECTOR,
  attachFabDodge,
  clipRect,
  collectVisibleBlockers,
  computeCandidateZones,
  computeFabDodge,
  rectsIntersect,
} = await import("../src/lib/fab-dodge.ts");

const mobileViewport = {
  width: 390,
  height: 844,
  minTop: 65,
  minLeft: 13,
  marginRight: 13,
  marginBottom: 13,
  fabWidth: 45,
  fabHeight: 45,
};

const desktopViewport = {
  width: 1440,
  height: 900,
  minTop: 65,
  minLeft: 249,
  marginRight: 25,
  marginBottom: 25,
  fabWidth: 45,
  fabHeight: 45,
};

test("FAB_BLOCKER_SELECTOR 覆盖告警横幅与可交互控件", () => {
  for (const token of [
    "button",
    "a[href]",
    "input",
    '[data-slot="search-input"]',
    '[data-slot="notice"]',
    '[data-slot="insight-banner"]',
    '[role="alert"]',
    '[role="switch"]',
    '[data-slot="card-action"]',
  ]) {
    assert.ok(FAB_BLOCKER_SELECTOR.includes(token), `选择器缺少 ${token}`);
  }
});

test("rectsIntersect 与 clipRect 精确判定相交与裁剪边界", () => {
  const a = { left: 100, top: 100, right: 145, bottom: 145 };
  assert.equal(rectsIntersect(a, { left: 146, top: 100, right: 200, bottom: 145 }, 0), false);
  assert.equal(rectsIntersect(a, { left: 146, top: 100, right: 200, bottom: 145 }, 5), true);
  assert.deepEqual(
    clipRect({ left: 10, top: 50, right: 300, bottom: 200 }, { left: 0, top: 100, right: 200, bottom: 180 }),
    { left: 10, top: 100, right: 200, bottom: 180 },
  );
  assert.equal(
    clipRect({ left: 10, top: 10, right: 50, bottom: 50 }, { left: 100, top: 100, right: 200, bottom: 200 }),
    null,
  );
});

test("无相交时保持原位", () => {
  const blockers = [{ left: 13, top: 200, right: 377, bottom: 248 }];
  const res = computeFabDodge(mobileViewport, blockers);
  assert.equal(res.placement, "base");
  assert.equal(res.dodged, false);
  assert.equal(res.compact, false);
  assert.equal(res.translateX, 0);
  assert.equal(res.translateY, 0);
});

test("390 宽下与搜索框相交时避让至不重叠位置（可超过旧 72px 上限）", () => {
  // 模拟搜索框位于右下角且高度较高，需要上移超过 72px 才能彻底避开。
  const searchRect = { left: 13, top: 730, right: 377, bottom: 825 };
  const res = computeFabDodge(mobileViewport, [searchRect]);
  assert.equal(res.dodged, true);
  assert.equal(res.compact, false);
  assert.equal(res.placement, "lift");
  assert.equal(rectsIntersect(res.rect, searchRect, 0), false);
  assert.ok(res.translateY < -72, `预期上移超过 72px，实际 ${res.translateY}`);
  assert.ok(res.rect.top >= mobileViewport.minTop);
});

test("390 宽下与高且宽的告警横幅相交时不跳过，避让到横幅上方", () => {
  // 旧逻辑会跳过 height > 72 且 width > 65% 的 Notice 横幅，导致压住右上角。
  const noticeRect = { left: 13, top: 690, right: 377, bottom: 830 };
  const res = computeFabDodge(mobileViewport, [noticeRect]);
  assert.equal(res.dodged, true);
  assert.equal(res.compact, false);
  assert.equal(rectsIntersect(res.rect, noticeRect, 0), false);
  assert.ok(res.rect.bottom <= noticeRect.top - 9);
});

test("1440 宽下紧贴末行链接右缘（间距 < pad）时也避让", () => {
  // baseLeft = 1440 - 25 - 45 = 1370; 链接右缘 1366，仅差 4px。
  const linkRect = { left: 1200, top: 838, right: 1366, bottom: 862 };
  const res = computeFabDodge(desktopViewport, [linkRect]);
  assert.equal(res.dodged, true);
  assert.equal(res.compact, false);
  assert.equal(rectsIntersect(res.rect, linkRect, 0), false);
});

test("右侧整列受阻但左下角空闲时停靠 bottom-left", () => {
  const rightColumn = [
    { left: 1300, top: 450, right: 1420, bottom: 880 },
  ];
  const res = computeFabDodge(desktopViewport, rightColumn);
  assert.equal(res.dodged, true);
  assert.equal(res.compact, false);
  assert.equal(res.placement, "bottom-left");
  assert.equal(rectsIntersect(res.rect, rightColumn[0], 0), false);
  assert.ok(res.rect.left >= desktopViewport.minLeft);
});

test("视口太小时兜底为 compact 且保持原位标记", () => {
  const tinyViewport = {
    width: 120,
    height: 110,
    minTop: 65,
    minLeft: 13,
    marginRight: 13,
    marginBottom: 13,
    fabWidth: 45,
    fabHeight: 45,
  };
  const res = computeFabDodge(tinyViewport, [{ left: 0, top: 0, right: 120, bottom: 110 }]);
  assert.equal(res.placement, "compact");
  assert.equal(res.compact, true);
  assert.equal(res.dodged, true);
  assert.equal(res.translateX, 0);
  assert.equal(res.translateY, 0);
});

test("全宽障碍物占满可停靠区时兜底为 compact 而非硬停重叠位", () => {
  const fullBlock = [{ left: 0, top: 65, right: 390, bottom: 844 }];
  const res = computeFabDodge(mobileViewport, fullBlock);
  assert.equal(res.placement, "compact");
  assert.equal(res.compact, true);
  assert.equal(res.dodged, true);
});

test("滚动中若原位仍受阻且上一停靠位依然安全，保持上一停靠位避免抖动", () => {
  const blocker = { left: 13, top: 750, right: 377, bottom: 825 };
  const first = computeFabDodge(mobileViewport, [blocker]);
  assert.equal(first.placement, "lift");
  // 障碍物轻微下移 4px，但仍阻挡原位；上一停靠位仍无相交，应保持不变。
  const slightlyMoved = { left: 13, top: 754, right: 377, bottom: 829 };
  const second = computeFabDodge(mobileViewport, [slightlyMoved], {
    prev: { placement: first.placement, translateX: first.translateX, translateY: first.translateY },
  });
  assert.equal(second.placement, first.placement);
  assert.equal(second.translateX, first.translateX);
  assert.equal(second.translateY, first.translateY);
});

test("computeCandidateZones 与 collectVisibleBlockers 仅对候选停靠区内的节点调用 getComputedStyle", () => {
  const zones = computeCandidateZones(desktopViewport);
  assert.equal(zones.length, 2, "桌面视口应同时包含右侧与左侧两个候选停靠竖条");
  const env = installDom({ width: desktopViewport.width, height: desktopViewport.height });
  try {
    const win = env.window;
    const doc = win.document;
    const fab = doc.createElement("button");
    fab.className = "dsh-fab";
    doc.body.appendChild(fab);

    const makeBtn = (left, top, width, height) => {
      const btn = doc.createElement("button");
      btn.getBoundingClientRect = () => ({
        left,
        top,
        right: left + width,
        bottom: top + height,
        width,
        height,
        x: left,
        y: top,
        toJSON: () => ({}),
      });
      doc.body.appendChild(btn);
      return btn;
    };

    // 大量处于页面中部的表格按钮（候选停靠区外）
    for (let i = 0; i < 40; i += 1) {
      makeBtn(520, 120 + i * 16, 120, 14);
    }
    // 1 个位于右下停靠区内的按钮
    const insideRight = makeBtn(1375, 835, 40, 32);

    const origGetComputedStyle = win.getComputedStyle.bind(win);
    const styledNodes = [];
    win.getComputedStyle = (el, pseudo) => {
      styledNodes.push(el);
      return origGetComputedStyle(el, pseudo);
    };
    try {
      const blockers = collectVisibleBlockers(fab, desktopViewport);
      assert.equal(blockers.length, 1);
      assert.ok(styledNodes.includes(insideRight), "候选区内节点应做可见性校验");
      assert.equal(styledNodes.length, 1, `候选区外节点不应调用 getComputedStyle，实际调用 ${styledNodes.length} 次`);
    } finally {
      win.getComputedStyle = origGetComputedStyle;
    }
  } finally {
    env.dispose();
  }
});

test("attachFabDodge 在 DOM 中识别告警横幅、应用 compact 与 reducedMotion", () => {
  const env = installDom({ width: 390, height: 844 });
  try {
    const win = env.window;
    const doc = win.document;
    const origRaf = win.requestAnimationFrame;
    const origCancelRaf = win.cancelAnimationFrame;
    win.requestAnimationFrame = (cb) => {
      cb(0);
      return 1;
    };
    win.cancelAnimationFrame = () => {};
    try {
      const fab = doc.createElement("button");
      fab.className = "dsh-fab";
      fab.style.bottom = "13px";
      fab.style.right = "13px";
      Object.defineProperty(fab, "offsetWidth", { value: 45, configurable: true });
      Object.defineProperty(fab, "offsetHeight", { value: 45, configurable: true });
      doc.body.appendChild(fab);

      const main = doc.createElement("main");
      main.className = "shell-main";
      const notice = doc.createElement("div");
      notice.setAttribute("data-slot", "notice");
      notice.getBoundingClientRect = () => ({
        left: 13,
        top: 70,
        right: 377,
        bottom: 840,
        width: 364,
        height: 770,
        x: 13,
        y: 70,
        toJSON: () => ({}),
      });
      main.appendChild(notice);
      doc.body.appendChild(main);

      const dispose = attachFabDodge(fab, { reducedMotion: true });
      assert.equal(fab.style.transition, "none");
      assert.equal(fab.dataset.dodged, "true");
      assert.equal(fab.dataset.fabCompact, "true");
      assert.equal(fab.dataset.fabPlacement, "compact");
      assert.notEqual(fab.style.pointerEvents, "none");
      assert.ok(parseFloat(fab.style.opacity) < 1);
      dispose();
      assert.equal(fab.style.transition, "");
    } finally {
      win.requestAnimationFrame = origRaf;
      win.cancelAnimationFrame = origCancelRaf;
    }
  } finally {
    env.dispose();
  }
});

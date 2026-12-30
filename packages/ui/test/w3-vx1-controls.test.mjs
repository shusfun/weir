import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;

function defineMetrics(el, metrics) {
  for (const [key, value] of Object.entries(metrics)) {
    Object.defineProperty(el, key, {
      configurable: true,
      get: () => value,
    });
  }
}

function mockNarrowMedia(dom, matches) {
  const listeners = new Set();
  const mq = {
    media: "(max-width: 639.98px)",
    matches,
    addEventListener(type, fn) {
      if (type === "change") listeners.add(fn);
    },
    removeEventListener(type, fn) {
      if (type === "change") listeners.delete(fn);
    },
    addListener(fn) {
      listeners.add(fn);
    },
    removeListener(fn) {
      listeners.delete(fn);
    },
    dispatch(next) {
      mq.matches = next;
      for (const fn of listeners) fn({ matches: next, media: mq.media });
    },
  };
  dom.window.matchMedia = (query) => (query.includes("639.98") ? mq : {
    media: query,
    matches: false,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
  });
  globalThis.matchMedia = dom.window.matchMedia.bind(dom.window);
  return mq;
}

test("VX1-1: DialogFooter 固定底栏与滚动区在未滚到底时同步标记分隔与渐隐，滚到底后两者撤掉", async () => {
  const dom = installDom({ width: 390, height: 844 });
  try {
    const {
      Dialog,
      DialogContent,
      DialogDescription,
      DialogFooter,
      DialogPinned,
      DialogTitle,
    } = await import("../src/dialog.tsx");

    const mounted = dom.mount(
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "lg" },
          h(DialogTitle, { className: "sr-only" }, "确认批量添加分流规则？"),
          h(DialogDescription, { className: "sr-only" }, "请核对订阅与内核的影响"),
          h(DialogPinned, { divider: true }, h("span", null, "确认批量添加分流规则？")),
          h("div", { style: { height: "1200px" } }, "7 个客户端预览行"),
          h(
            DialogFooter,
            null,
            h("button", { type: "button" }, "取消"),
            h("button", { type: "button" }, "确认添加"),
          ),
        ),
      ),
    );
    try {
      const body = dom.document.querySelector('[data-slot="dialog-body"]');
      const host = dom.document.querySelector('[data-slot="dialog-footer-host"]');
      const footer = dom.document.querySelector('[data-slot="dialog-footer"]');
      const pinned = dom.document.querySelector('[data-slot="dialog-pinned"]');
      const viewport = body?.querySelector('[data-slot="scroll-area-viewport"]');
      assert.ok(body && host && footer && pinned && viewport, "应渲染弹窗正文、固定头、底栏宿主与底栏");
      assert.equal(pinned.getAttribute("data-divider"), "true", "顶部 DialogPinned data-divider 契约不变");

      let scrollTop = 0;
      defineMetrics(viewport, { scrollHeight: 900, clientHeight: 400 });
      Object.defineProperty(viewport, "scrollTop", {
        configurable: true,
        get: () => scrollTop,
        set: (v) => { scrollTop = v; },
      });

      await dom.act(async () => {
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(
        body.getAttribute("data-overflow-bottom"),
        "true",
        "未滚到底时滚动区应带 data-overflow-bottom=true",
      );
      assert.equal(
        host.getAttribute("data-overflow-bottom"),
        "true",
        "未滚到底时固定底栏宿主应带 data-overflow-bottom=true",
      );
      assert.equal(
        footer.getAttribute("data-divider"),
        "true",
        "未滚到底时固定底栏应带 data-divider=true 分隔标记",
      );

      await dom.act(async () => {
        scrollTop = 500;
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(body.getAttribute("data-overflow-bottom"), null, "滚到底后滚动区应撤掉渐隐标记");
      assert.equal(host.getAttribute("data-overflow-bottom"), null, "滚到底后底栏宿主应撤掉溢出标记");
      assert.equal(footer.getAttribute("data-divider"), null, "滚到底后固定底栏应撤掉分隔标记");
    } finally {
      await dom.act(async () => {
        await Promise.resolve();
      });
      mounted.unmount();
    }
  } finally {
    await dom.act(async () => {
      await Promise.resolve();
    });
    dom.dispose();
  }
});

test("VX1-2: 窄屏下 Select 改用底部面板且 side 不向上；长标题完整呈现且不被 nowrap/truncate 挤压", async () => {
  const dom = installDom({ width: 390, height: 844 });
  try {
    mockNarrowMedia(dom, true);
    const selectMod = await import("../src/select.tsx");
    assert.equal(
      typeof selectMod.resolveSelectPlacement,
      "function",
      "select.tsx 应导出 resolveSelectPlacement 纯函数",
    );

    const narrowPlacement = selectMod.resolveSelectPlacement(
      "top",
      { side: "flip", align: "shift", fallbackAxisSide: "none" },
      true,
      true,
    );
    assert.equal(narrowPlacement.sheet, true, "窄屏应启用底部面板模式");
    assert.notEqual(narrowPlacement.side, "top", "窄屏 side 不得向上");
    assert.equal(narrowPlacement.collisionAvoidance.side, "none", "窄屏不应自动翻到上方");
    assert.equal(narrowPlacement.alignItemWithTrigger, false, "窄屏底部面板不与触发器重合对齐");

    const desktopPlacement = selectMod.resolveSelectPlacement(
      "bottom",
      { side: "flip", align: "shift", fallbackAxisSide: "none" },
      true,
      false,
    );
    assert.equal(desktopPlacement.sheet, false, "桌面端不启用底部面板");
    assert.equal(desktopPlacement.collisionAvoidance.side, "flip", "桌面端保留碰撞翻转");

    const longTitle = "东京住宅落地（多 VPS 实测通过）";
    const mounted = dom.mount(
      h(
        selectMod.Select,
        { open: true, value: "tokyo" },
        h(selectMod.SelectTrigger, null, h(selectMod.SelectValue, null, longTitle)),
        h(
          selectMod.SelectContent,
          { side: "top", align: "start", alignItemWithTrigger: false },
          h(selectMod.SelectItem, { value: "tokyo" }, longTitle),
          h(selectMod.SelectItem, { value: "london" }, "伦敦备用落地（仅中心测通）"),
        ),
      ),
    );
    try {
      await dom.act(async () => {
        await Promise.resolve();
      });
      const positioner = dom.document.querySelector('[data-slot="select-content"]')?.parentElement;
      const popup = dom.document.querySelector('[data-slot="select-content"]');
      const selectedItem = dom.document.querySelector('[role="option"][aria-selected="true"]');
      const itemText = selectedItem?.querySelector("div, span");
      assert.ok(positioner && popup && selectedItem, "应渲染 Select Positioner、Popup 与选中项");
      assert.equal(positioner.getAttribute("data-sheet"), "true", "窄屏 Positioner 应标记 data-sheet=true");
      assert.notEqual(positioner.getAttribute("data-side"), "top", "窄屏浮层 data-side 不得为 top");
      assert.equal(popup.getAttribute("data-sheet"), "true", "窄屏 Popup 应标记 data-sheet=true");
      assert.ok(
        selectedItem.textContent?.includes(longTitle),
        `选中项 DOM 应完整包含长标题，实际: "${selectedItem.textContent}"`,
      );
      assert.equal(
        /\b(?:truncate|whitespace-nowrap)\b/.test(itemText?.className ?? ""),
        false,
        `SelectItem 文本容器不应使用 truncate 或 whitespace-nowrap 强制截断，实际: "${itemText?.className}"`,
      );
    } finally {
      await dom.act(async () => {
        await Promise.resolve();
      });
      mounted.unmount();
    }
  } finally {
    await dom.act(async () => {
      await Promise.resolve();
    });
    dom.dispose();
  }
});

test("VX1-5: computeHorizontalOverflow 与 buildTabsMaskImage 在左/右/双侧溢出下正确返回渐隐", async () => {
  const { computeHorizontalOverflow, buildTabsMaskImage } = await import("../src/tabs.tsx");

  assert.deepEqual(
    computeHorizontalOverflow({ scrollLeft: 0, clientWidth: 300, scrollWidth: 300 }),
    { left: false, right: false },
  );
  assert.deepEqual(
    computeHorizontalOverflow({ scrollLeft: 0, clientWidth: 300, scrollWidth: 620 }),
    { left: false, right: true },
  );
  assert.deepEqual(
    computeHorizontalOverflow({ scrollLeft: 320, clientWidth: 300, scrollWidth: 620 }),
    { left: true, right: false },
  );
  assert.deepEqual(
    computeHorizontalOverflow({ scrollLeft: 120, clientWidth: 300, scrollWidth: 620 }),
    { left: true, right: true },
  );

  assert.equal(buildTabsMaskImage({ left: false, right: false }), undefined);

  const leftOnly = buildTabsMaskImage({ left: true, right: false });
  assert.ok(leftOnly, "左侧溢出应返回 maskImage");
  assert.match(leftOnly, /transparent 0px/, "左侧溢出应从 0px transparent 起步");
  assert.match(leftOnly, /rgb\(0 0 0 \/ 0\.18\)/, "左侧溢出应在 25px 处仍保持低透明度以便越过空白边距");
  assert.doesNotMatch(leftOnly, /transparent 100%/, "仅左侧溢出时右端不应渐隐");

  const rightOnly = buildTabsMaskImage({ left: false, right: true });
  assert.ok(rightOnly, "右侧溢出应返回 maskImage");
  assert.match(rightOnly, /^linear-gradient\(to right, black 0px,/, "仅右侧溢出时左端应保持实心");
  assert.match(rightOnly, /transparent 100%\)$/, "右侧溢出应渐隐到 100% transparent");

  const both = buildTabsMaskImage({ left: true, right: true });
  assert.ok(both, "双侧溢出应返回 maskImage");
  assert.match(both, /transparent 0px/, "双侧溢出左端应渐隐");
  assert.match(both, /transparent 100%\)$/, "双侧溢出右端应渐隐");
  assert.doesNotMatch(both, /calc\(100% - calc\(/, "不应嵌套多余 calc()");
});

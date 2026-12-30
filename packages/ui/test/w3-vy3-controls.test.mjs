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
  dom.window.matchMedia = (query) =>
    query.includes("639.98")
      ? mq
      : {
          media: query,
          matches: false,
          addEventListener() {},
          removeEventListener() {},
          addListener() {},
          removeListener() {},
        };
  globalThis.matchMedia = dom.window.matchMedia.bind(dom.window);
  return mq;
}

test("W3-VA5-B-04: 窄屏 Select 底部面板打开时遮盖下层弹窗拖拽柄，关闭与桌面态均不遮盖", async () => {
  const dom = installDom({ width: 390, height: 844 });
  try {
    const mq = mockNarrowMedia(dom, true);
    const { Dialog, DialogContent, DialogDescription, DialogTitle } = await import(
      "../src/dialog.tsx"
    );
    const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = await import(
      "../src/select.tsx"
    );

    const renderScene = (selectOpen) =>
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "lg", "data-testid": "host-drawer" },
          h(DialogTitle, null, "香港主力-VLESS"),
          h(DialogDescription, null, "节点编辑抽屉"),
          h(
            Select,
            { open: selectOpen, value: "tokyo" },
            h(SelectTrigger, null, h(SelectValue, null, "东京住宅落地")),
            h(
              SelectContent,
              { align: "start", alignItemWithTrigger: false },
              h(SelectItem, { value: "tokyo" }, "东京住宅落地"),
              h(SelectItem, { value: "london" }, "伦敦备用落地"),
            ),
          ),
        ),
      );

    const mounted = dom.mount(renderScene(false));
    try {
      const drawer = dom.document.querySelector('[data-testid="host-drawer"]');
      assert.ok(drawer, "应渲染外层抽屉");
      assert.ok(drawer.querySelector('[data-slot="dialog-handle"]'), "抽屉应渲染自身拖拽柄");
      assert.equal(drawer.getAttribute("data-covered"), null, "Select 关闭时抽屉不应被标记 data-covered");

      mounted.rerender(renderScene(true));
      await dom.act(async () => {
        await Promise.resolve();
      });
      const sheetPopup = dom.document.querySelector('[data-slot="select-content"]');
      assert.ok(sheetPopup, "打开后应渲染 Select 面板");
      assert.equal(sheetPopup.getAttribute("data-sheet"), "true", "窄屏 Select 应处于底部面板模式");
      assert.equal(drawer.getAttribute("data-depth"), "0", "底部面板不应抬高或改动弹窗自身 depth");
      assert.equal(
        drawer.getAttribute("data-covered"),
        "true",
        "底部面板打开时下层弹窗应标记 data-covered=true 以隐藏拖拽柄",
      );

      // 打开期间若切换为桌面宽屏（不再是底部面板），应立即撤掉遮盖
      await dom.act(async () => {
        mq.dispatch(false);
      });
      assert.equal(
        sheetPopup.getAttribute("data-sheet"),
        null,
        "宽屏下 Select 不再是底部面板",
      );
      assert.equal(
        drawer.getAttribute("data-covered"),
        null,
        "桌面下拉浮层无拖拽柄，不应把下层弹窗标记为 data-covered",
      );

      // 切回窄屏应重新遮盖
      await dom.act(async () => {
        mq.dispatch(true);
      });
      assert.equal(drawer.getAttribute("data-covered"), "true", "切回窄屏底部面板时应恢复遮盖标记");

      // 关闭 Select 后应撤掉遮盖
      mounted.rerender(renderScene(false));
      await dom.act(async () => {
        await Promise.resolve();
      });
      assert.equal(
        drawer.getAttribute("data-covered"),
        null,
        "底部面板关闭后应撤掉下层弹窗的 data-covered 标记",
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

test("W3-VA5-B-03: SelectItem 选中态具备可辨认的背景色语义类，而非仅加粗", async () => {
  const dom = installDom({ width: 390, height: 844 });
  try {
    mockNarrowMedia(dom, true);
    const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = await import(
      "../src/select.tsx"
    );

    const mounted = dom.mount(
      h(
        Select,
        { open: true, value: "tokyo" },
        h(SelectTrigger, null, h(SelectValue, null, "东京住宅落地")),
        h(
          SelectContent,
          null,
          h(SelectItem, { value: "tokyo" }, "东京住宅落地"),
          h(SelectItem, { value: "london" }, "伦敦备用落地"),
        ),
      ),
    );
    try {
      await dom.act(async () => {
        await Promise.resolve();
      });
      const selectedItem = dom.document.querySelector('[role="option"][aria-selected="true"]');
      assert.ok(selectedItem, "应渲染选中项");
      const tokens = selectedItem.className.split(/\s+/).filter(Boolean);
      const hasSelectedBg = tokens.some((t) => /^data-\[selected\]:bg-\[var\(--weir-[\w-]+\)\]$/.test(t));
      assert.equal(
        hasSelectedBg,
        true,
        `SelectItem 选中态应带语义背景色类，而非仅 font-semibold，实际: ${selectedItem.className}`,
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

test("W3-VA5-E-04: computeOverflowTop 与底部判断对称，保留 1px 亚像素容差", async () => {
  const scrollMod = await import("../src/dialog-scroll.ts");
  assert.equal(typeof scrollMod.computeOverflowTop, "function", "dialog-scroll.ts 应导出 computeOverflowTop");
  assert.equal(scrollMod.computeOverflowTop({ scrollHeight: 900, clientHeight: 400, scrollTop: -2 }), false);
  assert.equal(scrollMod.computeOverflowTop({ scrollHeight: 900, clientHeight: 400, scrollTop: 0 }), false);
  assert.equal(scrollMod.computeOverflowTop({ scrollHeight: 900, clientHeight: 400, scrollTop: 0.8 }), false);
  assert.equal(scrollMod.computeOverflowTop({ scrollHeight: 900, clientHeight: 400, scrollTop: 1 }), false);
  assert.equal(scrollMod.computeOverflowTop({ scrollHeight: 900, clientHeight: 400, scrollTop: 1.1 }), true);
  assert.equal(scrollMod.computeOverflowTop({ scrollHeight: 900, clientHeight: 400, scrollTop: 120 }), true);

  assert.equal(typeof scrollMod.computeOverflowBottom, "function");
  assert.equal(scrollMod.computeOverflowBottom({ scrollHeight: 900, clientHeight: 400, scrollTop: 0 }), true);
  assert.equal(scrollMod.computeOverflowBottom({ scrollHeight: 900, clientHeight: 400, scrollTop: 499 }), false);
  assert.equal(scrollMod.computeOverflowBottom({ scrollHeight: 900, clientHeight: 400, scrollTop: 500 }), false);
});

test("W3-VA5-E-04: 弹窗向下滚动后固定标题区出现分隔标记，回到顶部撤掉，且保留 DialogPinned divider 契约", async () => {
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
          h(DialogTitle, null, "确认批量添加分流规则？"),
          h(DialogDescription, null, "请核对订阅与内核的影响后再确认保存。"),
          h(DialogPinned, { divider: true }, h("span", null, "顶部固定栏")),
          h("div", { style: { height: "1200px" } }, "长列表"),
          h(DialogFooter, null, h("button", { type: "button" }, "取消")),
        ),
      ),
    );
    try {
      const header = dom.document.querySelector('[data-slot="dialog-pinned-header"]');
      const pinned = dom.document.querySelector('[data-slot="dialog-pinned"]');
      const body = dom.document.querySelector('[data-slot="dialog-body"]');
      const viewport = body?.querySelector('[data-slot="scroll-area-viewport"]');
      assert.ok(header && pinned && body && viewport, "应渲染固定头、DialogPinned 与滚动视口");
      assert.equal(pinned.getAttribute("data-divider"), "true", "DialogPinned divider 契约应保持不变");

      let scrollTop = 0;
      defineMetrics(viewport, { scrollHeight: 900, clientHeight: 400 });
      Object.defineProperty(viewport, "scrollTop", {
        configurable: true,
        get: () => scrollTop,
        set: (v) => {
          scrollTop = v;
        },
      });

      await dom.act(async () => {
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(header.getAttribute("data-overflow-top"), null, "在顶部时标题区不应带 data-overflow-top");
      assert.equal(header.getAttribute("data-divider"), null, "在顶部时标题区不应带 data-divider");
      assert.equal(body.getAttribute("data-overflow-bottom"), "true", "未滚到底时底部仍溢出");

      await dom.act(async () => {
        scrollTop = 120;
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(header.getAttribute("data-overflow-top"), "true", "scrollTop > 1 时标题区应带 data-overflow-top=true");
      assert.equal(header.getAttribute("data-divider"), "true", "scrollTop > 1 时标题区应带 data-divider=true");

      await dom.act(async () => {
        scrollTop = 0;
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(header.getAttribute("data-overflow-top"), null, "回到顶部后应撤掉 data-overflow-top");
      assert.equal(header.getAttribute("data-divider"), null, "回到顶部后应撤掉 data-divider");
      assert.equal(pinned.getAttribute("data-divider"), "true", "DialogPinned divider 契约仍保持不变");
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

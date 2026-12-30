import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;
const here = path.dirname(fileURLToPath(import.meta.url));
const controlsCss = fs.readFileSync(path.resolve(here, "../src/styles/controls.css"), "utf8");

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

test("PostW5: controls.css 统一隐藏被覆盖 Drawer 的拖拽柄", () => {
  assert.match(
    controlsCss,
    /\.weir-drawer-popup\[data-covered="true"\]\s*>\s*\.weir-drawer-handle\s*\{[^}]*visibility:\s*hidden/,
    "被覆盖的 Drawer 拖拽柄应与 Dialog 一样通过 data-covered=true 隐藏",
  );
});

test("PostW5: Drawer 与 Sheet 接入 overlay-stack，与 Dialog / 窄屏 Select 统一叠层深度与 data-covered", async () => {
  const dom = installDom({ width: 390, height: 844 });
  try {
    mockNarrowMedia(dom, true);
    const { Dialog, DialogContent, DialogTitle, DialogDescription } = await import("../src/dialog.tsx");
    const { Drawer, DrawerContent } = await import("../src/drawer.tsx");
    const { Sheet, SheetContent } = await import("../src/overlay.tsx");
    const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = await import("../src/select.tsx");

    const renderScene = ({ drawerOpen = false, sheetOpen = false, selectOpen = false, upperDialogOpen = false }) =>
      h(
        "div",
        null,
        h(
          Dialog,
          { open: true, modal: false },
          h(
            DialogContent,
            { size: "lg", "data-testid": "base-dialog" },
            h(DialogTitle, null, "基础弹窗"),
            h(DialogDescription, null, "验证 Drawer / Sheet 叠层"),
          ),
        ),
        h(
          Drawer,
          { open: drawerOpen, modal: false },
          h(
            DrawerContent,
            { title: "底部抽屉", description: "验证拖拽柄隐藏" },
            h(
              Select,
              { open: selectOpen, value: "tokyo" },
              h(SelectTrigger, { "data-testid": "drawer-select" }, h(SelectValue, null, "东京")),
              h(SelectContent, null, h(SelectItem, { value: "tokyo" }, "东京")),
            ),
          ),
        ),
        h(
          Sheet,
          { open: sheetOpen, modal: false },
          h(SheetContent, { title: "侧边面板", side: "right" }, "面板内容"),
        ),
        h(
          Dialog,
          { open: upperDialogOpen, modal: false },
          h(
            DialogContent,
            { size: "sm", "data-testid": "upper-dialog" },
            h(DialogTitle, null, "顶层弹窗"),
          ),
        ),
      );

    const mounted = dom.mount(renderScene({}));
    try {
      const baseDialog = () => dom.document.querySelector('[data-testid="base-dialog"]');
      const drawer = () => dom.document.querySelector('[data-slot="drawer-content"]');
      const sheet = () => dom.document.querySelector('[data-slot="sheet-content"]');
      const upperDialog = () => dom.document.querySelector('[data-testid="upper-dialog"]');

      assert.equal(baseDialog().getAttribute("data-depth"), "0");
      assert.equal(baseDialog().getAttribute("data-covered"), null);

      // 1. Drawer 叠在 Dialog 上
      mounted.rerender(renderScene({ drawerOpen: true }));
      assert.ok(drawer(), "应渲染 Drawer");
      assert.equal(drawer().getAttribute("data-depth"), "1", "Drawer 叠在 Dialog 上应为 depth=1");
      assert.equal(drawer().getAttribute("data-covered"), null, "顶层 Drawer 不应被标记 covered");
      assert.equal(baseDialog().getAttribute("data-covered"), "true", "Drawer 打开后下层 Dialog 应标记 covered");

      // 2. 窄屏 Select 底部面板叠在 Drawer 上
      mounted.rerender(renderScene({ drawerOpen: true, selectOpen: true }));
      assert.equal(drawer().getAttribute("data-covered"), "true", "窄屏 Select 打开时 Drawer 应标记 covered");

      // 3. Sheet 叠在 Drawer 上（Select 关闭）
      mounted.rerender(renderScene({ drawerOpen: true, sheetOpen: true }));
      assert.ok(sheet(), "应渲染 Sheet");
      assert.equal(sheet().getAttribute("data-depth"), "2", "Sheet 叠在 Dialog+Drawer 上应为 depth=2");
      assert.equal(sheet().getAttribute("data-covered"), null, "顶层 Sheet 不应被标记 covered");
      assert.equal(drawer().getAttribute("data-covered"), "true", "Sheet 打开后下层 Drawer 应标记 covered");

      // 4. Dialog 叠在 Sheet 上
      mounted.rerender(renderScene({ drawerOpen: true, sheetOpen: true, upperDialogOpen: true }));
      assert.ok(upperDialog(), "应渲染上层 Dialog");
      assert.equal(upperDialog().getAttribute("data-depth"), "3", "上层 Dialog 应为 depth=3");
      assert.equal(sheet().getAttribute("data-covered"), "true", "上层 Dialog 打开后 Sheet 应标记 covered");

      // 5. 关闭上层后下层逐级恢复
      mounted.rerender(renderScene({ drawerOpen: true }));
      assert.equal(drawer().getAttribute("data-covered"), null, "关闭 Sheet 与上层 Dialog 后 Drawer 应恢复未覆盖");
      assert.equal(baseDialog().getAttribute("data-covered"), "true", "Drawer 仍在打开态，基础 Dialog 保持 covered");

      mounted.rerender(renderScene({}));
      assert.equal(baseDialog().getAttribute("data-covered"), null, "全部上层关闭后基础 Dialog 应恢复未覆盖");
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

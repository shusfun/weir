import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;

test("Dialog 初次打开将正文滚动位置归零，但动效分档变化时不复位 scrollTop", async () => {
  // Base UI 在模块顶层判定 DOM 环境，需先安装 happy-dom 再动态导入 dialog.tsx
  const dom = installDom();
  try {
    const { Dialog, DialogContent, DialogDescription, DialogTitle } = await import(
      "../src/dialog.tsx"
    );
    const { MotionProvider } = await import("../src/motion-tier.tsx");

    const renderDialog = (tier, open = true, key = "dialog-1") =>
      h(
        MotionProvider,
        { tier },
        h(
          Dialog,
          { key, open },
          h(
            DialogContent,
            { size: "md" },
            h(DialogTitle, null, "滚动测试弹窗"),
            h(DialogDescription, null, "验证分档切换时不复位滚动位置"),
            h("div", { style: { height: "1200px" } }, "长内容"),
          ),
        ),
      );

    const mounted = dom.mount(renderDialog("balanced", true, "dialog-1"));
    try {
      const viewport = dom.document.querySelector(
        '[data-slot="dialog-body"] [data-slot="scroll-area-viewport"]',
      );
      assert.ok(viewport, "应渲染 Dialog 正文滚动视口");
      assert.equal(viewport.scrollTop, 0, "初次挂载后滚动位置应为 0");

      // 模拟用户滚动
      viewport.scrollTop = 180;
      assert.equal(viewport.scrollTop, 180);

      // 切换动效分档 balanced -> lite -> full -> balanced，不应复位用户滚动位置
      for (const nextTier of ["lite", "full", "balanced"]) {
        mounted.rerender(renderDialog(nextTier, true, "dialog-1"));
        assert.equal(
          viewport.scrollTop,
          180,
          `动效分档切换为 ${nextTier} 时不得把弹窗正文 scrollTop 清零`,
        );
      }

      // 卸载后重新挂载弹窗（新 popup 实例），滚动位置应从 0 开始
      mounted.rerender(renderDialog("balanced", false, "dialog-1"));
      mounted.rerender(renderDialog("balanced", true, "dialog-2"));
      const reopenedViewport = dom.document.querySelector(
        '[data-slot="dialog-body"] [data-slot="scroll-area-viewport"]',
      );
      assert.ok(reopenedViewport, "重新打开后应渲染正文滚动视口");
      assert.notEqual(reopenedViewport, viewport, "新挂载应创建新的视口节点");
      assert.equal(reopenedViewport.scrollTop, 0, "重新打开弹窗时 scrollTop 应复位为 0");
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

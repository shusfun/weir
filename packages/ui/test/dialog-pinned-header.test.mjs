import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;

test("DialogPinned 固定头在正文滚动后始终独立于滚动视口外且标题可见", async () => {
  const dom = installDom();
  try {
    const { Dialog, DialogContent, DialogDescription, DialogPinned, DialogTitle } = await import(
      "../src/dialog.tsx"
    );
    const mounted = dom.mount(
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "xl" },
          h(DialogTitle, { className: "sr-only" }, "东京入口节点"),
          h(DialogDescription, { className: "sr-only" }, "正常"),
          h(DialogPinned, null, h("span", { "data-testid": "pinned-title" }, "东京入口节点")),
          h("div", { style: { height: "1400px" } }, "长正文内容"),
        ),
      ),
    );
    try {
      const pinned = dom.document.querySelector('[data-slot="dialog-pinned-header"]');
      const body = dom.document.querySelector('[data-slot="dialog-body"]');
      const viewport = body?.querySelector('[data-slot="scroll-area-viewport"]');
      assert.ok(pinned, "应渲染 dialog-pinned-header");
      assert.ok(body, "应渲染 dialog-body");
      assert.ok(viewport, "应渲染滚动视口");
      assert.equal(body.contains(pinned), false, "固定头必须位于滚动正文之外");
      assert.equal(pinned.classList.contains("sr-only"), false, "包含 DialogPinned 时固定头不得被隐藏");
      assert.equal(
        pinned.querySelector('[data-testid="pinned-title"]')?.textContent,
        "东京入口节点",
      );

      viewport.scrollTop = 260;
      assert.equal(viewport.scrollTop, 260);
      assert.equal(
        pinned.querySelector('[data-testid="pinned-title"]')?.textContent,
        "东京入口节点",
        "滚动正文后固定头标题仍须保留在视口上方",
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

test("仅包含 sr-only 标题与描述时 dialog-pinned-header 不得占出空白头部区域", async () => {
  const dom = installDom();
  try {
    const { Dialog, DialogContent, DialogDescription, DialogTitle } = await import(
      "../src/dialog.tsx"
    );
    const mounted = dom.mount(
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "md" },
          h(DialogTitle, { className: "sr-only" }, "无可视头弹窗"),
          h(DialogDescription, { className: "sr-only" }, "辅助说明"),
          h("div", { "data-testid": "body-content" }, "正文"),
        ),
      ),
    );
    try {
      const pinned = dom.document.querySelector('[data-slot="dialog-pinned-header"]');
      assert.ok(pinned, "仍须保留语义标题容器供读屏访问");
      assert.equal(
        pinned.classList.contains("sr-only"),
        true,
        "仅含 sr-only 元素时固定头容器应为 sr-only，避免正文上方出现空白条",
      );
      assert.equal(pinned.textContent, "无可视头弹窗辅助说明");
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

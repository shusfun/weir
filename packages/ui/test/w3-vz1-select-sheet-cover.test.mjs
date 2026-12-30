import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;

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

async function waitForForceMount(dom, timeoutMs = 1000) {
  await dom.act(async () => {
    const deadline = Date.now() + timeoutMs;
    while (!dom.document.querySelector('[data-slot="select-content"]')) {
      if (Date.now() >= deadline) {
        throw new Error("等待 Select Portal forceMount 超时");
      }
      await new Promise((resolve) => setTimeout(resolve, 5));
    }
  });
}

function pressTrigger(trigger) {
  trigger.click();
}

test("W3-VZ1: 窄屏下弹窗外关闭的 Select 因 focus 触发 forceMount 后，不得给弹窗标记 data-covered", async () => {
  const dom = installDom({ width: 390, height: 844 });
  try {
    mockNarrowMedia(dom, true);
    const { Dialog, DialogContent, DialogDescription, DialogTitle } = await import("../src/dialog.tsx");
    const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = await import("../src/select.tsx");

    const scene = h(
      "div",
      null,
      h(
        Select,
        { defaultValue: "tokyo" },
        h(SelectTrigger, { "data-testid": "outside-select" }, h(SelectValue, null, "东京")),
        h(
          SelectContent,
          null,
          h(SelectItem, { value: "tokyo" }, "东京"),
          h(SelectItem, { value: "london" }, "伦敦"),
        ),
      ),
      h(
        Dialog,
        { open: true, modal: false },
        h(
          DialogContent,
          { size: "lg", "data-testid": "confirm-drawer" },
          h(DialogTitle, null, "确认批量添加分流规则？"),
          h(DialogDescription, null, "这一屏没有打开任何下拉。"),
        ),
      ),
    );

    const mounted = dom.mount(scene);
    try {
      const trigger = dom.document.querySelector('[data-testid="outside-select"]');
      const drawer = dom.document.querySelector('[data-testid="confirm-drawer"]');
      assert.ok(trigger && drawer, "应渲染外部 Select 触发器与抽屉");
      assert.ok(drawer.querySelector('[data-slot="dialog-handle"]'), "抽屉应渲染拖拽柄");

      // 真实触发 Base UI SelectTrigger 的 onFocus -> setTimeout(0) -> store.set('forceMount', true)
      await dom.act(async () => {
        trigger.focus();
      });
      await waitForForceMount(dom);

      const portalPopup = dom.document.querySelector('[data-slot="select-content"]');
      assert.ok(portalPopup, "关闭态 Select 的 Portal 内容应在 forceMount 后保持挂载");
      assert.equal(portalPopup.getAttribute("data-sheet"), "true", "窄屏下 Select 仍处于底部面板模式");
      assert.equal(trigger.getAttribute("aria-expanded"), "false", "此时 Select 应处于关闭态");
      assert.equal(
        drawer.getAttribute("data-covered"),
        null,
        "关闭态 Select 即使 Portal 保持挂载，也不得给其他抽屉标记 data-covered",
      );

      // 打开该 Select：应标记 data-covered="true"
      await dom.act(async () => {
        pressTrigger(trigger);
      });
      assert.equal(trigger.getAttribute("aria-expanded"), "true", "点击后 Select 应打开");
      assert.equal(
        drawer.getAttribute("data-covered"),
        "true",
        "窄屏 Select 实际打开时，下层抽屉应标记 data-covered=true",
      );

      // 按 Escape 关闭：应立即撤掉 data-covered，尽管 Portal 仍因 forceMount 留在 DOM 中
      await dom.act(async () => {
        const popup = dom.document.querySelector('[data-slot="select-content"]');
        popup.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      });
      assert.equal(trigger.getAttribute("aria-expanded"), "false", "Escape 后 Select 应关闭");
      assert.ok(dom.document.querySelector('[data-slot="select-content"]'), "关闭后 Portal 仍因 forceMount 保持挂载");
      assert.equal(
        drawer.getAttribute("data-covered"),
        null,
        "窄屏 Select 关闭后应立即撤销下层抽屉的 data-covered",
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

test("W3-VZ1: 受控 open/onOpenChange 原样透传，且取消打开时不登记遮盖", async () => {
  const dom = installDom({ width: 390, height: 844 });
  try {
    const mq = mockNarrowMedia(dom, true);
    const { Dialog, DialogContent, DialogDescription, DialogTitle } = await import("../src/dialog.tsx");
    const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = await import("../src/select.tsx");

    const calls = [];
    const renderControlled = (open) =>
      h(
        "div",
        null,
        h(
          Select,
          {
            key: "ctrl-select",
            open,
            value: "tokyo",
            onOpenChange: (next, details) => {
              calls.push({ next, reason: details?.reason });
            },
          },
          h(SelectTrigger, { "data-testid": "ctrl-select" }, h(SelectValue, null, "东京")),
          h(
            SelectContent,
            null,
            h(SelectItem, { value: "tokyo" }, "东京"),
            h(SelectItem, { value: "london" }, "伦敦"),
          ),
        ),
        h(
          Dialog,
          { open: true, modal: false },
          h(
            DialogContent,
            { size: "lg", "data-testid": "ctrl-drawer" },
            h(DialogTitle, null, "受控测试抽屉"),
            h(DialogDescription, null, "验证受控透传"),
          ),
        ),
      );

    const mounted = dom.mount(renderControlled(false));
    try {
      const trigger = dom.document.querySelector('[data-testid="ctrl-select"]');
      const drawer = dom.document.querySelector('[data-testid="ctrl-drawer"]');
      assert.ok(trigger && drawer);

      await dom.act(async () => {
        trigger.focus();
      });
      await waitForForceMount(dom);
      assert.ok(dom.document.querySelector('[data-slot="select-content"]'), "关闭态受控 Select 也已 forceMount");
      assert.equal(drawer.getAttribute("data-covered"), null, "受控 open=false 时不应遮盖");

      await dom.act(async () => {
        pressTrigger(trigger);
      });
      assert.equal(calls.length, 1, "外部 onOpenChange 应被调用");
      assert.equal(calls[0].next, true, "外部 onOpenChange 首参应为 true");
      assert.equal(drawer.getAttribute("data-covered"), null, "受控 open 仍为 false 时不得提前遮盖");

      mounted.rerender(renderControlled(true));
      assert.equal(drawer.getAttribute("data-covered"), "true", "受控 open=true 时应遮盖");

      await dom.act(async () => {
        mq.dispatch(false);
      });
      assert.equal(drawer.getAttribute("data-covered"), null, "切宽屏后应撤掉遮盖");

      await dom.act(async () => {
        mq.dispatch(true);
      });
      assert.equal(drawer.getAttribute("data-covered"), "true", "切回窄屏应恢复遮盖");

      mounted.rerender(renderControlled(false));
      assert.equal(drawer.getAttribute("data-covered"), null, "受控 open=false 后应撤掉遮盖");

      // 非受控模式下若外部 onOpenChange 调用 details.cancel()，应保持关闭且不遮盖
      mounted.rerender(
        h(
          "div",
          null,
          h(
            Select,
            {
              key: "cancel-select",
              defaultValue: "tokyo",
              onOpenChange: (_next, details) => {
                details.cancel();
              },
            },
            h(SelectTrigger, { "data-testid": "cancel-select" }, h(SelectValue, null, "东京")),
            h(
              SelectContent,
              null,
              h(SelectItem, { value: "tokyo" }, "东京"),
            ),
          ),
          h(
            Dialog,
            { open: true, modal: false },
            h(
              DialogContent,
              { size: "lg", "data-testid": "ctrl-drawer" },
              h(DialogTitle, null, "取消测试抽屉"),
              h(DialogDescription, null, "验证 cancel"),
            ),
          ),
        ),
      );
      const cancelTrigger = dom.document.querySelector('[data-testid="cancel-select"]');
      const cancelDrawer = dom.document.querySelector('[data-testid="ctrl-drawer"]');
      await dom.act(async () => {
        pressTrigger(cancelTrigger);
      });
      assert.equal(cancelDrawer.getAttribute("data-covered"), null, "onOpenChange 取消打开后不得登记遮盖");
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

test("W3-VZ1: 非受控 defaultOpen=true 初始挂载即登记遮盖，关闭后撤销", async () => {
  const dom = installDom({ width: 390, height: 844 });
  try {
    mockNarrowMedia(dom, true);
    const { Dialog, DialogContent, DialogDescription, DialogTitle } = await import("../src/dialog.tsx");
    const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = await import("../src/select.tsx");

    const mounted = dom.mount(
      h(
        "div",
        null,
        h(
          Select,
          { defaultOpen: true, defaultValue: "tokyo" },
          h(SelectTrigger, { "data-testid": "default-open-select" }, h(SelectValue, null, "东京")),
          h(
            SelectContent,
            null,
            h(SelectItem, { value: "tokyo" }, "东京"),
            h(SelectItem, { value: "london" }, "伦敦"),
          ),
        ),
        h(
          Dialog,
          { open: true, modal: false },
          h(
            DialogContent,
            { size: "lg", "data-testid": "default-open-drawer" },
            h(DialogTitle, null, "初始打开测试"),
            h(DialogDescription, null, "验证 defaultOpen=true"),
          ),
        ),
      ),
    );
    try {
      const trigger = dom.document.querySelector('[data-testid="default-open-select"]');
      const drawer = dom.document.querySelector('[data-testid="default-open-drawer"]');
      assert.ok(trigger && drawer);
      assert.equal(drawer.getAttribute("data-covered"), "true", "defaultOpen=true 初始应登记遮盖");

      await dom.act(async () => {
        const popup = dom.document.querySelector('[data-slot="select-content"]');
        popup.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      });
      assert.equal(trigger.getAttribute("aria-expanded"), "false", "Escape 后应关闭");
      assert.equal(drawer.getAttribute("data-covered"), null, "关闭后应撤销遮盖");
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

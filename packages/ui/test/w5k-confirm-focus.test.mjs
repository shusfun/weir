import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;

function waitFor(fn, timeoutMs = 1500) {
  const deadline = Date.now() + timeoutMs;
  return new Promise((resolve) => {
    const step = () => {
      const value = fn();
      if (value || Date.now() >= deadline) return resolve(value);
      setTimeout(step, 10);
    };
    step();
  });
}

async function mountConfirm(options) {
  const dom = installDom();
  const { ConfirmProvider, useConfirm } = await import("../src/confirm.tsx");
  let resolveResult = null;
  let settled = false;

  function Trigger() {
    const confirm = useConfirm();
    return h(
      "button",
      {
        type: "button",
        "data-slot": "open-confirm",
        onClick: () => {
          void confirm(options).then((v) => {
            settled = true;
            resolveResult = v;
          });
        },
      },
      "打开",
    );
  }

  const mounted = dom.mount(h(ConfirmProvider, null, h(Trigger)));
  await mounted.act(async () => {
    mounted.container.querySelector('[data-slot="open-confirm"]').click();
  });
  const dialog = await waitFor(() =>
    mounted.document.body.querySelector('[role="alertdialog"]'),
  );
  assert.ok(dialog, "应弹出 alertdialog");
  await waitFor(() => {
    const active = mounted.document.activeElement;
    return active && dialog.contains(active) && active.tagName === "BUTTON";
  });

  return {
    dom,
    mounted,
    dialog,
    getResult: () => ({ settled, value: resolveResult }),
    cleanup: () => {
      mounted.unmount();
      dom.dispose();
    },
  };
}

test("W5VA4G4-02：danger 确认框初始焦点在取消按钮，窄屏取消按钮全宽且有明确按钮外观", async () => {
  const ctx = await mountConfirm({
    title: "放弃未保存修改？",
    description: "关闭后会丢失当前填写内容。",
    cancelText: "继续编辑",
    confirmText: "放弃修改",
    tone: "danger",
  });
  try {
    const buttons = [...ctx.dialog.querySelectorAll("button")];
    const cancelBtn = buttons.find((b) => b.textContent?.trim() === "继续编辑");
    const confirmBtn = buttons.find((b) => b.textContent?.trim() === "放弃修改");
    assert.ok(cancelBtn && confirmBtn, "应渲染取消与确认按钮");
    assert.equal(
      ctx.mounted.document.activeElement === cancelBtn,
      true,
      `danger 确认框初始焦点必须落在最安全的取消按钮上（实际聚焦：${ctx.mounted.document.activeElement?.textContent?.trim() ?? ctx.mounted.document.activeElement?.tagName ?? "null"}）`,
    );
    assert.match(
      cancelBtn.className,
      /\bmax-sm:w-full\b/,
      "窄屏下 danger 确认框取消按钮应全宽",
    );
    assert.notEqual(
      cancelBtn.getAttribute("data-variant"),
      "ghost",
      "danger 确认框取消按钮应有明确按钮边框/外观，不能是纯文字 ghost",
    );
  } finally {
    ctx.cleanup();
  }
});

test("W5VA4G4-02：非 danger 确认框初始焦点仍在确认按钮", async () => {
  const ctx = await mountConfirm({
    title: "确认提交？",
    cancelText: "取消",
    confirmText: "确定",
  });
  try {
    const buttons = [...ctx.dialog.querySelectorAll("button")];
    const confirmBtn = buttons.find((b) => b.textContent?.trim() === "确定");
    assert.ok(confirmBtn, "应渲染确认按钮");
    assert.equal(
      ctx.mounted.document.activeElement === confirmBtn,
      true,
      `非 danger 确认框初始焦点应保持在确认按钮上（实际聚焦：${ctx.mounted.document.activeElement?.textContent?.trim() ?? ctx.mounted.document.activeElement?.tagName ?? "null"}）`,
    );
  } finally {
    ctx.cleanup();
  }
});

test("W5VA4G4-02：danger 确认框默认焦点状态下按回车 resolve false", async () => {
  const ctx = await mountConfirm({
    title: "清空配置？",
    cancelText: "取消",
    confirmText: "清空",
    tone: "danger",
  });
  try {
    const active = ctx.mounted.document.activeElement;
    assert.equal(active?.textContent?.trim(), "取消", "回车前焦点应在取消按钮");
    await ctx.mounted.act(async () => {
      const ev = new ctx.dom.window.KeyboardEvent("keydown", {
        key: "Enter",
        bubbles: true,
        cancelable: true,
      });
      active.dispatchEvent(ev);
      if (!ev.defaultPrevented && active.tagName === "BUTTON") {
        // happy-dom 不会把 button 上的 Enter keydown 自动转为 click，补一次原生默认激活语义验证 button type=button 不会提交表单
        if (active.getAttribute("type") === "submit") {
          active.form?.dispatchEvent(new ctx.dom.window.Event("submit", { bubbles: true, cancelable: true }));
        } else {
          active.click();
        }
      }
    });
    await waitFor(() => ctx.getResult().settled);
    assert.equal(ctx.getResult().settled, true, "按回车后 confirm Promise 应 settled");
    assert.equal(ctx.getResult().value, false, "danger 确认框按回车应 resolve false");
  } finally {
    ctx.cleanup();
  }
});

import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;

const MODELS = [
  { value: "gemini-1.5-pro", hint: "Gemini 1.5 Pro" },
  { value: "gemini-2.5-flash", hint: "Gemini 2.5 Flash" },
];

async function waitFor(fn, timeoutMs = 1500) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const res = fn();
    if (res) return res;
    await new Promise((r) => setTimeout(r, 10));
  }
  return fn();
}

test("VA1-04 / VA1-05 / VA1-07：Combobox 选中项含 accent-soft 底色与右列 flex 对勾、hint 用 ink-2、触发箭头不保留 data-popup-open 灰块", async () => {
  const dom = installDom();
  try {
    const { Combobox } = await import("../src/combobox.tsx");
    const mounted = dom.mount(
      h(Combobox, {
        value: "gemini-2.5-flash",
        onValueChange: () => {},
        options: MODELS,
      }),
    );
    try {
      const input = mounted.container.querySelector("input");
      const trigger = mounted.container.querySelector('button[aria-label="展开选项"]');
      assert.ok(input && trigger);

      // VA1-07：触发箭头不使用 .weir-key（避免 [data-popup-open]::after 常驻灰底块），仅悬停/按下填充
      assert.doesNotMatch(
        trigger.className,
        /\bweir-key\b/,
        "Combobox 展开箭头不应挂 .weir-key 以免弹出态常驻灰底块",
      );
      assert.match(trigger.className, /hover:bg-\[var\(--weir-fill-4\)\]/, "悬停时应有轻填充");
      assert.match(trigger.className, /active:bg-\[var\(--weir-fill\)\]/, "按下时应有填充");

      await mounted.act(async () => {
        input.focus();
        input.dispatchEvent(new mounted.window.KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true, cancelable: true }));
      });
      await waitFor(() => mounted.document.body.querySelector('[role="listbox"]'));

      const opts = [...mounted.document.body.querySelectorAll('[data-slot="combobox-item"]')];
      assert.equal(opts.length, 2);
      const selected = opts.find((el) => el.getAttribute("aria-selected") === "true");
      assert.ok(selected, "当前值完全相等项应带 aria-selected=true");

      // VA1-04：与 SelectItem 一致的选中底色、加粗、独立右列对勾槽
      assert.match(selected.className, /data-\[selected\]:bg-\[var\(--weir-accent-soft\)\]/, "选中项应带 accent-soft 底色");
      assert.match(selected.className, /data-\[selected\]:font-semibold/, "选中项应加粗");
      const indicatorSlot = selected.querySelector('[data-slot="combobox-item-indicator-slot"]');
      assert.ok(indicatorSlot, "选中项应在独立 flex 槽内渲染对勾（与 SelectItem 一致）");
      assert.doesNotMatch(indicatorSlot.className, /\babsolute\b/, "对勾槽不应再用 absolute 定位以免盖住 hint");

      // VA1-05：右侧展示名对比度升级到 --weir-ink-2
      const hintSpan = selected.querySelector('span[title="Gemini 2.5 Flash"]');
      assert.ok(hintSpan, "应渲染右侧展示名 span");
      assert.match(hintSpan.className, /text-\[var\(--weir-ink-2\)\]/, "右侧展示名应使用 --weir-ink-2 提高暗色对比度");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("VA1-06 / VA1-03：Combobox 浮层避开字段说明行与底部固定操作栏的测量 helper", async () => {
  const dom = installDom();
  try {
    const mod = await import("../src/combobox-placement.ts");
    assert.equal(typeof mod.measureFieldMessageClearance, "function", "应导出 measureFieldMessageClearance");
    assert.equal(typeof mod.resolveComboboxSideOffset, "function", "应导出 resolveComboboxSideOffset");
    assert.equal(typeof mod.resolveComboboxCollisionPadding, "function", "应导出 resolveComboboxCollisionPadding");

    // 模拟 Field 内输入框 + 说明行 + Dialog 固定底栏
    const dialog = dom.document.createElement("div");
    dialog.setAttribute("data-slot", "dialog-content");
    const field = dom.document.createElement("div");
    field.setAttribute("data-slot", "field");
    const label = dom.document.createElement("label");
    label.textContent = "模型";
    const anchor = dom.document.createElement("div");
    anchor.setAttribute("data-slot", "combobox");
    const msg = dom.document.createElement("div");
    msg.setAttribute("data-slot", "field-message");
    msg.textContent = "选择或手填上游支持的模型标识";
    const footer = dom.document.createElement("div");
    footer.setAttribute("data-slot", "dialog-footer");

    field.append(label, anchor, msg);
    dialog.append(field, footer);
    dom.document.body.append(dialog);

    const rect = (top, bottom, height = bottom - top) => ({
      top, bottom, height, left: 0, right: 300, width: 300, x: 0, y: top, toJSON() {},
    });
    label.getBoundingClientRect = () => rect(500, 520);
    anchor.getBoundingClientRect = () => rect(525, 569);
    msg.getBoundingClientRect = () => rect(574, 594);
    footer.getBoundingClientRect = () => rect(772, 844);
    Object.defineProperty(dom.window, "innerHeight", { value: 844, configurable: true });

    const msgClearance = mod.measureFieldMessageClearance(anchor);
    assert.equal(msgClearance, 25, "bottom 避让距离应覆盖说明行底部 (594 - 569 = 25)");
    assert.equal(mod.resolveComboboxSideOffset(4, "bottom", 25, 25), 29, "向下展开应避开说明行");
    assert.equal(mod.resolveComboboxSideOffset(4, "top", 25, 25), 29, "向上展开应避开标签");

    const padding = mod.resolveComboboxCollisionPadding(anchor);
    assert.equal(padding.bottom, 81, "collisionPadding.bottom 应避开底栏 (844 - 772 = 72) + 9px 安全间距");
    assert.equal(padding.top, 9);
    assert.equal(padding.left, 9);
    assert.equal(padding.right, 9);
  } finally {
    dom.dispose();
  }
});

test("VA2-07①：SwitchField 禁用态不再把 opacity-55 叠加到 --weir-disabled-ink 文字上", async () => {
  const dom = installDom();
  try {
    const { SwitchField } = await import("../src/choice-field.tsx");
    const mounted = dom.mount(
      h(SwitchField, {
        label: "启用判断模型",
        description: "已停用",
        checked: false,
        disabled: true,
        onCheckedChange: () => {},
      }),
    );
    try {
      const labelSpan = mounted.container.querySelector('span[id$="-label"]');
      const descEl = mounted.container.querySelector('small[id$="-description"]');
      assert.ok(labelSpan && descEl);
      const wrap = labelSpan.parentElement;
      assert.doesNotMatch(wrap.className, /\bopacity-55\b/, "禁用态文字容器不应叠加 opacity-55，以免暗色对比度跌破 4.5:1");
      assert.match(labelSpan.className, /text-\[var\(--weir-disabled-ink\)\]/, "禁用态标题应使用 --weir-disabled-ink");
      assert.match(descEl.className, /text-\[var\(--weir-disabled-ink\)\]/, "禁用态说明应使用 --weir-disabled-ink");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

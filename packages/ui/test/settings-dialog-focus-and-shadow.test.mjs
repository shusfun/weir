import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;

function describeEl(el) {
  if (!el) return String(el);
  const tag = el.tagName?.toLowerCase() ?? "node";
  const id = el.id ? `#${el.id}` : "";
  const slot = el.getAttribute?.("data-slot") ? `[data-slot="${el.getAttribute("data-slot")}"]` : "";
  const text = el.textContent?.trim()?.slice(0, 24) ?? "";
  return `<${tag}${id}${slot}>${text ? ` "${text}"` : ""}`;
}

function assertSameEl(actual, expected, message) {
  assert.ok(actual === expected, `${message}（实际: ${describeEl(actual)}，期望: ${describeEl(expected)}）`);
}

function assertDiffEl(actual, unexpected, message) {
  assert.ok(actual !== unexpected, `${message}（实际落在了: ${describeEl(actual)}）`);
}

async function flushInitialFocus(dom) {
  // Base UI FloatingFocusManager 在 useIsoLayoutEffect 里 queueMicrotask 后 enqueueFocus(requestAnimationFrame)
  await dom.act(async () => {
    await Promise.resolve();
    await new Promise((resolve) => dom.window.requestAnimationFrame(resolve));
    await new Promise((resolve) => dom.window.requestAnimationFrame(resolve));
  });
}

function dispatchPointerOpen(dom, target, pointerType) {
  const PointerCtor = dom.window.PointerEvent ?? dom.window.MouseEvent;
  const down = new PointerCtor("pointerdown", {
    bubbles: true,
    cancelable: true,
    pointerType,
  });
  if (!("pointerType" in down)) {
    Object.defineProperty(down, "pointerType", { value: pointerType });
  }
  target.dispatchEvent(down);
  // 真实指针点击的 click 事件 detail=1（detail=0 会被 Base UI 视为键盘触发）
  const click = new dom.window.MouseEvent("click", {
    bubbles: true,
    cancelable: true,
    detail: 1,
  });
  target.dispatchEvent(click);
}

test("initialFocusTarget=body-input：正文有可输入控件时聚焦第一个可用输入框，跳过 disabled switch/隐藏 checkbox 与底栏关闭", async () => {
  const dom = installDom();
  try {
    const { Button } = await import("../src/button.tsx");
    const { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } = await import(
      "../src/dialog.tsx"
    );

    const mounted = dom.mount(
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "xl", initialFocusTarget: "body-input" },
          h(DialogTitle, null, "判断模型"),
          h(DialogDescription, null, "设置弹窗等价结构"),
          h(
            "div",
            { className: "stack" },
            h(
              "button",
              { type: "button", role: "switch", disabled: true, "aria-checked": "false" },
              "启用判断模型",
            ),
            h("input", {
              id: "hidden-switch-backing",
              type: "checkbox",
              "aria-hidden": "true",
              tabIndex: -1,
            }),
            h("input", { id: "disabled-input", type: "text", disabled: true }),
            h("input", { id: "readonly-input", type: "text", readOnly: true }),
            h("input", { id: "first-url", type: "url", placeholder: "https://example.com/v1" }),
            h("input", { id: "second-model", type: "text", placeholder: "model" }),
          ),
          h(
            DialogFooter,
            null,
            h(Button, { type: "button", variant: "outline" }, "关闭"),
          ),
        ),
      ),
    );
    try {
      await flushInitialFocus(dom);
      const firstUrl = dom.document.getElementById("first-url");
      const closeBtn = [...dom.document.querySelectorAll("button")].find(
        (el) => el.textContent?.trim() === "关闭" && !el.closest('[data-slot="dialog-close"]'),
      );
      const cornerCloseBtn = dom.document.querySelector('[data-slot="dialog-close"]');
      assert.ok(firstUrl, "应渲染第一个可输入控件");
      assert.ok(closeBtn, "应渲染底栏关闭按钮");
      assert.ok(cornerCloseBtn, "应渲染右上角关闭按钮");
      assertDiffEl(dom.document.activeElement, closeBtn, "初开焦点不应落在底栏关闭按钮");
      assertDiffEl(dom.document.activeElement, cornerCloseBtn, "初开焦点不应落在右上角关闭按钮");
      assertSameEl(dom.document.activeElement, firstUrl, "初开焦点应落在正文第一个可用输入框");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("initialFocusTarget=body-input：触屏打开（openType=touch）时聚焦弹窗容器本身，不聚焦输入框避免弹软键盘", async () => {
  const dom = installDom();
  try {
    const { Button } = await import("../src/button.tsx");
    const {
      Dialog,
      DialogContent,
      DialogDescription,
      DialogFooter,
      DialogTitle,
      DialogTrigger,
    } = await import("../src/dialog.tsx");

    const mounted = dom.mount(
      h(
        Dialog,
        null,
        h(DialogTrigger, { id: "open-touch-dialog" }, "打开设置"),
        h(
          DialogContent,
          { size: "xl", initialFocusTarget: "body-input" },
          h(DialogTitle, null, "触屏设置弹窗"),
          h(DialogDescription, null, "触屏打开不应直接拉起软键盘"),
          h("input", { id: "touch-first-input", type: "url", placeholder: "https://example.com" }),
          h(
            DialogFooter,
            null,
            h(Button, { type: "button", variant: "outline" }, "关闭"),
          ),
        ),
      ),
    );
    try {
      const trigger = dom.document.getElementById("open-touch-dialog");
      assert.ok(trigger, "应渲染弹窗触发按钮");
      await dom.act(async () => {
        dispatchPointerOpen(dom, trigger, "touch");
      });
      await flushInitialFocus(dom);

      const popup = dom.document.querySelector('[data-slot="dialog-content"]');
      const firstInput = dom.document.getElementById("touch-first-input");
      assert.ok(popup, "触屏点击触发器后应打开弹窗");
      assert.ok(firstInput, "弹窗正文应包含输入框");
      assertDiffEl(dom.document.activeElement, firstInput, "触屏打开时不应聚焦输入框");
      assertSameEl(dom.document.activeElement, popup, "触屏打开时应聚焦弹窗容器本身");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("initialFocusTarget=body-input：鼠标打开（openType=mouse）时仍聚焦正文第一个可用输入框", async () => {
  const dom = installDom();
  try {
    const { Button } = await import("../src/button.tsx");
    const {
      Dialog,
      DialogContent,
      DialogDescription,
      DialogFooter,
      DialogTitle,
      DialogTrigger,
    } = await import("../src/dialog.tsx");

    const mounted = dom.mount(
      h(
        Dialog,
        null,
        h(DialogTrigger, { id: "open-mouse-dialog" }, "打开设置"),
        h(
          DialogContent,
          { size: "xl", initialFocusTarget: "body-input" },
          h(DialogTitle, null, "桌面设置弹窗"),
          h(DialogDescription, null, "鼠标打开应聚焦首个可输入控件"),
          h("input", { id: "mouse-first-input", type: "url", placeholder: "https://example.com" }),
          h(
            DialogFooter,
            null,
            h(Button, { type: "button", variant: "outline" }, "关闭"),
          ),
        ),
      ),
    );
    try {
      const trigger = dom.document.getElementById("open-mouse-dialog");
      assert.ok(trigger, "应渲染弹窗触发按钮");
      await dom.act(async () => {
        dispatchPointerOpen(dom, trigger, "mouse");
      });
      await flushInitialFocus(dom);

      const firstInput = dom.document.getElementById("mouse-first-input");
      assert.ok(firstInput, "弹窗正文应包含输入框");
      assertSameEl(dom.document.activeElement, firstInput, "鼠标打开时应聚焦正文第一个可用输入框");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("initialFocusTarget=body-input：正文无可输入控件时聚焦弹窗容器本身（可聚焦但不画焦点环）", async () => {
  const dom = installDom();
  try {
    const { Button } = await import("../src/button.tsx");
    const { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } = await import(
      "../src/dialog.tsx"
    );

    const mounted = dom.mount(
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "xl", initialFocusTarget: "body-input" },
          h(DialogTitle, null, "只读说明弹窗"),
          h(DialogDescription, null, "没有可输入控件"),
          h(
            "div",
            { className: "stack" },
            h("p", null, "加载中…"),
            h("button", { type: "button", role: "switch", disabled: true }, "启用"),
            h("input", { type: "checkbox", "aria-hidden": "true", tabIndex: -1 }),
            h("input", { type: "text", disabled: true }),
            h("input", { type: "text", readOnly: true }),
          ),
          h(
            DialogFooter,
            null,
            h(Button, { type: "button", variant: "outline" }, "关闭"),
          ),
        ),
      ),
    );
    try {
      await flushInitialFocus(dom);
      const popup = dom.document.querySelector('[data-slot="dialog-content"]');
      const closeBtn = [...dom.document.querySelectorAll("button")].find(
        (el) => el.textContent?.trim() === "关闭" && !el.closest('[data-slot="dialog-close"]'),
      );
      const cornerCloseBtn = dom.document.querySelector('[data-slot="dialog-close"]');
      assert.ok(popup, "应渲染弹窗容器");
      assert.ok(closeBtn, "应渲染底栏关闭按钮");
      assert.ok(cornerCloseBtn, "应渲染右上角关闭按钮");
      assertDiffEl(dom.document.activeElement, closeBtn, "初开焦点不应落在底栏关闭按钮");
      assertDiffEl(dom.document.activeElement, cornerCloseBtn, "初开焦点不应落在右上角关闭按钮");
      assertSameEl(dom.document.activeElement, popup, "无可输入控件时应聚焦弹窗容器本身");
      assert.equal(popup.tabIndex, -1, "弹窗容器应可程序聚焦（tabIndex=-1）");
      assert.match(popup.className, /\boutline-none\b/, "弹窗容器自身不应画焦点环");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("负向用例：未传 initialFocusTarget 的普通 DialogContent 初开焦点行为保持默认（首个可 tab 元素）", async () => {
  const dom = installDom();
  try {
    const { Button } = await import("../src/button.tsx");
    const { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } = await import(
      "../src/dialog.tsx"
    );

    const mounted = dom.mount(
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "md" },
          h(DialogTitle, null, "普通弹窗"),
          h(DialogDescription, null, "验证默认初开焦点行为不变"),
          h("p", null, "仅说明文字"),
          h(
            DialogFooter,
            null,
            h(Button, { type: "button", variant: "outline" }, "关闭"),
          ),
        ),
      ),
    );
    try {
      await flushInitialFocus(dom);
      const closeBtn = [...dom.document.querySelectorAll("button")].find(
        (el) => el.textContent?.trim() === "关闭" && !el.closest('[data-slot="dialog-close"]'),
      );
      assert.ok(closeBtn, "应渲染关闭按钮");
      assertSameEl(
        dom.document.activeElement,
        closeBtn,
        "默认 DialogContent 仍应聚焦首个可 tab 元素（关闭按钮），保持现有行为不变",
      );
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("显式 initialFocus 优先于 initialFocusTarget=body-input", async () => {
  const dom = installDom();
  try {
    const { Button } = await import("../src/button.tsx");
    const { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } = await import(
      "../src/dialog.tsx"
    );

    const secondRef = React.createRef();
    const mounted = dom.mount(
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "xl", initialFocusTarget: "body-input", initialFocus: secondRef },
          h(DialogTitle, null, "显式焦点优先"),
          h(DialogDescription, null, "验证调用方显式 initialFocus 不被覆盖"),
          h("input", { id: "first-input", type: "text" }),
          h("input", { id: "second-input", type: "text", ref: secondRef }),
          h(
            DialogFooter,
            null,
            h(Button, { type: "button", variant: "outline" }, "关闭"),
          ),
        ),
      ),
    );
    try {
      await flushInitialFocus(dom);
      const second = dom.document.getElementById("second-input");
      assert.ok(second, "应渲染第二个输入框");
      assertSameEl(dom.document.activeElement, second, "显式 initialFocus 应优先于默认 body-input 策略");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

// 说明：原「system.tsx 的 SettingDialog 启用 initialFocusTarget=body-input」读源码正则断言已删除；
// packages/ui 测试不应反向扫描 apps/console 源码，initialFocusTarget="body-input" 的行为已由上方真实渲染用例覆盖。
test("渲染 <Button> 实心主按钮使用 --weir-shadow-key-solid，禁用态包含 shadow-none", async () => {
  const dom = installDom();
  try {
    const { Button } = await import("../src/button.tsx");
    const mounted = dom.mount(
      h(
        "div",
        null,
        h(Button, { id: "solid-enabled", variant: "default" }, "保存"),
        h(Button, { id: "solid-disabled", variant: "default", disabled: true }, "保存"),
      ),
    );
    try {
      const enabledBtn = dom.document.getElementById("solid-enabled");
      const disabledBtn = dom.document.getElementById("solid-disabled");
      assert.ok(enabledBtn, "应渲染启用态实心主按钮");
      assert.ok(disabledBtn, "应渲染禁用态实心主按钮");

      const enabledClasses = enabledBtn.className.split(/\s+/).filter(Boolean);
      const disabledClasses = disabledBtn.className.split(/\s+/).filter(Boolean);

      assert.equal(
        enabledClasses.includes("shadow-[var(--weir-shadow-key-solid)]"),
        true,
        `启用态实心主按钮 class 应包含 shadow-[var(--weir-shadow-key-solid)]，实际: ${enabledBtn.className}`,
      );
      assert.equal(
        enabledClasses.includes("shadow-[var(--weir-shadow-pill)]"),
        false,
        `启用态实心主按钮不应再使用 --weir-shadow-pill，实际: ${enabledBtn.className}`,
      );
      assert.equal(
        disabledBtn.disabled,
        true,
        "禁用态按钮应具备 disabled 属性",
      );
      assert.equal(
        disabledClasses.some((cls) => cls === "shadow-none" || cls === "disabled:shadow-none"),
        true,
        `禁用态实心主按钮 class 应包含 shadow-none，实际: ${disabledBtn.className}`,
      );
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

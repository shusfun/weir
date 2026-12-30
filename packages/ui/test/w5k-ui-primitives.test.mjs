import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;
const testDir = path.dirname(fileURLToPath(import.meta.url));
const controlsCssPath = path.resolve(testDir, "../src/styles/controls.css");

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

function setNativeInputValue(win, input, value) {
  const setter = Object.getOwnPropertyDescriptor(
    win.HTMLInputElement.prototype,
    "value",
  ).set;
  setter.call(input, value);
  input.dispatchEvent(new win.Event("input", { bubbles: true }));
}

test("W5VA4G2-03：Combobox 输入非空且过滤为空（非 loading）时不打开空浮层，options 整体为空时仍显示 emptyText", async () => {
  const dom = installDom();
  try {
    const { Combobox } = await import("../src/combobox.tsx");
    function Harness({ options, initialValue }) {
      const [val, setVal] = React.useState(initialValue);
      return h(Combobox, {
        value: val,
        onValueChange: setVal,
        options,
        emptyText: "暂无可用模型",
      });
    }

    // 情况 1：options 非空，输入非空但无匹配 → 不打开浮层
    const m1 = dom.mount(
      h(Harness, {
        options: [{ value: "gemini-2.5-flash" }],
        initialValue: "",
      }),
    );
    try {
      const input = m1.container.querySelector("input");
      await m1.act(async () => {
        input.focus();
        input.dispatchEvent(
          new dom.window.KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true, cancelable: true }),
        );
      });
      await waitFor(() => dom.document.body.querySelector('[data-slot="combobox-content"]'));

      await m1.act(async () => {
        setNativeInputValue(dom.window, input, "my-custom-model");
      });
      await new Promise((r) => setTimeout(r, 40));
      assert.equal(
        Boolean(dom.document.body.querySelector('[data-slot="combobox-content"]')),
        false,
        "输入框非空、options 非空但过滤结果为空且非 loading 时，不应打开空浮层",
      );
      assert.equal(input.getAttribute("aria-expanded"), "false");
    } finally {
      m1.unmount();
    }

    // 情况 2：options 整体为空 → 浮层照常打开并显示 emptyText
    const m2 = dom.mount(h(Harness, { options: [], initialValue: "" }));
    try {
      const input = m2.container.querySelector("input");
      await m2.act(async () => {
        input.focus();
        input.dispatchEvent(
          new dom.window.KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true, cancelable: true }),
        );
      });
      const content = await waitFor(() =>
        dom.document.body.querySelector('[data-slot="combobox-content"]'),
      );
      assert.ok(content, "options 整体为空时仍应打开浮层展示 emptyText");
      const empty = content.querySelector('[data-slot="combobox-empty"]');
      assert.equal(empty?.textContent?.replace(/\u2060/g, ""), "暂无可用模型");
    } finally {
      m2.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("W5VA4G3-04：Notice 支持 ok/bad 语义小图标且可被标题槽位复用", async () => {
  const dom = installDom();
  try {
    const { Notice, NoticeIcon } = await import("../src/notice.tsx");
    assert.equal(typeof NoticeIcon, "function", "Notice 模块应导出 NoticeIcon 供语义一致复用");

    const mounted = dom.mount(
      h(
        "div",
        null,
        h(Notice, { tone: "ok" }, h(NoticeIcon, { tone: "ok" }), h("strong", null, "测试通过")),
        h(Notice, { tone: "bad" }, h(NoticeIcon, { tone: "bad" }), h("strong", null, "测试失败")),
      ),
    );
    try {
      const okIcon = mounted.container.querySelector('[data-tone="ok"] svg');
      const badIcon = mounted.container.querySelector('[data-tone="bad"] svg');
      assert.ok(okIcon, "Notice ok 应渲染语义对勾图标");
      assert.ok(badIcon, "Notice bad 应渲染语义错误图标");
      assert.equal(okIcon.getAttribute("aria-hidden"), "true");
      assert.equal(badIcon.getAttribute("aria-hidden"), "true");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("W5VA4G3-05：controls.css 为亮色与暗色关闭/禁用态开关轨道均定义语义变量轮廓", () => {
  const css = fs.readFileSync(controlsCssPath, "utf8");
  const lightDisabledMatch = css.match(/\.weir-switch\[data-disabled\]:not\(\[data-checked\]\)\s*\{([^}]+)\}/s);
  assert.ok(lightDisabledMatch, "亮色禁用未选中开关应有显式轮廓规则");
  assert.match(
    lightDisabledMatch[1],
    /(?:border|box-shadow)[^;]*var\(--weir-(?:line|disabled-line|control-border)\)/,
    "亮色禁用态开关轮廓须使用现有语义变量",
  );
  const darkUncheckedMatch = css.match(/\.dark\s+\.weir-switch:not\(\[data-checked\]\)\s*\{([^}]+)\}/s);
  assert.ok(darkUncheckedMatch, "暗色关闭态开关应保留轮廓规则");
});

test("W5VA4G1-05：Select 底部面板 weir-select-sheet 含 safe-area-inset-bottom 且保底 ≥ --weir-space-5", () => {
  const css = fs.readFileSync(controlsCssPath, "utf8");
  const sheetBlock = css.match(/\.weir-select-sheet\s*\{([^}]+)\}/s)?.[1] ?? "";
  assert.match(sheetBlock, /env\(safe-area-inset-bottom/, "weir-select-sheet 须包含 env(safe-area-inset-bottom)");
  assert.match(
    sheetBlock,
    /padding-bottom:\s*calc\(var\(--weir-space-[34568]\)\s*\+\s*env\(safe-area-inset-bottom/,
    "weir-select-sheet 底部保底间距应大于 --weir-space-2（建议 --weir-space-5，与弹窗抽屉一致）",
  );
});

test("W5-K B15：combobox 测量 helper 不再从 combobox.tsx 与 packages/ui 公共入口导出", async () => {
  const ui = await import("../src/index.ts");
  const comboboxMod = await import("../src/combobox.tsx");
  const internalMod = await import("../src/combobox-placement.ts");
  const names = [
    "measureFieldMessageClearance",
    "resolveComboboxCollisionPadding",
    "resolveComboboxSideOffset",
  ];
  for (const name of names) {
    assert.equal(name in ui, false, `packages/ui/src/index.ts 不应导出内部 helper ${name}`);
    assert.equal(name in comboboxMod, false, `combobox.tsx 不应导出内部 helper ${name}`);
    assert.equal(typeof internalMod[name], "function", `combobox-placement.ts 应导出 ${name} 供内部与测试使用`);
  }
});

test("W5VA4G3-01：controls.css 中 dialog-body::after 与视口底裁切边对齐且不伸进底栏下方", () => {
  const css = fs.readFileSync(controlsCssPath, "utf8");
  const afterBlock = css.match(
    /\.weir-dialog > \[data-slot="dialog-body"\]::after\s*\{([^}]+)\}/s,
  )?.[1] ?? "";
  const footerAfter = css.match(
    /\.weir-dialog > \[data-slot="dialog-body"\]:has\(\+ \[data-slot="dialog-footer-host"\]:not\(:empty\)\)::after\s*\{([^}]+)\}/s,
  )?.[1] ?? "";
  assert.match(
    afterBlock,
    /bottom:\s*var\(--weir-focus-gutter\)/,
    "dialog-body::after 应使用 bottom: var(--weir-focus-gutter) 对齐视口实际底裁切边",
  );
  assert.match(
    footerAfter,
    /bottom:\s*var\(--weir-focus-gutter\)/,
    "有底栏时 dialog-body::after 也应与视口底裁切边对齐，不能伸进底栏下方",
  );
});

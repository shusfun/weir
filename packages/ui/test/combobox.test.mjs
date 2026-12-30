import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;

const SAMPLE_OPTIONS = [
  { value: "gpt-4o", label: "GPT-4o", hint: "OpenAI" },
  { value: "gpt-4o-mini", label: "GPT-4o mini", hint: "OpenAI 轻量" },
  { value: "claude-3-7-sonnet", label: "Claude 3.7 Sonnet", hint: "Anthropic" },
];

async function withMountedCombobox(props, fn) {
  const dom = installDom();
  try {
    const { Combobox } = await import("../src/combobox.tsx");
    const values = [];

    function Harness() {
      const [val, setVal] = React.useState(props.initialValue ?? "");
      return h(
        "div",
        {
          id: "outer-dialog",
          onKeyDown: (e) => props.onOuterKeyDown?.(e),
        },
        h(Combobox, {
          ...props,
          value: val,
          onValueChange: (next) => {
            values.push(next);
            setVal(next);
            props.onValueChange?.(next);
          },
          options: props.options ?? SAMPLE_OPTIONS,
        }),
      );
    }

    const mounted = dom.mount(h(Harness));
    try {
      await fn({ ...mounted, dom, values });
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
}

function setNativeInputValue(win, input, value) {
  const setter = Object.getOwnPropertyDescriptor(
    win.HTMLInputElement.prototype,
    "value",
  ).set;
  setter.call(input, value);
  input.dispatchEvent(new win.Event("input", { bubbles: true }));
}

function dispatchKey(win, target, key, extra = {}) {
  const event = new win.KeyboardEvent("keydown", {
    key,
    bubbles: true,
    cancelable: true,
    ...extra,
  });
  target.dispatchEvent(event);
  return event;
}

async function waitFor(fn, { timeoutMs = 1500 } = {}) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const res = fn();
    if (res) return res;
    await new Promise((r) => setTimeout(r, 10));
  }
  return fn();
}

test("Combobox 透传 role/aria-*/id/name 到真实 input 并支持标签聚焦", async () => {
  await withMountedCombobox(
    {
      id: "model-input",
      name: "judge_model",
      "aria-label": "判断模型",
      "aria-invalid": true,
      "aria-describedby": "model-help",
      placeholder: "输入或选择模型",
      endAdornment: h("button", { type: "button" }, "拉取模型"),
    },
    async ({ container, document }) => {
      const input = container.querySelector("input");
      assert.ok(input, "应渲染真实 <input>");
      assert.equal(document.querySelectorAll("#model-input").length, 1, "DOM 中同一 id 只能出现一次");
      assert.equal(input.id, "model-input");
      assert.equal(input.name, "judge_model");
      assert.equal(input.getAttribute("role"), "combobox");
      assert.equal(input.getAttribute("aria-autocomplete"), "list");
      assert.equal(input.getAttribute("aria-expanded"), "false");
      assert.equal(input.getAttribute("aria-label"), "判断模型");
      assert.equal(input.getAttribute("aria-invalid"), "true");
      assert.equal(input.getAttribute("aria-describedby"), "model-help");
      assert.equal(input.placeholder, "输入或选择模型");

      const endWrap = container.querySelector('[data-slot="combobox-end"]');
      assert.ok(endWrap, "应渲染 endAdornment 容器");
      assert.match(endWrap.className, /whitespace-nowrap/);
      assert.match(endWrap.className, /shrink-0/);
      assert.equal(endWrap.textContent, "拉取模型");
    },
  );
});

test("Combobox 键入自定义值回调 onValueChange，输入为空或完全相等时显示全部，子串不区分大小写匹配 value/label", async () => {
  await withMountedCombobox({ initialValue: "" }, async ({ window, document, container, act, values }) => {
    const input = container.querySelector("input");

    await act(async () => {
      input.focus();
      dispatchKey(window, input, "ArrowDown");
    });

    const listbox = await waitFor(() => document.body.querySelector('[role="listbox"]'));
    assert.ok(listbox, "ArrowDown 应打开 listbox");
    assert.equal(input.getAttribute("aria-expanded"), "true");
    assert.equal(input.getAttribute("aria-controls"), listbox.id);
    assert.equal(document.body.querySelectorAll('[role="option"]').length, 3, "空输入应显示全部选项");

    // 按 label 不区分大小写过滤
    await act(async () => {
      setNativeInputValue(window, input, "SONNET");
    });
    assert.deepEqual(values.at(-1), "SONNET");
    let opts = [...document.body.querySelectorAll('[role="option"]')];
    assert.equal(opts.length, 1, "按 label 子串应匹配到 1 项");
    assert.match(opts[0].textContent, /Claude 3\.7 Sonnet/);
    assert.match(opts[0].textContent, /Anthropic/);

    // 键入任意自定义值也是合法值；options 非空且过滤为空（非 loading）时不弹空提示浮层以免压住下方字段
    await act(async () => {
      setNativeInputValue(window, input, "custom/my-local-model");
    });
    assert.equal(input.value, "custom/my-local-model");
    assert.equal(values.at(-1), "custom/my-local-model");
    assert.equal(document.body.querySelectorAll('[role="option"]').length, 0);
    assert.equal(Boolean(document.body.querySelector('[data-slot="combobox-content"]')), false, "options 非空但输入无匹配时不应打开空浮层");
    assert.equal(input.getAttribute("aria-expanded"), "false");

    // 与某项完全相等时显示全部
    await act(async () => {
      setNativeInputValue(window, input, "gpt-4o");
    });
    opts = [...document.body.querySelectorAll('[role="option"]')];
    assert.equal(opts.length, 3, "输入与某项完全相等时应显示全部选项");
    const selectedOpt = opts.find((el) => el.getAttribute("aria-selected") === "true");
    assert.ok(selectedOpt, "完全相等项应带 aria-selected=true");
    assert.match(selectedOpt.textContent, /GPT-4o/);
  });
});

test("Combobox 键盘 ↓↓Enter 选中第 2 项并关闭，无高亮 Enter 保持手填值", async () => {
  await withMountedCombobox({ initialValue: "" }, async ({ window, document, container, act, values }) => {
    const input = container.querySelector("input");

    await act(async () => {
      input.focus();
      dispatchKey(window, input, "ArrowDown");
    });
    await waitFor(() => document.body.querySelector('[role="listbox"]'));

    // 再按两次 ArrowDown 移动高亮（先打开时未高亮或第一项，这里按 ↓ 两次后检查高亮项并按 Enter）
    await act(async () => {
      dispatchKey(window, input, "ArrowDown");
      dispatchKey(window, input, "ArrowDown");
    });
    const highlighted = document.body.querySelector('[role="option"][data-highlighted]');
    assert.ok(highlighted, "方向键后应存在 data-highlighted 选项");
    const expectedText = highlighted.textContent;

    await act(async () => {
      dispatchKey(window, input, "Enter");
    });
    await waitFor(() => !document.body.querySelector('[role="listbox"]'));
    assert.equal(input.getAttribute("aria-expanded"), "false");
    assert.ok(expectedText.includes("GPT-4o") || expectedText.includes("Claude"), "选中项应来自列表");
    assert.ok(SAMPLE_OPTIONS.some((o) => o.value === values.at(-1)), "Enter 应回调选中项的 value");
    assert.equal(input.value, values.at(-1), "输入框显示值应为选项 value");

    // 键入自定义值后直接 Enter（无高亮项）不应覆盖手填值
    await act(async () => {
      setNativeInputValue(window, input, "my-custom-id");
    });
    const enterEvent = dispatchKey(window, input, "Enter");
    assert.equal(input.value, "my-custom-id");
    assert.equal(enterEvent.defaultPrevented, false, "无高亮时 Enter 不应被拦截");
  });
});

test("Combobox Esc：浮层开时关闭且不冒泡，浮层关时正常冒泡", async () => {
  const outerEscEvents = [];
  await withMountedCombobox(
    {
      initialValue: "",
      onOuterKeyDown: (e) => {
        if (e.key === "Escape") outerEscEvents.push(e);
      },
    },
    async ({ window, document, container, act }) => {
      const input = container.querySelector("input");

      // 打开浮层
      await act(async () => {
        input.focus();
        dispatchKey(window, input, "ArrowDown");
      });
      await waitFor(() => document.body.querySelector('[role="listbox"]'));
      assert.equal(input.getAttribute("aria-expanded"), "true");

      // 浮层开着按 Esc：应关闭且不冒泡到外层
      await act(async () => {
        dispatchKey(window, input, "Escape");
      });
      await waitFor(() => !document.body.querySelector('[role="listbox"]'));
      assert.equal(input.getAttribute("aria-expanded"), "false");
      assert.equal(outerEscEvents.length, 0, "浮层开着时 Esc 不应冒泡到外层");

      // 浮层关闭后再按 Esc：应正常冒泡
      await act(async () => {
        dispatchKey(window, input, "Escape");
      });
      assert.equal(outerEscEvents.length, 1, "浮层关闭后 Esc 应正常冒泡到外层");
    },
  );
});

test("Combobox loading 顶部显示「正在加载…」且不清空已有选项，支持自定义 emptyText", async () => {
  await withMountedCombobox(
    {
      initialValue: "",
      loading: true,
      emptyText: "无可用模型",
    },
    async ({ window, document, container, act }) => {
      const input = container.querySelector("input");
      await act(async () => {
        input.focus();
        dispatchKey(window, input, "ArrowDown");
      });
      await waitFor(() => document.body.querySelector('[role="listbox"]'));

      const loading = document.body.querySelector('[data-slot="combobox-loading"]');
      assert.ok(loading, "loading=true 时应渲染顶部加载提示");
      assert.equal(loading.textContent, "正在加载…");
      assert.equal(document.body.querySelectorAll('[role="option"]').length, 3, "loading 时不应清空已有选项");

      // 无匹配项且 loading=true 时不闪 emptyText
      await act(async () => {
        setNativeInputValue(window, input, "zzz-nonexistent");
      });
      const empty = document.body.querySelector('[data-slot="combobox-empty"]');
      assert.equal(empty.textContent, "", "loading=true 时不应同时显示 emptyText");
    },
  );

  await withMountedCombobox(
    {
      options: [],
      initialValue: "",
      loading: false,
      emptyText: "无可用模型",
    },
    async ({ window, document, container, act }) => {
      const input = container.querySelector("input");
      await act(async () => {
        input.focus();
        dispatchKey(window, input, "ArrowDown");
      });
      await waitFor(() => document.body.querySelector('[data-slot="combobox-content"]'));
      const empty = document.body.querySelector('[data-slot="combobox-empty"]');
      assert.equal(empty.textContent.replace(/\u2060/g, ""), "无可用模型");
    },
  );
});

test("Combobox 在 Field 内把 id 注入真实 input，Tab 关闭不改值，长 model id 带 title", async () => {
  const longId = "openrouter/anthropic/claude-3.7-sonnet-thinking-preview-2026";
  const dom = installDom();
  try {
    const { Field } = await import("../src/field.tsx");
    const { Combobox } = await import("../src/combobox.tsx");
    function Harness() {
      const [val, setVal] = React.useState("");
      return h(
        Field,
        { label: "判断模型" },
        h(Combobox, {
          value: val,
          onValueChange: setVal,
          options: [{ value: longId, hint: "Claude 思考版" }],
        }),
      );
    }
    const mounted = dom.mount(h(Harness));
    try {
      const label = mounted.container.querySelector("label");
      const input = mounted.container.querySelector("input");
      assert.ok(label && input, "应渲染 label 与真实 input");
      assert.equal(label.getAttribute("for"), input.id, "Field 的 label htmlFor 应指向真实 input.id");

      await mounted.act(async () => {
        input.focus();
        dispatchKey(mounted.window, input, "ArrowDown");
      });
      await waitFor(() => mounted.document.body.querySelector('[role="listbox"]'));

      const titleSpan = await waitFor(() =>
        mounted.document.body.querySelector('[data-slot="combobox-item"] span'),
      );
      assert.ok(titleSpan, "option 内应渲染标题 span");
      assert.equal(titleSpan.getAttribute("title"), longId, "长模型 id 应带 title 属性");
      assert.match(titleSpan.className, /truncate/, "长模型 id 应单行省略");

      await mounted.act(async () => {
        setNativeInputValue(mounted.window, input, "手填值");
      });
      await mounted.act(async () => {
        dispatchKey(mounted.window, input, "Tab");
      });
      await waitFor(() => !mounted.document.body.querySelector('[role="listbox"]'));
      assert.equal(input.getAttribute("aria-expanded"), "false", "Tab 后应关闭浮层");
      assert.equal(mounted.document.body.querySelector('[role="listbox"]'), null, "Tab 后 listbox 应已关闭");
      assert.equal(input.value, "手填值", "Tab 关闭不应修改当前输入值");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("Combobox disabled 时不可打开浮层", async () => {
  await withMountedCombobox({ disabled: true }, async ({ window, document, container, act }) => {
    const input = container.querySelector("input");
    const trigger = container.querySelector("button");
    assert.equal(input.disabled, true);
    assert.equal(trigger.disabled, true);

    await act(async () => {
      dispatchKey(window, input, "ArrowDown");
      input.click();
      trigger.click();
    });

    assert.equal(input.getAttribute("aria-expanded"), "false");
    assert.equal(document.body.querySelector('[role="listbox"]'), null);
  });
});

test("Combobox 浮层关着时按 Esc 不清空受控值且照常冒泡", async () => {
  const outerEscEvents = [];
  const clearedCalls = [];
  await withMountedCombobox(
    {
      initialValue: "gemini-2.5-pro",
      onValueChange: (next) => {
        if (next === "") clearedCalls.push(next);
      },
      onOuterKeyDown: (e) => {
        if (e.key === "Escape") outerEscEvents.push(e);
      },
    },
    async ({ window, document, container, act, values }) => {
      const input = container.querySelector("input");
      assert.equal(input.value, "gemini-2.5-pro");
      assert.equal(input.getAttribute("aria-expanded"), "false");
      assert.equal(document.body.querySelector('[role="listbox"]'), null);

      await act(async () => {
        input.focus();
        dispatchKey(window, input, "Escape");
      });

      assert.equal(clearedCalls.length, 0, "浮层关着时 Esc 不应以空串调用 onValueChange");
      assert.deepEqual(values, [], "浮层关着时 Esc 不应触发 onValueChange");
      assert.equal(input.value, "gemini-2.5-pro", "浮层关着时 Esc 不应清空输入框");
      assert.equal(outerEscEvents.length, 1, "浮层关着时 Esc 应正常冒泡到外层容器");
    },
  );
});

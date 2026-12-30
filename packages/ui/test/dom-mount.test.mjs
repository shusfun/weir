import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { mountDom } from "./dom-mount.mjs";

const h = React.createElement;

test("未预置全局 DOM 时直接导入 dom-mount，受控 input 派发真实 input 事件仍触发 onChange", () => {
  assert.equal(globalThis.window, undefined, "用例启动前不应预置 globalThis.window");
  assert.equal(globalThis.document, undefined, "用例启动前不应预置 globalThis.document");

  const changes = [];
  function ControlledInput() {
    const [value, setValue] = React.useState("");
    return h("input", {
      value,
      onChange: (event) => {
        changes.push(event.target.value);
        setValue(event.target.value);
      },
    });
  }

  const mounted = mountDom(h(ControlledInput));
  try {
    const input = mounted.container.querySelector("input");
    assert.ok(input, "应渲染受控 input 元素");

    const valueSetter = Object.getOwnPropertyDescriptor(
      mounted.window.HTMLInputElement.prototype,
      "value",
    ).set;
    assert.equal(typeof valueSetter, "function", "应拿到 HTMLInputElement.prototype.value setter");

    mounted.act(() => {
      valueSetter.call(input, "hello");
      input.dispatchEvent(new mounted.window.Event("input", { bubbles: true }));
    });

    assert.deepEqual(changes, ["hello"], "派发真实 input 事件后 onChange 应被调用一次并拿到新值");
    assert.equal(input.value, "hello", "受控 input 的 value 应同步更新");
  } finally {
    mounted.unmount();
  }

  assert.equal(globalThis.window, undefined, "unmount 后不应残留 globalThis.window");
  assert.equal(globalThis.document, undefined, "unmount 后不应残留 globalThis.document");
});

import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { Form } from "../src/form.tsx";
import { mountDom } from "./dom-mount.mjs";

const h = React.createElement;

function renderForm(props) {
  return h(
    Form,
    props,
    h("input", { id: "invalid-input", "aria-invalid": "true" }),
  );
}

test("Form 仅在有错字段键集合签名或 busy 变化时聚焦第一个 aria-invalid 控件", () => {
  let focusCalls = 0;
  const mounted = mountDom(renderForm({ errors: {}, busy: false }));
  try {
    const input = mounted.document.getElementById("invalid-input");
    assert.ok(input, "应渲染测试输入框");
    const origFocus = input.focus.bind(input);
    input.focus = (...args) => {
      focusCalls += 1;
      return origFocus(...args);
    };

    // 首次出现错误：触发聚焦
    mounted.rerender(renderForm({ errors: { email: "格式错误" }, busy: false }));
    assert.equal(focusCalls, 1, "首次出现错误应聚焦一次");
    assert.equal(mounted.document.activeElement, input);

    // 每次渲染内联传新对象引用，错误字段集合不变：不得重复抢焦点
    mounted.rerender(renderForm({ errors: { email: "格式错误" }, busy: false }));
    assert.equal(focusCalls, 1, "相同错误集合重渲染不应触发 focus");

    mounted.rerender(renderForm({ errors: { email: "文案更新但字段未变" }, busy: false }));
    assert.equal(focusCalls, 1, "同字段集合下仅对象引用/文案变化不应触发 focus");

    // 错误集合新增字段：应触发聚焦
    mounted.rerender(
      renderForm({ errors: { email: "格式错误", password: "太短" }, busy: false }),
    );
    assert.equal(focusCalls, 2, "错误字段集合新增字段时应触发 focus");

    // 键顺序不同但集合一致：不得触发聚焦
    mounted.rerender(
      renderForm({ errors: { password: "太短", email: "格式错误" }, busy: false }),
    );
    assert.equal(focusCalls, 2, "相同字段集合换顺序不应触发 focus");

    // 某个字段清空为假值：集合变化（减少），仍存在错误字段，不得抢回焦点
    mounted.rerender(
      renderForm({ errors: { email: "", password: "太短" }, busy: false }),
    );
    assert.equal(focusCalls, 2, "错误字段减少时不应抢回焦点");

    // 全部错误清除：不触发聚焦
    mounted.rerender(renderForm({ errors: {}, busy: false }));
    assert.equal(focusCalls, 2, "无错误时不应触发 focus");

    // busy 期间有错：不触发聚焦；busy 结束后恢复聚焦
    mounted.rerender(renderForm({ errors: { email: "格式错误" }, busy: true }));
    assert.equal(focusCalls, 2, "busy=true 时不应触发 focus");
    mounted.rerender(renderForm({ errors: { email: "格式错误" }, busy: false }));
    assert.equal(focusCalls, 3, "busy 从 true 变为 false 后应触发 focus");
  } finally {
    mounted.unmount();
  }
});

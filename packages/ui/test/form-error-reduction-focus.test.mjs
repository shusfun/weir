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

test("Form 在错误字段减少时不抢回焦点，仅新增出错字段或 busy 结束仍有错时聚焦", () => {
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

    // 初始两个错误：聚焦一次
    mounted.rerender(renderForm({ errors: { a: "A 错误", b: "B 错误" }, busy: false }));
    assert.equal(focusCalls, 1, "首次出现错误应聚焦一次");

    // 用户修好 B，A 仍有错：不得抢回焦点
    mounted.rerender(renderForm({ errors: { a: "A 错误" }, busy: false }));
    assert.equal(focusCalls, 1, "修好 B 后仅剩 A 错误时不应抢回焦点");

    // 清空 B 的另一种写法（假值）
    mounted.rerender(renderForm({ errors: { a: "A 错误", b: "" }, busy: false }));
    assert.equal(focusCalls, 1, "错误字段集合未新增时不应抢回焦点");

    // 新增错误字段 C：应重新聚焦
    mounted.rerender(renderForm({ errors: { a: "A 错误", c: "C 错误" }, busy: false }));
    assert.equal(focusCalls, 2, "出现新出错字段 C 时应聚焦");

    // 再次提交（busy=true -> false）后即使仍是同样的错误字段也应聚焦
    mounted.rerender(renderForm({ errors: { a: "A 错误", c: "C 错误" }, busy: true }));
    assert.equal(focusCalls, 2, "busy=true 期间不聚焦");
    mounted.rerender(renderForm({ errors: { a: "A 错误", c: "C 错误" }, busy: false }));
    assert.equal(focusCalls, 3, "busy 结束后仍有错误字段应聚焦");
  } finally {
    mounted.unmount();
  }
});

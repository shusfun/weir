import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { Form } from "../src/form.tsx";
import { mountDom } from "./dom-mount.mjs";

const h = React.createElement;

test("Form 命中不可聚焦的 RadioGroup 容器时回退聚焦首个 role=radio", () => {
  const mounted = mountDom(
    h(
      Form,
      { errors: { mode: "请选择运行模式" }, busy: false },
      h(
        "div",
        { role: "radiogroup", "aria-invalid": "true", tabIndex: -1, id: "radiogroup-div" },
        h("span", { role: "radio", tabIndex: 0, id: "first-radio" }, "选项 A"),
      ),
    ),
  );
  try {
    assert.equal(
      mounted.document.activeElement?.id,
      "first-radio",
      "aria-invalid 落在不可聚焦的 radiogroup div 上时，应回退聚焦内部首个 [role=radio]",
    );
  } finally {
    mounted.unmount();
  }
});

test("Form 命中不可聚焦的通用容器时回退聚焦内部首个可聚焦控件", () => {
  const mounted = mountDom(
    h(
      Form,
      { errors: { custom: "输入无效" }, busy: false },
      h(
        "div",
        { "aria-invalid": "true", tabIndex: -1, id: "wrapper-div" },
        h("input", { id: "inner-input" }),
      ),
    ),
  );
  try {
    assert.equal(
      mounted.document.activeElement?.id,
      "inner-input",
      "aria-invalid 落在不可聚焦的 div 上且无 radio 时，应回退聚焦内部首个可聚焦元素",
    );
  } finally {
    mounted.unmount();
  }
});

test("Form 命中不可聚焦的 RadioGroup 且首个 radio 禁用时回退聚焦首个可用 radio", () => {
  const mounted = mountDom(
    h(
      Form,
      { errors: { mode: "请选择运行模式" }, busy: false },
      h(
        "div",
        { role: "radiogroup", "aria-invalid": "true", tabIndex: -1, id: "radiogroup-div" },
        h("span", { role: "radio", "aria-disabled": "true", tabIndex: -1, id: "disabled-radio" }, "禁用选项"),
        h("span", { role: "radio", tabIndex: 0, id: "enabled-radio" }, "可用选项"),
      ),
    ),
  );
  try {
    assert.equal(
      mounted.document.activeElement?.id,
      "enabled-radio",
      "首个 radio 为 aria-disabled=true 时，应回退聚焦第一个可用的 radio",
    );
  } finally {
    mounted.unmount();
  }
});

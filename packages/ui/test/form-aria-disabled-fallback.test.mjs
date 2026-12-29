import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { Form } from "../src/form.tsx";
import { mountDom } from "./dom-mount.mjs";

const h = React.createElement;

const cases = [
  {
    name: "input",
    renderChildren: () => [
      h("input", { key: "skip", id: "skip-input", "aria-disabled": "true" }),
      h("input", { key: "ok", id: "ok-input" }),
    ],
    expectedId: "ok-input",
  },
  {
    name: "textarea",
    renderChildren: () => [
      h("textarea", { key: "skip", id: "skip-textarea", "aria-disabled": "true" }),
      h("textarea", { key: "ok", id: "ok-textarea" }),
    ],
    expectedId: "ok-textarea",
  },
  {
    name: "select",
    renderChildren: () => [
      h("select", { key: "skip", id: "skip-select", "aria-disabled": "true" }),
      h("select", { key: "ok", id: "ok-select" }),
    ],
    expectedId: "ok-select",
  },
  {
    name: "button",
    renderChildren: () => [
      h("button", { key: "skip", type: "button", id: "skip-button", "aria-disabled": "true" }, "不可用"),
      h("button", { key: "ok", type: "button", id: "ok-button" }, "可用"),
    ],
    expectedId: "ok-button",
  },
  {
    name: "a[href]",
    renderChildren: () => [
      h("a", { key: "skip", id: "skip-link", href: "#disabled", "aria-disabled": "true" }, "禁用链接"),
      h("a", { key: "ok", id: "ok-link", href: "#enabled" }, "可用链接"),
    ],
    expectedId: "ok-link",
  },
  {
    name: "[tabindex]",
    renderChildren: () => [
      h("span", { key: "skip", id: "skip-span", tabIndex: 0, "aria-disabled": "true" }, "禁用项"),
      h("span", { key: "ok", id: "ok-span", tabIndex: 0 }, "可用项"),
    ],
    expectedId: "ok-span",
  },
];

for (const tc of cases) {
  test(`Form 回退聚焦跳过 aria-disabled="true" 的 ${tc.name}`, () => {
    const mounted = mountDom(
      h(
        Form,
        { errors: { field: "校验失败" }, busy: false },
        h(
          "div",
          { "aria-invalid": "true", tabIndex: -1, id: "invalid-box" },
          tc.renderChildren(),
        ),
      ),
    );
    try {
      assert.equal(
        mounted.document.activeElement?.id,
        tc.expectedId,
        `${tc.name} 首个元素带 aria-disabled="true" 时应跳过并聚焦 ${tc.expectedId}`,
      );
    } finally {
      mounted.unmount();
    }
  });
}

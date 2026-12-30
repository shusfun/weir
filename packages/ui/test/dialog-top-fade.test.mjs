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

function setScrollMetrics(el, { scrollHeight, clientHeight, scrollTop }) {
  Object.defineProperty(el, "scrollHeight", { value: scrollHeight, configurable: true });
  Object.defineProperty(el, "clientHeight", { value: clientHeight, configurable: true });
  Object.defineProperty(el, "scrollTop", { value: scrollTop, writable: true, configurable: true });
}

test("W4R4-02：DialogContent 滚动后在 dialog-body 上同步 data-overflow-top 与 data-overflow-bottom", async () => {
  const dom = installDom();
  try {
    const { Dialog, DialogContent, DialogDescription, DialogTitle } = await import(
      "../src/dialog.tsx"
    );
    const mounted = dom.mount(
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "md" },
          h(DialogTitle, null, "顶部渐隐测试"),
          h(DialogDescription, null, "正文滚动超过顶部容差后应标记 data-overflow-top"),
          h("div", { style: { height: "1400px" } }, "长内容"),
        ),
      ),
    );
    try {
      const header = dom.document.querySelector('[data-slot="dialog-pinned-header"]');
      const body = dom.document.querySelector('[data-slot="dialog-body"]');
      const viewport = body?.querySelector('[data-slot="scroll-area-viewport"]');
      assert.ok(header && body && viewport, "应渲染固定头、正文容器与滚动视口");

      setScrollMetrics(viewport, { scrollHeight: 1400, clientHeight: 400, scrollTop: 0 });
      await dom.act(async () => {
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(header.getAttribute("data-overflow-top"), null, "在顶部时固定头不应有 data-overflow-top");
      assert.equal(body.getAttribute("data-overflow-top"), null, "在顶部时 dialog-body 不应有 data-overflow-top");
      assert.equal(body.getAttribute("data-overflow-bottom"), "true", "未到底部时应有 data-overflow-bottom");

      setScrollMetrics(viewport, { scrollHeight: 1400, clientHeight: 400, scrollTop: 120 });
      await dom.act(async () => {
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(header.getAttribute("data-overflow-top"), "true", "滚动后固定头应有 data-overflow-top");
      assert.equal(body.getAttribute("data-overflow-top"), "true", "滚动后 dialog-body 应同步有 data-overflow-top");
      assert.equal(body.getAttribute("data-overflow-bottom"), "true", "中间位置应同时有底部溢出标记");

      setScrollMetrics(viewport, { scrollHeight: 1400, clientHeight: 400, scrollTop: 1000 });
      await dom.act(async () => {
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(body.getAttribute("data-overflow-top"), "true", "到底部时顶部仍溢出");
      assert.equal(body.getAttribute("data-overflow-bottom"), null, "到底部时底部溢出标记应消失");
    } finally {
      mounted.unmount();
    }
  } finally {
    dom.dispose();
  }
});

test("W4R4-02：controls.css 为 dialog-body 配置对称的顶部渐隐 ::before 与 scroll-padding-top", () => {
  const css = fs.readFileSync(controlsCssPath, "utf8");
  assert.match(
    css,
    /\[data-slot="dialog-body"\]\s*>\s*\[data-slot="scroll-area-viewport"\][^{]*\{[^}]*scroll-padding-top:/s,
    "弹窗滚动视口须配置 scroll-padding-top 避免聚焦/scrollIntoView 元素被顶部渐隐遮住",
  );
  assert.match(
    css,
    /\[data-slot="dialog-body"\]::before\s*\{[^}]*linear-gradient\(\s*to top,/s,
    "dialog-body::before 须定义自上而下的对称渐隐（linear-gradient to top）",
  );
  assert.match(
    css,
    /\.dark\s+\.weir-dialog\s*>\s*\[data-slot="dialog-body"\]::before\s*\{/s,
    "暗色主题下须提供对称的 dialog-body::before 渐变色",
  );
  assert.match(
    css,
    /\[data-slot="dialog-body"\]\[data-overflow-top="true"\]::before\s*\{[^}]*opacity:\s*1/s,
    "仅在 data-overflow-top=true 时显示顶部渐隐",
  );
  assert.match(
    css,
    /\[data-slot="dialog-pinned-header"\]\[data-overflow-top="true"\]::after\s*\{[^}]*opacity:\s*1/s,
    "须保留现有顶部 1px 分隔线规则",
  );
});

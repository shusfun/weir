import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Ticket } from "../src/board.tsx";
import { CopyButton } from "../src/copy-button.tsx";
import { MotionProvider } from "../src/motion-tier.tsx";

const h = React.createElement;

test("Ticket 把 urlAction 渲染在订阅地址旁并隐藏重复的默认存根复制按钮", () => {
  const html = renderToStaticMarkup(
    h(
      MotionProvider,
      { tier: "balanced" },
      h(Ticket, {
        name: "主力订阅",
        url: "https://example.com/sub/token123",
        urlAction: h(CopyButton, { value: "https://example.com/sub/token123", size: "sm" }, "复制"),
        qr: h("svg", { "aria-label": "二维码" }),
        actions: h("button", { type: "button" }, "导入页"),
      }),
    ),
  );

  // urlAction 必须紧跟在 weir-ticket-url-row 里，位于地址节点之后、存根之前。
  const urlRowIdx = html.indexOf('class="weir-ticket-url-row"');
  const urlIdx = html.indexOf('class="weir-ticket-url"');
  const urlActionIdx = html.indexOf('class="weir-ticket-url-action"');
  const stubIdx = html.indexOf('class="weir-ticket-stub"');
  assert.ok(urlRowIdx >= 0, "缺少 weir-ticket-url-row");
  assert.ok(urlRowIdx < urlIdx && urlIdx < urlActionIdx && urlActionIdx < stubIdx, "urlAction 未紧挨地址位于存根之前");

  // 传了 urlAction 且未显式传 stub 时，存根下不再重复渲染默认「复制」按钮。
  assert.ok(!html.slice(stubIdx).includes("复制"), `存根内不应重复渲染复制按钮，实际 HTML: ${html.slice(stubIdx)}`);
  assert.equal((html.match(/data-slot="copy-icon"/g) ?? []).length, 1, "期望仅 1 个复制按钮图标");

  // 二维码仍保留在存根里。
  assert.ok(html.slice(stubIdx).includes("weir-ticket-qr"), "存根中应保留二维码");
});

test("Ticket 未传 urlAction 时保留默认存根复制按钮（兼容既有调用方）", () => {
  const html = renderToStaticMarkup(
    h(
      MotionProvider,
      { tier: "balanced" },
      h(Ticket, {
        name: "样例",
        url: "https://example.com/sub/demo",
      }),
    ),
  );
  const stubIdx = html.indexOf("weir-ticket-stub");
  assert.ok(stubIdx >= 0);
  assert.ok(!html.includes("weir-ticket-url-action"));
  assert.ok(html.slice(stubIdx).includes("复制"), "未传 urlAction 时存根应保留默认复制按钮");
});

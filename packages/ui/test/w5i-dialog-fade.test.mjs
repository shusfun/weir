import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const controlsCssPath = path.resolve(testDir, "../src/styles/controls.css");

test("VA2-06 / VA3-01 / VA3-02：dialog-body 上下渐隐在亮暗主题下均收口到实色 --weir-raised 且高度为 --weir-gap-33", () => {
  const css = fs.readFileSync(controlsCssPath, "utf8");

  const beforeBlock = css.match(/\.weir-dialog > \[data-slot="dialog-body"\]::before\s*\{([^}]+)\}/s)?.[1] ?? "";
  const afterBlock = css.match(/\.weir-dialog > \[data-slot="dialog-body"\]::after\s*\{([^}]+)\}/s)?.[1] ?? "";
  const darkBeforeBlock = css.match(/\.dark \.weir-dialog > \[data-slot="dialog-body"\]::before\s*\{([^}]+)\}/s)?.[1] ?? "";
  const darkAfterBlock = css.match(/\.dark \.weir-dialog > \[data-slot="dialog-body"\]::after\s*\{([^}]+)\}/s)?.[1] ?? "";

  assert.match(beforeBlock, /height:\s*var\(--weir-gap-33\)/, "顶部渐隐高度应为 --weir-gap-33 (33px)");
  assert.match(afterBlock, /height:\s*var\(--weir-gap-33\)/, "底部渐隐高度应为 --weir-gap-33 (33px)");
  assert.match(beforeBlock, /var\(--weir-raised\)\s+100%/, "顶部渐隐终点应融为实色 --weir-raised，避免分割线硬切开关");
  assert.match(afterBlock, /var\(--weir-raised\)\s+100%/, "底部渐隐终点应融为实色 --weir-raised，避免硬切底栏内容");
  assert.doesNotMatch(beforeBlock, /--weir-shade/, "顶部渐隐不应再用半透明 --weir-shade 导致开关硬切");
  assert.doesNotMatch(afterBlock, /--weir-shade/, "底部渐隐不应再用半透明 --weir-shade 导致渐隐几乎不可见");
  assert.match(darkBeforeBlock, /var\(--weir-raised\)\s+100%/, "暗色顶部渐隐终点应融为实色 --weir-raised");
  assert.match(darkAfterBlock, /var\(--weir-raised\)\s+100%/, "暗色底部渐隐终点应融为实色 --weir-raised");
});

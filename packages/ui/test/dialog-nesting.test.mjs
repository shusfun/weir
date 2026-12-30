import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as dialogMod from "../src/dialog.tsx";

const here = path.dirname(fileURLToPath(import.meta.url));
const dialogSrc = fs.readFileSync(path.resolve(here, "../src/dialog.tsx"), "utf8");

test("dialogLayerZIndex 按层级与深度返回基于 tokens.css 的 CSS 变量表达式", () => {
  assert.equal(typeof dialogMod.dialogLayerZIndex, "function", "dialog.tsx 应导出 dialogLayerZIndex");
  const z = dialogMod.dialogLayerZIndex;

  // page 基准与嵌套递增（上限严格低于 --weir-z-dialog-top）
  assert.equal(z("page", 0), "var(--weir-z-dialog)");
  assert.equal(z("page", 1), "min(calc(var(--weir-z-dialog-top) - 1), calc(var(--weir-z-dialog) + var(--weir-dialog-depth)))");
  assert.equal(z("page", 2), "min(calc(var(--weir-z-dialog-top) - 1), calc(var(--weir-z-dialog) + var(--weir-dialog-depth)))");

  // top 基准与嵌套递增（上限严格低于 --weir-z-floating）
  assert.equal(z("top", 0), "var(--weir-z-dialog-top)");
  assert.equal(z("top", 1), "min(calc(var(--weir-z-floating) - 1), calc(var(--weir-z-dialog-top) + var(--weir-dialog-depth)))");

  // 边界：负数与非法深度回落 0
  assert.equal(z("page", -1), "var(--weir-z-dialog)");
  assert.equal(z("page", Number.NaN), "var(--weir-z-dialog)");
  assert.equal(z("top", -3), "var(--weir-z-dialog-top)");
});

test("DialogOverlay 嵌套层使用足量压暗遮罩 --weir-scrim 并随深度透传 zIndex 与 data-depth", () => {
  assert.doesNotMatch(
    dialogSrc,
    /--weir-scrim-soft/,
    "嵌套弹窗不应使用过淡的 --weir-scrim-soft，避免底层亮色按钮像穿模",
  );
  assert.match(dialogSrc, /data-depth=\{depth\}/);
  assert.match(dialogSrc, /forceRender=\{depth > 0\}/);
  assert.match(dialogSrc, /<DialogOverlay[\s\S]*?zIndex/);
  assert.match(dialogSrc, /<DialogPrimitive\.Popup[\s\S]*?zIndex/);
});

import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const controlsCss = fs.readFileSync(path.resolve(here, "../src/styles/controls.css"), "utf8");
const passwordInputSrc = fs.readFileSync(path.resolve(here, "../src/password-input.tsx"), "utf8");
const vr1Src = fs.readFileSync(path.resolve(here, "./w3-vr1-primitives.test.mjs"), "utf8");
const vz1Src = fs.readFileSync(path.resolve(here, "./w3-vz1-select-sheet-cover.test.mjs"), "utf8");

test("PostW5: controls.css 不再重复定义与 tabs.tsx 相同的 mask-image 渐隐梯度", () => {
  assert.doesNotMatch(
    controlsCss,
    /\.weir-tabs-list:not\(\[data-orientation="vertical"\]\)\[data-overflow-/,
    "Tabs 横向溢出渐隐应只由 tabs.tsx 的 buildTabsMaskImage 维护，避免 CSS/JS 双源漂移",
  );
});

test("PostW5: password-input.tsx 不再使用冗余 useEffect 同步清空复位", () => {
  assert.doesNotMatch(passwordInputSrc, /\buseEffect\b/, "PasswordInput 应在渲染期派生复位 shown，不再用 useEffect");
});

test("PostW5: UI 单测不再使用固定 setTimeout(30)/setTimeout(20) 等待", () => {
  assert.doesNotMatch(vr1Src, /setTimeout\s*\(\s*resolve\s*,\s*30\s*\)/, "w3-vr1-primitives.test.mjs 不得保留固定 setTimeout(30)");
  assert.doesNotMatch(vz1Src, /setTimeout\s*\(\s*resolve\s*,\s*20\s*\)/, "w3-vz1-select-sheet-cover.test.mjs 不得保留固定 setTimeout(20)");
});

import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CheckMark } from "../src/check-mark.tsx";

const h = React.createElement;
const here = path.dirname(fileURLToPath(import.meta.url));
const motionCssPath = path.resolve(here, "../src/styles/motion.css");
const motionCss = fs.readFileSync(motionCssPath, "utf8");

test("CheckMark 静态模式（animate=false）不挂 data-animate，直接显示完整外圈与对勾", () => {
  const html = renderToStaticMarkup(h(CheckMark, { circle: true, animate: false }));
  assert.match(html, /data-slot="check-mark"/);
  assert.match(html, /data-circle="true"/);
  assert.doesNotMatch(html, /data-animate/);
  assert.match(html, /<circle[^>]*class="weir-check-mark-ring"/);
  assert.match(html, /<path[^>]*class="weir-check-mark-tick"/);
});

test("CheckMark 外圈不走描边弧线动画，避免出现未闭合圆弧/加载圈形态", () => {
  const checkMarkSection = motionCss.slice(
    Math.max(0, motionCss.indexOf(".weir-check-mark")),
    motionCss.indexOf(".weir-copy-icon"),
  );
  assert.ok(checkMarkSection.length > 0, "motion.css 应包含 .weir-check-mark 样式段");
  assert.doesNotMatch(
    checkMarkSection,
    /:is\(\s*path\s*,\s*circle\s*\)/,
    "不应把 circle 纳入 stroke-dasharray/dashoffset 描边动画",
  );
  assert.doesNotMatch(
    checkMarkSection,
    /\.weir-check-mark-ring\s*\{[^}]*stroke-dash/,
    "外圈不应设置 stroke-dash 动画，挂载首帧即须闭合",
  );
  assert.doesNotMatch(
    checkMarkSection,
    /animation-delay\s*:\s*var\(--weir-slow\)/,
    "对勾不应延迟 350ms 才开始绘制，避免首帧只有空圈或减少动态下缺对勾",
  );
});

test("CheckMark 在 prefers-reduced-motion 与省电档下直接显示完整对勾", () => {
  const checkMarkSection = motionCss.slice(
    Math.max(0, motionCss.indexOf(".weir-check-mark")),
    motionCss.indexOf(".weir-copy-icon"),
  );
  assert.match(
    checkMarkSection,
    /\[data-motion="lite"\][\s\S]*\.weir-check-mark[\s\S]*animation\s*:\s*none/,
    "省电档下 .weir-check-mark 对勾应禁用动画并直接完整显示",
  );
  assert.match(
    checkMarkSection,
    /prefers-reduced-motion:\s*reduce[\s\S]*\.weir-check-mark[\s\S]*animation\s*:\s*none/,
    "prefers-reduced-motion 下 .weir-check-mark 对勾应禁用动画并直接完整显示",
  );
  assert.match(
    checkMarkSection,
    /prefers-reduced-motion:\s*reduce[\s\S]*\.weir-check-mark[\s\S]*stroke-dashoffset\s*:\s*0/,
    "prefers-reduced-motion 下 .weir-check-mark 必须将 stroke-dashoffset 置 0",
  );
});

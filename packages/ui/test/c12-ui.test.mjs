import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const readSrc = (rel) => fs.readFileSync(path.resolve(here, "..", rel), "utf8");

test("C12-P1-1: MetricStrip 内 Readout 用显式 order（数值→标签→说明），不再 column-reverse 把 caption 顶到数字上方", () => {
  const css = readSrc("src/styles/instruments.css");
  const readoutRule = css.match(/\.weir-metrics\s+\.weir-readout\s*\{[^}]*\}/)?.[0] ?? "";
  assert.ok(readoutRule.length > 0, "应存在 .weir-metrics .weir-readout 规则");
  assert.doesNotMatch(readoutRule, /column-reverse/, "不应再使用 flex-direction: column-reverse");
  assert.match(css, /\.weir-metrics\s+\.weir-readout-value\s*\{[^}]*order:\s*1/);
  assert.match(css, /\.weir-metrics\s+\.weir-readout\s*>\s*\.weir-engraved\s*\{[^}]*order:\s*2/);
  assert.match(css, /\.weir-metrics\s+\.weir-readout-caption\s*\{[^}]*order:\s*3/);
});

test("C12-P1-3: Collapsible variant=section 展开区顶部留出间距避免触发器焦点框压住字段 label", () => {
  const css = readSrc("src/styles/controls.css");
  const bodyRule = css.match(/\.weir-collapsible-section-body\s*\{[^}]*\}/)?.[0] ?? "";
  assert.ok(bodyRule.length > 0, "应存在 .weir-collapsible-section-body 规则");
  assert.doesNotMatch(bodyRule, /padding:\s*0\s+/, "顶部 padding 不应为 0");
  assert.match(bodyRule, /padding:\s*var\(--weir-space-3\)/, "顶部 padding 应与四周一致取 --weir-space-3");
});

test("C12-P1-5: Button 紧凑档位（sm / xs / icon-sm / icon-xs）带 weir-hit 扩大触屏命中区", () => {
  const src = readSrc("src/button.tsx");
  for (const key of ['sm:', 'xs:', '"icon-sm":', '"icon-xs":']) {
    const line = src.split(/\r?\n/).find((l) => l.trim().startsWith(key)) ?? "";
    assert.ok(line.length > 0, `应找到 ${key} 变体定义`);
    assert.match(line, /\bweir-hit\b/, `${key} 变体应包含 weir-hit 伪元素扩区类`);
  }
});

test("C12-P2-11: FlowBoard 窄屏切为竖排避免 390px 词中折行", () => {
  const css = readSrc("src/styles/instruments.css");
  const mediaMatch = css.match(/@media\s*\(max-width:\s*639\.98px\)\s*\{[\s\S]*?\.weir-flow\s*\{[^}]*grid-template-columns:\s*1fr/);
  assert.ok(mediaMatch, "FlowBoard 应在 639.98px 以下切为单列竖排");
});

test("C12-P2-14: BreakdownBar 不再过渡 layout 属性 width", () => {
  const src = readSrc("src/breakdown-bar.tsx");
  assert.doesNotMatch(src, /transition-\[width\]/, "BreakdownBar 不应过渡 width");
});

test("C12-P2-17: StatusLamp sm unknown 横线加宽加粗以提升 1x 区分度", () => {
  const css = readSrc("src/styles/instruments.css");
  const smRule = css.match(/\.weir-lamp\[data-size="sm"\]\s*\{[^}]*\}/)?.[0] ?? "";
  assert.match(smRule, /--lamp-dash-inset:\s*0\.5px/);
  assert.match(smRule, /--lamp-dash-h:\s*1\.5px/);
});

test("C12-P2-15: GlobeBackground 对 demoLinks 与 routes 去重，避免 React 重复 key 警告", () => {
  const src = readSrc("src/globe-background.tsx");
  assert.match(src, /const used = new Set<string>\(\);/, "useDemoLinks 应对随机航线去重");
  assert.match(src, /const seen = new Set<string>\(\);[\s\S]*?if \(seen\.has\(id\)\) return \[\];/, "routes 应对生成的 route id 去重");
});

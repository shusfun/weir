import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { installDom, mountDom } from "./dom-mount.mjs";
import { buttonVariants, Button } from "../src/button.tsx";
import { MetricStrip } from "../src/metric-strip.tsx";
import { Collapsible } from "../src/collapsible.tsx";
import { FlowBoard } from "../src/board.tsx";
import { BreakdownBar } from "../src/breakdown-bar.tsx";
import { StatusLamp } from "../src/lamp.tsx";
import { MotionProvider } from "../src/motion-tier.tsx";
import { GlobeBackground } from "../src/globe-background.tsx";

const h = React.createElement;
const here = path.dirname(fileURLToPath(import.meta.url));
const readSrc = (rel) => fs.readFileSync(path.resolve(here, "..", rel), "utf8");

// 解析 CSS 规则块（保留所属 @media 条件，忽略注释与 @layer 包装）
function parseCssRules(css) {
  const cleaned = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const rules = [];
  function walk(text, mediaStack) {
    let i = 0;
    while (i < text.length) {
      const open = text.indexOf("{", i);
      if (open === -1) break;
      const header = text.slice(i, open).trim();
      let depth = 1;
      let j = open + 1;
      while (j < text.length && depth > 0) {
        if (text[j] === "{") depth += 1;
        else if (text[j] === "}") depth -= 1;
        j += 1;
      }
      const body = text.slice(open + 1, j - 1);
      if (header.startsWith("@layer")) {
        walk(body, mediaStack);
      } else if (header.startsWith("@media")) {
        walk(body, [...mediaStack, header.replace(/\s+/g, " ")]);
      } else if (!header.startsWith("@")) {
        const decls = {};
        for (const part of body.split(";")) {
          const colon = part.indexOf(":");
          if (colon === -1) continue;
          const prop = part.slice(0, colon).trim();
          const val = part.slice(colon + 1).trim();
          if (prop) decls[prop] = val;
        }
        for (const sel of header.split(",").map((s) => s.trim()).filter(Boolean)) {
          rules.push({ selector: sel.replace(/\s+/g, " "), media: mediaStack.join(" && "), decls });
        }
      }
      i = j;
    }
  }
  walk(cleaned, []);
  return rules;
}

const findRule = (rules, selector, mediaIncludes = "") =>
  rules.findLast((r) => r.selector === selector && (mediaIncludes ? r.media.includes(mediaIncludes) : r.media === ""));

test("C12-P1-1: MetricStrip 内 Readout 显式 order（数值→标签→说明，其余子元素兜底 order: 4）且不再 column-reverse", () => {
  const html = renderToStaticMarkup(
    h(MetricStrip, { items: [{ label: "延迟", value: 42, unit: "ms", caption: "近 24 小时" }] }),
  );
  assert.match(html, /class="weir-metrics"/);
  assert.match(html, /class="[^"]*\bweir-readout\b/);
  assert.match(html, /class="[^"]*\bweir-readout-value\b/);
  assert.match(html, /class="[^"]*\bweir-engraved\b/);
  assert.match(html, /class="[^"]*\bweir-readout-caption\b/);

  const rules = parseCssRules(readSrc("src/styles/instruments.css"));
  const readoutRule = findRule(rules, ".weir-metrics .weir-readout");
  assert.ok(readoutRule, "应存在 .weir-metrics .weir-readout 规则");
  assert.equal(readoutRule.decls["flex-direction"], "column");
  assert.equal(findRule(rules, ".weir-metrics .weir-readout > *")?.decls.order, "4");
  assert.equal(findRule(rules, ".weir-metrics .weir-readout-value")?.decls.order, "1");
  assert.equal(findRule(rules, ".weir-metrics .weir-readout > .weir-engraved")?.decls.order, "2");
  assert.equal(findRule(rules, ".weir-metrics .weir-readout-caption")?.decls.order, "3");
});

test("C12-P1-3: Collapsible variant=section 展开区渲染 .weir-collapsible-section-body 且顶部留白为 --weir-space-3", () => {
  const html = renderToStaticMarkup(
    h(Collapsible, { variant: "section", title: "高级", defaultOpen: true }, "正文"),
  );
  assert.match(html, /\bweir-collapsible-section-body\b/);

  const rules = parseCssRules(readSrc("src/styles/controls.css"));
  const bodyRule = findRule(rules, ".weir-collapsible-section-body");
  assert.ok(bodyRule, "应存在 .weir-collapsible-section-body 规则");
  assert.equal(bodyRule.decls.padding, "var(--weir-space-3)");
});

test("C12-P1-5: Button 紧凑档位带 weir-hit，常规档位不带；触屏下容器原语留足间距且群像点相对定位", () => {
  for (const size of ["xs", "sm", "icon-xs", "icon-sm"]) {
    const tokens = buttonVariants({ size }).split(/\s+/);
    assert.ok(tokens.includes("weir-hit"), `buttonVariants({ size: "${size}" }) 应包含 weir-hit`);
    const html = renderToStaticMarkup(h(Button, { size }, "操作"));
    assert.match(html, /\bweir-hit\b/, `<Button size="${size}"> 渲染结果应包含 weir-hit`);
  }
  for (const size of ["default", "lg", "icon", "icon-lg"]) {
    const tokens = buttonVariants({ size }).split(/\s+/);
    assert.equal(tokens.includes("weir-hit"), false, `buttonVariants({ size: "${size}" }) 不应包含 weir-hit`);
  }

  const themeRules = parseCssRules(readSrc("src/styles/theme.css"));
  const instRules = parseCssRules(readSrc("src/styles/instruments.css"));
  const touchMedia = "(pointer: coarse), (max-width: 767.98px)";
  assert.equal(findRule(themeRules, '[data-slot="action-group"].weir-action-group', touchMedia)?.decls.gap, "var(--weir-gap-13)");
  assert.equal(
    findRule(themeRules, '.weir-button-group:not([data-attached="true"])', touchMedia)?.decls.gap,
    "var(--weir-gap-13)",
  );
  assert.equal(findRule(themeRules, ".weir-crowd", touchMedia)?.decls.gap, "var(--weir-gap-41)");
  assert.equal(findRule(instRules, ".weir-crowd-dot")?.decls.position, "relative");
});

test("C12-P2-11: FlowBoard 在 639.98px 以下切为单列竖排", () => {
  const html = renderToStaticMarkup(
    h(FlowBoard, { label: "步骤", steps: [{ label: "A", value: "1", status: "complete" }] }),
  );
  assert.match(html, /\bweir-flow\b/);

  const rules = parseCssRules(readSrc("src/styles/instruments.css"));
  const flowNarrow = findRule(rules, ".weir-flow", "max-width: 639.98px");
  assert.equal(flowNarrow?.decls["grid-template-columns"], "1fr");
});

test("C12-P2-14: BreakdownBar 渲染结果不再过渡 layout 属性 width", () => {
  const html = renderToStaticMarkup(
    h(BreakdownBar, {
      segments: [{ key: "direct", label: "直连", tone: "ok", value: "10 GiB", pct: 100, widthPct: 100 }],
    }),
  );
  assert.doesNotMatch(html, /transition-\[width\]|transition-width|transition-property:\s*width/);
});

test("C12-P2-17: StatusLamp sm unknown 渲染对应属性且横线参数加宽加粗", () => {
  const html = renderToStaticMarkup(h(StatusLamp, { size: "sm", tone: "unknown" }));
  assert.match(html, /data-size="sm"/);
  assert.match(html, /data-tone="unknown"/);

  const rules = parseCssRules(readSrc("src/styles/instruments.css"));
  const smRule = findRule(rules, '.weir-lamp[data-size="sm"]');
  assert.equal(smRule?.decls["--lamp-dash-inset"], "0.5px");
  assert.equal(smRule?.decls["--lamp-dash-h"], "1.5px");
});

test("C12-P2-15: GlobeBackground 对 demo 航线与显式重复 links 去重且无 React 重复 key 警告", () => {
  const savedRandom = Math.random;
  const savedError = console.error;
  const errors = [];
  const dom = installDom({ width: 1280, height: 800 });
  let mounted;
  let roCb = null;
  let roTarget = null;

  class MockIO {
    constructor(cb) { this.cb = cb; }
    observe() { this.cb([{ isIntersecting: true }]); }
    disconnect() {}
  }
  class MockRO {
    constructor(cb) { this.cb = cb; }
    observe(target) {
      roCb = this.cb;
      roTarget = target;
      Object.defineProperty(target, "clientWidth", { value: 300, configurable: true });
      Object.defineProperty(target, "clientHeight", { value: 300, configurable: true });
      this.cb([]);
    }
    disconnect() {}
  }
  dom.window.IntersectionObserver = MockIO;
  dom.window.ResizeObserver = MockRO;
  globalThis.IntersectionObserver = MockIO;
  globalThis.ResizeObserver = MockRO;
  // 强制 Math.random 在前几轮反复产出相同端点组合，覆盖 demo 模式去重分支且避免 b === a 死循环
  const seq = [0, 0.1, 0, 0.1, 0, 0.2, 0, 0.3, 0, 0.4, 0, 0.5, 0, 0.6, 0, 0.7, 0, 0.8, 0, 0.9, 0.1, 0.2, 0.2, 0.3, 0.3, 0.4];
  let idx = 0;
  Math.random = () => seq[idx++ % seq.length];
  console.error = (...args) => { errors.push(args.map(String).join(" ")); };

  try {
    mounted = dom.mount(
      h(
        MotionProvider,
        { tier: "lite" },
        h(GlobeBackground, { demo: true }),
      ),
    );
    if (roCb && roTarget) {
      Object.defineProperty(roTarget, "clientWidth", { value: 300, configurable: true });
      Object.defineProperty(roTarget, "clientHeight", { value: 300, configurable: true });
      dom.act(() => roCb([]));
    }
    const demoFlights = mounted.container.querySelectorAll(".weir-flight");
    assert.equal(demoFlights.length, 9, "demo 模式应去重生成 9 条不重复航线");

    mounted.rerender(
      h(
        MotionProvider,
        { tier: "lite" },
        h(GlobeBackground, {
          nodes: [
            { id: "a", lat: 31.2, lon: 121.5, tone: "ok" },
            { id: "b", lat: 1.35, lon: 103.82, tone: "info" },
          ],
          links: [
            { from: "a", to: "b", tone: "info" },
            { from: "a", to: "b", tone: "info" },
            { from: "a", to: "a", tone: "info" },
          ],
        }),
      ),
    );
    const explicitFlights = mounted.container.querySelectorAll(".weir-flight");
    assert.equal(explicitFlights.length, 1, "显式重复与自环航线应去重为 1 条");
    const dupWarnings = errors.filter((m) => /same key|duplicate key/i.test(m));
    assert.deepEqual(dupWarnings, [], `不应产生 React 重复 key 警告：${dupWarnings.join("\n")}`);
  } finally {
    mounted?.unmount();
    dom.dispose();
    console.error = savedError;
    Math.random = savedRandom;
  }
});

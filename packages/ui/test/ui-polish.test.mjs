import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Sparkline } from "../src/sparkline.tsx";
import * as dialogMod from "../src/dialog.tsx";
import { Select, SelectGroup } from "../src/select.tsx";

const h = React.createElement;
const here = path.dirname(fileURLToPath(import.meta.url));
const readSrc = (rel) => fs.readFileSync(path.resolve(here, "..", rel), "utf8");

test("Sparkline 0 个有效点显示未知且不渲染 svg", () => {
  for (const values of [null, undefined, [], [null, undefined, Number.NaN]]) {
    const html = renderToStaticMarkup(h(Sparkline, { label: "延迟", values }));
    assert.doesNotMatch(html, /<svg\b/);
    assert.match(html, /data-slot="sparkline"/);
    assert.match(html, /data-unknown="true"/);
    assert.doesNotMatch(html, /data-sparse="true"/);
    assert.match(html, /role="img"/);
    assert.match(html, /aria-label="延迟：未知"/);
    assert.match(html, />未知</);
  }
});

test("Sparkline 1-2 个有效点显示样本不足且不渲染 svg", () => {
  for (const values of [[12], [null, 12, null], [12, 18], [12, null, 18, Number.POSITIVE_INFINITY]]) {
    const html = renderToStaticMarkup(h(Sparkline, { label: "延迟", values }));
    assert.doesNotMatch(html, /<svg\b/);
    assert.match(html, /data-slot="sparkline"/);
    assert.match(html, /data-unknown="true"/);
    assert.match(html, /data-sparse="true"/);
    assert.match(html, /role="img"/);
    assert.match(html, /aria-label="延迟：样本不足"/);
    assert.match(html, />样本不足</);
  }
});

test("Sparkline 3 个及以上有效点正常渲染 svg", () => {
  const html = renderToStaticMarkup(h(Sparkline, { label: "延迟", tone: "info", values: [12, 18, null, 9] }));
  assert.match(html, /<svg\b/);
  assert.match(html, /data-slot="sparkline"/);
  assert.match(html, /data-tone="info"/);
  assert.match(html, /aria-label="延迟"/);
  assert.doesNotMatch(html, /data-sparse="true"/);
  assert.doesNotMatch(html, /data-unknown="true"/);
});

test("SelectGroup 默认内边距收紧为 p-1", () => {
  const selectSrc = readSrc("src/select.tsx");
  assert.match(selectSrc, /data-slot="select-group"[\s\S]*?scroll-my-1 p-1/);
  assert.doesNotMatch(selectSrc, /data-slot="select-group"[\s\S]*?scroll-my-1 p-4/);

  const html = renderToStaticMarkup(h(Select, null, h(SelectGroup, null, "项")));
  assert.match(html, /data-slot="select-group"/);
  assert.match(html, /\bp-1\b/);
  assert.doesNotMatch(html, /\bp-4\b/);
});

test("Dialog 导出 DialogPinned 并让固定头具有不透明底衬且不压过关闭按钮", () => {
  assert.equal(typeof dialogMod.DialogPinned, "function", "dialog.tsx 应导出 DialogPinned");
  const pinnedHtml = renderToStaticMarkup(h(dialogMod.DialogPinned, { className: "custom" }, "固定区"));
  assert.match(pinnedHtml, /data-slot="dialog-pinned"/);
  assert.match(pinnedHtml, /\bcustom\b/);
  assert.match(pinnedHtml, />固定区</);

  const dialogSrc = readSrc("src/dialog.tsx");
  const controlsSrc = readSrc("src/styles/controls.css");
  assert.match(dialogSrc, /function isHeader[\s\S]*?node\.type === DialogPinned/);
  assert.match(dialogSrc, /data-slot="dialog-pinned-header"[^>]*relative z-\[1\][^>]*bg-\[var\(--weir-raised\)\]/);
  const closeZInControls = /\.weir-dialog-close\s*\{[^}]*z-index:\s*[2-9]/.test(controlsSrc);
  const closeZInDialog = /weir-dialog-close[^>]*z-\[[2-9]\]/.test(dialogSrc);
  assert.equal(closeZInControls || closeZInDialog, true, "关闭按钮层级应高于 dialog-pinned-header 的 z-[1]");
});

test("controls.css 防止窄屏 Button 与 Button sm 字号回退到 --weir-text-control 并避免小按钮撑满 45px", () => {
  const controlsSrc = readSrc("src/styles/controls.css");
  const buttonRule = controlsSrc.match(/\.weir-button\s*\{[^}]*\}/)?.[0] ?? "";
  assert.doesNotMatch(buttonRule, /--weir-text-control/, ".weir-button 不应再绑定 --weir-text-control");
  assert.match(buttonRule, /font-size:\s*var\(--weir-text-body\)/);
  assert.match(buttonRule, /line-height:\s*var\(--weir-leading-body\)/);

  const buttonSmRule = controlsSrc.match(/\.weir-button-sm\s*\{[^}]*\}/)?.[0] ?? "";
  assert.match(buttonSmRule, /font-size:\s*var\(--weir-text-footnote\)/);
  assert.match(buttonSmRule, /line-height:\s*var\(--weir-leading-footnote\)/);

  const touchMediaBlocks = [...controlsSrc.matchAll(/@media\s*\(pointer:\s*coarse\),\s*\(max-width:\s*767\.98px\)\s*\{([\s\S]*?)\n  \}/g)].map((m) => m[1]);
  const touchMedia = touchMediaBlocks.join("\n");
  assert.match(touchMedia, /\.weir-button-sm\s*\{[^}]*min-width:\s*0/);
  assert.match(touchMedia, /\.weir-button-sm\s*\{[^}]*--weir-button-height:\s*var\(--weir-tap(?:-sm)?\)/);
});

test("instruments.css 收紧 ObjectHero 右侧预览区并固定 .weir-legend 圆点不压缩", () => {
  const instrumentsSrc = readSrc("src/styles/instruments.css");
  const heroAsideRule = instrumentsSrc.match(/\.weir-object-hero\.has-aside\s*\{[^}]*\}/)?.[0] ?? "";
  assert.doesNotMatch(heroAsideRule, /461px/);
  assert.match(heroAsideRule, /341px/);

  const folderCompactRule = instrumentsSrc.match(/\.weir-folder-compact\s*\{[^}]*\}/)?.[0] ?? "";
  assert.doesNotMatch(folderCompactRule, /281px/);
  assert.match(folderCompactRule, /219px/);

  const legendDotRule = instrumentsSrc.match(/\.weir-legend i\s*\{[^}]*\}/)?.[0] ?? "";
  assert.match(legendDotRule, /flex-shrink:\s*0/);
});

test("BreakdownBar 渲染正常分段、钳制宽度、处理全零与未知值及 note", async () => {
  const { BreakdownBar } = await import("../src/breakdown-bar.tsx");

  const normalHtml = renderToStaticMarkup(
    h(BreakdownBar, {
      segments: [
        { key: "direct", label: "直连代理", shortLabel: "直连", tone: "accent", value: "12.4 GiB", pct: 62, widthPct: 140 },
        { key: "relay", label: "中转落地", shortLabel: "中转", tone: "ok", value: "5.2 GiB", pct: 26, widthPct: -5 },
        { key: "non_proxy", label: "非代理流量", shortLabel: "非代理", tone: "warn", value: "2.4 GiB", pct: 12, widthPct: Number.NaN },
      ],
      note: "按上报字节计算",
    }),
  );
  assert.match(normalHtml, /data-slot="breakdown-bar"/);
  assert.match(normalHtml, /role="img"/);
  assert.match(normalHtml, /aria-label="直连代理 62\.0%，中转落地 26\.0%，非代理流量 12\.0%"/);
  assert.match(normalHtml, /style="width:100%"/);
  assert.doesNotMatch(normalHtml, /style="width:-5%"/);
  assert.doesNotMatch(normalHtml, /width:NaN/);
  assert.match(normalHtml, /按上报字节计算/);
  assert.match(normalHtml, /var\(--weir-accent\)/);
  assert.match(normalHtml, /var\(--weir-ok\)/);
  assert.match(normalHtml, /var\(--weir-warn\)/);

  const missingHtml = renderToStaticMarkup(
    h(BreakdownBar, {
      ariaLabel: "自定义分类占比",
      segments: [
        { key: "direct", label: "直连代理", tone: "accent", value: null, pct: null, widthPct: 0 },
        { key: "other", label: "其他", tone: "neutral", value: "", pct: Number.NaN, widthPct: 0 },
      ],
    }),
  );
  assert.match(missingHtml, /aria-label="自定义分类占比"/);
  assert.match(missingHtml, />未知</);
  assert.doesNotMatch(missingHtml, /0\.0%/);
  assert.doesNotMatch(missingHtml, /NaN/);

  const zeroHtml = renderToStaticMarkup(
    h(BreakdownBar, {
      allZero: true,
      emptyText: "暂无流量",
      segments: [
        { key: "direct", label: "直连代理", tone: "accent", value: "0 B", pct: 0, widthPct: 50 },
      ],
    }),
  );
  assert.match(zeroHtml, /data-all-zero="true"/);
  assert.doesNotMatch(zeroHtml, /data-segment="direct"/);
  assert.match(zeroHtml, /暂无流量/);

  const emptyHtml = renderToStaticMarkup(
    h(BreakdownBar, {
      segments: [],
      emptyText: "暂无分类数据",
    }),
  );
  assert.match(emptyHtml, /暂无分类数据/);
  assert.doesNotMatch(emptyHtml, /data-segment=/);
});

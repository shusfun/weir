import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Notice } from "../src/notice.tsx";
import { StatusLamp, toneOf } from "../src/lamp.tsx";
import { Readout, Meter } from "../src/readout.tsx";
import { TrafficUsage, TrafficRing, trafficReading } from "../src/traffic-usage.tsx";
import { MotionProvider } from "../src/motion-tier.tsx";
import { CopyButton } from "../src/copy-button.tsx";
import { ReorderButtons } from "../src/reorder-buttons.tsx";
import { ThemeToggle } from "../src/theme-icon.tsx";
import { FormGrid } from "../src/form.tsx";
import * as emptyCssModule from "../src/styles/tokens.css";

const h = React.createElement;
const render = (element) => renderToStaticMarkup(element);

test("CSS import 被加载器置空为空模块", () => {
  assert.deepEqual(Object.keys(emptyCssModule), []);
});

test("Notice 默认语气与 role=status/alert 语义", () => {
  const infoHtml = render(h(Notice, null, "普通说明"));
  assert.match(infoHtml, /data-slot="notice"/);
  assert.match(infoHtml, /data-tone="info"/);
  assert.doesNotMatch(infoHtml, /\brole="/);
  assert.match(infoHtml, /普通说明/);

  for (const tone of ["ok", "warn", "insight"]) {
    const html = render(h(Notice, { tone }, `${tone} 提示`));
    assert.match(html, new RegExp(`data-tone="${tone}"`));
    assert.doesNotMatch(html, /\brole="/);
  }

  const okStatus = render(h(Notice, { tone: "ok", role: "status" }, "已保存"));
  assert.match(okStatus, /data-tone="ok"/);
  assert.match(okStatus, /role="status"/);

  const badDefault = render(h(Notice, { tone: "bad" }, "保存失败"));
  assert.match(badDefault, /data-tone="bad"/);
  assert.match(badDefault, /role="alert"/);

  const badOverride = render(h(Notice, { tone: "bad", role: "status" }, "低优提示"));
  assert.match(badOverride, /data-tone="bad"/);
  assert.match(badOverride, /role="status"/);
});

test("StatusLamp 与 toneOf 状态映射和无障碍属性", () => {
  assert.equal(toneOf("online"), "ok");
  assert.equal(toneOf("pending"), "warn");
  assert.equal(toneOf("running"), "info");
  assert.equal(toneOf("failed"), "bad");
  assert.equal(toneOf("idle"), "idle");
  assert.equal(toneOf("offline"), "off");
  assert.equal(toneOf(undefined), "unknown");
  assert.equal(toneOf(null), "unknown");
  assert.equal(toneOf(""), "unknown");
  assert.equal(toneOf("mystery"), "unknown");

  const decorative = render(h(StatusLamp, { tone: "unknown" }));
  assert.match(decorative, /data-slot="lamp"/);
  assert.match(decorative, /data-tone="unknown"/);
  assert.match(decorative, /aria-hidden="true"/);
  assert.doesNotMatch(decorative, /\brole="/);
  assert.doesNotMatch(decorative, /aria-label="/);

  const labeled = render(h(StatusLamp, { tone: "ok", size: "lg", label: "节点在线" }));
  assert.match(labeled, /data-tone="ok"/);
  assert.match(labeled, /data-size="lg"/);
  assert.match(labeled, /role="img"/);
  assert.match(labeled, /aria-label="节点在线"/);
  assert.doesNotMatch(labeled, /aria-hidden="true"/);
});

test("Readout 缺失值显示「未知」且不落 0，正常值与 0 保留单位", () => {
  for (const missing of [null, undefined, "未知"]) {
    const html = render(h(Readout, { label: "延迟", value: missing, unit: "ms" }));
    assert.match(html, /data-slot="readout"/);
    assert.match(html, /data-unknown="true"/);
    assert.match(html, /<span class="weir-readout-value">未知<\/span>/);
    assert.doesNotMatch(html, /weir-readout-unit/);
  }

  // lite 档直接渲染静态文本，便于核对 0 与数值显示
  const zeroHtml = render(h(MotionProvider, { tier: "lite" }, h(Readout, { label: "错误数", value: 0, unit: "次" })));
  assert.match(zeroHtml, /data-unknown="false"/);
  assert.match(zeroHtml, />0<\/span>/);
  assert.match(zeroHtml, /weir-readout-unit">次<\/span>/);

  // balanced（SSR 默认）档通过 Counter 渲染 sr-only 原值与视觉数字带
  const normalHtml = render(h(Readout, { label: "延迟", value: 42, unit: "ms", caption: "平均", variant: "lcd" }));
  assert.match(normalHtml, /data-variant="lcd"/);
  assert.match(normalHtml, /data-unknown="false"/);
  assert.match(normalHtml, /<span class="sr-only">42<\/span>/);
  assert.match(normalHtml, /weir-readout-unit">ms<\/span>/);
  assert.match(normalHtml, /weir-readout-caption">平均<\/span>/);

  const textHtml = render(h(Readout, { label: "状态", value: "长期有效" }));
  assert.match(textHtml, /data-unknown="false"/);
  assert.match(textHtml, /长期有效/);
});

test("Meter 缺失或非法值标记未知且不落 0，正常与超阈值渲染进度条", () => {
  for (const [value, max] of [
    [null, 100],
    [undefined, 100],
    [50, null],
    [50, undefined],
    [Number.NaN, 100],
    [50, Number.POSITIVE_INFINITY],
    [50, 0],
    [50, -10],
  ]) {
    const html = render(h(Meter, { value, max, label: "CPU" }));
    assert.match(html, /role="meter"/);
    assert.match(html, /data-unknown="true"/);
    assert.match(html, /aria-valuetext="未知"/);
    assert.doesNotMatch(html, /aria-valuenow="/);
    assert.doesNotMatch(html, /aria-valuemax="/);
    assert.doesNotMatch(html, /data-tone="/);
    assert.doesNotMatch(html, /<span /);
  }

  const zeroHtml = render(h(Meter, { value: 0, max: 100, label: "CPU" }));
  assert.match(zeroHtml, /data-unknown="false"/);
  assert.match(zeroHtml, /aria-valuenow="0"/);
  assert.match(zeroHtml, /aria-valuemax="100"/);
  assert.match(zeroHtml, /aria-valuetext="0%"/);
  assert.match(zeroHtml, /style="width:0%"/);
  assert.doesNotMatch(zeroHtml, /data-tone="/);

  const normalHtml = render(h(Meter, { value: 50, max: 100, label: "内存" }));
  assert.match(normalHtml, /aria-valuetext="50%"/);
  assert.match(normalHtml, /style="width:50%"/);
  assert.doesNotMatch(normalHtml, /data-tone="/);

  const warnHtml = render(h(Meter, { value: 80, max: 100, label: "磁盘" }));
  assert.match(warnHtml, /data-tone="warn"/);
  assert.match(warnHtml, /aria-valuetext="80%"/);

  const badHtml = render(h(Meter, { value: 95, max: 100, label: "磁盘" }));
  assert.match(badHtml, /data-tone="bad"/);
  assert.match(badHtml, /aria-valuetext="95%"/);

  const clampedHtml = render(h(Meter, { value: 150, max: 100, label: "流量" }));
  assert.match(clampedHtml, /data-tone="bad"/);
  assert.match(clampedHtml, /aria-valuetext="100%"/);
  assert.match(clampedHtml, /style="width:100%"/);
});

test("TrafficUsage 覆盖未知 / 0 / 正常三态与边界", () => {
  // 未知：用量缺失 / 非法
  for (const used of [null, undefined, -1, Number.NaN]) {
    const html = render(h(TrafficUsage, { used, quota: 1024 }));
    assert.match(html, /aria-label="未知 \/ 1 KiB"/);
    assert.match(html, /<small>用量未知<\/small>/);
    assert.doesNotMatch(html, /weir-mini-dots/);
  }

  // 未知：额度缺失 / 双缺失
  const unknownQuota = render(h(TrafficUsage, { used: 1024, quota: null }));
  assert.match(unknownQuota, /aria-label="1 KiB \/ 额度未知"/);
  assert.doesNotMatch(unknownQuota, /weir-mini-dots/);
  assert.doesNotMatch(unknownQuota, /<small>/);

  const bothUnknown = render(h(TrafficUsage, { used: null, quota: null }));
  assert.match(bothUnknown, /aria-label="未知 \/ 额度未知"/);
  assert.doesNotMatch(bothUnknown, /weir-mini-dots/);

  // 0：正常零用量 & 零额度 & 不限额度
  const zeroUsed = render(h(TrafficUsage, { used: 0, quota: 1024 }));
  assert.match(zeroUsed, /aria-label="0 KiB \/ 1 KiB"/);
  assert.match(zeroUsed, /aria-label="已用 0%"/);
  assert.equal((zeroUsed.match(/<i(?:\s|>)/g) ?? []).length, 21);
  assert.equal((zeroUsed.match(/data-on="/g) ?? []).length, 0);

  const zeroQuota = render(h(TrafficUsage, { used: 0, quota: 0 }));
  assert.match(zeroQuota, /aria-label="0 B \/ 0 B"/);
  assert.match(zeroQuota, /<small>零额度<\/small>/);
  assert.doesNotMatch(zeroQuota, /weir-mini-dots/);

  const unlimited = render(h(TrafficUsage, { used: 1024, quota: null, unlimited: true }));
  assert.match(unlimited, /aria-label="1 KiB \/ 不限额度"/);
  assert.doesNotMatch(unlimited, /weir-mini-dots/);

  // 正常 / 警告 / 超额
  const normal = render(h(TrafficUsage, { used: 512, quota: 1024 }));
  assert.match(normal, /aria-label="0\.5 KiB \/ 1 KiB"/);
  assert.match(normal, /aria-label="已用 50%"/);
  assert.equal((normal.match(/data-on="accent"/g) ?? []).length, 11);

  const warn = render(h(TrafficUsage, { used: 922, quota: 1024 }));
  assert.match(warn, /data-on="warn"/);

  const over = render(h(TrafficUsage, { used: 1536, quota: 1024 }));
  assert.match(over, /aria-label="已用 150%"/);
  assert.equal((over.match(/data-on="bad"/g) ?? []).length, 21);

  // TrafficRing 与 trafficReading 保持一致
  const unknownRing = render(h(TrafficRing, { used: null, quota: 1024 }));
  const unknownReading = trafficReading({ used: null, quota: 1024 });
  assert.match(unknownRing, /role="img"/);
  assert.ok(unknownRing.includes(`aria-label="本月流量 ${unknownReading.text}，${unknownReading.state}"`));
});

test("纯图标按钮原语（CopyButton / ReorderButtons / ThemeToggle）具可访问名称", () => {
  const copyIconOnly = render(h(CopyButton, { value: "https://example.com/sub", "aria-label": "复制订阅地址" }));
  assert.match(copyIconOnly, /data-slot="button"/);
  assert.match(copyIconOnly, /data-size="icon"/);
  assert.match(copyIconOnly, /data-variant="ghost"/);
  assert.match(copyIconOnly, /aria-label="复制订阅地址"/);
  assert.match(copyIconOnly, /title="复制订阅地址"/);
  assert.match(copyIconOnly, /data-slot="copy-icon"[^>]*aria-hidden="true"/);
  assert.match(copyIconOnly, /aria-live="polite"/);

  const copyWithLabel = render(h(CopyButton, { value: "abc" }, "复制链接"));
  assert.match(copyWithLabel, /data-size="default"/);
  assert.doesNotMatch(copyWithLabel, /title="/);
  assert.match(copyWithLabel, /复制链接/);

  const reorder = render(
    h(ReorderButtons, {
      label: "规则 A",
      onUp() {},
      onDown() {},
      upDisabled: true,
      downDisabled: false,
    }),
  );
  assert.match(reorder, /role="group"/);
  assert.match(reorder, /aria-label="调整 规则 A 顺序"/);
  assert.match(reorder, /aria-label="上移 规则 A"[^>]*disabled=""|disabled=""[^>]*aria-label="上移 规则 A"/);
  assert.match(reorder, /aria-label="下移 规则 A"/);

  const theme = render(h(ThemeToggle, { mode: "light", onModeChange() {} }));
  assert.match(theme, /data-size="icon-sm"/);
  assert.match(theme, /data-variant="ghost"/);
  assert.match(theme, /aria-label="界面主题：浅色，点击切换为深色"/);
  assert.match(theme, /title="主题：浅色（点击切换为深色）"/);
  assert.match(theme, /<svg[^>]*aria-hidden="true"/);
});

test("FormGrid mobileCols 默认窄屏单列，mobileCols={2} 输出 grid-cols-2", () => {
  const classesOf = (html) => {
    const m = /class="([^"]*)"/.exec(html);
    return m ? m[1].split(/\s+/).filter(Boolean) : [];
  };

  const defaultHtml = render(h(FormGrid, null));
  assert.match(defaultHtml, /data-slot="form-grid"/);
  const defaultClasses = classesOf(defaultHtml);
  assert.equal(defaultClasses.includes("grid-cols-2"), false);
  assert.equal(defaultClasses.includes("sm:grid-cols-2"), true);

  const twoColsClasses = classesOf(render(h(FormGrid, { mobileCols: 2 })));
  assert.equal(twoColsClasses.includes("grid-cols-2"), true);
  assert.equal(twoColsClasses.includes("sm:grid-cols-2"), true);

  const threeColsClasses = classesOf(render(h(FormGrid, { cols: 3, mobileCols: 2 })));
  assert.equal(threeColsClasses.includes("grid-cols-2"), true);
  assert.equal(threeColsClasses.includes("lg:grid-cols-3"), true);
});

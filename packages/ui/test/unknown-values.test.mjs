import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Readout } from "../src/readout.tsx";
import { TrafficRing } from "../src/traffic-usage.tsx";

const h = React.createElement;

test("Readout 把非有限数字按未知显示，不渲染 NaN / Infinity 与单位", () => {
  for (const value of [Number.NaN, Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY]) {
    const html = renderToStaticMarkup(h(Readout, { label: "延迟", value, unit: "ms" }));
    assert.match(html, /data-unknown="true"/);
    assert.match(html, /未知/);
    assert.doesNotMatch(html, /NaN|Infinity/);
    assert.doesNotMatch(html, /weir-readout-unit/);
  }
});

test("TrafficRing 用量未知时标题不带单位", () => {
  const html = renderToStaticMarkup(h(TrafficRing, { used: null, quota: null }));
  assert.match(html, /本月已用</);
  assert.doesNotMatch(html, /本月已用 · /);
});

test("TrafficRing 用量已知时标题带单位", () => {
  const html = renderToStaticMarkup(h(TrafficRing, { used: 2048, quota: 4096 }));
  assert.match(html, /本月已用 · KiB/);
});

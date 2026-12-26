import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as trafficState from "../src/lib/traffic-state.ts";

const here = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(here, "..");
const fmtBytes = (n) => (typeof n === "number" && Number.isFinite(n) ? `${n} B` : "未知");

test("traffic-state.ts 提供统一的订阅源流量解析入口（sourceTrafficUsed / resolveSourceTraffic）", () => {
  assert.equal(typeof trafficState.sourceTrafficUsed, "function", "应导出 sourceTrafficUsed");
  assert.equal(typeof trafficState.resolveSourceTraffic, "function", "应导出 resolveSourceTraffic");

  const { sourceTrafficUsed, resolveSourceTraffic } = trafficState;

  // sourceTrafficUsed：缺字段、null、负数、NaN、Infinity 一律返回 null（未知），不落 0
  assert.equal(sourceTrafficUsed(null), null);
  assert.equal(sourceTrafficUsed(undefined), null);
  assert.equal(sourceTrafficUsed({}), null);
  assert.equal(sourceTrafficUsed({ upload: 100 }), null);
  assert.equal(sourceTrafficUsed({ download: 200 }), null);
  assert.equal(sourceTrafficUsed({ upload: -1, download: 200 }), null);
  assert.equal(sourceTrafficUsed({ upload: 100, download: Number.NaN }), null);
  assert.equal(sourceTrafficUsed({ upload: Number.POSITIVE_INFINITY, download: 0 }), null);
  assert.equal(sourceTrafficUsed({ upload: 0, download: 0 }), 0);
  assert.equal(sourceTrafficUsed({ upload: 100, download: 250 }), 350);

  // quota 为 0 / 缺失 / null / 负数 / NaN / Infinity 时绝不进入 meter（避免 TrafficUsage 显示「零额度」或 0%）
  for (const quota of [0, null, undefined, -10, Number.NaN, Number.POSITIVE_INFINITY]) {
    const unknownBoth = resolveSourceTraffic({ used: null, quota, formatBytes: fmtBytes });
    assert.deepEqual(unknownBoth, { mode: "text", text: "未知" });

    const knownUsed = resolveSourceTraffic({ used: 350, quota, formatBytes: fmtBytes });
    assert.deepEqual(knownUsed, { mode: "text", text: "350 B / 未知" });
  }

  // 上游明确无限额：进入 meter 且标记 unlimited，文本与 trafficWidgetValueText 同源
  assert.deepEqual(resolveSourceTraffic({ used: 512, quota: 0, unlimited: true, formatBytes: fmtBytes }), {
    mode: "meter",
    used: 512,
    quota: 0,
    unlimited: true,
    text: "512 B / 不限",
  });
  assert.deepEqual(resolveSourceTraffic({ used: null, quota: null, unlimited: true, formatBytes: fmtBytes }), {
    mode: "meter",
    used: null,
    quota: 0,
    unlimited: true,
    text: "未知 / 不限",
  });

  // 有效正数额度
  assert.deepEqual(resolveSourceTraffic({ used: 120, quota: 1000, formatBytes: fmtBytes }), {
    mode: "meter",
    used: 120,
    quota: 1000,
    unlimited: false,
    text: "120 B / 1000 B",
  });
  assert.deepEqual(resolveSourceTraffic({ used: null, quota: 1000, formatBytes: fmtBytes }), {
    mode: "meter",
    used: null,
    quota: 1000,
    unlimited: false,
    text: "未知 / 1000 B",
  });
});

test("subscription-sources.tsx 复用 traffic-state.ts，不再自带「未提供额度 / 未提供总额度」分支", () => {
  const src = fs.readFileSync(path.join(consoleRoot, "src/components/subscription-sources.tsx"), "utf8");
  assert.equal(src.includes("../lib/traffic-state"), true, "应从 ../lib/traffic-state 导入公共口径");
  assert.equal(src.includes("resolveSourceTraffic("), true, "应调用 resolveSourceTraffic");
  assert.equal(src.includes("sourceTrafficUsed("), true, "应调用 sourceTrafficUsed");
  assert.equal(src.includes("未提供总额度"), false, "不应再内联「未提供总额度」文案");
  assert.equal(src.includes("未提供额度"), false, "不应再保留局部 sourceTrafficText 的「未提供额度」分支");
  assert.equal(src.includes("function sourceTrafficText("), false, "应删除重复的局部 sourceTrafficText 函数");
});

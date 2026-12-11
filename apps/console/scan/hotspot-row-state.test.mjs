import fs from "node:fs/promises";
import { createRequire } from "node:module";
import assert from "node:assert/strict";

const require = createRequire(new URL("../package.json", import.meta.url));
const ts = require("typescript");
const source = await fs.readFile(new URL("../src/features/observability/hotspot-state.ts", import.meta.url), "utf8");
const code = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } }).outputText;
const {
  deadLetterOperation,
  regularOperations,
  operations,
  formatFailedStep,
  hotspotRowState,
  summarizeHotspots,
} = await import("data:text/javascript;base64," + Buffer.from(code).toString("base64"));

const sample = (operation, overrides = {}) => ({
  operation,
  calls: 0,
  slow: 0,
  failures: 0,
  p95_ms: null,
  max_ms: null,
  last_anomaly_at: null,
  ...overrides,
});
const hotspotsDoc = (items) => ({
  coverage_start: "2026-12-11T00:00:00Z",
  sampled_at: "2026-12-11T00:15:00Z",
  items,
});

assert.equal(regularOperations.length, 6);
assert.equal(operations.length, 7);

// 1. 投影死信三态色调与状态边界
assert.deepEqual(hotspotRowState(deadLetterOperation, undefined, false), {
  status: "未知",
  tone: "neutral",
  noteworthy: false,
  observed: false,
});
assert.deepEqual(hotspotRowState(deadLetterOperation, undefined, true), {
  status: "未知",
  tone: "neutral",
  noteworthy: false,
  observed: false,
});
assert.deepEqual(hotspotRowState(deadLetterOperation, sample(deadLetterOperation), true), {
  status: "无死信",
  tone: "ok",
  noteworthy: false,
  observed: true,
});
assert.deepEqual(hotspotRowState(deadLetterOperation, sample(deadLetterOperation, { calls: 1, failures: 0, slow: 0 }), true), {
  status: "出现死信",
  tone: "bad",
  noteworthy: true,
  observed: true,
});
assert.deepEqual(hotspotRowState(deadLetterOperation, sample(deadLetterOperation, { calls: 0, failures: 1 }), true), {
  status: "出现死信",
  tone: "bad",
  noteworthy: true,
  observed: true,
});

// 2. 常规热点全部状态边界
const regOp = regularOperations[0];
assert.deepEqual(hotspotRowState(regOp, undefined, false), {
  status: "未知",
  tone: "neutral",
  noteworthy: false,
  observed: false,
});
assert.deepEqual(hotspotRowState(regOp, undefined, true), {
  status: "未采样",
  tone: "neutral",
  noteworthy: false,
  observed: false,
});
assert.deepEqual(hotspotRowState(regOp, sample(regOp, { calls: 0 }), true), {
  status: "未采样",
  tone: "neutral",
  noteworthy: false,
  observed: false,
});
assert.deepEqual(hotspotRowState(regOp, sample(regOp, { calls: 4 }), true), {
  status: "样本不足",
  tone: "neutral",
  noteworthy: false,
  observed: true,
});
assert.deepEqual(hotspotRowState(regOp, sample(regOp, { calls: 5 }), true), {
  status: "未达告警阈值",
  tone: "neutral",
  noteworthy: false,
  observed: true,
});
assert.deepEqual(hotspotRowState(regOp, sample(regOp, { calls: 5, failures: 2 }), true), {
  status: "未达告警阈值",
  tone: "neutral",
  noteworthy: false,
  observed: true,
});
assert.deepEqual(hotspotRowState(regOp, sample(regOp, { calls: 2, slow: 1 }), true), {
  status: "慢调用",
  tone: "warn",
  noteworthy: true,
  observed: true,
});
assert.deepEqual(hotspotRowState(regOp, sample(regOp, { calls: 3, failures: 3 }), true), {
  status: "重复失败",
  tone: "warn",
  noteworthy: true,
  observed: true,
});
assert.deepEqual(hotspotRowState(regOp, sample(regOp, { calls: 5, failures: 3, slow: 2 }), true), {
  status: "重复失败、慢调用",
  tone: "warn",
  noteworthy: true,
  observed: true,
});

// 3. 整体热点汇总与失败步骤映射边界
assert.equal(summarizeHotspots(undefined).health, "unknown");
assert.equal(summarizeHotspots(undefined).metricValue, null);

const emptySummary = summarizeHotspots(hotspotsDoc([]));
assert.equal(emptySummary.health, "unknown");
assert.equal(emptySummary.legendDetail, "未采样");
assert.equal(emptySummary.metricValue, "未知 / 0");
assert.equal(emptySummary.coverageNote, "6 项常规热点未采样 · 投影死信观测缺失");

const coldStartSummary = summarizeHotspots(hotspotsDoc([...regularOperations.map((op) => sample(op)), sample(deadLetterOperation)]));
assert.equal(coldStartSummary.health, "unknown");
assert.equal(coldStartSummary.legendDetail, "未采样");
assert.equal(coldStartSummary.metricValue, "0 / 1");
assert.equal(coldStartSummary.coverageNote, "6 项常规热点未采样");

const healthySummary = summarizeHotspots(
  hotspotsDoc([...regularOperations.map((op) => sample(op, { calls: 5 })), sample(deadLetterOperation)]),
);
assert.equal(healthySummary.health, "ok");
assert.equal(healthySummary.metricValue, "0 / 7");
assert.equal(healthySummary.metricCaption, "近 15 分钟");
assert.equal(healthySummary.coverageNote, undefined);

const deadLetterAlertSummary = summarizeHotspots(
  hotspotsDoc([...regularOperations.map((op) => sample(op, { calls: 5 })), sample(deadLetterOperation, { calls: 1 })]),
);
assert.equal(deadLetterAlertSummary.health, "bad");
assert.equal(deadLetterAlertSummary.alarms, 1);

const regularWarnSummary = summarizeHotspots(
  hotspotsDoc([
    sample(regularOperations[0], { calls: 2, slow: 1 }),
    ...regularOperations.slice(1).map((op) => sample(op, { calls: 5 })),
    sample(deadLetterOperation),
  ]),
);
assert.equal(regularWarnSummary.health, "warn");
assert.equal(regularWarnSummary.alarms, 1);

const missingDeadLetterSummary = summarizeHotspots(hotspotsDoc(regularOperations.map((op) => sample(op, { calls: 5 }))));
assert.equal(missingDeadLetterSummary.health, "unknown");
assert.equal(missingDeadLetterSummary.legendDetail, "覆盖不全或样本不足");
assert.equal(missingDeadLetterSummary.coverageNote, "投影死信观测缺失");

assert.equal(formatFailedStep("retention-policy"), "读取保留策略");
assert.equal(formatFailedStep("renew-certs"), "续签证书");
assert.equal(formatFailedStep(" unknown-step "), "unknown-step");

console.log("hotspot row state regression: 23 assertions passed");

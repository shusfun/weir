import { test } from "node:test";
import assert from "node:assert/strict";
import { formatMaxStableConcurrency, formatStopReason } from "../src/lib/concurrency-probe.ts";

test("formatMaxStableConcurrency 区分未知、无稳定档位与有效并发数", () => {
  assert.deepEqual(formatMaxStableConcurrency(null), { value: "未知" });
  assert.deepEqual(formatMaxStableConcurrency(undefined), { value: "未知" });
  assert.deepEqual(formatMaxStableConcurrency(Number.NaN), { value: "未知" });
  assert.deepEqual(formatMaxStableConcurrency(Number.POSITIVE_INFINITY), { value: "未知" });
  assert.deepEqual(formatMaxStableConcurrency(-1), { value: "未知" });
  assert.deepEqual(formatMaxStableConcurrency(1.5), { value: "未知" });
  assert.deepEqual(formatMaxStableConcurrency(0), { value: "无稳定档位" });
  assert.deepEqual(formatMaxStableConcurrency(1), { value: 1, unit: "路" });
  assert.deepEqual(formatMaxStableConcurrency(8), { value: 8, unit: "路" });
});

test("formatStopReason 将早停原因码翻成人话并兜底未知值", () => {
  assert.equal(formatStopReason("high_failure_rate"), "阶段成功率低于 50%");
  assert.equal(formatStopReason("latency_degraded"), "延迟 P95 显著劣化（≥ 基线 3 倍且增加 ≥ 500 ms）");
  assert.equal(formatStopReason("max_duration"), "达到单次压测时长上限");
  assert.equal(formatStopReason("cancelled"), "压测已取消");
  assert.equal(formatStopReason("custom_reason"), "custom_reason");
  assert.equal(formatStopReason(""), "原因未知");
  assert.equal(formatStopReason(null), "原因未知");
  assert.equal(formatStopReason(undefined), "原因未知");
});

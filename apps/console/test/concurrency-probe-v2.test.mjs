import { test } from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_THROUGHPUT_CONNS,
  DEFAULT_THROUGHPUT_MIB,
  MIB_BYTES,
  THROUGHPUT_BYTE_BUDGET,
  buildConcurrencyProbeRequest,
  byteBudgetText,
  formatExecutionLocation,
  formatMaxStableConcurrency,
  formatPeakRate,
  stageCopy,
  throughputSummary,
  validateThroughputParams,
} from "../src/lib/concurrency-probe.ts";

test("buildConcurrencyProbeRequest 默认输入输出 0 负载、both 分段且省略 location 与 gate_id", () => {
  const req = buildConcurrencyProbeRequest({});
  assert.equal(req.payload_bytes, 0);
  assert.equal(req.stage, "both");
  assert.equal("location" in req, false);
  assert.equal("gate_id" in req, false);
  assert.equal(req.throughput_conns, DEFAULT_THROUGHPUT_CONNS);
  assert.equal(req.throughput_bytes, DEFAULT_THROUGHPUT_MIB * MIB_BYTES);
  assert.equal(req.byte_budget, THROUGHPUT_BYTE_BUDGET);
  assert.equal(req.mode, "step");
  assert.equal(req.rounds, 1);
  assert.equal(req.stop_on_degrade, true);
});

test("buildConcurrencyProbeRequest 按 stage 与 location 精确筛选字段", () => {
  const concOnly = buildConcurrencyProbeRequest({
    stage: "concurrency",
    mode: "step",
    levels: [1, 4, 8],
    rounds: 2,
    location: "center",
    gateId: 7,
  });
  assert.equal(concOnly.payload_bytes, 0);
  assert.equal(concOnly.stage, "concurrency");
  assert.deepEqual(concOnly.levels, [1, 4, 8]);
  assert.equal(concOnly.rounds, 2);
  assert.equal("throughput_bytes" in concOnly, false);
  assert.equal("throughput_conns" in concOnly, false);
  assert.equal("byte_budget" in concOnly, false);
  assert.equal(concOnly.location, "center");
  assert.equal("gate_id" in concOnly, false);

  const gateReq = buildConcurrencyProbeRequest({
    stage: "both",
    mode: "fixed",
    concurrency: 4,
    rounds: 2,
    location: "gate",
    gateId: 7,
  });
  assert.equal(gateReq.location, "gate");
  assert.equal(gateReq.gate_id, 7);
  assert.equal(gateReq.concurrency, 4);
  assert.equal("levels" in gateReq, false);

  const tpOnly = buildConcurrencyProbeRequest({
    stage: "throughput",
    mode: "step",
    levels: [1, 4],
    concurrency: 4,
    rounds: 2,
    location: "auto",
    gateId: 9,
    throughputConns: 2,
    throughputMiB: 5,
  });
  assert.equal(tpOnly.payload_bytes, 0);
  assert.equal(tpOnly.stage, "throughput");
  assert.equal("levels" in tpOnly, false);
  assert.equal("concurrency" in tpOnly, false);
  assert.equal("rounds" in tpOnly, false);
  assert.equal("mode" in tpOnly, false);
  assert.equal("location" in tpOnly, false);
  assert.equal("gate_id" in tpOnly, false);
  assert.equal(tpOnly.throughput_conns, 2);
  assert.equal(tpOnly.throughput_bytes, 5 * MIB_BYTES);
  assert.equal(tpOnly.byte_budget, THROUGHPUT_BYTE_BUDGET);
});

test("负向校验：payload_bytes 永不为 65536/262144，4×10 MiB 判为超预算", () => {
  for (const bogus of [65536, 262144, -1, 1024]) {
    const req = buildConcurrencyProbeRequest({
      stage: "both",
      payload_bytes: bogus,
    });
    assert.equal(req.payload_bytes, 0);
    assert.notEqual(req.payload_bytes, 65536);
    assert.notEqual(req.payload_bytes, 262144);
  }

  const over = validateThroughputParams(4, 10);
  assert.equal(over.ok, false);
  assert.equal(over.estimatedMiB, 40);
  assert.match(over.budgetError, /20 MiB/);

  const exact = validateThroughputParams(2, 10);
  assert.equal(exact.ok, true);
  assert.equal(exact.estimatedMiB, 20);
  assert.equal(exact.budgetError, "");

  const badConns = validateThroughputParams(0, 5);
  assert.equal(badConns.ok, false);
  assert.ok(badConns.connsError);

  const badSize = validateThroughputParams(2, 11);
  assert.equal(badSize.ok, false);
  assert.ok(badSize.sizeError);
});

test("center_bottleneck 为真时最大稳定并发与峰值速率都显示未知", () => {
  const res = {
    center_bottleneck: true,
    bottleneck_reason: "受中心带宽限制",
    max_stable_concurrency: null,
    peak_aggregate_bps: null,
  };
  assert.deepEqual(formatMaxStableConcurrency(res.max_stable_concurrency, res.center_bottleneck), { value: "未知" });
  assert.equal(formatPeakRate(res), "未知");

  // 即使后端异常返回非空值，center_bottleneck 为真时仍兜底显示未知
  assert.deepEqual(formatMaxStableConcurrency(16, true), { value: "未知" });
  assert.equal(formatPeakRate({ center_bottleneck: true, peak_aggregate_bps: 1024 * 1024 }), "未知");

  assert.equal(formatPeakRate({ center_bottleneck: false, peak_aggregate_bps: 2.5 * 1024 * 1024 }), "2.5 MiB/s");
  assert.equal(formatPeakRate({ center_bottleneck: false, peak_aggregate_bps: 0 }), "未知");
});

test("throughputSummary 正确映射状态、CDN、速率、截断提示与未知值", () => {
  assert.equal(throughputSummary(null), null);
  assert.equal(throughputSummary(undefined), null);

  const ovh = throughputSummary({
    status: "ok",
    cdn: "ovh",
    connections: 2,
    total_bytes: 10 * MIB_BYTES,
    duration_ms: 2500,
    aggregate_bps: null,
    per_conn_bps: 2 * MIB_BYTES,
    truncated: true,
    why: "已达硬预算",
  });
  assert.equal(ovh.statusLabel, "部分完成");
  assert.equal(ovh.statusTone, "warn");
  assert.equal(ovh.cdnLabel, "OVH");
  assert.equal(ovh.aggregateRate, "未知");
  assert.equal(ovh.perConnRate, "2.0 MiB/s");
  assert.equal(ovh.connectionsText, "2 条");
  assert.equal(ovh.totalBytesText, "10 MiB");
  assert.equal(ovh.durationText, "2.50 s");
  assert.equal(ovh.truncated, true);
  assert.equal(ovh.truncatedText, "已达字节预算，提前截断");
  assert.equal(ovh.why, "已达硬预算");

  const complete = throughputSummary({
    status: "ok",
    cdn: "cloudflare",
    connections: 2,
    total_bytes: 10 * MIB_BYTES,
    duration_ms: 1800,
    aggregate_bps: 5 * MIB_BYTES,
    per_conn_bps: 2.5 * MIB_BYTES,
    truncated: false,
  });
  assert.equal(complete.statusLabel, "完成");
  assert.equal(complete.statusTone, "ok");
  assert.equal(complete.truncated, false);
  assert.equal(complete.truncatedText, undefined);

  const weird = throughputSummary({
    status: "weird",
    cdn: "",
    connections: 0,
    total_bytes: 0,
    duration_ms: 120,
    aggregate_bps: null,
    per_conn_bps: null,
  });
  assert.equal(weird.statusLabel, "未知");
  assert.equal(weird.statusTone, "neutral");
  assert.equal(weird.cdnLabel, "未知");
  assert.equal(weird.connectionsText, "未知");
  assert.equal(weird.truncated, false);
  assert.equal(weird.truncatedText, undefined);

  const skipped = throughputSummary({
    status: "skipped",
    cdn: "cloudflare",
    connections: 2,
    total_bytes: 0,
    duration_ms: 0,
  });
  assert.equal(skipped.statusLabel, "已跳过");
  assert.equal(skipped.statusTone, "warn");
  assert.equal(skipped.cdnLabel, "Cloudflare");

  const failed = throughputSummary({
    status: "failed",
    connections: 1,
    total_bytes: 0,
    duration_ms: 500,
  });
  assert.equal(failed.statusLabel, "失败");
  assert.equal(failed.statusTone, "bad");
});

test("byteBudgetText 与 formatExecutionLocation 格式化预算与自动入口 Gate", () => {
  assert.equal(byteBudgetText(0, 0), "未知");
  assert.equal(byteBudgetText(1024, undefined), "未知");
  assert.equal(byteBudgetText(1024, null), "未知");
  assert.equal(byteBudgetText(12.3 * MIB_BYTES, 20 * MIB_BYTES), "已用 12.3 MiB / 预算 20 MiB");
  assert.equal(byteBudgetText(undefined, 20 * MIB_BYTES), "已用 未知 / 预算 20 MiB");

  assert.equal(
    formatExecutionLocation(
      { location: "gate", execution_gate_id: 12 },
      { gates: [{ id: 12, name: "HK-Edge-01" }] },
    ),
    "HK-Edge-01",
  );
  assert.equal(
    formatExecutionLocation({ location: "gate", execution_gate_id: 99 }, { gates: [{ id: 12, name: "HK-Edge-01" }] }),
    "VPS #99",
  );
  assert.equal(formatExecutionLocation({ location: "center" }), "控制中心");
  assert.equal(formatExecutionLocation({ location: "" }), "执行位置未知");
  assert.equal(formatExecutionLocation(null), null);
});

test("stageCopy 按测试阶段返回对应按钮与空态文案", () => {
  assert.deepEqual(stageCopy("both"), {
    start: "开始压测",
    busy: "正在压测…",
    empty: "尚未执行压测",
  });
  assert.deepEqual(stageCopy("concurrency"), {
    start: "开始并发压测",
    busy: "正在并发压测…",
    empty: "尚未执行并发压测",
  });
  assert.deepEqual(stageCopy("throughput"), {
    start: "开始吞吐测试",
    busy: "正在测吞吐…",
    empty: "尚未执行吞吐测试",
  });
});

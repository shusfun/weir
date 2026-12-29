import { test } from "node:test";
import assert from "node:assert/strict";
import {
  TCP_BUFFER_WARN_BYTES,
  advisorRoleMeta,
  buildGateTrafficPayload,
  computeTrafficBreakdown,
  evalNonProxyProcs,
  evalQdisc,
  evalTcpBuffer,
  evalTcpMssClamped,
  findAdvisorForGate,
  formatEstimatedDaysLeft,
  formatEstimatedDaysShort,
  formatGateEligibility,
  formatPeakCompareRow,
  formatPurityRisk,
  formatRouteLabel,
  formatRttMs,
  hasTrafficInsight,
  isNetworkFullyOptimized,
  quotaRiskMeta,
  resolveGateDetailTab,
} from "../src/lib/gate-insights.ts";

test("evalQdisc 区分缺失、fq/cake、fq_codel+BBR 与 pfifo_fast", () => {
  assert.equal(evalQdisc(undefined, "bbr").status, "unknown");
  assert.equal(evalQdisc("", "bbr").label, "未知");
  assert.equal(evalQdisc("fq", "bbr").status, "ok");
  assert.equal(evalQdisc("cake", "cubic").status, "ok");
  assert.equal(evalQdisc("fq_codel", "cubic").status, "ok");
  const codelBbr = evalQdisc("fq_codel", "bbr");
  assert.equal(codelBbr.status, "warn");
  assert.match(codelBbr.detail ?? "", /fq_codel 未换成 fq/);
  assert.equal(evalQdisc("pfifo_fast", "bbr").status, "warn");
});

test("evalTcpBuffer 严格处理全缺、单缺与 16 MiB 阈值", () => {
  assert.equal(evalTcpBuffer(null, undefined).status, "unknown");
  assert.equal(evalTcpBuffer(null, undefined).label, "未知");
  assert.equal(evalTcpBuffer(TCP_BUFFER_WARN_BYTES - 1, TCP_BUFFER_WARN_BYTES).status, "warn");
  assert.equal(evalTcpBuffer(TCP_BUFFER_WARN_BYTES, 8 * 1024 * 1024).status, "warn");
  assert.equal(evalTcpBuffer(TCP_BUFFER_WARN_BYTES, TCP_BUFFER_WARN_BYTES).status, "ok");
  const partial = evalTcpBuffer(TCP_BUFFER_WARN_BYTES, null);
  assert.equal(partial.status, "unknown");
  assert.equal(partial.label, "部分未知");
  assert.match(partial.detail ?? "", /未知/);
});

test("evalTcpMssClamped 严格区分缺失、false 与 true", () => {
  assert.equal(evalTcpMssClamped(undefined).status, "unknown");
  assert.equal(evalTcpMssClamped(null).label, "未知");
  assert.equal(evalTcpMssClamped(true).status, "ok");
  const unclamped = evalTcpMssClamped(false);
  assert.equal(unclamped.status, "warn");
  assert.match(unclamped.detail ?? "", /未钳制 MSS/);
});

test("evalNonProxyProcs 处理缺失、空数组、正常与 >=30% 告警", () => {
  assert.equal(evalNonProxyProcs(undefined).status, "unknown");
  assert.equal(evalNonProxyProcs(null).label, "未知");
  assert.equal(evalNonProxyProcs([]).status, "ok");
  assert.equal(
    evalNonProxyProcs([{ name: "dockerd", cpu_pct: 12.4, mem_mb: 128 }]).status,
    "ok",
  );
  const high = evalNonProxyProcs([
    { name: "ffmpeg", cpu_pct: 30, mem_mb: 512 },
    { name: "caddy", cpu_pct: 5.2, mem_mb: 64 },
    { name: "node", cpu_pct: 1.1, mem_mb: 90 },
    { name: "extra", cpu_pct: 0.5, mem_mb: 10 },
  ]);
  assert.equal(high.status, "warn");
  assert.match(high.detail ?? "", /ffmpeg/);
  assert.doesNotMatch(high.detail ?? "", /extra/);
});

test("quotaRiskMeta 缺失或未知值返回 unknown 而不是正常", () => {
  assert.equal(quotaRiskMeta(undefined).risk, "unknown");
  assert.equal(quotaRiskMeta(undefined).label, "未知");
  assert.equal(quotaRiskMeta(null).tone, "unknown");
  assert.equal(quotaRiskMeta("unknown").risk, "unknown");
  assert.equal(quotaRiskMeta("unexpected").risk, "unknown");
  assert.equal(quotaRiskMeta("none").tone, "ok");
  assert.equal(quotaRiskMeta("warn").tone, "warn");
  assert.equal(quotaRiskMeta("critical").tone, "bad");
});

test("advisorRoleMeta 覆盖全部已知角色且未知角色返回 null", () => {
  assert.equal(advisorRoleMeta("ai_fixed_exit")?.label, "AI 固定落地");
  assert.equal(advisorRoleMeta("primary_entry")?.label, "主力入口");
  assert.equal(advisorRoleMeta("high_bandwidth")?.label, "大带宽");
  assert.equal(advisorRoleMeta("center_only")?.label, "仅中心");
  assert.equal(advisorRoleMeta("quota_protected")?.label, "保配额");
  assert.equal(advisorRoleMeta("idle_cleanup")?.label, "闲置待清理");
  assert.equal(advisorRoleMeta("unknown_role"), null);
  assert.equal(advisorRoleMeta(undefined), null);
});

test("computeTrafficBreakdown 全缺返回 null，部分缺保留未知，真 0 区分于缺失", () => {
  assert.equal(computeTrafficBreakdown(undefined), null);
  assert.equal(computeTrafficBreakdown({}), null);
  assert.equal(
    computeTrafficBreakdown({
      direct_proxy_bytes: null,
      relay_landing_bytes: undefined,
      non_proxy_bytes: Number.NaN,
    }),
    null,
  );

  const zero = computeTrafficBreakdown({
    direct_proxy_bytes: 0,
    relay_landing_bytes: 0,
    non_proxy_bytes: 0,
  });
  assert.ok(zero);
  assert.equal(zero.allZero, true);
  assert.equal(zero.totalBytes, 0);
  assert.equal(zero.partialMissing, false);

  const partial = computeTrafficBreakdown({
    direct_proxy_bytes: 300,
    relay_landing_bytes: 100,
    non_proxy_bytes: null,
  });
  assert.ok(partial);
  assert.equal(partial.partialMissing, true);
  assert.equal(partial.segments[0].pct, 75);
  assert.equal(partial.segments[1].pct, 25);
  assert.equal(partial.segments[2].bytes, null);
  assert.equal(partial.segments[2].pct, null);
});

test("hasTrafficInsight 全缺返回 false，任一有效字段返回 true", () => {
  assert.equal(hasTrafficInsight({}), false);
  assert.equal(hasTrafficInsight({ forecast: { quota_risk: "unknown", estimated_days_left: null } }), false);
  assert.equal(hasTrafficInsight({ physical_iface: "ens17" }), true);
  assert.equal(hasTrafficInsight({ forecast: { quota_risk: "none" } }), true);
  assert.equal(hasTrafficInsight({ breakdown: { direct_proxy_bytes: 0 } }), true);
});

test("formatEstimatedDaysLeft 与路由/RTT/纯净度格式化边界", () => {
  assert.equal(formatEstimatedDaysLeft(null), "未知");
  assert.equal(formatEstimatedDaysLeft(-1), "未知");
  assert.equal(formatEstimatedDaysLeft(0), "预计今日耗尽");
  assert.equal(formatEstimatedDaysLeft(12.8), "预计 12 天后耗尽");
  assert.equal(formatRouteLabel(undefined), "未知");
  assert.equal(formatRouteLabel("  "), "未知");
  assert.equal(formatRouteLabel("CN2 GIA"), "CN2 GIA");
  assert.equal(formatRttMs(null), "未知");
  assert.equal(formatRttMs(42.4), "42 ms");
  assert.equal(formatPurityRisk(null).label, "未知");
  assert.equal(formatPurityRisk("low").tone, "ok");
  assert.equal(formatPurityRisk("high").tone, "bad");
});

test("formatPeakCompareRow 样本 0 显示样本不足而不是 0，drop_pct>=30 告警", () => {
  const noPeak = formatPeakCompareRow({
    node_id: 1,
    name: "HK-1",
    daytime_p90_bps: 1024 * 1024,
    peak_p90_bps: 0,
    daytime_max_bps: 2 * 1024 * 1024,
    peak_max_bps: 0,
    drop_pct: 100,
    samples_day: 12,
    samples_peak: 0,
  });
  assert.equal(noPeak.samplesPeakInsufficient, true);
  assert.equal(noPeak.samplesDayText, "12");
  assert.equal(noPeak.samplesPeakText, "0");
  assert.equal(noPeak.peakP90Text, "样本不足");
  assert.equal(noPeak.dropPctText, "未知");
  assert.equal(noPeak.dropWarn, false);

  const degraded = formatPeakCompareRow({
    node_id: 2,
    name: "JP-1",
    daytime_p90_bps: 10 * 1024 * 1024,
    peak_p90_bps: 6 * 1024 * 1024,
    daytime_max_bps: 12 * 1024 * 1024,
    peak_max_bps: 8 * 1024 * 1024,
    drop_pct: 40,
    samples_day: 30,
    samples_peak: 28,
  });
  assert.equal(degraded.dropWarn, true);
  assert.equal(degraded.dropPctText, "40.0%");
  assert.match(degraded.daytimeP90Text, /MiB\/s/);
});

test("findAdvisorForGate 匹配资产并按严重程度排序建议", () => {
  const res = findAdvisorForGate(
    {
      assets: [
        { kind: "gate", id: 2, role: "primary_entry" },
        { kind: "node", id: 1, role: "ai_fixed_exit" },
      ],
      advice: [
        { severity: "info", target_kind: "gate", target_id: 2, title: "info-item" },
        { severity: "critical", target_kind: "gate", target_id: 2, title: "crit-item" },
        { severity: "warn", target_kind: "gate", target_id: 2, title: "warn-item" },
        { severity: "critical", target_kind: "gate", target_id: 99, title: "other-gate" },
      ],
    },
    2,
  );
  assert.equal(res.asset?.role, "primary_entry");
  assert.deepEqual(
    res.advices.map((a) => a.title),
    ["crit-item", "warn-item", "info-item"],
  );
});

test("isNetworkFullyOptimized 仅在全部 live 且队列/缓冲/MSS 均正常时降级", () => {
  const healthy = {
    actual_qdisc: "fq",
    congestion: "bbr",
    tcp_rmem_max: 32 * 1024 * 1024,
    tcp_wmem_max: 32 * 1024 * 1024,
    tcpmss_clamped: true,
  };
  const allLive = {
    ok: true,
    applied: [
      { key: "net.core.default_qdisc", before: "fq_codel", after: "fq", live: true },
      { key: "iptables.tcpmss_clamp", before: "off", after: "on", live: true },
    ],
    rolled_back: [],
  };
  assert.equal(isNetworkFullyOptimized(allLive, healthy), true);
  assert.equal(isNetworkFullyOptimized(null, healthy), false);
  assert.equal(isNetworkFullyOptimized({ ok: true, applied: [] }, healthy), false);
  assert.equal(
    isNetworkFullyOptimized(
      { ok: true, applied: [{ key: "net.core.default_qdisc", before: "fq_codel", after: "fq", live: false }] },
      healthy,
    ),
    false,
  );
  assert.equal(
    isNetworkFullyOptimized({ ...allLive, rolled_back: ["net.ipv4.tcp_rmem_max"] }, healthy),
    false,
  );
  assert.equal(isNetworkFullyOptimized(allLive, { ...healthy, actual_qdisc: "fq_codel" }), false);
  assert.equal(isNetworkFullyOptimized(allLive, { ...healthy, tcp_rmem_max: 6 * 1024 * 1024 }), false);
  assert.equal(isNetworkFullyOptimized(allLive, { ...healthy, tcpmss_clamped: false }), false);
  assert.equal(isNetworkFullyOptimized(allLive, null), false);
});

test("resolveGateDetailTab 将旧 peak 参数映射到 traffic 并展开晚高峰折叠区", () => {
  assert.deepEqual(resolveGateDetailTab("peak", { scout: false, isAdmin: true }), {
    tab: "traffic",
    expandPeak: true,
  });
  assert.deepEqual(resolveGateDetailTab("peak", { scout: true, isAdmin: true }), {
    tab: "overview",
    expandPeak: false,
  });
  assert.deepEqual(resolveGateDetailTab("peak", { scout: false, isAdmin: false }), {
    tab: "overview",
    expandPeak: false,
  });
  assert.deepEqual(resolveGateDetailTab("nodes", { scout: true, isAdmin: true }), {
    tab: "overview",
    expandPeak: false,
  });
  assert.deepEqual(resolveGateDetailTab("health", { scout: false, isAdmin: true }), {
    tab: "health",
    expandPeak: false,
  });
  assert.deepEqual(resolveGateDetailTab("", { scout: false, isAdmin: true }), {
    tab: "overview",
    expandPeak: false,
  });
});

test("buildGateTrafficPayload 提交体始终包含 overage_billing 布尔值并按需携带 calibration", () => {
  const withoutCal = buildGateTrafficPayload({
    quotaGiB: "100",
    mode: "outbound",
    resetDay: "15",
    overageBilling: true,
    revision: "rev-1",
    meterRevision: "meter-1",
    calibrationGiB: "   ",
  });
  assert.deepEqual(withoutCal, {
    quota: 100 * 1073741824,
    mode: "outbound",
    reset_day: 15,
    overage_billing: true,
    revision: "rev-1",
    meter_revision: "meter-1",
  });
  assert.equal("calibration" in withoutCal, false);

  const withCal = buildGateTrafficPayload({
    quotaGiB: "50",
    mode: "sum",
    resetDay: "1",
    overageBilling: false,
    revision: "rev-2",
    meterRevision: "meter-2",
    calibrationGiB: "12.5",
  });
  assert.equal(withCal.overage_billing, false);
  assert.equal(withCal.calibration, Math.round(12.5 * 1073741824));
});

test("formatGateEligibility 仅在 reasons 非空时显示已移出，warnings 仅作为提醒且不泄露 VPS 名", () => {
  const empty = formatGateEligibility({ reasons: [], warnings: ["  ", ""] });
  assert.equal(empty.removed, false);
  assert.equal(empty.tone, "none");
  assert.equal(empty.label, "");

  const warnOnly = formatGateEligibility({
    reasons: [],
    warnings: ["晚高峰偏慢", "晚高峰偏慢", "到 AI 落地延迟偏高"],
  });
  assert.equal(warnOnly.removed, false);
  assert.equal(warnOnly.tone, "warn");
  assert.equal(warnOnly.label, "排在后面：晚高峰偏慢、到 AI 落地延迟偏高");
  assert.doesNotMatch(warnOnly.label, /已移出|已排除/);

  const hard = formatGateEligibility({
    reasons: ["已停用", "超额按量计费已达额度"],
    warnings: ["晚高峰偏慢"],
  });
  assert.equal(hard.removed, true);
  assert.equal(hard.tone, "bad");
  assert.equal(hard.label, "已移出：已停用、超额按量计费已达额度");
  assert.deepEqual(hard.warnings, ["晚高峰偏慢"]);

  const redacted = formatGateEligibility(
    { warnings: ["VPS-HK-Secret 晚高峰偏慢"] },
    { redactGateName: "VPS-HK-Secret" },
  );
  assert.equal(redacted.removed, false);
  assert.doesNotMatch(redacted.label, /VPS-HK-Secret/);
  assert.match(redacted.label, /排在后面：该线路 晚高峰偏慢/);
});

test("formatEstimatedDaysShort 与 computeTrafficBreakdown 短标签边界", () => {
  assert.equal(formatEstimatedDaysShort(null), null);
  assert.equal(formatEstimatedDaysShort(-1), null);
  assert.equal(formatEstimatedDaysShort(0), "今日");
  assert.equal(formatEstimatedDaysShort(4.8), "4 天");
  const bd = computeTrafficBreakdown({ direct_proxy_bytes: 100, relay_landing_bytes: 50, non_proxy_bytes: 50 });
  assert.ok(bd);
  assert.deepEqual(
    bd.segments.map((s) => s.shortLabel),
    ["直连代理", "中转落地", "非代理"],
  );
  assert.equal(bd.segments[1].label, "承接中转落地");
});

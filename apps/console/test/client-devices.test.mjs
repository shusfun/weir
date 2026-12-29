import { test } from "node:test";
import assert from "node:assert/strict";
import {
  diagnoseStatusMeta,
  digestPreview,
  formatPairCountdown,
  groupQualityByOperator,
  operatorLabel,
  parseQualityHours,
  pushStateLabel,
  qualityCells,
  summarizeDevices,
  timeOrUnknown,
} from "../src/features/client-devices/view-model.ts";
import { objectHref, objectLabels, objectTypes, parseTarget } from "../src/lib/objects-core.ts";

test("推送状态：全 null 显示「未知」，behind=false 显示「已同步」，behind=true 显示「落后」", () => {
  assert.deepEqual(
    pushStateLabel({
      last_push_at: null,
      last_pull_at: null,
      pulled_digest: null,
      center_digest: null,
      behind: null,
    }),
    { label: "未知", tone: "neutral" },
  );
  assert.deepEqual(pushStateLabel(null), { label: "未知", tone: "neutral" });
  assert.deepEqual(
    pushStateLabel({
      last_push_at: "2026-12-28T10:00:00Z",
      last_pull_at: "2026-12-28T10:00:05Z",
      pulled_digest: "abcdef1234567890",
      center_digest: "abcdef1234567890",
      behind: false,
    }),
    { label: "已同步", tone: "ok" },
  );
  assert.deepEqual(
    pushStateLabel({
      last_push_at: "2026-12-28T10:00:00Z",
      last_pull_at: "2026-12-28T09:00:00Z",
      pulled_digest: "111111111111",
      center_digest: "222222222222",
      behind: true,
    }),
    { label: "落后", tone: "warn" },
  );
});

test("时间、摘要与运营商缺失时均显示「未知」", () => {
  const now = Date.parse("2026-12-28T12:00:00Z");
  assert.equal(timeOrUnknown(null, now), "未知");
  assert.equal(timeOrUnknown("", now), "未知");
  assert.equal(timeOrUnknown("0001-01-01T00:00:00Z", now), "未知");
  assert.equal(timeOrUnknown("not-a-date", now), "未知");
  assert.equal(timeOrUnknown("2026-12-28T11:55:00Z", now), "5 分钟前");
  assert.equal(digestPreview(null), "未知");
  assert.equal(digestPreview("abcdef0123456789ff"), "abcdef012345");
  assert.equal(operatorLabel(null), "未知");
  assert.equal(operatorLabel({ asn: 0, org: "" }), "未知");
  assert.equal(operatorLabel({ asn: 4134, org: "CHINANET" }), "AS4134 CHINANET");
  assert.equal(operatorLabel({ asn: 4837, org: "" }), "AS4837");
});

test("质量行：样本不足不出现 0 或数字，成功率 0.955 输出 95.5%", () => {
  const insufficient = qualityCells({
    insufficient: true,
    success_rate: 0,
    p50_ms: 0,
    p90_ms: 0,
  });
  assert.deepEqual(insufficient, {
    successRate: "样本不足",
    p50: "样本不足",
    p90: "样本不足",
    insufficient: true,
  });
  assert.equal(Object.values(insufficient).join(" ").includes("0"), false);

  const missing = qualityCells({
    insufficient: false,
    success_rate: null,
    p50_ms: null,
    p90_ms: null,
  });
  assert.deepEqual(missing, {
    successRate: "未知",
    p50: "未知",
    p90: "未知",
    insufficient: false,
  });

  const normal = qualityCells({
    insufficient: false,
    success_rate: 0.955,
    p50_ms: 180,
    p90_ms: 3200,
    p90_over: true,
  });
  assert.deepEqual(normal, {
    successRate: "95.5%",
    p50: "180 ms",
    p90: ">3200 ms",
    insufficient: false,
  });
});

test("按运营商分组：已知 ASN 升序，未知运营商组始终排最后", () => {
  const rows = [
    { asn: null, org: null, line: "JP-01", devices: 1, attempts: 30, successes: 28, drops: 0, success_rate: 0.933, p50_ms: 120, p90_ms: 200, insufficient: false },
    { asn: 9808, org: "CMNET", line: "HK-02", devices: 2, attempts: 40, successes: 39, drops: 1, success_rate: 0.975, p50_ms: 90, p90_ms: 150, insufficient: false },
    { asn: 4134, org: "CHINANET", line: "US-01", devices: 1, attempts: 50, successes: 45, drops: 2, success_rate: 0.9, p50_ms: 200, p90_ms: 400, insufficient: false },
    { asn: 4134, org: "CHINANET", line: "HK-01", devices: 3, attempts: 100, successes: 95, drops: 0, success_rate: 0.95, p50_ms: 80, p90_ms: 160, insufficient: false },
    { asn: 0, org: "", line: "SG-01", devices: 1, attempts: 5, successes: 4, drops: 0, success_rate: null, p50_ms: null, p90_ms: null, insufficient: true },
  ];
  const groups = groupQualityByOperator(rows);
  assert.deepEqual(
    groups.map((g) => g.heading),
    ["AS4134 · CHINANET", "AS9808 · CMNET", "运营商未知"],
  );
  assert.deepEqual(
    groups[0].rows.map((r) => r.line),
    ["HK-01", "US-01"],
  );
  assert.deepEqual(
    groups[2].rows.map((r) => r.line),
    ["JP-01", "SG-01"],
  );
});

test("对象映射与辅助函数覆盖 client_device、诊断状态、倒计时与时间范围", () => {
  assert.ok(objectTypes.includes("client_device"));
  assert.equal(objectLabels.client_device, "客户端设备");
  assert.equal(objectHref({ type: "client_device", id: 12 }, { admin: true }), "/my/devices?device=12");
  assert.equal(objectHref({ type: "client_device", id: 12 }, { admin: false }), "/my/devices?device=12");
  assert.deepEqual(parseTarget("client_device:12"), { type: "client_device", id: 12 });

  assert.equal(parseQualityHours("1"), 1);
  assert.equal(parseQualityHours("168"), 168);
  assert.equal(parseQualityHours("999"), 24);
  assert.equal(parseQualityHours(null), 24);

  assert.deepEqual(diagnoseStatusMeta("pending"), { label: "等待设备响应", tone: "warn" });
  assert.deepEqual(diagnoseStatusMeta("done"), { label: "已完成", tone: "ok" });
  assert.deepEqual(diagnoseStatusMeta("expired"), { label: "已过期", tone: "neutral" });

  const now = Date.parse("2026-12-28T12:00:00Z");
  assert.deepEqual(formatPairCountdown("2026-12-28T12:09:30Z", now), { label: "剩余 09:30", expired: false });
  assert.deepEqual(formatPairCountdown("2026-12-28T11:59:59Z", now), { label: "已过期", expired: true });

  assert.deepEqual(
    summarizeDevices([
      { id: 1, name: "A", platform: "macos", format: "mihomo", link_id: 1, link_name: "L", created_at: "", revoked_at: null, online: true, last_seen_at: null, operator: null, push: null },
      { id: 2, name: "B", platform: "ios", format: null, link_id: 1, link_name: "L", created_at: "", revoked_at: "2026-12-28T00:00:00Z", online: true, last_seen_at: null, operator: null, push: null },
      { id: 3, name: "C", platform: "linux", format: "singbox", link_id: 1, link_name: "L", created_at: "", revoked_at: null, online: false, last_seen_at: null, operator: null, push: null },
    ]),
    { total: 3, online: 1 },
  );
});

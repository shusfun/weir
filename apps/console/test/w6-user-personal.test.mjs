import { test } from "node:test";
import assert from "node:assert/strict";
import { nextRenewalExpiry, objectStatus, sumUsageForCatalogItem, userStatusGroup } from "../src/lib/core.ts";

test("objectStatus 识别 idle 状态并映射为 idle 灯色", () => {
  const [label, tone, reason] = objectStatus({
    status: "idle",
    label: "待分配额度",
    reason: "账户尚未分配流量额度",
    next: ["edit"],
  });
  assert.equal(label, "待分配额度");
  assert.equal(tone, "idle");
  assert.equal(reason, "账户尚未分配流量额度");
});

test("objectStatus 缺失状态返回未知，失败返回 bad", () => {
  assert.equal(objectStatus(undefined)[0], "未知");
  assert.equal(objectStatus(undefined)[1], "unknown");
  assert.equal(objectStatus({ status: "failed", label: "已到期", reason: "已到期", next: [] })[1], "bad");
});

test("userStatusGroup 将 idle 与 disabled 独立分组，不计入 care（需要处理）", () => {
  assert.equal(userStatusGroup({ enabled: true, object_state: { status: "ok", reason: "", next: [] } }), "ok");
  assert.equal(userStatusGroup({ enabled: true, object_state: { status: "idle", label: "待分配额度", reason: "", next: [] } }), "idle");
  assert.equal(userStatusGroup({ enabled: false, object_state: { status: "disabled", label: "已停用", reason: "", next: [] } }), "disabled");
  assert.equal(userStatusGroup({ enabled: false, object_state: { status: "revoked", reason: "", next: [] } }), "disabled");
  assert.equal(userStatusGroup({ enabled: true, object_state: { status: "failed", label: "已到期", reason: "", next: [] } }), "care");
  assert.equal(userStatusGroup({ enabled: true, object_state: { status: "warning", label: "将到期", reason: "", next: [] } }), "care");
  assert.equal(userStatusGroup({ enabled: true, object_state: undefined }), "unknown");
  assert.equal(userStatusGroup({ enabled: false, object_state: undefined }), "disabled");
});

test("nextRenewalExpiry 未过期从原到期日顺延，已过期从当前时刻顺延", () => {
  const now = Date.parse("2026-12-21T00:00:00.000Z");
  const future = "2026-12-31T00:00:00.000Z";
  assert.equal(nextRenewalExpiry(future, 30, now), "2027-01-30T00:00:00.000Z");
  const past = "2026-12-01T00:00:00.000Z";
  assert.equal(nextRenewalExpiry(past, 30, now), "2027-01-20T00:00:00.000Z");
  assert.equal(nextRenewalExpiry(null, 30, now), "2027-01-20T00:00:00.000Z");
  assert.equal(nextRenewalExpiry("invalid", 30, now), "2027-01-20T00:00:00.000Z");
  assert.equal(nextRenewalExpiry(future, 0, now), null);
  assert.equal(nextRenewalExpiry(future, -5, now), null);
  assert.equal(nextRenewalExpiry(future, 1.5, now), null);
});

test("sumUsageForCatalogItem 按直连节点与链式隔离汇总，缺失与非计量返回 null", () => {
  const items = [
    { node_id: 10, chain_id: 0, bytes: 1024, observed_at: "2026-12-20T10:00:00Z" },
    { node_id: 10, chain_id: 5, bytes: 2048, observed_at: "2026-12-21T10:00:00Z" },
    { node_id: 11, chain_id: 5, bytes: 512, observed_at: "2026-12-21T12:00:00Z" },
    { node_id: 12, chain_id: 0, bytes: Number.NaN, observed_at: "2026-12-21T12:00:00Z" },
  ];
  assert.deepEqual(sumUsageForCatalogItem(items, "node", 10), {
    bytes: 1024,
    observed_at: "2026-12-20T10:00:00Z",
  });
  assert.deepEqual(sumUsageForCatalogItem(items, "chain", 5), {
    bytes: 2560,
    observed_at: "2026-12-21T12:00:00Z",
  });
  assert.equal(sumUsageForCatalogItem(items, "node", 99), null);
  assert.equal(sumUsageForCatalogItem(items, "node", 12), null);
  assert.equal(sumUsageForCatalogItem(items, "source", 10), null);
  assert.equal(sumUsageForCatalogItem(items, "manual", 10), null);
  assert.equal(sumUsageForCatalogItem([], "node", 10), null);
  assert.equal(sumUsageForCatalogItem(undefined, "node", 10), null);
});

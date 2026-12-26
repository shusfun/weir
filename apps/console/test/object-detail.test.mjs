import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildObjectRedirectSearch,
  classifyCatalogReach,
  formatByteRate,
  summarizeUserLiveUsage,
} from "../src/lib/object-detail.ts";

test("formatByteRate 对空/负/非法值返回 null，对 0 和正数按二进制单位格式化", () => {
  assert.equal(formatByteRate(null), null);
  assert.equal(formatByteRate(undefined), null);
  assert.equal(formatByteRate(-1), null);
  assert.equal(formatByteRate(Number.NaN), null);
  assert.equal(formatByteRate(Number.POSITIVE_INFINITY), null);
  assert.equal(formatByteRate(0), "0 B/s");
  assert.equal(formatByteRate(512), "512 B/s");
  assert.equal(formatByteRate(1024), "1.0 KiB/s");
  assert.equal(formatByteRate(1024 * 1024 * 2.5), "2.5 MiB/s");
});

test("summarizeUserLiveUsage 缺失值保持未知，不落为 0", () => {
  const empty = summarizeUserLiveUsage(null);
  assert.equal(empty.state, "unknown");
  assert.equal(empty.conns, null);
  assert.equal(empty.totalRateBps, null);
  assert.equal(empty.summaryText, "连接数未知 · 速率未知");
  assert.deepEqual(empty.rows, []);

  const nullFields = summarizeUserLiveUsage({
    object: { type: "user", id: 1, name: "alice" },
    state: { status: "ok", reason: "正常", next: [] },
    upstream: [],
    downstream: [],
    live: { conns: null, rate_up: null, rate_down: null, as_of: null },
    reach: { control: "unknown", control_at: null, probe: "untested", probe_at: null },
    issues: [],
  });
  assert.equal(nullFields.state, "unknown");
  assert.equal(nullFields.conns, null);
  assert.equal(nullFields.summaryText, "连接数未知 · 速率未知");
});

test("summarizeUserLiveUsage 正确处理 0 连接空闲态与带 route_chain 活跃态", () => {
  const idle = summarizeUserLiveUsage({
    object: { type: "user", id: 1, name: "alice" },
    state: { status: "ok", reason: "正常", next: [] },
    upstream: [],
    downstream: [],
    live: { conns: 0, rate_up: 0, rate_down: 0, as_of: "2026-12-22T00:00:00Z" },
    reach: { control: "unknown", control_at: null, probe: "untested", probe_at: null },
    issues: [],
  });
  assert.equal(idle.state, "idle");
  assert.equal(idle.conns, 0);
  assert.equal(idle.summaryText, "0 条连接 · 0 B/s");

  const active = summarizeUserLiveUsage({
    object: { type: "user", id: 1, name: "kevin" },
    state: { status: "ok", reason: "正常", next: [] },
    upstream: [],
    downstream: [],
    live: { conns: null, rate_up: null, rate_down: null, as_of: "2026-12-22T00:00:00Z" },
    reach: { control: "unknown", control_at: null, probe: "untested", probe_at: null },
    issues: [],
    route_chain: [
      {
        client: "iPhone",
        gate: { type: "gate", id: 1, name: "东京-1" },
        node: { type: "node", id: 2, name: "VLESS" },
        exit: null,
        rate: 2048,
      },
      {
        client: "Mac",
        gate: { type: "gate", id: 1, name: "东京-1" },
        node: { type: "node", id: 3, name: "Hy2" },
        exit: { type: "exit", id: 4, name: "美东" },
        rate: null,
      },
    ],
  });
  assert.equal(active.state, "active");
  assert.equal(active.conns, 2);
  assert.equal(active.totalRateBps, 2048);
  assert.equal(active.summaryText, "2 条连接 · 2.0 KiB/s");
  assert.equal(active.rows[0].rateLabel, "2.0 KiB/s");
  assert.equal(active.rows[1].rateLabel, "速率未知");
});

test("summarizeUserLiveUsage 过滤 0 B/s 槽位：全 0 返回 idle 且不虚构连接数，混杂时仅保留活跃链路", () => {
  const mkRoute = (client, id, rate, conns) => ({
    client,
    gate: { type: "gate", id: 1, name: "audit-vps-1" },
    node: { type: "node", id, name: `node-${id}` },
    exit: null,
    rate,
    ...(conns !== undefined ? { conns } : {}),
  });
  const allZeroSlots = summarizeUserLiveUsage({
    object: { type: "user", id: 3, name: "alice" },
    state: { status: "ok", reason: "正常", next: [] },
    upstream: [],
    downstream: [],
    live: { conns: null, rate_up: 0, rate_down: 0, as_of: "2026-12-22T00:00:00Z" },
    reach: { control: "unknown", control_at: null, probe: "untested", probe_at: null },
    issues: [],
    route_chain: [
      mkRoute("默认", 1, 0),
      mkRoute("默认", 2, 0),
      mkRoute("默认", 3, 0),
      mkRoute("备用", 1, 0),
      mkRoute("备用", 2, 0),
      mkRoute("备用", 3, 0),
    ],
  });
  assert.equal(allZeroSlots.state, "idle");
  assert.equal(allZeroSlots.conns, null);
  assert.equal(allZeroSlots.totalRateBps, 0);
  assert.equal(allZeroSlots.summaryText, "连接数未知 · 0 B/s");
  assert.deepEqual(allZeroSlots.rows, []);

  const zeroWithoutLive = summarizeUserLiveUsage({
    object: { type: "user", id: 3, name: "alice" },
    state: { status: "ok", reason: "正常", next: [] },
    upstream: [],
    downstream: [],
    live: { conns: null, rate_up: null, rate_down: null, as_of: "2026-12-22T00:00:00Z" },
    reach: { control: "unknown", control_at: null, probe: "untested", probe_at: null },
    issues: [],
    route_chain: [mkRoute("默认", 1, 0), mkRoute("默认", 2, 0)],
  });
  assert.equal(zeroWithoutLive.state, "idle");
  assert.equal(zeroWithoutLive.conns, null);
  assert.equal(zeroWithoutLive.totalRateBps, 0);
  assert.deepEqual(zeroWithoutLive.rows, []);

  const mixed = summarizeUserLiveUsage({
    object: { type: "user", id: 3, name: "alice" },
    state: { status: "ok", reason: "正常", next: [] },
    upstream: [],
    downstream: [],
    live: { conns: null, rate_up: 512, rate_down: 512, as_of: "2026-12-22T00:00:00Z" },
    reach: { control: "unknown", control_at: null, probe: "untested", probe_at: null },
    issues: [],
    route_chain: [
      mkRoute("默认", 1, 0),
      mkRoute("默认", 2, 1024),
      mkRoute("备用", 3, 0, 2),
      mkRoute("备用", 4, 0, 0),
    ],
  });
  assert.equal(mixed.state, "active");
  assert.equal(mixed.conns, 2);
  assert.equal(mixed.totalRateBps, 1024);
  assert.equal(mixed.rows.length, 2);
  assert.equal(mixed.rows[0].route.node.id, 2);
  assert.equal(mixed.rows[1].route.node.id, 3);

  const liveConnsWithZeroRows = summarizeUserLiveUsage({
    object: { type: "user", id: 3, name: "alice" },
    state: { status: "ok", reason: "正常", next: [] },
    upstream: [],
    downstream: [],
    live: { conns: 2, rate_up: 0, rate_down: 0, as_of: "2026-12-22T00:00:00Z" },
    reach: { control: "unknown", control_at: null, probe: "untested", probe_at: null },
    issues: [],
    route_chain: [mkRoute("默认", 1, 0), mkRoute("默认", 2, 0)],
  });
  assert.equal(liveConnsWithZeroRows.state, "active");
  assert.equal(liveConnsWithZeroRows.conns, 2);
  assert.deepEqual(liveConnsWithZeroRows.rows, []);

  const zeroConnsWithNullRateRow = summarizeUserLiveUsage({
    object: { type: "user", id: 3, name: "alice" },
    state: { status: "ok", reason: "正常", next: [] },
    upstream: [],
    downstream: [],
    live: { conns: 0, rate_up: 0, rate_down: 0, as_of: "2026-12-22T00:00:00Z" },
    reach: { control: "unknown", control_at: null, probe: "untested", probe_at: null },
    issues: [],
    route_chain: [mkRoute("默认", 1, null)],
  });
  assert.equal(zeroConnsWithNullRateRow.state, "idle");
  assert.equal(zeroConnsWithNullRateRow.conns, 0);
  assert.deepEqual(zeroConnsWithNullRateRow.rows, []);
});

test("buildObjectRedirectSearch 保留 focus 与已有 detail_tab，并安全处理空 id", () => {
  assert.equal(
    buildObjectRedirectSearch("tab=exit&focus=node%3A12", "12", "node"),
    "focus=node%3A12&detail_tab=exit&node=12",
  );
  assert.equal(
    buildObjectRedirectSearch("tab=old&detail_tab=health&focus=gate%3A3", "3", "gate"),
    "detail_tab=health&focus=gate%3A3&gate=3",
  );
  assert.equal(
    buildObjectRedirectSearch("tab=info&focus=source%3A5", "5", "source", "sources"),
    "focus=source%3A5&detail_tab=info&tab=sources&source=5",
  );
  assert.equal(
    buildObjectRedirectSearch("focus=gate%3A9", "   ", "gate"),
    "focus=gate%3A9",
  );
});

test("classifyCatalogReach 不由 ok 状态推断实测可达", () => {
  const okItem = classifyCatalogReach({ kind: "node", state: { status: "ok" } });
  assert.equal(okItem.probeTone, "unknown");
  assert.notEqual(okItem.probeText, "实测可达");

  const blocked = classifyCatalogReach({ kind: "node", state: { status: "offline", blocked_by_gate: true } });
  assert.equal(blocked.controlText, "所属入口离线");

  const failed = classifyCatalogReach({ kind: "node", state: { status: "failed" } });
  assert.equal(failed.probeTone, "bad");
});

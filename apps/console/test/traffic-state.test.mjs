import { test } from "node:test";
import assert from "node:assert/strict";
import {
  isTrafficIdle,
  trafficCaption,
  trafficWidgetTone,
  trafficWidgetValueText,
  userQuotaSummary,
} from "../src/lib/traffic-state.ts";
import { deleteUserToast } from "../src/lib/user-delete.ts";
import {
  filterGates,
  gateIsTrafficTight,
  gateNeedsAttention,
  summarizeGates,
} from "../src/lib/lines-view.ts";

const fmtBytes = (n) => `${n} B`;

test("isTrafficIdle 以 traffic_state==='idle' 为唯一来源，仅在缺省时按 !unlimited && quota<=0 兜底", () => {
  assert.equal(isTrafficIdle("idle", false, 0), true);
  assert.equal(isTrafficIdle("idle", false, 1024), true);
  assert.equal(isTrafficIdle("unlimited", true, 0), false);
  assert.equal(isTrafficIdle("unlimited", false, 0), false);
  assert.equal(isTrafficIdle("ok", false, 0), false);
  assert.equal(isTrafficIdle("warning", false, 0), false);
  assert.equal(isTrafficIdle("critical", false, 0), false);
  assert.equal(isTrafficIdle("unknown", false, 0), false);
  assert.equal(isTrafficIdle("unset", false, 0), false);
  assert.equal(isTrafficIdle(undefined, false, 0), true);
  assert.equal(isTrafficIdle(undefined, false, -1), true);
  assert.equal(isTrafficIdle(undefined, false, 1024), false);
  assert.equal(isTrafficIdle(undefined, true, 0), false);
  assert.equal(isTrafficIdle(undefined, false, null), false);
  assert.equal(isTrafficIdle(undefined, false, Number.NaN), false);
});

test("trafficWidgetTone 和 trafficWidgetValueText 对 idle 输出中性态「待分配额度」而非告警或 0", () => {
  assert.equal(
    trafficWidgetTone({ known: false, trafficState: "idle", unlimited: false, hasQuota: false, ratio: 0 }),
    "unknown",
  );
  assert.equal(
    trafficWidgetTone({ known: true, trafficState: "idle", unlimited: false, hasQuota: false, ratio: 0 }),
    "off",
  );
  assert.equal(
    trafficWidgetTone({ known: true, trafficState: "unset", unlimited: false, hasQuota: false, ratio: 0 }),
    "off",
  );
  assert.equal(
    trafficWidgetTone({ known: true, trafficState: "unknown", unlimited: false, hasQuota: false, ratio: 0 }),
    "unknown",
  );
  assert.equal(
    trafficWidgetTone({ known: true, trafficState: "unlimited", unlimited: true, hasQuota: false, ratio: 0 }),
    "accent",
  );
  assert.equal(
    trafficWidgetTone({ known: true, trafficState: "warning", unlimited: false, hasQuota: true, ratio: 0.85 }),
    "warn",
  );
  assert.equal(
    trafficWidgetTone({ known: true, trafficState: "critical", unlimited: false, hasQuota: true, ratio: 0.96 }),
    "bad",
  );
  assert.equal(
    trafficWidgetTone({ known: true, trafficState: "ok", unlimited: false, hasQuota: true, ratio: 0.2 }),
    "accent",
  );

  assert.equal(
    trafficWidgetValueText({ known: false, pending: true, used: 0, quota: 0, hasQuota: false, formatBytes: fmtBytes }),
    "读取中",
  );
  assert.equal(
    trafficWidgetValueText({ known: false, pending: false, used: 0, quota: 0, hasQuota: false, formatBytes: fmtBytes }),
    "未知",
  );
  assert.equal(
    trafficWidgetValueText({
      known: true,
      pending: false,
      used: 0,
      quota: 0,
      unlimited: false,
      hasQuota: false,
      trafficState: "idle",
      formatBytes: fmtBytes,
    }),
    "待分配额度",
  );
  assert.equal(
    trafficWidgetValueText({
      known: true,
      pending: false,
      used: 120,
      quota: 0,
      unlimited: true,
      hasQuota: false,
      trafficState: "unlimited",
      formatBytes: fmtBytes,
    }),
    "120 B / 不限",
  );
  assert.equal(
    trafficWidgetValueText({
      known: true,
      pending: false,
      used: 50,
      quota: 100,
      unlimited: false,
      hasQuota: true,
      trafficState: "ok",
      formatBytes: fmtBytes,
    }),
    "50 B / 100 B",
  );
  assert.equal(
    trafficWidgetValueText({
      known: true,
      pending: false,
      used: 50,
      quota: 0,
      unlimited: false,
      hasQuota: false,
      trafficState: "unknown",
      formatBytes: fmtBytes,
    }),
    "50 B / 未知",
  );
});

test("trafficCaption 与 userQuotaSummary 对 idle 统一显示「待分配额度」", () => {
  assert.equal(trafficCaption(false, 0, "idle", fmtBytes), "待分配额度");
  assert.equal(trafficCaption(false, 0, undefined, fmtBytes), "待分配额度");
  assert.equal(trafficCaption(true, 0, "unlimited", fmtBytes), "不限额度");
  assert.equal(trafficCaption(false, 0, "unknown", fmtBytes), "额度状态未知");
  assert.equal(trafficCaption(false, 0, "unset", fmtBytes), "未设置额度");
  assert.equal(trafficCaption(false, 100, "warning", fmtBytes), "共 100 B · 已用超 80%");
  assert.equal(trafficCaption(false, 100, "critical", fmtBytes), "共 100 B · 额度已接近或用尽");
  assert.equal(trafficCaption(false, 0, "critical", fmtBytes), "额度已接近或用尽");
  assert.equal(trafficCaption(false, 100, "ok", fmtBytes), "共 100 B");

  assert.equal(userQuotaSummary(0, false, 0, "idle", fmtBytes), "已用 0 B · 待分配额度");
  assert.equal(userQuotaSummary(10, true, 0, "unlimited", fmtBytes), "已用 10 B（不限额度）");
  assert.equal(userQuotaSummary(10, false, 0, "unknown", fmtBytes), "已用 10 B · 额度状态未知");
  assert.equal(userQuotaSummary(10, false, 100, "ok", fmtBytes), "已用 10 B / 100 B");
});

test("lines-view 对 traffic_state==='idle' 不计入流量告警或需要注意", () => {
  const idleGate = {
    id: 9,
    name: "vps-idle",
    status: "active",
    online: true,
    state: "applied",
    object_state: { status: "ok", label: "在线" },
    traffic_state: "idle",
  };
  assert.equal(gateIsTrafficTight(idleGate), false);
  assert.equal(gateNeedsAttention(idleGate), false);
  assert.equal(summarizeGates([idleGate]).traffic, 0);
  assert.deepEqual(filterGates([idleGate], "traffic", ""), []);
});

test("deleteUserToast 区分 204 正常删除与 sync_pending 告警", () => {
  assert.deepEqual(deleteUserToast(null), { title: "用户已删除", tone: "ok" });
  assert.deepEqual(deleteUserToast(undefined), { title: "用户已删除", tone: "ok" });
  assert.deepEqual(deleteUserToast({}), { title: "用户已删除", tone: "ok" });
  assert.deepEqual(deleteUserToast({ ok: true, deleted: true }), { title: "用户已删除", tone: "ok" });
  assert.deepEqual(deleteUserToast({ ok: true, deleted: true, warning: "other" }), { title: "用户已删除", tone: "ok" });
  assert.deepEqual(deleteUserToast({ ok: true, deleted: true, warning: "sync_pending" }), {
    title: "用户已删除，VPS 同步排队中",
    tone: "warn",
  });
});

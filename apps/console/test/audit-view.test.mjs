import { test } from "node:test";
import assert from "node:assert/strict";
import { describeAuditOutcome, describeResult, formatAuditTime, formatHeatStep, originOf, resolveAuditTarget } from "../src/lib/audit-view.ts";

test("结果串翻成中文，登记过的附加信息一并翻译", () => {
  assert.deepEqual(describeResult("ok chains=0"), { label: "成功", extras: ["链式代理 0"] });
  assert.deepEqual(describeResult("denied"), { label: "拒绝", extras: [] });
  assert.deepEqual(describeResult("queued nodes=3 links=2"), { label: "已排队", extras: ["节点 3", "链接 2"] });
});

test("未登记的结果码与附加键不在正文里猜", () => {
  assert.deepEqual(describeResult("weird_code secret=abc"), { label: "其他结果", extras: [] });
  assert.deepEqual(describeResult("all"), { label: "其他结果", extras: [] });
  assert.deepEqual(describeResult(""), { label: "未记录", extras: [] });
  assert.deepEqual(describeResult("ok note"), { label: "成功", extras: [] });
});

test("发起方区分 dsh 确认、dsh 自动、管理员与系统", () => {
  assert.equal(originOf({ action: "ai.node.update", actor: 1, actor_name: "alice" }).kind, "dsh-confirmed");
  assert.equal(originOf({ action: "ai.node.update", actor: 1, actor_name: "alice" }).label, "dsh 起草 · alice确认");
  assert.equal(originOf({ action: "ops.defense.tighten", actor: 0, actor_name: "" }).kind, "dsh-auto");
  assert.deepEqual(originOf({ action: "node.update", actor: 2, actor_name: "" }), { kind: "admin", label: "管理员" });
  assert.deepEqual(originOf({ action: "gate.heartbeat", actor: 0, actor_name: "" }), { kind: "system", label: "系统" });
});

test("审计结果列按动作语义翻成人话，不再光秃成功", () => {
  assert.equal(describeAuditOutcome("user.create", "ok"), "已创建");
  assert.equal(describeAuditOutcome("node.update", "ok chains=1"), "已生效 · 链式代理 1");
  assert.equal(describeAuditOutcome("gate.kernel.restart", "ok"), "已下发重启");
  assert.equal(describeAuditOutcome("node.test", "ok"), "实测通过");
  assert.equal(describeAuditOutcome("auth.login", "denied"), "已拦截");
  assert.equal(describeAuditOutcome("source.refresh", "failed"), "执行失败");
  assert.equal(describeAuditOutcome("gate.apply", "queued nodes=2"), "已排队 · 节点 2");
  assert.equal(describeAuditOutcome("unknown", ""), "未记录");
});

test("审计行内时间当天与跨天口径一致，直方图步长覆盖边界值", () => {
  const now = new Date("2026-12-21T15:00:00");
  assert.match(formatAuditTime("2026-12-21T09:05:07", now), /^09:05:07$/);
  assert.equal(formatAuditTime("2026-12-20T08:15:00", now), "12/20 08:15");
  assert.equal(formatAuditTime("", now), "未知");
  assert.equal(formatHeatStep("2026-12-20T00:00:00Z", "2026-12-21T00:00:00Z", 24), "1 小时");
  assert.equal(formatHeatStep("2026-12-01T00:00:00Z", "2026-12-31T00:00:00Z", 180), "4 小时");
  assert.equal(formatHeatStep("2026-12-20T00:00:00Z", "2026-12-21T00:00:00Z", 0), "未知");
  assert.equal(formatHeatStep("", "2026-12-21T00:00:00Z", 24), "未知");
});

test("resolveAuditTarget 翻译登录裸 ID 与全局公告 key 并给出跳转目标", () => {
  assert.deepEqual(
    resolveAuditTarget({ action: "auth.login", target: "1", target_name: "1", actor: 1, actor_name: "admin@example.com" }),
    { label: "admin@example.com", objectRef: { type: "user", id: 1, name: "admin@example.com" } },
  );
  assert.deepEqual(
    resolveAuditTarget({ action: "auth.login", target: "7", target_name: "7", actor: 0, actor_name: "" }),
    { label: "用户 #7", objectRef: { type: "user", id: 7, name: "用户 #7" } },
  );
  assert.deepEqual(
    resolveAuditTarget({ action: "settings.announcement", target: "global-announcement", target_name: "global-announcement" }),
    { label: "全局公告", href: "/system?tab=site&setting=announcements" },
  );
  assert.deepEqual(
    resolveAuditTarget({ action: "audit.export", target: "rows=125", target_name: "rows=125" }),
    { label: "125 条" },
  );
  assert.deepEqual(
    resolveAuditTarget({ action: "audit.export", target: "rows=5000 truncated", target_name: "rows=5000 truncated" }),
    { label: "5000 条（已截断）" },
  );
  assert.equal(resolveAuditTarget({ action: "auth.login", target: "0", target_name: "0" }), null);
  assert.equal(resolveAuditTarget({ action: "auth.login", target: "", target_name: "" }), null);
  assert.equal(resolveAuditTarget({ action: "node.update", target: "node:12", target_name: "节点 A" }), null);
});

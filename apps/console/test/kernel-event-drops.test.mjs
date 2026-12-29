import { test } from "node:test";
import assert from "node:assert/strict";
import { formatKernelEventDrops } from "../src/lib/gate-insights.ts";

test("formatKernelEventDrops 严格区分 null/undefined 未知 与 0 未中断连接", () => {
  assert.equal(formatKernelEventDrops({ kind: "hot_users_succeeded", disconnects: null }), "断连数未知");
  assert.equal(formatKernelEventDrops({ kind: "hot_users_succeeded", disconnects: undefined }), "断连数未知");
  assert.equal(formatKernelEventDrops({ kind: "hot_users_succeeded" }), "断连数未知");
  assert.equal(formatKernelEventDrops({ kind: "hot_users_succeeded", disconnects: 0 }), "未中断连接");
  assert.equal(formatKernelEventDrops({ kind: "hot_users_succeeded", disconnects: 3 }), "仅断开被撤权用户 3 条");
  assert.equal(formatKernelEventDrops({ kind: "restart", disconnects: null }), "断连数未知");
  assert.equal(formatKernelEventDrops({ kind: "restart", disconnects: 0 }), "断开 0");
  assert.equal(formatKernelEventDrops({ kind: "crash", disconnects: 2 }), "断开 2");
});

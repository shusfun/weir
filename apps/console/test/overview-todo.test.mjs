import { test } from "node:test";
import assert from "node:assert/strict";
import {
  filterOverviewTodos,
  shouldIncludeNodeTodo,
  shouldIncludeUserTodo,
  summarizeOverviewTodos,
} from "../src/lib/overview-todo.ts";

test("summarizeOverviewTodos 全正常时 allClear=true 且标题为「都正常」", () => {
  const res = summarizeOverviewTodos({
    leakCount: 0,
    items: [],
    incompleteQueries: 0,
    emptyInventory: false,
    checkedAtMs: 1700000000000,
  });
  assert.equal(res.allClear, true);
  assert.equal(res.actionable, 0);
  assert.equal(res.headline, "都正常");
  assert.equal(res.detail, "");
});

test("summarizeOverviewTodos 有未完成查询时不冒充都正常", () => {
  const res = summarizeOverviewTodos({
    leakCount: 0,
    items: [{ key: "n:1", category: "node", kindLabel: "节点", label: "未知", reason: "无样本", rank: 2 }],
    incompleteQueries: 1,
    emptyInventory: false,
    checkedAtMs: 1700000000000,
  });
  assert.equal(res.allClear, false);
  assert.equal(res.actionable, 0);
  assert.equal(res.unobserved, 1);
  assert.equal(res.headline, "待办尚未核对完整");
  assert.match(res.detail, /1 项还没有观测结论/);
  assert.match(res.detail, /1 个分类读取失败或仍在读取/);
});

test("summarizeOverviewTodos 正确合计泄漏与 rank<2 业务待办", () => {
  const items = [
    { key: "u:1", category: "user", kindLabel: "账户", label: "已到期", reason: "到期", rank: 0 },
    { key: "s:2", category: "source", kindLabel: "订阅源", label: "预警", reason: "即将到期", rank: 1 },
    { key: "n:3", category: "node", kindLabel: "节点", label: "未知", reason: "未测", rank: 2 },
  ];
  const res = summarizeOverviewTodos({
    leakCount: 2,
    items,
    incompleteQueries: 0,
    emptyInventory: false,
    checkedAtMs: 1700000000000,
  });
  assert.equal(res.actionable, 4);
  assert.equal(res.allClear, false);
  assert.equal(res.headline, "4 件事要处理");
  assert.deepEqual(
    filterOverviewTodos(items, "all").map((x) => x.key),
    ["u:1", "s:2"],
  );
  assert.deepEqual(
    filterOverviewTodos(items, "source").map((x) => x.key),
    ["s:2"],
  );
});

test("shouldIncludeUserTodo 排除停用、正常与待分配额度（idle）用户", () => {
  assert.equal(shouldIncludeUserTodo({ enabled: false, object_state: { status: "failed" } }), false);
  assert.equal(shouldIncludeUserTodo({ enabled: true, object_state: { status: "ok" } }), false);
  assert.equal(shouldIncludeUserTodo({ enabled: true, object_state: { status: "idle" } }), false);
  assert.equal(shouldIncludeUserTodo({ enabled: true, object_state: undefined }), false);
  assert.equal(shouldIncludeUserTodo({ enabled: true, object_state: { status: "warning" } }), true);
  assert.equal(shouldIncludeUserTodo({ enabled: true, object_state: { status: "failed" } }), true);
});

test("shouldIncludeNodeTodo 遵守 ADR 0030 排除 blocked_by_gate 与仅 TCP 通过的 UDP 不适用节点", () => {
  assert.equal(shouldIncludeNodeTodo({ enabled: false, object_state: { status: "failed" } }), false);
  assert.equal(shouldIncludeNodeTodo({ enabled: true, object_state: { status: "failed", blocked_by_gate: true } }), false);
  assert.equal(shouldIncludeNodeTodo({ enabled: true, object_state: { status: "ok" } }), false);
  assert.equal(
    shouldIncludeNodeTodo({
      enabled: true,
      object_state: { status: "partial" },
      test: { external: "passed", udp: { status: "not_applicable" } },
    }),
    false,
  );
  assert.equal(shouldIncludeNodeTodo({ enabled: true, object_state: { status: "failed" } }), true);
  assert.equal(shouldIncludeNodeTodo({ enabled: true, object_state: { status: "warning" } }), true);
});

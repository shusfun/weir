import { test } from "node:test";
import assert from "node:assert/strict";
import * as overviewTodo from "../src/lib/overview-todo.ts";
import * as live from "../src/lib/live.ts";

test("summarizeOverviewTodos 有未观测项（rank>=2）且无待办时不能报「都正常」", () => {
  const res = overviewTodo.summarizeOverviewTodos({
    leakCount: 0,
    items: [{ key: "n:1", category: "node", kindLabel: "节点", label: "未知", reason: "无样本", rank: 2 }],
    incompleteQueries: 0,
    emptyInventory: false,
    checkedAtMs: 1700000000000,
  });
  assert.equal(res.allClear, false, "存在未观测结论时 allClear 必须为 false");
  assert.notEqual(res.headline, "都正常", "存在未观测结论时标题不能写「都正常」");
  assert.match(res.detail, /未知|还没有观测结论/);
});

test("summarizeConsoleAttention 为概览、观测、铃铛、顶栏提供同一待处理计数", () => {
  assert.equal(typeof overviewTodo.summarizeConsoleAttention, "function", "缺少统一聚合函数 summarizeConsoleAttention");

  // 场景 A：业务待办 0，但通知有 5 条 -> 四处都取 5，概览标题绝不能写「都正常」
  const a = overviewTodo.summarizeConsoleAttention({
    businessActionable: 0,
    businessUnobserved: 0,
    observeActionable: 0,
    noticeCount: 5,
    draftCount: 0,
  });
  assert.equal(a.pending, 5);
  assert.equal(a.allClear, false);
  assert.equal(a.headline, "5 件事要处理");
  assert.equal(a.overviewCount, a.pending);
  assert.equal(a.observeCount, a.pending);
  assert.equal(a.bellCount, a.pending);
  assert.equal(a.topbarCount, a.pending);

  // 场景 B：业务 2、观测 4、通知 1、草稿 1 -> 保守取最大值 4（不重复叠加，也不漏报）
  const b = overviewTodo.summarizeConsoleAttention({
    businessActionable: 2,
    businessUnobserved: 0,
    observeActionable: 4,
    noticeCount: 1,
    draftCount: 1,
  });
  assert.equal(b.pending, 4);
  assert.equal(b.overviewCount, 4);
  assert.equal(b.observeCount, 4);
  assert.equal(b.bellCount, 4);
  assert.equal(b.topbarCount, 4);

  // 场景 C：全部 0 且无未观测/失败 -> 都正常
  const c = overviewTodo.summarizeConsoleAttention({
    businessActionable: 0,
    businessUnobserved: 0,
    observeActionable: 0,
    noticeCount: 0,
    draftCount: 0,
  });
  assert.equal(c.pending, 0);
  assert.equal(c.allClear, true);
  assert.equal(c.headline, "都正常");
  assert.equal(c.tone, "ok");

  // 场景 D：无待处理但有未观测项 -> 未知，不算正常
  const d = overviewTodo.summarizeConsoleAttention({
    businessActionable: 0,
    businessUnobserved: 3,
    observeActionable: 0,
    noticeCount: 0,
    draftCount: 0,
  });
  assert.equal(d.pending, 0);
  assert.equal(d.allClear, false);
  assert.equal(d.tone, "unknown");
  assert.notEqual(d.headline, "都正常");
});

test("live 模块记录全局事件流最近收到消息的时间戳", () => {
  assert.equal(typeof live.getLastLiveEventAt, "function", "缺少 getLastLiveEventAt");
  assert.equal(typeof live.setLastLiveEventAt, "function", "缺少 setLastLiveEventAt");
  live.setLastLiveEventAt(1700000001234);
  assert.equal(live.getLastLiveEventAt(), 1700000001234);
});

test("mainline-state 在上线清单完成或 6/7 后默认紧凑一行，并记住用户选择", async () => {
  const mainlineState = await import("../src/lib/mainline-state.ts");
  assert.equal(mainlineState.isMainlineCompactByDefault(null), false);
  assert.equal(mainlineState.isMainlineCompactByDefault({ dismissed: false, completed: ["gate"] }), false);
  assert.equal(mainlineState.isMainlineCompactByDefault({ dismissed: true, completed: [] }), true);
  assert.equal(
    mainlineState.isMainlineCompactByDefault({
      dismissed: false,
      completed: ["brand", "notify", "gate", "node", "routing", "user_link"],
    }),
    true,
  );
  assert.equal(
    mainlineState.isMainlineCompactByDefault({
      dismissed: false,
      completed: ["gate", "node", "user_link", "import_verify"],
    }),
    true,
  );
  assert.equal(mainlineState.resolveMainlineCompact("1", true), false);
  assert.equal(mainlineState.resolveMainlineCompact("0", false), true);
  assert.equal(mainlineState.resolveMainlineCompact(null, true), true);
  assert.equal(mainlineState.resolveMainlineCompact(null, false), false);
});

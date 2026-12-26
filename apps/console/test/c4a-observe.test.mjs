import assert from "node:assert/strict";
import test from "node:test";
import {
  buildAuditExportQuery,
  buildObserveTodos,
  canViewDraftConversation,
  computeMissingStages,
  isTaskProblemStatus,
  mergeSnoozedDraftIds,
  parseAuditExportHeaders,
  parseSnoozedDraftIds,
  pickAutoOpenDraft,
  pruneSnoozedDraftIds,
  resolveDraftImpactCards,
  shortTraceId,
  summarizeObserveTodos,
} from "../src/features/observability/observe-helpers.ts";

test("D3 buildObserveTodos collects only infrastructure issues and links to target pages", () => {
  const now = Date.parse("2026-12-22T00:00:00Z");
  const items = buildObserveTodos({
    nowMs: now,
    gates: [
      { id: 1, name: "HK-1", status: "active", online: false, state: "ok", last_seen_at: "2026-12-21T23:00:00Z" },
      { id: 2, name: "SG-2", status: "active", online: true, state: "failed", last_seen_at: "2026-12-21T23:59:00Z", last_error: "apply failed" },
      { id: 3, name: "JP-3", status: "active", online: true, state: "ok", last_seen_at: "" }, // 心跳未知不误报离线
      { id: 4, name: "Revoked", status: "revoked", online: false, state: "failed", last_seen_at: "2026-12-21T23:00:00Z" },
    ],
    nodes: [
      { id: 10, name: "vless-1", enabled: true, test: { status: "failed", why: "timeout" } },
      { id: 11, name: "blocked", enabled: true, object_state: { blocked_by_gate: true }, test: { status: "failed" } },
      { id: 12, name: "disabled", enabled: false, test: { status: "failed" } },
    ],
    exits: [
      { id: 20, label: "US Exit", enabled: true, applications: [{ gate_id: 1, name: "HK-1", status: "failed", reason: "rejected" }] },
      { id: 21, label: "Disabled Exit", enabled: false, applications: [{ gate_id: 1, status: "failed" }] },
    ],
    tasks: [
      { task: { id: "t1", kind: "core.install" }, status: "failed" },
      { task: { id: "t2", kind: "core.restart" }, status: "succeeded" },
    ],
    drafts: [{ id: "d1", steps: [{ title: "修复 DNS" }] }],
    defenseEvents: [{ status: "new" }, { status: "resolved" }],
    certs: [
      { id: 30, name: "expired.example", not_after: "2026-12-20T00:00:00Z" },
      { id: 31, name: "ok.example", not_after: "2027-06-01T00:00:00Z" },
    ],
    showLaya: true,
  });

  const keys = items.map((i) => i.key);
  assert.deepEqual(keys, [
    "gate:1",
    "gate:2",
    "node:10",
    "exit:20",
    "tasks:failed",
    "events:new",
    "certs:risk",
    "drafts:pending",
  ]);
  assert.equal(items.find((i) => i.key === "gate:1")?.href, "/gates?gate=1");
  assert.equal(items.find((i) => i.key === "node:10")?.href, "/gates?node=10");
  assert.equal(items.find((i) => i.key === "exit:20")?.href, "/proxies?exit=20");
  assert.equal(items.find((i) => i.key === "tasks:failed")?.href, "/ops/observe?tab=system#observe-tasks");
  assert.equal(items.find((i) => i.key === "events:new")?.href, "/ops/observe?tab=security");
  assert.equal(items.find((i) => i.key === "drafts:pending")?.href, "/ops/observe?tab=laya#drafts-section");
});

test("D3 summarizeObserveTodos distinguishes all-clear, pending, failed, and actionable", () => {
  assert.deepEqual(
    summarizeObserveTodos({ items: [], incompleteQueries: 0, failedQueries: 0, checkedAtMs: 123 }),
    { actionable: 0, allClear: true, headline: "都正常", tone: "ok", incomplete: 0, failed: 0 },
  );
  assert.equal(
    summarizeObserveTodos({ items: [], incompleteQueries: 1, failedQueries: 0, checkedAtMs: 0 }).allClear,
    false,
  );
  assert.equal(
    summarizeObserveTodos({ items: [], incompleteQueries: 0, failedQueries: 1, checkedAtMs: 0 }).headline,
    "部分运行状态读取失败",
  );
  assert.equal(isTaskProblemStatus("timed_out"), true);
  assert.equal(isTaskProblemStatus("succeeded"), false);
});

test("V19 computeMissingStages detects missing and complete stages", () => {
  const incomplete = computeMissingStages("core.install", [{ stage: "kernel.install" }, { stage: "execute" }]);
  assert.equal(incomplete.knownKind, true);
  assert.equal(incomplete.complete, false);
  assert.deepEqual(incomplete.missing, ["kernel.download", "kernel.verify"]);

  const complete = computeMissingStages("laya.install", [
    { stage: "laya.host.prepare" },
    { stage: "laya.container.status" },
    { stage: "execute" },
  ]);
  assert.equal(complete.complete, true);
  assert.deepEqual(complete.missing, []);

  const unknownKind = computeMissingStages("custom.kind", [{ stage: "foo" }]);
  assert.equal(unknownKind.knownKind, false);
  assert.deepEqual(unknownKind.missing, ["execute"]);
});

test("V10 resolveDraftImpactCards and canViewDraftConversation handle null and missing", () => {
  const missingCards = resolveDraftImpactCards(null);
  assert.deepEqual(
    missingCards.map((c) => [c.label, c.value]),
    [
      ["会不会重启内核", "未知"],
      ["影响范围", "未知"],
      ["怎么回退", "未知"],
    ],
  );
  const fullCards = resolveDraftImpactCards({
    restarts_kernel: false,
    scope: "用户（VPS #1）",
    rollback: "可在控制台直接修改还原",
  });
  assert.equal(fullCards[0].value, "不会重启内核");
  assert.equal(fullCards[0].tone, "ok");

  assert.equal(resolveDraftImpactCards({ restarts_kernel: true })[0].value, "会重启内核");
  assert.equal(canViewDraftConversation({ origin: "admin_chat", drawer: "tab-1" }), true);
  assert.equal(canViewDraftConversation({ origin: "admin_chat", drawer: "" }), false);
  assert.equal(canViewDraftConversation({ origin: "ops_analysis", drawer: "tab-1" }), false);
});

test("V12 audit export query and header parsing", () => {
  assert.equal(buildAuditExportQuery({ kind: "human", result: "all", q: "  node:1  " }), "kind=human&q=node%3A1");
  assert.equal(buildAuditExportQuery({ kind: "failed", result: "denied", q: "" }), "kind=failed&result=denied");

  const headers = new Map([
    ["X-Export-Truncated", "true"],
    ["X-Export-Total", "12000"],
    ["X-Export-Limit", "10000"],
  ]);
  assert.deepEqual(
    parseAuditExportHeaders({ get: (k) => headers.get(k) ?? null }),
    { truncated: true, total: 12000, limit: 10000 },
  );
  assert.deepEqual(
    parseAuditExportHeaders({ get: () => null }),
    { truncated: false, total: null, limit: null },
  );
  assert.equal(shortTraceId("e7404ede123456789012345678909c12"), "e740…9c12");
  assert.equal(shortTraceId(""), "");
});

test("F2c draft queue snooze helpers handle empty, dirty, and newly arriving drafts", () => {
  assert.deepEqual(parseSnoozedDraftIds(null), []);
  assert.deepEqual(parseSnoozedDraftIds(""), []);
  assert.deepEqual(parseSnoozedDraftIds("{bad json"), []);
  assert.deepEqual(parseSnoozedDraftIds('{"a":1}'), []);
  assert.deepEqual(parseSnoozedDraftIds('["d1", 0, null, "", "  ", "d1", " d2 "]'), ["d1", "d2"]);

  assert.deepEqual(mergeSnoozedDraftIds(["d1"], ["d1", "d2", " "]), ["d1", "d2"]);
  assert.deepEqual(pruneSnoozedDraftIds(["d1", "d2", "d3"], ["d2", "d4"]), ["d2"]);

  const isInteractive = (d) => d.origin === "admin_chat" || d.origin === "console";
  const drafts = [
    { id: "d1", origin: "console" },
    { id: "d2", origin: "admin_chat" },
    { id: "d3", origin: "ops_analysis" },
  ];
  assert.equal(pickAutoOpenDraft([], [], isInteractive), null);
  assert.equal(pickAutoOpenDraft(drafts, [], isInteractive)?.id, "d1");
  // 点「稍后」收起整个队列后，旧草稿不再自动弹出
  const snoozed = mergeSnoozedDraftIds([], drafts.map((d) => d.id));
  assert.equal(pickAutoOpenDraft(drafts, snoozed, isInteractive), null);
  // 后台分析新草稿不自动弹
  assert.equal(pickAutoOpenDraft([...drafts, { id: "d4", origin: "security_event" }], snoozed, isInteractive), null);
  // 新到达的交互草稿只自动提示一次
  assert.equal(pickAutoOpenDraft([...drafts, { id: "d5", origin: "console" }], snoozed, isInteractive)?.id, "d5");
});

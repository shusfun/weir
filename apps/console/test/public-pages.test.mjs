import { test } from "node:test";
import assert from "node:assert/strict";
import {
  compatibilityWarningReports,
  formatCompatibilityWarning,
  movePageCard,
  normalizePageCard,
  serializePageCards,
  toGuideSubscriptions,
} from "../src/lib/public-pages.ts";

test("normalizePageCard 保留已有 id 并去除首尾空白", () => {
  const existing = normalizePageCard({ id: "  ab12cd  ", profile_id: 3, target: "clash", title: "主力" });
  assert.deepEqual(existing, { id: "ab12cd", profile_id: 3, target: "clash", title: "主力" });
  assert.equal(Object.hasOwn(existing, "id"), true);
});

test("normalizePageCard 新增卡片或空 id 不包含 id 字段（交给后端生成）", () => {
  const added = normalizePageCard({ profile_id: 4, target: "shadowrocket", title: "SR" });
  assert.deepEqual(added, { profile_id: 4, target: "shadowrocket", title: "SR" });
  assert.equal(Object.hasOwn(added, "id"), false);

  const blank = normalizePageCard({ id: "   ", profile_id: 5, target: "loon", title: "" });
  assert.deepEqual(blank, { profile_id: 5, target: "loon", title: "" });
  assert.equal(Object.hasOwn(blank, "id"), false);

  const undef = normalizePageCard({ id: undefined, profile_id: 6, target: "egern", title: "E" });
  assert.equal(Object.hasOwn(undef, "id"), false);
});

test("serializePageCards 处理 null/undefined、保留已有 id 且省略新增 id", () => {
  assert.deepEqual(serializePageCards(null), []);
  assert.deepEqual(serializePageCards(undefined), []);
  const out = serializePageCards([
    { id: "c1", profile_id: 1, target: "clash", title: "A" },
    { profile_id: 2, target: "singbox", title: "B" },
  ]);
  assert.deepEqual(out, [
    { id: "c1", profile_id: 1, target: "clash", title: "A" },
    { profile_id: 2, target: "singbox", title: "B" },
  ]);
  assert.equal(Object.hasOwn(out[0], "id"), true);
  assert.equal(Object.hasOwn(out[1], "id"), false);
});

test("movePageCard 重排时保持卡片 id 与内容且不修改原数组", () => {
  const input = [
    { id: "card-a", profile_id: 1, target: "clash", title: "Clash" },
    { id: "card-b", profile_id: 1, target: "shadowrocket", title: "SR" },
    { id: "card-c", profile_id: 2, target: "loon", title: "Loon" },
  ];
  const moved = movePageCard(input, 0, 2);
  assert.deepEqual(
    moved.map((c) => c.id),
    ["card-b", "card-c", "card-a"],
  );
  assert.deepEqual(
    input.map((c) => c.id),
    ["card-a", "card-b", "card-c"],
  );
  assert.deepEqual(movePageCard(input, -1, 1), input);
  assert.deepEqual(movePageCard(input, 0, 9), input);
  assert.deepEqual(movePageCard(input, 1, 1), input);
});

test("toGuideSubscriptions 下载地址与 id 一律取自后端 path 与 id，跳过缺 path 项", () => {
  assert.deepEqual(toGuideSubscriptions(null), []);
  assert.deepEqual(toGuideSubscriptions(undefined), []);
  const result = toGuideSubscriptions([
    {
      id: "  id-sr  ",
      title: "SR",
      target: "shadowrocket",
      expires_at: 1700000000,
      path: "  /api/v1/pages/demo/cards/id-sr  ",
    },
    {
      id: "id-missing-path",
      title: "无地址",
      target: "clash",
      expires_at: 1700000000,
      path: "   ",
    },
    {
      title: "无ID有地址",
      target: "egern",
      expires_at: 1700000001,
      path: "/api/v1/pages/demo/cards/legacy",
    },
  ]);
  assert.deepEqual(result, [
    {
      id: "id-sr",
      title: "SR",
      target: "shadowrocket",
      expiresAt: 1700000000,
      url: "/api/v1/pages/demo/cards/id-sr",
    },
    {
      title: "无ID有地址",
      target: "egern",
      expiresAt: 1700000001,
      url: "/api/v1/pages/demo/cards/legacy",
    },
  ]);
  assert.equal(Object.hasOwn(result[1], "id"), false);
  // 绝不能退回按下标拼 /cards/0
  assert.equal(result.some((r) => /\/cards\/0(\b|$)/.test(r.url)), false);
});

test("formatCompatibilityWarning 有名称拼冒号，无名称/空白名称不留前导冒号", () => {
  assert.equal(
    formatCompatibilityWarning({ name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" }),
    "TLS 指纹：Egern 不支持 TLS 指纹，已按客户端默认输出。",
  );
  assert.equal(
    formatCompatibilityWarning({ name: "主备组", reason: "sing-box 不原生支持 fallback（主备切换）分组，已按 urltest 输出。" }),
    "主备组：sing-box 不原生支持 fallback（主备切换）分组，已按 urltest 输出。",
  );
  assert.equal(
    formatCompatibilityWarning({ reason: "已按默认输出" }),
    "已按默认输出",
  );
  assert.equal(
    formatCompatibilityWarning({ name: "  ", reason: "已按默认输出" }),
    "已按默认输出",
  );
});

test("compatibilityWarningReports 缺失/空数组返回空，按 target 筛选并过滤空 warning", () => {
  assert.deepEqual(compatibilityWarningReports(undefined, "clash"), []);
  assert.deepEqual(compatibilityWarningReports(null, "clash"), []);
  assert.deepEqual(compatibilityWarningReports([], "clash"), []);

  const reports = [
    {
      target: "egern",
      included_nodes: 2,
      excluded_nodes: [],
      affected_groups: [],
      affected_rules: [],
      warnings: [
        { name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹" },
        { name: "  ", reason: "   " },
      ],
    },
    {
      target: "singbox",
      included_nodes: 1,
      excluded_nodes: [],
      affected_groups: [],
      affected_rules: [],
      warnings: [],
    },
  ];
  assert.deepEqual(compatibilityWarningReports(reports, "egern"), [
    { target: "egern", warnings: [{ name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹" }] },
  ]);
  assert.deepEqual(compatibilityWarningReports(reports, "singbox"), []);
  assert.deepEqual(compatibilityWarningReports(reports, "clash"), []);
  assert.deepEqual(compatibilityWarningReports(reports), [
    { target: "egern", warnings: [{ name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹" }] },
  ]);
});

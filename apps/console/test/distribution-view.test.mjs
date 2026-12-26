import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildCustomRuleLanes,
  buildServerRouteLanes,
  buildSubscriptionPipelineCounts,
  pullStatusMeta,
  sortServerRoutes,
  subscriptionTargetLabel,
  toTicketDays,
} from "../src/lib/distribution-view.ts";

test("toTicketDays 缺失或空数组返回 null（整排渲染未知）", () => {
  assert.equal(toTicketDays(null), null);
  assert.equal(toTicketDays(undefined), null);
  assert.equal(toTicketDays({}), null);
  assert.equal(toTicketDays({ pull_days: [], pull_day_states: [] }), null);
});

test("toTicketDays 优先使用 pull_day_states 并清洗脏值", () => {
  const states = Array.from({ length: 21 }, (_, i) => (i === 0 ? "ok" : i === 1 ? "warn" : i === 2 ? "none" : i === 3 ? "bogus" : i === 4 ? null : "unknown"));
  const out = toTicketDays({ pull_day_states: states, pull_days: Array(21).fill(5) });
  assert.equal(out?.length, 21);
  assert.equal(out?.[0], "ok");
  assert.equal(out?.[1], "warn");
  assert.equal(out?.[2], "none");
  assert.equal(out?.[3], "unknown");
  assert.equal(out?.[4], "unknown");
  assert.equal(out?.[20], "unknown");
});

test("toTicketDays 回退 pull_days 时严格区分 null/负数/0/正数，不足 21 天前置补 unknown", () => {
  const out = toTicketDays({ pull_days: [null, -1, 0, 3, Number.NaN] });
  assert.equal(out?.length, 21);
  assert.ok(out?.slice(0, 16).every((d) => d === "unknown"));
  assert.deepEqual(out?.slice(16), ["unknown", "unknown", "none", "ok", "unknown"]);

  const long = Array.from({ length: 25 }, (_, i) => (i >= 20 ? 1 : 0));
  const sliced = toTicketDays({ pull_days: long });
  assert.equal(sliced?.length, 21);
  assert.deepEqual(sliced?.slice(15), ["none", "ok", "ok", "ok", "ok", "ok"]);
});

test("sortServerRoutes 按 priority ASC, id ASC 稳定排序且不原地修改", () => {
  const input = [
    { id: 9, priority: 20 },
    { id: 5, priority: 10 },
    { id: 2, priority: 10 },
    { id: 1, priority: 0 },
  ];
  const sorted = sortServerRoutes(input);
  assert.deepEqual(sorted.map((r) => r.id), [1, 2, 5, 9]);
  assert.deepEqual(input.map((r) => r.id), [9, 5, 2, 1]);
});

test("buildCustomRuleLanes 过滤停用项但保留原始序号", () => {
  const lanes = buildCustomRuleLanes(
    [
      { id: "a", value: "openai.com", target: "proxy", enabled: true },
      { id: "b", value: "baidu.com", target: "direct", enabled: false },
      { id: "c", value: "google.com", target: "proxy", effective_target: "group:1", enabled: true },
    ],
    (t) => (t === "proxy" ? "PROXY" : t === "group:1" ? "AI 组" : t),
  );
  assert.deepEqual(lanes, [
    { id: "a", from: "#1 openai.com", to: "PROXY" },
    { id: "c", from: "#3 google.com", to: "AI 组" },
  ]);
});

test("buildServerRouteLanes 按编译序号生成唯一轨道并跳过停用规则", () => {
  const lanes = buildServerRouteLanes(
    [
      { id: 10, priority: 20, domain: "example.com", ip: "", enabled: true },
      { id: 11, priority: 20, domain: "example.com", ip: "", enabled: true },
      { id: 12, priority: 5, domain: "disabled.test", ip: "", enabled: false },
      { id: 13, priority: 0, domain: "", ip: "1.1.1.0/24", enabled: true },
    ],
    (r) => (r.id === 13 ? "直连" : "美东出口"),
  );
  assert.deepEqual(lanes, [
    { id: "13", from: "#1000 1.1.1.0/24", to: "直连" },
    { id: "10", from: "#1020 example.com", to: "美东出口" },
    { id: "11", from: "#1020 example.com (r11)", to: "美东出口" },
  ]);
});

test("buildSubscriptionPipelineCounts 缺失返回 null，已有返回真实计数", () => {
  const empty = buildSubscriptionPipelineCounts({});
  assert.deepEqual(empty, {
    sources: null,
    nodes: null,
    operators: null,
    defaults: null,
    templates: null,
    profiles: null,
    checks: null,
  });

  const full = buildSubscriptionPipelineCounts({
    sources: [{}, {}],
    manualNodes: [{}],
    settings: {
      default_operators: [{}, {}, {}],
      flag_emoji: true,
      prepend_manual: false,
      prepend_sources: true,
      prepend_group_name: false,
      traffic_nodes: true,
      disguise: false,
    },
    templates: { builtin: [{}, {}, {}, {}, {}, {}], custom: [{}] },
    profiles: [{}, {}],
    checks: [],
  });
  assert.deepEqual(full, {
    sources: 2,
    nodes: 1,
    operators: 3,
    defaults: 3,
    templates: 7,
    profiles: 2,
    checks: 0,
  });
});

test("subscriptionTargetLabel 统一友好名称并保留未知目标原文", () => {
  assert.equal(subscriptionTargetLabel("clash"), "Clash");
  assert.equal(subscriptionTargetLabel("SINGBOX"), "sing-box");
  assert.equal(subscriptionTargetLabel("shadowrocket"), "Shadowrocket");
  assert.equal(subscriptionTargetLabel(""), "订阅");
  assert.equal(subscriptionTargetLabel(null), "订阅");
  assert.equal(subscriptionTargetLabel("custom-fmt"), "custom-fmt");
});

test("pullStatusMeta 将后端状态码翻译为中文并处理未知脏值", () => {
  assert.deepEqual(pullStatusMeta("ok"), { label: "拉取成功", tone: "ok" });
  assert.deepEqual(pullStatusMeta("failed"), { label: "生成失败", tone: "bad" });
  assert.deepEqual(pullStatusMeta("expired"), { label: "已到期", tone: "warn" });
  assert.deepEqual(pullStatusMeta("not_started"), { label: "尚未生效", tone: "warn" });
  assert.deepEqual(pullStatusMeta("disabled"), { label: "已停用", tone: "neutral" });
  assert.deepEqual(pullStatusMeta(""), { label: "未知", tone: "neutral" });
  assert.deepEqual(pullStatusMeta("something_else"), { label: "未知", tone: "neutral" });
  assert.deepEqual(pullStatusMeta(null), { label: "未知", tone: "neutral" });
});

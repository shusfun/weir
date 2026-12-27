import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildScenarioApplyPayload,
  checklistReadiness,
  countFollowers,
  dedupeAssetBadges,
  formatGlobalScopeLabel,
  formatScenarioBannerProgress,
  isValidDomain,
  normalizeProxyMode,
  parseAndValidateDomains,
  planToDraft,
  proxyModeLabel,
  scenarioAdvisorUrl,
  scenarioApplyUrl,
  scenarioRoleLabel,
} from "../src/lib/scenario.ts";

test("proxy_mode 归一化与人话文案：缺失或未知值一律返回未知", () => {
  assert.equal(normalizeProxyMode("global_owner"), "global_owner");
  assert.equal(normalizeProxyMode("inherit"), "inherit");
  assert.equal(normalizeProxyMode("custom"), "custom");
  assert.equal(normalizeProxyMode(undefined), null);
  assert.equal(normalizeProxyMode(null), null);
  assert.equal(normalizeProxyMode(""), null);
  assert.equal(normalizeProxyMode("legacy"), null);

  assert.equal(proxyModeLabel("global_owner"), "全局共享");
  assert.equal(proxyModeLabel("inherit"), "跟随全局");
  assert.equal(proxyModeLabel("custom"), "已特调");
  assert.equal(proxyModeLabel(undefined), "未知");
  assert.equal(proxyModeLabel(null), "未知");
  assert.equal(proxyModeLabel("unexpected"), "未知");
});

test("countFollowers 与 formatGlobalScopeLabel：proxy_mode 全缺时显示未知", () => {
  assert.deepEqual(countFollowers(undefined), {
    count: 0,
    unknownCount: 0,
    totalNonAdmin: 0,
    known: false,
  });
  assert.equal(formatGlobalScopeLabel(undefined), "全局共享（跟随人数未知）");

  const allMissing = [
    { role: "admin", proxy_mode: "global_owner" },
    { role: "user" },
    { role: "user", proxy_mode: null },
  ];
  assert.deepEqual(countFollowers(allMissing), {
    count: 0,
    unknownCount: 2,
    totalNonAdmin: 2,
    known: false,
  });
  assert.equal(formatGlobalScopeLabel(allMissing), "全局共享（跟随人数未知）");

  const mixed = [
    { role: "admin", proxy_mode: "inherit" },
    { role: "user", proxy_mode: "inherit" },
    { role: "user", proxy_mode: "inherit" },
    { role: "user", proxy_mode: "custom" },
    { role: "user" },
  ];
  assert.deepEqual(countFollowers(mixed), {
    count: 2,
    unknownCount: 1,
    totalNonAdmin: 4,
    known: true,
  });
  assert.equal(formatGlobalScopeLabel(mixed), "全局共享（管理员 + 2 位跟随用户）");

  assert.equal(
    formatGlobalScopeLabel([{ role: "admin", proxy_mode: "global_owner" }]),
    "全局共享（管理员 + 0 位跟随用户）",
  );
});

test("checklistReadiness 统计就绪/缺失/告警与空列表", () => {
  assert.deepEqual(checklistReadiness(undefined), {
    ready: 0,
    total: 0,
    missing: 0,
    warn: 0,
    known: false,
  });
  assert.deepEqual(checklistReadiness([]), {
    ready: 0,
    total: 0,
    missing: 0,
    warn: 0,
    known: false,
  });
  assert.deepEqual(
    checklistReadiness([
      { id: "ai_exit", title: "AI 落地", status: "ready" },
      { id: "entry", title: "主力入口", status: "missing" },
      { id: "direct", title: "直连清单", status: "warn" },
    ]),
    { ready: 1, total: 3, missing: 1, warn: 1, known: true },
  );
});

test("scenarioAdvisorUrl 与 scenarioApplyUrl 区分全局与单用户", () => {
  assert.equal(scenarioAdvisorUrl(), "/admin/scenario/advisor");
  assert.equal(scenarioAdvisorUrl(null), "/admin/scenario/advisor");
  assert.equal(scenarioAdvisorUrl(0), "/admin/scenario/advisor");
  assert.equal(scenarioAdvisorUrl(-1), "/admin/scenario/advisor");
  assert.equal(scenarioAdvisorUrl(12), "/admin/scenario/advisor?user=12");

  assert.equal(scenarioApplyUrl(), "/admin/scenario/apply");
  assert.equal(scenarioApplyUrl(null), "/admin/scenario/apply");
  assert.equal(scenarioApplyUrl(0), "/admin/scenario/apply");
  assert.equal(scenarioApplyUrl(7), "/admin/scenario/apply?user=7");
});

test("parseAndValidateDomains 校验非法域名、去重与大小写归一化", () => {
  assert.equal(isValidDomain("app.example.com"), true);
  assert.equal(isValidDomain("API.OpenAI.COM"), true);
  assert.equal(isValidDomain("sub-1.example.co.uk"), true);
  assert.equal(isValidDomain(""), false);
  assert.equal(isValidDomain("localhost"), false);
  assert.equal(isValidDomain("https://app.example.com"), false);
  assert.equal(isValidDomain("*.app.example.com"), false);
  assert.equal(isValidDomain("app.example.com:443"), false);
  assert.equal(isValidDomain("app.example.com/path"), false);
  assert.equal(isValidDomain("-bad.com"), false);
  assert.equal(isValidDomain("bad-.com"), false);
  assert.equal(isValidDomain("bad.123"), false);

  const parsed = parseAndValidateDomains(
    "App.Example.COM\n\nopenai.com, app.example.com\nhttps://bad.example\n*.wild.com\nOPENAI.COM\n",
  );
  assert.deepEqual(parsed.domains, ["app.example.com", "openai.com"]);
  assert.deepEqual(parsed.duplicates, ["app.example.com", "openai.com"]);
  assert.deepEqual(parsed.invalid, ["https://bad.example", "*.wild.com"]);
});

test("planToDraft 与 buildScenarioApplyPayload 处理空数组、null 出口与非法 ID", () => {
  const emptyDraft = planToDraft(undefined);
  assert.deepEqual(emptyDraft, {
    aiExitId: null,
    aiEntryGateIds: [],
    dailyGateIds: [],
    directDomainsText: "",
    directBypass: false,
    includeCloudflareChallenge: true,
  });

  const builtEmpty = buildScenarioApplyPayload({
    aiExitId: null,
    aiEntryGateIds: [],
    dailyGateIds: [],
    directDomainsText: "",
    directBypass: false,
    includeCloudflareChallenge: true,
  });
  assert.deepEqual(builtEmpty.payload, {
    ai_exit_id: null,
    ai_entry_gate_ids: [],
    daily_gate_ids: [],
    direct_domains: [],
    direct_bypass: false,
    include_cloudflare_challenge: true,
  });
  assert.deepEqual(builtEmpty.invalid, []);

  const builtDirty = buildScenarioApplyPayload({
    aiExitId: 0,
    aiEntryGateIds: [1, 2, 1, -3, 0],
    dailyGateIds: [3, 3, Number.NaN],
    directDomainsText: "App.Example.Com\napp.example.com\nbad domain",
    directBypass: true,
    includeCloudflareChallenge: false,
  });
  assert.deepEqual(builtDirty.payload, {
    ai_exit_id: null,
    ai_entry_gate_ids: [1, 2],
    daily_gate_ids: [3],
    direct_domains: ["app.example.com"],
    direct_bypass: true,
    include_cloudflare_challenge: false,
  });
  assert.deepEqual(builtDirty.duplicates, ["app.example.com"]);
  assert.deepEqual(builtDirty.invalid, ["bad domain"]);
});

test("scenarioRoleLabel 将角色码翻成人话并兜底未知值", () => {
  assert.equal(scenarioRoleLabel("ai_fixed_exit"), "AI 固定落地");
  assert.equal(scenarioRoleLabel("idle_cleanup"), "闲置待清理");
  assert.equal(scenarioRoleLabel(null), "未知角色");
  assert.equal(scenarioRoleLabel("custom_role"), "custom_role");
});

test("dedupeAssetBadges 去除与角色名重复或冗余的徽标", () => {
  assert.deepEqual(dedupeAssetBadges("大带宽线路", ["在线", "大带宽"]), ["在线"]);
  assert.deepEqual(dedupeAssetBadges("AI 固定落地", ["AI 固定落地", "SOCKS5", "低风险"]), ["SOCKS5", "低风险"]);
  assert.deepEqual(dedupeAssetBadges("主力入口", ["在线", "低延迟", "在线", "  "]), ["在线", "低延迟"]);
  assert.deepEqual(dedupeAssetBadges("主力入口", null), []);
  assert.deepEqual(dedupeAssetBadges("主力入口", []), []);
});

test("formatScenarioBannerProgress 区分单用户与全局作用域且单用户不显示跟随人数", () => {
  assert.equal(
    formatScenarioBannerProgress({
      uid: 3,
      scopeLabel: "Bob",
      data: { user_name: "Bob", override_mode: "custom", followers_count: 1 },
      adviceCount: 4,
    }),
    "正在为 Bob 单独编排 · 4 条建议",
  );
  assert.equal(
    formatScenarioBannerProgress({
      uid: 3,
      scopeLabel: "Bob",
      data: { override_mode: "custom", followers_count: 5 },
      adviceCount: 0,
    }),
    "正在为 Bob 单独编排",
  );
  assert.equal(
    formatScenarioBannerProgress({
      uid: null,
      scopeLabel: "全局共享（管理员 + 1 位跟随用户）",
      data: { override_mode: "global_owner", followers_count: 1 },
      adviceCount: 4,
    }),
    "模式：全局共享 · 1 位跟随用户 · 4 条建议",
  );
});

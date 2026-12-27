import { test } from "node:test";
import assert from "node:assert/strict";
import {
  aiReachBadge,
  exitPurityRiskBadge,
  parseAIReachStatus,
  parseExitPurity,
  summarizePurityErrors,
} from "../src/lib/exit-purity.ts";

test("parseExitPurity 宽松解析缺失字段并保留新字段", () => {
  const emptyPurity = parseExitPurity(null);
  assert.equal(emptyPurity.risk, null);
  assert.equal(emptyPurity.type, null);
  assert.equal(emptyPurity.googleOk, null);
  assert.equal(emptyPurity.udpOk, null);
  assert.equal(emptyPurity.openaiOk, null);
  assert.equal(emptyPurity.claudeOk, null);
  assert.deepEqual(emptyPurity.ai, {
    openai: "unknown",
    anthropic: "unknown",
    gemini: "unknown",
  });
  assert.deepEqual(emptyPurity.errors, []);
  assert.equal(emptyPurity.measuredAt, null);

  const partialPurity = parseExitPurity({
    risk: "低风险",
    type: "",
    google_ok: true,
    udp_ok: "yes",
    openai_ok: true,
    claude_ok: false,
    measured_at: "2026-12-27T05:00:00Z",
  });
  assert.equal(partialPurity.risk, "低风险");
  assert.equal(partialPurity.type, null);
  assert.equal(partialPurity.googleOk, true);
  assert.equal(partialPurity.udpOk, null);
  assert.equal(partialPurity.openaiOk, true);
  assert.equal(partialPurity.claudeOk, false);
  assert.deepEqual(partialPurity.ai, {
    openai: "unknown",
    anthropic: "unknown",
    gemini: "unknown",
  });
  assert.deepEqual(partialPurity.errors, []);
  assert.equal(partialPurity.measuredAt, "2026-12-27T05:00:00Z");
});

test("parseExitPurity 正确映射三家 AI 实测分档与 errors", () => {
  const parsed = parseExitPurity({
    openai_status: "reachable",
    claude_status: "geo_blocked",
    google_status: "cf_challenge",
    errors: ["openai timeout", "  ", "", 42, "claude 403"],
  });
  assert.deepEqual(parsed.ai, {
    openai: "reachable",
    anthropic: "geo_blocked",
    gemini: "cf_challenge",
  });
  assert.deepEqual(parsed.errors, ["openai timeout", "claude 403"]);
});

test("parseExitPurity 负向用例：不从布尔推断状态，非法值与非对象输入均归为 unknown", () => {
  const onlyBools = parseExitPurity({
    openai_ok: true,
    claude_ok: false,
    google_ok: true,
  });
  assert.equal(onlyBools.ai.openai, "unknown");
  assert.equal(onlyBools.ai.anthropic, "unknown");
  assert.equal(onlyBools.ai.gemini, "unknown");

  const bogus = parseExitPurity({
    openai_status: "bogus",
    claude_status: "",
    google_status: 123,
    errors: "not-an-array",
  });
  assert.deepEqual(bogus.ai, {
    openai: "unknown",
    anthropic: "unknown",
    gemini: "unknown",
  });
  assert.deepEqual(bogus.errors, []);

  for (const input of [null, undefined, "str", 0, []]) {
    const out = parseExitPurity(input);
    assert.deepEqual(out.ai, {
      openai: "unknown",
      anthropic: "unknown",
      gemini: "unknown",
    });
    assert.deepEqual(out.errors, []);
  }
});

test("parseAIReachStatus 校验枚举并拒绝非法或空白值", () => {
  assert.equal(parseAIReachStatus("reachable"), "reachable");
  assert.equal(parseAIReachStatus("geo_blocked"), "geo_blocked");
  assert.equal(parseAIReachStatus("cf_challenge"), "cf_challenge");
  assert.equal(parseAIReachStatus("unreachable"), "unreachable");
  assert.equal(parseAIReachStatus("unknown"), "unknown");

  assert.equal(parseAIReachStatus(""), "unknown");
  assert.equal(parseAIReachStatus("   "), "unknown");
  assert.equal(parseAIReachStatus(" reachable "), "unknown");
  assert.equal(parseAIReachStatus("REACHABLE"), "unknown");
  assert.equal(parseAIReachStatus("bogus"), "unknown");
  assert.equal(parseAIReachStatus(null), "unknown");
  assert.equal(parseAIReachStatus(undefined), "unknown");
  assert.equal(parseAIReachStatus(true), "unknown");
});

test("aiReachBadge 覆盖全部枚举及非法值", () => {
  assert.deepEqual(aiReachBadge("reachable"), { label: "可达", tone: "ok" });
  assert.deepEqual(aiReachBadge("geo_blocked"), {
    label: "地区受限",
    tone: "bad",
    hint: "服务商按出口 IP 所在地区拒绝访问",
  });
  assert.deepEqual(aiReachBadge("cf_challenge"), {
    label: "风控质询",
    tone: "warn",
    hint: "Cloudflare 要求人机验证，客户端可能被拦",
  });
  assert.deepEqual(aiReachBadge("unreachable"), {
    label: "不可达",
    tone: "bad",
    hint: "连接失败或超时",
  });
  assert.deepEqual(aiReachBadge("unknown"), { label: "未知", tone: "neutral" });
  assert.deepEqual(aiReachBadge("bogus"), { label: "未知", tone: "neutral" });
  assert.deepEqual(aiReachBadge(null), { label: "未知", tone: "neutral" });
  assert.deepEqual(aiReachBadge(undefined), { label: "未知", tone: "neutral" });
});

test("summarizePurityErrors 限制最多 5 条并统计超出数量", () => {
  assert.deepEqual(summarizePurityErrors(null), { visible: [], extra: 0 });
  assert.deepEqual(summarizePurityErrors([]), { visible: [], extra: 0 });
  assert.deepEqual(summarizePurityErrors(["e1", "e2", "e3", "e4", "e5"]), {
    visible: ["e1", "e2", "e3", "e4", "e5"],
    extra: 0,
  });
  assert.deepEqual(
    summarizePurityErrors(["e1", "  ", "e2", "e3", "e4", "e5", "e6", "e7"]),
    {
      visible: ["e1", "e2", "e3", "e4", "e5"],
      extra: 2,
    },
  );
});

test("exitPurityRiskBadge 将风险等级映射为 Badge 色调且缺失显示未知", () => {
  assert.deepEqual(exitPurityRiskBadge("低风险 (12/100)"), { label: "低风险 (12/100)", tone: "ok" });
  assert.deepEqual(exitPurityRiskBadge("Low risk"), { label: "Low risk", tone: "ok" });
  assert.deepEqual(exitPurityRiskBadge("中风险 (55/100)"), { label: "中风险 (55/100)", tone: "warn" });
  assert.deepEqual(exitPurityRiskBadge("Medium"), { label: "Medium", tone: "warn" });
  assert.deepEqual(exitPurityRiskBadge("高风险 (88/100)"), { label: "高风险 (88/100)", tone: "bad" });
  assert.deepEqual(exitPurityRiskBadge("HIGH"), { label: "HIGH", tone: "bad" });
  assert.deepEqual(exitPurityRiskBadge("Critical"), { label: "Critical", tone: "bad" });
  assert.deepEqual(exitPurityRiskBadge(null), { label: "未知", tone: "neutral" });
  assert.deepEqual(exitPurityRiskBadge(undefined), { label: "未知", tone: "neutral" });
  assert.deepEqual(exitPurityRiskBadge(""), { label: "未知", tone: "neutral" });
  assert.deepEqual(exitPurityRiskBadge("   "), { label: "未知", tone: "neutral" });
  assert.deepEqual(exitPurityRiskBadge("暂未评估"), { label: "暂未评估", tone: "neutral" });
});

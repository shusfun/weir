import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import {
  AIRPORT_AUTO_GROUP_NAME,
  AIRPORT_AUTO_GROUP_NOTE,
  AIRPORT_AUTO_GROUP_REF,
  AIRPORT_EXIT_DISABLED_TIP,
  EMPTY_IMPACT_TEXT,
  FAILED_IMPACT_WARNING,
  extractDryRun,
  formatAirportLineMeta,
  formatGateRestart,
  formatProxyTypeLabel,
  formatSubCheck,
  impactConfirmVariant,
  isAirportLine,
  isExternalProxyType,
  partitionGroupMemberLines,
  summarizeSubImpact,
  withDryRun,
} from "../src/lib/sub-impact.ts";
import { formatGateEligibility } from "../src/lib/gate-insights.ts";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");

function proxyLineBucketKey(line) {
  return line.gate_id != null ? `gate:${line.gate_id}` : (line.entry_group?.trim() || "default");
}

test("withDryRun 安全拼接 dryRun=true 查询参数", () => {
  assert.equal(withDryRun("/proxy/groups"), "/proxy/groups?dryRun=true");
  assert.equal(withDryRun("/proxy/groups?user=3"), "/proxy/groups?user=3&dryRun=true");
  assert.equal(withDryRun("/proxy?user=3&dryRun=false"), "/proxy?user=3&dryRun=true");
  assert.equal(withDryRun("/admin/nodes/5/authorized-users#top"), "/admin/nodes/5/authorized-users?dryRun=true#top");
});

test("extractDryRun 提取 preview 与 impact", () => {
  const res = extractDryRun({
    dry_run: {
      preview: ["客户端下次更新订阅时生效"],
      impact: { users: [], gates: [] },
    },
  });
  assert.deepEqual(res.preview, ["客户端下次更新订阅时生效"]);
  assert.deepEqual(res.impact, { users: [], gates: [] });
  assert.deepEqual(extractDryRun(null), {});
  assert.deepEqual(extractDryRun({}), {});
});

test("formatSubCheck 映射 passed / failed / unknown 且不把未知当通过", () => {
  const passed = formatSubCheck({ target: "clash", changed: true, check: "passed" });
  assert.equal(passed.tone, "ok");
  assert.equal(passed.label, "检查通过");
  assert.equal(passed.targetLabel, "Clash");
  assert.equal(passed.isUnknown, false);
  assert.equal(passed.isFailed, false);

  const failed = formatSubCheck({ target: "singbox", changed: true, check: "failed", error: "yaml 语法错误" });
  assert.equal(failed.tone, "bad");
  assert.equal(failed.label, "检查失败：yaml 语法错误");
  assert.equal(failed.targetLabel, "sing-box");
  assert.equal(failed.isFailed, true);

  const unknownUnchanged = formatSubCheck({ target: "loon", changed: false, check: "unknown", error: "未变化，未检查" });
  assert.equal(unknownUnchanged.tone, "neutral");
  assert.equal(unknownUnchanged.label, "未知");
  assert.equal(unknownUnchanged.detail, "未变化，未检查");
  assert.equal(unknownUnchanged.isUnknown, true);
  assert.notEqual(unknownUnchanged.label, "检查通过");

  const unknownNoErr = formatSubCheck({ target: "surge", changed: true, check: "unknown" });
  assert.equal(unknownNoErr.label, "未知");
  assert.equal(unknownNoErr.detail, "未检查");

  const bogus = formatSubCheck({ target: "quanx", changed: true, check: "unexpected" });
  assert.equal(bogus.label, "未知");
  assert.equal(bogus.isUnknown, true);
});

test("formatGateRestart 映射 hot / restart / unknown", () => {
  assert.deepEqual(formatGateRestart("hot"), { tone: "ok", label: "热更新，不重启" });
  assert.deepEqual(formatGateRestart("restart"), { tone: "warn", label: "需要重启内核" });
  assert.deepEqual(formatGateRestart("unknown"), { tone: "neutral", label: "未知" });
  assert.deepEqual(formatGateRestart(undefined), { tone: "neutral", label: "未知" });
});

test("summarizeSubImpact 与 impactConfirmVariant 处理空影响、失败与预演错误", () => {
  const empty = summarizeSubImpact({ users: [] });
  assert.equal(empty.isEmpty, true);
  assert.equal(empty.emptyText, EMPTY_IMPACT_TEXT);
  assert.equal(empty.hasFailed, false);
  assert.equal(empty.confirmVariant, "default");

  const okImpact = {
    users: [
      {
        user_id: 1,
        groups_added: ["AI"],
        groups_removed: [],
        groups_changed: [],
        nodes_added: [],
        nodes_removed: [],
        formats: [{ target: "clash", changed: true, check: "passed" }],
      },
    ],
  };
  const okSummary = summarizeSubImpact(okImpact);
  assert.equal(okSummary.isEmpty, false);
  assert.equal(okSummary.hasAnyDiff, true);
  assert.equal(okSummary.confirmVariant, "default");
  assert.equal(impactConfirmVariant(okImpact, ""), "default");

  const failedImpact = {
    users: [
      {
        user_id: 1,
        groups_added: [],
        groups_removed: [],
        groups_changed: ["主力"],
        nodes_added: [],
        nodes_removed: [],
        formats: [
          { target: "clash", changed: true, check: "passed" },
          { target: "singbox", changed: true, check: "failed", error: "outbound missing" },
        ],
      },
    ],
  };
  const failedSummary = summarizeSubImpact(failedImpact);
  assert.equal(failedSummary.hasFailed, true);
  assert.equal(failedSummary.confirmVariant, "outline");
  assert.equal(failedSummary.failedWarning, FAILED_IMPACT_WARNING);
  assert.equal(impactConfirmVariant(failedImpact, ""), "outline");

  // 预演请求失败时，即使没有 failed，确认按钮也要降级为 outline
  assert.equal(impactConfirmVariant(okImpact, "500 预演失败"), "outline");
});

test("partitionGroupMemberLines 拆分为自建节点、链式与机场节点三节", () => {
  const lines = [
    { ref: "node:1", gate_id: 10, chained: false },
    { ref: "node:2", gate_id: 10, chained: false },
    { ref: "node:3", gate_id: 20, chained: false },
    { ref: "chain:9", gate_id: 10, chained: true },
    { ref: "source:4", chained: false },
    { ref: "manual:5", chained: false },
  ];
  const partitioned = partitionGroupMemberLines(lines, proxyLineBucketKey);
  assert.equal(partitioned.directBuckets.length, 2);
  assert.deepEqual(partitioned.directBuckets[0].key, "gate:10");
  assert.deepEqual(partitioned.directBuckets[0].lines.map((l) => l.ref), ["node:1", "node:2"]);
  assert.deepEqual(partitioned.directBuckets[1].key, "gate:20");
  assert.deepEqual(partitioned.directBuckets[1].lines.map((l) => l.ref), ["node:3"]);
  assert.deepEqual(partitioned.chained.map((l) => l.ref), ["chain:9"]);
  assert.deepEqual(partitioned.airport.map((l) => l.ref), ["source:4", "manual:5"]);
  assert.equal(isAirportLine({ ref: "source:1" }), true);
  assert.equal(isAirportLine({ ref: "manual:2" }), true);
  assert.equal(isAirportLine({ ref: "node:1" }), false);
  assert.equal(isAirportLine({ ref: "chain:1" }), false);
});

test("机场节点元数据与 external 类型标签格式化", () => {
  assert.equal(formatAirportLineMeta({ health: "unknown" }), "机场节点 · 健康未知 · 速率未知");
  assert.equal(formatAirportLineMeta({ health: "ok", rate_bps: 0 }), "机场节点 · 健康可用 · 速率未知");
  assert.equal(formatAirportLineMeta({ health: undefined, rate_bps: null }), "机场节点 · 健康未知 · 速率未知");
  assert.equal(isExternalProxyType("external:trojan"), true);
  assert.equal(isExternalProxyType("vless"), false);
  assert.equal(formatProxyTypeLabel("external:trojan", "Trojan"), "TROJAN");
  assert.equal(formatProxyTypeLabel("vless", "VLESS"), "VLESS");
  assert.equal(AIRPORT_AUTO_GROUP_REF, "airport-auto");
  assert.equal(AIRPORT_AUTO_GROUP_NAME, "机场 · 自动");
  assert.equal(AIRPORT_AUTO_GROUP_NOTE, "机场节点自动测速选择，不参与自动选择");
  assert.equal(AIRPORT_EXIT_DISABLED_TIP, "机场节点不能加出口");
});

test("api.ts preview_failed 中文文案对齐预演契约", () => {
  const apiSrc = fs.readFileSync(path.join(consoleDir, "src/api.ts"), "utf8");
  assert.match(apiSrc, /preview_failed\s*:\s*"预演失败，请稍后重试或直接保存"/);
});

test("formatGateEligibility 普通用户视图把原因与警告中的 VPS 名替换为「该线路」", () => {
  const redacted = formatGateEligibility(
    {
      reasons: ["香港-VPS01 心跳超时", "香港-VPS01 已被停用"],
      warnings: ["香港-VPS01 晚高峰丢包偏高"],
    },
    { redactGateName: "香港-VPS01" },
  );
  assert.equal(redacted.removed, true);
  assert.equal(redacted.label, "已移出：该线路 心跳超时、该线路 已被停用");
  assert.deepEqual(redacted.warnings, ["该线路 晚高峰丢包偏高"]);
  assert.equal(redacted.label.includes("香港-VPS01"), false);
  assert.equal(redacted.warnings[0].includes("香港-VPS01"), false);

  const adminView = formatGateEligibility(
    { reasons: ["香港-VPS01 心跳超时"] },
    { redactGateName: null },
  );
  assert.equal(adminView.label, "已移出：香港-VPS01 心跳超时");

  const proxySrc = fs.readFileSync(path.join(consoleDir, "src/components/proxy-cards.tsx"), "utf8");
  assert.match(proxySrc, /redactGateName:\s*admin\s*\?\s*null\s*:\s*line\?\.gate_name/);
});

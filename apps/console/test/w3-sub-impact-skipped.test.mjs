import test from "node:test";
import assert from "node:assert/strict";

import { formatSubCheck, summarizeSubImpact } from "../src/lib/sub-impact.ts";

test("formatSubCheck: skipped 显示「未检查」且不算未知，保留后端 error 原因", () => {
  const skipped = formatSubCheck({
    target: "clash",
    changed: false,
    check: "skipped",
    error: "无启用订阅链接",
  });
  assert.equal(skipped.tone, "neutral");
  assert.equal(skipped.label, "未检查");
  assert.equal(skipped.detail, "无启用订阅链接");
  assert.equal(skipped.isUnknown, false);
  assert.equal(skipped.isFailed, false);

  const skippedNoErr = formatSubCheck({
    target: "singbox",
    changed: false,
    check: "skipped",
  });
  assert.equal(skippedNoErr.label, "未检查");
  assert.equal(skippedNoErr.isUnknown, false);

  // unknown 仍必须显「未知」
  const unknown = formatSubCheck({
    target: "loon",
    changed: true,
    check: "unknown",
    error: "内核超时",
  });
  assert.equal(unknown.label, "未知");
  assert.equal(unknown.detail, "内核超时");
  assert.equal(unknown.isUnknown, true);
});

test("summarizeSubImpact: skipped 不计入 hasUnknown，unknown 仍计入", () => {
  const skippedOnly = summarizeSubImpact({
    users: [
      {
        user_id: 1,
        groups_added: [],
        groups_removed: [],
        groups_changed: [],
        nodes_added: [],
        nodes_removed: [],
        skipped_empty_links: 2,
        notice: "跳过了 2 条空链接（改动前后都没有可输出的节点）",
        formats: [
          { target: "clash", changed: true, check: "passed" },
          { target: "loon", changed: false, check: "skipped", error: "未变化" },
        ],
      },
    ],
  });
  assert.equal(skippedOnly.hasUnknown, false);
  assert.equal(skippedOnly.hasFailed, false);

  const withUnknown = summarizeSubImpact({
    users: [
      {
        user_id: 2,
        groups_added: [],
        groups_removed: [],
        groups_changed: [],
        nodes_added: [],
        nodes_removed: [],
        formats: [
          { target: "clash", changed: true, check: "unknown" },
          { target: "loon", changed: false, check: "skipped" },
        ],
      },
    ],
  });
  assert.equal(withUnknown.hasUnknown, true);
});

test("formatSubCheck: skipped 与 unknown 的默认 detail 不重复 label", () => {
  const skippedUnchanged = formatSubCheck({ target: "clash", changed: false, check: "skipped" });
  assert.equal(skippedUnchanged.label, "未检查");
  assert.equal(skippedUnchanged.detail, "未变化");
  assert.equal(skippedUnchanged.detail.includes(skippedUnchanged.label), false);

  const skippedChanged = formatSubCheck({ target: "clash", changed: true, check: "skipped" });
  assert.equal(skippedChanged.label, "未检查");
  assert.equal(skippedChanged.detail, "已跳过");
  assert.equal(skippedChanged.detail.includes(skippedChanged.label), false);

  const unknownUnchanged = formatSubCheck({ target: "loon", changed: false, check: "unknown" });
  assert.equal(unknownUnchanged.label, "未知");
  assert.equal(unknownUnchanged.detail.includes(unknownUnchanged.label), false);

  const unknownChanged = formatSubCheck({ target: "loon", changed: true, check: "unknown" });
  assert.equal(unknownChanged.label, "未知");
  assert.equal(unknownChanged.detail.includes(unknownChanged.label), false);
});

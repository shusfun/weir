import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildNodeRefNameMap,
  groupExcludedNodes,
} from "../src/lib/public-pages.ts";

test("groupExcludedNodes 合并同原因的遗漏节点（Surge/QuanX），与 Egern 提示格式一致", () => {
  const nodeNames = buildNodeRefNameMap([
    { ref: "node:1", name: "地区未知 · audit-vless-1" },
    { ref: "node:2", name: "地区未知 · audit-vps-1" },
    { ref: "node:3", name: "地区未知 · audit-fail-19005" },
  ]);
  const excluded = [
    { ref: "node:1", name: "raw-1", reason: "包含目标客户端无法无损表达的参数" },
    { ref: "node:2", name: "raw-2", reason: "包含目标客户端无法无损表达的参数" },
    { ref: "node:3", name: "raw-3", reason: "包含目标客户端无法无损表达的参数" },
  ];

  const grouped = groupExcludedNodes(excluded, { nodeNames });
  assert.equal(grouped.length, 1);
  assert.equal(grouped[0].nodeCount, 3);
  assert.equal(grouped[0].hiddenCount, 0);
  assert.deepEqual(grouped[0].nodeNames, [
    "地区未知 · audit-vless-1",
    "地区未知 · audit-vps-1",
    "地区未知 · audit-fail-19005",
  ]);
  assert.equal(
    grouped[0].text,
    "包含目标客户端无法无损表达的参数（地区未知 · audit-vless-1、地区未知 · audit-vps-1、地区未知 · audit-fail-19005）",
  );
  assert.equal(grouped[0].text.includes("node:"), false);
});

test("groupExcludedNodes 超过 maxVisible 时折叠为「等 N 个节点」并保留完整列表", () => {
  const excluded = [1, 2, 3, 4, 5].map((i) => ({
    name: `节点 ${i}`,
    reason: "包含目标客户端无法无损表达的参数",
  }));

  const grouped = groupExcludedNodes(excluded, { maxVisible: 3 });
  assert.equal(grouped.length, 1);
  assert.equal(grouped[0].nodeCount, 5);
  assert.equal(grouped[0].hiddenCount, 2);
  assert.deepEqual(grouped[0].nodeNames, ["节点 1", "节点 2", "节点 3", "节点 4", "节点 5"]);
  assert.equal(
    grouped[0].text,
    "包含目标客户端无法无损表达的参数（节点 1、节点 2、节点 3 等 5 个节点）",
  );
});

test("groupExcludedNodes 不同原因分开汇总、无 ref 回落到 name、支持 edge 与脏值边界", () => {
  assert.deepEqual(groupExcludedNodes(undefined), []);
  assert.deepEqual(groupExcludedNodes(null), []);
  assert.deepEqual(groupExcludedNodes([]), []);
  assert.deepEqual(groupExcludedNodes([{ name: "  ", reason: "  " }]), []);

  const nodeNames = buildNodeRefNameMap([
    { ref: "node:10", name: "香港 A" },
    { ref: "chain:20", name: "链式 B" },
  ]);
  const excluded = [
    { ref: "node:10", name: "fallback-a", reason: "包含目标客户端无法无损表达的参数" },
    { ref: "node:10:edge:abc", name: "fallback-a", reason: "包含目标客户端无法无损表达的参数" },
    { ref: "chain:20", name: "fallback-b", reason: "此客户端不支持该节点协议" },
    { name: "无引用节点", reason: "包含目标客户端无法无损表达的参数" },
    { name: "  ", reason: "未知原因" },
  ];

  const grouped = groupExcludedNodes(excluded, { nodeNames });
  assert.equal(grouped.length, 3);
  assert.equal(
    grouped[0].text,
    "包含目标客户端无法无损表达的参数（香港 A、无引用节点）",
  );
  assert.equal(grouped[1].text, "此客户端不支持该节点协议（链式 B）");
  assert.equal(grouped[2].text, "未知原因");
  for (const item of grouped) {
    assert.equal(item.text.includes("node:"), false);
    assert.equal(item.text.includes("chain:"), false);
    assert.equal(item.text.includes("edge:"), false);
  }
});

test("groupExcludedNodes 缺 nodeNames 且 ref 合法但 name 为空时不泄露原始 ref", () => {
  const grouped = groupExcludedNodes([
    { ref: "node:9", name: "", reason: "包含目标客户端无法无损表达的参数" },
    { ref: "node:10", name: "", reason: "包含目标客户端无法无损表达的参数" },
  ]);
  assert.equal(grouped.length, 1);
  assert.equal(grouped[0].nodeCount, 2);
  assert.equal(grouped[0].text, "包含目标客户端无法无损表达的参数（2 个节点）");
  assert.equal(grouped[0].text.includes("node:"), false);
});

import { test } from "node:test";
import assert from "node:assert/strict";
import {
  applySourceSelection,
  findSelectedSource,
  formatSourceSummaryText,
  isAdminSourcePath,
  isCatalogMode,
  isLegacyDeletedGroupError,
  matchSourceNodes,
  sourceOptionKey,
} from "../src/lib/chain-source.ts";

const catalogOptions = [
  {
    kind: "catalog",
    id: 11,
    ref: "source:11",
    name: "机场 A · VLESS",
    nodes: ["机场 A · VLESS"],
    node_items: [{ identity: "id-a", name: "机场 A · VLESS", requires_confirmation: false }],
  },
  {
    kind: "catalog",
    id: 12,
    ref: "manual:12",
    name: "机场 B · SS",
    nodes: ["机场 B · SS"],
    node_items: [{ identity: "id-b", name: "机场 B · SS", requires_confirmation: true }],
  },
];

const adminOptions = [
  {
    kind: "source",
    id: 3,
    name: "主订阅源",
    nodes: ["HK-01", "JP-01"],
    node_items: [
      { identity: "id-hk", name: "HK-01", requires_confirmation: false },
      { identity: "id-jp", name: "JP-01", requires_confirmation: false },
    ],
  },
];

test("链式代理来源模式判定区分用户机场节点与管理员订阅源", () => {
  assert.equal(isAdminSourcePath("/admin/chain-sources"), true);
  assert.equal(isAdminSourcePath("/me/chain-sources"), false);
  assert.equal(isAdminSourcePath("/admin/users/2/chain-sources"), false);
  assert.equal(isCatalogMode(catalogOptions, "/me/chain-sources"), true);
  assert.equal(isCatalogMode([], "/me/chain-sources"), true);
  assert.equal(isCatalogMode(adminOptions, "/admin/chain-sources"), false);
  assert.equal(isCatalogMode([], "/admin/chain-sources"), false);
});

test("sourceOptionKey 与 findSelectedSource 按 ref/source_id 精确匹配", () => {
  assert.equal(sourceOptionKey(catalogOptions[0]), "source:11");
  assert.equal(sourceOptionKey(catalogOptions[1]), "manual:12");
  assert.equal(sourceOptionKey(adminOptions[0]), "source:3");

  assert.equal(findSelectedSource(catalogOptions, { ref: "manual:12" })?.id, 12);
  assert.equal(findSelectedSource(catalogOptions, { source_id: 12 }), undefined);
  assert.equal(findSelectedSource(adminOptions, { source_id: 3 })?.id, 3);
  assert.equal(findSelectedSource(adminOptions, { ref: "source:3" }), undefined);
});

test("applySourceSelection 用户路径写 ref 且强制 mode=node，管理员路径写 source_id 清空 ref", () => {
  const userPicked = applySourceSelection(
    { source_id: 99, mode: "filter", match: "^HK", insecure_identities: ["old"] },
    catalogOptions[1],
  );
  assert.deepEqual(userPicked, {
    source_id: undefined,
    ref: "manual:12",
    mode: "node",
    match: "机场 B · SS",
    identity: "id-b",
    insecure_identities: [],
  });

  const adminPicked = applySourceSelection(
    { ref: "source:11", mode: "node", match: "old", identity: "old-id", insecure_identities: ["x"] },
    adminOptions[0],
  );
  assert.deepEqual(adminPicked, {
    source_id: 3,
    ref: undefined,
    mode: "node",
    match: "",
    identity: "",
    insecure_identities: [],
  });
});

test("matchSourceNodes 支持单个节点与正则筛选，并在非法正则时返回 null", () => {
  assert.deepEqual(matchSourceNodes(adminOptions[0].node_items, "filter", { match: "^HK" })?.map((n) => n.name), ["HK-01"]);
  assert.equal(matchSourceNodes(adminOptions[0].node_items, "filter", { match: "[unclosed" }), null);
  assert.deepEqual(matchSourceNodes(adminOptions[0].node_items, "node", { identity: "id-jp" })?.map((n) => n.name), ["JP-01"]);
});

test("formatSourceSummaryText 与 isLegacyDeletedGroupError 展示机场节点与旧数据错误", () => {
  assert.equal(
    formatSourceSummaryText({ ref: "source:11", mode: "node", match: "机场 A · VLESS" }, { resolved: ["机场 A · VLESS"] }),
    "机场节点「机场 A · VLESS」",
  );
  assert.equal(
    formatSourceSummaryText({ ref: "source:11", mode: "node" }, { resolved: null }),
    "机场节点「已授权机场节点」（还没有解析到可用节点，暂时丢弃）",
  );
  assert.equal(
    formatSourceSummaryText({ mode: "filter", match: "^HK" }, { resolved: ["HK-01", "HK-02"] }),
    "订阅节点 一组「^HK」（2 个，内核自动选择与切换）",
  );
  assert.equal(isLegacyDeletedGroupError("来源订阅组已删除，请重新选择机场节点"), true);
  assert.equal(isLegacyDeletedGroupError("其他错误"), false);
});

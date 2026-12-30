import test from "node:test";
import assert from "node:assert/strict";
import {
  findNodes,
  parseHtmlNodes,
  registerConsoleTsLoader,
  textOf,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const React = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");
const { SubImpactPanel } = await import("../src/components/sub-impact.tsx");

function makeImpact(userOverrides = {}) {
  return {
    users: [
      {
        user_id: 7,
        name: "测试用户",
        groups_added: [],
        groups_removed: [],
        groups_changed: [],
        nodes_added: ["hk-1"],
        nodes_removed: [],
        formats: [],
        ...userOverrides,
      },
    ],
  };
}

test("SubImpactPanel: skipped_empty_links 为 0 时不得渲染字面量 0，也不显示 notice", () => {
  const html = renderToStaticMarkup(
    React.createElement(SubImpactPanel, {
      admin: true,
      impact: makeImpact({
        skipped_empty_links: 0,
        notice: "不应显示的提示",
      }),
    }),
  );
  const root = parseHtmlNodes(html);
  const fullText = textOf(root);
  assert.doesNotMatch(fullText, /不应显示的提示/);

  // 每个文本节点去掉空白后不得出现独立的 "0"
  const textNodes = [];
  const walk = (node) => {
    if (node.tag === "#text") {
      textNodes.push(node.text.trim());
      return;
    }
    for (const child of node.children) walk(child);
  };
  walk(root);
  assert.equal(
    textNodes.includes("0"),
    false,
    `用户行不应渲染字面量 "0"，实际文本节点: ${JSON.stringify(textNodes)}`,
  );
});

test("SubImpactPanel: skipped_empty_links 为 2 且带 notice 时显示 notice", () => {
  const notice = "跳过了 2 条空链接（改动前后都没有可输出的节点）";
  const html = renderToStaticMarkup(
    React.createElement(SubImpactPanel, {
      admin: true,
      impact: makeImpact({
        skipped_empty_links: 2,
        notice,
      }),
    }),
  );
  const root = parseHtmlNodes(html);
  const paragraphs = findNodes(root, (n) => n.tag === "p").map((n) => textOf(n).trim());
  assert.ok(
    paragraphs.includes(notice),
    `应渲染 notice 提示 "${notice}"，实际段落: ${JSON.stringify(paragraphs)}`,
  );
});

test("SubImpactPanel: skipped_empty_links 缺失或为空 notice 时不渲染多余提示或 0", () => {
  const html = renderToStaticMarkup(
    React.createElement(SubImpactPanel, {
      admin: false,
      impact: makeImpact({
        skipped_empty_links: undefined,
        notice: "无跳过计数不应出现",
      }),
    }),
  );
  const root = parseHtmlNodes(html);
  const fullText = textOf(root);
  assert.doesNotMatch(fullText, /无跳过计数不应出现/);
  assert.doesNotMatch(fullText, /(?:^|\s)0(?:\s|$)/);
});

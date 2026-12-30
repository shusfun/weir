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
const {
  formatSubCheck,
  formatSubCheckText,
  summarizeSubImpact,
} = await import("../src/lib/sub-impact.ts");
const { SubImpactPanel } = await import("../src/components/sub-impact.tsx");

function countOccurrences(haystack, needle) {
  let count = 0;
  let pos = 0;
  while ((pos = haystack.indexOf(needle, pos)) !== -1) {
    count += 1;
    pos += needle.length;
  }
  return count;
}

test("D-02: formatSubCheckText 直接拼接 label · detail，新契约 skipped 行「未检查」只出现一次", () => {
  // 新契约：后端 skipped 说明已不再带结尾「，未检查」
  const skippedCases = [
    { target: "clash", changed: false, check: "skipped", error: "无启用订阅链接" },
    { target: "singbox", changed: false, check: "skipped", error: "链接改动前后都没有可输出的节点" },
    { target: "loon", changed: false, check: "skipped", error: "未变化" },
    { target: "surge", changed: false, check: "skipped" },
    { target: "quanx", changed: true, check: "skipped" },
  ];

  for (const fmt of skippedCases) {
    const info = formatSubCheck(fmt);
    assert.equal(info.isUnknown, false, `${fmt.target} skipped 不得计入未知`);
    const rendered = formatSubCheckText(info);
    assert.equal(rendered, `${info.label} · ${info.detail}`);
    assert.equal(
      countOccurrences(rendered, "未检查"),
      1,
      `${fmt.target} 文案中「未检查」应只出现一次，实际: "${rendered}"`,
    );
  }

  // 不再做 detail.includes(label) 去重嗅探
  assert.equal(
    formatSubCheckText({ tone: "neutral", label: "未检查", detail: "旧示例，未检查" }),
    "未检查 · 旧示例，未检查",
  );

  // 真实渲染 SubImpactPanel 核对 DOM 文本与 hasUnknown
  const impact = {
    users: [
      {
        user_id: 1,
        name: "测试用户",
        groups_added: [],
        groups_removed: [],
        groups_changed: [],
        nodes_added: [],
        nodes_removed: [],
        formats: skippedCases,
      },
    ],
  };
  assert.equal(summarizeSubImpact(impact).hasUnknown, false);

  const html = renderToStaticMarkup(
    React.createElement(SubImpactPanel, { admin: true, impact }),
  );
  const root = parseHtmlNodes(html);
  const rows = findNodes(root, (el) => el.attrs["data-slot"] === "inset-row");
  assert.equal(rows.length, skippedCases.length);
  rows.forEach((row, idx) => {
    const rowText = textOf(row);
    assert.equal(
      countOccurrences(rowText, "未检查"),
      1,
      `第 ${idx} 行「未检查」应只出现一次，实际: "${rowText}"`,
    );
  });
});

test("D-04: SubImpactPanel 行容器不压扁为 py-[var(--weir-gap-7)]，与 InsetRow 默认间距一致", () => {
  const html = renderToStaticMarkup(
    React.createElement(SubImpactPanel, {
      admin: true,
      impact: {
        users: [
          {
            user_id: 1,
            name: "测试用户",
            groups_added: [],
            groups_removed: [],
            groups_changed: [],
            nodes_added: [],
            nodes_removed: [],
            formats: [
              { target: "clash", changed: false, check: "skipped", error: "链接改动前后都没有可输出的节点" },
              { target: "loon", changed: true, check: "passed" },
            ],
          },
        ],
        gates: [
          { gate_id: 1, name: "香港-HK01", reason: "新增规则", restart: "hot" },
        ],
      },
    }),
  );
  const root = parseHtmlNodes(html);
  const rows = findNodes(root, (el) => el.attrs["data-slot"] === "inset-row");
  assert.equal(rows.length, 3);
  for (const row of rows) {
    const cls = row.attrs.class || "";
    assert.equal(
      cls.includes("py-[var(--weir-gap-7)]"),
      false,
      `InsetRow 不得覆盖为紧凑的 py-[var(--weir-gap-7)]，实际 class: "${cls}"`,
    );
    assert.match(cls, /\bpy-3\b/, `InsetRow 应保持默认 py-3 间距，实际 class: "${cls}"`);
  }
});

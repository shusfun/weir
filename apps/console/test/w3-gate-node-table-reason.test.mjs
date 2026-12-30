import test from "node:test";
import assert from "node:assert/strict";
import {
  createConsoleRenderer,
  findNodes,
  parseHtmlNodes,
  registerConsoleTsLoader,
  textOf,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const React = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { ToastProvider, ConfirmProvider, TooltipProvider } = await import("@weir/ui");
const { RoleProvider } = await import("../src/lib/role.tsx");
const { GATE_BLOCK_META } = await import("../src/lib/gate-block.ts");
const { GateNodeTable } = await import("../src/components/gate-node-table.tsx");

const render = createConsoleRenderer({
  React,
  renderToStaticMarkup,
  QueryClient,
  QueryClientProvider,
  MemoryRouter,
  ToastProvider,
  ConfirmProvider,
  TooltipProvider,
});

const TIERS = [
  "deleted",
  "revoked",
  "unreported",
  "offline",
  "failed",
  "pending",
  "restart_window",
];

function makeGate(overrides = {}) {
  return {
    id: 1,
    name: "hk-vps-1",
    status: "active",
    online: true,
    ...overrides,
  };
}

function makeNode(id, gateBlock, reason) {
  return {
    id,
    gate_id: 1,
    gate_name: "hk-vps-1",
    name: `node-${id}`,
    display_name: `节点-${id}`,
    protocol: "vless",
    security: "reality",
    port: 443,
    enabled: true,
    object_state: {
      status: "unknown",
      reason,
      gate_block: gateBlock,
    },
  };
}

function renderNodeRow(node, gates = [makeGate()]) {
  const html = render(
    React.createElement(
      RoleProvider,
      { admin: true },
      React.createElement(GateNodeTable, {
        gates,
        nodes: [node],
        openNode: () => {},
        admin: true,
      }),
    ),
  );
  const root = parseHtmlNodes(html);
  const rows = findNodes(
    root,
    (el) => el.tag === "tr" && el.attrs["data-object"] === `node:${node.id}`,
  );
  assert.equal(rows.length, 1, `应渲染节点行 id=${node.id}`);
  const row = rows[0];
  const cells = findNodes(row, (el) => el.tag === "td");
  // admin=true 列顺序: 选择 | 名称 | 路径 | 用量 | 状态 | 24h 健康 | 链接
  assert.equal(cells.length, 7, "管理员节点表应有 7 列");
  return { row, statusCell: cells[4] };
}

test("GateNodeTable: 七档 gate_block 均按 GATE_BLOCK_META 元数据渲染原因行", () => {
  assert.deepEqual(Object.keys(GATE_BLOCK_META).sort(), [...TIERS].sort());

  for (let i = 0; i < TIERS.length; i += 1) {
    const tier = TIERS[i];
    const meta = GATE_BLOCK_META[tier];
    assert.equal(
      typeof meta.showReason,
      "boolean",
      `GATE_BLOCK_META.${tier} 必须显式声明 showReason 布尔值`,
    );

    const customReason = `阻断原因-${tier}`;
    const gates = tier === "deleted" ? [] : [makeGate({
      status: tier === "revoked" ? "revoked" : "active",
      online: tier !== "offline",
    })];
    const { statusCell } = renderNodeRow(makeNode(10 + i, tier, customReason), gates);
    const smalls = findNodes(statusCell, (el) => el.tag === "small");
    const statusText = textOf(statusCell);

    if (meta.showReason) {
      assert.equal(smalls.length, 1, `档位 ${tier} 应渲染原因 <small> 行`);
      assert.ok(
        textOf(smalls[0]).includes(customReason),
        `档位 ${tier} 原因行应包含原因 "${customReason}"，实际: "${textOf(smalls[0])}"`,
      );
    } else {
      assert.equal(smalls.length, 0, `档位 ${tier} 元数据声明不显示原因行`);
    }
    assert.ok(statusText.includes(meta.label), `档位 ${tier} 应显示标签 "${meta.label}"`);
  }
});

test("GateNodeTable: 未知 gate_block 值显示原文并标「未知」，不得归为正常或可用", () => {
  const unknownTier = "future_custom_block";
  const { statusCell } = renderNodeRow(makeNode(99, unknownTier, "内核返回未知档位"));
  const statusText = textOf(statusCell);
  const smalls = findNodes(statusCell, (el) => el.tag === "small");

  assert.match(statusText, /未知/, "未知 gate_block 必须标「未知」");
  assert.doesNotMatch(statusText, /可用|正常/, "未知 gate_block 不得归为可用或正常");
  assert.equal(smalls.length, 1, "未知 gate_block 必须渲染原因 <small> 行");
  assert.ok(
    textOf(smalls[0]).includes(unknownTier),
    `未知 gate_block 原因行应显示原文 "${unknownTier}"，实际: "${textOf(smalls[0])}"`,
  );

  // 无 reason 时也必须展示未知档位原文
  const { statusCell: emptyReasonCell } = renderNodeRow(makeNode(100, unknownTier, ""));
  const emptySmalls = findNodes(emptyReasonCell, (el) => el.tag === "small");
  assert.equal(emptySmalls.length, 1, "无 reason 的未知 gate_block 也必须渲染原因行");
  assert.ok(
    textOf(emptySmalls[0]).includes(unknownTier),
    `无 reason 时原因行仍应包含原文 "${unknownTier}"，实际: "${textOf(emptySmalls[0])}"`,
  );
});

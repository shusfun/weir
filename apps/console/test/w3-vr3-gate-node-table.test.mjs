import { test } from "node:test";
import assert from "node:assert/strict";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const TIERS = [
  "failed",
  "revoked",
  "deleted",
  "offline",
  "unreported",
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

function makeNode(id, overrides = {}) {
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
      status: "ok",
      label: "在线",
      reason: "",
    },
    ...overrides,
  };
}

async function withMountedTable({ gates, nodes, admin = true, width = 1440 }, run) {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () =>
    new Response(JSON.stringify({ items: [], buckets_from: null }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  const dom = installDom({ url: "http://localhost/gates", width, height: 900 });
  const clients = [];
  try {
    const React = (await import("react")).default;
    const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
    const { MemoryRouter } = await import("react-router-dom");
    const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
    const { RoleProvider } = await import("../src/lib/role.tsx");
    const { GateNodeTable } = await import("../src/components/gate-node-table.tsx");
    const { GATE_BLOCK_META } = await import("../src/lib/gate-block.ts");
    const h = React.createElement;
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false, staleTime: Infinity, gcTime: Infinity, refetchOnMount: false },
        mutations: { gcTime: Infinity },
      },
    });
    clients.push(client);
    const mounted = dom.mount(
      h(
        MemoryRouter,
        { initialEntries: ["/gates"] },
        h(
          RoleProvider,
          { admin },
          h(
            QueryClientProvider,
            { client },
            h(
              ToastProvider,
              null,
              h(
                ConfirmProvider,
                null,
                h(
                  TooltipProvider,
                  null,
                  h(GateNodeTable, { gates, nodes, openNode: () => {}, admin }),
                ),
              ),
            ),
          ),
        ),
      ),
    );
    await run({ container: mounted.container, GATE_BLOCK_META });
  } finally {
    for (const c of clients) c.clear();
    globalThis.fetch = prevFetch;
    dom.dispose();
  }
}

function groupTitleForRow(container, nodeId) {
  const rows = [...container.querySelectorAll("tbody tr")];
  let currentGroup = "";
  for (const tr of rows) {
    if (tr.hasAttribute("data-group-row")) {
      currentGroup = tr.textContent?.trim() ?? "";
      continue;
    }
    if (tr.getAttribute("data-object") === `node:${nodeId}`) {
      return currentGroup;
    }
  }
  return "";
}

function badgeSignature(el) {
  assert.ok(el, "徽标元素必须存在");
  const classes = (el.getAttribute("class") ?? "").trim().split(/\s+/).sort().join(" ");
  return `${el.getAttribute("data-variant") ?? ""}|${classes}`;
}

test("B-02/A-03: 七档 gate_block 均有可辨徽标，已撤销/已删除归入需要注意，正常节点无徽标", async () => {
  const gates = [
    makeGate({ id: 1, name: "g-ok", status: "active", online: true }),
    makeGate({ id: 2, name: "g-failed", status: "active", online: true }),
    makeGate({ id: 3, name: "g-revoked", status: "revoked", online: false }),
    makeGate({ id: 5, name: "g-offline", status: "active", online: false }),
    makeGate({ id: 6, name: "g-unreported", status: "active", online: false }),
    makeGate({ id: 7, name: "g-pending", status: "active", online: true }),
    makeGate({ id: 8, name: "g-window", status: "active", online: true }),
  ];
  const nodes = [
    makeNode(1, { gate_id: 1, gate_name: "g-ok", display_name: "正常节点" }),
    makeNode(2, {
      gate_id: 2,
      gate_name: "g-failed",
      display_name: "失败节点",
      object_state: { status: "failed", reason: "应用失败原因", gate_block: "failed" },
    }),
    makeNode(3, {
      gate_id: 3,
      gate_name: "g-revoked",
      display_name: "撤销节点",
      object_state: { status: "revoked", reason: "身份撤销原因", gate_block: "revoked" },
    }),
    makeNode(4, {
      gate_id: 4,
      gate_name: "g-deleted",
      display_name: "遗留节点-Deleted",
      object_state: { status: "unavailable", reason: "所属 VPS 已删除", gate_block: "deleted" },
    }),
    makeNode(5, {
      gate_id: 5,
      gate_name: "g-offline",
      display_name: "离线节点",
      object_state: { status: "stale", reason: "心跳超时", gate_block: "offline" },
    }),
    makeNode(6, {
      gate_id: 6,
      gate_name: "g-unreported",
      display_name: "未上报节点",
      object_state: { status: "unknown", reason: "尚未心跳", gate_block: "unreported" },
    }),
    makeNode(7, {
      gate_id: 7,
      gate_name: "g-pending",
      display_name: "待生效节点",
      object_state: { status: "pending", reason: "等待回执", gate_block: "pending" },
    }),
    makeNode(8, {
      gate_id: 8,
      gate_name: "g-window",
      display_name: "低峰节点",
      object_state: { status: "pending", reason: "等待低峰窗口", gate_block: "restart_window" },
    }),
    makeNode(9, {
      gate_id: 1,
      gate_name: "g-ok",
      display_name: "未知阻断节点",
      object_state: { status: "unknown", reason: "未知状态", gate_block: "future_block" },
    }),
  ];

  await withMountedTable({ gates, nodes }, ({ container, GATE_BLOCK_META }) => {
    const statusCellOf = (id) => {
      const tr = container.querySelector(`tbody tr[data-object="node:${id}"]`);
      assert.ok(tr, `应渲染节点 ${id}`);
      return tr.querySelectorAll("td")[4];
    };

    // 正常节点无状态徽标，位于「其他节点」分组
    const okCell = statusCellOf(1);
    assert.equal(okCell.querySelectorAll('[data-slot="badge"]').length, 0, "正常节点不应渲染状态徽标");
    assert.match(okCell.textContent ?? "", /可用/);
    assert.match(groupTitleForRow(container, 1), /^其他节点/);

    // 七档都有徽标且样式可区分
    const idByTier = {
      failed: 2,
      revoked: 3,
      deleted: 4,
      offline: 5,
      unreported: 6,
      pending: 7,
      restart_window: 8,
    };
    const sigByTier = {};
    for (const tier of TIERS) {
      const cell = statusCellOf(idByTier[tier]);
      const badges = [...cell.querySelectorAll('[data-slot="badge"]')];
      const expectedLabel = GATE_BLOCK_META[tier].label;
      const tierBadge = badges.find((b) => (b.textContent ?? "").includes(expectedLabel));
      assert.ok(tierBadge, `档位 ${tier}（${expectedLabel}）必须渲染徽标`);
      sigByTier[tier] = badgeSignature(tierBadge);
    }

    assert.notEqual(sigByTier.pending, sigByTier.restart_window, "待生效与待低峰生效徽标样式应可区分");
    assert.notEqual(sigByTier.offline, sigByTier.unreported, "离线与未上报徽标样式应可区分");
    assert.notEqual(sigByTier.revoked, sigByTier.deleted, "已撤销与已删除徽标样式应可区分");
    assert.notEqual(sigByTier.revoked, sigByTier.failed, "已撤销与应用失败徽标样式应可区分");

    // 已撤销、已删除、未知阻断均归入「需要注意」分组
    assert.match(groupTitleForRow(container, 3), /^需要注意/, "已撤销节点应进入「需要注意」分组");
    assert.match(groupTitleForRow(container, 4), /^需要注意/, "已删除节点应进入「需要注意」分组");
    assert.match(groupTitleForRow(container, 9), /^需要注意/, "未知阻断节点应进入「需要注意」分组");

    const unknownCell = statusCellOf(9);
    const unknownBadge = [...unknownCell.querySelectorAll('[data-slot="badge"]')].find((b) =>
      (b.textContent ?? "").includes("VPS 状态未知"),
    );
    assert.ok(unknownBadge, "未知阻断档位必须渲染徽标");
  });
});

test("B-06: 原因说明允许折行不截断，副文不重复节点自身名称", async () => {
  const longReason = "所属 VPS 正在等待低峰维护窗口重启生效，当前连接继续使用上一版已生效配置";
  const gates = [makeGate({ id: 1, name: "hk-vps-1", status: "active", online: true })];
  const nodes = [
    makeNode(11, {
      gate_id: 999,
      gate_name: "",
      display_name: "遗留节点-Deleted",
      object_state: { status: "unavailable", reason: "所属 VPS 已删除", gate_block: "deleted" },
    }),
    makeNode(12, {
      gate_id: 1,
      gate_name: "hk-vps-1",
      display_name: "低峰长原因节点",
      object_state: { status: "pending", reason: longReason, gate_block: "restart_window" },
    }),
    makeNode(13, {
      gate_id: 1,
      gate_name: "hk-vps-1",
      display_name: "本地失败节点",
      object_state: { status: "failed", reason: "监听端口 443 被占用" },
    }),
  ];

  await withMountedTable({ gates, nodes }, ({ container }) => {
    const statusCellOf = (id) => container.querySelector(`tbody tr[data-object="node:${id}"]`).querySelectorAll("td")[4];

    const deletedSmall = statusCellOf(11).querySelector("small");
    assert.equal(deletedSmall, null, "已删除节点的 reason 仅重复徽标时不应再渲染副文");

    const longSmall = statusCellOf(12).querySelector("small");
    assert.ok(longSmall, "待低峰生效节点应渲染原因说明");
    const longCls = longSmall.getAttribute("class") ?? "";
    assert.doesNotMatch(longCls, /\btruncate\b/, "桌面原因说明不应使用 truncate 截断");
    assert.doesNotMatch(longCls, /\bline-clamp-/, "桌面原因说明不应使用 line-clamp 截断");
    assert.ok(
      (longSmall.textContent ?? "").includes(longReason.replace(/^所属 VPS /, "")),
      "原因说明去掉重复 VPS 前缀后应完整渲染在 DOM 中",
    );
    assert.doesNotMatch((longSmall.textContent ?? "").trim(), /^VPS\b/, "副文不应以 VPS 重复开头");

    const localFailSmall = statusCellOf(13).querySelector("small");
    assert.ok(localFailSmall, "节点自身失败应渲染原因说明");
    assert.ok(
      !(localFailSmall.textContent ?? "").includes("本地失败节点"),
      `节点自身失败副文不应重复节点名，实际：${localFailSmall.textContent}`,
    );
  });
});

test("A-02: 390 宽下窄屏副文「尚无用量上报」不带 whitespace-nowrap 且完整呈现，桌面用量列保持不折行", async () => {
  const gates = [makeGate({ id: 1, name: "hk-vps-very-long-name", status: "active", online: true })];
  const nodes = [
    makeNode(21, {
      gate_id: 1,
      gate_name: "hk-vps-very-long-name",
      display_name: "长名称节点-VLESS-REALITY-HK-01",
      usage: { known: false, bytes: 0, users: 0, days: 7 },
    }),
  ];

  await withMountedTable({ gates, nodes, width: 390 }, ({ container }) => {
    const tr = container.querySelector('tbody tr[data-object="node:21"]');
    assert.ok(tr, "应渲染节点 21");
    const cells = tr.querySelectorAll("td");
    const nodeCell = cells[1];
    const usageCell = cells[3];
    const usageText = [...usageCell.querySelectorAll("span")].find((el) =>
      (el.textContent ?? "").includes("尚无用量上报"),
    );
    assert.ok(usageText, "桌面用量列应渲染「尚无用量上报」");
    assert.match(usageText.getAttribute("class") ?? "", /\bwhitespace-nowrap\b/, "桌面用量列在 1440 宽下应保持不折行");
    assert.match(usageCell.getAttribute("class") ?? "", /\bhidden\b/, "窄屏隐藏用量列，改在节点副文完整呈现");
    const mobileUsageText = [...nodeCell.querySelectorAll("span")].find((el) =>
      (el.textContent ?? "").includes("尚无用量上报"),
    );
    assert.ok(mobileUsageText, "窄屏节点副文应完整呈现「尚无用量上报」");
    assert.doesNotMatch(mobileUsageText.getAttribute("class") ?? "", /\bwhitespace-nowrap\b/);
    assert.match(nodeCell.getAttribute("class") ?? "", /overflow-wrap:anywhere|break-words/, "节点列在窄屏应允许折行避免把用量列顶出右缘");
  });
});

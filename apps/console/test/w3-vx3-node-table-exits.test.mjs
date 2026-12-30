import { test } from "node:test";
import assert from "node:assert/strict";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const TIERS = [
  "offline",
  "unreported",
  "revoked",
  "deleted",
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

function countOccurrences(haystack, needle) {
  if (!needle) return 0;
  let count = 0;
  let idx = 0;
  while ((idx = haystack.indexOf(needle, idx)) !== -1) {
    count += 1;
    idx += needle.length;
  }
  return count;
}

test("W3-VA4-A-01: 390 宽下窄屏副文「尚无用量上报」完整且可折行，桌面用量列保持不折行", async () => {
  const gates = [makeGate({ id: 1, name: "hk-vps-very-long-name", status: "active", online: true })];
  const nodes = [
    makeNode(101, {
      gate_id: 1,
      gate_name: "hk-vps-very-long-name",
      display_name: "长名称节点-VLESS-REALITY-HK-01",
      usage: { known: false, bytes: 0, users: 0, days: 7 },
    }),
  ];

  await withMountedTable({ gates, nodes, width: 390 }, ({ container }) => {
    const tr = container.querySelector('tbody tr[data-object="node:101"]');
    assert.ok(tr, "应渲染节点 101");
    assert.match(tr.textContent ?? "", /尚无用量上报/, "DOM 中应完整包含「尚无用量上报」");

    const headerCells = [...container.querySelectorAll("thead th")];
    const usageHead = headerCells[3];
    const usageCell = tr.querySelectorAll("td")[3];
    const desktopUsageSpan = [...usageCell.querySelectorAll("span")].find(
      (el) => (el.textContent ?? "").trim() === "尚无用量上报",
    );
    const mobileUsage = [...tr.querySelectorAll("td")[1].querySelectorAll("div.sm\\:hidden span")].find(
      (el) => (el.textContent ?? "").trim() === "尚无用量上报",
    );
    assert.ok(desktopUsageSpan, "桌面用量列应包含「尚无用量上报」");
    assert.match(desktopUsageSpan.getAttribute("class") ?? "", /\bwhitespace-nowrap\b/, "桌面用量列文字应保持不折行");

    const isUsageColumnHiddenOnNarrow =
      (usageHead.getAttribute("class") ?? "").includes("hidden") &&
      (usageCell.getAttribute("class") ?? "").includes("hidden");
    assert.ok(isUsageColumnHiddenOnNarrow, "窄屏应隐藏独立用量列");
    assert.ok(mobileUsage, "窄屏隐藏用量列时，节点副文区必须渲染「尚无用量上报」");
    assert.doesNotMatch(
      mobileUsage.getAttribute("class") ?? "",
      /\bwhitespace-nowrap\b/,
      `窄屏「尚无用量上报」不应带 whitespace-nowrap，实际 class=${mobileUsage.getAttribute("class") ?? ""}`,
    );
  });
});

test("W3-VA4-A-05: 七档阻断同一行档位词只出现一次，副文不以 VPS 重复开头", async () => {
  const gates = [
    makeGate({ id: 1, name: "新加坡-SG01", status: "active", online: false }),
    makeGate({ id: 2, name: "东京-JP01", status: "active", online: false }),
    makeGate({ id: 3, name: "首尔-KR01", status: "revoked", online: false }),
    makeGate({ id: 5, name: "美国-US01", status: "active", online: true }),
    makeGate({ id: 6, name: "德国-DE01", status: "active", online: true }),
    makeGate({ id: 7, name: "英国-UK01", status: "active", online: true }),
  ];
  const nodes = [
    makeNode(1, { gate_id: 1, gate_name: "新加坡-SG01", display_name: "节点-Offline", object_state: { status: "stale", reason: "", gate_block: "offline" } }),
    makeNode(2, { gate_id: 2, gate_name: "东京-JP01", display_name: "东京节点-Unreported", object_state: { status: "unknown", reason: "VPS 尚未上报心跳", gate_block: "unreported" } }),
    makeNode(3, { gate_id: 3, gate_name: "首尔-KR01", display_name: "节点-Revoked", object_state: { status: "revoked", reason: "", gate_block: "revoked" } }),
    makeNode(4, { gate_id: 4, gate_name: "已删除", display_name: "遗留节点-Deleted", object_state: { status: "unavailable", reason: "所属 VPS 已删除", gate_block: "deleted" } }),
    makeNode(5, { gate_id: 5, gate_name: "美国-US01", display_name: "节点-Failed", object_state: { status: "failed", reason: "", gate_block: "failed" } }),
    makeNode(6, { gate_id: 6, gate_name: "德国-DE01", display_name: "节点-Pending", object_state: { status: "pending", reason: "", gate_block: "pending" } }),
    makeNode(7, { gate_id: 7, gate_name: "英国-UK01", display_name: "英国节点-RestartWin", object_state: { status: "pending", reason: "VPS 在线，配置等待低峰重启后生效", gate_block: "restart_window" } }),
  ];

  await withMountedTable({ gates, nodes }, ({ container, GATE_BLOCK_META }) => {
    const idByTier = {
      offline: 1,
      unreported: 2,
      revoked: 3,
      deleted: 4,
      failed: 5,
      pending: 6,
      restart_window: 7,
    };

    for (const tier of TIERS) {
      const id = idByTier[tier];
      const tr = container.querySelector(`tbody tr[data-object="node:${id}"]`);
      assert.ok(tr, `应渲染档位 ${tier}`);
      const meta = GATE_BLOCK_META[tier];
      const tierWord = meta.label.replace(/^VPS\s+/, "").trim();
      const cells = tr.querySelectorAll("td");
      const metaSmall = cells[1].querySelector("div > small");
      const statusCell = cells[4];
      const badge = statusCell.querySelector('[data-slot="badge"]');
      assert.ok(badge, `档位 ${tier} 应渲染状态徽标`);
      assert.equal((badge.textContent ?? "").trim(), meta.label);

      // 除后端原文「尚未上报心跳」自然包含「未上报」子串外，其余六档整个桌面行内档位词只出现 1 次。
      const metaText = metaSmall?.textContent ?? "";
      assert.equal(
        countOccurrences(metaText, tierWord),
        0,
        `档位 ${tier} 元信息行不应重复「${tierWord}」，实际：${metaText}`,
      );

      const statusSmall = statusCell.querySelector("small");
      if (statusSmall) {
        const subText = (statusSmall.textContent ?? "").trim();
        assert.doesNotMatch(subText, /^VPS\b/, `档位 ${tier} 副文不应以 VPS 重复开头，实际：${subText}`);
        assert.notEqual(subText, tierWord, `档位 ${tier} 副文不应仅重复档位词「${tierWord}」`);
        assert.notEqual(subText, meta.label, `档位 ${tier} 副文不应重复徽标文案`);
        const gateName = nodes.find((n) => n.id === id)?.gate_name ?? "";
        if (gateName) {
          assert.ok(!subText.includes(gateName), `档位 ${tier} 副文不应重复 VPS 名「${gateName}」，实际：${subText}`);
        }
        if (tier !== "unreported") {
          assert.equal(
            countOccurrences(subText, tierWord),
            0,
            `档位 ${tier} 副文不应重复「${tierWord}」，实际：${subText}`,
          );
        }
      }

      const desktopText = `${metaText} ${statusCell.textContent ?? ""}`;
      if (tier !== "unreported") {
        assert.equal(
          countOccurrences(desktopText, tierWord),
          1,
          `档位 ${tier} 桌面行内「${tierWord}」应只出现 1 次，实际文本：${desktopText}`,
        );
      }

      const mobileBlock = cells[1].querySelector("div.sm\\:hidden");
      if (mobileBlock) {
        const mobileText = `${metaText} ${mobileBlock.textContent ?? ""}`;
        if (tier !== "unreported") {
          assert.equal(
            countOccurrences(mobileText, tierWord),
            1,
            `档位 ${tier} 窄屏行内「${tierWord}」应只出现 1 次，实际文本：${mobileText}`,
          );
        }
      }
    }

    const deletedTr = container.querySelector('tbody tr[data-object="node:4"]');
    assert.equal(
      countOccurrences(deletedTr.querySelectorAll("td")[4].textContent ?? "", "已删除"),
      1,
      "遗留节点-Deleted 状态列「已删除」应只出现 1 次",
    );
    assert.equal(
      deletedTr.querySelectorAll("td")[4].querySelector("small"),
      null,
      "遗留节点-Deleted 的 reason 与徽标完全重复时不应再渲染副文",
    );
  });
});

test("W3-VA4-A-03: exitGateLampMeta 色调与形状取自 gate-block.ts，unreported 与 offline 可区分", async () => {
  const { exitGateLampMeta } = await import("../src/lib/exit-probe-summary.ts");
  const { GATE_BLOCK_META, gateBlockStatus } = await import("../src/lib/gate-block.ts");

  for (const tier of ["revoked", "deleted", "unreported", "offline", "failed", "pending", "restart_window"]) {
    const [expectedLabel, expectedTone] = gateBlockStatus(tier);
    const meta = exitGateLampMeta(undefined, {
      object_state: { status: "unknown", reason: "", next: [], gate_block: tier },
    });
    assert.equal(meta.tone, expectedTone, `tier=${tier} tone 应与 gate-block.ts 一致`);
    assert.equal(meta.label, expectedLabel, `tier=${tier} label 应与 gate-block.ts 一致`);
  }

  const revoked = exitGateLampMeta(undefined, {
    object_state: { status: "revoked", reason: "", next: [], gate_block: "revoked" },
  });
  const deleted = exitGateLampMeta(undefined, {
    object_state: { status: "unavailable", reason: "", next: [], gate_block: "deleted" },
  });
  const unreported = exitGateLampMeta(undefined, {
    object_state: { status: "unknown", reason: "", next: [], gate_block: "unreported" },
  });
  const offline = exitGateLampMeta(undefined, {
    object_state: { status: "stale", reason: "", next: [], gate_block: "offline" },
  });

  assert.match(revoked.className ?? "", /var\(--weir-bad\)/, "revoked 灯应采用红色描边（与节点表一致）");
  assert.match(GATE_BLOCK_META.revoked.badge.className ?? "", /var\(--weir-bad\)/);
  assert.match(deleted.className ?? "", /border-dashed/, "deleted 灯应为虚线描边");
  assert.notDeepEqual(revoked, deleted, "revoked 与 deleted 灯样式应可区分");
  assert.notDeepEqual(unreported, offline, "unreported 与 offline 灯必须可区分");
  assert.notEqual(
    unreported.className ?? "",
    offline.className ?? "",
    "unreported 与 offline 灯形状（className）必须不同",
  );

  // 仍只认 gate_block，不从 status/state/online 重推
  assert.deepEqual(
    exitGateLampMeta(false, {
      status: "revoked",
      online: false,
      object_state: { status: "ok", reason: "", next: [] },
    }),
    { tone: "ok", label: "VPS 在线" },
  );
});

test("W3-VA4-A-04: 中心实测失败且无 VPS 实测时返回警示失败语义徽标，不依赖后端文案嗅探", async () => {
  const mod = await import("../src/lib/exit-probe-summary.ts");

  const centerFailedExit = {
    id: 3,
    kind: "socks5",
    enabled: true,
    owner_user_id: null,
    tag: "exit-3",
    label: "大阪备用落地",
    references: [],
    uses: [],
    probes: [
      {
        ok: false,
        mode: "proxy",
        error: "dial tcp timeout",
        at: "2026-12-30T14:35:00Z",
        location: "center",
      },
    ],
  };

  assert.deepEqual(mod.exitStateBadgeMeta(centerFailedExit, "未知", "unknown"), {
    label: "中心实测未通过",
    tone: "bad",
  });
  assert.equal(mod.exitStateBadgeLabel(centerFailedExit, "未知"), "中心实测未通过");

  const centerPassedExit = {
    ...centerFailedExit,
    id: 2,
    label: "伦敦备用落地",
    probes: [
      {
        ok: true,
        mode: "proxy",
        latency_ms: 192,
        at: "2026-12-30T14:35:00Z",
        location: "center",
      },
    ],
  };
  assert.deepEqual(mod.exitStateBadgeMeta(centerPassedExit, "仅中心测通", "warn"), {
    label: "仅中心测通",
    tone: "warn",
  });
  assert.equal(mod.exitStateBadgeLabel(centerPassedExit, "仅中心测通"), "仅中心测通");

  // 仅靠后端 reason 文案、无结构化中心失败记录时不得误判
  const textOnlyExit = {
    ...centerFailedExit,
    probes: [],
    object_state: { status: "unknown", reason: "尚未在 VPS 上使用；中心实测未通过", next: [] },
  };
  assert.deepEqual(mod.exitStateBadgeMeta(textOnlyExit, "未知", "unknown"), {
    label: "未知",
    tone: "neutral",
  });

  // 损坏记录不得误判为中心实测未通过
  const corruptCenterExit = {
    ...centerFailedExit,
    probes: [
      {
        ok: false,
        corrupt: true,
        at: "0001-01-01T00:00:00Z",
        error: "实测记录损坏",
        location: "center",
      },
    ],
  };
  assert.deepEqual(mod.exitStateBadgeMeta(corruptCenterExit, "未知", "unknown"), {
    label: "未知",
    tone: "neutral",
  });

  // 已有 VPS 实测结果时不覆盖后端状态标签
  const withVpsProbeExit = {
    ...centerFailedExit,
    uses: [
      {
        id: 1,
        gate_id: 101,
        name: "香港-HK01",
        online: true,
        status: "applied",
        probe: {
          ok: true,
          mode: "proxy",
          latency_ms: 48,
          at: "2026-12-30T15:00:00Z",
          location: "gate",
          gate_id: 101,
        },
      },
    ],
  };
  assert.deepEqual(mod.exitStateBadgeMeta(withVpsProbeExit, "未知", "unknown"), {
    label: "未知",
    tone: "neutral",
  });
});

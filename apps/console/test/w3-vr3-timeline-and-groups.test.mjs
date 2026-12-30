import { test } from "node:test";
import assert from "node:assert/strict";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

async function withDom(url, width, run) {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () =>
    new Response(JSON.stringify({ kernels: {}, items: [] }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  const dom = installDom({ url, width, height: 900 });
  const clients = [];
  try {
    const React = (await import("react")).default;
    const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
    const { MemoryRouter } = await import("react-router-dom");
    const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
    const { RoleProvider } = await import("../src/lib/role.tsx");
    const h = React.createElement;
    const createClient = () => {
      const c = new QueryClient({
        defaultOptions: {
          queries: { retry: false, staleTime: Infinity, gcTime: Infinity, refetchOnMount: false },
          mutations: { gcTime: Infinity },
        },
      });
      clients.push(c);
      return c;
    };
    const wrap = (client, initialEntry, admin, element) =>
      h(
        MemoryRouter,
        { initialEntries: [initialEntry] },
        h(
          RoleProvider,
          { admin },
          h(
            QueryClientProvider,
            { client },
            h(ToastProvider, null, h(ConfirmProvider, null, h(TooltipProvider, null, element))),
          ),
        ),
      );
    await run({ dom, h, createClient, wrap });
  } finally {
    for (const c of clients) c.clear();
    globalThis.fetch = prevFetch;
    dom.dispose();
  }
}

test("B-03: GateDetail 断线时间线按时间倒序渲染，最新事件在最顶部", async () => {
  const gate = {
    id: 1,
    name: "hk-vps-1",
    status: "active",
    online: true,
    state: "applied",
    role: "vps",
    kernel_events: [
      {
        at: "2026-12-30T01:00:00Z",
        kernel: "xray",
        kind: "start",
        reason: "start",
        pid: 101,
        revision: 1,
      },
      {
        at: "2026-12-30T02:00:00Z",
        kernel: "xray",
        kind: "stop",
        reason: "stop",
        pid: 101,
        revision: 2,
      },
      {
        at: "2026-12-30T03:00:00Z",
        kernel: "xray",
        kind: "crash",
        reason: "crash",
        pid: 202,
        revision: 3,
      },
      {
        at: "0001-01-01T00:00:00Z",
        kernel: "sing-box",
        kind: "start",
        reason: "start",
        pid: 303,
      },
    ],
  };

  await withDom("http://localhost/gates?tab=timeline", 390, async ({ dom, h, createClient, wrap }) => {
    const { GateDetail } = await import("../src/components/gate-detail.tsx");
    const client = createClient();
    client.setQueryData(["kernels"], {});
    client.setQueryData(["gates"], [gate]);
    client.setQueryData(["nodes"], []);
    const mounted = dom.mount(
      wrap(
        client,
        "/gates?tab=timeline",
        true,
        h(GateDetail, {
          gate,
          nodes: [],
          allGates: [gate],
          layout: "page",
          close: () => {},
          changed: () => {},
        }),
      ),
    );
    const items = [...mounted.container.querySelectorAll('[aria-label="断线时间线"] li, [aria-label="断线时间线"] .weir-tl-item')];
    assert.equal(items.length, 4, `应渲染 4 条时间线事件，实际 ${items.length}`);
    const texts = items.map((el) => el.textContent ?? "");
    assert.match(texts[0], /异常退出/, `首条应为最新的「异常退出」，实际：${texts[0]}`);
    assert.match(texts[1], /停止/, `第 2 条应为「停止」，实际：${texts[1]}`);
    assert.match(texts[2], /启动/, `第 3 条应为最早有时间戳的「启动」，实际：${texts[2]}`);
    assert.match(texts[3], /sing-box/, `无有效时间的事件应排在最后，实际：${texts[3]}`);
  });
});

test("B-01/B-05: 动态组与自动选择组头显示可用 x/y，成员完整展示未知与不可用提示且不截断、不提前", async () => {
  const lines = [
    {
      ref: "node:1",
      name: "AI 美国节点",
      node_id: 1,
      gate_id: 10,
      gate_name: "us-1",
      chained: false,
      gate_status: "online",
      health: "ok",
      available: true,
    },
    {
      ref: "node:2",
      name: "AI 日本节点",
      node_id: 2,
      gate_id: 11,
      gate_name: "jp-1",
      chained: false,
      gate_status: "unknown",
      health: "unknown",
      available: true,
    },
    {
      ref: "node:3",
      name: "AI 新加坡节点",
      node_id: 3,
      gate_id: 12,
      gate_name: "sg-1",
      chained: false,
      gate_status: "offline",
      health: "down",
      available: false,
      why: "节点不可达",
      warnings: ["晚高峰偏慢"],
    },
  ];
  const view = {
    user_id: 1,
    groups: [
      {
        group: {
          id: 9,
          name: "AI 专线",
          kind: "fallback",
          members: [],
          interval_seconds: 300,
          tolerance_ms: 50,
          selector: { exit_ids: [1] },
        },
        members: [
          { ref: "node:3", line: lines[2], available: false, reason: "节点不可达" },
          { ref: "node:2", line: lines[1], available: true },
          { ref: "node:1", line: lines[0], available: true },
        ],
        valid_members: 2,
        used_by: [],
        effective_target: "group:9",
      },
    ],
    lines,
    policy: { revision: 1, hidden_lines: [], auto: { refresh_minutes: 60 } },
    custom: {
      version: 1,
      revision: 1,
      entries: [],
      mode: "off",
      active_mode: "off",
      active_count: 0,
      source: "",
      result: { rules: [], counts: {}, total: 0, reduced: 0, unused: [], warnings: [] },
      refresh_seconds: 60,
    },
    types: [],
    layout: [
      {
        ref: "proxy",
        name: "PROXY",
        kind: "select",
        members: ["AI 专线", "自动选择"],
        member_refs: ["group:9", "auto"],
        hidden: false,
      },
      {
        ref: "auto",
        name: "自动选择",
        kind: "url-test",
        members: ["AI 新加坡节点", "AI 日本节点", "AI 美国节点"],
        member_refs: ["node:3", "node:2", "node:1"],
        hidden: false,
      },
    ],
    presets: [],
    ranking: [],
    allow_chain: false,
    min_refresh: 30,
  };

  await withDom("http://localhost/proxy", 390, async ({ dom, h, createClient, wrap }) => {
    const { ProxyGroups } = await import("../src/components/proxy-groups.tsx");
    const client = createClient();
    client.setQueryData(["exits", true, undefined], { items: [], kinds: [] });
    const mounted = dom.mount(
      wrap(
        client,
        "/proxy",
        true,
        h(ProxyGroups, { base: "/me/proxy", view, onUpdated: () => {}, admin: true }),
      ),
    );

    const groupRow = mounted.container.querySelector('[data-object="proxy_group:1:9"]');
    assert.ok(groupRow, "应渲染 AI 专线分组行");
    const groupText = groupRow.textContent ?? "";
    assert.match(groupText, /可用 2\/3/, `AI 专线组头应与后端 available 口径一致显示「可用 2/3」，实际：${groupText}`);
    assert.ok(groupText.includes("AI 日本节点（未知）"), `AI 专线成员摘要应标「（未知）」，实际：${groupText}`);
    assert.ok(groupText.includes("AI 新加坡节点（不可用）"), `AI 专线成员摘要应标「（不可用）」，实际：${groupText}`);

    // 成员摘要段落不得 truncate，且排序保持可用在前、未知居中、不可用在后
    const summaryParagraphs = [...groupRow.querySelectorAll("p")].filter((p) => {
      const t = p.textContent ?? "";
      return t.includes("AI 美国节点") || t.includes("AI 日本节点") || t.includes("AI 新加坡节点");
    });
    assert.ok(summaryParagraphs.length >= 1, "应渲染成员摘要段落");
    for (const p of summaryParagraphs) {
      assert.doesNotMatch(p.getAttribute("class") ?? "", /\btruncate\b/, "成员摘要不得使用 truncate 截断状态提示");
    }
    const okIdx = groupText.indexOf("AI 美国节点");
    const unknownIdx = groupText.indexOf("AI 日本节点（未知）");
    const downIdx = groupText.indexOf("AI 新加坡节点（不可用）");
    assert.ok(okIdx < unknownIdx && unknownIdx < downIdx, "成员摘要顺序应为可用 → 未知 → 不可用");

    // 390 宽下「可用 2/3」徽标与组名在同一容器内且允许换行，避免徽标变长时把组名压扁至不可读（W3-VA5-C-01）
    const availBadge = [...groupRow.querySelectorAll('[data-slot="badge"]')].find((b) =>
      (b.textContent ?? "").includes("可用 2/3"),
    );
    assert.ok(availBadge, "应渲染「可用 2/3」徽标");
    assert.ok(
      availBadge.parentElement?.textContent?.includes("AI 专线"),
      "「可用 2/3」徽标应与组名在同一组容器内",
    );
    assert.match(
      availBadge.parentElement?.getAttribute("class") ?? "",
      /\bflex-wrap\b/,
      "组名与可用数徽标的直接父容器应允许换行，避免挤没组名",
    );

    // 自动选择组头也显示「可用 2/3」，展开后显示未知与不可用提示且不误标「已移出」
    const autoRow = [...mounted.container.querySelectorAll("div")].find((el) =>
      (el.textContent ?? "").includes("查看自动测速池") &&
      (el.querySelector("strong")?.textContent?.trim() === "自动选择"),
    );
    assert.ok(autoRow, "应渲染自动选择分组行");
    assert.match(autoRow.textContent ?? "", /可用 2\/3/, `自动选择组头应显示「可用 2/3」，实际：${autoRow.textContent}`);

    const toggleBtn = [...autoRow.querySelectorAll("button")].find((b) =>
      (b.textContent ?? "").includes("查看自动测速池"),
    );
    assert.ok(toggleBtn, "应有展开自动测速池按钮");
    dom.act(() => {
      toggleBtn.click();
    });
    const autoExpanded = autoRow.textContent ?? "";
    assert.ok(autoExpanded.includes("（未知）"), `自动选择池应标未知成员「（未知）」，实际：${autoExpanded}`);
    assert.ok(autoExpanded.includes("（不可用）"), `自动选择池应标不可用成员「（不可用）」，实际：${autoExpanded}`);
    assert.doesNotMatch(autoExpanded, /已移出/, "自动异常 warning 不得显示为「已移出」");
    const autoOkIdx = autoExpanded.indexOf("AI 美国节点");
    const autoUnknownIdx = autoExpanded.indexOf("AI 日本节点");
    const autoDownIdx = autoExpanded.indexOf("AI 新加坡节点");
    assert.ok(autoOkIdx < autoUnknownIdx && autoUnknownIdx < autoDownIdx, "自动选择池顺序应为可用 → 未知 → 不可用");
  });
});

test("B-05 返修: available=true 且 health=unknown 计入分子并标未知；available=false 且 health=ok 判不可用", async () => {
  const {
    classifyProxyMemberHealth,
    formatGroupAvailability,
    summarizeProxyGroupMembers,
  } = await import("../src/lib/proxy-group-summary.ts");

  assert.equal(classifyProxyMemberHealth({ available: true, health: "unknown" }), "unknown");
  assert.equal(classifyProxyMemberHealth({ available: false, health: "ok" }), "down");
  assert.equal(classifyProxyMemberHealth({ available: undefined, health: "down" }), "down");
  assert.equal(classifyProxyMemberHealth({ available: undefined, health: "ok" }), "unknown");
  assert.equal(formatGroupAvailability(2, 3), "可用 2/3");

  const summary = summarizeProxyGroupMembers([
    { ref: "node:1", name: "未知但可用", available: true, health: "unknown" },
    { ref: "node:2", name: "健康但不可用", available: false, health: "ok" },
    { ref: "node:3", name: "正常", available: true, health: "ok" },
  ]);
  assert.equal(summary.available, 2, "分子应严格数 available === true");
  assert.equal(summary.total, 3);
  assert.equal(summary.ok, 1);
  assert.equal(summary.unknown, 1);
  assert.equal(summary.down, 1);
  assert.equal(summary.unknownItems[0].item.name, "未知但可用");
  assert.equal(summary.unknownItems[0].suffix, "（未知）");
  assert.equal(summary.downItems[0].item.name, "健康但不可用");
  assert.equal(summary.downItems[0].suffix, "（不可用）");
  assert.deepEqual(
    summary.ordered.map((e) => e.item.ref),
    ["node:3", "node:1", "node:2"],
    "排序仍为正常 → 未知 → 不可用",
  );
});

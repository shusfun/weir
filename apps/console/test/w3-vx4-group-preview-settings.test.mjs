import { test } from "node:test";
import assert from "node:assert/strict";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

function countOccurrences(haystack, needle) {
  let count = 0;
  let pos = 0;
  while ((pos = haystack.indexOf(needle, pos)) !== -1) {
    count += 1;
    pos += needle.length;
  }
  return count;
}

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

test("VX4-01/02/03: ProxyGroups 自动池徽标可折行、状态词不重复、两组色调一致、组头补未知数量", async () => {
  const lines = [
    {
      ref: "node:1",
      name: "美西节点-正常",
      node_id: 1,
      gate_id: 10,
      gate_name: "us-ok",
      chained: false,
      gate_status: "online",
      health: "ok",
      available: true,
    },
    {
      ref: "node:2",
      name: "美西节点-乙",
      node_id: 2,
      gate_id: 11,
      gate_name: "us-unk",
      chained: false,
      gate_status: "unknown",
      health: "unknown",
      available: true,
    },
    {
      ref: "node:3",
      name: "美西节点-故障（美西-LA01）",
      node_id: 3,
      gate_id: 12,
      gate_name: "美西-LA01",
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
        members: ["自动选择", "AI 专线"],
        member_refs: ["auto", "group:9"],
        hidden: false,
      },
      {
        ref: "auto",
        name: "自动选择",
        kind: "url-test",
        members: ["美西节点-故障（美西-LA01）", "美西节点-乙", "美西节点-正常"],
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

    const autoRow = [...mounted.container.querySelectorAll('[data-slot="inset-row"]')].find(
      (el) => el.querySelector("strong")?.textContent?.trim() === "自动选择",
    );
    assert.ok(autoRow, "应渲染自动选择行");
    assert.match(autoRow.textContent ?? "", /可用 2\/3 · 1 未知/, `自动选择组头应补充未知数量，实际：${autoRow.textContent}`);

    const toggleBtn = [...autoRow.querySelectorAll("button")].find((b) =>
      (b.textContent ?? "").includes("查看自动测速池"),
    );
    assert.ok(toggleBtn, "应有展开自动测速池按钮");
    dom.act(() => {
      toggleBtn.click();
    });

    const poolBadges = [...autoRow.querySelectorAll('[data-slot="badge"]')].filter((b) =>
      (b.textContent ?? "").includes("美西节点-"),
    );
    assert.equal(poolBadges.length, 3, "自动测速池应渲染 3 枚成员徽标");
    const [okBadge, unkBadge, downBadge] = poolBadges;
    assert.ok((okBadge.textContent ?? "").includes("美西节点-正常"));
    assert.ok((unkBadge.textContent ?? "").includes("美西节点-乙"), `未知徽标应含节点名，实际：${unkBadge.textContent}`);
    assert.ok((unkBadge.textContent ?? "").includes("（未知）"), `未知徽标应完整含（未知），实际：${unkBadge.textContent}`);
    assert.equal(countOccurrences(unkBadge.textContent ?? "", "未知"), 1, `未知徽标状态词应只出现一次，实际：${unkBadge.textContent}`);
    assert.ok((downBadge.textContent ?? "").includes("（不可用）"), "故障徽标必须完整含（不可用）");
    assert.ok((downBadge.textContent ?? "").includes("排在后面"), "故障徽标必须完整含排在后面");

    for (const badge of poolBadges) {
      const cls = badge.getAttribute("class") ?? "";
      assert.doesNotMatch(cls, /\btruncate\b/, `自动池徽标不得含 truncate: ${cls}`);
      assert.doesNotMatch(cls, /\bwhitespace-nowrap\b/, `自动池徽标不得含 whitespace-nowrap: ${cls}`);
    }
    assert.match(unkBadge.getAttribute("class") ?? "", /text-\[var\(--weir-warn-ink\)\]/, "自动池未知徽标应为琥珀色调");
    assert.match(downBadge.getAttribute("class") ?? "", /text-\[var\(--weir-bad-ink\)\]/, "自动池不可用徽标应为警示色调");

    const groupRow = mounted.container.querySelector('[data-object="proxy_group:1:9"]');
    assert.ok(groupRow, "应渲染 AI 专线行");
    assert.match(groupRow.textContent ?? "", /可用 2\/3 · 1 未知/, `AI 专线组头应补充未知数量，实际：${groupRow.textContent}`);

    const summaryPs = [...groupRow.querySelectorAll("p")].filter((p) =>
      (p.textContent ?? "").includes("美西节点-"),
    );
    assert.equal(summaryPs.length, 3, "AI 专线应渲染正常/未知/不可用 3 行摘要");
    const [okLine, unkLine, downLine] = summaryPs;
    assert.equal(countOccurrences(unkLine.textContent ?? "", "未知"), 1, `未知行状态词应只出现一次，实际：${unkLine.textContent}`);
    assert.equal(countOccurrences(downLine.textContent ?? "", "不可用"), 1, `不可用行状态词应只出现一次，实际：${downLine.textContent}`);
    assert.match(okLine.textContent ?? "", /美西节点-正常/);
    assert.match(unkLine.getAttribute("class") ?? "", /text-\[var\(--weir-warn-ink\)\]/, "AI 专线未知行应与自动池一致为琥珀色调");
    assert.match(downLine.getAttribute("class") ?? "", /text-\[var\(--weir-bad-ink\)\]/, "AI 专线不可用行应与自动池一致为警示色调");
  });
});

test("VX4-02: formatGroupAvailability 仅在 unknown > 0 时追加未知数量且不改可用分子口径", async () => {
  const { formatGroupAvailability } = await import("../src/lib/proxy-group-summary.ts");
  assert.equal(formatGroupAvailability(2, 3, 1), "可用 2/3 · 1 未知");
  assert.equal(formatGroupAvailability(2, 3, 0), "可用 2/3");
  assert.equal(formatGroupAvailability(2, 3), "可用 2/3");
  assert.equal(formatGroupAvailability(0, 2, 2), "可用 0/2 · 2 未知");
});

test("VX4-04: SubscriptionPreview 外层滚动容器支持横向滚动并移除逐行横线", async () => {
  const longYaml = [
    "proxy-groups:",
    "  - name: PROXY",
    "    type: select",
    "    proxies: [自动选择, AI 专线, 美西节点-正常, 美西节点-未知, 美西节点-故障（美西-LA01）, 日本节点-东京-备用线路-超长名称测试]",
  ].join("\n");
  const view = {
    user_id: 1,
    groups: [],
    lines: [],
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
    layout: [],
    presets: [],
    ranking: [],
    allow_chain: false,
    min_refresh: 30,
  };

  await withDom("http://localhost/proxy", 390, async ({ dom, h, createClient, wrap }) => {
    const { SubscriptionPreview } = await import("../src/components/proxy-preview.tsx");
    const client = createClient();
    client.setQueryData(["proxy-preview", view, "clash"], {
      body: longYaml,
      link_name: "默认",
      compatibility: [],
    });
    const mounted = dom.mount(
      wrap(
        client,
        "/proxy",
        true,
        h(SubscriptionPreview, { view, fmt: "clash", onFmtChange: () => {}, showFormatBar: true }),
      ),
    );
    const pre = mounted.container.querySelector("pre");
    assert.ok(pre, "应渲染 YAML <pre>");
    const root = pre.closest('[data-slot="scroll-area"]');
    assert.ok(root, "<pre> 应包在 ScrollArea 根容器内");
    assert.equal(root.getAttribute("data-orientation"), "both", "ScrollArea 应开启双向滚动");
    const rootCls = root.getAttribute("class") ?? "";
    assert.match(rootCls, /\bbg-none\b/, `预览框应移除 .weir-paper 的逐行横线背景，实际 class：${rootCls}`);
    const viewport = pre.closest('[data-slot="scroll-area-viewport"]');
    assert.ok(viewport, "<pre> 应包在 scroll-area-viewport 内");
    assert.equal(viewport.getAttribute("style")?.includes("overflow: scroll"), true, "视口应允许横向滚动");
    assert.match(viewport.getAttribute("class") ?? "", /\boverflow-x-auto\b/, "视口应声明 overflow-x-auto 类名");
    assert.equal(pre.textContent, longYaml);
  });
});

test("VX4-05: SubImpactPanel 在客户端列表上方显示准确总数，0 条时不显示", async () => {
  await withDom("http://localhost/proxy", 390, async ({ dom, h, createClient, wrap }) => {
    const { SubImpactPanel } = await import("../src/components/sub-impact.tsx");
    const client = createClient();
    const targets = ["clash", "singbox", "surge", "loon", "quanx", "egern", "shadowrocket"];
    const mounted = dom.mount(
      wrap(
        client,
        "/proxy",
        true,
        h(SubImpactPanel, {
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
                formats: targets.map((target) => ({ target, changed: true, check: "passed" })),
              },
            ],
          },
        }),
      ),
    );
    const countEl = mounted.container.querySelector('[data-slot="sub-impact-format-count"]');
    assert.ok(countEl, "应渲染客户端总数摘要行");
    assert.equal(countEl.textContent?.trim(), "共 7 个客户端");
    const rows = mounted.container.querySelectorAll('[data-slot="inset-row"]');
    assert.equal(rows.length, 7);

    mounted.unmount();
    const emptyMounted = dom.mount(
      wrap(
        client,
        "/proxy",
        true,
        h(SubImpactPanel, {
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
                formats: [],
              },
            ],
          },
        }),
      ),
    );
    assert.equal(
      emptyMounted.container.querySelector('[data-slot="sub-impact-format-count"]'),
      null,
      "0 个客户端时不应渲染总数摘要行",
    );
  });
});

test("VX4-06: Telegram 快捷操作说明拆成独立短句并用 whitespace-nowrap 防词中断行", async () => {
  await withDom("http://localhost/system?tab=notify", 390, async ({ dom, h, createClient, wrap }) => {
    const { NotifyCard } = await import("../src/components/system-settings.tsx");
    const client = createClient();
    client.setQueryData(["notify-settings"], {
      enabled: false,
      token_set: false,
      chat_id: "",
      api_base: "",
      interactive_enabled: false,
      admin_tg_user_ids: [],
    });
    const mounted = dom.mount(wrap(client, "/system?tab=notify", true, h(NotifyCard)));
    const text = mounted.container.textContent ?? "";
    assert.ok(text.includes("先开启上面的 Telegram 通知。"), "应保留前置提示");
    assert.doesNotMatch(text, /（仅出站长轮询/, "不应再使用易折断的长括注");
    const nowrapSpans = [...mounted.container.querySelectorAll("span.whitespace-nowrap")].map((el) => el.textContent);
    assert.ok(nowrapSpans.includes("仅出站长轮询"), "「仅出站长轮询」应包在 whitespace-nowrap 内");
    assert.ok(nowrapSpans.includes("不开放入站 Webhook"), "「不开放入站 Webhook」应包在 whitespace-nowrap 内");
  });
});

test("VX4-07: AppearancePanel 保存栏归属外观卡片内部且位于主题之后", async () => {
  await withDom("http://localhost/system?tab=me", 390, async ({ dom, h, createClient, wrap }) => {
    const { AppearancePanel } = await import("../src/components/appearance-panel.tsx");
    const client = createClient();
    const mounted = dom.mount(wrap(client, "/system?tab=me", true, h(AppearancePanel)));
    const card = mounted.container.querySelector('[data-slot="card"]');
    assert.ok(card, "AppearancePanel 应包在卡片容器内");
    const saveBar = card.querySelector('[data-slot="appearance-save-bar"]');
    assert.ok(saveBar, "保存栏应位于外观卡片内部");
    const cardText = card.textContent ?? "";
    const themeIdx = cardText.indexOf("主题");
    const saveIdx = cardText.indexOf("已保存到账号");
    assert.ok(themeIdx >= 0 && saveIdx > themeIdx, `保存栏应位于「主题」之后，实际 themeIdx=${themeIdx}, saveIdx=${saveIdx}`);
    assert.match(saveBar.getAttribute("class") ?? "", /\bborder-t\b/, "保存栏应有顶部分隔线");
  });
});

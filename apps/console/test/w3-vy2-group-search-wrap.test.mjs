import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { fileURLToPath } from "node:url";
import { registerHooks } from "node:module";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

const tooltipCalls = [];
globalThis.__w3Vy2TooltipCalls = tooltipCalls;

registerConsoleTsLoader();
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier === "@weir/ui" && !context.parentURL?.startsWith("spy:")) {
      return { url: "spy:weir-ui", shortCircuit: true };
    }
    return nextResolve(specifier, context);
  },
  load(url, context, nextLoad) {
    if (url === "spy:weir-ui") {
      return {
        format: "module",
        source: `
          import * as realUi from "@weir/ui";
          export * from "@weir/ui";
          export function Tooltip(props) {
            globalThis.__w3Vy2TooltipCalls.push({
              side: props.side ?? "right",
              align: props.align ?? "center",
              className: props.className ?? "",
              content: props.content,
            });
            return realUi.Tooltip(props);
          }
        `,
        shortCircuit: true,
      };
    }
    if (url.endsWith(".json")) {
      const json = fs.readFileSync(fileURLToPath(url), "utf8");
      return { format: "module", source: `export default ${json};`, shortCircuit: true };
    }
    const res = nextLoad(url, context);
    if (typeof res?.source === "string" && res.source.includes("import.meta.env.DEV")) {
      return {
        ...res,
        source: res.source.replaceAll("import.meta.env.DEV", "false"),
      };
    }
    return res;
  },
});

const { installDom } = await import("../../../packages/ui/test/dom-mount.mjs");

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
            h(ToastProvider, null, h(ConfirmProvider, null, h(TooltipProvider, { delay: 0 }, element))),
          ),
        ),
      );
    await run({ dom, React, h, createClient, wrap });
  } finally {
    for (const c of clients) c.clear();
    globalThis.fetch = prevFetch;
    dom.dispose();
  }
}

function makeProxyView() {
  const lines = [
    {
      ref: "node:1",
      name: "香港主力-VLESS",
      node_id: 1,
      gate_id: 10,
      gate_name: "香港-HK01",
      chained: false,
      gate_status: "online",
      health: "ok",
      available: true,
    },
    {
      ref: "node:2",
      name: "东京节点-未知",
      node_id: 2,
      gate_id: 11,
      gate_name: "东京-JP01",
      chained: false,
      gate_status: "unknown",
      health: "unknown",
      available: true,
    },
    {
      ref: "node:3",
      name: "美西节点-故障",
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
  return {
    user_id: 1,
    groups: [
      {
        group: {
          id: 9,
          name: "AI 专线",
          kind: "url-test",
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
        members: ["香港主力-VLESS", "东京节点-未知", "美西节点-故障"],
        member_refs: ["node:1", "node:2", "node:3"],
        hidden: false,
      },
    ],
    presets: [],
    ranking: [],
    allow_chain: false,
    min_refresh: 30,
  };
}

test("VY2-01/03/05: 390 宽下动态组与自动组标题不被压到 0、徽标容器允许换行、自动池徽标带 text-pretty", async () => {
  const view = makeProxyView();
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
    assert.ok(groupRow, "应渲染 AI 专线行");
    const groupLink = [...groupRow.querySelectorAll("a")].find((a) =>
      (a.textContent ?? "").includes("AI 专线"),
    );
    assert.ok(groupLink, "动态组应完整渲染组名「AI 专线」");
    const groupLinkCls = groupLink.getAttribute("class") ?? "";
    assert.doesNotMatch(groupLinkCls, /\btruncate\b/, `组名链接不得带 truncate 压扁至不可读，实际：${groupLinkCls}`);

    const dynAvailBadge = [...groupRow.querySelectorAll('[data-slot="badge"]')].find((b) =>
      (b.textContent ?? "").includes("可用 2/3 · 1 未知"),
    );
    assert.ok(dynAvailBadge, "动态组应渲染可用徽标");
    assert.match(
      dynAvailBadge.parentElement?.getAttribute("class") ?? "",
      /\bflex-wrap\b/,
      `动态组组名与可用徽标容器必须允许换行，实际：${dynAvailBadge.parentElement?.getAttribute("class")}`,
    );

    const autoRow = [...mounted.container.querySelectorAll('[data-slot="inset-row"]')].find(
      (el) => el.querySelector("strong")?.textContent?.trim() === "自动选择",
    );
    assert.ok(autoRow, "应渲染自动选择行");
    const autoName = autoRow.querySelector("strong");
    assert.equal(autoName?.textContent?.trim(), "自动选择");
    assert.doesNotMatch(autoName?.getAttribute("class") ?? "", /\btruncate\b/, "自动选择标题不得带 truncate");

    const autoAvailBadge = [...autoRow.querySelectorAll('[data-slot="badge"]')].find((b) =>
      (b.textContent ?? "").includes("可用 2/3 · 1 未知"),
    );
    assert.ok(autoAvailBadge, "自动选择组应渲染可用徽标");
    assert.match(
      autoAvailBadge.parentElement?.getAttribute("class") ?? "",
      /\bflex-wrap\b/,
      `自动选择组名与可用徽标容器必须允许换行，实际：${autoAvailBadge.parentElement?.getAttribute("class")}`,
    );

    const toggleBtn = [...autoRow.querySelectorAll("button")].find((b) =>
      (b.textContent ?? "").includes("查看自动测速池"),
    );
    assert.ok(toggleBtn, "应有展开自动测速池按钮");
    dom.act(() => {
      toggleBtn.click();
    });
    const poolBadges = [...autoRow.querySelectorAll('[data-slot="badge"]')].filter((b) =>
      (b.textContent ?? "").includes("节点-") || (b.textContent ?? "").includes("香港主力-"),
    );
    assert.equal(poolBadges.length, 3, "自动测速池应渲染 3 枚成员徽标");
    for (const badge of poolBadges) {
      assert.match(
        badge.getAttribute("class") ?? "",
        /\btext-pretty\b/,
        `自动池徽标应带 text-pretty 避免孤字换行，实际：${badge.getAttribute("class")}`,
      );
    }
  });
});

test("VY2-02: 设置项映射到命令面板条目时比对路径去掉查询串与锚点，保留完整跳转目标", async () => {
  const { mapSystemSettingToEntry, routePathname } = await import("../src/lib/command-settings.ts");
  const { navigation, systemSections, systemSettingItems } = await import("../src/shell/navigation.ts");
  const fallbackIcon = { name: "Settings2" };

  assert.equal(routePathname("/linkmap?anchor=geoip"), "/linkmap");
  assert.equal(routePathname("/linkmap#geoip"), "/linkmap");
  assert.equal(routePathname("/linkmap?view=map#geoip"), "/linkmap");
  assert.equal(routePathname("/system"), "/system");

  const geoSetting = systemSettingItems.find((s) => s.key === "geoip");
  assert.ok(geoSetting, "navigation.ts 应含 geoip 设置项");
  const geoEntry = mapSystemSettingToEntry(geoSetting, navigation, systemSections, fallbackIcon);
  const linkmapNav = navigation.find((n) => n.path === "/linkmap");
  assert.ok(linkmapNav, "navigation.ts 应含 /linkmap 导航项");
  assert.equal(geoEntry.group, "关系视图");
  assert.equal(geoEntry.hint, "国家数据状态与刷新");
  assert.equal(geoEntry.to, "/linkmap?anchor=geoip");
  assert.equal(geoEntry.icon, linkmapNav.icon);

  const hashEntry = mapSystemSettingToEntry(
    { ...geoSetting, to: "/linkmap#geoip" },
    navigation,
    systemSections,
    fallbackIcon,
  );
  assert.equal(hashEntry.group, "关系视图");
  assert.equal(hashEntry.to, "/linkmap#geoip");

  const backupSetting = systemSettingItems.find((s) => s.key === "backup");
  assert.ok(backupSetting, "navigation.ts 应含 backup 设置项");
  const backupEntry = mapSystemSettingToEntry(backupSetting, navigation, systemSections, fallbackIcon);
  assert.equal(backupEntry.group, "系统设置");
  assert.equal(backupEntry.hint, "数据与运维");
  assert.equal(backupEntry.icon, fallbackIcon);
});

test("W5-E: 命令面板按 gemini、anthropic 等多协议关键词能搜到判断模型设置项", async () => {
  const { mapSystemSettingToEntry } = await import("../src/lib/command-settings.ts");
  const { navigation, systemSections, systemSettingItems } = await import("../src/shell/navigation.ts");
  const fallbackIcon = { name: "Settings2" };

  const judgeSetting = systemSettingItems.find((s) => s.key === "judge");
  assert.ok(judgeSetting, "navigation.ts 应含 judge 设置项");
  assert.equal(
    judgeSetting.description,
    "OpenAI、Anthropic、Gemini 或兼容中转站：协议、接口地址、API Key、模型与试判",
  );
  assert.doesNotMatch(judgeSetting.description, /OpenAI 兼容/);

  const entry = mapSystemSettingToEntry(judgeSetting, navigation, systemSections, fallbackIcon);
  const haystack = entry.matchText.toLowerCase();
  for (const term of ["gemini", "anthropic", "claude", "responses", "协议", "拉取模型"]) {
    assert.ok(
      haystack.includes(term.toLowerCase()),
      `命令面板 matchText 应命中关键词 "${term}"，实际：${entry.matchText}`,
    );
  }
});

test("VY2-04: 预览区复用的 buildTabsMaskImage 左右渐隐对称且无重复 scrollFadeMask", async () => {
  const { buildTabsMaskImage } = await import("@weir/ui");
  assert.equal(buildTabsMaskImage({ left: false, right: false }), undefined);
  assert.match(buildTabsMaskImage({ left: true, right: false }), /transparent 0px.*black 100%/);
  assert.match(buildTabsMaskImage({ left: false, right: true }), /black 0px.*transparent 100%/);
  assert.match(buildTabsMaskImage({ left: true, right: true }), /transparent 0px.*transparent 100%/);
});

test("VY2-05: GeoDataAlert 告警文字带 break-keep 与 overflow-wrap:anywhere 且保留原文", async () => {
  const manifestErr = "城市库缺分发文件；ASN 库缺分发文件";
  const dbErr = "定位库文件缺失";
  await withDom("http://localhost/linkmap", 390, async ({ dom, h, createClient, wrap }) => {
    const { GeoDataAlert } = await import("../src/components/geo-data-status.tsx");
    const client = createClient();
    const mounted = dom.mount(
      wrap(
        client,
        "/linkmap",
        true,
        h(GeoDataAlert, {
          geo: { ready: false, manifest_ready: false, error: dbErr, manifest_error: manifestErr },
          admin: true,
          isDemo: false,
          refreshing: false,
          onRefresh: () => {},
        }),
      ),
    );
    const spans = [...mounted.container.querySelectorAll("span")].filter((el) =>
      (el.textContent ?? "").includes("未就绪："),
    );
    assert.equal(spans.length, 2, `应渲染两条告警文字 span，实际 ${spans.length}`);
    for (const span of spans) {
      const cls = span.getAttribute("class") ?? "";
      assert.match(cls, /\bbreak-keep\b/, `告警文字应带 break-keep，实际：${cls}`);
      assert.match(cls, /\[overflow-wrap:anywhere\]/, `告警文字应带 overflow-wrap:anywhere 兜底，实际：${cls}`);
    }
    assert.ok((spans[0].textContent ?? "").includes(dbErr));
    assert.ok((spans[1].textContent ?? "").includes(manifestErr));
  });
});

test("VY2-06: LiveStatusPill 气泡括注包在 whitespace-nowrap 内且放宽最大宽度", async () => {
  tooltipCalls.length = 0;
  const { setLastLiveEventAt, setLive } = await import("../src/lib/live.ts");
  await withDom("http://localhost/linkmap", 1440, async ({ dom, h, createClient, wrap }) => {
    const { LiveStatusPill } = await import("../src/components/topbar-status.tsx");
    const client = createClient();
    const now = Date.now();
    setLive(true);
    setLastLiveEventAt(now);
    const mounted = dom.mount(wrap(client, "/linkmap", true, h(LiveStatusPill, { dataUpdatedAt: now })));
    try {
      const call = tooltipCalls.at(-1);
      assert.ok(call, "应渲染 Tooltip");
      assert.equal(call.side, "bottom");
      assert.equal(call.align, "end");
      assert.match(call.className, /(?:^|\s)max-w-\[333px\](?:\s|$)/, `气泡应放宽最大宽度避免孤短第二行，实际：${call.className}`);

      const contentMounted = dom.mount(h("div", null, call.content));
      try {
        const nowrap = [...contentMounted.container.querySelectorAll("span.whitespace-nowrap")].map((el) => el.textContent);
        assert.ok(nowrap.includes("（<30 秒）"), `括注「（<30 秒）」应包在 whitespace-nowrap 内，实际：${JSON.stringify(nowrap)}`);
      } finally {
        contentMounted.unmount();
      }
      const pill = mounted.container.querySelector('[data-slot="live-status"]');
      assert.equal(pill?.getAttribute("title"), "控制台事件流已连接，数据实时同步中（<30 秒）");
    } finally {
      mounted.unmount();
      setLive(false);
    }
  });
});

test("VY2-07: Telegram 快捷操作开启态说明的关键短语包在 whitespace-nowrap 内", async () => {
  await withDom("http://localhost/system?tab=notify", 390, async ({ dom, h, createClient, wrap }) => {
    const { NotifyCard } = await import("../src/components/system-settings.tsx");
    const client = createClient();
    client.setQueryData(["notify-settings"], {
      enabled: true,
      bot_token: "",
      token_set: true,
      chat_id: "12345",
      api_base: "https://api.telegram.org",
      interactive_enabled: false,
      admin_tg_user_ids: [],
    });
    const mounted = dom.mount(wrap(client, "/system?tab=notify", true, h(NotifyCard)));
    const text = mounted.container.textContent ?? "";
    assert.ok(
      text.includes("通过出站长轮询向 Telegram 拉取按钮点击，不开放入站 Webhook；支持在消息中直接点按快捷处置按钮。"),
      `开启态说明全文应保持不变，实际：${text}`,
    );
    const nowrapSpans = [...mounted.container.querySelectorAll("span.whitespace-nowrap")].map((el) => el.textContent);
    for (const phrase of ["出站长轮询", "不开放入站 Webhook", "快捷处置按钮"]) {
      assert.ok(nowrapSpans.includes(phrase), `开启态关键短语「${phrase}」应包在 whitespace-nowrap 内`);
    }
  });
});

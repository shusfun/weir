import { test } from "node:test";
import assert from "node:assert/strict";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

function makeGate(overrides = {}) {
  return {
    id: 1,
    name: "新加坡-SG01",
    status: "active",
    online: true,
    ...overrides,
  };
}

function makeNode(id, overrides = {}) {
  return {
    id,
    gate_id: 1,
    gate_name: "新加坡-SG01",
    name: `node-${id}`,
    display_name: `狮城节点-${id}`,
    protocol: "shadowsocks",
    security: "reality",
    port: 8388,
    enabled: true,
    object_state: {
      status: "ok",
      label: "在线",
      reason: "",
    },
    ...overrides,
  };
}

async function withProviders({ url, width = 1440, fetchImpl }, render) {
  const prevFetch = globalThis.fetch;
  globalThis.fetch =
    fetchImpl ??
    (async () =>
      new Response(JSON.stringify({ items: [], buckets_from: null }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }));
  const dom = installDom({ url: `http://localhost${url}`, width, height: 900 });
  let client;
  try {
    const React = (await import("react")).default;
    const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
    const { MemoryRouter } = await import("react-router-dom");
    const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
    const { RoleProvider } = await import("../src/lib/role.tsx");
    const h = React.createElement;
    client = new QueryClient({
      defaultOptions: {
        queries: { retry: false, staleTime: Infinity, gcTime: Infinity, refetchOnMount: false },
        mutations: { gcTime: Infinity },
      },
    });
    const node = await render({ h });
    const mounted = dom.mount(
      h(
        MemoryRouter,
        { initialEntries: [url] },
        h(
          RoleProvider,
          { admin: true },
          h(
            QueryClientProvider,
            { client },
            h(
              ToastProvider,
              null,
              h(ConfirmProvider, null, h(TooltipProvider, null, node)),
            ),
          ),
        ),
      ),
    );
    return {
      container: mounted.container,
      dom,
      waitFor: async (pred, label = "condition") => {
        const deadline = Date.now() + 2000;
        while (Date.now() < deadline) {
          if (pred(mounted.container)) return;
          await dom.act(async () => {
            await new Promise((r) => setImmediate(r));
          });
        }
        throw new Error(`Timed out waiting for ${label}; text=${mounted.container.textContent?.slice(0, 200)}`);
      },
      cleanup: async () => {
        await client.cancelQueries();
        mounted.unmount();
        client.clear();
        await new Promise((r) => setImmediate(r));
        globalThis.fetch = prevFetch;
        dom.dispose();
      },
    };
  } catch (err) {
    client?.clear();
    globalThis.fetch = prevFetch;
    dom.dispose();
    throw err;
  }
}

test("W3-VA5-A-01 & A-02: 桌面用量列不折行、窄屏副文可折行，原因副文带 text-pretty", async () => {
  const gates = [makeGate({ id: 1, name: "美西-LA01", online: true })];
  const nodes = [
    makeNode(101, {
      gate_id: 1,
      gate_name: "美西-LA01",
      display_name: "美西节点-Failed",
      object_state: {
        status: "failed",
        reason: "最新配置应用失败，请查看回执原因",
        gate_block: "failed",
      },
      usage: { known: false, bytes: 0, users: 0, days: 7 },
    }),
    makeNode(102, {
      gate_id: 1,
      gate_name: "美西-LA01",
      display_name: "用量节点-Known",
      usage: { known: true, bytes: 1024 * 1024 * 5, users: 3, days: 7, observed_at: "2026-12-30T12:00:00Z" },
    }),
    makeNode(103, {
      gate_id: 1,
      gate_name: "美西-LA01",
      display_name: "报错节点-Error",
      usage_error: "用量读取失败",
    }),
  ];

  const env = await withProviders({ url: "/gates", width: 1440 }, async ({ h }) => {
    const { GateNodeTable } = await import("../src/components/gate-node-table.tsx");
    return h(GateNodeTable, { gates, nodes, openNode: () => {}, admin: true });
  });
  try {
    const tr = env.container.querySelector('tbody tr[data-object="node:101"]');
    assert.ok(tr, "应渲染节点 101");
    const tds = tr.querySelectorAll("td");
    const mobileBlock = tds[1].querySelector("div.sm\\:hidden");
    const desktopUsageTd = tds[3];
    assert.ok(mobileBlock, "应渲染窄屏副文区");
    assert.match(desktopUsageTd.getAttribute("class") ?? "", /\bsm:table-cell\b/);

    const desktopUsageSpan = [...desktopUsageTd.querySelectorAll("span")].find(
      (el) => (el.textContent ?? "").trim() === "尚无用量上报",
    );
    const mobileUsageSpan = [...mobileBlock.querySelectorAll("span")].find(
      (el) => (el.textContent ?? "").trim() === "尚无用量上报",
    );
    assert.ok(desktopUsageSpan, "桌面用量列应完整包含「尚无用量上报」");
    assert.ok(mobileUsageSpan, "窄屏副文区应完整包含「尚无用量上报」");
    assert.match(
      desktopUsageSpan.getAttribute("class") ?? "",
      /\bwhitespace-nowrap\b/,
      "桌面用量列文字应带 whitespace-nowrap",
    );
    assert.doesNotMatch(
      mobileUsageSpan.getAttribute("class") ?? "",
      /\bwhitespace-nowrap\b/,
      "窄屏 compact 用量文字不应带 whitespace-nowrap",
    );

    const trErr = env.container.querySelector('tbody tr[data-object="node:103"]');
    const desktopErr = trErr.querySelectorAll("td")[3].querySelector("span");
    const mobileErr = trErr.querySelectorAll("td")[1].querySelector("div.sm\\:hidden span.text-meta");
    assert.match(desktopErr.getAttribute("class") ?? "", /\bwhitespace-nowrap\b/);
    assert.doesNotMatch(mobileErr.getAttribute("class") ?? "", /\bwhitespace-nowrap\b/);

    const trKnown = env.container.querySelector('tbody tr[data-object="node:102"]');
    const desktopDetail = trKnown.querySelectorAll("td")[3].querySelector("small");
    const mobileDetail = trKnown.querySelectorAll("td")[1].querySelector("div.sm\\:hidden span.text-fine");
    assert.match(desktopDetail.getAttribute("class") ?? "", /\bwhitespace-nowrap\b/);
    assert.doesNotMatch(mobileDetail.getAttribute("class") ?? "", /\bwhitespace-nowrap\b/);

    // W3-VA5-A-02: 原因副文带 text-pretty
    const desktopReason = tds[4].querySelector("small");
    const mobileReason = mobileBlock.querySelector("small");
    assert.ok(desktopReason, "应渲染桌面原因副文");
    assert.ok(mobileReason, "应渲染窄屏原因副文");
    assert.match(
      desktopReason.getAttribute("class") ?? "",
      /\btext-pretty\b/,
      "桌面原因副文应带 text-pretty 避免孤字",
    );
    assert.match(
      mobileReason.getAttribute("class") ?? "",
      /\btext-pretty\b/,
      "窄屏原因副文应带 text-pretty 避免孤字",
    );
  } finally {
    await env.cleanup();
  }
});

test("W3-VA5-A-03: 节点元信息每段为独立不可拆元素，且分隔符「·」不作首字符", async () => {
  const gates = [makeGate({ id: 1, name: "新加坡-SG01", provider_name: "Vultr", online: true })];
  const nodes = [
    makeNode(201, {
      gate_id: 1,
      gate_name: "新加坡-SG01",
      protocol: "shadowsocks2022",
      security: "reality",
      port: 8388,
      display_name: "狮城节点-Revoked",
    }),
  ];

  const env = await withProviders({ url: "/gates", width: 390 }, async ({ h }) => {
    const { GateNodeTable } = await import("../src/components/gate-node-table.tsx");
    return h(GateNodeTable, { gates, nodes, openNode: () => {}, admin: true });
  });
  try {
    const tr = env.container.querySelector('tbody tr[data-object="node:201"]');
    assert.ok(tr, "应渲染节点 201");
    const metaSmall = tr.querySelectorAll("td")[1].querySelector("div > small");
    assert.ok(metaSmall, "应渲染元信息行");

    const parts = [...metaSmall.querySelectorAll(":scope > [data-meta-part]")];
    assert.ok(parts.length >= 4, `元信息应拆为独立段元素（至少 4 段），实际 ${parts.length}`);
    for (const part of parts) {
      const cls = part.getAttribute("class") ?? "";
      assert.match(cls, /\bwhitespace-nowrap\b/, `元信息段「${part.textContent}」应带 whitespace-nowrap`);
      const text = (part.textContent ?? "").trim();
      assert.ok(text.length > 0, "元信息段不应为空");
      assert.ok(!text.startsWith("·"), `元信息段「${text}」不得以「·」开头`);
    }
    const allDescendants = [...metaSmall.querySelectorAll("*")];
    for (const el of allDescendants) {
      const text = (el.textContent ?? "").trim();
      assert.ok(!text.startsWith("·"), `元信息子元素「${text}」不得以「·」开头`);
    }
    assert.ok(parts[parts.length - 1].textContent.trim().endsWith("Vultr"));
    assert.ok(!parts[parts.length - 1].textContent.trim().endsWith("·"), "最后一段末尾不应带分隔符");
    assert.ok(
      parts.some((p) => p.textContent.includes("新加坡-SG01")),
      "应包含完整「新加坡-SG01」段",
    );
  } finally {
    await env.cleanup();
  }
});

test("W3-VA5-B-01: exitStateBadgeMeta 中心实测失败返回 bad 色调，仅中心测通保持原色调", async () => {
  const { exitStateBadgeMeta } = await import("../src/lib/exit-probe-summary.ts");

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
  assert.deepEqual(exitStateBadgeMeta(centerFailedExit, "未知", "unknown"), {
    label: "中心实测未通过",
    tone: "bad",
  });

  const centerPassedExit = {
    ...centerFailedExit,
    id: 2,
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
  assert.deepEqual(exitStateBadgeMeta(centerPassedExit, "仅中心测通", "warn"), {
    label: "仅中心测通",
    tone: "warn",
  });
  assert.deepEqual(exitStateBadgeMeta(centerPassedExit, "未知", "unknown"), {
    label: "VPS 实测未知",
    tone: "neutral",
  });
});

test("W3-VA5-B-05: 落地卡片「引用 VPS」行健康条旁显示「24h 健康」字段标签且数据缺失显「未知」", async () => {
  const exitItem = {
    id: 11,
    kind: "socks5",
    enabled: true,
    owner_user_id: null,
    tag: "exit-11",
    label: "SOCKS5",
    address: "198.51.100.66",
    port: 1080,
    remark: "阿姆斯特丹备用落地",
    references: [],
    uses: [],
    probes: [],
    object_state: { status: "unknown", reason: "尚未在 VPS 上使用，也没有实测", next: [] },
  };
  const mockFetch = async (input) => {
    const raw = typeof input === "string" ? input : input.url;
    const url = new URL(raw, "http://localhost");
    if (url.pathname.endsWith("/admin/exits")) {
      return new Response(
        JSON.stringify({
          kinds: [{ kind: "socks5", label: "SOCKS5" }],
          items: [exitItem],
          directory: [
            {
              key: "exit-11",
              owner_user_id: null,
              kind: "socks5",
              conflict: false,
              deployments: [exitItem],
            },
          ],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    if (url.pathname.endsWith("/objects/health")) {
      return new Response(JSON.stringify({ items: [], buckets_from: null }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    return new Response(JSON.stringify({ items: [] }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  };

  const env = await withProviders({ url: "/exits", width: 1440, fetchImpl: mockFetch }, async ({ h }) => {
    const { ProxiesPage } = await import("../src/pages/exits.tsx");
    return h(ProxiesPage);
  });
  try {
    await env.waitFor((c) => Boolean(c.querySelector('[data-object="exit:11"]')), "exit:11 row");
    const row = env.container.querySelector('[data-object="exit:11"]');
    assert.ok(row, "应渲染落地卡片 exit:11");
    const strip = row.querySelector('[data-slot="health-strip"]');
    assert.ok(strip, "应渲染 HealthStrip");
    assert.match(strip.textContent ?? "", /未知/, "数据缺失时仍应显示「未知」");
    const labelContainer = strip.parentElement;
    assert.ok(labelContainer, "HealthStrip 应有带标签的父容器");
    assert.match(
      labelContainer.textContent ?? "",
      /24h\s*健康/,
      `健康条旁应显示「24h 健康」字段标签，实际文本：${labelContainer.textContent}`,
    );
  } finally {
    await env.cleanup();
  }
});

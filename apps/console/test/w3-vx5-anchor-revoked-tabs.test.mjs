import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { fileURLToPath } from "node:url";
import { registerHooks } from "node:module";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();
registerHooks({
  load(url, context, nextLoad) {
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
const { observeSearchAnchor, SEARCH_ANCHOR_HIGHLIGHT_MS, SEARCH_ANCHOR_CLASS, SEARCH_ANCHOR_HIGHLIGHT_ATTR } =
  await import("../src/lib/search-anchor.ts");
const { nodeStatus } = await import("../src/lib/core.ts");
const { GATE_BLOCK_META } = await import("../src/lib/gate-block.ts");

async function loadUiDeps() {
  const React = (await import("react")).default;
  const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
  const { MemoryRouter } = await import("react-router-dom");
  const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
  const { RoleProvider } = await import("../src/lib/role.tsx");
  const { GeoDataStatus } = await import("../src/components/geo-data-status.tsx");
  const { GateDetail } = await import("../src/components/gate-detail.tsx");
  const h = React.createElement;
  const makeClient = (setup) => {
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false, staleTime: Infinity, gcTime: Infinity, refetchOnMount: false, enabled: false },
        mutations: { gcTime: Infinity },
      },
    });
    setup?.(client);
    return client;
  };
  const wrap = (client, element, { initialEntries = ["/"] } = {}) =>
    h(
      MemoryRouter,
      { initialEntries },
      h(
        RoleProvider,
        { admin: true },
        h(
          QueryClientProvider,
          { client },
          h(ToastProvider, null, h(ConfirmProvider, null, h(TooltipProvider, { delay: 0 }, element))),
        ),
      ),
    );
  return { React, StrictMode: React.StrictMode, h, GeoDataStatus, GateDetail, makeClient, wrap };
}

function stubHighlightTimers(win) {
  const origSet = win.setTimeout.bind(win);
  const origClear = win.clearTimeout.bind(win);
  const timers = [];
  let nextId = 1;
  win.setTimeout = (fn, ms) => {
    if (ms === SEARCH_ANCHOR_HIGHLIGHT_MS) {
      const entry = { id: nextId++, fn, ms, cleared: false, fired: false };
      timers.push(entry);
      return entry.id;
    }
    return origSet(fn, ms);
  };
  win.clearTimeout = (id) => {
    const entry = timers.find((t) => t.id === id);
    if (entry) {
      entry.cleared = true;
      return;
    }
    origClear(id);
  };
  return {
    timers,
    restore() {
      win.setTimeout = origSet;
      win.clearTimeout = origClear;
    },
  };
}

test("VX5-1: StrictMode 双重挂载 GeoDataStatus 时保留搜索锚点高亮，1.5s 后移除并清空 URL 参数", async () => {
  const dom = installDom({ width: 1440, height: 900, url: "http://localhost/linkmap?anchor=geoip" });
  const { StrictMode, h, GeoDataStatus, makeClient, wrap } = await loadUiDeps();
  const clock = stubHighlightTimers(dom.window);
  const scrollCalls = [];
  const origScroll = dom.window.HTMLElement.prototype.scrollIntoView;
  dom.window.HTMLElement.prototype.scrollIntoView = function (args) {
    scrollCalls.push(args);
  };

  const client = makeClient();
  let mounted;
  try {
    mounted = dom.mount(
      h(
        StrictMode,
        null,
        wrap(
          client,
          h(GeoDataStatus, {
            geo: { ready: true, manifest_ready: true },
            admin: true,
            isDemo: false,
            refreshing: false,
            onRefresh: () => {},
          }),
          { initialEntries: ["/linkmap?anchor=geoip"] },
        ),
      ),
    );
    const target = mounted.container.querySelector('[data-search-anchor="geoip"]');
    assert.ok(target, "应渲染 GeoDataStatus 目标元素");
    assert.equal(
      target.getAttribute(SEARCH_ANCHOR_HIGHLIGHT_ATTR),
      "true",
      "StrictMode 挂载 → 清理 → 再挂载后，目标元素仍应带高亮标记",
    );
    assert.equal(
      target.classList.contains(SEARCH_ANCHOR_CLASS),
      true,
      "StrictMode 再挂载后目标元素仍应带高亮类名",
    );
    assert.equal(scrollCalls.length, 1, "同一锚点只应滚动一次");
    assert.equal(
      new URL(dom.window.location.href).searchParams.has("anchor"),
      false,
      "URL 中应已移除 ?anchor= 参数",
    );

    const activeTimers = clock.timers.filter((t) => !t.cleared);
    assert.equal(activeTimers.length, 1, "应存在一个有效的 1.5s 高亮清除计时器");
    assert.equal(activeTimers[0].ms, 1500);

    dom.act(() => {
      activeTimers[0].fn();
      activeTimers[0].fired = true;
    });
    assert.equal(target.getAttribute(SEARCH_ANCHOR_HIGHLIGHT_ATTR), null, "1.5s 到期后应移除高亮标记");
    assert.equal(target.classList.contains(SEARCH_ANCHOR_CLASS), false, "1.5s 到期后应移除高亮类名");
    assert.equal(
      new URL(dom.window.location.href).searchParams.has("anchor"),
      false,
      "最终 URL 不应保留 anchor 参数",
    );
  } finally {
    mounted?.unmount();
    client.clear();
    dom.window.HTMLElement.prototype.scrollIntoView = origScroll;
    clock.restore();
    dom.dispose();
  }
});

test("VX5-1b: observeSearchAnchor 重复调用不丢高亮、尊重 lite 档并支持同页重新触发重置计时器", () => {
  const dom = installDom({ width: 1280, height: 800, url: "http://localhost/linkmap?anchor=geoip&view=map" });
  const clock = stubHighlightTimers(dom.window);
  const scrollCalls = [];
  try {
    dom.document.documentElement.setAttribute("data-motion", "lite");
    const el = dom.document.createElement("div");
    el.setAttribute("data-search-anchor", "geoip");
    el.scrollIntoView = (args) => scrollCalls.push(args);
    dom.document.body.appendChild(el);

    const cleanup1 = observeSearchAnchor("geoip", { doc: dom.document });
    cleanup1();
    const cleanup2 = observeSearchAnchor("geoip", { doc: dom.document });

    assert.equal(el.getAttribute(SEARCH_ANCHOR_HIGHLIGHT_ATTR), "true", "清理并再次调用后仍应保留高亮");
    assert.equal(el.classList.contains(SEARCH_ANCHOR_CLASS), true);
    assert.equal(scrollCalls.length, 1);
    assert.equal(scrollCalls[0].behavior, "auto", "省电档 data-motion=lite 下滚动应为 auto");
    assert.equal(dom.window.location.search, "?view=map", "只应删掉 anchor 参数，保留其他查询参数");

    // 模拟同页再次跳到 #geoip，旧计时器应被取消，高亮仅由新计时器收尾
    dom.window.history.replaceState(null, "", "/linkmap?view=map#geoip");
    dom.window.dispatchEvent(new dom.window.Event("hashchange"));
    assert.equal(clock.timers.length, 2, "重新触发应新建计时器");
    assert.equal(clock.timers[0].cleared, true, "旧计时器应被取消");
    assert.equal(clock.timers[1].cleared, false, "新计时器应保持有效");

    // 旧计时器即使误触发也不应清掉新高亮
    clock.timers[0].fn();
    assert.equal(el.getAttribute(SEARCH_ANCHOR_HIGHLIGHT_ATTR), "true");

    clock.timers[1].fn();
    assert.equal(el.getAttribute(SEARCH_ANCHOR_HIGHLIGHT_ATTR), null);
    assert.equal(el.classList.contains(SEARCH_ANCHOR_CLASS), false);

    cleanup2();
  } finally {
    clock.restore();
    dom.dispose();
  }
});

test("VX5-2: nodeStatus 在 VPS 已撤销且节点无 reason 时复用 GATE_BLOCK_META.revoked.defaultReason", () => {
  const revokedGate = { id: 10, status: "revoked", online: false };
  const nodeNoReason = { id: 1, enabled: true, object_state: { status: "ok", label: "可用", reason: "" } };
  const nodeUndefReason = { id: 2, enabled: true };
  const nodeWithReason = {
    id: 3,
    enabled: true,
    object_state: { status: "revoked", label: "已撤销", reason: "管理员手动撤销令牌" },
  };

  const [label1, tone1, reason1] = nodeStatus(nodeNoReason, revokedGate);
  assert.equal(label1, GATE_BLOCK_META.revoked.label);
  assert.equal(tone1, GATE_BLOCK_META.revoked.tone);
  assert.equal(reason1, GATE_BLOCK_META.revoked.defaultReason);

  const [, , reason2] = nodeStatus(nodeUndefReason, revokedGate);
  assert.equal(reason2, GATE_BLOCK_META.revoked.defaultReason);

  const [, , reason3] = nodeStatus(nodeWithReason, revokedGate);
  assert.equal(reason3, "管理员手动撤销令牌");
});

test("VX5-3: GateDetail 抽屉页签切到末项后 TabsList 带左侧溢出渐隐，外层无独立 border-b 硬边", async () => {
  const gate = {
    id: 7,
    name: "hk-sheet-gate",
    status: "active",
    online: true,
    public_host: "hk.example.com",
    arch: "amd64",
    version: "v0.17.4",
    last_seen_at: "2026-12-30T10:00:00Z",
    object_state: { status: "ok", label: "在线", reason: "" },
    kernel_events: [],
  };

  const dom = installDom({ url: "http://localhost/gates?gate=7&detail_tab=overview", width: 390, height: 844 });
  const { h, GateDetail, makeClient, wrap } = await loadUiDeps();
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () =>
    new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
  const client = makeClient((c) => {
    c.setQueryData(["me"], { id: 1, email: "admin@example.com", role: "admin" });
    c.setQueryData(["judge"], { enabled: false });
    c.setQueryData(["kernels"], {});
    c.setQueryData(["gates"], [gate]);
    c.setQueryData(["nodes"], []);
    c.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
    c.setQueryData(["cloudflare-settings"], { enabled: false, token_set: false, managed_records: {} });
    c.setQueryData(["scenario-advisor"], null);
  });

  let mounted;
  try {
    mounted = dom.mount(
      wrap(
        client,
        h(GateDetail, {
          gate,
          nodes: [],
          allGates: [gate],
          layout: "sheet",
          close: () => {},
          changed: () => {},
        }),
        { initialEntries: ["/gates?gate=7&detail_tab=overview"] },
      ),
    );

    const list = dom.document.querySelector('[data-slot="tabs-list"]');
    assert.ok(list, "应渲染 GateDetail 抽屉页签 TabsList");
    const wrapper = list.parentElement;
    assert.ok(wrapper, "TabsList 应有外层 sticky 容器");
    assert.equal(
      wrapper.classList.contains("border-b"),
      false,
      `外层容器不应有独立 border-b 硬边，实际类名：${wrapper.className}`,
    );
    assert.equal(
      list.classList.contains("shadow-none"),
      false,
      `TabsList 不应屏蔽自身遮罩内底线阴影，实际类名：${list.className}`,
    );

    const tabs = Array.from(list.querySelectorAll('[role="tab"]'));
    assert.ok(tabs.length >= 2, "应存在多个详情页签");
    const lastTab = tabs[tabs.length - 1];

    let fakeScrollLeft = 0;
    Object.defineProperty(list, "clientWidth", { configurable: true, get: () => 300 });
    Object.defineProperty(list, "scrollWidth", { configurable: true, get: () => 720 });
    Object.defineProperty(list, "scrollLeft", {
      configurable: true,
      get: () => fakeScrollLeft,
      set: (v) => {
        fakeScrollLeft = v;
      },
    });
    lastTab.scrollIntoView = () => {
      fakeScrollLeft = 420;
    };

    dom.act(() => {
      lastTab.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true }));
    });
    await dom.act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 30));
    });

    assert.equal(lastTab.getAttribute("aria-selected"), "true", "点击后应选中最后一个页签");
    assert.equal(
      list.getAttribute("data-overflow-left"),
      "true",
      "切到最后一个页签后 TabsList 应带 data-overflow-left=true",
    );
  } finally {
    await dom.act(async () => {
      await Promise.resolve();
    });
    mounted?.unmount();
    client.clear();
    globalThis.fetch = prevFetch;
    dom.dispose();
  }
});

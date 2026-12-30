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

const React = (await import("react")).default;
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
const { installDom } = await import("../../../packages/ui/test/dom-mount.mjs");
const { RoleProvider } = await import("../src/lib/role.tsx");
const { setLastLiveEventAt, setLive } = await import("../src/lib/live.ts");
const { DshWindow } = await import("../src/components/dsh.tsx");
const { GeoDataStatus } = await import("../src/components/geo-data-status.tsx");
const { systemSettingItems } = await import("../src/shell/navigation.ts");

const h = React.createElement;

function wrap(client, element, { initialEntries = ["/"] } = {}) {
  return h(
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
}

function makeClient(setup) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity, refetchOnMount: false, enabled: false },
    },
  });
  setup?.(client);
  return client;
}

function sampleDshUnready() {
  return {
    settings: { enabled: false, domain: "", version: "", auto_analyze: false },
    status: { state: "stopped", logs: [] },
    installed: [],
    unsupported: "",
    ready: false,
    plugin: { label: "", note: "", loaded: "", error: "", verified: false },
  };
}

const mobileViewport = {
  width: 390,
  height: 844,
  minTop: 65,
  minLeft: 13,
  marginRight: 13,
  marginBottom: 13,
  fabWidth: 33,
  fabHeight: 33,
};

test("VX2-1: 窄屏视口下主内容区标记底部预留，宽屏下无预留", () => {
  const client = makeClient((c) => {
    c.setQueryData(["dsh"], sampleDshUnready());
    c.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
  });
  const dom = installDom({ width: 390, height: 844 });
  const rafQueue = [];
  dom.window.requestAnimationFrame = (cb) => {
    rafQueue.push(cb);
    return rafQueue.length;
  };
  dom.window.cancelAnimationFrame = () => {};
  const flushRaf = () => {
    dom.act(() => {
      const fns = rafQueue.splice(0);
      for (const fn of fns) fn(0);
    });
  };
  const mounted = dom.mount(
    wrap(client, h("div", { className: "shell" }, h("main", { className: "shell-main" }), h(DshWindow))),
  );
  try {
    flushRaf();
    const main = mounted.container.querySelector("main.shell-main");
    assert.ok(main, "应挂载 main.shell-main");
    assert.equal(main.dataset.fabBottomReserve, "true", "390 宽屏下主内容区应带窄屏底部预留标记");

    Object.defineProperty(dom.window, "innerWidth", { value: 1440, configurable: true });
    Object.defineProperty(dom.window, "innerHeight", { value: 900, configurable: true });
    dom.window.dispatchEvent(new dom.window.Event("resize"));
    flushRaf();
    assert.equal(main.dataset.fabBottomReserve, undefined, "1440 宽屏下不应带窄屏底部预留标记");

    Object.defineProperty(dom.window, "innerWidth", { value: 640, configurable: true });
    dom.window.dispatchEvent(new dom.window.Event("resize"));
    flushRaf();
    assert.equal(main.dataset.fabBottomReserve, "true", "切回 640 窄屏应恢复底部预留标记");
  } finally {
    mounted.unmount();
    const mainAfter = dom.document.querySelector("main.shell-main");
    assert.equal(mainAfter, null);
    dom.dispose();
  }
});

test("VX2-2: fab-dodge 纯几何计算在无遮挡时贴底，有遮挡时至少留 16px 净距", async () => {
  const geo = await import("../src/lib/fab-dodge-geometry.ts");
  assert.equal(typeof geo.computeFabDodge, "function");
  assert.equal(geo.FAB_NARROW_BREAKPOINT, 900);

  // 无遮挡：贴底默认位置
  const clean = geo.computeFabDodge(mobileViewport, []);
  assert.equal(clean.placement, "base");
  assert.equal(clean.dodged, false);
  assert.equal(clean.translateX, 0);
  assert.equal(clean.translateY, 0);

  // 遮挡物距离默认位置顶部 20px：不避让，保持贴底
  const farBlocker = { left: 13, top: 730, right: 377, bottom: 778 };
  const farRes = geo.computeFabDodge(mobileViewport, [farBlocker]);
  assert.equal(farRes.placement, "base");
  assert.equal(farRes.translateY, 0);

  // 遮挡物距离默认位置顶部 10px（小于 16px 净距）：必须避让并留足 >= 16px 净距
  const nearBlocker = { left: 13, top: 740, right: 377, bottom: 788 };
  const nearRes = geo.computeFabDodge(mobileViewport, [nearBlocker]);
  assert.equal(nearRes.dodged, true);
  assert.equal(nearRes.compact, false);
  assert.ok(
    nearBlocker.top - nearRes.rect.bottom >= 16,
    `净距应 >= 16px，实际 ${nearBlocker.top - nearRes.rect.bottom}px`,
  );

  // 搜索框与横幅压在底部：避让后与遮挡物上沿净距 >= 16px
  for (const blocker of [
    { left: 13, top: 760, right: 377, bottom: 825 },
    { left: 13, top: 710, right: 377, bottom: 830 },
  ]) {
    const res = geo.computeFabDodge(mobileViewport, [blocker]);
    assert.equal(res.dodged, true);
    assert.equal(res.compact, false);
    assert.ok(
      blocker.top - res.rect.bottom >= 16,
      `遮挡物 ${JSON.stringify(blocker)} 避让净距应 >= 16px，实际 ${blocker.top - res.rect.bottom}px`,
    );
  }

  // 上一停靠位为 lift，但遮挡物已移走时立即回到贴底默认位
  const recovered = geo.computeFabDodge(mobileViewport, [], {
    prev: { placement: "lift", translateX: 0, translateY: -88 },
  });
  assert.equal(recovered.placement, "base");
  assert.equal(recovered.translateY, 0);
});

test("VX2-4: 搜索锚点工具可复用，geoip 跳转后滚动并高亮 1.5s 后自动移除", async () => {
  const anchorMod = await import("../src/lib/search-anchor.ts");
  assert.equal(anchorMod.withSearchAnchor("/linkmap", "geoip"), "/linkmap?anchor=geoip");
  assert.equal(anchorMod.withSearchAnchor("/system?tab=data", "backup"), "/system?tab=data&anchor=backup");
  assert.equal(anchorMod.withSearchAnchor("/linkmap", "   "), "/linkmap");
  assert.equal(anchorMod.readSearchAnchor({ search: "?anchor=geoip", hash: "" }), "geoip");
  assert.equal(anchorMod.readSearchAnchor({ search: "?view=map&anchor=geoip", hash: "" }), "geoip");
  assert.equal(anchorMod.readSearchAnchor({ search: "", hash: "#geoip" }), "geoip");
  assert.equal(anchorMod.readSearchAnchor({ search: "?anchor=", hash: "#" }), null);

  const geoItem = systemSettingItems.find((item) => item.key === "geoip");
  assert.ok(geoItem, "navigation.ts 应包含 geoip 搜索项");
  assert.equal(geoItem.anchor, "geoip");
  assert.equal(geoItem.to, "/linkmap?anchor=geoip");

  const dom = installDom({ width: 1440, height: 900, url: "http://localhost/linkmap?anchor=geoip" });
  const origSetTimeout = dom.window.setTimeout.bind(dom.window);
  const origClearTimeout = dom.window.clearTimeout.bind(dom.window);
  const timers = [];
  let nextTimerId = 1;
  dom.window.setTimeout = (fn, ms) => {
    if (ms === anchorMod.SEARCH_ANCHOR_HIGHLIGHT_MS) {
      const id = nextTimerId++;
      timers.push({ id, fn, ms, cleared: false });
      return id;
    }
    return origSetTimeout(fn, ms);
  };
  dom.window.clearTimeout = (id) => {
    const entry = timers.find((t) => t.id === id);
    if (entry) {
      entry.cleared = true;
      return;
    }
    origClearTimeout(id);
  };

  let scrollArgs = null;
  const origScroll = dom.window.HTMLElement.prototype.scrollIntoView;
  dom.window.HTMLElement.prototype.scrollIntoView = function (args) {
    scrollArgs = args;
  };

  const client = makeClient();
  const mounted = dom.mount(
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
  );
  try {
    const target = mounted.container.querySelector('[data-search-anchor="geoip"]');
    assert.ok(target, "GeoDataStatus 应声明通用 data-search-anchor=geoip 锚点");
    assert.ok(scrollArgs, "跳转后应滚动到目标区域");
    assert.equal(target.getAttribute("data-search-highlight"), "true", "落页后应带高亮标记");
    assert.ok(target.classList.contains("search-anchor-highlight"), "落页后应带高亮类名");
    assert.equal(timers.length, 1, "应启动一次约 1.5s 的高亮清除定时器");
    assert.equal(timers[0].ms, 1500);

    dom.act(() => {
      timers[0].fn();
    });
    assert.equal(target.getAttribute("data-search-highlight"), null, "计时器到期后应移除高亮标记");
    assert.equal(target.classList.contains("search-anchor-highlight"), false, "计时器到期后应移除高亮类名");

    // 负向：无锚点时不触发高亮
    const cleanDom = dom.mount(
      wrap(
        client,
        h(GeoDataStatus, {
          geo: { ready: true, manifest_ready: true },
          admin: true,
          isDemo: false,
          refreshing: false,
          onRefresh: () => {},
        }),
      ),
    );
    try {
      const cleanTarget = cleanDom.container.querySelector('[data-search-anchor="geoip"]');
      assert.ok(cleanTarget);
      assert.equal(cleanTarget.getAttribute("data-search-highlight"), null);
    } finally {
      cleanDom.unmount();
    }
  } finally {
    mounted.unmount();
    dom.window.HTMLElement.prototype.scrollIntoView = origScroll;
    dom.window.setTimeout = origSetTimeout;
    dom.window.clearTimeout = origClearTimeout;
    dom.dispose();
  }
});

test("VX2-5: GeoDataStatus 未就绪标签提升至与已就绪相当的高可读字色", () => {
  const client = makeClient();
  const dom = installDom({ width: 1440, height: 900 });
  const mounted = dom.mount(
    wrap(
      client,
      h(
        "div",
        null,
        h("div", { id: "unready" }, h(GeoDataStatus, {
          geo: { ready: true, manifest_ready: false, manifest_error: "cdn 502" },
          admin: true,
          isDemo: false,
          refreshing: false,
          onRefresh: () => {},
        })),
        h("div", { id: "ready" }, h(GeoDataStatus, {
          geo: { ready: true, manifest_ready: true },
          admin: true,
          isDemo: false,
          refreshing: false,
          onRefresh: () => {},
        })),
      ),
    ),
  );
  try {
    const unreadyLabel = [...mounted.container.querySelectorAll("#unready span")].find(
      (el) => el.textContent === "未就绪",
    );
    const readyLabel = [...mounted.container.querySelectorAll("#ready span")].find(
      (el) => el.textContent === "已就绪",
    );
    assert.ok(unreadyLabel, "应渲染「未就绪」文本");
    assert.ok(readyLabel, "应渲染「已就绪」文本");
    assert.ok(
      !unreadyLabel.className.includes("--weir-warn-ink"),
      `未就绪不应再使用浅灰底偏弱的 --weir-warn-ink，实际 ${unreadyLabel.className}`,
    );
    assert.ok(
      unreadyLabel.className.includes("--weir-ink") && !unreadyLabel.className.includes("--weir-ink-3"),
      `未就绪应使用高对比主墨色 --weir-ink，实际 ${unreadyLabel.className}`,
    );
    assert.ok(readyLabel.className.includes("--weir-ink-2"), "已就绪保持次级墨色 --weir-ink-2");
  } finally {
    mounted.unmount();
    dom.dispose();
  }
});

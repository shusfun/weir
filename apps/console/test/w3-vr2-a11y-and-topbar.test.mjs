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
const { act } = await import("react");
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter, useLocation } = await import("react-router-dom");
const { TooltipProvider, ConfirmProvider, ToastProvider } = await import("@weir/ui");
const { mountDom } = await import("../../../packages/ui/test/dom-mount.mjs");
const { setLive, setLastLiveEventAt } = await import("../src/lib/live.ts");
const { LiveStatusPill } = await import("../src/components/topbar-status.tsx");
const { LinkMapPage } = await import("../src/pages/linkmap.tsx");

const h = React.createElement;

function wrap(client, node, initialEntries = ["/"]) {
  return h(
    QueryClientProvider,
    { client },
    h(
      MemoryRouter,
      { initialEntries },
      h(TooltipProvider, null, h(ToastProvider, null, h(ConfirmProvider, null, node))),
    ),
  );
}

test("LiveStatusPill 保留短标签「实时」，title 与 aria-label 明确说明为控制台事件流", () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const now = Date.now();
  setLive(true);
  setLastLiveEventAt(now);
  const mounted = mountDom(wrap(client, h(LiveStatusPill, { dataUpdatedAt: now })));
  try {
    const pill = mounted.container.querySelector('[data-slot="live-status"]');
    assert.ok(pill, "应渲染 live-status");
    assert.ok(pill.textContent?.includes("实时"), `应保留短标签「实时」，实际 ${pill.textContent}`);
    const title = pill.getAttribute("title") ?? "";
    const ariaLabel = pill.getAttribute("aria-label") ?? "";
    assert.ok(title.includes("控制台事件流"), `title 应说明控制台事件流，实际 ${title}`);
    assert.ok(ariaLabel.includes("控制台事件流"), `aria-label 应说明控制台事件流，实际 ${ariaLabel}`);
  } finally {
    mounted.unmount();
    setLive(false);
  }
});

test("普通用户设备卡片具备 role=button、tabIndex=0，且 Enter 与空格键可触发选中", () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  client.setQueryData(["linkmap", "me", "live"], {
    admin: false,
    version: "v1",
    geo: { ready: true, manifest_ready: true },
    gates: [{ id: 1, name: "节点", online: true, place: { known: true, country: "JP", city: "Tokyo" }, entry: true, nodes: [] }],
    exits: [{ id: "e:1", kind: "direct", label: "日本", from_gate: 1, owner: "admin", place: { known: true, country: "JP", city: "Tokyo" } }],
    paths: [],
    client_places: [
      {
        id: "link:1:JP:Tokyo",
        scope: "link",
        link_id: 1,
        link: "我的链接",
        user_id: 2,
        user: "member",
        gate_id: 1,
        node_id: 10,
        exit_id: "e:1",
        via: "direct",
        country: "JP",
        country_name: "日本",
        city: "Tokyo",
        lat: 35.68,
        lon: 139.76,
        conns: 2,
        rate: 1024,
        rate_split: "exact",
        bytes: 2048,
        errors: 0,
        low_goodput: 0,
        last_seen_at: new Date().toISOString(),
      },
      {
        id: "link:1:JP:Osaka",
        scope: "link",
        link_id: 1,
        link: "备用链接",
        user_id: 2,
        user: "member",
        gate_id: 1,
        node_id: 10,
        exit_id: "e:1",
        via: "direct",
        country: "JP",
        country_name: "日本",
        city: "Osaka",
        lat: 34.69,
        lon: 135.5,
        conns: 1,
        rate: 512,
        rate_split: "exact",
        bytes: 1024,
        errors: 0,
        low_goodput: 0,
        last_seen_at: new Date().toISOString(),
      },
    ],
  });

  let currentSearch = "";
  function SearchProbe() {
    currentSearch = useLocation().search;
    return null;
  }

  const origEventSource = globalThis.EventSource;
  globalThis.EventSource = class {
    static CONNECTING = 0;
    static OPEN = 1;
    static CLOSED = 2;
    readyState = 0;
    addEventListener() {}
    close() {}
  };
  const mounted = mountDom(
    wrap(
      client,
      h(React.Fragment, null, h(LinkMapPage, { admin: false }), h(SearchProbe)),
      ["/my/nodes?tab=linkmap&view=map"],
    ),
  );
  try {
    const cards = mounted.container.querySelectorAll(".user-device-card");
    assert.equal(cards.length, 2, "应渲染两张普通用户设备卡片");
    const [card1, card2] = cards;
    assert.equal(card1.getAttribute("role"), "button");
    assert.equal(card1.tabIndex, 0);

    act(() => {
      card1.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    assert.ok(currentSearch.includes("sel=place%3Acity%3AJP%3ATokyo"), `Enter 应触发选中，实际 ${currentSearch}`);
    assert.equal(card1.getAttribute("data-active"), "true");

    act(() => {
      card2.dispatchEvent(new window.KeyboardEvent("keydown", { key: " ", bubbles: true, cancelable: true }));
    });
    assert.ok(currentSearch.includes("sel=place%3Acity%3AJP%3AOsaka"), `空格应触发选中第二张卡片，实际 ${currentSearch}`);
    assert.equal(card2.getAttribute("data-active"), "true");
  } finally {
    mounted.unmount();
    globalThis.EventSource = origEventSource;
  }
});

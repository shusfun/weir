import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { fileURLToPath } from "node:url";
import { registerHooks } from "node:module";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

const tooltipCalls = [];
globalThis.__w3Vx2TooltipCalls = tooltipCalls;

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
            globalThis.__w3Vx2TooltipCalls.push({
              side: props.side ?? "right",
              align: props.align ?? "center",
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

const React = (await import("react")).default;
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { TooltipProvider, ConfirmProvider, ToastProvider } = await import("@weir/ui");
const { mountDom } = await import("../../../packages/ui/test/dom-mount.mjs");
const { setLastLiveEventAt, setLive } = await import("../src/lib/live.ts");
const { LiveStatusPill, AiStatusCapsules } = await import("../src/components/topbar-status.tsx");

const h = React.createElement;

function wrap(client, element) {
  return h(
    MemoryRouter,
    null,
    h(
      QueryClientProvider,
      { client },
      h(TooltipProvider, { delay: 0 }, h(ToastProvider, null, h(ConfirmProvider, null, element))),
    ),
  );
}

test("VX2-3: 顶栏 LiveStatusPill 与判断胶囊气泡向下展开且右对齐（不盖住右侧工具按钮）", () => {
  tooltipCalls.length = 0;
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, refetchOnMount: false, enabled: false } },
  });
  client.setQueryData(["judge"], {
    enabled: true,
    health: { state: "ok", model: "gpt-test" },
  });
  client.setQueryData(["dsh"], {
    settings: { enabled: false },
    status: { state: "stopped", logs: [] },
  });
  const now = Date.now();
  setLive(true);
  setLastLiveEventAt(now);
  const mounted = mountDom(
    wrap(client, h("div", null, h(AiStatusCapsules), h(LiveStatusPill, { dataUpdatedAt: now }))),
  );
  try {
    const pill = mounted.container.querySelector('[data-slot="live-status"]');
    assert.ok(pill, "应渲染 live-status");
    assert.ok(pill.textContent?.includes("实时"), `应保留短标签「实时」，实际 ${pill.textContent}`);
    assert.match(pill.getAttribute("title") ?? "", /控制台事件流/);
    assert.match(pill.getAttribute("aria-label") ?? "", /控制台事件流/);

    assert.equal(tooltipCalls.length, 2, `预期 AiStatusCapsules 与 LiveStatusPill 共 2 个 Tooltip，实际 ${tooltipCalls.length}`);
    for (const call of tooltipCalls) {
      assert.equal(call.side, "bottom", `顶栏气泡应向下展开，实际 side=${call.side}`);
      assert.equal(call.align, "end", `顶栏气泡应右对齐避免遮挡右侧工具，实际 align=${call.align}`);
    }
  } finally {
    mounted.unmount();
    setLive(false);
    delete globalThis.__w3Vx2TooltipCalls;
  }
});

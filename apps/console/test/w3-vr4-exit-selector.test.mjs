import { test } from "node:test";
import assert from "node:assert/strict";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import {
  findNodes,
  parseHtmlNodes,
  registerConsoleTsLoader,
  textOf,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

test("A-05: buildExitOptionSummary 输出独立片段 detailParts，不含分隔符", async () => {
  const { buildExitOptionSummary } = await import("../src/lib/exit-probe-summary.ts");
  const summary = buildExitOptionSummary(
    {
      kind: "socks5",
      summary: { name: "香港住宅出口", kind: "socks5", region: "香港" },
      probe: {
        ok: true,
        mode: "proxy",
        exit_ip: "198.51.100.44",
        at: "2026-12-30T14:35:00Z",
        location: "gate",
        gate_id: 101,
        probe_source_gate_name: "香港-HK01",
      },
    },
    101,
  );
  assert.ok(Array.isArray(summary.detailParts), "应输出 detailParts 数组");
  assert.ok(summary.detailParts.includes("香港"));
  assert.ok(summary.detailParts.includes("198.51.100.44"));
  assert.ok(summary.detailParts.includes("来源 香港-HK01"));
  assert.ok(summary.detailParts.every((p) => !p.includes("·")));
});

test("A-05: ExitSelector 下拉选项复用 ExitSummary 并由 dom-mount 提供 CSS.escape", async () => {
  // 须在首次动态 import @weir/ui 与 react-dom/client 前安装 happy-dom
  const dom = installDom({ width: 390, height: 844 });
  let client;
  let root;
  let container;
  try {
    assert.equal(typeof globalThis.CSS?.escape, "function", "installDom 应提供 globalThis.CSS.escape");
    const React = await import("react");
    const { act } = React;
    const { createRoot } = await import("react-dom/client");
    const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
    const { MemoryRouter } = await import("react-router-dom");
    const { ToastProvider, ConfirmProvider, TooltipProvider } = await import("@weir/ui");
    const { ExitSelector } = await import("../src/components/exit-selector.tsx");

    client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Infinity, refetchOnMount: false, gcTime: 0 } },
    });
    const savedExit = {
      id: 42,
      kind: "socks5",
      enabled: true,
      owner_user_id: null,
      tag: "exit-42",
      label: "香港住宅出口",
      remark: "香港住宅出口",
      summary: { name: "香港住宅出口", kind: "socks5", region: "香港" },
      references: [],
      probe: {
        ok: true,
        mode: "proxy",
        exit_ip: "198.51.100.44",
        at: "2026-12-30T14:35:00Z",
        location: "center",
      },
    };
    client.setQueryData(["exits", true, undefined], {
      items: [savedExit],
      kinds: [{ kind: "socks5", label: "SOCKS5" }],
      directory: [],
    });

    container = dom.document.createElement("div");
    dom.document.body.appendChild(container);
    root = createRoot(container);

    await act(async () => {
      root.render(
        React.createElement(
          QueryClientProvider,
          { client },
          React.createElement(
            MemoryRouter,
            null,
            React.createElement(
              TooltipProvider,
              null,
              React.createElement(
                ToastProvider,
                null,
                React.createElement(
                  ConfirmProvider,
                  null,
                  React.createElement(ExitSelector, {
                    admin: true,
                    gateId: 101,
                    exitId: 42,
                    onExitId: () => {},
                    value: { kind: "socks5" },
                    onChange: () => {},
                    nodes: [],
                    nodesLoading: false,
                    nodesError: null,
                    onRetryNodes: () => {},
                  }),
                ),
              ),
            ),
          ),
        ),
      );
    });

    const trigger = container.querySelector("button[role='combobox']");
    assert.ok(trigger, "应渲染已存代理下拉触发器");
    await act(async () => {
      trigger.click();
    });

    const option = dom.document.querySelector("[role='option']");
    assert.ok(option, "打开下拉后应渲染 [role='option']");

    const spans = [...option.querySelectorAll("span")];
    const protoSpan = spans.find((el) => el.textContent?.trim().includes("SOCKS5") && el.children.length === 0);
    assert.ok(protoSpan, "应渲染 SOCKS5 协议片段");
    assert.equal(protoSpan.textContent.trim().startsWith("·"), false, `协议片段不得以分隔符开头，实际: "${protoSpan.textContent}"`);
    assert.match(protoSpan.className, /\bwhitespace-nowrap\b/, "协议片段应不可拆行");

    const sourceSpan = spans.find((el) => el.textContent?.trim() === "来源 控制中心" && el.children.length === 0);
    assert.ok(sourceSpan, "来源「控制中心」应作为独立片段渲染");
    assert.match(sourceSpan.className, /\bwhitespace-nowrap\b/, "来源片段应不可拆行");
  } finally {
    if (root) {
      const { act } = await import("react");
      await act(async () => root.unmount());
    }
    container?.remove();
    client?.clear();
    dom.dispose();
  }
});

test("A-05: ExitSummary expanded 将名称、协议、来源作为不可拆片段渲染且无前导分隔符", async () => {
  const React = await import("react");
  const { renderToStaticMarkup } = await import("react-dom/server");
  const { ExitSummary } = await import("../src/components/node-summary.tsx");

  const html = renderToStaticMarkup(
    React.createElement(ExitSummary, {
      expanded: true,
      gateId: 101,
      exit: {
        id: 42,
        kind: "socks5",
        summary: { name: "香港住宅出口", kind: "socks5", region: "香港" },
        probe: {
          ok: true,
          mode: "proxy",
          exit_ip: "198.51.100.44",
          at: "2026-12-30T14:35:00Z",
          location: "center",
        },
      },
    }),
  );

  const root = parseHtmlNodes(html);
  const spans = findNodes(root, (el) => el.tag === "span" && el.children.every((c) => c.tag === "#text"));
  const protoSpan = spans.find((el) => textOf(el).includes("SOCKS5"));
  assert.ok(protoSpan, "应渲染 SOCKS5 协议片段");
  assert.equal(textOf(protoSpan).trim().startsWith("·"), false, "协议片段不得以分隔符开头");
  assert.match(protoSpan.attrs.class || "", /\bwhitespace-nowrap\b/, "协议片段应不可拆行");

  const nameSpan = spans.find((el) => textOf(el).trim() === "香港住宅出口");
  assert.ok(nameSpan, "应渲染名称片段");
  assert.match(nameSpan.attrs.class || "", /\b(?:whitespace-nowrap|truncate)\b/, "名称片段应不可拆行");

  const sourceSpan = spans.find((el) => textOf(el).trim() === "来源 控制中心");
  assert.ok(sourceSpan, "来源「控制中心」应作为独立片段渲染");
  assert.match(sourceSpan.attrs.class || "", /\bwhitespace-nowrap\b/, "来源片段应不可拆行");
});

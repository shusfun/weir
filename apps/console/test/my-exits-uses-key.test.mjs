import { test } from "node:test";
import assert from "node:assert/strict";
import {
  createConsoleRenderer,
  findNodes,
  parseHtmlNodes,
  registerConsoleTsLoader,
  textOf,
} from "./helpers/console-test-helper.mjs";

process.env.NODE_ENV = "development";
registerConsoleTsLoader();

const React = (await import("react")).default;
const { renderToStaticMarkup } = await import("react-dom/server");
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
const { MyExits } = await import("../src/components/my-exits.tsx");

const render = createConsoleRenderer({
  React,
  renderToStaticMarkup,
  QueryClient,
  QueryClientProvider,
  MemoryRouter,
  ToastProvider,
  ConfirmProvider,
  TooltipProvider,
});

function captureConsoleErrors(fn) {
  const original = console.error;
  const messages = [];
  console.error = (...args) => {
    messages.push(args.map((a) => String(a)).join(" "));
  };
  try {
    return { result: fn(), messages };
  } finally {
    console.error = original;
  }
}

function buildExitList(uses) {
  return {
    kinds: [{ kind: "socks5", label: "SOCKS5", group: "proxy", description: "", admin_only: false }],
    directory: [],
    items: [
      {
        id: 101,
        kind: "socks5",
        remark: "hk-exit",
        address: "198.51.100.10",
        port: 1080,
        owner_user_id: 2,
        tag: "exit-101",
        label: "SOCKS5",
        enabled: true,
        policy_type: "normal",
        udp: "supported",
        references: [],
        uses,
      },
    ],
  };
}

function seedMyExitsQueries(client, exitList) {
  client.setQueryData(["exits", false, undefined], exitList);
  client.setQueryData(["my-gates"], []);
  client.setQueryData(["object-health", "exit", "101"], { buckets_from: undefined, items: [] });
}

test("MyExits 渲染两条无 gate_id 且无 id 的 uses 时不触发 duplicate key 警告且保留两枚 Badge", () => {
  const exitList = buildExitList([
    {
      name: "入口节点",
      status: "applied",
      probe: { ok: true, mode: "proxy", location: "gate", latency_ms: 25, at: "2026-12-30T01:00:00Z" },
    },
    {
      name: "入口节点",
      status: "kept",
      probe: { ok: false, mode: "proxy", location: "gate", error: "timeout", at: "2026-12-30T01:05:00Z" },
    },
  ]);

  const { result: html, messages } = captureConsoleErrors(() =>
    render(React.createElement(MyExits, { canSave: true }), (client) => seedMyExitsQueries(client, exitList)),
  );

  const keyWarnings = messages.filter((msg) => /unique "key" prop|same key|duplicate key/i.test(msg));
  assert.deepEqual(keyWarnings, [], `不应出现 React key 警告，实际: ${keyWarnings.join(" | ")}`);

  const root = parseHtmlNodes(html);
  const useBadges = findNodes(
    root,
    (node) => {
      if (node.tag !== "span") return false;
      const text = textOf(node);
      return text.includes("入口节点 ·") && (text.includes("已生效") || text.includes("保留原配置"));
    },
  );
  assert.equal(useBadges.length, 2, `应渲染 2 枚 uses Badge，实际 ${useBadges.length}: ${useBadges.map((n) => textOf(n)).join(" | ")}`);
  assert.match(textOf(useBadges[0]), /入口节点 · 已生效/);
  assert.match(textOf(useBadges[1]), /入口节点 · 保留原配置/);
});

test("MyExits 渲染带 id 且无 gate_id 的 uses 时不触发 duplicate key 警告且保留全部 Badge", () => {
  const exitList = buildExitList([
    { id: 11, name: "入口节点", status: "applied" },
    { id: 22, name: "入口节点", status: "pending" },
  ]);

  const { result: html, messages } = captureConsoleErrors(() =>
    render(React.createElement(MyExits, { canSave: true }), (client) => seedMyExitsQueries(client, exitList)),
  );

  const keyWarnings = messages.filter((msg) => /unique "key" prop|same key|duplicate key/i.test(msg));
  assert.deepEqual(keyWarnings, [], `不应出现 React key 警告，实际: ${keyWarnings.join(" | ")}`);

  const root = parseHtmlNodes(html);
  const useBadges = findNodes(
    root,
    (node) => {
      if (node.tag !== "span") return false;
      const text = textOf(node);
      return text.includes("入口节点 ·") && (text.includes("已生效") || text.includes("待验证"));
    },
  );
  assert.equal(useBadges.length, 2);
});

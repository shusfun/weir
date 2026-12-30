import { after, test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();
registerHooks({
  load(url, context, nextLoad) {
    const res = nextLoad(url, context);
    if (url.endsWith("/shell/navigation.ts") && typeof res?.source === "string") {
      return {
        ...res,
        source: res.source.replaceAll("import.meta.env.DEV", "false"),
      };
    }
    return res;
  },
});

const { installDom } = await import("../../../packages/ui/test/dom-mount.mjs");
const domEnv = installDom({ width: 390, height: 844 });
after(() => {
  resetQueryFailures();
  domEnv.dispose();
});

const React = (await import("react")).default;
const { QueryClient, QueryClientProvider, useQueryClient } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
const { GateDetail } = await import("../src/components/gate-detail.tsx");
const { translateErrorCode } = await import("../src/api.ts");
const { useDrafts, AI_DRAFTS_QUERY_KEY } = await import("../src/lib/drafts.ts");
const { resetQueryFailures } = await import("../src/lib/query.ts");

function makeGate(extra = {}) {
  return {
    id: 7,
    name: "演示-端口状态",
    status: "active",
    online: true,
    state: "applied",
    public_host: "198.51.100.7",
    version: "0.1.71",
    hostname: "demo-ports",
    arch: "amd64",
    last_error: "",
    config_revision: 1,
    applied_revision: 1,
    ...extra,
  };
}

function makeClient() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity, gcTime: Infinity, refetchOnMount: false, enabled: false },
      mutations: { retry: false, gcTime: Infinity },
    },
  });
  client.setQueryData(["me"], { id: 1, email: "admin@example.com", role: "admin" });
  client.setQueryData(["judge"], { enabled: false });
  client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
  client.setQueryData(["kernels"], {});
  client.setQueryData(["cloudflare-settings"], { enabled: false, token_set: false, managed_records: {} });
  client.setQueryData(["scenario-advisor"], null);
  return client;
}

function wrap(client, element) {
  return React.createElement(
    MemoryRouter,
    null,
    React.createElement(
      QueryClientProvider,
      { client },
      React.createElement(
        ToastProvider,
        null,
        React.createElement(
          ConfirmProvider,
          null,
          React.createElement(TooltipProvider, null, element),
        ),
      ),
    ),
  );
}

test("C19-6: GateDetail 在 listening_ports_unavailable 为真时显示「端口占用暂时读不到」", () => {
  const origFetch = globalThis.fetch;
  globalThis.fetch = async () =>
    new Response(JSON.stringify({}), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  try {
    // 场景 A：读不到且 listening_ports 为空数组，不得显示「没有」
    const clientA = makeClient();
    const domA = domEnv.mount(
      wrap(
        clientA,
        React.createElement(GateDetail, {
          gate: makeGate({ listening_ports_unavailable: true, listening_ports: [] }),
          nodes: [],
          close: () => {},
          layout: "page",
        }),
      ),
    );
    try {
      const textA = domA.container.textContent ?? "";
      assert.match(textA, /端口占用暂时读不到/);
      assert.doesNotMatch(textA, /其他程序占用的端口没有/);
    } finally {
      domA.unmount();
      clientA.clear();
    }

    // 场景 B：读不到且 listening_ports 缺失
    const clientB = makeClient();
    const domB = domEnv.mount(
      wrap(
        clientB,
        React.createElement(GateDetail, {
          gate: makeGate({ listening_ports_unavailable: true }),
          nodes: [],
          close: () => {},
          layout: "page",
        }),
      ),
    );
    try {
      assert.match(domB.container.textContent ?? "", /端口占用暂时读不到/);
    } finally {
      domB.unmount();
      clientB.clear();
    }

    // 场景 C：正常读到空数组时仍显示「没有」
    const clientC = makeClient();
    const domC = domEnv.mount(
      wrap(
        clientC,
        React.createElement(GateDetail, {
          gate: makeGate({ listening_ports_unavailable: false, listening_ports: [] }),
          nodes: [],
          close: () => {},
          layout: "page",
        }),
      ),
    );
    try {
      const heading = [...domC.container.querySelectorAll("h2, h3, strong, div")].find(
        (el) => (el.textContent ?? "").trim() === "其他程序占用的端口",
      );
      assert.ok(heading, "应渲染「其他程序占用的端口」小节");
      assert.match(heading.parentElement?.nextElementSibling?.textContent ?? domC.container.textContent ?? "", /没有/);
      assert.doesNotMatch(domC.container.textContent ?? "", /端口占用暂时读不到/);
    } finally {
      domC.unmount();
      clientC.clear();
    }

    // 场景 D：正常读到外部端口时展示端口徽标
    const clientD = makeClient();
    const domD = domEnv.mount(
      wrap(
        clientD,
        React.createElement(GateDetail, {
          gate: makeGate({
            listening_ports_unavailable: false,
            listening_ports: [{ port: 8080, proto: "tcp", process: "nginx" }],
          }),
          nodes: [],
          close: () => {},
          layout: "page",
        }),
      ),
    );
    try {
      assert.match(domD.container.textContent ?? "", /8080\/tcp nginx/);
    } finally {
      domD.unmount();
      clientD.clear();
    }
  } finally {
    globalThis.fetch = origFetch;
  }
});

test("C19-7: judge_not_actionable 翻译为中文原因文案", () => {
  const translated = translateErrorCode("judge_not_actionable");
  assert.notEqual(translated, "judge_not_actionable");
  assert.match(translated, /[\u4e00-\u9fa5]/);
  assert.doesNotMatch(translated, /judge_not_actionable/);
});

test("C19-8: useDrafts 不以显式 undefined 覆盖 QueryClient 默认 retry / enabled", () => {
  const seen = [];
  const defaultRetry = (count) => count < 1;
  const origClient = new QueryClient({
    defaultOptions: {
      queries: {
        retry: defaultRetry,
        enabled: false,
        staleTime: Infinity,
        gcTime: Infinity,
      },
    },
  });
  const origDefaultQueryOptions = origClient.defaultQueryOptions.bind(origClient);
  origClient.defaultQueryOptions = (options) => {
    seen.push(options);
    return origDefaultQueryOptions(options);
  };

  function Probe({ opts }) {
    const qc = useQueryClient();
    assert.equal(qc, origClient);
    useDrafts(opts);
    return null;
  }

  for (const [label, opts] of [
    ["无参", undefined],
    ["显式 undefined", { enabled: undefined, retry: undefined }],
  ]) {
    seen.length = 0;
    const dom = domEnv.mount(wrap(origClient, React.createElement(Probe, { opts })));
    try {
      const captured = seen.find((o) => JSON.stringify(o?.queryKey) === JSON.stringify(AI_DRAFTS_QUERY_KEY));
      assert.ok(captured, `${label} 应触发 AI_DRAFTS_QUERY_KEY 查询配置`);
      assert.equal("enabled" in captured, false, `${label} 不应向 useQuery 传显式 enabled: undefined`);
      assert.equal("retry" in captured, false, `${label} 不应向 useQuery 传显式 retry: undefined`);
      const resolved = origDefaultQueryOptions(captured);
      assert.equal(resolved.enabled, false, `${label} 应保留默认 enabled: false`);
      assert.equal(resolved.retry, defaultRetry, `${label} 应保留默认 retry 函数`);
    } finally {
      dom.unmount();
    }
  }

  // 显式传值时仍须生效
  seen.length = 0;
  const domExplicit = domEnv.mount(
    wrap(origClient, React.createElement(Probe, { opts: { enabled: true, retry: false } })),
  );
  try {
    const captured = seen.find((o) => JSON.stringify(o?.queryKey) === JSON.stringify(AI_DRAFTS_QUERY_KEY));
    assert.ok(captured);
    assert.equal(captured.enabled, true);
    assert.equal(captured.retry, false);
  } finally {
    domExplicit.unmount();
    origClient.clear();
  }
});

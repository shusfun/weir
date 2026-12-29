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

// 须在动态导入 @weir/ui 前安装 happy-dom，否则 @base-ui/react Portal 检测到无 DOM 会跳过挂载。
const { installDom } = await import("../../../packages/ui/test/dom-mount.mjs");
const domEnv = installDom();
after(() => {
  domEnv.dispose();
});

const React = (await import("react")).default;
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
const { useQuery } = await import("../src/lib/query.ts");
const { GateStateCorruptNotice } = await import("../src/components/gate-state-corrupt-notice.tsx");

function makeGate(withWarning) {
  return {
    id: 42,
    name: "hk-edge-01",
    status: "active",
    online: true,
    state: "applied",
    public_host: "203.0.113.42",
    version: "0.1.71",
    hostname: "hk-edge-01",
    arch: "amd64",
    last_error: "",
    config_revision: 3,
    applied_revision: 3,
    state_corrupt_reason: withWarning ? "本地状态文件损坏已隔离：state.json.corrupt-1" : "",
    state_corrupt_at: withWarning ? "2026-12-29T00:00:00Z" : null,
    object_state: {
      status: "ok",
      label: "在线",
      reason: "正常",
      next: [],
      warnings: withWarning
        ? [
            {
              code: "gate_state_corrupt",
              label: "状态损坏",
              reason: "本地状态文件损坏已隔离：state.json.corrupt-1",
            },
          ]
        : [],
    },
  };
}

function makeClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity, gcTime: Infinity, refetchOnMount: false },
      mutations: { retry: false, gcTime: Infinity },
    },
  });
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

async function flush(dom, rounds = 6) {
  for (let i = 0; i < rounds; i += 1) {
    await dom.act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
  }
}

function findButton(root, label) {
  return [...root.querySelectorAll("button")].find((el) =>
    (el.textContent ?? "").includes(label),
  );
}

test("GateStateCorruptNotice: 没有告警时不渲染", () => {
  const client = makeClient();
  const dom = domEnv.mount(
    wrap(client, React.createElement(GateStateCorruptNotice, { gate: makeGate(false), isAdmin: true })),
  );
  try {
    assert.equal(dom.container.textContent, "");
    assert.equal(dom.container.querySelector('[data-slot="notice"]'), null);
  } finally {
    dom.unmount();
    client.clear();
  }
});

test("GateStateCorruptNotice: 非管理员可见 warn 横幅但不出现清除按钮", () => {
  const client = makeClient();
  const dom = domEnv.mount(
    wrap(client, React.createElement(GateStateCorruptNotice, { gate: makeGate(true), isAdmin: false })),
  );
  try {
    const notice = dom.container.querySelector('[data-tone="warn"]');
    assert.ok(notice, "有告警时应渲染 warn Notice");
    assert.match(dom.container.textContent ?? "", /状态损坏/);
    assert.match(dom.container.textContent ?? "", /state\.json\.corrupt-1/);
    assert.equal(findButton(dom.container, "已核查，清除提示"), undefined);
  } finally {
    dom.unmount();
    client.clear();
  }
});

test("GateStateCorruptNotice: 管理员取消不发请求，确认后调用 ack 接口并刷新使横幅消失", async () => {
  const calls = [];
  let acked = false;
  const origFetch = globalThis.fetch;
  globalThis.fetch = async (input, init = {}) => {
    const url = typeof input === "string" ? input : input?.url ?? "";
    const method = (init.method ?? "GET").toUpperCase();
    calls.push({ url, method });
    if (url.endsWith("/admin/gates/42/state-corrupt/ack") && method === "POST") {
      acked = true;
      return new Response(JSON.stringify(makeGate(false)), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    throw new Error(`unexpected fetch: ${method} ${url}`);
  };

  function Harness() {
    const q = useQuery({
      queryKey: ["gate", 42],
      queryFn: async () => makeGate(!acked),
      initialData: makeGate(true),
    });
    return React.createElement(GateStateCorruptNotice, { gate: q.data, isAdmin: true });
  }

  const client = makeClient();
  const invalidated = [];
  const origInvalidate = client.invalidateQueries.bind(client);
  client.invalidateQueries = (opts, ...rest) => {
    if (opts?.queryKey) invalidated.push(opts.queryKey);
    return origInvalidate(opts, ...rest);
  };

  const dom = domEnv.mount(wrap(client, React.createElement(Harness)));
  try {
    const ackBtn = findButton(dom.container, "已核查，清除提示");
    assert.ok(ackBtn, "管理员应看到「已核查，清除提示」按钮");

    // 第一次点击：弹出确认框后点取消，不得发请求
    await dom.act(async () => {
      ackBtn.click();
    });
    const dialog1 = dom.document.querySelector('[role="alertdialog"]');
    assert.ok(dialog1, "点击按钮应先弹出确认框");
    assert.match(dialog1.textContent ?? "", /清除「hk-edge-01」的状态损坏提示？/);
    assert.equal(calls.length, 0, "弹出确认框时尚未发请求");

    const cancelBtn = findButton(dialog1, "取消");
    assert.ok(cancelBtn, "确认框应有取消按钮");
    await dom.act(async () => {
      cancelBtn.click();
    });
    await flush(dom);
    assert.equal(calls.length, 0, "取消确认后不得发出 ack 请求");
    assert.ok(findButton(dom.container, "已核查，清除提示"), "取消后横幅应保留");

    // 第二次点击：确认后发起 POST ack 并刷新至横幅消失
    await dom.act(async () => {
      findButton(dom.container, "已核查，清除提示").click();
    });
    const dialog2 = dom.document.querySelector('[role="alertdialog"]');
    assert.ok(dialog2, "再次点击应弹出确认框");
    const confirmBtn = findButton(dialog2, "清除提示");
    assert.ok(confirmBtn, "确认框应有「清除提示」按钮");
    await dom.act(async () => {
      confirmBtn.click();
    });
    await flush(dom, 10);

    assert.deepEqual(calls, [
      { url: "/api/v1/admin/gates/42/state-corrupt/ack", method: "POST" },
    ]);
    assert.deepEqual(invalidated, [["gates"], ["gate", 42]]);
    assert.equal(dom.container.textContent, "", "ack 完成并刷新后横幅应消失");
    assert.match(dom.document.body.textContent ?? "", /已清除状态损坏提示/);
  } finally {
    dom.unmount();
    client.clear();
    globalThis.fetch = origFetch;
  }
});

test("GateStateCorruptNotice: 接口失败时提示错误且横幅保持显示", async () => {
  const origFetch = globalThis.fetch;
  globalThis.fetch = async (input, init = {}) => {
    const url = typeof input === "string" ? input : input?.url ?? "";
    const method = (init.method ?? "GET").toUpperCase();
    if (url.endsWith("/admin/gates/42/state-corrupt/ack") && method === "POST") {
      return new Response(
        JSON.stringify({ error: { code: "save_failed", message: "磁盘只读" } }),
        { status: 500, headers: { "Content-Type": "application/json" } },
      );
    }
    throw new Error(`unexpected fetch: ${method} ${url}`);
  };

  const client = makeClient();
  const dom = domEnv.mount(
    wrap(client, React.createElement(GateStateCorruptNotice, { gate: makeGate(true), isAdmin: true })),
  );
  try {
    await dom.act(async () => {
      findButton(dom.container, "已核查，清除提示").click();
    });
    const dialog = dom.document.querySelector('[role="alertdialog"]');
    assert.ok(dialog, "应弹出确认框");
    await dom.act(async () => {
      findButton(dialog, "清除提示").click();
    });
    await flush(dom, 10);

    const toastViewport = dom.document.querySelector('[data-slot="toast-viewport"]');
    assert.ok(toastViewport, "失败时应出现 toast 提示");
    assert.match(toastViewport.textContent ?? "", /清除状态损坏提示失败/);
    assert.match(toastViewport.textContent ?? "", /保存失败，请检查输入与服务状态后重试/);
    assert.ok(dom.container.querySelector('[data-tone="warn"]'), "失败后横幅应保留");
  } finally {
    dom.unmount();
    client.clear();
    globalThis.fetch = origFetch;
  }
});

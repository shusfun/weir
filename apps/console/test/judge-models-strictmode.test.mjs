import test from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

// Base UI Select 等原语会在首次模块加载时探测全局 DOM，先安装 happy-dom 再导入组件。
const domEnv = installDom();
const mountDom = (element) => domEnv.mount(element);
test.after(() => domEnv.dispose());

const ui = await import("../../../packages/ui/src/index.ts");
const { ConfirmProvider, ToastProvider, TooltipProvider } = ui;
const { DialogFooterActionsProvider } = await import("../src/components/save-status.tsx");
const { JudgeSettingsPanel } = await import("../src/features/ai/judge-settings-card.tsx");
const {
  JUDGE_MODELS_DEBOUNCE_MS,
  useJudgeModels,
} = await import("../src/features/ai/use-judge-models.ts");

function createDeferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function flushMicrotasks(mounted, predicate, maxTurns = 30) {
  for (let i = 0; i < maxTurns; i += 1) {
    if (predicate()) return true;
    await mounted.act(async () => {
      await new Promise((r) => setImmediate(r));
    });
  }
  return predicate();
}

function findButtonByText(container, label) {
  return [...container.querySelectorAll("button")].find((btn) =>
    btn.textContent?.trim().includes(label),
  );
}

function mountStrictPanel(props) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });

  function Shell(shellProps) {
    const [actions, setActions] = React.useState(null);
    const localController = React.useMemo(
      () => ({
        register(_token, next) {
          setActions(next);
        },
        clear() {},
      }),
      [],
    );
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
            React.createElement(
              TooltipProvider,
              null,
              React.createElement(
                DialogFooterActionsProvider,
                { value: localController },
                React.createElement(JudgeSettingsPanel, shellProps),
                React.createElement("div", { "data-slot": "test-footer" }, actions),
              ),
            ),
          ),
        ),
      ),
    );
  }

  return mountDom(React.createElement(React.StrictMode, null, React.createElement(Shell, props)));
}

test("StrictMode：JudgeSettingsPanel 双挂载中止首请求后不卡死，会发起第二次拉取并恢复按钮", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const first = createDeferred();
  const second = createDeferred();
  const calls = [];
  const saved = {
    enabled: false,
    protocol: "openai_chat",
    base_url: "https://relay.example/v1",
    model: "custom-model",
    key_set: true,
    timeout_seconds: 15,
    verified: false,
  };

  const mounted = mountStrictPanel({
    settings: saved,
    onSave: async () => saved,
    onTest: async () => ({
      ok: true,
      latency_ms: 10,
      verdict: {
        model: "custom-model",
        profile_version: "v1",
        question: "q",
        threshold: 0.7,
        outcome: "not_needed",
        category: "normal",
        confidence: 0.9,
        attempts: 1,
      },
    }),
    onToggleEnabled: async () => saved,
    onFetchModels: async (payload, signal) => {
      calls.push({ payload, signal });
      return calls.length === 1 ? first.promise : second.promise;
    },
  });

  try {
    assert.ok(calls.length >= 1, "首次挂载应发起模型拉取");
    assert.equal(calls[0].signal.aborted, true, "StrictMode 模拟卸载后首次请求的 signal 必须已 aborted");

    // 无后继请求接手时，按钮不得停留在 busy/disabled。
    const btnBeforeRetry = findButtonByText(mounted.container, "拉取");
    assert.ok(btnBeforeRetry, "应渲染拉取按钮");
    assert.equal(btnBeforeRetry.disabled, false, "模拟卸载中止首请求后按钮不应卡在禁用态");

    await mounted.act(async () => {
      t.mock.timers.tick(JUDGE_MODELS_DEBOUNCE_MS);
    });
    assert.equal(calls.length, 2, "再挂载后应以相同签名发起第二次模型拉取");

    await mounted.act(async () => {
      second.resolve({ models: [{ id: "gpt-4o-mini", name: "GPT-4o mini" }] });
    });
    const loaded = await flushMicrotasks(mounted, () =>
      Boolean(mounted.container.querySelector('[data-slot="judge-model-custom-badge"]')),
    );
    assert.equal(loaded, true, "第二次请求 resolve 后应展示模型列表结果");

    const btnAfter = findButtonByText(mounted.container, "拉取模型");
    assert.ok(btnAfter, "完成后按钮文案应恢复为「拉取模型」");
    assert.equal(btnAfter.disabled, false, "完成后「拉取模型」按钮不应禁用");
    assert.equal(btnAfter.getAttribute("aria-busy"), null, "完成后按钮不应处于 busy 态");
  } finally {
    mounted.unmount();
    t.mock.timers.reset();
  }
});

test("StrictMode：useJudgeModels（debounceMs=0）首请求被中止后立即重拉并正常完成", async () => {
  const first = createDeferred();
  const second = createDeferred();
  const calls = [];
  let latestState = null;

  function Probe() {
    const models = useJudgeModels({
      form: { protocol: "openai_chat", base_url: "https://api.openai.com/v1", key: "sk-1", clear_key: false },
      settings: { base_url: "", key_set: false },
      debounceMs: 0,
      onFetchModels: async (payload, signal) => {
        calls.push({ payload, signal });
        return calls.length === 1 ? first.promise : second.promise;
      },
    });
    latestState = models;
    return React.createElement("div", { "data-slot": "probe" }, String(models.loading));
  }

  const mounted = mountDom(React.createElement(React.StrictMode, null, React.createElement(Probe)));
  try {
    assert.equal(calls.length, 2, "StrictMode 再挂载后应发起第二次拉取");
    assert.equal(calls[0].signal.aborted, true, "第一次请求 signal 应已 aborted");
    assert.equal(calls[1].signal.aborted, false, "第二次请求 signal 不应被中止");

    await mounted.act(async () => {
      second.resolve({ models: [{ id: "gpt-4o-mini" }] });
    });
    const done = await flushMicrotasks(mounted, () => latestState.fetched && !latestState.loading);
    assert.equal(done, true, "第二次请求 resolve 后应结束 loading 并标记 fetched");
    assert.deepEqual(latestState.models.map((m) => m.id), ["gpt-4o-mini"]);
  } finally {
    mounted.unmount();
  }
});

test("StrictMode：卸载中止在途请求且无同步后继时，loading 复位且允许同签名再拉", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const first = createDeferred();
  const second = createDeferred();
  const calls = [];
  let latestState = null;

  function Probe() {
    const models = useJudgeModels({
      form: { protocol: "anthropic", base_url: "https://api.anthropic.com/v1", key: "sk-ant-1", clear_key: false },
      settings: { base_url: "", key_set: false },
      debounceMs: 120,
      onFetchModels: async (payload, signal) => {
        calls.push({ payload, signal });
        return calls.length === 1 ? first.promise : second.promise;
      },
    });
    latestState = models;
    return React.createElement("div", { "data-slot": "probe" }, String(models.loading));
  }

  const mounted = mountDom(React.createElement(React.StrictMode, null, React.createElement(Probe)));
  try {
    assert.equal(calls.length, 1);
    assert.equal(calls[0].signal.aborted, true);
    assert.equal(latestState.loading, false, "无同步后继时 loading 必须复位为 false");

    await mounted.act(async () => {
      t.mock.timers.tick(120);
    });
    assert.equal(calls.length, 2, "同签名应允许重新发起拉取");

    await mounted.act(async () => {
      second.resolve({ models: [{ id: "claude-haiku-4-5" }] });
    });
    const done = await flushMicrotasks(mounted, () => latestState.fetched && !latestState.loading);
    assert.equal(done, true);
    assert.deepEqual(latestState.models.map((m) => m.id), ["claude-haiku-4-5"]);
  } finally {
    mounted.unmount();
    t.mock.timers.reset();
  }
});

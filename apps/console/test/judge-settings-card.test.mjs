import test from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import {
  registerConsoleTsLoader,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

// Base UI Select 等原语会在首次模块加载时探测全局 DOM，先安装 happy-dom 再导入组件。
const domEnv = installDom();
const mountDom = (element) => domEnv.mount(element);
test.after(() => domEnv.dispose());

const ui = await import("../../../packages/ui/src/index.ts");
const { ConfirmProvider, ToastProvider, TooltipProvider } = ui;
const { DialogFooterActionsProvider } = await import("../src/components/save-status.tsx");
const { ApiError } = await import("../src/api.ts");
const { JudgeSettingsPanel } = await import("../src/features/ai/judge-settings-card.tsx");
const { EMPTY_JUDGE_SETTINGS, JUDGE_DRAFT_TEST_HINT } = await import("../src/features/ai/judge-model.ts");
const { SystemHealth } = await import("../src/features/observability/system/system-health.tsx");
const { formatJudgeModelsError, useJudgeModels } = await import("../src/features/ai/use-judge-models.ts");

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

function setNativeInputValue(win, input, value) {
  const setter = Object.getOwnPropertyDescriptor(win.HTMLInputElement.prototype, "value").set;
  setter.call(input, value);
  input.dispatchEvent(new win.Event("input", { bubbles: true }));
}

function mountPanel(props) {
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

  const mounted = mountDom(React.createElement(Shell, props));
  return {
    ...mounted,
    rerenderPanel(nextProps) {
      mounted.rerender(React.createElement(Shell, nextProps));
    },
  };
}

function findButtonByText(container, label) {
  return [...container.querySelectorAll("button")].find((btn) =>
    btn.textContent?.trim().includes(label),
  );
}

function makeTestResult(model = "m1") {
  return {
    ok: true,
    latency_ms: 42,
    verdict: {
      model,
      profile_version: "v1",
      question: "q",
      threshold: 0.7,
      outcome: "not_needed",
      category: "normal",
      confidence: 0.9,
      attempts: 1,
    },
  };
}

test("formatJudgeModelsError 覆盖全部 12 个 /models 错误码中文文案", () => {
  const codes = [
    "invalid_judge_protocol",
    "invalid_judge_url",
    "judge_base_url_has_endpoint",
    "judge_key_required",
    "invalid_secret_replacement",
    "judge_credentials_unavailable",
    "judge_auth_failed",
    "judge_rate_limited",
    "judge_http_error",
    "judge_unreachable",
    "judge_models_timeout",
    "judge_models_invalid_response",
  ];
  for (const code of codes) {
    const msg = formatJudgeModelsError(new ApiError("", code, 400));
    assert.ok(msg && !msg.includes(code), `${code} 应映射为中文文案，实际为：${msg}`);
  }
});

test("JudgeSettingsPanel：未配置默认 openai_chat，非法已存协议显「未选择」并要求重选", async () => {
  const m1 = mountPanel({
    settings: EMPTY_JUDGE_SETTINGS,
    onSave: async () => EMPTY_JUDGE_SETTINGS,
    onTest: async () => makeTestResult(),
    onToggleEnabled: async () => EMPTY_JUDGE_SETTINGS,
  });
  try {
    const trigger = m1.container.querySelector('[data-slot="judge-protocol-trigger"]');
    assert.ok(trigger, "应渲染接口协议 Select");
    assert.match(trigger.textContent ?? "", /OpenAI Chat Completions/);
    const urlInput = m1.container.querySelector('input[type="url"]');
    assert.equal(urlInput?.placeholder, "https://api.openai.com/v1");
  } finally {
    m1.unmount();
  }

  const invalidSaved = {
    enabled: false,
    protocol: "",
    base_url: "https://api.openai.com/v1",
    model: "gpt-4o-mini",
    key_set: true,
    timeout_seconds: 15,
    verified: false,
  };
  let savedCount = 0;
  const m2 = mountPanel({
    settings: invalidSaved,
    onSave: async () => {
      savedCount += 1;
      return invalidSaved;
    },
    onTest: async () => makeTestResult(),
    onToggleEnabled: async () => invalidSaved,
  });
  try {
    const trigger = m2.container.querySelector('[data-slot="judge-protocol-trigger"]');
    assert.match(trigger?.textContent ?? "", /未选择/);

    const saveBtn = findButtonByText(m2.container, "保存");
    assert.ok(saveBtn);
    await m2.act(async () => {
      saveBtn.click();
    });
    assert.equal(savedCount, 0, "协议非法时不应提交保存");
    assert.match(m2.container.textContent ?? "", /请选择接口协议|接口协议不支持/);
  } finally {
    m2.unmount();
  }
});

test("JudgeSettingsPanel：四协议切换联动占位与提示、保留地址、清旧模型列表；失败就近弱化提示且不阻断保存", async () => {
  const saved = {
    enabled: false,
    protocol: "openai_chat",
    base_url: "https://relay.example/v1",
    model: "custom-model",
    key_set: true,
    timeout_seconds: 15,
    verified: false,
  };
  const savedPayloads = [];
  const fetchCalls = [];
  let shouldFailFetch = false;

  const mounted = mountPanel({
    settings: saved,
    onSave: async (payload) => {
      savedPayloads.push(payload);
      return { ...saved, ...payload, key_set: true };
    },
    onTest: async () => makeTestResult(),
    onToggleEnabled: async () => saved,
    onFetchModels: async (payload) => {
      fetchCalls.push(payload);
      if (shouldFailFetch) {
        throw new ApiError("", "judge_auth_failed", 401);
      }
      return {
        models: [{ id: "gpt-4o-mini", name: "GPT-4o mini" }],
        truncated: true,
      };
    },
  });
  try {
    // 初始打开已配置卡片即自动拉一次模型
    const ready1 = await flushMicrotasks(mounted, () =>
      Boolean(mounted.container.querySelector('[data-slot="judge-model-custom-badge"]')),
    );
    assert.equal(ready1, true, "当前模型不在列表时应显示「未在列表 · 自定义」");
    assert.equal(fetchCalls.length, 1);
    assert.equal(fetchCalls[0].protocol, "openai_chat");
    assert.match(
      mounted.container.querySelector('[data-slot="judge-models-truncated"]')?.textContent ?? "",
      /只显示前 2000 个/,
    );

    // 手动再拉不受签名去重限制；失败时就近显示中文文案、不显示自定义徽标、不阻断保存
    shouldFailFetch = true;
    const fetchBtn = findButtonByText(mounted.container, "拉取模型");
    assert.ok(fetchBtn);
    await mounted.act(async () => {
      fetchBtn.click();
    });
    const ready2 = await flushMicrotasks(mounted, () =>
      Boolean(mounted.container.querySelector('[data-slot="judge-models-error"]')),
    );
    assert.equal(ready2, true, "拉取失败应就近显示错误提示");
    assert.equal(fetchCalls.length, 2, "手动点击不应受签名去重限制");
    assert.equal(
      mounted.container.querySelector('[data-slot="judge-model-custom-badge"]'),
      null,
      "拉取失败时不应显示「未在列表 · 自定义」",
    );
    assert.equal(
      mounted.container.querySelector('[data-slot="judge-models-error"]').textContent,
      "密钥被拒",
    );

    const saveBtn = findButtonByText(mounted.container, "保存");
    assert.ok(saveBtn);
    await mounted.act(async () => {
      saveBtn.click();
    });
    const savedDone = await flushMicrotasks(mounted, () => savedPayloads.length === 1);
    assert.equal(savedDone, true, "拉取模型失败不应阻断保存");
    assert.equal(savedPayloads[0].protocol, "openai_chat");

    // 切换协议到 Anthropic / Responses / Gemini / Chat：地址不清空、占位和提示联动、旧模型列表被清空
    const pickProtocol = async (label) => {
      const trigger = mounted.container.querySelector('[data-slot="judge-protocol-trigger"]');
      await mounted.act(async () => {
        trigger.focus();
        trigger.dispatchEvent(new mounted.window.KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true, cancelable: true }));
      });
      await flushMicrotasks(mounted, () => mounted.document.body.querySelectorAll('[data-slot="select-item"]').length === 4);
      const opt = [...mounted.document.body.querySelectorAll('[data-slot="select-item"]')].find(
        (el) => el.textContent?.includes(label),
      );
      assert.ok(opt, `应能找到 ${label} 选项`);
      await mounted.act(async () => {
        opt.click();
      });
    };

    const cases = [
      { label: "Anthropic Messages", url: "https://api.anthropic.com/v1", hint: /\/messages/, model: "claude-haiku-4-5" },
      { label: "OpenAI Responses", url: "https://api.openai.com/v1", hint: /\/responses/, model: "gpt-4.1-mini" },
      { label: "Google Gemini", url: "https://generativelanguage.googleapis.com/v1beta", hint: /generateContent/, model: "gemini-2.5-flash" },
      { label: "OpenAI Chat Completions", url: "https://api.openai.com/v1", hint: /\/chat\/completions/, model: "gpt-4o-mini" },
    ];
    for (const c of cases) {
      await pickProtocol(c.label);
      const urlInput = mounted.container.querySelector('input[type="url"]');
      assert.equal(urlInput?.value, "https://relay.example/v1", "切换协议不应清空已填地址");
      assert.equal(urlInput?.placeholder, c.url, c.label);
      assert.match(mounted.container.textContent ?? "", c.hint, c.label);
      const modelInput = mounted.container.querySelector('input[name="model"]');
      assert.equal(modelInput?.placeholder, c.model, c.label);
      assert.equal(
        mounted.container.querySelector('[data-slot="judge-models-truncated"]'),
        null,
        "切换协议应清空旧模型列表及截断提示",
      );
    }
  } finally {
    mounted.unmount();
  }
});

test("useJudgeModels：旧响应晚到（即使忽略 AbortSignal）不得覆盖新列表", async () => {
  const first = createDeferred();
  const second = createDeferred();
  const calls = [];
  let latestState = null;

  function Harness({ protocol }) {
    const models = useJudgeModels({
      form: { protocol, base_url: "https://api.openai.com/v1", key: "sk-1", clear_key: false },
      settings: { base_url: "", key_set: false },
      debounceMs: 0,
      onFetchModels: async (payload, signal) => {
        calls.push({ protocol: payload.protocol, signal });
        return calls.length === 1 ? first.promise : second.promise;
      },
    });
    latestState = models;
    return React.createElement("div", { "data-slot": "models" }, models.models.map((m) => m.id).join(","));
  }

  const mounted = mountDom(React.createElement(Harness, { protocol: "openai_chat" }));
  try {
    assert.equal(calls.length, 1);
    assert.equal(calls[0].protocol, "openai_chat");

    await mounted.act(async () => {
      mounted.rerender(React.createElement(Harness, { protocol: "anthropic" }));
    });
    assert.equal(calls.length, 2);
    assert.equal(calls[1].protocol, "anthropic");
    assert.equal(calls[0].signal.aborted, true, "签名变化时应 abort 旧请求");

    // 新响应先返回
    await mounted.act(async () => {
      second.resolve({ models: [{ id: "claude-haiku-4-5" }] });
    });
    await flushMicrotasks(mounted, () => latestState.models.length === 1);
    assert.deepEqual(latestState.models.map((m) => m.id), ["claude-haiku-4-5"]);

    // 旧响应晚到：即使忽略 signal 正常 resolve，也不得覆盖新列表
    await mounted.act(async () => {
      first.resolve({ models: [{ id: "gpt-stale" }] });
      await new Promise((r) => setImmediate(r));
    });
    assert.deepEqual(latestState.models.map((m) => m.id), ["claude-haiku-4-5"]);
  } finally {
    mounted.unmount();
  }
});

test("JudgeSettingsPanel 回归：保存后清草稿提示；刷新不冲脏草稿；A 试判改 B 保存后清 A 结果", async () => {
  const initial = {
    enabled: false,
    protocol: "openai_chat",
    base_url: "https://api.openai.com/v1",
    model: "model-orig",
    key_set: true,
    timeout_seconds: 15,
    verified: false,
  };
  let savedSettings = initial;
  const savedPayloads = [];

  const mounted = mountPanel({
    settings: initial,
    onSave: async (payload) => {
      savedPayloads.push(payload);
      savedSettings = {
        ...savedSettings,
        protocol: payload.protocol,
        base_url: payload.base_url,
        model: payload.model,
        timeout_seconds: payload.timeout_seconds,
      };
      return savedSettings;
    },
    onTest: async (payload) => makeTestResult(payload.model),
    onToggleEnabled: async () => savedSettings,
  });
  try {
    const modelInput = () => mounted.container.querySelector('input[name="model"]');
    const testBtn = () => findButtonByText(mounted.container, "测试连接 / 试判");
    const saveBtn = () => findButtonByText(mounted.container, "保存");

    // 1. 改成草稿 A -> 后台刷新到达 -> 脏草稿不被冲掉
    await mounted.act(async () => {
      setNativeInputValue(mounted.window, modelInput(), "draft-A");
    });
    assert.equal(modelInput().value, "draft-A");

    const refreshed = { ...initial, model: "server-refreshed", timeout_seconds: 25 };
    await mounted.act(async () => {
      mounted.rerenderPanel({
        settings: refreshed,
        onSave: async (payload) => {
          savedPayloads.push(payload);
          return { ...refreshed, ...payload };
        },
        onTest: async (payload) => makeTestResult(payload.model),
        onToggleEnabled: async () => refreshed,
      });
    });
    assert.equal(modelInput().value, "draft-A", "刷新已存设置不应冲掉脏草稿");

    // 2. 草稿 A 试判 -> 显示草稿提示 -> 保存 A -> 清草稿提示但保留结果
    await mounted.act(async () => {
      testBtn().click();
    });
    assert.equal(
      await flushMicrotasks(mounted, () => Boolean(mounted.container.textContent?.includes(JUDGE_DRAFT_TEST_HINT))),
      true,
      "草稿试判应显示未保存提示",
    );
    assert.match(mounted.container.querySelector('[data-slot="notice"]')?.textContent ?? "", /测试通过/);

    await mounted.act(async () => {
      saveBtn().click();
    });
    assert.equal(
      await flushMicrotasks(mounted, () => savedPayloads.length === 1 && !mounted.container.textContent?.includes(JUDGE_DRAFT_TEST_HINT)),
      true,
      "保存同草稿后应清除草稿提示",
    );
    assert.match(mounted.container.querySelector('[data-slot="notice"]')?.textContent ?? "", /测试通过/, "保存同草稿后应保留试判结果");

    // 3. 改成草稿 B -> 试判 B -> 再改成 C -> 保存 C -> B 的试判结果应被清掉
    await mounted.act(async () => {
      setNativeInputValue(mounted.window, modelInput(), "draft-B");
    });
    await mounted.act(async () => {
      testBtn().click();
    });
    assert.equal(
      await flushMicrotasks(mounted, () => Boolean(mounted.container.textContent?.includes(JUDGE_DRAFT_TEST_HINT))),
      true,
    );

    await mounted.act(async () => {
      setNativeInputValue(mounted.window, modelInput(), "draft-C");
    });
    await mounted.act(async () => {
      saveBtn().click();
    });
    const clearedOld = await flushMicrotasks(
      mounted,
      () => savedPayloads.length === 2 && !mounted.container.querySelector('[data-slot="notice"]')?.textContent?.includes("测试通过"),
    );
    assert.equal(savedPayloads.length, 2, "保存 C 应实际触发 onSave");
    assert.equal(savedPayloads[1].model, "draft-C");
    assert.equal(clearedOld, true, "保存的 C 与试判时的 B 不一致时，应清掉旧试判结果");
  } finally {
    mounted.unmount();
  }
});

test("W4R3-04：SystemHealth 的判断模型/dsh/NetBucket 异常徽标均使用 soft 胶囊底衬", () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, refetchOnMount: false } },
  });
  client.setQueryData(["observe-system-health"], {
    observed_at: "2026-12-30T08:00:00Z",
    center: {
      environment: { weir_version: "dev", os: "windows", arch: "amd64" },
      host: null,
      netbucket: { status: "not_ready", v4_ready: false, v6_ready: false },
    },
    netbucket: { status: "not_ready", v4_ready: false, v6_ready: false },
    gates: [],
    dsh: {
      health: { state: "failed", code: "runtime_failed", observed_at: "2026-12-30T07:50:00Z", version: "1.0" },
      plugin_verified: false,
      background_enabled: false,
    },
    judge: {
      state: "failed",
      code: "invalid_judge_protocol",
      observed_at: "2026-12-30T07:50:00Z",
      model: "gpt-4o-mini",
    },
    worker_policy_revision: "r1",
  });

  const mounted = mountDom(
    React.createElement(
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
              React.createElement(SystemHealth, { active: true, pick: () => null }),
            ),
          ),
        ),
      ),
    ),
  );
  try {
    const badges = [...mounted.container.querySelectorAll('[data-slot="badge"]')];
    const findBadge = (txt) => badges.find((el) => el.textContent?.trim() === txt);
    const nb = findBadge("未就绪");
    const dsh = findBadge("运行失败");
    const judge = findBadge("异常");

    assert.ok(nb && dsh && judge);
    assert.equal(judge.getAttribute("data-variant"), "soft");
    assert.match(judge.className, /bg-\[var\(--weir-bad-soft\)\]/, "异常态应有胶囊底衬 class");
    assert.equal(judge.className, dsh.className);
    assert.equal(judge.className, nb.className);
    assert.match(mounted.container.textContent ?? "", /接口协议不支持，请从列表选择/);
  } finally {
    mounted.unmount();
  }
});

test("W5-H4：JudgeSettingsPanel 模型框有值且浮层关闭时按 Esc 不清空模型且不触发「请输入模型」", async () => {
  const initial = {
    enabled: false,
    protocol: "gemini",
    base_url: "https://generativelanguage.googleapis.com/v1beta",
    model: "",
    key_set: true,
    timeout_seconds: 15,
    verified: false,
  };
  const mounted = mountPanel({
    settings: initial,
    onSave: async (payload) => ({ ...initial, ...payload }),
    onTest: async () => makeTestResult("gemini-2.5-pro"),
    onToggleEnabled: async () => initial,
  });
  try {
    const modelInput = mounted.container.querySelector('input[name="model"]');
    assert.ok(modelInput, "应渲染模型输入框");

    const outerEscEvents = [];
    const onKeyDown = (e) => {
      if (e.key === "Escape") outerEscEvents.push(e);
    };
    mounted.container.addEventListener("keydown", onKeyDown);

    await mounted.act(async () => {
      modelInput.focus();
      setNativeInputValue(mounted.window, modelInput, "gemini-2.5-pro");
    });
    assert.equal(modelInput.value, "gemini-2.5-pro");

    // 第 1 次 Esc 关掉输入时打开的下拉；第 2 次 Esc（浮层已关）不应清空值或触发必填错误
    await mounted.act(async () => {
      modelInput.dispatchEvent(
        new mounted.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }),
      );
    });
    await flushMicrotasks(mounted, () => modelInput.getAttribute("aria-expanded") === "false");
    outerEscEvents.length = 0;

    await mounted.act(async () => {
      modelInput.dispatchEvent(
        new mounted.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }),
      );
    });
    // 模拟外层弹窗弹出确认框导致输入框失焦触发 Field 校验
    await mounted.act(async () => {
      modelInput.blur();
    });

    assert.equal(modelInput.value, "gemini-2.5-pro", "浮层关闭后按 Esc 不应清空模型值");
    assert.equal(outerEscEvents.length, 1, "浮层关闭后按 Esc 应照常冒泡到外层容器");
    assert.doesNotMatch(mounted.container.textContent ?? "", /请输入模型/);
    mounted.container.removeEventListener("keydown", onKeyDown);
  } finally {
    mounted.unmount();
  }
});

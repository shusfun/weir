import test from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const domEnv = installDom();
test.after(() => domEnv.dispose());

const ui = await import("../../../packages/ui/src/index.ts");
const { Badge, ConfirmProvider, MotionProvider, ToastProvider, TooltipProvider } = ui;
const { DialogFooterActionsProvider } = await import("../src/components/save-status.tsx");
const { JudgeSettingsPanel } = await import("../src/features/ai/judge-settings-card.tsx");
const { SystemHealth } = await import("../src/features/observability/system/system-health.tsx");

function findButtonByText(container, label) {
  return [...container.querySelectorAll("button")].find((btn) =>
    btn.textContent?.trim().includes(label),
  );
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

function makeTestResult() {
  return {
    ok: true,
    latency_ms: 42,
    verdict: {
      model: "gpt-4o-mini",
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

function mountJudgePanel(tier) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  const settings = {
    enabled: false,
    protocol: "openai_chat",
    base_url: "https://api.openai.com/v1",
    model: "gpt-4o-mini",
    key_set: true,
    timeout_seconds: 15,
    verified: false,
  };

  function Shell() {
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
      MotionProvider,
      { tier },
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
                React.createElement(
                  DialogFooterActionsProvider,
                  { value: localController },
                  React.createElement(JudgeSettingsPanel, {
                    settings,
                    onSave: async () => settings,
                    onTest: async () => makeTestResult(),
                    onToggleEnabled: async () => settings,
                    onClearConfig: async () => {},
                  }),
                  React.createElement("div", { "data-slot": "test-footer" }, actions),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
  return domEnv.mount(React.createElement(Shell));
}

test("W4R4-01：JudgeSettingsPanel 不自绘 sticky 渐隐层、不用 IntersectionObserver 或 closest 查视口", () => {
  let observerUsed = false;
  const prevIO = globalThis.IntersectionObserver;
  globalThis.IntersectionObserver = class {
    constructor() {
      observerUsed = true;
    }
    observe() {}
    disconnect() {}
  };
  let closestViewportCalled = false;
  const prevClosest = domEnv.window.Element.prototype.closest;
  domEnv.window.Element.prototype.closest = function (selector) {
    if (String(selector).includes("scroll-area-viewport")) {
      closestViewportCalled = true;
    }
    return prevClosest.call(this, selector);
  };

  const mounted = mountJudgePanel("balanced");
  try {
    assert.equal(observerUsed, false, "不应创建 IntersectionObserver 自绘底部渐隐");
    assert.equal(closestViewportCalled, false, "不应通过 closest('[data-slot=\"scroll-area-viewport\"]') 跨层查弹窗视口");
    const stickyFade = [...mounted.container.querySelectorAll('[aria-hidden="true"]')].find(
      (el) => el.className.includes("sticky") && el.className.includes("linear-gradient"),
    );
    assert.equal(stickyFade, undefined, "不应渲染自绘 sticky 底部渐变层");
  } finally {
    domEnv.window.Element.prototype.closest = prevClosest;
    globalThis.IntersectionObserver = prevIO;
    mounted.unmount();
  }
});

test("W4R4-01：试判后对「结果框 + 清空配置」外层容器调用 scrollIntoView，并尊重 motionTier", async () => {
  for (const [tier, expectedBehavior] of [
    ["balanced", "smooth"],
    ["lite", "auto"],
  ]) {
    const calls = [];
    const prevScrollIntoView = domEnv.window.Element.prototype.scrollIntoView;
    domEnv.window.Element.prototype.scrollIntoView = function (options) {
      calls.push({ el: this, options });
    };
    const mounted = mountJudgePanel(tier);
    try {
      const testBtn = findButtonByText(mounted.container, "测试连接 / 试判");
      assert.ok(testBtn, "应渲染试判按钮");
      await mounted.act(async () => {
        testBtn.click();
      });
      const done = await flushMicrotasks(mounted, () => calls.length > 0);
      assert.equal(done, true, `${tier} 档试判后应触发 scrollIntoView`);
      const last = calls[calls.length - 1];
      assert.deepEqual(
        last.options,
        { block: "nearest", behavior: expectedBehavior },
        `${tier} 档 scrollIntoView 参数应为 block=nearest, behavior=${expectedBehavior}`,
      );
      const notice = mounted.container.querySelector('[data-slot="notice"]');
      const clearBtn = findButtonByText(mounted.container, "清空配置");
      assert.ok(notice && clearBtn, "应同时渲染试判结果框与清空配置按钮");
      assert.equal(
        last.el.contains(notice) && last.el.contains(clearBtn),
        true,
        "scrollIntoView 目标须为同时包裹结果框与清空配置的外层容器",
      );
    } finally {
      domEnv.window.Element.prototype.scrollIntoView = prevScrollIntoView;
      mounted.unmount();
    }
  }
});

test("W4R4-03：SystemHealth 判断模型行补齐诊断勾选框，与 dsh 行同构", () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, refetchOnMount: false } },
  });
  client.setQueryData(["observe-system-health"], {
    observed_at: "2026-12-30T08:00:00Z",
    center: {
      environment: { weir_version: "dev", os: "windows", arch: "amd64" },
      host: null,
    },
    gates: [],
    dsh: {
      health: { state: "disabled", observed_at: "2026-12-30T07:50:00Z", version: "1.0" },
      plugin_verified: false,
      background_enabled: false,
    },
    judge: {
      state: "disabled",
      observed_at: "2026-12-30T07:50:00Z",
    },
    worker_policy_revision: "r1",
  });

  const picked = [];
  const mounted = domEnv.mount(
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
              React.createElement(SystemHealth, {
                active: true,
                pick: (kind, id, name) => {
                  picked.push({ kind, id, name });
                  return React.createElement("input", {
                    type: "checkbox",
                    "data-pick": `${kind}:${id}`,
                    "aria-label": `选择${name}`,
                  });
                },
              }),
            ),
          ),
        ),
      ),
    ),
  );
  try {
    assert.ok(
      picked.some((p) => p.kind === "dsh" && p.id === "current"),
      "dsh 行应渲染诊断勾选框",
    );
    assert.ok(
      picked.some((p) => p.kind === "judge" && p.id === "current" && p.name === "判断模型状态"),
      "判断模型行应调用 pick('judge', 'current', '判断模型状态') 与 dsh 行同构",
    );
    assert.ok(
      mounted.container.querySelector('[data-pick="judge:current"]'),
      "DOM 中应渲染判断模型行的诊断勾选框",
    );
  } finally {
    mounted.unmount();
  }
});

test("W4R4-03：Badge variant=soft tone=neutral 使用 --weir-fill/--weir-line 提升底衬对比，且 bg-transparent 可覆盖", () => {
  const mounted = domEnv.mount(
    React.createElement(
      "div",
      null,
      React.createElement(Badge, { id: "b-neutral", variant: "soft", tone: "neutral" }, "未启用"),
      React.createElement(
        Badge,
        { id: "b-unknown", variant: "soft", tone: "neutral", className: "border-dashed bg-transparent" },
        "未知",
      ),
    ),
  );
  try {
    const neutral = mounted.document.getElementById("b-neutral");
    const unknown = mounted.document.getElementById("b-unknown");
    assert.match(neutral.className, /bg-\[var\(--weir-fill\)\]/, "neutral soft 底衬应使用 --weir-fill");
    assert.match(neutral.className, /border-\[var\(--weir-line\)\]/, "neutral soft 描边应使用 --weir-line");
    assert.match(unknown.className, /\bbg-transparent\b/, "未知胶囊传入 bg-transparent 时应能正常覆盖");
    assert.doesNotMatch(unknown.className, /bg-\[var\(--weir-fill\)\]/, "tailwind-merge 应清除被覆盖的底色类");
  } finally {
    mounted.unmount();
  }
});

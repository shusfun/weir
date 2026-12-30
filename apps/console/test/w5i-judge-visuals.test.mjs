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
const { ConfirmProvider, ToastProvider, TooltipProvider } = ui;
const { DialogFooterActionsProvider } = await import("../src/components/save-status.tsx");
const { JudgeModelField } = await import("../src/features/ai/judge-model-field.tsx");
const { JudgeSettingsPanel } = await import("../src/features/ai/judge-settings-card.tsx");
const { JudgeTestResultNotice } = await import("../src/features/ai/judge-test-result.tsx");
const { JUDGE_PROTOCOLS, JUDGE_PROTOCOL_META } = await import("../src/features/ai/judge-protocol.ts");
const { EMPTY_JUDGE_SETTINGS } = await import("../src/features/ai/judge-model.ts");
const { SystemHealth } = await import("../src/features/observability/system/system-health.tsx");

function wrap(node) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, refetchOnMount: false } },
  });
  const noopCtrl = { register() {}, clear() {} };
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
            React.createElement(DialogFooterActionsProvider, { value: noopCtrl }, node),
          ),
        ),
      ),
    ),
  );
}

test("VA2-01：JudgeModelField 拉取失败提示使用语义错误色 --weir-bad-ink 而非中性灰 --weir-ink-2", () => {
  const mounted = domEnv.mount(
    wrap(
      React.createElement(JudgeModelField, {
        value: "gemini-2.5-flash",
        placeholder: "gemini-2.5-flash",
        disabled: false,
        modelsState: {
          models: [],
          loading: false,
          error: "密钥被拒",
          truncated: false,
          fetchedSignature: "",
        },
        onChange: () => {},
        onFetch: () => {},
      }),
    ),
  );
  try {
    const errEl = mounted.container.querySelector('[data-slot="judge-models-error"]');
    assert.ok(errEl, "应渲染 judge-models-error");
    assert.equal(errEl.textContent, "密钥被拒");
    assert.match(errEl.className, /text-\[var\(--weir-bad-ink\)\]/, "错误提示应使用 --weir-bad-ink");
    assert.doesNotMatch(errEl.className, /text-\[var\(--weir-ink-2\)\]/, "错误提示不应再用中性灰 --weir-ink-2");
  } finally {
    mounted.unmount();
  }
});

test("VA2-02：JudgeSettingsPanel 双列布局中接口协议常驻简短说明行，与接口地址保持行高对齐", () => {
  const mounted = domEnv.mount(
    wrap(
      React.createElement(JudgeSettingsPanel, {
        settings: EMPTY_JUDGE_SETTINGS,
        onSave: async () => EMPTY_JUDGE_SETTINGS,
        onTest: async () => { throw new Error("unused"); },
        onToggleEnabled: async () => EMPTY_JUDGE_SETTINGS,
      }),
    ),
  );
  try {
    const protoField = mounted.container.querySelector('[data-slot="judge-protocol-trigger"]')?.closest('[data-slot="field"]');
    assert.ok(protoField, "应渲染接口协议 Field");
    const msg = protoField.querySelector('[data-slot="field-message"]');
    assert.ok(msg?.textContent?.trim(), "接口协议在有效协议下也应有常驻简短说明");
  } finally {
    mounted.unmount();
  }
});

test("VA1-08 / VA2-04① / VA3-05：所有协议 baseUrlHint 的路径片段均以 whitespace-nowrap code 包裹防止断行", async () => {
  const { splitJudgeHintSegments } = await import("../src/features/ai/judge-protocol.ts");
  assert.equal(typeof splitJudgeHintSegments, "function", "应导出 splitJudgeHintSegments");

  for (const proto of JUDGE_PROTOCOLS) {
    const hint = JUDGE_PROTOCOL_META[proto].baseUrlHint;
    const segments = splitJudgeHintSegments(hint);
    assert.equal(segments.map((s) => s.text).join(""), hint, `${proto} 拆分拼回须与原文一致`);
    assert.ok(segments.some((s) => s.isCode && s.text.startsWith("/")), `${proto} 应识别路径片段`);
  }

  const mounted = domEnv.mount(
    wrap(
      React.createElement(JudgeSettingsPanel, {
        settings: {
          enabled: false,
          protocol: "gemini",
          base_url: "https://generativelanguage.googleapis.com/v1beta",
          model: "gemini-2.5-flash",
          key_set: true,
          timeout_seconds: 15,
          verified: false,
        },
        onSave: async () => EMPTY_JUDGE_SETTINGS,
        onTest: async () => { throw new Error("unused"); },
        onToggleEnabled: async () => EMPTY_JUDGE_SETTINGS,
      }),
    ),
  );
  try {
    const urlField = mounted.container.querySelector('input[type="url"]')?.closest('[data-slot="field"]');
    assert.ok(urlField);
    const codes = [...urlField.querySelectorAll('[data-slot="field-message"] code')];
    const endpointCode = codes.find((el) => el.textContent === "/models/<模型>:generateContent");
    assert.ok(endpointCode, "Gemini 路径片段应被包进 <code>");
    assert.match(endpointCode.className, /\bwhitespace-nowrap\b/, "路径片段 <code> 必须禁止折行");
  } finally {
    mounted.unmount();
  }
});

test("VA1-09 / VA2-04②：启用判断模型未验证提示两句之间有句号分隔", () => {
  const mounted = domEnv.mount(
    wrap(
      React.createElement(JudgeSettingsPanel, {
        settings: EMPTY_JUDGE_SETTINGS,
        onSave: async () => EMPTY_JUDGE_SETTINGS,
        onTest: async () => { throw new Error("unused"); },
        onToggleEnabled: async () => EMPTY_JUDGE_SETTINGS,
      }),
    ),
  );
  try {
    assert.match(
      mounted.container.textContent ?? "",
      /先测试通过再启用。判断准则与置信度阈值/,
      "两句提示之间应补句号分隔",
    );
  } finally {
    mounted.unmount();
  }
});

test("VA2-05 / VA2-07②：试判结果标题无下划线/非链接，结果框下方说明试判不计入顶栏状态", () => {
  const result = {
    ok: true,
    latency_ms: 12,
    verdict: {
      model: "gemini-2.5-flash",
      profile_version: "v1",
      question: "q",
      threshold: 0.7,
      outcome: "suspicious",
      category: "suspicious",
      confidence: 0.91,
      attempts: 1,
    },
  };
  const mounted = domEnv.mount(wrap(React.createElement(JudgeTestResultNotice, { result })));
  try {
    const strong = mounted.container.querySelector('[data-slot="notice"] strong');
    assert.ok(strong);
    assert.equal(strong.textContent, "测试通过");
    assert.equal(strong.closest("a"), null, "测试通过不应包裹在链接里");
    assert.doesNotMatch(strong.className, /\bunderline\b/, "测试通过不应带 underline 类");

    const topbarHint = mounted.container.querySelector('[data-slot="judge-test-topbar-hint"]');
    assert.ok(topbarHint, "应在试判结果框下方渲染顶栏口径说明");
    assert.equal(topbarHint.textContent, "试判不计入顶栏状态，顶栏只反映真实判断结果");
  } finally {
    mounted.unmount();
  }
});

test("VA3-03：SystemHealth 的 dsh 与判断模型行结构对称、副文齐备、诊断框顶对齐、明细行紧凑", () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, refetchOnMount: false } },
  });
  client.setQueryData(["observe-system-health"], {
    observed_at: "2026-12-30T08:00:00Z",
    center: { environment: { weir_version: "dev", os: "windows", arch: "amd64" }, host: null },
    gates: [],
    dsh: {
      health: { state: "disabled", observed_at: "2026-12-30T07:50:00Z", version: "1.0" },
      plugin_verified: false,
      background_enabled: false,
    },
    judge: {
      state: "failed",
      code: "judge_http_error",
      observed_at: "2026-12-30T07:50:00Z",
      model: "gemini-2.5-flash",
    },
    worker_policy_revision: "r1",
  });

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
                pick: (_k, _id, name) => React.createElement("input", { type: "checkbox", "aria-label": name }),
              }),
            ),
          ),
        ),
      ),
    ),
  );
  try {
    const headers = [...mounted.container.querySelectorAll('[data-slot="section-header"]')];
    const findRow = (title) => headers.find((el) => el.querySelector("strong")?.textContent?.trim() === title);
    const dshHeader = findRow("dsh");
    const judgeHeader = findRow("判断模型");
    assert.ok(dshHeader && judgeHeader);

    assert.equal(dshHeader.querySelector("p")?.textContent, "托管 AI 助手进程状态", "dsh 行应补齐同级说明副文");
    assert.match(dshHeader.className, /\bitems-start\b/, "dsh 行诊断勾选框应与标题首行对齐");
    assert.match(judgeHeader.className, /\bitems-start\b/, "判断模型行诊断勾选框应与标题首行对齐");

    const dshRow = dshHeader.closest('[data-slot="inset-row"]');
    const judgeRow = judgeHeader.closest('[data-slot="inset-row"]');
    const dshMeta = dshRow?.querySelector(".stack-tight");
    const judgeMeta = judgeRow?.querySelector(".stack-tight");
    assert.ok(dshMeta && judgeMeta, "dsh 与判断模型明细均应使用紧凑的 stack-tight");
    assert.match(judgeMeta.textContent ?? "", /采集于 .* · 模型 gemini-2\.5-flash/, "判断模型采集时间与模型应紧凑同行");
  } finally {
    mounted.unmount();
  }
});

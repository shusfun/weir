import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const domEnv = installDom();
test.after(() => domEnv.dispose());

const here = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(here, "..");

const ui = await import("../../../packages/ui/src/index.ts");
const { ConfirmProvider, ToastProvider, TooltipProvider } = ui;
const { DialogFooterActionsProvider } = await import("../src/components/save-status.tsx");
const { JudgeSettingsPanel } = await import("../src/features/ai/judge-settings-card.tsx");
const { JudgeTestResultNotice } = await import("../src/features/ai/judge-test-result.tsx");
const { JudgeModelField } = await import("../src/features/ai/judge-model-field.tsx");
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

test("W5VA4G4-03：observe.tsx 的 pick 勾选框排版高度仅占一行 --weir-leading-body 且热区保持 ≥ --weir-tap-touch", () => {
  const src = fs.readFileSync(path.join(consoleDir, "src", "pages", "observe.tsx"), "utf8");
  const pickBlock = src.match(/const pick = [\s\S]*?;\s*\};/)?.[0] ?? "";
  assert.ok(pickBlock, "应找到 pick 定义");
  assert.match(
    pickBlock,
    /-my-\[calc\(\(var\(--weir-tap-touch\)-var\(--weir-leading-body\)\)\/2\)\]|h-\[var\(--weir-leading-body\)\]/,
    "pick 容器排版高度应抵消至单行 --weir-leading-body，避免把勾选框中心推低 12px",
  );
  assert.match(
    pickBlock,
    /--weir-tap-touch/,
    "pick 仍应保持 ≥44px (--weir-tap-touch) 的点击热区",
  );
});

test("W5VA4G4-01：SystemHealth 判断模型行元数据去掉整行 break-all，模型名单独包 wrap-anywhere 行内块", () => {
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
    const judgeHeader = [...mounted.container.querySelectorAll('[data-slot="section-header"]')].find(
      (el) => el.querySelector("strong")?.textContent?.trim() === "判断模型",
    );
    const judgeRow = judgeHeader?.closest('[data-slot="inset-row"]');
    const metaLine = [...(judgeRow?.querySelectorAll("small") ?? [])].find((el) =>
      el.textContent?.includes("gemini-2.5-flash"),
    );
    assert.ok(metaLine, "应渲染包含模型名的判断模型元数据行");
    assert.doesNotMatch(metaLine.className, /\bbreak-all\b/, "整行 metadata 不应加 break-all");
    const modelSpan = [...metaLine.querySelectorAll("span")].find((el) =>
      el.textContent?.includes("gemini-2.5-flash"),
    );
    assert.ok(modelSpan, "模型名应单独包在行内块 span 中");
    assert.match(modelSpan.className, /\binline-block\b/, "模型名 span 应为 inline-block 优先整词换行");
    assert.match(modelSpan.className, /\bwrap-anywhere\b/, "模型名 span 应使用 wrap-anywhere");
  } finally {
    mounted.unmount();
  }
});

test("W5VA4G1-06 / W5VA4G3-05：开关下方两句提示合并为单段连续文字，不靠 flex gap 分隔", () => {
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
    const el = [...mounted.container.querySelectorAll("p, div")].find((node) => {
      const txt = node.textContent ?? "";
      return txt.includes("先测试通过再启用。") && txt.includes("AI 偏好与观察点") && node.tagName === "P";
    });
    assert.ok(el, "两句提示应合并为单个 <p> 连续文字段落，不要拆成两个 span 配 flex gap");
    assert.doesNotMatch(el.className, /\bgap-x-/, "提示段落不应使用 gap-x-* 拉开句号后空隙");
    assert.match(el.textContent ?? "", /先测试通过再启用。判断准则与置信度阈值/);
  } finally {
    mounted.unmount();
  }
});

test("W5VA4G3-04：JudgeTestResultNotice 标题前渲染与 Notice 语义一致的小图标", () => {
  const makeResult = (ok) => ({
    ok,
    latency_ms: 12,
    verdict: {
      model: "gemini-2.5-flash",
      profile_version: "v1",
      question: "q",
      threshold: 0.7,
      outcome: ok ? "suspicious" : "unknown",
      category: ok ? "suspicious" : "unknown",
      confidence: ok ? 0.91 : null,
      attempts: 1,
    },
  });

  const mOk = domEnv.mount(wrap(React.createElement(JudgeTestResultNotice, { result: makeResult(true) })));
  try {
    const title = mOk.container.querySelector('[data-slot="notice"] strong');
    const icon = title?.parentElement?.querySelector("svg");
    assert.ok(icon, "测试通过标题前应渲染语义对勾图标");
    assert.equal(icon.getAttribute("aria-hidden"), "true");
  } finally {
    mOk.unmount();
  }

  const mBad = domEnv.mount(wrap(React.createElement(JudgeTestResultNotice, { result: makeResult(false) })));
  try {
    const title = mBad.container.querySelector('[data-slot="notice"] strong');
    const icon = title?.parentElement?.querySelector("svg");
    assert.ok(icon, "测试失败标题前应渲染语义错误图标");
    assert.equal(icon.getAttribute("aria-hidden"), "true");
  } finally {
    mBad.unmount();
  }
});

test("W5VA4G2-01：JudgeModelField 拉取失败提示前带语义错误小图标", () => {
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
    const icon = errEl.querySelector("svg");
    assert.ok(icon, "错误提示前应渲染语义错误小图标避免像链接");
    assert.equal(icon.getAttribute("aria-hidden"), "true");
  } finally {
    mounted.unmount();
  }
});

test("W5VA4G4-04：SystemHealth 的 NetBucket 两条索引状态统一排在胶囊下方各占一行", () => {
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
    gates: [],
    dsh: {
      health: { state: "disabled", observed_at: "2026-12-30T07:50:00Z", version: "1.0" },
      plugin_verified: false,
      background_enabled: false,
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
    const nbHeader = [...mounted.container.querySelectorAll('[data-slot="section-header"]')].find(
      (el) => el.querySelector("strong")?.textContent?.trim() === "NetBucket 地域分桶索引",
    );
    const nbRow = nbHeader?.closest('[data-slot="inset-row"]');
    const badge = nbRow?.querySelector('[data-slot="badge"]');
    const list = nbRow?.querySelector('[data-slot="netbucket-indexes"]');
    assert.ok(badge && list, "NetBucket 两条索引状态应独立放在胶囊下方的容器内");
    assert.equal(badge.parentElement?.contains(list), false, "两条索引状态不应和胶囊混在同一 inline flex 行");
    assert.match(list.className, /\bgrid\b|\bstack-tight\b/, "两条索引状态应纵向统一各占一行");
    assert.equal(list.children.length, 2, "应包含 IPv4 与 IPv6 两条索引项");
  } finally {
    mounted.unmount();
  }
});

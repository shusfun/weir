import test from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { mountDom } from "../../../packages/ui/test/dom-mount.mjs";
import {
  createConsoleRenderer,
  findNodes,
  parseHtmlNodes,
  registerConsoleTsLoader,
  textOf,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const ui = await import("../../../packages/ui/src/index.ts");
const { PasswordInput, ToastProvider, ConfirmProvider, TooltipProvider } = ui;
const { JudgeTestResultNotice } = await import("../src/features/ai/judge-test-result.tsx");
const judgeModel = await import("../src/features/ai/judge-model.ts");
const { SystemHealth } = await import("../src/features/observability/system/system-health.tsx");
const actionMod = await import("../src/lib/action.ts");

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

const isToggleBtn = (n) =>
  n.tag === "button" &&
  (n.attrs["aria-label"] === "显示密码" || n.attrs["aria-label"] === "隐藏密码");

test("PasswordInput 受控值为空时不渲染显隐按钮，有值与非受控时渲染", () => {
  const emptyHtml = renderToStaticMarkup(
    React.createElement(PasswordInput, {
      value: "",
      placeholder: "已设置（不回显）",
      onChange: () => {},
    }),
  );
  const emptyDoc = parseHtmlNodes(emptyHtml);
  assert.equal(findNodes(emptyDoc, isToggleBtn).length, 0, "受控空值不应渲染眼睛切换按钮");
  const emptyInput = findNodes(emptyDoc, (n) => n.tag === "input")[0];
  assert.equal(emptyInput?.attrs.type, "password");

  const filledHtml = renderToStaticMarkup(
    React.createElement(PasswordInput, {
      value: "x",
      onChange: () => {},
    }),
  );
  const filledDoc = parseHtmlNodes(filledHtml);
  assert.equal(findNodes(filledDoc, isToggleBtn).length, 1, "受控有值时应渲染眼睛切换按钮");

  const uncontrolledHtml = renderToStaticMarkup(
    React.createElement(PasswordInput, { defaultValue: "" }),
  );
  const uncontrolledDoc = parseHtmlNodes(uncontrolledHtml);
  assert.equal(findNodes(uncontrolledDoc, isToggleBtn).length, 1, "非受控模式应保留眼睛切换按钮");
});

test("PasswordInput 从有值切换为明文后清空，按钮消失并复位为 password 类型", () => {
  function ControlledPassword() {
    const [value, setValue] = React.useState("");
    return React.createElement(PasswordInput, {
      value,
      onChange: (e) => setValue(e.target.value),
    });
  }

  const mounted = mountDom(React.createElement(ControlledPassword));
  try {
    const getInput = () => mounted.container.querySelector("input");
    const getToggle = () =>
      mounted.container.querySelector('button[aria-label="显示密码"], button[aria-label="隐藏密码"]');
    const valueSetter = Object.getOwnPropertyDescriptor(
      mounted.window.HTMLInputElement.prototype,
      "value",
    ).set;
    const setInputValue = (nextValue) => {
      const input = getInput();
      assert.ok(input, "应渲染 input 元素");
      mounted.act(() => {
        valueSetter.call(input, nextValue);
        input.dispatchEvent(new mounted.window.Event("input", { bubbles: true }));
      });
    };

    // 1. value="" 无显隐按钮；value="x" 有
    assert.equal(getToggle(), null, "初始空值不应存在切换按钮");
    assert.equal(getInput()?.type, "password");

    setInputValue("x");
    assert.equal(getInput()?.value, "x", "受控输入值应更新为 x");
    let btn = getToggle();
    assert.ok(btn, "输入 x 后应存在切换按钮");

    // 2. 点击后 input.type === "text"、aria-pressed="true"
    mounted.act(() => {
      btn.click();
    });
    assert.equal(getInput()?.type, "text", "点击切换后应变为明文 text 类型");
    assert.equal(getToggle()?.getAttribute("aria-pressed"), "true", "点击切换后 aria-pressed 应为 true");

    // 3. 改成空值后按钮消失、type === "password"
    setInputValue("");
    assert.equal(getInput()?.value, "", "受控输入值应清空");
    assert.equal(getToggle(), null, "清空后切换按钮应消失");
    assert.equal(getInput()?.type, "password", "清空后应复位为 password 类型");

    // 4. 再输入非空值后按钮重新出现且 type === "password"、aria-pressed="false"
    setInputValue("new-secret");
    assert.equal(getInput()?.value, "new-secret", "受控输入值应更新为 new-secret");
    btn = getToggle();
    assert.ok(btn, "再次输入后应重新出现切换按钮");
    assert.equal(getInput()?.type, "password", "再次输入后不应直接明文显示");
    assert.equal(btn.getAttribute("aria-pressed"), "false", "再次输入后切换按钮 aria-pressed 应为 false");
  } finally {
    mounted.unmount();
  }
});

test("JudgeTestResultNotice 仅在 draft=true 时展示未保存草稿试判提示", () => {
  const result = {
    ok: false,
    latency_ms: 3,
    verdict: {
      model: "gpt-4o-mini",
      profile_version: "v1",
      question: "q",
      threshold: 0.7,
      outcome: "unknown",
      category: "unknown",
      confidence: 0,
      code: "judge_auth_failed",
      attempts: 1,
    },
  };

  const hintText = judgeModel.JUDGE_DRAFT_TEST_HINT;
  assert.ok(typeof hintText === "string" && hintText.length > 0, "应导出 JUDGE_DRAFT_TEST_HINT 常量");

  const draftHtml = renderToStaticMarkup(
    React.createElement(JudgeTestResultNotice, { result, draft: true }),
  );
  assert.ok(draftHtml.includes(hintText), "草稿试判结果框应展示未保存提示文案");

  const savedHtml = renderToStaticMarkup(
    React.createElement(JudgeTestResultNotice, { result, draft: false }),
  );
  assert.equal(savedHtml.includes(hintText), false, "已保存配置试判不应展示未保存提示文案");

  const defaultHtml = renderToStaticMarkup(
    React.createElement(JudgeTestResultNotice, { result }),
  );
  assert.equal(defaultHtml.includes(hintText), false, "默认（未传 draft）不应展示未保存提示文案");
});

test("SystemHealth 失败态判断模型行与 NetBucket / dsh 失败态 Badge 同 variant 同 tone 同类名", () => {
  const snapshot = {
    observed_at: "2026-12-30T07:46:41Z",
    center: {
      environment: { weir_version: "dev", os: "windows", arch: "amd64" },
      host: null,
      netbucket: { status: "not_ready", v4_ready: false, v6_ready: false },
    },
    netbucket: { status: "not_ready", v4_ready: false, v6_ready: false },
    gates: [],
    dsh: {
      health: { state: "failed", code: "runtime_failed", observed_at: "2026-12-30T07:46:40Z", version: "1.0" },
      plugin_verified: false,
      background_enabled: false,
    },
    judge: {
      state: "failed",
      code: "judge_http_error",
      observed_at: "2026-12-30T07:46:40Z",
      model: "gpt-4o-mini",
    },
    worker_policy_revision: "r1",
  };

  const html = render(
    React.createElement(SystemHealth, {
      active: true,
      pick: () => null,
    }),
    (client) => {
      client.setQueryData(["observe-system-health"], snapshot);
    },
  );
  const doc = parseHtmlNodes(html);
  const badges = findNodes(doc, (n) => n.attrs["data-slot"] === "badge");
  const findBadgeByText = (label) => badges.find((b) => textOf(b).trim() === label);

  const netbucketBadge = findBadgeByText("未就绪");
  const dshBadge = findBadgeByText("运行失败");
  const judgeBadge = findBadgeByText("异常");

  assert.ok(netbucketBadge, "应渲染 NetBucket 未就绪徽标");
  assert.ok(dshBadge, "应渲染 dsh 运行失败徽标");
  assert.ok(judgeBadge, "应渲染判断模型异常徽标");
  assert.equal(judgeBadge.attrs["data-variant"], dshBadge.attrs["data-variant"]);
  assert.equal(judgeBadge.attrs.class, dshBadge.attrs.class, "判断模型失败态徽标类名应与 dsh 失败态完全一致");
  assert.equal(judgeBadge.attrs.class, netbucketBadge.attrs.class, "判断模型失败态徽标类名应与 NetBucket 未就绪完全一致");
});

test("InlineSaveStatusProvider 存在且仅在弹窗关闭或无内联状态栏时弹表单成功 Toast", () => {
  const el = React.createElement(actionMod.InlineSaveStatusProvider, { value: true }, "child");
  assert.equal(React.isValidElement(el), true, "action.ts 应导出有效的 InlineSaveStatusProvider");
  assert.equal(el.props.value, true);

  assert.equal(actionMod.shouldShowFormOkToast("已保存", false, true), false, "弹窗内有底栏内联反馈时不应重复弹 Toast");
  assert.equal(actionMod.shouldShowFormOkToast("已保存", true, true), true, "请求期间关闭弹窗后仍应弹 Toast");
  assert.equal(actionMod.shouldShowFormOkToast("已保存", false, false), true, "无底栏内联反馈的页面应照常弹 Toast");
  assert.equal(actionMod.shouldShowFormOkToast("", false, false), false, "空文案不弹 Toast");
  assert.equal(actionMod.shouldShowFormOkToast(undefined, false, false), false, "未传 ok 不弹 Toast");
});

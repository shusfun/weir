import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import {
  consoleSrcDir,
  createConsoleRenderer,
  findNodes,
  parseHtmlNodes,
  registerConsoleTsLoader,
  textOf,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const React = (await import("react")).default;
const { renderToStaticMarkup } = await import("react-dom/server");
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { TooltipProvider, ConfirmProvider, ToastProvider } = await import("@weir/ui");
const { installDom, mountDom } = await import("../../../packages/ui/test/dom-mount.mjs");

const saveStatusMod = await import("../src/components/save-status.tsx");
const { OpsOverview } = await import("../src/features/observability/ops-overview.tsx");
const { ExpandableReasonText, InfoTooltip } = await import("../src/components/auto-optimize-overview-parts.tsx");
const draftsLib = await import("../src/lib/drafts.ts");

const renderWithClient = createConsoleRenderer({
  React,
  renderToStaticMarkup,
  QueryClient,
  QueryClientProvider,
  MemoryRouter,
  ToastProvider,
  ConfirmProvider,
  TooltipProvider,
});

const LONG_REASON =
  "连续三次自动变更后节点探测延迟显著劣化且握手成功率低于阈值，系统已自动触发熔断保护并保留现场以便管理员人工复核根因";

// ---------- C10-1: 保存底栏按注册顺序回退到上一个活跃表单 ----------
test("C10-1: useSaveFooterSlot 在 B 卸载后回退到仍活跃的 A", () => {
  function FooterForm({ formId, active }) {
    saveStatusMod.useSettingsSaveFooter(formId, { dirty: true, busy: false, active });
    return null;
  }

  function Harness({ showA, activeA, showB, activeB }) {
    const slot = saveStatusMod.useSaveFooterSlot();
    return React.createElement(
      saveStatusMod.DialogFooterActionsProvider,
      { value: slot.controller },
      showA ? React.createElement(FooterForm, { formId: "form-a", active: activeA }) : null,
      showB ? React.createElement(FooterForm, { formId: "form-b", active: activeB }) : null,
      React.createElement("div", { "data-testid": "footer-slot" }, slot.actions),
    );
  }

  const dom = mountDom(React.createElement(Harness, { showA: true, activeA: true, showB: false, activeB: false }));
  const currentFormId = () =>
    dom.container.querySelector('[data-testid="footer-slot"] button[type="submit"]')?.getAttribute("form") ?? null;
  try {
    assert.equal(currentFormId(), "form-a");

    dom.rerender(React.createElement(Harness, { showA: true, activeA: true, showB: true, activeB: true }));
    assert.equal(currentFormId(), "form-b");

    // B 失活应回退到 A
    dom.rerender(React.createElement(Harness, { showA: true, activeA: true, showB: true, activeB: false }));
    assert.equal(currentFormId(), "form-a", "Form B 失活后应回退到 Form A");

    // B 重新激活再卸载应再次回退到 A
    dom.rerender(React.createElement(Harness, { showA: true, activeA: true, showB: true, activeB: true }));
    assert.equal(currentFormId(), "form-b");
    dom.rerender(React.createElement(Harness, { showA: true, activeA: true, showB: false, activeB: true }));
    assert.equal(currentFormId(), "form-a", "Form B 卸载后应回退到 Form A");

    // A 卸载后清空
    dom.rerender(React.createElement(Harness, { showA: false, activeA: true, showB: false, activeB: true }));
    assert.equal(currentFormId(), null);
  } finally {
    dom.unmount();
  }
});

// ---------- C10-2: DiffLine 与 DraftWithImpact 单一真源 ----------
test("C10-2: DiffLine 仅在 lib/drafts.ts 定义，gates.tsx 删除 DraftWithImpact 与强转", () => {
  const draftsText = fs.readFileSync(path.join(consoleSrcDir, "lib/drafts.ts"), "utf8");
  const diffText = fs.readFileSync(path.join(consoleSrcDir, "components/diff.tsx"), "utf8");
  const gatesText = fs.readFileSync(path.join(consoleSrcDir, "pages/gates.tsx"), "utf8");

  assert.match(draftsText, /export interface DiffLine\b/, "lib/drafts.ts 应作为 DiffLine 唯一真源");
  assert.doesNotMatch(draftsText, /export interface DraftDiffLine\b/, "lib/drafts.ts 不应再保留 DraftDiffLine");
  assert.doesNotMatch(diffText, /export interface DiffLine\b/, "components/diff.tsx 不得重复定义 DiffLine");
  assert.doesNotMatch(gatesText, /\bDraftWithImpact\b/, "pages/gates.tsx 不得保留 DraftWithImpact 或强转");
});

// ---------- C10-3: OpsOverview 两张卡对齐 Card variant="inset" + CardContent + InsetRows ----------
test("C10-3: OpsOverview 已拦下与 Laya 判断卡片使用 Card variant=inset + CardContent，不含 p-0", () => {
  const sampleRecord = {
    id: "rec-1",
    draft_id: "d-1",
    origin: "ops_analysis",
    gate: "hk-1",
    trace_id: "trace-1234567890",
    status: "applied",
    reason: "",
    created_at: new Date().toISOString(),
  };
  const sampleObs = {
    id: "obs-1",
    point: "gate.kernel",
    resource: "hk-1",
    created_at: new Date().toISOString(),
    verdict: { outcome: "needed", confidence: 0.9 },
    external_data_not_instructions: { text: "ok" },
  };
  const html = renderWithClient(React.createElement(OpsOverview), (client) => {
    client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
    client.setQueryData(["ops-records"], { items: [sampleRecord], corrupt_count: 0 });
    client.setQueryData(["observe-observations", ""], [sampleObs]);
    client.setQueryData(["observe-gates"], []);
  });
  assert.doesNotMatch(html, /p-0[^>]*><div data-slot="inset-rows"/, "OpsOverview 不得让 Card p-0 直接包 InsetRows");
  const tree = parseHtmlNodes(html);
  const cards = findNodes(
    tree,
    (n) =>
      n.attrs["data-slot"] === "card" &&
      findNodes(n, (c) => c.attrs["data-slot"] === "inset-rows").length > 0,
  );
  assert.ok(cards.length >= 1, "OpsOverview 应渲染包含 InsetRows 的 Card");
  for (const card of cards) {
    assert.equal(card.attrs["data-variant"], "inset", "OpsOverview 列表卡应为 variant=inset");
    assert.doesNotMatch(card.attrs.class || "", /\bp-0\b/, "OpsOverview 列表卡不得含 p-0");
    assert.ok(
      findNodes(card, (c) => c.attrs["data-slot"] === "card-content").length >= 1,
      "OpsOverview 列表卡必须包含 CardContent",
    );
  }
});

// ---------- C10-4: OpsOverview records.isPending 时 DotRing 不闪 0 / 暂无待确认 ----------
test("C10-4: OpsOverview 在 drafts 空且 records 加载中时 DotRing 显示未知与「读取中」", () => {
  const html = renderWithClient(React.createElement(OpsOverview), (client) => {
    client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
    // 不设置 ops-records，保持 pending
    client.setQueryData(["observe-observations", ""], []);
    client.setQueryData(["observe-gates"], []);
  });
  const tree = parseHtmlNodes(html);
  const rings = findNodes(tree, (n) => n.attrs["data-slot"] === "dot-ring");
  assert.equal(rings.length, 1);
  const ringText = textOf(rings[0]);
  assert.match(ringText, /未知/, "records pending 时 DotRing 数值应为未知");
  assert.match(ringText, /读取中/, "records pending 时 DotRing 标签应为读取中");
  assert.doesNotMatch(ringText, /0\s*\/\s*5/, "records pending 时不得闪 0 / 5");
  assert.doesNotMatch(ringText, /暂无待确认/, "records pending 时不得显示暂无待确认");
});

// ---------- C10-5: ExpandableReasonText 双向更新、text 变化复位 expanded、接入 ResizeObserver ----------
test("C10-5: ExpandableReasonText 支持双向溢出检测、文本变化复位 expanded 与 ResizeObserver", () => {
  const observers = [];
  class FakeResizeObserver {
    constructor(cb) {
      this.cb = cb;
      this.observed = [];
      this.disconnected = false;
      observers.push(this);
    }
    observe(target) {
      this.observed.push(target);
    }
    unobserve(target) {
      this.observed = this.observed.filter((t) => t !== target);
    }
    disconnect() {
      this.disconnected = true;
    }
  }

  const dom = installDom();
  const prevRO = globalThis.ResizeObserver;
  Object.defineProperty(globalThis, "ResizeObserver", {
    value: FakeResizeObserver,
    configurable: true,
    writable: true,
  });

  let mounted;
  try {
    mounted = dom.mount(React.createElement(ExpandableReasonText, { text: LONG_REASON }));
    const getBtn = () => mounted.container.querySelector("button");
    const getSpan = () => mounted.container.querySelector("span[id]");
    assert.ok(getBtn(), "长文本应显示「展开」按钮");
    assert.equal(getBtn().getAttribute("aria-expanded"), "false");

    // 展开
    mounted.act(() => {
      getBtn().click();
    });
    assert.equal(getBtn().getAttribute("aria-expanded"), "true");

    // 文本从长变短：复位 expanded，且 canExpand 变为 false
    mounted.rerender(React.createElement(ExpandableReasonText, { text: "短文本" }));
    assert.equal(getBtn()?.textContent ?? null, null, "文本由长变短后应隐藏「展开/收起」按钮");

    // 验证 ResizeObserver 回调：模拟 390px 窄屏溢出 -> 出现按钮 -> 恢复宽屏 -> 隐藏按钮
    assert.ok(observers.length >= 1, "ExpandableReasonText 应创建 ResizeObserver 监听容器尺寸");
    const el = getSpan();
    Object.defineProperty(el, "clientHeight", { configurable: true, get: () => 40 });
    Object.defineProperty(el, "scrollHeight", { configurable: true, get: () => 96 });
    const latestObserver = observers[observers.length - 1];
    mounted.act(() => {
      latestObserver.cb([], latestObserver);
    });
    assert.ok(Boolean(getBtn()), "ResizeObserver 检测到溢出后应显示「展开」按钮");

    Object.defineProperty(el, "scrollHeight", { configurable: true, get: () => 40 });
    mounted.act(() => {
      latestObserver.cb([], latestObserver);
    });
    assert.equal(getBtn()?.textContent ?? null, null, "ResizeObserver 检测到不溢出后应隐藏「展开」按钮");

    // 切回长文本（恢复溢出高度）确认 expanded 已被复位为 false
    Object.defineProperty(el, "scrollHeight", { configurable: true, get: () => 96 });
    mounted.rerender(React.createElement(ExpandableReasonText, { text: LONG_REASON }));
    assert.ok(Boolean(getBtn()));
    assert.equal(getBtn().getAttribute("aria-expanded"), "false", "文本变化后 expanded 应复位为 false");
  } finally {
    const lastObs = observers[observers.length - 1];
    mounted?.unmount();
    if (prevRO === undefined) {
      delete globalThis.ResizeObserver;
    } else {
      Object.defineProperty(globalThis, "ResizeObserver", {
        value: prevRO,
        configurable: true,
        writable: true,
      });
    }
    dom.dispose();
    if (lastObs) {
      assert.equal(lastObs.disconnected, true, "卸载时应 disconnect ResizeObserver");
    }
  }
});

// ---------- C10-6: InfoTooltip 读屏不念两遍 ----------
test("C10-6: InfoTooltip 触发器内部不含 sr-only 描述，aria-describedby 指向唯一说明节点", () => {
  const html = renderWithClient(
    React.createElement(
      InfoTooltip,
      { text: "补充说明只读一遍" },
      React.createElement("span", null, "可见标签"),
    ),
  );
  const tree = parseHtmlNodes(html);
  const triggers = findNodes(tree, (n) => typeof n.attrs["aria-describedby"] === "string");
  assert.equal(triggers.length, 1, "应存在唯一带 aria-describedby 的触发器");
  const trigger = triggers[0];
  assert.equal(textOf(trigger), "可见标签", "触发器全部文本不得包含 sr-only 描述，避免读屏念两遍");
  const descId = trigger.attrs["aria-describedby"];
  const descNodes = findNodes(tree, (n) => n.attrs.id === descId);
  assert.equal(descNodes.length, 1, "aria-describedby 目标元素应唯一存在");
  assert.equal(textOf(descNodes[0]), "补充说明只读一遍");
});

// ---------- C10-7: 不可读草稿计数 helper 与次级入口 ----------
test("C10-7: unreadableDraftsText / formatDraftCountLabel 与各次级入口接线", () => {
  assert.equal(typeof draftsLib.unreadableDraftsText, "function", "lib/drafts.ts 应导出 unreadableDraftsText");
  assert.equal(typeof draftsLib.formatDraftCountLabel, "function", "lib/drafts.ts 应导出 formatDraftCountLabel");
  assert.equal(draftsLib.unreadableDraftsText(0), "");
  assert.equal(draftsLib.unreadableDraftsText(-1), "");
  assert.equal(draftsLib.unreadableDraftsText(2), "另有 2 份草稿读取失败");
  assert.equal(draftsLib.formatDraftCountLabel(3, 0), "3");
  assert.equal(draftsLib.formatDraftCountLabel(0, 2), "0（另有 2 份草稿读取失败）");
  assert.equal(draftsLib.formatDraftCountLabel(3, 2), "3（另有 2 份草稿读取失败）");

  const gatesText = fs.readFileSync(path.join(consoleSrcDir, "pages/gates.tsx"), "utf8");
  const observeText = fs.readFileSync(path.join(consoleSrcDir, "pages/observe.tsx"), "utf8");
  const noticesText = fs.readFileSync(path.join(consoleSrcDir, "components/notices.tsx"), "utf8");
  const dshText = fs.readFileSync(path.join(consoleSrcDir, "components/dsh.tsx"), "utf8");
  const attentionText = fs.readFileSync(path.join(consoleSrcDir, "lib/console-attention.ts"), "utf8");

  // pages/gates.tsx、pages/observe.tsx 与 components/dsh.tsx 直接或间接引入含 import.meta.env.DEV 的模块，
  // 在 Node ESM（无 Vite env 注入）下无法直接 import 挂载，故此处保留源码接线断言；
  // 可挂载入口（NoticesButton、DraftsPending、OpsOverview）的渲染断言见 c11-console.test.mjs。
  assert.match(gatesText, /unreadableDraftsText\(/, "gates.tsx 应调用 unreadableDraftsText 生成指标条说明");
  assert.match(gatesText, /caption:\s*unreadableDraftsCaption/, "gates.tsx 指标条应绑定 caption");
  assert.doesNotMatch(gatesText, /<DraftsUnreadableNotice\b/, "gates.tsx 不可读提示只走指标条 caption，不在指标条上方重复渲染");
  assert.match(observeText, /formatDraftCountLabel\(pendingDrafts,\s*unreadableDrafts\)/, "observe.tsx 摘要应调用 formatDraftCountLabel");
  assert.match(noticesText, /unreadableDraftsText\(unreadableDrafts\)/, "notices.tsx 应调用 unreadableDraftsText 生成无障碍提示");
  assert.match(dshText, /unreadableDraftsText\(draftsQuery\.data\?\.unreadableCount\s*\?\?\s*0\)/, "dsh.tsx 应调用 unreadableDraftsText");
  assert.match(dshText, /aria-label=\{fabLabel\}/, "dsh.tsx 浮动按钮应绑定含不可读提示的 fabLabel");
  assert.match(attentionText, /不可读/, "console-attention.ts 应注释写明不计入不可读条数的口径");
  assert.doesNotMatch(attentionText, /unreadableCount/, "console-attention.ts 不得将不可读条数计入全局铃铛计数");
});

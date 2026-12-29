import { test } from "node:test";
import assert from "node:assert/strict";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const React = (await import("react")).default;
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
const { mountDom } = await import("../../../packages/ui/test/dom-mount.mjs");

const saveStatusMod = await import("../src/components/save-status.tsx");
const { AI_DRAFTS_QUERY_KEY } = await import("../src/lib/drafts.ts");

function makeTestClient(setup) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity, refetchOnMount: false, enabled: false },
    },
  });
  setup?.(client);
  return client;
}

function wrapWithProviders(client, element) {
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

// ---------- C11-1: 保存底栏更新时不抢位，卸载后回到 A 的最新内容 ----------
test("C11-1: A、B 并存且 B 显示中，A 改 dirty/busy 不抢位；B 卸载后回到 A 的最新内容", () => {
  function SettingsForm({ formId, dirty, busy, onReset }) {
    saveStatusMod.useSettingsSaveFooter(formId, { dirty, busy, onReset });
    return null;
  }

  function Harness({ dirtyA, busyA, showB, dirtyB, busyB }) {
    const slot = saveStatusMod.useSaveFooterSlot();
    return React.createElement(
      saveStatusMod.DialogFooterActionsProvider,
      { value: slot.controller },
      React.createElement(SettingsForm, {
        formId: "form-a",
        dirty: dirtyA,
        busy: busyA,
        onReset: () => {},
      }),
      showB
        ? React.createElement(SettingsForm, {
            formId: "form-b",
            dirty: dirtyB,
            busy: busyB,
            onReset: () => {},
          })
        : null,
      React.createElement("div", { "data-testid": "footer-slot" }, slot.actions),
    );
  }

  const dom = mountDom(
    React.createElement(Harness, {
      dirtyA: false,
      busyA: false,
      showB: true,
      dirtyB: true,
      busyB: false,
    }),
  );
  const submitBtn = () =>
    dom.container.querySelector('[data-testid="footer-slot"] button[type="submit"]');
  const slotText = () =>
    dom.container.querySelector('[data-testid="footer-slot"]')?.textContent ?? "";

  try {
    assert.equal(submitBtn()?.getAttribute("form"), "form-b", "初始应显示后挂载的 B");

    // A 改 dirty：不得抢走 B 的底栏
    dom.rerender(
      React.createElement(Harness, {
        dirtyA: true,
        busyA: false,
        showB: true,
        dirtyB: true,
        busyB: false,
      }),
    );
    assert.equal(submitBtn()?.getAttribute("form"), "form-b", "A 改 dirty 后底栏仍应是 B");

    // A 改 busy：不得抢走 B 的底栏
    dom.rerender(
      React.createElement(Harness, {
        dirtyA: true,
        busyA: true,
        showB: true,
        dirtyB: true,
        busyB: false,
      }),
    );
    assert.equal(submitBtn()?.getAttribute("form"), "form-b", "A 改 busy 后底栏仍应是 B");

    // B 自身变化（仍为尾部显示者）应实时更新显示内容
    dom.rerender(
      React.createElement(Harness, {
        dirtyA: true,
        busyA: true,
        showB: true,
        dirtyB: true,
        busyB: true,
      }),
    );
    assert.equal(submitBtn()?.getAttribute("form"), "form-b", "B 自身更新后仍应是 B");
    assert.match(slotText(), /正在保存…/, "B 自身切到 busy 后应更新显示内容");

    // B 卸载：回到 A 且是 A 的最新内容（dirty=true 带「放弃修改」，busy=true 带「正在保存…」）
    dom.rerender(
      React.createElement(Harness, {
        dirtyA: true,
        busyA: true,
        showB: false,
        dirtyB: true,
        busyB: true,
      }),
    );
    assert.equal(submitBtn()?.getAttribute("form"), "form-a", "B 卸载后应回到 A");
    assert.match(slotText(), /放弃修改/, "回到 A 后应包含 dirty=true 对应的「放弃修改」");
    assert.match(slotText(), /正在保存…/, "回到 A 后应包含 busy=true 对应的「正在保存…」");
  } finally {
    dom.unmount();
  }
});

test("C11-1b: useDialogFooterActions 同样原地更新不抢位", () => {
  function ActionsHolder({ owner, label }) {
    const actions = React.useMemo(
      () => React.createElement("span", { "data-owner": owner }, label),
      [owner, label],
    );
    saveStatusMod.useDialogFooterActions(actions);
    return null;
  }

  function Harness({ labelA, showB, labelB }) {
    const slot = saveStatusMod.useSaveFooterSlot();
    return React.createElement(
      saveStatusMod.DialogFooterActionsProvider,
      { value: slot.controller },
      React.createElement(ActionsHolder, { owner: "a", label: labelA }),
      showB ? React.createElement(ActionsHolder, { owner: "b", label: labelB }) : null,
      React.createElement("div", { "data-testid": "footer-slot" }, slot.actions),
    );
  }

  const dom = mountDom(
    React.createElement(Harness, { labelA: "A1", showB: true, labelB: "B1" }),
  );
  const slotText = () =>
    dom.container.querySelector('[data-testid="footer-slot"]')?.textContent ?? "";

  try {
    assert.equal(slotText(), "B1");

    dom.rerender(React.createElement(Harness, { labelA: "A2", showB: true, labelB: "B1" }));
    assert.equal(slotText(), "B1", "A 更新 actions 不得抢走 B 的底栏");

    dom.rerender(React.createElement(Harness, { labelA: "A2", showB: false, labelB: "B1" }));
    assert.equal(slotText(), "A2", "B 卸载后应回到 A 的最新内容 A2");
  } finally {
    dom.unmount();
  }
});

// ---------- C11-2: 不可读草稿条数渲染断言（可挂载入口） ----------
test("C11-2: 通知按钮与 DraftsPending 渲染「另有 N 份草稿读取失败」，且铃铛数字不含不可读条数", async () => {
  const { NoticesButton } = await import("../src/components/notices.tsx");
  const { DraftsPending } = await import("../src/components/draft-confirm.tsx");
  const client = makeTestClient((c) => {
    c.setQueryData(["notices"], { notices: [] });
    c.setQueryData(AI_DRAFTS_QUERY_KEY, {
      drafts: [
        {
          id: "draft-1",
          origin: "ops_analysis",
          explain: "待确认草稿",
          steps: [{ title: "调整参数" }],
        },
      ],
      unreadableCount: 2,
    });
  });

  // 注：Base UI PopoverTrigger 在 happy-dom 内不响应合成点击展开 Portal，
  // 因此分别挂载 NoticesButton（铃铛触发器与角标）和 DraftsPending（弹层内部草稿区）。
  const dom = mountDom(
    wrapWithProviders(
      client,
      React.createElement(
        "div",
        null,
        React.createElement(NoticesButton),
        React.createElement("div", { "data-testid": "popover-drafts" }, React.createElement(DraftsPending, { onOpen: () => {} })),
      ),
    ),
  );
  try {
    const trigger = dom.container.querySelector("button[aria-haspopup='dialog']");
    assert.ok(trigger, "应渲染通知铃铛按钮");
    assert.equal(
      trigger.getAttribute("aria-label"),
      "通知：1 条待处理（另有 2 份草稿读取失败）",
      "铃铛 aria-label 应只计入 1 条待确认草稿并附加不可读提示",
    );
    assert.equal(trigger.textContent?.trim(), "1", "铃铛角标数字不得计入不可读条数 2");

    const popoverDrafts = dom.container.querySelector('[data-testid="popover-drafts"]')?.textContent ?? "";
    assert.match(popoverDrafts, /另有 2 份草稿读取失败/, "通知弹层草稿区应渲染不可读草稿提示");
    assert.match(popoverDrafts, /有 1 份 AI 草稿等你确认/, "通知弹层可读草稿计数不得包含不可读条数");
  } finally {
    dom.unmount();
  }
});

test("C11-2b: 0 份可读草稿 + 2 份不可读草稿时铃铛无角标，但 DraftsPending 仍提示", async () => {
  const { NoticesButton } = await import("../src/components/notices.tsx");
  const { DraftsPending } = await import("../src/components/draft-confirm.tsx");
  const client = makeTestClient((c) => {
    c.setQueryData(["notices"], { notices: [] });
    c.setQueryData(AI_DRAFTS_QUERY_KEY, {
      drafts: [],
      unreadableCount: 2,
    });
  });

  const dom = mountDom(
    wrapWithProviders(
      client,
      React.createElement(
        "div",
        null,
        React.createElement(NoticesButton),
        React.createElement("div", { "data-testid": "popover-drafts" }, React.createElement(DraftsPending, { onOpen: () => {} })),
      ),
    ),
  );
  try {
    const trigger = dom.container.querySelector("button[aria-haspopup='dialog']");
    assert.ok(trigger, "应渲染通知铃铛按钮");
    assert.equal(
      trigger.getAttribute("aria-label"),
      "通知：没有待处理（另有 2 份草稿读取失败）",
    );
    assert.equal(trigger.textContent?.trim(), "", "0 条可读草稿时铃铛不得显示角标数字");

    const popoverDrafts = dom.container.querySelector('[data-testid="popover-drafts"]')?.textContent ?? "";
    assert.match(popoverDrafts, /另有 2 份草稿读取失败/, "0 条可读草稿时通知弹层草稿区仍应提示不可读");
  } finally {
    dom.unmount();
  }
});

test("C11-2c: OpsOverview 渲染不可读草稿提示，且待确认标签不计入不可读条数", async () => {
  const { OpsOverview } = await import("../src/features/observability/ops-overview.tsx");
  const client = makeTestClient((c) => {
    c.setQueryData(AI_DRAFTS_QUERY_KEY, { drafts: [], unreadableCount: 2 });
    c.setQueryData(["ops-records"], { items: [], corrupt_count: 0 });
    c.setQueryData(["observe-observations", ""], []);
    c.setQueryData(["observe-gates"], []);
  });

  const dom = mountDom(wrapWithProviders(client, React.createElement(OpsOverview)));
  try {
    const text = dom.container.textContent ?? "";
    assert.match(text, /另有 2 份草稿读取失败/, "OpsOverview 应渲染不可读草稿提示");
    assert.match(text, /待确认 0/, "OpsOverview「待确认」计数不得包含不可读条数");
  } finally {
    dom.unmount();
  }
});

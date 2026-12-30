import test from "node:test";
import assert from "node:assert/strict";
import React, { useState } from "react";
import { QueryClient, QueryClientProvider, useMutation } from "@tanstack/react-query";
import { Link, MemoryRouter, RouterProvider, createMemoryRouter, useSearchParams } from "react-router-dom";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const domEnv = installDom();
test.after(() => domEnv.dispose());

const ui = await import("../../../packages/ui/src/index.ts");
const { ConfirmProvider, ToastProvider, TooltipProvider } = ui;
const { SettingDialog, UnsavedGuard } = await import("../src/components/setting-dialog.tsx");
const { useStringDialogParam } = await import("../src/components/object-link.tsx");
const { hasUnsavedChanges, useUnsavedChanges } = await import("../src/lib/dirty.ts");

function createDeferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function flushUntil(mounted, predicate, maxTurns = 40) {
  for (let i = 0; i < maxTurns; i += 1) {
    if (predicate()) return true;
    await mounted.act(async () => {
      await new Promise((r) => setImmediate(r));
    });
  }
  return predicate();
}

function findButtonByText(root, label) {
  return [...root.querySelectorAll("button")].find(
    (btn) => btn.textContent?.trim() === label,
  );
}

function findConfirmDialog(doc) {
  return doc.querySelector('[role="alertdialog"]');
}

function findSettingPopup(doc) {
  return [...doc.querySelectorAll('[data-slot="dialog-content"]')].find(
    (el) => el.getAttribute("role") !== "alertdialog",
  );
}

function findSettingBackdrop(doc) {
  return [...doc.querySelectorAll('[data-slot="dialog-overlay"]')][0];
}

function findSettingCornerClose(doc) {
  const popup = findSettingPopup(doc);
  return popup?.querySelector('[data-slot="dialog-close"]') ?? null;
}

function findSettingFooterClose(doc) {
  const popup = findSettingPopup(doc);
  const footer = popup?.querySelector('[data-slot="dialog-footer"]');
  return footer ? findButtonByText(footer, "关闭") : null;
}

function dispatchEscape(mounted) {
  const popup = findSettingPopup(mounted.document) ?? mounted.document.activeElement ?? mounted.document.body;
  const evt = new mounted.window.KeyboardEvent("keydown", {
    key: "Escape",
    bubbles: true,
    cancelable: true,
  });
  popup.dispatchEvent(evt);
}

function dispatchOutsidePress(mounted) {
  const doc = mounted.document;
  const backdrop = findSettingBackdrop(doc);
  assert.ok(backdrop, "应渲染弹窗遮罩");
  const PointerCtor = mounted.window.PointerEvent ?? mounted.window.MouseEvent;
  backdrop.dispatchEvent(new PointerCtor("pointerdown", { bubbles: true, cancelable: true, button: 0 }));
  backdrop.dispatchEvent(new mounted.window.MouseEvent("mousedown", { bubbles: true, cancelable: true, button: 0 }));
  backdrop.dispatchEvent(new mounted.window.MouseEvent("click", { bubbles: true, cancelable: true, detail: 1 }));
}

function mountSettingDialog({ dirty, pendingMutation }) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity },
      mutations: { retry: false },
    },
  });
  let closeCount = 0;

  function DirtyProbe({ isDirty, pending }) {
    useUnsavedChanges(isDirty);
    const mut = useMutation({
      mutationFn: () => (pending ? pending.promise : Promise.resolve("ok")),
    });
    return React.createElement(
      "div",
      null,
      React.createElement("input", { id: "probe-input", type: "text", defaultValue: "hello" }),
      React.createElement(
        "button",
        {
          id: "trigger-busy-mutation",
          type: "button",
          onClick: () => mut.mutate(),
        },
        "开始保存",
      ),
    );
  }

  function Shell({ isDirty }) {
    const [open, setOpen] = useState(true);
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
              open
                ? React.createElement(
                    SettingDialog,
                    {
                      title: "测试设置",
                      description: "防误关回归",
                      close: () => {
                        closeCount += 1;
                        setOpen(false);
                      },
                    },
                    React.createElement(DirtyProbe, { isDirty, pending: pendingMutation }),
                  )
                : React.createElement("div", { id: "closed-marker" }, "已关闭"),
            ),
          ),
        ),
      ),
    );
  }

  const mounted = domEnv.mount(React.createElement(Shell, { isDirty: dirty }));
  return {
    ...mounted,
    getCloseCount: () => closeCount,
    client,
  };
}

test("SettingDialog：有未保存改动时点遮罩不关、不弹确认", async () => {
  const m = mountSettingDialog({ dirty: true });
  try {
    assert.equal(hasUnsavedChanges(), true);
    await m.act(async () => {
      dispatchOutsidePress(m);
    });
    await flushUntil(m, () => false, 5);
    assert.equal(m.getCloseCount(), 0, "有未保存改动时点遮罩不得关闭弹窗");
    assert.equal(findConfirmDialog(m.document), null, "有未保存改动时点遮罩不应弹确认框");
    assert.ok(findSettingPopup(m.document), "设置弹窗应保持打开");
  } finally {
    m.unmount();
  }
  assert.equal(hasUnsavedChanges(), false, "卸载后应清理脏标记");
});

test("SettingDialog：有未保存改动时 Esc / X / 底栏关闭均先确认；继续编辑保留，放弃修改关闭", async () => {
  const triggers = [
    ["Esc", (m) => dispatchEscape(m)],
    ["右上角 X", (m) => findSettingCornerClose(m.document).click()],
    ["底栏关闭", (m) => findSettingFooterClose(m.document).click()],
  ];

  for (const [label, trigger] of triggers) {
    const m = mountSettingDialog({ dirty: true });
    try {
      // 第一次：选「继续编辑」
      await m.act(async () => {
        trigger(m);
      });
      const shown1 = await flushUntil(m, () => Boolean(findConfirmDialog(m.document)));
      assert.equal(shown1, true, `${label} 应弹出放弃确认框`);
      const dlg1 = findConfirmDialog(m.document);
      assert.match(dlg1.textContent ?? "", /放弃未保存修改？/, `${label} 确认标题`);
      const keepBtn = findButtonByText(dlg1, "继续编辑");
      assert.ok(keepBtn, `${label} 确认框应有「继续编辑」按钮`);
      await m.act(async () => {
        keepBtn.click();
      });
      await flushUntil(m, () => !findConfirmDialog(m.document));
      assert.equal(m.getCloseCount(), 0, `${label} 选「继续编辑」不应关闭弹窗`);
      assert.ok(findSettingPopup(m.document), `${label} 选「继续编辑」弹窗应仍在`);

      // 第二次：选「放弃修改」
      await m.act(async () => {
        trigger(m);
      });
      const shown2 = await flushUntil(m, () => Boolean(findConfirmDialog(m.document)));
      assert.equal(shown2, true, `${label} 第二次触发应再次弹出确认框`);
      const dlg2 = findConfirmDialog(m.document);
      const discardBtn = findButtonByText(dlg2, "放弃修改");
      assert.ok(discardBtn, `${label} 确认框应有「放弃修改」按钮`);
      await m.act(async () => {
        discardBtn.click();
      });
      const closed = await flushUntil(m, () => m.getCloseCount() === 1);
      assert.equal(closed, true, `${label} 选「放弃修改」应关闭弹窗`);
    } finally {
      m.unmount();
    }
  }
});

test("SettingDialog：无未保存改动时点遮罩与 Esc 直接关闭、不弹确认", async () => {
  for (const [label, trigger] of [
    ["点遮罩", (m) => dispatchOutsidePress(m)],
    ["Esc", (m) => dispatchEscape(m)],
  ]) {
    const m = mountSettingDialog({ dirty: false });
    try {
      assert.equal(hasUnsavedChanges(), false);
      await m.act(async () => {
        trigger(m);
      });
      const closed = await flushUntil(m, () => m.getCloseCount() === 1);
      assert.equal(closed, true, `无改动时 ${label} 应直接关闭弹窗`);
      assert.equal(findConfirmDialog(m.document), null, `无改动时 ${label} 不应弹确认框`);
    } finally {
      m.unmount();
    }
  }
});

test("SettingDialog：save.busy 时底栏关闭禁用，遮罩/X/Esc 均不关并 Toast 提示", async () => {
  const pending = createDeferred();
  const m = mountSettingDialog({ dirty: true, pendingMutation: pending });
  try {
    const triggerBusy = m.document.getElementById("trigger-busy-mutation");
    assert.ok(triggerBusy);
    await m.act(async () => {
      triggerBusy.click();
    });
    const isBusy = await flushUntil(m, () => findSettingFooterClose(m.document)?.disabled === true);
    assert.equal(isBusy, true, "mutation 进行中底栏「关闭」应被禁用");

    for (const [label, action] of [
      ["点遮罩", () => dispatchOutsidePress(m)],
      ["右上角 X", () => findSettingCornerClose(m.document).click()],
      ["Esc", () => dispatchEscape(m)],
    ]) {
      await m.act(async () => {
        action();
      });
      const toasted = await flushUntil(m, () =>
        m.document.body.textContent?.includes("操作还没完成，完成后再关闭"),
      );
      assert.equal(toasted, true, `busy 时 ${label} 应弹出 Toast 提示`);
      assert.equal(m.getCloseCount(), 0, `busy 时 ${label} 不得关闭弹窗`);
      assert.equal(findConfirmDialog(m.document), null, `busy 时 ${label} 不应弹放弃确认框`);
    }

    await m.act(async () => {
      pending.resolve("done");
    });
    await flushUntil(m, () => findSettingFooterClose(m.document)?.disabled === false);
  } finally {
    pending.resolve("done");
    m.unmount();
  }
});

test("UnsavedGuard：内存路由有改动时导航弹确认，继续编辑留原页且表单值不丢", async () => {
  function FormPage() {
    const [val, setVal] = useState("已修改内容");
    useUnsavedChanges(val !== "");
    return React.createElement(
      "div",
      null,
      React.createElement("h1", { id: "page-heading" }, "表单页"),
      React.createElement("input", {
        id: "guard-input",
        value: val,
        onChange: (e) => setVal(e.target.value),
      }),
      React.createElement(Link, { id: "nav-other", to: "/other" }, "前往其他页"),
    );
  }

  function OtherPage() {
    return React.createElement("h1", { id: "other-heading" }, "其他页");
  }

  const router = createMemoryRouter(
    [
      {
        path: "/",
        element: React.createElement(
          React.Fragment,
          null,
          React.createElement(UnsavedGuard),
          React.createElement(FormPage),
        ),
      },
      { path: "/other", element: React.createElement(OtherPage) },
    ],
    { initialEntries: ["/"] },
  );

  const m = domEnv.mount(
    React.createElement(
      ToastProvider,
      null,
      React.createElement(
        ConfirmProvider,
        null,
        React.createElement(RouterProvider, { router }),
      ),
    ),
  );
  try {
    assert.equal(m.document.getElementById("guard-input")?.value, "已修改内容");
    const link = m.document.getElementById("nav-other");
    assert.ok(link);

    // 导航被拦截 -> 选「继续编辑」
    await m.act(async () => {
      link.click();
    });
    const shown1 = await flushUntil(m, () => Boolean(findConfirmDialog(m.document)));
    assert.equal(shown1, true, "有未保存改动时切路由应弹确认框");
    const dlg1 = findConfirmDialog(m.document);
    assert.match(dlg1.textContent ?? "", /放弃未保存修改？/);
    assert.match(dlg1.textContent ?? "", /离开会丢失当前表单修改。/);
    await m.act(async () => {
      findButtonByText(dlg1, "继续编辑").click();
    });
    await flushUntil(m, () => !findConfirmDialog(m.document));
    assert.equal(router.state.location.pathname, "/", "选「继续编辑」应留在原页");
    assert.equal(
      m.document.getElementById("guard-input")?.value,
      "已修改内容",
      "选「继续编辑」后表单值不得丢失",
    );

    // 再次导航 -> 选「放弃修改」
    await m.act(async () => {
      m.document.getElementById("nav-other").click();
    });
    const shown2 = await flushUntil(m, () => Boolean(findConfirmDialog(m.document)));
    assert.equal(shown2, true, "再次切路由应再次弹确认框");
    await m.act(async () => {
      findButtonByText(findConfirmDialog(m.document), "放弃修改").click();
    });
    const navigated = await flushUntil(m, () => router.state.location.pathname === "/other");
    assert.equal(navigated, true, "选「放弃修改」应成功导航到目标页");
    assert.equal(m.document.getElementById("other-heading")?.textContent, "其他页");
  } finally {
    m.unmount();
  }
});

function observeConfirmDialogs(doc) {
  const seen = [];
  let lastOpen = false;
  let lastText = "";
  const inspect = () => {
    const dlg = findConfirmDialog(doc);
    if (!dlg) {
      lastOpen = false;
      lastText = "";
      return;
    }
    const text = (dlg.textContent ?? "").trim();
    if (!lastOpen || text !== lastText) {
      seen.push(text);
      lastOpen = true;
      lastText = text;
    }
  };
  const observer = new doc.defaultView.MutationObserver(inspect);
  observer.observe(doc.body, { childList: true, subtree: true, characterData: true, attributes: true });
  inspect();
  return {
    seen,
    disconnect: () => observer.disconnect(),
  };
}

function mountCombinedSystemScenario({ initialEntry = "/system?tab=ai&setting=judge", pageDirty = false }) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity },
      mutations: { retry: false },
    },
  });

  function DialogDirtyProbe() {
    const [val, setVal] = useState("已改弹窗内容");
    useUnsavedChanges(val !== "");
    return React.createElement("input", {
      id: "dialog-probe-input",
      value: val,
      onChange: (e) => setVal(e.target.value),
    });
  }

  function SystemRoute() {
    const [params] = useSearchParams();
    const settingDialog = useStringDialogParam("setting");
    useUnsavedChanges(pageDirty);
    return React.createElement(
      "div",
      null,
      React.createElement("div", { id: "current-tab" }, params.get("tab") ?? ""),
      React.createElement(Link, { id: "nav-other", to: "/other" }, "前往其他页"),
      settingDialog.value === "judge"
        ? React.createElement(
            SettingDialog,
            {
              title: "判断模型",
              description: "防连弹回归",
              close: settingDialog.close,
            },
            React.createElement(DialogDirtyProbe),
          )
        : React.createElement("div", { id: "dialog-closed" }, "弹窗已关闭"),
    );
  }

  function OtherRoute() {
    return React.createElement("h1", { id: "other-heading" }, "其他页");
  }

  const router = createMemoryRouter(
    [
      {
        path: "/system",
        element: React.createElement(
          React.Fragment,
          null,
          React.createElement(UnsavedGuard),
          React.createElement(SystemRoute),
        ),
      },
      {
        path: "/other",
        element: React.createElement(
          React.Fragment,
          null,
          React.createElement(UnsavedGuard),
          React.createElement(OtherRoute),
        ),
      },
    ],
    { initialEntries: [initialEntry] },
  );

  const m = domEnv.mount(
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
            React.createElement(RouterProvider, { router }),
          ),
        ),
      ),
    ),
  );
  const confirms = observeConfirmDialogs(m.document);
  return {
    ...m,
    router,
    confirms,
    dispose: () => {
      confirms.disconnect();
      m.unmount();
    },
  };
}

test("SettingDialog + UnsavedGuard：有改动时按 Esc 放弃关闭只弹 1 次确认并移除 setting 参数", async () => {
  const m = mountCombinedSystemScenario({ pageDirty: false });
  try {
    assert.ok(findSettingPopup(m.document), "初始应打开设置弹窗");
    assert.equal(m.router.state.location.search, "?tab=ai&setting=judge");
    assert.equal(hasUnsavedChanges(), true);

    await m.act(async () => {
      dispatchEscape(m);
    });
    const shown = await flushUntil(m, () => Boolean(findConfirmDialog(m.document)));
    assert.equal(shown, true, "按 Esc 应弹出放弃确认框");
    assert.match(findConfirmDialog(m.document).textContent ?? "", /关闭后会丢失当前填写内容。/);

    await m.act(async () => {
      findButtonByText(findConfirmDialog(m.document), "放弃修改").click();
    });
    await flushUntil(m, () => !findSettingPopup(m.document) || m.confirms.seen.length >= 2);
    // 多给几轮微任务，确认不会异步弹出第二个确认框
    await flushUntil(m, () => m.confirms.seen.length >= 2, 8);

    assert.equal(
      m.confirms.seen.length,
      1,
      `确认框应总共只弹出 1 次，实际 ${m.confirms.seen.length} 次：${JSON.stringify(m.confirms.seen)}`,
    );
    assert.equal(findConfirmDialog(m.document), null, "确认后不应再有确认框");
    assert.equal(findSettingPopup(m.document), undefined, "确认放弃后设置弹窗应关闭");
    assert.equal(m.router.state.location.pathname, "/system");
    assert.equal(m.router.state.location.search, "?tab=ai", "地址栏应去掉 setting 参数并保留 tab");
    assert.equal(hasUnsavedChanges(), false, "弹窗卸载后应无残留脏标记");
  } finally {
    m.dispose();
  }
});

test("SettingDialog + UnsavedGuard：有改动时按 Esc 选「继续编辑」保留弹窗、改动与地址", async () => {
  const m = mountCombinedSystemScenario({ pageDirty: false });
  try {
    await m.act(async () => {
      dispatchEscape(m);
    });
    const shown = await flushUntil(m, () => Boolean(findConfirmDialog(m.document)));
    assert.equal(shown, true, "按 Esc 应弹出放弃确认框");

    await m.act(async () => {
      findButtonByText(findConfirmDialog(m.document), "继续编辑").click();
    });
    await flushUntil(m, () => !findConfirmDialog(m.document));

    assert.equal(m.confirms.seen.length, 1, "点继续编辑总共只弹出 1 次确认");
    assert.ok(findSettingPopup(m.document), "弹窗应保持打开");
    assert.equal(m.document.getElementById("dialog-probe-input")?.value, "已改弹窗内容", "表单改动应保留");
    assert.equal(m.router.state.location.pathname, "/system");
    assert.equal(m.router.state.location.search, "?tab=ai&setting=judge", "地址栏参数应不变");
  } finally {
    m.dispose();
  }
});

test("SettingDialog + UnsavedGuard：放弃关闭后放行仅一次，页面另有脏表单时导航仍弹确认", async () => {
  const m = mountCombinedSystemScenario({ pageDirty: true });
  try {
    assert.ok(findSettingPopup(m.document), "初始应打开设置弹窗");

    await m.act(async () => {
      dispatchEscape(m);
    });
    const shown1 = await flushUntil(m, () => Boolean(findConfirmDialog(m.document)));
    assert.equal(shown1, true, "关闭设置弹窗应弹出确认框");
    await m.act(async () => {
      findButtonByText(findConfirmDialog(m.document), "放弃修改").click();
    });
    await flushUntil(m, () => !findSettingPopup(m.document) || m.confirms.seen.length >= 2);
    await flushUntil(m, () => m.confirms.seen.length >= 2, 8);

    assert.equal(
      m.confirms.seen.length,
      1,
      `关闭设置弹窗时只应弹 1 次确认，实际 ${m.confirms.seen.length} 次：${JSON.stringify(m.confirms.seen)}`,
    );
    assert.equal(m.router.state.location.search, "?tab=ai");
    assert.equal(hasUnsavedChanges(), true, "页面上另一个脏表单的登记不得被清空");

    // 再次导航到别的路径，应仍被 UnsavedGuard 拦截
    await m.act(async () => {
      m.document.getElementById("nav-other").click();
    });
    const shown2 = await flushUntil(m, () => Boolean(findConfirmDialog(m.document)));
    assert.equal(shown2, true, "页面另有脏表单时导航到别的路径仍应弹确认");
    assert.match(findConfirmDialog(m.document).textContent ?? "", /离开会丢失当前表单修改。/);
    assert.equal(m.router.state.location.pathname, "/system", "未确认前应留在 /system");
    assert.equal(m.confirms.seen.length, 2, "关闭弹窗 1 次 + 后续导航 1 次，共 2 次确认");
  } finally {
    m.dispose();
  }
});

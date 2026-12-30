import { test } from "node:test";
import assert from "node:assert/strict";
import React, { useRef } from "react";
import { installDom } from "./dom-mount.mjs";

const h = React.createElement;

function defineMetrics(el, metrics) {
  for (const [key, value] of Object.entries(metrics)) {
    Object.defineProperty(el, key, {
      configurable: true,
      get: () => value,
    });
  }
}

test("A-01: Select 内容放得下时不显示滚动箭头，滚动箭头不以 absolute 覆盖选项", async () => {
  const dom = installDom();
  try {
    const {
      Select,
      SelectContent,
      SelectItem,
      SelectScrollDownButton,
      SelectScrollUpButton,
      SelectTrigger,
      SelectValue,
    } = await import("../src/select.tsx");

    const mounted = dom.mount(
      h(
        Select,
        { open: true, value: "a" },
        h(SelectTrigger, null, h(SelectValue, null, "代理 A")),
        h(
          SelectContent,
          { alignItemWithTrigger: false },
          h(SelectItem, { value: "a" }, "代理 A · 入口说明"),
          h(SelectItem, { value: "b" }, "代理 B · 控制中心"),
        ),
      ),
    );
    try {
      await dom.act(async () => {
        await Promise.resolve();
      });
      assert.equal(
        dom.document.querySelector('[data-slot="select-scroll-up-button"]'),
        null,
        "内容未溢出时不应渲染顶部滚动箭头",
      );
      assert.equal(
        dom.document.querySelector('[data-slot="select-scroll-down-button"]'),
        null,
        "内容未溢出时不应渲染底部滚动箭头",
      );

      mounted.rerender(
        h(
          Select,
          { open: true, value: "a" },
          h(SelectTrigger, null, h(SelectValue, null, "代理 A")),
          h(
            SelectContent,
            { alignItemWithTrigger: false },
            h(SelectScrollUpButton, { keepMounted: true, "data-testid": "up-arrow" }),
            h(SelectItem, { value: "a" }, "代理 A"),
            h(SelectItem, { value: "b" }, "代理 B"),
            h(SelectScrollDownButton, { keepMounted: true, "data-testid": "down-arrow" }),
          ),
        ),
      );
      const up = dom.document.querySelector('[data-testid="up-arrow"]');
      const down = dom.document.querySelector('[data-testid="down-arrow"]');
      assert.ok(up && down, "应挂载 keepMounted 的滚动箭头");
      assert.notEqual(
        up.style.position,
        "absolute",
        "顶部滚动箭头不应 absolute 叠加遮挡首项文字",
      );
      assert.notEqual(
        down.style.position,
        "absolute",
        "底部滚动箭头不应 absolute 叠加遮挡末项文字",
      );
      assert.equal(up.classList.contains("shrink-0"), true, "顶部滚动箭头应 shrink-0");
      assert.equal(down.classList.contains("shrink-0"), true, "底部滚动箭头应 shrink-0");
    } finally {
      await dom.act(async () => {
        await Promise.resolve();
      });
      mounted.unmount();
    }
  } finally {
    await dom.act(async () => {
      await Promise.resolve();
    });
    dom.dispose();
  }
});

test("A-05: Select 上弹避让 Field 字段标签，下弹不增加额外偏移", async () => {
  const dom = installDom();
  const prevCSS = globalThis.CSS;
  globalThis.CSS = { escape: (s) => String(s).replace(/([^a-zA-Z0-9_-])/g, "\\$1") };
  try {
    const selectMod = await import("../src/select.tsx");
    const { Field } = await import("../src/field.tsx");

    assert.equal(typeof selectMod.resolveSelectSideOffset, "function", "应导出 resolveSelectSideOffset");
    assert.equal(typeof selectMod.measureFieldLabelClearance, "function", "应导出 measureFieldLabelClearance");

    assert.equal(selectMod.resolveSelectSideOffset(4, "bottom", 30), 4, "向下展开不应叠加标签避让");
    assert.equal(selectMod.resolveSelectSideOffset(4, "top", 30), 34, "向上展开必须避让字段标签高度");
    assert.equal(selectMod.resolveSelectSideOffset(4, "top", 0), 4, "无标签避让高度时保持原偏移");

    const mounted = dom.mount(
      h(
        Field,
        { label: "已存代理", required: true },
        h(
          selectMod.Select,
          { value: "a" },
          h(selectMod.SelectTrigger, { "data-testid": "trigger" }, h(selectMod.SelectValue, null, "代理 A")),
          h(selectMod.SelectContent, null, h(selectMod.SelectItem, { value: "a" }, "代理 A")),
        ),
      ),
    );
    try {
      const label = dom.document.querySelector('[data-slot="field"] label');
      const trigger = dom.document.querySelector('[data-testid="trigger"]');
      assert.ok(label && trigger, "应渲染 Field label 与 SelectTrigger");
      label.getBoundingClientRect = () => ({ top: 600, bottom: 620, left: 16, right: 120, width: 104, height: 20 });
      trigger.getBoundingClientRect = () => ({ top: 629, bottom: 674, left: 16, right: 374, width: 358, height: 45 });
      assert.equal(
        selectMod.measureFieldLabelClearance(trigger),
        29,
        "应精确测出触发器顶边到标签顶边的避让距离",
      );

      label.getBoundingClientRect = () => ({ top: 635, bottom: 655, left: 16, right: 100, width: 84, height: 20 });
      assert.equal(selectMod.measureFieldLabelClearance(trigger), 0, "水平标签不应触发纵向避让");
    } finally {
      await dom.act(async () => {
        await Promise.resolve();
      });
      mounted.unmount();
    }
  } finally {
    if (prevCSS === undefined) delete globalThis.CSS;
    else globalThis.CSS = prevCSS;
    await dom.act(async () => {
      await Promise.resolve();
    });
    dom.dispose();
  }
});

test("B-04: Tabs 横向溢出在初次挂载、scrollIntoView 后与滚动两端正确更新渐隐状态", async () => {
  const dom = installDom();
  try {
    const { Tabs, TabsList, TabsTab } = await import("../src/tabs.tsx");
    const listWidth = 300;
    const totalWidth = 620;
    let fakeScrollLeft = 0;

    const renderTabs = (value) =>
      h(
        Tabs,
        { value },
        h(
          TabsList,
          { "aria-label": "VPS 详情" },
          h(TabsTab, { value: "overview" }, "概览"),
          h(TabsTab, { value: "nodes" }, "节点与出口"),
          h(TabsTab, { value: "routes" }, "服务端分流"),
          h(TabsTab, { value: "kernels" }, "内核"),
          h(TabsTab, { value: "certs" }, "证书"),
          h(TabsTab, { value: "traffic" }, "流量"),
        ),
      );

    const mounted = dom.mount(renderTabs("overview"));
    try {
      const list = dom.document.querySelector('[data-slot="tabs-list"]');
      const tabs = list ? Array.from(list.querySelectorAll('[role="tab"]')) : [];
      const lastTab = tabs[tabs.length - 1];
      assert.ok(list && lastTab, "应渲染 TabsList 与末项 Tab");

      Object.defineProperty(list, "clientWidth", { configurable: true, get: () => listWidth });
      Object.defineProperty(list, "scrollWidth", { configurable: true, get: () => totalWidth });
      Object.defineProperty(list, "scrollLeft", {
        configurable: true,
        get: () => fakeScrollLeft,
        set: (v) => {
          fakeScrollLeft = v;
        },
      });
      lastTab.scrollIntoView = () => {
        fakeScrollLeft = 320;
      };

      mounted.rerender(renderTabs("traffic"));
      await dom.act(async () => {
        const deadline = Date.now() + 1000;
        while (list.getAttribute("data-overflow-left") !== "true") {
          if (Date.now() >= deadline) {
            throw new Error("等待 TabsList data-overflow-left=true 超时");
          }
          await new Promise((resolve) => setTimeout(resolve, 5));
        }
      });
      assert.equal(
        list.getAttribute("data-overflow-left"),
        "true",
        "scrollIntoView 无 scroll 事件时，重算后左侧应标记溢出渐隐",
      );
      assert.equal(
        list.getAttribute("data-overflow-right"),
        null,
        "已滚到最右端时右侧不应标记溢出渐隐",
      );
      assert.match(list.style.maskImage, /transparent.*black/, "左侧溢出时应输出左端渐隐 maskImage");

      await dom.act(async () => {
        fakeScrollLeft = 120;
        list.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(list.getAttribute("data-overflow-left"), "true");
      assert.equal(list.getAttribute("data-overflow-right"), "true");

      await dom.act(async () => {
        fakeScrollLeft = 0;
        list.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(list.getAttribute("data-overflow-left"), null);
      assert.equal(list.getAttribute("data-overflow-right"), "true");
    } finally {
      await dom.act(async () => {
        await Promise.resolve();
      });
      mounted.unmount();
    }
  } finally {
    await dom.act(async () => {
      await Promise.resolve();
    });
    dom.dispose();
  }
});

test("C-05: 复用的 useHorizontalOverflowFade 在溢出导航条上正确标记右端与双端渐隐", async () => {
  const dom = installDom();
  try {
    const tabsMod = await import("../src/tabs.tsx");
    assert.equal(
      typeof tabsMod.useHorizontalOverflowFade,
      "function",
      "tabs.tsx 应导出 useHorizontalOverflowFade 供 settings-index 等横向导航复用",
    );
    assert.equal(typeof tabsMod.computeHorizontalOverflow, "function", "应导出 computeHorizontalOverflow");
    assert.equal(typeof tabsMod.buildTabsMaskImage, "function", "应导出 buildTabsMaskImage");

    let scrollLeft = 0;
    let navEl = null;

    function NavHarness() {
      const ref = useRef(null);
      const { fade, maskImage } = tabsMod.useHorizontalOverflowFade(ref, "horizontal");
      return h(
        "nav",
        {
          ref: (el) => {
            ref.current = el;
            navEl = el;
            if (el) {
              Object.defineProperty(el, "clientWidth", { configurable: true, get: () => 300 });
              Object.defineProperty(el, "scrollWidth", { configurable: true, get: () => 620 });
              Object.defineProperty(el, "scrollLeft", {
                configurable: true,
                get: () => scrollLeft,
                set: (v) => {
                  scrollLeft = v;
                },
              });
            }
          },
          className: "settings-index",
          "aria-label": "设置分区",
          "data-overflow-left": fade.left ? "true" : undefined,
          "data-overflow-right": fade.right ? "true" : undefined,
          style: maskImage ? { maskImage, WebkitMaskImage: maskImage } : undefined,
        },
        h("a", { href: "#me" }, "账号"),
        h("a", { href: "#domain" }, "域名与证书"),
      );
    }

    const mounted = dom.mount(h(NavHarness));
    try {
      assert.ok(navEl, "应挂载 nav 元素");
      assert.equal(navEl.getAttribute("data-overflow-left"), null);
      assert.equal(navEl.getAttribute("data-overflow-right"), "true", "右侧未展示完时应出现右侧渐隐标记");
      assert.match(navEl.style.maskImage, /transparent/, "右侧溢出时应输出渐隐 maskImage");

      await dom.act(async () => {
        scrollLeft = 100;
        navEl.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(navEl.getAttribute("data-overflow-left"), "true");
      assert.equal(navEl.getAttribute("data-overflow-right"), "true");

      await dom.act(async () => {
        scrollLeft = 320;
        navEl.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(navEl.getAttribute("data-overflow-left"), "true");
      assert.equal(navEl.getAttribute("data-overflow-right"), null);
    } finally {
      await dom.act(async () => {
        await Promise.resolve();
      });
      mounted.unmount();
    }
  } finally {
    await dom.act(async () => {
      await Promise.resolve();
    });
    dom.dispose();
  }
});

test("A-07: DialogPinned 的 divider 属性输出正式 data-divider=\"true\" 语义属性", async () => {
  const dom = installDom();
  try {
    const { Dialog, DialogContent, DialogDescription, DialogPinned, DialogTitle } = await import(
      "../src/dialog.tsx"
    );

    const renderWith = (divider) =>
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "xl" },
          h(DialogTitle, { className: "sr-only" }, "节点详情"),
          h(DialogDescription, { className: "sr-only" }, "状态"),
          h(DialogPinned, { divider }, h("span", null, "节点标题")),
          h("div", null, "正文"),
        ),
      );

    const mounted = dom.mount(renderWith(undefined));
    try {
      const pinned = dom.document.querySelector('[data-slot="dialog-pinned"]');
      assert.ok(pinned, "应渲染 dialog-pinned");
      assert.equal(pinned.getAttribute("data-divider"), null, "默认未传 divider 时不应输出 data-divider");

      mounted.rerender(renderWith(true));
      assert.equal(
        pinned.getAttribute("data-divider"),
        "true",
        "传入 divider={true} 时应输出 data-divider=\"true\"",
      );

      mounted.rerender(renderWith(false));
      assert.equal(
        pinned.getAttribute("data-divider"),
        null,
        "传入 divider={false} 时不应输出 data-divider",
      );
    } finally {
      await dom.act(async () => {
        await Promise.resolve();
      });
      mounted.unmount();
    }
  } finally {
    await dom.act(async () => {
      await Promise.resolve();
    });
    dom.dispose();
  }
});

test("D-01/D-05: 弹窗正文在有更多内容时显示底部渐隐标记，滚到底后消失", async () => {
  const dom = installDom();
  try {
    const { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } = await import(
      "../src/dialog.tsx"
    );

    const mounted = dom.mount(
      h(
        Dialog,
        { open: true },
        h(
          DialogContent,
          { size: "lg" },
          h(DialogTitle, null, "订阅改动预演"),
          h(DialogDescription, null, "确认影响范围"),
          h("div", { style: { height: "1200px" } }, "长内容"),
          h(DialogFooter, null, h("button", { type: "button" }, "取消")),
        ),
      ),
    );
    try {
      const body = dom.document.querySelector('[data-slot="dialog-body"]');
      const viewport = body?.querySelector('[data-slot="scroll-area-viewport"]');
      assert.ok(body && viewport, "应渲染 dialog-body 与滚动视口");

      let scrollTop = 0;
      defineMetrics(viewport, { scrollHeight: 1000, clientHeight: 400 });
      Object.defineProperty(viewport, "scrollTop", {
        configurable: true,
        get: () => scrollTop,
        set: (v) => {
          scrollTop = v;
        },
      });

      await dom.act(async () => {
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(
        body.getAttribute("data-overflow-bottom"),
        "true",
        "底部尚有未滚出内容时应标记 data-overflow-bottom=true",
      );

      await dom.act(async () => {
        scrollTop = 600;
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(
        body.getAttribute("data-overflow-bottom"),
        null,
        "滚到底部时必须移除 data-overflow-bottom，避免常驻遮挡按钮",
      );

      await dom.act(async () => {
        scrollTop = 200;
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(
        body.getAttribute("data-overflow-bottom"),
        "true",
        "从底部回滚后应重新显示底部渐隐标记",
      );

      defineMetrics(viewport, { scrollHeight: 350, clientHeight: 400 });
      await dom.act(async () => {
        scrollTop = 0;
        viewport.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.equal(body.getAttribute("data-overflow-bottom"), null, "内容未溢出时不应显示底部渐隐");
    } finally {
      await dom.act(async () => {
        await Promise.resolve();
      });
      mounted.unmount();
    }
  } finally {
    await dom.act(async () => {
      await Promise.resolve();
    });
    dom.dispose();
  }
});

test("D-07: default 主按钮禁用态不覆盖为 opacity-100，明显弱于可用 outline 次按钮", async () => {
  const { buttonVariants } = await import("../src/button.tsx");
  const tokens = buttonVariants({ variant: "default" }).split(/\s+/).filter(Boolean);
  assert.equal(
    tokens.includes("disabled:opacity-100"),
    false,
    "禁用主按钮不应强制 disabled:opacity-100 导致与可点次按钮混淆",
  );
  assert.equal(tokens.includes("disabled:opacity-50"), true, "禁用主按钮应回落到 disabled:opacity-50");
  assert.equal(tokens.includes("disabled:border-[var(--weir-disabled-line)]"), true);
  assert.equal(tokens.includes("disabled:bg-[var(--weir-disabled-bg)]"), true);
  assert.equal(tokens.includes("disabled:text-[var(--weir-disabled-ink)]"), true);
  assert.equal(tokens.includes("disabled:shadow-none"), true);
  assert.equal(tokens.includes("disabled:font-medium"), true);
});

test("D-03: 叠层弹窗时下层标记 data-covered，单层与关闭后恢复", async () => {
  const dom = installDom();
  try {
    const { Dialog, DialogContent, DialogDescription, DialogTitle } = await import(
      "../src/dialog.tsx"
    );

    const renderStack = (upperOpen) =>
      h(
        "div",
        null,
        h(
          Dialog,
          { open: true },
          h(
            DialogContent,
            { size: "lg", "data-testid": "lower-popup" },
            h(DialogTitle, null, "下层抽屉"),
            h(DialogDescription, null, "订阅组详情"),
            h("div", null, "正文"),
          ),
        ),
        upperOpen
          ? h(
              Dialog,
              { open: true },
              h(
                DialogContent,
                { size: "sm", layer: "top", "data-testid": "upper-popup" },
                h(DialogTitle, null, "确认保存"),
                h(DialogDescription, null, "二次确认"),
              ),
            )
          : null,
      );

    const mounted = dom.mount(renderStack(false));
    try {
      const lower = dom.document.querySelector('[data-testid="lower-popup"]');
      assert.ok(lower, "应渲染下层弹窗");
      assert.equal(lower.getAttribute("data-covered"), null, "单层弹窗不应标记 data-covered");
      assert.ok(lower.querySelector('[data-slot="dialog-handle"]'), "单层弹窗应保留拖拽柄");

      mounted.rerender(renderStack(true));
      const upper = dom.document.querySelector('[data-testid="upper-popup"]');
      assert.ok(upper, "应渲染上层确认弹窗");
      assert.equal(lower.getAttribute("data-covered"), "true", "叠层时下层弹窗应标记 data-covered=true");
      assert.equal(upper.getAttribute("data-covered"), null, "顶层弹窗不应标记 data-covered");

      mounted.rerender(renderStack(false));
      assert.equal(lower.getAttribute("data-covered"), null, "上层关闭后下层应恢复为非遮盖态");
    } finally {
      await dom.act(async () => {
        await Promise.resolve();
      });
      mounted.unmount();
    }
  } finally {
    await dom.act(async () => {
      await Promise.resolve();
    });
    dom.dispose();
  }
});

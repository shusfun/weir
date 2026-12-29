import { test } from "node:test";
import assert from "node:assert/strict";
import {
  registerConsoleTsLoader,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const {
  isSelectorGroup,
  normalizeSelectorExitIds,
  selectorExitIds,
} = await import("../src/lib/scenario.ts");

function sampleExits() {
  return {
    items: [
      {
        id: 17,
        owner_user_id: null,
        tag: "exit-17",
        label: "日本家宽",
        remark: "日本家宽备注",
        kind: "socks5",
        enabled: true,
        policy_type: "normal",
        references: [],
        summary: { name: "日本家宽", kind: "socks5", region: "JP" },
      },
      {
        id: 18,
        owner_user_id: null,
        tag: "exit-18",
        label: "美西家宽",
        remark: "美西家宽",
        kind: "socks5",
        enabled: true,
        policy_type: "normal",
        references: [],
        summary: { name: "美西家宽", kind: "socks5", region: "US" },
      },
      {
        id: 19,
        owner_user_id: null,
        tag: "exit-19",
        label: "新加坡落地",
        remark: "备选",
        kind: "http",
        enabled: true,
        policy_type: "normal",
        references: [],
        summary: { name: "新加坡落地", kind: "http", region: "SG" },
      },
      {
        id: 20,
        owner_user_id: null,
        tag: "exit-20",
        label: "已停用出口",
        remark: "停用说明",
        kind: "socks5",
        enabled: false,
        policy_type: "normal",
        references: [],
        summary: { name: "已停用出口", kind: "socks5", region: "DE" },
      },
      {
        id: 21,
        owner_user_id: null,
        tag: "exit-21",
        label: "直连出口",
        remark: "",
        kind: "freedom",
        enabled: true,
        policy_type: "normal",
        references: [],
        summary: { name: "直连出口", kind: "freedom", region: "" },
      },
      {
        id: 22,
        owner_user_id: 2,
        tag: "exit-22",
        label: "用户自建出口",
        remark: "",
        kind: "socks5",
        enabled: true,
        policy_type: "normal",
        references: [],
        summary: { name: "用户自建出口", kind: "socks5", region: "HK" },
      },
    ],
    kinds: [
      { kind: "socks5", label: "SOCKS5", group: "external", description: "", admin_only: false },
      { kind: "http", label: "HTTP", group: "external", description: "", admin_only: false },
      { kind: "freedom", label: "直连", group: "local", description: "", admin_only: true },
    ],
    directory: [],
  };
}

function sampleProxyView(exitIds = [18, 17]) {
  return {
    user_id: 1,
    policy: {
      version: 1,
      revision: 7,
      auto: { refresh_minutes: 60 },
      groups: [
        {
          id: 10,
          name: "AI 专线",
          kind: "fallback",
          members: [],
          interval_seconds: 300,
          tolerance_ms: 50,
          selector: { exit_ids: exitIds },
        },
      ],
    },
    groups: [
      {
        group: {
          id: 10,
          name: "AI 专线",
          kind: "fallback",
          members: [],
          interval_seconds: 300,
          tolerance_ms: 50,
          selector: { exit_ids: exitIds },
        },
        members: [
          {
            ref: "node:101",
            available: true,
            line: {
              ref: "node:101",
              name: "东京入口",
              node_id: 101,
              chained: false,
              gate_status: "online",
              health: "ok",
              available: true,
            },
          },
        ],
        valid_members: 1,
        used_by: [],
        effective_target: "group:10",
      },
    ],
    lines: [
      {
        ref: "node:101",
        name: "东京入口",
        node_id: 101,
        chained: false,
        gate_status: "online",
        health: "ok",
        available: true,
      },
    ],
    layout: [
      {
        ref: "proxy",
        name: "PROXY",
        member_refs: ["group:10"],
        members: ["AI 专线"],
      },
    ],
  };
}

function mockResponse(body, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: new Headers({ "content-type": "application/json" }),
    text: async () => JSON.stringify(body),
    json: async () => body,
  };
}

async function flush() {
  for (let i = 0; i < 6; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
  }
}

async function withMountedApp(run) {
  const { installDom } = await import("../../../packages/ui/test/dom-mount.mjs");
  const dom = installDom({ url: "http://localhost/proxy" });
  const prevFetch = globalThis.fetch;
  const prevCssDesc = Object.getOwnPropertyDescriptor(globalThis, "CSS");
  const clients = [];
  if (!globalThis.CSS?.escape) {
    Object.defineProperty(globalThis, "CSS", {
      value: {
        escape: (value) => String(value).replace(/[^a-zA-Z0-9_-]/g, (ch) => `\\${ch}`),
      },
      configurable: true,
      writable: true,
    });
  }
  try {
    const React = (await import("react")).default;
    const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
    const { MemoryRouter } = await import("react-router-dom");
    const { TooltipProvider, ConfirmProvider, ToastProvider } = await import("@weir/ui");
    const { RoleProvider } = await import("../src/lib/role.tsx");
    const { ProxyGroups } = await import("../src/components/proxy-groups.tsx");
    const { GroupDialog } = await import("../src/components/proxy-group-dialog.tsx");
    const h = React.createElement;

    const createClient = (exitsData) => {
      const client = new QueryClient({
        defaultOptions: {
          queries: { retry: false, staleTime: Infinity, gcTime: Infinity, refetchOnMount: false },
          mutations: { gcTime: Infinity },
        },
      });
      if (exitsData) {
        client.setQueryData(["exits", true, undefined], exitsData);
      }
      clients.push(client);
      return client;
    };

    const wrap = (client, element, admin) =>
      h(
        MemoryRouter,
        { initialEntries: ["/proxy"] },
        h(
          RoleProvider,
          { admin },
          h(
            QueryClientProvider,
            { client },
            h(
              ToastProvider,
              null,
              h(ConfirmProvider, null, h(TooltipProvider, null, element)),
            ),
          ),
        ),
      );

    await run({ dom, h, createClient, wrap, ProxyGroups, GroupDialog });
  } finally {
    for (const client of clients) client.clear();
    globalThis.fetch = prevFetch;
    if (prevCssDesc) Object.defineProperty(globalThis, "CSS", prevCssDesc);
    else delete globalThis.CSS;
    dom.dispose();
  }
}

function findCheckboxLabel(doc, labelText) {
  const labels = [...doc.querySelectorAll("label")];
  return labels.find((el) => el.textContent?.includes(labelText)) ?? null;
}

function findCheckboxByLabel(doc, labelText) {
  return findCheckboxLabel(doc, labelText)?.querySelector('[role="checkbox"]') ?? null;
}

function clickElement(act, el) {
  assert.ok(el, "目标元素不存在");
  act(() => {
    el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  });
}

function findSubmitButton(doc) {
  return [...doc.querySelectorAll("button")].find(
    (btn) => btn.getAttribute("type") === "submit" && btn.textContent?.includes("保存修改"),
  );
}

test("normalizeSelectorExitIds 与 selectorExitIds 去重、升序并过滤非法值", () => {
  assert.deepEqual(normalizeSelectorExitIds([18, 17, 18, 0, -3, 1.5, "19", null, undefined]), [17, 18]);
  assert.deepEqual(selectorExitIds({ selector: { exit_ids: [18, 17, 18, 0, -1, 1.2, "3"] } }), [17, 18]);
  assert.deepEqual(selectorExitIds({ selector: { exit_ids: [5] } }), [5]);
  assert.deepEqual(selectorExitIds({ selector: { exit_id: 3 } }), []);
  assert.deepEqual(selectorExitIds({ selector: { exit_ids: [] } }), []);
  assert.deepEqual(selectorExitIds({ selector: [] }), []);
  assert.deepEqual(selectorExitIds({ selector: null }), []);
  assert.deepEqual(selectorExitIds(null), []);
  assert.deepEqual(selectorExitIds(undefined), []);
  assert.equal(isSelectorGroup({ selector: { exit_ids: [17, 18] } }), true);
});

test("ProxyGroups 管理员展示多落地出口与缺失兜底，普通用户隐藏固定落地", async () => {
  await withMountedApp(async ({ dom, h, createClient, wrap, ProxyGroups }) => {
    const view = sampleProxyView([18, 17, 99]);
    const adminClient = createClient(sampleExits());
    const adminMounted = dom.mount(
      wrap(adminClient, h(ProxyGroups, { base: "/admin/proxy", view, onUpdated: () => {}, admin: true }), true),
    );
    await dom.act(async () => {
      await flush();
    });
    const adminText = adminMounted.container.textContent ?? "";
    assert.ok(adminText.includes("固定落地："), "管理员视图应展示固定落地行");
    assert.ok(adminText.includes("日本家宽"), "应展示出口 17 名称");
    assert.ok(adminText.includes("美西家宽"), "应展示出口 18 名称");
    assert.ok(adminText.includes("出口 #99"), "缺失出口应兜底显示编号");
    const links = [...adminMounted.container.querySelectorAll("a")].map((a) => a.textContent?.trim());
    assert.ok(links.includes("日本家宽"));
    assert.ok(links.includes("美西家宽"));
    adminMounted.unmount();

    const userClient = createClient(null);
    const userMounted = dom.mount(
      wrap(userClient, h(ProxyGroups, { base: "/me/proxy", view, onUpdated: () => {}, admin: false }), false),
    );
    await dom.act(async () => {
      await flush();
    });
    const userText = userMounted.container.textContent ?? "";
    assert.equal(userText.includes("固定落地"), false, "普通用户视图不得展示固定落地");
    assert.equal(userText.includes("日本家宽"), false, "普通用户视图不得泄露出口名称");
    assert.equal(userText.includes("美西家宽"), false, "普通用户视图不得泄露出口名称");
    assert.equal(userText.includes("出口 #99"), false, "普通用户视图不得泄露出口编号");
    userMounted.unmount();
  });
});

test("GroupDialog 管理员多出口勾选、兜底移除、空选择拦截及载荷校验", async () => {
  await withMountedApp(async ({ dom, h, createClient, wrap, GroupDialog }) => {
    const calls = [];
    globalThis.fetch = async (url, init = {}) => {
      calls.push({ url: String(url), method: init.method ?? "GET", body: init.body ? JSON.parse(init.body) : null });
      return mockResponse({ preview: ["更新 AI 专线"], impact: { users: [], gates: [] } });
    };

    const view = sampleProxyView([18, 17, 20, 99]);
    const client = createClient(sampleExits());
    const mounted = dom.mount(
      wrap(
        client,
        h(GroupDialog, {
          base: "/admin/proxy",
          view,
          value: view.groups[0].group,
          admin: true,
          close: () => {},
          saved: () => {},
        }),
        true,
      ),
    );
    await dom.act(async () => {
      await flush();
    });

    const doc = dom.document;
    const dialogText = doc.body.textContent ?? "";
    assert.ok(dialogText.includes("绑定落地出口（已选 4）"));
    assert.ok(dialogText.includes("已停用"), "已绑定的停用出口应保留并标注已停用");
    assert.ok(dialogText.includes("出口 #99（不在列表中）"), "缺失出口应兜底显示");
    assert.equal(dialogText.includes("直连出口"), false, "未绑定的 freedom 出口不得展示");
    assert.equal(dialogText.includes("用户自建出口"), false, "未绑定的非管理员出口不得展示");

    const cb17 = findCheckboxByLabel(doc, "日本家宽");
    const cb18 = findCheckboxByLabel(doc, "美西家宽");
    const cb19 = findCheckboxByLabel(doc, "新加坡落地");
    const cb20 = findCheckboxByLabel(doc, "已停用出口");
    const cb99 = findCheckboxByLabel(doc, "出口 #99（不在列表中）");
    assert.equal(cb17?.getAttribute("aria-checked"), "true");
    assert.equal(cb18?.getAttribute("aria-checked"), "true");
    assert.equal(cb19?.getAttribute("aria-checked"), "false");
    assert.equal(cb20?.getAttribute("aria-checked"), "true");
    assert.equal(cb99?.getAttribute("aria-checked"), "true");

    // 取消 20 和 99，勾选 19，提交时载荷应为升序 [17, 18, 19] 且不含 members
    clickElement(dom.act, findCheckboxLabel(doc, "已停用出口"));
    clickElement(dom.act, findCheckboxLabel(doc, "出口 #99（不在列表中）"));
    clickElement(dom.act, findCheckboxLabel(doc, "新加坡落地"));
    await dom.act(async () => {
      await flush();
    });
    assert.equal(findCheckboxByLabel(doc, "新加坡落地")?.getAttribute("aria-checked"), "true", "勾选 19 后应保持选中");
    clickElement(dom.act, findSubmitButton(doc));
    await dom.act(async () => {
      await flush();
    });

    assert.equal(calls.length, 1, "应发起一次预演请求");
    assert.ok(calls[0].url.includes("dryRun=true"));
    assert.equal(calls[0].method, "PUT");
    assert.deepEqual(calls[0].body.selector, { exit_ids: [17, 18, 19] });
    assert.equal("members" in calls[0].body, false, "动态选择器组载荷不得包含 members");

    // 关闭预演确认弹窗后再清空全部出口，验证前端拦截且不发请求
    const cancelPreview = [...doc.querySelectorAll("button")].find((b) => b.textContent?.trim() === "取消");
    if (cancelPreview) {
      clickElement(dom.act, cancelPreview);
      await dom.act(async () => {
        await flush();
      });
    }
    calls.length = 0;
    clickElement(dom.act, findCheckboxLabel(doc, "日本家宽"));
    clickElement(dom.act, findCheckboxLabel(doc, "美西家宽"));
    clickElement(dom.act, findCheckboxLabel(doc, "新加坡落地"));
    clickElement(dom.act, findSubmitButton(doc));
    await dom.act(async () => {
      await flush();
    });

    assert.equal(calls.length, 0, "清空全部出口后不得发起请求");
    assert.ok((doc.body.textContent ?? "").includes("请至少选择一个落地出口"));
    mounted.unmount();
  });
});

test("GroupDialog 服务端返回 invalid_group_selector 时标红到 selector 字段", async () => {
  await withMountedApp(async ({ dom, h, createClient, wrap, GroupDialog }) => {
    globalThis.fetch = async () =>
      mockResponse({ error: { code: "invalid_group_selector", detail: "存在不可用的落地出口" } }, 400);

    const view = sampleProxyView([17]);
    const client = createClient(sampleExits());
    const mounted = dom.mount(
      wrap(
        client,
        h(GroupDialog, {
          base: "/admin/proxy",
          view,
          value: view.groups[0].group,
          admin: true,
          close: () => {},
          saved: () => {},
        }),
        true,
      ),
    );
    await dom.act(async () => {
      await flush();
    });

    clickElement(dom.act, findSubmitButton(dom.document));
    await dom.act(async () => {
      await flush();
    });

    const alerts = [...dom.document.querySelectorAll('[role="alert"]')].map((el) => el.textContent?.trim());
    assert.ok(alerts.some((t) => t?.includes("存在不可用的落地出口")), `应显示字段错误，实际 alerts=${JSON.stringify(alerts)}`);
    mounted.unmount();
  });
});

test("GroupDialog 普通用户不显示绑定落地出口且提交载荷不含 selector", async () => {
  await withMountedApp(async ({ dom, h, createClient, wrap, GroupDialog }) => {
    const calls = [];
    globalThis.fetch = async (url, init = {}) => {
      calls.push({ url: String(url), method: init.method ?? "GET", body: init.body ? JSON.parse(init.body) : null });
      return mockResponse({ preview: ["更新 AI 专线"], impact: { users: [], gates: [] } });
    };

    const view = sampleProxyView([17, 18]);
    const client = createClient(null);
    const mounted = dom.mount(
      wrap(
        client,
        h(GroupDialog, {
          base: "/me/proxy",
          view,
          value: view.groups[0].group,
          admin: false,
          close: () => {},
          saved: () => {},
        }),
        false,
      ),
    );
    await dom.act(async () => {
      await flush();
    });

    const dialogText = dom.document.body.textContent ?? "";
    assert.equal(dialogText.includes("绑定落地出口"), false, "普通用户不得看到绑定落地出口");
    assert.equal(dialogText.includes("日本家宽"), false, "普通用户不得看到出口名称");

    clickElement(dom.act, findSubmitButton(dom.document));
    await dom.act(async () => {
      await flush();
    });

    assert.equal(calls.length, 1);
    assert.equal("selector" in calls[0].body, false, "普通用户提交载荷不得包含 selector");
    assert.equal("members" in calls[0].body, false, "动态选择器组载荷不得包含 members");
    mounted.unmount();
  });
});

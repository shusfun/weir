import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { registerConsoleTsLoader, setQueryError } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();
// system-rows.tsx 引入 shell/navigation.ts，后者读取 Vite 注入的 import.meta.env.DEV；
// 仅在本测试进程内把该字段补成布尔值以便真实挂载 LoginRows。
registerHooks({
  load(url, context, nextLoad) {
    const res = nextLoad(url, context);
    if (url.endsWith("/shell/navigation.ts") && typeof res?.source === "string") {
      return {
        ...res,
        source: res.source.replaceAll("import.meta.env.DEV", "false"),
      };
    }
    return res;
  },
});

const React = (await import("react")).default;
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { ConfirmProvider, ToastProvider, TooltipProvider } = await import("@weir/ui");
const { mountDom } = await import("../../../packages/ui/test/dom-mount.mjs");
const { LoginRows } = await import("../src/pages/system-rows.tsx");
const { SecurityCard } = await import("../src/components/system-settings.tsx");
const { DialogFooterActionsProvider, useSaveFooterSlot } = await import("../src/components/save-status.tsx");

function makeClient(setup) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity, refetchOnMount: false, enabled: false },
    },
  });
  setup?.(client);
  return client;
}

function wrap(client, element) {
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

function mountLoginRows(setup, onOpen = () => {}) {
  const client = makeClient((c) => {
    c.setQueryData(["turnstile-settings"], { configured: false });
    c.setQueryData(["smtp-settings"], { configured: false });
    c.setQueryData(["me"], { totp_enrolled: false });
    setup?.(c);
  });
  return mountDom(wrap(client, React.createElement(LoginRows, { open: onOpen })));
}

test("C15-1: formatSecurityPolicySummary 覆盖全开、全关、注册关闭、缺失未知与统一文案", async () => {
  const mod = await import("../src/lib/security-policy.ts");
  assert.equal(typeof mod.formatSecurityPolicySummary, "function");
  const { formatSecurityPolicySummary, securityPolicyFields } = mod;

  assert.equal(
    formatSecurityPolicySummary({
      registration_enabled: true,
      email_verification: true,
      totp_enabled: true,
      passkey_enabled: true,
      require_admin_mfa: true,
    }),
    "自助注册开启 · 邮箱验证开启 · 二次验证允许 · 通行密钥允许 · 管理员强制二次验证",
  );

  assert.equal(
    formatSecurityPolicySummary({
      registration_enabled: false,
      email_verification: false,
      totp_enabled: false,
      passkey_enabled: false,
      require_admin_mfa: false,
    }),
    "自助注册关闭 · 二次验证关闭 · 通行密钥关闭",
  );

  // 自助注册关闭时，即使 email_verification 为 true 也不得出现「邮箱验证」
  const regOff = formatSecurityPolicySummary({
    registration_enabled: false,
    email_verification: true,
    totp_enabled: true,
    passkey_enabled: true,
    require_admin_mfa: false,
  });
  assert.equal(regOff, "自助注册关闭 · 二次验证允许 · 通行密钥允许");
  assert.doesNotMatch(regOff, /邮箱验证/);

  assert.equal(
    formatSecurityPolicySummary({
      registration_enabled: true,
      email_verification: false,
      totp_enabled: true,
      passkey_enabled: true,
      require_admin_mfa: false,
    }),
    "自助注册开启 · 邮箱验证关闭 · 二次验证允许 · 通行密钥允许",
  );

  assert.equal(
    formatSecurityPolicySummary({
      registration_enabled: false,
      email_verification: false,
      totp_enabled: true,
      passkey_enabled: true,
      require_admin_mfa: true,
    }),
    "自助注册关闭 · 二次验证允许 · 通行密钥允许 · 管理员强制二次验证",
  );

  for (const bad of [
    undefined,
    null,
    {},
    [],
    { registration_enabled: false, totp_enabled: true },
    {
      registration_enabled: true,
      totp_enabled: true,
      passkey_enabled: true,
      require_admin_mfa: false,
    },
    {
      registration_enabled: "false",
      email_verification: false,
      totp_enabled: true,
      passkey_enabled: true,
      require_admin_mfa: false,
    },
  ]) {
    assert.equal(formatSecurityPolicySummary(bad), "未知", `输入 ${JSON.stringify(bad)} 应返回「未知」`);
  }

  for (const field of securityPolicyFields) {
    assert.doesNotMatch(field.label, /TOTP|（|）|两步验证/, `标签应统一且无括注：${field.label}`);
    assert.doesNotMatch(field.description, /两步验证/, `描述不应混用「两步验证」：${field.description}`);
  }
});

test("C15-2: LoginRows 外层不出现 5 个开关的 SwitchField，仅保留摘要行并可打开弹窗", () => {
  const opened = [];
  const dom = mountLoginRows(
    (c) => {
      c.setQueryData(["security-settings"], {
        registration_enabled: false,
        email_verification: false,
        totp_enabled: true,
        passkey_enabled: true,
        require_admin_mfa: true,
      });
    },
    (key) => opened.push(key),
  );
  try {
    const switches = dom.container.querySelectorAll('[role="switch"]');
    assert.equal(switches.length, 0, "LoginRows 外层不应渲染任何开关");

    const text = dom.container.textContent ?? "";
    assert.match(text, /自助注册关闭 · 二次验证允许 · 通行密钥允许 · 管理员强制二次验证/);
    assert.doesNotMatch(text, /邮箱验证/);
    assert.doesNotMatch(text, /两步验证/);

    const buttons = [...dom.container.querySelectorAll("button")];
    const loginPolicyBtn = buttons.find((el) => (el.textContent ?? "").includes("登录方式"));
    assert.ok(loginPolicyBtn, "应保留「登录方式」入口行");
    dom.act(() => {
      loginPolicyBtn.click();
    });
    assert.deepEqual(opened, ["login-policy"]);
  } finally {
    dom.unmount();
  }
});

test("C15-3: LoginRows 读取失败时显示「未知」与错误 Notice，不得显示成「关闭」", () => {
  const dom = mountLoginRows((c) => {
    setQueryError(c, ["security-settings"], new Error("后端不可用"));
  });
  try {
    const notice = dom.container.querySelector('[data-tone="bad"]');
    assert.ok(notice, "读取失败时应保留 bad Notice 错误提示");
    assert.match(notice.textContent ?? "", /读取登录与注册开关失败/);

    const buttons = [...dom.container.querySelectorAll("button")];
    const loginPolicyBtn = buttons.find((el) => (el.textContent ?? "").includes("登录方式"));
    assert.ok(loginPolicyBtn, "应保留「登录方式」入口行");
    const rowText = loginPolicyBtn.textContent ?? "";
    assert.match(rowText, /未知/);
    assert.doesNotMatch(rowText, /关闭/);
  } finally {
    dom.unmount();
  }
});

test("C15-4: SecurityCard 弹窗是唯一编辑入口，文案统一为「二次验证」且保留禁用规则", () => {
  function Harness() {
    const slot = useSaveFooterSlot();
    return React.createElement(
      DialogFooterActionsProvider,
      { value: slot.controller },
      React.createElement(SecurityCard),
    );
  }
  const client = makeClient((c) => {
    c.setQueryData(["security-settings"], {
      registration_enabled: false,
      email_verification: false,
      totp_enabled: false,
      passkey_enabled: true,
      require_admin_mfa: false,
    });
    c.setQueryData(["smtp-settings"], { configured: false });
    c.setQueryData(["me"], { totp_enrolled: false });
  });
  const dom = mountDom(wrap(client, React.createElement(Harness)));
  try {
    const choiceFields = [...dom.container.querySelectorAll('[data-slot="choice-field"]')];
    assert.equal(choiceFields.length, 5, "SecurityCard 弹窗应包含全部 5 个策略 choice-field");
    const switches = [...dom.container.querySelectorAll('[role="switch"]')];
    assert.equal(switches.length, 5, "SecurityCard 弹窗应包含全部 5 个策略开关");
    const text = dom.container.textContent ?? "";
    assert.match(text, /允许二次验证/);
    assert.match(text, /允许通行密钥登录/);
    assert.match(text, /管理员必须开启二次验证/);
    assert.match(text, /允许自助注册/);
    assert.match(text, /注册时验证邮箱/);
    assert.doesNotMatch(text, /（TOTP）|两步验证/);
    // 验证禁用规则：totp_enabled 关闭时，管理员强制二次验证不可用
    const mfaRow = switches.find((el) =>
      (el.closest('[data-slot="choice-field"]')?.textContent ?? "").includes("管理员必须开启二次验证"),
    );
    assert.ok(mfaRow, "应通过 [data-slot=\"choice-field\"] 找到管理员必须开启二次验证开关");
    assert.equal(
      mfaRow.disabled || mfaRow.getAttribute("aria-disabled") === "true" || mfaRow.hasAttribute("data-disabled"),
      true,
      "二次验证关闭时管理员强制二次验证开关应被禁用",
    );
  } finally {
    dom.unmount();
  }
});

test("C15-5: LoginRows 渲染和点击不会发出 PUT /admin/settings/security", async () => {
  const requests = [];
  const origFetch = globalThis.fetch;
  globalThis.fetch = async (input, init = {}) => {
    const url = typeof input === "string" ? input : input?.url ?? "";
    const method = (init.method ?? "GET").toUpperCase();
    requests.push({ url, method });
    if (url.includes("/admin/settings/security")) {
      return new Response(
        JSON.stringify({
          registration_enabled: false,
          email_verification: false,
          totp_enabled: true,
          passkey_enabled: true,
          require_admin_mfa: false,
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    return new Response(JSON.stringify({ configured: false }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  };
  const opened = [];
  const dom = mountLoginRows(
    (c) => {
      c.setQueryData(["security-settings"], {
        registration_enabled: false,
        email_verification: false,
        totp_enabled: true,
        passkey_enabled: true,
        require_admin_mfa: false,
      });
    },
    (key) => opened.push(key),
  );
  try {
    const buttons = [...dom.container.querySelectorAll("button")];
    assert.ok(buttons.length > 0, "LoginRows 应至少渲染可点击行");
    for (const btn of buttons) {
      await dom.act(async () => {
        btn.click();
        await Promise.resolve();
      });
    }
    const puts = requests.filter(
      (r) => r.method === "PUT" && r.url.includes("/admin/settings/security"),
    );
    assert.deepEqual(puts, [], "LoginRows 渲染或点击不得发出 PUT /admin/settings/security");
    assert.deepEqual(
      requests.filter((r) => r.method === "PUT"),
      [],
      "LoginRows 渲染或点击不得发出任何 PUT 请求",
    );
    assert.ok(opened.includes("login-policy"), "点击登录方式行应打开弹窗");
  } finally {
    dom.unmount();
    globalThis.fetch = origFetch;
  }
});

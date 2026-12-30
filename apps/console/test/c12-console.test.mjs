import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import {
  createConsoleRenderer,
  registerConsoleTsLoader,
  setQueryError,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();
// 部分页面/组件（gates.tsx、observe.tsx、dsh.tsx 等）直接或间接读取 Vite 注入的 import.meta.env.DEV；
// 仅在本测试进程内替换成 false，以便在 Node ESM 中真实挂载组件（参照 c15-login-policy.test.mjs）。
registerHooks({
  load(url, context, nextLoad) {
    const res = nextLoad(url, context);
    if (typeof res?.source === "string" && res.source.includes("import.meta.env.DEV")) {
      return {
        ...res,
        source: res.source.replaceAll("import.meta.env.DEV", "false"),
      };
    }
    return res;
  },
});

const React = (await import("react")).default;
const { renderToStaticMarkup } = await import("react-dom/server");
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { TooltipProvider, ConfirmProvider, ToastProvider } = await import("@weir/ui");
const { mountDom, installDom } = await import("../../../packages/ui/test/dom-mount.mjs");
const { ApiError } = await import("../src/api.ts");
const { RoleProvider } = await import("../src/lib/role.tsx");
const { AUTO_OPTIMIZE_QUERY_KEYS } = await import("../src/lib/auto-optimize.ts");
const { OpsOverview } = await import("../src/features/observability/ops-overview.tsx");
const { AutoOptimizeOverview } = await import("../src/components/auto-optimize-overview.tsx");
const { AutoOptimizeStepList, ExpandableReasonText, RecentRunColumn } = await import(
  "../src/components/auto-optimize-overview-parts.tsx"
);
const { AutoOptimizeCircuitBanner } = await import("../src/components/auto-optimize-circuit-banner.tsx");
const { DshWindow } = await import("../src/components/dsh.tsx");
const { GatesPage } = await import("../src/pages/gates.tsx");
const { ObservePage } = await import("../src/pages/observe.tsx");
const { useConsoleAttention } = await import("../src/lib/console-attention.ts");

const h = React.createElement;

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

function makeClient(setup) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity, refetchOnMount: false, enabled: false },
    },
  });
  setup?.(client);
  return client;
}

function wrap(client, element, { initialEntries = ["/"], admin = true } = {}) {
  return h(
    MemoryRouter,
    { initialEntries },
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
}

function sampleDraft(id = "draft-1", traceId = "trace-1234567890abcdef") {
  return {
    id,
    origin: "ops_analysis",
    explain: "测试草稿说明",
    trace_id: traceId,
    created_at: "2026-12-29T05:00:00Z",
    expires_at: "2026-12-29T06:00:00Z",
    steps: [{ title: "调整候选池" }],
  };
}

function sampleAutoOverview(circuit = { open: false, consecutive_failures: 0 }) {
  return {
    enabled: true,
    mode: "shadow",
    min_independent_gates: 2,
    counts_24h: { shadow: 1, applied: 0, blocked: 0 },
    pending_drafts: 0,
    circuit,
    pools: [],
    recent_runs: [
      {
        id: "r1",
        mode: "shadow",
        status: "shadow_recorded",
        target: "日常优选池",
        created_at: "2026-12-29T05:00:00Z",
        steps: [],
      },
    ],
  };
}

function sampleDshUnready() {
  return {
    settings: { enabled: false, domain: "", version: "", auto_analyze: false },
    status: { state: "stopped", logs: [] },
    installed: [],
    unsupported: "",
    ready: false,
    plugin: { label: "", note: "", loaded: "", error: "", verified: false },
  };
}

test("C12-P1-1: GatesPage 不在 MetricStrip 上方重复渲染 DraftsUnreadableNotice，只在待确认草稿指标 caption 呈现", () => {
  const client = makeClient((c) => {
    c.setQueryData(["gates"], [{ id: 1, name: "g1", online: true, enabled: true }]);
    c.setQueryData(["nodes"], []);
    c.setQueryData(["judge"], { enabled: false });
    c.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 2 });
  });
  const mounted = mountDom(wrap(client, h(GatesPage), { initialEntries: ["/gates"] }));
  try {
    const body = mounted.container;
    const noticeHits = [...body.querySelectorAll('[data-slot="notice"]')].filter((el) =>
      el.textContent?.includes("另有 2 份草稿读取失败"),
    );
    assert.equal(noticeHits.length, 0, "VPS 页不应渲染顶部 DraftsUnreadableNotice 横幅");
    const strip = body.querySelector('[data-slot="metric-strip"]');
    assert.ok(strip, "应渲染 MetricStrip");
    assert.match(strip.textContent ?? "", /另有 2 份草稿读取失败/, "不可读提示应只在 MetricStrip caption 中呈现");
  } finally {
    mounted.unmount();
  }
});

test("C12-P1-2: RecentRunColumn 与 AutoOptimizeOverview 最近记录双列网格顶部对齐", () => {
  const colHtml = renderWithClient(
    h(RecentRunColumn, {
      title: "影子记录",
      runs: sampleAutoOverview().recent_runs,
    }),
  );
  assert.match(colHtml, /\bcontent-start\b/, "RecentRunColumn 应使用 content-start 防止拉伸出空洞");

  const client = makeClient((c) => {
    c.setQueryData(AUTO_OPTIMIZE_QUERY_KEYS.overview, sampleAutoOverview());
  });
  const mounted = mountDom(wrap(client, h(AutoOptimizeOverview)));
  try {
    const grid = [...mounted.container.querySelectorAll("div")].find((el) =>
      el.classList.contains("md:grid-cols-2") && el.textContent?.includes("影子记录"),
    );
    assert.ok(grid, "应渲染最近记录双列网格");
    assert.ok(grid.classList.contains("items-start"), "最近记录双列网格应使用 items-start 顶部对齐");
  } finally {
    mounted.unmount();
  }
});

test("C12-P1-4: OpsOverview 在 ops-records / ai-drafts / observe-observations 返回 403 时渲染 forbidden 态", async () => {
  // 1) ops-records 403
  const recordsHtml = renderWithClient(h(OpsOverview), (client) => {
    client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
    client.setQueryData(["observe-observations", ""], []);
    client.setQueryData(["observe-gates"], []);
    setQueryError(client, ["ops-records"], new ApiError("你没有执行此操作的权限。", "forbidden", 403));
  });
  assert.match(recordsHtml, /data-kind="forbidden"/);
  assert.doesNotMatch(recordsHtml, /重新加载/);
  assert.match(recordsHtml, /无权限/);
  assert.doesNotMatch(recordsHtml, /读取失败/);

  // 2) ai-drafts 403（经真实 fetch 返回 403，完整走过 fetchDrafts → ApiError(403) → forbidden 渲染）
  const savedFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    const u = String(url);
    if (u.includes("/admin/ai/drafts")) {
      return new Response(
        JSON.stringify({ error: { code: "forbidden", message: "你没有执行此操作的权限。" } }),
        { status: 403, headers: { "content-type": "application/json" } },
      );
    }
    return new Response(JSON.stringify({ items: [] }), {
      status: 200,
      headers: { "content-type": "application/json" },
    });
  };
  const draftsClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity, refetchOnMount: false },
    },
  });
  draftsClient.setQueryData(["ops-records"], { items: [], corrupt_count: 0 });
  draftsClient.setQueryData(["observe-observations", ""], []);
  draftsClient.setQueryData(["observe-gates"], []);
  const draftsDom = mountDom(wrap(draftsClient, h(OpsOverview)));
  try {
    await draftsDom.act(async () => {
      await new Promise((r) => setTimeout(r, 40));
    });
    const draftsHtml = draftsDom.container.innerHTML;
    assert.match(draftsHtml, /data-kind="forbidden"/);
    assert.match(draftsHtml, /无权查看待确认草稿/);
    assert.doesNotMatch(draftsHtml, /重新加载/);
    assert.match(draftsHtml, /无权限/);
    assert.doesNotMatch(draftsHtml, /读取失败/);
  } finally {
    draftsDom.unmount();
    globalThis.fetch = savedFetch;
  }

  // 3) observe-observations 403
  const obsHtml = renderWithClient(h(OpsOverview), (client) => {
    client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
    client.setQueryData(["ops-records"], { items: [], corrupt_count: 0 });
    client.setQueryData(["observe-gates"], []);
    setQueryError(client, ["observe-observations", ""], new ApiError("你没有执行此操作的权限。", "forbidden", 403));
  });
  assert.match(obsHtml, /data-kind="forbidden"/);
  assert.match(obsHtml, /无权查看模型判断/);
  assert.doesNotMatch(obsHtml, /重新加载/);
});

test("C12-P1-7: DshWindow 未就绪时 fab 的 aria-label 与 title 均包含不可读草稿提示", () => {
  const client = makeClient((c) => {
    c.setQueryData(["dsh"], sampleDshUnready());
    c.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 2 });
  });
  const mounted = mountDom(wrap(client, h(DshWindow)));
  try {
    const fab = mounted.container.querySelector("button.dsh-fab");
    assert.ok(fab, "应渲染 dsh 悬浮按钮");
    assert.match(fab.getAttribute("aria-label") ?? "", /另有 2 份草稿读取失败/);
    assert.match(fab.getAttribute("title") ?? "", /另有 2 份草稿读取失败/);
  } finally {
    mounted.unmount();
  }
});

test("C12-P1-6: DshWindow useFabDodge 避让包裹复选框的 label，不误避让普通 span", () => {
  const client = makeClient((c) => {
    c.setQueryData(["dsh"], sampleDshUnready());
    c.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
  });
  const dom = installDom({ width: 390, height: 844 });
  let blockerEl = null;
  let rafQueue = [];
  let fabRefEl = null;
  let mounted;

  const origGetCS = dom.window.getComputedStyle.bind(dom.window);
  dom.window.requestAnimationFrame = (cb) => {
    rafQueue.push(cb);
    return rafQueue.length;
  };
  dom.window.cancelAnimationFrame = () => {};
  dom.window.getComputedStyle = (el) => {
    if (fabRefEl && el === fabRefEl) {
      return { bottom: "16px", right: "16px" };
    }
    return origGetCS(el);
  };
  globalThis.getComputedStyle = dom.window.getComputedStyle;
  dom.document.elementsFromPoint = () => (blockerEl ? [blockerEl] : []);

  const flushRaf = () => {
    dom.act(() => {
      const fns = rafQueue;
      rafQueue = [];
      for (const fn of fns) fn(0);
    });
  };

  try {
    mounted = dom.mount(
      wrap(
        client,
        h(
          "div",
          null,
          h("label", { id: "lbl-hit" }, h("input", { type: "checkbox" }), "只看无需分析"),
          h("span", { id: "plain-hit" }, "普通文字"),
          h(DshWindow),
        ),
      ),
    );
    const fab = mounted.container.querySelector("button.dsh-fab");
    assert.ok(fab, "应渲染 dsh 悬浮按钮");
    fabRefEl = fab;
    Object.defineProperty(fab, "offsetWidth", { value: 45, configurable: true });
    Object.defineProperty(fab, "offsetHeight", { value: 45, configurable: true });
    const lbl = mounted.container.querySelector("#lbl-hit");
    const plain = mounted.container.querySelector("#plain-hit");
    lbl.getBoundingClientRect = () => ({ left: 320, right: 380, top: 775, bottom: 820, width: 60, height: 45 });
    plain.getBoundingClientRect = () => ({ left: 320, right: 380, top: 775, bottom: 820, width: 60, height: 45 });

    // 正向：包裹 checkbox 的 label 触发上移避让
    blockerEl = lbl;
    flushRaf();
    assert.equal(fab.dataset.dodged, "true", "包裹复选框的 label 应触发 FAB 上移避让");
    assert.match(fab.style.translate, /^0px -\d+px$/);

    // 负向：普通非交互 span 不触发避让（避让按 DOM 扫描，先把 label 移出 FAB 区域，只留 span 重叠）
    lbl.getBoundingClientRect = () => ({ left: 0, right: 60, top: 0, bottom: 45, width: 60, height: 45 });
    blockerEl = plain;
    dom.window.dispatchEvent(new dom.window.Event("resize"));
    flushRaf();
    assert.equal(fab.dataset.dodged, undefined, "普通 span 不应触发 FAB 避让");
    assert.equal(fab.style.translate, "");
  } finally {
    mounted?.unmount();
    dom.dispose();
  }
});

test("C12-P2-8: 熔断横幅宽屏同行且展开/收起按钮使用 link 变体并左对齐", () => {
  const bannerHtml = renderWithClient(
    h(AutoOptimizeCircuitBanner, {
      circuit: {
        open: true,
        consecutive_failures: 3,
        opened_at: "2026-12-29T05:00:00Z",
        reason: "连续 3 次探索池实测出现连接超时，平均延迟飙升且丢包率过高，系统已按护栏自动拦截后续晋升并打开熔断器等待人工复核与复位操作。",
      },
      resetBusy: false,
      onReset: () => {},
    }),
  );
  assert.match(bannerHtml, /\bsm:flex-nowrap\b/);

  const overviewClient = makeClient((c) => {
    c.setQueryData(
      AUTO_OPTIMIZE_QUERY_KEYS.overview,
      sampleAutoOverview({ open: true, consecutive_failures: 3, reason: "连续失败触发熔断" }),
    );
  });
  const overviewMounted = mountDom(wrap(overviewClient, h(AutoOptimizeOverview)));
  try {
    const noticeRow = [...overviewMounted.container.querySelectorAll('[data-slot="notice"] div')].find((el) =>
      el.textContent?.includes("熔断中"),
    );
    assert.ok(noticeRow?.classList.contains("sm:flex-nowrap"), "概览熔断条宽屏应使用 sm:flex-nowrap");
  } finally {
    overviewMounted.unmount();
  }

  const reasonHtml = renderWithClient(
    h(ExpandableReasonText, {
      text: "由于最近 30 分钟内连续 3 次探索池实测出现连接超时，系统已按护栏自动拦截后续晋升并打开熔断器等待人工复核与复位操作。",
    }),
  );
  assert.match(reasonHtml, /data-variant="link"/, "展开/收起按钮应使用 variant=\"link\"");
  assert.match(reasonHtml, /\bweir-key-link\b/, "展开/收起按钮应具备 link 变体样式");
  assert.match(reasonHtml, /\bpx-0\b/, "展开/收起按钮应左对齐正文");
  assert.equal(
    (reasonHtml.match(/text-\[var\(--weir-accent-text\)\]/g) ?? []).length,
    1,
    "link 变体自带一次 text-[var(--weir-accent-text)]，调用方不应重复叠加",
  );
});

test("C12-P2-9: AutoOptimizeStepList 不重复渲染括号内的「未实测」或「已实测」", () => {
  const html = renderWithClient(
    h(AutoOptimizeStepList, {
      steps: [
        { action: "edge.pool.adopt_candidate", title: "采纳候选", verified: "unmeasured" },
        { action: "edge.pool.adopt_candidate", title: "晋升候选", verified: "measured" },
      ],
    }),
  );
  assert.doesNotMatch(html, /（未实测）/);
  assert.doesNotMatch(html, /（已实测）/);
  assert.match(html, /未实测/);
  assert.match(html, /已实测/);
});

test("C12-P2-10: DraftCard trace 展示不重复前缀、显示可辨识前 8 位并带复制按钮", () => {
  const html = renderWithClient(h(OpsOverview), (client) => {
    client.setQueryData(["ai-drafts"], { drafts: [sampleDraft("d1", "trace-abcdef1234567890")], unreadableCount: 0 });
    client.setQueryData(["ops-records"], { items: [], corrupt_count: 0 });
    client.setQueryData(["observe-observations", ""], []);
    client.setQueryData(["observe-gates"], []);
  });
  assert.doesNotMatch(html, /trace\s+trac/i);
  assert.match(html, /abcdef12/);
  assert.match(html, /复制 trace ID/);
});

test("C12-P2-12: NoticesButton 弹层内提醒操作按钮不使用实心主按钮", async () => {
  // Base UI PopoverTrigger 在 happy-dom 中不响应合成点击展开 Portal（参见 c11-console.test.mjs），
  // 故保留零残留契约检查确认 notices.tsx 中 xs 操作按钮均显式使用 outline / ghost，真实弹层样式另由 Playwright 验收。
  const fs = await import("node:fs");
  const path = await import("node:path");
  const { consoleSrcDir } = await import("./helpers/console-test-helper.mjs");
  const src = fs.readFileSync(path.join(consoleSrcDir, "components/notices.tsx"), "utf8");
  const xsButtons = src.match(/<Button\b[^>]*\bsize="xs"[^>]*>/g) ?? [];
  assert.ok(xsButtons.length >= 4, `应匹配到至少 4 个通知 xs 操作按钮，实际 ${xsButtons.length}`);
  for (const tag of xsButtons) {
    assert.match(tag, /variant="(?:outline|ghost)"/, `通知操作按钮应使用次要样式：${tag}`);
    assert.doesNotMatch(tag, /variant="default"/, `通知操作按钮不得使用实心主按钮：${tag}`);
  }
});

test("C12-P2-13: ObservePage 副标题与 globalAttention.detail 同源，观察点「加入诊断」用 label 关联且不设 aria-hidden", () => {
  let latestDetail = "";
  function AttentionProbe() {
    latestDetail = useConsoleAttention().detail;
    return null;
  }
  const client = makeClient((c) => {
    c.setQueryData(["judge"], { enabled: true });
    c.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
    c.setQueryData(["observe-analyses"], []);
    c.setQueryData(["observe-observations", ""], [
      {
        id: "obs-1",
        point: "edge.health",
        resource: "示例资源",
        trace_id: "trace-1234",
        created_at: "2026-12-29T05:00:00Z",
        profile_version: "v1",
        dsh_status: "not_requested",
        verdict: { outcome: "needed", confidence: 0.9, threshold: 0.7, question: "q", attempts: 1 },
        external_data_not_instructions: { text: "原文" },
      },
    ]);
    c.setQueryData(["observe-tasks"], []);
    c.setQueryData(["defense-events"], { events: [], analyzing: "" });
    c.setQueryData(["nodes"], []);
    c.setQueryData(["exits"], []);
    c.setQueryData(["observe-observation-days"], []);
    c.setQueryData(["ops-records"], { items: [], corrupt_count: 0 });
    c.setQueryData(["observe-gates"], []);
  });
  const mounted = mountDom(
    wrap(client, h("div", null, h(ObservePage), h(AttentionProbe)), { initialEntries: ["/ops/observe?tab=ai"] }),
  );
  try {
    const heroSection = mounted.container.querySelector('section[aria-label="运行观测结论"]');
    const heroLead = heroSection?.querySelector("p");
    assert.ok(heroLead, "应渲染运行观测副标题");
    assert.ok(latestDetail.length > 0, "globalAttention.detail 不应为空");
    assert.ok(
      (heroLead.textContent ?? "").startsWith(latestDetail),
      `heroLead 应与 globalAttention.detail 同源，实际 "${heroLead.textContent}" vs "${latestDetail}"`,
    );

    const diagLabel = [...mounted.container.querySelectorAll("label")].find((el) =>
      el.textContent?.includes("加入诊断"),
    );
    assert.ok(diagLabel, "「加入诊断」应包裹在 <label> 中以关联复选框");
    assert.ok(diagLabel.querySelector('[role="checkbox"], input[type="checkbox"]'), "该 label 内应包含 Checkbox");
    const hiddenSpan = [...diagLabel.querySelectorAll("[aria-hidden]")].find((el) =>
      el.textContent?.includes("加入诊断"),
    );
    assert.equal(hiddenSpan, undefined, "「加入诊断」不应再设 aria-hidden");
  } finally {
    mounted.unmount();
  }
});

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
  setQueryError,
  textOf,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const React = (await import("react")).default;
const { renderToStaticMarkup } = await import("react-dom/server");
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { TooltipProvider, ConfirmProvider, ToastProvider } = await import("@weir/ui");
const { ApiError } = await import("../src/api.ts");
const { STEP_UNMEASURED_TOOLTIP } = await import("../src/lib/auto-optimize.ts");

const { mountDom } = await import("../../../packages/ui/test/dom-mount.mjs");
const draftConfirmMod = await import("../src/components/draft-confirm.tsx");
const { DraftsPending } = draftConfirmMod;
const { OpsOverview } = await import("../src/features/observability/ops-overview.tsx");
const { AutoOptimizeOverview } = await import("../src/components/auto-optimize-overview.tsx");
const { AutoOptimizeRuns } = await import("../src/components/auto-optimize-runs.tsx");
const { AutoOptimizeCircuitBanner } = await import("../src/components/auto-optimize-circuit-banner.tsx");
const saveStatusMod = await import("../src/components/save-status.tsx");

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

function sampleDraft(id = "draft-1") {
  return {
    id,
    kind: "actions",
    origin: "ops_analysis",
    explain: "重启异常内核以恢复连接",
    created_at: new Date().toISOString(),
    steps: [{ action: "kernel.restart", title: "重启内核", risk: "normal", fields: [] }],
  };
}

const LONG_REASON =
  "连续三次自动变更后节点探测延迟显著劣化且握手成功率低于阈值，系统已自动触发熔断保护并保留现场以便管理员人工复核根因";

// ---------- 1. 草稿列表不可读条数与共享 query hook ----------
test("C9-1a: 共享 fetchDrafts / parseDraftsResponse 返回 {drafts, unreadableCount} 且缺 drafts 抛 invalid_response", async () => {
  const draftsLib = await import("../src/lib/drafts.ts").catch(() => null);
  assert.ok(draftsLib, "缺少共享模块 apps/console/src/lib/drafts.ts");
  assert.equal(typeof draftsLib.fetchDrafts, "function", "缺少 fetchDrafts");
  assert.equal(typeof draftsLib.useDrafts, "function", "缺少 useDrafts");

  const originalFetch = globalThis.fetch;
  const mockJson = (payload) => {
    globalThis.fetch = async () =>
      new Response(JSON.stringify(payload), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
  };
  try {
    const d = sampleDraft("d-ok");
    mockJson({ drafts: [d] });
    assert.deepEqual(await draftsLib.fetchDrafts(), { drafts: [d], unreadableCount: 0 });

    mockJson({ drafts: [d], unreadable_count: 3 });
    assert.deepEqual(await draftsLib.fetchDrafts(), { drafts: [d], unreadableCount: 3 });

    mockJson({ drafts: [], unreadable_count: 2 });
    assert.deepEqual(await draftsLib.fetchDrafts(), { drafts: [], unreadableCount: 2 });

    for (const payload of [null, {}, { drafts: null }, { drafts: {} }, { drafts: "bad" }, { drafts: [], unreadable_count: -1 }, { drafts: [], unreadable_count: "2" }, { drafts: [], unreadable_count: 1.5 }]) {
      mockJson(payload);
      await assert.rejects(
        () => draftsLib.fetchDrafts(),
        (err) => {
          assert.ok(err instanceof ApiError, `payload=${JSON.stringify(payload)} 期望抛出 ApiError`);
          assert.equal(err.code, "invalid_response");
          return true;
        },
      );
    }
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("C9-1b: DraftsPending 与 OpsOverview 在 unreadableCount > 0 时渲染 warn 提示「另有 N 份草稿读取失败」", () => {
  const pendingHtml = renderWithClient(
    React.createElement(DraftsPending, { onOpen: () => {} }),
    (client) => {
      client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 2 });
    },
  );
  assert.match(pendingHtml, /data-tone="warn"/);
  assert.match(pendingHtml, /另有 2 份草稿读取失败/);

  const opsHtml = renderWithClient(
    React.createElement(OpsOverview),
    (client) => {
      client.setQueryData(["ai-drafts"], { drafts: [sampleDraft()], unreadableCount: 3 });
      client.setQueryData(["ops-records"], { items: [], corrupt_count: 0 });
      client.setQueryData(["observe-observations", ""], []);
      client.setQueryData(["observe-gates"], []);
    },
  );
  assert.match(opsHtml, /data-tone="warn"/);
  assert.match(opsHtml, /另有 3 份草稿读取失败/);
});

test("C9-1c: command-palette.tsx 复用共享 useDrafts，不再自写 /admin/ai/drafts queryFn", () => {
  const cpText = fs.readFileSync(path.join(consoleSrcDir, "shell/command-palette.tsx"), "utf8");
  assert.doesNotMatch(cpText, /\/admin\/ai\/drafts/, "command-palette.tsx 不应直接请求 /admin/ai/drafts");
  assert.match(cpText, /\buseDrafts\s*\(/, "command-palette.tsx 应复用共享 useDrafts");
});

// ---------- 2. 运维页 #drafts-section 始终 2 个直接子元素 ----------
test("C9-2: OpsOverview 的 #drafts-section 在有损坏/不可读提示与失败态时始终只有 2 个直接子元素", () => {
  for (const [label, setup] of [
    [
      "corrupt_count=2 且 unreadableCount=1",
      (client) => {
        client.setQueryData(["ai-drafts"], { drafts: [sampleDraft()], unreadableCount: 1 });
        client.setQueryData(["ops-records"], { items: [], corrupt_count: 2 });
        client.setQueryData(["observe-observations", ""], []);
        client.setQueryData(["observe-gates"], []);
      },
    ],
    [
      "records.error",
      (client) => {
        client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
        setQueryError(client, ["ops-records"], new Error("records boom"));
        client.setQueryData(["observe-observations", ""], []);
        client.setQueryData(["observe-gates"], []);
      },
    ],
    [
      "normal empty",
      (client) => {
        client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
        client.setQueryData(["ops-records"], { items: [], corrupt_count: 0 });
        client.setQueryData(["observe-observations", ""], []);
        client.setQueryData(["observe-gates"], []);
      },
    ],
  ]) {
    const html = renderWithClient(React.createElement(OpsOverview), setup);
    const tree = parseHtmlNodes(html);
    const sections = findNodes(tree, (n) => n.attrs.id === "drafts-section");
    assert.equal(sections.length, 1, `${label}: 应渲染唯一 #drafts-section`);
    const elementChildren = sections[0].children.filter((c) => c.tag !== "#text");
    assert.equal(
      elementChildren.length,
      2,
      `${label}: #drafts-section 应始终有 2 个直接子元素以对齐 subgrid，实际 ${elementChildren.length} 个（${elementChildren.map((c) => c.tag).join(", ")}）`,
    );
  }
});

// ---------- 3. 运维记录读取失败时计数显示「未知」，显示失败态与重试，不渲染损坏 0 ----------
test("C9-3: OpsOverview 在 records.error 时计数显「未知」、显示 State error 与重试、不渲染损坏 0", () => {
  const html = renderWithClient(React.createElement(OpsOverview), (client) => {
    client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
    setQueryError(client, ["ops-records"], new Error("记录接口不可用"));
    client.setQueryData(["observe-observations", ""], []);
    client.setQueryData(["observe-gates"], []);
  });
  assert.match(html, /已拦下\s*未知/);
  assert.match(html, /已生效\s*未知/);
  assert.doesNotMatch(html, /已拦下\s*0/);
  assert.doesNotMatch(html, /已生效\s*0/);
  assert.match(html, /data-kind="error"/);
  assert.match(html, /重新加载/);
  assert.match(html, /记录接口不可用/);
  assert.doesNotMatch(html, /没有被拦下的草稿/);
  assert.doesNotMatch(html, /最近没有生效的草稿/);
  assert.doesNotMatch(html, /损坏数量未知/);
  assert.doesNotMatch(html, /0\s*条记录损坏/);
});

// ---------- 4. 自优化卡片恢复 Card / Card variant="inset" + CardContent ----------
test("C9-4: AutoOptimizeRuns 与 AutoOptimizeOverview 的 InsetRows 均由 Card + CardContent 包裹", () => {
  const sampleRun = {
    id: "run-1",
    mode: "auto",
    status: "applied",
    target: "gate:1",
    reason: "正常优化",
    trace_id: "trace-1234567890abcdef",
    created_at: "2026-12-29T01:00:00Z",
    steps: [{ action: "edge.pool.adopt_candidate", title: "采纳优选", verified: "unmeasured" }],
  };
  const sampleOverview = {
    mode: "auto",
    min_independent_gates: 2,
    settings_error: "",
    pools: [{ key: "p1", name: "香港自动池", eligible_gates: 2, candidate_gates: 3, eligible_lines: 4, min_independent_gates: 2, single_point: false, low_redundancy: false }],
    pools_error: "",
    circuit: { open: false, consecutive_failures: 0, opened_at: null, reason: "", last_run_id: "" },
    circuit_error: "",
    runs: { shadow: [sampleRun], executed: [sampleRun] },
    runs_error: "",
    counts_24h: { shadow: 1, applied: 1, rolled_back: 0, rollback_failed: 0, blocked: 0, revoking: 0, revoked: 0, revoke_failed: 0, unknown: 0 },
    pending_drafts: 0,
    pending_drafts_error: "",
  };

  const runsHtml = renderWithClient(React.createElement(AutoOptimizeRuns), (client) => {
    client.setQueryData(["auto-optimize-overview"], sampleOverview);
    client.setQueryData(["auto-optimize-runs"], [sampleRun]);
  });
  const runsTree = parseHtmlNodes(runsHtml);
  const runsCards = findNodes(
    runsTree,
    (n) => n.attrs["data-slot"] === "card" && findNodes(n, (c) => c.attrs["data-slot"] === "inset-rows").length > 0,
  );
  assert.equal(runsCards.length, 1, "AutoOptimizeRuns 列表应由 Card 包裹");
  assert.ok(
    findNodes(runsCards[0], (c) => c.attrs["data-slot"] === "card-content").length >= 1,
    "AutoOptimizeRuns 的 Card 内必须有 CardContent 提供内边距",
  );

  const overviewHtml = renderWithClient(React.createElement(AutoOptimizeOverview), (client) => {
    client.setQueryData(["auto-optimize-overview"], sampleOverview);
  });
  const ovTree = parseHtmlNodes(overviewHtml);
  const insetCards = findNodes(
    ovTree,
    (n) =>
      n.attrs["data-slot"] === "card" &&
      n.attrs["data-variant"] === "inset" &&
      findNodes(n, (c) => c.attrs["data-slot"] === "inset-rows").length > 0,
  );
  assert.equal(insetCards.length, 3, "AutoOptimizeOverview 的线路健康/影子记录/已执行应使用 3 个 Card variant=inset");
  for (const card of insetCards) {
    assert.ok(
      findNodes(card, (c) => c.attrs["data-slot"] === "card-content").length >= 1,
      "Card variant=inset 内必须有 CardContent",
    );
  }
});

// ---------- 5. aria-label 不得覆盖可见文本 ----------
test("C9-5: WithErrorTooltip 与未实测 Badge 不得用 aria-label 盖住可见文本，补充说明走 aria-describedby", () => {
  const overviewHtml = renderWithClient(React.createElement(AutoOptimizeOverview), (client) => {
    client.setQueryData(["auto-optimize-overview"], {
      mode: null,
      min_independent_gates: null,
      settings_error: "模式读取失败",
      pools: [],
      pools_error: "",
      circuit: null,
      circuit_error: "熔断读取失败",
      runs: {
        shadow: [],
        executed: [
          {
            id: "run-u",
            mode: "auto",
            status: "applied",
            target: "gate:1",
            reason: "",
            trace_id: "",
            created_at: "2026-12-29T01:00:00Z",
            steps: [{ action: "edge.pool.adopt_candidate", title: "采纳优选", verified: "unmeasured" }],
          },
        ],
      },
      runs_error: "记录读取失败",
      counts_24h: null,
      pending_drafts: null,
      pending_drafts_error: "草稿读取失败",
    });
  });
  const tree = parseHtmlNodes(overviewHtml);
  const byId = new Map();
  for (const n of findNodes(tree, (x) => typeof x.attrs.id === "string" && x.attrs.id.length > 0)) {
    byId.set(n.attrs.id, n);
  }

  for (const [visibleNeedle, descNeedle] of [
    ["未知", "模式读取失败"],
    ["近 24 小时", "记录读取失败"],
    ["待确认草稿：未知", "草稿读取失败"],
    ["熔断未知", "熔断读取失败"],
    ["未实测", STEP_UNMEASURED_TOOLTIP],
  ]) {
    const labeledTriggers = findNodes(
      tree,
      (n) =>
        typeof n.attrs["aria-label"] === "string" &&
        n.attrs["aria-label"].includes(descNeedle) &&
        !n.attrs["aria-label"].includes(visibleNeedle),
    );
    assert.deepEqual(
      labeledTriggers,
      [],
      `元素 aria-label 盖住了可见文本「${visibleNeedle}」（错误/说明：${descNeedle}）`,
    );

    const described = findNodes(tree, (n) => {
      const ids = (n.attrs["aria-describedby"] || "").split(/\s+/).filter(Boolean);
      const descText = ids.map((id) => (byId.has(id) ? textOf(byId.get(id)) : "")).join(" ");
      return descText.includes(descNeedle) && textOf(n, true).includes(visibleNeedle) && !textOf(n).includes(descNeedle);
    });
    assert.ok(
      described.length >= 1,
      `未找到同时保留可见文本「${visibleNeedle}」并通过 aria-describedby 关联「${descNeedle}」的元素`,
    );
  }
});

// ---------- 6. 截断文本触屏/键盘可达 ----------
test("C9-6: 熔断条、自优化总览与记录行的长文本提供可聚焦展开按钮，不依赖 title", () => {
  const bannerHtml = renderWithClient(
    React.createElement(AutoOptimizeCircuitBanner, {
      circuit: { open: true, consecutive_failures: 3, opened_at: "2026-12-29T01:00:00Z", reason: LONG_REASON, last_run_id: "r1" },
      resetBusy: false,
      onReset: () => {},
    }),
  );
  const overviewHtml = renderWithClient(React.createElement(AutoOptimizeOverview), (client) => {
    client.setQueryData(["auto-optimize-overview"], {
      mode: "auto",
      min_independent_gates: 2,
      settings_error: "",
      pools: [],
      pools_error: "",
      circuit: { open: true, consecutive_failures: 3, opened_at: "2026-12-29T01:00:00Z", reason: LONG_REASON, last_run_id: "r1" },
      circuit_error: "",
      runs: { shadow: [], executed: [] },
      runs_error: "",
      counts_24h: { shadow: 0, applied: 0, rolled_back: 0, rollback_failed: 0, blocked: 0, revoking: 0, revoked: 0, revoke_failed: 0, unknown: 0 },
      pending_drafts: 0,
      pending_drafts_error: "",
    });
  });
  const runsHtml = renderWithClient(React.createElement(AutoOptimizeRuns), (client) => {
    client.setQueryData(["auto-optimize-overview"], {
      mode: "auto",
      min_independent_gates: 2,
      settings_error: "",
      pools: [],
      pools_error: "",
      circuit: { open: false, consecutive_failures: 0, opened_at: null, reason: "", last_run_id: "" },
      circuit_error: "",
      runs: { shadow: [], executed: [] },
      runs_error: "",
      counts_24h: { shadow: 0, applied: 0, rolled_back: 0, rollback_failed: 0, blocked: 0, revoking: 0, revoked: 0, revoke_failed: 0, unknown: 0 },
      pending_drafts: 0,
      pending_drafts_error: "",
    });
    client.setQueryData(["auto-optimize-runs"], [
      {
        id: "run-long",
        mode: "auto",
        status: "rolled_back",
        target: "gate:1",
        reason: LONG_REASON,
        trace_id: "",
        created_at: "2026-12-29T01:00:00Z",
        steps: [],
      },
    ]);
  });

  for (const [label, html] of [
    ["AutoOptimizeCircuitBanner", bannerHtml],
    ["AutoOptimizeOverview", overviewHtml],
    ["AutoOptimizeRuns", runsHtml],
  ]) {
    const tree = parseHtmlNodes(html);
    const titleOnReason = findNodes(tree, (n) => typeof n.attrs.title === "string" && n.attrs.title.includes(LONG_REASON));
    assert.deepEqual(titleOnReason, [], `${label} 不应依赖 title 展示长原因`);
    const expandBtns = findNodes(tree, (n) => n.tag === "button" && n.attrs["aria-expanded"] === "false" && textOf(n).includes("展开"));
    assert.ok(expandBtns.length >= 1, `${label} 应渲染可聚焦的「展开」按钮（aria-expanded="false"）`);
  }
});

// ---------- 7. save-status 同页双表单注册 token 隔离 ----------
test("C9-7: useSettingsSaveFooter 在 active=false 时不清掉兄弟表单注册，cleanup 凭 token 只清自己", () => {
  function FooterForm({ formId, dirty, busy, active }) {
    saveStatusMod.useSettingsSaveFooter(formId, { dirty, busy, active });
    return null;
  }

  function TestHarness({ showA, activeA, dirtyA, showB, activeB, dirtyB }) {
    const footerSlot = saveStatusMod.useSaveFooterSlot();
    return React.createElement(
      saveStatusMod.DialogFooterActionsProvider,
      { value: footerSlot.controller },
      showA
        ? React.createElement(FooterForm, { formId: "form-a", dirty: dirtyA, busy: false, active: activeA })
        : null,
      showB
        ? React.createElement(FooterForm, { formId: "form-b", dirty: dirtyB, busy: false, active: activeB })
        : null,
      React.createElement("div", { "data-testid": "footer-slot" }, footerSlot.actions),
    );
  }

  const dom = mountDom(React.createElement(TestHarness, { showA: true, activeA: true, dirtyA: true, showB: false, activeB: false, dirtyB: false }));
  const currentFormId = () => {
    const btn = dom.container.querySelector('[data-testid="footer-slot"] button[type="submit"]');
    return btn ? btn.getAttribute("form") : null;
  };
  try {
    assert.equal(currentFormId(), "form-a", "Form A 激活后应注册 form-a");
    dom.rerender(React.createElement(TestHarness, { showA: true, activeA: true, dirtyA: true, showB: true, activeB: false, dirtyB: false }));
    assert.equal(currentFormId(), "form-a", "Form B active=false 不得清掉 Form A 的底栏");
    dom.rerender(React.createElement(TestHarness, { showA: true, activeA: true, dirtyA: true, showB: true, activeB: true, dirtyB: true }));
    assert.equal(currentFormId(), "form-b", "Form B active=true 后应切换为 form-b");
    // B 卸载时仍活跃的 A 应回退成为底栏主人
    dom.rerender(React.createElement(TestHarness, { showA: true, activeA: true, dirtyA: true, showB: false, activeB: true, dirtyB: true }));
    assert.equal(currentFormId(), "form-a", "Form B 卸载后应回退到仍活跃的 Form A");
    // 重新挂载并激活 B，先卸载 A（不得清掉 B），再卸载 B（清空）
    dom.rerender(React.createElement(TestHarness, { showA: true, activeA: true, dirtyA: true, showB: true, activeB: true, dirtyB: true }));
    assert.equal(currentFormId(), "form-b", "Form B 重新激活后应切换为 form-b");
    dom.rerender(React.createElement(TestHarness, { showA: false, activeA: true, dirtyA: true, showB: true, activeB: true, dirtyB: true }));
    assert.equal(currentFormId(), "form-b", "Form A 卸载时不得清掉 Form B 的底栏");
    dom.rerender(React.createElement(TestHarness, { showA: false, activeA: true, dirtyA: true, showB: false, activeB: true, dirtyB: true }));
    assert.equal(currentFormId(), null, "Form B 卸载后底栏应清空");
  } finally {
    dom.unmount();
  }
});

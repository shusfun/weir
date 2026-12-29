import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import {
  consoleSrcDir,
  createConsoleRenderer,
  registerConsoleTsLoader,
  setQueryError,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const React = (await import("react")).default;
const { renderToStaticMarkup } = await import("react-dom/server");
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { TooltipProvider, ConfirmProvider, ToastProvider } = await import("@weir/ui");
const { ApiError } = await import("../src/api.ts");
const { OpsOverview } = await import("../src/features/observability/ops-overview.tsx");
const { AutoOptimizeOverview } = await import("../src/components/auto-optimize-overview.tsx");
const { AutoOptimizeStepList, ExpandableReasonText, RecentRunColumn } = await import(
  "../src/components/auto-optimize-overview-parts.tsx"
);
const { AutoOptimizeCircuitBanner } = await import("../src/components/auto-optimize-circuit-banner.tsx");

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

test("C12-P1-1: gates.tsx 不再渲染顶部 DraftsUnreadableNotice 横幅，只在 MetricStrip 中呈现", () => {
  const src = fs.readFileSync(path.join(consoleSrcDir, "pages/gates.tsx"), "utf8");
  assert.doesNotMatch(src, /<DraftsUnreadableNotice\b/, "VPS 页不应在 MetricStrip 上方重复渲染 DraftsUnreadableNotice");
  assert.match(src, /caption:\s*unreadableDraftsCaption/, "待确认草稿指标应通过 caption 展示不可读提示");
});

test("C12-P1-2: RecentRunColumn 与父级双列顶部对齐，避免左列空洞", () => {
  const colHtml = renderWithClient(
    React.createElement(RecentRunColumn, {
      title: "影子记录",
      runs: [
        {
          id: "r1",
          mode: "shadow",
          status: "shadow_recorded",
          target: "日常优选池",
          created_at: "2026-12-29T05:00:00Z",
          steps: [],
        },
      ],
    }),
  );
  assert.match(colHtml, /\bcontent-start\b/, "RecentRunColumn 应使用 content-start 防止标题与卡片之间拉伸出空洞");

  const overviewSrc = fs.readFileSync(path.join(consoleSrcDir, "components/auto-optimize-overview.tsx"), "utf8");
  assert.match(overviewSrc, /md:grid-cols-2[^>]*items-start|items-start[^>]*md:grid-cols-2/, "最近记录双列网格应使用 items-start");
});

test("C12-P1-4: OpsOverview 在 /admin/ops/records 返回 403 时渲染 forbidden 无权限态且进度环不显示读取失败", () => {
  const html = renderWithClient(React.createElement(OpsOverview), (client) => {
    client.setQueryData(["ai-drafts"], { drafts: [], unreadableCount: 0 });
    client.setQueryData(["observe-observations", ""], []);
    client.setQueryData(["observe-gates"], []);
    setQueryError(client, ["ops-records"], new ApiError("你没有执行此操作的权限。", "forbidden", 403));
  });
  assert.match(html, /data-kind="forbidden"/, "403 时应渲染 PageState kind=\"forbidden\"");
  assert.doesNotMatch(html, /重新加载/, "403 无权限态不应展示无意义的「重新加载」按钮");
  assert.match(html, /无权限/, "DotRing 进度环在 403 时应显示「无权限」");
  assert.doesNotMatch(html, /读取失败/, "DotRing 进度环在 403 时不应显示「读取失败」");
});

test("C12-P1-7: dsh.tsx 未就绪时 fabLabel 与 fabTitle 同样包含不可读草稿提示", () => {
  const src = fs.readFileSync(path.join(consoleSrcDir, "components/dsh.tsx"), "utf8");
  const fabLabelLine = src.match(/const fabLabel\s*=\s*[\s\S]*?;/)?.[0] ?? "";
  assert.ok(fabLabelLine.length > 0, "应找到 fabLabel 定义");
  assert.doesNotMatch(fabLabelLine, /ready\s*&&\s*unreadableHint/, "fabLabel 不应仅在 ready 时才附加 unreadableHint");
  assert.match(fabLabelLine, /unreadableHint/, "fabLabel 应包含 unreadableHint");

  const fabTitleLine = src.match(/const fabTitle\s*=\s*[\s\S]*?;/)?.[0] ?? "";
  assert.ok(fabTitleLine.length > 0, "应找到 fabTitle 定义");
  const unreadyBranch = fabTitleLine.split(":").slice(1).join(":");
  assert.match(unreadyBranch, /unreadableHint/, "fabTitle 的未就绪分支应包含 unreadableHint");
});

test("C12-P1-6: useFabDodge 识别包裹复选框的 label，避免 390 下遮挡「只看无需分析」", () => {
  const src = fs.readFileSync(path.join(consoleSrcDir, "components/dsh.tsx"), "utf8");
  const selBlock = src.match(/const INTERACTIVE_SELECTOR\s*=\s*[\s\S]*?;/)?.[0] ?? "";
  assert.ok(selBlock.length > 0, "应找到 INTERACTIVE_SELECTOR 定义");
  assert.match(selBlock, /label:has\(/, "INTERACTIVE_SELECTOR 应包含包裹交互控件的 label");
});

test("C12-P2-8: 熔断横幅宽屏保持同行且展开/收起按钮左对齐无多余内边距", () => {
  const bannerHtml = renderWithClient(
    React.createElement(AutoOptimizeCircuitBanner, {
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
  assert.match(bannerHtml, /\bsm:flex-nowrap\b/, "熔断横幅宽屏应使用 sm:flex-nowrap 避免右侧操作掉行");

  const overviewSrc = fs.readFileSync(path.join(consoleSrcDir, "components/auto-optimize-overview.tsx"), "utf8");
  assert.match(overviewSrc, /circuitOpen[\s\S]{0,400}\bsm:flex-nowrap\b/, "概览熔断条宽屏应使用 sm:flex-nowrap");

  const reasonHtml = renderWithClient(
    React.createElement(ExpandableReasonText, {
      text: "由于最近 30 分钟内连续 3 次探索池实测出现连接超时，系统已按护栏自动拦截后续晋升并打开熔断器等待人工复核与复位操作。",
    }),
  );
  assert.match(reasonHtml, /\bpx-0\b/, "展开/收起按钮应去掉额外左内边距以左对齐正文");
});

test("C12-P2-9: AutoOptimizeStepList 不重复渲染括号内的「未实测」或「已实测」", () => {
  const html = renderWithClient(
    React.createElement(AutoOptimizeStepList, {
      steps: [
        { action: "edge.pool.adopt_candidate", title: "采纳候选", verified: "unmeasured" },
        { action: "edge.pool.adopt_candidate", title: "晋升候选", verified: "measured" },
      ],
    }),
  );
  assert.doesNotMatch(html, /（未实测）/, "步骤文案不应与徽章重复显示（未实测）");
  assert.doesNotMatch(html, /（已实测）/, "步骤文案不应与徽章重复显示（已实测）");
  assert.match(html, /未实测/, "仍应保留「未实测」徽章");
  assert.match(html, /已实测/, "仍应保留「已实测」徽章");
});

test("C12-P2-10: DraftCard trace 展示不重复前缀、显示可辨识前 8 位并带复制按钮", () => {
  const html = renderWithClient(React.createElement(OpsOverview), (client) => {
    client.setQueryData(["ai-drafts"], { drafts: [sampleDraft("d1", "trace-abcdef1234567890")], unreadableCount: 0 });
    client.setQueryData(["ops-records"], { items: [], corrupt_count: 0 });
    client.setQueryData(["observe-observations", ""], []);
    client.setQueryData(["observe-gates"], []);
  });
  assert.doesNotMatch(html, /trace\s+trac/i, "不应出现重复前缀 trace trac...");
  assert.match(html, /abcdef12/, "应显示去掉冗余前缀后的前 8 位可辨识 ID");
  assert.match(html, /复制 trace ID/, "应提供复制全文的 CopyButton");
});

test("C12-P2-12: 通知弹层内各条提醒操作按钮不使用实心主按钮（避免同区域多主按钮）", () => {
  const src = fs.readFileSync(path.join(consoleSrcDir, "components/notices.tsx"), "utf8");
  const actionBlocks = src.match(/<Button size="xs"(?:(?!<\/Button>).)*<\/Button>/gs) ?? [];
  assert.ok(actionBlocks.length >= 4, "应匹配到通知弹层中的操作按钮");
  for (const block of actionBlocks) {
    assert.match(block, /variant="(?:outline|ghost)"/, `通知弹层操作按钮应使用次要样式：${block}`);
  }
});

test("C12-P2-13: observe.tsx 副标题口径与标题共用 globalAttention.detail，观察点行复选框带可见标签", () => {
  const src = fs.readFileSync(path.join(consoleSrcDir, "pages/observe.tsx"), "utf8");
  assert.match(src, /const heroLead\s*=[\s\S]{0,200}globalAttention\.detail/, "heroLead 应直接使用 globalAttention.detail 与标题同源");
  assert.match(src, /加入诊断/, "观察点列表复选框应给出可见标签或说明");
});

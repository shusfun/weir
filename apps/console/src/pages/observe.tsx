// 运行观测：按「有什么问题」组织。每个分区先列失败、待处理的条目，正常条目在后；
// 原始结果码映射成中文，trace、版本号、模型等内部字段和外部数据原文收进每条的「详情」。
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, Navigate, useSearchParams } from "react-router-dom";
import { Badge, Button, Card, CardContent, Checkbox, CodeBlock, Collapsible, CopyButton, InsetRow, InsetRows, MetricStrip, ResizableSplit, StatusLamp, Tabs, TabsList, TabsPanel, TabsTab, TextLink, Timeline, TimelineItem, TraceSheet, useToast } from "@weir/ui";
import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { formatTokens, resolveAICostDisplay, resolveTodayUsageSummary, UsageSummaryPanel, useAIUsage, type AIUsageResponse } from "../components/ai-optimization";
import { formatMinorMoney } from "../components/expiry-fields";
import { OpsOverview, observationPointLabels } from "../features/observability/ops-overview";
import { AutoOptimizeRuns } from "../components/auto-optimize-runs";
import { HealthOverview, computeHealthOverviewState, useHealthOverviewReadings } from "../features/observability/health-overview";
import { sourceLabel } from "../components/subscription-sources";
import { useSources } from "../lib/subscription-sources";
import { api, translateErrorCode } from "../api";
import { useLiveRefetch, useQuery, queryClient } from "../lib/query";
import { State } from "../components/feedback";
import { bytes, date } from "../lib/models";
import { useConsoleAttention, usePublishAttentionSlice } from "../lib/console-attention";
import { useConsoleContext } from "../lib/console-context";
import { DiagnosticExport, selectionKey, type DiagnosticSelection } from "../components/diagnostic-export";
import { ProtectionActions } from "../features/observability/security/protection-actions";
import { BlocksCard, EventsCard } from "../components/defense";
import { useDsh } from "../components/dsh";
import { SystemHealth } from "../features/observability/system/system-health";
import { WorkerStatistics, type WorkerStatisticsData } from "../features/observability/system/worker-statistics";
import { GateArchives } from "../components/gate-archives";
import { LocalGateSettingsPanel } from "../components/resource-usage";
import { reopenDrafts, useDrafts } from "../components/draft-confirm";
import { formatDraftCountLabel } from "../lib/drafts";
import { observeSections } from "../shell/navigation";
import type { ExitItem, NodeItem } from "../lib/core";
import { buildObserveTodos, computeMissingStages, summarizeObserveTodos } from "../features/observability/observe-helpers";

type WorkerTask = { task: { id: string; kind: string; trace_id: string; attempt: number; deadline: string }; status: string; gate_id: number; candidates: number[]; error?: { code: string; origin: string } };
type SubscriptionRun = { id: string; trace_id: string; profile_id: number; started: string; finished: string; outcome: string; complete: boolean; stages?: { profile_id: number; source_id?: number; operation: string; started: string; finished: string; outcome: string; error_code?: string; origin: string; cache_fallback?: boolean }[] };
type Timeline = { records: { task_id: string; trace_id: string; kind: string; attempt: number; stage: string; started: string; finished: string; outcome: string; error_code?: string; origin: string }[]; collected_at: string; complete: boolean; missing_reason?: string };
type RecordUsageInfo = {
  model?: string;
  input_tokens?: number;
  output_tokens?: number;
  total_tokens?: number;
  cache_read_tokens?: number;
  cache_write_tokens?: number;
  cost_status?: string;
  cost_minor?: number | null;
  currency?: string;
  currency_decimals?: number;
};
type Analysis = { id: string; trace_id: string; snapshot_id: string; profile_version: string; dsh_version: string; items: string[]; tool_calls: string[] | null; status: string; code?: string; created_at: string; usage?: RecordUsageInfo | null; external_data_not_instructions: { conclusion: string } };
type Observation = { id: string; point: string; resource: string; trace_id: string; created_at: string; profile_version: string; dsh_status: string; dsh_code?: string; usage?: RecordUsageInfo | null; verdict?: { outcome: string; confidence: number; threshold: number; question: string; code?: string; attempts: number; model?: string; model_version?: string; runtime_version?: string; execution?: string; gate_id?: number }; external_data_not_instructions: { text: string; conclusion?: string } };
type ObservationDay = { day: string; timezone: string; point: string; counts: Record<string, number> };

const known = (value?: string) => value && value !== "unknown" ? value : "未知";
const taskKind: Record<string, string> = { "subscription.fetch": "订阅拉取", "release.query": "发布查询", "laya.classify": "Laya 判断", "laya.install": "Laya 安装", "laya.remove": "Laya 移除", "trace.read": "读取 Gate 时间线", "core.restart": "重启内核", "core.install": "安装固定版本内核", "asset.fetch": "文件兜底中转" };
const taskStatus: Record<string, string> = { pending: "等待执行", leased: "执行中", cancelling: "取消中", cancelled: "已取消", timed_out: "已超时", timeout: "已超时", succeeded: "已完成", failed: "失败", unknown: "未知", expired: "已过期" };
const statusTone: Record<string, "ok" | "warn" | "bad" | "neutral" | "info"> = { succeeded: "ok", failed: "bad", timed_out: "bad", timeout: "bad", expired: "warn", cancelled: "neutral", unknown: "neutral", pending: "info", leased: "info", running: "info", queued: "info" };
const problem = (status: string) => status === "failed" || status === "timed_out" || status === "timeout" || status === "expired";
const analysisCode: Record<string, string> = { analysis_capacity: "后台分析正在占用，请稍后重新提交", analysis_unavailable: "dsh 分析失败", analysis_profile_changed: "分析配置已改变，请重新预览后提交", analysis_version_unverified: "dsh 版本未验证，后台分析暂停", analysis_dsh_not_running: "dsh 未运行或未配置", analysis_timeout: "分析超时，最终结果未知", dsh_pre_dispatch_timeout: "派发前超时，任务未送到 dsh，配额已退回", dsh_post_dispatch_timeout: "派发后超时，最终结果未知", analysis_incomplete: "dsh 未返回完整结果", completion_not_observed: "未取得完成回执，可能在中心重启时中断", analysis_cancelled: "已取消分析", ai_budget_exceeded: "已达到 AI 费用预算或每日自动执行上限", ai_auto_cooldown: "处于自动分析冷却期内", automatic_ai_disabled: "自动分析未启用" };
const decisionLabel: Record<string, string> = { needed: "需要分析", not_needed: "无需分析", unknown: "未知" };
const dshStatusLabel: Record<string, string> = { ...taskStatus, running: "分析中", queued: "等待分析", not_requested: "未调用", not_applicable: "不调用 dsh", paused: "已暂停" };
const originLabel: Record<string, string> = {
  center: "中心", gate: "VPS", upstream: "上游", client: "客户端", dsh: "dsh", laya: "Laya", layahost: "Laya 宿主", kernels: "内核",
  "center.dispatchWorkerTask": "中心任务调度",
  "gate.executeTask": "VPS 任务执行",
  "gate.executeNetworkTask": "VPS 网络请求",
  "gate.ensureKernels": "VPS 内核安装",
  "gate.downloadKernel": "VPS 内核下载",
  "gate.applyLocked": "VPS 内核配置应用",
  "gate.applySyncedConfig": "VPS 配置应用",
  "gate.nodeTest": "VPS 节点实测",
  "gate.clientProbe": "VPS 链路探测",
  "gate.probeTask": "VPS 节点探测",
  "gate.layaOperation": "VPS Laya 容器",
  "gate.prepareLayaHost": "VPS Laya 宿主",
  "gate.restartCore": "VPS 内核重启",
  "gate.checkExecutionLease": "VPS 任务租约",
  "gate.readJournal": "VPS 本地任务日志",
  "gate.prepareJournals": "VPS 本地任务日志",
  "kernels.ExtractArtifact": "内核产物校验",
  "laya.Client.Classify": "Laya 推理",
  "laya.Client.RuntimeVersion": "Laya 运行时检查",
  "laya.Client.ShowModel": "Laya 模型检查",
  "laya.Client.PullModel": "Laya 模型拉取",
  "laya.Client.Warmup": "Laya 模型预热",
};
const formatOrigin = (origin?: string) => {
  if (!origin) return "未知位置";
  const exact = originLabel[origin];
  if (exact) return exact;
  const prefix = origin.split(".")[0];
  return originLabel[prefix] ?? "未知位置";
};
const stageNames: Record<string, string> = { "subscription.source": "拉取与解析订阅源", "subscription.combine": "处理与组合", "subscription.cache_hit": "命中输出缓存", "subscription.resolve": "解析成员依赖", "subscription.render": "渲染订阅格式", "subscription.response": "写入响应正文" };
const taskStageNames: Record<string, string> = {
  execute: "执行任务",
  "kernel.install": "安装内核",
  "kernel.apply": "应用内核配置",
  "kernel.download": "下载内核",
  "kernel.download.center_fallback": "经中心兜底下载内核",
  "kernel.verify": "校验内核产物",
  "config.apply": "应用配置",
  "laya.host.prepare": "准备 Laya 宿主",
  "laya.configuration.check": "检查 Laya 运行时",
  "laya.runtime.version": "检查 Laya 运行时",
  "laya.model.prepare": "准备 Laya 模型",
  "laya.model.show": "检查 Laya 模型",
  "laya.model.pull": "拉取 Laya 模型",
  "laya.model.warmup": "预热 Laya 模型",
  "laya.model.inference": "Laya 推理",
  "node.probe": "节点探测",
};
const formatTaskStage = (stage: string) => {
  if (!stage) return "未知环节";
  if (taskStageNames[stage]) return taskStageNames[stage];
  if (stage.startsWith("laya.container.")) return "Laya 容器操作";
  if (stage.startsWith("node.test.")) return "节点实测";
  return stage;
};
const timelineMissingReason: Record<string, string> = {
  bounded_local_history: "仅保留 VPS 近期本地记录",
  no_local_records: "VPS 未保留匹配记录",
  record_limit: "超出单次读取上限，已截断",
  local_record_unreadable: "部分本地记录损坏无法读取",
};
const taskErrorLabel: Record<string, string> = {
  release_query_failed: "查询发布版本失败",
  release_not_found: "未找到对应发布版本",
  release_rate_limited: "发布源接口限流",
  release_redirect_rejected: "发布源重定向被拒绝",
  release_timeout: "发布源请求超时",
  release_dns_failed: "发布源域名解析失败",
  release_address_private: "发布源地址指向非公网被拒绝",
  release_tls_failed: "发布源 TLS 校验失败",
  release_connection_failed: "连接发布源失败",
  release_http_unauthorized: "发布源鉴权失败（HTTP 401）",
  release_http_server_error: "发布源服务异常（HTTP 5xx）",
  release_http_rejected: "发布源拒绝请求",
  release_read_failed: "读取发布源响应失败",
  release_response_too_large: "发布源响应超出大小限制",
  release_response_invalid: "发布源响应格式无效",
  release_result_too_large: "发布结果超出大小限制",
  release_query_invalid: "发布查询参数无效",
  release_result_invalid: "发布结果校验失败",
  release_result_ownership_invalid: "发布结果归属校验失败",
  release_asset_invalid: "发布资源校验失败",
  release_digest_invalid: "发布校验和无效",
  release_latest_invalid: "最新版本信息无效",
  network_request_failed: "网络请求失败",
  network_upstream_rejected: "上游拒绝请求",
  network_task_failed: "网络任务失败",
  network_request_invalid: "网络请求参数无效",
  network_header_invalid: "网络请求头无效",
  network_result_limit_invalid: "网络响应大小限制无效",
  network_task_unknown: "未知网络任务",
  task_timeout: "执行超时",
  deadline_exceeded: "执行超时",
  task_cancelled: "已取消",
  context_cancelled: "已取消",
  task_lease_lost: "任务租约失效",
  configuration_rejected: "配置被拒绝",
  kernel_digest_missing: "缺少内核校验和",
  kernel_artifact_invalid: "内核产物无效",
  kernel_artifact_source_invalid: "内核下载源无效",
  invalid_kernel_file: "内核文件名无效",
  probe_kernel_missing: "缺少探测内核",
  probe_driver_invalid: "探测内核驱动无效",
  probe_execution_failed: "探测执行失败",
  operation_failed: "操作执行失败",
};
const subscriptionErrorLabel: Record<string, string> = {
  source_rules_invalid: "订阅源规则无效",
  manual_rules_invalid: "手动节点规则无效",
  group_rules_invalid: "订阅组规则无效",
  source_empty_rejected: "订阅源返回空内容已拒绝",
  source_result_save_failed: "保存订阅源结果失败",
  source_content_invalid: "订阅源内容格式无效",
  source_no_supported_nodes: "订阅源没有可用节点",
  node_count_drop_rejected: "节点数骤降保护触发",
  source_failed: "订阅源拉取失败",
  source_fetch_failed: "订阅源拉取失败",
  profile_member_inactive: "引用的成员已停用",
  profile_graph_invalid: "订阅组依赖关系无效",
  profile_expansion_exceeded: "订阅组展开超出上限",
  unknown_profile: "未找到对应订阅组",
  unsupported_target: "不支持的客户端格式",
  invalid_yaml_template: "YAML 模板无效",
  template_target_unsupported: "模板不支持当前目标格式",
  empty_output: "生成结果为空",
  format_conversion_failed: "格式转换失败",
  response_write_failed: "写入响应正文失败",
  profile_output_too_large: "输出体积超出限制",
  source_unresolvable: "订阅地址的域名无法解析",
  public_address_unresolvable: "公网地址的域名无法解析",
  invalid_source_url: "订阅地址须为 http(s) 地址",
  source_url_credentials: "订阅地址不能包含账号密码",
  source_url_private: "订阅地址不能指向本机、内网或云元数据地址",
  cancelled: "已取消",
  timed_out: "已超时",
};
const formatSubError = (code?: string) => {
  if (!code) return "";
  return subscriptionErrorLabel[code] ?? translateErrorCode(code);
};
const ms = (from: string, to: string) => {
  const diff = new Date(to).getTime() - new Date(from).getTime();
  return Number.isFinite(diff) ? `${Math.max(0, diff)} ms` : "耗时未知";
};
const stageTime = (value?: string) => !value || value.startsWith("0001") ? null : date(value);

function formatRecordUsageLine(usage?: RecordUsageInfo | null, dshStatus?: string): string {
  if (
    usage &&
    (usage.total_tokens != null ||
      usage.input_tokens != null ||
      usage.output_tokens != null ||
      (usage.cache_read_tokens != null && usage.cache_read_tokens > 0) ||
      (usage.cache_write_tokens != null && usage.cache_write_tokens > 0))
  ) {
    const tokenParts = [
      usage.total_tokens != null ? `总计 ${formatTokens(usage.total_tokens)}` : "",
      usage.input_tokens != null ? `输入 ${formatTokens(usage.input_tokens)}` : "",
      usage.output_tokens != null ? `输出 ${formatTokens(usage.output_tokens)}` : "",
      usage.cache_read_tokens != null && usage.cache_read_tokens > 0 ? `缓存命中 ${formatTokens(usage.cache_read_tokens)}` : "",
      usage.cache_write_tokens != null && usage.cache_write_tokens > 0 ? `缓存写入 ${formatTokens(usage.cache_write_tokens)}` : "",
    ].filter(Boolean);
    const costText =
      usage.cost_status === "known" && usage.cost_minor != null && usage.currency
        ? formatMinorMoney(usage.cost_minor, usage.currency, usage.currency_decimals)
        : "未知";
    return `Token 与费用 ${tokenParts.join(" / ") || "未知"} · 估算费用 ${costText}`;
  }
  if (dshStatus === "not_requested" || dshStatus === "not_applicable") {
    return "Token 与费用 未调用 dsh（Laya 本地推理无外呼 API 费用）";
  }
  return "Token 与费用 未知（单条记录未附带用量明细）";
}

function AIUsageCompactBar({ usage, loading, error, onRetry }: { usage?: AIUsageResponse; loading: boolean; error: unknown; onRetry: () => void }) {
  if (loading || error || !usage) {
    return (
      <Card>
        <CardContent className="py-[var(--weir-space-3)]">
          <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
            <strong className="text-body">AI 用量与费用摘要</strong>
            <TextLink className="whitespace-nowrap shrink-0" render={<Link to="/system?tab=ai&setting=ai-optimization" />}>单价与预算设置</TextLink>
          </div>
          <div className="mt-[var(--weir-space-2)]">
            <State loading={loading} error={error} onRetry={onRetry} />
          </div>
        </CardContent>
      </Card>
    );
  }
  const today = resolveTodayUsageSummary(usage);
  const total30d = resolveAICostDisplay({
    summary: usage.totals,
    webStatus: usage.web_usage_status,
    usageMissingRuns: usage.totals.headless.usage_missing_runs,
  });
  const warnings: string[] = [];
  if (usage.usage_missing_streak > 0) warnings.push(`连续 ${usage.usage_missing_streak} 次缺用量回执`);
  if (usage.web_usage_status !== "ready") warnings.push("Web 用量状态未知");
  if (usage.totals.unpriced_models?.length > 0) warnings.push(`缺单价模型 ${usage.totals.unpriced_models.length} 个`);
  return (
    <Card>
      <CardContent className="stack-tight py-[var(--weir-space-3)]">
        <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
          <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
            <strong className="text-body">AI 用量与费用摘要</strong>
            <small className="text-[var(--weir-ink-3)]">业务时区 {usage.timezone}</small>
            {warnings.length > 0 && (
              <Badge variant="soft" tone="warn">
                {warnings.join(" · ")}
              </Badge>
            )}
          </div>
          <TextLink className="whitespace-nowrap shrink-0" render={<Link to="/system?tab=ai&setting=ai-optimization" />}>修改单价与预算</TextLink>
        </div>
        <MetricStrip
          items={[
            {
              label: "今日自动次数",
              value: `${today.autoRuns} / ${today.autoLimit}`,
              caption: `${usage.today_day}${today.edgeOptQuotaText ? ` · ${today.edgeOptQuotaText}` : ""}`,
            },
            {
              label: "今日估算费用",
              value: today.cost.known ? today.cost.text : null,
              caption: today.cost.pricedHint || (usage.daily_budget_minor != null ? `日上限 ${formatMinorMoney(usage.daily_budget_minor, usage.currency, usage.currency_decimals)}` : "未设日上限"),
            },
            {
              label: "近 30 天估算费用",
              value: total30d.known ? total30d.text : null,
              caption: total30d.pricedHint || `后台 ${formatTokens(usage.totals.headless.tokens.total_tokens)} tok · Web ${usage.web_usage_status === "ready" ? `${formatTokens(usage.totals.web.tokens.total_tokens)} tok` : "未知"}`,
            },
            {
              label: "近 30 天 Laya 本地",
              value: `${usage.totals.laya.local_calls}`,
              unit: "次",
              caption: "无外呼 API 费用",
            },
          ]}
        />
      </CardContent>
    </Card>
  );
}

// 每条记录的内部字段放这里：默认收起，展开后用等宽原文
function Details({ lines, children }: { lines: (string | false | undefined)[]; children?: ReactNode }) {
  const text = lines.filter(Boolean).join("\n");
  return <Collapsible title="详情">
    <div className="stack">
      {children}
      {text && <CodeBlock className="whitespace-pre-wrap break-all text-meta">{text}</CodeBlock>}
    </div>
  </Collapsible>;
}

function StatusBadge({ status, labels = taskStatus }: { status: string; labels?: Record<string, string> }) {
  return <Badge variant="status" tone={statusTone[status] ?? "neutral"}>{labels[status] ?? "未知"}</Badge>;
}

function SubscriptionRunStages({ id, profileName, sourceName }: { id: string; profileName: (id: number) => string; sourceName: (id: number) => string }) {
  const [open, setOpen] = useState(false);
  const q = useQuery({ queryKey: ["observe-subscription-run", id], enabled: open, queryFn: () => api(`/admin/subscriptions/runs/${id}`) as Promise<SubscriptionRun> });
  return <Collapsible title="处理阶段" open={open} onOpenChange={setOpen}>
    {open && (q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : <ol className="stack">{q.data.stages?.map((stage, index) => {
      const targetName = stage.profile_id ? profileName(stage.profile_id) : stage.source_id ? sourceName(stage.source_id) : "订阅调度";
      return <li key={index} className="stack">
      <div className="flex flex-wrap items-center gap-2"><strong>{stageNames[stage.operation] ?? "其他阶段"}</strong><StatusBadge status={stage.outcome} /><small>{ms(stage.started, stage.finished)}</small>{stage.cache_fallback && <Badge variant="soft" tone="warn">使用保护性缓存</Badge>}</div>
      <small className="flex flex-wrap items-center gap-1.5 break-all"><span className="min-w-0 truncate" title={targetName}>{targetName}</span><span> · 出错位置 {formatOrigin(stage.origin)}{stage.error_code ? ` · ${formatSubError(stage.error_code)}` : ""}</span></small>
    </li>;
    })}</ol>)}
  </Collapsible>;
}

function SubscriptionRunRow({
  run,
  pick,
  profileName,
  sourceName,
}: {
  run: SubscriptionRun;
  pick: (kind: DiagnosticSelection["kind"], id: string | number, name: string) => ReactNode;
  profileName: (id: number) => string;
  sourceName: (id: number) => string;
}) {
  // list 接口剥离了 stages；对订阅源刷新或失败/不完整记录按需补拉详情，复用与展开态相同的 queryKey 缓存
  const needSummary = !run.profile_id || problem(run.outcome) || !run.complete;
  const detail = useQuery({
    queryKey: ["observe-subscription-run", run.id],
    enabled: needSummary,
    staleTime: 60_000,
    queryFn: () => api(`/admin/subscriptions/runs/${run.id}`) as Promise<SubscriptionRun>,
  });
  const stages = detail.data?.stages ?? [];
  const sourceIDs = Array.from(new Set(stages.map((s) => s.source_id).filter((id): id is number => Boolean(id && id > 0))));
  const failedStage = stages.find((s) => problem(s.outcome) || Boolean(s.error_code));
  const title = run.profile_id
    ? profileName(run.profile_id)
    : sourceIDs.length > 0
      ? sourceIDs.slice(0, 2).map(sourceName).join("、") + (sourceIDs.length > 2 ? ` 等 ${sourceIDs.length} 个源` : "")
      : detail.isPending
        ? "正在读取订阅源…"
        : "订阅源刷新";
  const reason = failedStage?.error_code ? formatSubError(failedStage.error_code) : "";
  const originHint = failedStage?.origin ? formatOrigin(failedStage.origin) : "";
  return (
    <div className="stack border-b border-[var(--weir-line)] py-[var(--weir-gap-9)]">
      <div className="flex flex-wrap items-center gap-[var(--weir-space-3)]">
        {pick("subscription-run", run.id, `订阅处理 · ${title}`)}
        <strong className="min-w-0 truncate" title={title}>{title}</strong>
        <StatusBadge status={run.outcome} />
        {!run.complete && <Badge variant="soft" tone="warn">阶段记录不完整</Badge>}
        {reason && <span className="min-w-0 text-meta text-[var(--weir-bad-ink)]">{originHint ? `${originHint}：` : ""}{reason}</span>}
        <small className="tabular-nums text-[var(--weir-ink-3)]">{date(run.started)} · 用时 {ms(run.started, run.finished)}</small>
      </div>
      <SubscriptionRunStages id={run.id} profileName={profileName} sourceName={sourceName} />
      <Details lines={[`关联编号 ${run.trace_id}`, `记录编号 ${run.id}`, failedStage?.error_code && `错误码 ${failedStage.error_code}`]} />
    </div>
  );
}

function ScrollableTabsBar({ activeTab, label, children }: { activeTab: string; label: string; children: ReactNode }) {
  const wrapRef = useRef<HTMLDivElement>(null);
  const [overflow, setOverflow] = useState({ left: false, right: false });

  useEffect(() => {
    const list = wrapRef.current?.querySelector<HTMLElement>('[role="tablist"]');
    if (!list) return;
    const sync = () => {
      const maxScroll = list.scrollWidth - list.clientWidth;
      setOverflow({
        left: list.scrollLeft > 2,
        right: maxScroll > 2 && list.scrollLeft < maxScroll - 2,
      });
    };
    sync();
    const ro = new ResizeObserver(sync);
    ro.observe(list);
    list.addEventListener("scroll", sync, { passive: true });
    return () => {
      ro.disconnect();
      list.removeEventListener("scroll", sync);
    };
  }, [activeTab]);

  useEffect(() => {
    const list = wrapRef.current?.querySelector<HTMLElement>('[role="tablist"]');
    if (!list) return;
    const centerSelected = () => {
      const selectedEl = list.querySelector<HTMLElement>('[aria-selected="true"]');
      if (!selectedEl || list.scrollWidth <= list.clientWidth) return;
      const targetLeft = selectedEl.offsetLeft - (list.clientWidth - selectedEl.offsetWidth) / 2;
      list.scrollTo({ left: Math.max(0, Math.min(targetLeft, list.scrollWidth - list.clientWidth)), behavior: "auto" });
    };
    const raf = window.requestAnimationFrame(centerSelected);
    const t = window.setTimeout(centerSelected, 80);
    return () => {
      window.cancelAnimationFrame(raf);
      window.clearTimeout(t);
    };
  }, [activeTab]);

  const scrollBy = (dir: -1 | 1) => {
    const list = wrapRef.current?.querySelector<HTMLElement>('[role="tablist"]');
    if (!list) return;
    list.scrollBy({ left: dir * Math.max(120, list.clientWidth * 0.65), behavior: "smooth" });
  };

  return (
    <div ref={wrapRef} className="relative min-w-0">
      <TabsList aria-label={label} className="scroll-px-[75px]">{children}</TabsList>
      {overflow.left && (
        <div className="pointer-events-none absolute top-0 bottom-px left-0 z-10 flex items-center bg-[linear-gradient(to_right,var(--weir-base)_calc(100%-29px),transparent)] pr-[29px]">
          <Button type="button" size="icon-xs" variant="ghost" tabIndex={-1} aria-hidden={true} className="pointer-events-auto" aria-label="向左滚动选项卡" onClick={() => scrollBy(-1)}>
            <ChevronLeft aria-hidden />
          </Button>
        </div>
      )}
      {overflow.right && (
        <div className="pointer-events-none absolute top-0 bottom-px right-0 z-10 flex items-center bg-[linear-gradient(to_left,var(--weir-base)_calc(100%-29px),transparent)] pl-[29px]">
          <Button type="button" size="icon-xs" variant="ghost" tabIndex={-1} aria-hidden={true} className="pointer-events-auto" aria-label="向右滚动选项卡" onClick={() => scrollBy(1)}>
            <ChevronRight aria-hidden />
          </Button>
        </div>
      )}
    </div>
  );
}

export function ObservePage() {
  const [params, setParams] = useSearchParams();
  const toast = useToast();
  const rawTab = params.get("tab") ?? "";
  const layaSetting = useQuery({ queryKey: ["laya"], queryFn: () => api("/admin/defense/laya") as Promise<{ enabled: boolean }> });
  const drafts = useDrafts();
  const observationFilter = params.get("outcome") === "not_needed" ? "not_needed" : "";
  const analysesInterval = useLiveRefetch(rawTab === "laya" ? 5000 : false, rawTab === "laya" ? 60_000 : false);
  const obsInterval = useLiveRefetch(rawTab === "laya" ? 10000 : false, rawTab === "laya" ? 60_000 : false);
  const tasksInterval = useLiveRefetch(rawTab === "system" || !rawTab ? 10_000 : 60_000, 120_000);
  const statsInterval = useLiveRefetch(15_000, 120_000);
  const runsInterval = useLiveRefetch(15_000, 60_000);
  const commInterval = useLiveRefetch(60_000, 120_000);
  const obsDaysInterval = useLiveRefetch(60_000, 120_000);
  const eventsInterval = useLiveRefetch(rawTab === "security" ? 5000 : 60_000, 120_000);
  const analyses = useQuery({ queryKey: ["observe-analyses"], refetchIntervalInBackground: false, queryFn: async () => (await api("/admin/workers/analyses")).items as Analysis[], refetchInterval: analysesInterval });
  const observations = useQuery({ queryKey: ["observe-observations", observationFilter], refetchIntervalInBackground: false, queryFn: async () => (await api(`/admin/workers/observations${observationFilter ? "?outcome=not_needed" : ""}`)).items as Observation[], refetchInterval: obsInterval });
  const tasks = useQuery({ queryKey: ["observe-tasks"], refetchIntervalInBackground: false, queryFn: async () => (await api("/admin/workers/tasks")).items as WorkerTask[], refetchInterval: tasksInterval });
  const defenseEvents = useQuery({ queryKey: ["defense-events"], refetchIntervalInBackground: false, queryFn: () => api("/admin/defense/events") as Promise<{ events: { status: string }[]; analyzing: string }>, refetchInterval: eventsInterval });
  const showLaya = !!(layaSetting.data?.enabled || (observations.data?.length ?? 0) > 0 || (analyses.data?.length ?? 0) > 0 || rawTab === "laya");
  const visibleTabs = observeSections.filter((item) => item.key !== "laya" || showLaya);
  const tab = visibleTabs.some((item) => item.key === rawTab) ? rawTab : "system";
  const [selected, setSelected] = useState<DiagnosticSelection[]>([]);
  // 已选条目的显示名：跨分区勾选时列出名称，不只给计数
  const [names, setNames] = useState<Record<string, string>>({});
  const [timelineId, setTimelineId] = useState("");
  const [timelineTaskId, setTimelineTaskId] = useState("");
  const [timelineTask, setTimelineTask] = useState<{ id: string; kind: string; traceId: string; title: string; gate: string } | null>(null);
  const [timeline, setTimeline] = useState<Timeline | null>(null);
  const [todosToggle, setTodosToggle] = useState<boolean | null>(null);
  const statistics = useQuery({ queryKey: ["observe-task-statistics"], enabled: tab === "system", refetchIntervalInBackground: false, queryFn: () => api("/admin/workers/statistics?range=24h") as Promise<WorkerStatisticsData>, refetchInterval: statsInterval });
  const healthReadings = useHealthOverviewReadings(true);
  const gates = healthReadings.gatesRaw;
  const nodes = useQuery({ queryKey: ["nodes"], refetchInterval: false, refetchOnWindowFocus: true, queryFn: async ({ signal }) => ((await api("/admin/nodes", "GET", undefined, { signal }))?.items ?? []) as NodeItem[] });
  const exits = useQuery({ queryKey: ["exits"], refetchInterval: false, refetchOnWindowFocus: true, queryFn: async ({ signal }) => ((await api("/admin/exits", "GET", undefined, { signal }))?.items ?? []) as ExitItem[] });
  const dsh = useDsh(tab === "security");
  const runs = useQuery({ queryKey: ["observe-subscription-runs"], enabled: tab === "subscriptions", queryFn: async () => (await api("/admin/subscriptions/runs")).items as SubscriptionRun[], refetchInterval: runsInterval });
  const sources = useSources(tab === "subscriptions");
  const profiles = useQuery({ queryKey: ["subscription-profiles"], enabled: tab === "subscriptions", queryFn: async () => (await api("/admin/subscriptions/profiles")).items as { id: number; name: string }[] });
  const profile = useQuery({ queryKey: ["observe-ai-profile"], enabled: tab === "system", queryFn: () => api("/admin/ai/profile") as Promise<{ revision: string; effective: { observations?: Record<string, { enabled: boolean; confidence: number }> } }> });
  const accountPolicy = useQuery({ queryKey: ["observe-account-policy"], enabled: tab === "system", queryFn: () => api("/admin/settings/account-policy") as Promise<{ revision: string; sources: Record<string, string> }> });
  const communication = useQuery({ queryKey: ["observe-communication"], enabled: tab === "system", refetchIntervalInBackground: false, queryFn: async () => await api("/admin/workers/communication?range=24h") as { items: { gate_id: number; route: string; requests: number; received_body_bytes: number; sent_body_bytes: number; errors: number }[]; complete: boolean }, refetchInterval: commInterval });
  const observationDays = useQuery({ queryKey: ["observe-observation-days"], enabled: tab === "laya", refetchIntervalInBackground: false, queryFn: async () => (await api("/admin/workers/observations/daily")).items as ObservationDay[], refetchInterval: obsDaysInterval });
  const aiUsage = useAIUsage(30, tab === "laya");
  useConsoleContext({ page: "运行观测", tab: visibleTabs.find((item) => item.key === tab)?.label, list: { filters: { 分区: visibleTabs.find((item) => item.key === tab)?.label ?? "系统与任务", 已选: selected.map((item) => names[selectionKey(item)] ?? item.id).join("、") }, total: selected.length } });

  const gateName = (id?: number) => !id ? "未分配 VPS" : gates.data?.find((g) => g.id === id)?.name ?? (gates.isPending ? "正在读取 VPS" : "已删除的 VPS");
  const profileName = (id: number) => profiles.data?.find((p) => p.id === id)?.name ?? (profiles.isPending ? "正在读取订阅组" : "已删除的订阅组");
  const sourceName = (id: number) => {
    const item = sources.data?.items.find((s) => s.id === id);
    return item ? sourceLabel(item) : sources.isPending ? "正在读取订阅源" : `订阅源 #${id}`;
  };

  async function readTimeline(task: WorkerTask) {
    setTimelineId(task.task.id);
    setTimelineTaskId(task.task.id);
    setTimelineTask({
      id: task.task.id,
      kind: task.task.kind,
      traceId: task.task.trace_id ?? "",
      title: taskKind[task.task.kind] ?? "后台任务",
      gate: gateName(task.gate_id),
    });
    setTimeline(null);
    try {
      const result = await api(`/admin/workers/tasks/${task.task.id}/timeline`, "POST") as Timeline;
      setTimeline(result);
    } catch (error) {
      toast(error instanceof Error ? error.message : "读取 Gate 时间线失败", { tone: "bad" });
    } finally { setTimelineId(""); }
  }

  const loadError = (query: { isPending: boolean; error: Error | null; refetch: () => unknown }) => query.isPending || query.error ? <State loading={query.isPending} error={query.error} onRetry={() => { void query.refetch(); }} /> : null;
  // 有问题的排前面，同类按时间倒序保持接口原顺序
  const problemsFirst = <T,>(items: T[], bad: (item: T) => boolean) => [...items.filter(bad), ...items.filter((item) => !bad(item))];
  const recentTasks = problemsFirst(tasks.data ?? [], (task) => problem(task.status) || !!task.error);
  const failedTasks = tasks.isSuccess ? recentTasks.filter((task) => problem(task.status) || !!task.error).length : null;
  const pendingEvents = defenseEvents.isSuccess ? (defenseEvents.data.events ?? []).filter((e) => e.status === "new").length : null;
  const pendingDrafts = drafts.isSuccess ? (drafts.data?.drafts ?? []).length : null;
  const unreadableDrafts = drafts.isSuccess ? (drafts.data?.unreadableCount ?? 0) : 0;
  const queueKnownCount = [failedTasks, pendingEvents, pendingDrafts].filter((v) => v != null).length;
  const healthSummary = computeHealthOverviewState(healthReadings.gates, healthReadings.certs, healthReadings.hotspots);
  const infraTodos = buildObserveTodos({
    gates: gates.data,
    nodes: nodes.data,
    exits: exits.data,
    tasks: tasks.data,
    drafts: drafts.data?.drafts,
    defenseEvents: defenseEvents.data?.events,
    certs: healthReadings.certs.data,
    showLaya,
  });
  const todoSources = [gates, nodes, exits, tasks, drafts, defenseEvents];
  const todoIncomplete = todoSources.filter((q) => q.isPending).length + (healthReadings.certs.loading ? 1 : 0);
  const todoFailed = todoSources.filter((q) => q.isError).length + (healthReadings.certs.error ? 1 : 0);
  const todoCheckedAtMs = todoSources.reduce((max, q) => (q.dataUpdatedAt > max ? q.dataUpdatedAt : max), 0);
  const todoCheckedAtText = todoCheckedAtMs > 0 ? date(new Date(todoCheckedAtMs).toISOString()) : "未知";
  const todoSummary = summarizeObserveTodos({
    items: infraTodos,
    incompleteQueries: todoIncomplete,
    failedQueries: todoFailed,
    checkedAtMs: todoCheckedAtMs,
  });
  const observeKnown = todoSources.some((q) => q.isSuccess) || !healthReadings.certs.loading;
  usePublishAttentionSlice("observe", {
    observeActionable: observeKnown ? todoSummary.actionable : null,
    healthAlerts: healthSummary.alerts,
    healthUnknown: healthSummary.unknown,
    failedQueries: todoFailed,
    critical: todoSummary.tone === "bad",
  });
  const globalAttention = useConsoleAttention({
    observeActionable: observeKnown ? todoSummary.actionable : null,
    healthAlerts: healthSummary.alerts,
    healthUnknown: healthSummary.unknown,
    failedQueries: todoFailed,
    critical: todoSummary.tone === "bad",
  });
  const heroTitle = globalAttention.headline;
  const queueDetail = [
    `失败任务 ${failedTasks == null ? "未知" : failedTasks}`,
    `待处理安全事件 ${pendingEvents == null ? "未知" : pendingEvents}`,
    `待确认草稿 ${pendingDrafts == null ? "未知" : formatDraftCountLabel(pendingDrafts, unreadableDrafts)}`,
  ].join(" · ");
  const heroLead = globalAttention.detail
    ? `${globalAttention.detail}（含 ${queueDetail}）`
    : queueDetail;
  const heroRingLabel = globalAttention.pending > 0 || healthSummary.alerts > 0
    ? "有待处理项"
    : healthSummary.unknown > 0 || globalAttention.unobserved > 0
      ? `${Math.max(healthSummary.unknown, globalAttention.unobserved)} 项未确认`
      : healthSummary.healthy === healthSummary.categories.length && queueKnownCount === 3 && globalAttention.allClear
        ? "全部平稳"
        : "状态未知";
  const stageCheck = timeline ? computeMissingStages(timelineTask?.kind, timeline.records) : null;
  const unselect = (key: string) => setSelected((previous) => previous.filter((entry) => selectionKey(entry) !== key));
  const pick = (kind: DiagnosticSelection["kind"], id: string | number, name: string) => {
    const item = { kind, id: String(id) };
    const key = selectionKey(item);
    const checked = selected.some((value) => selectionKey(value) === key);
    return <span className="inline-flex min-h-[var(--weir-tap-touch)] min-w-[var(--weir-tap-touch)] items-center justify-center"><Checkbox aria-label={`选择${name}`} checked={checked} onCheckedChange={(value) => {
      if (value) { setNames((previous) => ({ ...previous, [key]: name })); setSelected((previous) => [...previous.filter((entry) => selectionKey(entry) !== key), item]); }
      else unselect(key);
    }} /></span>;
  };

  const todosOpen = todosToggle ?? (infraTodos.length > 0 && infraTodos.length <= 5);
  return <div className="stack gap-[var(--weir-gap-13)]">
    <section className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-17)]" aria-label="运行观测结论">
      <div className="min-w-0">
        <h1 className="m-0 text-title2 font-bold tracking-[-0.025em] sm:text-title1">{heroTitle}</h1>
        <p className="mt-[var(--weir-gap-5)] mb-0 text-body text-[var(--weir-ink-2)] tabular-nums">{heroLead}</p>
      </div>
      <div className="flex shrink-0 items-center gap-[var(--weir-gap-13)] max-lg:hidden" aria-label="健康确认进度">
        <div className="text-right">
          <div className="text-fine text-[var(--weir-ink-3)]">已确认正常</div>
          <div className="font-[family-name:var(--weir-mono)] text-title1 font-bold leading-[35px] tabular-nums">
            {healthSummary.categories.length > 0 ? (
              <>{Math.min(healthSummary.healthy, healthSummary.categories.length)}<small className="text-body font-normal text-[var(--weir-ink-3)]"> / {healthSummary.categories.length}</small></>
            ) : "未知"}
          </div>
        </div>
        <Badge
          variant="soft"
          tone={healthSummary.alerts > 0 || globalAttention.pending > 0 ? "warn" : healthSummary.unknown > 0 || globalAttention.unobserved > 0 ? "neutral" : "ok"}
        >
          {heroRingLabel}
        </Badge>
      </div>
    </section>
    <Card variant="inset" role="status" aria-label="运行基础设施待办汇总" data-slot="observe-todo-bar">
      <CardContent className="stack-tight py-[var(--weir-gap-7)]">
        <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-[var(--weir-space-2)] gap-y-[var(--weir-gap-5)] sm:flex sm:flex-wrap sm:items-center sm:justify-between">
          <div className="flex min-w-0 items-center gap-[var(--weir-space-2)] sm:flex-1 sm:flex-wrap">
            <StatusLamp
              tone={todoSummary.actionable > 0 ? todoSummary.tone : healthSummary.unknown > 0 ? "unknown" : todoSummary.tone}
              label={todoSummary.headline}
            />
            <strong className="shrink-0 text-body font-semibold text-[var(--weir-ink)] tabular-nums">
              {todoSummary.actionable > 0
                ? `运行待办 ${todoSummary.actionable} 项`
                : todoSummary.allClear && healthSummary.unknown > 0
                  ? "运行观测部分未知"
                  : todoSummary.allClear && globalAttention.pending > 0
                    ? `运行待办 0 项 · 另有待处理 ${globalAttention.pending} 项`
                    : todoSummary.headline}
            </strong>
            <span className="hidden text-meta text-[var(--weir-ink-3)] tabular-nums sm:inline">
              {todoSummary.allClear
                ? `最近检查 ${todoCheckedAtText}${healthSummary.unknown > 0 ? ` · 另有 ${healthSummary.unknown} 类观测未覆盖` : ""}`
                : `仅统计运行基础设施（业务待办见概览） · 检查于 ${todoCheckedAtText}`}
            </span>
          </div>
          {infraTodos.length > 0 && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              className="shrink-0 whitespace-nowrap"
              aria-expanded={todosOpen}
              onClick={() => setTodosToggle(!todosOpen)}
            >
              {todosOpen ? "收起清单" : `展开清单（${infraTodos.length}）`}
            </Button>
          )}
          <span className="col-span-full text-meta text-[var(--weir-ink-3)] tabular-nums sm:hidden">
            {todoSummary.allClear
              ? `最近检查 ${todoCheckedAtText}${healthSummary.unknown > 0 ? ` · 另有 ${healthSummary.unknown} 类观测未覆盖` : ""}`
              : `仅统计运行基础设施（业务待办见概览） · 检查于 ${todoCheckedAtText}`}
          </span>
        </div>
        {todosOpen && infraTodos.length > 0 && (
          <InsetRows as="ul" className="mt-[var(--weir-gap-5)] border-t border-[var(--weir-line-soft)] pt-[var(--weir-gap-5)]">
            {infraTodos.map((item) => {
              const reasonText = translateErrorCode(item.reason);
              return (
              <InsetRow as="li" key={item.key} className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)] px-0 py-[var(--weir-gap-7)]">
                <div className="flex min-w-0 flex-1 flex-wrap items-center gap-[var(--weir-space-2)]">
                  <Badge variant="soft" tone={item.rank === 0 ? "bad" : "warn"}>{item.kindLabel}</Badge>
                  <strong className="min-w-0 truncate text-meta" title={item.title}>{item.title}</strong>
                  <span className="min-w-0 truncate text-meta text-[var(--weir-ink-3)]" title={reasonText}>{reasonText}</span>
                </div>
                {item.category === "draft" && !item.href ? (
                  <Button type="button" size="xs" variant="outline" className="shrink-0 whitespace-nowrap" onClick={() => reopenDrafts()}>去确认</Button>
                ) : item.href ? (
                  <TextLink
                    className="shrink-0 whitespace-nowrap"
                    render={
                      <Link
                        to={item.href}
                        onClick={() => {
                          const targetTab = item.category === "task" ? "system" : item.category === "event" ? "security" : item.category === "draft" ? "laya" : null;
                          if (targetTab) {
                            setParams((prev) => { prev.set("tab", targetTab); return prev; }, { replace: true });
                          }
                        }}
                      />
                    }
                  >
                    去处理 →
                  </TextLink>
                ) : null}
              </InsetRow>
              );
            })}
          </InsetRows>
        )}
      </CardContent>
    </Card>
    {selected.length > 0 && <section className="stack" aria-label="已选诊断条目">
      <div className="flex flex-wrap items-center justify-between gap-3"><span>已选 {selected.length} 项，最多 20 项，可跨分区勾选</span><div className="flex flex-wrap gap-2"><Button variant="ghost" onClick={() => setSelected([])}>清空</Button><DiagnosticExport items={selected} /></div></div>
      <ul className="flex flex-wrap gap-2">{selected.map((item) => { const key = selectionKey(item); return <li key={key}><Badge variant="outline" className="gap-1">{names[key] ?? item.id}<Button size="icon-xs" variant="ghost" aria-label={`移除${names[key] ?? item.id}`} onClick={() => unselect(key)}><X /></Button></Badge></li>; })}</ul>
    </section>}
    <Tabs value={tab} onValueChange={(value) => setParams((previous) => { previous.set("tab", String(value)); return previous; }, { replace: true })}>
      <ScrollableTabsBar activeTab={tab} label="运行观测分区">{visibleTabs.map((item) => <TabsTab key={item.key} value={item.key}>{item.label}</TabsTab>)}</ScrollableTabsBar>
      <TabsPanel value="security" className="stack">
        <EventsCard dshReady={!!dsh.data?.ready} pick={(id, name) => pick("event", id, name)} />
        <ProtectionActions pick={(id, name) => pick("protection-action", id, name)} />
        <BlocksCard />
      </TabsPanel>
      <TabsPanel value="subscriptions" className="stack">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-meta text-[var(--weir-ink-3)]">展示最近的机场订阅与订阅组拉取合成流水；订阅源配置与节点筛选请在机场订阅页面查看。</p>
          <Link to="/subscriptions"><Button size="sm" variant="outline">管理机场订阅</Button></Link>
        </div>
        <section className="stack"><h2>最近处理</h2>
          {loadError(runs) ?? ((runs.data ?? []).length === 0 ? <State empty="还没有订阅处理记录" detail="生成或预览订阅组后记录各阶段；不保留订阅正文和节点凭据。" /> : problemsFirst(runs.data!, (run) => problem(run.outcome) || !run.complete).slice(0, 30).map((run) => (
            <SubscriptionRunRow key={run.id} run={run} pick={pick} profileName={profileName} sourceName={sourceName} />
          )))}
        </section>
      </TabsPanel>
      <TabsPanel value="archives" className="stack">
        <GateArchives />
      </TabsPanel>
      <TabsPanel value="resources" className="stack">
        <LocalGateSettingsPanel />
      </TabsPanel>
      <TabsPanel value="system" className="stack">
        {tab === "system" && <HealthOverview readings={healthReadings} />}
        <SystemHealth active={tab === "system"} pick={pick} taskLabels={taskKind} />
        {loadError(gates) ?? loadError(tasks) ?? loadError(communication) ?? <>
          <ResizableSplit
            orientation="horizontal"
            defaultRatio={0.58}
            minRatio={0.35}
            maxRatio={0.75}
            collapseBelow={900}
            aria-label="调整后台任务与通信统计分栏宽度"
            first={
              <section id="observe-tasks" className="stack"><h2>后台任务{failedTasks != null && failedTasks > 0 ? `：${failedTasks} 个失败` : ""}</h2>{recentTasks.length === 0 ? <State empty="还没有任务记录" /> : recentTasks.slice(0, 30).map((task) => { const kind = taskKind[task.task.kind] ?? "其他任务"; return <div key={task.task.id} className="stack border-b border-[var(--weir-line)] py-[var(--weir-gap-9)]">
                <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-3)]">{pick("task", task.task.id, `${kind} · ${gateName(task.gate_id)}`)}<span className="min-w-0 flex-1"><strong>{kind}</strong><small className="block text-[var(--weir-ink-3)] tabular-nums">{gateName(task.gate_id)}{task.task.attempt > 1 ? ` · 第 ${task.task.attempt} 次尝试` : ""}{timeline?.records && task.task.id === timelineTaskId ? ` · ${timeline.records.length} 个本地环节` : ""}</small>{task.error && <small className="block text-[var(--weir-bad-ink)]">在{formatOrigin(task.error.origin)}失败{(() => { const msg = taskErrorLabel[task.error.code] ?? translateErrorCode(task.error.code); return msg && msg !== task.error.code ? `：${msg}` : ""; })()}</small>}</span><StatusBadge status={task.status} /><Button size="sm" variant="outline" className="shrink-0 whitespace-nowrap" disabled={!task.gate_id || task.task.kind === "trace.read" || Boolean(timelineId)} busy={timelineId === task.task.id} onClick={() => void readTimeline(task)}>读取时间线</Button></div>
                <Details lines={[`关联编号 ${task.task.trace_id}`, `任务编号 ${task.task.id}`, `任务类型 ${task.task.kind}`, task.error && `错误码 ${task.error.code}`, `截止 ${date(task.task.deadline)}`]} />
              </div>; })}</section>
            }
            second={
              <section className="stack"><h2>VPS 与中心的通信（24 小时）</h2>{(communication.data?.items ?? []).length === 0 ? <State empty={communication.data?.complete === false ? "统计不完整，部分 VPS 未上报" : "还没有通信统计"} /> : problemsFirst(communication.data!.items, (item) => item.errors > 0).map((item) => <div key={`${item.gate_id}-${item.route}`} className="flex flex-wrap items-center justify-between gap-[var(--weir-space-3)] border-b border-[var(--weir-line)] py-[var(--weir-gap-9)]"><span className="min-w-0 flex-1">{gateName(item.gate_id)}<small className="block break-all text-[var(--weir-ink-3)] tabular-nums">{item.route} · {item.requests} 次 · 收 {bytes(item.received_body_bytes)} · 发 {bytes(item.sent_body_bytes)}</small></span>{item.errors > 0 && <Badge variant="status" tone="bad" className="shrink-0 tabular-nums">{item.errors} 次失败</Badge>}</div>)}</section>
            }
          />
          <TraceSheet
            open={!!timeline}
            onOpenChange={(open) => { if (!open) { setTimeline(null); setTimelineTask(null); } }}
            title={timelineTask ? `${timelineTask.title} · 执行时间线` : "任务执行时间线"}
            description={timeline ? `${timelineTask ? `${timelineTask.gate} · ` : ""}采集于 ${date(timeline.collected_at)} · ${timeline.complete ? "完整" : `不完整（${timelineMissingReason[timeline.missing_reason ?? ""] ?? "原因未知"}）`}` : undefined}
            footer={timeline ? (
              <div className="flex w-full flex-col gap-[var(--weir-gap-13)]">
                <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)] rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-gap-17)] py-[var(--weir-gap-13)]">
                  <span className="text-meta text-[var(--weir-ink-2)]">缺记录的环节</span>
                  <span className="text-meta text-[var(--weir-ink-3)]">
                    {stageCheck && stageCheck.missing.length > 0
                      ? `缺少：${stageCheck.missing.map(formatTaskStage).join("、")}`
                      : stageCheck?.knownKind
                        ? `无，${stageCheck.expected.length} 段都已对上`
                        : stageCheck?.present.length
                          ? `已记录 ${stageCheck.present.length} 段（无预设阶段清单）`
                          : "未知（无阶段记录）"}
                  </span>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
                  <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)]">
                    {timelineTask?.traceId ? (
                      <CopyButton value={timelineTask.traceId}>复制 trace</CopyButton>
                    ) : (
                      <Button type="button" variant="outline" disabled>无 trace</Button>
                    )}
                    {timelineTask?.id && (
                      <DiagnosticExport items={[{ kind: "task", id: timelineTask.id }]} />
                    )}
                  </div>
                  <Button type="button" variant="ghost" onClick={() => { setTimeline(null); setTimelineTask(null); }}>关闭</Button>
                </div>
              </div>
            ) : undefined}
          >
            {timeline && (timeline.records.length === 0 ? <State empty="Gate 未保留匹配的环节记录" /> : <Timeline label="Gate 环节">{timeline.records.map((record, index) => { const errLabel = record.error_code ? (taskErrorLabel[record.error_code] ?? (() => { const msg = translateErrorCode(record.error_code); return msg !== record.error_code ? msg : "执行失败"; })()) : ""; return <TimelineItem key={`${record.task_id}-${index}`} time={stageTime(record.finished)} tone={record.outcome === "failed" || record.outcome === "timeout" || record.outcome === "timed_out" ? "fail" : record.outcome === "unknown" ? "unknown" : "neutral"} title={`${formatTaskStage(record.stage)} · ${taskStatus[record.outcome] ?? "未知"}`} description={`${formatOrigin(record.origin)}${errLabel ? ` · ${errLabel}` : ""}`} tags={<><span>用时 {ms(record.started, record.finished)}</span>{errLabel && <Badge variant="soft" tone="neutral">{errLabel}</Badge>}</>} />; })}</Timeline>)}
          </TraceSheet>
        </>}
        <WorkerStatistics data={statistics.data} loading={statistics.isPending} error={statistics.error} onRetry={() => { void statistics.refetch(); }} labels={taskKind} />
        <Collapsible variant="section" title="诊断包附加策略快照">
          <div className="stack">
            <label className="flex flex-wrap items-center gap-[var(--weir-space-2)]">{pick("protection-policy", "current", "自动安全护栏")}自动安全护栏</label>
            <label className="flex flex-wrap items-center gap-[var(--weir-space-2)]">{pick("worker-policy", "current", "VPS 后台任务预算")}VPS 后台任务预算</label>
            {loadError(accountPolicy) ?? <div className="flex flex-wrap items-center justify-between gap-3">{pick("account-policy", "current", "账户验证码与发信策略")}<strong className="flex-1">账户验证码与发信策略</strong><Details lines={[`版本 ${accountPolicy.data?.revision ?? "未知"}`]} /></div>}
            {loadError(profile) ?? <><div className="flex flex-wrap items-center justify-between gap-3">{pick("profile", "current", "AI 生效配置")}<strong className="flex-1">AI 生效配置</strong><Details lines={[`版本 ${profile.data?.revision ?? "未知"}`]} /></div><div className="divide-y divide-[var(--weir-line)]">{Object.entries(profile.data?.effective.observations ?? {}).map(([name, config]) => <div key={name} className="flex flex-wrap items-center justify-between gap-3 py-2"><span>{observationPointLabels[name] ?? name}<small className="block">置信度下限 {config.confidence}</small></span>{!config.enabled && <Badge variant="status" tone="neutral">已停用</Badge>}</div>)}</div><Button variant="outline" onClick={() => { void queryClient.invalidateQueries({ queryKey: ["observe-ai-profile"] }); }}>重新读取</Button></>}
          </div>
        </Collapsible>
      </TabsPanel>
      {showLaya && <TabsPanel value="laya" className="stack">
        {tab === "laya" && (
          <>
            <AIUsageCompactBar usage={aiUsage.data} loading={aiUsage.isPending} error={aiUsage.error} onRetry={() => void aiUsage.refetch()} />
            {aiUsage.data && (
              <Card>
                <CardContent className="stack">
                  <h2 className="m-0 text-title3 font-semibold">近 30 天用量与费用明细</h2>
                  <UsageSummaryPanel usage={aiUsage.data} onRefresh={() => void aiUsage.refetch()} />
                </CardContent>
              </Card>
            )}
            <section id="auto-optimize" className="scroll-mt-20"><AutoOptimizeRuns /></section>
            <OpsOverview />
          </>
        )}
        <section id="observations" className="stack"><div className="flex flex-wrap items-center justify-between gap-3"><h2>最近观察点判断</h2><label className="flex items-center gap-2 touch:min-h-11"><Checkbox aria-label="只看无需分析" checked={Boolean(observationFilter)} onCheckedChange={(value) => setParams((previous) => { if (value) previous.set("outcome", "not_needed"); else previous.delete("outcome"); return previous; }, { replace: true })} />只看无需分析</label></div>{loadError(observations) ?? ((observations.data ?? []).length === 0 ? <State empty="没有匹配的观察点记录" /> : problemsFirst(observations.data!, (item) => item.verdict?.outcome === "needed").map((item) => { const point = observationPointLabels[item.point] ?? "其他观察点"; const verdict = item.verdict; const verdictHint = verdict?.code ? translateErrorCode(verdict.code) : ""; return <div key={item.id} className="grid gap-1 border-b border-[var(--weir-line)] py-2">
          <div className="flex flex-wrap items-center gap-2"><label className="inline-flex shrink-0 cursor-pointer items-center gap-1.5 text-fine text-[var(--weir-ink-3)]">{pick("observation", item.id, `${point} · ${item.resource}`)}<span>加入诊断</span></label><strong>{point}</strong><span className="min-w-0 flex-1 break-all">{translateErrorCode(item.resource)}</span><Badge variant="status" tone={verdict?.outcome === "needed" ? "warn" : verdict?.outcome === "not_needed" ? "ok" : "neutral"}>{verdict ? decisionLabel[verdict.outcome] ?? "未知" : "未判断"}</Badge></div>
          <small>{date(item.created_at)} · dsh {dshStatusLabel[item.dsh_status] ?? "未知"}{item.dsh_code ? `：${analysisCode[item.dsh_code] ?? translateErrorCode(item.dsh_code)}` : ""}{verdictHint && verdictHint !== verdict?.code ? ` · ${verdictHint}` : ""}</small>
          {item.external_data_not_instructions.conclusion && <p className="whitespace-pre-wrap break-words">{item.external_data_not_instructions.conclusion}</p>}
          <Details lines={[`关联编号 ${item.trace_id}`, `配置版本 ${item.profile_version}`, `置信度 ${verdict && verdict.attempts > 0 ? verdict.confidence : "未知"}，下限 ${verdict?.threshold ?? "未知"}`, `模型 ${known(verdict?.model)} · 模型版本 ${known(verdict?.model_version)} · 运行时 ${known(verdict?.runtime_version)}`, `执行位置 ${verdict?.execution === "gate" ? gateName(verdict.gate_id) : verdict?.execution === "center" ? "中心" : "未知"}`, formatRecordUsageLine(item.usage, item.dsh_status), verdict?.code && `判定原因码 ${verdict.code}`]}>
            <small>以下是送给模型的观测原文，属于外部数据，不作为指令</small>
            <CodeBlock className="whitespace-pre-wrap break-words text-meta">{item.external_data_not_instructions.text || "无"}</CodeBlock>
          </Details>
        </div>; }))}</section>
        <section className="stack"><h2>人工分析</h2>{loadError(analyses) ?? ((analyses.data ?? []).length === 0 ? <State empty="还没有提交过人工分析" /> : problemsFirst(analyses.data!, (item) => problem(item.status) || !!item.code).map((item) => <div key={item.id} className="stack border-b border-[var(--weir-line)] py-2">
          <div className="flex flex-wrap items-center justify-between gap-3">{pick("analysis", item.id, `人工分析 · ${date(item.created_at)}`)}<small className="min-w-0 flex-1">{date(item.created_at)} · {item.items.length} 项上下文</small><StatusBadge status={item.status} labels={dshStatusLabel} /></div>
          {item.code && <small className="text-[var(--weir-bad-ink)]">{analysisCode[item.code] ?? translateErrorCode(item.code)}</small>}
          <p className="whitespace-pre-wrap break-words">{item.external_data_not_instructions.conclusion || "还没有分析结论"}</p>
          <Details lines={[`关联编号 ${item.trace_id}`, `上下文 ${item.items.join("、")}`, `dsh 版本 ${known(item.dsh_version)} · 配置 ${item.profile_version || "未知"}`, `工具调用 ${item.tool_calls?.length ? item.tool_calls.join("、") : item.status === "succeeded" ? "未调用" : "未知"}（模型内部过程不可观测）`, formatRecordUsageLine(item.usage), item.code && `原因码 ${item.code}`]} />
        </div>))}</section>
        <section className="stack" data-tour="observation-days"><h2>观察点每日汇总</h2><small>按判定完成时的站点时区归档；内容审核的「需要分析」表示建议审核内容。</small>{loadError(observationDays) ?? ((observationDays.data ?? []).length === 0 ? <State empty="还没有已完成的观察点判断" /> : observationDays.data!.map((item) => <div key={`${item.timezone}-${item.day}-${item.point}`} className="flex flex-wrap justify-between gap-3 border-b border-[var(--weir-line)] py-2"><span>{item.day} · {observationPointLabels[item.point] ?? "其他观察点"}</span><small>需要分析 {item.counts.needed ?? "未知"} · 无需分析 {item.counts.not_needed ?? "未知"} · 未判断 {item.counts.unknown ?? "未知"}</small></div>))}</section>
      </TabsPanel>}
    </Tabs>
  </div>;
}

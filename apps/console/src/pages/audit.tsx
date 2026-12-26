// 操作记录：账户、节点、订阅与设置的变更，可按结果筛选并查看单条详情。
import { useState } from "react";
import { useQuery } from "../lib/query";
import { Link, useSearchParams } from "react-router-dom";
import {
  SearchInput,
  Badge,
  PageHeader,
  PageState,
  Pager,
  Segmented,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Button,
  SkeletonList,
  Card,
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
  Dialog,
  DialogContent,
  DialogTitle,
  DialogDescription,
  Collapsible,
  CodeBlock,
  CopyButton,
  CopyField,
  TextLink,
  TraceSheet,
  useToast,
} from "@weir/ui";
import { api, translateErrorCode } from "../api";
import { date, type Items } from "../lib/models";
import { State } from "../components/feedback";
import { ObjectLink, dataObject } from "../components/object-link";
import { parseTarget } from "../lib/objects";
import { field, useConsoleContext } from "../lib/console-context";
import { describeAuditOutcome, describeResult, formatAuditTime, formatHeatStep, originOf, originText, resolveAuditTarget, resultLabels } from "../lib/audit-view";
import { formatDisplayIP, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { buildAuditExportQuery, parseAuditExportHeaders, shortTraceId } from "../features/observability/observe-helpers";

type Audit = {
  id: number;
  actor: number;
  action: string;
  action_label: string;
  actor_name: string;
  target: string;
  target_name: string;
  result: string;
  ip: string;
  created_at: string;
  trace_id?: string;
};
const resultTones: Record<string, "ok" | "bad" | "warn"> = { ok: "ok", denied: "bad", failed: "bad", queued: "warn" };
// 地址栏：?q= 是筛选（如从对象跳过来看它的记录：?q=node:12），?audit=编号 打开这条记录的详情。
export function AuditPage() {
  const { masked } = usePrivacy();
  const toast = useToast();
  const [url, setUrl] = useSearchParams();
  const [search, setSearch] = useState(url.get("q") ?? "");
  const [result, setResult] = useState("all");
  const [range, setRange] = useState<"1" | "7" | "30">("7");
  const [kind, setKind] = useState<"human" | "all" | "failed" | "restart">("human");
  const [page, setPage] = useState(1);
  const [exporting, setExporting] = useState(false);
  const [traceItem, setTraceItem] = useState<Audit | null>(null);
  const params = new URLSearchParams({ page: String(page), page_size: "20", q: search });
  if (result !== "all") params.set("result", result);
  params.set("kind", kind);
  const heat = useQuery({ queryKey: ["audit-heat", range], queryFn: () => {
    const today = new Date(); today.setHours(0, 0, 0, 0);
    return api(`/admin/audit/summary?days=${range}&today_from=${encodeURIComponent(today.toISOString())}`) as Promise<AuditSummary>;
  } });
  const query = useQuery({
    queryKey: ["audit-directory", params.toString()],
    queryFn: () => api("/admin/audit?" + params) as Promise<Items<Audit>>,
  });
  const detailId = Number(url.get("audit")) || 0;
  const one = useQuery({
    queryKey: ["audit-one", detailId],
    enabled: detailId > 0 && !query.data?.items.some((x) => x.id === detailId),
    queryFn: async () => ((await api("/admin/audit?id=" + detailId)) as Items<Audit>).items[0] ?? null,
  });
  const detail = detailId ? query.data?.items.find((x) => x.id === detailId) ?? one.data ?? null : null;
  const openDetail = (a: Audit) => setUrl((p) => { p.set("audit", String(a.id)); return p; });
  const closeDetail = () => setUrl((p) => { p.delete("audit"); return p; }, { replace: true });
  async function exportCsv() {
    if (exporting) return;
    setExporting(true);
    try {
      const qs = buildAuditExportQuery({ kind, result, q: search });
      const res = await fetch(`/api/v1/admin/audit/export${qs ? `?${qs}` : ""}`, {
        method: "GET",
        credentials: "same-origin",
      });
      if (!res.ok) {
        let message = `导出失败（HTTP ${res.status}）`;
        try {
          const data = (await res.json()) as { error?: string; message?: string };
          if (data?.message) message = data.message;
          else if (data?.error) message = translateErrorCode(data.error);
        } catch {
          // 非 JSON 错误体保留 HTTP 状态说明
        }
        toast(message, { tone: "bad" });
        return;
      }
      const meta = parseAuditExportHeaders(res.headers);
      const blob = await res.blob();
      const objectUrl = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = objectUrl;
      link.download = "weir-audit.csv";
      link.click();
      window.setTimeout(() => URL.revokeObjectURL(objectUrl), 60_000);
      if (meta.truncated) {
        const capText = meta.limit != null ? `${meta.limit} 条` : "导出上限";
        const totalText = meta.total != null ? `，共 ${meta.total} 条` : "";
        toast(`结果已截断：仅导出前 ${capText}${totalText}，请缩小筛选范围后重试`, { tone: "warn" });
      } else {
        toast(meta.total != null ? `已导出 ${meta.total} 条审计记录` : "审计记录已开始下载", { tone: "ok" });
      }
    } catch (error) {
      toast(error instanceof Error ? error.message : "导出审计记录失败", { tone: "bad" });
    } finally {
      setExporting(false);
    }
  }
  useConsoleContext({
    page: "操作审计",
    list: { filters: { 范围: kind, 搜索: search, 结果: resultLabels[result] ?? result }, total: query.data?.total ?? 0, items: (query.data?.items ?? []).slice(0, 20).map((a) => ({ type: "audit", name: a.action, id: a.id })) },
  });
  useConsoleContext(detail ? { object: { type: "audit", name: detail.action, id: detail.id }, dialog: { title: "审计记录 #" + detail.id }, form: [field("target", "目标", detail.target), field("result", "结果", detail.result)] } : null);
  const hasFilters = Boolean(search.trim()) || result !== "all" || kind !== "human";
  const resetFilters = () => {
    setSearch("");
    setResult("all");
    setKind("human");
    setPage(1);
    setUrl((p) => { p.delete("q"); return p; }, { replace: true });
  };
  return (
    <div className="stack audit-directory">
      <PageHeader
        size="data"
        title="操作审计"
        description={heat.data ? (() => {
          const { human, automatic, failed, restarts } = heat.data.today;
          return <span className="weir-sum tabular-nums"><span>今天 <b>{human}</b> 次人的操作</span>{failed > 0 && <span className="text-[var(--weir-bad-ink)]">{failed} 次失败或被拦下</span>}{restarts > 0 && <span>{restarts} 次重启了内核</span>}<span>{automatic} 条自动任务</span></span>;
        })() : "正在读取审计记录"}
        actions={
          <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)]">
            <Button variant="outline" className="whitespace-nowrap" disabled={query.isFetching} onClick={() => { void query.refetch(); void heat.refetch(); }}>
              刷新记录
            </Button>
            <Button variant="outline" className="whitespace-nowrap" disabled={exporting} busy={exporting} busyText="正在导出…" onClick={() => void exportCsv()}>
              导出
            </Button>
          </div>
        }
      />
      <Card className="px-[var(--weir-gap-21)] py-[var(--weir-gap-17)]">
        <div className="mb-[var(--weir-gap-13)] flex flex-wrap items-center justify-between gap-[var(--weir-space-3)]">
          <span className="text-meta text-[var(--weir-ink-2)]">
            全部操作分布（含自动任务）· 最近 {range === "1" ? "24 小时" : `${range} 天`}
            {heat.data ? ` · 每格 ${formatHeatStep(heat.data.from, heat.data.to, heat.data.buckets.length)}` : ""}
            ；有涟漪的是重启了内核
          </span>
          <Segmented aria-label="热力范围" value={range} onValueChange={setRange} options={[["1", "今天"], ["7", "7 天"], ["30", "30 天"]] as const} />
        </div>
        {heat.isPending || heat.error ? <State loading={heat.isPending} error={heat.error} onRetry={() => heat.refetch()} /> : <AuditHeat summary={heat.data} days={Number(range)} />}
      </Card>
      <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)]">
        <Segmented aria-label="审计范围" value={kind} onValueChange={(v) => { setKind(v); setPage(1); }} options={[["human", "人的操作"], ["all", "含自动任务"], ["failed", "失败与拦下"], ["restart", "重启了内核"]] as const} />
        <span className="hidden flex-1 sm:block" />
        <SearchInput
          className="w-full sm:w-auto sm:min-w-[261px]"
          aria-label="搜索审计记录"
          placeholder="搜索操作、目标或任务编号"
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
            setPage(1);
          }}
        />
        <Select
          value={result}
          onValueChange={(v) => {
            setResult(String(v));
            setPage(1);
          }}
        >
          <SelectTrigger className="min-w-[131px]" aria-label="筛选审计结果">
            <SelectValue>{resultLabels[result]}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {Object.entries(resultLabels).map(([key, label]) => (
              <SelectItem key={key} value={key}>
                {label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      <Card className="table-card overflow-hidden p-0">
          {query.isPending ? (
            <State loading skeleton={<SkeletonList rows={6} lines={3} rowClassName="list-row audit-row" />} />
          ) : query.error ? (
            <State error={query.error} onRetry={() => query.refetch()} />
          ) : !query.data?.items.length ? (
            <PageState
              kind="empty"
              title={hasFilters ? "没有符合筛选条件的操作记录" : "还没有操作记录"}
              detail={hasFilters ? "尝试放宽搜索关键词、审计范围或结果筛选。" : undefined}
              action={hasFilters ? <Button size="sm" variant="outline" onClick={resetFilters}>清空筛选</Button> : undefined}
            />
          ) : (
            <Table>
              <TableHeader><TableRow><TableHead className="w-[97px] whitespace-nowrap">时间</TableHead><TableHead className="whitespace-nowrap">操作者</TableHead><TableHead className="min-w-[101px] whitespace-nowrap">操作</TableHead><TableHead className="whitespace-nowrap">对象</TableHead><TableHead className="whitespace-nowrap">结果</TableHead><TableHead className="whitespace-nowrap">对内核的影响</TableHead><TableHead className="w-[161px] whitespace-nowrap max-lg:hidden">追踪</TableHead></TableRow></TableHeader>
              <TableBody>
                {query.data.items.map((item) => {
                  const code = resultCode(item.result);
                  const outcome = describeAuditOutcome(item.action, item.result, (s) => maskSensitiveText(s, masked));
                  const originTitle = maskSensitiveText(originOf(item).label, masked);
                  const targetTitle = item.target ? maskSensitiveText(resolveAuditTarget(item)?.label || item.target_name || item.target, masked) : undefined;
                  return (
                    <TableRow key={item.id} {...dataObject({ type: "audit", id: item.id })} onClick={() => openDetail(item)}>
                      <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums" title={date(item.created_at)}>{formatAuditTime(item.created_at)}</TableCell>
                      <TableCell className="max-w-[201px]"><span className="block min-w-0" title={originTitle}><AuditOrigin item={item} /></span></TableCell>
                      <TableCell className="whitespace-nowrap">{maskSensitiveText(item.action_label, masked)}</TableCell>
                      <TableCell className="max-w-[221px]"><span className="block min-w-0" title={targetTitle}><AuditTarget item={item} fallback="—" /></span></TableCell>
                      <TableCell className="whitespace-nowrap">{code === "ok" ? <span className="text-meta text-[var(--weir-ink-2)]">{outcome}</span> : <Badge variant="soft" tone={resultTones[code] ?? "neutral"}>{outcome}</Badge>}</TableCell>
                      <TableCell className="whitespace-nowrap">{restarted(item) ? <Badge variant="soft" tone="warn">重启了内核</Badge> : <span className="text-meta text-[var(--weir-ink-3)]">—</span>}</TableCell>
                      <TableCell className="max-lg:hidden w-[161px] whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums" onClick={(e) => e.stopPropagation()}>
                        {item.trace_id ? (
                          <span className="inline-flex items-center gap-[var(--weir-gap-5)]">
                            <TextLink
                              className="whitespace-nowrap"
                              render={
                                <a
                                  href={`#trace-${item.id}`}
                                  onClick={(e) => {
                                    e.preventDefault();
                                    setTraceItem(item);
                                  }}
                                />
                              }
                            >
                              {shortTraceId(item.trace_id)}
                            </TextLink>
                            <CopyButton size="icon-xs" variant="ghost" value={item.trace_id} aria-label="复制 trace ID" />
                          </span>
                        ) : (
                          <span className="text-meta text-[var(--weir-ink-3)]">—</span>
                        )}
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
          <Pager
            variant="inline"
            page={page}
            pageSize={20}
            total={query.data?.total}
            busy={query.isFetching}
            onPage={setPage}
          />
      </Card>
      <Dialog open={!!detailId && (!!detail || one.isFetched)} onOpenChange={(v) => !v && closeDetail()}>
        <DialogContent>
          <DialogTitle>审计记录 #{detail?.id ?? detailId}</DialogTitle>
          <DialogDescription>此记录描述操作请求的结果；异步任务是否生效须查看执行回执。</DialogDescription>
          {!detail && (one.error ? <State error={one.error} onRetry={() => one.refetch()} /> : <State empty="没有这条记录" detail="编号不存在，或已超出保留期。" />)}
          {detail && (() => {
            const desc = describeResult(detail.result, (s) => maskSensitiveText(s, masked));
            return (
              <div className="stack">
                <div className="detail-grid">
                  <div>
                    <span>操作</span>
                    <strong>{maskSensitiveText(detail.action_label, masked)}</strong>
                  </div>
                  <div>
                    <span>结果</span>
                    <strong>{[desc.label, ...desc.extras].join(" · ")}</strong>
                  </div>
                  <div>
                    <span>发起方</span>
                    <strong>{originText[originOf(detail).kind]}</strong>
                  </div>
                  <div>
                    <span>{originOf(detail).kind === "dsh-confirmed" ? "确认人" : "操作者"}</span>
                    <strong
                      className="block min-w-0 truncate whitespace-nowrap"
                      title={detail.actor ? maskSensitiveText(detail.actor_name, masked) : undefined}
                    >
                      {detail.actor ? <ObjectLink to={{ type: "user", id: detail.actor, name: maskSensitiveText(detail.actor_name, masked) }} /> : "无"}
                    </strong>
                  </div>
                  <div>
                    <span>来源 IP</span>
                    <strong className="truncate whitespace-nowrap" title={formatDisplayIP(detail.ip, masked)}>{formatDisplayIP(detail.ip, masked)}</strong>
                  </div>
                  <div>
                    <span>目标</span>
                    <strong
                      className="block min-w-0 truncate whitespace-nowrap"
                      title={detail.target ? maskSensitiveText(resolveAuditTarget(detail)?.label || detail.target_name || detail.target, masked) : undefined}
                    >
                      {detail.target ? <AuditTarget item={detail} /> : "未指定"}
                    </strong>
                  </div>
                  <div>
                    <span>时间</span>
                    <strong>{date(detail.created_at)}</strong>
                  </div>
                </div>
                <Collapsible title="原始记录">
                  <CodeBlock className="whitespace-pre-wrap break-all text-meta">{`操作代码 ${detail.action}\n结果原文 ${detail.result ? maskSensitiveText(detail.result, masked) : "未记录"}\n目标代码 ${detail.target ? maskSensitiveText(detail.target, masked) : "未指定"}\n关联编号 ${detail.trace_id || "旧记录未保存"}`}</CodeBlock>
                </Collapsible>
              </div>
            );
          })()}
        </DialogContent>
      </Dialog>
      <TraceSheet
        open={traceItem !== null}
        onOpenChange={(open) => {
          if (!open) setTraceItem(null);
        }}
        title={traceItem ? `审计记录 #${traceItem.id} · trace` : "trace 详情"}
        description={traceItem ? `${date(traceItem.created_at)} · ${maskSensitiveText(traceItem.action_label, masked)}` : undefined}
        footer={
          <div className="flex w-full flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
            <Button type="button" variant="outline" render={<Link to="/ops/observe" onClick={() => setTraceItem(null)} />}>
              前往运行观测
            </Button>
            <Button type="button" onClick={() => setTraceItem(null)}>关闭</Button>
          </div>
        }
      >
        {traceItem && (
          <div className="stack gap-[var(--weir-space-3)]">
            {traceItem.trace_id ? (
              <CopyField label="Trace ID" value={traceItem.trace_id} />
            ) : (
              <p className="m-0 text-meta text-[var(--weir-ink-3)]">该记录未保存 trace_id。</p>
            )}
            <dl className="m-0 grid grid-cols-1 gap-[var(--weir-space-3)] sm:grid-cols-2">
              <div className="grid min-w-0 gap-[var(--weir-space-1)]">
                <dt className="text-meta text-[var(--weir-ink-3)]">操作</dt>
                <dd className="m-0 min-w-0 text-body font-medium">{maskSensitiveText(traceItem.action_label, masked)}</dd>
              </div>
              <div className="grid min-w-0 gap-[var(--weir-space-1)]">
                <dt className="text-meta text-[var(--weir-ink-3)]">结果</dt>
                <dd className="m-0 min-w-0 text-body font-medium">{describeAuditOutcome(traceItem.action, traceItem.result, (s) => maskSensitiveText(s, masked))}</dd>
              </div>
              <div className="grid min-w-0 gap-[var(--weir-space-1)]">
                <dt className="text-meta text-[var(--weir-ink-3)]">操作者</dt>
                <dd className="m-0 min-w-0 text-body font-medium">
                  <span
                    className="block min-w-0 truncate whitespace-nowrap"
                    title={maskSensitiveText(originOf(traceItem).label, masked)}
                  >
                    <AuditOrigin item={traceItem} />
                  </span>
                </dd>
              </div>
              <div className="grid min-w-0 gap-[var(--weir-space-1)]">
                <dt className="text-meta text-[var(--weir-ink-3)]">目标</dt>
                <dd className="m-0 min-w-0 text-body font-medium">
                  <span
                    className="block min-w-0 truncate whitespace-nowrap"
                    title={traceItem.target ? maskSensitiveText(traceItem.target_name || traceItem.target, masked) : undefined}
                  >
                    {traceItem.target ? <AuditTarget item={traceItem} /> : "未指定"}
                  </span>
                </dd>
              </div>
            </dl>
          </div>
        )}
      </TraceSheet>
    </div>
  );
}

// AuditOrigin：区分 dsh 起草（经管理员确认 / 自动执行）、管理员本人与系统任务
function AuditOrigin({ item }: { item: Audit }) {
  const { masked } = usePrivacy();
  const origin = originOf(item);
  const label = maskSensitiveText(origin.label, masked);
  if (origin.kind === "dsh-confirmed" || origin.kind === "dsh-auto") {
    return (
      <Badge variant="soft" tone={origin.kind === "dsh-auto" ? "warn" : "info"}>
        {item.actor > 0 ? <ObjectLink className="block max-w-full truncate" to={{ type: "user", id: item.actor, name: label }}><span className="block truncate">{label}</span></ObjectLink> : <span className="truncate">{label}</span>}
      </Badge>
    );
  }
  if (origin.kind === "system") return <span className="block truncate text-[var(--weir-ink-3)]">系统</span>;
  return item.actor > 0 ? <ObjectLink className="block max-w-full truncate" to={{ type: "user", id: item.actor, name: label }}><span className="block truncate">{label}</span></ObjectLink> : <span className="block truncate">{label}</span>;
}

// AuditTarget：显示对象名称；支持「类型:编号」对象链接与前端映射（如登录用户、全局公告）。
function AuditTarget({ item, fallback }: { item: Audit; fallback?: string }) {
  const { masked } = usePrivacy();
  const ref = parseTarget(item.target);
  if (ref) {
    const name = maskSensitiveText(item.target_name, masked);
    return <ObjectLink className="block max-w-full truncate" to={{ ...ref, name }}><span className="block truncate">{name}</span></ObjectLink>;
  }
  const resolved = resolveAuditTarget(item);
  if (resolved) {
    const label = maskSensitiveText(resolved.label, masked);
    if (resolved.objectRef) {
      return <ObjectLink className="block max-w-full truncate" to={{ ...resolved.objectRef, name: label }}><span className="block truncate">{label}</span></ObjectLink>;
    }
    if (resolved.href) {
      return <TextLink className="block max-w-full truncate" render={<Link to={resolved.href} onClick={(e) => e.stopPropagation()} />}><span className="block truncate">{label}</span></TextLink>;
    }
    return <span className="block truncate">{label}</span>;
  }
  if (item.target_name) return <span className={fallback ? "block truncate text-[var(--weir-ink-3)]" : "block truncate"}>{maskSensitiveText(item.target_name, masked)}</span>;
  return <span className="block truncate text-[var(--weir-ink-3)]">{fallback ?? "未指定"}</span>;
}

// 只有审计里明确写了重启内核的操作才算「对内核有影响」；其余写 —，不猜。
function restarted(a: Audit) {
  return a.action === "gate.kernel.restart" || a.action.endsWith(".restart") || /restart|重启/.test(a.result);
}

type AuditSummary = { from: string; to: string; today: { human: number; automatic: number; failed: number; restarts: number }; buckets: { at: string; total: number; restarts: number }[] };

function formatHeatAxis(iso: string, days: number): string {
  const d = new Date(iso);
  if (!Number.isFinite(d.getTime())) return "未知";
  const hhmm = d.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
  if (days <= 1) return hhmm;
  return `${d.getMonth() + 1}/${d.getDate()} ${hhmm}`;
}

function AuditHeat({ summary, days }: { summary: AuditSummary; days: number }) {
  const max = Math.max(1, ...summary.buckets.map(c => c.total));
  const total = summary.buckets.reduce((sum, c) => sum + c.total, 0);
  const restarts = summary.buckets.reduce((sum, c) => sum + c.restarts, 0);
  const busiest = summary.buckets.reduce<AuditSummary["buckets"][number] | null>((top, c) => c.total > (top?.total ?? 0) ? c : top, null);
  const midMs = (Date.parse(summary.from) + Date.parse(summary.to)) / 2;
  const midLabel = Number.isFinite(midMs) ? formatHeatAxis(new Date(midMs).toISOString(), days) : "";
  const minHeatWidth = summary.buckets.length > 48 ? `${summary.buckets.length * 5}px` : undefined;
  return <>
    <p className="weir-sum m-0 mb-[var(--weir-gap-7)] text-meta tabular-nums">
      <span>共 <b>{total}</b> 次操作</span>
      {busiest && busiest.total > 0 && <span title={date(busiest.at)}>最多在 {formatHeatAxis(busiest.at, days)}：<b>{busiest.total}</b> 次</span>}
      <span>重启内核 <b>{restarts}</b> 次</span>
    </p>
    <div className="overflow-x-auto pb-[var(--weir-gap-5)] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
      <div
        className="weir-heat w-full"
        style={{ gridTemplateColumns: `repeat(${summary.buckets.length}, minmax(0, 1fr))`, minWidth: minHeatWidth }}
        role="img"
        aria-label={`最近 ${days} 天的完整操作分布`}
      >
        {summary.buckets.map(c => <i key={c.at} title={`${date(c.at)} · ${c.total} 次操作 · ${c.restarts} 次重启`} data-restart={c.restarts > 0 || undefined} style={c.restarts > 0 ? undefined : { opacity: c.total ? 0.37 + c.total / max * 0.63 : undefined }} data-on={c.total ? "" : undefined} />)}
      </div>
    </div>
    <div className="mt-[var(--weir-gap-5)] flex justify-between text-fine text-[var(--weir-ink-3)] tabular-nums">
      <span title={date(summary.from)}>{formatHeatAxis(summary.from, days)}</span>
      {midLabel && <span className="max-sm:hidden">{midLabel}</span>}
      <span title={date(summary.to)}>{formatHeatAxis(summary.to, days)}</span>
    </div>
  </>;
}

// 结果可能带附加信息（如「ok chains=0」）：标签看第一个词，完整内容在详情里。
function resultCode(result: string) {
  return result.split(" ")[0];
}

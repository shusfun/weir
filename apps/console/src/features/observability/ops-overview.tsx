// 运行观测「AI 判断与费用」分区：草稿分栏（待确认 / 已拦下 / 已生效），当前草稿展开成卡片与五步流程；右边是 Laya 最近的判断，正常的折叠。
// 决策统一复用 draft-confirm 的 decideDraft 并刷新全局缓存；大字结论 hero 已升至运行观测页顶层。
import { useState } from "react";
import type { ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Badge, Button, Card, CardContent, CopyButton, DotRing, FlowBoard, InsetRow, InsetRows, PageState, SectionHeader, Segmented, useToast } from "@weir/ui";
import { ApiError, api, translateErrorCode } from "../../api";
import { useLiveRefetch, useQuery } from "../../lib/query";
import { State } from "../../components/feedback";
import type { Gate } from "../../lib/core";
import { date } from "../../lib/models";
import {
  OpsRecordsCorruptNotice,
  fetchOpsRecords,
  formatOpsOrigin,
  type OpsRecord,
} from "../ai/ops-records";
import { DraftsUnreadableNotice, confidenceText, decideDraft, draftOriginLabel, isInteractiveDraftOrigin, reopenDrafts, resolveDraftOrigin, useDrafts, type Draft } from "../../components/draft-confirm";

type Observation = { id: string; point: string; resource: string; created_at: string; verdict?: { outcome: string; confidence: number; code?: string }; external_data_not_instructions: { text: string } };
type Column = "pending" | "blocked" | "applied";

export const observationPointLabels: Record<string, string> = {
  security: "安全",
  "subscription.health": "订阅源健康",
  "node.test": "节点实测",
  "gate.kernel": "VPS 与内核",
  "gate.direct": "VPS 直连路径",
  "edge.bucket": "CF 优选网络桶",
  "kernel.release": "内核更新说明",
  "content.spam": "内容审核",
};

export function useObserveGates(enabled = true) {
  const refetchInterval = useLiveRefetch(30_000, 120_000);
  return useQuery({
    queryKey: ["observe-gates"],
    enabled,
    refetchInterval,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
    queryFn: async ({ signal }) => ((await api("/admin/gates", "GET", undefined, { signal })).items ?? []) as Gate[],
  });
}

// 卡片里的一行（稿子 .v-set）：左边标题加一行等宽小字，右边状态
export function SetRow({ title, description, end, id }: { title: ReactNode; description?: ReactNode; end?: ReactNode; id?: string }) {
  return (
    <InsetRow className="weir-observe-row" id={id} tabIndex={id ? -1 : undefined}>
      <div className="min-w-0 flex-1"><b className="block min-w-0" title={typeof title === "string" ? title : undefined}>{title}</b>{description && <div className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-2)]">{description}</div>}</div>
      {end}
    </InsetRow>
  );
}

const shortTime = (v?: string) => (v ? new Date(v).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false }) : "未知");
const isForbiddenError = (err: unknown) => err instanceof ApiError && err.status === 403;
const shortDraftTrace = (traceId?: string | null) => {
  const raw = (traceId ?? "").trim();
  if (!raw) return "";
  const body = raw.replace(/^trace[-_:]/i, "");
  return (body || raw).slice(0, 8);
};

function DraftCard({ d, record, gateName }: { d: Draft; record?: OpsRecord; gateName?: string }) {
  const client = useQueryClient();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function decide(apply: boolean) {
    setBusy(true);
    setError("");
    try {
      await decideDraft(client, d.id, apply);
      toast(apply ? "草稿已提交执行" : "已驳回草稿", { tone: apply ? "ok" : "info" });
    } catch (e) {
      setError(e instanceof Error ? e.message : "操作失败");
    } finally {
      setBusy(false);
    }
  }
  const step = d.steps?.[0];
  const origin = resolveDraftOrigin(d);
  const showLayaStages = !isInteractiveDraftOrigin(origin);
  const rawTraceId = (d.trace_id || record?.trace_id || "").trim();
  const traceShort = shortDraftTrace(rawTraceId);
  return (
    <Card className="weir-draft-card">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 font-[family-name:var(--weir-mono)] text-meta text-[var(--weir-ink-3)]">
            <span>{record?.gate ?? gateName ?? "未知 VPS"}</span>
            <span aria-hidden>·</span>
            <span>{shortTime(d.created_at)}</span>
            <span aria-hidden>·</span>
            <span className="inline-flex items-center gap-1">
              <span>trace {traceShort || "未知"}</span>
              {rawTraceId && (
                <CopyButton
                  size="icon-xs"
                  variant="ghost"
                  value={rawTraceId}
                  aria-label="复制 trace ID"
                />
              )}
            </span>
          </div>
          <div className="mt-[var(--weir-gap-5)] text-title3 font-bold leading-[29px]">{step?.title ?? "草稿"}</div>
        </div>
        <Badge variant="soft" tone="info">待你确认</Badge>
      </div>
      <p className="mt-[var(--weir-gap-13)] mb-0 text-lead text-[var(--weir-ink-2)]">{d.explain || "没有说明"}</p>
      <FlowBoard
        className="mt-[var(--weir-gap-25)]"
        label="草稿步骤"
        steps={
          showLayaStages
            ? [
                { label: "Laya 判断", value: confidenceText(d) ?? "未知", status: d.confidence ? "complete" : "unknown" },
                { label: "dsh 起草", value: draftOriginLabel(d), status: "complete" },
                { label: "你确认", value: "现在", status: "current" },
                { label: "Laya 复判", value: "执行前", status: "upcoming" },
                { label: "执行与复测", value: "变差就回退", status: "upcoming" },
              ]
            : [
                { label: draftOriginLabel(d), value: "已起草", status: "complete" },
                { label: "你确认", value: "现在", status: "current" },
                { label: "执行与复测", value: "变差就回退", status: "upcoming" },
              ]
        }
      />
      {error && <p className="mt-[var(--weir-gap-13)] mb-0 text-meta text-[var(--weir-bad-ink)]">{error}</p>}
      <div className="mt-[var(--weir-gap-25)] flex flex-wrap items-center justify-between gap-[var(--weir-space-3)]">
        <div className="flex gap-[var(--weir-gap-5)]">
          <Button variant="ghost" className="whitespace-nowrap" onClick={() => reopenDrafts(d.id)}>查看详情</Button>
          <Button variant="ghost" className="whitespace-nowrap" disabled={busy} onClick={() => void decide(false)}>驳回</Button>
        </div>
        <Button variant="destructive" className="whitespace-nowrap" disabled={busy} busy={busy} busyText="正在执行…" onClick={() => void decide(true)}>确认执行</Button>
      </div>
    </Card>
  );
}

export function OpsOverview() {
  const drafts = useDrafts();
  const recordsInterval = useLiveRefetch(15_000, 60_000);
  const obsInterval = useLiveRefetch(10_000, 60_000);
  const records = useQuery({ queryKey: ["ops-records"], queryFn: ({ signal }) => fetchOpsRecords(signal), refetchInterval: recordsInterval });
  const observations = useQuery({ queryKey: ["observe-observations", ""], queryFn: async () => (await api("/admin/workers/observations")).items as Observation[], refetchInterval: obsInterval });
  const gates = useObserveGates();
  const [column, setColumn] = useState<Column>("pending");
  const pending = drafts.data?.drafts ?? [];
  const unreadableDrafts = drafts.data?.unreadableCount ?? 0;
  const recordList = records.data?.items ?? [];
  const blocked = recordList.filter((r) => r.status === "blocked" || r.status === "rolled_back");
  const applied = recordList.filter((r) => r.status === "applied");
  const pendingLabel = drafts.data ? `待确认 ${pending.length}` : "待确认 未知";
  const blockedLabel = records.data ? `已拦下 ${blocked.length}` : "已拦下 未知";
  const appliedLabel = records.data ? `已生效 ${applied.length}` : "已生效 未知";
  const today = (observations.data ?? []).filter((o) => new Date(o.created_at).toDateString() === new Date().toDateString());
  const needed = today.filter((o) => o.verdict?.outcome === "needed");
  const normal = (observations.data ?? []).filter((o) => o.verdict?.outcome === "not_needed");
  const nonNormal = (observations.data ?? []).filter((o) => o.verdict?.outcome !== "not_needed");
  const shown = nonNormal.slice(0, 4);
  const hasMoreObservations = (observations.data ?? []).length > shown.length && (normal.length > 0 || nonNormal.length > shown.length);
  const sectionTitle = drafts.isPending || pending.length === 0 ? "草稿与判断" : `${pending.length} 份草稿等你确认`;
  const lead = observations.isPending ? "正在读取 Laya 的判断…" : observations.error ? "Laya 的判断读取失败，结果未知。" : `今天共采集 ${today.length} 条观测，其中 ${needed.length} 条需要处理。`;
  const recordOf = (d: Draft) => recordList.find((r) => r.draft_id === d.id);
  const stack = column === "pending" ? [] : (column === "blocked" ? blocked : applied).slice(0, 5);
  const draftRingDone: number | null = drafts.isError
    ? null
    : drafts.isPending
      ? null
      : pending.length > 0
        ? 3
        : records.isError || records.isPending
          ? null
          : applied.length > 0
            ? 5
            : blocked.length > 0
              ? 4
              : 0;
  const draftsForbidden = isForbiddenError(drafts.error);
  const recordsForbidden = isForbiddenError(records.error);
  const observationsForbidden = isForbiddenError(observations.error);
  const draftRingLabel = draftsForbidden
    ? "无权限"
    : drafts.isError
      ? "读取失败"
      : drafts.isPending
        ? "读取中"
        : pending.length > 0
          ? "等你确认"
          : recordsForbidden
            ? "无权限"
            : records.isError
              ? "读取失败"
              : records.isPending
                ? "读取中"
                : applied.length > 0
                  ? "已生效"
                  : blocked.length > 0
                    ? "已拦下"
                    : "暂无待确认";
  return (
    <>
      <section className="grid items-center gap-[var(--weir-gap-29)] lg:grid-cols-[minmax(0,1fr)_auto]" aria-label="草稿处理进度">
        <SectionHeader flush title={sectionTitle} description={lead} />
        <DotRing
          size={203}
          done={draftRingDone}
          total={5}
          caption="流程阶段（共 5 步）"
          label={draftRingLabel}
          className="shrink-0 max-sm:mx-auto"
        />
      </section>
      <section className="weir-observe-columns items-start">
        <div id="drafts-section">
          <SectionHeader title="草稿" actions={<Segmented aria-label="草稿状态" value={column} onValueChange={setColumn} options={[["pending", pendingLabel], ["blocked", blockedLabel], ["applied", appliedLabel]]} />} />
          <div className="stack min-w-0">
            <DraftsUnreadableNotice count={unreadableDrafts} />
            {records.data && <OpsRecordsCorruptNotice corruptCount={records.data.corrupt_count} />}
            {column === "pending" ? (
              <>
                {draftsForbidden ? (
                  <PageState kind="forbidden" title="无权查看待确认草稿" detail="需要管理员权限才能查看待确认草稿。" />
                ) : drafts.isPending || drafts.error ? <State loading={drafts.isPending} error={drafts.error} onRetry={() => void drafts.refetch()} /> : pending.length === 0 ? <State empty="没有待确认的草稿" detail="Laya 判断需要处理时会自动交给 dsh 起草。" /> : (
                  <div className="weir-draft-stack" data-count={Math.min(3, pending.length)}>
                    {pending.slice(1, 3).reverse().map((d, i) => (
                      <div key={d.id} className="weir-draft-peek" data-depth={i}>
                        <span>{d.steps?.[0]?.title ?? d.explain}</span><span>待确认</span>
                      </div>
                    ))}
                    <DraftCard d={pending[0]} record={recordOf(pending[0])} gateName={gates.data?.find((g) => g.id === pending[0].gate_id)?.name} />
                  </div>
                )}
                {recordsForbidden ? (
                  <PageState kind="forbidden" title="无权查看草稿记录" detail="需要管理员权限才能查看草稿执行记录。" />
                ) : records.error && <State error={records.error} onRetry={() => void records.refetch()} />}
              </>
            ) : recordsForbidden ? (
              <PageState kind="forbidden" title="无权查看草稿记录" detail="需要管理员权限才能查看草稿执行记录。" />
            ) : records.isPending || records.error ? (
              <State loading={records.isPending} error={records.error} onRetry={() => void records.refetch()} />
            ) : stack.length === 0 ? <State empty={column === "blocked" ? "没有被拦下的草稿" : "最近没有生效的草稿"} /> : (
              <Card variant="inset" className="overflow-hidden"><CardContent><InsetRows>

                  {stack.map((r) => (
                    <SetRow key={r.id} title={translateErrorCode(r.reason || "") || formatOpsOrigin(r.origin) || "自动运维"} description={`${shortTime(r.created_at)} · ${r.gate} · trace ${r.trace_id.slice(0, 8)}`} end={<Badge variant="soft" tone={r.status === "applied" ? "ok" : "warn"} className="shrink-0 whitespace-nowrap">{r.status === "applied" ? "已生效" : r.status === "rolled_back" ? "已回退" : "执行前被拦下"}</Badge>} />
                  ))}

              </InsetRows></CardContent></Card>
            )}
          </div>
        </div>
        <div>
          <SectionHeader title="Laya 的判断" actions={normal.length > 0 ? <span className="text-meta text-[var(--weir-ink-3)] tabular-nums">正常的已折叠 {normal.length} 条</span> : undefined} />
          {observationsForbidden ? (
            <PageState kind="forbidden" title="无权查看 Laya 判断" detail="需要管理员权限才能查看 Laya 观测判断。" />
          ) : observations.isPending || observations.error ? <State loading={observations.isPending} error={observations.error} onRetry={() => void observations.refetch()} /> : (
            <Card variant="inset" className="overflow-hidden"><CardContent><InsetRows>

                {shown.length === 0 && <SetRow title="最近没有需要处理的观测" description={normal.length > 0 ? `${normal.length} 条正常判断已折叠` : "尚无异常判断"} />}
                {shown.map((o) => {
                  const pointLabel = observationPointLabels[o.point] ?? "观察点";
                  const summary = translateErrorCode(o.verdict?.code || "") || o.resource || pointLabel;
                  return (
                    <SetRow key={o.id} title={`${pointLabel} · ${summary}`} description={`${shortTime(o.created_at)} · ${o.resource || "未知"}`} end={o.verdict?.outcome === "needed" ? <Badge variant="soft" tone="info" className="shrink-0 whitespace-nowrap">需要处理</Badge> : <Badge variant="soft" tone="neutral" className="shrink-0 whitespace-nowrap border-dashed bg-transparent">未知</Badge>} />
                  );
                })}
                {hasMoreObservations && <InsetRow><a className="inline-flex items-center text-meta text-[var(--weir-accent-text)] no-underline active:opacity-60 touch:min-h-11" href="#observations">查看全部 {(observations.data ?? []).length} 条记录</a></InsetRow>}

            </InsetRows></CardContent></Card>
          )}
        </div>
      </section>
      <p className="m-0 text-meta text-[var(--weir-ink-3)]">数据更新于 {observations.dataUpdatedAt ? date(new Date(observations.dataUpdatedAt).toISOString()) : "未知"}</p>
    </>
  );
}

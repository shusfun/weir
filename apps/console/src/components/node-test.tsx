import { useEffect, useState } from "react";
// 任务轮询需即时响应 job_not_found 等终态错误，直连 TanStack Query 不经过 120 秒暂态宽限期。
import { useQuery as useStrictQuery } from "@tanstack/react-query";
import { Badge, Button, JobLine, StatusLamp } from "@weir/ui";
import { FlaskConical, Gauge } from "lucide-react";
import { api, ApiError } from "../api";
import { queryClient } from "../lib/query";
import { fetchJob, isJobGone, jobKey, jobRefetch, jobRetry, jobGoneText, type Job } from "../lib/jobs";
import { getCandidateStateMeta, summarizeProbeWhy } from "../lib/edge-meta";
import { date, type EdgeCandidateState, type NodeEdgeCandidate, type SubscriptionCoverage } from "../lib/models";
import { isRelayNode, type Gate, type NodeItem, type NodeTest, type NodeTestCheck } from "../lib/core";
import { formatEdgeCandidateAddr, formatEdgeCandidateLabel, maskJob, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { ConcurrencyProbeDialog } from "./concurrency-probe-dialog";
import { nodeTitle } from "./node-summary";
import { ProbeLocation } from "./probe-location";

export type EdgeCandidateSummary = {
  total: number;
  active_count: number;
  shadow_count: number;
  counts?: Partial<Record<EdgeCandidateState, number>>;
};

export type NodeEdgeCandidatesResponse = {
  edge_pool_id: number | null;
  edge_pool_name: string;
  total: number;
  filtered_total: number;
  counts: Partial<Record<EdgeCandidateState, number>>;
  limit: number;
  offset: number;
  edge_candidates: NodeEdgeCandidate[];
};

export type NodeWithEdge = NodeItem & {
  edge_mode?: "off" | "edge" | "edge+direct";
  edge_pool_id?: number | null;
  edge_pool_name?: string;
  edge_direct_warning?: string;
  edge_summary?: EdgeCandidateSummary | null;
  probe_bps?: number | null;
  probe_why?: string;
  subscription_coverage?: SubscriptionCoverage | null;
};

export function useNodeEdgeCandidates(
  nodeId: number | null | undefined,
  params?: { state?: EdgeCandidateState; has_probe?: boolean; limit?: number; offset?: number },
  options?: { enabled?: boolean },
) {
  const state = params?.state;
  const hasProbe = Boolean(params?.has_probe);
  const limit = params?.limit ?? 50;
  const offset = params?.offset ?? 0;
  const enabled = Boolean(nodeId && nodeId > 0) && (options?.enabled ?? true);
  return useStrictQuery<NodeEdgeCandidatesResponse>({
    queryKey: ["node-edge-candidates", nodeId ?? 0, state ?? "all", hasProbe ? 1 : 0, limit, offset],
    enabled,
    queryFn: () => {
      const qs = new URLSearchParams();
      if (state) qs.set("state", state);
      if (hasProbe) qs.set("has_probe", "1");
      qs.set("limit", String(limit));
      qs.set("offset", String(offset));
      return api(`/admin/nodes/${nodeId}/edge-candidates?${qs.toString()}`) as Promise<NodeEdgeCandidatesResponse>;
    },
  });
}

export type NodeTestWithEdge = NodeTest & {
  probe_bps?: number | null;
  edge_results?: Record<string, NodeTest & { probe_bps?: number | null }>;
};

export interface NodeTestRunOptions {
  candidate_code?: string;
  include_edge?: boolean;
}

type TestScope = "direct" | "all" | string;

type RequestState = {
  submitting?: boolean;
  jobId?: string;
  startedAt?: number;
  error?: string;
  scope?: TestScope;
};

interface TestJobPayload {
  test?: NodeTestWithEdge;
  edge_results?: Record<string, NodeTest>;
}

function extractTestPayload(raw: unknown): { main?: NodeTestWithEdge; edgeMap?: Record<string, NodeTest> } {
  if (!raw || typeof raw !== "object") return {};
  const obj = raw as Record<string, unknown>;
  const body = (obj.body && typeof obj.body === "object" ? obj.body : obj) as TestJobPayload & Partial<NodeTestWithEdge>;
  const main: NodeTestWithEdge | undefined = body.test
    ? body.test
    : typeof body.status === "string" && body.tcp && body.udp
      ? (body as NodeTestWithEdge)
      : undefined;
  const edgeMap = body.edge_results ?? main?.edge_results;
  return { main, edgeMap };
}

export function useNodeTest(n: NodeItem, gateID: number) {
  const [local, setLocal] = useState<RequestState>({});
  const [edgeCache, setEdgeCache] = useState<Record<string, NodeTest>>({});

  useEffect(() => {
    setLocal({});
    setEdgeCache({});
  }, [n.id]);

  const running = n.test?.status === "running" ? n.test : undefined;
  const id =
    running && (!local.jobId || (running.job_id !== local.jobId && Date.parse(running.at) > (local.startedAt ?? 0)))
      ? running.job_id
      : local.jobId;
  const job = useStrictQuery<Job>({
    queryKey: jobKey(id ?? null),
    queryFn: () => fetchJob(id!),
    enabled: !!id,
    refetchInterval: jobRefetch,
    retry: jobRetry,
  });
  const status = job.data?.status;

  useEffect(() => {
    if ((status && status !== "running") || isJobGone(job.error)) {
      const { main, edgeMap } = extractTestPayload(job.data?.result);
      if (edgeMap && Object.keys(edgeMap).length > 0) {
        setEdgeCache((prev) => ({ ...prev, ...edgeMap }));
      } else if (local.scope && local.scope !== "direct" && local.scope !== "all" && main) {
        // 单入口测试只回落写入对应 entry_id，绝不污染主节点直连结果。
        setEdgeCache((prev) => ({ ...prev, [local.scope as string]: main }));
      }
      void queryClient.invalidateQueries({ queryKey: ["nodes"] });
      void queryClient.invalidateQueries({ queryKey: ["node"] });
      void queryClient.invalidateQueries({ queryKey: ["node-edge-candidates", n.id] });
    }
  }, [id, status, job.error, job.data?.result, local.scope, n.id]);

  const { main: completedMain, edgeMap: completedEdgeMap } = extractTestPayload(job.data?.result);
  const isSingleEntryScope = !!local.scope && local.scope !== "direct" && local.scope !== "all";
  const result =
    isSingleEntryScope
      ? n.test
      : n.test && n.test.status !== "running" && (!completedMain || n.test.job_id === id || Date.parse(n.test.at) >= Date.parse(completedMain.at))
        ? n.test
        : completedMain ?? n.test;

  const nodeTestEdgeMap = (n.test as NodeTestWithEdge | undefined)?.edge_results;
  const edgeResults: Record<string, NodeTest> = {
    ...(nodeTestEdgeMap ?? {}),
    ...edgeCache,
    ...(completedEdgeMap ?? {}),
  };

  const lost = isJobGone(job.error);
  const busy = !!local.submitting || (!lost && !!id && (!job.data || status === "running"));
  const activeScope: TestScope | null = busy ? local.scope ?? "direct" : null;
  const busyEntryId = activeScope && activeScope !== "direct" && activeScope !== "all" ? activeScope : null;
  const directBusy = busy && (activeScope === "direct" || activeScope === "all");

  const jobFailedError = status === "failed" ? (job.data?.error?.trim() || "实测失败") : "";
  const error =
    (job.data?.result && status !== "failed" ? "" : local.error) ||
    (lost ? jobGoneText : job.error instanceof Error ? job.error.message : "") ||
    (status === "cancelled" ? "测试已取消" : "") ||
    jobFailedError;
  const directError = !local.scope || local.scope === "direct" || local.scope === "all" ? error : "";
  const edgeError = local.scope && local.scope !== "direct" ? error : "";

  const run = async (opts?: NodeTestRunOptions) => {
    if (busy || local.submitting) return;
    const scope: TestScope = opts?.candidate_code ? opts.candidate_code : opts?.include_edge ? "all" : "direct";
    setLocal({ submitting: true, error: "", scope });
    const body: { gate_id: number; candidate_code?: string; include_edge?: boolean } = {
      gate_id: gateID,
      ...(opts?.candidate_code ? { candidate_code: opts.candidate_code } : {}),
      ...(opts?.include_edge ? { include_edge: true } : {}),
    };
    try {
      const res = await api(`/admin/nodes/${n.id}/test`, "POST", body, {
        onJob: (j) => setLocal({ submitting: false, jobId: j.id, startedAt: Date.parse(j.started_at), scope }),
      });
      const { main, edgeMap } = extractTestPayload(res);
      if (edgeMap && Object.keys(edgeMap).length > 0) {
        setEdgeCache((prev) => ({ ...prev, ...edgeMap }));
      } else if (opts?.candidate_code && main) {
        setEdgeCache((prev) => ({ ...prev, [opts.candidate_code!]: main }));
      }
    } catch (e) {
      if (e instanceof ApiError && e.extra?.body) {
        const { main, edgeMap } = extractTestPayload(e.extra.body);
        if (edgeMap && Object.keys(edgeMap).length > 0) {
          setEdgeCache((prev) => ({ ...prev, ...edgeMap }));
        } else if (opts?.candidate_code && main) {
          setEdgeCache((prev) => ({ ...prev, [opts.candidate_code!]: main }));
        }
      }
      setLocal((old) => ({ ...old, error: e instanceof Error ? e.message : String(e) }));
    } finally {
      setLocal((old) => ({ ...old, submitting: false }));
      void queryClient.invalidateQueries({ queryKey: ["nodes"] });
      void queryClient.invalidateQueries({ queryKey: ["node"] });
      void queryClient.invalidateQueries({ queryKey: ["node-edge-candidates", n.id] });
    }
  };

  return {
    busy,
    directBusy,
    activeScope,
    busyEntryId,
    error,
    directError,
    edgeError,
    result,
    edgeResults,
    step: job.data?.step,
    job: job.data,
    run,
  };
}

const checkText = (c: NodeTestCheck) => ({ passed: "通过", failed: "失败", unknown: "未知", not_applicable: "不适用" })[c.status];

// nodeTestBlocked 返回现在不能实测的原因；VPS 数据还没取到时写「VPS 状态未知」，不当作离线。
export function nodeTestBlocked(node: NodeItem, gate?: Gate) {
  if (isRelayNode(node)) return "中转节点无公网入站，不单独实测";
  if (!node.enabled) return "节点已停用";
  if (!gate) return "VPS 状态未知";
  if (gate.status !== "active") return "VPS 已撤销";
  return gate.online ? "" : "VPS 离线";
}

export function NodeTestControl({ node, gate, detail = false }: { node: NodeItem; gate?: Gate; detail?: boolean }) {
  const [executionGate, setExecutionGate] = useState(0);
  const [concTarget, setConcTarget] = useState<{ code?: string; label?: string } | null>(null);
  const { masked } = usePrivacy();
  const t = useNodeTest(node, executionGate);
  const disabledReason = nodeTestBlocked(node, gate);
  const safeDisabledReason = maskSensitiveText(disabledReason, masked);
  const safeGateName = gate?.name ? maskSensitiveText(gate.name, masked) : "";
  const safeStep = maskSensitiveText(t.step || "", masked);
  const r = t.result;
  const edgeNode = node as NodeWithEdge;
  const hasEdge = !!edgeNode.edge_mode && edgeNode.edge_mode !== "off";
  const edgeCandsQ = useNodeEdgeCandidates(node.id, { limit: 50, offset: 0 }, { enabled: detail && hasEdge });
  const edgeCandidates = edgeCandsQ.data?.edge_candidates ?? [];
  const tone =
    t.error || r?.status === "failed"
      ? "text-[var(--weir-bad-ink)]"
      : r?.status === "passed"
        ? "text-[var(--weir-ok-ink)]"
        : "text-[var(--weir-ink-3)]";
  const detailDirectTone =
    t.directError || r?.status === "failed"
      ? "text-[var(--weir-bad-ink)]"
      : r?.status === "passed"
        ? "text-[var(--weir-ok-ink)]"
        : "text-[var(--weir-ink-3)]";
  const title = maskSensitiveText(nodeTitle(node), masked);

  if (!detail) {
    return (
      <>
      <div className="flex min-w-0 items-start gap-2">
        <div className="order-last flex items-center gap-0.5">
          <Button
            size="icon-sm"
            variant="ghost"
            busy={t.busy}
            busyText={`正在测试 ${title}`}
            disabled={!!disabledReason}
            title={safeDisabledReason || "实测节点"}
            aria-label={`实测节点 ${title}`}
            onClick={(e) => {
              e.stopPropagation();
              void t.run();
            }}
          >
            <FlaskConical />
          </Button>
          <Button
            size="icon-sm"
            variant="ghost"
            disabled={!!disabledReason}
            title={safeDisabledReason || "并发压测节点"}
            aria-label={`并发压测 ${title}`}
            onClick={(e) => {
              e.stopPropagation();
              setConcTarget({});
            }}
          >
            <Gauge />
          </Button>
        </div>
        <div className={"grid min-h-24 min-w-0 flex-1 content-center text-meta " + tone} role="status" aria-live="polite" aria-atomic="true">
          <span className="block truncate">
            {t.busy ? "正在实测…" : t.error ? "实测未完成" : !r ? "尚未实测" : r.status === "pending" ? "已保存 · 待实测" : r.status === "passed" ? "实测通过" : r.status === "failed" ? "实测失败" : "实测未知"}
            {!t.busy && r && ` · TCP ${checkText(r.tcp)} · UDP ${r.udp.status === "not_applicable" && r.udp.why ? r.udp.why : checkText(r.udp)}`}
          </span>
          <span className="block truncate text-[var(--weir-ink-3)]">
            {t.busy
              ? safeStep || "正在提交，等候中心任务"
              : r
                ? `${date(r.at)} · ${r.location === "gate" ? (r.execution_gate_id === gate?.id ? `在 ${safeGateName} 上实测` : "在其他 VPS 上实测") : r.location === "colocated" ? "同机实测，外部可达性未知" : "中心"}`
                : "点击图标测试真实连接"}
          </span>
          <span className="block h-12 overflow-y-auto whitespace-pre-wrap break-words text-[var(--weir-ink-3)]">
            {maskSensitiveText(t.error || r?.why || disabledReason || "使用短时内部凭据实测，不计用户用量或速度样本", masked)}
          </span>
        </div>
      </div>
      {concTarget && (
        <ConcurrencyProbeDialog
          targetKind="node"
          targetId={node.id}
          targetName={nodeTitle(node)}
          role="admin"
          gates={gate ? [gate] : []}
          candidateCode={concTarget.code}
          candidateLabel={concTarget.label}
          blockedReason={disabledReason}
          close={() => setConcTarget(null)}
        />
      )}
      </>
    );
  }

  return (
    <div className="stack w-full min-w-0">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <ProbeLocation value={executionGate} change={setExecutionGate} disabled={t.busy} />
        </div>
        <div className="flex flex-wrap items-center gap-1.5 pt-1">
          <Button
            size="sm"
            variant="outline"
            busy={t.busy && t.activeScope === "direct"}
            busyText="正在实测直连…"
            disabled={!!disabledReason || t.busy}
            title={safeDisabledReason || "仅实测直连回源"}
            onClick={() => void t.run()}
          >
            <FlaskConical />
            {hasEdge ? "直连实测" : "实测"}
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={!!disabledReason}
            title={safeDisabledReason || "复用临时内核多路并发压测此节点"}
            onClick={() => setConcTarget({})}
          >
            <Gauge />
            并发压测
          </Button>
          {hasEdge && (
            <Button
              size="sm"
              variant="outline"
              busy={t.busy && t.activeScope === "all"}
              busyText="正在全量实测…"
              disabled={!!disabledReason || t.busy}
              title={safeDisabledReason || "同时重测直连与全部 CF 优选池候选"}
              onClick={() => void t.run({ include_edge: true })}
            >
              全部重测
            </Button>
          )}
        </div>
      </div>

      {/* 直连段探测结论：单测 CF 入口时不覆盖此结论 */}
      <div
        className={"grid min-h-20 min-w-0 content-center rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta " + detailDirectTone}
        role="status"
        aria-live="polite"
        aria-atomic="true"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <strong className="text-[var(--weir-ink)]">{hasEdge ? "直连回源探测" : "实测结果"}</strong>
          <span className="font-[family-name:var(--weir-mono)] tabular-nums">
            {!t.directBusy && r?.tcp?.latency_ms != null && r.tcp.status === "passed" ? `${Math.round(r.tcp.latency_ms)} ms` : !t.directBusy && r ? "延迟未知" : null}
          </span>
        </div>
        <span className="block truncate">
          {t.directBusy ? "正在实测…" : t.directError ? "实测未完成" : !r ? "尚未实测" : r.status === "pending" ? "已保存 · 待实测" : r.status === "passed" ? "实测通过" : r.status === "failed" ? "实测失败" : "实测未知"}
          {!t.directBusy && r && ` · TCP ${checkText(r.tcp)} · UDP ${r.udp.status === "not_applicable" && r.udp.why ? r.udp.why : checkText(r.udp)}`}
        </span>
        <span className="block truncate text-[var(--weir-ink-3)]">
          {t.directBusy
            ? safeStep || "正在提交，等候中心任务"
            : r
              ? `${date(r.at)} · ${r.location === "gate" ? (r.execution_gate_id === gate?.id ? `在 ${safeGateName} 上实测` : "在其他 VPS 上实测") : r.location === "colocated" ? "同机实测，外部可达性未知" : "中心"}`
              : "点击右侧按钮测试真实连接"}
        </span>
        <span className="block max-h-12 overflow-y-auto whitespace-pre-wrap break-words text-[var(--weir-ink-3)]">
          {maskSensitiveText(t.directError || r?.why || disabledReason || "使用短时内部凭据实测，不计用户用量或速度样本", masked)}
        </span>
      </div>

      {/* CF 优选候选分段结果 */}
      {hasEdge && (edgeCandidates.length > 0 || Object.keys(t.edgeResults).length > 0 || !!t.edgeError) && (
        <div className="stack-tight rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] px-3 py-2 text-meta">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <strong className="text-[var(--weir-ink)]">CF 优选候选分段探测</strong>
            <small className="text-[var(--weir-ink-3)]">与直连探测相互独立</small>
          </div>
          {t.edgeError && <span className="text-[var(--weir-bad-ink)]">{maskSensitiveText(t.edgeError, masked)}</span>}
          {edgeCandidates.map((cand) => {
            const liveRes = t.edgeResults[cand.code];
            const st = liveRes?.status ?? cand.probe_status ?? null;
            const ms = liveRes?.tcp?.latency_ms ?? cand.probe_latency_ms;
            const entryTone = st === "passed" ? "ok" : st === "failed" ? "bad" : "neutral";
            const entryText = st === "passed" ? "通过" : st === "failed" ? "失败" : "未知";
            const stateMeta = getCandidateStateMeta(cand.state);
            const why = summarizeProbeWhy(liveRes?.why || cand.probe_why);
            const displayLabel = formatEdgeCandidateLabel(cand, masked);
            return (
              <div key={cand.code} className="grid gap-1 border-t border-[var(--weir-line-soft)] pt-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <span className="font-medium text-[var(--weir-ink)]">{displayLabel}</span>
                    <Badge variant="soft" tone={stateMeta.tone} className="ml-1.5">
                      {stateMeta.label}
                    </Badge>
                    <span className="ml-1.5 font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">{formatEdgeCandidateAddr(cand, masked)}</span>
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    <span className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-2)] tabular-nums">
                      {st === "passed" && typeof ms === "number" && Number.isFinite(ms) ? `${Math.round(ms)} ms` : "未知"}
                    </span>
                    <Badge variant="status" tone={entryTone}>
                      <StatusLamp size="sm" tone={t.busyEntryId === cand.code ? "active" : entryTone === "neutral" ? "unknown" : entryTone} />
                      {t.busyEntryId === cand.code ? "测速中" : entryText}
                    </Badge>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={!!disabledReason || t.busy}
                      busy={t.busyEntryId === cand.code}
                      busyText="测速中"
                      title={safeDisabledReason || `仅实测候选 ${displayLabel}`}
                      onClick={() => void t.run({ candidate_code: cand.code })}
                    >
                      <FlaskConical />
                      实测
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      disabled={!!disabledReason}
                      title={safeDisabledReason || `并发压测候选 ${displayLabel}`}
                      onClick={() => setConcTarget({ code: cand.code, label: displayLabel })}
                    >
                      <Gauge />
                      并发
                    </Button>
                  </div>
                </div>
                {why.short && (
                  <small
                    className={
                      "block truncate text-fine " +
                      (st === "failed" ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-ink-3)]")
                    }
                    title={maskSensitiveText(why.full, masked)}
                  >
                    {maskSensitiveText(why.short, masked)}
                  </small>
                )}
              </div>
            );
          })}
        </div>
      )}

      <JobLine job={maskJob(t.job, masked)} idle="尚未开始实测" note="内部测试不计用户用量" />
      {concTarget && (
        <ConcurrencyProbeDialog
          targetKind="node"
          targetId={node.id}
          targetName={nodeTitle(node)}
          role="admin"
          gates={gate ? [gate] : []}
          candidateCode={concTarget.code}
          candidateLabel={concTarget.label}
          blockedReason={disabledReason}
          close={() => setConcTarget(null)}
        />
      )}
    </div>
  );
}

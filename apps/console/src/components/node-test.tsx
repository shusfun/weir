import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Button, JobLine } from "@weir/ui";
import { FlaskConical } from "lucide-react";
import { api } from "../api";
import { queryClient } from "../lib/query";
import { fetchJob, isJobGone, jobKey, jobRefetch, jobRetry, jobGoneText, type Job } from "../lib/jobs";
import { date } from "../lib/models";
import { isRelayNode, type Gate, type NodeItem, type NodeTest, type NodeTestCheck } from "../lib/core";
import { nodeTitle } from "./node-summary";
import { ProbeLocation } from "./probe-location";

type RequestState = { submitting?: boolean; jobId?: string; startedAt?: number; error?: string };

export function useNodeTest(n: NodeItem, gateID: number) {
  const [local, setLocal] = useState<RequestState>({});
  const running = n.test?.status === "running" ? n.test : undefined;
  const id = running && (!local.jobId || running.job_id !== local.jobId && Date.parse(running.at) > (local.startedAt ?? 0)) ? running.job_id : local.jobId;
  const job = useQuery<Job>({ queryKey: jobKey(id ?? null), queryFn: () => fetchJob(id!), enabled: !!id, refetchInterval: jobRefetch, retry: jobRetry });
  const status = job.data?.status;
  useEffect(() => {
    if (status && status !== "running" || isJobGone(job.error)) {
      void queryClient.invalidateQueries({ queryKey: ["nodes"] });
      void queryClient.invalidateQueries({ queryKey: ["node"] });
    }
  }, [id, status, job.error]);
  const response = job.data?.result as { body?: { test?: NodeTest } } | undefined;
  const completed = response?.body?.test;
  const result = n.test && n.test.status !== "running" && (!completed || n.test.job_id === id || Date.parse(n.test.at) >= Date.parse(completed.at)) ? n.test : completed ?? n.test;
  const lost = isJobGone(job.error);
  const busy = !!local.submitting || (!lost && !!id && (!job.data || status === "running"));
  const error = (job.data?.result ? "" : local.error) || (lost ? jobGoneText : job.error instanceof Error ? job.error.message : "") || (status === "cancelled" ? "测试已取消" : "");
  const run = async () => {
    if (busy || local.submitting) return;
    setLocal({ submitting: true, error: "" });
    try {
      await api(`/admin/nodes/${n.id}/test`, "POST", { gate_id: gateID }, { onJob: (j) => setLocal({ submitting: false, jobId: j.id, startedAt: Date.parse(j.started_at) }) });
    } catch (e) {
      setLocal((old) => ({ ...old, error: e instanceof Error ? e.message : String(e) }));
    } finally {
      setLocal((old) => ({ ...old, submitting: false }));
      void queryClient.invalidateQueries({ queryKey: ["nodes"] });
      void queryClient.invalidateQueries({ queryKey: ["node"] });
    }
  };
  return { busy, error, result, step: job.data?.step, job: job.data, run };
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
  const t = useNodeTest(node, executionGate);
  const disabledReason = nodeTestBlocked(node, gate);
  const r = t.result;
  const tone = t.error || r?.status === "failed" ? "text-[var(--weir-bad-ink)]" : r?.status === "passed" ? "text-[var(--weir-ok-ink)]" : "text-[var(--weir-ink-3)]";
  const title = nodeTitle(node);
  return (
    <div className={"flex min-w-0 items-start gap-2 " + (detail ? "w-full" : "")}>
      <Button className="order-last" size={detail ? "sm" : "icon-sm"} variant={detail ? "outline" : "ghost"} busy={t.busy} busyText={`正在测试 ${title}`} disabled={!!disabledReason}
        title={disabledReason || "实测节点"} aria-label={`实测节点 ${title}`} onClick={() => void t.run()}>{detail ? <><FlaskConical />实测</> : <FlaskConical />}</Button>
      <div className={"grid min-h-24 min-w-0 flex-1 content-center text-meta " + tone} role="status" aria-live="polite" aria-atomic="true">
        {detail && <ProbeLocation value={executionGate} change={setExecutionGate} disabled={t.busy} />}
        <span className="block truncate">{t.busy ? "正在实测…" : t.error ? "实测未完成" : !r ? "尚未实测" : r.status === "pending" ? "已保存 · 待实测" : r.status === "passed" ? "实测通过" : r.status === "failed" ? "实测失败" : "实测未知"}
          {!t.busy && r && ` · TCP ${checkText(r.tcp)} · UDP ${r.udp.status === "not_applicable" && r.udp.why ? r.udp.why : checkText(r.udp)}`}</span>
        <span className="block truncate text-[var(--weir-ink-3)]">{t.busy ? t.step || "正在提交，等候中心任务" : r ? `${date(r.at)} · ${r.location === "gate" ? (r.execution_gate_id === gate?.id ? `在 ${gate?.name} 上实测` : "在其他 VPS 上实测") : r.location === "colocated" ? "同机实测，外部可达性未知" : "中心"}` : "点击图标测试真实连接"}</span>
        <span className="block h-12 overflow-y-auto whitespace-pre-wrap break-words text-[var(--weir-ink-3)]">{t.error || r?.why || disabledReason || "使用短时内部凭据实测，不计用户用量或速度样本"}</span>
        {detail && <JobLine job={t.job} idle="尚未开始实测" note="内部测试不计用户用量" />}
      </div>
    </div>
  );
}

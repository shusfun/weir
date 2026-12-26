import { useState } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { ActionGroup, Badge, Button, InsetRow, InsetRows, Notice, useConfirm } from "@weir/ui";
import { api } from "../../api";
import { useLiveRefetch, useQuery } from "../../lib/query";
import type { Job } from "../../lib/jobs";
import { State } from "../../components/feedback";
import { JobByID } from "../../components/job";
import type { ObjectState } from "../../lib/core";
import { bytes } from "../../lib/models";
import { useConsoleContext } from "../../lib/console-context";
import { layaTargetTone, type LayaTargetsResponse } from "./laya-targets";

type Hosting = {
  gate_name: string;
  online: boolean;
  colocated: boolean;
  prepared: boolean;
  can_prepare: boolean;
  object_state: ObjectState;
  component: { state: string; code?: string; version?: string; model?: string };
  job?: Job;
  operation?: { status: string; task_id?: string; code?: string; stage?: string };
};

// GateLayaHosting：仅在「系统设置 → Laya」内使用，负责指定远端 VPS 的准备/安装/移除生命周期。
export function GateLayaHosting({ gateId, onChanged }: { gateId: number; onChanged?: () => void }) {
  const client = useQueryClient();
  const gateLayaInterval = useLiveRefetch(5000, 60_000);
  const q = useQuery({ queryKey: ["gate-laya", gateId], queryFn: () => api(`/admin/gates/${gateId}/laya`) as Promise<Hosting>, enabled: gateId > 0, refetchInterval: gateLayaInterval });
  const confirm = useConfirm();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useConsoleContext({ object: { type: "gate", id: gateId, name: q.data?.gate_name || "VPS" } });

  const refreshAll = () => {
    void q.refetch();
    void client.invalidateQueries({ queryKey: ["laya-targets"] });
    void client.invalidateQueries({ queryKey: ["gates"] });
    onChanged?.();
  };

  async function operate(operation: "prepare" | "install" | "remove") {
    setBusy(true);
    setError("");
    try {
      const p = await api(`/admin/gates/${gateId}/laya/preview`, "POST", { operation });
      if (!await confirm({
        title: `${operation === "prepare" ? "准备部署权限" : operation === "install" ? "安装或重试" : "移除"}「${q.data?.gate_name}」的 Laya？`,
        description: operation === "prepare" ? "通过已安装的固定宿主服务准备官方 Ollaya 与固定模型批准档案；不开放远程命令，也不启用后台分析。" : operation === "install" ? `使用官方批准版本 ${p.version}，下载固定模型并验证。安装完成后可在上方列表一键切换并实测启用。` : "移除容器并保留模型数据。",
        confirmText: "确认执行",
      })) return;
      await api(`/admin/gates/${gateId}/laya/${p.id}/confirm`, "POST");
      refreshAll();
    } catch (e) {
      setError(e instanceof Error ? e.message : "操作未完成");
    } finally {
      setBusy(false);
    }
  }

  if (!gateId) return null;
  const allowed = (action: string) => q.data?.object_state.next.includes(action) ?? false;

  return (
    <div className="stack rounded-[var(--weir-radius-card)] border border-[var(--weir-line)] bg-[var(--weir-panel)] p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <strong>{q.data?.gate_name || `VPS #${gateId}`} Laya 部署管理</strong>
        <Button size="xs" variant="ghost" disabled={q.isFetching} onClick={refreshAll}>刷新状态</Button>
      </div>
      {q.isPending || q.error || !q.data ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : <div className="stack">
        <InsetRows>
          <InsetRow className="flex flex-wrap items-center justify-between gap-3"><span className="text-[var(--weir-ink-3)]">部署状态</span><Badge variant="status" tone={q.data.object_state.status === "ok" ? "ok" : "neutral"}>{q.data.object_state.label}</Badge></InsetRow>
          <InsetRow className="flex flex-wrap items-center justify-between gap-3"><span className="text-[var(--weir-ink-3)]">运行版本</span><span>{q.data.component.version || "未部署"}</span></InsetRow>
          <InsetRow className="flex flex-wrap items-center justify-between gap-3"><span className="text-[var(--weir-ink-3)]">模型</span><span>{q.data.component.model || "未知"}</span></InsetRow>
        </InsetRows>
        <small>{q.data.object_state.reason}</small>
        <ActionGroup>
          <Button variant={!allowed("install") && allowed("prepare") ? "default" : "outline"} disabled={busy || !allowed("prepare")} onClick={() => void operate("prepare")}>准备部署权限</Button>
          <Button variant={allowed("install") ? "default" : "outline"} disabled={busy || !allowed("install")} busy={busy} busyText="正在提交…" onClick={() => void operate("install")}>安装或重试 Laya</Button>
          <Button variant="outline" disabled={busy || !allowed("remove")} onClick={() => void operate("remove")}>移除容器</Button>
        </ActionGroup>
        <Notice>准备权限 → 安装与模型下载 → 在上方列表点「切换并实测启用」。端口只监听回环；移除容器会保留模型卷。</Notice>
        {q.data.job && <JobByID key={q.data.job.id} id={q.data.job.id} initial={q.data.job} openLogs onFinish={refreshAll} />}
        {!q.data.job && q.data.operation && <Notice tone={q.data.operation.status === "succeeded" ? "ok" : ["failed", "expired"].includes(q.data.operation.status) ? "bad" : "info"}>{({ pending: "等待执行端领取", leased: "安装与验证进行中", cancelling: "正在取消", succeeded: "操作完成", failed: "操作失败，可重试", expired: "操作超时，请核对后重试", cancelled: "已取消", unknown: "结果未知，请刷新核对" } as Record<string, string>)[q.data.operation.status] || "状态未知"} · {q.data.operation.stage || q.data.operation.code || q.data.operation.task_id}</Notice>}
      </div>}
      {error && <Notice tone="bad">{error}</Notice>}
    </div>
  );
}

// GateLayaStatus：VPS 详情页的只读状态视图，所有部署与切换操作统一收敛在「系统设置 → Laya」。
export function GateLayaStatus({ gateId, colocated }: { gateId: number; colocated: boolean }) {
  const targetsInterval = useLiveRefetch(10_000, 60_000);
  const q = useQuery({ queryKey: ["laya-targets"], queryFn: () => api("/admin/defense/laya/targets") as Promise<LayaTargetsResponse>, refetchInterval: targetsInterval });
  const target = (q.data?.targets ?? []).find((t) => (colocated ? t.mode === "center" : t.gate_id === gateId));
  const targetHref = `/system?setting=laya&host=${encodeURIComponent(colocated ? "center" : `gate:${gateId}`)}`;

  return (
    <div className="stack">
      <p className="text-meta text-[var(--weir-ink-3)]">本页仅展示这台 VPS 的 Laya 部署与运行状态；部署、切换与实测启用请在「系统设置 → Laya」统一完成。</p>
      {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : !target ? <State empty="尚未读取到这台机器的 Laya 状态" /> : (
        <div className="stack">
          <InsetRows>
            <InsetRow className="flex flex-wrap items-center justify-between gap-3">
              <span className="text-[var(--weir-ink-3)]">状态</span>
              <Badge variant="soft" tone={layaTargetTone(target.status)}>{target.status_label}</Badge>
            </InsetRow>
            <InsetRow className="flex flex-wrap items-center justify-between gap-3">
              <span className="text-[var(--weir-ink-3)]">部署方式</span>
              <span>{colocated ? "中心本机托管" : "VPS 托管"}</span>
            </InsetRow>
            <InsetRow className="flex flex-wrap items-center justify-between gap-3">
              <span className="text-[var(--weir-ink-3)]">版本与模型</span>
              <span>{target.version ? `${target.version} · ${target.model || "laya:multilingual"}` : "未部署"}</span>
            </InsetRow>
            <InsetRow className="flex flex-wrap items-center justify-between gap-3">
              <span className="text-[var(--weir-ink-3)]">硬件参考</span>
              <span>{[target.mem_total ? `${bytes(target.mem_total)} 内存` : "", target.disk_free ? `剩余 ${bytes(target.disk_free)}` : "", target.arch || ""].filter(Boolean).join(" · ") || "未知"}</span>
            </InsetRow>
          </InsetRows>
          {target.reason && <Notice tone={target.active ? "ok" : target.status === "ineligible" ? "warn" : "info"}>{target.reason}</Notice>}
          <ActionGroup>
            <Button size="sm" variant={target.can_activate || target.can_deploy ? "default" : "outline"} render={<Link to={targetHref} />}>前往 Laya 设置</Button>
          </ActionGroup>
        </div>
      )}
    </div>
  );
}

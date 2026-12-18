import { HostOperation, type RootOperation } from "../../components/host-operation";
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ActionGroup, Badge, Button, CodeBlock, Collapsible, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, InsetRow, InsetRows, Notice, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, useConfirm } from "@weir/ui";
import { api } from "../../api";
import { useLiveRefetch, useQuery } from "../../lib/query";
import { useConsoleContext } from "../../lib/console-context";
import type { Job } from "../../lib/jobs";
import { date } from "../../lib/models";
import { State } from "../../components/feedback";
import { JobLine } from "../../components/job";
import { DiagnosticExport } from "../../components/diagnostic-export";

type Operation = "ensure" | "stop" | "remove";
type Approved = { version: string; model: string; spec: { repository: string; digest: string; host_port: number; uid: number; gid: number; memory_bytes: number; cpu_millis: number; model_volume: string } };
type Activity = { id: string; operation: Operation; status: string; stage: string; code?: string; trace_id: string; created_at: string; stages: { name: string; code?: string; started_at: string; finished_at: string }[] };
type Hosting = { can_prepare?: boolean; preparation?: RootOperation; available: boolean; state: string; code?: string; approved?: Approved; operations?: Activity[] };
type Preview = { id: string; operation: Operation; before: string; deployment_revision: string; approved: Approved; expires_at: string };
const names: Record<Operation, string> = { ensure: "安装或启动", stop: "停止", remove: "移除容器" };
const states: Record<string, string> = { running: "运行中", stopped: "已停止", starting: "启动中", failed: "失败", unknown: "未知", succeeded: "已完成" };

export function LayaHosting({ onChanged }: { onChanged?: () => void }) {
  const ask = useConfirm();
  const client = useQueryClient();
  const layaInterval = useLiveRefetch(5000, 60_000);
  const q = useQuery({ queryKey: ["laya-hosting"], queryFn: ({ signal }) => api("/admin/defense/laya/hosting", "GET", undefined, { signal }) as Promise<Hosting>, refetchInterval: layaInterval });
  const [preview, setPreview] = useState<Preview | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [job, setJob] = useState<Job>();
  useConsoleContext({ notices: ["中心托管官方 Laya；部署参数由 root 持有的批准档案限定，操作需预演确认。"], ...(preview ? { dialog: { title: "确认中心 Laya 托管操作" } } : {}) });

  const refreshAll = () => {
    void q.refetch();
    void client.invalidateQueries({ queryKey: ["laya-targets"] });
    void client.invalidateQueries({ queryKey: ["gates"] });
    onChanged?.();
  };

  async function prepare() {
    setBusy(true); setError("");
    try {
      const p = await api("/admin/defense/laya/prepare/preview", "POST");
      if (!await ask({ title: "准备中心 Laya 部署权限？", description: "宿主将按固定安装器准备 Docker 和官方固定版本镜像，创建受限部署档案。随后仍需确认安装模型；不会自动启用后台分析。", confirmText: "确认准备" })) return;
      await api(`/admin/defense/laya/prepare/${p.id}/confirm`, "POST");
      refreshAll();
    } catch (e) { setError(e instanceof Error ? e.message : "准备未完成"); } finally { setBusy(false); }
  }

  async function plan(operation: Operation) {
    setBusy(true); setError(""); setNotice("");
    try { setPreview(await api("/admin/defense/laya/hosting/preview", "POST", { operation }) as Preview); }
    catch (e) { setError(e instanceof Error ? e.message : "无法预演托管操作"); }
    finally { setBusy(false); }
  }

  async function confirm() {
    if (!preview) return;
    setBusy(true); setError("");
    try {
      const result = await api(`/admin/defense/laya/hosting/${preview.id}/confirm`, "POST");
      if (result.job) setJob(result.job as Job);
      setNotice(result.duplicate ? "这份确认已提交，请查看活动记录。" : "已提交托管操作；容器运行后可在上方列表一键切换并实测启用。");
      setPreview(null);
      refreshAll();
    } catch (e) { setError(e instanceof Error ? e.message : "提交托管操作失败"); }
    finally { setBusy(false); }
  }

  const allBusy = busy || job?.status === "running";

  return (
    <div className="stack rounded-[var(--weir-radius-card)] border border-[var(--weir-line)] bg-[var(--weir-panel)] p-4" data-tour="laya-hosting">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <strong>中心本机 Laya 托管管理</strong>
        <Button size="xs" variant="ghost" disabled={q.isFetching} onClick={refreshAll}>刷新状态</Button>
      </div>
      {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : <div className="stack">
        {!q.data.available ? <Notice>{q.data.code === "laya_hosting_unsupported" ? "此平台仅支持接入外部实例；托管容器需要 Linux amd64 或 arm64。" : "尚未取得 root 批准的部署档案。先准备固定版本、官方镜像摘要与模型卷，再安装并启动容器。"}</Notice> : <>
          <InsetRows>
            <InsetRow className="flex flex-wrap items-center justify-between gap-3"><span className="text-[var(--weir-ink-3)]">容器状态</span><Badge variant="status" tone={q.data.state === "running" ? "ok" : "neutral"}>{states[q.data.state] ?? "未知"}</Badge></InsetRow>
            <InsetRow className="flex flex-wrap items-center justify-between gap-3"><span className="text-[var(--weir-ink-3)]">批准版本</span><span>{q.data.approved?.version ?? "未知"}</span></InsetRow>
            <InsetRow className="flex flex-wrap items-center justify-between gap-3"><span className="text-[var(--weir-ink-3)]">官方模型</span><span>{q.data.approved?.model ?? "未知"}</span></InsetRow>
          </InsetRows>
          {q.data.code && <Notice>{q.data.code === "laya_container_missing" ? "尚未创建托管容器。" : `未取得可用容器状态（${q.data.code}）。`}</Notice>}
          <ActionGroup>
            <Button variant={q.data.state === "running" ? "outline" : "default"} disabled={allBusy} busy={busy && !preview} busyText="正在预演…" onClick={() => void plan("ensure")}>预演安装或启动</Button>
            <Button variant="outline" disabled={allBusy} onClick={() => void plan("stop")}>预演停止</Button>
            <Button variant="outline" disabled={allBusy} onClick={() => void plan("remove")}>预演移除容器</Button>
          </ActionGroup>
        </>}
        {q.data.can_prepare && !q.data.available && <ActionGroup><Button disabled={busy || !!q.data.preparation && !["done", "failed"].includes(q.data.preparation.state)} busy={busy} onClick={() => void prepare()}>准备中心 Laya 部署权限</Button></ActionGroup>}
        {q.data.preparation && <HostOperation operation={q.data.preparation} />}
        <JobLine job={job} idle="尚未提交托管操作" detailDescription="取消后容器状态可能已改变。请刷新核对后再操作；安装失败仅尝试停止本次新建容器，保留模型卷。" onFinish={(finished) => { setJob(finished); refreshAll(); }} />
        {notice && <Notice>{notice}</Notice>}
        {error && !preview && <Notice tone="bad">{error}</Notice>}
        {(q.data.operations?.length ?? 0) > 0 && <Collapsible title="托管活动记录">
          <Table><TableHeader><TableRow><TableHead>时间与操作</TableHead><TableHead>结果</TableHead><TableHead>诊断</TableHead></TableRow></TableHeader><TableBody>
            {q.data.operations?.map((op) => <TableRow key={op.id}>
              <TableCell>{date(op.created_at)} · {names[op.operation]}<small className="block break-all text-meta">关联 {op.trace_id || "未知"}</small></TableCell>
              <TableCell>{states[op.status] ?? "未知"}{op.code && <small className="block text-meta">{op.code}</small>}<Collapsible title="已取得的执行环节"><CodeBlock>{JSON.stringify(op.stages ?? [], null, 2)}</CodeBlock></Collapsible></TableCell>
              <TableCell><DiagnosticExport items={[{ kind: "laya-operation", id: op.id }]} /></TableCell>
            </TableRow>)}
          </TableBody></Table>
        </Collapsible>}
      </div>}
      <Dialog open={preview !== null} onOpenChange={(open) => { if (!open && !busy) { setPreview(null); setError(""); } }}>
        <DialogContent size="lg"><DialogHeader><DialogTitle>确认中心 Laya {preview ? names[preview.operation] : "托管操作"}</DialogTitle><DialogDescription>只作用于当前中心的已批准容器。参数变化、预览过期或账号不一致时拒绝执行。</DialogDescription></DialogHeader>
          {preview && <div className="stack">
            <p>当前：{states[preview.before] ?? "未知"} → {names[preview.operation]}。{preview.operation === "ensure" ? "需要下载官方镜像与固定模型，并执行合成推理检查。" : "Laya 判断可能暂时不可用，基础规则继续工作。"}</p>
            <p>移除不会删除模型卷；失败或取消后先核对实际状态，再预演重试。部署不会自动启用判断。</p>
            <Collapsible title="完整批准参数"><CodeBlock>{JSON.stringify(preview.approved, null, 2)}</CodeBlock></Collapsible>
          </div>}
          <DialogFooter error={error}><Button variant="ghost" disabled={busy} onClick={() => { setPreview(null); setError(""); }}>取消</Button><Button disabled={busy || !preview} busy={busy} busyText="正在提交…" onClick={() => void confirm()}>确认执行</Button></DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

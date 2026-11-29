import { HostOperation, type RootOperation } from "../../components/host-operation";
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ActionGroup, Badge, Button, CodeBlock, Collapsible, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, InsetRow, InsetRows, Notice, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, useConfirm } from "@weir/ui";
import { api } from "../../api";
import { useQuery } from "../../lib/query";
import { useRowAction } from "../../lib/action";
import { useConsoleContext } from "../../lib/console-context";
import type { Job } from "../../lib/jobs";
import { date } from "../../lib/models";
import { State } from "../../components/feedback";
import { JobLine } from "../../components/job";
import { ActionsWait } from "../../components/wait";
import { DiagnosticExport } from "../../components/diagnostic-export";

type Operation = "ensure" | "stop" | "remove";
type Approved = { version: string; model: string; spec: { repository: string; digest: string; host_port: number; uid: number; gid: number; memory_bytes: number; cpu_millis: number; model_volume: string } };
type Activity = { id: string; operation: Operation; status: string; stage: string; code?: string; trace_id: string; created_at: string; stages: { name: string; code?: string; started_at: string; finished_at: string }[] };
type Hosting = { can_prepare?: boolean; preparation?: RootOperation; available: boolean; state: string; code?: string; approved?: Approved; operations?: Activity[] };
type LayaGlobal = { mode?: "center" | "gate"; gate_id?: number; enabled: boolean; url: string; model: string; warmup_seconds?: number };
type Preview = { id: string; operation: Operation; before: string; deployment_revision: string; approved: Approved; expires_at: string };
const names: Record<Operation, string> = { ensure: "安装或启动", stop: "停止", remove: "移除容器" };
const states: Record<string, string> = { running: "运行中", stopped: "已停止", starting: "启动中", failed: "失败", unknown: "未知", succeeded: "已完成" };

export function LayaHosting({ onUse, onActivated }: { onUse: (url: string, model: string) => void; onActivated?: () => void }) {
  const ask = useConfirm();
  const client = useQueryClient();
  const q = useQuery({ queryKey: ["laya-hosting"], queryFn: ({ signal }) => api("/admin/defense/laya/hosting", "GET", undefined, { signal }) as Promise<Hosting>, refetchInterval: 5000 });
  const laya = useQuery({ queryKey: ["laya"], queryFn: () => api("/admin/defense/laya") as Promise<LayaGlobal> });
  const [preview, setPreview] = useState<Preview | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [job, setJob] = useState<Job>();
  const { run, isBusy, waitFor } = useRowAction();
  useConsoleContext({ notices: ["中心托管官方 Laya；部署参数由 root 持有的批准档案限定，操作需预演确认。"], ...(preview ? { dialog: { title: "确认中心 Laya 托管操作" } } : {}) });

  async function prepare() {
    setBusy(true); setError("");
    try {
      const p = await api("/admin/defense/laya/prepare/preview", "POST");
      if (!await ask({title:"准备中心 Laya 部署权限？",description:"宿主将按固定安装器准备 Docker 和官方固定版本镜像，创建受限部署档案。随后仍需确认安装模型；不会自动启用后台分析。",confirmText:"确认准备"})) return;
      await api(`/admin/defense/laya/prepare/${p.id}/confirm`,"POST");void q.refetch();
    } catch(e) {setError(e instanceof Error?e.message:"准备未完成");} finally {setBusy(false);}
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
      setNotice(result.duplicate ? "这份确认已提交，请查看活动记录。" : "已提交托管操作；容器就绪后可直接点「实测并启用」。");
      setPreview(null); void q.refetch();
    } catch (e) { setError(e instanceof Error ? e.message : "提交托管操作失败"); }
    finally { setBusy(false); }
  }

  const endpoint = q.data?.approved ? `http://127.0.0.1:${q.data.approved.spec.host_port}` : "";
  const activeHere = laya.data?.mode === "center" && laya.data?.enabled && !!endpoint && laya.data.url === endpoint;
  const canActivate = q.data?.state === "running" && !!q.data?.approved && !activeHere;
  const allBusy = busy || isBusy() || job?.status === "running";

  async function activateOnCenter() {
    if (!q.data?.approved) return;
    const url = endpoint;
    const model = q.data.approved.model;
    const warmup = laya.data?.warmup_seconds ?? 300;
    if (!await ask({
      title: "使用中心本机 Laya 并实测启用？",
      description: `中心会先把推理地址保存到 ${url}（模型 ${model}），随即派发一条合成事件做预热实测（时限 ${warmup} 秒），通过后立即开启全局 Laya 判断。`,
      confirmText: "保存并实测启用",
    })) return;
    setError("");
    setNotice("");
    await run("enable", async (track) => {
      await api("/admin/defense/laya", "PUT", { mode: "center", gate_id: 0, enabled: false, url, model, warmup_seconds: warmup, key: "" });
      const res = (await api("/admin/defense/laya/test-async", "POST", undefined, track)) as { verdict: { category: string; confidence: number; code?: string; threshold?: number } };
      if (res.verdict.category === "unknown") {
        await client.invalidateQueries({ queryKey: ["laya"] });
        if (res.verdict.code === "low_confidence") {
          throw new Error(`模型已正常推理，但置信度 ${Math.round(res.verdict.confidence * 100)}% 低于当前阈值 ${Math.round((res.verdict.threshold ?? 0.6) * 100)}%，已保存中心地址但未自动启用判断`);
        }
        throw new Error("实测返回「未知」，已保存中心地址但未自动启用判断，请查看运行观测或重试");
      }
      await api("/admin/defense/laya", "PUT", { mode: "center", gate_id: 0, enabled: true, url, model, warmup_seconds: warmup, key: "" });
      await Promise.all([
        client.invalidateQueries({ queryKey: ["laya"] }),
        client.invalidateQueries({ queryKey: ["observe-system-health"] }),
        client.invalidateQueries({ queryKey: ["notices"] }),
        client.invalidateQueries({ queryKey: ["gates"] }),
      ]);
      onActivated?.();
      return res;
    }, "已启用中心本机 Laya 判断", {
      detail: (r) => `合成事件置信度 ${Math.round((r as { verdict: { confidence: number } }).verdict.confidence * 100)}%`,
      fail: "Laya 实测或启用未完成",
      wait: { label: "正在预热中心本机模型并实测推理", max: warmup },
    });
  }

  return <Collapsible title="中心托管官方 Laya" summary={q.data?.state === "running" ? (activeHere ? "全局推理使用中" : "运行中 · 未启用") : undefined} defaultOpen={canActivate} data-tour="laya-hosting">
    {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : <div className="stack">
      {!q.data.available ? <Notice>{q.data.code === "laya_hosting_unsupported" ? "此平台支持连接已有实例；托管需要 Linux amd64 或 arm64。" : "尚未取得 root 批准的部署档案。可由面板准备固定版本、官方镜像摘要、模型卷和资源上限，再安装模型。"}</Notice> : <>
        <InsetRows>
          <InsetRow><span>容器状态</span><span className="flex flex-wrap items-center gap-[var(--weir-space-2)]"><Badge variant="status" tone={q.data.state === "running" ? "ok" : "neutral"}>{states[q.data.state] ?? "未知"}</Badge>{activeHere && <Badge variant="soft" tone="ok">全局推理使用中</Badge>}{canActivate && <Badge variant="soft" tone="warn">尚未启用</Badge>}</span></InsetRow>
          <InsetRow><span>批准版本</span><span>{q.data.approved?.version ?? "未知"}</span></InsetRow>
          <InsetRow><span>官方模型</span><span>{q.data.approved?.model ?? "未知"}</span></InsetRow>
        </InsetRows>
        {q.data.code && <Notice>{q.data.code === "laya_container_missing" ? "尚未创建托管容器。" : `未取得可用容器状态（${q.data.code}）。`}</Notice>}
        {canActivate && <Notice tone="warn">容器已在运行，但全局 Laya 判断尚未启用；点下方「实测并启用」即可一步接入并开启。</Notice>}
        <ActionGroup>
          {canActivate && <Button disabled={allBusy} busy={isBusy("enable")} busyText="正在实测启用…" onClick={() => void activateOnCenter()}>实测并启用</Button>}
          <Button variant={canActivate ? "outline" : "default"} disabled={allBusy} busy={busy && !preview} busyText="正在预演…" onClick={() => void plan("ensure")}>预演安装或启动</Button>
          <Button variant="outline" disabled={allBusy} onClick={() => void plan("stop")}>预演停止</Button>
          <Button variant="outline" disabled={allBusy} onClick={() => void plan("remove")}>预演移除</Button>
          <Button variant="ghost" disabled={allBusy || q.data.state !== "running" || !q.data.approved} onClick={() => { if (q.data.approved) onUse(endpoint, q.data.approved.model); }}>仅填入表单</Button>
        </ActionGroup>
        <ActionsWait wait={waitFor("enable")} />
      </>}
      {q.data.can_prepare && !q.data.available && <Button disabled={busy || !!q.data.preparation && !["done","failed"].includes(q.data.preparation.state)} busy={busy} onClick={() => void prepare()}>准备中心 Laya 部署</Button>}
      {q.data.preparation && <HostOperation operation={q.data.preparation} />}
      <ActionGroup><Button variant="ghost" disabled={q.isFetching} onClick={() => void q.refetch()}>刷新托管状态</Button></ActionGroup>
      <JobLine job={job} idle="尚未提交托管操作" detailDescription="取消后容器状态可能已改变。请刷新核对后再操作；安装失败仅尝试停止本次新建容器，保留模型卷。" onFinish={(finished) => { setJob(finished); void q.refetch(); }} />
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
  </Collapsible>;
}

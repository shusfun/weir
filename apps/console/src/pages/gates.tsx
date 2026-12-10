import { recordFolderMotion } from "../lib/folder-motion";
import { SyncLine } from "../components/sync-line";
import { GateManagement } from "../components/gate-management";
// VPS 与节点：上方切换「VPS」（玻璃文件夹 + 紧凑协议行）与「全部节点」（自有节点筛选表 + 跨来源统一目录）。
import { useState, useMemo, useCallback, useRef, useEffect } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useQuery } from "../lib/query";
import {
  Badge, Button, FolderGrid, FolderSlot, GlassFolder,
  InsightBanner, MetricStrip, PageHeader, Segmented, SkeletonCards, useToast, type FolderStatus, type LampTone,
} from "@weir/ui";
import { Plus, Server } from "lucide-react";
import { useDialogParam } from "../components/object-link";
import { nodeChainRoute } from "../components/node-summary";
import { NodeDetail } from "../components/node-detail";
import { GateEdit } from "../components/gate-edit";
import { MainlineBar } from "../components/mainline-bar";
const emptyNodes: NodeItem[] = [];

// 文件夹右上角的状态标签：优先展示故障/离线/待生效，其次提示 7 天内到期的证书与 VPS 到期状态。
function gateFolderStatus(g: Gate): FolderStatus | null {
  const [label, stateTone] = objectStatus(g.object_state);
  if (stateTone !== "ok") {
    return { tone: stateTone === "bad" ? "bad" : stateTone === "warn" ? "warn" : "neutral", text: label };
  }
  const certDays = g.host?.health?.cert_days;
  if (typeof certDays === "number" && Number.isFinite(certDays) && certDays <= 7) {
    return certDays <= 0
      ? { tone: "bad", text: "证书已过期" }
      : { tone: "warn", text: `证书剩 ${certDays} 天` };
  }
  if (g.expiry_status === "expired") {
    return { tone: "bad", text: "VPS 已到期" };
  }
  if (g.expiry_status === "expiring") {
    return { tone: "warn", text: g.expiry_days_left === 0 ? "今日到期" : g.expiry_days_left != null ? `剩 ${g.expiry_days_left} 天` : "即将到期" };
  }
  return null;
}

function gateLayaBadge(g: Gate, layaEnabled: boolean): { tone: "ok" | "warn" | "neutral"; text: string } | null {
  switch (g.laya?.state) {
    case "active": return { tone: "ok", text: "Laya 推理中" };
    case "idle": return layaEnabled ? { tone: "warn", text: "Laya 未启用" } : null;
    case "stopped": return { tone: "neutral", text: "Laya 已停止" };
    default: return null;
  }
}

function compactGiB(bytes?: number | null) {
  if (typeof bytes !== "number" || !Number.isFinite(bytes) || bytes <= 0) return "";
  const gib = bytes / (1024 ** 3);
  return gib >= 10 ? `${Math.round(gib)}G` : `${gib.toFixed(1)}G`;
}
import { GateDetail } from "../components/gate-detail";
import { api } from "../api";
import { State } from "../components/feedback";
import { InviteGate } from "../components/invite-gate";
import { CertManager } from "../components/cert-manager";
import { NodeWizard } from "../components/node-wizard";
import { useConsoleContext } from "../lib/console-context";
import { isRelayNode, objectStatus, nodeStatus, protocolNames, type Gate, type NodeItem } from "../lib/core";
import { GettingStarted } from "../components/getting-started";
import { GateNodeTable } from "../components/gate-node-table";
import { confidenceText, reopenDrafts, useDrafts } from "../components/draft-confirm";

export function GatesPage() {
  const toast = useToast();
  const gates = useQuery({ queryKey: ["gates"], queryFn: async () => (await api("/admin/gates")).items as Gate[],
    // 有 VPS 在自更新时刷新快一些，进度才连得上
    refetchInterval: (q) => ((q.state.data ?? []).some((g) => g.self_update?.state === "downloading" || g.self_update?.state === "replacing") ? 2000 : 10_000) });
  const nodes = useQuery({ queryKey: ["nodes"], queryFn: async () => (await api("/admin/nodes")).items as NodeItem[], refetchInterval: 10_000 });
  const laya = useQuery({ queryKey: ["laya"], queryFn: () => api("/admin/defense/laya") as Promise<{ enabled: boolean }> });
  const localGate = useQuery({ queryKey: ["local-gate"], queryFn: () => api("/admin/center/local-gate") as Promise<{ state: string }> });
  const [invite, setInvite] = useState(false);
  // wizard：建节点向导；数字是从某台 VPS 的「＋ 协议」打开的（这台 VPS 已选好）
  const [wizard, setWizard] = useState<number | "any" | null>(null);
  const [edit, setEdit] = useState<Gate | null>(null);

  const refresh = () => Promise.all([gates.refetch(), nodes.refetch()]);
  // 地址栏（对象链接、dsh 的界面导航、关系图）：?gate=编号 是这台 VPS 的详情；?node=编号 是节点详情；?certs=1 是证书窗口。
  const [params, setParams] = useSearchParams();
  const focusParam = params.get("focus") ?? "";
  const view = params.get("view") === "nodes" || focusParam.startsWith("node:") ? "nodes" : "vps";
  const setView = (next: string) => setParams(p => { if (next === "nodes") p.set("view", "nodes"); else p.delete("view"); return p; }, { replace: true });
  useEffect(() => {
    const newParam = params.get("new");
    const editId = Number(params.get("edit"));
    if (newParam === "any") setWizard("any");
    else {
      const id = Number(newParam);
      if (id > 0 && gates.data?.some(g => g.id === id)) setWizard(id);
    }
    if (params.get("invite") === "1") setInvite(true);
    if (editId > 0) { const target = gates.data?.find(g => g.id === editId); if (target) setEdit(target); }
  }, [params, gates.data]);
  const clearAction = () => setParams(p => { p.delete("new"); p.delete("edit"); p.delete("invite"); return p; }, { replace: true });
  const detailParam = useDialogParam("gate", gates.data, gates.isSuccess);
  const nodeParam = useDialogParam("node", nodes.data, nodes.isSuccess);
  const detail = detailParam.current;
  const expanded = Number(params.get("expand"));
  const setExpanded = (id: string | null) => setParams(p => { if (id) p.set("expand", id); else p.delete("expand"); return p; });
  const openNode=useCallback((n:NodeItem)=>nodeParam.open(n),[nodeParam]);
  const previousGroups=useRef(new Map<number,NodeItem[]>());
  const grouped=useMemo(()=>{
    const groups=new Map<number,NodeItem[]>();
    for(const n of nodes.data??[]){const list=groups.get(n.gate_id)??[];list.push(n);groups.set(n.gate_id,list);}
    for(const [id,list] of groups){const previous=previousGroups.current.get(id);if(previous?.length===list.length&&list.every((n,i)=>n===previous[i]))groups.set(id,previous);}
    previousGroups.current=groups;
    return groups;
  },[nodes.data]);
  const certs = params.get("certs") === "1";
  const setCerts = (on: boolean) => setParams((p) => { if (on) p.set("certs", "1"); else p.delete("certs"); return p; }, { replace: !on });
  const offline = (gates.data ?? []).filter((g) => g.status === "active" && !g.online).map((g) => `VPS「${g.name}」离线`);
  const pending = (gates.data ?? []).filter((g) => g.state === "pending").map((g) => `VPS「${g.name}」配置待生效`);
  const failed = (gates.data ?? []).filter((g) => g.state === "failed").map((g) => `VPS「${g.name}」配置应用失败：${g.last_error}`);
  useConsoleContext({
    page: "VPS 与节点",
    list: { total: gates.data?.length ?? 0, items: (gates.data ?? []).slice(0, 20).map((g) => ({ type: "gate", name: g.name, id: g.id })) },
    notices: [...offline, ...pending, ...failed],
  });
  useConsoleContext(detail ? { object: { type: "gate", name: detail.name, id: detail.id }, dialog: { title: "VPS 详情" } } : null);
  const drafts = useDrafts();
  const listed = gates.data ?? [];
  const activeGates = listed.filter((g) => g.status === "active");
  const hasColocatedGate = listed.some((g) => Boolean(g.colocated));
  const showLocalGateEntry =
    gates.isSuccess &&
    !hasColocatedGate &&
    Boolean(localGate.data && localGate.data.state !== "unavailable");
  const localGateActionLabel =
    localGate.data?.state === "retired"
      ? "重新启用本机执行端"
      : localGate.data?.state === "conflict"
        ? "排查本机执行端"
        : "本机执行端";
  const onlineCount = activeGates.filter((g) => g.online).length;
  const attention = activeGates.filter((g) => !g.online || g.state === "failed" || g.state === "pending").length;
  const dayAgo = Date.now() - 86400_000;
  const restarts24h = activeGates.length > 0 && activeGates.every((g) => g.online && Array.isArray(g.kernel_events))
    ? activeGates.reduce((sum, g) => sum + (g.kernel_events ?? []).filter((e) => (e.kind === "crash" || e.kind === "recover" || e.kind === "start") && e.at && Date.parse(e.at) >= dayAgo).length, 0)
    : null;
  const header = (
    <PageHeader
      size="hero"
      title={gates.isPending ? "正在加载 VPS" : listed.length === 0 ? "还没有 VPS" : <>{onlineCount} 台 VPS 在线{attention > 0 && <><br />{attention} 件事要处理</>}</>}
      description={<>{gates.isPending ? null : attention > 0 ? (failed[0] || pending[0] || offline[0]) : listed.length === 0 ? "用 SSH 一键接入 VPS 后，建节点、配证书与托管 Laya 都在这里完成。" : null} <SyncLine /></>}
      actions={
        <>
          {showLocalGateEntry && (
            <Button variant="outline" render={<Link to="/system?setting=local-gate" />}>
              {localGateActionLabel}
            </Button>
          )}
          <Button data-tour="new-node" variant="outline" disabled={!gates.data?.some((g) => g.status === "active")} onClick={() => setWizard("any")}><Plus />新建节点</Button>
          <Button onClick={() => setInvite(true)}><Server />添加 VPS</Button>
        </>
      }
    />
  );
  const gateOf = (n: NodeItem) => gates.data?.find((g) => g.id === n.gate_id);
  const dialogs = (
    <>
      <InviteGate open={invite} close={() => { setInvite(false); clearAction(); }} done={() => void gates.refetch()} />
      <CertManager open={certs} close={() => setCerts(false)} />
      {detail && <GateDetail gate={detail} nodes={nodes.data ?? []} close={detailParam.close} />}
      {nodeParam.current && <NodeDetail node={nodeParam.current} gate={gateOf(nodeParam.current)} nodes={nodes.data ?? []} close={nodeParam.close} changed={() => void refresh()} />}

      {edit && <GateEdit gate={edit} close={() => { setEdit(null); clearAction(); }} saved={() => { setEdit(null); clearAction(); toast("已保存", { tone: "ok" }); void refresh(); }} />}
      <NodeWizard
        open={wizard !== null}
        gateId={typeof wizard === "number" ? wizard : undefined}
        close={() => { setWizard(null); clearAction(); }}
        done={() => { toast("节点已创建", { tone: "ok" }); void refresh(); }}
        gates={gates.data ?? []}
        nodes={nodes.data ?? []}
      />
    </>
  );
  if (gates.isPending || nodes.isPending || gates.error || nodes.error)
    return (
      <div className="stack">
        {header}
        <MainlineBar current="gates" />
        <State loading={gates.isPending || nodes.isPending} error={gates.error ?? nodes.error} onRetry={refresh} skeleton={<SkeletonCards count={2} lines={2} />} />
        {dialogs}
      </div>
    );
  return (
    <div className="stack" data-tour-online={gates.data.some(g => g.status === "active" && g.online)} data-tour-has-nodes={nodes.data.length > 0}>
      {header}
      <MainlineBar current="gates" />
      {drafts.data && drafts.data.length > 0 && <InsightBanner className="mt-[var(--weir-gap-25)]" title={drafts.data[0].steps?.[0]?.title || drafts.data[0].explain || "有待确认的草稿"} confidence={confidenceText(drafts.data[0])} progress={`${drafts.data[0].source === "analysis" ? "dsh 已起草" : "dsh 对话起草"} · 待你确认`} more={Math.max(0, drafts.data.length - 1)} action={<Button onClick={reopenDrafts}>去确认</Button>} />}
      <MetricStrip items={[
        { label: "在线 VPS", value: `${onlineCount} / ${activeGates.length}` },
        { label: "可用节点", value: `${nodes.data.filter((n) => nodeStatus(n, gates.data.find((g) => g.id === n.gate_id))[1] === "ok").length} / ${nodes.data.length}` },
        { label: "24 小时内核启停", value: restarts24h },
        { label: "待确认草稿", value: drafts.data ? drafts.data.length : null },
      ]} />
      <div className="mt-[var(--weir-gap-25)] flex flex-wrap items-center justify-between gap-3">
        <Segmented aria-label="节点视图" value={view} onValueChange={setView} options={[["vps", `VPS ${gates.data.length}`], ["nodes", `全部节点 ${nodes.data.length}`]]} />
        <span className="text-meta text-[var(--weir-ink-3)]">{view === "vps" ? "点开文件夹快速管理节点与流量额度，完整诊断在详情里查看" : "按异常或协议筛选自有节点"}</span>
      </div>
      {view === "vps" ? (
        <>
          <FolderGrid expandedId={expanded ? String(expanded) : null} onExpandedChange={setExpanded} onMotion={recordFolderMotion} items={gates.data.map((g, i) => {
            const folderNodes = grouped.get(g.id) ?? emptyNodes;
            const cpu = g.host?.cpu_percent;
            const steal = g.host?.health?.cpu_steal;
            const memPct = g.online && g.host?.mem_total && g.host.mem_used != null ? Math.round((g.host.mem_used / g.host.mem_total) * 100) : null;
            const memDetail = g.online && g.host?.mem_total && g.host.mem_used != null ? `内存 ${compactGiB(g.host.mem_used)}/${compactGiB(g.host.mem_total)}` : "内存";
            const diskPct = g.online && g.host?.disk_total && g.host.disk_used != null ? Math.round((g.host.disk_used / g.host.disk_total) * 100) : null;
            const folderStatus = gateFolderStatus(g);
            const layaBadge = gateLayaBadge(g, Boolean(laya.data?.enabled));
            const okNodes = folderNodes.filter((n) => n.object_state?.status === "ok").length;
            const badNodes = folderNodes.filter((n) => n.object_state?.status === "failed").length;
            const pendingNodes = folderNodes.filter((n) => {
              const st = n.object_state?.status;
              return !st || st === "partial" || st === "unknown" || st === "pending" || st === "stale" || st === "warning";
            }).length;
            const nodeSummary = folderNodes.length === 0
              ? "无节点"
              : [
                  `${okNodes}/${folderNodes.length} 可用`,
                  badNodes > 0 ? `${badNodes} 异常` : "",
                  pendingNodes > 0 ? `${pendingNodes} 待实测` : "",
                ].filter(Boolean).join(" · ");
            const caption = [
              cpu == null ? "CPU 未知" : `CPU ${Math.round(cpu)}%`,
              steal != null && steal >= 5 ? `steal ${Math.round(steal)}%` : null,
              nodeSummary,
              diskPct != null && diskPct >= 75 ? `磁盘 ${diskPct}%` : null,
              folderStatus && layaBadge ? layaBadge.text : null,
            ].filter(Boolean).join(" · ");
            return {
              id: String(g.id), label: g.name,
              folder: (open: boolean) => <GlassFolder expanded={open} controls={`folder-content-${g.id}`} hue={(i % 2) as 0 | 1} name={g.name} address={g.public_host || null} status={folderStatus} headEnd={!folderStatus && layaBadge ? <Badge variant="soft" tone={layaBadge.tone}>{layaBadge.text}</Badge> : undefined} cpu={cpu} caption={caption} metric={memPct} metricUnit="%" metricLabel={memDetail} onClick={() => setExpanded(open ? null : String(g.id))} files={folderNodes.slice(0, 3).map((n) => {
                const relay = isRelayNode(n);
                const chain = nodeChainRoute(n, nodes.data, gates.data);
                const portMeta = relay ? "内部 UoT" : n.port ? String(n.port) + (n.network === "udp" ? "/udp" : "") : "";
                return {
                  id: String(n.id),
                  chained: !!chain,
                  kind: chain ? `${chain.tag} ⇢` : relay ? "中转" : "节点",
                  title: relay ? "隐藏中转" : (protocolNames[n.protocol] ?? n.name),
                  meta: chain ? `→ ${chain.target}` : portMeta || null,
                  tone: nodeStatus(n, g)[1],
                };
              })} />,
              content: <GateManagement gate={g} nodes={nodes.data} details compact />,
            };
          })}>
            <FolderSlot title="添加 VPS" caption="用 SSH 一次装好" onClick={() => setInvite(true)} />
          </FolderGrid>
          <GettingStarted gates={gates.data} nodes={nodes.data} addGate={() => setInvite(true)} addNode={() => setWizard("any")} />
        </>
      ) : (
        <>
          <GateNodeTable gates={gates.data} nodes={nodes.data} openNode={openNode} />
        </>
      )}
      {dialogs}
    </div>
  );
}

import { GateBrowserTest } from "./browser-test";
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router-dom";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { ActionGroup, Badge, Button, Chip, Notice, SectionHeader } from "@weir/ui";
import { isRelayNode, nodeStatus, protocolNames, type Gate, type NodeItem } from "../lib/core";
import { isGateOnline } from "../lib/lines-view";
import { isScoutGate, type GateRole } from "../lib/models";
import { objectHref } from "../lib/objects";
import { ExpiryBadge } from "./expiry-fields";
import { useConsoleContext } from "../lib/console-context";
import { NodeEdit } from "./node-edit";
import { NodeWizard } from "./node-wizard";
import { NodeDeletePreviewDialog } from "./node-detail-page";
import { ObjectLink } from "./object-link";
import { nodeChainRoute, nodeTitle } from "./node-summary";
import { GateTraffic } from "./gate-traffic";
import { GateEdit } from "./gate-edit";
import { GateLifecycle } from "./gate-delete";

type GateWithRole = Gate & { role?: GateRole };

// 列表展开与详情共用操作，新增始终预选当前 VPS。compact 模式用于文件夹原位展开，把低频组件收进详情对应标签页。
// 节点详情弹窗统一由 GatesPage 顶层持有唯一 useDialogParam("node")，本组件仅通过回调或路由跳转打开。
export function GateManagement({
  gate,
  gates,
  nodes,
  details = false,
  compact = false,
  onOpenNode,
}: {
  gate: GateWithRole;
  gates?: GateWithRole[];
  nodes: NodeItem[];
  details?: boolean;
  compact?: boolean;
  onOpenNode?: (node: NodeItem) => void;
}) {
  const allGates = gates && gates.length > 0 ? gates : [gate];
  const navigate = useNavigate();
  const [wizard, setWizard] = useState(false);
  const [editing, setEditing] = useState<NodeItem | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<NodeItem | null>(null);
  const [editGate, setEditGate] = useState(false);
  const client = useQueryClient();
  const refresh = () => Promise.all([client.invalidateQueries({ queryKey: ["nodes"] }), client.invalidateQueries({ queryKey: ["gates"] }), client.invalidateQueries({ queryKey: ["topology", gate.id] })]);
  const scout = isScoutGate(gate);
  const gateOnline = isGateOnline(gate);
  const normalizedGate = { ...gate, online: gateOnline };
  const mine = nodes.filter(n => n.gate_id === gate.id);
  const openNodeDetail = (n: NodeItem) => {
    if (onOpenNode) {
      onOpenNode(n);
    } else {
      navigate(objectHref({ type: "node", id: n.id }));
    }
  };
  useConsoleContext({ object: { type: "gate", id: gate.id, name: gate.name } });
  return <div className="stack" data-tour="gate-management">
    <SectionHeader
      flush
      title={scout ? "Scout 探针设备" : `节点（${mine.length}）`}
      actions={
        <ActionGroup wrap>
          {scout && <Badge variant="soft" tone="info">Scout 角色</Badge>}
          <GateLifecycle gate={gate} size="sm" />
          {details && <Button size="sm" variant="outline" render={<Link to={`/gates?gate=${gate.id}`} />}>详情</Button>}
          <Button size="sm" variant="outline" disabled={gate.status !== "active"} onClick={() => setEditGate(true)}><Pencil />编辑 VPS</Button>
          {!scout && <Button size="sm" disabled={gate.status !== "active"} onClick={() => setWizard(true)}><Plus />新建节点</Button>}
        </ActionGroup>
      }
    />
    {scout && (
      <Notice tone="info">
        此设备为 Scout 探针角色，专用于边缘候选地址发现与主动测速，不承载节点入站、代理内核或落地转发。
      </Notice>
    )}
    {!gateOnline && <Notice tone="warn">VPS 离线。配置可以保存，待重新连接后应用；实测暂不可用。</Notice>}
    {(gate.expires_at || gate.billing_note) && (
      <div className="flex flex-wrap items-center gap-2 text-meta text-[var(--weir-ink-2)]">
        <ExpiryBadge status={gate.expiry_status} daysLeft={gate.expiry_days_left} expiresAt={gate.expires_at} expiresDate={gate.expires_date} showActive />
        {gate.billing_note && <span className="break-words text-[var(--weir-ink-3)]">{gate.billing_note}</span>}
      </div>
    )}
    {!scout && (mine.length === 0 ? <small className="text-[var(--weir-ink-3)]">这台 VPS 还没有节点，点右上角「新建节点」创建。</small> : <div className="divide-y divide-[var(--weir-line-soft)]">
      {mine.map(n => {
        const label = nodeTitle(n);
        const relay = isRelayNode(n);
        const [statusLabel, statusTone, statusReason] = nodeStatus(n, normalizedGate);
        const chain = nodeChainRoute(n, nodes, allGates);
        return <div className="weir-set-row weir-node-management-row py-3" key={n.id}>
        <div className="weir-node-management-summary space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <Chip tone={statusTone} onClick={() => openNodeDetail(n)}>{label}</Chip>
            {relay && <Badge variant="soft" tone="info">隐藏中转</Badge>}
            <small className="font-mono text-[var(--weir-ink-2)]">
              {relay ? `内部 UoT · ${statusLabel}` : `${protocolNames[n.protocol] ?? n.protocol} · ${n.port ?? "—"} · ${statusLabel}`}
            </small>
            {chain ? <Badge variant="soft" tone="info">{chain.tag} ⇢ {chain.ref ? <ObjectLink to={chain.ref} /> : chain.target}</Badge> : <small className="text-[var(--weir-ink-3)]">直连</small>}
          </div>
          {statusReason && <small className="block text-[var(--weir-ink-3)]">{statusReason}</small>}
        </div>
        <ActionGroup wrap={false}>
          <Button size="sm" variant="ghost" onClick={() => openNodeDetail(n)}>详情</Button>
          <Button size="icon-sm" variant="ghost" title="编辑节点" aria-label={`编辑 ${label}`} onClick={() => setEditing(n)}><Pencil /></Button>
          <Button size="icon-sm" variant="ghost" title="删除节点" aria-label={`删除 ${label}`} onClick={() => setDeleteTarget(n)}><Trash2 /></Button>
        </ActionGroup>
      </div>;
      })}
    </div>)}
    {(!compact || details) && <GateTraffic gateID={gate.id} />}
    {!compact && !scout && <GateBrowserTest gateId={gate.id} />}
    {details && compact && (
      <ActionGroup>
        <Button size="sm" variant="outline" render={<Link to={`/gates?gate=${gate.id}&detail_tab=health`} />}>主机体检</Button>
        {!scout && Boolean(gate.laya?.state && gate.laya.state !== "idle") && <Button size="sm" variant="outline" render={<Link to={`/gates?gate=${gate.id}&detail_tab=laya`} />}>Laya 推理托管</Button>}
      </ActionGroup>
    )}
    {editing && <NodeEdit node={editing} nodes={nodes} close={() => setEditing(null)} />}
    {editGate && <GateEdit gate={gate} close={() => setEditGate(false)} saved={() => { setEditGate(false); void refresh(); }} />}
    {!scout && <NodeWizard open={wizard} gateId={gate.id} gates={allGates} nodes={nodes} close={() => setWizard(false)} done={() => void refresh()} />}
    {deleteTarget && (
      <NodeDeletePreviewDialog
        node={deleteTarget}
        open
        onClose={() => setDeleteTarget(null)}
        onDeleted={() => {
          const deletedId = deleteTarget.id;
          setDeleteTarget(null);
          client.setQueryData<NodeItem[]>(["nodes"], (old) => old?.filter((x) => x.id !== deletedId));
          void Promise.all([
            client.invalidateQueries({ queryKey: ["nodes"] }),
            client.invalidateQueries({ queryKey: ["gates"] }),
            client.invalidateQueries({ queryKey: ["exits"] }),
            client.invalidateQueries({ queryKey: ["routes"] }),
            client.invalidateQueries({ queryKey: ["users"] }),
            client.invalidateQueries({ queryKey: ["links"] }),
            client.invalidateQueries({ queryKey: ["topology"] }),
          ]);
        }}
      />
    )}
  </div>;
}

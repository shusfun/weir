import { useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { ActionGroup, Badge, BulkBar, Button, Checkbox, CheckboxField, Collapsible, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, FormGrid, FormSection, HealthStrip, Input, InsetGroup, InsetRow, InsetRows, Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger, Notice, PageHeader, StatusLamp, SwitchField, SwitchGroup, useConfirm, useToast } from "@weir/ui";
import { Activity, Gauge, MoreHorizontal, Pencil, Plus, ShieldCheck, Trash2 } from "lucide-react";
import { api, ApiError } from "../api";
import { useQuery } from "../lib/query";
import { expiryDateInput, objectStatus, relativeTime, type ExitItem, type ExitPinMode, type ExitSpec, type Gate, type NodeItem, type RenewalCycle } from "../lib/core";
import { pickExitProbe } from "../lib/exit-probe-pick";
import {
  buildExitProbeSummaryItems,
  exitGateLampMeta,
  exitStateBadgeMeta,
  exitUseKey,
  probeSourceLabel,
} from "../lib/exit-probe-summary";
import { buildExitPayload, exitInput, exitPinErrorFields, exitSpecConnectionChanged, exitTitle, useExitCatalog } from "../lib/exits";
import { isLegacyDeletedGroupError } from "../lib/chain-source";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import {
  ADMISSION_DEFAULTS,
  admissionDraftFromExit,
  admissionErrorFields,
  admissionPayload,
  connByGate,
  connSummary,
  isAdmissionOff,
  validateAdmission,
  type AdmissionDraft,
  type AdmissionKey,
  type ConnSummaryLabel,
} from "../lib/exit-conn";
import { formatAddr, usePrivacy } from "../lib/privacy";
import { PendingExits } from "../components/pending-exits";
import { ExitFields, exitErrorFields } from "../components/chain-exit";
import { ExitPinBadge, ExitPinFields } from "../components/exit-pin";
import {
  ASSETS_SUMMARY_QUERY_KEY,
  AssetRenewDialog,
  ExpiryBadge,
  ExpiryFields,
  ProviderExternalLink,
  buildAssetFieldsPatch,
  formatMinorInput,
  formatMinorMoney,
  isRenewableExit,
  renewalCycleLabel,
  safeHttpUrl,
  validateAssetFields,
} from "../components/expiry-fields";
import { ObjectContext } from "../components/object-context";
import { ObjectLink, dataObject, useDialogParam } from "../components/object-link";
import { healthBucketsByKey, useObjectHealth, type HealthBucket } from "../lib/objects";
import { State } from "../components/feedback";
import { WaitText } from "../components/wait";
import { ExitProbe } from "../components/exit-probe";
import { BatchProbeDialog } from "../components/batch-probe-dialog";
import { ExitCredentials } from "../components/exit-credentials";
import { MainlineBar } from "../components/mainline-bar";

interface RelayExitEntry {
  exitId: number;
  targetNodeId: number;
  targetNode?: NodeItem;
  targetGate?: Gate;
  remark: string;
  refs: { nodeId?: number; nodeName: string; gateId?: number; gateName: string; online?: boolean; gate?: Gate }[];
}

export function ProxiesPage() {
  const [params, setParams] = useSearchParams();
  const catalog = useExitCatalog(true);
  const items = catalog.data?.items.filter((exit) => exit.kind !== "freedom" && exit.kind !== "node");
  const detail = useDialogParam("exit", items, catalog.isSuccess);
  const focusedExitId = Number(params.get("exit")) || 0;
  const pendingGateParam = Number(params.get("gate")) || null;
  const [creating, setCreating] = useState(false);
  const [probe, setProbe] = useState<{ exit: ExitItem; tab: "single" | "concurrency" | "purity" } | null>(null);
  const [picked, setPicked] = useState<number[]>([]);
  const [batch, setBatch] = useState<{ ids: number[] } | null>(null);
  const [renewExitId, setRenewExitId] = useState<number | null>(null);
  const edit = creating ? "new" : detail.current;
  const renewExit = renewExitId != null ? items?.find((exit) => exit.id === renewExitId && isRenewableExit(exit.kind)) ?? null : null;
  const nodes = useQuery({ queryKey: ["nodes"], queryFn: async () => (await api("/admin/nodes")).items as NodeItem[] });
  const gates = useQuery({ queryKey: ["gates"], queryFn: async () => (await api("/admin/gates")).items as Gate[] });

  const setPendingGateFilter = (next: number | null) =>
    setParams(
      (p) => {
        if (next && next > 0) p.set("gate", String(next));
        else p.delete("gate");
        return p;
      },
      { replace: true },
    );

  // 后端 /admin/exits 刻意排除 kind="node"，这里从节点关系聚合跨 VPS 中转出口，作为落地代理备注的唯一维护点。
  const relayExits = useMemo<RelayExitEntry[]>(() => {
    const allNodes = nodes.data ?? [];
    const allGates = gates.data ?? [];
    const nodeById = new Map(allNodes.map((n) => [n.id, n]));
    const gateById = new Map(allGates.map((g) => [g.id, g]));
    const map = new Map<number, RelayExitEntry>();

    const ensure = (exitId: number, targetNodeId: number, initialRemark?: string | null) => {
      const existing = map.get(exitId);
      if (existing) return existing;
      const targetNode = nodeById.get(targetNodeId);
      const targetGate = targetNode ? gateById.get(targetNode.gate_id) : undefined;
      const entry: RelayExitEntry = {
        exitId,
        targetNodeId,
        targetNode,
        targetGate,
        remark: initialRemark ?? targetNode?.relay_remark ?? "",
        refs: [],
      };
      map.set(exitId, entry);
      return entry;
    };

    const pushRef = (entry: RelayExitEntry, ref: RelayExitEntry["refs"][number]) => {
      if (ref.nodeId && entry.refs.some((x) => x.nodeId === ref.nodeId)) return;
      entry.refs.push(ref);
    };

    for (const n of allNodes) {
      if (n.relay_exit_id) {
        const entry = ensure(n.relay_exit_id, n.id, n.relay_remark);
        for (const r of n.relay_refs ?? []) {
          const refNodeId = r.node_id ?? r.id;
          const gateObj = r.gate_id ? gateById.get(r.gate_id) : undefined;
          pushRef(entry, {
            nodeId: refNodeId,
            nodeName: r.node_name || r.name || (refNodeId ? `节点 #${refNodeId}` : "入口节点"),
            gateId: r.gate_id,
            gateName: r.gate_name || gateObj?.name || (r.gate_id ? `VPS #${r.gate_id}` : "未知 VPS"),
            online: r.gate_online ?? r.online ?? gateObj?.online,
            gate: gateObj,
          });
        }
      }
      if (n.exit?.kind === "node" && n.exit.id && n.exit.node_id) {
        const entry = ensure(n.exit.id, n.exit.node_id, n.exit.remark);
        const gateObj = gateById.get(n.gate_id);
        pushRef(entry, {
          nodeId: n.id,
          nodeName: n.name,
          gateId: n.gate_id,
          gateName: n.gate_name || gateObj?.name || `VPS #${n.gate_id}`,
          online: gateObj?.online,
          gate: gateObj,
        });
      }
    }

    return [...map.values()].sort((a, b) => a.exitId - b.exitId);
  }, [nodes.data, gates.data]);

  const exitHealthIds = useMemo(
    () => [...(items ?? []).map((e) => e.id), ...relayExits.map((r) => r.exitId)],
    [items, relayExits],
  );
  const exitHealthQuery = useObjectHealth("exit", exitHealthIds, { enabled: exitHealthIds.length > 0 });
  const exitHealthMap = useMemo(() => healthBucketsByKey(exitHealthQuery.data), [exitHealthQuery.data]);

  const owners = new Map<number | null, NonNullable<typeof catalog.data>["directory"]>();
  for (const group of catalog.data?.directory ?? []) {
    if (group.kind === "node") continue;
    const deployments = group.deployments.filter((exit) => exit.kind !== "node");
    if (deployments.length === 0) continue;
    const groups = owners.get(group.owner_user_id) ?? [];
    groups.push({ ...group, deployments });
    owners.set(group.owner_user_id, groups);
  }
  const refresh = async () => (await Promise.all([catalog.refetch(), nodes.refetch()]))[0].isSuccess;
  const closeEditor = () => {
    setCreating(false);
    detail.close();
  };

  useConsoleContext({ page: "落地代理", list: { total: (items?.length ?? 0) + relayExits.length, items: (items ?? []).slice(0, 20).map((exit) => ({ type: "exit", id: exit.id, name: exitTitle(exit) })) } });

  const probeableItems = (items ?? []).filter((exit) => exit.kind !== "blackhole");
  const probeableIds = new Set(probeableItems.map((e) => e.id));
  const selectedIds = picked.filter((id) => probeableIds.has(id));
  const allSelected = probeableItems.length > 0 && selectedIds.length === probeableItems.length;
  const togglePick = (id: number, checked: boolean) => {
    setPicked((prev) => (checked ? (prev.includes(id) ? prev : [...prev, id]) : prev.filter((x) => x !== id)));
  };

  return <div className="stack">
    <PageHeader
      size="data"
      title="落地代理"
      description={
        <span className="weir-sum">
          <span><b>{items?.length ?? "未知"}</b> 条可复用出口资料</span>
          {relayExits.length > 0 && <span><b>{relayExits.length}</b> 条跨 VPS 中转出口</span>}
        </span>
      }
      actions={
        <div className="flex flex-wrap gap-2">
          {probeableItems.length > 0 && (
            <Button variant="outline" onClick={() => setBatch({ ids: [] })}>
              <Activity aria-hidden />批量实测
            </Button>
          )}
          <Button data-tour="add-proxy" onClick={() => setCreating(true)}><Plus aria-hidden />添加落地代理</Button>
        </div>
      }
    />
    <MainlineBar current="proxies" />
    {probeableItems.length > 0 && (
      <div className="flex flex-wrap items-center justify-between gap-2">
        <CheckboxField
          checked={allSelected}
          onCheckedChange={(checked) => setPicked(checked ? probeableItems.map((e) => e.id) : [])}
          label={allSelected ? `已全选 ${probeableItems.length} 条可实测代理` : `全选可实测代理（${probeableItems.length}）`}
        />
        <BulkBar count={selectedIds.length} unit="条">
          <Button size="sm" variant="outline" onClick={() => setBatch({ ids: selectedIds })}>批量实测已选</Button>
          <Button size="sm" variant="outline" onClick={() => setPicked([])}>清空</Button>
        </BulkBar>
      </div>
    )}
    <div className="stack" data-tour="proxy-library">
      {exitHealthQuery.isError && (
        <div className="flex flex-wrap items-center gap-2 text-meta text-[var(--weir-ink-3)]">
          <span>24 小时健康条读取失败，当前显示为未知。</span>
          <Button type="button" size="xs" variant="ghost" onClick={() => void exitHealthQuery.refetch()}>
            重试
          </Button>
        </div>
      )}
      {catalog.isError && <State error={catalog.error} onRetry={refresh} />}
      {!catalog.data ? !catalog.isError && <State loading /> : !owners.size && !relayExits.length ? <State empty="还没有落地代理" detail="家宽 SOCKS5、静态 ISP 或外部节点存到这里，可被多台 VPS 与链式线路复用。" /> :
        [...owners.entries()].sort(([left], [right]) => (left ?? 0) - (right ?? 0)).map(([owner, groups]) => (
          <InsetGroup key={owner ?? "system"} title={owner == null ? "系统共享" : <ObjectLink to={{ type: "user", id: owner, name: `用户 #${owner}` }} />}>
            <InsetRows as="ul">
              {groups.flatMap((group) => group.deployments.map((exit) => (
                <ProxyRow
                  key={exit.id}
                  exit={exit}
                  gates={gates.data ?? []}
                  conflict={group.conflict ? group.reason : undefined}
                  healthBuckets={exitHealthMap.get(String(exit.id))}
                  healthFrom={exitHealthQuery.data?.buckets_from}
                  refresh={refresh}
                  checked={selectedIds.includes(exit.id)}
                  onToggle={exit.kind !== "blackhole" ? (c) => togglePick(exit.id, c) : undefined}
                  onEdit={() => detail.open(exit)}
                  onProbe={() => setProbe({ exit, tab: "single" })}
                  onConcurrencyProbe={() => setProbe({ exit, tab: "concurrency" })}
                  onPurityProbe={() => setProbe({ exit, tab: "purity" })}
                  onRenew={isRenewableExit(exit.kind) ? () => setRenewExitId(exit.id) : undefined}
                />
              )))}
            </InsetRows>
          </InsetGroup>
        ))}

      {relayExits.length > 0 && (
        <InsetGroup
          title={`节点中转出口（${relayExits.length}）`}
          description="跨 VPS 内部中转关系；备注在此统一维护，不在节点详情或出口选择器重复编辑。"
        >
          <InsetRows as="ul">
            {relayExits.map((entry) => (
              <RelayExitRow
                key={entry.exitId}
                entry={entry}
                highlighted={focusedExitId === entry.exitId}
                healthBuckets={exitHealthMap.get(String(entry.exitId))}
                healthFrom={exitHealthQuery.data?.buckets_from}
                onSaved={refresh}
              />
            ))}
          </InsetRows>
        </InsetGroup>
      )}
    </div>
    <PendingExits
      gates={gates.data ?? []}
      gateId={pendingGateParam ?? undefined}
      onGateChange={setPendingGateFilter}
      showScopeToggle
    />
    {edit && <ExitEditor key={edit === "new" ? "new" : edit.id} value={edit} nodes={nodes.data ?? []} nodesLoading={nodes.isPending} nodesError={nodes.error} onRetryNodes={() => void nodes.refetch()} gates={gates.data ?? []} gatesLoading={gates.isPending} gatesError={gates.error} onRetryGates={() => void gates.refetch()} close={closeEditor} saved={closeEditor} />}
    {probe && <ExitProbe exit={probe.exit} initialTab={probe.tab} base="/admin" gates={gates.data ?? []} loading={gates.isPending} error={gates.error} retry={() => void gates.refetch()} close={() => setProbe(null)} saved={() => void refresh()} />}
    {batch && <BatchProbeDialog kind="exit" role="admin" selectedIds={batch.ids} selectedCount={batch.ids.length} gates={gates.data ?? []} close={() => setBatch(null)} onFinished={() => void refresh()} />}
    {renewExit && (
      <AssetRenewDialog
        target={{
          kind: "exit",
          id: renewExit.id,
          name: renewExit.remark?.trim() || exitTitle(renewExit),
          exitKind: renewExit.kind,
          expires_at: renewExit.expires_at,
          expires_date: renewExit.expires_date,
          expiry_status: renewExit.expiry_status,
          expiry_days_left: renewExit.expiry_days_left,
          renewal_cycle: renewExit.renewal_cycle,
          renewal_amount_minor: renewExit.renewal_amount_minor,
          renewal_currency: renewExit.renewal_currency,
          provider_name: renewExit.provider_name,
          provider_url: renewExit.provider_url,
        }}
        close={() => setRenewExitId(null)}
        onRenewed={() => void refresh()}
        onConflictRefresh={refresh}
      />
    )}
  </div>;
}

interface ExitDeletePreview { preview: string[]; removes: { type: "node" | "chain" | "route"; id: number; name: string }[]; blocked_by_exits: number[]; preview_token: string }

function latestProbeSummary(exit: ExitItem): { tone: "neutral" | "bad"; text: string } | null {
  if (exit.kind === "blackhole") return null;
  const latest = pickExitProbe(exit);
  if (!latest) return { tone: "neutral", text: "尚未实测" };
  const sourceName = probeSourceLabel(latest);
  if (latest.ok) {
    const parts = [
      "最近实测通过",
      latest.latency_ms ? `${latest.latency_ms} ms` : undefined,
      relativeTime(latest.at),
      `来源 ${sourceName}`,
    ].filter(Boolean);
    return { tone: "neutral", text: parts.join(" · ") };
  }
  const err = latest.error?.trim() || "连接失败";
  const brief = err.length > 72 ? `${err.slice(0, 71)}…` : err;
  return { tone: "bad", text: `最近实测失败 · ${relativeTime(latest.at)} · 来源 ${sourceName} · ${brief}` };
}

function RelayExitRow({
  entry,
  highlighted,
  healthBuckets,
  healthFrom,
  onSaved,
}: {
  entry: RelayExitEntry;
  highlighted: boolean;
  healthBuckets?: HealthBucket[];
  healthFrom?: string;
  onSaved: () => Promise<boolean>;
}) {
  const client = useQueryClient();
  const toast = useToast();
  const [editingRemark, setEditingRemark] = useState(false);
  const [remarkDraft, setRemarkDraft] = useState(entry.remark);
  const [saving, setSaving] = useState(false);

  const targetName = entry.targetNode
    ? `${entry.targetNode.name}${entry.targetGate ? `（${entry.targetGate.name}）` : ""}`
    : `节点 #${entry.targetNodeId}`;
  const title = entry.remark.trim() || entry.targetNode?.name || `中转出口 #${entry.exitId}`;

  async function saveRemark() {
    if (saving) return;
    setSaving(true);
    try {
      await api(`/admin/exits/${entry.exitId}`, "PATCH", { remark: remarkDraft.trim() });
      setEditingRemark(false);
      await Promise.all([
        onSaved(),
        client.invalidateQueries({ queryKey: ["node", entry.targetNodeId] }),
        client.invalidateQueries({ queryKey: ["routes"] }),
        client.invalidateQueries({ queryKey: ["topology"] }),
      ]);
      toast("中转出口备注已更新", { tone: "ok" });
    } catch (err) {
      toast("更新备注失败", { tone: "bad", description: err instanceof Error ? err.message : String(err) });
    } finally {
      setSaving(false);
    }
  }

  return (
    <InsetRow
      as="li"
      {...dataObject({ type: "exit", id: entry.exitId })}
      data-highlighted={highlighted ? "1" : undefined}
      className="grid gap-[var(--weir-space-2)]"
    >
      <div className="flex flex-col gap-[var(--weir-space-2)] sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
            <strong className="min-w-0 break-words text-body" title={title}>{title}</strong>
            <Badge variant="soft" tone="info">节点中转</Badge>
            <span className="font-mono text-fine text-[var(--weir-ink-3)]">#{entry.exitId}</span>
          </div>
          <div className="flex flex-wrap items-center gap-x-[var(--weir-space-2)] gap-y-1 text-meta text-[var(--weir-ink-3)]">
            <span>落地节点：</span>
            <ObjectLink to={{ type: "node", id: entry.targetNodeId, name: targetName }} />
          </div>
          {editingRemark && (
            <div className="mt-[var(--weir-space-2)] flex flex-wrap items-center gap-[var(--weir-space-2)]">
              <Input
                className="max-w-[261px]"
                maxLength={100}
                aria-label={`编辑中转出口 ${title} 备注`}
                placeholder="输入备注（留空清除）"
                value={remarkDraft}
                disabled={saving}
                onChange={(e) => setRemarkDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    void saveRemark();
                  } else if (e.key === "Escape") {
                    setEditingRemark(false);
                  }
                }}
              />
              <Button type="button" size="xs" busy={saving} busyText="保存中…" onClick={() => void saveRemark()}>
                保存
              </Button>
              <Button type="button" size="xs" variant="ghost" disabled={saving} onClick={() => setEditingRemark(false)}>
                取消
              </Button>
            </div>
          )}
        </div>
        <ActionGroup wrap={false}>
          {!editingRemark && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => {
                setRemarkDraft(entry.remark);
                setEditingRemark(true);
              }}
            >
              <Pencil aria-hidden />
              {entry.remark ? "改备注" : "加备注"}
            </Button>
          )}
        </ActionGroup>
      </div>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-[var(--weir-space-2)] text-meta">
        <div className="flex min-w-0 flex-wrap items-center gap-x-[var(--weir-space-3)] gap-y-[var(--weir-space-1)]">
          <span className="text-[var(--weir-ink-3)]">引用入口</span>
          {entry.refs.length ? entry.refs.map((ref, idx) => {
            const lamp = exitGateLampMeta(ref.online, ref.gate);
            return (
              <span
                key={`${ref.nodeId ?? idx}-${ref.gateId ?? 0}`}
                className="inline-flex max-w-full items-center gap-[var(--weir-gap-5)]"
                title={lamp.label}
              >
                <StatusLamp size="sm" tone={lamp.tone} label={lamp.label} className={lamp.className} />
                {ref.nodeId ? (
                  <ObjectLink to={{ type: "node", id: ref.nodeId, name: `${ref.nodeName}（${ref.gateName}）` }} />
                ) : (
                  <span className="text-[var(--weir-ink-2)]">{ref.nodeName}（{ref.gateName}）</span>
                )}
              </span>
            );
          }) : <span className="text-[var(--weir-ink-3)]">当前没有入口节点引用</span>}
        </div>
        <HealthStrip
          buckets={healthBuckets}
          bucketsFrom={healthFrom}
          label={`${title} 近 24 小时健康`}
        />
      </div>
    </InsetRow>
  );
}

const CONN_SHORT_LABEL: Record<ConnSummaryLabel, string> = {
  "活跃 TCP": "活跃",
  "空闲 TCP": "空闲",
  UDP: "UDP",
  "累计回收": "已回收",
};

/** 仅在出口可续费且配置了到期日、续费周期或正数价格时显示「我已续费」按钮。 */
export function shouldShowExitRenewButton(
  exit: Pick<ExitItem, "expires_at" | "renewal_cycle" | "renewal_amount_minor">,
  renewable: boolean,
): boolean {
  if (!renewable) return false;
  return Boolean(
    exit.expires_at ||
      exit.renewal_cycle ||
      (exit.renewal_amount_minor != null && exit.renewal_amount_minor > 0),
  );
}

function ProxyRow({ exit, gates, conflict, healthBuckets, healthFrom, refresh, checked = false, onToggle, onEdit, onProbe, onConcurrencyProbe, onPurityProbe, onRenew }: { exit: ExitItem; gates: Gate[]; conflict?: string; healthBuckets?: HealthBucket[]; healthFrom?: string; refresh: () => Promise<boolean>; checked?: boolean; onToggle?: (checked: boolean) => void; onEdit: () => void; onProbe: () => void; onConcurrencyProbe: () => void; onPurityProbe: () => void; onRenew?: () => void }) {
  const confirm = useConfirm();
  const toast = useToast();
  const { masked } = usePrivacy();
  const action = useRowAction<number>({ invalidate: [["exits"], ["nodes"], ["gates"]] });
  const [preparing, setPreparing] = useState(false);
  const title = exit.remark?.trim() || exitTitle(exit);
  const referenceCount = exit.references.length;
  const uses = exit.uses ?? [];
  const busy = action.isBusy(exit.id);
  const [statusLabel, statusTone, statusReason] = objectStatus(exit.object_state);
  const badgeMeta = exitStateBadgeMeta(exit, statusLabel, statusTone);
  const showStateReason = !!exit.object_state && exit.object_state.status !== "ok" && exit.object_state.status !== "disabled" && !!statusReason;
  const probeItems = exit.kind === "blackhole" ? [] : buildExitProbeSummaryItems(exit, gates, relativeTime);
  const probeSummary = latestProbeSummary(exit);
  const connectionSummary = connSummary(exit.connections);
  const connectionGates = connByGate(exit.connections);
  const rawAddress = exit.address && exit.port ? `${exit.address.includes(":") ? `[${exit.address.replace(/^\[|\]$/g, "")}]` : exit.address}:${exit.port}` : exit.address;
  const displayAddress = rawAddress ? formatAddr(rawAddress, masked) : undefined;
  const metadata = [exit.label, rawAddress === title ? undefined : displayAddress, exit.udp === "unsupported" ? "仅 TCP" : undefined].filter(Boolean).join(" · ");
  const hasProvider = Boolean(exit.provider_name?.trim() || safeHttpUrl(exit.provider_url));
  const priceText = formatMinorMoney(exit.renewal_amount_minor, exit.renewal_currency);
  const cycleText = renewalCycleLabel(exit.renewal_cycle);
  const renewable = isRenewableExit(exit.kind);

  // 删除前向中心取级联预览：引用它的节点、链式代理与规则会一起删除，确认框逐项列出。
  async function remove() {
    if (busy || preparing) return;
    setPreparing(true);
    let plan: ExitDeletePreview;
    try {
      plan = await api(`/admin/exits/${exit.id}/delete-preview`) as ExitDeletePreview;
    } catch (error) {
      toast("无法读取删除影响", { tone: "bad", description: error instanceof Error ? error.message : String(error) });
      return;
    } finally {
      setPreparing(false);
    }
    if (plan.blocked_by_exits.length) {
      toast("暂时不能删除", { tone: "bad", description: `要一起删除的节点还被 ${plan.blocked_by_exits.length} 个代理用作出口节点，请先修改那些代理。` });
      return;
    }
    const ok = await confirm({
      title: `删除代理「${title}」？`,
      tone: "danger",
      confirmText: plan.removes.length ? "全部删除" : "删除",
      description: <div className="stack gap-[var(--weir-space-2)]">
        {plan.preview.slice(1).map((line) => <p key={line}>{line}</p>)}
        {plan.removes.length > 0 && <div className="flex flex-wrap gap-[var(--weir-space-2)]">
          {plan.removes.map((ref) => <Badge key={`${ref.type}:${ref.id}`} variant="soft" tone="neutral" className="max-w-full">{ref.name}</Badge>)}
        </div>}
        <p>删除后无法恢复。</p>
      </div>,
    });
    if (!ok) return;
    await action.run(exit.id, () => api(`/admin/exits/${exit.id}`, "DELETE", { preview_token: plan.preview_token }), "已删除", { detail: () => plan.removes.length ? `已一并删除 ${plan.removes.length} 个引用对象` : undefined });
    await refresh();
  }

  const hasTextActions =
    isLegacyDeletedGroupError(statusReason) ||
    exit.pin_mode === "pending_rebind" ||
    Boolean(shouldShowExitRenewButton(exit, renewable) && onRenew);
  return <InsetRow as="li" {...dataObject({ type: "exit", id: exit.id })} className="grid gap-[var(--weir-space-2)]">
    <div className="flex flex-col gap-[var(--weir-space-2)]">
      <div className="flex min-w-0 items-start justify-between gap-[var(--weir-space-2)]">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-[var(--weir-space-2)]">
          {onToggle && (
            <label className="inline-flex shrink-0 cursor-pointer items-center justify-center touch:min-h-[var(--weir-tap-touch)] touch:min-w-[var(--weir-tap-touch)]">
              <Checkbox
                aria-label={`选择 ${title}`}
                checked={checked}
                onCheckedChange={(v) => onToggle(v)}
              />
            </label>
          )}
          <strong className="min-w-0 break-words text-body" title={title}>{title}</strong>
          {!exit.enabled ? (
            <Badge variant="soft" tone="neutral">已停用</Badge>
          ) : exit.object_state ? (
            <Badge variant="soft" tone={badgeMeta.tone} title={statusReason}>{badgeMeta.label}</Badge>
          ) : null}
          {exit.kind === "socks5" && typeof exit.max_concurrency === "number" && exit.max_concurrency > 0 && (
            <Badge variant="soft" tone="info">准入 {exit.max_concurrency} 路</Badge>
          )}
          <ExitPinBadge exit={exit} />
          <ExpiryBadge status={exit.expiry_status} daysLeft={exit.expiry_days_left} expiresAt={exit.expires_at} expiresDate={exit.expires_date} showActive />
        </div>
        <ActionGroup wrap={false} className="shrink-0">
          {hasTextActions && (
            <span className="hidden items-center gap-[var(--weir-space-2)] sm:inline-flex">
              {isLegacyDeletedGroupError(statusReason) && (
                <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={busy} onClick={onEdit}>重新选择</Button>
              )}
              {exit.pin_mode === "pending_rebind" && (
                <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={busy} onClick={onEdit}>重新绑定</Button>
              )}
              {shouldShowExitRenewButton(exit, renewable) && onRenew && (
                <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={busy} onClick={onRenew}>我已续费</Button>
              )}
            </span>
          )}
          <Button size="icon-sm" variant="ghost" title="编辑" aria-label={`编辑 ${title}`} disabled={busy} onClick={onEdit}><Pencil aria-hidden /></Button>
          {exit.kind !== "blackhole" && (
            <Button size="icon-sm" variant="ghost" title="实测" aria-label={`实测 ${title}`} disabled={busy} onClick={onProbe}><Activity aria-hidden /></Button>
          )}
          <Menu>
            <MenuTrigger
              render={
                <Button
                  size="icon-sm"
                  variant="ghost"
                  title={preparing ? "正在读取删除影响" : busy ? "正在处理" : "更多操作"}
                  aria-label={`更多操作 ${title}`}
                  disabled={busy || preparing}
                >
                  <MoreHorizontal aria-hidden />
                </Button>
              }
            />
            <MenuContent align="end">
              {exit.kind !== "blackhole" && (
                <MenuItem disabled={busy} onClick={onConcurrencyProbe}>
                  <Gauge aria-hidden />
                  并发压测
                </MenuItem>
              )}
              {exit.kind !== "blackhole" && (
                <MenuItem disabled={busy} onClick={onPurityProbe}>
                  <ShieldCheck aria-hidden />
                  IP 纯净度检测
                </MenuItem>
              )}
              {exit.kind !== "blackhole" && <MenuSeparator />}
              <MenuItem
                disabled={busy || preparing}
                className="text-[var(--weir-bad-ink)] [&_svg]:!text-[var(--weir-bad-ink)]"
                onClick={() => void remove()}
              >
                <Trash2 aria-hidden />
                {preparing ? "正在读取删除影响…" : busy ? "正在删除…" : "删除"}
              </MenuItem>
            </MenuContent>
          </Menu>
        </ActionGroup>
      </div>
      <div className="min-w-0 space-y-1">
        <div className="break-words text-meta text-[var(--weir-ink-3)]">{metadata}</div>
        {(hasProvider || priceText || cycleText) && (
          <div className="flex flex-wrap items-center gap-x-[var(--weir-space-3)] gap-y-[var(--weir-gap-5)] text-meta text-[var(--weir-ink-3)]">
            {hasProvider && (
              <span className="inline-flex min-w-0 items-center gap-[var(--weir-gap-5)]">
                服务商：<ProviderExternalLink name={exit.provider_name} url={exit.provider_url} />
              </span>
            )}
            {(priceText || cycleText) && (
              <span>
                {priceText ? <span className="font-mono tabular-nums text-[var(--weir-ink-2)]">{priceText}</span> : null}
                {priceText && cycleText ? " / " : ""}
                {cycleText || null}
              </span>
            )}
          </div>
        )}
        {exit.billing_note && <div className="break-words text-meta text-[var(--weir-ink-3)]">财务备注：{exit.billing_note}</div>}
        {showStateReason && (
          <div
            className={`text-meta ${
              statusTone === "bad"
                ? "text-[var(--weir-bad-ink)]"
                : statusTone === "warn"
                  ? "text-[var(--weir-warn-ink)]"
                  : "text-[var(--weir-ink-3)]"
            }`}
          >
            {statusReason}
          </div>
        )}
        {probeItems.length > 0 && (
          <div className="flex min-w-0 flex-wrap items-center gap-[var(--weir-gap-5)]" aria-label="各来源实测汇总">
            {probeItems.map((item) => (
              <Badge
                key={item.key}
                variant="soft"
                tone={item.tone}
                className="h-auto max-w-full whitespace-normal py-0.5 text-left font-normal"
                title={item.reason ? `${item.sourceLabel} 未知 · ${item.reason}` : item.text}
              >
                <span className="min-w-0 break-words">{item.text}</span>
              </Badge>
            ))}
          </div>
        )}
        {probeItems.length === 0 && probeSummary && !(showStateReason && probeSummary.text === "尚未实测" && statusReason.includes("实测")) && (
          <div className={`break-words text-meta ${probeSummary.tone === "bad" ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-ink-3)]"}`}>
            {probeSummary.text}
          </div>
        )}
      </div>
      {hasTextActions && (
        <ActionGroup wrap className="sm:hidden">
          {isLegacyDeletedGroupError(statusReason) && (
            <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={busy} onClick={onEdit}>重新选择</Button>
          )}
          {exit.pin_mode === "pending_rebind" && (
            <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={busy} onClick={onEdit}>重新绑定</Button>
          )}
          {shouldShowExitRenewButton(exit, renewable) && onRenew && (
            <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={busy} onClick={onRenew}>我已续费</Button>
          )}
        </ActionGroup>
      )}
    </div>
    {conflict && <div className="text-meta text-[var(--weir-warn-ink)]">{conflict}</div>}
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-[var(--weir-space-2)] text-meta">
      <div className="flex min-w-0 flex-wrap items-center gap-x-[var(--weir-space-3)] gap-y-[var(--weir-space-1)]">
        <span className="text-[var(--weir-ink-3)]" title="圆点表示 VPS 在线状态，与出口实测结果无关">
          引用 VPS（在线状态）
        </span>
        {uses.length ? uses.map((use, i) => {
          const gid = use.gate_id ?? use.id;
          const gateObj = gid ? gates.find((g) => g.id === gid) : undefined;
          const lamp = exitGateLampMeta(use.online, gateObj);
          return (
            <span
              key={exitUseKey(use, i)}
              className="inline-flex max-w-full items-center gap-[var(--weir-gap-5)]"
              title={lamp.label}
            >
              <StatusLamp size="sm" tone={lamp.tone} label={lamp.label} className={lamp.className} />
              <ObjectLink to={{ type: "gate", id: gid, name: use.name ?? gateObj?.name ?? (gid ? `VPS #${gid}` : "VPS") }} className="max-w-full" />
            </span>
          );
        }) :
          <span className="text-[var(--weir-ink-3)]">{referenceCount ? "仅规则或链式引用" : "未引用"}</span>}
      </div>
      <span className="inline-flex min-w-0 flex-wrap items-center gap-x-[var(--weir-space-2)] text-[var(--weir-ink-3)]">
        <span className="whitespace-nowrap">24h 健康</span>
        <HealthStrip
          buckets={healthBuckets}
          bucketsFrom={healthFrom}
          label={`${title} 近 24 小时健康`}
        />
      </span>
    </div>
    <div className="flex min-w-0 flex-wrap items-center gap-x-[var(--weir-space-2)] gap-y-[var(--weir-gap-3)] text-meta text-[var(--weir-ink-3)]">
      <span>连接</span>
      {connectionSummary.known ? (
        <span className="min-w-0 break-words font-mono tabular-nums text-[var(--weir-ink-2)]">
          {connectionSummary.items.map((item, idx) => (
            <span key={item.label}>
              {idx > 0 && <span className="mx-1 text-[var(--weir-ink-3)]">·</span>}
              {CONN_SHORT_LABEL[item.label]} {item.value}
            </span>
          ))}
        </span>
      ) : (
        <span className="font-mono tabular-nums text-[var(--weir-ink-3)]">{connectionSummary.text}</span>
      )}
    </div>
    {connectionGates.length > 0 && (
      <Collapsible title={`各入口连接与配额（${connectionGates.length}）`}>
        <ul className="grid gap-[var(--weir-gap-5)] text-meta">
          {connectionGates.map((row) => (
            <li
              key={row.gate_id}
              className="flex min-w-0 flex-wrap items-center gap-x-[var(--weir-space-3)] gap-y-[var(--weir-gap-3)] border-t border-[var(--weir-line-soft)] pt-[var(--weir-gap-5)] first:border-t-0 first:pt-0"
            >
              <ObjectLink to={{ type: "gate", id: row.gate_id, name: row.gate_name || `VPS #${row.gate_id}` }} className="min-w-[10em] max-w-full" />
              <span className="min-w-0 break-words font-mono tabular-nums text-[var(--weir-ink-2)]">
                活跃 {row.active_tcp} · 空闲 {row.idle_tcp} · UDP {row.udp} · 已回收 {row.reaped_total} · 配额 {row.quota}
              </span>
            </li>
          ))}
        </ul>
      </Collapsible>
    )}
    {referenceCount > 0 && <Collapsible title={`被 ${referenceCount} 个对象引用 · 删除时一并删除`}>
      <div className="flex flex-wrap gap-[var(--weir-space-2)]">
        {exit.references.map((ref) => <Badge key={`${ref.type}:${ref.id}`} variant="soft" tone="neutral" className="max-w-full">
          <ObjectLink to={{ type: ref.type, id: ref.id, name: ref.name.split("\n")[0], owner: ref.owner }} className="max-w-full" />
        </Badge>)}
      </div>
    </Collapsible>}
  </InsetRow>;
}

function ExitEditor({
  value,
  nodes,
  nodesLoading,
  nodesError,
  onRetryNodes,
  gates,
  gatesLoading,
  gatesError,
  onRetryGates,
  close,
  saved,
}: {
  value: ExitItem | "new";
  nodes: NodeItem[];
  nodesLoading: boolean;
  nodesError: unknown;
  onRetryNodes: () => void;
  gates: Gate[];
  gatesLoading: boolean;
  gatesError: unknown;
  onRetryGates: () => void;
  close: () => void;
  saved: () => void;
}) {
  const old = value === "new" ? undefined : value;
  const [baselineOld, setBaselineOld] = useState<ExitItem | undefined>(old);
  const [spec, setSpec] = useState<ExitSpec>(old ? exitInput(old) : { kind: "socks5" });
  const [enabled, setEnabled] = useState(old?.enabled ?? true), confirm = useConfirm();
  const [pinMode, setPinMode] = useState<ExitPinMode>(old?.pin_mode || "unrestricted");
  const [pinnedGateId, setPinnedGateId] = useState<number | null>(old?.pinned_gate_id ?? null);
  const [needsOfflineConfirm, setNeedsOfflineConfirm] = useState(false);
  const [confirmOffline, setConfirmOffline] = useState(false);
  const [initExp, setInitExp] = useState(() => expiryDateInput(old));
  const [expiresAt, setExpiresAt] = useState(initExp);
  const [billingNote, setBillingNote] = useState(old?.billing_note ?? "");
  const [providerName, setProviderName] = useState(old?.provider_name ?? "");
  const [providerUrl, setProviderUrl] = useState(old?.provider_url ?? "");
  const [renewalCycle, setRenewalCycle] = useState<RenewalCycle | "">(old?.renewal_cycle ?? "");
  const [renewalAmountInput, setRenewalAmountInput] = useState(() =>
    formatMinorInput(old?.renewal_amount_minor, old?.renewal_currency),
  );
  const [renewalCurrency, setRenewalCurrency] = useState((old?.renewal_currency ?? "").toUpperCase());
  const [renewOpen, setRenewOpen] = useState(false);
  const [applications, setApplications] = useState<ExitItem["applications"]>();
  const [admission, setAdmission] = useState<AdmissionDraft>(() => admissionDraftFromExit(old));
  const [admissionOpen, setAdmissionOpen] = useState(false);
  const [admissionErrors, setAdmissionErrors] = useState<Partial<Record<AdmissionKey, string>>>({});
  const isSocks5 = spec.kind === "socks5";
  const admissionOff = isAdmissionOff(admission.max_concurrency);
  const supportsPin = spec.kind !== "blackhole" && spec.kind !== "freedom";
  const supportsExpiry = isRenewableExit(spec.kind);
  const canRenewHere = Boolean(baselineOld && isRenewableExit(baselineOld.kind));
  const specChanged = !baselineOld || exitSpecConnectionChanged(baselineOld, spec);
  const enabledChanged = !baselineOld || enabled !== baselineOld.enabled;
  const pinChanged = supportsPin && pinMode !== "pending_rebind" && (
    pinMode !== (baselineOld?.pin_mode || "unrestricted") ||
    (pinMode === "pinned" ? pinnedGateId : null) !== (baselineOld?.pinned_gate_id ?? null)
  );
  const affectsReferences = Boolean(baselineOld?.references.length && (specChanged || enabledChanged || pinChanged));
  const assetDraft = {
    providerName,
    providerUrl,
    renewalCycle,
    renewalAmountInput,
    renewalCurrency,
  };
  const save = useFormAction(async (track) => {
    if (affectsReferences && !await confirm({ title: "确认修改共享落地代理？", description: "以下对象都会受影响：" + baselineOld!.references.map(r => r.name).join("、"), confirmText: "保存并影响全部引用" })) return false;
    const nextSpec: ExitSpec = isSocks5
      ? { ...spec, ...admissionPayload(spec.kind, admission, baselineOld) }
      : spec;
    const payload = buildExitPayload({
      old: baselineOld,
      spec: nextSpec,
      enabled,
      supportsPin,
      pinMode,
      pinnedGateId,
      confirmOffline,
      expiry: supportsExpiry ? { expiresAt, initExpiresAt: initExp, billingNote } : undefined,
    });
    if (supportsExpiry) {
      Object.assign(payload, buildAssetFieldsPatch(assetDraft, baselineOld, !baselineOld));
    }
    return api(baselineOld ? `/admin/exits/${baselineOld.id}` : "/admin/exits", baselineOld ? "PATCH" : "POST", payload, track);
  }, {
    onDetach: close,
    fields: {
      ...exitErrorFields(spec.kind),
      ...admissionErrorFields,
      invalid_remark: "remark",
      exit_gate_rejected: "kind",
      ...exitPinErrorFields,
      invalid_expires_at: "expires_at",
      invalid_billing_note: "billing_note",
      invalid_provider_name: "provider_name",
      invalid_provider_url: "provider_url",
      invalid_renewal_cycle: "renewal_cycle",
      invalid_renewal_amount: "renewal_amount_minor",
      invalid_renewal_currency: "renewal_currency",
      invalid_renewal_pricing: "renewal_amount_minor",
    },
    invalidate: [["exits"], ["notices"], ASSETS_SUMMARY_QUERY_KEY],
    onError: (err) => {
      if (err instanceof ApiError && err.code === "exit_pin_confirm_offline") {
        setNeedsOfflineConfirm(true);
      }
      if (err instanceof ApiError && err.code in admissionErrorFields) {
        setAdmissionOpen(true);
      }
    },
    onSuccess: (r) => {
      if (r && typeof r === "object" && "applications" in r) setApplications((r as ExitItem).applications);
      if (r !== false && !(r as ExitItem | undefined)?.applications?.some(item => item.status !== "applied")) saved();
    },
  });
  const formErrors = useMemo(
    () => (Object.keys(admissionErrors).length > 0 ? { ...admissionErrors, ...save.errors } : save.errors),
    [admissionErrors, save.errors],
  );
  const updateAdmission = (key: AdmissionKey, value: string) => {
    setAdmission((prev) => ({ ...prev, [key]: value }));
    setAdmissionErrors((prev) => {
      if (!(key in prev) && !(key === "max_concurrency" && isAdmissionOff(value))) return prev;
      const next = { ...prev };
      delete next[key];
      if (key === "max_concurrency" && isAdmissionOff(value)) {
        delete next.queue_ms;
        delete next.idle_evict_sec;
      }
      return next;
    });
  };
  useConsoleContext({
    dialog: { title: baselineOld ? "编辑落地代理" : "添加落地代理" },
    form: isSocks5
      ? [
          field("max_concurrency", "最大并发（0 = 关闭）", admission.max_concurrency),
          field("queue_ms", "排队等待上限（毫秒）", admissionOff ? ADMISSION_DEFAULTS.queue_ms : admission.queue_ms),
          field("idle_evict_sec", "空闲回收（秒）", admissionOff ? ADMISSION_DEFAULTS.idle_evict_sec : admission.idle_evict_sec),
        ]
      : undefined,
  });
  const handleSubmit = (formEl: HTMLFormElement) => {
    if (isSocks5) {
      const localAdmErrors = validateAdmission(admission);
      setAdmissionErrors(localAdmErrors);
      if (Object.keys(localAdmErrors).length > 0) {
        setAdmissionOpen(true);
        requestAnimationFrame(() => formEl.querySelector<HTMLElement>("[aria-invalid=true]")?.focus());
        return;
      }
    } else if (Object.keys(admissionErrors).length > 0) {
      setAdmissionErrors({});
    }
    if (supportsExpiry) {
      const localErrors = validateAssetFields(assetDraft);
      if (Object.keys(localErrors).length > 0) {
        formEl.querySelector<HTMLElement>("[aria-invalid=true]")?.focus();
        return;
      }
    }
    void save.submit();
  };
  return <Dialog open onOpenChange={o => !o && !save.busy && close()}><DialogContent size="lg"><DialogTitle>{baselineOld ? "编辑落地代理" : "添加落地代理"}</DialogTitle><DialogDescription>保存可供节点与链式线路复用的连接资料；仅改到期、服务商或财务字段不会重测或重载，已被引用时修改线路须验证通过后才替换。</DialogDescription>{baselineOld && <ObjectContext type="exit" objectKey={baselineOld.id} compact />}<Form busy={save.busy} errors={formErrors} onSubmit={e => handleSubmit(e.currentTarget)}><ExitFields savedSecrets={baselineOld?.kind === spec.kind ? { password: baselineOld.has_password, link: baselineOld.has_link } : undefined} admin={!baselineOld?.owner_user_id} sourcePath={baselineOld?.owner_user_id ? `/admin/users/${baselineOld.owner_user_id}/chain-sources` : "/admin/chain-sources"} value={spec} onChange={(next) => { setSpec(next); if (next.kind !== "socks5" && Object.keys(admissionErrors).length > 0) setAdmissionErrors({}); }} nodes={nodes} nodesLoading={nodesLoading} nodesError={nodesError} onRetryNodes={onRetryNodes} nodeHint="需要另一台 VPS 的节点" />
    {isSocks5 && (
      <Collapsible
        variant="section"
        title="并发准入（进阶）"
        summary={admissionOff ? "已关闭" : validateAdmission(admission).max_concurrency ? "待修正" : `上限 ${admission.max_concurrency} 路`}
        open={admissionOpen}
        onOpenChange={setAdmissionOpen}
      >
        <div className="grid min-w-0 gap-[var(--weir-gap-9)]">
          <FormGrid cols={3}>
            <Field name="max_concurrency" label="最大并发（0 = 关闭）" hint="范围 0–512，默认 0（关闭）">
              <Input
                inputMode="numeric"
                value={admission.max_concurrency}
                disabled={save.busy}
                onChange={(e) => updateAdmission("max_concurrency", e.target.value)}
              />
            </Field>
            <Field name="queue_ms" label="排队等待上限（毫秒）" hint="范围 100–2500，默认 1500">
              <Input
                inputMode="numeric"
                value={admissionOff ? String(ADMISSION_DEFAULTS.queue_ms) : admission.queue_ms}
                disabled={save.busy || admissionOff}
                onChange={(e) => updateAdmission("queue_ms", e.target.value)}
              />
            </Field>
            <Field name="idle_evict_sec" label="空闲回收（秒）" hint="范围 30–3600，默认 120">
              <Input
                inputMode="numeric"
                value={admissionOff ? String(ADMISSION_DEFAULTS.idle_evict_sec) : admission.idle_evict_sec}
                disabled={save.busy || admissionOff}
                onChange={(e) => updateAdmission("idle_evict_sec", e.target.value)}
              />
            </Field>
          </FormGrid>
          <p className="text-meta text-[var(--weir-ink-3)]">
            超过上限时先回收最久空闲连接，否则排队，超时快速断开；住宅代理 10–20 并发硬上限约可稳定服务 5 人。
          </p>
        </div>
      </Collapsible>
    )}
    {baselineOld && <ExitCredentials exit={baselineOld} />}
    {supportsPin && (
      <FormSection title="单源入口锁定">
        <ExitPinFields
          pinMode={pinMode}
          pinnedGateId={pinnedGateId}
          pinnedGateName={baselineOld?.pinned_gate_name}
          gates={gates}
          gatesLoading={gatesLoading}
          gatesError={gatesError}
          onRetryGates={onRetryGates}
          onChange={(mode, gid) => {
            setPinMode(mode);
            setPinnedGateId(gid);
            setNeedsOfflineConfirm(false);
            setConfirmOffline(false);
            if (baselineOld?.pin_mode === "pending_rebind" && !enabled) setEnabled(true);
          }}
          needsOfflineConfirm={needsOfflineConfirm}
          confirmOffline={confirmOffline}
          onConfirmOffline={setConfirmOffline}
          disabled={save.busy}
        />
      </FormSection>
    )}
    {supportsExpiry && (
      <FormSection
        title="到期、服务商与财务"
        actions={
          canRenewHere ? (
            <Button type="button" size="sm" variant="outline" disabled={save.busy} onClick={() => setRenewOpen(true)}>
              我已续费
            </Button>
          ) : undefined
        }
      >
        <ExpiryFields
          expiresAt={expiresAt}
          onExpiresAt={setExpiresAt}
          billingNote={billingNote}
          onBillingNote={setBillingNote}
          providerName={providerName}
          onProviderName={setProviderName}
          providerUrl={providerUrl}
          onProviderUrl={setProviderUrl}
          renewalCycle={renewalCycle}
          onRenewalCycle={setRenewalCycle}
          renewalAmountInput={renewalAmountInput}
          onRenewalAmountInput={setRenewalAmountInput}
          renewalCurrency={renewalCurrency}
          onRenewalCurrency={setRenewalCurrency}
          disabled={save.busy}
        />
      </FormSection>
    )}
    <SwitchGroup><SwitchField placement="end" label="启用此落地代理" description="关闭后不可被新建节点与分流规则选用" checked={enabled} onCheckedChange={setEnabled} /></SwitchGroup>{affectsReferences ? <Notice>影响对象：{baselineOld!.references.map(r => r.name).join("、")}</Notice> : null}{applications?.length ? <Notice>{applications.map(item => `${item.name?.trim() || (item.gate_id != null && item.gate_id > 0 ? `VPS ${item.gate_id}` : "未知 VPS")}：${item.status === "applied" ? "已替换" : item.status === "waiting" ? "等待重试" : item.status === "kept" ? "保留原配置" : "未应用"}${item.reason ? `，${item.reason}` : ""}`).join("；")}</Notice> : null}<DialogFooter error={save.error} status={<WaitText wait={save.wait} />}><Button type="button" variant="ghost" onClick={close} disabled={save.busy}>取消</Button><Button type="submit" busy={save.busy} busyText="正在保存…">保存</Button></DialogFooter></Form>
    {renewOpen && baselineOld && canRenewHere && (
      <AssetRenewDialog
        target={{
          kind: "exit",
          id: baselineOld.id,
          name: baselineOld.remark?.trim() || exitTitle(baselineOld),
          exitKind: baselineOld.kind,
          expires_at: baselineOld.expires_at,
          expires_date: initExp,
          expiry_status: baselineOld.expiry_status,
          expiry_days_left: baselineOld.expiry_days_left,
          renewal_cycle: renewalCycle,
          renewal_amount_minor: baselineOld.renewal_amount_minor,
          renewal_currency: renewalCurrency || baselineOld.renewal_currency,
          provider_name: providerName.trim() || baselineOld.provider_name,
          provider_url: providerUrl.trim() || baselineOld.provider_url,
        }}
        close={() => setRenewOpen(false)}
        onRenewed={(updated) => {
          const nextExit = updated as ExitItem;
          const nextDate = expiryDateInput(nextExit);
          setBaselineOld(nextExit);
          setInitExp(nextDate);
          setExpiresAt(nextDate);
        }}
        onConflictRefresh={async () => {
          const list = (await api("/admin/exits")) as { items: ExitItem[] };
          const fresh = list.items.find((x) => x.id === baselineOld.id);
          if (fresh) {
            const freshDate = expiryDateInput(fresh);
            setBaselineOld(fresh);
            setInitExp(freshDate);
            setExpiresAt(freshDate);
          }
        }}
      />
    )}
    </DialogContent></Dialog>;
}

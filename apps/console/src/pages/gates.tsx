import { recordFolderMotion } from "../lib/folder-motion";
import { SyncLine } from "../components/sync-line";
import { GateManagement } from "../components/gate-management";
// VPS 与节点：上方切换「VPS」（玻璃文件夹 + 3 层信息密度）、「全部节点」与「已退役归档」。
import { useState, useMemo, useCallback, useRef, useEffect } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { useLiveRefetch, useQuery } from "../lib/query";
import {
  ActionGroup,
  Badge,
  BorderBeam,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  FolderGrid,
  FolderSlot,
  GlassFolder,
  InlineMorph,
  InsightBanner,
  InsetGroup,
  InsetRow,
  InsetRows,
  MetricStrip,
  Notice,
  PageHeader,
  PageState,
  SearchInput,
  Segmented,
  SkeletonCards,
  SlideToConfirm,
  StackedTags,
  useToast,
  type FolderStatus,
  type FolderTraffic,
  type StackedTagItem,
} from "@weir/ui";
import { Archive, Plus, Server, Trash2 } from "lucide-react";
import { useDialogParam } from "../components/object-link";
import { nodeChainRoute } from "../components/node-summary";
import { NodeDetail } from "../components/node-detail";
import { GateEdit } from "../components/gate-edit";
import { MainlineBar } from "../components/mainline-bar";
import {
  ASSETS_SUMMARY_QUERY_KEY,
  AssetRenewDialog,
  ProviderExternalLink,
  RENEWAL_CYCLES,
  formatMinorMoney,
  getCurrencyDecimals,
  renewalCycleLabel,
  safeHttpUrl,
} from "../components/expiry-fields";
import { formatHost, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { GateDetail } from "../components/gate-detail";
import { GateTraffic } from "../components/gate-traffic";
import { HistoryCharts } from "../components/history-charts";
import { GateRateHistory } from "../components/gate-rate-history";
import { freshHost } from "../components/resource-usage";
import { api } from "../api";
import { State } from "../components/feedback";
import { InviteGate } from "../components/invite-gate";
import { CertManager } from "../components/cert-manager";
import { NodeWizard } from "../components/node-wizard";
import { useConsoleContext } from "../lib/console-context";
import { bytes, date, isScoutGate, type GateRole } from "../lib/models";
import { rateText } from "../lib/linkmap";
import {
  isNodeUsable,
  isRelayNode,
  objectStatus,
  nodeStatus,
  protocolNames,
  relativeTime,
  type AssetSummary,
  type Gate,
  type GateArchiveItem,
  type NodeItem,
} from "../lib/core";
import { GettingStarted } from "../components/getting-started";
import { GateNodeTable } from "../components/gate-node-table";
import { confidenceText, draftOriginLabel, reopenDrafts, useDrafts } from "../components/draft-confirm";

type GateWithRole = Gate & { role?: GateRole };

const emptyNodes: NodeItem[] = [];

type GateFilter = "all" | "online" | "attention" | "offline" | "expiring" | "traffic";
const validGateFilters = new Set<GateFilter>(["all", "online", "attention", "offline", "expiring", "traffic"]);

function isGateFilter(v: string | null): v is GateFilter {
  return v !== null && validGateFilters.has(v as GateFilter);
}

// 文件夹右上角的主运行状态标签：聚焦在线/离线/配置应用状态，避免掩盖生命周期或资产到期标签。
function gateFolderStatus(g: Gate): FolderStatus | null {
  const [label, stateTone] = objectStatus(g.object_state);
  if (stateTone !== "ok") {
    return { tone: stateTone === "bad" ? "bad" : stateTone === "warn" ? "warn" : "neutral", text: label };
  }
  return null;
}

// 统一页头「N 件事要处理」与「需要注意」筛选口径。
function gateNeedsAttention(g: Gate): boolean {
  if (g.status !== "active") return false;
  if (!g.online || g.state === "failed" || g.state === "pending") return true;
  if (objectStatus(g.object_state)[1] !== "ok") return true;
  const certDays = g.host?.health?.cert_days;
  if (typeof certDays === "number" && Number.isFinite(certDays) && certDays <= 7) return true;
  if (g.expiry_status === "expired" || g.expiry_status === "expiring") return true;
  if (g.traffic_state === "warning" || g.traffic_state === "critical") return true;
  return false;
}

function gateIsExpiring(g: Gate): boolean {
  return g.expiry_status === "expiring" || g.expiry_status === "expired";
}

function gateIsTrafficTight(g: Gate): boolean {
  return g.traffic_state === "warning" || g.traffic_state === "critical";
}

function buildFolderTraffic(g: Gate): FolderTraffic | undefined {
  if (!g.traffic_state || g.traffic_state === "unset") return undefined;
  const resetText =
    g.reset_in_days != null
      ? g.reset_in_days === 0
        ? "今日重置"
        : `${g.reset_in_days} 天后重置`
      : "周期未同步";
  const tone: FolderTraffic["tone"] =
    g.traffic_state === "critical"
      ? "bad"
      : g.traffic_state === "warning"
        ? "warn"
        : g.traffic_state === "ok"
          ? "ok"
          : "neutral";
  const usedBytes = typeof g.traffic_used === "number" && Number.isFinite(g.traffic_used) ? g.traffic_used : null;
  const quotaBytes = typeof g.traffic_quota === "number" && Number.isFinite(g.traffic_quota) ? g.traffic_quota : 0;
  const hasRatio = quotaBytes > 0 && usedBytes != null;
  const percent = hasRatio ? (usedBytes / quotaBytes) * 100 : null;
  return {
    percent,
    tone,
    caption: `周期流量 · ${resetText}`,
    text: hasRatio ? `${bytes(usedBytes)} / ${bytes(quotaBytes)} (${Math.round(percent!)}%)` : "未知",
  };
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

function formatPlace(place: Gate["place"], masked: boolean): string {
  if (!place) return "地域未知";
  if (typeof place === "string") return maskSensitiveText(place, masked) || "地域未知";
  if (place.known === false) return "地域未知";
  const region = [place.country, place.city || place.region].filter(Boolean).join(" · ");
  const isp = place.isp || place.org || "";
  const text = [region, isp ? maskSensitiveText(isp, masked) : ""].filter(Boolean).join(" · ");
  return text || "地域未知";
}

function formatPctValue(v: number | null | undefined): string {
  if (typeof v !== "number" || !Number.isFinite(v)) return "未知";
  return `${v.toFixed(1)}%`;
}

export function GatesPage() {
  const toast = useToast();
  const client = useQueryClient();
  const { masked } = usePrivacy();
  const gatesInterval = useLiveRefetch<GateWithRole[]>(
    (q) =>
      (q.state.data ?? []).some(
        (g) => g.self_update?.state === "downloading" || g.self_update?.state === "replacing",
      )
        ? 2000
        : 10_000,
    120_000,
  );
  const nodesInterval = useLiveRefetch(10_000, 120_000);

  const gates = useQuery({
    queryKey: ["gates"],
    queryFn: async () => (await api("/admin/gates")).items as GateWithRole[],
    refetchInterval: gatesInterval,
  });
  const nodes = useQuery({
    queryKey: ["nodes"],
    queryFn: async () => (await api("/admin/nodes")).items as NodeItem[],
    refetchInterval: nodesInterval,
  });
  const laya = useQuery({ queryKey: ["laya"], queryFn: () => api("/admin/defense/laya") as Promise<{ enabled: boolean }> });
  const localGate = useQuery({ queryKey: ["local-gate"], queryFn: () => api("/admin/center/local-gate") as Promise<{ state: string }> });
  const assetSummary = useQuery({ queryKey: ASSETS_SUMMARY_QUERY_KEY, queryFn: () => api("/admin/assets/summary") as Promise<AssetSummary> });
  const [invite, setInvite] = useState(false);
  // wizard：建节点向导；数字是从某台 VPS 的「＋ 协议」打开的（这台 VPS 已选好）
  const [wizard, setWizard] = useState<number | "any" | null>(null);
  const [edit, setEdit] = useState<Gate | null>(null);
  const [renewGateId, setRenewGateId] = useState<number | null>(null);
  const [archiveTarget, setArchiveTarget] = useState<GateArchiveItem | null>(null);
  const [archivePurgeTarget, setArchivePurgeTarget] = useState<GateArchiveItem | null>(null);
  const [archiveDeleting, setArchiveDeleting] = useState(false);
  const [archiveDeleteErr, setArchiveDeleteErr] = useState("");

  const listedGates = gates.data ?? [];

  const [params, setParams] = useSearchParams();
  const focusParam = params.get("focus") ?? "";
  const rawView = params.get("view");
  const view =
    rawView === "nodes" || focusParam.startsWith("node:")
      ? "nodes"
      : rawView === "archives"
        ? "archives"
        : "vps";
  const setView = (next: string) =>
    setParams(
      (p) => {
        if (next === "nodes" || next === "archives") p.set("view", next);
        else p.delete("view");
        return p;
      },
      { replace: true },
    );

  const archives = useQuery({
    queryKey: ["gate-archives"],
    enabled: view === "archives",
    queryFn: async () => ((await api("/admin/gate-archives"))?.items ?? []) as GateArchiveItem[],
  });

  const refresh = () => Promise.all([gates.refetch(), nodes.refetch(), assetSummary.refetch()]);

  const rawFilter = params.get("filter");
  const filter: GateFilter = isGateFilter(rawFilter) ? rawFilter : "all";
  const searchQuery = params.get("q") ?? "";

  const setFilter = useCallback(
    (next: GateFilter) =>
      setParams(
        (p) => {
          if (next === "all") p.delete("filter");
          else p.set("filter", next);
          return p;
        },
        { replace: true },
      ),
    [setParams],
  );

  const setSearchQuery = useCallback(
    (next: string) =>
      setParams(
        (p) => {
          if (next) p.set("q", next);
          else p.delete("q");
          return p;
        },
        { replace: true },
      ),
    [setParams],
  );

  const jumpToGateFilter = useCallback(
    (next: GateFilter) =>
      setParams(
        (p) => {
          p.delete("view");
          if (next === "all") p.delete("filter");
          else p.set("filter", next);
          return p;
        },
        { replace: true },
      ),
    [setParams],
  );

  const clearGateFilters = useCallback(
    () =>
      setParams(
        (p) => {
          p.delete("filter");
          p.delete("q");
          return p;
        },
        { replace: true },
      ),
    [setParams],
  );

  useEffect(() => {
    const newParam = params.get("new");
    const editId = Number(params.get("edit"));
    if (newParam === "any") setWizard("any");
    else {
      const id = Number(newParam);
      if (id > 0 && gates.data?.some((g) => g.id === id && !isScoutGate(g))) setWizard(id);
    }
    if (params.get("invite") === "1") setInvite(true);
    if (editId > 0) {
      const target = gates.data?.find((g) => g.id === editId);
      if (target) setEdit(target);
    }
  }, [params, gates.data]);

  const clearAction = () =>
    setParams(
      (p) => {
        p.delete("new");
        p.delete("edit");
        p.delete("invite");
        return p;
      },
      { replace: true },
    );

  // useDialogParam 始终接收全量 gates.data / nodes.data，保证筛选条件变化不影响详情窗状态。
  const detailParam = useDialogParam("gate", gates.data, gates.isSuccess);
  const nodeParam = useDialogParam("node", nodes.data, nodes.isSuccess);
  const detail = detailParam.current;
  const expanded = Number(params.get("expand"));
  const setExpanded = (id: string | null) =>
    setParams((p) => {
      if (id) p.set("expand", id);
      else p.delete("expand");
      return p;
    });
  const openNode = useCallback((n: NodeItem) => nodeParam.open(n), [nodeParam]);
  const previousGroups = useRef(new Map<number, NodeItem[]>());
  const grouped = useMemo(() => {
    const groups = new Map<number, NodeItem[]>();
    for (const n of nodes.data ?? []) {
      const list = groups.get(n.gate_id) ?? [];
      list.push(n);
      groups.set(n.gate_id, list);
    }
    for (const [id, list] of groups) {
      const previous = previousGroups.current.get(id);
      if (previous?.length === list.length && list.every((n, i) => n === previous[i])) groups.set(id, previous);
    }
    previousGroups.current = groups;
    return groups;
  }, [nodes.data]);

  const certs = params.get("certs") === "1";
  const setCerts = (on: boolean) =>
    setParams(
      (p) => {
        if (on) p.set("certs", "1");
        else p.delete("certs");
        return p;
      },
      { replace: !on },
    );

  // Fix 4 & 6：基于 activeGates 统计，且仅统计在线待应用（onlinePending），与 <SyncLine /> 不重复刷屏。
  const activeGates = useMemo(() => listedGates.filter((g) => g.status === "active"), [listedGates]);
  const failed = activeGates
    .filter((g) => g.state === "failed")
    .map((g) => `VPS「${g.name}」配置应用失败：${maskSensitiveText(g.last_error, masked)}`);
  const onlinePending = activeGates
    .filter((g) => g.online && g.state === "pending")
    .map((g) => `VPS「${g.name}」配置待生效`);
  const offline = activeGates.filter((g) => !g.online).map((g) => `VPS「${g.name}」离线`);
  const certIssues = activeGates
    .filter((g) => typeof g.host?.health?.cert_days === "number" && Number.isFinite(g.host.health.cert_days) && g.host.health.cert_days <= 7)
    .map((g) => `VPS「${g.name}」证书${(g.host?.health?.cert_days ?? 0) <= 0 ? "已过期" : `剩 ${g.host?.health?.cert_days} 天到期`}`);
  const expiryIssues = activeGates
    .filter(gateIsExpiring)
    .map((g) => `VPS「${g.name}」${g.expiry_status === "expired" ? "已到期" : "即将到期"}`);
  const trafficIssues = activeGates
    .filter(gateIsTrafficTight)
    .map((g) => `VPS「${g.name}」供应商流量${g.traffic_state === "critical" ? "已达 95%" : "已达 80%"}`);

  const topNotice =
    failed.length > 0
      ? (failed.length === 1 ? failed[0] : `${failed.length} 台 VPS 配置应用失败`)
      : onlinePending.length > 0
        ? (onlinePending.length === 1 ? onlinePending[0] : `${onlinePending.length} 台在线 VPS 配置待生效`)
        : offline.length > 0
          ? (offline.length === 1 ? offline[0] : `${offline.length} 台 VPS 离线`)
          : certIssues.length > 0
            ? (certIssues.length === 1 ? certIssues[0] : `${certIssues.length} 台 VPS 证书需关注`)
            : expiryIssues.length > 0
              ? (expiryIssues.length === 1 ? expiryIssues[0] : `${expiryIssues.length} 台 VPS 已到期或即将到期`)
              : trafficIssues.length > 0
                ? (trafficIssues.length === 1 ? trafficIssues[0] : `${trafficIssues.length} 台 VPS 供应商流量紧张`)
                : null;

  useConsoleContext({
    page: "VPS 与节点",
    list: {
      total: activeGates.length,
      filters: { 视图: view, 筛选: filter, 搜索: searchQuery },
      items: activeGates.slice(0, 20).map((g) => ({ type: "gate", name: g.name, id: g.id })),
    },
    notices: [...failed, ...onlinePending, ...offline, ...certIssues, ...expiryIssues, ...trafficIssues],
  });
  useConsoleContext(detail ? { object: { type: "gate", name: detail.name, id: detail.id }, dialog: { title: "VPS 详情" } } : null);

  const drafts = useDrafts();
  const hasColocatedGate = listedGates.some((g) => Boolean(g.colocated));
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
  const offlineCount = activeGates.filter((g) => !g.online).length;
  const attention = activeGates.filter(gateNeedsAttention).length;
  const expiringCount = activeGates.filter(gateIsExpiring).length;
  const trafficTightCount = activeGates.filter(gateIsTrafficTight).length;

  const filteredGates = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return activeGates.filter((g) => {
      switch (filter) {
        case "online":
          if (!g.online) return false;
          break;
        case "attention":
          if (!gateNeedsAttention(g)) return false;
          break;
        case "offline":
          if (g.online) return false;
          break;
        case "expiring":
          if (!gateIsExpiring(g)) return false;
          break;
        case "traffic":
          if (!gateIsTrafficTight(g)) return false;
          break;
      }
      if (!q) return true;
      return [g.name, g.public_host, g.hostname, g.provider_name, g.billing_note]
        .filter((s): s is string => Boolean(s))
        .some((s) => s.toLowerCase().includes(q));
    });
  }, [activeGates, filter, searchQuery]);

  // Fix 3：读取非 null 数组 kernel_events 统计 crash/recover/restart，不再因离线或 0 事件显示未知。
  const dayAgo = Date.now() - 86400_000;
  const hasKernelEvents = activeGates.some((g) => Array.isArray(g.kernel_events));
  const restarts24h =
    activeGates.length === 0
      ? 0
      : hasKernelEvents
        ? activeGates.reduce(
            (sum, g) =>
              sum +
              (g.kernel_events ?? []).filter(
                (e) =>
                  (e.kind === "crash" || e.kind === "recover" || e.kind === "restart") &&
                  e.at &&
                  Date.parse(e.at) >= dayAgo,
              ).length,
            0,
          )
        : null;

  // Fix 8：活跃 VPS 月经常性成本严格排除已撤销与已到期资产，不与外部落地代理混算。
  const vpsCostSummary = useMemo(() => {
    const byCurrency = new Map<string, { currency: string; amount_minor: number; decimals: number; count: number }>();
    let unsetCount = 0;
    let expiredPricedCount = 0;
    for (const g of activeGates) {
      const hasPrice =
        typeof g.renewal_amount_minor === "number" &&
        Number.isFinite(g.renewal_amount_minor) &&
        Boolean(g.renewal_currency) &&
        Boolean(g.renewal_cycle);
      if (g.expiry_status === "expired") {
        if (hasPrice) expiredPricedCount += 1;
        continue;
      }
      if (!hasPrice) {
        unsetCount += 1;
        continue;
      }
      const cycleMonths = RENEWAL_CYCLES.find((c) => c.value === g.renewal_cycle)?.months ?? 1;
      const monthlyMinor = Math.round((g.renewal_amount_minor as number) / cycleMonths);
      const currency = (g.renewal_currency as string).toUpperCase();
      const prev = byCurrency.get(currency);
      if (prev) {
        prev.amount_minor += monthlyMinor;
        prev.count += 1;
      } else {
        byCurrency.set(currency, {
          currency,
          amount_minor: monthlyMinor,
          decimals: getCurrencyDecimals(currency),
          count: 1,
        });
      }
    }
    return {
      totals: [...byCurrency.values()],
      unsetCount,
      expiredPricedCount,
    };
  }, [activeGates]);

  const showSyncLineHere = failed.length === 0 && onlinePending.length === 0;

  const header = (
    <PageHeader
      size="hero"
      title={
        gates.isPending ? (
          "正在加载 VPS"
        ) : activeGates.length === 0 ? (
          "还没有 VPS"
        ) : (
          <>
            <InlineMorph value={onlineCount} /> 台 VPS 在线
            {attention > 0 && (
              <>
                <br />
                <button
                  type="button"
                  className="weir-press cursor-pointer border-0 bg-transparent p-0 text-left font-inherit text-inherit underline-offset-4 hover:underline"
                  onClick={() => jumpToGateFilter("attention")}
                >
                  <InlineMorph value={attention} /> 件事要处理
                </button>
              </>
            )}
          </>
        )
      }
      description={
        <>
          {gates.isPending
            ? null
            : topNotice
              ? topNotice
              : activeGates.length === 0
                ? "用 SSH 一键接入 VPS 后，建节点、配证书与托管 Laya 都在这里完成。"
                : null}{" "}
          {showSyncLineHere && <SyncLine />}
        </>
      }
      actions={
        <>
          {showLocalGateEntry && (
            <Button variant="outline" render={<Link to="/system?setting=local-gate" />}>
              {localGateActionLabel}
            </Button>
          )}
          <Button data-tour="new-node" variant="outline" disabled={!activeGates.some((g) => !isScoutGate(g))} onClick={() => setWizard("any")}>
            <Plus />新建节点
          </Button>
          <Button onClick={() => setInvite(true)}>
            <Server />添加 VPS
          </Button>
        </>
      }
    />
  );

  const gateOf = (n: NodeItem) => listedGates.find((g) => g.id === n.gate_id);
  const renewGate = renewGateId != null ? listedGates.find((g) => g.id === renewGateId) ?? null : null;

  async function purgeArchive(target: GateArchiveItem) {
    if (archiveDeleting) return;
    setArchiveDeleting(true);
    setArchiveDeleteErr("");
    try {
      await api(`/admin/gate-archives/${target.gate_id}`, "DELETE");
      toast(`已清理「${target.name}」归档`, { tone: "ok" });
      setArchivePurgeTarget(null);
      if (archiveTarget?.gate_id === target.gate_id) setArchiveTarget(null);
      await client.invalidateQueries({ queryKey: ["gate-archives"] });
    } catch (err) {
      setArchiveDeleteErr(err instanceof Error ? err.message : String(err));
    } finally {
      setArchiveDeleting(false);
    }
  }

  const dialogs = (
    <>
      <InviteGate open={invite} close={() => { setInvite(false); clearAction(); }} done={() => void gates.refetch()} />
      <CertManager open={certs} close={() => setCerts(false)} />
      {detail && <GateDetail gate={detail} nodes={nodes.data ?? []} close={detailParam.close} onOpenNode={openNode} />}
      {nodeParam.current && (
        <NodeDetail node={nodeParam.current} gate={gateOf(nodeParam.current)} nodes={nodes.data ?? []} close={nodeParam.close} changed={() => void refresh()} />
      )}
      {edit && (
        <GateEdit
          gate={edit}
          close={() => {
            setEdit(null);
            clearAction();
          }}
          saved={() => {
            setEdit(null);
            clearAction();
            toast("已保存", { tone: "ok" });
            void refresh();
          }}
        />
      )}
      {renewGate && (
        <AssetRenewDialog
          target={{
            kind: "gate",
            id: renewGate.id,
            name: renewGate.name,
            expires_at: renewGate.expires_at,
            expires_date: renewGate.expires_date,
            expiry_status: renewGate.expiry_status,
            expiry_days_left: renewGate.expiry_days_left,
            renewal_cycle: renewGate.renewal_cycle,
            renewal_amount_minor: renewGate.renewal_amount_minor,
            renewal_currency: renewGate.renewal_currency,
            provider_name: renewGate.provider_name,
            provider_url: renewGate.provider_url,
          }}
          close={() => setRenewGateId(null)}
          onRenewed={() => void refresh()}
          onConflictRefresh={refresh}
        />
      )}
      <NodeWizard
        open={wizard !== null}
        gateId={typeof wizard === "number" ? wizard : undefined}
        close={() => {
          setWizard(null);
          clearAction();
        }}
        done={() => {
          toast("节点已创建", { tone: "ok" });
          void refresh();
        }}
        gates={listedGates}
        nodes={nodes.data ?? []}
      />
      {archiveTarget && (
        <Dialog open onOpenChange={(open) => !open && setArchiveTarget(null)}>
          <DialogContent size="xl">
            <DialogTitle className="flex flex-wrap items-center gap-2">
              <span>{archiveTarget.name}</span>
              <Badge variant="soft" tone="neutral">已退役归档 · 只读</Badge>
              <Badge variant="soft" tone="neutral">{archiveTarget.role === "scout" ? "Scout 探针" : "VPS"}</Badge>
            </DialogTitle>
            <DialogDescription>
              {formatPlace(archiveTarget.place, masked)} · {archiveTarget.public_host ? formatHost(archiveTarget.public_host, masked) : "地址未知"} · 删除于 {date(archiveTarget.deleted_at)}
            </DialogDescription>
            <div className="stack p-4">
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta">
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[var(--weir-ink-3)]">
                  <span>架构：{archiveTarget.arch || "未知"}</span>
                  <span>最后版本：{archiveTarget.version || "未知"}</span>
                  {archiveTarget.asset?.provider_name && <span>服务商：{archiveTarget.asset.provider_name}</span>}
                  {(archiveTarget.node_names?.length ?? 0) > 0 && (
                    <span>原节点：{archiveTarget.node_names!.join("、")}</span>
                  )}
                </div>
                <Button
                  size="sm"
                  variant="destructive"
                  onClick={() => {
                    setArchiveDeleteErr("");
                    setArchivePurgeTarget(archiveTarget);
                  }}
                >
                  <Trash2 />
                  清理此归档
                </Button>
              </div>
              <GateTraffic gateID={archiveTarget.gate_id} archived />
              <HistoryCharts path={`/admin/gates/${archiveTarget.gate_id}/history`} host archived />
              <GateRateHistory gateID={archiveTarget.gate_id} archived />
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={() => setArchiveTarget(null)}>关闭</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {archivePurgeTarget && (
        <Dialog open onOpenChange={(open) => !open && !archiveDeleting && setArchivePurgeTarget(null)}>
          <DialogContent size="sm">
            <DialogTitle>清理「{archivePurgeTarget.name}」退役归档？</DialogTitle>
            <DialogDescription>
              将永久删除该退役 VPS 保留的 30d/90d 历史采样、每日流量、速率与探针记录，无法撤销。
            </DialogDescription>
            <div className="stack">
              <SlideToConfirm
                tone="danger"
                busy={archiveDeleting}
                label="向右滑动确认清理归档"
                busyLabel="正在清理…"
                onConfirm={() => void purgeArchive(archivePurgeTarget)}
              />
              {archiveDeleteErr && <Notice tone="bad">{archiveDeleteErr}</Notice>}
            </div>
            <DialogFooter>
              <Button type="button" variant="ghost" disabled={archiveDeleting} onClick={() => setArchivePurgeTarget(null)}>
                取消
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </>
  );

  if (gates.isPending || nodes.isPending || gates.error || nodes.error) {
    return (
      <div className="stack">
        {header}
        <MainlineBar current="gates" />
        <State loading={gates.isPending || nodes.isPending} error={gates.error ?? nodes.error} onRetry={refresh} skeleton={<SkeletonCards count={2} lines={2} />} />
        {dialogs}
      </div>
    );
  }

  const usableNodes = nodes.data.filter((n) => isNodeUsable(n, gateOf(n))).length;
  const metricActionClass =
    "weir-press weir-hit relative cursor-pointer border-0 bg-transparent p-0 font-inherit text-inherit underline-offset-4 hover:underline";

  return (
    <div className="stack" data-tour-online={activeGates.some((g) => g.online)} data-tour-has-nodes={nodes.data.length > 0}>
      {header}
      <MainlineBar current="gates" />
      {drafts.data && drafts.data.length > 0 && (
        <BorderBeam active tone="accent" radius="surface" className="mt-[var(--weir-gap-25)]">
          <InsightBanner
            title={drafts.data[0].steps?.[0]?.title || drafts.data[0].explain || "有待确认的草稿"}
            confidence={confidenceText(drafts.data[0])}
            progress={`${draftOriginLabel(drafts.data[0])} · 待你确认`}
            more={Math.max(0, drafts.data.length - 1)}
            action={<Button onClick={reopenDrafts}>去确认</Button>}
          />
        </BorderBeam>
      )}
      <MetricStrip
        items={[
          {
            label: "在线 VPS",
            value: (
              <button
                type="button"
                className={metricActionClass}
                onClick={() => jumpToGateFilter("online")}
              >
                {onlineCount} / {activeGates.length}
              </button>
            ),
          },
          {
            label: "需要注意",
            value: (
              <button
                type="button"
                className={metricActionClass}
                onClick={() => jumpToGateFilter("attention")}
              >
                {attention}
              </button>
            ),
          },
          {
            label: "可用节点",
            value: (
              <button
                type="button"
                className={metricActionClass}
                onClick={() => setView("nodes")}
              >
                {usableNodes} / {nodes.data.length}
              </button>
            ),
          },
          { label: "24 小时内核启停", value: restarts24h },
          {
            label: "待确认草稿",
            value: drafts.data ? (
              drafts.data.length > 0 ? (
                <button
                  type="button"
                  className={metricActionClass}
                  onClick={reopenDrafts}
                >
                  {drafts.data.length}
                </button>
              ) : (
                0
              )
            ) : null,
          },
        ]}
      />

      {(vpsCostSummary.totals.length > 0 || vpsCostSummary.unsetCount > 0 || vpsCostSummary.expiredPricedCount > 0) && (
        <div className="flex flex-wrap items-center gap-x-6 gap-y-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta">
          <span className="font-medium text-[var(--weir-ink-2)]">活跃 VPS 月经常性成本</span>
          {vpsCostSummary.totals.length > 0 ? (
            vpsCostSummary.totals.map((item) => (
              <span key={item.currency} className="inline-flex items-baseline gap-1.5 tabular-nums">
                <strong className="font-mono text-body text-[var(--weir-ink)]">
                  {formatMinorMoney(item.amount_minor, item.currency, item.decimals)}
                </strong>
                <span className="text-[var(--weir-ink-3)]">/ 月（{item.count} 台）</span>
              </span>
            ))
          ) : (
            <span className="text-[var(--weir-ink-3)]">暂无已定价活跃 VPS</span>
          )}
          <span className="text-[var(--weir-ink-3)] sm:ml-auto">
            未填金额 <strong className="font-mono text-[var(--weir-ink)]">{vpsCostSummary.unsetCount}</strong> 台
            {vpsCostSummary.expiredPricedCount > 0 && ` · 已排除 ${vpsCostSummary.expiredPricedCount} 台已到期`}
            {" · 不含外部落地代理"}
          </span>
        </div>
      )}

      <div className="mt-[var(--weir-gap-25)] flex flex-wrap items-center justify-between gap-3">
        <Segmented
          aria-label="节点视图"
          value={view}
          onValueChange={setView}
          options={[
            ["vps", `VPS ${activeGates.length}`],
            ["nodes", `全部节点 ${nodes.data.length}`],
            ["archives", "已退役归档"],
          ]}
        />
        <span className="text-meta text-[var(--weir-ink-3)]">
          {view === "vps"
            ? "点开文件夹查看系统摘要并管理节点与流量额度，完整趋势在详情查看"
            : view === "nodes"
              ? "按异常或协议筛选自有节点"
              : "只读追溯已删除 VPS 的 30d/90d 聚合历史与探针记录"}
        </span>
      </div>

      {view === "vps" ? (
        <>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <Segmented
              aria-label="筛选 VPS 状态"
              size="sm"
              fullWidth="mobile"
              value={filter}
              onValueChange={setFilter}
              options={[
                ["all", `全部 ${activeGates.length}`],
                ["online", `在线 ${onlineCount}`],
                ["attention", `需要注意 ${attention}`],
                ["offline", `离线 ${offlineCount}`],
                ["expiring", `已到期/即将到期 ${expiringCount}`],
                ["traffic", `流量紧张 ${trafficTightCount}`],
              ]}
            />
            <SearchInput
              aria-label="搜索 VPS"
              placeholder="搜索名称、地址或服务商…"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
            />
          </div>

          {activeGates.length > 0 && filteredGates.length === 0 ? (
            <PageState
              kind="empty"
              title="没有符合当前筛选条件的 VPS"
              detail="可以切换状态分段或清空搜索关键词"
              action={
                <Button variant="outline" size="sm" onClick={clearGateFilters}>
                  清除筛选
                </Button>
              }
            />
          ) : (
            <FolderGrid
              expandedId={expanded ? String(expanded) : null}
              onExpandedChange={setExpanded}
              onMotion={recordFolderMotion}
              items={filteredGates.map((g, i) => {
                const scout = isScoutGate(g);
                const folderNodes = scout ? emptyNodes : (grouped.get(g.id) ?? emptyNodes);
                // Fix 1：严格走 freshHost，离线一律显未知，绝不渲染陈旧值。
                const fresh = freshHost(g.host, g.online);
                const cpu = fresh?.cpu_percent ?? null;
                const steal = fresh?.health?.cpu_steal ?? null;
                const memPct = fresh?.mem_total && fresh.mem_used != null ? Math.round((fresh.mem_used / fresh.mem_total) * 100) : null;
                const memDetail = fresh?.mem_total && fresh.mem_used != null ? `内存 ${compactGiB(fresh.mem_used)}/${compactGiB(fresh.mem_total)}` : "内存";
                const diskPct = fresh?.disk_total && fresh.disk_used != null ? Math.round((fresh.disk_used / fresh.disk_total) * 100) : null;
                const folderStatus = gateFolderStatus(g);
                const folderTraffic = buildFolderTraffic(g);
                const layaBadge = scout ? null : gateLayaBadge(g, Boolean(laya.data?.enabled));

                // Fix 2：离线明确标 VPS 离线；在线使用 isNodeUsable。
                const okNodes = folderNodes.filter((n) => isNodeUsable(n, g)).length;
                const badNodes = folderNodes.filter((n) => n.enabled && n.object_state?.status === "failed").length;
                const pendingNodes = folderNodes.filter((n) => n.enabled && !isNodeUsable(n, g) && n.object_state?.status !== "failed").length;
                const nodeSummary = scout
                  ? "Scout 探针 · 仅测速"
                  : folderNodes.length === 0
                    ? "无节点"
                    : !g.online
                      ? `${folderNodes.length} 个节点 · VPS 离线`
                      : [
                          `${okNodes}/${folderNodes.length} 可用`,
                          badNodes > 0 ? `${badNodes} 异常` : "",
                          pendingNodes > 0 ? `${pendingNodes} 待实测` : "",
                        ]
                          .filter(Boolean)
                          .join(" · ");

                const throughputText =
                  fresh?.net_rx_bps != null || fresh?.net_tx_bps != null
                    ? `↓${rateText(fresh.net_rx_bps)} ↑${rateText(fresh.net_tx_bps)}`
                    : "吞吐未知";
                const p90Text =
                  typeof g.rate_p90_bps === "number" && Number.isFinite(g.rate_p90_bps) && g.rate_p90_bps > 0
                    ? `P90 ${rateText(g.rate_p90_bps)}`
                    : "P90 未知";
                const specShort = [
                  fresh?.cpu_cores != null ? `${fresh.cpu_cores}C` : "",
                  compactGiB(fresh?.mem_total),
                ]
                  .filter(Boolean)
                  .join("·");

                const caption = [
                  cpu == null ? "CPU 未知" : `CPU ${Math.round(cpu)}%`,
                  steal != null && steal >= 5 ? `steal ${Math.round(steal)}%` : null,
                  throughputText,
                  !scout ? p90Text : null,
                  nodeSummary,
                  diskPct != null && diskPct >= 75 ? `磁盘 ${diskPct}%` : null,
                ]
                  .filter(Boolean)
                  .join(" · ");

                // Fix 5：StackedTags 保留到期/证书/流量/厂商/地域/规格标签，即使离线也绝不掩盖已到期！
                const stackTags: StackedTagItem[] = [];
                if (g.expiry_status === "expired") {
                  stackTags.push({ id: "expired", label: "已到期", tone: "bad" });
                } else if (g.expiry_status === "expiring") {
                  stackTags.push({
                    id: "expiring",
                    label: g.expiry_days_left === 0 ? "今日到期" : g.expiry_days_left != null ? `剩 ${g.expiry_days_left} 天` : "即将到期",
                    tone: "warn",
                  });
                }
                const certDays = g.host?.health?.cert_days;
                if (typeof certDays === "number" && Number.isFinite(certDays) && certDays <= 7) {
                  stackTags.push({
                    id: "cert",
                    label: certDays <= 0 ? "证书过期" : `证书 ${certDays}d`,
                    tone: certDays <= 0 ? "bad" : "warn",
                  });
                }
                if (g.traffic_state === "critical") stackTags.push({ id: "traffic", label: "流量 ≥95%", tone: "bad" });
                else if (g.traffic_state === "warning") stackTags.push({ id: "traffic", label: "流量 ≥80%", tone: "warn" });
                if (scout) stackTags.push({ id: "scout", label: "Scout", tone: "info" });
                if (specShort) stackTags.push({ id: "spec", label: specShort, tone: "neutral" });
                const placeShort = typeof g.place === "object" && g.place?.known ? [g.place.country, g.place.isp].filter(Boolean).join(" ") : "";
                if (placeShort) stackTags.push({ id: "place", label: maskSensitiveText(placeShort, masked), tone: "neutral" });
                if (g.provider_name?.trim()) stackTags.push({ id: "provider", label: g.provider_name.trim(), tone: "neutral" });
                if (layaBadge) stackTags.push({ id: "laya", label: layaBadge.text, tone: layaBadge.tone === "ok" ? "ok" : layaBadge.tone === "warn" ? "warn" : "neutral" });

                const hasProvider = Boolean(g.provider_name?.trim() || safeHttpUrl(g.provider_url));
                const priceText = formatMinorMoney(g.renewal_amount_minor, g.renewal_currency);
                const cycleText = renewalCycleLabel(g.renewal_cycle);
                const kernelsText = g.kernels_running
                  ? Object.entries(g.kernels_running)
                      .filter(([, ver]) => Boolean(ver))
                      .map(([k, ver]) => `${k} ${ver}`)
                      .join(" · ")
                  : "";
                const uptimeText = [g.uptime_7d_pct, g.uptime_30d_pct, g.uptime_90d_pct].some((v) => typeof v === "number")
                  ? `${formatPctValue(g.uptime_7d_pct)} / ${formatPctValue(g.uptime_30d_pct)} / ${formatPctValue(g.uptime_90d_pct)}`
                  : "未知";

                return {
                  id: String(g.id),
                  label: g.name,
                  folder: (open: boolean) => (
                    <GlassFolder
                      expanded={open}
                      controls={`folder-content-${g.id}`}
                      hue={(i % 2) as 0 | 1}
                      name={g.name}
                      address={g.public_host ? formatHost(g.public_host, masked) : null}
                      status={folderStatus}
                      traffic={folderTraffic}
                      headEnd={stackTags.length > 0 ? <StackedTags interactive={false} maxVisible={2} items={stackTags} /> : undefined}
                      cpu={cpu}
                      caption={caption}
                      metric={memPct}
                      metricUnit="%"
                      metricLabel={memDetail}
                      onClick={() => setExpanded(open ? null : String(g.id))}
                      files={folderNodes.slice(0, 3).map((n) => {
                        const relay = isRelayNode(n);
                        const chain = nodeChainRoute(n, nodes.data, listedGates);
                        const portMeta = relay ? "内部 UoT" : n.port ? String(n.port) + (n.network === "udp" ? "/udp" : "") : "";
                        return {
                          id: String(n.id),
                          chained: !!chain,
                          kind: chain ? `${chain.tag} ⇢` : relay ? "中转" : "节点",
                          title: relay ? "隐藏中转" : (protocolNames[n.protocol] ?? n.name),
                          meta: chain ? `→ ${chain.target}` : portMeta || null,
                          tone: nodeStatus(n, g)[1],
                        };
                      })}
                    />
                  ),
                  content: (
                    <div className="stack">
                      {/* L2：展开摘要条 */}
                      <div className="grid gap-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3 text-meta sm:grid-cols-2 lg:grid-cols-4">
                        <div>
                          <span className="text-[var(--weir-ink-3)]">系统与内核</span>
                          <div className="truncate font-medium text-[var(--weir-ink)]">
                            {[fresh?.os_name, fresh?.kernel_version].filter(Boolean).join(" · ") || "未知"}
                          </div>
                        </div>
                        <div>
                          <span className="text-[var(--weir-ink-3)]">CPU / 虚拟化 / 架构</span>
                          <div className="truncate font-medium text-[var(--weir-ink)]">
                            {[
                              fresh?.cpu_cores != null ? `${fresh.cpu_cores}C` : null,
                              fresh?.cpu_model,
                              fresh?.virtualization,
                              g.arch,
                            ]
                              .filter(Boolean)
                              .join(" · ") || "未知"}
                          </div>
                        </div>
                        <div>
                          <span className="text-[var(--weir-ink-3)]">Agent 与运行内核</span>
                          <div className="truncate font-mono text-[var(--weir-ink)]">
                            {g.version || "未知"}
                            {kernelsText ? ` · ${kernelsText}` : ""}
                          </div>
                        </div>
                        <div>
                          <span className="text-[var(--weir-ink-3)]">拥塞 / IPv6 / 心跳</span>
                          <div className="truncate text-[var(--weir-ink)]">
                            {fresh?.health?.congestion || "拥塞未知"} ·{" "}
                            {fresh?.health?.ipv6 === true ? "IPv6 可用" : fresh?.health?.ipv6 === false ? "无 IPv6" : "IPv6 未知"} ·{" "}
                            {g.last_seen_at ? relativeTime(g.last_seen_at) : "心跳未知"}
                          </div>
                        </div>
                        <div>
                          <span className="text-[var(--weir-ink-3)]">在线率 (7d / 30d / 90d)</span>
                          <div className="font-mono tabular-nums text-[var(--weir-ink)]">{uptimeText}</div>
                        </div>
                        <div>
                          <span className="text-[var(--weir-ink-3)]">代理流量 (24h / 7d)</span>
                          <div className="font-mono tabular-nums text-[var(--weir-ink)]">
                            {g.proxy_traffic_24h != null || g.proxy_traffic_7d != null
                              ? `${g.proxy_traffic_24h != null ? bytes(g.proxy_traffic_24h) : "未知"} / ${g.proxy_traffic_7d != null ? bytes(g.proxy_traffic_7d) : "未知"}`
                              : "未知"}
                          </div>
                        </div>
                        <div>
                          <span className="text-[var(--weir-ink-3)]">24h 活跃用户 · 地域</span>
                          <div className="truncate text-[var(--weir-ink)]">
                            {g.active_users_24h != null ? `${g.active_users_24h} 人` : "未知"} · {formatPlace(g.place, masked)}
                          </div>
                        </div>
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="min-w-0">
                            <span className="text-[var(--weir-ink-3)]">服务商与续费</span>
                            <div className="truncate text-[var(--weir-ink)]">
                              {hasProvider ? (
                                <ProviderExternalLink name={g.provider_name} url={g.provider_url} />
                              ) : (
                                "未填"
                              )}
                              {(priceText || cycleText) && (
                                <span className="ml-1.5 font-mono">
                                  {priceText || ""}
                                  {priceText && cycleText ? "/" : ""}
                                  {cycleText || ""}
                                </span>
                              )}
                            </div>
                          </div>
                          <Button
                            size="xs"
                            variant="outline"
                            disabled={g.status !== "active"}
                            onClick={() => setRenewGateId(g.id)}
                          >
                            我已续费
                          </Button>
                        </div>
                      </div>
                      <GateManagement gate={g} gates={listedGates} nodes={nodes.data} details compact onOpenNode={openNode} />
                    </div>
                  ),
                };
              })}
            >
              <FolderSlot title="添加 VPS" caption="用 SSH 一次装好" onClick={() => setInvite(true)} />
            </FolderGrid>
          )}
          <GettingStarted gates={listedGates} nodes={nodes.data} addGate={() => setInvite(true)} addNode={() => setWizard("any")} />
        </>
      ) : view === "nodes" ? (
        <GateNodeTable gates={listedGates} nodes={nodes.data} openNode={openNode} />
      ) : (
        <InsetGroup
          title={`已退役 VPS 历史归档（${archives.data?.length ?? 0}）`}
          description="删除 VPS 后保留的只读聚合记录；点击任意条目可继续查看 30d/90d 历史趋势、流量与速率探针记录。"
          actions={
            <Button size="sm" variant="outline" render={<Link to="/system?setting=retention" />}>
              保留策略与批量清理
            </Button>
          }
        >
          {archives.isPending || archives.error ? (
            <State loading={archives.isPending} error={archives.error} onRetry={() => void archives.refetch()} />
          ) : (archives.data?.length ?? 0) === 0 ? (
            <State empty="暂无已退役 VPS 历史归档" detail="当删过的 VPS 留有聚合历史时，会在此处提供只读追溯与单台清理。" />
          ) : (
            <InsetRows>
              {archives.data!.map((item) => (
                <InsetRow key={item.gate_id} className="flex flex-wrap items-center justify-between gap-3">
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <Archive className="size-4 text-[var(--weir-ink-3)]" aria-hidden />
                      <strong className="text-body">{item.name}</strong>
                      <Badge variant="soft" tone="neutral">{item.role === "scout" ? "Scout 探针" : "VPS"}</Badge>
                      {item.arch && <Badge variant="soft" tone="neutral">{item.arch}</Badge>}
                      <span className="text-meta text-[var(--weir-ink-3)]">删除于 {date(item.deleted_at)}</span>
                    </div>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-meta text-[var(--weir-ink-3)]">
                      <span>{formatPlace(item.place, masked)}</span>
                      {item.public_host && <span className="font-mono">{formatHost(item.public_host, masked)}</span>}
                      {item.asset?.provider_name && <span>服务商：{item.asset.provider_name}</span>}
                      {(item.node_names?.length ?? 0) > 0 && (
                        <span>原节点：{item.node_names!.slice(0, 4).join("、")}{item.node_names!.length > 4 ? ` 等 ${item.node_names!.length} 个` : ""}</span>
                      )}
                    </div>
                  </div>
                  <ActionGroup wrap={false}>
                    <Button size="sm" variant="outline" onClick={() => setArchiveTarget(item)}>
                      查看历史趋势
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => {
                        setArchiveDeleteErr("");
                        setArchivePurgeTarget(item);
                      }}
                    >
                      清理
                    </Button>
                  </ActionGroup>
                </InsetRow>
              ))}
            </InsetRows>
          )}
        </InsetGroup>
      )}
      {dialogs}
    </div>
  );
}

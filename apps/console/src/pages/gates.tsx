import { recordFolderMotion } from "../lib/folder-motion";
import { SyncLine } from "../components/sync-line";
import { GateManagement } from "../components/gate-management";
// VPS 与节点：上方切换「VPS」（玻璃文件夹 + 3 层信息密度）、「全部节点」与「服务端分流」。
import { useState, useMemo, useCallback, useRef, useEffect } from "react";
import { useSearchParams } from "react-router-dom";
import { useLiveRefetch, useQuery } from "../lib/query";
import {
  Badge,
  Button,
  Collapsible,
  FolderGrid,
  FolderSlot,
  GlassFolder,
  HealthStrip,
  InlineMorph,
  InsightBanner,
  MetricStrip,
  PageHeader,
  PageState,
  SearchInput,
  Segmented,
  SkeletonCards,
  StackedTags,
  StatusLamp,
  useConfirm,
  useToast,
  type FolderTraffic,
  type StackedTagItem,
} from "@weir/ui";
import { Plus, Server, Sparkles } from "lucide-react";
import { useDialogParam } from "../components/object-link";
import { nodeChainRoute } from "../components/node-summary";
import { NodeDetail } from "../components/node-detail";
import { GateEdit } from "../components/gate-edit";
import { MainlineBar } from "../components/mainline-bar";
import {
  AssetRenewDialog,
  ProviderExternalLink,
  formatMinorMoney,
  renewalCycleLabel,
  safeHttpUrl,
} from "../components/expiry-fields";
import { formatHost, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { GateDetail } from "../components/gate-detail";
import { GateServerRoutes } from "../components/gate-server-routes";
import { formatPlace } from "../components/gate-archives";
import { freshHost } from "../components/resource-usage";
import { ApiError, api } from "../api";
import { applyGateRestartWindowNow, formatRestartWindowMeta, formatRestartWindowStatus, type GateRestartWindow } from "../lib/restart-window";
import { useRowAction } from "../lib/action";
import { State } from "../components/feedback";
import { InviteGate } from "../components/invite-gate";
import { NodeWizard } from "../components/node-wizard";
import { useConsoleContext } from "../lib/console-context";
import { bytes, isScoutGate, type GateRole } from "../lib/models";
import { formatByteRate } from "../lib/format-rate";
import { useIsAdmin } from "../lib/role";
import {
  GateRoleBadges,
  findAdvisorForGate,
  useScenarioAdvisor,
} from "../components/gate-optimize";
import {
  isNodeUsable,
  isRelayNode,
  nodeStatus,
  protocolNames,
  relativeTime,
  type Gate,
  type NodeItem,
} from "../lib/core";
import {
  formatCenterHost,
  gateOriginStateMeta,
  useGateOrigin,
  type GateOriginGate,
} from "../components/gate-origin";
import { GateNodeTable } from "../components/gate-node-table";
import { confidenceText, reopenDrafts, useDrafts } from "../components/draft-confirm";
import { unreadableDraftsText } from "../lib/drafts";
import { healthBucketsByKey, useObjectHealth } from "../lib/objects";
import {
  draftBannerProgress,
  filterGates,
  gateFolderStatus,
  gateStateCorruptWarning,
  gateIsExpiring,
  gateIsTrafficTight,
  isGateCertExpired,
  isGateCertWarning,
  isGateOnline,
  splitFolderTags,
  summarizeGates,
  type GateFilterKey,
} from "../lib/lines-view";

type GateWithRole = Gate & { role?: GateRole; restart_window?: GateRestartWindow | null };

const emptyNodes: NodeItem[] = [];

type GateFilter = GateFilterKey;
const validGateFilters = new Set<GateFilter>(["all", "online", "attention", "offline", "expiring", "traffic"]);

function isGateFilter(v: string | null): v is GateFilter {
  return v !== null && validGateFilters.has(v as GateFilter);
}

function buildFolderTraffic(g: Gate): FolderTraffic | undefined {
  if (!g.traffic_state || g.traffic_state === "unset") return undefined;
  if (g.traffic_state === "idle") {
    return {
      percent: null,
      tone: "neutral",
      caption: "周期流量",
      text: "待分配额度",
    };
  }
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

function formatPctValue(v: number | null | undefined): string {
  if (typeof v !== "number" || !Number.isFinite(v)) return "未知";
  return `${v.toFixed(1)}%`;
}

export function GatesPage() {
  const toast = useToast();
  const confirm = useConfirm();
  const { masked } = usePrivacy();
  const isAdmin = useIsAdmin();
  const restartWindowAction = useRowAction<number>({ invalidate: [["gates"]] });
  const advisorQuery = useScenarioAdvisor(isAdmin);
  const gateOrigin = useGateOrigin(isAdmin);
  const gateOriginMap = useMemo(() => {
    const map = new Map<number, GateOriginGate>();
    for (const item of gateOrigin.data?.gates ?? []) {
      map.set(item.id, item);
    }
    return map;
  }, [gateOrigin.data?.gates]);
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
  const [invite, setInvite] = useState(false);
  // wizard：建节点向导；数字是从某台 VPS 的「＋ 协议」打开的（这台 VPS 已选好）
  const [wizard, setWizard] = useState<number | "any" | null>(null);
  const [edit, setEdit] = useState<Gate | null>(null);
  const [renewGateId, setRenewGateId] = useState<number | null>(null);

  const listedGates = gates.data ?? [];

  const [params, setParams] = useSearchParams();
  const focusParam = params.get("focus") ?? "";
  const rawView = params.get("view");
  const view =
    rawView === "nodes" || focusParam.startsWith("node:")
      ? "nodes"
      : rawView === "routes" || focusParam.startsWith("route:")
        ? "routes"
        : "vps";
  const routeGateId = useMemo(() => {
    if (view !== "routes") return undefined;
    const raw = params.get("gate");
    if (!raw) return undefined;
    const id = Number(raw);
    return Number.isInteger(id) && id > 0 ? id : undefined;
  }, [view, params]);
  const setView = (next: string) =>
    setParams(
      (p) => {
        if (next === "nodes" || next === "routes") p.set("view", next);
        else p.delete("view");
        if (view === "routes" && next !== "routes") p.delete("gate");
        return p;
      },
      { replace: true },
    );

  const [mobileToolsOpen, setMobileToolsOpen] = useState(false);

  const refresh = () => Promise.all([gates.refetch(), nodes.refetch()]);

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
  // 当 view === "routes" 且带 ?gate= 时，gate 参数仅用于筛选「服务端分流」视图，不弹出 VPS 详情弹窗。
  const detailParam = useDialogParam("gate", gates.data, gates.isSuccess && view !== "routes");
  const nodeParam = useDialogParam("node", nodes.data, nodes.isSuccess);
  const detail = view === "routes" ? null : detailParam.current;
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

  // Fix 4 & 6：基于 activeGates 统计，且仅统计在线待应用（onlinePending），与 <SyncLine /> 不重复刷屏。
  const activeGates = useMemo(() => listedGates.filter((g) => g.status === "active"), [listedGates]);
  const gateHealthIds = useMemo(() => activeGates.map((g) => g.id), [activeGates]);
  const gateHealthQuery = useObjectHealth("gate", gateHealthIds, { enabled: gateHealthIds.length > 0 });
  const gateHealthMap = useMemo(() => healthBucketsByKey(gateHealthQuery.data), [gateHealthQuery.data]);
  const failed = activeGates
    .filter((g) => g.state === "failed")
    .map((g) => `VPS「${g.name}」应用失败：${maskSensitiveText(g.last_error, masked)}`);
  const onlinePendingGates = activeGates.filter((g) => isGateOnline(g) && g.state === "pending");
  const onlinePending = onlinePendingGates.map((g) =>
    g.restart_window ? `VPS「${g.name}」待低峰生效` : `VPS「${g.name}」待生效`,
  );
  const allPendingRestartWindow =
    onlinePendingGates.length > 0 && onlinePendingGates.every((g) => Boolean(g.restart_window));
  const offline = activeGates.filter((g) => !isGateOnline(g)).map((g) => `VPS「${g.name}」离线`);
  const certIssues = activeGates
    .filter((g) => isGateCertWarning(g.host?.health))
    .map((g) => `VPS「${g.name}」证书${isGateCertExpired(g.host?.health) ? ((g.host?.health?.cert_days ?? 0) < 0 ? "已过期" : "今日到期") : `剩 ${g.host?.health?.cert_days} 天到期`}`);
  const expiryIssues = activeGates
    .filter(gateIsExpiring)
    .map((g) => `VPS「${g.name}」${g.expiry_status === "expired" ? "已到期" : "即将到期"}`);
  const trafficIssues = activeGates
    .filter(gateIsTrafficTight)
    .map((g) => `VPS「${g.name}」供应商流量${g.traffic_state === "critical" ? "已达 95%" : "已达 80%"}`);

  const topNotice =
    failed.length > 0
      ? (failed.length === 1 ? failed[0] : `${failed.length} 台 VPS 应用失败`)
      : onlinePending.length > 0
        ? (onlinePending.length === 1
            ? onlinePending[0]
            : `${onlinePending.length} 台在线 VPS ${allPendingRestartWindow ? "待低峰生效" : "待生效"}`)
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

  const gateSummary = useMemo(() => summarizeGates(activeGates), [activeGates]);
  const onlineCount = gateSummary.online;
  const offlineCount = gateSummary.offline;
  const attention = gateSummary.attention;
  const expiringCount = gateSummary.expiring;
  const trafficTightCount = gateSummary.traffic;

  const filteredGates = useMemo(
    () => filterGates(activeGates, filter, searchQuery),
    [activeGates, filter, searchQuery],
  );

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

  const showSyncLineHere = failed.length === 0 && onlinePending.length === 0;
  const hasNormalGate = activeGates.some((g) => !isScoutGate(g));

  const header = (
    <PageHeader
      size="hero"
      className="max-sm:gap-[var(--weir-gap-9)]"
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
                <Button
                  type="button"
                  variant="link"
                  size="sm"
                  className="h-auto p-0 align-baseline font-[family-name:inherit] text-[length:inherit] font-[weight:inherit] leading-[inherit] tracking-[inherit] text-inherit hover:underline"
                  onClick={() => jumpToGateFilter("attention")}
                >
                  <InlineMorph value={attention} /> 件事要处理
                </Button>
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
          {drafts.data && drafts.data.drafts.length > 0 && (
            <Button variant="outline" onClick={reopenDrafts}>
              <Sparkles aria-hidden />
              <span>AI 草稿</span>
              <Badge variant="soft" tone="info">{drafts.data.drafts.length}</Badge>
            </Button>
          )}
          {hasNormalGate && (
            <Button data-tour="new-node" variant="outline" onClick={() => setWizard("any")}>
              <Plus />新建节点
            </Button>
          )}
          <Button onClick={() => setInvite(true)}>
            <Server />添加 VPS
          </Button>
        </>
      }
    />
  );

  const gateOf = (n: NodeItem) => listedGates.find((g) => g.id === n.gate_id);
  const normalizeGateForNode = (g: Gate | undefined) => (g ? { ...g, online: isGateOnline(g) } : g);
  const renewGate = renewGateId != null ? listedGates.find((g) => g.id === renewGateId) ?? null : null;
  const applyRestartWindowNow = async (g: GateWithRole) => {
    if (!isAdmin || !g.restart_window) return;
    if (
      !(await confirm({
        title: `立即生效「${g.name}」？`,
        description: "立即重启内核，这台 VPS 上所有连接会断开一次",
        confirmText: "立即生效",
        tone: "danger",
      }))
    ) {
      return;
    }
    await restartWindowAction.run(
      g.id,
      async () => {
        try {
          await applyGateRestartWindowNow(g.id);
        } catch (err) {
          if (err instanceof ApiError && err.code === "restart_window_not_pending") {
            void gates.refetch();
          }
          throw err;
        }
      },
      "已请求立即生效",
      { fail: "立即生效请求失败" },
    );
  };

  const dialogs = (
    <>
      <InviteGate open={invite} close={() => { setInvite(false); clearAction(); }} done={() => void gates.refetch()} />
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

  const usableNodes = nodes.data.filter((n) => isNodeUsable(n, normalizeGateForNode(gateOf(n)))).length;
  const unreadableDrafts = drafts.data?.unreadableCount ?? 0;
  const unreadableDraftsCaption = unreadableDrafts > 0 ? unreadableDraftsText(unreadableDrafts) : undefined;
  const metricActionClass =
    "weir-hit relative h-auto p-0 align-baseline font-[family-name:inherit] text-[length:inherit] font-[weight:inherit] leading-[inherit] tracking-[inherit] text-inherit tabular-nums hover:underline";

  return (
    <div className="stack" data-tour-online={onlineCount > 0} data-tour-has-nodes={nodes.data.length > 0}>
      {header}
      <MainlineBar current="gates" />
      {drafts.data && drafts.data.drafts.length > 0 && (() => {
        const topDraft = drafts.data.drafts[0];
        const showLaya =
          (topDraft.origin !== "admin_chat" && topDraft.origin !== "console") ||
          topDraft.confidence != null;
        return (
          <InsightBanner
            title={topDraft.explain?.trim() || topDraft.steps?.[0]?.title || "有待确认的操作草稿"}
            laya={showLaya}
            confidence={confidenceText(topDraft)}
            progress={draftBannerProgress(topDraft)}
            more={drafts.data.drafts.length > 1 ? drafts.data.drafts.length - 1 : null}
            className="max-w-none"
            action={<Button onClick={() => reopenDrafts(topDraft.id)}>去确认</Button>}
          />
        );
      })()}
      <div className="hidden sm:block">
        <MetricStrip
          items={[
            {
              label: "在线 VPS",
              value: (
                <Button
                  type="button"
                  variant="link"
                  size="sm"
                  className={metricActionClass}
                  onClick={() => jumpToGateFilter("online")}
                >
                  {onlineCount} / {activeGates.length}
                </Button>
              ),
            },
            {
              label: "VPS 需要注意",
              value: (
                <Button
                  type="button"
                  variant="link"
                  size="sm"
                  className={metricActionClass}
                  onClick={() => jumpToGateFilter("attention")}
                >
                  {attention}
                </Button>
              ),
            },
            {
              label: "可用节点",
              value: (
                <Button
                  type="button"
                  variant="link"
                  size="sm"
                  className={metricActionClass}
                  onClick={() => setView("nodes")}
                >
                  {usableNodes} / {nodes.data.length}
                </Button>
              ),
            },
            { label: "24 小时内核启停", value: restarts24h },
            {
              label: "待确认草稿",
              caption: unreadableDraftsCaption,
              value: drafts.data ? (
                drafts.data.drafts.length > 0 || unreadableDrafts > 0 ? (
                  <Button
                    type="button"
                    variant="link"
                    size="sm"
                    className={metricActionClass}
                    onClick={reopenDrafts}
                  >
                    {drafts.data.drafts.length}
                  </Button>
                ) : (
                  0
                )
              ) : null,
            },
          ]}
        />
      </div>

      <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)] sm:mt-[var(--weir-gap-25)]">
        <Segmented
          aria-label="节点视图"
          value={view}
          onValueChange={setView}
          options={[
            ["vps", `VPS ${activeGates.length}`],
            ["nodes", `全部节点 ${nodes.data.length}`],
            ["routes", "服务端分流"],
          ]}
        />
        <span className="text-meta text-[var(--weir-ink-3)] max-sm:hidden">
          {view === "vps"
            ? "点开文件夹查看系统摘要并管理节点与流量额度，完整趋势在详情查看"
            : view === "nodes"
              ? "按异常或协议筛选自有节点"
              : "按 VPS 管理域名或 IP 的服务端强制出口规则"}
        </span>
      </div>

      {view === "vps" ? (
        <>
          <div className="hidden flex-wrap items-center justify-between gap-3 sm:flex">
            <Segmented
              aria-label="筛选 VPS 状态"
              size="sm"
              fullWidth="mobile"
              overflow="scroll"
              value={filter}
              onValueChange={setFilter}
              options={[
                ["all", `全部 ${activeGates.length}`],
                ["online", `在线 ${onlineCount}`],
                ["attention", `VPS 需要注意 ${attention}`],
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

          <div className="sm:hidden">
            <Collapsible
              variant="section"
              open={mobileToolsOpen}
              onOpenChange={setMobileToolsOpen}
              title={`统计与筛选${filter !== "all" || searchQuery.trim() ? "（已筛选）" : ""}`}
              summary={`在线 ${onlineCount}/${activeGates.length} · 节点 ${usableNodes}/${nodes.data.length}${attention > 0 ? ` · 注意 ${attention}` : ""}`}
            >
              <div className="stack gap-[var(--weir-gap-13)] pt-[var(--weir-gap-5)]">
                <MetricStrip
                  items={[
                    { label: "在线 VPS", value: `${onlineCount} / ${activeGates.length}` },
                    { label: "需要注意", value: attention },
                    { label: "可用节点", value: `${usableNodes} / ${nodes.data.length}` },
                    { label: "24h 启停", value: restarts24h },
                    { label: "待确认草稿", value: drafts.data ? drafts.data.drafts.length : null, caption: unreadableDraftsCaption },
                  ]}
                />
                <Segmented
                  aria-label="筛选 VPS 状态（移动端）"
                  size="sm"
                  fullWidth="mobile"
                  overflow="scroll"
                  value={filter}
                  onValueChange={setFilter}
                  options={[
                    ["all", `全部 ${activeGates.length}`],
                    ["online", `在线 ${onlineCount}`],
                    ["attention", `注意 ${attention}`],
                    ["offline", `离线 ${offlineCount}`],
                    ["expiring", `到期 ${expiringCount}`],
                    ["traffic", `流量紧张 ${trafficTightCount}`],
                  ]}
                />
                <SearchInput
                  className="w-full"
                  aria-label="搜索 VPS（移动端）"
                  placeholder="搜索名称、地址或服务商…"
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                />
              </div>
            </Collapsible>
          </div>

          {gateHealthQuery.isError && (
            <div className="flex flex-wrap items-center gap-2 text-meta text-[var(--weir-ink-3)]">
              <span>24 小时健康条读取失败，当前显示为未知。</span>
              <Button type="button" size="xs" variant="ghost" onClick={() => void gateHealthQuery.refetch()}>
                重试
              </Button>
            </div>
          )}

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
                const online = isGateOnline(g);
                const gateForNode = { ...g, online };
                // Fix 1：严格走 freshHost，离线一律显未知，绝不渲染陈旧值。
                const fresh = freshHost(g.host, online);
                const cpu = fresh?.cpu_percent ?? null;
                const steal = fresh?.health?.cpu_steal ?? null;
                const memPct = fresh?.mem_total && fresh.mem_used != null ? Math.round((fresh.mem_used / fresh.mem_total) * 100) : null;
                const memDetail = fresh?.mem_total && fresh.mem_used != null ? `内存 ${compactGiB(fresh.mem_used)}/${compactGiB(fresh.mem_total)}` : "内存";
                const diskPct = fresh?.disk_total && fresh.disk_used != null ? Math.round((fresh.disk_used / fresh.disk_total) * 100) : null;
                const rw = g.status === "active" && g.state === "pending" ? (g.restart_window ?? null) : null;
                const folderStatus = rw
                  ? { tone: "warn" as const, text: formatRestartWindowStatus(rw) }
                  : gateFolderStatus(g);
                const folderTraffic = buildFolderTraffic(g);
                const layaBadge = scout ? null : gateLayaBadge(g, Boolean(laya.data?.enabled));

                // Fix 2：离线明确标 VPS 离线；在线使用 isNodeUsable。
                const okNodes = folderNodes.filter((n) => isNodeUsable(n, gateForNode)).length;
                const badNodes = folderNodes.filter((n) => n.enabled && n.object_state?.status === "failed").length;
                const pendingNodes = folderNodes.filter((n) => n.enabled && !isNodeUsable(n, gateForNode) && n.object_state?.status !== "failed").length;
                const nodeSummary = scout
                  ? "Scout 探针 · 仅测速"
                  : folderNodes.length === 0
                    ? "无节点"
                    : !online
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
                    ? `↓${formatByteRate(fresh.net_rx_bps)} ↑${formatByteRate(fresh.net_tx_bps)}`
                    : "吞吐未知";
                const p90Text =
                  typeof g.rate_p90_bps === "number" && Number.isFinite(g.rate_p90_bps) && g.rate_p90_bps > 0
                    ? `P90 ${formatByteRate(g.rate_p90_bps)}`
                    : "P90 未知";
                const specShort = [
                  fresh?.cpu_cores != null ? `${fresh.cpu_cores}C` : "",
                  compactGiB(fresh?.mem_total),
                ]
                  .filter(Boolean)
                  .join("·");

                const captionParts = [
                  cpu == null ? "CPU 未知" : `CPU ${Math.round(cpu)}%`,
                  steal != null && steal >= 5 ? `steal ${Math.round(steal)}%` : null,
                  throughputText,
                  !scout ? p90Text : null,
                  nodeSummary,
                  diskPct != null && diskPct >= 75 ? `磁盘 ${diskPct}%` : null,
                ].filter((part): part is string => Boolean(part));

                // Fix 5：StackedTags 保留到期/证书/流量/状态损坏/厂商/地域/规格标签，即使离线也绝不掩盖已到期！
                const stackTags: StackedTagItem[] = [];
                const corruptWarning = gateStateCorruptWarning(g);
                if (corruptWarning) {
                  stackTags.push({ id: "state-corrupt", label: corruptWarning.label || "状态损坏", tone: "warn" });
                }
                if (g.expiry_status === "expired") {
                  stackTags.push({ id: "expired", label: "已到期", tone: "bad" });
                } else if (g.expiry_status === "expiring") {
                  stackTags.push({
                    id: "expiring",
                    label: g.expiry_days_left === 0 ? "今日到期" : g.expiry_days_left != null ? `剩 ${g.expiry_days_left} 天` : "即将到期",
                    tone: "warn",
                  });
                }
                const certHealth = g.host?.health;
                if (isGateCertWarning(certHealth)) {
                  const expired = isGateCertExpired(certHealth);
                  const certDays = certHealth?.cert_days ?? 0;
                  stackTags.push({
                    id: "cert",
                    label: expired ? (certDays < 0 ? "证书过期" : "证书今日到期") : `证书 ${certDays}d`,
                    tone: expired ? "bad" : "warn",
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
                const advisorAsset = isAdmin ? findAdvisorForGate(advisorQuery.data, g.id).asset : null;
                const originInfo = isAdmin ? gateOriginMap.get(g.id) ?? null : null;
                const originErrorText =
                  isAdmin && gateOrigin.error
                    ? maskSensitiveText(
                        gateOrigin.error instanceof Error ? gateOrigin.error.message : String(gateOrigin.error),
                        masked,
                      )
                    : "";
                const originShowBadge =
                  isAdmin && Boolean(originInfo && originInfo.state !== "connected" && originInfo.state !== "loopback");
                const originBadge = originShowBadge
                  ? gateOriginStateMeta(originInfo, { masked })
                  : null;
                const { urgent: urgentTags, meta: metaTags } = splitFolderTags(stackTags);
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
                      className="group"
                      expanded={open}
                      controls={`folder-content-${g.id}`}
                      hue={(i % 2) as 0 | 1}
                      name={g.name}
                      address={g.public_host ? formatHost(g.public_host, masked) : null}
                      status={folderStatus}
                      traffic={folderTraffic}
                      headEnd={
                        advisorAsset || urgentTags.length > 0 || metaTags.length > 0 ? (
                          <span className="flex max-w-full flex-wrap items-center justify-start gap-[var(--weir-gap-5)]">
                            {advisorAsset && <GateRoleBadges asset={advisorAsset} compact />}
                            {urgentTags.length > 0 && <StackedTags interactive={false} maxVisible={2} items={urgentTags} />}
                            {metaTags.length > 0 && (
                              <span className="hidden group-hover:inline-flex group-focus-visible:inline-flex group-aria-expanded:inline-flex">
                                <StackedTags interactive={false} maxVisible={2} items={metaTags} />
                              </span>
                            )}
                          </span>
                        ) : undefined
                      }
                      cpu={cpu}
                      caption={
                        <span className="flex flex-col gap-[var(--weir-gap-3)]">
                          <span className="flex flex-wrap items-center gap-x-[var(--weir-gap-5)] gap-y-0">
                            {captionParts.map((part, idx) => (
                              <span key={idx} className="whitespace-nowrap">
                                {part}
                                {idx < captionParts.length - 1 && <span className="ml-[var(--weir-gap-5)]" aria-hidden>·</span>}
                              </span>
                            ))}
                          </span>
                          <span className="inline-flex items-center gap-[var(--weir-gap-5)]">
                            <span>24h</span>
                            <HealthStrip
                              buckets={gateHealthMap.get(String(g.id))}
                              bucketsFrom={gateHealthQuery.data?.buckets_from}
                              label={`${g.name} 近 24 小时健康`}
                            />
                          </span>
                          {rw && (
                            <span className="text-[var(--weir-ink-3)]">{formatRestartWindowMeta(rw)}</span>
                          )}
                          {isAdmin && (
                            <span className="flex min-w-0 flex-col gap-0.5">
                              <span className="inline-flex min-w-0 flex-wrap items-center gap-[var(--weir-gap-5)]">
                                <span className="shrink-0">连接地址</span>
                                {originInfo ? (
                                  <>
                                    <span
                                      className="min-w-0 truncate font-mono text-[var(--weir-ink-2)]"
                                      title={masked || !originInfo.center_url ? undefined : originInfo.center_url}
                                    >
                                      {formatCenterHost(originInfo.center_url, masked)}
                                    </span>
                                    {originBadge && (
                                      <Badge variant="status" tone={originBadge.tone} title={originBadge.title}>
                                        <StatusLamp size="sm" tone={originBadge.lamp} />
                                        {originBadge.label}
                                      </Badge>
                                    )}
                                  </>
                                ) : (
                                  <span
                                    className="min-w-0 text-[var(--weir-ink-2)]"
                                    title={originErrorText || undefined}
                                  >
                                    未知
                                  </span>
                                )}
                              </span>
                              {!originInfo && originErrorText && (
                                <small className="block whitespace-normal break-words text-[var(--weir-bad-ink)] [overflow-wrap:anywhere]">
                                  读取失败：{originErrorText}
                                </small>
                              )}
                            </span>
                          )}
                        </span>
                      }
                      metric={memPct}
                      metricUnit="%"
                      metricLabel={memDetail}
                      onClick={() => setExpanded(open ? null : String(g.id))}
                      files={folderNodes.slice(0, 3).map((n) => {
                        const relay = isRelayNode(n);
                        const chain = nodeChainRoute(n, nodes.data, listedGates);
                        const portMeta = relay ? "内部 UoT" : n.port ? String(n.port) + (n.network === "udp" ? "/udp" : "") : "";
                        const [, nTone] = nodeStatus(n, gateForNode);
                        return {
                          id: String(n.id),
                          chained: !!chain,
                          kind: chain ? `${chain.tag} ⇢` : relay ? "中转" : "节点",
                          title: relay ? "隐藏中转" : (protocolNames[n.protocol] ?? n.name),
                          meta: chain ? `→ ${chain.target}` : portMeta || null,
                          tone: nTone,
                        };
                      })}
                    />
                  ),
                  content: (
                    <div className="stack">
                      {rw && (
                        <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta">
                          <div className="min-w-0 flex flex-wrap items-center gap-x-2 gap-y-0.5">
                            <Badge variant="status" tone="warn">{formatRestartWindowStatus(rw)}</Badge>
                            <span className="text-[var(--weir-ink-3)]">{formatRestartWindowMeta(rw)}</span>
                          </div>
                          {isAdmin && (
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              disabled={restartWindowAction.isBusy(g.id)}
                              busy={restartWindowAction.isBusy(g.id)}
                              busyText="正在应用…"
                              onClick={() => void applyRestartWindowNow(g)}
                            >
                              立即生效
                            </Button>
                          )}
                        </div>
                      )}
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
        </>
      ) : view === "nodes" ? (
        <GateNodeTable gates={listedGates} nodes={nodes.data} openNode={openNode} />
      ) : routeGateId !== undefined ? (
        <div className="stack">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-meta text-[var(--weir-ink-2)]">
              当前仅显示 VPS「{listedGates.find((g) => g.id === routeGateId)?.name ?? `#${routeGateId}`}」的服务端分流规则
            </span>
            <Button
              size="sm"
              variant="ghost"
              onClick={() =>
                setParams(
                  (p) => {
                    p.delete("gate");
                    return p;
                  },
                  { replace: true },
                )
              }
            >
              显示全部 VPS
            </Button>
          </div>
          <GateServerRoutes gateId={routeGateId} />
        </div>
      ) : (
        <GateServerRoutes />
      )}
      {dialogs}
    </div>
  );
}

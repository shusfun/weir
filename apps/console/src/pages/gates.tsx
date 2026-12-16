import { recordFolderMotion } from "../lib/folder-motion";
import { SyncLine } from "../components/sync-line";
import { GateManagement } from "../components/gate-management";
// VPS 与节点：上方切换「VPS」（玻璃文件夹 + 紧凑协议行）与「全部节点」（自有节点筛选表 + 跨来源统一目录）。
import { useState, useMemo, useCallback, useRef, useEffect } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useQueries } from "@tanstack/react-query";
import { useQuery } from "../lib/query";
import {
  Badge,
  Button,
  FolderGrid,
  FolderSlot,
  GlassFolder,
  InsightBanner,
  MetricStrip,
  PageHeader,
  PageState,
  SearchInput,
  Segmented,
  SkeletonCards,
  useToast,
  type FolderStatus,
  type FolderTraffic,
} from "@weir/ui";
import { Plus, Server } from "lucide-react";
import { useDialogParam } from "../components/object-link";
import { nodeChainRoute } from "../components/node-summary";
import { NodeDetail } from "../components/node-detail";
import { GateEdit } from "../components/gate-edit";
import { MainlineBar } from "../components/mainline-bar";
import {
  ASSETS_SUMMARY_QUERY_KEY,
  AssetRenewDialog,
  ProviderExternalLink,
  formatMinorMoney,
  renewalCycleLabel,
  safeHttpUrl,
} from "../components/expiry-fields";
import { formatHost, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { GateDetail } from "../components/gate-detail";
import { api } from "../api";
import { State } from "../components/feedback";
import { InviteGate } from "../components/invite-gate";
import { CertManager } from "../components/cert-manager";
import { NodeWizard } from "../components/node-wizard";
import { useConsoleContext } from "../lib/console-context";
import { bytes, isScoutGate, type GateRole } from "../lib/models";
import {
  isRelayNode,
  objectStatus,
  nodeStatus,
  protocolNames,
  type AssetSummary,
  type Gate,
  type GateTrafficView,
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

// 文件夹右上角的状态标签：优先展示故障/离线/待生效，其次提示 7 天内到期的证书、VPS 到期与供应商流量 ≥80%。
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
  if (g.traffic_state === "critical") {
    return { tone: "bad", text: "流量 ≥95%" };
  }
  if (g.traffic_state === "warning") {
    return { tone: "warn", text: "流量 ≥80%" };
  }
  return null;
}

// 统一页头「N 件事要处理」、文件夹状态标签与「需要注意」筛选口径。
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

function buildFolderTraffic(g: Gate, detail?: GateTrafficView): FolderTraffic | undefined {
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
  const usedBytes = detail?.billed ?? detail?.used ?? null;
  const quotaBytes = detail?.settings?.quota ?? 0;
  const hasRatio = quotaBytes > 0 && usedBytes != null && Number.isFinite(usedBytes);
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

export function GatesPage() {
  const toast = useToast();
  const { masked } = usePrivacy();
  const gates = useQuery({
    queryKey: ["gates"],
    queryFn: async () => (await api("/admin/gates")).items as GateWithRole[],
    // 有 VPS 在自更新时刷新快一些，进度才连得上
    refetchInterval: (q) => ((q.state.data ?? []).some((g) => g.self_update?.state === "downloading" || g.self_update?.state === "replacing") ? 2000 : 10_000),
  });
  const nodes = useQuery({ queryKey: ["nodes"], queryFn: async () => (await api("/admin/nodes")).items as NodeItem[], refetchInterval: 10_000 });
  const laya = useQuery({ queryKey: ["laya"], queryFn: () => api("/admin/defense/laya") as Promise<{ enabled: boolean }> });
  const localGate = useQuery({ queryKey: ["local-gate"], queryFn: () => api("/admin/center/local-gate") as Promise<{ state: string }> });
  const assetSummary = useQuery({ queryKey: ASSETS_SUMMARY_QUERY_KEY, queryFn: () => api("/admin/assets/summary") as Promise<AssetSummary> });
  const [invite, setInvite] = useState(false);
  // wizard：建节点向导；数字是从某台 VPS 的「＋ 协议」打开的（这台 VPS 已选好）
  const [wizard, setWizard] = useState<number | "any" | null>(null);
  const [edit, setEdit] = useState<Gate | null>(null);
  const [renewGateId, setRenewGateId] = useState<number | null>(null);

  const listedGates = gates.data ?? [];
  const trafficTrackedGates = useMemo(
    () => listedGates.filter((g) => g.traffic_state && g.traffic_state !== "unset"),
    [listedGates],
  );
  const trafficQueries = useQueries({
    queries: trafficTrackedGates.map((g) => ({
      queryKey: ["gate-traffic", g.id] as const,
      queryFn: () => api(`/admin/gates/${g.id}/traffic`) as Promise<GateTrafficView>,
      staleTime: 15_000,
      refetchInterval: 30_000,
    })),
  });
  const trafficByGateId = useMemo(() => {
    const map = new Map<number, GateTrafficView>();
    trafficTrackedGates.forEach((g, idx) => {
      const data = trafficQueries[idx]?.data;
      if (data) map.set(g.id, data);
    });
    return map;
  }, [trafficTrackedGates, trafficQueries]);

  const refresh = () => Promise.all([gates.refetch(), nodes.refetch(), assetSummary.refetch()]);
  // 地址栏（对象链接、dsh 的界面导航、关系图）：?gate=编号 是这台 VPS 的详情；?node=编号 是节点详情；?certs=1 是证书窗口；
  // ?filter= 与 ?q= 仅用于列表筛选，与弹窗/展开参数（gate/node/expand）解耦共存。
  const [params, setParams] = useSearchParams();
  const focusParam = params.get("focus") ?? "";
  const view = params.get("view") === "nodes" || focusParam.startsWith("node:") ? "nodes" : "vps";
  const setView = (next: string) =>
    setParams(
      (p) => {
        if (next === "nodes") p.set("view", "nodes");
        else p.delete("view");
        return p;
      },
      { replace: true },
    );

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

  const activeGates = listedGates.filter((g) => g.status === "active");
  const offline = activeGates.filter((g) => !g.online).map((g) => `VPS「${g.name}」离线`);
  const pending = activeGates.filter((g) => g.state === "pending").map((g) => `VPS「${g.name}」配置待生效`);
  const failed = activeGates
    .filter((g) => g.state === "failed")
    .map((g) => `VPS「${g.name}」配置应用失败：${maskSensitiveText(g.last_error, masked)}`);
  const certIssues = activeGates
    .filter((g) => typeof g.host?.health?.cert_days === "number" && Number.isFinite(g.host.health.cert_days) && g.host.health.cert_days <= 7)
    .map((g) => `VPS「${g.name}」证书${(g.host?.health?.cert_days ?? 0) <= 0 ? "已过期" : `剩 ${g.host?.health?.cert_days} 天到期`}`);
  const expiryIssues = activeGates
    .filter(gateIsExpiring)
    .map((g) => `VPS「${g.name}」${g.expiry_status === "expired" ? "已到期" : "即将到期"}`);
  const trafficIssues = activeGates
    .filter(gateIsTrafficTight)
    .map((g) => `VPS「${g.name}」供应商流量${g.traffic_state === "critical" ? "已达 95%" : "已达 80%"}`);

  useConsoleContext({
    page: "VPS 与节点",
    list: {
      total: gates.data?.length ?? 0,
      filters: { 筛选: filter, 搜索: searchQuery },
      items: (gates.data ?? []).slice(0, 20).map((g) => ({ type: "gate", name: g.name, id: g.id })),
    },
    notices: [...offline, ...pending, ...failed, ...certIssues, ...expiryIssues, ...trafficIssues],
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
  const expiringCount = listedGates.filter(gateIsExpiring).length;
  const trafficTightCount = listedGates.filter(gateIsTrafficTight).length;

  const filteredGates = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return listedGates.filter((g) => {
      switch (filter) {
        case "online":
          if (!(g.status === "active" && g.online)) return false;
          break;
        case "attention":
          if (!gateNeedsAttention(g)) return false;
          break;
        case "offline":
          if (!(g.status === "active" && !g.online)) return false;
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
  }, [listedGates, filter, searchQuery]);

  const dayAgo = Date.now() - 86400_000;
  const restarts24h =
    activeGates.length > 0 && activeGates.every((g) => g.online && Array.isArray(g.kernel_events))
      ? activeGates.reduce(
          (sum, g) =>
            sum +
            (g.kernel_events ?? []).filter(
              (e) => (e.kind === "crash" || e.kind === "recover" || e.kind === "start") && e.at && Date.parse(e.at) >= dayAgo,
            ).length,
          0,
        )
      : null;

  const header = (
    <PageHeader
      size="hero"
      title={
        gates.isPending ? (
          "正在加载 VPS"
        ) : listedGates.length === 0 ? (
          "还没有 VPS"
        ) : (
          <>
            {onlineCount} 台 VPS 在线
            {attention > 0 && (
              <>
                <br />
                <button
                  type="button"
                  className="weir-press cursor-pointer border-0 bg-transparent p-0 text-left font-inherit text-inherit underline-offset-4 hover:underline"
                  onClick={() => jumpToGateFilter("attention")}
                >
                  {attention} 件事要处理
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
            : attention > 0
              ? failed[0] || pending[0] || offline[0] || certIssues[0] || expiryIssues[0] || trafficIssues[0]
              : listedGates.length === 0
                ? "用 SSH 一键接入 VPS 后，建节点、配证书与托管 Laya 都在这里完成。"
                : null}{" "}
          <SyncLine />
        </>
      }
      actions={
        <>
          {showLocalGateEntry && (
            <Button variant="outline" render={<Link to="/system?setting=local-gate" />}>
              {localGateActionLabel}
            </Button>
          )}
          <Button data-tour="new-node" variant="outline" disabled={!gates.data?.some((g) => g.status === "active" && !isScoutGate(g))} onClick={() => setWizard("any")}>
            <Plus />新建节点
          </Button>
          <Button onClick={() => setInvite(true)}>
            <Server />添加 VPS
          </Button>
        </>
      }
    />
  );

  const gateOf = (n: NodeItem) => gates.data?.find((g) => g.id === n.gate_id);
  const renewGate = renewGateId != null ? listedGates.find((g) => g.id === renewGateId) ?? null : null;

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
        gates={gates.data ?? []}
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

  const usableNodes = nodes.data.filter((n) => nodeStatus(n, gates.data.find((g) => g.id === n.gate_id))[1] === "ok").length;
  const metricActionClass =
    "weir-press weir-hit relative cursor-pointer border-0 bg-transparent p-0 font-inherit text-inherit underline-offset-4 hover:underline";

  return (
    <div className="stack" data-tour-online={gates.data.some((g) => g.status === "active" && g.online)} data-tour-has-nodes={nodes.data.length > 0}>
      {header}
      <MainlineBar current="gates" />
      {drafts.data && drafts.data.length > 0 && (
        <InsightBanner
          className="mt-[var(--weir-gap-25)]"
          title={drafts.data[0].steps?.[0]?.title || drafts.data[0].explain || "有待确认的草稿"}
          confidence={confidenceText(drafts.data[0])}
          progress={`${draftOriginLabel(drafts.data[0])} · 待你确认`}
          more={Math.max(0, drafts.data.length - 1)}
          action={<Button onClick={reopenDrafts}>去确认</Button>}
        />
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

      {assetSummary.data && (assetSummary.data.monthly_totals.length > 0 || assetSummary.data.unset_amount_count > 0) && (
        <div className="flex flex-wrap items-center gap-x-6 gap-y-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta">
          <span className="font-medium text-[var(--weir-ink-2)]">月均成本</span>
          {assetSummary.data.monthly_totals.length > 0 ? (
            assetSummary.data.monthly_totals.map((item) => (
              <span key={item.currency} className="inline-flex items-baseline gap-1.5 tabular-nums">
                <strong className="font-mono text-body text-[var(--weir-ink)]">
                  {formatMinorMoney(item.amount_minor, item.currency, item.decimals)}
                </strong>
                <span className="text-[var(--weir-ink-3)]">/ 月（{item.asset_count} 项）</span>
              </span>
            ))
          ) : (
            <span className="text-[var(--weir-ink-3)]">暂无已定价周期资产</span>
          )}
          <span className="text-[var(--weir-ink-3)] sm:ml-auto">
            未填金额 <strong className="font-mono text-[var(--weir-ink)]">{assetSummary.data.unset_amount_count}</strong> 台
          </span>
        </div>
      )}

      <div className="mt-[var(--weir-gap-25)] flex flex-wrap items-center justify-between gap-3">
        <Segmented aria-label="节点视图" value={view} onValueChange={setView} options={[["vps", `VPS ${gates.data.length}`], ["nodes", `全部节点 ${nodes.data.length}`]]} />
        <span className="text-meta text-[var(--weir-ink-3)]">{view === "vps" ? "点开文件夹快速管理节点与流量额度，完整诊断在详情里查看" : "按异常或协议筛选自有节点"}</span>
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
                ["all", `全部 ${listedGates.length}`],
                ["online", `在线 ${onlineCount}`],
                ["attention", `需要注意 ${attention}`],
                ["offline", `离线 ${offlineCount}`],
                ["expiring", `即将到期 ${expiringCount}`],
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

          {listedGates.length > 0 && filteredGates.length === 0 ? (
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
                const cpu = g.host?.cpu_percent;
                const steal = g.host?.health?.cpu_steal;
                const memPct = g.online && g.host?.mem_total && g.host.mem_used != null ? Math.round((g.host.mem_used / g.host.mem_total) * 100) : null;
                const memDetail = g.online && g.host?.mem_total && g.host.mem_used != null ? `内存 ${compactGiB(g.host.mem_used)}/${compactGiB(g.host.mem_total)}` : "内存";
                const diskPct = g.online && g.host?.disk_total && g.host.disk_used != null ? Math.round((g.host.disk_used / g.host.disk_total) * 100) : null;
                const folderStatus = gateFolderStatus(g);
                const folderTraffic = buildFolderTraffic(g, trafficByGateId.get(g.id));
                const layaBadge = scout ? null : gateLayaBadge(g, Boolean(laya.data?.enabled));
                const okNodes = folderNodes.filter((n) => n.object_state?.status === "ok").length;
                const badNodes = folderNodes.filter((n) => n.object_state?.status === "failed").length;
                const pendingNodes = folderNodes.filter((n) => {
                  const st = n.object_state?.status;
                  return !st || st === "partial" || st === "unknown" || st === "pending" || st === "stale" || st === "warning";
                }).length;
                const nodeSummary = scout
                  ? "Scout 探针 · 仅测速"
                  : folderNodes.length === 0
                    ? "无节点"
                    : [
                        `${okNodes}/${folderNodes.length} 可用`,
                        badNodes > 0 ? `${badNodes} 异常` : "",
                        pendingNodes > 0 ? `${pendingNodes} 待实测` : "",
                      ]
                        .filter(Boolean)
                        .join(" · ");
                const caption = [
                  cpu == null ? "CPU 未知" : `CPU ${Math.round(cpu)}%`,
                  steal != null && steal >= 5 ? `steal ${Math.round(steal)}%` : null,
                  nodeSummary,
                  diskPct != null && diskPct >= 75 ? `磁盘 ${diskPct}%` : null,
                  folderStatus && layaBadge ? layaBadge.text : null,
                ]
                  .filter(Boolean)
                  .join(" · ");
                const hasProvider = Boolean(g.provider_name?.trim() || safeHttpUrl(g.provider_url));
                const priceText = formatMinorMoney(g.renewal_amount_minor, g.renewal_currency);
                const cycleText = renewalCycleLabel(g.renewal_cycle);
                const headEnd = !folderStatus
                  ? scout
                    ? <Badge variant="soft" tone="info">Scout</Badge>
                    : layaBadge
                      ? <Badge variant="soft" tone={layaBadge.tone}>{layaBadge.text}</Badge>
                      : undefined
                  : undefined;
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
                      headEnd={headEnd}
                      cpu={cpu}
                      caption={caption}
                      metric={memPct}
                      metricUnit="%"
                      metricLabel={memDetail}
                      onClick={() => setExpanded(open ? null : String(g.id))}
                      files={folderNodes.slice(0, 3).map((n) => {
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
                      })}
                    />
                  ),
                  content: (
                    <div className="stack">
                      <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta">
                        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-[var(--weir-ink-3)]">
                          {hasProvider ? (
                            <span className="inline-flex min-w-0 items-center gap-1">
                              服务商：<ProviderExternalLink name={g.provider_name} url={g.provider_url} />
                            </span>
                          ) : (
                            <span>服务商未填</span>
                          )}
                          {(priceText || cycleText) && (
                            <span>
                              {priceText ? <strong className="font-mono text-[var(--weir-ink)]">{priceText}</strong> : null}
                              {priceText && cycleText ? " / " : ""}
                              {cycleText || null}
                            </span>
                          )}
                        </div>
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={g.status !== "active"}
                          onClick={() => setRenewGateId(g.id)}
                        >
                          我已续费
                        </Button>
                      </div>
                      <GateManagement gate={g} nodes={nodes.data} details compact onOpenNode={openNode} />
                    </div>
                  ),
                };
              })}
            >
              <FolderSlot title="添加 VPS" caption="用 SSH 一次装好" onClick={() => setInvite(true)} />
            </FolderGrid>
          )}
          <GettingStarted gates={gates.data} nodes={nodes.data} addGate={() => setInvite(true)} addNode={() => setWizard("any")} />
        </>
      ) : (
        <GateNodeTable gates={gates.data} nodes={nodes.data} openNode={openNode} />
      )}
      {dialogs}
    </div>
  );
}

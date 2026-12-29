import { GateBrowserTest } from "./browser-test";
import { GateManagement } from "./gate-management";
import { GateTraffic } from "./gate-traffic";
import { PendingExitStatusLine } from "./pending-exits";
import { GateLayaStatus } from "../features/ai/laya-gate-hosting";

const hotUserEventLabels: Record<string, string> = {
  hot_users_attempted: "尝试热更新用户",
  hot_users_succeeded: "热更新用户",
  hot_users_failed: "热更新失败",
  hot_users_fallback: "改为重启",
};
const kernelEventKind: Record<string, string> = {
  start: "启动",
  stop: "停止",
  crash: "异常退出",
  recover: "自动恢复",
  ...hotUserEventLabels,
};
const kernelEventReason: Record<string, string> = {
  ...hotUserEventLabels,
  force_disconnect: "撤权强制断开",
  restart: "配置变更重启",
  crash: "进程异常退出",
  recover: "自动拉起恢复",
  start: "启动内核",
  stop: "停止内核",
};

function KernelTimeline({ events }: { events?: KernelEvent[] }) {
  if (!events) return <small>断线记录未知</small>;
  if (!events.length) return <small>还没有内核启停记录</small>;
  return <Timeline label="断线时间线">{events.map((e, i) => {
    const tone =
      e.kind === "crash" || e.kind === "stop" || e.kind === "hot_users_failed"
        ? "fail"
        : e.kind === "hot_users_succeeded"
          ? "hot"
          : e.kind === "start" || e.kind === "recover" || e.kind === "hot_users_fallback"
            ? "restart"
            : "unknown";
    const pid = e.pid == null ? "进程号未知" : `PID ${e.pid}`;
    const drops = formatKernelEventDrops(e);
    const kindText = (e.kind ? kernelEventKind[e.kind] : undefined) ?? (e.kind || "未知");
    const reasonText = e.reason && e.reason !== e.kind ? (kernelEventReason[e.reason] ?? e.reason) : "";
    const revText = typeof e.revision === "number" && Number.isFinite(e.revision) && e.revision > 0 ? `版本 ${e.revision}` : "";
    const at = !e.at || e.at.startsWith("0001") ? null : date(e.at);
    return (
      <TimelineItem
        key={`${e.at}-${i}`}
        time={at}
        tone={tone}
        title={`${e.kernel || "内核"} · ${kindText}`}
        description={[revText, pid, drops, reasonText].filter(Boolean).join(" · ")}
        trace={e.trace_id}
      />
    );
  })}</Timeline>;
}
// VPS 详情：主机观测（缺失显示「未知」）、本机其他程序占用的端口、内核版本锁定、内核诊断 / 重启、节点出口关系。
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../lib/query";
import { Badge, Button, Card, Collapsible, Dialog, DialogContent, DialogPinned, DialogTitle, DialogDescription, Field, GlassFolder, HealthRing, Input, InsightBanner, Notice, ObjectHeader, SectionHeader, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, StatusLamp, Tabs, TabsList, TabsPanel, TabsTab, TextLink, Timeline, TimelineItem, useConfirm, ActionGroup } from "@weir/ui";
import { GateLifecycle } from "./gate-delete";
import { useCloudflareSettings } from "./cloudflare-settings";
import { GateServerRoutes } from "./gate-server-routes";
import { GateHealthList, healthItems } from "./gate-health";
import { confidenceText, reopenDrafts, useDrafts } from "./draft-confirm";
import { isRelayNode, protocolNames, relativeTime } from "../lib/core";
import { AssetRenewDialog, ExpiryBadge, ProviderExternalLink, formatMinorMoney, renewalCycleLabel, safeHttpUrl } from "./expiry-fields";
import { formatDisplayIP, formatHost, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { ApiError, api, clause } from "../api";
import { applyGateRestartWindowNow, formatRestartWindowMeta, formatRestartWindowStatus, type GateRestartWindow } from "../lib/restart-window";
import { useRowAction } from "../lib/action";
import { GateUpdateLine, GateVersion, gateLags } from "./gate-version";
import { GateStateCorruptNotice } from "./gate-state-corrupt-notice";
import { gateConnectionBadgeMeta, isGateOnline } from "../lib/lines-view";
import { ActionsWait } from "./wait";
import { State } from "./feedback";
import { bytes, date, isScoutGate, type GateRole } from "../lib/models";
import type { Gate, KernelEvent, NodeItem } from "../lib/core";
import { KernelDiagnostics, type KernelInfo } from "./kernel-diagnostics";
import { GateCerts } from "./node-certs";
import { ProcessUsage, freshHost } from "./resource-usage";
import { NodeSummary } from "./node-summary";
import { HistoryCharts } from "./history-charts";
import { GateRateHistory } from "./gate-rate-history";
import { GateTopology } from "./gate-topology";
import { formatByteRate } from "../lib/format-rate";
import { useIsAdmin } from "../lib/role";
import { formatKernelEventDrops, resolveGateDetailTab, type GateHealthEx } from "../lib/gate-insights";
import {
  GateAdvisorBanner,
  GateBenchmarkSection,
  GateOptimizeControl,
  GatePeakCompare,
  GateRoleBadges,
  findAdvisorForGate,
  useGateOptimize,
  useScenarioAdvisor,
} from "./gate-optimize";
import { ObjectContext } from "./object-context";
import { ObjectLink } from "./object-link";
import { exitKindName, probeText } from "./chain-exit";
import { NodeAccess } from "./node-access";
import { useConsoleContext } from "../lib/console-context";
interface Port {
  port: number;
  proto: string;
  process?: string;
}

const unknown = "未知";
export const pct = (v: unknown) => (typeof v === "number" ? v.toFixed(1) + "%" : unknown);
export const size = (v: unknown) => (typeof v === "number" ? bytes(v) : unknown);
const uptime = (v: unknown) => (typeof v === "number" ? `${Math.floor(v / 86400)} 天 ${Math.floor((v % 86400) / 3600)} 小时` : unknown);

function isIpLiteral(raw?: string | null): boolean {
  const s = (raw ?? "").trim();
  if (!s) return false;
  const bare = s.startsWith("[") && s.endsWith("]") ? s.slice(1, -1) : s;
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(bare)) {
    return bare.split(".").every((part) => Number(part) <= 255);
  }
  return bare.includes(":") && /^[0-9a-fA-F:]+$/.test(bare);
}

export function GateDetail({
  gate,
  nodes,
  close,
  layout = "sheet",
  onOpenNode,
}: {
  gate: Gate & { role?: GateRole; restart_window?: GateRestartWindow | null; listening_ports?: Port[]; kernel_pins?: Record<string, string>; xray_stats_port?: number; singbox_stats_port?: number };
  nodes: NodeItem[];
  close: () => void;
  layout?: "sheet" | "page";
  onOpenNode?: (node: NodeItem) => void;
}) {
  const { masked } = usePrivacy();
  const isAdmin = useIsAdmin();
  const scout = isScoutGate(gate);
  const canOptimize = isAdmin && !scout;
  const [params, setParams] = useSearchParams();
  const tabKey = layout === "page" ? "tab" : "detail_tab";
  const rawTab = params.get(tabKey) || "overview";
  const resolvedTab = resolveGateDetailTab(rawTab, { scout, isAdmin });
  const tab = resolvedTab.tab;
  const [peakOpen, setPeakOpen] = useState(resolvedTab.expandPeak);
  useEffect(() => {
    setPeakOpen(resolvedTab.expandPeak);
  }, [gate.id, resolvedTab.expandPeak]);
  const setTab = (value: string) => setParams(p => { p.set(tabKey, value); return p; }, { replace: true });
  const [renewOpen, setRenewOpen] = useState(false);
  const [healthOverride, setHealthOverride] = useState<GateHealthEx | null>(null);
  useEffect(() => {
    setHealthOverride(null);
  }, [gate.id]);
  useConsoleContext({ dialog: { title: "VPS 详情", step: ({ overview: "概览", nodes: "节点与出口", routes: "服务端分流", kernels: "内核", certs: "证书", traffic: "流量", health: "体检", laya: "Laya", timeline: "断线时间线" } as Record<string, string>)[tab] } });
  const advisorQuery = useScenarioAdvisor(isAdmin);
  const advisor = findAdvisorForGate(advisorQuery.data, gate.id);
  const optimize = useGateOptimize({
    gateId: gate.id,
    gateName: gate.name,
    onHealthUpdated: (next) => setHealthOverride((prev) => ({ ...(prev ?? {}), ...next })),
  });
  const drafts = useDrafts();
  const laya = useQuery({ queryKey: ["laya"], queryFn: () => api("/admin/defense/laya") as Promise<{ enabled: boolean }> });
  const showLaya = !scout && Boolean(gate.laya?.state === "active" || gate.laya?.state === "stopped" || laya.data?.enabled || tab === "laya");
  const confirm = useConfirm();
  const kernels = useQuery({ queryKey: ["kernels"], queryFn: async () => (await api("/admin/kernels")).kernels as Record<string, KernelInfo> });
  const [pins, setPins] = useState<Record<string, string>>(gate.kernel_pins ?? {});
  const navigate = useNavigate();
  const [diag, setDiag] = useState<{ kernel: string; result: Record<string, unknown> } | null>(null);
  const gateOnline = isGateOnline(gate);
  const gateConn = gateConnectionBadgeMeta(gate);
  const queryClient = useQueryClient();
  const restartWindow = gate.status === "active" && gate.state === "pending" ? (gate.restart_window ?? null) : null;
  const gateConnLabel = restartWindow ? formatRestartWindowStatus(restartWindow) : gateConn.label;
  const restartWindowAction = useRowAction<string>({ invalidate: [["gates"], ["gate", gate.id]] });
  const applyRestartWindowNow = async () => {
    if (!isAdmin || !restartWindow) return;
    if (
      !(await confirm({
        title: `立即生效「${gate.name}」？`,
        description: "立即重启内核，这台 VPS 上所有连接会断开一次",
        confirmText: "立即生效",
        tone: "danger",
      }))
    ) {
      return;
    }
    await restartWindowAction.run(
      "apply-now",
      async () => {
        try {
          await applyGateRestartWindowNow(gate.id);
        } catch (err) {
          if (err instanceof ApiError && err.code === "restart_window_not_pending") {
            void Promise.all([
              queryClient.invalidateQueries({ queryKey: ["gates"] }),
              queryClient.invalidateQueries({ queryKey: ["gate", gate.id] }),
            ]);
          }
          throw err;
        }
      },
      "已请求立即生效",
      { fail: "立即生效请求失败" },
    );
  };
  const h = freshHost(gate.host, gateOnline) ?? {};
  const mergedHealth: GateHealthEx | null =
    h.health || healthOverride ? { ...(h.health ?? {}), ...(healthOverride ?? {}) } : null;
  // 本项目自己的端口：节点端口与两个内核的统计端口（只监听回环）。
  const own = new Set([...nodes.filter((n) => n.gate_id === gate.id && n.port != null).map((n) => n.port as number), gate.xray_stats_port ?? 0, gate.singbox_stats_port ?? 0]);
  const foreign = (gate.listening_ports ?? []).filter((p) => !own.has(p.port));
  const { run, isBusy, waitFor } = useRowAction<string>();
  const cf = useCloudflareSettings(true);
  const cfAction = useRowAction<string>({ invalidate: [["gates"], ["cloudflare-settings"]] });
  const [originIp, setOriginIp] = useState("");
  const [cfError, setCfError] = useState("");
  useEffect(() => {
    setOriginIp("");
    setCfError("");
  }, [gate.id]);
  const cfRecord = cf.data?.managed_records?.[String(gate.id)];
  const boundHost = gate.cf_dns_hostname || cfRecord?.hostname || "";
  const showCfDns = !scout && Boolean(cf.error || cf.data?.enabled || gate.cf_dns_hostname || cfRecord);
  const gateActive = gate.status === "active";
  const hostIsIp = isIpLiteral(gate.public_host);
  const trimmedOriginIp = originIp.trim();

  const bindOrSyncCfDns = async (mode: "bind" | "sync") => {
    if (!gateActive) return;
    setCfError("");
    const hasManualIp = Boolean(trimmedOriginIp);
    const payload = hasManualIp ? { origin_ip: trimmedOriginIp } : {};
    const okMsg =
      mode === "bind"
        ? "已绑定 Cloudflare 橙云域名"
        : hasManualIp
          ? "已更新 Cloudflare 回源 IP"
          : "已同步 Cloudflare DNS 解析记录";
    const failMsg =
      mode === "bind"
        ? "绑定 Cloudflare 橙云域名失败"
        : hasManualIp
          ? "更新 Cloudflare 回源 IP 失败"
          : "同步 Cloudflare DNS 记录失败";
    const waitMsg =
      mode === "bind"
        ? `正在为 ${gate.name} 绑定 Cloudflare 橙云域名`
        : hasManualIp
          ? `正在更新 ${gate.name} 的 Cloudflare 回源 IP`
          : `正在同步 ${gate.name} 的 Cloudflare DNS 记录`;
    await cfAction.run(
      mode,
      async () => {
        try {
          await api(`/admin/gates/${gate.id}/cf-dns`, "POST", payload);
          if (hasManualIp || mode === "bind") setOriginIp("");
        } catch (err) {
          setCfError(err instanceof Error ? err.message : String(err));
          throw err;
        }
      },
      okMsg,
      {
        fail: failMsg,
        wait: { label: waitMsg, max: 20 },
      },
    );
  };

  const restoreAutoCfDns = async () => {
    if (!gateActive) return;
    setCfError("");
    await cfAction.run(
      "auto",
      async () => {
        try {
          await api(`/admin/gates/${gate.id}/cf-dns`, "POST", { origin_ip: "" });
          setOriginIp("");
        } catch (err) {
          setCfError(err instanceof Error ? err.message : String(err));
          throw err;
        }
      },
      "已恢复跟随 VPS 公网地址自动解析",
      {
        fail: "恢复自动解析失败",
        wait: { label: `正在为 ${gate.name} 恢复自动解析`, max: 20 },
      },
    );
  };

  const unbindCfDns = async () => {
    if (
      !(await confirm({
        title: `解绑「${gate.name}」的 Cloudflare 橙云域名？`,
        description: `将移除托管 DNS 记录「${boundHost}」；已关联此域名的优选节点回源地址需同步调整。`,
        confirmText: "确认解绑",
        tone: "danger",
      }))
    ) {
      return;
    }
    setCfError("");
    await cfAction.run(
      "unbind",
      async () => {
        try {
          await api(`/admin/gates/${gate.id}/cf-dns`, "DELETE");
          setOriginIp("");
        } catch (err) {
          setCfError(err instanceof Error ? err.message : String(err));
          throw err;
        }
      },
      "已解绑 Cloudflare 橙云域名",
      {
        fail: "解绑 Cloudflare 橙云域名失败",
        wait: { label: `正在解绑 ${gate.name} 的 Cloudflare DNS 记录`, max: 20 },
      },
    );
  };
  const mine = nodes.filter((n) => n.gate_id === gate.id);
  const exitName = (n: NodeItem) => {
    if (n.exit.kind === "freedom") return "直连";
    if (n.exit.kind === "source") return "订阅源节点";
    if (n.exit.kind !== "node") return `${exitKindName[n.exit.kind]} ${n.exit.address ?? ""}${n.exit.port ? ":" + n.exit.port : ""}`;
    const x = nodes.find((y) => y.id === n.exit.node_id);
    return <>经 <ObjectLink to={{ type: "node", id: n.exit.node_id ?? undefined, name: x?.name ?? "节点" }} />{x?.gate_name ? `（${x.gate_name}）` : ""}</>;
  };
  const fw = gate.firewall;
  const gateDraft = (drafts.data?.drafts ?? []).find((d) => d.gate_id === gate.id);
  const reachLatencies = mine
    .filter((n) => n.reach?.status === "ok" && typeof n.reach.latency_ms === "number" && Number.isFinite(n.reach.latency_ms))
    .map((n) => n.reach!.latency_ms as number);
  const minReachMs = reachLatencies.length > 0 ? Math.min(...reachLatencies) : null;
  const tabsList = (className?: string) => (
    <TabsList aria-label="VPS 详情" className={className}>
      <TabsTab value="overview">概览</TabsTab>
      {!scout && <TabsTab value="nodes">节点与出口 {mine.length}</TabsTab>}
      {!scout && <TabsTab value="routes">服务端分流</TabsTab>}
      {!scout && <TabsTab value="kernels">内核</TabsTab>}
      {!scout && <TabsTab value="certs">证书</TabsTab>}
      <TabsTab value="traffic">流量</TabsTab>
      <TabsTab value="health">体检</TabsTab>
      {showLaya && <TabsTab value="laya">Laya</TabsTab>}
      <TabsTab value="timeline">断线时间线</TabsTab>
    </TabsList>
  );
  const body = (
    <>
        <div className={layout === "page" ? "stack" : "stack min-w-0"}>
          {layout === "sheet" && (
            <div className="stack-tight">
              <div className="flex flex-wrap items-center gap-2 text-meta text-[var(--weir-ink-3)]">
                <span>{[scout ? "Scout 探针" : null, gate.public_host ? formatHost(gate.public_host, masked) : "等待上报地址", gate.arch || "架构未知", gate.last_seen_at ? relativeTime(gate.last_seen_at) + "心跳" : "心跳未知"].filter(Boolean).join(" · ")}</span>
                {gateLags(gate) && <GateVersion gate={gate} />}
                {isAdmin && <GateRoleBadges asset={advisor.asset} />}
              </div>
              {gateDraft && (
                <InsightBanner
                  title={gateDraft.steps?.[0]?.title || gateDraft.explain || "有待确认的草稿"}
                  confidence={confidenceText(gateDraft)}
                  progress={`影响这台的 ${mine.length} 个节点 · 草稿已生成`}
                  action={<Button size="sm" onClick={reopenDrafts}>去确认</Button>}
                />
              )}
            </div>
          )}
          <GateUpdateLine gate={gate} />
          <GateStateCorruptNotice gate={gate} isAdmin={isAdmin} />
          {restartWindow && (
            <Notice tone="warn">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="min-w-0 flex flex-wrap items-center gap-x-2 gap-y-0.5">
                  <span className="font-medium text-[var(--weir-ink)]">{formatRestartWindowStatus(restartWindow)}</span>
                  <span className="text-meta text-[var(--weir-ink-3)]">{formatRestartWindowMeta(restartWindow)}</span>
                </div>
                {isAdmin && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={restartWindowAction.isBusy("apply-now")}
                    busy={restartWindowAction.isBusy("apply-now")}
                    busyText="正在应用…"
                    onClick={() => void applyRestartWindowNow()}
                  >
                    立即生效
                  </Button>
                )}
              </div>
            </Notice>
          )}

          <Tabs value={tab} onValueChange={v => setTab(String(v))}>
            {layout === "page" && tabsList()}
            <TabsPanel value="traffic" className="stack">
              <GateTraffic gateID={gate.id} />
              {canOptimize && (
                <Collapsible
                  variant="card"
                  title="白天 vs 晚高峰"
                  open={peakOpen}
                  onOpenChange={setPeakOpen}
                >
                  {peakOpen && <GatePeakCompare gateId={gate.id} embedded />}
                </Collapsible>
              )}
            </TabsPanel>
            <TabsPanel value="health" className="stack">
              {canOptimize && (
                <GateOptimizeControl
                  gateOnline={gateOnline}
                  busy={optimize.busy}
                  result={optimize.result}
                  health={mergedHealth}
                  error={optimize.error}
                  onOptimize={() => void optimize.runOptimize()}
                />
              )}
              <div className="grid items-start gap-[var(--weir-gap-29)] lg:grid-cols-[301px_minmax(0,1fr)]">
                <Card className="flex flex-col items-center p-[var(--weir-gap-21)] text-center">
                  <HealthRing segments={healthItems(mergedHealth).map((i) => (i.status === "bad" ? "bad" : i.status === "warn" ? "warn" : i.status === "unknown" && i.label === "未知" ? "unknown" : "ok"))} title={`${healthItems(mergedHealth).length} 项`} caption={(() => { const n = healthItems(mergedHealth).filter((i) => i.status === "bad" || i.status === "warn").length; return n ? `${n} 项需要处理` : "没有需要处理的项"; })()} />
                  <p className="mt-[var(--weir-gap-9)] mb-0 text-meta text-[var(--weir-ink-3)]">每次心跳随主机观测上报，不改系统、不重启内核</p>
                </Card>
                <Card className="overflow-hidden p-0"><GateHealthList health={mergedHealth} /></Card>
              </div>
            </TabsPanel>
            {showLaya && <TabsPanel value="laya" className="stack">
              <GateLayaStatus gateId={gate.id} colocated={Boolean(gate.colocated)} />
            </TabsPanel>}
            <TabsPanel value="timeline" className="stack">
              <KernelTimeline events={gate.kernel_events} />
            </TabsPanel>
            <TabsPanel value="overview" className="stack">
          {isAdmin && (
            <GateAdvisorBanner
              advices={advisor.advices}
              canOptimize={canOptimize}
              optimizeBusy={optimize.busy}
              onOptimize={() => {
                void optimize.runOptimize().then((ran) => {
                  if (ran) setTab("health");
                });
              }}
              onBenchmark={() => {
                const el = document.getElementById(`gate-benchmark-${gate.id}`);
                el?.scrollIntoView({ behavior: "smooth", block: "start" });
              }}
              onOpenTab={setTab}
            />
          )}
          <ObjectContext type="gate" objectKey={gate.id} />
          {scout && (
            <Notice tone="info">
              此设备为 Scout 探针角色，专用于边缘候选发现与主动测速，不开放代理入站、内核托管或 Cloudflare 回源绑定。
            </Notice>
          )}
          <div className="rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-4">
            <div className="detail-grid">
              <div><span>CPU</span><strong>{pct(h.cpu_percent)}</strong></div>
              <div><span>CPU 抢占</span><strong>{typeof h.health?.cpu_steal === "number" ? `${h.health.cpu_steal.toFixed(1)}%` : unknown}</strong></div>
              <div><span>负载 (1/5/15)</span><strong>{typeof h.load1 === "number" ? `${h.load1.toFixed(2)} / ${typeof h.load5 === "number" ? h.load5.toFixed(2) : unknown} / ${typeof h.load15 === "number" ? h.load15.toFixed(2) : unknown}` : unknown}</strong></div>
              <div><span>运行时间</span><strong>{uptime(h.uptime_secs)}</strong></div>
              <div><span>内存</span><strong>{size(h.mem_used)} / {size(h.mem_total)}</strong></div>
              <div><span>Swap</span><strong>{h.swap_total != null ? `${size(h.swap_used)} / ${size(h.swap_total)}` : unknown}</strong></div>
              <div><span>磁盘</span><strong>{size(h.disk_used)} / {size(h.disk_total)}</strong></div>
              <div><span>实时吞吐</span><strong>{h.net_rx_bps != null || h.net_tx_bps != null ? `↓ ${formatByteRate(h.net_rx_bps)} · ↑ ${formatByteRate(h.net_tx_bps)}` : unknown}</strong></div>
              <div><span>网卡累计</span><strong>↓ {size(h.net_rx_bytes)} · ↑ {size(h.net_tx_bytes)}</strong></div>
              <div><span>TCP / UDP 连接</span><strong>{h.tcp_conns != null || h.udp_conns != null ? `${h.tcp_conns ?? unknown} / ${h.udp_conns ?? unknown}` : unknown}</strong></div>
              <div><span>CPU 规格</span><strong>{h.cpu_model ? `${h.cpu_model}${h.cpu_cores ? ` (${h.cpu_cores}C)` : ""}` : h.cpu_cores != null ? `${h.cpu_cores} 核` : unknown}</strong></div>
              <div><span>系统 / 内核</span><strong>{[h.os_name, h.kernel_version].filter(Boolean).join(" · ") || unknown}</strong></div>
              <div><span>虚拟化 / 架构</span><strong>{[h.virtualization, gate.arch].filter(Boolean).join(" · ") || unknown}</strong></div>
              <div><span>在线率 (7d/30d/90d)</span><strong>{[gate.uptime_7d_pct, gate.uptime_30d_pct, gate.uptime_90d_pct].some((v) => typeof v === "number") ? [gate.uptime_7d_pct, gate.uptime_30d_pct, gate.uptime_90d_pct].map((v) => (typeof v === "number" ? `${v.toFixed(1)}%` : unknown)).join(" / ") : unknown}</strong></div>
              <div><span>代理流量 (24h / 7d)</span><strong>{gate.proxy_traffic_24h != null || gate.proxy_traffic_7d != null ? `${gate.proxy_traffic_24h != null ? bytes(gate.proxy_traffic_24h) : unknown} / ${gate.proxy_traffic_7d != null ? bytes(gate.proxy_traffic_7d) : unknown}` : unknown}</strong></div>
              <div><span>24h 活跃用户 / P90</span><strong>{`${gate.active_users_24h != null ? `${gate.active_users_24h} 人` : unknown} · ${gate.rate_p90_bps != null && gate.rate_p90_bps > 0 ? formatByteRate(gate.rate_p90_bps) : unknown}`}</strong></div>
            </div>
          </div>
          {(() => {
            const hasProvider = Boolean(gate.provider_name?.trim() || safeHttpUrl(gate.provider_url));
            const priceText = formatMinorMoney(gate.renewal_amount_minor, gate.renewal_currency);
            const cycleText = renewalCycleLabel(gate.renewal_cycle);
            const maskedHost = gate.public_host ? formatHost(gate.public_host, masked) : "等待上报地址";
            return (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5 text-meta">
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-[var(--weir-ink-2)]">{maskedHost}</span>
                    {scout && <Badge variant="soft" tone="info">Scout 探针</Badge>}
                    <ExpiryBadge status={gate.expiry_status} daysLeft={gate.expiry_days_left} expiresAt={gate.expires_at} expiresDate={gate.expires_date} showActive />
                    {!gate.expires_at && <span className="text-[var(--weir-ink-3)]">未设置到期日期</span>}
                  </div>
                  {(hasProvider || priceText || cycleText || gate.billing_note) && (
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[var(--weir-ink-3)]">
                      {hasProvider && (
                        <span className="inline-flex min-w-0 items-center gap-1">
                          服务商：<ProviderExternalLink name={gate.provider_name} url={gate.provider_url} />
                        </span>
                      )}
                      {(priceText || cycleText) && (
                        <span>
                          {priceText ? <strong className="font-mono text-[var(--weir-ink)]">{priceText}</strong> : null}
                          {priceText && cycleText ? " / " : ""}
                          {cycleText || null}
                        </span>
                      )}
                      {gate.billing_note && <span className="break-words">备注：{gate.billing_note}</span>}
                    </div>
                  )}
                </div>
                {(gate.expires_at || gate.renewal_cycle || (gate.renewal_amount_minor != null && gate.renewal_amount_minor > 0)) && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={!gateActive}
                    onClick={() => setRenewOpen(true)}
                  >
                    我已续费
                  </Button>
                )}
              </div>
            );
          })()}
          {showCfDns && (
            <div className="stack">
              <SectionHeader
                flush
                title="Cloudflare 橙云托管域名"
                description="用于 CF 优选节点的橙云代理回源；自动分配一级子域名并按 VPS 签发精确证书"
                actions={
                  <TextLink render={<Link to="/system?tab=domain&setting=cloudflare" onClick={layout === "sheet" ? close : undefined} />}>
                    Cloudflare 设置
                  </TextLink>
                }
              />
              {cf.error && (
                <Notice tone="bad">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span>读取 Cloudflare 托管配置失败：{clause(cf.error)}</span>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={cf.isFetching}
                      busy={cf.isFetching}
                      busyText="正在重试…"
                      onClick={() => void cf.refetch()}
                    >
                      重试
                    </Button>
                  </div>
                </Notice>
              )}
              {boundHost ? (
                <div className="stack-tight rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <code className="break-all font-[family-name:var(--weir-mono)] text-body text-[var(--weir-ink)]">{formatHost(boundHost, masked)}</code>
                      <Badge variant="status" tone="ok">已绑定</Badge>
                      {cfRecord && (
                        <Badge variant="soft" tone={cfRecord.manual_origin ? "warn" : "neutral"}>
                          {cfRecord.manual_origin ? "手动指定源站 IP" : "跟随 VPS 公网地址自动解析"}
                        </Badge>
                      )}
                    </div>
                    {cfRecord?.ip ? (
                      <small className="block text-[var(--weir-ink-3)]">当前回源 IP：{formatDisplayIP(cfRecord.ip, masked)}</small>
                    ) : !cfRecord && cf.error ? (
                      <small className="block text-[var(--weir-ink-3)]">解析记录详情未知，请重试读取 Cloudflare 配置</small>
                    ) : null}
                  </div>
                  <Field
                    label="更新源站公网 IP（选填）"
                    name="origin_ip"
                    hint="留空保持当前回源方式并重同步；填入新公网 IP 将切换为手动指定"
                  >
                    <Input
                      autoComplete="off"
                      className="font-[family-name:var(--weir-mono)]"
                      placeholder={masked ? "隐私模式已隐藏" : cfRecord?.ip || (hostIsIp ? gate.public_host : "例如 203.0.113.10")}
                      value={originIp}
                      disabled={!gateActive || cfAction.isBusy()}
                      onChange={(e) => {
                        setOriginIp(e.target.value);
                        if (cfError) setCfError("");
                      }}
                    />
                  </Field>
                  <ActionGroup>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={cfAction.isBusy() || !gateActive}
                      busy={cfAction.isBusy("sync")}
                      busyText={trimmedOriginIp ? "正在更新…" : "正在同步…"}
                      onClick={() => void bindOrSyncCfDns("sync")}
                    >
                      {trimmedOriginIp ? "更新回源 IP" : "同步解析记录"}
                    </Button>
                    {cfRecord?.manual_origin && (
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={cfAction.isBusy() || !gateActive}
                        busy={cfAction.isBusy("auto")}
                        busyText="正在恢复…"
                        onClick={() => void restoreAutoCfDns()}
                      >
                        恢复自动解析
                      </Button>
                    )}
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={cfAction.isBusy()}
                      busy={cfAction.isBusy("unbind")}
                      busyText="正在解绑…"
                      onClick={() => void unbindCfDns()}
                    >
                      解绑橙云域名
                    </Button>
                  </ActionGroup>
                  <ActionsWait wait={cfAction.waitFor("sync") || cfAction.waitFor("auto") || cfAction.waitFor("unbind")} />
                </div>
              ) : cf.data?.enabled ? (
                <div className="stack-tight">
                  <Field
                    label="指定源站公网 IP（选填）"
                    name="origin_ip"
                    hint={
                      hostIsIp
                        ? "留空则使用当前 VPS 公网地址"
                        : gate.public_host?.trim()
                          ? "当前 VPS 公网地址为域名，默认自动解析；也可手动指定源站公网 IP"
                          : "当前 VPS 尚未设置公网地址，可在此手动指定源站公网 IP"
                    }
                  >
                    <Input
                      autoComplete="off"
                      className="font-[family-name:var(--weir-mono)]"
                      placeholder={masked ? "隐私模式已隐藏" : hostIsIp ? gate.public_host : "例如 203.0.113.10"}
                      value={originIp}
                      disabled={!gateActive || cfAction.isBusy()}
                      onChange={(e) => {
                        setOriginIp(e.target.value);
                        if (cfError) setCfError("");
                      }}
                    />
                  </Field>
                  <ActionGroup>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={cfAction.isBusy() || !gateActive}
                      busy={cfAction.isBusy("bind")}
                      busyText="正在绑定…"
                      onClick={() => void bindOrSyncCfDns("bind")}
                    >
                      绑定橙云回源域名
                    </Button>
                    <ActionsWait wait={cfAction.waitFor("bind")} />
                  </ActionGroup>
                </div>
              ) : null}
              {!gateActive && (
                <Notice tone="warn">VPS 已停用身份，需在有效状态下才能绑定或更新。</Notice>
              )}
              {cfError && (
                <Notice tone="bad">{cfError}</Notice>
              )}
            </div>
          )}
          {canOptimize && (
            <GateBenchmarkSection
              gateId={gate.id}
              gateOnline={gateOnline}
              sectionId={`gate-benchmark-${gate.id}`}
            />
          )}
          <SectionHeader flush title="流量与主机曲线" />
          <HistoryCharts path={`/admin/gates/${gate.id}/history`} host />
          {!scout && <GateRateHistory gateID={gate.id} />}
          <SectionHeader flush title="本机防火墙" description={fw?.managed_version ? "自动放行带 Weir 标记的节点端口；云安全组需在云厂商后台放行。" : "此版本暂不支持自动管理节点端口；请在宿主机与云安全组放行。"} />
          <small>
            {!fw ? unknown : fw.error ? `${fw.tool}：读取失败（${fw.error}）` : fw.tool === "none" ? "没有检测到防火墙" : !fw.active ? `${fw.tool} 未启用（全部放行）` : `${fw.tool} 已启用，放行 ${fw.rules?.length ? fw.rules.join("、") : "无端口"}`}
          </small>
          <SectionHeader flush title="其他程序占用的端口" />
          {gate.listening_ports_unavailable ? <small>端口占用暂时读不到</small> : foreign.length === 0 ? <small>{gate.listening_ports ? "没有" : unknown}</small> : (
            <div className="flex flex-wrap gap-1.5">{foreign.map((p) => <Badge key={p.proto + p.port} variant="soft" tone="neutral">{p.port}/{p.proto}{p.process ? ` ${p.process}` : ""}</Badge>)}</div>
          )}
          {!scout && <GateBrowserTest gateId={gate.id} />}
            </TabsPanel>
            {!scout && <TabsPanel value="kernels" className="stack">
          {kernels.isPending || kernels.error ? <State loading={kernels.isPending} error={kernels.error} onRetry={() => void kernels.refetch()} /> : (["xray", "sing-box"] as const).map((k) => {
            const cached = (kernels.data[k]?.versions ?? []).filter((v) => v.arches[gate.arch] && v.driver).map((v) => v.version);
            return (
              <div key={k} className="stack rounded-[var(--weir-radius)] border border-[var(--weir-line)] bg-[var(--weir-panel)] p-3">
                <strong>{k} <small className="font-normal text-[var(--weir-ink-3)]">运行中 {gate.kernels_running?.[k] ? <ObjectLink to={{ type: "kernel", key: `${k}@${gate.kernels_running[k]}`, name: gate.kernels_running[k] }} /> : "无"}</small></strong>
                {cached.length === 0 && <small className="text-[var(--weir-ink-3)]">中心还没有适用 {gate.arch} 且有驱动的 {k} 版本，<ObjectLink to={{ type: "kernel", key: k, name: "去内核页下载" }} />。</small>}
                <ProcessUsage host={gate.host} online={gateOnline} names={[k]} />
                <HistoryCharts path={`/admin/gates/${gate.id}/history`} traffic={false} processes={[k]} />
                <Field label={k + " 版本"}>
                  <Select value={pins[k] ?? ""} onValueChange={(v) => setPins({ ...pins, [k]: String(v) })}>
                    <SelectTrigger><SelectValue>{pins[k] || `跟随默认（${kernels.data[k]?.default || "保持当前运行版本"}）`}</SelectValue></SelectTrigger>
                    <SelectContent>
                      <SelectItem value="">跟随默认</SelectItem>
                      {cached.map((v) => <SelectItem key={v} value={v}>{v}</SelectItem>)}
                    </SelectContent>
                  </Select>
                </Field>
                <div className="actions">
                  <Button size="sm" variant="outline" disabled={isBusy() || !gateOnline} busy={isBusy("d" + k)} busyText="正在诊断…" onClick={() => void run("d" + k, async () => setDiag({ kernel: k, result: (await api(`/admin/gates/${gate.id}/kernels/${k}/diagnostics`, "POST", {})).result }), "已读取诊断", { wait: { label: `正在读取 ${gate.name} 上 ${k} 的诊断`, max: 30 } })}>诊断</Button>
                  <Button size="sm" variant="outline" disabled={isBusy() || !gateOnline} onClick={async () => (await confirm({ title: `重启 ${gate.name} 上的 ${k}？`, description: "连接会短暂中断。", confirmText: "重启" })) && run("r" + k, () => api(`/admin/gates/${gate.id}/kernels/${k}/restart`, "POST", {}), "已重启", { wait: { label: `正在重启 ${gate.name} 上的 ${k}`, max: 30 } })} busy={isBusy("r" + k)} busyText="正在重启…">重启</Button>
                  <ActionsWait wait={waitFor("d" + k) || waitFor("r" + k)} />
                </div>
                {diag?.kernel === k && <KernelDiagnostics result={diag.result} />}
              </div>
            );
          })}
          <div className="actions"><Button disabled={isBusy()} busy={isBusy("pins")} busyText="正在保存…" onClick={() => void run("pins", () => api("/admin/gates/" + gate.id, "PATCH", { kernel_pins: Object.fromEntries(Object.entries(pins).filter(([, v]) => v)) }), "版本设置已保存")}>保存版本设置</Button></div>
          {!gateOnline && <Notice tone="warn">VPS 离线：诊断与重启不可用。</Notice>}
            </TabsPanel>}
            {!scout && <TabsPanel value="certs" className="stack">
          <GateCerts gate={gate} />
            </TabsPanel>}
            {!scout && <TabsPanel value="nodes" className="stack">
          <PendingExitStatusLine gateId={gate.id} onNavigate={layout === "sheet" ? close : undefined} />
          <div className="flex flex-wrap justify-end gap-1.5">
            <Button size="sm" variant="outline" onClick={() => navigate(`/proxies?gate=${gate.id}`)}>管理落地代理</Button>
          </div>
          <GateManagement gate={gate} nodes={nodes} compact onOpenNode={onOpenNode} />
          <SectionHeader flush title="链路拓扑" />
          <GateTopology gateId={gate.id} gateName={gate.name} online={gateOnline} state={gate.state} />
            </TabsPanel>}
            {!scout && <TabsPanel value="routes" className="stack">
          <GateServerRoutes gateId={gate.id} />
            </TabsPanel>}
          </Tabs>
        </div>
        {renewOpen && (
          <AssetRenewDialog
            target={{
              kind: "gate",
              id: gate.id,
              name: gate.name,
              expires_at: gate.expires_at,
              expires_date: gate.expires_date,
              expiry_status: gate.expiry_status,
              expiry_days_left: gate.expiry_days_left,
              renewal_cycle: gate.renewal_cycle,
              renewal_amount_minor: gate.renewal_amount_minor,
              renewal_currency: gate.renewal_currency,
              provider_name: gate.provider_name,
              provider_url: gate.provider_url,
            }}
            close={() => setRenewOpen(false)}
          />
        )}
    </>
  );
  const gateHeader = (headerLayout: "page" | "sheet") => (
    <ObjectHeader
      back={
        headerLayout === "page" ? (
          <Link to="/gates">VPS 与节点</Link>
        ) : (
          <Link to="/gates" onClick={close}>VPS 与节点</Link>
        )
      }
      crumb={
        <span className="inline-flex flex-wrap items-center gap-2">
          <span>{gate.name}</span>
          {scout && <Badge variant="soft" tone="info">Scout 探针</Badge>}
        </span>
      }
      actions={
        <ActionGroup wrap>
          {!scout && (
            <Button
              size={headerLayout === "sheet" ? "sm" : "default"}
              variant="outline"
              onClick={() => setTab("nodes")}
            >
              管理节点与 VPS
            </Button>
          )}
          <GateLifecycle
            gate={gate}
            size={headerLayout === "sheet" ? "sm" : "default"}
            onDeleted={headerLayout === "page" ? () => navigate("/gates", { replace: true }) : close}
          />
        </ActionGroup>
      }
      tone={gateConn.lamp}
      status={`${scout ? "Scout 探针 · " : ""}${gateConnLabel} · ${gate.last_seen_at ? relativeTime(gate.last_seen_at) + "心跳" : "心跳未知"}${gateLags(gate) ? "" : ` · Gate ${gate.version || "版本未知"}`}`}
      title={gate.name}
      meta={
        <div className="flex flex-wrap items-center gap-2">
          <span>{[scout ? "Scout 探针" : null, gate.public_host ? formatHost(gate.public_host, masked) : "等待上报地址", gate.arch || "架构未知"].filter(Boolean).join(" · ")}</span>
          {gateLags(gate) && <GateVersion gate={gate} />}
          {isAdmin && <GateRoleBadges asset={advisor.asset} />}
        </div>
      }
      banner={
        gateDraft && (
          <InsightBanner
            title={gateDraft.steps?.[0]?.title || gateDraft.explain || "有待确认的草稿"}
            confidence={confidenceText(gateDraft)}
            progress={`影响这台的 ${mine.length} 个节点 · 草稿已生成`}
            action={<Button size={headerLayout === "sheet" ? "sm" : "default"} onClick={reopenDrafts}>去确认</Button>}
          />
        )
      }
      aside={
        <GlassFolder
          name={
            <span className="text-body font-normal text-[var(--weir-ink-2)]">
              {scout ? "Scout 探针 · 不承载节点" : `${mine.length} 个节点 · ${new Set(mine.map((n) => n.exit_id)).size} 个出口`}
            </span>
          }
          cpu={h.cpu_percent}
          caption={
            typeof h.cpu_percent === "number" && Number.isFinite(h.cpu_percent)
              ? `CPU 负载 · ${Math.round(h.cpu_percent)}%`
              : "CPU 负载 · 未知"
          }
          headEnd={
            minReachMs != null ? (
              <span className="font-[family-name:var(--weir-mono)] text-meta">
                探测 {Math.round(minReachMs)} ms
              </span>
            ) : undefined
          }
          files={
            scout
              ? []
              : mine.slice(0, 3).map((n) => ({
                  id: String(n.id),
                  title: isRelayNode(n) ? "隐藏中转" : (protocolNames[n.protocol] ?? n.name),
                  meta: isRelayNode(n) ? "内部 UoT" : (n.port ? String(n.port) : null),
                }))
          }
          className="weir-folder-compact"
        />
      }
    />
  );
  if (layout === "page") {
    return (
      <div className="stack">
        {gateHeader("page")}
        {body}
      </div>
    );
  }
  return (
    <Dialog open onOpenChange={(o) => !o && close()}>
      <DialogContent size="xl">
        <DialogTitle className="sr-only">{gate.name}</DialogTitle>
        <DialogDescription className="sr-only">
          {maskSensitiveText(gate.object_state?.reason || "当前状态未知", masked)} · {gate.public_host ? formatHost(gate.public_host, masked) : "等待上报地址"} · 最近心跳 {date(gate.last_seen_at)}
        </DialogDescription>
        <DialogPinned className="gap-2 border-b border-[var(--weir-line-soft)] pb-0">
          <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex min-w-0 items-center gap-2 pr-10 sm:flex-1 sm:pr-0">
              <StatusLamp size="sm" tone={gateConn.lamp} label={gateConnLabel} />
              <span className="min-w-0 truncate text-headline font-semibold text-[var(--weir-ink)]" title={gate.name}>{gate.name}</span>
              {scout && <Badge variant="soft" tone="info" className="shrink-0">Scout 探针</Badge>}
              <span className="hidden shrink-0 whitespace-nowrap text-meta text-[var(--weir-ink-3)] sm:inline">
                {gateConnLabel}{gateLags(gate) ? "" : ` · ${gate.version || "版本未知"}`}
              </span>
            </div>
            <ActionGroup wrap={false} className="shrink-0 self-start sm:self-auto">
              {!scout && <Button size="sm" variant="outline" className="whitespace-nowrap" onClick={() => setTab("nodes")}>节点</Button>}
              <GateLifecycle gate={gate} size="sm" onDeleted={close} />
            </ActionGroup>
          </div>
          <Tabs value={tab} onValueChange={v => setTab(String(v))} className="gap-0">
            {tabsList("shadow-none")}
          </Tabs>
        </DialogPinned>
        {body}
      </DialogContent>
    </Dialog>
  );
}

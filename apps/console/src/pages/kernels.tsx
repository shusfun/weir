// 版本档案与中心二进制缓存分开显示，VPS 优先按固定档案直接下载。
// 分区记在地址栏 ?tab=（versions 版本缓存 / drivers 驱动）。
import { useEffect, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { liveRefetch, useLiveRefetch, useQuery } from "../lib/query";
import { Link, useSearchParams } from "react-router-dom";
import { ActionGroup, Badge, Button, Card, CheckboxField, CodeBlock, Collapsible, DotMatrix, Field, FormGrid, Input, InsightBanner, Dialog, DialogContent, DialogDescription, DialogTitle, InsetGroup, InsetRow, InsetRows, Notice, PageHeader, PageState, Progress, SectionHeader, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SkeletonCards, SkeletonList, StatusLamp, Table, VersionCell, TableBody, TableCell, TableHead, TableHeader, TableRow, Tabs, TabsList, TabsPanel, TabsTab, useConfirm } from "@weir/ui";
import { Download, Pause, Play, Square, Star, Trash2 } from "lucide-react";
import { api, isConflict } from "../api";
import { useRowAction } from "../lib/action";
import { ConflictNotice, State } from "../components/feedback";
import type { Gate, RolloutKernelView, RolloutState } from "../lib/core";
import { JobLine, latestJob, useJobs, useStartedJob, type Job } from "../components/job";
import { DriversPanel } from "../components/drivers";
import { date } from "../lib/models";
import { ObjectLink, dataObject } from "../components/object-link";
import { useConsoleContext } from "../lib/console-context";
import { formatHost, usePrivacy } from "../lib/privacy";
import { gateConnectionBadgeMeta, isGateOnline, kernelDownloadProgress, kernelUpgradeImpact } from "../lib/lines-view";

interface KernelVersion {
  version: string;
  arches: Record<string, boolean>;
  center_binaries?: Record<string, boolean>;
  default: boolean;
  pinned_by: string[] | null;
  running_on: string[] | null;
  pinned_refs?: { id: number; name: string }[];
  running_refs?: { id: number; name: string }[];
  driver?: string;
  driver_error?: string;
}
export interface KernelInfo {
  default: string;
  arches: string[];
  versions: KernelVersion[];
  center_running?: string | null;
}
interface Recommended {
  recommended: { version: string; reason: string; latest: string };
  current: string;
  cached: boolean;
  update: boolean;
}
interface Release {
  version: string;
  published_at: string;
  downloads?: Record<string, number>;
  recommended: boolean;
  young: boolean;
  driver?: string;
  incompatible?: string;
}
interface ReleasesResponse {
  releases?: Release[] | null;
  arches?: string[] | null;
  recommended?: { version?: string; reason?: string } | null;
}
export type ReleaseLoadState =
  | { kind: "loading" }
  | { kind: "error"; title: string; detail: string; canRetry: true }
  | { kind: "empty"; title: string; detail: string }
  | { kind: "ready"; releases: Release[]; arches: string[]; recommended: { version: string; reason: string } | null };

export function describeReleaseLoadState(input: {
  isPending?: boolean;
  error?: unknown;
  data?: ReleasesResponse | null;
}): ReleaseLoadState {
  if (input.isPending) return { kind: "loading" };
  if (input.error) {
    const raw = input.error instanceof Error ? input.error.message : String(input.error);
    const reason = raw.trim() || "上游暂不可达";
    return {
      kind: "error",
      title: "暂时无法获取发布版本",
      detail: `暂时无法获取发布版本（${reason}），不影响已安装内核运行。`,
      canRetry: true,
    };
  }
  const releases = Array.isArray(input.data?.releases) ? input.data.releases : [];
  if (releases.length === 0) {
    return {
      kind: "empty",
      title: "暂无可用发布版本",
      detail: "当前未获取到可下载的上游发布记录，不影响已安装内核运行。",
    };
  }
  const arches = Array.isArray(input.data?.arches) ? input.data.arches : [];
  const rec = input.data?.recommended;
  const recommended = rec && (rec.version || rec.reason)
    ? { version: rec.version ?? "", reason: rec.reason ?? "" }
    : null;
  return { kind: "ready", releases, arches, recommended };
}

export const kernelNames: Record<string, string> = { xray: "Xray", "sing-box": "sing-box", mihomo: "mihomo" };
const kernelUses: Record<string, string> = { xray: "运行 VLESS 类节点", "sing-box": "运行 SS2022、Hysteria2、TUIC 与 ShadowTLS 节点", mihomo: "中心订阅语法校验与连接实测" };
const order = ["xray", "sing-box", "mihomo"];
const tabs = [
  { key: "versions", label: "版本缓存" },
  { key: "drivers", label: "驱动" },
] as const;

export function KernelsPage() {
  const [params, setParams] = useSearchParams();
  const rawTab = params.get("tab");
  const tab = tabs.some((t) => t.key === rawTab) ? rawTab! : "versions";
  useConsoleContext({ page: "内核与驱动", tab: tabs.find((t) => t.key === tab)?.label });
  return (
    <div className="stack">
      <KernelHeader />
      <Tabs value={tab} onValueChange={(v) => setParams({ tab: String(v) }, { replace: true })}>
        <TabsList aria-label="内核分区">
          {tabs.map((t) => <TabsTab key={t.key} value={t.key}>{t.label}</TabsTab>)}
        </TabsList>
        <TabsPanel value="versions" className="stack">
          <KernelUpgrade />
          <Versions />
          <KernelMatrix />
          <KernelRolloutSection />
        </TabsPanel>
        <TabsPanel value="drivers" className="stack">
          <DriversPanel />
        </TabsPanel>
      </Tabs>
    </div>
  );
}

// 页头摘要：几台 VPS；可升级的内核由下方横幅说一次，不在页头重复
function KernelHeader() {
  const gates = useQuery({ queryKey: ["gates"], queryFn: async () => (await api("/admin/gates")).items as { id: number }[] });
  return (
    <PageHeader
      size="data"
      title="内核与驱动"
      description={<span className="weir-sum"><span><b className="tabular-nums">{gates.data?.length ?? "未知"}</b> 台 VPS</span><span>升级内核不需要更新 Weir</span></span>}
    />
  );
}

function useQueries(names: readonly string[]) {
  return names.map((kernel) =>
    // eslint-disable-next-line react-hooks/rules-of-hooks -- 内核名单是固定常量，调用顺序不变
    useQuery({ queryKey: ["kernel-recommended", kernel], queryFn: () => api(`/admin/kernels/${kernel}/recommended`) as Promise<Recommended>, retry: false, staleTime: 5 * 60_000 }),
  );
}

// 可升级横幅：只取第一个有推荐更新的内核；升级要确认，点了跳到下面对应的「下载并设为默认」
function KernelUpgrade() {
  const recs = useQueries(order);
  const i = recs.findIndex((r) => r.data?.update && r.data.recommended?.version);
  if (i < 0) return null;
  const r = recs[i].data!;
  return (
    <InsightBanner
      icon="↑"
      laya={false}
      title={`${kernelNames[order[i]] ?? order[i]} ${r.recommended?.version} 可用`}
      confidence={null}
      progress={r.recommended?.reason || "升级会让用到它的节点重启一次"}
      className="max-w-none"
      action={<Button onClick={() => document.querySelector(`[data-object="kernel:${order[i]}"]`)?.scrollIntoView({ behavior: "smooth", block: "center" })}>去升级</Button>}
    />
  );
}

// 每台 VPS 与中心各一行：无 VPS 时仍展示「中心 · mihomo」行；运行版本与默认版本不同才给升级入口。
function KernelMatrix() {
  const { masked } = usePrivacy();
  const gates = useQuery({ queryKey: ["gates"], queryFn: async () => (await api("/admin/gates")).items as Gate[] });
  const kernels = useQuery({ queryKey: ["kernels"], queryFn: async () => (await api("/admin/kernels")).kernels as Record<string, KernelInfo> });
  if (gates.isPending) return <State loading />;
  if (gates.error) return <State error={gates.error} onRetry={() => void gates.refetch()} />;
  const def = (k: string) => kernels.data?.[k]?.default;
  const upgrade = (k: string, running?: string | null) => (running && def(k) && def(k) !== running ? def(k) : null);
  const mihomoRunning = kernels.data?.mihomo?.center_running ?? null;
  const mihomoUpgrade = upgrade("mihomo", mihomoRunning);
  return (
    <div className="stack">
      <SectionHeader flush title="运行版本" description="对比各 VPS 与中心运行版本及当前默认版本；升级 VPS 内核会在对应详情确认重启，中心 mihomo 更新不影响节点。" />
      <Card className="overflow-hidden p-0">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-[251px]">VPS</TableHead>
              <TableHead>Xray</TableHead>
              <TableHead>sing-box</TableHead>
              <TableHead>mihomo（中心）</TableHead>
              <TableHead className="text-right">升级影响</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {gates.data.map((g) => {
              const run = g.kernels_running;
              const ups = (["xray", "sing-box"] as const).filter((k) => upgrade(k, run?.[k]));
              const impact = kernelUpgradeImpact(run, ups, kernelNames);
              const conn = gateConnectionBadgeMeta(g);
              const online = isGateOnline(g);
              return (
                <TableRow key={g.id} {...dataObject({ type: "gate", id: g.id })}>
                  <TableCell>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <ObjectLink className="font-bold" to={{ type: "gate", id: g.id, name: g.name }} />
                      {!online && (
                        <Badge variant="soft" tone={conn.tone}>
                          {conn.label}
                        </Badge>
                      )}
                    </div>
                    <div
                      className="truncate font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]"
                      title={g.public_host ? formatHost(g.public_host, masked) : undefined}
                    >
                      {g.public_host ? formatHost(g.public_host, masked) : "地址未知"}
                    </div>
                  </TableCell>
                  {(["xray", "sing-box"] as const).map((k) => (
                    <TableCell key={k}>
                      <VersionCell version={run ? (run[k] ?? "") : null} upgrade={upgrade(k, run?.[k])} />
                    </TableCell>
                  ))}
                  <TableCell className="text-meta text-[var(--weir-ink-3)]">—</TableCell>
                  <TableCell className="text-right">
                    <div className="inline-flex flex-wrap items-center justify-end gap-2">
                      {impact.tone === "unknown" ? (
                        <Badge variant="soft" tone="neutral" className="border-dashed bg-transparent">
                          {impact.text}
                        </Badge>
                      ) : (
                        <span className={impact.tone === "warn" ? "text-meta text-[var(--weir-warn-ink)]" : "text-meta text-[var(--weir-ink-3)]"}>
                          {impact.text}
                        </span>
                      )}
                      {ups.length > 0 && (
                        <Button
                          size="sm"
                          variant="outline"
                          title={`${ups.map((k) => kernelNames[k]).join("、")} 会重启一次`}
                          render={<Link to={`/gates?gate=${g.id}&detail_tab=kernels`} />}
                        >
                          升级
                        </Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              );
            })}
            <TableRow {...dataObject({ type: "center", key: "mihomo" })}>
              <TableCell>
                <strong>中心</strong>
                <div className="text-fine text-[var(--weir-ink-3)]">节点实测与订阅检查</div>
              </TableCell>
              <TableCell className="text-meta text-[var(--weir-ink-3)]">—</TableCell>
              <TableCell className="text-meta text-[var(--weir-ink-3)]">—</TableCell>
              <TableCell>
                {kernels.isPending ? (
                  <span className="text-meta text-[var(--weir-ink-3)]">读取中…</span>
                ) : (
                  <VersionCell version={mihomoRunning} upgrade={mihomoUpgrade} />
                )}
              </TableCell>
              <TableCell className="text-right text-meta text-[var(--weir-ink-3)]">不影响节点</TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </Card>
    </div>
  );
}

const kernelRolloutStateLabel: Record<RolloutState, { text: string; tone: "neutral" | "info" | "warn" | "bad" | "ok"; lamp: "off" | "info" | "warn" | "bad" | "ok" }> = {
  idle: { text: "空闲", tone: "neutral", lamp: "off" },
  running: { text: "进行中", tone: "info", lamp: "info" },
  paused: { text: "已暂停", tone: "warn", lamp: "warn" },
  paused_on_failure: { text: "失败暂停", tone: "bad", lamp: "bad" },
  completed: { text: "已完成", tone: "ok", lamp: "ok" },
  superseded: { text: "目标已失效", tone: "warn", lamp: "warn" },
};

function buildKernelCanaryBatches(selectedIds: number[], canaryId: number, batchSize: number): number[][] {
  if (selectedIds.length === 0) return [];
  const first = selectedIds.includes(canaryId) ? canaryId : selectedIds[0];
  const rest = selectedIds.filter((id) => id !== first);
  const size = Math.max(1, batchSize);
  const batches: number[][] = [[first]];
  for (let i = 0; i < rest.length; i += size) {
    batches.push(rest.slice(i, i + size));
  }
  return batches;
}

function KernelRolloutSection() {
  const confirm = useConfirm();
  const rolloutQuery = useQuery({
    queryKey: ["rollout-kernel"],
    queryFn: () => api("/admin/rollout/kernel") as Promise<RolloutKernelView>,
    refetchInterval: (query) => liveRefetch(query.state.data?.state === "running" ? 3000 : 15_000, 60_000),
  });
  const gatesInterval = useLiveRefetch(rolloutQuery.data?.state === "running" ? 5000 : false, rolloutQuery.data?.state === "running" ? 60_000 : false);
  const gatesQuery = useQuery({
    queryKey: ["gates"],
    queryFn: async () => (await api("/admin/gates")).items as Gate[],
    refetchInterval: gatesInterval,
  });
  const kernelsQuery = useQuery({
    queryKey: ["kernels"],
    queryFn: async () => (await api("/admin/kernels")).kernels as Record<string, KernelInfo>,
  });
  const { run, isBusy } = useRowAction<string>({
    refetch: () => Promise.all([rolloutQuery.refetch(), gatesQuery.refetch(), kernelsQuery.refetch()]),
  });

  const [kernel, setKernel] = useState<"xray" | "sing-box">("xray");
  const [targetVersion, setTargetVersion] = useState("");
  const [selectedIds, setSelectedIds] = useState<number[]>([]);
  const [initPlanKey, setInitPlanKey] = useState("");
  const [canaryId, setCanaryId] = useState<number>(0);
  const [batchSize, setBatchSize] = useState("2");
  const [timeoutSec, setTimeoutSec] = useState("300");
  const [conflictError, setConflictError] = useState<unknown>(null);
  const [open, setOpen] = useState(false);
  const [autoOpened, setAutoOpened] = useState(false);

  const r = rolloutQuery.data;
  const gates = gatesQuery.data ?? [];
  const activeGates = useMemo(() => gates.filter((g) => g.status === "active"), [gates]);
  const gateMap = useMemo(() => new Map(gates.map((g) => [g.id, g])), [gates]);
  const kernelInfo = kernelsQuery.data?.[kernel];
  const hasAnyCachedVersion = useMemo(
    () => (["xray", "sing-box"] as const).some((k) => (kernelsQuery.data?.[k]?.versions ?? []).some((v) => !!v.driver)),
    [kernelsQuery.data],
  );
  const versionChoices = useMemo(
    () => (kernelInfo?.versions ?? []).filter((v) => !!v.driver),
    [kernelInfo],
  );
  const trimmedTarget = targetVersion.trim();
  const outdatedGates = useMemo(
    () => (trimmedTarget ? activeGates.filter((g) => g.kernels_running?.[kernel] !== trimmedTarget) : []),
    [activeGates, kernel, trimmedTarget],
  );
  const onlineOutdatedIds = useMemo(
    () => outdatedGates.filter((g) => isGateOnline(g)).map((g) => g.id),
    [outdatedGates],
  );

  useEffect(() => {
    if (!kernelInfo) return;
    if (!targetVersion || !versionChoices.some((v) => v.version === targetVersion)) {
      const def = kernelInfo.default && versionChoices.some((v) => v.version === kernelInfo.default)
        ? kernelInfo.default
        : (versionChoices[0]?.version ?? kernelInfo.default ?? "");
      setTargetVersion(def);
    }
  }, [kernel, kernelInfo, versionChoices, targetVersion]);

  const planKey =
    r && (r.state === "idle" || r.state === "completed") && trimmedTarget
      ? `${kernel}:${trimmedTarget}:${r.state}:${r.revision}`
      : "";

  useEffect(() => {
    if (!planKey || !gatesQuery.data || initPlanKey === planKey) return;
    setSelectedIds(onlineOutdatedIds);
    setCanaryId(onlineOutdatedIds[0] ?? 0);
    setInitPlanKey(planKey);
  }, [planKey, gatesQuery.data, initPlanKey, onlineOutdatedIds]);

  const activeSelected = useMemo(() => {
    const valid = new Set(outdatedGates.map((g) => g.id));
    return selectedIds.filter((id) => valid.has(id));
  }, [outdatedGates, selectedIds]);

  const effectiveCanary = activeSelected.includes(canaryId) ? canaryId : (activeSelected[0] ?? 0);
  const plannedBatches = useMemo(
    () => buildKernelCanaryBatches(activeSelected, effectiveCanary, Number(batchSize) || 2),
    [activeSelected, effectiveCanary, batchSize],
  );

  const mutateRollout = async (key: string, path: string, body: unknown, okText: string) => {
    setConflictError(null);
    await run(
      key,
      async () => {
        try {
          return await api(path, "POST", body);
        } catch (err) {
          if (isConflict(err)) setConflictError(err);
          throw err;
        }
      },
      okText,
    );
  };

  const gateName = (id: number) => gateMap.get(id)?.name ?? `VPS #${id}`;
  const inProgress = r ? r.state === "running" || r.state === "paused" || r.state === "paused_on_failure" : false;
  const canPlan = r ? r.state === "idle" || r.state === "completed" : false;
  const totalPlanned = r ? r.batches.reduce((sum, b) => sum + b.length, 0) : 0;
  const failedEntries = r ? Object.entries(r.failed_gates ?? {}) : [];
  const hasActiveGates = activeGates.length > 0;
  const canStartRollout = hasActiveGates && versionChoices.length > 0;
  const timeoutNum = Number(timeoutSec);
  const timeoutErr = timeoutSec !== "" && (!Number.isInteger(timeoutNum) || timeoutNum < 30 || timeoutNum > 3600)
    ? "超时须在 30–3600 秒之间"
    : "";

  useEffect(() => {
    if (inProgress && !autoOpened) {
      setOpen(true);
      setAutoOpened(true);
    }
  }, [inProgress, autoOpened]);

  const summaryText = rolloutQuery.isPending
    ? "读取中…"
    : !r
      ? "未知"
      : inProgress
        ? `${r.completed_gates.length}/${totalPlanned} 台`
        : !gatesQuery.isPending && !hasActiveGates
          ? "需先添加 VPS"
          : !kernelsQuery.isPending && !hasAnyCachedVersion
            ? "需先缓存版本"
            : "";

  return (
    <Collapsible
      variant="card"
      open={open}
      onOpenChange={setOpen}
      title={
        <span className="inline-flex flex-wrap items-center gap-2">
          <span className="font-semibold">内核灰度滚动升级</span>
          {r && (
            <Badge variant="status" tone={kernelRolloutStateLabel[r.state].tone}>
              <StatusLamp size="sm" tone={kernelRolloutStateLabel[r.state].lamp} />
              {kernelRolloutStateLabel[r.state].text}
            </Badge>
          )}
          {summaryText && <small className="font-normal text-[var(--weir-ink-3)]">{summaryText}</small>}
        </span>
      }
      className="bg-[var(--weir-panel)]"
    >
      <div className="stack pt-2">
        <small className="text-meta text-[var(--weir-ink-3)]">
          按金丝雀首台 + 分批滚动切换选中 VPS 的内核版本，状态持久化在中心；刷新或离开页面后仍继续推进。
        </small>
      {rolloutQuery.isPending || (!r && rolloutQuery.error) || !r ? (
        <State loading={rolloutQuery.isPending} error={rolloutQuery.error} onRetry={() => void rolloutQuery.refetch()} />
      ) : (
        <div className="stack">
          <ConflictNotice error={conflictError} onReload={() => { setConflictError(null); void rolloutQuery.refetch(); }} />

          <InsetRows>
            <InsetRow className="stack gap-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-body font-medium">当前滚动任务</span>
                  <Badge variant="status" tone={kernelRolloutStateLabel[r.state].tone}>
                    <StatusLamp size="sm" tone={kernelRolloutStateLabel[r.state].lamp} />
                    {kernelRolloutStateLabel[r.state].text}
                  </Badge>
                  {r.kernel && <Badge variant="soft" tone="info">{kernelNames[r.kernel] ?? r.kernel}</Badge>}
                  {r.target_version && <code className="text-meta">{r.target_version}</code>}
                  <span className="font-mono text-fine text-[var(--weir-ink-3)]">rev {r.revision}</span>
                </div>
                {r.updated_at && !r.updated_at.startsWith("0001") && (
                  <small className="text-fine text-[var(--weir-ink-3)]">更新于 {date(r.updated_at)}</small>
                )}
              </div>

              {r.pause_reason && (
                <Notice tone={r.state === "paused_on_failure" ? "bad" : "warn"}>{r.pause_reason}</Notice>
              )}

              {r.batches.length > 0 && (
                <div className="stack gap-2">
                  <div className="flex flex-wrap items-center justify-between gap-2 text-meta">
                    <span>
                      批次进度：第 {Math.min(r.cursor + 1, r.batches.length)} / {r.batches.length} 批 · 已完成 {r.completed_gates.length} / {totalPlanned} 台
                    </span>
                    <span className="tabular-nums text-[var(--weir-ink-3)]">单批超时 {r.timeout_sec} 秒</span>
                  </div>
                  <Progress
                    value={totalPlanned > 0 ? Math.round((r.completed_gates.length / totalPlanned) * 100) : 0}
                    tone={r.state === "paused_on_failure" ? "bad" : undefined}
                  />
                  <div className="grid gap-2">
                    {r.batches.map((batch, idx) => (
                      <div
                        key={idx}
                        className="flex flex-wrap items-center gap-2 rounded-[var(--weir-radius-9)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2"
                      >
                        <span className="text-fine font-medium text-[var(--weir-ink-2)]">
                          批次 {idx + 1}{idx === 0 ? "（金丝雀）" : ""}
                        </span>
                        {idx === r.cursor && inProgress && <Badge variant="soft" tone="info">当前批次</Badge>}
                        <div className="flex flex-wrap items-center gap-1.5">
                          {batch.map((gid) => {
                            const done = r.completed_gates.includes(gid);
                            const failReason = r.failed_gates?.[String(gid)];
                            const dispatched = Boolean(r.dispatched_at?.[String(gid)]);
                            const lampTone = failReason ? "bad" : done ? "ok" : dispatched ? "info" : "unknown";
                            const stateText = failReason ? "失败" : done ? "已完成" : dispatched ? "切换中" : "等待";
                            return (
                              <span
                                key={gid}
                                className="inline-flex items-center gap-1.5 rounded-[var(--weir-radius-7)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] px-2 py-1 text-fine"
                                title={failReason || undefined}
                              >
                                <StatusLamp tone={lampTone} />
                                <ObjectLink to={{ type: "gate", id: gid, name: gateName(gid) }} />
                                <span className="text-[var(--weir-ink-3)]">{stateText}</span>
                              </span>
                            );
                          })}
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {failedEntries.length > 0 && (
                <Notice tone="bad">
                  <div className="stack gap-1">
                    <strong>失败节点详情：</strong>
                    {failedEntries.map(([gidStr, reason]) => {
                      const gid = Number(gidStr);
                      return (
                        <div key={gidStr} className="text-meta">
                          <ObjectLink to={{ type: "gate", id: gid, name: gateName(gid) }} />：{reason}
                        </div>
                      );
                    })}
                  </div>
                </Notice>
              )}

              {inProgress && (
                <div className="actions">
                  {r.state === "running" && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={isBusy()}
                      busy={isBusy("pause")}
                      busyText="正在暂停…"
                      onClick={() => void mutateRollout("pause", "/admin/rollout/kernel/pause", { expected_revision: r.revision }, "已暂停内核滚动升级")}
                    >
                      <Pause />暂停
                    </Button>
                  )}
                  {(r.state === "paused" || r.state === "paused_on_failure") && (
                    <Button
                      size="sm"
                      disabled={isBusy()}
                      busy={isBusy("resume")}
                      busyText="正在继续…"
                      onClick={() => void mutateRollout("resume", "/admin/rollout/kernel/resume", { expected_revision: r.revision }, "已继续当前批次")}
                    >
                      <Play />继续升级
                    </Button>
                  )}
                  <Button
                    size="sm"
                    variant="destructive"
                    disabled={isBusy()}
                    busy={isBusy("abort")}
                    busyText="正在中止…"
                    onClick={async () => {
                      if (await confirm({ title: "中止内核滚动升级？", description: "已完成批次的 VPS 保留新内核版本，未下发批次不再推进。", confirmText: "确认中止", tone: "danger" })) {
                        await mutateRollout("abort", "/admin/rollout/kernel/abort", { expected_revision: r.revision }, "已中止内核滚动升级");
                      }
                    }}
                  >
                    <Square />中止
                  </Button>
                </div>
              )}
            </InsetRow>

            {canPlan && (
              <InsetRow className="stack gap-3">
                {!gatesQuery.isPending && !kernelsQuery.isPending && (!hasActiveGates || !hasAnyCachedVersion) && (
                  <Notice tone="info">
                    {!hasActiveGates && !hasAnyCachedVersion
                      ? <>发起灰度滚动升级前，请先在上方「版本缓存」拉取带驱动的版本，并在 <Link to="/gates">VPS 与节点</Link> 添加可用设备。</>
                      : !hasActiveGates
                        ? <>还没有可用的 VPS，请先在 <Link to="/gates">VPS 与节点</Link> 添加设备后再发起灰度升级。</>
                        : "本地还没有带驱动的 Xray / sing-box 已缓存版本，请先在上方「版本缓存」拉取后再发起灰度升级。"}
                  </Notice>
                )}
                <FormGrid>
                  <Field label="目标内核">
                    <Segmented
                      aria-label="选择滚动升级内核"
                      size="sm"
                      value={kernel}
                      onValueChange={(v) => {
                        const nextK = v as "xray" | "sing-box";
                        setKernel(nextK);
                        setTargetVersion("");
                        setInitPlanKey("");
                      }}
                      options={[["xray", "Xray"], ["sing-box", "sing-box"]] as const}
                    />
                  </Field>
                  <Field label="目标版本" hint={versionChoices.length === 0 ? "当前内核暂无带驱动的已缓存版本，请先在上方「版本缓存」拉取。" : undefined}>
                    <Select value={targetVersion} disabled={versionChoices.length === 0} onValueChange={(v) => setTargetVersion(String(v))}>
                      <SelectTrigger><SelectValue>{versionChoices.length > 0 ? (targetVersion || "选择版本") : "暂无可用版本"}</SelectValue></SelectTrigger>
                      <SelectContent>
                        {versionChoices.map((v) => (
                          <SelectItem key={v.version} value={v.version}>
                            {v.version}{v.default ? "（当前默认）" : ""}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </Field>
                </FormGrid>

                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <strong className="text-body">选择目标 VPS（首台为金丝雀）</strong>
                    <small className="block text-meta text-[var(--weir-ink-3)]">
                      切换内核版本会让用到该内核的节点重启一次。
                    </small>
                  </div>
                  {outdatedGates.length > 0 && (
                    <div className="flex flex-wrap gap-1.5">
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        onClick={() => setSelectedIds(onlineOutdatedIds)}
                      >
                        选在线未同步
                      </Button>
                      <Button type="button" size="xs" variant="outline" onClick={() => setSelectedIds(outdatedGates.map((g) => g.id))}>
                        全选未同步
                      </Button>
                      <Button type="button" size="xs" variant="ghost" onClick={() => setSelectedIds([])}>
                        清空
                      </Button>
                    </div>
                  )}
                </div>

                {gatesQuery.isPending ? (
                  <State loading />
                ) : gatesQuery.error ? (
                  <State error={gatesQuery.error} onRetry={() => void gatesQuery.refetch()} />
                ) : activeGates.length === 0 ? (
                  <small className="text-meta text-[var(--weir-ink-3)]">还没有可用的 VPS。</small>
                ) : (
                  <div className="stack gap-2">
                    {trimmedTarget && outdatedGates.length === 0 && (
                      <Notice tone="ok">全部可用 VPS 的 {kernelNames[kernel] ?? kernel} 已运行 {trimmedTarget}，暂无需要灰度升级的设备。</Notice>
                    )}
                    <div className="grid gap-1.5 sm:grid-cols-2">
                      {activeGates.map((g) => {
                        const runningVer = g.kernels_running?.[kernel];
                        const upToDate = !!trimmedTarget && runningVer === trimmedTarget;
                        const disabled = !trimmedTarget || upToDate;
                        const checked = !disabled && activeSelected.includes(g.id);
                        const online = isGateOnline(g);
                        const conn = gateConnectionBadgeMeta(g);
                        return (
                          <CheckboxField
                            key={g.id}
                            checked={checked}
                            disabled={disabled}
                            onCheckedChange={(on) => {
                              if (disabled) return;
                              setSelectedIds((prev) => (on ? (prev.includes(g.id) ? prev : [...prev, g.id]) : prev.filter((id) => id !== g.id)));
                            }}
                            label={
                              <span className="inline-flex flex-wrap items-center gap-1.5">
                                <StatusLamp tone={online ? "ok" : "warn"} />
                                <span className="font-medium">{g.name}</span>
                                <code className="text-fine text-[var(--weir-ink-3)]">{runningVer || "未知"}</code>
                                {upToDate ? (
                                  <Badge variant="soft" tone="ok">已同步</Badge>
                                ) : trimmedTarget && online ? (
                                  <Badge variant="soft" tone="warn">待升级</Badge>
                                ) : !online ? (
                                  <Badge variant="soft" tone={conn.tone}>{conn.label}</Badge>
                                ) : null}
                              </span>
                            }
                          />
                        );
                      })}
                    </div>
                  </div>
                )}

                {activeSelected.length > 0 && (
                  <FormGrid>
                    <Field label="金丝雀首台（第 1 批）">
                      <Select value={String(effectiveCanary)} onValueChange={(v) => setCanaryId(Number(v))}>
                        <SelectTrigger><SelectValue>{gateName(effectiveCanary)}</SelectValue></SelectTrigger>
                        <SelectContent>
                          {activeSelected.map((id) => (
                            <SelectItem key={id} value={String(id)}>{gateName(id)}</SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </Field>
                    <Field label="后续每批数量">
                      <Segmented
                        aria-label="后续每批 VPS 数量"
                        size="sm"
                        value={batchSize}
                        onValueChange={setBatchSize}
                        options={[["1", "1 台"], ["2", "2 台"], ["3", "3 台"], ["5", "5 台"]] as const}
                      />
                    </Field>
                    <Field label="单批超时（秒）" customError={timeoutErr} hint="超时未上报目标内核版本将自动暂停。">
                      <Input
                        inputMode="numeric"
                        value={timeoutSec}
                        onChange={(e) => setTimeoutSec(e.target.value.replace(/\D/g, ""))}
                      />
                    </Field>
                  </FormGrid>
                )}

                {plannedBatches.length > 0 && targetVersion.trim() && (
                  <div className="rounded-[var(--weir-radius-9)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta">
                    <span className="font-medium text-[var(--weir-ink-2)]">
                      分批预览（{kernelNames[kernel] ?? kernel} {targetVersion.trim()}）：
                    </span>
                    {plannedBatches.map((b, idx) => (
                      <span key={idx} className="mr-3 inline-block text-[var(--weir-ink-3)]">
                        第 {idx + 1} 批{idx === 0 ? " [金丝雀]" : ""}：{b.map(gateName).join("、")}
                      </span>
                    ))}
                  </div>
                )}

                <div className="actions">
                  <Button
                    disabled={!canStartRollout || isBusy() || !targetVersion.trim() || plannedBatches.length === 0 || !!timeoutErr}
                    busy={isBusy("start")}
                    busyText="正在启动…"
                    onClick={() =>
                      void mutateRollout(
                        "start",
                        "/admin/rollout/kernel/start",
                        {
                          kernel,
                          target_version: targetVersion.trim(),
                          batches: plannedBatches,
                          timeout_sec: Number(timeoutSec) || 300,
                          expected_revision: r.revision,
                        },
                        `已发起 ${kernelNames[kernel] ?? kernel} ${targetVersion.trim()} 灰度升级`,
                      )
                    }
                  >
                    发起内核灰度升级（{activeSelected.length} 台）
                  </Button>
                </div>
              </InsetRow>
            )}
          </InsetRows>
        </div>
      )}
      </div>
    </Collapsible>
  );
}

function Versions() {
  const q = useQuery({ queryKey: ["kernels"], queryFn: async () => (await api("/admin/kernels")).kernels as Record<string, KernelInfo> });
  const jobs = useJobs("kernel");
  const started = useStartedJob();
  const [releases, setReleases] = useState<string | null>(null);
  const { run, isBusy } = useRowAction<string>({ refetch: q.refetch });
  const confirm = useConfirm();
  const setDefault = (kernel: string, version: string) =>
    run("default:" + kernel + version, () => api("/admin/kernels/defaults", "PUT", { [kernel]: version }), `${kernelNames[kernel]} 默认版本：${version}`, {
      detail: () => "未锁定版本的 VPS 会在数秒内切换。",
      fail: "设置失败",
    });
  const remove = async (kernel: string, version: string) =>
    (await confirm({ title: `删除 ${kernelNames[kernel]} ${version}？`, description: "删除中心的发行档案与二进制缓存；以后需要时可以重新准备。", confirmText: "删除", tone: "danger" })) &&
    run("del:" + kernel + version, () => api(`/admin/kernels/${kernel}/versions/${encodeURIComponent(version)}`, "DELETE"), "已删除");
  if (q.isPending || q.error) return <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} skeleton={<SkeletonCards count={3} lines={3} />} />;
  const sortedKernels = Object.entries(q.data).sort(([a], [b]) => order.indexOf(a) - order.indexOf(b));
  const allEmpty = sortedKernels.every(([, info]) => info.versions.length === 0);
  const primaryKernel = sortedKernels.find(([name]) => name === "xray")?.[0] ?? sortedKernels[0]?.[0] ?? "xray";
  return (
    <div className="stack">
      {allEmpty && (
        <InsetGroup>
          <PageState
            kind="empty"
            size="sm"
            title="本地还没有缓存内核版本"
            detail="先拉取推荐版本（Xray / sing-box / mihomo），完成后再为 VPS 设置默认版本或发起灰度滚动升级。"
            action={
              <Button onClick={() => setReleases(primaryKernel)}>
                <Download />拉取推荐版本
              </Button>
            }
          />
        </InsetGroup>
      )}
      <div className="grid gap-[var(--weir-space-4)] md:grid-cols-2 xl:grid-cols-3">
        {sortedKernels.map(([kernel, k]) => {
          const job = latestJob(jobs.data, `kernel:${kernel}:`);
          return (
            <InsetGroup
              key={kernel}
              className="flex h-full flex-col"
              contentClassName="flex-1"
              {...dataObject({ type: "kernel", key: kernel })}
              title={kernelNames[kernel] ?? kernel}
              description={
                <span className="block min-h-[calc(var(--weir-leading-meta)*2)]">
                  {kernelUses[kernel] ?? ""}{k.default ? ` · 默认 ${k.default}` : ""}
                </span>
              }
              actions={<Button size="sm" variant="outline" onClick={() => setReleases(kernel)}><Download />拉取版本</Button>}
            >
                {job && (
                  <div className="flex flex-wrap items-center gap-[var(--weir-space-3)]">
                    <div className="min-w-0 flex-1">
                      <JobLine job={job} idle="" onFinish={() => void q.refetch()} />
                    </div>
                    {job.status === "running" && (() => {
                      const dl = kernelDownloadProgress(job.progress);
                      return (
                        <DotMatrix
                          label={`${kernelNames[kernel] ?? kernel} 下载`}
                          value={dl.value}
                          max={dl.max}
                          valueText={dl.valueText}
                          columns={13}
                          rows={1}
                          tone="accent"
                          className="w-[141px] shrink-0"
                        />
                      );
                    })()}
                  </div>
                )}
                <UpdateAdvice kernel={kernel} onSetDefault={setDefault} busy={isBusy} />
                {k.versions.length === 0 ? <small className="text-[var(--weir-ink-3)]">{allEmpty ? "暂无缓存版本" : "尚未缓存版本，可点击「拉取版本」或在创建对应协议节点时自动准备。"}</small> : (
                <InsetRows as="ul">
                  {k.versions.map((v) => {
                    const users = [...(v.pinned_refs ?? []).map((g) => ({ ...g, how: "锁定" })), ...(v.running_refs ?? []).map((g) => ({ ...g, how: "运行中" }))];
                    const missing = k.arches.filter((a) => !v.arches[a]);
                    const cachedArches = v.center_binaries ? Object.entries(v.center_binaries).filter(([, cached]) => cached).map(([arch]) => arch) : [];
                    return (
                      <InsetRow as="li" key={v.version} {...dataObject({ type: "kernel", key: `${kernel}@${v.version}` })} className="flex flex-wrap items-center justify-between gap-2">
                        <div className="min-w-0 space-y-0.5">
                          <div className="flex flex-wrap items-center gap-2">
                            <code className="font-mono text-body font-semibold">{v.version}</code>
                            {v.default && (
                              <Badge variant="status" tone="ok">
                                <StatusLamp size="sm" tone="ok" />
                                当前默认
                              </Badge>
                            )}
                            {missing.length > 0 && <Badge variant="soft" tone="warn">部分 VPS 架构缺安装包</Badge>}
                            {kernel !== "mihomo" && !v.driver && <Badge variant="soft" tone="bad">暂不能用于节点</Badge>}
                          </div>
                          {users.length > 0 && <small className="block text-fine text-[var(--weir-ink-3)]">{users.map((g, i) => <span key={g.how + g.id}>{i > 0 && "、"}<ObjectLink to={{ type: "gate", id: g.id, name: g.name }} />（{g.how}）</span>)}</small>}
                          <Collapsible title="详情">
                            <ul className="m-0 list-none space-y-0.5 p-0 text-fine text-[var(--weir-ink-3)]">
                              <li>中心缓存：{cachedArches.length > 0 ? cachedArches.join("、") : "没有缓存，VPS 按发行摘要直接下载"}</li>
                              {missing.length > 0 && <li>缺少架构：{missing.join("、")}</li>}
                              {kernel !== "mihomo" && <li>配置驱动：{v.driver ? <ObjectLink to={{ type: "driver", key: v.driver, name: v.driver }} /> : <>没有匹配的驱动{v.driver_error ? `（${v.driver_error}）` : ""}，<ObjectLink to={{ type: "driver", key: "new", name: "新增驱动" }} /></>}</li>}
                            </ul>
                          </Collapsible>
                        </div>
                        <ActionGroup wrap={false}>
                          {missing.length > 0 && <Button size="xs" variant="outline" disabled={isBusy()} busy={isBusy("fetch:" + kernel + v.version)} busyText="正在开始…" onClick={() => void run("fetch:" + kernel + v.version, async () => started((await api(`/admin/kernels/${kernel}/fetch`, "POST", { version: v.version })).job.id), `开始下载 ${missing.join("、")}`)}><Download />补下</Button>}
                          {!v.default && <Button size="xs" variant="outline" disabled={isBusy() || (kernel !== "mihomo" && !v.driver)} busy={isBusy("default:" + kernel + v.version)} busyText="正在设置…" onClick={() => void setDefault(kernel, v.version)}><Star />设为默认</Button>}
                          {!v.default && users.length === 0 && <Button size="icon-sm" variant="ghost" title={`删除 ${v.version}`} aria-label={`删除 ${v.version}`} disabled={isBusy()} busy={isBusy("del:" + kernel + v.version)} onClick={() => void remove(kernel, v.version)}><Trash2 /></Button>}
                        </ActionGroup>
                      </InsetRow>
                    );
                  })}
                </InsetRows>
              )}
          </InsetGroup>
        );
      })}
      </div>
      {releases && <ReleasesDialog kernel={releases} info={q.data[releases]} jobs={jobs.data} close={() => setReleases(null)} fetched={() => void q.refetch()} onSetDefault={setDefault} />}
    </div>
  );
}

// UpdateAdvice：只在检测到推荐新版本时展示升级建议条，避免空闲态常驻灰色占位框。
function UpdateAdvice({ kernel, onSetDefault, busy }: { kernel: string; onSetDefault: (kernel: string, version: string) => Promise<unknown>; busy: (key?: string) => boolean }) {
  const q = useQuery({ queryKey: ["kernel-recommended", kernel], queryFn: () => api(`/admin/kernels/${kernel}/recommended`) as Promise<Recommended>, retry: false, staleTime: 5 * 60_000 });
  const started = useStartedJob();
  const client = useQueryClient();
  const { run, isBusy } = useRowAction<string>({ invalidate: [["kernels"], ["kernel-recommended", kernel]] });
  const confirm = useConfirm();
  const r = q.data?.recommended;
  const name = kernelNames[kernel] ?? kernel;
  if (q.error) {
    const raw = q.error instanceof Error ? q.error.message : String(q.error);
    const reason = raw.trim() || "上游暂不可达";
    return (
      <Notice tone="warn" className="text-meta">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span>{`暂时无法获取 ${name} 推荐版本（${reason}），不影响已安装内核运行。`}</span>
          <Button size="xs" variant="outline" onClick={() => void q.refetch()}>重试</Button>
        </div>
      </Notice>
    );
  }
  if (!q.data?.update || !r?.version) return null;
  const apply = async () => {
    const yes = await confirm({ title: `把 ${name} 默认版本换成 ${r.version}？`, description: q.data!.cached ? "未锁定版本的 VPS 会在数秒内切换。" : "先下载这个版本，下载成功后设为默认，未锁定版本的 VPS 随之切换；下载失败时默认版本不变。", confirmText: q.data!.cached ? "设为默认" : "下载并设为默认" });
    if (!yes) return;
    if (q.data!.cached) return onSetDefault(kernel, r.version).then(() => client.invalidateQueries({ queryKey: ["kernel-recommended", kernel] }));
    return run("apply", async () => started((await api(`/admin/kernels/${kernel}/fetch`, "POST", { version: r.version, set_default: true })).job.id), `开始下载 ${name} ${r.version}`, { fail: "下载没有开始" });
  };
  return (
    <div className="flex min-h-9 min-w-0 flex-wrap items-center gap-2 rounded-[var(--weir-radius-9)] border border-[var(--weir-warn)] bg-[var(--weir-warn-soft)] px-3 py-2">
      <Badge variant="soft" tone="warn">建议升级 {r.version}</Badge>
      <small className="min-w-0 flex-1 truncate text-meta text-[var(--weir-ink-2)]" title={r.reason}>{r.reason}</small>
      <Button size="xs" variant="outline" disabled={isBusy() || busy()} busy={isBusy("apply")} busyText="正在开始…" onClick={() => void apply()}>{q.data.cached ? "设为默认" : "下载并设为默认"}</Button>
    </div>
  );
}

function ReleasesDialog({ kernel, info, jobs, close, fetched, onSetDefault }: { kernel: string; info?: KernelInfo; jobs?: Job[]; close: () => void; fetched: () => void; onSetDefault: (kernel: string, version: string) => Promise<unknown> }) {
  const arches = info?.arches ?? [];
  const q = useQuery({ queryKey: ["kernel-releases", kernel], queryFn: () => api(`/admin/kernels/${kernel}/releases`) as Promise<ReleasesResponse | null> });
  const [job, setJob] = useState<string | null>(null);
  const started = useStartedJob();
  const { run, isBusy } = useRowAction<string>();
  const download = (version: string) =>
    run(version, async () => setJob(started((await api(`/admin/kernels/${kernel}/fetch`, "POST", { version })).job.id)), `开始下载 ${kernelNames[kernel]} ${version}`, { fail: "下载没有开始" });
  const local = (version: string) => (info?.versions ?? []).find((v) => v.version === version);
  const releaseState = describeReleaseLoadState({ isPending: q.isPending, error: q.error, data: q.data });
  return (
    <Dialog open onOpenChange={(o) => !o && close()}>
      <DialogContent size="lg">
        <DialogTitle>{kernelNames[kernel] ?? kernel} · 上游版本</DialogTitle>
        <DialogDescription>
          {kernel === "sing-box" ? "sing-box 来自本项目 CI 跟随上游标签编译（带 with_v2ray_api，按用户统计流量需要）；下载量取上游 SagerNet/sing-box。" : "来自上游 GitHub 正式发布。"}
          下载后 VPS 优先直接从 GitHub 来源获取，失败才用中心缓存。关掉窗口任务照常进行。
        </DialogDescription>
        <JobLine id={job} job={latestJob(jobs, `kernel:${kernel}:`)} idle="点版本右侧的「下载」开始；进度显示在这里" onFinish={fetched} />
        {releaseState.kind === "loading" ? (
          <State loading skeleton={<SkeletonList rows={5} lines={1} className="stack" rowClassName="flex items-center justify-between gap-2" />} />
        ) : releaseState.kind === "error" ? (
          <PageState kind="empty" title={releaseState.title} detail={releaseState.detail} action={<Button variant="outline" onClick={() => void q.refetch()}>重试</Button>} />
        ) : releaseState.kind === "empty" ? (
          <State empty={releaseState.title} detail={releaseState.detail} />
        ) : (
          <ul className="group-list">
            {releaseState.releases.map((r) => {
              const have = local(r.version);
              const complete = !!have && arches.every((a) => have.arches[a]);
              const downloads = r.downloads ? releaseState.arches.reduce((n, a) => n + (r.downloads?.[a] ?? 0), 0) : 0;
              return (
              <li key={r.version} className="group-row flex flex-wrap items-center justify-between gap-2 pr-1">
                <span className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                  <code>{r.version}</code>
                  {r.recommended && <Badge variant="soft" tone="ok" title={releaseState.recommended?.reason}>推荐</Badge>}
                  {have?.default && <Badge variant="soft" tone="ok">当前默认</Badge>}
                  {kernel !== "mihomo" && !r.driver && <Badge variant="soft" tone="warn">暂不能用于节点</Badge>}
                  {r.incompatible && <Badge variant="soft" tone="warn" title={r.incompatible}>有不兼容</Badge>}
                  {r.young && <small className="text-[var(--weir-ink-3)]">发布不满 14 天</small>}
                  <small className="tabular-nums text-[var(--weir-ink-3)]">{date(r.published_at)}{downloads ? ` · 下载 ${downloads} 次` : ""}</small>
                </span>
                {!complete ? <Button size="sm" variant="outline" disabled={isBusy()} busy={isBusy(r.version)} busyText="正在开始…" onClick={() => void download(r.version)}>{have ? "补下" : "下载"}</Button>
                  : have.default ? <small className="text-[var(--weir-ink-3)]">版本已就绪</small>
                  : <Button size="sm" variant="outline" disabled={isBusy() || (kernel !== "mihomo" && !have.driver)} busy={isBusy("default:" + r.version)} busyText="正在设置…" onClick={() => void run("default:" + r.version, () => onSetDefault(kernel, r.version))}>设为默认</Button>}
                {r.recommended && releaseState.recommended?.reason && <small className="basis-full text-[var(--weir-ink-3)]">推荐理由：{releaseState.recommended.reason}</small>}
              </li>
            );})}
          </ul>
        )}
      </DialogContent>
    </Dialog>
  );
}

// KernelDiagnostics 显示 VPS 上某个内核的运行状态、日志分类计数与最近日志（IP 已遮盖）。
export function KernelDiagnostics({ result }: { result: { running?: boolean; version?: string; counts?: Record<string, number>; tail?: string[]; truncated?: boolean } }) {
  return (
    <div className="stack">
      <small>{result.running ? "运行中" : "未运行"}{result.version ? ` · ${result.version}` : ""}{result.counts ? " · " + Object.entries(result.counts).map(([k, v]) => `${k} ${v}`).join("，") : ""}</small>
      <CodeBlock className="block max-h-64 overflow-auto whitespace-pre text-meta">{(result.tail ?? []).join("\n") || "（没有日志）"}</CodeBlock>
      {result.truncated && <small className="text-[var(--weir-ink-3)]">只显示最近 50 行。</small>}
    </div>
  );
}

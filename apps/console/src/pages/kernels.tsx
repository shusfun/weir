// 版本档案与中心二进制缓存分开显示，VPS 优先按固定档案直接下载。
// 分区记在地址栏 ?tab=（版本 / 驱动 / 订阅检查）。
import { useEffect, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { liveRefetch, useLiveRefetch, useQuery } from "../lib/query";
import { Link, Navigate, useSearchParams } from "react-router-dom";
import { ActionGroup, Badge, Button, Card, CheckboxField, CodeBlock, Collapsible, Field, FormGrid, Input, InsightBanner, Dialog, DialogContent, DialogDescription, DialogTitle, InsetGroup, InsetRow, InsetRows, Notice, PageHeader, Progress, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SkeletonCards, SkeletonList, StatusLamp, Table, VersionCell, TableBody, TableCell, TableHead, TableHeader, TableRow, Tabs, TabsList, TabsPanel, TabsTab, useConfirm } from "@weir/ui";
import { Download, Pause, Play, Square, Star, Trash2 } from "lucide-react";
import { api, isConflict } from "../api";
import { useRowAction } from "../lib/action";
import { ConflictNotice, State } from "../components/feedback";
import type { Gate, RolloutKernelView, RolloutState } from "../lib/core";
import { SubCheckBadge, type SubCheck } from "../components/sub-check";
import { JobLine, latestJob, useJobs, useStartedJob, type Job } from "../components/job";
import { DriversPanel } from "../components/drivers";
import { date } from "../lib/models";
import { ObjectLink, dataObject } from "../components/object-link";
import { useConsoleContext } from "../lib/console-context";
import { formatHost, usePrivacy } from "../lib/privacy";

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

export const kernelNames: Record<string, string> = { xray: "Xray", "sing-box": "sing-box", mihomo: "mihomo" };
const kernelUses: Record<string, string> = { xray: "运行 VLESS 类节点", "sing-box": "运行 SS2022、Hysteria2、TUIC 与 ShadowTLS 节点", mihomo: "中心订阅语法校验与连接实测" };
const order = ["xray", "sing-box", "mihomo"];
const tabs = [
  { key: "versions", label: "版本缓存" },
  { key: "drivers", label: "驱动" },
  { key: "checks", label: "订阅检查" },
] as const;

export function KernelsPage() {
  const [params, setParams] = useSearchParams();
  const rawTab = params.get("tab");
  const tab = tabs.some((t) => t.key === rawTab) ? rawTab! : "versions";
  useConsoleContext({ page: "内核与驱动", tab: tabs.find((t) => t.key === tab)?.label });
  if (rawTab === "dsh") return <Navigate to="/system?tab=ai&setting=dsh" replace />;
  return (
    <div className="stack">
      <KernelHeader />
      {tab === "versions" && <KernelUpgrade />}
      {tab === "versions" && <KernelMatrix />}
      {tab === "versions" && <KernelRolloutSection />}
      <Tabs value={tab} onValueChange={(v) => setParams({ tab: String(v) }, { replace: true })}>
        <TabsList aria-label="内核分区">
          {tabs.map((t) => <TabsTab key={t.key} value={t.key}>{t.label}</TabsTab>)}
        </TabsList>
        <TabsPanel value="versions" className="stack"><Versions /></TabsPanel>
        <TabsPanel value="drivers" className="stack"><DriversPanel /></TabsPanel>
        <TabsPanel value="checks" className="stack"><SubChecks /></TabsPanel>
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
      description={<span className="weir-sum"><span><b>{gates.data?.length ?? "未知"}</b> 台 VPS</span><span>升级内核不需要更新 Weir</span></span>}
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
  const i = recs.findIndex((r) => r.data?.update);
  if (i < 0) return null;
  const r = recs[i].data!;
  return (
    <InsightBanner
      icon="↑"
      laya={false}
      title={`${kernelNames[order[i]] ?? order[i]} ${r.recommended.version} 可用`}
      confidence={null}
      progress={r.recommended.reason || "升级会让用到它的节点重启一次"}
      className="max-w-none"
      action={<Button onClick={() => document.querySelector(`[data-object="kernel:${order[i]}"]`)?.scrollIntoView({ behavior: "smooth", block: "center" })}>去升级</Button>}
    />
  );
}

// 每台 VPS 一行：运行版本与默认版本不同才给升级入口（去这台 VPS 的内核页确认重启）；一致时行尾留空
function KernelMatrix() {
  const { masked } = usePrivacy();
  const gates = useQuery({ queryKey: ["gates"], queryFn: async () => (await api("/admin/gates")).items as Gate[] });
  const kernels = useQuery({ queryKey: ["kernels"], queryFn: async () => (await api("/admin/kernels")).kernels as Record<string, KernelInfo> });
  if (gates.isPending) return <State loading />;
  if (gates.error) return <State error={gates.error} onRetry={() => void gates.refetch()} />;
  if (!gates.data.length) return null;
  const def = (k: string) => kernels.data?.[k]?.default;
  const upgrade = (k: string, running?: string) => (running && def(k) && def(k) !== running ? def(k) : null);
  return (
    <Card className="overflow-hidden p-0">
      <Table>
        <TableHeader><TableRow><TableHead className="w-[251px]">VPS</TableHead><TableHead>Xray</TableHead><TableHead>sing-box</TableHead><TableHead><span className="sr-only">升级</span></TableHead></TableRow></TableHeader>
        <TableBody>
          {gates.data.map((g) => {
            const run = g.kernels_running;
            const ups = (["xray", "sing-box"] as const).filter((k) => upgrade(k, run?.[k]));
            return (
              <TableRow key={g.id} {...dataObject({ type: "gate", id: g.id })}>
                <TableCell><ObjectLink className="font-bold" to={{ type: "gate", id: g.id, name: g.name }} /><div className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">{g.public_host ? formatHost(g.public_host, masked) : "地址未知"}</div></TableCell>
                {(["xray", "sing-box"] as const).map((k) => <TableCell key={k}><VersionCell version={run ? (run[k] ?? "") : null} upgrade={upgrade(k, run?.[k])} /></TableCell>)}
                <TableCell className="text-right">
                  {!run ? <span className="text-meta text-[var(--weir-ink-3)]">没有上报运行版本</span>
                    : ups.length ? <Button size="sm" variant="outline" title={`${ups.map((k) => kernelNames[k]).join("、")} 会重启一次`} render={<Link to={`/gates?gate=${g.id}&detail_tab=kernels`} />}>升级</Button>
                    : null}
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </Card>
  );
}

const kernelRolloutStateLabel: Record<RolloutState, { text: string; tone: "neutral" | "info" | "warn" | "bad" | "ok" }> = {
  idle: { text: "空闲", tone: "neutral" },
  running: { text: "进行中", tone: "info" },
  paused: { text: "已暂停", tone: "warn" },
  paused_on_failure: { text: "失败暂停", tone: "bad" },
  completed: { text: "已完成", tone: "ok" },
  superseded: { text: "目标已失效", tone: "warn" },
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

  const r = rolloutQuery.data;
  const gates = gatesQuery.data ?? [];
  const activeGates = useMemo(() => gates.filter((g) => g.status === "active"), [gates]);
  const gateMap = useMemo(() => new Map(gates.map((g) => [g.id, g])), [gates]);
  const kernelInfo = kernelsQuery.data?.[kernel];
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
    () => outdatedGates.filter((g) => g.online).map((g) => g.id),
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
  const timeoutNum = Number(timeoutSec);
  const timeoutErr = timeoutSec !== "" && (!Number.isInteger(timeoutNum) || timeoutNum < 30 || timeoutNum > 3600)
    ? "超时须在 30–3600 秒之间"
    : "";

  return (
    <InsetGroup
      title="内核灰度滚动升级"
      description="按金丝雀首台 + 分批滚动切换选中 VPS 的内核版本，状态持久化在中心；刷新或离开页面后仍继续推进。"
    >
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
                  <Badge variant="status" tone={kernelRolloutStateLabel[r.state].tone}>{kernelRolloutStateLabel[r.state].text}</Badge>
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
                  <Field label="目标版本" hint={versionChoices.length === 0 ? "请先在下方版本缓存拉取并确认带驱动的版本。" : undefined}>
                    {versionChoices.length > 0 ? (
                      <Select value={targetVersion} onValueChange={(v) => setTargetVersion(String(v))}>
                        <SelectTrigger><SelectValue>{targetVersion || "选择版本"}</SelectValue></SelectTrigger>
                        <SelectContent>
                          {versionChoices.map((v) => (
                            <SelectItem key={v.version} value={v.version}>
                              {v.version}{v.default ? "（当前默认）" : ""}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    ) : (
                      <Input
                        placeholder="输入目标版本号，如 1.24.0"
                        value={targetVersion}
                        onChange={(e) => setTargetVersion(e.target.value)}
                      />
                    )}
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
                                <StatusLamp tone={g.online ? "ok" : "off"} />
                                <span className="font-medium">{g.name}</span>
                                <code className="text-fine text-[var(--weir-ink-3)]">{runningVer || "未知"}</code>
                                {upToDate ? (
                                  <Badge variant="soft" tone="ok">已同步</Badge>
                                ) : trimmedTarget && g.online ? (
                                  <Badge variant="soft" tone="warn">待升级</Badge>
                                ) : !g.online ? (
                                  <Badge variant="soft" tone="neutral">离线</Badge>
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
                    disabled={isBusy() || !targetVersion.trim() || plannedBatches.length === 0 || !!timeoutErr}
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
    </InsetGroup>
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
  return (
    <div className="grid items-start gap-[var(--weir-space-4)] xl:grid-cols-2">
      {Object.entries(q.data).sort(([a], [b]) => order.indexOf(a) - order.indexOf(b)).map(([kernel, k]) => {
        const job = latestJob(jobs.data, `kernel:${kernel}:`);
        return (
          <InsetGroup
            key={kernel}
            {...dataObject({ type: "kernel", key: kernel })}
            title={kernelNames[kernel] ?? kernel}
            description={`${kernelUses[kernel] ?? ""}${k.default ? ` · 默认 ${k.default}` : ""}`}
            actions={<Button size="sm" variant="outline" onClick={() => setReleases(kernel)}><Download />拉取版本</Button>}
          >
              {job && <JobLine job={job} idle="" onFinish={() => void q.refetch()} />}
              {k.versions.length > 0 && <UpdateAdvice kernel={kernel} onSetDefault={setDefault} busy={isBusy} />}
              {k.versions.length === 0 ? <small className="text-[var(--weir-ink-3)]">尚未缓存版本，点右上角「拉取版本」或创建对应协议节点时自动准备。</small> : (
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
                            {v.default && <Badge variant="status" tone="ok">当前默认</Badge>}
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
                          {!v.default && users.length === 0 && <Button size="icon-sm" variant="ghost" aria-label={`删除 ${v.version}`} disabled={isBusy()} busy={isBusy("del:" + kernel + v.version)} onClick={() => void remove(kernel, v.version)}><Trash2 /></Button>}
                        </ActionGroup>
                      </InsetRow>
                    );
                  })}
                </InsetRows>
              )}
          </InsetGroup>
        );
      })}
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

// SubChecks：中心用 mihomo -t / sing-box check 检查生成的 Clash / sing-box 订阅；这里列出各订阅最近一次的结果。
function SubChecks() {
  const checksInterval = useLiveRefetch(60_000, 120_000);
  const q = useQuery({ queryKey: ["sub-checks"], queryFn: () => api("/admin/sub-checks") as Promise<{ kernels: Record<string, { available: boolean; version?: string; error?: string }>; items: SubCheck[] }>, refetchInterval: checksInterval });
  return (
    <InsetGroup title="订阅语法检查" description="客户端拉取 Clash / sing-box 订阅后，中心后台校验配置合法性（非 Linux 环境显示未知）。">
        {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} skeleton={<SkeletonList rows={2} />} /> : (
          <div className="stack">
            <div className="flex flex-wrap gap-3 text-body">
              {Object.entries(q.data.kernels).map(([k, v]) => (
                <span key={k}>{k}：{v.available ? <code>{v.version}</code> : <span className="text-[var(--weir-ink-3)]">不可用（{v.error}）</span>}</span>
              ))}
            </div>
            {q.data.items.length === 0 ? <small className="text-[var(--weir-ink-3)]">还没有检查记录：客户端拉取 Clash / sing-box 订阅后会出现在这里。</small> : (
              <ul className="group-list">
                {q.data.items.map((c) => (
                  <li key={c.ref + c.target} className="group-row">
                    <div className="flex flex-wrap items-center gap-2">
                      <strong className="text-body">{c.name}</strong>
                      <SubCheckBadge check={c} />
                      {c.version && <code className="text-meta">{c.version}</code>}
                      <small className="ml-auto text-[var(--weir-ink-3)]">{date(c.at)}</small>
                    </div>
                    {c.error && <CodeBlock className="mt-2 block max-h-40 overflow-auto whitespace-pre-wrap text-meta">{c.error}</CodeBlock>}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
    </InsetGroup>
  );
}

function ReleasesDialog({ kernel, info, jobs, close, fetched, onSetDefault }: { kernel: string; info?: KernelInfo; jobs?: Job[]; close: () => void; fetched: () => void; onSetDefault: (kernel: string, version: string) => Promise<unknown> }) {
  const arches = info?.arches ?? [];
  const q = useQuery({ queryKey: ["kernel-releases", kernel], queryFn: () => api(`/admin/kernels/${kernel}/releases`) as Promise<{ releases: Release[]; arches: string[]; recommended: { version: string; reason: string } }> });
  const [job, setJob] = useState<string | null>(null);
  const started = useStartedJob();
  const { run, isBusy } = useRowAction<string>();
  const download = (version: string) =>
    run(version, async () => setJob(started((await api(`/admin/kernels/${kernel}/fetch`, "POST", { version })).job.id)), `开始下载 ${kernelNames[kernel]} ${version}`, { fail: "下载没有开始" });
  const local = (version: string) => info?.versions.find((v) => v.version === version);
  return (
    <Dialog open onOpenChange={(o) => !o && close()}>
      <DialogContent size="lg">
        <DialogTitle>{kernelNames[kernel] ?? kernel} · 上游版本</DialogTitle>
        <DialogDescription>
          {kernel === "sing-box" ? "sing-box 来自本项目 CI 跟随上游标签编译（带 with_v2ray_api，按用户统计流量需要）；下载量取上游 SagerNet/sing-box。" : "来自上游 GitHub 正式发布。"}
          下载后 VPS 优先直接从 GitHub 来源获取，失败才用中心缓存。关掉窗口任务照常进行。
        </DialogDescription>
        <JobLine id={job} job={latestJob(jobs, `kernel:${kernel}:`)} idle="点版本右侧的「下载」开始；进度显示在这里" onFinish={fetched} />
        {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} skeleton={<SkeletonList rows={5} lines={1} className="stack" rowClassName="flex items-center justify-between gap-2" />} /> : q.data.releases.length === 0 ? <State empty="没有可用版本" /> : (
          <ul className="group-list">
            {q.data.releases.map((r) => {
              const have = local(r.version);
              const complete = !!have && arches.every((a) => have.arches[a]);
              return (
              <li key={r.version} className="group-row flex flex-wrap items-center justify-between gap-2 pr-1">
                <span className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                  <code>{r.version}</code>
                  {r.recommended && <Badge variant="soft" tone="ok" title={q.data.recommended?.reason}>推荐</Badge>}
                  {have?.default && <Badge variant="soft" tone="ok">默认</Badge>}
                  {kernel !== "mihomo" && !r.driver && <Badge variant="soft" tone="warn">暂不能用于节点</Badge>}
                  {r.incompatible && <Badge variant="soft" tone="warn" title={r.incompatible}>有不兼容</Badge>}
                  {r.young && <small className="text-[var(--weir-ink-3)]">发布不满 14 天</small>}
                  <small className="tabular-nums text-[var(--weir-ink-3)]">{date(r.published_at)}{r.downloads ? ` · 下载 ${q.data.arches.reduce((n, a) => n + (r.downloads?.[a] ?? 0), 0)} 次` : ""}</small>
                </span>
                {!complete ? <Button size="sm" variant="outline" disabled={isBusy()} busy={isBusy(r.version)} busyText="正在开始…" onClick={() => void download(r.version)}>{have ? "补下" : "下载"}</Button>
                  : have.default ? <small className="text-[var(--weir-ink-3)]">版本已就绪</small>
                  : <Button size="sm" variant="outline" disabled={isBusy() || (kernel !== "mihomo" && !have.driver)} busy={isBusy("default:" + r.version)} busyText="正在设置…" onClick={() => void run("default:" + r.version, () => onSetDefault(kernel, r.version))}>设为默认</Button>}
                {r.recommended && q.data.recommended?.reason && <small className="basis-full text-[var(--weir-ink-3)]">推荐理由：{q.data.recommended.reason}</small>}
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

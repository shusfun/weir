// 版本与更新：从 GitHub Release 自更新。中心先按「GitHub 加速」（含经 VPS 中转）预下载发布包，再交给 root 的更新服务：
// 按官方摘要校验、用包里的安装脚本安装，失败自动切回。可切回本机保留的上一版本，或重装最近 3 个正式版本之一。
// 整个过程在这里合成一条记录（useUpdateStatus），和其他后台任务同样显示；版本变了由 UpdateWatcher 刷新页面。
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Badge, Button, CheckboxField, CodeBlock, Collapsible, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, FormGrid, Input, InsetRow, InsetRows, JobPlaceholder, JobView, Notice, Progress, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, StatusLamp, TextLink, transferText, useConfirm } from "@weir/ui";
import { Pause, Play, RefreshCw, Square } from "lucide-react";
import { api, isConflict } from "../api";
import type { Gate, RolloutGateView, RolloutMode, RolloutState } from "../lib/core";
import { date } from "../lib/models";
import { liveRefetch, useQuery } from "../lib/query";
import { ConflictNotice, State } from "./feedback";
import { legacyReadonlyInstallLock } from "./gate-version";
import { dataObject, ObjectLink } from "./object-link";
import { Section } from "./system-settings";
import { useFormAction, useRowAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import { updateStatusKey, useUpdateStatus, updateSummary, type UpdateRun } from "./update-watcher";

const phaseText: Record<UpdateRun["phase"], string> = { prefetch: "预下载", waiting: "等更新服务接手", downloading: "下载", installing: "安装", done: "完成", failed: "失败", cancelled: "已取消" };


export function UpdateCard() {
  const client = useQueryClient();
  const status = useUpdateStatus();
  const { run: act, isBusy } = useRowAction<string>();
  const [target, setTarget] = useState<{ action: "update" | "rollback"; version?: string } | null>(null);
  const view = status.data;
  const run = view?.run;
  const running = run?.status === "running";
  const rel = view;
  // 中心重启期间状态接口读不到：保留最后的进度，只说明在等
  const waitingCenter = running && !!status.error;
  useConsoleContext({ notices: [view ? `当前版本 ${view.current}${rel?.has_update && rel.latest ? `，可更新到 ${rel.latest.version}` : ""}` : "版本未知", ...(running && run ? [`正在${run.action === "rollback" ? "切回" : "更新"}：${phaseText[run.phase]}`] : []), ...(rel?.check.error ? ["无法读取 GitHub 发布：" + rel.check.error] : [])] });
  const recheck = () => act("check", async () => { await api("/admin/system/update/check", "POST"); await client.invalidateQueries({ queryKey: updateStatusKey }); await client.invalidateQueries({ queryKey: ["notices"] }); }, undefined, { fail: "检查失败" });
  const started = () => { setTarget(null); void client.invalidateQueries({ queryKey: updateStatusKey }); };
  const blocked = !!view?.blocker || running;
  const older = (rel?.older ?? []).filter((r) => r.version !== view?.previous);
  return (
    <div className="stack">
      <Section title="版本与下载" description="内核、Gate 安装、中心更新和客户端下载都按下方 GitHub 来源顺序下载；root 的更新服务按官方摘要校验后安装，启动失败自动切回上一版本。">
        {status.isPending || (!view && status.error) || !view ? <State loading={status.isPending} error={status.error} onRetry={() => status.refetch()} /> : (
          <InsetRows>
            <InsetRow className="stack">
              <div className="flex flex-wrap items-center gap-2">
                <span>当前版本 <code>{view.current}</code></span>
                <Badge variant="status" tone={status.error || view.check.error ? "warn" : view.update_status === "current" ? "ok" : "neutral"}>{updateSummary(view, !!status.error)}</Badge>
                <Button className="ml-auto" size="sm" variant="outline" disabled={isBusy() || view.check.checking} busy={isBusy("check") || view.check.checking} busyText="正在检查…" onClick={() => void recheck()}>重新检查</Button>
              </div>
              <small className="text-[var(--weir-ink-3)]">最近检查：{checkDate(view.check.checked_at)} · 最近成功：{checkDate(view.check.succeeded_at)} · 下次检查：{checkDate(view.check.next_check_at)}</small>
              <small className="text-[var(--weir-ink-3)]">最新有效版本：{view.latest?.version ?? "未知"}</small>
              {view.check.stale && <Notice tone="warn">检查结果未知或已过期，历史版本信息仅供参考，请重新检查。</Notice>}
              {(view.check.error || status.error) && <Collapsible title="错误详情"><CodeBlock>{view.check.error || status.error?.message || "未知"}</CodeBlock></Collapsible>}
              {view.unavailable.length > 0 && <Collapsible title={`不可用的发布（${view.unavailable.length}）`}><CodeBlock>{view.unavailable.map((r) => `${r.version}：${r.unavailable}`).join("\n")}</CodeBlock></Collapsible>}
              {view.blocker && <Notice tone="info">{view.blocker}。</Notice>}
            </InsetRow>
            <InsetRow>
              {run ? (
                <JobView
                  job={run}
                  className="border-0 p-0"
                  note={waitingCenter ? "中心正在重启，正在等它恢复" : undefined}
                  disabled={isBusy() || !run.cancellable}
                  cancelBusy={isBusy("cancel")}
                  onCancel={() => void act("cancel", () => api("/me/jobs/" + encodeURIComponent(run.id) + "/cancel", "POST"), "已请求取消", { fail: "取消失败" })}
                />
              ) : <JobPlaceholder text="还没有在这里更新过；更新的进度与日志会显示在这里。" />}
            </InsetRow>
            {rel?.latest && rel.has_update && (
              <InsetRow>
                <Collapsible defaultOpen title={<span>{rel.latest.version} 更新说明 <small className="text-[var(--weir-ink-3)]">{date(rel.latest.published_at)}</small></span>}>
                  <CodeBlock className="block max-h-64 overflow-auto whitespace-pre-wrap text-meta">{rel.latest.notes || "（没有说明）"}</CodeBlock>
                </Collapsible>
              </InsetRow>
            )}
            {((rel?.latest && rel.has_update) || view.previous || older.length > 0) && <InsetRow className="actions">
              {rel?.latest && rel.has_update && <Button disabled={blocked || view.check.stale} onClick={() => setTarget({ action: "update", version: rel.latest!.version })}>更新到 {rel.latest.version}</Button>}
              {view.previous && <Button variant="outline" disabled={blocked} onClick={() => setTarget({ action: "rollback" })}>切回上一版本 {view.previous}</Button>}
              {older.map((r) => <Button key={r.version} variant="outline" disabled={blocked || view.check.stale} onClick={() => setTarget({ action: "update", version: r.version })}>重装 {r.version}</Button>)}
            </InsetRow>}
          </InsetRows>
        )}
        {target && view && <ConfirmUpdate target={target} current={view.current} previous={view.previous} close={() => setTarget(null)} started={started} />}
      </Section>
      <GateRolloutSection />
    </div>
  );
}

const rolloutStateLabel: Record<RolloutState, { text: string; tone: "neutral" | "info" | "warn" | "bad" | "ok" }> = {
  idle: { text: "空闲", tone: "neutral" },
  running: { text: "进行中", tone: "info" },
  paused: { text: "已暂停", tone: "warn" },
  paused_on_failure: { text: "失败暂停", tone: "bad" },
  completed: { text: "已完成", tone: "ok" },
  superseded: { text: "目标已失效", tone: "warn" },
};

function buildCanaryBatches(selectedIds: number[], canaryId: number, batchSize: number): number[][] {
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

function GateRolloutSection() {
  const confirm = useConfirm();
  const rolloutQuery = useQuery({
    queryKey: ["rollout-gate"],
    queryFn: () => api("/admin/rollout/gate") as Promise<RolloutGateView>,
    refetchInterval: (query) => liveRefetch(query.state.data?.state === "running" ? 3000 : 15_000, 60_000),
  });
  const gatesQuery = useQuery({
    queryKey: ["gates"],
    queryFn: async () => (await api("/admin/gates")).items as Gate[],
    refetchInterval: (query) => {
      const rs = rolloutQuery.data;
      if (!rs) return false;
      if (rs.state === "running") return liveRefetch(5000, 30_000);
      if (rs.mode === "auto") {
        const items = query.state.data ?? [];
        const syncing = items.some(
          (g) =>
            g.status === "active" &&
            !g.colocated &&
            (g.version !== rs.center_version ||
              g.self_update?.state === "downloading" ||
              g.self_update?.state === "replacing"),
        );
        return syncing ? liveRefetch(5000, 30_000) : false;
      }
      return false;
    },
  });
  const { run, isBusy } = useRowAction<string>({ refetch: () => Promise.all([rolloutQuery.refetch(), gatesQuery.refetch()]) });
  const [selectedIds, setSelectedIds] = useState<number[]>([]);
  const [initPlanKey, setInitPlanKey] = useState("");
  const [canaryId, setCanaryId] = useState<number>(0);
  const [batchSize, setBatchSize] = useState("2");
  const [timeoutSec, setTimeoutSec] = useState("300");
  const [conflictError, setConflictError] = useState<unknown>(null);

  const r = rolloutQuery.data;
  const gates = gatesQuery.data ?? [];
  const eligible = useMemo(() => gates.filter((g) => g.status === "active" && !g.colocated), [gates]);
  const colocated = useMemo(() => gates.filter((g) => g.status === "active" && g.colocated), [gates]);
  const gateMap = useMemo(() => new Map(gates.map((g) => [g.id, g])), [gates]);
  const outdatedEligible = useMemo(
    () => (r ? eligible.filter((g) => g.version !== r.center_version) : []),
    [eligible, r],
  );
  const onlineOutdatedIds = useMemo(
    () => outdatedEligible.filter((g) => g.online).map((g) => g.id),
    [outdatedEligible],
  );

  const planKey =
    r && r.mode === "manual" && (r.state === "idle" || r.state === "completed")
      ? `${r.mode}:${r.state}:${r.revision}:${r.center_version}`
      : "";

  useEffect(() => {
    if (!planKey || !gatesQuery.data || initPlanKey === planKey) return;
    setSelectedIds(onlineOutdatedIds);
    setCanaryId(onlineOutdatedIds[0] ?? 0);
    setInitPlanKey(planKey);
  }, [planKey, gatesQuery.data, initPlanKey, onlineOutdatedIds]);

  const activeSelected = useMemo(() => {
    const valid = new Set(outdatedEligible.map((g) => g.id));
    return selectedIds.filter((id) => valid.has(id));
  }, [outdatedEligible, selectedIds]);

  const effectiveCanary = activeSelected.includes(canaryId) ? canaryId : (activeSelected[0] ?? 0);
  const plannedBatches = useMemo(
    () => buildCanaryBatches(activeSelected, effectiveCanary, Number(batchSize) || 2),
    [activeSelected, effectiveCanary, batchSize],
  );

  const mutateRollout = async (key: string, path: string, method: "PUT" | "POST", body: unknown, okText: string) => {
    setConflictError(null);
    await run(
      key,
      async () => {
        try {
          return await api(path, method, body);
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
  const canPlan = r ? r.mode === "manual" && (r.state === "idle" || r.state === "completed") : false;
  const modeSwitchBlocked = r ? r.mode === "manual" && (inProgress || r.state === "superseded") : false;
  const totalPlanned = r ? r.batches.reduce((sum, b) => sum + b.length, 0) : 0;
  const failedEntries = r ? Object.entries(r.failed_gates ?? {}) : [];
  const timeoutNum = Number(timeoutSec);
  const timeoutErr = timeoutSec !== "" && (!Number.isInteger(timeoutNum) || timeoutNum < 30 || timeoutNum > 3600)
    ? "超时须在 30–3600 秒之间"
    : "";
  const autoSyncingCount = eligible.filter(
    (g) => g.self_update?.state === "downloading" || g.self_update?.state === "replacing",
  ).length;
  const autoFailedCount = eligible.filter((g) => Boolean(g.self_update?.error)).length;

  return (
    <Section
      sub
      title="VPS（Gate）版本同步"
      description="同机 VPS 随中心一并更新；非同机 VPS 支持自动跟随或手动金丝雀分批灰度，状态持久化在中心。"
    >
      {rolloutQuery.isPending || (!r && rolloutQuery.error) || !r ? (
        <State loading={rolloutQuery.isPending} error={rolloutQuery.error} onRetry={() => void rolloutQuery.refetch()} />
      ) : (
        <div className="stack">
          {r.hard_paused && (
            <Notice tone="warn">
              <strong>只读硬闸门已开启（config.json: gate_updates_paused=true）：</strong>
              {r.hard_pause_reason || "当前禁止自动跟随与分批滚动下发。"}
              {" "}仍允许管理员前往 <TextLink render={<Link to="/gates" />}>VPS 管理</TextLink> 对单台设备手动试水更新。
            </Notice>
          )}

          <ConflictNotice error={conflictError} onReload={() => { setConflictError(null); void rolloutQuery.refetch(); }} />

          <InsetRows>
            <InsetRow className="stack gap-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="stack gap-0.5">
                  <strong className="text-body">跟随策略（Mode）</strong>
                  <small className="text-meta text-[var(--weir-ink-3)]">
                    {r.mode === "auto"
                      ? "自动跟随：非同机 VPS 版本与中心不同时自动同步到中心版本，可在此查看同步状态并对失败节点手动重试。"
                      : "手动灰度：不下发自动跟随更新，由管理员按下方金丝雀与分批策略手动推进。"}
                  </small>
                </div>
                <Segmented
                  aria-label="Gate 滚动升级模式"
                  size="sm"
                  value={r.mode}
                  disabled={isBusy() || modeSwitchBlocked}
                  onValueChange={(nextMode) => {
                    if (isBusy() || modeSwitchBlocked || nextMode === r.mode) return;
                    void mutateRollout(
                      "mode",
                      "/admin/rollout/gate/mode",
                      "PUT",
                      { mode: nextMode as RolloutMode, expected_revision: r.revision },
                      `已切换为${nextMode === "auto" ? "自动跟随" : "手动灰度"}模式`,
                    );
                  }}
                  options={[["auto", "自动跟随"], ["manual", "手动灰度"]] as const}
                />
              </div>
              {modeSwitchBlocked && (
                <small className="text-fine text-[var(--weir-ink-3)]">
                  当前有未结束的灰度任务，请先中止或清理失效任务后再切回自动跟随。
                </small>
              )}
            </InsetRow>

            <InsetRow className="stack gap-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-body font-medium">滚动任务状态</span>
                  <Badge variant="status" tone={rolloutStateLabel[r.state].tone}>{rolloutStateLabel[r.state].text}</Badge>
                  {r.target_version && <code className="text-meta">目标 {r.target_version}</code>}
                  <span className="font-mono text-fine text-[var(--weir-ink-3)]">rev {r.revision}</span>
                </div>
                <small className="text-fine text-[var(--weir-ink-3)]">
                  中心版本 <code>{r.center_version}</code>
                  {r.updated_at && !r.updated_at.startsWith("0001") ? ` · 更新于 ${date(r.updated_at)}` : ""}
                </small>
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
                            const stateText = failReason ? "失败" : done ? "已完成" : dispatched ? "升级中" : "等待";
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

              {(inProgress || r.state === "superseded") && (
                <div className="actions">
                  {r.state === "running" && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={isBusy()}
                      busy={isBusy("pause")}
                      busyText="正在暂停…"
                      onClick={() => void mutateRollout("pause", "/admin/rollout/gate/pause", "POST", { expected_revision: r.revision }, "已暂停滚动升级")}
                    >
                      <Pause />暂停
                    </Button>
                  )}
                  {(r.state === "paused" || r.state === "paused_on_failure") && (
                    <Button
                      size="sm"
                      disabled={isBusy() || r.hard_paused}
                      busy={isBusy("resume")}
                      busyText="正在继续…"
                      onClick={() => void mutateRollout("resume", "/admin/rollout/gate/resume", "POST", { expected_revision: r.revision }, "已继续当前批次")}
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
                      if (await confirm({ title: "中止 Gate 滚动升级？", description: "已升级成功的 VPS 保持新版本，未升级的批次不再下发。", confirmText: "确认中止", tone: "danger" })) {
                        await mutateRollout("abort", "/admin/rollout/gate/abort", "POST", { expected_revision: r.revision }, "已中止滚动升级");
                      }
                    }}
                  >
                    <Square />{r.state === "superseded" ? "清理失效任务" : "中止"}
                  </Button>
                </div>
              )}
            </InsetRow>

            {r.mode === "auto" && !inProgress && r.state !== "superseded" && (
              <InsetRow className="stack gap-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <strong className="text-body">VPS 版本同步状态</strong>
                    {eligible.length > 0 && (
                      outdatedEligible.length === 0 ? (
                        <Badge variant="status" tone="ok">全部已同步（{eligible.length} 台）</Badge>
                      ) : (
                        <Badge variant="status" tone="warn">
                          {eligible.length - outdatedEligible.length} / {eligible.length} 台已同步
                          {autoSyncingCount > 0 ? ` · ${autoSyncingCount} 台更新中` : ""}
                          {autoFailedCount > 0 ? ` · ${autoFailedCount} 台失败` : ""}
                        </Badge>
                      )
                    )}
                  </div>
                  <small className="text-fine text-[var(--weir-ink-3)]">
                    目标版本 <code>{r.center_version}</code>
                  </small>
                </div>

                {gatesQuery.isPending ? (
                  <State loading />
                ) : gatesQuery.error ? (
                  <State error={gatesQuery.error} onRetry={() => void gatesQuery.refetch()} />
                ) : eligible.length === 0 ? (
                  <small className="text-meta text-[var(--weir-ink-3)]">当前没有非同机在线/有效 VPS。</small>
                ) : (
                  <div className="grid gap-[var(--weir-gap-7)] sm:grid-cols-2">
                    {eligible.map((g) => {
                      const su = g.self_update;
                      const outdated = g.version !== r.center_version;
                      const working = su?.state === "downloading" || su?.state === "replacing";
                      const canRetry = Boolean(su?.error) && outdated && !working && !legacyReadonlyInstallLock(g);
                      let statusBadge: ReactNode;
                      let detail = "";
                      if (su?.state === "downloading") {
                        const pct = su.total ? Math.round(((su.done ?? 0) / su.total) * 100) : null;
                        statusBadge = <Badge variant="soft" tone="info">{pct !== null ? `下载中 ${pct}%` : "下载中"}</Badge>;
                        detail = transferText({ done: su.done ?? 0, total: su.total, speed: su.speed, source: su.source });
                      } else if (su?.state === "replacing") {
                        statusBadge = <Badge variant="soft" tone="info">替换重启中</Badge>;
                      } else if (su?.error) {
                        statusBadge = <Badge variant="soft" tone="bad" title={su.error}>自更新失败</Badge>;
                        detail = su.error;
                      } else if (outdated) {
                        statusBadge = <Badge variant="soft" tone={g.online ? "warn" : "neutral"}>{g.online ? "待自动同步" : "离线 · 上线后同步"}</Badge>;
                      } else {
                        statusBadge = <Badge variant="soft" tone="ok">已同步</Badge>;
                      }
                      return (
                        <div
                          key={g.id}
                          {...dataObject({ type: "gate", id: g.id })}
                          className="flex min-w-0 flex-col gap-1 rounded-[var(--weir-radius-9)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-fine"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <span className="inline-flex min-w-0 flex-wrap items-center gap-1.5">
                              <StatusLamp tone={g.online ? "ok" : "off"} />
                              <ObjectLink to={{ type: "gate", id: g.id, name: g.name }} />
                              <code className="text-fine text-[var(--weir-ink-3)]">{g.version || "未知"}</code>
                            </span>
                            {statusBadge}
                          </div>
                          {(detail || canRetry) && (
                            <div className="flex min-w-0 items-center justify-between gap-2">
                              {detail ? (
                                <small
                                  className={su?.error ? "min-w-0 flex-1 truncate text-[var(--weir-bad-ink)]" : "min-w-0 flex-1 truncate text-[var(--weir-ink-3)]"}
                                  title={detail}
                                >
                                  {detail}
                                </small>
                              ) : (
                                <span className="min-w-0 flex-1" />
                              )}
                              {canRetry && (
                                <Button
                                  type="button"
                                  size="xs"
                                  variant="outline"
                                  className="shrink-0"
                                  disabled={!g.online || isBusy()}
                                  busy={isBusy(`retry-gate:${g.id}`)}
                                  busyText="正在通知…"
                                  title={g.online ? `立即通知「${g.name}」重试更新到 ${r.center_version}` : "VPS 离线，上线后会自动重试"}
                                  onClick={() => void run(`retry-gate:${g.id}`, () => api(`/admin/gates/${g.id}/update`, "POST"), `已通知「${g.name}」重试更新到 ${r.center_version}`)}
                                >
                                  <RefreshCw />重试
                                </Button>
                              )}
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}

                {colocated.length > 0 && (
                  <small className="text-fine text-[var(--weir-ink-3)]">
                    同机 VPS（{colocated.map((g) => g.name).join("、")}）随中心一起更新，不参与远程同步或灰度。
                  </small>
                )}
              </InsetRow>
            )}

            {canPlan && (
              <InsetRow className="stack gap-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <strong className="text-body">规划新灰度批次</strong>
                    <small className="block text-meta text-[var(--weir-ink-3)]">
                      首台作为金丝雀（批次 1）验证通过后，再按批次大小自动推进后续 VPS。
                    </small>
                  </div>
                  {outdatedEligible.length > 0 && (
                    <div className="flex flex-wrap gap-1.5">
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        onClick={() => setSelectedIds(onlineOutdatedIds)}
                      >
                        选在线待升级
                      </Button>
                      <Button type="button" size="xs" variant="outline" onClick={() => setSelectedIds(outdatedEligible.map((g) => g.id))}>
                        全选待升级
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
                ) : eligible.length === 0 ? (
                  <small className="text-meta text-[var(--weir-ink-3)]">当前没有可参与远程灰度的非同机在线/有效 VPS。</small>
                ) : (
                  <div className="stack gap-2">
                    {outdatedEligible.length === 0 && (
                      <Notice tone="ok">全部非同机 VPS 已与中心版本 {r.center_version} 一致，暂无需要灰度升级的设备。</Notice>
                    )}
                    <div className="grid gap-[var(--weir-gap-7)] sm:grid-cols-2">
                      {eligible.map((g) => {
                        const upToDate = g.version === r.center_version;
                        const checked = !upToDate && activeSelected.includes(g.id);
                        return (
                          <CheckboxField
                            key={g.id}
                            checked={checked}
                            disabled={upToDate}
                            onCheckedChange={(on) => {
                              if (upToDate) return;
                              setSelectedIds((prev) => (on ? (prev.includes(g.id) ? prev : [...prev, g.id]) : prev.filter((id) => id !== g.id)));
                            }}
                            label={
                              <span className="inline-flex flex-wrap items-center gap-1.5">
                                <StatusLamp tone={g.online ? "ok" : "off"} />
                                <span className="font-medium">{g.name}</span>
                                <code className="text-fine text-[var(--weir-ink-3)]">{g.version || "未知"}</code>
                                {upToDate ? (
                                  <Badge variant="soft" tone="ok">已同步</Badge>
                                ) : g.online ? (
                                  <Badge variant="soft" tone="warn">可升级</Badge>
                                ) : (
                                  <Badge variant="soft" tone="neutral">离线</Badge>
                                )}
                              </span>
                            }
                          />
                        );
                      })}
                    </div>
                  </div>
                )}

                {colocated.length > 0 && (
                  <small className="text-fine text-[var(--weir-ink-3)]">
                    同机 VPS（{colocated.map((g) => g.name).join("、")}）随中心一起更新，不参与远程同步或灰度。
                  </small>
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
                    <Field label="单批超时（秒）" customError={timeoutErr} hint="超时未上报新版本将自动暂停。">
                      <Input
                        inputMode="numeric"
                        value={timeoutSec}
                        onChange={(e) => setTimeoutSec(e.target.value.replace(/\D/g, ""))}
                      />
                    </Field>
                  </FormGrid>
                )}

                {plannedBatches.length > 0 && (
                  <div className="rounded-[var(--weir-radius-9)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta">
                    <span className="font-medium text-[var(--weir-ink-2)]">分批预览（目标 {r.center_version}）：</span>
                    {plannedBatches.map((b, idx) => (
                      <span key={idx} className="mr-3 inline-block text-[var(--weir-ink-3)]">
                        第 {idx + 1} 批{idx === 0 ? " [金丝雀]" : ""}：{b.map(gateName).join("、")}
                      </span>
                    ))}
                  </div>
                )}

                <div className="actions">
                  <Button
                    disabled={isBusy() || r.hard_paused || plannedBatches.length === 0 || !!timeoutErr}
                    busy={isBusy("start")}
                    busyText="正在启动…"
                    onClick={() =>
                      void mutateRollout(
                        "start",
                        "/admin/rollout/gate/start",
                        "POST",
                        {
                          target_version: r.center_version,
                          batches: plannedBatches,
                          timeout_sec: Number(timeoutSec) || 300,
                          expected_revision: r.revision,
                        },
                        "已发起 Gate 灰度滚动升级",
                      )
                    }
                  >
                    发起灰度升级（{activeSelected.length} 台）
                  </Button>
                </div>
              </InsetRow>
            )}
          </InsetRows>
        </div>
      )}
    </Section>
  );
}

function ConfirmUpdate({ target, current, previous, close, started }: { target: { action: "update" | "rollback"; version?: string }; current: string; previous: string; close: () => void; started: () => void }) {
  const to = target.action === "rollback" ? previous : target.version!;
  const go = useFormAction(() => api("/admin/system/update", "POST", target), { ok: "已开始，进度显示在下方", onSuccess: started });
  useConsoleContext({ dialog: { title: target.action === "rollback" ? "切回 " + to : "更新到 " + to } });
  return (
    <Dialog open onOpenChange={(o) => !o && !go.busy && close()}>
      <DialogContent>
        <DialogTitle>{target.action === "rollback" ? `切回 ${to}？` : `更新到 ${to}？`}</DialogTitle>
        <DialogDescription>
          {current} → {to}。直接安装目标版本，无需逐版更新。安装时服务会重启，控制台短暂不可用；安装器会尝试恢复上一版本；若已执行存储迁移，回退还需升级前的数据备份。Gate 之后从中心自更新到同一版本。
        </DialogDescription>
        <Form busy={go.busy} errors={go.errors} onSubmit={() => void go.submit()}>
          <DialogFooter error={go.error}>
            <Button type="button" variant="ghost" disabled={go.busy} onClick={close}>取消</Button>
            <Button type="submit" disabled={go.busy} busy={go.busy} busyText="正在提交…">{target.action === "rollback" ? "切回" : "更新"}</Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

function checkDate(value: string) { return !value || value.startsWith("0001-") ? "未知" : date(value); }

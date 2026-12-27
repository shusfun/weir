import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  Badge,
  Button,
  Card,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  FormGrid,
  FormSection,
  Input,
  Notice,
  Progress,
  ProgressLabel,
  ProgressValue,
  Readout,
  Segmented,
  SwitchField,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@weir/ui";
import { Gauge } from "lucide-react";
import { api, ApiError } from "../api";
import { useConsoleContext } from "../lib/console-context";
import type { Gate } from "../lib/core";
import type { Job } from "../lib/jobs";
import { date } from "../lib/models";
import { formatDisplayIP, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { useQuery } from "../lib/query";
import {
  adminStepPresets,
  concurrencyStatusMeta,
  extractConcurrencyResult,
  formatConcurrencyProbeError,
  formatErrorBreakdown,
  formatLatencyMs,
  formatMaxStableConcurrency,
  formatStopReason,
  formatSuccessRate,
  payloadOptions,
  userStepPresets,
  type ConcurrencyProbeRequest,
  type ConcurrencyProbeResult,
  type StepPresetKey,
} from "../lib/concurrency-probe";
import { formatByteRate } from "../lib/format-rate";
import { ProbeLocation } from "./probe-location";

export interface ConcurrencyProbePanelProps {
  targetKind: "exit" | "node";
  targetId: number;
  targetName: string;
  role: "admin" | "user";
  location?: "center" | "gate";
  gateId?: number;
  gateName?: string;
  candidateCode?: string;
  candidateLabel?: string;
  blockedReason?: string;
  infoNotice?: ReactNode;
  topSlot?: ReactNode;
  onBusyChange?: (busy: boolean) => void;
  onClose?: () => void;
  onSaved?: () => void;
}

export function ConcurrencyProbePanel({
  targetKind,
  targetId,
  role,
  location,
  gateId,
  gateName,
  candidateCode,
  candidateLabel,
  blockedReason,
  infoNotice,
  topSlot,
  onBusyChange,
  onClose,
  onSaved,
}: ConcurrencyProbePanelProps) {
  const queryClient = useQueryClient();
  const { masked } = usePrivacy();
  const prefix = role === "admin" ? "/admin" : "/me";
  const resource = targetKind === "exit" ? "exits" : "nodes";
  const endpoint = `${prefix}/${resource}/${targetId}/concurrency-probe`;

  const maxConcurrency = role === "admin" ? 32 : 8;
  const maxTotalRequests = role === "admin" ? 64 : 24;
  const stepPresets = role === "admin" ? adminStepPresets : userStepPresets;

  const [mode, setMode] = useState<"step" | "fixed">("step");
  const [preset, setPreset] = useState<StepPresetKey>("standard");
  const [fixedConcurrency, setFixedConcurrency] = useState("4");
  const [roundsText, setRoundsText] = useState("1");
  const [payloadKey, setPayloadKey] = useState<"0" | "65536" | "262144">("262144");
  const [stopOnDegrade, setStopOnDegrade] = useState(true);

  const [running, setRunning] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [liveJob, setLiveJob] = useState<Job | null>(null);
  const [runResult, setRunResult] = useState<ConcurrencyProbeResult | null>(null);
  const [submitError, setSubmitError] = useState("");
  const [runNotice, setRunNotice] = useState("");

  useEffect(() => {
    onBusyChange?.(running);
  }, [running, onBusyChange]);

  useEffect(() => {
    setRunResult(null);
    setLiveJob(null);
    setSubmitError("");
    setRunNotice("");
  }, [targetKind, targetId, location, gateId, candidateCode]);

  const snapshot = useQuery({
    queryKey: ["concurrency-probe", targetKind, role, targetId],
    queryFn: async () => (await api(endpoint)).result as ConcurrencyProbeResult | null,
  });

  const activePreset = stepPresets.find((p) => p.key === preset) ?? stepPresets[1] ?? stepPresets[0];
  const parsedRounds = Number(roundsText.trim());
  const parsedFixed = Number(fixedConcurrency.trim());

  const roundsError = !roundsText.trim() || !Number.isInteger(parsedRounds) || parsedRounds < 1 || parsedRounds > 4
    ? "单档轮次须为 1 至 4 的整数"
    : "";

  const fixedError = mode === "fixed" && (!fixedConcurrency.trim() || !Number.isInteger(parsedFixed) || parsedFixed < 1 || parsedFixed > maxConcurrency)
    ? `并发数须为 1 至 ${maxConcurrency} 的整数`
    : "";

  const levels = mode === "step" ? activePreset.levels : Number.isInteger(parsedFixed) && parsedFixed >= 1 ? [parsedFixed] : [];
  const totalRequests = !roundsError && levels.length > 0 ? levels.reduce((acc, lv) => acc + lv * parsedRounds, 0) : null;
  const budgetError = totalRequests != null && totalRequests > maxTotalRequests
    ? `预计总请求 ${totalRequests} 次，超过当前上限 ${maxTotalRequests} 次，请降低并发或轮次`
    : "";

  const effectiveRoundsError = roundsError || (mode === "step" ? budgetError : "");
  const effectiveFixedError = fixedError || (mode === "fixed" ? budgetError : "");
  const hasValidationError = !!(effectiveRoundsError || effectiveFixedError);

  const shownResult = runResult ?? snapshot.data ?? null;
  const isHistorical = !runResult && !!snapshot.data;

  const progressValue = useMemo(() => {
    if (running) {
      const doneStages = runResult?.stages?.length ?? 0;
      const totalStages = mode === "fixed" ? 1 : activePreset.levels.length;
      if (doneStages <= 0 || totalStages <= 0) return null;
      return Math.min(95, Math.round((doneStages / totalStages) * 100));
    }
    if (shownResult) return 100;
    return 0;
  }, [running, runResult, mode, activePreset.levels.length, shownResult]);

  async function handleSubmit() {
    if (running || blockedReason || hasValidationError) return;
    setRunning(true);
    setCancelling(false);
    setSubmitError("");
    setRunNotice("");
    setRunResult(null);
    setLiveJob(null);
    let lastOutput: unknown = null;

    const payloadBytes = Number(payloadKey) as 0 | 65536 | 262144;
    const req: ConcurrencyProbeRequest = {
      mode,
      rounds: parsedRounds,
      payload_bytes: payloadBytes,
      stop_on_degrade: stopOnDegrade,
      ...(mode === "step" ? { levels: activePreset.levels } : { concurrency: parsedFixed }),
      ...(location ? { location } : {}),
      ...(location === "gate" && gateId ? { gate_id: gateId } : {}),
      ...(candidateCode ? { candidate_code: candidateCode } : {}),
    };

    try {
      const resp = await api(endpoint, "POST", req, {
        onJob: (j) => {
          lastOutput = j.output;
          setLiveJob(j);
          const partial = extractConcurrencyResult(j.output);
          if (partial) setRunResult(partial);
        },
      });
      const finalRes = extractConcurrencyResult(resp);
      if (finalRes) setRunResult(finalRes);
      void queryClient.invalidateQueries({ queryKey: ["concurrency-probe", targetKind, role, targetId] });
      onSaved?.();
    } catch (err) {
      if (err instanceof ApiError) {
        const extraBody = (err.extra as { body?: unknown } | undefined)?.body;
        const partial = extractConcurrencyResult(extraBody) ?? extractConcurrencyResult(lastOutput);
        if (partial) setRunResult(partial);
        if (err.code === "job_cancelled") {
          setRunNotice("并发压测已取消，下方保留已完成分档结果。");
        } else {
          setSubmitError(formatConcurrencyProbeError(err.code, err.message, role, location));
        }
      } else {
        setSubmitError(formatConcurrencyProbeError(undefined, err instanceof Error ? err.message : String(err), role, location));
      }
    } finally {
      setRunning(false);
      setCancelling(false);
    }
  }

  async function handleCancel() {
    if (!liveJob?.id || cancelling) return;
    setCancelling(true);
    try {
      await api(`/me/jobs/${encodeURIComponent(liveJob.id)}/cancel`, "POST");
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : String(err));
      setCancelling(false);
    }
  }

  const statusMeta = concurrencyStatusMeta(shownResult?.status);
  const showExitIPs = !(role === "user" && targetKind === "node");
  const visibleIPs = (shownResult?.exit_ips ?? []).map((ip) => formatDisplayIP(ip, masked));
  const ipValue = shownResult?.ip_drift === true
    ? "发现漂移"
    : shownResult?.ip_drift === false
      ? "稳定单一"
      : visibleIPs.length > 0
        ? `${visibleIPs.length} 个 IP`
        : "未知";

  const executionLabel = shownResult
    ? shownResult.location === "gate"
      ? (gateName && shownResult.execution_gate_id === gateId ? gateName : shownResult.execution_gate_id ? `VPS #${shownResult.execution_gate_id}` : "VPS")
      : shownResult.location === "center"
        ? "控制中心"
        : "执行位置未知"
    : null;

  return (
    <Form busy={running} onSubmit={() => void handleSubmit()}>
      {topSlot}
      {infoNotice}
      {blockedReason && <Notice tone="warn">{maskSensitiveText(blockedReason, masked)}</Notice>}
      {runNotice && <Notice tone="warn">{runNotice}</Notice>}

      <FormSection title="并发策略" className="gap-[var(--weir-gap-7)]">
        <FormGrid cols={2} className="gap-y-[var(--weir-gap-7)] sm:gap-y-[var(--weir-gap-9)]">
          <Field label="压测模式" hint={mode === "step" ? "逐级爬坡测试拐点与最大稳定并发" : "固定并发反复压测验证持续稳定性"}>
            <Segmented
              aria-label="并发压测模式"
              value={mode}
              disabled={running}
              onValueChange={(v) => {
                setMode(v);
                setRoundsText(v === "step" ? "1" : "2");
              }}
              options={[["step", "阶梯爬坡"], ["fixed", "固定并发"]] as const}
            />
          </Field>

          {mode === "step" ? (
            <Field label="并发阶梯" hint={`档位 [${activePreset.levels.join(" / ")}] · 上限 ${maxConcurrency} 路 / 总请求 ${maxTotalRequests} 次`}>
              <Segmented
                aria-label="并发阶梯预设"
                value={activePreset.key}
                disabled={running}
                onValueChange={(v) => setPreset(v)}
                options={stepPresets.map((p) => [p.key, p.label] as const)}
              />
            </Field>
          ) : (
            <Field
              label={`并发路数（1–${maxConcurrency}）`}
              error={effectiveFixedError || undefined}
              hint={!effectiveFixedError ? `最多 ${maxConcurrency} 路并发` : undefined}
            >
              <Input
                type="number"
                min={1}
                max={maxConcurrency}
                value={fixedConcurrency}
                onChange={(e) => setFixedConcurrency(e.target.value)}
              />
            </Field>
          )}
        </FormGrid>
      </FormSection>

      <FormSection title="请求参数" className="gap-[var(--weir-gap-7)]">
        <FormGrid cols={2} className="gap-y-[var(--weir-gap-7)] sm:gap-y-[var(--weir-gap-9)]">
          <Field
            label="单档轮次（1–4）"
            error={effectiveRoundsError || undefined}
            hint={!effectiveRoundsError && totalRequests != null ? `预计总请求 ${totalRequests} / 上限 ${maxTotalRequests} 次` : undefined}
          >
            <Input
              type="number"
              min={1}
              max={4}
              value={roundsText}
              onChange={(e) => setRoundsText(e.target.value)}
            />
          </Field>

          <Field label="单次请求载荷" hint="仅发往控制中心受控测试端点，按实际流量校验与统计">
            <Segmented
              aria-label="请求载荷档位"
              value={payloadKey}
              disabled={running}
              onValueChange={setPayloadKey}
              options={payloadOptions}
            />
          </Field>
        </FormGrid>
      </FormSection>

      <SwitchField
        checked={stopOnDegrade}
        onCheckedChange={setStopOnDegrade}
        disabled={running}
        label="性能严重退化时提前停止"
        description="某一档成功率显著下滑或延迟明显飙升时自动终止更高等级，保护出口稳定性。"
      />

      {/* 固定高度任务状态栏：运行与完成之间切换不推动上下布局 */}
      <div className="grid min-h-[72px] content-center gap-2 rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5" role="status" aria-live="polite">
        <Progress
          aria-label="并发压测进度"
          value={progressValue}
          tone={shownResult?.status === "failed" || !!submitError ? "bad" : undefined}
          getAriaValueText={(formatted) =>
            running
              ? maskSensitiveText(liveJob?.step || (formatted ? `进行中 ${formatted}` : "正在执行并发压测"), masked)
              : snapshot.isPending && !shownResult
                ? "正在读取上次压测快照"
                : shownResult
                  ? `${isHistorical ? "上次快照：" : ""}${statusMeta.label}`
                  : "尚未执行并发压测"
          }
        >
          <ProgressLabel className="flex flex-wrap items-center gap-2">
            <span>
              {running
                ? maskSensitiveText(liveJob?.step || "正在执行并发压测…", masked)
                : snapshot.isPending && !shownResult
                  ? "正在读取上次压测快照…"
                  : shownResult
                    ? `${isHistorical ? "上次快照 · " : ""}${statusMeta.label}`
                    : "尚未执行并发压测"}
            </span>
            {candidateLabel && <Badge variant="soft" tone="info">入口 {candidateLabel}</Badge>}
            {!running && shownResult && (
              <Badge variant="soft" tone={statusMeta.tone}>{statusMeta.label}</Badge>
            )}
          </ProgressLabel>
          <ProgressValue>
            {() =>
              running && liveJob?.id ? (
                <Button type="button" size="xs" variant="outline" disabled={cancelling} busy={cancelling} busyText="取消中…" onClick={() => void handleCancel()}>
                  取消压测
                </Button>
              ) : shownResult?.at ? (
                <span className="text-fine text-[var(--weir-ink-3)]">{date(shownResult.at)}{executionLabel ? ` · ${maskSensitiveText(executionLabel, masked)}` : ""}</span>
              ) : null
            }
          </ProgressValue>
        </Progress>
      </div>

      {shownResult?.why && (
        <Notice tone={shownResult.status === "failed" ? "bad" : shownResult.status === "degraded" ? "warn" : "info"}>
          {maskSensitiveText(shownResult.why, masked)}
        </Notice>
      )}
      {shownResult?.stopped_early && shownResult.stop_reason && (
        <Notice tone="warn">已触发早停：{maskSensitiveText(formatStopReason(shownResult.stop_reason), masked)}</Notice>
      )}

      {/* 核心读数：未得出或无效指标显示「未知」，已完成分档但无 ≥90% 稳定档位时显示「无稳定档位」 */}
      <div className={`grid gap-3 ${showExitIPs ? "grid-cols-2 sm:grid-cols-4" : "grid-cols-1 sm:grid-cols-3"}`}>
        {(() => {
          const stableReadout = formatMaxStableConcurrency(shownResult?.max_stable_concurrency);
          return (
            <Readout
              framed
              label="最大稳定并发"
              value={stableReadout.value}
              unit={stableReadout.unit}
            />
          );
        })()}
        <Readout
          framed
          label="峰值总吞吐"
          value={formatByteRate(shownResult?.peak_aggregate_bps && shownResult.peak_aggregate_bps > 0 ? shownResult.peak_aggregate_bps : null)}
        />
        <Readout
          framed
          label="最优延迟 P50"
          value={formatLatencyMs(shownResult?.best_p50_ms)}
        />
        {showExitIPs && (
          <Readout
            framed
            label="出口 IP 稳定性"
            value={ipValue}
            caption={visibleIPs.length > 0 ? visibleIPs.join("、") : undefined}
          />
        )}
      </div>

      <Card className="overflow-hidden p-0">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>并发路数</TableHead>
              <TableHead className="text-right">成功 / 总数</TableHead>
              <TableHead className="text-right">成功率</TableHead>
              <TableHead className="text-right">延迟 P50 / P95 / Max</TableHead>
              <TableHead className="text-right">总吞吐</TableHead>
              <TableHead className="text-right">单连接速率</TableHead>
              <TableHead>异常统计</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {(!shownResult || shownResult.stages.length === 0) ? (
              <TableRow>
                <TableCell colSpan={7} className="text-left text-meta text-[var(--weir-ink-3)]">
                  {running ? "正在等待首个并发档位回执…" : "点击「开始并发压测」后在此逐档显示实测指标"}
                </TableCell>
              </TableRow>
            ) : (
              shownResult.stages.map((st) => {
                const errSummary = formatErrorBreakdown(st.error_breakdown);
                return (
                  <TableRow key={st.concurrency}>
                    <TableCell className="font-[family-name:var(--weir-mono)] font-medium tabular-nums">
                      {st.concurrency} 路
                    </TableCell>
                    <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums">
                      {st.succeeded} / {st.requests}
                    </TableCell>
                    <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums">
                      {formatSuccessRate(st.success_rate)}
                    </TableCell>
                    <TableCell className="text-right font-[family-name:var(--weir-mono)] text-meta tabular-nums whitespace-nowrap">
                      {formatLatencyMs(st.latency_p50_ms)} / {formatLatencyMs(st.latency_p95_ms)} / {formatLatencyMs(st.latency_max_ms)}
                    </TableCell>
                    <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums whitespace-nowrap">
                      {formatByteRate(st.aggregate_bps && st.aggregate_bps > 0 ? st.aggregate_bps : null)}
                    </TableCell>
                    <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums whitespace-nowrap">
                      {formatByteRate(st.per_conn_bps && st.per_conn_bps > 0 ? st.per_conn_bps : null)}
                    </TableCell>
                    <TableCell className="max-w-[220px] break-words text-meta text-[var(--weir-ink-3)]">
                      {errSummary || (st.failed > 0 ? "异常原因未知" : "—")}
                    </TableCell>
                  </TableRow>
                );
              })
            )}
          </TableBody>
        </Table>
      </Card>

      <DialogFooter error={submitError ? maskSensitiveText(submitError, masked) : undefined}>
        {onClose && (
          <Button type="button" variant="ghost" onClick={onClose} disabled={running}>
            关闭
          </Button>
        )}
        <Button type="submit" busy={running} busyText="正在并发压测…" disabled={running || !!blockedReason || hasValidationError}>
          <Gauge aria-hidden />
          {shownResult ? "重新压测" : "开始并发压测"}
        </Button>
      </DialogFooter>
    </Form>
  );
}

export function ConcurrencyProbeDialog({
  targetKind,
  targetId,
  targetName,
  role,
  gates = [],
  candidateCode,
  candidateLabel,
  blockedReason,
  close,
  saved,
}: {
  targetKind: "exit" | "node";
  targetId: number;
  targetName: string;
  role: "admin" | "user";
  gates?: Gate[];
  candidateCode?: string;
  candidateLabel?: string;
  blockedReason?: string;
  close: () => void;
  saved?: () => void;
}) {
  const { masked } = usePrivacy();
  const [busy, setBusy] = useState(false);
  const [executionGateId, setExecutionGateId] = useState(0);

  useConsoleContext({ dialog: { title: "并发压测" } });

  const adminNode = role === "admin" && targetKind === "node";
  const selectedGateName = executionGateId > 0 ? gates.find((g) => g.id === executionGateId)?.name : undefined;

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && close()}>
      <DialogContent size="lg">
        <DialogTitle className="flex flex-wrap items-center gap-2">
          <span className="break-all">并发压测 · {maskSensitiveText(targetName, masked)}</span>
          <Badge variant="soft" tone="neutral">{targetKind === "node" ? "节点" : "落地代理"}</Badge>
          {candidateLabel && <Badge variant="soft" tone="info">优选入口 {candidateLabel}</Badge>}
        </DialogTitle>
        <DialogDescription>
          复用临时内核客户端按阶梯或固定并发向控制中心受控端点发包，测量吞吐拐点、分档延迟与并发稳定性。
        </DialogDescription>
        <ConcurrencyProbePanel
          targetKind={targetKind}
          targetId={targetId}
          targetName={targetName}
          role={role}
          location={adminNode ? (executionGateId > 0 ? "gate" : "center") : targetKind === "node" ? "center" : undefined}
          gateId={adminNode && executionGateId > 0 ? executionGateId : undefined}
          gateName={selectedGateName}
          candidateCode={candidateCode}
          candidateLabel={candidateLabel}
          blockedReason={blockedReason}
          topSlot={adminNode ? <ProbeLocation value={executionGateId} change={setExecutionGateId} disabled={busy} /> : undefined}
          infoNotice={role === "user" && targetKind === "node" ? (
            <Notice tone="info">普通用户节点并发压测固定从控制中心发起；同机节点无法从中心外部实测。</Notice>
          ) : undefined}
          onBusyChange={setBusy}
          onClose={close}
          onSaved={saved}
        />
      </DialogContent>
    </Dialog>
  );
}

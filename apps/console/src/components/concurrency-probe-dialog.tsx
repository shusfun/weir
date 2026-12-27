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
import { field, useConsoleContext } from "../lib/console-context";
import type { Gate } from "../lib/core";
import type { Job } from "../lib/jobs";
import { date } from "../lib/models";
import { formatDisplayIP, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { useQuery } from "../lib/query";
import {
  DEFAULT_THROUGHPUT_CONNS,
  DEFAULT_THROUGHPUT_MIB,
  MAX_THROUGHPUT_CONNS,
  MAX_THROUGHPUT_MIB,
  MIN_THROUGHPUT_CONNS,
  MIN_THROUGHPUT_MIB,
  adminStepPresets,
  buildConcurrencyProbeRequest,
  byteBudgetText,
  concurrencyStatusMeta,
  extractConcurrencyResult,
  formatConcurrencyProbeError,
  formatErrorBreakdown,
  formatExecutionLocation,
  formatLatencyMs,
  formatMaxStableConcurrency,
  formatPeakRate,
  formatStopReason,
  formatSuccessRate,
  probeStageOptions,
  stageCopy,
  throughputSummary,
  userStepPresets,
  validateThroughputParams,
  type ConcurrencyProbeResult,
  type ProbeLocationMode,
  type ProbeStage,
  type StepPresetKey,
} from "../lib/concurrency-probe";
import { formatByteRate } from "../lib/format-rate";
import { ProbeLocation } from "./probe-location";

export interface ConcurrencyProbePanelProps {
  targetKind: "exit" | "node";
  targetId: number;
  targetName: string;
  role: "admin" | "user";
  location?: ProbeLocationMode;
  gateId?: number;
  gateName?: string;
  gates?: Gate[];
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
  gates,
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

  const [stage, setStage] = useState<ProbeStage>("both");
  const [mode, setMode] = useState<"step" | "fixed">("step");
  const [preset, setPreset] = useState<StepPresetKey>("standard");
  const [fixedConcurrency, setFixedConcurrency] = useState("4");
  const [roundsText, setRoundsText] = useState("1");
  const [stopOnDegrade, setStopOnDegrade] = useState(true);
  const [throughputConnsText, setThroughputConnsText] = useState(String(DEFAULT_THROUGHPUT_CONNS));
  const [throughputMiBText, setThroughputMiBText] = useState(String(DEFAULT_THROUGHPUT_MIB));

  const [running, setRunning] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [liveJob, setLiveJob] = useState<Job | null>(null);
  const [runResult, setRunResult] = useState<ConcurrencyProbeResult | null>(null);
  const [submitError, setSubmitError] = useState("");
  const [runNotice, setRunNotice] = useState("");

  const runsConcurrency = stage === "both" || stage === "concurrency";
  const runsThroughput = stage === "both" || stage === "throughput";
  const copy = stageCopy(stage);

  const activePreset = stepPresets.find((p) => p.key === preset) ?? stepPresets[1] ?? stepPresets[0];
  const parsedRounds = Number(roundsText.trim());
  const parsedFixed = Number(fixedConcurrency.trim());
  const parsedThroughputConns = Number(throughputConnsText.trim());
  const parsedThroughputMiB = Number(throughputMiBText.trim());

  const roundsError = !roundsText.trim() || !Number.isInteger(parsedRounds) || parsedRounds < 1 || parsedRounds > 4
    ? "单档轮次须为 1 至 4 的整数"
    : "";

  const fixedError = mode === "fixed" && (!fixedConcurrency.trim() || !Number.isInteger(parsedFixed) || parsedFixed < 1 || parsedFixed > maxConcurrency)
    ? `并发数须为 1 至 ${maxConcurrency} 的整数`
    : "";

  const levels = mode === "step" ? activePreset.levels : Number.isInteger(parsedFixed) && parsedFixed >= 1 ? [parsedFixed] : [];
  const totalRequests = !roundsError && levels.length > 0 ? levels.reduce((acc, lv) => acc + lv * parsedRounds, 0) : null;
  const concurrencyBudgetError = totalRequests != null && totalRequests > maxTotalRequests
    ? `预计总请求 ${totalRequests} 次，超过当前上限 ${maxTotalRequests} 次，请降低并发或轮次`
    : "";

  const effectiveRoundsError = runsConcurrency ? (roundsError || (mode === "step" ? concurrencyBudgetError : "")) : "";
  const effectiveFixedError = runsConcurrency ? (fixedError || (mode === "fixed" ? concurrencyBudgetError : "")) : "";
  const throughputValidation = validateThroughputParams(
    throughputConnsText.trim() ? parsedThroughputConns : Number.NaN,
    throughputMiBText.trim() ? parsedThroughputMiB : Number.NaN,
  );
  const hasValidationError =
    (runsConcurrency && !!(effectiveRoundsError || effectiveFixedError)) ||
    (runsThroughput && !throughputValidation.ok);

  useConsoleContext({
    form: [
      field("stage", "测试内容", stage),
      ...(runsConcurrency
        ? [
            field("mode", "压测模式", mode),
            field("levels", "并发阶梯", mode === "step" ? activePreset.levels.join(",") : String(parsedFixed)),
            field("rounds", "单档轮次", roundsText),
            field("stop_on_degrade", "性能退化时早停", stopOnDegrade),
          ]
        : []),
      ...(runsThroughput
        ? [
            field("throughput_conns", "长连接数", throughputConnsText),
            field("throughput_bytes", "单连接下载量（MiB）", throughputMiBText),
            field("byte_budget", "硬预算（MiB）", 20),
          ]
        : []),
    ],
  });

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

  const adminGatesQuery = useQuery({
    queryKey: ["gates"],
    queryFn: async () => (await api("/admin/gates")).items as Gate[],
    enabled: role === "admin",
  });
  const knownGates = adminGatesQuery.data?.length ? adminGatesQuery.data : gates;

  const shownResult = runResult ?? snapshot.data ?? null;
  const isHistorical = !runResult && !!snapshot.data;

  const progressValue = useMemo(() => {
    if (running) {
      const doneStages = (runsConcurrency ? (runResult?.stages?.length ?? 0) : 0) + (runsThroughput && runResult?.throughput ? 1 : 0);
      const totalStages = (runsConcurrency ? (mode === "fixed" ? 1 : activePreset.levels.length) : 0) + (runsThroughput ? 1 : 0);
      if (doneStages <= 0 || totalStages <= 0) return null;
      return Math.min(95, Math.round((doneStages / totalStages) * 100));
    }
    if (shownResult) return 100;
    return 0;
  }, [running, runResult, runsConcurrency, runsThroughput, mode, activePreset.levels.length, shownResult]);

  async function handleSubmit() {
    if (running || blockedReason || hasValidationError) return;
    setRunning(true);
    setCancelling(false);
    setSubmitError("");
    setRunNotice("");
    setRunResult(null);
    setLiveJob(null);
    let lastOutput: unknown = null;

    const req = buildConcurrencyProbeRequest({
      stage,
      mode,
      levels: mode === "step" ? activePreset.levels : undefined,
      concurrency: mode === "fixed" ? parsedFixed : undefined,
      rounds: parsedRounds,
      stopOnDegrade,
      throughputConns: parsedThroughputConns,
      throughputMiB: parsedThroughputMiB,
      location: location ?? "auto",
      gateId,
      candidateCode,
    });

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

  const executionLabel = formatExecutionLocation(shownResult, {
    gateName,
    gateId,
    gates: knownGates,
  });
  const stableReadout = formatMaxStableConcurrency(shownResult?.max_stable_concurrency, shownResult?.center_bottleneck);
  const tpSummary = throughputSummary(shownResult?.throughput);
  const budgetLine = byteBudgetText(shownResult?.byte_budget_used, shownResult?.byte_budget_limit);

  return (
    <Form busy={running} onSubmit={() => void handleSubmit()}>
      {topSlot}
      {infoNotice}
      {blockedReason && <Notice tone="warn">{maskSensitiveText(blockedReason, masked)}</Notice>}
      {runNotice && <Notice tone="warn">{runNotice}</Notice>}

      <Field
          label="测试内容"
          hint={
            stage === "both"
              ? "并发段仅做 0 负载回显测稳定性；吞吐段从白名单 CDN 下载测带宽"
              : stage === "concurrency"
                ? "仅执行 0 负载并发阶梯，不消耗吞吐流量预算"
                : "仅从白名单 CDN 下载测吞吐，跳过并发阶梯"
          }
        >
          <Segmented
            aria-label="测试内容"
            value={stage}
            disabled={running}
            onValueChange={setStage}
            options={probeStageOptions}
          />
        </Field>

      {runsConcurrency && (
        <>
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
                    disabled={running}
                    onChange={(e) => setFixedConcurrency(e.target.value)}
                  />
                </Field>
              )}
            </FormGrid>
          </FormSection>

          <FormSection title="请求参数" className="gap-[var(--weir-gap-7)]">
            <Field
              label="单档轮次（1–4）"
              error={effectiveRoundsError || undefined}
              hint={!effectiveRoundsError && totalRequests != null ? `预计总请求 ${totalRequests} / 上限 ${maxTotalRequests} 次（固定 0 负载回显）` : undefined}
            >
              <Input
                type="number"
                min={1}
                max={4}
                value={roundsText}
                disabled={running}
                onChange={(e) => setRoundsText(e.target.value)}
              />
            </Field>
          </FormSection>

          <SwitchField
            checked={stopOnDegrade}
            onCheckedChange={setStopOnDegrade}
            disabled={running}
            label="性能严重退化时提前停止"
            description="某一档成功率显著下滑或延迟明显飙升时自动终止更高等级，保护出口稳定性。"
          />
        </>
      )}

      {runsThroughput && (
        <FormSection title="吞吐参数" className="gap-[var(--weir-gap-7)]">
          <FormGrid cols={2} className="gap-y-[var(--weir-gap-7)] sm:gap-y-[var(--weir-gap-9)]">
            <Field
              label={`长连接数（${MIN_THROUGHPUT_CONNS}–${MAX_THROUGHPUT_CONNS}）`}
              error={throughputValidation.connsError || undefined}
              hint={!throughputValidation.connsError ? "同时向白名单 CDN 下载的长连接数" : undefined}
            >
              <Input
                type="number"
                min={MIN_THROUGHPUT_CONNS}
                max={MAX_THROUGHPUT_CONNS}
                step={1}
                value={throughputConnsText}
                disabled={running}
                onChange={(e) => setThroughputConnsText(e.target.value)}
              />
            </Field>
            <Field
              label={`单连接下载量（${MIN_THROUGHPUT_MIB}–${MAX_THROUGHPUT_MIB} MiB）`}
              error={throughputValidation.sizeError || throughputValidation.budgetError || undefined}
              hint={!throughputValidation.sizeError && !throughputValidation.budgetError ? "单条长连接的目标下载量" : undefined}
            >
              <Input
                type="number"
                min={MIN_THROUGHPUT_MIB}
                max={MAX_THROUGHPUT_MIB}
                step={1}
                value={throughputMiBText}
                disabled={running}
                onChange={(e) => setThroughputMiBText(e.target.value)}
              />
            </Field>
          </FormGrid>
          <div className={`min-h-[21px] text-meta text-[var(--weir-ink-3)]`}>
            {throughputValidation.estimatedMiB != null
              ? `本次最多消耗约 ${throughputValidation.estimatedMiB} MiB 出口流量（硬预算 20 MiB）`
              : "本次最多消耗约 未知 出口流量（硬预算 20 MiB）"}
          </div>
        </FormSection>
      )}

      {/* 固定高度任务状态栏：运行与完成之间切换不推动上下布局 */}
      <div className="grid min-h-[72px] content-center gap-2 rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5" role="status" aria-live="polite">
        <Progress
          aria-label="并发压测进度"
          value={progressValue}
          tone={shownResult?.status === "failed" || !!submitError ? "bad" : undefined}
          getAriaValueText={(formatted) =>
            running
              ? maskSensitiveText(liveJob?.step || (formatted ? `进行中 ${formatted}` : copy.busy.replace(/…$/, "")), masked)
              : snapshot.isPending && !shownResult
                ? "正在读取上次压测快照"
                : shownResult
                  ? `${isHistorical ? "上次快照：" : ""}${statusMeta.label}`
                  : copy.empty
          }
        >
          <ProgressLabel className="flex flex-wrap items-center gap-2">
            <span>
              {running
                ? maskSensitiveText(liveJob?.step || copy.busy, masked)
                : snapshot.isPending && !shownResult
                  ? "正在读取上次压测快照…"
                  : shownResult
                    ? `${isHistorical ? "上次快照 · " : ""}${statusMeta.label}`
                    : copy.empty}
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

      {shownResult?.center_bottleneck && (
        <Notice tone="warn">
          结果受中心带宽限制，不能代表出口真实能力：{maskSensitiveText(shownResult.bottleneck_reason?.trim() || "原因未知", masked)}
        </Notice>
      )}
      {shownResult?.why && (
        <Notice tone={shownResult.status === "failed" ? "bad" : shownResult.status === "degraded" ? "warn" : "info"}>
          {maskSensitiveText(shownResult.why, masked)}
        </Notice>
      )}
      {shownResult?.stopped_early && shownResult.stop_reason && (
        <Notice tone="warn">已触发早停：{maskSensitiveText(formatStopReason(shownResult.stop_reason), masked)}</Notice>
      )}

      {/* 核心读数：未得出、无效或受中心带宽限制时显示「未知」，已完成分档但无 ≥90% 稳定档位时显示「无稳定档位」 */}
      <div className={`grid gap-3 ${showExitIPs ? "grid-cols-2 sm:grid-cols-4" : "grid-cols-1 sm:grid-cols-3"}`}>
        <Readout
          label="最大稳定并发"
          value={stableReadout.value}
          unit={stableReadout.unit}
        />
        <Readout
          label="峰值总吞吐"
          value={formatPeakRate(shownResult)}
        />
        <Readout
          label="最优延迟 P50"
          value={formatLatencyMs(shownResult?.best_p50_ms)}
        />
        {showExitIPs && (
          <Readout
            label="出口 IP 稳定性"
            value={ipValue}
            className={
              shownResult?.ip_drift === true
                ? "[&_.weir-readout-value]:font-sans [&_.weir-readout-value]:text-headline [&_.weir-readout-value]:leading-[var(--weir-leading-headline)] [&_.weir-readout-value]:font-medium [&_.weir-readout-value]:tracking-normal [&_.weir-readout-value]:text-[var(--weir-warn-ink)]"
                : shownResult?.ip_drift === false
                  ? "[&_.weir-readout-value]:font-sans [&_.weir-readout-value]:text-headline [&_.weir-readout-value]:leading-[var(--weir-leading-headline)] [&_.weir-readout-value]:font-medium [&_.weir-readout-value]:tracking-normal [&_.weir-readout-value]:text-[var(--weir-ok-ink)]"
                  : "[&_.weir-readout-value]:font-sans [&_.weir-readout-value]:text-headline [&_.weir-readout-value]:leading-[var(--weir-leading-headline)] [&_.weir-readout-value]:font-medium [&_.weir-readout-value]:tracking-normal"
            }
            caption={visibleIPs.length > 0 ? visibleIPs.join("、") : undefined}
          />
        )}
      </div>

      {/* 固定高度吞吐段区块：未测吞吐时显式占位，避免结果切换时跳动 */}
      <div
        className="grid min-h-[89px] content-start gap-2 rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5"
        aria-label="吞吐段结果"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-meta font-medium text-[var(--weir-ink-1)]">吞吐段</span>
            {tpSummary ? (
              <>
                <Badge variant="soft" tone={tpSummary.statusTone}>{tpSummary.statusLabel}</Badge>
                <Badge variant="soft" tone="neutral">CDN {tpSummary.cdnLabel}</Badge>
                {tpSummary.truncated && tpSummary.truncatedText && (
                  <Badge variant="soft" tone="warn">{tpSummary.truncatedText}</Badge>
                )}
              </>
            ) : null}
          </div>
          <span className="font-[family-name:var(--weir-mono)] text-fine tabular-nums text-[var(--weir-ink-3)]">
            {budgetLine}
          </span>
        </div>
        {tpSummary ? (
          <>
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-5">
              <div className="min-w-0">
                <div className="text-fine text-[var(--weir-ink-3)]">聚合速率</div>
                <div className="font-[family-name:var(--weir-mono)] text-meta font-medium tabular-nums text-[var(--weir-ink-1)]">{tpSummary.aggregateRate}</div>
              </div>
              <div className="min-w-0">
                <div className="text-fine text-[var(--weir-ink-3)]">单连接速率</div>
                <div className="font-[family-name:var(--weir-mono)] text-meta font-medium tabular-nums text-[var(--weir-ink-1)]">{tpSummary.perConnRate}</div>
              </div>
              <div className="min-w-0">
                <div className="text-fine text-[var(--weir-ink-3)]">连接数</div>
                <div className="font-[family-name:var(--weir-mono)] text-meta tabular-nums text-[var(--weir-ink-1)]">{tpSummary.connectionsText}</div>
              </div>
              <div className="min-w-0">
                <div className="text-fine text-[var(--weir-ink-3)]">下载字节</div>
                <div className="font-[family-name:var(--weir-mono)] text-meta tabular-nums text-[var(--weir-ink-1)]">{tpSummary.totalBytesText}</div>
              </div>
              <div className="min-w-0">
                <div className="text-fine text-[var(--weir-ink-3)]">耗时</div>
                <div className="font-[family-name:var(--weir-mono)] text-meta tabular-nums text-[var(--weir-ink-1)]">{tpSummary.durationText}</div>
              </div>
            </div>
            {tpSummary.why && (
              <div className="break-words text-meta text-[var(--weir-ink-3)]">
                {maskSensitiveText(tpSummary.why, masked)}
              </div>
            )}
          </>
        ) : (
          <div className="text-meta text-[var(--weir-ink-3)]">
            {running && runsThroughput ? "正在等待吞吐段回执…" : "本次未测吞吐"}
          </div>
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
                  {running ? "正在等待首个并发档位回执…" : `点击「${copy.start}」后在此逐档显示实测指标`}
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
        <Button type="submit" busy={running} busyText={copy.busy} disabled={running || !!blockedReason || hasValidationError}>
          <Gauge aria-hidden />
          {shownResult ? "重新压测" : copy.start}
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
  const [locationMode, setLocationMode] = useState<ProbeLocationMode>("auto");
  const [executionGateId, setExecutionGateId] = useState(0);

  const isAdmin = role === "admin";
  const userNode = role === "user" && targetKind === "node";
  const effectiveLocation: ProbeLocationMode = userNode ? "center" : isAdmin ? locationMode : "auto";
  const effectiveGateId = isAdmin && locationMode === "gate" && executionGateId > 0 ? executionGateId : undefined;
  const selectedGateName = effectiveGateId ? gates.find((g) => g.id === effectiveGateId)?.name : undefined;

  useConsoleContext({
    dialog: { title: "并发压测" },
    form: isAdmin
      ? [
          field("location", "测试位置", locationMode),
          ...(locationMode === "gate" ? [field("gate_id", "指定 VPS ID", executionGateId)] : []),
        ]
      : undefined,
  });

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && close()}>
      <DialogContent size="lg">
        <DialogTitle className="flex flex-wrap items-center gap-2">
          <span className="break-all">并发压测 · {maskSensitiveText(targetName, masked)}</span>
          <Badge variant="soft" tone="neutral">{targetKind === "node" ? "节点" : "落地代理"}</Badge>
          {candidateLabel && <Badge variant="soft" tone="info">优选入口 {candidateLabel}</Badge>}
        </DialogTitle>
        <DialogDescription>
          复用临时内核客户端执行 0 负载并发阶梯与白名单 CDN 吞吐测试，测量并发稳定性、延迟拐点与真实下载带宽。
        </DialogDescription>
        <ConcurrencyProbePanel
          targetKind={targetKind}
          targetId={targetId}
          targetName={targetName}
          role={role}
          location={effectiveLocation}
          gateId={effectiveGateId}
          gateName={selectedGateName}
          gates={gates}
          candidateCode={candidateCode}
          candidateLabel={candidateLabel}
          blockedReason={blockedReason}
          topSlot={isAdmin ? (
            <ProbeLocation
              allowAuto
              mode={locationMode}
              value={executionGateId}
              change={setExecutionGateId}
              onModeChange={(nextMode, nextGateId) => {
                setLocationMode(nextMode);
                setExecutionGateId(nextGateId);
              }}
              disabled={busy}
            />
          ) : undefined}
          infoNotice={userNode ? (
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

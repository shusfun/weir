import { useMemo, useState } from "react";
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
  Notice,
  Progress,
  ProgressLabel,
  ProgressValue,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@weir/ui";
import { Activity, RotateCcw } from "lucide-react";
import { api, ApiError } from "../api";
import { useConsoleContext } from "../lib/console-context";
import type { Job } from "../lib/jobs";
import { formatDisplayIP, maskSensitiveText, usePrivacy } from "../lib/privacy";
import {
  batchItemStatusMeta,
  extractJobBody,
  formatLatencyMs,
  formatRateBps,
  type BatchExitProbeItem,
  type BatchExitProbeOutput,
  type BatchNodeProbeItem,
  type BatchNodeProbeOutput,
} from "../lib/concurrency-probe";
import { ProbeLocation } from "./probe-location";

export interface BatchProbeDialogProps {
  kind: "exit" | "node";
  role: "admin" | "user";
  selectedIds?: number[];
  selectedCount?: number;
  gates?: { id: number; name: string; online?: boolean; status?: string }[];
  close: () => void;
  onFinished?: () => void;
}

const tcpUdpLabel = (v?: string) => (v === "passed" ? "通过" : v === "failed" ? "失败" : v === "not_applicable" ? "不适用" : "未知");

export function BatchProbeDialog({
  kind,
  role,
  selectedIds,
  selectedCount,
  gates = [],
  close,
  onFinished,
}: BatchProbeDialogProps) {
  const queryClient = useQueryClient();
  const { masked } = usePrivacy();

  useConsoleContext({ dialog: { title: kind === "exit" ? "批量实测代理" : "批量实测节点" } });

  const initialHasSelection = !!selectedIds && selectedIds.length > 0;
  const [scope, setScope] = useState<"selected" | "all">(initialHasSelection ? "selected" : "all");
  const [exitWhere, setExitWhere] = useState<string>("auto");
  const [nodeGateId, setNodeGateId] = useState<number>(0);

  const concurrencyOptions = useMemo(() => {
    if (kind === "exit") {
      return role === "admin"
        ? ([["2", "2 并发"], ["3", "3 并发"], ["6", "6 并发"]] as const)
        : ([["1", "1 并发"], ["2", "2 并发"], ["3", "3 并发"]] as const);
    }
    return role === "admin"
      ? ([["2", "2 并发"], ["4", "4 并发"]] as const)
      : ([["1", "1 并发"], ["2", "2 并发"]] as const);
  }, [kind, role]);

  const [concurrency, setConcurrency] = useState<string>(kind === "exit" && role === "admin" ? "3" : "2");
  const [running, setRunning] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [liveJob, setLiveJob] = useState<Job | null>(null);
  const [output, setOutput] = useState<BatchExitProbeOutput | BatchNodeProbeOutput | null>(null);
  const [submitError, setSubmitError] = useState("");
  const [noticeText, setNoticeText] = useState("");

  const activeGates = gates.filter((g) => (g.status ? g.status === "active" : true));
  const selectedExitGate = exitWhere !== "auto" && exitWhere !== "center"
    ? activeGates.find((g) => String(g.id) === exitWhere)
    : undefined;

  const prefix = role === "admin" ? "/admin" : "/me";
  const endpoint = `${prefix}/${kind === "exit" ? "exits" : "nodes"}/batch-probe`;

  const invalidateAfter = () => {
    if (kind === "exit") {
      void queryClient.invalidateQueries({ queryKey: ["exits"] });
      void queryClient.invalidateQueries({ queryKey: ["nodes"] });
      void queryClient.invalidateQueries({ queryKey: ["gates"] });
    } else {
      void queryClient.invalidateQueries({ queryKey: ["nodes"] });
      void queryClient.invalidateQueries({ queryKey: ["my-node-catalog"] });
      void queryClient.invalidateQueries({ queryKey: ["gates"] });
    }
  };

  async function runBatch(overrideIds?: number[]) {
    if (running) return;
    setRunning(true);
    setCancelling(false);
    setSubmitError("");
    setNoticeText("");
    setLiveJob(null);
    setOutput(null);
    let lastJob: Job | null = null;

    const targetIds = overrideIds ?? (scope === "selected" && initialHasSelection ? selectedIds : undefined);
    const concNum = Number(concurrency) || 2;
    const body: Record<string, unknown> = {
      concurrency: concNum,
    };

    if (kind === "exit") {
      if (targetIds && targetIds.length > 0) body.exit_ids = targetIds;
      if (exitWhere === "auto") {
        body.location = "auto";
      } else if (exitWhere === "center") {
        body.location = "center";
      } else {
        body.location = "gate";
        body.gate_id = Number(exitWhere);
      }
    } else {
      if (targetIds && targetIds.length > 0) body.node_ids = targetIds;
      if (role === "admin" && nodeGateId > 0) body.gate_id = nodeGateId;
    }

    try {
      const res = await api(endpoint, "POST", body, {
        onJob: (j) => {
          lastJob = j;
          setLiveJob(j);
          const partial = extractJobBody<BatchExitProbeOutput | BatchNodeProbeOutput>(j);
          if (partial && Array.isArray(partial.items)) setOutput(partial);
        },
      });
      const finalOut = extractJobBody<BatchExitProbeOutput | BatchNodeProbeOutput>(lastJob, res);
      if (finalOut && Array.isArray(finalOut.items)) setOutput(finalOut);
      invalidateAfter();
      onFinished?.();
    } catch (err) {
      if (err instanceof ApiError) {
        const extraBody = (err.extra as { body?: unknown } | undefined)?.body;
        const partial = extractJobBody<BatchExitProbeOutput | BatchNodeProbeOutput>(lastJob, extraBody);
        if (partial && Array.isArray(partial.items)) setOutput(partial);
        if (err.code === "job_cancelled") {
          setNoticeText("批量实测已取消，下方保留已完成的实测明细。");
        } else {
          setSubmitError(err.message);
        }
      } else {
        setSubmitError(err instanceof Error ? err.message : String(err));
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

  const total = output?.total ?? 0;
  const done = output?.done ?? 0;
  const passed = output?.passed ?? 0;
  const failed = output?.failed ?? 0;
  const skipped = output?.skipped ?? 0;

  const progressValue = running
    ? (total > 0 ? Math.min(99, Math.round((done / total) * 100)) : null)
    : output && total > 0
      ? 100
      : 0;

  const failedIds = useMemo(() => {
    if (!output?.items) return [];
    if (kind === "exit") {
      return (output.items as BatchExitProbeItem[]).filter((i) => i.status === "failed").map((i) => i.exit_id);
    }
    return (output.items as BatchNodeProbeItem[]).filter((i) => i.status === "failed").map((i) => i.node_id);
  }, [output, kind]);

  const targetTitle = kind === "exit" ? "落地代理" : "节点";
  const countLabel = selectedCount ?? selectedIds?.length ?? 0;

  return (
    <Dialog open onOpenChange={(open) => !open && !running && close()}>
      <DialogContent size="lg">
        <DialogTitle className="flex flex-wrap items-center gap-2">
          <span>批量实测{targetTitle}</span>
          <Badge variant="soft" tone="neutral">{scope === "selected" && initialHasSelection ? `已选 ${countLabel} 项` : `全部可测${targetTitle}`}</Badge>
        </DialogTitle>
        <DialogDescription>
          按受控并发巡检多个{targetTitle}的真实连通与速率；已锁定单源入口或同机不可直测对象会自动跳过并写明原因。
        </DialogDescription>

        <Form busy={running} onSubmit={() => void runBatch()}>
          {noticeText && <Notice tone="warn">{noticeText}</Notice>}

          {initialHasSelection && (
            <Field label="实测范围">
              <Segmented
                aria-label="批量实测范围"
                value={scope}
                disabled={running}
                onValueChange={setScope}
                options={[
                  ["selected", `仅已选（${countLabel}）`],
                  ["all", `全部可测${targetTitle}`],
                ] as const}
              />
            </Field>
          )}

          {kind === "exit" ? (
            <Field
              label="测试发起位置"
              hint="选择「按绑定自动」时，锁定单源入口的出口由其绑定 VPS 实测，其余由控制中心发起。"
            >
              <Select value={exitWhere} onValueChange={(v) => setExitWhere(String(v))} disabled={running}>
                <SelectTrigger>
                  <SelectValue>
                    {exitWhere === "auto"
                      ? "按绑定自动选择"
                      : exitWhere === "center"
                        ? "全部由控制中心发起"
                        : selectedExitGate?.name ?? `VPS #${exitWhere}`}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="auto">按绑定自动选择</SelectItem>
                  <SelectItem value="center">全部由控制中心发起</SelectItem>
                  {activeGates.map((g) => (
                    <SelectItem key={g.id} value={String(g.id)} disabled={g.online === false}>
                      {g.name}{g.online === false ? "（离线）" : ""}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          ) : role === "admin" ? (
            <ProbeLocation value={nodeGateId} change={setNodeGateId} disabled={running} />
          ) : (
            <Notice tone="info">普通用户批量实测固定从控制中心发起；同机部署节点会自动标记跳过并注明原因。</Notice>
          )}

          <Field label="巡检并发数" hint="同时实测的对象数量；系统仍按角色配额独立限制与记账">
            <Segmented
              aria-label="批量实测并发数"
              value={concurrency}
              disabled={running}
              onValueChange={setConcurrency}
              options={concurrencyOptions}
            />
          </Field>

          {/* 固定高度进度摘要栏：避免状态变化引起布局抖动 */}
          <div className="grid min-h-[76px] content-center gap-2 rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5" role="status" aria-live="polite">
            <Progress value={progressValue} tone={submitError ? "bad" : undefined}>
              <ProgressLabel className="flex flex-wrap items-center gap-2">
                <span>
                  {running
                    ? maskSensitiveText(liveJob?.step || "正在并发巡检…", masked)
                    : output
                      ? `完成 ${done} / ${total}`
                      : "准备就绪"}
                </span>
                {output && (
                  <span className="flex flex-wrap items-center gap-1.5 text-fine">
                    <Badge variant="soft" tone="ok">通过 {passed}</Badge>
                    <Badge variant="soft" tone={failed > 0 ? "bad" : "neutral"}>失败 {failed}</Badge>
                    {skipped > 0 && <Badge variant="soft" tone="warn">跳过 {skipped}</Badge>}
                  </span>
                )}
              </ProgressLabel>
              <ProgressValue>
                {() =>
                  running && liveJob?.id ? (
                    <Button type="button" size="xs" variant="outline" disabled={cancelling} busy={cancelling} busyText="取消中…" onClick={() => void handleCancel()}>
                      取消巡检
                    </Button>
                  ) : (
                    <span className="tabular-nums text-fine text-[var(--weir-ink-3)]">
                      {total > 0 ? `${done} / ${total}` : "等待开始"}
                    </span>
                  )
                }
              </ProgressValue>
            </Progress>
          </div>

          <Card className="overflow-hidden p-0">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{targetTitle}</TableHead>
                  <TableHead>执行位置</TableHead>
                  <TableHead>状态</TableHead>
                  {kind === "node" && <TableHead>TCP / UDP</TableHead>}
                  <TableHead className="text-right">延迟</TableHead>
                  <TableHead className="text-right">速率</TableHead>
                  {kind === "exit" && <TableHead>出口 IP</TableHead>}
                  <TableHead>说明</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {!output || output.items.length === 0 ? (
                <TableRow>
                    <TableCell colSpan={7} className="text-left text-meta text-[var(--weir-ink-3)]">
                      {running ? "正在派发并收集实测回执…" : `点击「开始批量实测」后实时刷新每条${targetTitle}结果`}
                    </TableCell>
                  </TableRow>
                ) : kind === "exit" ? (
                  (output.items as BatchExitProbeItem[]).map((item) => {
                    const meta = batchItemStatusMeta(item.status);
                    const where = item.location === "gate"
                      ? maskSensitiveText(item.gate_name || (item.gate_id ? `VPS #${item.gate_id}` : "VPS"), masked)
                      : item.location === "center"
                        ? "控制中心"
                        : "未知";
                    const ipText = item.exit_ip ? formatDisplayIP(item.exit_ip, masked) : "未知";
                    return (
                      <TableRow key={item.exit_id}>
                        <TableCell className="font-medium break-words">{maskSensitiveText(item.name, masked)}</TableCell>
                        <TableCell className="whitespace-nowrap text-meta text-[var(--weir-ink-2)]">{where}</TableCell>
                        <TableCell className="whitespace-nowrap"><Badge variant="soft" tone={meta.tone}>{meta.label}</Badge></TableCell>
                        <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums whitespace-nowrap">
                          {formatLatencyMs(item.latency_ms)}
                        </TableCell>
                        <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums whitespace-nowrap">
                          {formatRateBps(item.rate_bps)}
                        </TableCell>
                        <TableCell className="font-[family-name:var(--weir-mono)] text-meta">{ipText}</TableCell>
                        <TableCell className="max-w-[220px] break-words text-meta text-[var(--weir-ink-3)]">
                          {item.why ? maskSensitiveText(item.why, masked) : "—"}
                        </TableCell>
                      </TableRow>
                    );
                  })
                ) : (
                  (output.items as BatchNodeProbeItem[]).map((item) => {
                    const meta = batchItemStatusMeta(item.status);
                    const where = item.location === "gate"
                      ? maskSensitiveText(item.gate_name || (item.gate_id ? `VPS #${item.gate_id}` : "VPS"), masked)
                      : item.location === "center"
                        ? "控制中心"
                        : "未知";
                    return (
                      <TableRow key={item.node_id}>
                        <TableCell className="font-medium break-words">{maskSensitiveText(item.name, masked)}</TableCell>
                        <TableCell className="whitespace-nowrap text-meta text-[var(--weir-ink-2)]">{where}</TableCell>
                        <TableCell className="whitespace-nowrap"><Badge variant="soft" tone={meta.tone}>{meta.label}</Badge></TableCell>
                        <TableCell className="text-meta whitespace-nowrap">
                          TCP {tcpUdpLabel(item.tcp_status)} · UDP {tcpUdpLabel(item.udp_status)}
                        </TableCell>
                        <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums whitespace-nowrap">
                          {formatLatencyMs(item.latency_ms)}
                        </TableCell>
                        <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums whitespace-nowrap">
                          {formatRateBps(item.probe_bps)}
                        </TableCell>
                        <TableCell className="max-w-[220px] break-words text-meta text-[var(--weir-ink-3)]">
                          {item.why ? maskSensitiveText(item.why, masked) : "—"}
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </Card>

          <DialogFooter error={submitError || undefined}>
            <Button type="button" variant="ghost" onClick={close} disabled={running}>
              关闭
            </Button>
            {!running && failedIds.length > 0 && (
              <Button type="button" variant="outline" onClick={() => void runBatch(failedIds)}>
                <RotateCcw aria-hidden />
                仅重测失败项（{failedIds.length}）
              </Button>
            )}
            <Button type="submit" busy={running} busyText="批量实测进行中…" disabled={running}>
              <Activity aria-hidden />
              {output ? "重新批量实测" : "开始批量实测"}
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

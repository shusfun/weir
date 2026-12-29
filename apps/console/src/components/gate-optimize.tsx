// VPS 一键网络优化、基准体检、白天 vs 晚高峰对比与场景顾问（角色标签/建议条）。
// 所有 /admin/ 调用受调用方 isAdmin 与 !scout 约束；接口缺失或报错时诚实显示「未知」或就近提示，不假装正常或 0。
import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  Badge,
  Button,
  Card,
  Collapsible,
  InsightBanner,
  Notice,
  Readout,
  SectionHeader,
  Segmented,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  useConfirm,
} from "@weir/ui";
import { api } from "../api";
import { useQuery } from "../lib/query";
import { formatMbps } from "../lib/format-rate";
import { relativeTime, type Gate } from "../lib/core";
import {
  advisorRoleMeta,
  findAdvisorForGate,
  formatGateEligibility,
  formatPeakCompareRow,
  formatPurityRisk,
  formatRouteLabel,
  formatRttMs,
  isNetworkFullyOptimized,
  type AdvisorAdvice,
  type AdvisorAsset,
  type BenchmarkResult,
  type GateHealthEx,
  type OptimizeNetworkResult,
  type PeakCompareResult,
  type ScenarioAdvisorResponse,
} from "../lib/gate-insights";

/** 全局拉取一次场景顾问数据；接口失败时静默返回 null（不弹窗、不展示错误也不伪造角色）。 */
export function useScenarioAdvisor(enabled: boolean) {
  return useQuery<ScenarioAdvisorResponse | null>({
    queryKey: ["scenario-advisor", "global"],
    enabled,
    retry: false,
    refetchInterval: false,
    staleTime: 60_000,
    queryFn: async () => {
      try {
        return (await api("/admin/scenario/advisor")) as ScenarioAdvisorResponse;
      } catch {
        return null;
      }
    },
  });
}

export function GateRoleBadges({
  asset,
  compact = false,
}: {
  asset?: AdvisorAsset | null;
  compact?: boolean;
}) {
  if (!asset) return null;
  const roleMeta = advisorRoleMeta(asset.role);
  const elig = formatGateEligibility(asset);
  const extraBadges = compact
    ? []
    : (asset.badges ?? []).filter((b) => typeof b === "string" && b.trim() !== "").slice(0, 4);
  if (!roleMeta && !elig.label && extraBadges.length === 0) return null;
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      {roleMeta && (
        <Badge variant="soft" tone={roleMeta.tone}>
          {roleMeta.label}
        </Badge>
      )}
      {elig.removed && (
        <Badge variant="soft" tone="bad" title={elig.label}>
          {compact ? "已移出" : elig.label}
        </Badge>
      )}
      {elig.warnings.length > 0 && (!elig.removed || !compact) && (
        <Badge variant="soft" tone="warn" title={`排在后面：${elig.warnings.join("、")}`}>
          {compact ? "排在后面" : `排在后面：${elig.warnings.join("、")}`}
        </Badge>
      )}
      {extraBadges.map((b) => (
        <Badge key={b} variant="tag">
          {b}
        </Badge>
      ))}
    </span>
  );
}

export function GateAdvisorBanner({
  advices,
  canOptimize,
  optimizeBusy,
  onOptimize,
  onBenchmark,
  onOpenTab,
}: {
  advices: AdvisorAdvice[];
  canOptimize: boolean;
  optimizeBusy: boolean;
  onOptimize: () => void;
  onBenchmark: () => void;
  onOpenTab: (tab: string) => void;
}) {
  if (advices.length === 0) return null;
  const [top, ...rest] = advices;
  const renderAction = (item: AdvisorAdvice) => {
    const label = item.action_label?.trim();
    if (!label) return undefined;
    if (item.action_kind === "optimize_network" && canOptimize) {
      return (
        <Button
          size="sm"
          variant="outline"
          busy={optimizeBusy}
          busyText="正在优化…"
          onClick={onOptimize}
        >
          一键网络优化
        </Button>
      );
    }
    if (item.action_kind === "benchmark" && canOptimize) {
      return (
        <Button size="sm" variant="outline" onClick={onBenchmark}>
          {label}
        </Button>
      );
    }
    if (item.action_kind === "open_detail") {
      return (
        <Button size="sm" variant="outline" onClick={() => onOpenTab("health")}>
          {label}
        </Button>
      );
    }
    return undefined;
  };
  return (
    <div className="stack-tight">
      <InsightBanner
        laya={false}
        className="max-w-none"
        icon={top.severity === "critical" ? "!" : top.severity === "warn" ? "▲" : "i"}
        title={top.title}
        progress={top.reason ?? null}
        more={rest.length > 0 ? rest.length : null}
        action={renderAction(top)}
      />
      {rest.length > 0 && (
        <Collapsible variant="inline" title={`查看其余 ${rest.length} 条建议`}>
          <div className="stack-tight">
            {rest.map((item, idx) => (
              <Notice
                key={`${item.title}-${idx}`}
                tone={item.severity === "critical" ? "bad" : item.severity === "warn" ? "warn" : "info"}
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0">
                    <strong className="block">{item.title}</strong>
                    {item.reason && <span className="text-meta">{item.reason}</span>}
                  </div>
                  {renderAction(item)}
                </div>
              </Notice>
            ))}
          </div>
        </Collapsible>
      )}
    </div>
  );
}

export function useGateOptimize({
  gateId,
  gateName,
  onHealthUpdated,
}: {
  gateId: number;
  gateName: string;
  onHealthUpdated?: (health: GateHealthEx) => void;
}) {
  const confirm = useConfirm();
  const queryClient = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<OptimizeNetworkResult | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    setResult(null);
    setError("");
  }, [gateId]);

  const runOptimize = async () => {
    if (busy) return false;
    const ok = await confirm({
      title: `对「${gateName}」执行一键网络优化？`,
      description:
        "将尝试切换队列为 fq 并开启 BBR、调大 TCP 读写缓冲上限、启用 TCPMSS 钳制；任意项验证失败会自动回滚。",
      confirmText: "开始优化",
    });
    if (!ok) return false;
    setBusy(true);
    setError("");
    try {
      const res = (await api(
        `/admin/gates/${gateId}/optimize-network`,
        "POST",
        {},
      )) as OptimizeNetworkResult;
      setResult(res);
      if (res?.health) {
        onHealthUpdated?.(res.health);
        queryClient.setQueryData<Gate[]>(["gates"], (old) =>
          Array.isArray(old)
            ? old.map((g) =>
                g.id === gateId
                  ? {
                      ...g,
                      host: {
                        ...(g.host ?? {}),
                        health: { ...(g.host?.health ?? {}), ...res.health },
                      },
                    }
                  : g,
              )
            : old,
        );
      }
      await queryClient.invalidateQueries({ queryKey: ["gate", gateId] });
      return true;
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      return false;
    } finally {
      setBusy(false);
    }
  };

  const reset = () => {
    setResult(null);
    setError("");
  };

  return { busy, result, error, runOptimize, reset };
}

export function GateOptimizeControl({
  gateOnline,
  busy,
  result,
  health,
  error,
  onOptimize,
}: {
  gateOnline: boolean;
  busy: boolean;
  result: OptimizeNetworkResult | null;
  health?: GateHealthEx | null;
  error: string;
  onOptimize: () => void;
}) {
  const applied = Array.isArray(result?.applied) ? result.applied : [];
  const rolledBack = Array.isArray(result?.rolled_back)
    ? result.rolled_back.filter((x) => typeof x === "string" && x.trim() !== "")
    : [];
  const fullyOptimized = isNetworkFullyOptimized(result, health ?? result?.health);

  return (
    <div className="stack-tight" data-tour="gate-optimize">
      <SectionHeader
        flush
        title="主机网络体检与优化"
        description="基于真实内核参数检测；优化支持失败自动回滚"
        actions={
          <Button
            data-tour="gate-optimize-btn"
            variant={fullyOptimized ? "outline" : "default"}
            disabled={!gateOnline}
            busy={busy}
            busyText="正在优化…"
            onClick={onOptimize}
          >
            {fullyOptimized ? "重新优化" : "一键网络优化"}
          </Button>
        }
      />

      {/* 固定结果容器，避免点击前后列表大幅跳动 */}
      <div className="min-h-[53px] stack-tight">
        {error ? (
          <Notice tone="bad">优化失败：{error}</Notice>
        ) : rolledBack.length > 0 ? (
          <Notice tone="warn">以下项应用失败并已自动回滚：{rolledBack.join("、")}</Notice>
        ) : !result ? (
          <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5 text-meta text-[var(--weir-ink-3)]">
            {gateOnline
              ? "点击「一键网络优化」后，此处展示改前/改后参数与生效状态。"
              : "VPS 当前离线，暂无法执行网络优化。"}
          </div>
        ) : null}

        {result && (
          <Card className="overflow-hidden p-0">
            {applied.length === 0 ? (
              <div className="px-3 py-2.5 text-meta text-[var(--weir-ink-3)]">
                无可变更项（系统参数已符合目标或未返回明细）。
              </div>
            ) : (
              <>
                <div className="hidden sm:block">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead className="w-[46%]">参数</TableHead>
                        <TableHead className="w-[18%]">改前</TableHead>
                        <TableHead className="w-[18%]">改后</TableHead>
                        <TableHead className="w-[18%] text-right">生效状态</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {applied.map((row) => (
                        <TableRow key={row.key}>
                          <TableCell className="break-all font-mono text-meta text-[var(--weir-ink)]">
                            {row.key}
                          </TableCell>
                          <TableCell className="whitespace-nowrap font-mono text-meta text-[var(--weir-ink-2)]">
                            {row.before || "未知"}
                          </TableCell>
                          <TableCell className="whitespace-nowrap font-mono text-meta text-[var(--weir-ink)]">
                            {row.after || "未知"}
                          </TableCell>
                          <TableCell className="whitespace-nowrap text-right">
                            <Badge variant="soft" tone={row.live ? "ok" : "warn"}>
                              {row.live ? "已生效" : "未生效"}
                            </Badge>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
                <div className="divide-y divide-[var(--weir-line-soft)] sm:hidden">
                  {applied.map((row) => (
                    <div key={row.key} className="space-y-1 px-3 py-2.5">
                      <div className="flex items-start justify-between gap-2">
                        <span className="min-w-0 break-all font-mono text-meta font-medium text-[var(--weir-ink)]">
                          {row.key}
                        </span>
                        <Badge variant="soft" tone={row.live ? "ok" : "warn"}>
                          {row.live ? "已生效" : "未生效"}
                        </Badge>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 font-mono text-meta">
                        <span className="text-[var(--weir-ink-2)]">{row.before || "未知"}</span>
                        <span className="text-[var(--weir-ink-3)]" aria-hidden>→</span>
                        <span className="text-[var(--weir-ink)]">{row.after || "未知"}</span>
                      </div>
                    </div>
                  ))}
                </div>
              </>
            )}
          </Card>
        )}
      </div>
    </div>
  );
}

export function GateBenchmarkSection({
  gateId,
  gateOnline,
  sectionId,
}: {
  gateId: number;
  gateOnline: boolean;
  sectionId?: string;
}) {
  const queryClient = useQueryClient();
  const [running, setRunning] = useState(false);
  const [runError, setRunError] = useState("");
  const q = useQuery<BenchmarkResult | null>({
    queryKey: ["gate-benchmark", gateId],
    retry: false,
    refetchInterval: false,
    queryFn: async () => {
      try {
        return (await api(`/admin/gates/${gateId}/benchmark`)) as BenchmarkResult;
      } catch {
        return null;
      }
    },
  });

  const runBenchmark = async () => {
    if (running) return;
    setRunning(true);
    setRunError("");
    try {
      const res = (await api(
        `/admin/gates/${gateId}/benchmark`,
        "POST",
        {},
      )) as BenchmarkResult;
      queryClient.setQueryData(["gate-benchmark", gateId], { ...res, measured: true });
    } catch (err) {
      setRunError(err instanceof Error ? err.message : String(err));
    } finally {
      setRunning(false);
    }
  };

  const data = q.data;
  const measured = data != null && data.measured !== false && data.ok !== false;
  const rtts = Array.isArray(data?.exit_rtts) ? data.exit_rtts : [];
  const headRtts = rtts.slice(0, 3);
  const extraRtts = rtts.slice(3);
  const purityRisk = formatPurityRisk(data?.ip_purity?.risk);
  const googleText =
    data?.ip_purity?.google_ok === true
      ? "可用"
      : data?.ip_purity?.google_ok === false
        ? "受限"
        : "未知";

  return (
    <section id={sectionId} className="stack-tight" data-tour="gate-benchmark">
      <SectionHeader
        flush
        title="基准体检"
        description={
          measured && data?.measured_at
            ? `上次测速：${relativeTime(data.measured_at)}`
            : "测出网带宽、三网回程、落地 RTT 与 IP 纯净度"
        }
        actions={
          <Button
            size="sm"
            variant="outline"
            disabled={!gateOnline}
            busy={running}
            busyText="正在体检…"
            onClick={() => void runBenchmark()}
          >
            基准体检
          </Button>
        }
      />

      {runError && <Notice tone="bad">基准体检失败：{runError}</Notice>}

      {q.isPending ? (
        <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5 text-meta text-[var(--weir-ink-3)]">
          正在读取最近基准体检结果…
        </div>
      ) : data === null ? (
        <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5 text-meta text-[var(--weir-ink-3)]">
          基准体检数据未知（接口暂不可用或尚未部署）
        </div>
      ) : !measured ? (
        <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5 text-meta text-[var(--weir-ink-3)]">
          还没测过
        </div>
      ) : (
        <div className="stack-tight rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3">
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Readout
              label="出网带宽"
              value={data.download_mbps == null ? null : formatMbps(data.download_mbps)}
            />
            <Readout
              label="电信回程"
              value={formatRouteLabel(data.return_routes?.ct)}
            />
            <Readout
              label="联通回程"
              value={formatRouteLabel(data.return_routes?.cu)}
            />
            <Readout
              label="移动回程"
              value={formatRouteLabel(data.return_routes?.cm)}
            />
          </div>

          {data.ip_purity && (
            <div className="flex flex-wrap items-center gap-2 border-t border-[var(--weir-line-soft)] pt-2.5 text-meta">
              <span className="text-[var(--weir-ink-3)]">IP 纯净度：</span>
              <Badge
                variant="soft"
                tone={purityRisk.tone === "unknown" ? "neutral" : purityRisk.tone}
                className={purityRisk.tone === "unknown" ? "border-dashed bg-transparent" : undefined}
              >
                {purityRisk.label}
              </Badge>
              <span className="text-[var(--weir-ink-2)]">
                类型：{data.ip_purity.type?.trim() || "未知"}
              </span>
              <span className="text-[var(--weir-ink-2)]">
                Google：{googleText}
              </span>
            </div>
          )}

          <div className="stack-tight border-t border-[var(--weir-line-soft)] pt-2.5">
            <div className="text-fine font-semibold text-[var(--weir-ink-3)]">
              到各落地 RTT
            </div>
            {rtts.length === 0 ? (
              <span className="text-meta text-[var(--weir-ink-3)]">未知</span>
            ) : (
              <>
                <div className="flex flex-wrap gap-2">
                  {headRtts.map((r) => (
                    <Badge key={r.exit_id} variant="tag">
                      <span className="font-medium text-[var(--weir-ink)]">{r.label || `落地 ${r.exit_id}`}</span>
                      <span className="ml-1 font-mono tabular-nums text-[var(--weir-ink-2)]">
                        {formatRttMs(r.rtt_ms)}
                      </span>
                    </Badge>
                  ))}
                </div>
                {extraRtts.length > 0 && (
                  <Collapsible variant="inline" title={`展开其余 ${extraRtts.length} 个落地 RTT`}>
                    <div className="flex flex-wrap gap-2">
                      {extraRtts.map((r) => (
                        <Badge key={r.exit_id} variant="tag">
                          <span className="font-medium text-[var(--weir-ink)]">{r.label || `落地 ${r.exit_id}`}</span>
                          <span className="ml-1 font-mono tabular-nums text-[var(--weir-ink-2)]">
                            {formatRttMs(r.rtt_ms)}
                          </span>
                        </Badge>
                      ))}
                    </div>
                  </Collapsible>
                )}
              </>
            )}
          </div>
        </div>
      )}
    </section>
  );
}

export function GatePeakCompare({
  gateId,
  embedded = false,
}: {
  gateId: number;
  embedded?: boolean;
}) {
  const [days, setDays] = useState<"7" | "30">("7");
  const q = useQuery<PeakCompareResult>({
    queryKey: ["gate-peak-compare", gateId, days],
    retry: false,
    refetchInterval: false,
    queryFn: () =>
      api(`/admin/gates/${gateId}/peak-compare?days=${days}`) as Promise<PeakCompareResult>,
  });

  const nodes = Array.isArray(q.data?.nodes) ? q.data.nodes : [];
  const rows = nodes.map(formatPeakCompareRow);
  const dayWin = q.data?.daytime_window || "09:00-18:00 CST";
  const peakWin = q.data?.peak_window || "19:00-24:00 CST";

  return (
    <section className="stack">
      <SectionHeader
        flush
        size={embedded ? "sm" : "default"}
        title={embedded ? "节点速率对比" : "白天 vs 晚高峰对比"}
        description={`白天 ${dayWin} · 晚高峰 ${peakWin}（下降 ≥ 30% 告警）`}
        actions={
          <Segmented
            aria-label="晚高峰对比天数"
            size="sm"
            value={days}
            onValueChange={(v) => setDays(v)}
            options={[
              ["7", "近 7 天"],
              ["30", "近 30 天"],
            ]}
          />
        }
      />

      {q.isPending ? (
        <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5 text-meta text-[var(--weir-ink-3)]">
          正在加载晚高峰对比数据…
        </div>
      ) : q.error ? (
        <Notice tone="info">晚高峰对比数据未知（接口暂不可用或读取失败：{q.error instanceof Error ? q.error.message : String(q.error)}）</Notice>
      ) : rows.length === 0 ? (
        <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2.5 text-meta text-[var(--weir-ink-3)]">
          暂无可对比的节点速率数据
        </div>
      ) : (
        <div className="stack-tight">
          <Card className="overflow-hidden p-0">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>节点</TableHead>
                  <TableHead className="text-right">白天 P90</TableHead>
                  <TableHead className="text-right">晚高峰 P90</TableHead>
                  <TableHead className="text-right">下降%</TableHead>
                  <TableHead className="text-right">样本数（白/晚）</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((r) => (
                  <TableRow key={r.nodeId}>
                    <TableCell className="font-medium text-[var(--weir-ink)]">
                      {r.name}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-right font-mono text-meta tabular-nums">
                      {r.samplesDayInsufficient ? (
                        <span className="text-[var(--weir-ink-3)]">{r.daytimeP90Text}</span>
                      ) : (
                        r.daytimeP90Text
                      )}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-right font-mono text-meta tabular-nums">
                      {r.samplesPeakInsufficient ? (
                        <span className="text-[var(--weir-ink-3)]">{r.peakP90Text}</span>
                      ) : (
                        r.peakP90Text
                      )}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-right font-mono text-meta tabular-nums">
                      {r.dropWarn ? (
                        <Badge variant="soft" tone="warn">
                          {r.dropPctText}
                        </Badge>
                      ) : (
                        <span className={r.dropPctText === "未知" ? "text-[var(--weir-ink-3)]" : "text-[var(--weir-ink)]"}>
                          {r.dropPctText}
                        </span>
                      )}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-right font-mono text-meta tabular-nums text-[var(--weir-ink-2)]">
                      {r.samplesDayText} / {r.samplesPeakText}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Card>

          <Collapsible variant="card" title="展开峰值速率（最大值）">
            <Card className="overflow-hidden p-0">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>节点</TableHead>
                    <TableHead className="text-right">白天 Max</TableHead>
                    <TableHead className="text-right">晚高峰 Max</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {rows.map((r) => (
                    <TableRow key={r.nodeId}>
                      <TableCell className="font-medium text-[var(--weir-ink)]">{r.name}</TableCell>
                      <TableCell className="text-right font-mono text-meta tabular-nums">
                        {r.daytimeMaxText}
                      </TableCell>
                      <TableCell className="text-right font-mono text-meta tabular-nums">
                        {r.peakMaxText}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </Card>
          </Collapsible>
        </div>
      )}
    </section>
  );
}

export { findAdvisorForGate };

// 节点速率与探针历史（7d / 30d / 90d）：展示节点 P50 / P90 / 晚高峰 P90（UTC+8 20:00–24:00）与 Max 速率曲线，以及实测探针历史记录。
import { useMemo, useState } from "react";
import {
  Badge,
  Card,
  SectionHeader,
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
import { ChartContainer, ChartTooltip, type ChartConfig } from "@weir/ui/chart";
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from "recharts";
import { api } from "../api";
import type { GateRatesResponse } from "../lib/core";
import { formatByteRate } from "../lib/format-rate";
import { date } from "../lib/models";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { useLiveRefetch, useQuery } from "../lib/query";
import { State } from "./feedback";

const ranges = [
  ["7d", "近 7 天"],
  ["30d", "近 30 天"],
  ["90d", "近 90 天"],
] as const;

const granularityLabels: Record<string, string> = {
  minute: "分钟采样",
  hour: "小时聚合",
  day: "日聚合",
};

const probeStatusMeta: Record<string, { label: string; tone: "ok" | "bad" | "warn" | "neutral" }> = {
  passed: { label: "通过", tone: "ok" },
  failed: { label: "失败", tone: "bad" },
  unknown: { label: "未知", tone: "neutral" },
  pending: { label: "等待中", tone: "warn" },
  running: { label: "测试中", tone: "warn" },
};

const udpStatusMeta: Record<string, string> = {
  passed: "通过",
  failed: "失败",
  not_applicable: "不支持",
  unknown: "未知",
};

const chartConfig = {
  p50_bps: { label: "P50", color: "var(--weir-info)" },
  p90_bps: { label: "P90", color: "var(--weir-accent)" },
  peak_p90_bps: { label: "晚高峰 P90", color: "var(--weir-warn)" },
  max_bps: { label: "峰值 Max", color: "var(--weir-ok)" },
} satisfies ChartConfig;

function formatRateTime(iso: string, granularity?: string) {
  const d = new Date(iso);
  if (Number.isNaN(+d)) return iso;
  if (granularity === "day") return d.toLocaleDateString("zh-CN", { month: "2-digit", day: "2-digit" });
  return d.toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false });
}

export function GateRateHistory({ gateID, archived = false }: { gateID: number; archived?: boolean }) {
  const { masked } = usePrivacy();
  const [range, setRange] = useState<(typeof ranges)[number][0]>("7d");
  const [selectedSeriesKey, setSelectedSeriesKey] = useState<string>("");
  const refetchInterval = useLiveRefetch(archived ? false : 60_000, archived ? false : 120_000);

  const q = useQuery({
    queryKey: ["gate-rates", gateID, range],
    queryFn: () => api(`/admin/gates/${gateID}/rates?range=${range}`) as Promise<GateRatesResponse>,
    refetchInterval,
  });

  const seriesList = useMemo(
    () =>
      (q.data?.series ?? []).map((s) => ({
        ...s,
        key: `${s.node_id}:${s.chain_id ?? 0}`,
        label: s.chain_id ? `${s.node_name}（链式 #${s.chain_id}）` : s.node_name || `节点 #${s.node_id}`,
      })),
    [q.data?.series],
  );

  const activeSeries =
    seriesList.find((s) => s.key === selectedSeriesKey) ?? seriesList[0] ?? null;
  const chartData = useMemo(
    () =>
      (activeSeries?.points ?? []).map((p) => ({
        at: p.at,
        p50_bps: p.p50_bps ?? null,
        p90_bps: p.p90_bps ?? null,
        peak_p90_bps: p.peak_p90_bps ?? null,
        max_bps: p.max_bps ?? null,
      })),
    [activeSeries],
  );
  const hasAnyRatePoint = chartData.some(
    (p) => p.p50_bps != null || p.p90_bps != null || p.peak_p90_bps != null || p.max_bps != null,
  );
  const hasPeakP90 = chartData.some((p) => p.peak_p90_bps != null);
  const isArchived = archived || Boolean(q.data?.archived);
  const granularity = q.data?.granularity ?? (range === "90d" ? "day" : "hour");
  const probes = q.data?.probes ?? [];

  return (
    <section className="stack" data-tour="gate-rates">
      <SectionHeader
        flush
        title="速率与探针历史"
        description={
          <span className="inline-flex flex-wrap items-center gap-1.5">
            <span>P50 / P90 / 晚高峰 P90（UTC+8 20:00–24:00）与实测探针记录</span>
            <Badge variant="soft" tone="neutral">{granularityLabels[granularity] ?? granularity}</Badge>
            {isArchived && <Badge variant="soft" tone="neutral">已退役归档 · 只读</Badge>}
          </span>
        }
        actions={
          <Segmented
            aria-label="速率历史范围"
            size="sm"
            value={range}
            onValueChange={setRange}
            options={ranges}
          />
        }
      />

      {q.isPending || q.error ? (
        <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <>
          {seriesList.length > 1 && activeSeries && (
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-meta text-[var(--weir-ink-3)]">查看节点</span>
              <Select value={activeSeries.key} onValueChange={(v) => v && setSelectedSeriesKey(String(v))}>
                <SelectTrigger aria-label="选择节点速率曲线" className="w-auto min-w-[181px]">
                  <SelectValue>{maskSensitiveText(activeSeries.label, masked)}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {seriesList.map((s) => (
                    <SelectItem key={s.key} value={s.key}>
                      {maskSensitiveText(s.label, masked)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          )}

          {!activeSeries || !hasAnyRatePoint ? (
            <small className="text-[var(--weir-ink-3)]">当前时间范围没有有效速率样本（未知）。</small>
          ) : (
            <ChartContainer
              config={chartConfig}
              className="h-44 w-full [&_.recharts-surface:focus-visible]:outline-2 [&_.recharts-surface:focus-visible]:outline-solid [&_.recharts-surface:focus-visible]:outline-[var(--weir-focus)] [&_.recharts-surface:focus-visible]:outline-offset-2"
            >
              <LineChart data={chartData} margin={{ left: 4, right: 8, top: 8 }}>
                <CartesianGrid vertical={false} strokeDasharray="3 3" />
                <XAxis
                  dataKey="at"
                  tickFormatter={(v) => formatRateTime(String(v), granularity)}
                  minTickGap={36}
                  tickLine={false}
                  axisLine={false}
                  fontSize={11}
                />
                <YAxis
                  width={68}
                  tickFormatter={(v: number) => formatByteRate(v)}
                  domain={[0, "auto"]}
                  tickLine={false}
                  axisLine={false}
                  fontSize={11}
                />
                <ChartTooltip
                  content={({ active, payload, label }) =>
                    active && payload ? (
                      <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line)] bg-[var(--weir-panel)] px-2.5 py-1.5 text-meta shadow">
                        <div className="mb-1 text-[var(--weir-ink-3)]">{formatRateTime(String(label), granularity)}</div>
                        {(() => {
                          const row = payload[0]?.payload as Record<string, unknown> | undefined;
                          const items: [string, unknown][] = [
                            ["P50", row?.p50_bps],
                            ["P90", row?.p90_bps],
                            ...(hasPeakP90 ? [["晚高峰 P90", row?.peak_p90_bps] as [string, unknown]] : []),
                            ["峰值 Max", row?.max_bps],
                          ];
                          return items.map(([k, v]) => (
                            <div key={k}>
                              {k}：{typeof v === "number" ? formatByteRate(v) : "未知"}
                            </div>
                          ));
                        })()}
                      </div>
                    ) : null
                  }
                />
                <Line
                  dataKey="p50_bps"
                  stroke="var(--weir-info)"
                  strokeWidth={1.75}
                  dot={chartData.filter((p) => typeof p.p50_bps === "number").length === 1 ? { r: 2 } : false}
                  connectNulls={false}
                  isAnimationActive={false}
                />
                <Line
                  dataKey="p90_bps"
                  stroke="var(--weir-accent)"
                  strokeWidth={1.75}
                  dot={chartData.filter((p) => typeof p.p90_bps === "number").length === 1 ? { r: 2 } : false}
                  connectNulls={false}
                  isAnimationActive={false}
                />
                {hasPeakP90 && (
                  <Line
                    dataKey="peak_p90_bps"
                    stroke="var(--weir-warn)"
                    strokeWidth={1.75}
                    dot={chartData.filter((p) => typeof p.peak_p90_bps === "number").length === 1 ? { r: 2 } : false}
                    connectNulls={false}
                    isAnimationActive={false}
                  />
                )}
                <Line
                  dataKey="max_bps"
                  stroke="var(--weir-ok)"
                  strokeWidth={1.5}
                  strokeDasharray="4 3"
                  dot={chartData.filter((p) => typeof p.max_bps === "number").length === 1 ? { r: 2 } : false}
                  connectNulls={false}
                  isAnimationActive={false}
                />
              </LineChart>
            </ChartContainer>
          )}

          <div className="stack-tight">
            <SectionHeader flush size="sm" title={`实测探针记录（${probes.length}）`} />
            {probes.length === 0 ? (
              <State empty="这段时间没有探针实测记录" />
            ) : (
              <Card className="max-h-[301px] overflow-y-auto p-0">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>时间</TableHead>
                      <TableHead>节点</TableHead>
                      <TableHead>状态</TableHead>
                      <TableHead className="text-right">TCP 延迟</TableHead>
                      <TableHead>UDP</TableHead>
                      <TableHead className="text-right">探活速率</TableHead>
                      <TableHead>执行位置 / 说明</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {probes.map((p, idx) => {
                      const meta = probeStatusMeta[p.status] ?? { label: p.status || "未知", tone: "neutral" as const };
                      const loc = p.location === "center" ? "中心" : p.location === "colocated" ? "同机" : p.location === "gate" ? (p.execution_gate_id ? `VPS #${p.execution_gate_id}` : "VPS") : "位置未知";
                      return (
                        <TableRow key={`${p.at}-${p.node_id}-${idx}`}>
                          <TableCell className="whitespace-nowrap font-mono text-fine text-[var(--weir-ink-2)] tabular-nums">
                            {date(p.at)}
                          </TableCell>
                          <TableCell className="font-medium">
                            {maskSensitiveText(p.node_name || `节点 #${p.node_id}`, masked)}
                          </TableCell>
                          <TableCell>
                            <Badge variant="soft" tone={meta.tone}>
                              {meta.label}
                            </Badge>
                          </TableCell>
                          <TableCell className="text-right font-mono text-meta tabular-nums">
                            {typeof p.tcp_ms === "number" && Number.isFinite(p.tcp_ms) ? `${Math.round(p.tcp_ms)} ms` : "未知"}
                          </TableCell>
                          <TableCell className="text-meta text-[var(--weir-ink-2)]">
                            {p.udp_status ? (udpStatusMeta[p.udp_status] ?? p.udp_status) : "未知"}
                          </TableCell>
                          <TableCell className="text-right font-mono text-meta tabular-nums">
                            {typeof p.probe_bps === "number" && p.probe_bps > 0 ? formatByteRate(p.probe_bps) : "未知"}
                          </TableCell>
                          <TableCell className="max-w-[241px] truncate text-meta text-[var(--weir-ink-3)]" title={p.why ? maskSensitiveText(p.why, masked) : undefined}>
                            {loc}{p.why ? ` · ${maskSensitiveText(p.why, masked)}` : ""}
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </Card>
            )}
          </div>
        </>
      )}
    </section>
  );
}

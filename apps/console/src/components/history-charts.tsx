// 流量与主机历史图表：VPS 支持 1h / 6h / 24h / 7d / 30d / 90d（分钟/小时/日聚合）及归档只读；用户与中心维持 1 / 6 / 24 小时。数据缺失显示「未知」，不补零，缺口不连线。
import { useState } from "react";
import { Badge, Segmented } from "@weir/ui";
import { ChartContainer, ChartTooltip, type ChartConfig } from "@weir/ui/chart";
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from "recharts";
import { api } from "../api";
import { useQuery, useLiveRefetch } from "../lib/query";
import type { GateHistoryPoint, GateHistoryResponse } from "../lib/core";
import { bytes } from "../lib/models";
import { formatByteRate } from "../lib/format-rate";
import { useBrand } from "../lib/brand";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { State } from "./feedback";

const gateRanges = [
  ["1h", "1 小时"],
  ["6h", "6 小时"],
  ["24h", "24 小时"],
  ["7d", "7 天"],
  ["30d", "30 天"],
  ["90d", "90 天"],
] as const;

const hourRanges = [
  ["1", "1 小时"],
  ["6", "6 小时"],
  ["24", "24 小时"],
] as const;

const granularityLabels: Record<string, string> = {
  minute: "分钟采样",
  hour: "小时聚合",
  day: "日聚合",
};

const formatTick = (iso: string, granularity?: string) => {
  const d = new Date(iso);
  if (Number.isNaN(+d)) return iso;
  if (granularity === "day") {
    return d.toLocaleDateString("zh-CN", { month: "2-digit", day: "2-digit" });
  }
  if (granularity === "hour") {
    return d.toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false });
  }
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
};

const formatTooltipTime = (iso: string, granularity?: string) => {
  const d = new Date(iso);
  if (Number.isNaN(+d)) return iso;
  if (granularity === "day") return d.toLocaleDateString("zh-CN");
  if (granularity === "hour") return d.toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false });
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
};

const pct = (used?: number | null, total?: number | null) => (used != null && total ? (used / total) * 100 : null);

type Series = { key: string; label: string; color: string; format: (v: number) => string };

function Chart({ data, series, unit, granularity }: { data: Record<string, unknown>[]; series: Series[]; unit?: "%"; granularity?: string }) {
  const { masked } = usePrivacy();
  const config = Object.fromEntries(series.map((s) => [s.key, { label: s.label, color: s.color }])) as ChartConfig;
  return (
    <ChartContainer config={config} className="h-40 w-full [&_.recharts-surface:focus-visible]:outline-2 [&_.recharts-surface:focus-visible]:outline-solid [&_.recharts-surface:focus-visible]:outline-[var(--weir-focus)] [&_.recharts-surface:focus-visible]:outline-offset-2">
      <LineChart data={data} margin={{ left: 4, right: 8, top: 8 }}>
        <CartesianGrid vertical={false} strokeDasharray="3 3" />
        <XAxis dataKey="at" tickFormatter={(v) => formatTick(String(v), granularity)} minTickGap={36} tickLine={false} axisLine={false} fontSize={11} />
        <YAxis width={unit ? 34 : 64} tickFormatter={(v: number) => (unit ? v.toFixed(0) + "%" : series[0].format(v))} domain={unit ? [0, 100] : [0, "auto"]} tickLine={false} axisLine={false} fontSize={11} />
        <ChartTooltip
          content={({ active, payload, label }) =>
            active && payload ? (
              <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line)] bg-[var(--weir-panel)] px-2.5 py-1.5 text-meta shadow">
                <div className="mb-1 text-[var(--weir-ink-3)]">{formatTooltipTime(String(label), granularity)}</div>
                {series.map((s) => {
                  const v = (payload[0]?.payload as Record<string, unknown> | undefined)?.[s.key];
                  return <div key={s.key}>{maskSensitiveText(s.label, masked)}：{typeof v === "number" ? s.format(v) : "未知"}</div>;
                })}
              </div>
            ) : null
          }
        />
        {series.map((s) => <Line key={s.key} dataKey={s.key} stroke={s.color} strokeWidth={1.75} dot={data.filter((p) => typeof p[s.key] === "number").length === 1 ? { r: 2 } : false} connectNulls={false} isAnimationActive={false} />)}
      </LineChart>
    </ChartContainer>
  );
}

// HistoryCharts：VPS 详情与退役归档显示流量、CPU、内存、磁盘、吞吐、负载与在线率；用户详情只显示流量。
export function HistoryCharts({
  path,
  host,
  traffic = true,
  processes = [],
  archived = false,
}: {
  path: string;
  host?: boolean;
  traffic?: boolean;
  processes?: readonly string[];
  archived?: boolean;
}) {
  const brand = useBrand();
  const { masked } = usePrivacy();
  const isGateHistory = path.includes("/admin/gates/");
  const [range, setRange] = useState<string>(isGateHistory ? (archived ? "30d" : "1h") : "1");
  const refetchInterval = useLiveRefetch(archived ? false : 60_000, archived ? false : 120_000);
  const q = useQuery({
    queryKey: ["history", path, range],
    queryFn: () =>
      api(isGateHistory ? `${path}?range=${range}` : `${path}?hours=${range}`) as Promise<GateHistoryResponse>,
    refetchInterval,
  });

  const points: GateHistoryPoint[] = q.data?.points ?? [];
  const granularity = q.data?.granularity ?? (range === "7d" || range === "30d" ? "hour" : range === "90d" ? "day" : "minute");
  const isArchived = archived || Boolean(q.data?.archived);

  const data: Record<string, string | number | null>[] = points.map((p) => ({
    at: p.at,
    traffic: p.traffic,
    cpu: p.cpu ?? null,
    cpu_max: p.cpu_max ?? null,
    mem: p.mem_pct ?? pct(p.mem_used, p.mem_total),
    disk: p.disk_pct ?? pct(p.disk_used, p.disk_total),
    net_rx_bps: p.net_rx_bps ?? null,
    net_tx_bps: p.net_tx_bps ?? null,
    load1: p.load1 ?? null,
    cpu_steal: p.cpu_steal ?? null,
    uptime_pct: p.uptime_pct ?? null,
    ...Object.fromEntries(
      processes.flatMap((name, i) => [
        [`proc${i}cpu`, p.processes?.[name]?.cpu_percent ?? null],
        [`proc${i}mem`, p.processes?.[name]?.memory_rss ?? null],
      ]),
    ),
  }));

  const hasCpuMax = data.some((p) => p.cpu_max != null);
  const hasNetThroughput = data.some((p) => p.net_rx_bps != null || p.net_tx_bps != null);
  const hasLoadOrSteal = data.some((p) => p.load1 != null || p.cpu_steal != null);
  const hasUptime = (granularity === "hour" || granularity === "day") && data.some((p) => p.uptime_pct != null);

  const known = data.some(
    (p) =>
      (traffic && p.traffic != null) ||
      (host && [p.cpu, p.cpu_max, p.mem, p.disk, p.net_rx_bps, p.net_tx_bps, p.load1, p.cpu_steal, p.uptime_pct].some((v) => v != null)) ||
      processes.some((_, i) => p[`proc${i}cpu`] != null || p[`proc${i}mem`] != null),
  );

  return (
    <div className="stack">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Segmented
          aria-label="时间范围"
          size="sm"
          value={range}
          onValueChange={setRange}
          options={isGateHistory ? gateRanges : hourRanges}
        />
        <div className="flex flex-wrap items-center gap-1.5">
          {isGateHistory && (
            <Badge variant="soft" tone="neutral">
              {granularityLabels[granularity] ?? granularity}
            </Badge>
          )}
          {isArchived && (
            <Badge variant="soft" tone="neutral">
              已退役归档 · 只读
            </Badge>
          )}
        </div>
      </div>
      {q.isPending || q.error ? (
        <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />
      ) : !known ? (
        <small className="text-[var(--weir-ink-3)]">这段时间没有数据（未知）：尚未采样、离线或已过保留期。</small>
      ) : (
        <>
          {traffic && <Chart granularity={granularity} data={data} series={[{ key: "traffic", label: "流量", color: "var(--weir-accent)", format: (v) => bytes(v) }]} />}
          {host && (
            <Chart
              unit="%"
              granularity={granularity}
              data={data}
              series={[
                { key: "cpu", label: "CPU", color: "var(--weir-info)", format: (v) => v.toFixed(1) + "%" },
                ...(hasCpuMax ? [{ key: "cpu_max", label: "CPU 峰值", color: "var(--weir-bad)", format: (v: number) => v.toFixed(1) + "%" }] : []),
                { key: "mem", label: "内存", color: "var(--weir-warn)", format: (v) => v.toFixed(1) + "%" },
                { key: "disk", label: "磁盘", color: "var(--weir-ok)", format: (v) => v.toFixed(1) + "%" },
              ]}
            />
          )}
          {host && hasNetThroughput && (
            <Chart
              granularity={granularity}
              data={data}
              series={[
                { key: "net_rx_bps", label: "网卡下行", color: "var(--weir-info)", format: (v) => formatByteRate(v) },
                { key: "net_tx_bps", label: "网卡上行", color: "var(--weir-accent)", format: (v) => formatByteRate(v) },
              ]}
            />
          )}
          {host && hasLoadOrSteal && (
            <Chart
              granularity={granularity}
              data={data}
              series={[
                { key: "load1", label: "系统负载 (1m)", color: "var(--weir-info)", format: (v) => v.toFixed(2) },
                { key: "cpu_steal", label: "CPU 抢占 (%)", color: "var(--weir-warn)", format: (v) => v.toFixed(1) + "%" },
              ]}
            />
          )}
          {host && hasUptime && (
            <Chart
              unit="%"
              granularity={granularity}
              data={data}
              series={[{ key: "uptime_pct", label: "在线率", color: "var(--weir-ok)", format: (v) => v.toFixed(1) + "%" }]}
            />
          )}
          {processes.map((name, i) => (
            <section key={name} className="stack">
              <small>{name === "weir-center" ? `${maskSensitiveText(brand.name, masked)} 中心进程` : maskSensitiveText(name, masked)}</small>
              <Chart unit="%" granularity={granularity} data={data} series={[{ key: `proc${i}cpu`, label: "CPU", color: "var(--weir-info)", format: (v) => v.toFixed(1) + "%" }]} />
              <Chart granularity={granularity} data={data} series={[{ key: `proc${i}mem`, label: "内存 RSS", color: "var(--weir-warn)", format: bytes }]} />
            </section>
          ))}
        </>
      )}
    </div>
  );
}

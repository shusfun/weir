import { Badge, Button, Card, CardContent, InsetRows, MetricStrip, Notice, SectionHeader, TextLink } from "@weir/ui";
import type { UseQueryResult } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import { api } from "../../api";
import { State } from "../../components/feedback";
import { ObjectLink } from "../../components/object-link";
import type { Cert, Gate } from "../../lib/core";
import { isCertExpiring } from "../../lib/lines-view";
import { date } from "../../lib/models";
import { useLiveRefetch, useQuery } from "../../lib/query";
import { overviewDemo } from "./health-overview-demo";
import {
  deadLetterOperation,
  formatFailedStep,
  hotspotRowState,
  isDeadLetterAlarm,
  operationNames,
  operations,
  regularOperationNames,
  summarizeHotspots,
  type Health,
  type Hotspot,
  type HotspotOperation,
  type Hotspots,
  type RegularHotspotOperation,
} from "./hotspot-state";
import { SetRow, useObserveGates } from "./ops-overview";

export {
  regularOperationNames,
  deadLetterOperation,
  operationNames,
  formatFailedStep,
  hotspotRowState,
  summarizeHotspots,
};
export type { RegularHotspotOperation, HotspotOperation, Hotspot, Hotspots };

const hotspotAnchor = "runtime-hotspots";
const operationAnchor = (operation: HotspotOperation) => hotspotAnchor + "-" + operation;
const maxAge = 90_000;
const refreshBase = { refetchIntervalInBackground: false, refetchOnWindowFocus: true } as const;

export type OverviewGate = Pick<Gate, "id" | "name" | "status" | "online" | "state" | "last_seen_at" | "config_revision" | "applied_revision" | "last_error">;
export type OverviewCert = Pick<Cert, "id" | "name" | "domain" | "not_after" | "health" | "degraded" | "expiring" | "short_lived"> & { source?: string };
type Reading<Data> = { data?: Data; loading?: boolean; error?: Error; retry?: () => void };

const milliseconds = (value: number | null) => (value == null ? "未知" : value + " ms");
const timestamp = (value?: string) => (value && !value.startsWith("0001-") ? Date.parse(value) : NaN);

function useReading<Data>(query: UseQueryResult<Data>, observedAt = query.dataUpdatedAt): Reading<Data> {
  const [, update] = useState(0);
  const staleAt = observedAt + maxAge;
  useEffect(() => {
    if (!(staleAt > Date.now()) || query.error || query.data === undefined) return;
    const timer = window.setTimeout(() => update((version) => version + 1), staleAt - Date.now());
    return () => window.clearTimeout(timer);
  }, [staleAt, query.data, query.error]);
  const retry = () => { void query.refetch(); };
  if (query.error) return { error: query.error, retry };
  if (query.isPending) return { loading: true };
  if (!Number.isFinite(staleAt) || staleAt <= Date.now()) return { error: new Error("观测数据已过期或缺少采样时间，请重新加载。"), retry };
  return { data: query.data };
}

export interface HealthOverviewReadings {
  gates: Reading<OverviewGate[]>;
  certs: Reading<OverviewCert[]>;
  hotspots: Reading<Hotspots>;
  gatesRaw: UseQueryResult<Gate[]>;
}

export function useHealthOverviewReadings(enabled = true): HealthOverviewReadings {
  const gatesRaw = useObserveGates(enabled);
  const refetchInterval = useLiveRefetch(30_000, 120_000);
  const certsRaw = useQuery({
    ...refreshBase,
    enabled,
    refetchInterval,
    queryKey: ["certs"],
    queryFn: async ({ signal }) => ((await api("/admin/certs", "GET", undefined, { signal })).items ?? []) as Cert[],
  });
  const hotspotsQuery = useQuery({
    ...refreshBase,
    enabled,
    refetchInterval,
    queryKey: ["ops-hotspots"],
    queryFn: async ({ signal }) => {
      const response = (await api("/admin/ops/hotspots", "GET", undefined, { signal })) as Partial<Hotspots> | undefined;
      return {
        coverage_start: response?.coverage_start ?? "",
        sampled_at: response?.sampled_at ?? "",
        items: response?.items ?? [],
      };
    },
  });
  const gates = useReading(gatesRaw);
  const certs = useReading(certsRaw);
  const hotspots = useReading(hotspotsQuery, timestamp(hotspotsQuery.data?.sampled_at));
  return { gates, certs, hotspots, gatesRaw };
}

function LiveOverview({ readings, onDemo }: { readings?: HealthOverviewReadings; onDemo: () => void }) {
  const own = useHealthOverviewReadings(!readings);
  const active = readings ?? own;
  return <OverviewContent gates={active.gates} certs={active.certs} hotspots={active.hotspots} onDemo={onDemo} />;
}

export function HealthOverview({ readings }: { readings?: HealthOverviewReadings } = {}) {
  const [demo, setDemo] = useState(false);
  if (import.meta.env.DEV && demo) {
    const example = overviewDemo(Date.now());
    return <div className="stack">
      <Notice tone="info">
        <div className="actions justify-between">
          <strong className="text-[var(--weir-ink)]">演示数据 · 不代表实际运行状态</strong>
          <Button size="sm" variant="outline" onClick={() => setDemo(false)}>返回实时数据</Button>
        </div>
      </Notice>
      <OverviewContent demo gates={{ data: example.gates }} certs={{ data: example.certs }} hotspots={{ data: example.hotspots }} />
    </div>;
  }
  return <LiveOverview readings={readings} onDemo={() => setDemo(true)} />;
}

function gateIssue(gate: OverviewGate) {
  if (gate.state === "failed") return { rank: 0, label: "配置应用失败", tone: "bad" } as const;
  if (!Number.isFinite(timestamp(gate.last_seen_at))) return { rank: 3, label: "未知", tone: "neutral" } as const;
  if (!gate.online) return { rank: 1, label: "离线", tone: "bad" } as const;
  if (gate.state === "pending" || gate.config_revision !== gate.applied_revision) return { rank: 2, label: "配置未应用", tone: "warn" } as const;
}

export function computeHealthOverviewState(gates: Reading<OverviewGate[]>, certs: Reading<OverviewCert[]>, hotspots: Reading<Hotspots>, now = Date.now()) {
  const managed = gates.data?.filter((gate) => gate.status === "active");
  const online = managed?.filter((gate) => Number.isFinite(timestamp(gate.last_seen_at)) && gate.online).length;
  const unknownGates = managed?.filter((gate) => !Number.isFinite(timestamp(gate.last_seen_at))).length;
  const gateIssues = managed?.flatMap((gate) => {
    const issue = gateIssue(gate);
    return issue ? [{ gate, issue }] : [];
  }).sort((first, second) => first.issue.rank - second.issue.rank);
  const certExpiry = certs.data?.map((cert) => ({
    cert,
    expiry: timestamp(cert.not_after),
    isExpiring: isCertExpiring(cert, now),
  }));
  const certIssues = certExpiry
    ?.filter(({ expiry, isExpiring }) => !Number.isFinite(expiry) || isExpiring)
    .sort((first, second) => (Number.isFinite(first.expiry) ? first.expiry : Infinity) - (Number.isFinite(second.expiry) ? second.expiry : Infinity));
  const unknownCerts = certExpiry?.filter(({ expiry }) => !Number.isFinite(expiry)).length;
  const expiring = certIssues?.filter(({ expiry }) => Number.isFinite(expiry)).length;
  const degradedCerts = certs.data?.filter((cert) => cert.degraded || cert.source === "self_signed").length ?? 0;
  const hotspotSummary = summarizeHotspots(hotspots.data);
  const gateHealth: Health = gateIssues?.some(({ issue }) => issue.tone === "bad") ? "bad" : gateIssues?.some(({ issue }) => issue.tone === "warn") ? "warn" : !managed?.length || unknownGates ? "unknown" : "ok";
  const certHealth: Health = certIssues?.some(({ expiry }) => expiry <= now) ? "bad" : expiring || degradedCerts ? "warn" : !certExpiry?.length || unknownCerts ? "unknown" : "ok";
  const categories = [
    { label: "VPS", health: gateHealth, detail: managed?.length === 0 ? "未纳管" : undefined },
    { label: "证书", health: certHealth, detail: certExpiry?.length === 0 ? "无库存" : undefined },
    { label: "热点", health: hotspotSummary.health, detail: hotspotSummary.legendDetail },
  ];
  const alerts = categories.filter(({ health }) => health === "bad" || health === "warn").length;
  const healthy = categories.filter(({ health }) => health === "ok").length;
  const unknown = categories.filter(({ health }) => health === "unknown").length;
  const observing = [gates, certs, hotspots].some((reading) => reading.loading);
  const hasError = [gates, certs, hotspots].some((reading) => Boolean(reading.error));
  const conclusion = alerts ? alerts + " 类运行告警" : healthy === categories.length ? "暂无运行异常" : observing ? "正在读取运行状态" : "观测尚未覆盖全部";
  const coverage = [
    unknownGates ? unknownGates + " 台 VPS 心跳未知" : "",
    unknownCerts ? unknownCerts + " 张证书有效期未知" : "",
    hotspotSummary.coverageNote ?? "",
  ].filter(Boolean).join(" · ");
  return { managed, online, unknownGates, gateIssues, certExpiry, certIssues, unknownCerts, expiring, hotspotSummary, categories, alerts, healthy, unknown, observing, hasError, conclusion, coverage };
}

function OverviewContent({ gates, certs, hotspots, demo = false, onDemo }: { gates: Reading<OverviewGate[]>; certs: Reading<OverviewCert[]>; hotspots: Reading<Hotspots>; demo?: boolean; onDemo?: () => void }) {
  const { key, hash } = useLocation();
  const scrolledTarget = useRef("");
  useEffect(() => {
    const target = hash.slice(1);
    if (target !== hotspotAnchor && !operations.some((operation) => target === operationAnchor(operation))) return;
    const marker = `${key}:${target}`;
    if (scrolledTarget.current === marker) return;
    const row = document.getElementById(target);
    if (!row) return;
    scrolledTarget.current = marker;
    row.scrollIntoView({ block: "start" });
    if (target !== hotspotAnchor) row.focus({ preventScroll: true });
  }, [key, hash, hotspots.data]);

  const now = Date.now();
  const {
    managed,
    online,
    unknownGates,
    gateIssues,
    certExpiry,
    certIssues,
    unknownCerts,
    expiring,
    hotspotSummary,
    categories,
    conclusion,
    coverage,
  } = computeHealthOverviewState(gates, certs, hotspots, now);
  const ratio = (count: number | undefined, total: number, unknown = 0) => `${count == null || (count === 0 && unknown > 0) ? "未知" : count} / ${total}`;

  return <div className="weir-observe-dashboard">
    <div className="stack min-w-0" data-tour="observe-readings">
      <SectionHeader flush title="健康总览" description={coverage || conclusion} actions={import.meta.env.DEV && onDemo ? <Button size="sm" variant="outline" className="shrink-0 whitespace-nowrap" onClick={onDemo}>演示数据</Button> : undefined} />
      <MetricStrip className="weir-observe-metrics" items={[
        { label: "VPS 在线 / 纳管", value: managed ? ratio(online, managed.length, unknownGates) : null, caption: unknownGates ? `${unknownGates} 台心跳未知` : undefined },
        { label: "到期风险 / 证书", value: certExpiry ? ratio(expiring, certExpiry.length, unknownCerts) : null, caption: unknownCerts ? `${unknownCerts} 张有效期未知` : "含已过期" },
        { label: "异常操作 / 已观测", value: hotspotSummary.metricValue, caption: hotspotSummary.metricCaption },
      ]} />
    </div>

    <aside className="weir-observe-health" aria-label="观测分类状态">
      <Card>
        <CardContent className="stack">
          <SectionHeader title="观测分类" flush />
          <InsetRows as="ul" className="weir-observe-legend">
            {categories.map(({ label, health, detail }) => <li key={label} className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)] py-[var(--weir-space-1)]"><span>{label}</span><Badge variant="status" tone={health === "unknown" ? "neutral" : health}>{health === "ok" ? "正常" : health === "unknown" ? detail ?? "未知" : "有告警"}</Badge></li>)}
          </InsetRows>
        </CardContent>
      </Card>
    </aside>

    <div className="weir-observe-inventory stack min-w-0">
      <Card>
        <CardContent className="stack">
          <SectionHeader title="VPS 状态" flush actions={!demo && <TextLink className="shrink-0 whitespace-nowrap" render={<Link to="/gates" />}>管理 VPS</TextLink>} />
          {!managed || !gateIssues ? <ReadingState reading={gates} /> : !managed.length ? <State empty="尚未纳管 VPS" detail="前往「管理 VPS」添加设备，收到心跳后即可看到在线状态。" />
            : gateIssues.length ? <>
              <small className="text-[var(--weir-ink-3)] tabular-nums">{managed.length - gateIssues.length} 台运行正常 · {gateIssues.length} 台有异常或待观测</small>
              <InsetRows>{gateIssues.map(({ gate, issue }) => <SetRow key={gate.id}
                title={demo ? gate.name : <ObjectLink to={{ type: "gate", id: gate.id }}>{gate.name}</ObjectLink>}
                description={<span className="break-words tabular-nums">{gate.state === "failed" && <>请查看配置回执 · </>}{gate.config_revision !== gate.applied_revision && <>已应用 r{gate.applied_revision}，目标 r{gate.config_revision} · </>}{Number.isFinite(timestamp(gate.last_seen_at)) ? `最近心跳 ${date(gate.last_seen_at)}` : "尚未收到心跳"}</span>}
                end={<Badge variant="status" tone={issue.tone} className="shrink-0 whitespace-nowrap">{issue.label}</Badge>} />)}
                {demo && managed.filter((gate) => !gateIssue(gate)).map((gate) => <SetRow key={gate.id} title={gate.name} description="配置已应用" end={<Badge variant="status" tone="neutral">在线</Badge>} />)}
              </InsetRows>
            </> : <State empty={`${managed.length} 台 VPS 运行正常`} detail="设备均在线，配置已应用。" />}
        </CardContent>
      </Card>

      <Card>
        <CardContent className="stack">
          <SectionHeader title="证书到期" flush actions={!demo && <TextLink className="shrink-0 whitespace-nowrap" render={<Link to="/system?tab=domain&setting=certs-manage" />}>管理证书</TextLink>} />
          {!certExpiry || !certIssues ? <ReadingState reading={certs} /> : !certExpiry.length ? <State empty="尚无证书" detail="添加证书后，这里会提醒即将到期或已过期的证书。" />
            : certIssues.length ? <>
              <small className="text-[var(--weir-ink-3)] tabular-nums">{certExpiry.length - certIssues.length} 张正常 · {expiring} 张到期风险{unknownCerts ? ` · ${unknownCerts} 张有效期未知` : ""}</small>
              <InsetRows>{certIssues.map(({ cert, expiry }) => <SetRow key={cert.id}
                title={demo ? cert.name || cert.domain : <ObjectLink to={{ type: "cert", id: cert.id }}>{cert.name || cert.domain}</ObjectLink>}
                description={<span className="tabular-nums">{Number.isFinite(expiry) ? `到期时间 ${date(cert.not_after)}` : "到期时间未知"}</span>}
                end={!Number.isFinite(expiry) ? <Badge variant="status" tone="neutral">未知</Badge> : expiry <= now ? <Badge variant="status" tone="bad">已过期</Badge> : <Badge variant="status" tone="warn">即将到期</Badge>} />)}
                {demo && certExpiry.filter(({ expiry, isExpiring }) => Number.isFinite(expiry) && !isExpiring).map(({ cert }) => <SetRow key={cert.id} title={cert.name} description={`到期时间 ${date(cert.not_after)}`} end={<Badge variant="status" tone="neutral">有效</Badge>} />)}
              </InsetRows>
            </> : <State empty={`${certExpiry.length} 张证书暂无到期风险`} detail="当前无即将到期或已过期的证书。" />}
        </CardContent>
      </Card>
    </div>

    <section id={hotspotAnchor} className="weir-observe-hotspots min-w-0">
      <Card>
        <CardContent className="stack">
          <SectionHeader title="运行热点" flush />
          <HotspotReading reading={hotspots} />
        </CardContent>
      </Card>
    </section>
  </div>;
}

function ReadingState({ reading }: { reading: Reading<unknown> }) {
  return <State loading={reading.loading} error={reading.error} onRetry={reading.retry} empty="观测状态未知" />;
}

function hotspotDescription(operation: HotspotOperation, item: Hotspot | undefined, steps: string[]) {
  if (operation === deadLetterOperation) {
    if (!item) return "未返回死信观测项";
    if (!isDeadLetterAlarm(item)) return "近 15 分钟无投影死信";
    return <span className="break-words">
      {item.calls} 次死信{item.failures > 0 ? ` · ${item.failures} 次记录失败` : ""} · 最大耗时 {milliseconds(item.max_ms)} · 最近异常 {item.last_anomaly_at ? date(item.last_anomaly_at) : "无"}
      {steps.length > 0 && <><br />失败步骤：{steps.join("、")}</>}
      {item.trace_id && <><br />trace <code className="break-all">{item.trace_id}</code></>}
    </span>;
  }
  if (!item || !item.calls) return "窗口内没有样本";
  return <span className="break-words">
    {item.calls} 次调用 · {item.failures} 失败 · {item.slow} 慢调用 · P95 {milliseconds(item.p95_ms)}
    <br />最大耗时 {milliseconds(item.max_ms)} · 最近异常 {item.last_anomaly_at ? date(item.last_anomaly_at) : "无"}
    {steps.length > 0 && <><br />失败步骤：{steps.join("、")}</>}
    {item.trace_id && <><br />trace <code className="break-all">{item.trace_id}</code></>}
  </span>;
}

function HotspotReading({ reading }: { reading: Reading<Hotspots> }) {
  if (!reading.data) return <ReadingState reading={reading} />;
  const items = reading.data.items ?? [];
  return <>
    <small>近 15 分钟 · 覆盖起点 {Number.isFinite(timestamp(reading.data.coverage_start)) ? date(reading.data.coverage_start) : "未知"}</small>
    <InsetRows>{operations.map((operation) => {
      const item = items.find((row) => row.operation === operation);
      const state = hotspotRowState(operation, item, true);
      const steps = (item?.failed_steps ?? []).map((step) => step.trim()).filter(Boolean).map(formatFailedStep);
      return <SetRow key={operation} id={operationAnchor(operation)}
        title={operationNames[operation]}
        description={hotspotDescription(operation, item, steps)}
        end={<Badge variant="status" tone={state.tone}>{state.status}</Badge>} />;
    })}</InsetRows>
  </>;
}

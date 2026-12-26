// 统一「关系与此刻」上下文面板（D1 / D4 / D8）：
// 在 VPS、节点、用户、订阅链接、落地代理、链式代理、CF 优选池详情顶部嵌入同一个 <ObjectContext type key />。
// 数据来自 /api/v1/objects/:type/:key/context 与 /api/v1/objects/health；
// 接口失败或缺失一律显示「未知 · 查看原因」并可点开 TraceSheet，严禁把在线推断为可达或用 0 冒充未知。
import { useMemo, useState, type CSSProperties } from "react";
import { Link } from "react-router-dom";
import {
  Badge,
  Button,
  Card,
  CardContent,
  CopyField,
  HealthStrip,
  Readout,
  SectionHeader,
  SkeletonLine,
  StatusLamp,
  TextLink,
  Timeline,
  TimelineItem,
  TraceSheet,
  type LampTone,
} from "@weir/ui";
import { ApiError } from "../api";
import { objectStatus, relativeTime } from "../lib/core";
import { bytes, date } from "../lib/models";
import {
  computeRouteLevel,
  healthBucketsByKey,
  objectLabels,
  useObjectContext,
  useObjectHealth,
  type HealthBucket,
  type ObjectContextData,
  type ObjectContextIssue,
  type ObjectContextLink,
  type ObjectHealthResponse,
  type ObjectType,
} from "../lib/objects";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { useIsAdmin } from "../lib/role";
import { ObjectLink } from "./object-link";

const relationLabels: Record<string, string> = {
  grant: "授权",
  default: "默认出口",
  route: "分流",
  chain: "链式",
  relay: "中转",
  serves: "承载",
  uses: "引用",
};

function controlMeta(control: ObjectContextData["reach"]["control"]): { label: string; tone: LampTone } {
  switch (control) {
    case "online":
      return { label: "控制通道在线", tone: "ok" };
    case "offline":
      return { label: "控制通道离线", tone: "warn" };
    default:
      return { label: "控制通道未知", tone: "unknown" };
  }
}

function probeMeta(probe: ObjectContextData["reach"]["probe"]): { label: string; tone: LampTone } {
  switch (probe) {
    case "ok":
      return { label: "实测可达", tone: "ok" };
    case "failed":
      return { label: "实测失败", tone: "bad" };
    case "untested":
      return { label: "未实测", tone: "unknown" };
    default:
      return { label: "实测未知", tone: "unknown" };
  }
}

function formatRate(bps: number | null | undefined): string | null {
  if (typeof bps !== "number" || !Number.isFinite(bps) || bps < 0) return null;
  return `${bytes(bps)}/s`;
}

function errorTraceId(err: unknown): string {
  if (err instanceof ApiError) {
    const t = err.extra?.trace_id;
    if (typeof t === "string" && t.trim()) return t.trim();
  }
  return "";
}

function errorSummary(err: unknown): string {
  if (err instanceof Error && err.message) return err.message;
  if (typeof err === "string" && err.trim()) return err.trim();
  return "读取对象上下文失败";
}

function RelationCapsules({ title, items }: { title: string; items: ObjectContextLink[] }) {
  return (
    <div className="min-w-0 space-y-1.5">
      <div className="text-fine font-medium text-[var(--weir-ink-3)]">{title}</div>
      {items.length === 0 ? (
        <span className="text-meta text-[var(--weir-ink-3)]">无</span>
      ) : (
        <div className="flex flex-wrap gap-[var(--weir-space-2)] touch:gap-y-[var(--weir-space-4)]">
          {items.map((item, idx) => {
            const rel = relationLabels[item.relation] ?? item.relation;
            const itemKey = `${item.ref.type}:${item.ref.key ?? item.ref.id ?? idx}:${item.relation}`;
            return (
              <span
                key={itemKey}
                className="inline-flex max-w-full items-center gap-1.5 rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-gap-9)] py-[var(--weir-gap-3)] text-meta"
              >
                <span className="shrink-0 text-fine text-[var(--weir-ink-3)]">{rel}</span>
                <ObjectLink to={item.ref} className="truncate font-medium" />
                {item.label && <span className="hidden truncate text-fine text-[var(--weir-ink-3)] sm:inline">· {item.label}</span>}
              </span>
            );
          })}
        </div>
      )}
    </div>
  );
}

type TraceModalState =
  | { kind: "issue"; issue: ObjectContextIssue }
  | { kind: "error"; title: string; message: string; traceId?: string; status?: number; code?: string }
  | null;

export interface ObjectContextProps {
  type: ObjectType;
  key?: string | number | null;
  /** 当对象主键用 id/objKey 传参时使用，兼容 JSX 保留属性名 key。 */
  objectKey?: string | number | null;
  compact?: boolean;
  className?: string;
  /** 仅用于开发环境演示或单元测试直传，生产挂载传 type 与 objectKey 即可。 */
  demoData?: {
    context: ObjectContextData | null;
    health?: ObjectHealthResponse | null;
    error?: string;
  };
}

export function ObjectContext({
  type,
  objectKey,
  compact = false,
  className,
  demoData,
}: ObjectContextProps) {
  const { masked } = usePrivacy();
  const isAdmin = useIsAdmin();
  const [traceState, setTraceState] = useState<TraceModalState>(null);

  const keyStr = objectKey == null ? "" : String(objectKey).trim();
  const useDemo = demoData !== undefined;

  const ctxQuery = useObjectContext(type, keyStr, { enabled: !useDemo && Boolean(keyStr) });
  const healthQuery = useObjectHealth(type, keyStr ? [keyStr] : [], { enabled: !useDemo && Boolean(keyStr) });

  const data = useDemo ? demoData.context : ctxQuery.data ?? null;
  const healthResp = useDemo ? demoData.health ?? null : healthQuery.data ?? null;
  const ctxError = useDemo ? demoData.error ?? null : ctxQuery.error;
  const isLoading = !useDemo && Boolean(keyStr) && ctxQuery.isPending;

  const healthBuckets: HealthBucket[] | null = useMemo(() => {
    const map = healthBucketsByKey(healthResp);
    return map.get(keyStr) ?? healthResp?.items?.[0]?.buckets ?? null;
  }, [healthResp, keyStr]);

  const maxRouteRate = useMemo(() => {
    let max = 0;
    for (const rc of data?.route_chain ?? []) {
      if (typeof rc.rate === "number" && Number.isFinite(rc.rate) && rc.rate > max) {
        max = rc.rate;
      }
    }
    return max;
  }, [data?.route_chain]);

  if (!useDemo && !keyStr) return null;

  const openErrorTrace = (title: string, err: unknown) => {
    const traceId = errorTraceId(err);
    setTraceState({
      kind: "error",
      title,
      message: errorSummary(err),
      traceId: traceId || undefined,
      status: err instanceof ApiError ? err.status : undefined,
      code: err instanceof ApiError ? err.code : undefined,
    });
  };

  if (isLoading) {
    return (
      <Card variant="inset" className={className} data-slot="object-context">
        <CardContent className="space-y-3 py-[var(--weir-space-3)]">
          <div className="flex items-center justify-between gap-3">
            <SkeletonLine className="h-5 w-40" />
            <SkeletonLine className="h-4 w-32" />
          </div>
          <SkeletonLine className="h-9 w-full" />
        </CardContent>
      </Card>
    );
  }

  if (ctxError || !data) {
    return (
      <>
        <Card variant="inset" className={className} data-slot="object-context">
          <CardContent className="flex flex-wrap items-center justify-between gap-[var(--weir-space-3)] py-[var(--weir-space-3)]">
            <div className="flex min-w-0 flex-wrap items-center gap-[var(--weir-space-2)]">
              <StatusLamp tone="unknown" label="未知" />
              <span className="text-body font-medium text-[var(--weir-ink)]">关系与此刻 · 未知</span>
              <span className="truncate text-meta text-[var(--weir-ink-3)]">
                {ctxError ? maskSensitiveText(errorSummary(ctxError), masked) : "暂无上下文数据"}
              </span>
            </div>
            <div className="flex shrink-0 items-center gap-[var(--weir-space-2)]">
              <Button
                type="button"
                size="xs"
                variant="outline"
                onClick={() => openErrorTrace(`${objectLabels[type]}上下文读取失败`, ctxError ?? "暂无数据")}
              >
                查看原因
              </Button>
              {!useDemo && (
                <Button type="button" size="xs" variant="ghost" onClick={() => void ctxQuery.refetch()}>
                  重试
                </Button>
              )}
            </div>
          </CardContent>
        </Card>
        <ContextTraceSheet
          state={traceState}
          onClose={() => setTraceState(null)}
          isAdmin={isAdmin}
          masked={masked}
        />
      </>
    );
  }

  const [stateLabel, stateTone, stateReason] = objectStatus(data.state);
  const ctrl = controlMeta(data.reach?.control ?? "unknown");
  const probe = probeMeta(data.reach?.probe ?? "unknown");
  const upRate = formatRate(data.live?.rate_up);
  const downRate = formatRate(data.live?.rate_down);
  const conns = typeof data.live?.conns === "number" && Number.isFinite(data.live.conns) ? data.live.conns : null;
  const issues = (data.issues ?? []).slice(0, 5);
  const routeChain = data.route_chain ?? [];

  return (
    <>
      <Card variant="inset" className={className} data-slot="object-context">
        <CardContent className="stack gap-[var(--weir-space-3)] py-[var(--weir-space-3)]">
          {/* 状态与 24 小时健康条 */}
          <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-3)]">
            <div className="flex min-w-0 flex-wrap items-center gap-[var(--weir-space-2)]">
              <StatusLamp tone={stateTone} label={stateLabel} />
              <strong className="text-body font-semibold text-[var(--weir-ink)]">{stateLabel}</strong>
              {stateReason && (
                <span className="min-w-0 break-words text-meta text-[var(--weir-ink-2)]">
                  {maskSensitiveText(stateReason, masked)}
                </span>
              )}
              {data.state?.observed_at && (
                <span className="text-fine text-[var(--weir-ink-3)]">
                  {relativeTime(data.state.observed_at)}
                </span>
              )}
            </div>
            <div className="flex shrink-0 flex-wrap items-center gap-[var(--weir-space-2)]">
              <HealthStrip
                buckets={healthBuckets}
                bucketsFrom={healthResp?.buckets_from}
                label={`${objectLabels[type]} 近 24 小时健康`}
              />
              {!useDemo && healthQuery.isError && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => openErrorTrace("24 小时健康条读取失败", healthQuery.error)}
                >
                  未知 · 查看原因
                </Button>
              )}
            </div>
          </div>

          {/* 诚实可达性（D4）：控制通道在线 与 实测可达 严格分开展示 */}
          <div className="grid gap-[var(--weir-space-2)] rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-3)] py-[var(--weir-space-2)] sm:grid-cols-2">
            <div className="flex min-w-0 items-center gap-[var(--weir-space-2)]">
              <StatusLamp tone={ctrl.tone} label={ctrl.label} />
              <div className="min-w-0">
                <div className="text-meta font-medium text-[var(--weir-ink)]">{ctrl.label}</div>
                <div className="text-fine text-[var(--weir-ink-3)]">
                  {data.reach?.control_at ? `心跳 ${relativeTime(data.reach.control_at)}（${date(data.reach.control_at)}）` : "心跳时间未知"}
                </div>
              </div>
            </div>
            <div className="flex min-w-0 items-center gap-[var(--weir-space-2)]">
              <StatusLamp tone={probe.tone} label={probe.label} />
              <div className="min-w-0">
                <div className="text-meta font-medium text-[var(--weir-ink)]">{probe.label}</div>
                <div className="truncate text-fine text-[var(--weir-ink-3)]" title={data.reach?.probe_reason || undefined}>
                  {data.reach?.probe_at
                    ? `探测 ${relativeTime(data.reach.probe_at)}${data.reach.probe_reason ? ` · ${maskSensitiveText(data.reach.probe_reason, masked)}` : ""}`
                    : data.reach?.probe_reason
                      ? maskSensitiveText(data.reach.probe_reason, masked)
                      : data.reach?.probe === "untested"
                        ? "未执行过外部连接探测"
                        : "探测时间未知"}
                </div>
              </div>
            </div>
          </div>

          {/* 此刻实时读数 */}
          <div className="grid grid-cols-2 gap-[var(--weir-space-3)] sm:grid-cols-4">
            <Readout label="当前连接" value={conns} />
            <Readout label="上行速率" value={upRate} />
            <Readout label="下行速率" value={downRate} />
            <Readout
              label="采样时间"
              value={data.live?.as_of ? relativeTime(data.live.as_of) : null}
              caption={data.live?.as_of ? date(data.live.as_of) : undefined}
            />
          </div>

          {/* 上下游对象胶囊（角色感知 ObjectLink） */}
          <div className="grid gap-[var(--weir-space-3)] border-t border-[var(--weir-line-soft)] pt-[var(--weir-space-3)] sm:grid-cols-2">
            <RelationCapsules title="上游" items={data.upstream ?? []} />
            <RelationCapsules title="下游" items={data.downstream ?? []} />
          </div>

          {/* 链路卡：后端对 link / node / user 返回 route_chain */}
          {!compact && routeChain.length > 0 && (
            <div className="space-y-2 border-t border-[var(--weir-line-soft)] pt-[var(--weir-space-3)]">
              <SectionHeader title="链路概览" size="sm" flush description="亮度反映真实采样速率；无采样保持静止。" />
              <div className="grid gap-[var(--weir-space-2)]">
                {routeChain.map((rc, idx) => {
                  const level = computeRouteLevel(rc.rate, maxRouteRate);
                  const rateLabel = formatRate(rc.rate) ?? "速率未知";
                  return (
                    <div
                      key={`${rc.client}:${rc.node.key ?? rc.node.id ?? idx}:${rc.exit?.key ?? rc.exit?.id ?? "direct"}`}
                      className="weir-route-card text-left"
                      data-slot="route-card"
                    >
                      <div className="min-w-0">
                        <div className="truncate text-body font-medium">{maskSensitiveText(rc.client || "客户端未知", masked)}</div>
                        <small>{rateLabel}</small>
                      </div>
                      <span
                        className="weir-route-stream"
                        style={{ "--level": String(level) } as CSSProperties}
                        aria-hidden="true"
                      />
                      <div className="min-w-0">
                        <div className="text-body font-medium">
                          <ObjectLink className="block max-w-full truncate" to={rc.gate} />
                        </div>
                        <small>
                          <ObjectLink className="block max-w-full truncate" to={rc.node} />
                        </small>
                      </div>
                      <span
                        className="weir-route-stream"
                        style={{ "--level": String(level) } as CSSProperties}
                        aria-hidden="true"
                      />
                      <div className="min-w-0">
                        <div className="text-body font-medium">
                          {rc.exit ? <ObjectLink className="block max-w-full truncate" to={rc.exit} /> : <span className="block truncate text-[var(--weir-ink-3)]">直连 / 默认出口</span>}
                        </div>
                        <small>{rc.exit ? objectLabels[rc.exit.type] : "出口未指定"}</small>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {/* 最近 24 小时问题（≤5） */}
          {!compact && (
            <div className="space-y-2 border-t border-[var(--weir-line-soft)] pt-[var(--weir-space-3)]">
              <SectionHeader title="最近 24 小时问题" size="sm" flush />
              {issues.length === 0 ? (
                <p className="m-0 text-meta text-[var(--weir-ink-3)]">近 24 小时没有记录到问题。</p>
              ) : (
                <Timeline label="最近问题">
                  {issues.map((issue, idx) => (
                    <TimelineItem
                      key={`${issue.at}:${issue.kind}:${issue.trace_id ?? idx}`}
                      time={issue.at ? date(issue.at) : null}
                      tone={issue.kind.includes("fail") || issue.kind.includes("error") || issue.kind.includes("down") ? "fail" : "neutral"}
                      title={maskSensitiveText(issue.summary, masked)}
                      description={
                        <span className="inline-flex flex-wrap items-center gap-2">
                          <Badge variant="soft" tone="neutral">{issue.kind}</Badge>
                          {issue.ref && <ObjectLink to={issue.ref} />}
                        </span>
                      }
                      trace={
                        issue.trace_id ? (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            onClick={() => setTraceState({ kind: "issue", issue })}
                          >
                            查看 trace
                          </Button>
                        ) : undefined
                      }
                    />
                  ))}
                </Timeline>
              )}
            </div>
          )}
        </CardContent>
      </Card>

      <ContextTraceSheet
        state={traceState}
        onClose={() => setTraceState(null)}
        isAdmin={isAdmin}
        masked={masked}
      />
    </>
  );
}

function ContextTraceSheet({
  state,
  onClose,
  isAdmin,
  masked,
}: {
  state: TraceModalState;
  onClose: () => void;
  isAdmin: boolean;
  masked: boolean;
}) {
  const isError = state?.kind === "error";
  const issue = state?.kind === "issue" ? state.issue : null;
  const traceId = state?.kind === "error" ? state.traceId : issue?.trace_id;

  return (
    <TraceSheet
      open={state !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={state?.kind === "error" ? state.title : "问题 trace 详情"}
      description={
        issue
          ? `${issue.at ? date(issue.at) : "时间未知"} · ${issue.kind}`
          : state?.kind === "error" && (state.status || state.code)
            ? `状态 ${state.status ?? "未知"}${state.code ? ` · 错误码 ${state.code}` : ""}`
            : undefined
      }
      footer={
        <>
          {isAdmin && (
            <Button
              type="button"
              variant="outline"
              render={<Link to="/ops/observe" onClick={onClose} />}
            >
              前往运行观测
            </Button>
          )}
          <Button type="button" onClick={onClose}>
            关闭
          </Button>
        </>
      }
    >
      {state && (
        <div className="stack gap-[var(--weir-space-3)]">
          <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-[var(--weir-space-3)] text-body">
            {maskSensitiveText(isError ? state.message : issue?.summary ?? "", masked)}
          </div>
          {issue?.ref && (
            <div className="flex items-center gap-2 text-meta">
              <span className="text-[var(--weir-ink-3)]">关联对象</span>
              <ObjectLink to={issue.ref} />
            </div>
          )}
          {traceId ? (
            <CopyField label="Trace ID" value={traceId} />
          ) : (
            <p className="m-0 text-meta text-[var(--weir-ink-3)]">本次记录未附带 trace_id。</p>
          )}
          {isAdmin && (
            <p className="m-0 text-meta text-[var(--weir-ink-3)]">
              可复制上方编号到{" "}
              <TextLink render={<Link to="/ops/observe" onClick={onClose} />}>运行观测</TextLink>{" "}
              核对完整任务与 Gate 时间线。
            </p>
          )}
        </div>
      )}
    </TraceSheet>
  );
}

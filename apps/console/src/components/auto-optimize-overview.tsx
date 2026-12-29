// 首页「线路与自优化」区块（仅管理员可见）。
// 查询显式设 retry: false，需要即时呈现加载 / 空 / 失败 / 无权限四种状态；403 时整块不渲染。
import type { ReactElement } from "react";
import { useQuery as useStrictQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import {
  Badge,
  Button,
  Card,
  CardContent,
  InsetRows,
  Notice,
  SectionHeader,
  SkeletonList,
  StatusLamp,
  TextLink,
} from "@weir/ui";
import {
  AUTO_OPTIMIZE_QUERY_KEYS,
  getAutoOptimizeOverview,
  isAutoOptimizeForbidden,
  type AutoOptimizeCounts24h,
} from "../lib/auto-optimize";
import {
  autoOptimizeCounts24hItems,
  describeAutoOptimizeOverview,
} from "../lib/auto-optimize-format";
import {
  AutoOptimizeModeBadge,
  ExpandableReasonText,
  InfoTooltip,
  PoolHealthRow,
  RecentRunColumn,
} from "./auto-optimize-overview-parts";
import { State } from "./feedback";

function WithErrorTooltip({
  error,
  children,
}: {
  error?: string;
  children: ReactElement;
}) {
  return <InfoTooltip text={error}>{children}</InfoTooltip>;
}

function Counts24hSummary({
  counts,
  error,
}: {
  counts?: AutoOptimizeCounts24h | null;
  error?: string;
}) {
  const items = autoOptimizeCounts24hItems(counts);
  return (
    <WithErrorTooltip error={counts == null ? error : ""}>
      <span
        className={
          "inline-flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 " +
          "text-meta tabular-nums text-[var(--weir-ink-2)]"
        }
      >
        <span className="whitespace-nowrap">近 24 小时：</span>
        {items.map((item) => (
          <span key={item.label} className="whitespace-nowrap">
            {item.text}
          </span>
        ))}
      </span>
    </WithErrorTooltip>
  );
}

export function AutoOptimizeOverview() {
  const q = useStrictQuery({
    queryKey: AUTO_OPTIMIZE_QUERY_KEYS.overview,
    queryFn: getAutoOptimizeOverview,
    retry: false,
    refetchInterval: false,
  });

  // 403 无权限时整块不渲染。
  if (q.error && isAutoOptimizeForbidden(q.error)) {
    return null;
  }

  const data = q.data;
  const view = data ? describeAutoOptimizeOverview(data) : null;
  const circuitOpen = view?.circuit.status === "open";

  return (
    <section
      id="overview-auto-optimize"
      aria-label="线路与自优化"
      className="stack min-w-0 scroll-mt-20"
      data-slot="overview-auto-optimize"
    >
      <SectionHeader
        flush
        title="线路与自优化"
        actions={
          <TextLink
            className="whitespace-nowrap"
            render={<Link to="/ops/observe?tab=laya#auto-optimize" />}
          >
            查看记录 →
          </TextLink>
        }
      />

      {q.isPending ? (
        <Card>
          <CardContent>
            <SkeletonList rows={3} lines={2} action={false} />
          </CardContent>
        </Card>
      ) : q.error || !data || !view ? (
        <Card>
          <CardContent>
            <State
              error={q.error ?? new Error("未能读取线路与自优化状态")}
              onRetry={() => void q.refetch()}
            />
          </CardContent>
        </Card>
      ) : (
        <Card className="min-w-0">
          <CardContent className="stack min-w-0 gap-[var(--weir-space-4)]">
            <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
              <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5">
                <span className="inline-flex items-center gap-1.5 text-meta text-[var(--weir-ink-2)]">
                  <span>模式</span>
                  <WithErrorTooltip
                    error={view.mode.unknown ? view.mode.error : ""}
                  >
                    <AutoOptimizeModeBadge mode={data.mode} />
                  </WithErrorTooltip>
                </span>
                <Counts24hSummary counts={view.counts} error={view.runsError} />
                <WithErrorTooltip
                  error={
                    view.pendingDraftsText === "未知"
                      ? view.pendingDraftsError
                      : ""
                  }
                >
                  <span className="text-meta tabular-nums text-[var(--weir-ink-2)]">
                    待确认草稿：{view.pendingDraftsText}
                  </span>
                </WithErrorTooltip>
              </div>
              <WithErrorTooltip
                error={
                  view.circuit.status === "unknown" ? view.circuit.error : ""
                }
              >
                <Badge
                  variant="status"
                  tone={view.circuit.tone}
                  className="shrink-0 whitespace-nowrap"
                >
                  <StatusLamp tone={view.circuit.lamp} />
                  {view.circuit.status === "unknown"
                    ? "熔断未知"
                    : view.circuit.label}
                </Badge>
              </WithErrorTooltip>
            </div>

            {circuitOpen && (
              <Notice tone="bad">
                <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-3 gap-y-2 sm:flex-nowrap">
                  <div className="min-w-0 flex-1">
                    <ExpandableReasonText
                      text={`熔断中：${data.circuit?.reason || "连续失败已触发熔断"}`}
                    />
                  </div>
                  <TextLink
                    className="shrink-0 whitespace-nowrap"
                    render={<Link to="/ops/observe?tab=laya#auto-optimize" />}
                  >
                    去处理
                  </TextLink>
                </div>
              </Notice>
            )}

            <div className="stack min-w-0 gap-2">
              <h3 className="m-0 text-meta font-semibold text-[var(--weir-ink-2)]">
                线路健康
              </h3>
              {view.poolsUnknown ? (
                <Notice tone="warn">
                  <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                    <div className="min-w-0 flex-1 break-words">
                      <strong>线路健康未知</strong>
                      {view.poolsError ? (
                        <span className="ml-2">{view.poolsError}</span>
                      ) : null}
                    </div>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="shrink-0 whitespace-nowrap"
                      busy={q.isFetching}
                      busyText="正在重试…"
                      onClick={() => void q.refetch()}
                    >
                      重试
                    </Button>
                  </div>
                </Notice>
              ) : view.pools.length === 0 ? (
                <p className="m-0 text-meta text-[var(--weir-ink-3)]">
                  没有需要统计的自动池
                </p>
              ) : (
                <Card variant="inset" className="overflow-hidden">
                  <CardContent>
                    <InsetRows as="ul">
                      {view.pools.map((pool) => (
                        <PoolHealthRow
                          key={pool.key}
                          pool={pool}
                          fallbackMinGates={data.min_independent_gates}
                        />
                      ))}
                    </InsetRows>
                  </CardContent>
                </Card>
              )}
            </div>

            <div className="stack min-w-0 gap-2">
              <h3 className="m-0 text-meta font-semibold text-[var(--weir-ink-2)]">
                最近记录
              </h3>
              <div className="grid min-w-0 items-start gap-[var(--weir-space-4)] md:grid-cols-2">
                <RecentRunColumn
                  title="影子记录"
                  runs={view.shadowRuns}
                  error={view.runsError}
                />
                <RecentRunColumn
                  title="已执行"
                  runs={view.executedRuns}
                  error={view.runsError}
                  showVerification
                />
              </div>
            </div>
          </CardContent>
        </Card>
      )}
    </section>
  );
}

// 运维页（运行观测 · AI 判断与费用）自优化记录与熔断条。
import { useMemo, useState } from "react";
import {
  useQuery as useStrictQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  Button,
  Card,
  CardContent,
  CopyButton,
  InsetRow,
  InsetRows,
  PageState,
  SectionHeader,
  Segmented,
  SkeletonList,
  useConfirm,
} from "@weir/ui";
import { clause } from "../api";
import { useRowAction } from "../lib/action";
import {
  AUTO_OPTIMIZE_QUERY_KEYS,
  AUTO_OPTIMIZE_RUN_FILTERS,
  canRevokeAutoOptimizeRun,
  getAutoOptimizeOverview,
  getAutoOptimizeRuns,
  isAutoOptimizeForbidden,
  isAutoOptimizeRevokeUnsaved,
  resetAutoOptimizeCircuit,
  revokeAutoOptimizeRun,
  type AutoOptimizeRun,
  type AutoOptimizeRunFilter,
} from "../lib/auto-optimize";
import {
  filterAutoOptimizeRuns,
  formatAutoOptimizeStepTitles,
} from "../lib/auto-optimize-format";
import { date } from "../lib/models";
import {
  AutoOptimizeModeBadge,
  AutoOptimizeStatusBadge,
  AutoOptimizeStepList,
  AutoOptimizeTarget,
  ExpandableReasonText,
} from "./auto-optimize-overview-parts";
import { AutoOptimizeCircuitBanner } from "./auto-optimize-circuit-banner";
import { State } from "./feedback";

function shortTrace(traceId: string): string {
  if (traceId.length <= 12) return traceId;
  return `${traceId.slice(0, 6)}…${traceId.slice(-4)}`;
}

export function AutoOptimizeRuns() {
  const queryClient = useQueryClient();
  const confirm = useConfirm();
  const [filter, setFilter] = useState<AutoOptimizeRunFilter>("all");
  const [circuitError, setCircuitError] = useState("");
  const [rowErrors, setRowErrors] = useState<
    Record<string, { text: string; needsRefresh?: boolean }>
  >({});

  const overviewQ = useStrictQuery({
    queryKey: AUTO_OPTIMIZE_QUERY_KEYS.overview,
    queryFn: getAutoOptimizeOverview,
    retry: false,
    refetchInterval: false,
  });

  const runsQ = useStrictQuery({
    queryKey: AUTO_OPTIMIZE_QUERY_KEYS.runs,
    queryFn: () => getAutoOptimizeRuns(50),
    retry: false,
    refetchInterval: false,
  });

  const invalidateAll = () =>
    Promise.all([
      queryClient.invalidateQueries({
        queryKey: AUTO_OPTIMIZE_QUERY_KEYS.runs,
      }),
      queryClient.invalidateQueries({
        queryKey: AUTO_OPTIMIZE_QUERY_KEYS.overview,
      }),
      queryClient.invalidateQueries({
        queryKey: AUTO_OPTIMIZE_QUERY_KEYS.settings,
      }),
    ]);

  const circuitAction = useRowAction<string>();

  const revokeAction = useRowAction<string>();

  const filteredRuns = useMemo(
    () => filterAutoOptimizeRuns(runsQ.data, filter),
    [runsQ.data, filter],
  );

  const forbidden =
    (overviewQ.error && isAutoOptimizeForbidden(overviewQ.error)) ||
    (runsQ.error && isAutoOptimizeForbidden(runsQ.error));

  if (forbidden) {
    return (
      <div className="stack min-w-0">
        <SectionHeader flush title="自优化记录" />
        <PageState
          kind="forbidden"
          title="无权查看自优化记录"
          detail="需要管理员权限才能查看自优化记录。"
        />
      </div>
    );
  }

  const circuit = overviewQ.data?.circuit;

  const handleResetCircuit = async () => {
    if (
      !(await confirm({
        title: "复位自优化熔断？",
        description:
          "复位后连续失败计数会清零，若当前模式为自动且仍满足护栏，后续任务会恢复自动执行。",
        confirmText: "复位熔断",
      }))
    ) {
      return;
    }
    setCircuitError("");
    await circuitAction.run(
      "reset",
      async () => {
        try {
          await resetAutoOptimizeCircuit();
          await invalidateAll();
        } catch (err) {
          setCircuitError(clause(err));
          throw err;
        }
      },
      "熔断已复位",
      { fail: "复位熔断失败" },
    );
  };

  const handleRevoke = async (run: AutoOptimizeRun) => {
    const stepTitles = formatAutoOptimizeStepTitles(run.steps);
    const affectedChange =
      [
        run.target?.trim(),
        stepTitles !== "未知" && stepTitles !== "无步骤" ? stepTitles : "",
      ]
        .filter(Boolean)
        .join(" · ") || null;
    if (
      !(await confirm({
        title: "撤销这次自优化改动？",
        description:
          "会按记录里的撤销步骤把改动还原；若当前配置已被其他操作改动，撤销可能失败。",
        confirmText: "确认撤销",
        tone: "danger",
        impact: [
          { label: "会断开的连接", value: null },
          { label: "影响的改动", value: affectedChange },
          { label: "客户端要做的", value: null },
        ],
      }))
    ) {
      return;
    }
    setRowErrors((prev) => {
      if (!(run.id in prev)) return prev;
      const next = { ...prev };
      delete next[run.id];
      return next;
    });
    await revokeAction.run(
      run.id,
      async () => {
        try {
          await revokeAutoOptimizeRun(run.id);
          await invalidateAll();
        } catch (err) {
          if (isAutoOptimizeRevokeUnsaved(err)) {
            setRowErrors((prev) => ({
              ...prev,
              [run.id]: {
                text: err.message,
                needsRefresh: true,
              },
            }));
            throw err;
          }
          setRowErrors((prev) => ({
            ...prev,
            [run.id]: { text: clause(err) },
          }));
          throw err;
        }
      },
      "已撤销该条自优化改动",
      { fail: "撤销失败" },
    );
  };

  return (
    <div
      className="stack min-w-0 gap-[var(--weir-space-3)]"
      data-slot="auto-optimize-runs"
    >
      <SectionHeader
        flush
        title="自优化记录"
        actions={
          <Segmented
            aria-label="自优化记录筛选"
            value={filter}
            onValueChange={setFilter}
            options={AUTO_OPTIMIZE_RUN_FILTERS}
            size="sm"
          />
        }
      />

      {overviewQ.isPending ? (
        <SkeletonList rows={1} lines={1} action={false} />
      ) : overviewQ.error ? (
        <State
          error={overviewQ.error}
          onRetry={() => void overviewQ.refetch()}
        />
      ) : (
        <AutoOptimizeCircuitBanner
          circuit={circuit}
          circuitError={overviewQ.data?.circuit_error}
          actionError={circuitError}
          resetBusy={circuitAction.isBusy("reset")}
          onReset={() => void handleResetCircuit()}
        />
      )}

      {runsQ.isPending ? (
        <Card>
          <CardContent>
            <SkeletonList rows={3} lines={2} action />
          </CardContent>
        </Card>
      ) : runsQ.error ? (
        <State error={runsQ.error} onRetry={() => void runsQ.refetch()} />
      ) : (runsQ.data ?? []).length === 0 ? (
        <State
          empty="还没有自优化运行记录"
          detail="启用影子或自动模式后，记录会显示在这里。"
        />
      ) : filteredRuns.length === 0 ? (
        <State empty="当前筛选下没有记录" />
      ) : (
        <Card className="overflow-hidden">
          <CardContent>
            <InsetRows as="ul">
            {filteredRuns.map((run) => {
              const rowError = rowErrors[run.id];
              const canRevoke = canRevokeAutoOptimizeRun(run);
              return (
                <InsetRow
                  as="li"
                  key={run.id}
                  className="grid min-w-0 gap-1.5"
                >
                  <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                      <AutoOptimizeModeBadge mode={run.mode} />
                      <AutoOptimizeStatusBadge status={run.status} />
                      <strong className="min-w-0 truncate text-body font-medium text-[var(--weir-ink)]">
                        <AutoOptimizeTarget target={run.target} />
                      </strong>
                    </div>
                    {canRevoke && (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        className="shrink-0 whitespace-nowrap"
                        busy={revokeAction.isBusy(run.id)}
                        busyText="正在撤销…"
                        disabled={
                          revokeAction.isBusy() &&
                          !revokeAction.isBusy(run.id)
                        }
                        onClick={() => void handleRevoke(run)}
                      >
                        撤销
                      </Button>
                    )}
                  </div>
                  <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-meta text-[var(--weir-ink-2)]">
                    <span className="tabular-nums text-[var(--weir-ink-3)]">
                      {date(run.created_at)}
                    </span>
                    <span aria-hidden>·</span>
                    <AutoOptimizeStepList steps={run.steps} />
                  </div>
                  {run.reason && (
                    <ExpandableReasonText
                      text={run.reason}
                      className="text-meta text-[var(--weir-ink-3)]"
                    />
                  )}
                  {run.trace_id && (
                    <div className="flex min-w-0 flex-wrap items-center gap-2 text-fine text-[var(--weir-ink-3)]">
                      <code className="tabular-nums">
                        {shortTrace(run.trace_id)}
                      </code>
                      <CopyButton
                        size="icon-xs"
                        variant="ghost"
                        value={run.trace_id}
                        aria-label="复制 trace ID"
                      />
                    </div>
                  )}
                  {rowError && (
                    <div
                      role="alert"
                      className="flex min-w-0 flex-wrap items-center gap-2 text-meta text-[var(--weir-bad-ink)]"
                    >
                      <span className="min-w-0 break-words">
                        {rowError.text}
                      </span>
                      {rowError.needsRefresh && (
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          className="shrink-0 whitespace-nowrap"
                          onClick={() => void invalidateAll()}
                        >
                          刷新
                        </Button>
                      )}
                    </div>
                  )}
                </InsetRow>
              );
            })}
          </InsetRows>
          </CardContent>
        </Card>
      )}
    </div>
  );
}

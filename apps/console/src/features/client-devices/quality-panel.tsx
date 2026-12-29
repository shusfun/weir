import { Fragment } from "react";
import {
  Card,
  PageState,
  Segmented,
  SkeletonTable,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@weir/ui";
import { api, ApiError } from "../../api";
import { State } from "../../components/feedback";
import { useQuery } from "../../lib/query";
import type { QualityHours, QualityView } from "./types";
import {
  groupQualityByOperator,
  qualityCells,
  qualityHoursOptions,
} from "./view-model";

export function QualityPanel({
  hours,
  onHoursChange,
}: {
  hours: QualityHours;
  onHoursChange: (next: QualityHours) => void;
}) {
  const quality = useQuery({
    queryKey: ["client-quality", hours],
    queryFn: () => api(`/me/client-quality?hours=${hours}`) as Promise<QualityView>,
    refetchInterval: 60_000,
  });

  const forbidden = quality.error instanceof ApiError && quality.error.status === 403;
  const groups = groupQualityByOperator(quality.data?.rows ?? []);

  return (
    <div className="stack">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Segmented
          aria-label="时间范围"
          size="sm"
          fullWidth="mobile"
          value={String(hours)}
          options={qualityHoursOptions}
          onValueChange={(next) => onHoursChange(Number(next) as QualityHours)}
        />
        {quality.data && (
          <small className="text-meta text-[var(--weir-ink-2)] tabular-nums">
            样本少于 {quality.data.min_samples} 次显示「样本不足」
          </small>
        )}
      </div>

      {forbidden ? (
        <PageState
          kind="forbidden"
          title="无权查看线路质量"
          detail="当前账户没有权限查看客户端线路质量汇总。"
        />
      ) : quality.error ? (
        <State error={quality.error} onRetry={() => void quality.refetch()} />
      ) : quality.isPending ? (
        <State
          loading
          skeleton={
            <SkeletonTable
              columns={["线路名", "设备数", "成功率", "p50", "p90", "断流次数"]}
              rows={5}
            />
          }
        />
      ) : groups.length === 0 ? (
        <PageState
          kind="empty"
          title="还没有线路质量数据"
          detail="配对的客户端上报后会在这里按运营商汇总。"
        />
      ) : (
        <Card className="overflow-hidden p-0">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>线路名</TableHead>
                <TableHead className="max-sm:hidden text-right">设备数</TableHead>
                <TableHead className="text-right">成功率</TableHead>
                <TableHead className="text-right">p50</TableHead>
                <TableHead className="max-sm:hidden text-right">p90</TableHead>
                <TableHead className="max-md:hidden text-right">断流次数</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {groups.map((group) => (
                <Fragment key={group.key}>
                  <TableRow data-group-row>
                    <TableCell colSpan={6}>{group.heading}</TableCell>
                  </TableRow>
                  {group.rows.map((row) => {
                    const cells = qualityCells(row);
                    const cellClass = cells.insufficient
                      ? "text-[var(--weir-ink-2)]"
                      : "text-[var(--weir-ink)] tabular-nums";
                    return (
                      <TableRow key={`${group.key}:${row.line}`}>
                        <TableCell className="min-w-0">
                          <div className="flex flex-col gap-0.5">
                            <span className="truncate font-medium text-[var(--weir-ink)]">
                              {row.line}
                            </span>
                            <small className="text-meta text-[var(--weir-ink-2)] tabular-nums sm:hidden">
                              {row.devices} 台设备 · 断流 {row.drops} · p90 {cells.p90}
                            </small>
                          </div>
                        </TableCell>
                        <TableCell className="max-sm:hidden text-right tabular-nums text-[var(--weir-ink-2)]">
                          {row.devices}
                        </TableCell>
                        <TableCell className={`whitespace-nowrap text-right ${cellClass}`}>
                          {cells.successRate}
                        </TableCell>
                        <TableCell className={`whitespace-nowrap text-right ${cellClass}`}>
                          {cells.p50}
                        </TableCell>
                        <TableCell className={`max-sm:hidden whitespace-nowrap text-right ${cellClass}`}>
                          {cells.p90}
                        </TableCell>
                        <TableCell className="max-md:hidden text-right tabular-nums text-[var(--weir-ink-2)]">
                          {row.drops}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </Fragment>
              ))}
            </TableBody>
          </Table>
        </Card>
      )}
    </div>
  );
}

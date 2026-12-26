import { Card, PageState, Pager, SectionHeader, SkeletonTable, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@weir/ui";
import { api } from "../../api";
import { liveRefetch, useQuery } from "../../lib/query";
import { State } from "../../components/feedback";
import { shortDateTime } from "../../lib/models";
import { GrantSummary, GrantSyncStatus } from "./grant";
import type { CodePage } from "./types";

export function RedemptionHistory({ page, onPage }: { page: number; onPage: (page: number) => void }) {
  const history = useQuery({
    queryKey: ["me-redemptions", page],
    queryFn: () => api(`/me/redemptions?page=${page}`) as Promise<CodePage>,
    refetchInterval: (q) => (q.state.data?.items.some((c) => c.synchronization === "pending") ? liveRefetch(5000, 60_000) : false),
  });
  return (
    <div className="stack">
      <SectionHeader flush title="兑换历史" description="按兑换时间排列，权益以当时签发的套餐快照为准。" />
      {history.isPending || history.error ? (
        <State
          loading={history.isPending}
          error={history.error}
          onRetry={() => history.refetch()}
          skeleton={<SkeletonTable columns={["编号", "包含权益", "同步状态", "兑换时间"]} rows={3} lines={1} />}
        />
      ) : !history.data.items.length ? (
        <PageState size="sm" kind="empty" title="还没有兑换记录" detail="成功兑换的权益会保留在这里。" />
      ) : (
        <Card className="overflow-hidden p-0">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>编号</TableHead>
                <TableHead>包含权益</TableHead>
                <TableHead>同步状态</TableHead>
                <TableHead className="text-right">兑换时间</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {history.data.items.map((c) => (
                <TableRow key={c.id}>
                  <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums">#{c.id}</TableCell>
                  <TableCell>
                    <div className="space-y-0.5">
                      <div className="text-body"><GrantSummary grant={c.grant} /></div>
                      <small className="text-fine text-[var(--weir-ink-3)]">{c.plan_id ? "附带套餐" : "无附带套餐"}</small>
                    </div>
                  </TableCell>
                  <TableCell className="whitespace-nowrap"><GrantSyncStatus value={c.synchronization} /></TableCell>
                  <TableCell className="whitespace-nowrap text-right font-[family-name:var(--weir-mono)] text-meta tabular-nums">{shortDateTime(c.used_at ?? undefined)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      )}
      {!history.isPending && !history.error && (history.data?.total ?? 0) > 0 && (
        <Pager page={page} pageSize={50} total={history.data?.total} busy={history.isFetching} onPage={onPage} />
      )}
    </div>
  );
}

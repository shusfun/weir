// Laya 运维闭环的草稿记录：体检、断线、实测、内核异常后系统自动判断与起草的每一次经过。
// 草稿本身仍在铃铛和确认窗里处理；这里只看来龙去脉，不提供绕过确认的执行入口。
import {
  Badge,
  Button,
  Collapsible,
  Notice,
  PageState,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@weir/ui";
import { ApiError, api, errorMessage } from "../../api";
import { useQuery } from "../../lib/query";
import { date } from "../../lib/models";
import { autoOptimizeStatusMeta } from "../../lib/auto-optimize-format";
import { State } from "../../components/feedback";
import { ObjectLink } from "../../components/object-link";
import { reopenDrafts } from "../../components/draft-confirm";

export type OpsRecord = {
  id: string;
  gate_id: number;
  gate: string;
  origin: string;
  detail: string;
  trace_id: string;
  status: string;
  reason?: string;
  confidence?: number;
  conclusion?: string;
  tool_calls?: string[];
  draft_id?: string;
  created_at: string;
};

export type OpsRecordsResponse = {
  items: OpsRecord[];
  corrupt_count: number | null;
};

export async function fetchOpsRecords(
  signal?: AbortSignal,
): Promise<OpsRecordsResponse> {
  const res = (await api("/admin/ops/records", "GET", undefined, {
    signal,
  })) as { items?: OpsRecord[]; corrupt_count?: unknown } | null;
  if (!res || !Array.isArray(res.items)) {
    throw new ApiError(errorMessage("invalid_response"), "invalid_response", 200);
  }
  const rawCorrupt = res.corrupt_count;
  const corrupt_count =
    typeof rawCorrupt === "number" &&
    Number.isInteger(rawCorrupt) &&
    rawCorrupt >= 0
      ? rawCorrupt
      : null;
  return { items: res.items, corrupt_count };
}

export function OpsRecordsCorruptNotice({
  corruptCount,
}: {
  corruptCount: number | null;
}) {
  if (corruptCount === null) {
    return (
      <Notice tone="warn" className="my-[var(--weir-space-2)]">
        损坏数量未知
      </Notice>
    );
  }
  if (corruptCount > 0) {
    return (
      <Notice tone="warn" className="my-[var(--weir-space-2)]">
        有 {corruptCount} 条记录损坏无法读取
      </Notice>
    );
  }
  return null;
}

const origins: Record<string, string> = {
  "gate.offline": "VPS 断线",
  "kernel.crash": "内核异常退出",
  "node.test": "节点实测失败",
  "host.health": "体检异常",
};

const AI_ROUTE_ORIGIN_PREFIX = "ai.route.";
const aiRouteKindLabels: Record<string, string> = {
  ai_multi_hop: "多跳中转",
  ai_split_exit: "多出口分裂",
  ai_rate_limited: "混入限速机或中心机",
  ai_exit_down: "固定落地失效",
  ai_exit_expiring: "固定落地临近到期",
  ai_direct_looping: "业务域名绕圈",
};

export function formatOpsOrigin(origin: string): string {
  const known = origins[origin];
  if (known) return known;
  if (origin.startsWith(AI_ROUTE_ORIGIN_PREFIX)) {
    const kind = origin.slice(AI_ROUTE_ORIGIN_PREFIX.length);
    const label = aiRouteKindLabels[kind];
    if (label) return `AI 线路异常（${label}）`;
    return `AI 线路异常（未知类型 ${kind || "未知"}）`;
  }
  return origin;
}

type Tone = "neutral" | "ok" | "warn" | "bad" | "info";
const states: Record<string, [string, Tone]> = {
  judging: ["Laya 判断中", "info"],
  drafting: ["dsh 起草中", "info"],
  not_needed: ["不需要处理", "neutral"],
  no_draft: ["没有起草", "neutral"],
  unknown: ["未知", "warn"],
  pending: ["待确认", "warn"],
  expired: ["已过期", "neutral"],
  discarded: ["已放弃", "neutral"],
};

export function OpsRecords({ defaultOpen = false }: { defaultOpen?: boolean } = {}) {
  const q = useQuery({
    queryKey: ["ops-records"],
    queryFn: ({ signal }) => fetchOpsRecords(signal),
  });
  const forbidden = q.error instanceof ApiError && q.error.status === 403;
  const items = q.data?.items ?? [];
  const corruptCount = q.data ? q.data.corrupt_count : null;
  return (
    <Collapsible title="运维草稿记录" defaultOpen={defaultOpen} data-tour="ops-records">
      <p className="text-meta text-[var(--weir-ink-3)]">
        断线、内核异常、实测失败或体检发现 DNS 污染时，系统先让 Laya
        判断，需要处理才让 dsh 起草宿主修复。草稿要你确认；执行前 Laya
        复判，执行后复测，变差自动回退。同一台 VPS 同一原因 30
        分钟内只处理一次，记录保留 7 天。
      </p>
      {forbidden ? (
        <PageState
          kind="forbidden"
          title="无权查看运维草稿记录"
          detail="需要管理员权限才能查看运维草稿记录。"
        />
      ) : q.isPending || q.error ? (
        <State
          loading={q.isPending}
          error={q.error}
          onRetry={() => q.refetch()}
        />
      ) : (
        <>
          <OpsRecordsCorruptNotice corruptCount={corruptCount} />
          {items.length === 0 ? (
            <State
              empty={
                corruptCount !== null && corruptCount > 0
                  ? `有 ${corruptCount} 条记录损坏无法读取，暂无可读记录`
                  : "还没有运维草稿记录"
              }
            />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>时间与原因</TableHead>
                  <TableHead>结果</TableHead>
                  <TableHead>dsh 结论</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((r) => {
                  const exclusive = states[r.status];
                  const { label, tone } = exclusive
                    ? { label: exclusive[0], tone: exclusive[1] }
                    : autoOptimizeStatusMeta(r.status);
                  return (
                    <TableRow key={r.id}>
                      <TableCell>
                        {date(r.created_at)} · {formatOpsOrigin(r.origin)}
                        <small className="block">
                          <ObjectLink
                            to={{ type: "gate", id: r.gate_id, name: r.gate }}
                          />
                        </small>
                        <small className="block break-all text-meta">
                          {r.detail}
                        </small>
                      </TableCell>
                      <TableCell>
                        <Badge variant="soft" tone={tone}>
                          {label}
                        </Badge>
                        {r.reason && (
                          <small className="block text-meta">{r.reason}</small>
                        )}
                        {typeof r.confidence === "number" &&
                        Number.isFinite(r.confidence) ? (
                          <small className="block text-meta">
                            Laya 置信度 {Math.round(r.confidence * 100)}%
                          </small>
                        ) : null}
                        {r.status === "pending" && (
                          <Button variant="ghost" size="sm" onClick={reopenDrafts}>
                            打开确认窗
                          </Button>
                        )}
                      </TableCell>
                      <TableCell>
                        {r.conclusion ? (
                          <Collapsible title="查看对话结论">
                            <p className="whitespace-pre-wrap">{r.conclusion}</p>
                            {(r.tool_calls?.length ?? 0) > 0 && (
                              <small className="block text-meta">
                                调用的工具：{r.tool_calls!.join("、")}
                              </small>
                            )}
                          </Collapsible>
                        ) : (
                          <span className="text-meta">
                            {r.status === "judging" || r.status === "not_needed"
                              ? "没有调用 dsh"
                              : "未知"}
                          </span>
                        )}
                        <small className="block break-all text-meta">
                          关联 {r.trace_id}
                        </small>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
        </>
      )}
    </Collapsible>
  );
}

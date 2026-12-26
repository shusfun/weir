import { useState } from "react";
import { Link } from "react-router-dom";
import { Badge, Button, Card, PageHeader, PageState, Pager, SkeletonTable, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, useConfirm } from "@weir/ui";
import { Plus } from "lucide-react";
import { api, ApiError } from "../api";
import { useQuery } from "../lib/query";
import { useRowAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import { shortDate, shortDateTime } from "../lib/models";
import { State } from "../components/feedback";
import { CodeForm } from "../features/accounts/code-form";
import { codeStatuses, codeStatusTone } from "../features/accounts/code-list";
import { GrantSummary } from "../features/accounts/grant";
import type { AccessCode, CodePage, Plan } from "../features/accounts/types";

export function MyCodesPage({ canIssueCodes }: { canIssueCodes?: boolean }) {
  const [open, setOpen] = useState(false);
  const [page, setPage] = useState(1);
  const blockedByProp = canIssueCodes === false;
  const plans = useQuery({
    queryKey: ["my-access-code-plans"],
    enabled: !blockedByProp,
    queryFn: () => api("/me/access-code-plans") as Promise<{ items: Plan[]; daily_limit: number }>,
  });
  const codes = useQuery({
    queryKey: ["my-access-codes", page],
    enabled: !blockedByProp && !plans.error,
    queryFn: () => api(`/me/access-codes?page=${page}`) as Promise<CodePage>,
  });
  const revoke = useRowAction<number>({ refetch: codes.refetch });
  const confirm = useConfirm();
  const forbidden = blockedByProp || (plans.error instanceof ApiError && plans.error.status === 403);
  useConsoleContext({
    page: "发放兑换码",
    ...(codes.data ? { list: { total: codes.data.total, items: codes.data.items.slice(0, 20).map((c) => ({ type: "access_code", id: c.id, name: `兑换码 #${c.id}` })) } } : {}),
  });
  const revokeCode = async (id: number) => {
    if (await confirm({ title: `撤销兑换码 #${id}？`, description: "撤销后不能再使用，已经兑换的授权不受影响。", tone: "danger", confirmText: "撤销" })) revoke.run(id, () => api(`/me/access-codes/${id}`, "DELETE"));
  };
  return <div className="stack">
    <PageHeader
      size="data"
      title="发放兑换码"
      description={forbidden ? "管理已授权套餐的兑换码。" : plans.data ? <span className="weir-sum"><span>今日上限 <b className="tabular-nums">{plans.data.daily_limit}</b> 个</span>{codes.data && <span>共 <b className="tabular-nums">{codes.data.total}</b> 个记录</span>}</span> : "管理已授权套餐的兑换码"}
      actions={!forbidden ? <Button className="whitespace-nowrap" disabled={!plans.data || plans.data.items.length === 0} onClick={() => setOpen(true)}><Plus />生成兑换码</Button> : undefined}
    />
    {forbidden ? (
      <PageState
        kind="forbidden"
        title="无权访问发放兑换码"
        detail="你的账户尚未获得发码权限。如需代发兑换码，请联系管理员为你授权可用套餐和每日上限。"
        action={<Button variant="outline" className="whitespace-nowrap" render={<Link to="/links" />}>返回我的订阅</Button>}
      />
    ) : plans.error ? (
      <State error={plans.error} onRetry={() => void plans.refetch()} />
    ) : codes.error ? (
      <State error={codes.error} onRetry={() => void codes.refetch()} />
    ) : plans.isPending || codes.isPending ? (
      <State
        loading
        skeleton={<SkeletonTable columns={["编号", "包含权益", "状态", "时间", <span className="sr-only">操作</span>]} rows={4} lines={2} />}
      />
    ) : (codes.data?.items ?? []).length === 0 ? (
      <PageState
        kind="empty"
        title={plans.data.items.length === 0 ? "暂无可发放的套餐预设" : "还没有发放过兑换码"}
        detail={plans.data.items.length === 0 ? "管理员尚未为你授权任何启用中的套餐预设。" : "点击右上角「生成兑换码」开始发放。"}
      />
    ) : (
      <>
        <Card className="overflow-hidden p-0">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>编号</TableHead>
                <TableHead>包含权益</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>时间</TableHead>
                <TableHead className="text-right"><span className="sr-only">操作</span></TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {codes.data.items.map((code: AccessCode) => (
                <TableRow key={code.id}>
                  <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums">#{code.id}</TableCell>
                  <TableCell><div className="text-meta text-[var(--weir-ink-2)]"><GrantSummary grant={code.grant} /></div></TableCell>
                  <TableCell className="whitespace-nowrap"><Badge variant="status" tone={codeStatusTone(code.status)}>{codeStatuses[code.status]}</Badge></TableCell>
                  <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] text-meta tabular-nums">
                    <div>创建 {shortDateTime(code.created_at)}</div>
                    <small className="text-[var(--weir-ink-3)]">{code.used_at ? `领用 ${shortDateTime(code.used_at)}` : code.expires_at ? `有效至 ${shortDate(code.expires_at)}` : "长期有效"}</small>
                  </TableCell>
                  <TableCell className="whitespace-nowrap text-right">
                    {code.status === "unused" ? <Button size="sm" variant="ghost" className="whitespace-nowrap" disabled={revoke.isBusy()} busy={revoke.isBusy(code.id)} onClick={() => void revokeCode(code.id)}>撤销</Button> : <span className="text-meta text-[var(--weir-ink-3)]">—</span>}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
        {(codes.data?.total ?? 0) > 0 && (
          <Pager page={page} pageSize={50} total={codes.data.total} busy={codes.isFetching} onPage={setPage} />
        )}
      </>
    )}
    {open && plans.data && <CodeForm plans={plans.data.items} basePath="/me/access-codes" close={() => setOpen(false)} saved={() => { setPage(1); void codes.refetch(); }} />}
  </div>;
}

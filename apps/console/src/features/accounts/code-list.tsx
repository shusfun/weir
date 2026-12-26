import { Badge, Button, Card, PageState, Pager, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SkeletonTable, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, useConfirm } from "@weir/ui";
import { api } from "../../api";
import { useQuery } from "../../lib/query";
import { useRowAction } from "../../lib/action";
import { useConsoleContext } from "../../lib/console-context";
import { ObjectLink, dataObject } from "../../components/object-link";
import { State } from "../../components/feedback";
import { shortDate, shortDateTime } from "../../lib/models";
import { GrantSummary, GrantSyncStatus } from "./grant";
import type { AccessCode, CodePage, Plan } from "./types";

export const codeKinds = { invite: "邀请码", redeem: "兑换码" };
export const codeStatuses = { unused: "待使用", used: "已领用", revoked: "已撤销", expired: "已过期" };
export const codeStatusTone = (status: AccessCode["status"]): "ok" | "warn" | "neutral" => (status === "unused" ? "ok" : status === "expired" || status === "revoked" ? "warn" : "neutral");
export type CodeFilters = { kind: string; status: string; plan_id: string; id: string; page: number };

export function CodeList({ plans, filters, onChange }: { plans: Plan[]; filters: CodeFilters; onChange: (next: Partial<CodeFilters>) => void; onCreatePlan?: () => void }) {
  const query = new URLSearchParams({ page: String(filters.page) });
  for (const key of ["kind", "status", "plan_id", "id"] as const) if (filters[key]) query.set(key, filters[key]);
  const codes = useQuery({ queryKey: ["access-codes", query.toString()], queryFn: () => api(`/admin/access-codes?${query}`) as Promise<CodePage> });
  // 领用人显示用户名：与用户页共用缓存；用户已删除时如实说明
  const users = useQuery({ queryKey: ["users"], enabled: !!codes.data?.items.some((c) => c.used_by), queryFn: async () => (await api("/admin/users")).items as { id: number; name: string; email: string }[] });
  const userName = (id: number) => {
    const u = users.data?.find((x) => x.id === id);
    if (u) return u.name || u.email;
    if (users.isPending) return "正在读取用户";
    if (users.error) return `读取失败（用户 #${id}）`;
    return "已删除的用户";
  };
  const hasFilters = Boolean(filters.kind || filters.status || filters.plan_id || filters.id);
  const revoke = useRowAction<number>({ refetch: codes.refetch });
  const confirm = useConfirm();
  useConsoleContext({ list: { total: codes.data?.total, items: (codes.data?.items ?? []).map((c) => ({ type: "access_code", id: c.id, name: `${codeKinds[c.kind]} #${c.id}` })) } });
  const revokeCode = async (c: AccessCode) => {
    if (await confirm({ title: `撤销${codeKinds[c.kind]} #${c.id}？`, description: "撤销后不能再用，已经发放的授权不受影响。", tone: "danger", confirmText: "撤销" })) revoke.run(c.id, () => api(`/admin/access-codes/${c.id}`, "DELETE"));
  };
  return <div className="stack" data-tour="account-codes">
    <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)]">
      <Segmented
        aria-label="类型筛选"
        overflow="wrap"
        value={filters.kind}
        onValueChange={(kind) => onChange({ kind, page: 1 })}
        options={[["", "全部类型"], ["redeem", "兑换码"], ["invite", "邀请码"]] as const}
      />
      <Segmented
        aria-label="状态筛选"
        overflow="wrap"
        value={filters.status}
        onValueChange={(status) => onChange({ status, page: 1 })}
        options={[["", "全部状态"], ["unused", "待使用"], ["used", "已领用"], ["expired", "已过期"], ["revoked", "已撤销"]] as const}
      />
      {plans.length > 0 && (
        <Select value={filters.plan_id || "all"} onValueChange={(v) => onChange({ plan_id: v === "all" ? "" : v ?? "", page: 1 })}>
          <SelectTrigger aria-label="按套餐预设筛选" className="min-w-[161px] max-w-full">
            <SelectValue>{plans.find((p) => String(p.id) === filters.plan_id)?.name ?? "全部套餐预设"}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部套餐预设</SelectItem>
            {plans.map((p) => <SelectItem key={p.id} value={String(p.id)}>{p.name}</SelectItem>)}
          </SelectContent>
        </Select>
      )}
    </div>
    {codes.isPending || codes.error ? (
      <State
        loading={codes.isPending}
        error={codes.error}
        onRetry={() => codes.refetch()}
        skeleton={<SkeletonTable columns={["编号与类型", "包含权益", "状态与领用", "时间", <span className="sr-only">操作</span>]} rows={4} lines={2} />}
      />
    ) : !codes.data.items.length ? (
      <PageState
        kind="empty"
        title={hasFilters ? "没有符合条件的兑换码" : plans.length === 0 ? "还没有兑换码与套餐预设" : "还没有生成兑换码"}
        detail={hasFilters ? "调整上方筛选条件，或清除筛选查看全部记录。" : plans.length === 0 ? "先点击右上角「新建套餐预设」（流量、时长与节点），即可批量生成一次性兑换码；也可在「套餐预设」建好后直接发码。" : "点击右上角生成新的兑换码或邀请码。"}
        action={hasFilters ? <Button variant="outline" className="whitespace-nowrap" onClick={() => onChange({ kind: "", status: "", plan_id: "", id: "", page: 1 })}>清除筛选</Button> : undefined}
      />
    ) : (
      <Card className="overflow-hidden p-0"><Table><TableHeader><TableRow><TableHead>编号与类型</TableHead><TableHead>包含权益</TableHead><TableHead>状态与领用</TableHead><TableHead>时间</TableHead><TableHead className="text-right"><span className="sr-only">操作</span></TableHead></TableRow></TableHeader><TableBody>{codes.data.items.map((c) => <TableRow key={c.id} {...dataObject({ type: "access_code", id: c.id })}>
        <TableCell className="whitespace-nowrap">
          <span className="inline-flex items-center gap-2 font-[family-name:var(--weir-mono)] tabular-nums">
            <ObjectLink to={{ type: "access_code", id: c.id, name: `#${c.id}` }} />
            <Badge variant="soft" tone={c.kind === "redeem" ? "info" : "neutral"}>{codeKinds[c.kind]}</Badge>
          </span>
        </TableCell>
        <TableCell>
          <div className="space-y-0.5">
            {c.plan_id ? (
              <div className="flex flex-wrap items-center gap-1.5 text-body font-medium">
                <ObjectLink to={{ type: "account_plan", id: c.plan_id, name: plans.find((p) => p.id === c.plan_id)?.name ?? "已删除的套餐预设" }} />
                {(() => {
                  const plan = plans.find((p) => p.id === c.plan_id);
                  return plan && plan.revision !== c.plan_revision ? <Badge variant="soft" tone="neutral" title="签发后预设已修改，按签发时快照发放">快照 v{c.plan_revision}</Badge> : null;
                })()}
              </div>
            ) : <span className="text-meta text-[var(--weir-ink-3)]">仅注册资格（不附带套餐）</span>}
            <div className="text-meta text-[var(--weir-ink-3)]"><GrantSummary grant={c.grant} /></div>
          </div>
        </TableCell>
        <TableCell>
          <div className="space-y-0.5">
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant="status" tone={codeStatusTone(c.status)}>{codeStatuses[c.status]}</Badge>
              {c.used_by && <ObjectLink to={{ type: "user", id: c.used_by, name: userName(c.used_by) }} />}
            </div>
            {c.used_at && <div className="text-fine text-[var(--weir-ink-3)]"><GrantSyncStatus value={c.synchronization} /></div>}
          </div>
        </TableCell>
        <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] text-meta tabular-nums">
          <div>创建 {shortDateTime(c.created_at)}</div>
          <small className="text-[var(--weir-ink-3)]">{c.used_at ? `领用 ${shortDateTime(c.used_at)}` : c.expires_at ? `有效至 ${shortDate(c.expires_at)}` : "长期有效"}</small>
        </TableCell>
        <TableCell className="whitespace-nowrap text-right">
          {!c.used_at && !c.revoked ? (
            <Button size="sm" variant="ghost" className="whitespace-nowrap" disabled={revoke.isBusy()} busy={revoke.isBusy(c.id)} onClick={() => void revokeCode(c)}>撤销</Button>
          ) : (
            <span className="text-meta text-[var(--weir-ink-3)]">—</span>
          )}
        </TableCell>
      </TableRow>)}</TableBody></Table></Card>
    )}
    {!codes.isPending && !codes.error && (codes.data?.total ?? 0) > 0 && (
      <Pager page={filters.page} pageSize={50} total={codes.data?.total} busy={codes.isFetching} onPage={(page) => onChange({ page })} />
    )}
  </div>;
}

import { useState } from "react";
import { Badge, Button, Card, CardContent, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, InsetGroup, InsetRow, InsetRows, Notice, Readout, SectionHeader, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SwitchField, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, useConfirm } from "@weir/ui";
import { api } from "../api";
import { useLiveRefetch, useQuery } from "../lib/query";
import { useFormAction, useRowAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import { bytes, date } from "../lib/models";
import { ObjectLink, useStringDialogParam } from "./object-link";
import { State } from "./feedback";
import { WaitText } from "./wait";

interface Candidate {
  domain: string; bytes: number; users: number | null; observed_at: string; ignored: boolean;
  nodes: { gate_id: number; node_id: number; bytes: number }[];
  days: { day: string; bytes: number }[];
  decisions: { user_id: number; at: string }[];
}
interface Candidates {
  items: Candidate[]; total: number; reason: string;
  coverage: { gate_id: number; engine: string; status: string; stale: boolean; reason: string; observed_at: string | null }[];
}

export function DomainCandidates({ gateId, defaultUserId }: { gateId?: number; defaultUserId?: number }) {
  const [showIgnored, setShowIgnored] = useState(false);
  const dialog = useStringDialogParam("domain");
  const candInterval = useLiveRefetch(30_000, 120_000);
  const q = useQuery({ queryKey: ["domain-candidates", gateId], queryFn: () => api(`/admin/domain-candidates${gateId ? `?gate=${gateId}` : ""}`) as Promise<Candidates>, refetchInterval: candInterval });
  const selected = useQuery({ queryKey: ["domain-candidate", dialog.value, gateId], queryFn: () => api(`/admin/domain-candidates?domain=${encodeURIComponent(dialog.value!)}${gateId ? `&gate=${gateId}` : ""}`) as Promise<Candidates>, enabled: !!dialog.value });
  const items = q.data?.items.filter(d => showIgnored || !d.ignored) ?? [];
  return <section className="stack" data-tour="domain-candidates">
    <SectionHeader flush title="国内误判域名优化" description="核对已观测到误走代理的国内域名，一键加入订阅直连规则。" actions={<SwitchField label="显示已忽略" checked={showIgnored} onCheckedChange={setShowIgnored} />} />
    {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : <>
      <Notice>{q.data.reason}</Notice>
      <InsetGroup>
        {q.data.coverage.length === 0 ? <State empty="观测覆盖未知" detail="尚无支持的内核观测回执。" /> : (
          <InsetRows>
            {q.data.coverage.map(c => (
              <InsetRow key={`${c.gate_id}:${c.engine}`} className="stack gap-[var(--weir-gap-5)]">
                <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
                  <ObjectLink to={{ type: "gate", id: c.gate_id }} />
                  <span className="font-mono text-meta text-[var(--weir-ink-3)]">{c.engine}</span>
                  <Badge variant="status" tone={c.stale || c.status !== "partial" ? "neutral" : "warn"}>{c.stale ? "观测过期" : c.status === "partial" ? "部分覆盖" : "未知"}</Badge>
                </div>
                <p className="m-0 text-meta text-[var(--weir-ink-3)]">{c.reason} · <span className="tabular-nums">{c.observed_at ? date(c.observed_at) : "尚无观测"}</span></p>
              </InsetRow>
            ))}
          </InsetRows>
        )}
      </InsetGroup>
      {items.length === 0 ? <State empty="暂无可核对的国内域名" detail="未观测到不代表流量为零。" /> : (
        <Card className="overflow-hidden p-0">
          <CardContent className="p-0">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>域名</TableHead>
                  <TableHead className="text-right">已观测流量</TableHead>
                  <TableHead className="text-right">已识别人数下限</TableHead>
                  <TableHead>最近观测</TableHead>
                  <TableHead className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map(d => (
                  <TableRow key={d.domain}>
                    <TableCell className="font-mono break-all">{d.domain}{d.ignored && <Badge variant="soft" tone="neutral" className="ml-[var(--weir-space-2)]">已忽略</Badge>}</TableCell>
                    <TableCell className="text-right font-mono tabular-nums">{bytes(d.bytes)}</TableCell>
                    <TableCell className="text-right font-mono tabular-nums">{d.users ?? "未知"}</TableCell>
                    <TableCell className="tabular-nums text-[var(--weir-ink-3)]">{date(d.observed_at)}</TableCell>
                    <TableCell className="text-right"><Button size="sm" variant="outline" className="whitespace-nowrap" onClick={() => dialog.open(d.domain)}>趋势与直连</Button></TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      )}
      {q.data.total > q.data.items.length && <Notice>显示流量最高的 {q.data.items.length} 个域名，共 {q.data.total} 个。</Notice>}
    </>}
    {dialog.value && (selected.data?.items[0] ? <CandidateDetail key={dialog.value} value={selected.data.items[0]} defaultUserId={defaultUserId} close={dialog.close} /> : <Dialog open onOpenChange={o => !o && dialog.close()}><DialogContent><DialogTitle>国内域名观测</DialogTitle><DialogDescription>查看近期已观测流量与覆盖范围。</DialogDescription><State loading={selected.isPending} error={selected.error} onRetry={() => selected.refetch()} empty={!selected.isPending && !selected.error ? "该域名已不在当前观测范围" : undefined} /></DialogContent></Dialog>)}
  </section>;
}

function CandidateDetail({ value: d, defaultUserId, close }: { value: Candidate; defaultUserId?: number; close: () => void }) {
  const [userId, setUserId] = useState(defaultUserId ? String(defaultUserId) : "");
  const confirm = useConfirm();
  const users = useQuery({ queryKey: ["users"], queryFn: async () => (await api("/admin/users")).items as { id: number; email: string }[] });
  const policy = useQuery({ queryKey: ["proxy", userId], queryFn: () => api(`/proxy?user=${userId}`) as Promise<{ custom: { revision: number } }>, enabled: !!userId });
  const ignore = useRowAction({ invalidate: [["domain-candidates"], ["domain-candidate"]] });
  const save = useFormAction(async track => {
    if (!policy.data) return false;
    if (!await confirm({ title: `将 ${d.domain} 加入直连规则？`, description: "追加到所选用户的订阅清单末尾，保留现有匹配顺序。前面的规则可能优先匹配；客户端更新订阅后生效。", confirmText: "确认加入" })) return false;
    return api(`/admin/domain-candidates/${encodeURIComponent(d.domain)}/direct`, "POST", { user_id: Number(userId), revision: policy.data.custom.revision, confirmed: true }, track);
  }, { invalidate: [["domain-candidates"], ["domain-candidate"], ["proxy"]] });
  useConsoleContext({ dialog: { title: "国内域名优化" }, notices: [d.domain, "仅已观测流量；不参与额度扣费"] });
  return <Dialog open onOpenChange={o => !o && !save.busy && !ignore.isBusy() && close()}><DialogContent size="lg"><DialogTitle>{d.domain}</DialogTitle><DialogDescription>只显示已观测到的日期；空缺日期为未知。规则调整与流量变化存在其他影响因素。</DialogDescription>
    <div className="stack">
      <div className="grid gap-[var(--weir-space-3)] sm:grid-cols-2">
        <Readout label="近 30 天已观测" value={bytes(d.bytes)} />
        <Readout label="已识别人数下限" value={d.users ?? null} />
      </div>
      <SectionHeader flush title="主要节点" size="sm" />{d.nodes.map(n => <p key={`${n.gate_id}:${n.node_id}`} className="m-0 text-meta"><ObjectLink to={{ type: "gate", id: n.gate_id }} /> · {n.node_id ? <ObjectLink to={{ type: "node", id: n.node_id }} /> : "原始节点未知"} · <span className="font-mono tabular-nums">{bytes(n.bytes)}</span></p>)}
      <Table><TableHeader><TableRow><TableHead>日期</TableHead><TableHead className="text-right">已观测流量</TableHead></TableRow></TableHeader><TableBody>{d.days.map(day => <TableRow key={day.day}><TableCell className="font-mono tabular-nums">{day.day}</TableCell><TableCell className="text-right font-mono tabular-nums">{bytes(day.bytes)}</TableCell></TableRow>)}</TableBody></Table>
      {d.decisions.length > 0 && <><SectionHeader flush title="历史规则添加" size="sm" />{d.decisions.map(v => <p key={v.user_id} className="m-0 text-meta"><ObjectLink to={{ type: "user", id: v.user_id }} /> · <span className="tabular-nums">{date(v.at)}</span>。当前是否启用请核对该用户清单。</p>)}</>}
      <div><Button size="sm" variant="outline" busy={ignore.isBusy()} onClick={() => void ignore.run(d.domain, () => api(`/admin/domain-candidates/${encodeURIComponent(d.domain)}/ignore`, "POST", { ignored: !d.ignored }), d.ignored ? "已恢复候选" : "已忽略候选")}>{d.ignored ? "恢复候选" : "忽略候选"}</Button></div>
      <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}><Field name="user_id" label="加入哪个用户的订阅直连清单" required><Select value={userId} onValueChange={value => setUserId(value ?? "")}><SelectTrigger><SelectValue placeholder="选择用户" /></SelectTrigger><SelectContent>{users.data?.map(u => <SelectItem key={u.id} value={String(u.id)}>{u.email}</SelectItem>)}</SelectContent></Select></Field>
        {(users.isPending || users.error || userId && (policy.isPending || policy.error)) && <State loading={users.isPending || !!userId && policy.isPending} error={users.error || policy.error} onRetry={() => { void users.refetch(); if (userId) void policy.refetch(); }} />}
        <DialogFooter error={save.error} status={<WaitText wait={save.wait} />}><Button type="button" variant="outline" onClick={close} disabled={save.busy || ignore.isBusy()}>关闭</Button><Button type="submit" disabled={!policy.data || ignore.isBusy()} busy={save.busy} busyText="正在核对并保存…">确认加入直连</Button></DialogFooter>
      </Form>
    </div>
  </DialogContent></Dialog>;
}

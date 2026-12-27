import { useQueryClient } from "@tanstack/react-query";
import { State } from "./feedback";
// 用户详情页（设计稿 BUserDetail）：头像行 + 一句结论 + 右侧用量环；标签页：概览（能用的节点、额度与期限）、链接、链式代理、流量、记录。
// 账户结论由中心统一提供，只在标题说一次；用量环在不限额度时画成未知。
import { useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { ActionGroup, Avatar, Badge, Button, Card, CheckboxField, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, Input, Notice, ObjectHeader, SectionHeader, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SkeletonList, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, Tabs, TabsList, TabsPanel, TabsTab, TextLink, TrafficRing, useConfirm } from "@weir/ui";
import { useQuery } from "../lib/query";
import { api, clause } from "../api";
import { bytes, date, shortDate, type Items } from "../lib/models";
import { describeResult, originOf } from "../lib/audit-view";
import { ChainPanel, LinkPanel } from "./link-panel";
import { HistoryCharts } from "./history-charts";
import { UsageRanking } from "./usage-ranking";
import { UserForm } from "./user-form";
import type { CatalogNode } from "./node-catalog";
import { ObjectContext } from "./object-context";
import { dataObject, ObjectLink } from "./object-link";
import { summarizeUserLiveUsage } from "../lib/object-detail";
import { objectHref, useObjectContext } from "../lib/objects";
import { canUserAccessNode, fromUnits, nextRenewalExpiry, objectStatus, protocolNames, units, type NodeItem, type Unit, type UserItem } from "../lib/core";
import { useFormAction, useRowAction } from "../lib/action";

type UserAuditItem = {
  id: number;
  actor: number;
  action: string;
  action_label: string;
  actor_name: string;
  target: string;
  target_name: string;
  result: string;
  ip: string;
  created_at: string;
  trace_id?: string;
};

const auditResultTones: Record<string, "ok" | "bad" | "warn"> = { ok: "ok", denied: "bad", failed: "bad", queued: "warn" };

function conclusion(u: UserItem): [string, string | null, string] {
  const name = u.name || u.email.split("@")[0];
  // 中心没给结论时不在标题里写「状态未知」，只说明原因
  if (!u.object_state) return [name, null, "中心尚未提供这个用户的状态结论"];
  return [name, u.object_state.status === "ok" ? null : (u.object_state.label || "未知"), u.object_state.reason];
}

export function UserDetailView({ user, users, inlineQr = false }: { user: UserItem; users: UserItem[]; inlineQr?: boolean }) {
  const navigate = useNavigate();
  const client = useQueryClient();
  const confirm = useConfirm();
  const [params, setParams] = useSearchParams();
  const [editing, setEditing] = useState(false);
  const [quotaOpen, setQuotaOpen] = useState(false);
  const self = useQuery({ queryKey: ["self-account"], queryFn: () => api("/me") as Promise<{ id?: number }> });
  const catalog = useQuery({ queryKey: ["node-catalog", user.id], queryFn: async () => await api(`/admin/users/${user.id}/node-catalog`) as { items: CatalogNode[]; revision: string } });
  const nodes = useQuery({ queryKey: ["nodes"], queryFn: async () => (await api("/admin/nodes")).items as NodeItem[] });
  const ctxQuery = useObjectContext("user", user.id);
  const liveUsage = summarizeUserLiveUsage(ctxQuery.data);
  const quickAction = useRowAction<string>({
    invalidate: [["users"], ["user", user.id]],
  });
  const tab = params.get("detail_tab") || "overview";
  const [titleName, titleStatus, lead] = conclusion(user);
  const displayName = user.name || user.email;
  const idx = users.findIndex((x) => x.id === user.id);
  const mine = (nodes.data ?? []).filter((n) => n.enabled && canUserAccessNode(n, user.role) && (user.all_nodes || (user.node_ids ?? []).includes(n.id)));
  const canToggleEnabled = !(user.role === "admin" && self.data?.id === user.id);
  const applyUpdatedUser = (updated: UserItem) => {
    client.setQueryData<UserItem[]>(["users"], (old) => old?.map((u) => (u.id === updated.id ? { ...u, ...updated } : u)));
  };
  const toggleEnabled = async () => {
    if (user.enabled) {
      const ok = await confirm({
        title: `停用 ${displayName}？`,
        description: "停用后其所有订阅链接与已建立会话将立即失效。",
        confirmText: "停用",
        tone: "danger",
      });
      if (!ok) return;
    }
    await quickAction.run(
      "toggle",
      async () => {
        const updated = (await api(`/admin/users/${user.id}`, "PATCH", { enabled: !user.enabled })) as UserItem;
        applyUpdatedUser(updated);
        return updated;
      },
      user.enabled ? "已停用" : "已启用",
    );
  };
  const quickRenew = async () => {
    const nextIso = nextRenewalExpiry(user.expires_at, 30);
    if (!nextIso) return;
    const currentLabel = user.expires_at ? shortDate(user.expires_at) : "未知";
    const ok = await confirm({
      title: `为 ${displayName} 续期 30 天？`,
      description: `到期时间将从「${currentLabel}」更新为「${shortDate(nextIso)}」（未过期从原到期日顺延，已过期从今天顺延）。`,
      confirmText: "确认续期",
    });
    if (!ok) return;
    await quickAction.run(
      "renew",
      async () => {
        const updated = (await api(`/admin/users/${user.id}`, "PATCH", { expires_at: nextIso })) as UserItem;
        applyUpdatedUser(updated);
        return updated;
      },
      "已续期 30 天",
    );
  };
  return (
    <div className="stack">
      <ObjectHeader
        keepAside
        className="weir-user-detail-header"
        back={<Link to="/users">用户</Link>}
        crumb={user.name || user.email.split("@")[0]}
        actions={<>
          <Button variant="ghost" className="whitespace-nowrap" disabled={idx <= 0} onClick={() => navigate(`/users?user=${users[idx - 1].id}&detail_tab=${encodeURIComponent(tab)}`)}>上一个</Button>
          <Button variant="ghost" className="whitespace-nowrap" disabled={idx < 0 || idx >= users.length - 1} onClick={() => navigate(`/users?user=${users[idx + 1].id}&detail_tab=${encodeURIComponent(tab)}`)}>下一个</Button>
          {user.role !== "admin" && (
            <Button variant="outline" className="whitespace-nowrap" render={<Link to={`/proxy?user=${user.id}`} />}>
              特调分流
            </Button>
          )}
          <Button variant="outline" className="whitespace-nowrap" onClick={() => setEditing(true)}>编辑</Button>
        </>}
        tone={objectStatus(user.object_state)[1]}
        status={<span className="flex min-w-0 items-center gap-[var(--weir-gap-9)]"><Avatar name={user.name || user.email} /><span className="min-w-0 break-all">{user.role === "admin" ? "管理员" : "用户"} · {user.email}<br />{user.created_at ? `${date(user.created_at)} 创建` : "创建时间未知"}</span></span>}
        title={
          <span className="flex min-w-0 flex-wrap items-center gap-x-[var(--weir-gap-13)] gap-y-[var(--weir-gap-5)]">
            <span className="min-w-0 truncate" title={titleName}>{titleName}</span>
            {titleStatus && (
              <Badge
                variant="soft"
                tone={
                  objectStatus(user.object_state)[1] === "bad"
                    ? "bad"
                    : objectStatus(user.object_state)[1] === "warn"
                      ? "warn"
                      : "neutral"
                }
                className="shrink-0 whitespace-nowrap align-middle text-meta font-medium tracking-normal"
              >
                {titleStatus}
              </Badge>
            )}
            {user.role !== "admin" && (user.proxy_mode === "inherit" || user.proxy_mode === "custom") && (
              <TextLink render={<Link to={`/proxy?user=${user.id}`} />} className="no-underline hover:no-underline">
                <Badge
                  variant="soft"
                  tone={user.proxy_mode === "custom" ? "info" : "neutral"}
                  className="shrink-0 whitespace-nowrap align-middle text-meta font-medium tracking-normal"
                >
                  {user.proxy_mode === "custom" ? "已特调" : "跟随全局"}
                </Badge>
              </TextLink>
            )}
          </span>
        }
        banner={<p className="m-0 max-w-[521px] text-meta text-[var(--weir-ink-2)]">{lead}</p>}
        aside={<div className="weir-user-traffic-aside"><TrafficRing used={user.used} quota={user.quota} unlimited={user.unlimited} /></div>}
      />
      <Tabs value={tab} onValueChange={(v) => setParams((p) => { p.set("detail_tab", String(v)); return p; }, { replace: true })}>
        <TabsList aria-label="用户详情">
          <TabsTab value="overview">概览</TabsTab>
          <TabsTab value="links">链接{user.links ? <span className="ml-1 tabular-nums text-[var(--weir-ink-3)]">{user.links}</span> : null}</TabsTab>
          <TabsTab value="chains">链式代理{user.chains ? <span className="ml-1 tabular-nums text-[var(--weir-ink-3)]">{user.chains}</span> : null}</TabsTab>
          <TabsTab value="traffic">流量</TabsTab>
          <TabsTab value="log">记录</TabsTab>
        </TabsList>
        <TabsPanel value="overview" className="stack">
          <div className="weir-user-detail-columns">
            <div>
              <SectionHeader title="能用的节点" actions={<Button size="sm" variant="ghost" onClick={() => setEditing(true)}>调整授权</Button>} />
              <div className="stack">
                {nodes.error ? <State error={nodes.error} onRetry={() => void nodes.refetch()} /> : mine.length === 0 ? <p className="m-0 text-meta text-[var(--weir-ink-3)]">{nodes.isPending ? "正在读取节点" : "还没有分配节点"}</p> : (
                  <div className="grid gap-[var(--weir-gap-13)] sm:grid-cols-3">
                    {mine.map((n) => (
                      <Link key={n.id} to={objectHref({ type: "node", id: n.id })} className="weir-mini-card min-w-0">
                        <small className="block truncate">{n.gate_name ?? "VPS 未知"}</small>
                        <b className="block truncate">{protocolNames[n.protocol] ?? n.name}</b>
                        <small className="font-[family-name:var(--weir-mono)] tabular-nums">端口 {n.port || "未知"}</small>
                      </Link>
                    ))}
                  </div>
                )}
                {catalog.error ? <State error={catalog.error} onRetry={() => catalog.refetch()} /> : catalog.data?.items.filter((item) => item.kind !== "node" && item.authorized).map((item) => <div className="weir-set-row" key={item.ref}><span>{item.name || item.ref}</span><small>{item.state.reason}</small></div>)}
                <div className="space-y-2 pt-[var(--weir-gap-9)]">
                  <SectionHeader
                    flush
                    title="正在使用"
                    actions={
                      <span className="font-[family-name:var(--weir-mono)] text-meta text-[var(--weir-ink-3)] tabular-nums">
                        {ctxQuery.isPending ? "读取中…" : liveUsage.summaryText}
                      </span>
                    }
                  />
                  <Card className="overflow-hidden p-0">
                    {ctxQuery.isPending ? (
                      <div className="weir-set-row py-[var(--weir-gap-9)]">
                        <span className="text-meta text-[var(--weir-ink-3)]">正在读取实时连接…</span>
                      </div>
                    ) : ctxQuery.error ? (
                      <div className="weir-set-row py-[var(--weir-gap-9)]">
                        <div className="min-w-0">
                          <b className="block text-body">当前连接与速率</b>
                          <div className="truncate text-fine text-[var(--weir-bad-ink)]" title={clause(ctxQuery.error)}>
                            {clause(ctxQuery.error) || "读取实时上下文失败"}
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-2">
                          <Badge variant="soft" tone="neutral">未知</Badge>
                          <Button size="xs" variant="outline" className="whitespace-nowrap" onClick={() => void ctxQuery.refetch()}>重试</Button>
                        </div>
                      </div>
                    ) : liveUsage.rows.length > 0 ? (
                      liveUsage.rows.map((row) => (
                        <div className="weir-set-row gap-[var(--weir-gap-13)] py-[var(--weir-gap-9)]" key={row.key}>
                          <div className="min-w-0 flex-1">
                            <b className="block truncate text-body">{row.client}</b>
                            <div className="flex min-w-0 flex-wrap items-center gap-x-1 gap-y-0.5 text-fine text-[var(--weir-ink-3)]">
                              <ObjectLink to={row.route.gate} />
                              <span>·</span>
                              <ObjectLink to={row.route.node} />
                              <span>→</span>
                              {row.route.exit ? <ObjectLink to={row.route.exit} /> : <span>直连 / 默认出口</span>}
                            </div>
                          </div>
                          <span className="shrink-0 whitespace-nowrap text-right font-[family-name:var(--weir-mono)] text-meta tabular-nums">{row.rateLabel}</span>
                        </div>
                      ))
                    ) : liveUsage.state === "idle" ? (
                      <div className="weir-set-row py-[var(--weir-gap-9)]">
                        <span className="text-meta text-[var(--weir-ink-3)]">此刻没有流量</span>
                        <span className="shrink-0 whitespace-nowrap text-right font-[family-name:var(--weir-mono)] text-meta text-[var(--weir-ink-3)] tabular-nums">
                          {liveUsage.conns === 0 && liveUsage.totalRateBps === 0
                            ? "0 条连接 · 0 B/s"
                            : liveUsage.conns === 0
                              ? "0 条连接"
                              : "0 B/s"}
                        </span>
                      </div>
                    ) : (
                      <div className="weir-set-row py-[var(--weir-gap-9)]">
                        <div className="min-w-0">
                          <b className="block text-body">当前连接与速率</b>
                          <div className="text-fine text-[var(--weir-ink-3)]">中心暂未上报该用户的实时连接明细</div>
                        </div>
                        <Badge variant="soft" tone="neutral" className="shrink-0">未知</Badge>
                      </div>
                    )}
                  </Card>
                </div>
              </div>
            </div>
            <div>
              <SectionHeader title="额度与期限" />
              <div className="stack">
                <Card className="overflow-hidden p-0">
                  <div className="weir-set-row py-[var(--weir-gap-9)]"><span>每月额度</span><b className="text-right font-[family-name:var(--weir-mono)] tabular-nums">{user.unlimited ? "不限" : bytes(user.quota)}</b></div>
                  <div className="weir-set-row py-[var(--weir-gap-9)]"><span>重置</span><b className="text-right">{user.monthly_reset ? "每月重置" : "不重置"}</b></div>
                  <div className="weir-set-row py-[var(--weir-gap-9)]"><span>到期</span><b className="text-right font-[family-name:var(--weir-mono)] tabular-nums">{user.expires_at ? date(user.expires_at) : "长期"}</b></div>
                  <div className="weir-set-row py-[var(--weir-gap-9)]"><span>用完时</span><b className="text-right">停用并断开连接</b></div>
                </Card>
                <ActionGroup>
                  {!user.unlimited && (
                    <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={quickAction.isBusy()} onClick={() => setQuotaOpen(true)}>
                      加额度
                    </Button>
                  )}
                  {user.expires_at && (
                    <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={quickAction.isBusy()} busy={quickAction.isBusy("renew")} busyText="正在续期…" onClick={() => void quickRenew()}>
                      续期 30 天
                    </Button>
                  )}
                  {canToggleEnabled && (
                    <Button size="sm" variant={user.enabled ? "ghost" : "outline"} className="whitespace-nowrap" disabled={quickAction.isBusy()} busy={quickAction.isBusy("toggle")} busyText={user.enabled ? "正在停用…" : "正在启用…"} onClick={() => void toggleEnabled()}>
                      {user.enabled ? "停用" : "启用"}
                    </Button>
                  )}
                </ActionGroup>
              </div>
            </div>
          </div>
          <ObjectContext type="user" objectKey={user.id} />
          <UserGroups user={user} />
        </TabsPanel>
        <TabsPanel value="links"><LinkPanel base={`/admin/users/${user.id}`} planEnds={user.expires_at} showCredentials inlineQr={inlineQr} /></TabsPanel>
        <TabsPanel value="chains"><ChainPanel base={`/admin/users/${user.id}`} admin /></TabsPanel>
        <TabsPanel value="traffic"><HistoryCharts path={`/admin/users/${user.id}/history`} /><UsageRanking path={`/admin/users/${user.id}/usage`} /></TabsPanel>
        <TabsPanel value="log"><UserAuditLog userId={user.id} active={tab === "log"} /></TabsPanel>
      </Tabs>
      <UserForm value={editing ? user : null} nodes={nodes.data ?? []} nodesState={{ loading: nodes.isPending, error: nodes.error }} close={() => setEditing(false)} saved={(updated) => { applyUpdatedUser(updated); void client.invalidateQueries({ queryKey: ["users"] }); setEditing(false); }} />
      {quotaOpen && !user.unlimited && (
        <AddQuotaDialog
          user={user}
          close={() => setQuotaOpen(false)}
          saved={(updated) => {
            applyUpdatedUser(updated);
            void client.invalidateQueries({ queryKey: ["users"] });
            void client.invalidateQueries({ queryKey: ["user", user.id] });
            setQuotaOpen(false);
          }}
        />
      )}
    </div>
  );
}

function AddQuotaDialog({
  user,
  close,
  saved,
}: {
  user: UserItem;
  close: () => void;
  saved: (u: UserItem) => void;
}) {
  const [amount, setAmount] = useState("100");
  const [unit, setUnit] = useState<Unit>("GiB");
  const addBytes = fromUnits(amount, unit);
  const nextQuota = user.quota + addBytes;
  const invalid = addBytes <= 0 || !Number.isSafeInteger(nextQuota);
  const save = useFormAction(
    () => api(`/admin/users/${user.id}`, "PATCH", { quota: nextQuota, unlimited: false }) as Promise<UserItem>,
    {
      fields: { invalid_quota: "add_quota" },
      ok: "额度已增加",
      onSuccess: (updated) => { if (updated) saved(updated); },
    },
  );
  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && close()}>
      <DialogContent size="sm">
        <DialogTitle>为 {user.name || user.email} 加额度</DialogTitle>
        <DialogDescription>在现有月度额度基础上累加，不重置已用流量。</DialogDescription>
        <Form busy={save.busy} errors={save.errors} onSubmit={() => { if (!invalid) void save.submit(); }}>
          <Field
            label="增加额度"
            name="add_quota"
            customError={amount && invalid ? "请输入大于 0 的有效额度" : ""}
          >
            <div className="quota-input">
              <Input
                type="number"
                className="tabular-nums"
                min="0"
                step="any"
                required
                value={amount}
                onChange={(e) => setAmount(e.target.value)}
              />
              <Select value={unit} onValueChange={(v) => setUnit(v as Unit)}>
                <SelectTrigger aria-label="容量单位"><SelectValue>{unit}</SelectValue></SelectTrigger>
                <SelectContent>{Object.keys(units).map((k) => <SelectItem key={k} value={k}>{k}</SelectItem>)}</SelectContent>
              </Select>
            </div>
          </Field>
          <Notice>
            当前额度 <b className="font-[family-name:var(--weir-mono)] tabular-nums">{bytes(user.quota)}</b>
            {" → "}
            调整后 <b className="font-[family-name:var(--weir-mono)] tabular-nums">{invalid ? "未知" : bytes(nextQuota)}</b>
          </Notice>
          <DialogFooter error={save.error}>
            <Button type="button" variant="ghost" disabled={save.busy} onClick={close}>取消</Button>
            <Button type="submit" disabled={invalid || save.busy} busy={save.busy} busyText="正在保存…">确认增加</Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

type UserGroupItem = { id: number; name: string; enabled: boolean; expires_at?: string | null; granted: boolean; last_used_at?: string | null };

// 订阅组分区：勾选即分配、取消即撤销；其余分配和它们的订阅地址保持不变。
function UserGroups({ user }: { user: UserItem }) {
  const confirm = useConfirm();
  const q = useQuery({ queryKey: ["user-subscription-groups", user.id], queryFn: async () => (await api(`/admin/users/${user.id}/subscription-groups`)) as { items: UserGroupItem[] } });
  const { run, isBusy } = useRowAction<number>({ refetch: q.refetch, invalidate: [["subscription-profiles"]] });
  const items = q.data?.items ?? [];
  async function toggle(g: UserGroupItem, on: boolean) {
    if (!on && !(await confirm({ title: `取消分配「${g.name}」？`, description: "这个用户的这个订阅地址随即失效；其他订阅组不受影响。", confirmText: "取消分配", tone: "danger" }))) return;
    const ids = items.filter((x) => x.granted).map((x) => x.id);
    const next = on ? [...ids, g.id] : ids.filter((id) => id !== g.id);
    await run(g.id, () => api(`/admin/users/${user.id}/subscription-groups`, "PUT", { profile_ids: next }), on ? `已分配「${g.name}」` : `已取消「${g.name}」`);
  }
  const note = (g: UserGroupItem) => [!g.enabled ? "已停用" : "", g.expires_at ? `到期 ${date(g.expires_at)}` : "", g.granted ? (g.last_used_at ? `最近更新 ${date(g.last_used_at)}` : "还没更新过") : ""].filter(Boolean).join(" · ") || undefined;
  return (
    <div className="stack mt-[var(--weir-gap-29)]">
      <SectionHeader title="机场订阅组" actions={<TextLink render={<Link to="/subscriptions?tab=profiles" />}>管理订阅组</TextLink>} />
      {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} /> : items.length === 0 ? (
        <p className="m-0 text-meta text-[var(--weir-ink-3)]">还没有订阅组，先到 <TextLink render={<Link to="/subscriptions?tab=profiles&create=profile" />}>机场订阅</TextLink> 新建。</p>
      ) : (
        <Card className="overflow-hidden p-0">
          {items.map((g) => (
            <div className="weir-set-row" key={g.id}>
              <CheckboxField label={g.name} description={note(g)} disabled={isBusy()} checked={g.granted} onCheckedChange={(v) => void toggle(g, v)} />
              {isBusy(g.id) && <small className="text-meta text-[var(--weir-ink-3)]">正在保存</small>}
            </div>
          ))}
        </Card>
      )}
    </div>
  );
}

function UserAuditLog({ userId, active }: { userId: number; active: boolean }) {
  const target = `user:${userId}`;
  const fullHref = `/ops/audit?q=${encodeURIComponent(target)}`;
  const auditQuery = useQuery({
    queryKey: ["user-audit-recent", userId],
    enabled: active,
    queryFn: () => api(`/admin/audit?page=1&page_size=50&kind=all&q=${encodeURIComponent(target)}`) as Promise<Items<UserAuditItem>>,
  });
  const items = (auditQuery.data?.items ?? []).filter((item) => item.target === target).slice(0, 20);
  return (
    <div className="stack">
      <SectionHeader
        flush
        title="最近操作记录"
        description="最近 20 条该用户的操作审计记录"
        actions={<Button size="sm" variant="outline" render={<Link to={fullHref} />}>查看完整审计</Button>}
      />
      <Card className="overflow-hidden p-0">
        {auditQuery.isPending ? (
          <State loading skeleton={<SkeletonList rows={4} lines={2} />} />
        ) : auditQuery.error ? (
          <State error={auditQuery.error} onRetry={() => void auditQuery.refetch()} />
        ) : items.length === 0 ? (
          <State empty="还没有该用户的操作记录" detail="创建、修改、续期、停用或清零用量后，记录会显示在这里。" />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>时间</TableHead>
                <TableHead>操作者</TableHead>
                <TableHead>操作</TableHead>
                <TableHead>结果</TableHead>
                <TableHead><span className="sr-only">详情</span></TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => {
                const origin = originOf(item);
                const resultDesc = describeResult(item.result);
                const code = item.result.split(" ")[0] ?? "";
                return (
                  <TableRow key={item.id} {...dataObject({ type: "audit", id: item.id })}>
                    <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums">{date(item.created_at)}</TableCell>
                    <TableCell className="whitespace-nowrap">
                      {origin.kind === "dsh-confirmed" || origin.kind === "dsh-auto" ? (
                        <Badge variant="soft" tone={origin.kind === "dsh-auto" ? "warn" : "info"}>{origin.label}</Badge>
                      ) : origin.kind === "system" ? (
                        <span className="text-[var(--weir-ink-3)]">系统</span>
                      ) : (
                        origin.label
                      )}
                    </TableCell>
                    <TableCell>{item.action_label}</TableCell>
                    <TableCell>
                      {code === "ok" ? (
                        <span className="text-meta text-[var(--weir-ink-3)]">
                          {[resultDesc.label, ...resultDesc.extras].join(" · ")}
                        </span>
                      ) : (
                        <Badge variant="soft" tone={auditResultTones[code] ?? "neutral"}>
                          {[resultDesc.label, ...resultDesc.extras].join(" · ")}
                        </Badge>
                      )}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-right">
                      <ObjectLink to={{ type: "audit", id: item.id, name: "详情" }} />
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Card>
    </div>
  );
}

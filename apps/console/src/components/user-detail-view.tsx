import { useQueryClient } from "@tanstack/react-query";
import { State } from "./feedback";
// 用户详情页（设计稿 BUserDetail）：头像行 + 一句结论 + 右侧用量环；标签页：概览（能用的节点、额度与期限）、链接、链式代理、流量、记录。
// 账户结论由中心统一提供，只在标题说一次；用量环在不限额度时画成未知。
import { useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { Avatar, Badge, Button, Card, CheckboxField, ObjectHeader, SectionHeader, SkeletonList, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, Tabs, TabsList, TabsPanel, TabsTab, TrafficRing, useConfirm } from "@weir/ui";
import { useQuery } from "../lib/query";
import { api } from "../api";
import { bytes, date, type Items } from "../lib/models";
import { describeResult, originOf } from "../lib/audit-view";
import { ChainPanel, LinkPanel } from "./link-panel";
import { HistoryCharts } from "./history-charts";
import { UsageRanking } from "./usage-ranking";
import { UserForm } from "./user-form";
import { CatalogGrants, type CatalogNode } from "./node-catalog";
import { dataObject, ObjectLink } from "./object-link";
import { canUserAccessNode, objectStatus, protocolNames, type NodeItem, type UserItem } from "../lib/core";
import { useRowAction } from "../lib/action";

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

function conclusion(u: UserItem): [string, string] {
  const name = u.name || u.email.split("@")[0];
  // 中心没给结论时不在标题里写「状态未知」，只说明原因
  if (!u.object_state) return [name, "中心尚未提供这个用户的状态结论"];
  return [u.object_state.status === "ok" ? name : `${name} · ${u.object_state.label}`, u.object_state.reason];
}

export function UserDetailView({ user, users, inlineQr = false }: { user: UserItem; users: UserItem[]; inlineQr?: boolean }) {
  const navigate = useNavigate();
  const client = useQueryClient();
  const [params, setParams] = useSearchParams();
  const [editing, setEditing] = useState(false);
  const catalog = useQuery({ queryKey: ["node-catalog", user.id], queryFn: async () => await api(`/admin/users/${user.id}/node-catalog`) as { items: CatalogNode[]; revision: string } });
  const nodes = useQuery({ queryKey: ["nodes"], queryFn: async () => (await api("/admin/nodes")).items as NodeItem[] });
  const tab = params.get("detail_tab") || "overview";
  const [title, lead] = conclusion(user);
  const idx = users.findIndex((x) => x.id === user.id);
  const mine = (nodes.data ?? []).filter((n) => n.enabled && canUserAccessNode(n, user.role) && (user.all_nodes || (user.node_ids ?? []).includes(n.id)));
  return (
    <div className="stack">
      <ObjectHeader
        keepAside
        back={<Link to="/users">用户</Link>}
        crumb={user.name || user.email.split("@")[0]}
        actions={<>
          <Button variant="ghost" disabled={idx <= 0} onClick={() => navigate(`/users?user=${users[idx - 1].id}&detail_tab=${encodeURIComponent(tab)}`)}>上一个</Button>
          <Button variant="ghost" disabled={idx < 0 || idx >= users.length - 1} onClick={() => navigate(`/users?user=${users[idx + 1].id}&detail_tab=${encodeURIComponent(tab)}`)}>下一个</Button>
          <Button variant="outline" onClick={() => setEditing(true)}>编辑</Button>
        </>}
        tone={objectStatus(user.object_state)[1]}
        status={<span className="flex items-center gap-[var(--weir-gap-9)]"><Avatar name={user.name || user.email} /><span>{user.role === "admin" ? "管理员" : "用户"} · {user.email}<br />{user.created_at ? `${date(user.created_at)} 创建` : "创建时间未知"}</span></span>}
        title={<span className="whitespace-pre-line">{title}</span>}
        banner={<p className="m-0 max-w-[521px] text-lead text-[var(--weir-ink-2)]">{lead}</p>}
        aside={<div className="weir-user-traffic-aside"><TrafficRing used={user.used} quota={user.quota} unlimited={user.unlimited} /></div>}
      />
      <Tabs value={tab} onValueChange={(v) => setParams((p) => { p.set("detail_tab", String(v)); return p; }, { replace: true })}>
        <TabsList aria-label="用户详情">
          <TabsTab value="overview">概览</TabsTab>
          <TabsTab value="links">链接{user.links ? ` ${user.links}` : ""}</TabsTab>
          <TabsTab value="chains">链式代理{user.chains ? ` ${user.chains}` : ""}</TabsTab>
          <TabsTab value="traffic">流量</TabsTab>
          <TabsTab value="log">记录</TabsTab>
        </TabsList>
        <TabsPanel value="overview">
          <div className="weir-user-detail-columns">
            <div>
              <SectionHeader title="能用的节点" actions={<Button size="sm" variant="ghost" onClick={() => setEditing(true)}>调整授权</Button>} />
              {nodes.error ? <State error={nodes.error} onRetry={() => void nodes.refetch()} /> : mine.length === 0 ? <p className="m-0 text-meta text-[var(--weir-ink-3)]">{nodes.isPending ? "正在读取节点" : "还没有分配节点"}</p> : (
                <div className="grid gap-[var(--weir-gap-13)] sm:grid-cols-3">
                  {mine.map((n) => (
                    <Link key={n.id} to={`/nodes/${n.id}`} className="weir-mini-card">
                      <small>{n.gate_name ?? "VPS 未知"}</small>
                      <b className="block truncate">{protocolNames[n.protocol] ?? n.name}</b>
                      <small className="font-[family-name:var(--weir-mono)]">端口 {n.port || "未知"}</small>
                    </Link>
                  ))}
                </div>
              )}
              {catalog.error ? <State error={catalog.error} onRetry={() => catalog.refetch()} /> : catalog.data?.items.filter((item) => item.kind !== "node" && item.authorized).map((item) => <div className="weir-set-row" key={item.ref}><span>{item.name || item.ref}</span><small>{item.state.reason}</small></div>)}
            </div>
            <div>
              <SectionHeader title="额度与期限" />
              <Card className="overflow-hidden p-0">
                <div className="weir-set-row"><span>每月额度</span><b className="font-[family-name:var(--weir-mono)]">{user.unlimited ? "不限" : bytes(user.quota)}</b></div>
                <div className="weir-set-row"><span>重置</span><b>{user.monthly_reset ? "每月重置" : "不重置"}</b></div>
                <div className="weir-set-row"><span>到期</span><b>{user.expires_at ? date(user.expires_at) : "长期"}</b></div>
                <div className="weir-set-row"><span>用完时</span><b>停用并断开连接</b></div>
              </Card>
            </div>
          </div>
          <UserGroups user={user} />
        </TabsPanel>
        <TabsPanel value="links"><LinkPanel base={`/admin/users/${user.id}`} planEnds={user.expires_at} showCredentials inlineQr={inlineQr} /></TabsPanel>
        <TabsPanel value="chains"><ChainPanel base={`/admin/users/${user.id}`} admin /></TabsPanel>
        <TabsPanel value="traffic"><HistoryCharts path={`/admin/users/${user.id}/history`} /><UsageRanking path={`/admin/users/${user.id}/usage`} /></TabsPanel>
        <TabsPanel value="log"><UserAuditLog userId={user.id} active={tab === "log"} /></TabsPanel>
      </Tabs>
      <UserForm value={editing ? user : null} nodes={nodes.data ?? []} nodesState={{ loading: nodes.isPending, error: nodes.error }} close={() => setEditing(false)} saved={(updated) => { client.setQueryData<UserItem[]>(["users"], old => old?.map(u => u.id === updated.id ? { ...u, ...updated } : u)); void client.invalidateQueries({ queryKey: ["users"] }); setEditing(false); }} />
    </div>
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
      <SectionHeader title="机场订阅组" actions={<Link to="/subscriptions?tab=profiles">管理订阅组</Link>} />
      {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} /> : items.length === 0 ? (
        <p className="m-0 text-meta text-[var(--weir-ink-3)]">还没有订阅组，先到 <Link to="/subscriptions?tab=profiles&create=profile">机场订阅</Link> 新建。</p>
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
                    <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)]">{date(item.created_at)}</TableCell>
                    <TableCell>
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
                    <TableCell className="text-right">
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

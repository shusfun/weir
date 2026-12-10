import { useQuery } from "@tanstack/react-query";
import { Badge, Button, InsetRow, InsetRows, MetricStrip, PageHeader, SectionHeader, Segmented, TextLink } from "@weir/ui";
import { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { api, translateErrorCode } from "../api";
import { State } from "../components/feedback";
import { GettingStarted } from "../components/getting-started";
import { nodeTitle } from "../components/node-summary";
import { ObjectLink } from "../components/object-link";
import { sourceLabel } from "../components/subscription-sources";
import { useConsoleContext } from "../lib/console-context";
import { objectStatus, type Cert, type Gate, type NodeItem, type ObjectState, type UserItem } from "../lib/core";
import type { ObjectRef } from "../lib/objects";
import { sourcesQuery } from "../lib/subscription-sources";

const categories = [["all", "全部"], ["ops", "运维"], ["node", "节点"], ["user", "账户"], ["source", "订阅源"]] as const;
type Category = (typeof categories)[number][0];
type ItemCategory = Exclude<Category, "all">;
type NoticeEntry = { id: string; level: "warn" | "info"; title: string; detail?: string; action?: { kind: string; label: string; to?: string } };
type WorkItem = {
  key: string;
  category: ItemCategory;
  kindLabel: string;
  object?: ObjectRef & { name: string };
  title?: string;
  href?: string;
  label: string;
  reason: string;
  rank: number;
};
const routes = { user: "/users", node: "/gates?view=nodes", source: "/subscriptions" };
const readOptions = { refetchInterval: false, refetchOnWindowFocus: false, retry: false } as const;
const rowLimit = 12;
const certWarnDays = 7;

// rank 0 失败、1 警告或过期：都需要动手；2 是没有结论或观测不完整，只在页头计数，不进待办列表
function workItem(category: ItemCategory, kindLabel: string, object: ObjectRef & { name: string }, state?: ObjectState, rank?: number, label?: string): WorkItem {
  const [status, , reason] = objectStatus(state);
  const priority = state?.status === "failed" ? 0 : state?.status === "warning" ? 1 : 2;
  return { key: `${object.type}:${object.id ?? object.key ?? object.name}`, category, kindLabel, object, label: label ?? status, reason, rank: rank ?? priority };
}

function certWorkItem(cert: Cert, nowMs: number): WorkItem | null {
  const object: ObjectRef & { name: string } = { type: "cert", id: cert.id, name: cert.name || cert.domain || `证书 #${cert.id}` };
  const expiresMs = cert.not_after ? Date.parse(cert.not_after) : NaN;
  const expired = cert.health === "expired" || (Number.isFinite(expiresMs) && expiresMs <= nowMs);
  if (expired) {
    return {
      key: `cert:${cert.id}`,
      category: "ops",
      kindLabel: "证书",
      object,
      label: "已过期",
      reason: cert.last_error || `${cert.domain} 证书已过期，请立即续签`,
      rank: 0,
    };
  }
  if (cert.health === "failed") {
    return {
      key: `cert:${cert.id}`,
      category: "ops",
      kindLabel: "证书",
      object,
      label: "续签失败",
      reason: cert.last_error || `${cert.domain} 上次续签失败`,
      rank: 0,
    };
  }
  if (Number.isFinite(expiresMs)) {
    const leftMs = expiresMs - nowMs;
    if (leftMs <= certWarnDays * 86400_000) {
      const days = Math.max(1, Math.ceil(leftMs / 86400_000));
      return {
        key: `cert:${cert.id}`,
        category: "ops",
        kindLabel: "证书",
        object,
        label: `${days} 天内到期`,
        reason: `${cert.domain} 将在 ${new Date(expiresMs).toLocaleDateString()} 到期`,
        rank: 1,
      };
    }
  }
  return null;
}

export function OverviewPage() {
  const navigate = useNavigate();
  const [category, setCategory] = useState<Category>("all");
  const [limit, setLimit] = useState(rowLimit);
  const gates = useQuery({ ...readOptions, queryKey: ["gates"], queryFn: async ({ signal }) => ((await api("/admin/gates", "GET", undefined, { signal }))?.items ?? []) as Gate[] });
  const certs = useQuery({ ...readOptions, queryKey: ["certs"], queryFn: async ({ signal }) => ((await api("/admin/certs", "GET", undefined, { signal }))?.items ?? []) as Cert[] });
  const notices = useQuery({ ...readOptions, queryKey: ["notices"], queryFn: ({ signal }) => api("/admin/notices", "GET", undefined, { signal }) as Promise<{ notices?: NoticeEntry[]; dismissed?: number }> });
  const nodes = useQuery({ ...readOptions, queryKey: ["nodes"], queryFn: async ({ signal }) => ((await api("/admin/nodes", "GET", undefined, { signal }))?.items ?? []) as NodeItem[] });
  const users = useQuery({ ...readOptions, queryKey: ["users"], queryFn: async ({ signal }) => ((await api("/admin/users", "GET", undefined, { signal }))?.items ?? []) as UserItem[] });
  const sources = useQuery({ ...readOptions, ...sourcesQuery });
  const gateList = Array.isArray(gates.data) ? gates.data : [];
  const certList = Array.isArray(certs.data) ? certs.data : [];
  const noticeList = Array.isArray(notices.data?.notices) ? notices.data.notices : [];
  const nodeList = Array.isArray(nodes.data) ? nodes.data : [];
  const userList = Array.isArray(users.data) ? users.data : [];
  const sourceList = Array.isArray(sources.data?.items) ? sources.data.items : [];
  const inventory = [
    { key: "user", label: "账户", manage: "管理用户", query: users, count: users.isSuccess ? userList.length : null },
    { key: "node", label: "节点", manage: "管理节点", query: nodes, count: nodes.isSuccess ? nodeList.length : null },
    { key: "source", label: "订阅源", manage: "管理订阅源", query: sources, count: sources.isSuccess ? sourceList.length : null },
  ] as const;
  const opsQueries = [
    { key: "gates", label: "VPS", query: gates },
    { key: "certs", label: "证书", query: certs },
    { key: "notices", label: "系统提醒", query: notices },
  ] as const;
  const nowMs = Date.now();
  const attention: WorkItem[] = [
    ...gateList.flatMap(gate => {
      if (gate.status !== "active") return [];
      const state = gate.object_state;
      if (gate.online && state?.status === "ok") return [];
      const rank = !gate.online || state?.status === "failed" ? 0 : state?.status === "warning" || state?.status === "pending" || state?.status === "stale" ? 1 : 2;
      if (rank >= 2) return [];
      return [workItem("ops", "VPS", { type: "gate", id: gate.id, name: gate.name }, state, rank, !gate.online ? "已离线" : undefined)];
    }),
    ...certList.flatMap(cert => {
      const item = certWorkItem(cert, nowMs);
      return item ? [item] : [];
    }),
    ...noticeList.flatMap(notice => {
      if (notice.id !== "laya-deployed-disabled") return [];
      return [{
        key: `notice:${notice.id}`,
        category: "ops" as const,
        kindLabel: "AI",
        title: notice.title,
        href: notice.action?.to || "/system?setting=laya",
        label: "已部署未启用",
        reason: notice.detail || "Laya 运行时已就绪，开启并实测后生效",
        rank: 1,
      }];
    }),
    ...userList.flatMap(user => user.enabled && user.object_state && user.object_state.status !== "ok"
      ? [workItem("user", "账户", { type: "user", id: user.id, name: user.name || user.email }, user.object_state)] : []),
    ...nodeList.flatMap(node => {
      const state = node.object_state;
      if (!node.enabled || state?.blocked_by_gate || state?.status === "ok") return [];
      if (state?.status === "partial" && node.test?.external === "passed" && node.test.udp.status === "not_applicable") return [];
      return [workItem("node", "节点", { type: "node", id: node.id, name: nodeTitle(node) }, state, undefined, state?.status === "partial" ? "观测不完整" : undefined)];
    }),
    ...sourceList.flatMap(source => {
      if (!source.enabled) return [];
      const state = source.object_state;
      const name = sourceLabel(source);
      const object = { type: "source" as const, id: source.id, name };
      if (source.last_error) {
        const item = workItem("source", "订阅源", object, state, 0, "刷新失败");
        return [{ ...item, title: name, reason: translateErrorCode(item.reason || source.last_error) }];
      }
      if (state?.status === "partial" || state?.status === "ok") return [];
      const item = workItem("source", "订阅源", object, state, state?.status === "stale" ? 1 : undefined);
      return [{ ...item, title: name, reason: translateErrorCode(item.reason) }];
    }),
  ].sort((first, second) => first.rank - second.rank);
  const selectedQueries = category === "all"
    ? [...opsQueries, ...inventory]
    : category === "ops"
      ? [...opsQueries]
      : inventory.filter(item => item.key === category);
  const visible = attention.filter(item => item.rank < 2 && (category === "all" || item.category === category));
  const actionable = attention.filter(item => item.rank < 2).length;
  const unobserved = attention.length - actionable;
  const incomplete = [...opsQueries, ...inventory].filter(item => !item.query.isSuccess).length;
  const empty = inventory.every(item => item.count === 0) && gates.isSuccess && gateList.length === 0;
  const conclusion = actionable ? actionable + " 项需要处理" : incomplete ? "待办尚未核对完整" : empty ? "还没有添加 VPS 或节点" : "暂无需要处理的事";
  const summary = [unobserved ? unobserved + " 项还没有观测结论，不算待办" : "", incomplete ? incomplete + " 个分类读取失败或仍在读取" : ""].filter(Boolean).join(" · ");
  useConsoleContext({ page: "概览", list: { filters: { 分类: categories.find(([key]) => key === category)![1] }, total: visible.length, items: visible.slice(0, 20).flatMap(item => item.object ? [item.object] : []) } });
  return <div className="stack">
    <PageHeader eyebrow="管理工作台" title={conclusion} description={summary || undefined} className="weir-workbench-heading" />
    {gates.isSuccess && nodes.isSuccess && <GettingStarted gates={gateList} nodes={nodeList} addGate={() => navigate("/gates?invite=1")} addNode={() => navigate("/gates?new=any")} />}
    <div className="grid min-w-0 items-start gap-[var(--weir-space-6)] xl:grid-cols-[minmax(0,1fr)_minmax(0,321px)]">
      <section className="stack min-w-0" data-tour="overview-attention">
        <SectionHeader title="待办事项" flush />
        <Segmented aria-label="待办分类" value={category} onValueChange={value => { setCategory(value); setLimit(rowLimit); }} options={categories} />
        {selectedQueries.filter(item => !item.query.isSuccess).map(({ key, label, query }) => <div key={key} className="stack-tight">
          <strong>{label} · {query.error ? "读取失败" : "读取中"}</strong>
          <State loading={query.isPending} error={query.error} onRetry={() => void query.refetch()} />
        </div>)}
        {visible.length > 0 ? <InsetRows as="ul">
          {visible.slice(0, limit).map(({ key, kindLabel, object, title, href, label, reason, rank }) => <InsetRow as="li" key={key} className="flex flex-wrap items-start justify-between gap-[var(--weir-space-2)]">
            <div className="min-w-0 flex-1 break-words">
              <strong>{object ? <ObjectLink to={object} /> : <TextLink render={<Link to={href ?? "/system"} />}>{title}</TextLink>}</strong>
              <small className="block text-[var(--weir-ink-2)]">{kindLabel} · {reason}</small>
            </div>
            <Badge variant="status" tone={rank === 0 ? "bad" : rank === 1 ? "warn" : "neutral"}>{label}</Badge>
          </InsetRow>)}
        </InsetRows> : selectedQueries.every(item => item.query.isSuccess) && <State empty={empty && category === "all" ? "还没有添加 VPS 或节点" : "该范围没有需要处理的事"} />}
        {visible.length > limit && <Button size="sm" variant="outline" className="w-fit" onClick={() => setLimit(limit + rowLimit)}>显示更多（还有 {visible.length - limit} 项）</Button>}
      </section>
      <aside className="stack min-w-0" data-tour="overview-inventory">
        <SectionHeader title="管理库存" flush />
        <MetricStrip items={inventory.map(item => ({ label: item.label, value: item.count }))} />
        <div className="flex flex-wrap gap-x-[var(--weir-space-4)] gap-y-[var(--weir-space-2)]">
          <TextLink render={<Link to="/gates" />}>管理 VPS</TextLink>
          <TextLink render={<Link to="/edge-pools" />}>管理优选入口池</TextLink>
          {inventory.map(item => <TextLink key={item.key} render={<Link to={routes[item.key]} />}>{item.manage}</TextLink>)}
          <TextLink render={<Link to="/ops/observe" />}>查看运行观测</TextLink>
        </div>
      </aside>
    </div>
  </div>;
}

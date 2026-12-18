import { useQuery } from "@tanstack/react-query";
import { Badge, BorderBeam, Button, Card, InsetGroup, InsetRow, InsetRows, MetricStrip, Notice, PageHeader, SectionHeader, Segmented, TextLink } from "@weir/ui";
import { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { api, translateErrorCode } from "../api";
import { ASSETS_SUMMARY_QUERY_KEY, ExpiryBadge } from "../components/expiry-fields";
import { State } from "../components/feedback";
import { GettingStarted } from "../components/getting-started";
import { nodeTitle } from "../components/node-summary";
import { ObjectLink } from "../components/object-link";
import { sourceLabel } from "../components/subscription-sources";
import { useRowAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import {
  objectStatus,
  relativeTime,
  type AssetExpiringItem,
  type AssetSummary,
  type Gate,
  type NodeItem,
  type ObjectState,
  type TrafficLeakGateItem,
  type TrafficLeakGroup,
  type TrafficLeakListResponse,
  type UserItem,
} from "../lib/core";
import { bytes, date } from "../lib/models";
import type { ObjectRef } from "../lib/objects";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { sourcesQuery } from "../lib/subscription-sources";

const categories = [
  ["all", "全部"],
  ["leak", "流量泄漏"],
  ["asset", "资产到期"],
  ["node", "节点"],
  ["user", "账户"],
  ["source", "订阅源"],
] as const;
type Category = (typeof categories)[number][0];
type ItemCategory = Exclude<Category, "all">;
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

const routes = { user: "/users", node: "/gates?view=nodes", source: "/subscriptions" } as const;
const readOptions = { refetchInterval: false, refetchOnWindowFocus: true, retry: false } as const;
const rowLimit = 12;

const leakReasonLabels: Record<string, string> = {
  user_disabled: "用户已停用",
  user_expired: "用户已到期",
  user_quota: "用户流量已用完",
  user_deleted: "用户已删除",
  link_disabled: "订阅链接已停用",
  link_expired: "订阅链接已到期",
  link_deleted: "订阅链接已删除",
  link_rotated: "订阅链接已重置",
  node_unauthorized: "节点已取消授权",
  node_deleted: "节点已删除",
  chain_removed: "链式代理已移除",
  edge_entry_removed: "优选入口已移除",
  plan_changed: "套餐已变更",
};

function formatCurrencyMinor(amountMinor: number, currency: string, decimals: number): string {
  const value = amountMinor / 10 ** decimals;
  try {
    return new Intl.NumberFormat("zh-CN", {
      style: "currency",
      currency,
      minimumFractionDigits: decimals,
      maximumFractionDigits: decimals,
    }).format(value);
  } catch {
    return `${value.toFixed(decimals)} ${currency}`;
  }
}

function formatLeakSnapshot(group: TrafficLeakGroup, item: TrafficLeakGateItem): string {
  const userPart = group.user_name || group.user_email || (group.user_id > 0 ? `用户 #${group.user_id}` : "");
  const linkPart = group.link_name || (group.link_id > 0 ? `链接 #${group.link_id}` : "");
  const nodePart = item.node_name || (item.node_id > 0 ? `节点 #${item.node_id}` : "");
  return [userPart, linkPart, nodePart].filter(Boolean).join(" / ") || `凭据 ${item.stats_key}`;
}

function assetExpiryItem(type: "gate" | "exit", item: AssetExpiringItem): WorkItem {
  const kindLabel = type === "gate" ? "VPS 到期" : "外购代理到期";
  const expired = item.expiry_status === "expired";
  const label = expired
    ? item.expiry_days_left != null && item.expiry_days_left < 0
      ? `已到期 ${Math.abs(item.expiry_days_left)} 天`
      : "已到期"
    : item.expiry_days_left === 0
      ? "今日到期"
      : item.expiry_days_left != null
        ? `剩 ${item.expiry_days_left} 天到期`
        : "即将到期";
  const reasonParts = [
    item.expires_date ? `到期日 ${item.expires_date}` : "",
    item.provider_name ? `商家 ${item.provider_name}` : "",
  ].filter(Boolean);
  return {
    key: `asset:${type}:${item.id}`,
    category: "asset",
    kindLabel,
    object: { type, id: item.id, name: item.name || `${type === "gate" ? "VPS" : "代理"} #${item.id}` },
    label,
    reason: reasonParts.join(" · ") || "请核对或续费",
    rank: expired ? 0 : 1,
  };
}

// rank 0 失败、1 警告或过期：都需要动手；2 是没有结论或观测不完整，只在页头计数，不进待办列表
function workItem(
  category: ItemCategory,
  kindLabel: string,
  object: ObjectRef & { name: string },
  state?: ObjectState,
  rank?: number,
  label?: string,
): WorkItem {
  const [status, , reason] = objectStatus(state);
  const priority = state?.status === "failed" ? 0 : state?.status === "warning" ? 1 : 2;
  return {
    key: `${object.type}:${object.id ?? object.key ?? object.name}`,
    category,
    kindLabel,
    object,
    label: label ?? status,
    reason,
    rank: rank ?? priority,
  };
}

export function OverviewPage({ admin = true }: { admin?: boolean }) {
  const navigate = useNavigate();
  const { masked } = usePrivacy();
  const [category, setCategory] = useState<Category>("all");
  const [limit, setLimit] = useState(rowLimit);

  // ADR 0030：概览仅聚焦业务待办（流量泄漏、资产到期、节点、账户、订阅源），不轮询或展示运行基础设施（gate_offline / cert_* / task_failed / ai_down / update_failed）。
  // gates 仅用于首装「开始使用」引导与空库存判断，不纳入待办故障列表。
  const gates = useQuery({
    ...readOptions,
    queryKey: ["gates"],
    queryFn: async ({ signal }) => ((await api("/admin/gates", "GET", undefined, { signal }))?.items ?? []) as Gate[],
  });
  const nodes = useQuery({
    ...readOptions,
    queryKey: ["nodes"],
    queryFn: async ({ signal }) => ((await api("/admin/nodes", "GET", undefined, { signal }))?.items ?? []) as NodeItem[],
  });
  const users = useQuery({
    ...readOptions,
    queryKey: ["users"],
    queryFn: async ({ signal }) => ((await api("/admin/users", "GET", undefined, { signal }))?.items ?? []) as UserItem[],
  });
  const sources = useQuery({ ...readOptions, ...sourcesQuery });
  const trafficLeaks = useQuery({
    ...readOptions,
    enabled: admin,
    queryKey: ["traffic-leaks"],
    queryFn: ({ signal }) => api("/admin/traffic-leaks", "GET", undefined, { signal }) as Promise<TrafficLeakListResponse>,
  });
  const assetSummary = useQuery({
    ...readOptions,
    enabled: admin,
    queryKey: ASSETS_SUMMARY_QUERY_KEY,
    queryFn: ({ signal }) => api("/admin/assets/summary", "GET", undefined, { signal }) as Promise<AssetSummary>,
  });

  const dismissLeak = useRowAction<string>({
    invalidate: [["traffic-leaks"], ["notices"]],
    refetch: () => trafficLeaks.refetch(),
  });

  const gateList = Array.isArray(gates.data) ? gates.data : [];
  const nodeList = Array.isArray(nodes.data) ? nodes.data : [];
  const userList = Array.isArray(users.data) ? users.data : [];
  const sourceList = Array.isArray(sources.data?.items) ? sources.data.items : [];
  const leakGroups = admin && Array.isArray(trafficLeaks.data?.items) ? trafficLeaks.data.items : [];
  const leakRows = leakGroups.flatMap((group) =>
    (group.items.length > 0
      ? group.items
      : [
          {
            gate_id: 0,
            gate_name: "未知 VPS",
            node_id: 0,
            node_name: "",
            stats_key: `group:${group.user_id}:${group.link_id}`,
            reason: group.reason,
            leak_bytes: group.leak_bytes,
            last_seen_at: group.last_seen_at,
            revoked_at: "",
          },
        ]
    ).map((item) => ({ group, item })),
  );

  const summaryData = admin ? assetSummary.data : undefined;
  const expiringAssets = summaryData
    ? [
        ...summaryData.expiring_gates.map((item) => ({ kind: "gate" as const, item })),
        ...summaryData.expiring_exits.map((item) => ({ kind: "exit" as const, item })),
      ]
    : [];

  const inventory = [
    { key: "user", label: "账户", manage: "管理用户", query: users, count: users.isSuccess ? userList.length : null },
    { key: "node", label: "节点", manage: "管理节点", query: nodes, count: nodes.isSuccess ? nodeList.length : null },
    { key: "source", label: "订阅源", manage: "管理订阅源", query: sources, count: sources.isSuccess ? sourceList.length : null },
  ] as const;

  const attention: WorkItem[] = [
    ...(admin
      ? [
          ...(summaryData?.expiring_gates ?? []).map((item) => assetExpiryItem("gate", item)),
          ...(summaryData?.expiring_exits ?? []).map((item) => assetExpiryItem("exit", item)),
        ]
      : []),
    ...userList.flatMap((user) =>
      user.enabled && user.object_state && user.object_state.status !== "ok"
        ? [workItem("user", "账户", { type: "user", id: user.id, name: user.name || user.email }, user.object_state)]
        : [],
    ),
    ...nodeList.flatMap((node) => {
      const state = node.object_state;
      if (!node.enabled || state?.blocked_by_gate || state?.status === "ok") return [];
      if (state?.status === "partial" && node.test?.external === "passed" && node.test.udp.status === "not_applicable") return [];
      return [
        workItem(
          "node",
          "节点",
          { type: "node", id: node.id, name: nodeTitle(node) },
          state,
          undefined,
          state?.status === "partial" ? "观测不完整" : undefined,
        ),
      ];
    }),
    ...sourceList.flatMap((source) => {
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

  const leakQueries = admin ? [{ key: "traffic-leaks", label: "流量泄漏", query: trafficLeaks }] : [];
  const assetQueries = admin ? [{ key: "assets-summary", label: "资产到期与成本", query: assetSummary }] : [];
  const selectedQueries =
    category === "all"
      ? [...leakQueries, ...assetQueries, ...inventory]
      : category === "leak"
        ? leakQueries
        : category === "asset"
          ? assetQueries
          : inventory.filter((item) => item.key === category);

  const showLeaks = admin && leakRows.length > 0 && (category === "all" || category === "leak");
  const visible = attention.filter((item) => item.rank < 2 && (category === "all" || item.category === category));
  const actionable = leakRows.length + attention.filter((item) => item.rank < 2).length;
  const unobserved = attention.filter((item) => item.rank >= 2).length;
  const allMonitoredQueries = [...leakQueries, ...assetQueries, ...inventory];
  const incomplete = allMonitoredQueries.filter((item) => !item.query.isSuccess).length;
  const empty = inventory.every((item) => item.count === 0) && gates.isSuccess && gateList.length === 0;
  const conclusion = actionable
    ? `${actionable} 项需要处理`
    : incomplete
      ? "待办尚未核对完整"
      : empty
        ? "还没有添加 VPS 或节点"
        : "暂无需要处理的事";
  const summary = [
    unobserved ? `${unobserved} 项还没有观测结论，不算待办` : "",
    incomplete ? `${incomplete} 个分类读取失败或仍在读取` : "",
  ]
    .filter(Boolean)
    .join(" · ");

  const visibleCategories = admin ? categories : categories.filter(([key]) => key !== "leak" && key !== "asset");

  useConsoleContext({
    page: "概览",
    list: {
      filters: { 分类: visibleCategories.find(([key]) => key === category)?.[1] ?? "全部" },
      total: visible.length + (showLeaks ? leakRows.length : 0),
      items: visible.slice(0, 20).flatMap((item) => (item.object ? [item.object] : [])),
    },
  });

  return (
    <div className="stack">
      <PageHeader eyebrow="管理工作台" title={conclusion} description={summary || undefined} className="weir-workbench-heading" />
      {admin && gates.isSuccess && nodes.isSuccess && (
        <GettingStarted
          gates={gateList}
          nodes={nodeList}
          addGate={() => navigate("/gates?invite=1")}
          addNode={() => navigate("/gates?new=any")}
        />
      )}
      <div className="grid min-w-0 items-start gap-[var(--weir-space-6)] xl:grid-cols-[minmax(0,1fr)_minmax(0,321px)]">
        <section className="stack min-w-0" data-tour="overview-attention">
          <SectionHeader title="待办事项" flush />
          <Segmented
            aria-label="待办分类"
            value={category}
            onValueChange={(value) => {
              setCategory(value);
              setLimit(rowLimit);
            }}
            options={visibleCategories}
          />
          {selectedQueries
            .filter((item) => !item.query.isSuccess)
            .map(({ key, label, query }) => (
              <div key={key} className="stack-tight">
                <strong>
                  {label} · {query.error ? "读取失败" : "读取中"}
                </strong>
                <State loading={query.isPending} error={query.error} onRetry={() => void query.refetch()} />
              </div>
            ))}

          {showLeaks && (
            <BorderBeam active tone="warn" radius="card">
              <Card className="overflow-hidden border-[var(--weir-bad)] bg-[var(--weir-bad-soft)] p-0" role="region" aria-label="活跃流量泄漏">
                <div className="border-b border-[var(--weir-bad)] px-[var(--weir-space-4)] py-[var(--weir-space-3)]">
                  <Notice tone="bad" className="bg-transparent p-0 before:hidden">
                    检测到 {leakRows.length} 条已停用/已撤销凭据的活跃流量泄漏，请核对对应 VPS 配置是否已下发或连接是否已断开。
                  </Notice>
                </div>
                <InsetRows as="ul">
                  {leakRows.map(({ group, item }) => {
                    const actionKey = `${item.gate_id}:${item.stats_key}`;
                    const snapshotName = maskSensitiveText(formatLeakSnapshot(group, item), masked);
                    const reasonLabel = leakReasonLabels[item.reason || group.reason] ?? (item.reason || group.reason || "凭据已停用");
                    const canDismiss = item.gate_id > 0 && Boolean(item.stats_key);
                    return (
                      <InsetRow
                        as="li"
                        key={actionKey}
                        className="flex flex-wrap items-start justify-between gap-[var(--weir-space-3)]"
                      >
                        <div className="min-w-0 flex-1 space-y-1 break-words">
                          <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
                            <Badge variant="status" tone="bad">流量泄漏</Badge>
                            <strong className="text-[var(--weir-bad-ink)]">{snapshotName}</strong>
                            <Badge variant="soft" tone="bad">{reasonLabel}</Badge>
                          </div>
                          <div className="flex flex-wrap items-center gap-x-[var(--weir-space-3)] gap-y-1 text-meta text-[var(--weir-ink-2)]">
                            <span>
                              涉及 VPS：
                              {item.gate_id > 0 ? (
                                <ObjectLink to={{ type: "gate", id: item.gate_id, name: item.gate_name || `VPS #${item.gate_id}` }} />
                              ) : (
                                item.gate_name || "未知"
                              )}
                            </span>
                            <span>停用后又跑了 {bytes(item.leak_bytes)}</span>
                            <span>最近上报 {relativeTime(item.last_seen_at)}（{date(item.last_seen_at)}）</span>
                          </div>
                        </div>
                        {canDismiss && (
                          <Button
                            size="xs"
                            variant="outline"
                            disabled={dismissLeak.isBusy()}
                            busy={dismissLeak.isBusy(actionKey)}
                            busyText="正在忽略…"
                            onClick={() =>
                              void dismissLeak.run(
                                actionKey,
                                () =>
                                  api(
                                    `/admin/traffic-leaks/${item.gate_id}/${encodeURIComponent(item.stats_key)}/dismiss`,
                                    "POST",
                                  ),
                                "已重设流量泄漏基线",
                                { fail: "忽略流量泄漏失败" },
                              )
                            }
                          >
                            忽略（重设基线）
                          </Button>
                        )}
                      </InsetRow>
                    );
                  })}
                </InsetRows>
              </Card>
            </BorderBeam>
          )}

          {visible.length > 0 ? (
            <InsetRows as="ul">
              {visible.slice(0, limit).map(({ key, kindLabel, object, title, href, label, reason, rank }) => (
                <InsetRow as="li" key={key} className="flex flex-wrap items-start justify-between gap-[var(--weir-space-2)]">
                  <div className="min-w-0 flex-1 break-words">
                    <strong>
                      {object ? (
                        <ObjectLink to={object} />
                      ) : (
                        <TextLink render={<Link to={href ?? "/overview"} />}>{title}</TextLink>
                      )}
                    </strong>
                    <small className="block text-[var(--weir-ink-2)]">
                      {kindLabel} · {maskSensitiveText(reason, masked)}
                    </small>
                  </div>
                  <Badge variant="status" tone={rank === 0 ? "bad" : rank === 1 ? "warn" : "neutral"}>
                    {label}
                  </Badge>
                </InsetRow>
              ))}
            </InsetRows>
          ) : (
            !showLeaks &&
            selectedQueries.every((item) => item.query.isSuccess) && (
              <State
                empty={
                  empty && category === "all" ? "还没有添加 VPS 或节点" : "该范围没有需要处理的事"
                }
              />
            )
          )}
          {visible.length > limit && (
            <Button size="sm" variant="outline" className="w-fit" onClick={() => setLimit(limit + rowLimit)}>
              显示更多（还有 {visible.length - limit} 项）
            </Button>
          )}
        </section>

        <aside className="stack min-w-0" data-tour="overview-inventory">
          <SectionHeader title="管理库存" flush />
          <MetricStrip items={inventory.map((item) => ({ label: item.label, value: item.count }))} />
          <div className="flex flex-wrap gap-x-[var(--weir-space-4)] gap-y-[var(--weir-space-2)]">
            <TextLink render={<Link to="/gates" />}>管理 VPS</TextLink>
            <TextLink render={<Link to="/edge-pools" />}>管理优选入口池</TextLink>
            {inventory.map((item) => (
              <TextLink key={item.key} render={<Link to={routes[item.key]} />}>
                {item.manage}
              </TextLink>
            ))}
            <TextLink render={<Link to="/ops/observe" />}>查看运行观测</TextLink>
          </div>

          {admin && (
            <div className="stack" data-tour="overview-assets">
              <SectionHeader title="月均成本与到期资产" flush />
              {assetSummary.isPending || assetSummary.isError ? (
                <State loading={assetSummary.isPending} error={assetSummary.error} onRetry={() => void assetSummary.refetch()} />
              ) : summaryData ? (
                <div className="stack">
                  <InsetGroup title="原币种月均成本汇总">
                    <InsetRows>
                      {summaryData.monthly_totals.length > 0 ? (
                        summaryData.monthly_totals.map((total) => (
                          <InsetRow key={total.currency} className="flex items-center justify-between gap-2">
                            <span className="text-body">
                              {total.currency} · {total.asset_count} 项
                            </span>
                            <strong className="font-mono text-body tabular-nums">
                              {formatCurrencyMinor(total.amount_minor, total.currency, total.decimals)} / 月
                            </strong>
                          </InsetRow>
                        ))
                      ) : (
                        <InsetRow className="text-meta text-[var(--weir-ink-3)]">暂无已填金额的周期资产</InsetRow>
                      )}
                      <InsetRow className="flex items-center justify-between gap-2">
                        <span className="text-meta text-[var(--weir-ink-2)]">未填金额资产</span>
                        <Badge variant="soft" tone={summaryData.unset_amount_count > 0 ? "warn" : "neutral"}>
                          未填 {summaryData.unset_amount_count} 台
                        </Badge>
                      </InsetRow>
                    </InsetRows>
                  </InsetGroup>

                  <InsetGroup title="即将到期 VPS / 外购代理">
                    <InsetRows>
                      {expiringAssets.length > 0 ? (
                        expiringAssets.map(({ kind, item }) => (
                          <InsetRow
                            key={`${kind}:${item.id}`}
                            className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]"
                          >
                            <div className="min-w-0 flex-1 break-words">
                              <ObjectLink to={{ type: kind, id: item.id, name: item.name }} />
                              <small className="block text-[var(--weir-ink-3)]">
                                {kind === "gate" ? "VPS" : "外购代理"}
                                {item.provider_name ? ` · ${item.provider_name}` : ""}
                                {item.expires_date ? ` · ${item.expires_date}` : ""}
                              </small>
                            </div>
                            <ExpiryBadge
                              status={item.expiry_status}
                              daysLeft={item.expiry_days_left}
                              expiresAt={item.expires_at}
                              expiresDate={item.expires_date}
                            />
                          </InsetRow>
                        ))
                      ) : (
                        <InsetRow className="text-meta text-[var(--weir-ink-3)]">近期没有即将到期的 VPS 或外购代理</InsetRow>
                      )}
                    </InsetRows>
                  </InsetGroup>
                </div>
              ) : null}
            </div>
          )}
        </aside>
      </div>
    </div>
  );
}

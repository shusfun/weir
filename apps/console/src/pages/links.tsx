import { linkNeedsAttention } from "../lib/core";
import { ClientDistribution } from "../components/client-distribution";
// 订阅链接：管理员与普通用户共用一页。默认看自己的额度、订阅链接与拉取统计；管理员可切到某个用户（?user=编号）或全部用户（?user=all）。
// 操作平铺在每条链接卡片上；换地址、换凭据、删除在编辑弹窗里；最近 30 天的拉取按客户端、来源汇总。
import { useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useLiveRefetch, useQuery } from "../lib/query";
import { Badge, Card, CardContent, CopyField, Input, InsetGroup, InsetRow, InsetRows, Meter, Notice, PageHeader, Readout, SectionHeader, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SkeletonCards } from "@weir/ui";
import { api } from "../api";
import { client } from "../lib/client";
import { ClientDownload } from "../components/client-download";
import { ClientIcon } from "../components/client-icon";
import { State } from "../components/feedback";
import { LinkPanel, type NodeOption } from "../components/link-panel";
import { bytes, date } from "../lib/models";
import { formatDisplayIP, maskURLHost, usePrivacy } from "../lib/privacy";
import type { LinkStats, SubscriptionExpiryStatus, TrafficState, UserItem, Withheld } from "../lib/core";
import { useConsoleContext } from "../lib/console-context";
import { RedeemCard } from "../features/accounts/redeem";
import { MainlineBar } from "../components/mainline-bar";

interface Summary {
  quota: number;
  unlimited: boolean;
  used: number;
  expires_at?: string | null;
  monthly_reset: boolean;
  next_reset?: string | null;
  expiry_status?: SubscriptionExpiryStatus;
  days_left?: number | null;
  reset_in_days?: number | null;
  traffic_state?: TrafficState;
  withheld?: Withheld[];
}

function formatExpiryValue(status?: SubscriptionExpiryStatus, daysLeft?: number | null, expiresAt?: string | null) {
  if (status === "unlimited") return "长期有效";
  if (status === "expired") {
    return daysLeft != null && daysLeft < 0 ? `已过期 ${Math.abs(daysLeft)} 天` : "已过期";
  }
  if (status === "expiring" || status === "ok") {
    if (daysLeft === 0) return "今日到期";
    if (daysLeft != null && daysLeft > 0) return `剩 ${daysLeft} 天到期`;
  }
  return expiresAt ? date(expiresAt).split(" ")[0] : "长期有效";
}

function formatResetValue(monthlyReset: boolean, resetInDays?: number | null, nextReset?: string | null) {
  if (resetInDays != null) {
    return resetInDays === 0 ? "今日重置" : `${resetInDays} 天后重置`;
  }
  if (monthlyReset) {
    return nextReset ? date(nextReset).split(" ")[0] : "未知";
  }
  return "不重置";
}

function formatTrafficCaption(unlimited: boolean, quota: number, trafficState?: TrafficState) {
  if (trafficState === "unlimited" || unlimited) return "不限额度";
  if (trafficState === "critical") return quota <= 0 ? "无可用额度（0 B）" : `共 ${bytes(quota)} · 额度已接近或用尽`;
  if (trafficState === "warning") return `共 ${bytes(quota)} · 已用超 80%`;
  if (trafficState === "unknown") return "额度状态未知";
  return `共 ${bytes(quota)}`;
}

function useStats(admin: boolean, user: number | null) {
  const statsInterval = useLiveRefetch(30_000, 120_000);
  return useQuery({
    queryKey: ["link-stats", admin, user],
    queryFn: async () => (await api(admin ? `/admin/link-stats${user ? "?user=" + user : ""}` : "/me/link-stats")).items as LinkStats[],
    refetchInterval: statsInterval,
  });
}

export function LinksPage({ admin }: { admin: boolean }) {
  const [params, setParams] = useSearchParams();
  // 没有 user 参数就是本人的订阅（管理员也一样）；all 是全部用户，数字是某个用户
  const scope = admin ? params.get("user") : null;
  const userParam = Number(scope) || null;
  const stats = useStats(!!scope, userParam);
  const byLink = useMemo(() => new Map((stats.data ?? []).map((s) => [s.id, s])), [stats.data]);
  const [query, setQuery] = useState("");
  const [attention, setAttention] = useState<"all" | "care" | "off">("all");
  const pulled = (stats.data ?? []).filter((s) => s.pulls_24h > 0).length;
  const refused = (stats.data ?? []).reduce((n, s) => n + s.refused_30d, 0);
  const showFilters = admin || (stats.data?.length ?? 0) > 1;
  const activeQuery = showFilters ? query : "";
  const activeAttention = showFilters ? attention : "all";
  const header = (
    <PageHeader
      title={admin ? "订阅链接" : "我的订阅"}
      description={stats.data ? <span className="weir-sum"><span><b>{stats.data.length}</b> 条链接</span><span><b>{pulled}</b> 条 24 小时内拉取过</span>{refused > 0 && <span className="text-[var(--weir-warn-ink)]">{refused} 次不在生效时间内</span>}</span> : "拉取统计未知"}
      actions={admin ? <UserFilter value={scope} onChange={(v) => setParams((p) => { if (v) p.set("user", v); else p.delete("user"); p.delete("focus"); return p; }, { replace: true })} /> : undefined}
    />
  );
  useConsoleContext({
    page: admin ? "订阅链接" : "我的订阅",
    list: {
      filters: admin ? { 用户: scope === "all" ? "全部" : scope ?? "我自己" } : undefined,
      total: stats.data?.length ?? 0,
      items: (stats.data ?? []).slice(0, 20).map((s) => ({ type: "link" as const, name: s.name || "未命名", id: s.id })),
    },
  });
  return (
    <div className="stack">
      {header}
      {admin && <MainlineBar current="links" />}
      {showFilters && (
        <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)]">
          <Input className="w-[261px] max-w-full" aria-label="搜索设备或用户" placeholder="搜索设备或用户" value={query} onChange={(e) => setQuery(e.target.value)} />
          <Segmented aria-label="链接筛选" value={attention} onValueChange={setAttention} options={[["all", `全部 ${stats.data?.length ?? ""}`.trim()], ["care", `需要注意 ${(stats.data ?? []).filter((s) => linkNeedsAttention(s, s)).length}`], ["off", `已停用 ${(stats.data ?? []).filter((s) => !s.enabled).length}`]] as const} />
        </div>
      )}
      {scope ? <AdminLinks user={userParam} stats={byLink} query={activeQuery} attention={activeAttention} /> : <MyLinks admin={admin} stats={byLink} query={activeQuery} attention={activeAttention} />}
      <RecentPulls stats={stats} admin={admin} />
      <StatsOverview stats={stats} scope={scope ? (userParam ? "这个用户" : "全部用户") : undefined} />
    </div>
  );
}

function RecentPulls({ stats, admin }: { stats: ReturnType<typeof useStats>; admin: boolean }) {
  const { masked } = usePrivacy();
  const rows = (stats.data ?? []).filter((s) => s.last_pull);
  return (
    <section className="stack">
      <SectionHeader
        flush
        className="mt-[var(--weir-gap-25)]"
        title="最近拉取"
        actions={admin ? <span className="text-meta text-[var(--weir-ink-3)]">来源只对管理员显示</span> : undefined}
      />
      {stats.isPending || stats.error ? (
        <State
          loading={stats.isPending}
          error={stats.error}
          onRetry={() => void stats.refetch()}
          skeleton={<SkeletonCards count={1} lines={3} />}
        />
      ) : rows.length === 0 ? (
        <State empty="还没有拉取记录" />
      ) : (
        <Card className="overflow-hidden p-0">
          {rows.slice(0, 8).map((s) => (
            <div key={s.id} className="weir-set-row">
              <div className="min-w-0">
                <b className="block truncate">{s.name || "未命名"} · {s.last_pull?.client || "未知客户端"}</b>
                <div className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                  {s.last_pull ? date(s.last_pull.at) : "未知"}
                  {s.last_pull?.ip ? ` · ${formatDisplayIP(s.last_pull.ip, masked)}` : ""}
                </div>
              </div>
              {s.last_pull?.status === "ok"
                ? <span className="text-meta text-[var(--weir-ink-3)]">返回 {s.last_pull.target || "订阅"}</span>
                : <Badge variant="soft" tone="warn">{s.last_pull?.status || "未知"}</Badge>}
            </div>
          ))}
        </Card>
      )}
    </section>
  );
}

function UserFilter({ value, onChange }: { value: string | null; onChange: (v: string | null) => void }) {
  const users = useQuery({ queryKey: ["users"], queryFn: async () => (await api("/admin/users")).items as UserItem[] });
  const current = users.data?.find((u) => String(u.id) === value);
  return (
    <Select value={value ?? "me"} onValueChange={(v) => onChange(v === "me" ? null : String(v))}>
      <SelectTrigger aria-label="查看谁的订阅" className="min-w-44">
        <SelectValue>{current ? current.name || current.email : value === "all" ? "全部用户" : "我自己"}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="me">我自己</SelectItem>
        <SelectItem value="all">全部用户</SelectItem>
        {(users.data ?? []).map((u) => <SelectItem key={u.id} value={String(u.id)}>{u.name ? `${u.name}（${u.email}）` : u.email}</SelectItem>)}
      </SelectContent>
    </Select>
  );
}

// StatsOverview：最近 24 小时 / 30 天的拉取次数、被拒绝（不在生效时间内）的次数、常用客户端。
function StatsOverview({ stats, scope }: { stats: ReturnType<typeof useStats>; scope?: string }) {
  if (stats.isPending || stats.error) return <State loading={stats.isPending} error={stats.error} onRetry={() => stats.refetch()} skeleton={<SkeletonCards count={1} lines={2} />} />;
  const items = stats.data;
  const sum = (f: (s: LinkStats) => number) => items.reduce((n, s) => n + f(s), 0);
  const clients = new Map<string, number>();
  for (const s of items) for (const c of s.clients) clients.set(c.name, (clients.get(c.name) ?? 0) + c.count);

  const active = items.filter((s) => s.enabled && s.state === "active").length;
  return (
    <Card>
      <CardContent className="grid grid-cols-2 gap-3 sm:grid-cols-4 sm:gap-4">
        <Readout label="生效中的链接" value={`${active} / ${items.length}`} caption={scope} />
        <Readout label="近 24 小时拉取" value={`${sum((s) => s.pulls_24h)} 次`} />
        <Readout label="近 30 天拉取" value={`${sum((s) => s.pulls_30d)} 次`} caption={sum((s) => s.refused_30d) > 0 ? `其中 ${sum((s) => s.refused_30d)} 次不在生效时间内` : undefined} />
        <div className="col-span-2 stack sm:col-span-4"><strong className="text-meta">常用客户端</strong><ClientDistribution clients={[...clients].map(([name,count]) => ({ name,count }))} /></div>
      </CardContent>
    </Card>
  );
}

function MyLinks({ admin, stats, query, attention }: { admin: boolean; stats: Map<number, LinkStats>; query: string; attention: "all" | "care" | "off" }) {
  const summaryInterval = useLiveRefetch(30_000, 120_000);
  const summary = useQuery({ queryKey: ["me-subscription"], queryFn: () => api("/me/subscription") as Promise<Summary>, refetchInterval: summaryInterval });
  const nodes = useQuery({ queryKey: ["me-nodes"], queryFn: async () => (await api("/me/nodes")).items as NodeOption[] });
  if (summary.isPending || nodes.isPending || summary.error || nodes.error)
    return <State loading={summary.isPending || nodes.isPending} error={summary.error ?? nodes.error} onRetry={() => { void summary.refetch(); void nodes.refetch(); }} skeleton={<SkeletonCards count={2} lines={2} />} />;
  const s = summary.data;
  const expiryValue = formatExpiryValue(s.expiry_status, s.days_left, s.expires_at);
  const expiryCaption = s.expires_at ? `${date(s.expires_at).split(" ")[0]} · 链接的结束时间不能晚于它` : "链接的结束时间不能晚于它";
  const resetValue = formatResetValue(s.monthly_reset, s.reset_in_days, s.next_reset);
  const resetCaption = s.monthly_reset ? (s.next_reset ? `${date(s.next_reset).split(" ")[0]} · 每月自动清零` : "每月自动清零") : undefined;
  return (
    <>
      <Card>
        <CardContent className="grid gap-4 sm:grid-cols-3">
          <Readout label="已用流量" value={bytes(s.used)} caption={formatTrafficCaption(s.unlimited, s.quota, s.traffic_state)} />
          <Readout label="套餐到期" value={expiryValue} caption={expiryCaption} />
          <Readout label="用量重置" value={resetValue} caption={resetCaption} />
          {!s.unlimited && s.quota > 0 && <Meter className="sm:col-span-3" label="流量使用" value={s.used} max={s.quota} />}
        </CardContent>
      </Card>
      {(s.withheld ?? []).length > 0 && (
        <Notice tone="warn">
          你的套餐有流量额度，以下 WireGuard 节点没有放进订阅：{s.withheld!.map((w) => w.name).join("、")}。WireGuard 没有按用户的流量统计，无法执行额度，只发给不限额度的用户。
        </Notice>
      )}
      {nodes.data.length === 0 && <State empty="暂无可用节点" detail={admin ? "到「VPS 与节点」建好节点后，会自动进入你的订阅。" : "请联系管理员分配节点。"} />}
      <LinkPanel base="/me" planEnds={s.expires_at} stats={stats} variant="tickets" query={query} attention={attention} title="可用链接" description="每条链接凭据独立、共用同一份额度（最多 10 条）" />
      <GroupsCard />
      <RedeemCard />
      <ClientsCard />
    </>
  );
}

// AdminLinks：选了用户时只看这个用户；全部用户时每人一段，各自的「新链接」建在这个用户名下。
function AdminLinks({ user, stats, query, attention }: { user: number | null; stats: Map<number, LinkStats>; query: string; attention: "all" | "care" | "off" }) {
  const users = useQuery({ queryKey: ["users"], queryFn: async () => (await api("/admin/users")).items as UserItem[] });
  if (users.isPending || users.error)
    return <State loading={users.isPending} error={users.error} onRetry={() => void users.refetch()} skeleton={<SkeletonCards count={2} lines={2} />} />;
  const list = user ? users.data.filter((u) => u.id === user) : users.data;
  if (list.length === 0) return <State empty={user ? "这个用户已不存在" : "还没有用户"} />;
  return (
    <>
      {list.map((u) => (
        <Card key={u.id}>
          <CardContent>
            <LinkPanel
              base={`/admin/users/${u.id}`}
              planEnds={u.expires_at}
              stats={stats}
              variant="tickets"
              query={query}
              attention={attention}
              showCredentials={!!user}
              title={u.name ? `${u.name}（${u.email}）` : u.email}
              description={`已用 ${bytes(u.used)}${u.unlimited ? "（不限额度）" : " / " + bytes(u.quota)} · 套餐${formatExpiryValue(u.expiry_status, u.days_left, u.expires_at)}${u.enabled ? "" : " · 账户已停用"}`}
            />
          </CardContent>
        </Card>
      ))}
    </>
  );
}

interface Group {
  id: number;
  name: string;
  url: string;
  expires_at?: string | null;
  last_used_at?: string | null;
}

// GroupsCard：管理员分配给本人的订阅组（外部机场节点，不占用本人额度）；没有分配时不显示。
function GroupsCard() {
  const { masked } = usePrivacy();
  const q = useQuery({ queryKey: ["me-groups"], queryFn: async () => (await api("/me/groups")).items as Group[] });
  if (q.isPending || (q.data && q.data.length === 0)) return null;
  return (
    <InsetGroup title="订阅组" description="管理员分配给你的订阅组，地址各自独立，可直接导入客户端。">
      {q.error ? (
        <State error={q.error} onRetry={() => q.refetch()} />
      ) : (
        <InsetRows>
          {q.data!.map((g) => (
            <InsetRow key={g.id} className="stack">
              <strong>{g.name}{g.expires_at ? <small className="ml-2 text-[var(--weir-ink-3)]">到期 {date(g.expires_at)}</small> : null}</strong>
              <CopyField label={g.name + " 订阅地址"} value={g.url} displayValue={maskURLHost(g.url, masked)} />
            </InsetRow>
          ))}
        </InsetRows>
      )}
    </InsetGroup>
  );
}

// ClientsCard：管理员维护的客户端目录（只显示启用项）；下载按「GitHub 加速」的直连与镜像测速后选择。
function ClientsCard() {
  const q = useQuery({ queryKey: ["client-catalog"], queryFn: () => client.catalog() });
  if (q.isPending) return null;
  const items = (q.data?.clients ?? []).filter((c) => c.enabled);
  return (
    <InsetGroup title="客户端下载" description="下载入口由管理员维护；导入时在链接的「一键导入页」选择对应客户端。">
      {q.error ? (
        <State error={q.error} onRetry={() => q.refetch()} />
      ) : items.length === 0 ? (
        <State empty="管理员尚未提供客户端下载" />
      ) : (
        <InsetRows as="ul">
          {items.map((c) => (
            <InsetRow as="li" key={c.id} className="flex items-center justify-between gap-2">
              <span className="flex min-w-0 items-center gap-2">
                <ClientIcon icon={c.icon} data={c.icon_data} />
                <span className="min-w-0"><strong>{c.name}</strong><small className="block truncate text-[var(--weir-ink-3)]">{c.description}</small></span>
              </span>
              <ClientDownload client={c} />
            </InsetRow>
          ))}
        </InsetRows>
      )}
    </InsetGroup>
  );
}

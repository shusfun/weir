import { linkNeedsAttention } from "../lib/core";
import { ClientDistribution } from "../components/client-distribution";
// 订阅链接：管理员默认查看全部用户（?user=me 看自己、?user=编号 看指定用户），普通用户只看自己；支持 ?node= 按节点筛选。
// 操作平铺在每条链接卡片上；换地址、换凭据、删除在编辑弹窗里；最近 30 天的拉取按客户端、来源汇总。
import { Suspense, lazy, useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { ChevronDown, X } from "lucide-react";
import { useLiveRefetch, useQuery } from "../lib/query";
import { Badge, Button, Card, CardContent, CopyButton, CopyField, InsetGroup, InsetRow, InsetRows, Meter, Notice, PageHeader, Popover, PopoverContent, PopoverDescription, PopoverHeader, PopoverTitle, PopoverTrigger, Readout, SearchInput, SectionHeader, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SkeletonCards, useToast } from "@weir/ui";
import { pullStatusMeta, subscriptionTargetLabel } from "../lib/distribution-view";
import { api } from "../api";
import { client } from "../lib/client";
import { ClientDownload } from "../components/client-download";
import { ClientIcon } from "../components/client-icon";
import { State } from "../components/feedback";
import { LinkPanel, linkVisible, stateText, useLinks, type NodeOption } from "../components/link-panel";
import { bytes, date } from "../lib/models";
import { formatDisplayIP, maskURLHost, usePrivacy } from "../lib/privacy";
import type { AdminUserLinksGroup, AdminUserSummary, LinkStats, SubscriptionExpiryStatus, TrafficState, Withheld } from "../lib/core";
import { isTrafficIdle, trafficCaption, userQuotaSummary } from "../lib/traffic-state";
import { useConsoleContext } from "../lib/console-context";
import { RedeemCard } from "../features/accounts/redeem";
import { MainlineBar } from "../components/mainline-bar";
import { UserGeoHero } from "../components/user-geo-hero";
import { useLinkMap, type LinkMap, type LiveStore } from "../lib/linkmap";
import type { LinkMapDemoScenario } from "../lib/linkmap-demo";

type LinkMapDemoMod = typeof import("../lib/linkmap-demo");
const DevRelationDemoBar = import.meta.env.DEV
  ? lazy(() => import("../components/relation-demo-bar").then((mod) => ({ default: mod.RelationDemoBar })))
  : null;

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
  // 管理员默认查看全部用户；?user=me 看自己；数字看某个用户；?node= 按节点筛选
  const rawUser = admin ? params.get("user") : "me";
  const isSelf = !admin || rawUser === "me";
  const userParam = !isSelf ? Number(rawUser) || null : null;
  const scope = admin ? (isSelf ? "me" : userParam ? String(userParam) : "all") : "me";
  const nodeParam = Number(params.get("node")) || null;
  const [demoMod, setDemoMod] = useState<LinkMapDemoMod | null>(null);
  const rawHeroDemo = import.meta.env.DEV && !admin ? params.get("demo") : null;
  const [heroDemo, setHeroDemo] = useState<LinkMapDemoScenario | null>(null);
  useEffect(() => {
    if (!import.meta.env.DEV || admin || demoMod) return;
    let alive = true;
    void import("../lib/linkmap-demo").then((mod) => {
      if (!alive) return;
      setDemoMod(mod);
      if (rawHeroDemo) {
        const parsed = mod.parseLinkMapDemoScenario(rawHeroDemo);
        if (parsed) setHeroDemo(parsed);
      }
    });
    return () => { alive = false; };
  }, [admin, demoMod, rawHeroDemo]);
  const onHeroDemoChange = (next: LinkMapDemoScenario | null) => {
    setHeroDemo(next);
    setParams(
      (p) => {
        if (!next) p.delete("demo");
        else p.set("demo", next);
        return p;
      },
      { replace: true },
    );
  };
  const adminAllQuery = useQuery({
    queryKey: ["admin-links", "all"],
    enabled: admin,
    queryFn: async () => (await api("/admin/links")).items as AdminUserLinksGroup[],
  });
  const adminUsers = useMemo(() => (adminAllQuery.data ?? []).map((g) => g.user), [adminAllQuery.data]);
  const currentUserObj = userParam ? adminUsers.find((u) => u.id === userParam) : undefined;
  const scopeLabel = !admin
    ? undefined
    : isSelf
      ? "我自己"
      : userParam
        ? currentUserObj ? (currentUserObj.name || currentUserObj.email) : `用户 #${userParam}`
        : "全部用户";
  const stats = useStats(!isSelf, userParam);
  const byLink = useMemo(() => new Map((stats.data ?? []).map((s) => [s.id, s])), [stats.data]);
  const [query, setQuery] = useState("");
  const [attention, setAttention] = useState<"all" | "care" | "off">("all");
  const pulled = (stats.data ?? []).filter((s) => s.pulls_24h > 0).length;
  const refusedItems = useMemo(
    () => (stats.data ?? []).filter((s) => s.refused_30d > 0).sort((a, b) => b.refused_30d - a.refused_30d),
    [stats.data],
  );
  const refused = refusedItems.reduce((n, s) => n + s.refused_30d, 0);
  const showFilters = admin || (stats.data?.length ?? 0) > 1 || Boolean(nodeParam);
  const activeQuery = showFilters ? query : "";
  const activeAttention = showFilters ? attention : "all";
  const locateLink = (s: LinkStats) => {
    setQuery("");
    setAttention("all");
    requestAnimationFrame(() => {
      const el = document.querySelector<HTMLElement>(`[data-object="${CSS.escape(`link:${s.id}`)}"]`);
      if (el) el.scrollIntoView({ behavior: "smooth", block: "center" });
    });
  };
  const header = (
    <PageHeader
      title={admin ? "订阅链接" : "我的订阅"}
      description={
        <span className="weir-sum">
          {scopeLabel && <span>当前对象：<b>{scopeLabel}</b></span>}
          {stats.data ? (
            <>
              <span><b>{stats.data.length}</b> 条链接</span>
              <span><b>{pulled}</b> 条 24 小时内拉取过</span>
              {refused > 0 && <RefusedPullsPopover refused={refused} items={refusedItems} admin={!isSelf} onLocate={locateLink} />}
            </>
          ) : (
            <span>拉取统计未知</span>
          )}
        </span>
      }
      actions={
        admin ? (
          <UserFilter
            users={adminUsers}
            value={scope}
            onChange={(v) =>
              setParams(
                (p) => {
                  if (v === "all") p.delete("user");
                  else p.set("user", v);
                  p.delete("focus");
                  return p;
                },
                { replace: true },
              )
            }
          />
        ) : undefined
      }
    />
  );
  useConsoleContext({
    page: admin ? "订阅链接" : "我的订阅",
    list: {
      filters: {
        ...(admin ? { 用户: scopeLabel ?? "全部用户" } : {}),
        ...(nodeParam ? { 节点: `#${nodeParam}` } : {}),
      },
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
          <SearchInput
            className="w-[261px] max-w-full"
            aria-label="搜索设备或用户"
            placeholder="搜索设备或用户"
            value={query}
            clearable
            clearLabel="清除搜索"
            onChange={(e) => setQuery(e.target.value)}
            onClear={() => setQuery("")}
          />
          <Segmented aria-label="链接筛选" value={attention} onValueChange={setAttention} options={[["all", `全部 ${stats.data?.length ?? ""}`.trim()], ["care", `需要注意 ${(stats.data ?? []).filter((s) => linkNeedsAttention(s, s)).length}`], ["off", `已停用 ${(stats.data ?? []).filter((s) => !s.enabled).length}`]] as const} />
          {nodeParam && (
            <Badge variant="soft" tone="info" className="gap-[var(--weir-gap-5)] pr-[var(--weir-gap-5)]">
              <span className="tabular-nums">含节点 #{nodeParam}</span>
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                aria-label="清除节点筛选"
                onClick={() =>
                  setParams(
                    (p) => {
                      p.delete("node");
                      return p;
                    },
                    { replace: true },
                  )
                }
              >
                <X aria-hidden />
              </Button>
            </Badge>
          )}
        </div>
      )}
      {!isSelf ? (
        <AdminLinks
          user={userParam}
          allGroups={adminAllQuery}
          stats={byLink}
          query={activeQuery}
          attention={activeAttention}
          nodeFilter={nodeParam ?? undefined}
        />
      ) : (
        <MyLinks
          admin={admin}
          stats={byLink}
          query={activeQuery}
          attention={activeAttention}
          nodeFilter={nodeParam ?? undefined}
          demoScenario={heroDemo}
          demoMod={demoMod}
          onDemoChange={onHeroDemoChange}
        />
      )}
      <RecentPulls stats={stats} admin={admin} />
      <StatsOverview stats={stats} scope={!isSelf ? (userParam ? "这个用户" : "全部用户") : undefined} />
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
                ? <span className="shrink-0 whitespace-nowrap text-meta text-[var(--weir-ink-3)]">返回 {subscriptionTargetLabel(s.last_pull.target)}</span>
                : (() => {
                    const meta = pullStatusMeta(s.last_pull?.status);
                    return <Badge variant="soft" tone={meta.tone === "neutral" ? "neutral" : meta.tone}>{meta.label}</Badge>;
                  })()}
            </div>
          ))}
        </Card>
      )}
    </section>
  );
}

function RefusedPullsPopover({
  refused,
  items,
  admin,
  onLocate,
}: {
  refused: number;
  items: LinkStats[];
  admin: boolean;
  onLocate: (s: LinkStats) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            type="button"
            size="xs"
            variant="ghost"
            className="h-auto gap-[var(--weir-gap-3)] px-[var(--weir-gap-5)] py-0 text-[var(--weir-warn-ink)] hover:text-[var(--weir-warn-ink)]"
          />
        }
      >
        <span>近 30 天 {refused} 次拉取未通过</span>
        <ChevronDown aria-hidden className="size-3.5" />
      </PopoverTrigger>
      <PopoverContent align="start" className="w-[341px] max-w-[calc(100vw-32px)]">
        <PopoverHeader>
          <PopoverTitle>近 30 天拉取未通过（{refused} 次）</PopoverTitle>
          <PopoverDescription>
            客户端尝试更新这些链接时，因未到开始时间、已过结束时间（含套餐到期）或生成失败被拒绝。点选下方链接可定位并编辑生效时段。
          </PopoverDescription>
        </PopoverHeader>
        <div className="max-h-64 overflow-y-auto p-1">
          {items.map((s) => {
            const [label, tone] = !s.enabled ? ["已停用", "warn" as const] : stateText[s.state ?? "active"];
            return (
              <Button
                key={s.id}
                type="button"
                variant="ghost"
                size="sm"
                className="h-auto w-full justify-between gap-[var(--weir-gap-9)] py-[var(--weir-gap-7)] text-left"
                onClick={() => {
                  setOpen(false);
                  onLocate(s);
                }}
              >
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium text-[var(--weir-ink)]">{s.name || "未命名"}</span>
                  {admin && s.user && <span className="block truncate text-fine text-[var(--weir-ink-3)]">{s.user}</span>}
                </span>
                <span className="flex shrink-0 items-center gap-[var(--weir-gap-7)]">
                  <Badge variant="soft" tone={tone}>{label}</Badge>
                  <span className="tabular-nums text-meta text-[var(--weir-warn-ink)]">{s.refused_30d} 次</span>
                </span>
              </Button>
            );
          })}
        </div>
      </PopoverContent>
    </Popover>
  );
}

function UserFilter({ users, value, onChange }: { users: AdminUserSummary[]; value: string; onChange: (v: string) => void }) {
  const current = users.find((u) => String(u.id) === value);
  return (
    <Select value={value} onValueChange={(v) => onChange(String(v))}>
      <SelectTrigger aria-label="查看谁的订阅" className="min-w-44">
        <SelectValue>{current ? current.name || current.email : value === "me" ? "我自己" : "全部用户"}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="all">全部用户</SelectItem>
        <SelectItem value="me">我自己</SelectItem>
        {users.map((u) => <SelectItem key={u.id} value={String(u.id)}>{u.name ? `${u.name}（${u.email}）` : u.email}</SelectItem>)}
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
      <CardContent className="grid grid-cols-2 gap-[var(--weir-space-3)] sm:grid-cols-3 sm:gap-[var(--weir-space-4)]">
        <Readout label="生效中的链接" value={`${active} / ${items.length}`} caption={scope} />
        <Readout label="近 24 小时拉取" value={`${sum((s) => s.pulls_24h)} 次`} />
        <Readout label="近 30 天拉取" value={`${sum((s) => s.pulls_30d)} 次`} caption={sum((s) => s.refused_30d) > 0 ? `其中 ${sum((s) => s.refused_30d)} 次未通过（不在生效时间或失败）` : undefined} />
        <div className="col-span-2 stack sm:col-span-3"><strong className="text-meta">常用客户端</strong><ClientDistribution clients={[...clients].map(([name,count]) => ({ name,count }))} /></div>
      </CardContent>
    </Card>
  );
}

function MyLinks({
  admin,
  stats,
  query,
  attention,
  nodeFilter,
  demoScenario,
  demoMod,
  onDemoChange,
}: {
  admin: boolean;
  stats: Map<number, LinkStats>;
  query: string;
  attention: "all" | "care" | "off";
  nodeFilter?: number;
  demoScenario: LinkMapDemoScenario | null;
  demoMod: LinkMapDemoMod | null;
  onDemoChange: (next: LinkMapDemoScenario | null) => void;
}) {
  const toast = useToast();
  const summaryInterval = useLiveRefetch(30_000, 120_000);
  const summary = useQuery({ queryKey: ["me-subscription"], queryFn: () => api("/me/subscription") as Promise<Summary>, refetchInterval: summaryInterval });
  const nodes = useQuery({ queryKey: ["me-nodes"], queryFn: async () => (await api("/me/nodes")).items as NodeOption[] });
  const myLinks = useLinks("/me");
  const defaultLink = useMemo(() => {
    const list = myLinks.data ?? [];
    return (
      list.find((l) => l.enabled && (l.state ?? "active") === "active" && Boolean(l.url)) ??
      list.find((l) => l.enabled && Boolean(l.url)) ??
      null
    );
  }, [myLinks.data]);
  const isDemo = import.meta.env.DEV && !admin && demoScenario !== null && demoMod !== null;
  const liveMap = useLinkMap(false, { enabled: !admin && !isDemo });
  const demoMap = useMemo<{ map: LinkMap; store: LiveStore } | null>(
    () => (isDemo && demoScenario && demoMod ? demoMod.buildLinkMapDemo(demoScenario, { admin: false }) : null),
    [isDemo, demoScenario, demoMod],
  );
  const heroMap = demoMap?.map ?? liveMap.map;
  const heroStore = demoMap?.store ?? liveMap.store;
  if (summary.isPending || nodes.isPending || summary.error || nodes.error)
    return <State loading={summary.isPending || nodes.isPending} error={summary.error ?? nodes.error} onRetry={() => { void summary.refetch(); void nodes.refetch(); }} skeleton={<SkeletonCards count={2} lines={2} />} />;
  const s = summary.data;
  const expiryValue = formatExpiryValue(s.expiry_status, s.days_left, s.expires_at);
  const expiryCaption = s.expires_at ? `${date(s.expires_at).split(" ")[0]} · 链接的结束时间不能晚于它` : "链接的结束时间不能晚于它";
  const resetValue = formatResetValue(s.monthly_reset, s.reset_in_days, s.next_reset);
  const resetCaption = s.monthly_reset
    ? (s.next_reset ? `${date(s.next_reset).split(" ")[0]} · 每月自动清零` : "每月自动清零")
    : s.unlimited
      ? "不限额度，无需清零"
      : isTrafficIdle(s.traffic_state, s.unlimited, s.quota)
        ? "分配额度后自动生效"
        : "按总配额累计";
  const expiryTone = s.expiry_status === "expired" ? "bad" : s.expiry_status === "expiring" ? "warn" : undefined;
  return (
    <>
      {!admin && import.meta.env.DEV && DevRelationDemoBar && (
        <Suspense fallback={null}>
          <DevRelationDemoBar scenario={demoScenario} onChange={onDemoChange} compact />
        </Suspense>
      )}
      {!admin && heroMap && (
        <UserGeoHero map={heroMap} store={heroStore} usedBytes={s.used} defaultLink={defaultLink} liveTick={liveMap.tick} />
      )}
      <Card>
        <CardContent className="grid gap-[var(--weir-space-4)] sm:grid-cols-3">
          {!admin && !heroMap && defaultLink && (
            <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)] border-b border-[var(--weir-line-soft)] pb-[var(--weir-space-3)] sm:col-span-3">
              <CopyButton
                value={defaultLink.url}
                size="sm"
                onError={() => toast("复制失败", { description: "浏览器未允许复制，请在下方链接卡片里手动复制。", tone: "warn" })}
              >
                复制订阅
              </CopyButton>
              <span className="min-w-0 truncate text-fine text-[var(--weir-ink-3)]" title={`${defaultLink.name || "默认链接"} · ${defaultLink.nodes} 个节点`}>
                {defaultLink.name || "默认链接"} · {defaultLink.nodes} 个节点
              </span>
            </div>
          )}
          <Readout label="已用流量" value={s.used == null ? null : bytes(s.used)} caption={trafficCaption(s.unlimited, s.quota, s.traffic_state, bytes)} />
          <Readout
            label={
              <span className="inline-flex items-center gap-[var(--weir-gap-5)]">
                <span>套餐到期</span>
                {expiryTone && <Badge variant="soft" tone={expiryTone}>{s.expiry_status === "expired" ? "已过期" : "即将到期"}</Badge>}
              </span>
            }
            value={expiryValue}
            caption={expiryCaption}
          />
          <Readout label="用量重置" value={resetValue} caption={resetCaption} />
          {!s.unlimited && !isTrafficIdle(s.traffic_state, s.unlimited, s.quota) && s.quota > 0 && <Meter className="sm:col-span-3" label="流量使用" value={s.used} max={s.quota} />}
        </CardContent>
      </Card>
      {(s.withheld ?? []).length > 0 && (
        <Notice tone="warn">
          你的套餐有流量额度，以下 WireGuard 节点没有放进订阅：{s.withheld!.map((w) => w.name).join("、")}。WireGuard 没有按用户的流量统计，无法执行额度，只发给不限额度的用户。
        </Notice>
      )}
      {nodes.data.length === 0 && <State empty="暂无可用节点" detail={admin ? "到「VPS 与节点」建好节点后，会自动进入你的订阅。" : "请联系管理员分配节点。"} />}
      <LinkPanel base="/me" planEnds={s.expires_at} stats={stats} variant="tickets" query={query} attention={attention} nodeFilter={nodeFilter} title="可用链接" description="每条链接凭据独立、共用同一份额度（最多 10 条）" />
      <GroupsCard />
      {!admin && <RedeemCard />}
      <ClientsCard />
    </>
  );
}

// AdminLinks：一次请求取齐全部用户摘要、链接与节点摘要；单用户时再按需取该用户的 entries 凭据原文。
function AdminLinks({
  user,
  allGroups,
  stats,
  query,
  attention,
  nodeFilter,
}: {
  user: number | null;
  allGroups: { data?: AdminUserLinksGroup[]; isPending: boolean; error: unknown; refetch: () => unknown };
  stats: Map<number, LinkStats>;
  query: string;
  attention: "all" | "care" | "off";
  nodeFilter?: number;
}) {
  const singleGroup = useQuery({
    queryKey: ["admin-links", user],
    enabled: Boolean(user),
    queryFn: async () => (await api(`/admin/links?user=${user}`)).items as AdminUserLinksGroup[],
  });
  const active = user ? singleGroup : allGroups;
  if (active.isPending || active.error)
    return <State loading={active.isPending} error={active.error} onRetry={() => void active.refetch()} skeleton={<SkeletonCards count={2} lines={2} />} />;
  const groups = active.data ?? [];
  if (groups.length === 0) return <State empty={user ? "这个用户已不存在" : "还没有用户"} />;
  const filteredGroups = nodeFilter
    ? groups.filter((g) => g.links.some((l) => l.all_nodes || (l.node_ids ?? []).includes(nodeFilter)))
    : groups;
  if (filteredGroups.length === 0) return <State empty={`没有包含节点 #${nodeFilter} 的订阅链接`} />;
  return (
    <div className="grid grid-cols-1 gap-[var(--weir-gap-17)] xl:grid-cols-2">
      {filteredGroups.map((group) => {
        const u = group.user;
        const visibleCount = group.links.filter((l) => linkVisible(l, stats.get(l.id), query, attention, nodeFilter)).length;
        const spanFull = Boolean(user) || visibleCount > 1;
        return (
          <Card key={u.id} className={spanFull ? "xl:col-span-2" : undefined}>
            <CardContent>
              <LinkPanel
                base={"/admin/users/" + u.id}
                preloadedLinks={group.links}
                preloadedNodes={group.nodes}
                planEnds={u.expires_at}
                stats={stats}
                variant="tickets"
                query={query}
                attention={attention}
                nodeFilter={nodeFilter}
                showCredentials={!!user}
                title={u.name ? `${u.name}（${u.email}）` : u.email}
                description={`${userQuotaSummary(u.used, u.unlimited, u.quota, u.traffic_state, bytes)} · 套餐${formatExpiryValue(u.expiry_status, u.days_left, u.expires_at)}${u.enabled ? "" : " · 账户已停用"}`}
              />
            </CardContent>
          </Card>
        );
      })}
    </div>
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
              <strong className="flex flex-wrap items-baseline gap-x-[var(--weir-space-2)] gap-y-[var(--weir-gap-5)]">
                <span>{g.name}</span>
                {g.expires_at ? <small className="font-normal tabular-nums text-[var(--weir-ink-3)]">到期 {date(g.expires_at)}</small> : null}
              </strong>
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
            <InsetRow as="li" key={c.id} className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
              <span className="flex min-w-0 flex-1 basis-[181px] items-center gap-[var(--weir-space-2)]">
                <ClientIcon icon={c.icon} data={c.icon_data} />
                <span className="min-w-0"><strong className="block truncate">{c.name}</strong><small className="block truncate text-[var(--weir-ink-3)]" title={c.description}>{c.description}</small></span>
              </span>
              <ClientDownload client={c} />
            </InsetRow>
          ))}
        </InsetRows>
      )}
    </InsetGroup>
  );
}

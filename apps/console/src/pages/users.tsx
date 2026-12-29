// 用户：一个窗口建用户与套餐；详情中查看 / 管理其订阅链接（含凭据原文）与自建链式代理。
import { useQueryClient } from "@tanstack/react-query";
import { Fragment, useCallback, useEffect, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { useQuery } from "../lib/query";
import { ActionGroup, Avatar, Badge, BulkBar, Button, Card, CardContent, Checkbox, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, DotCrowd, Field, HealthStrip, Input, InsetRow, InsetRows, Notice, PageHeader, PageState, Radio, RadioGroup, SearchInput, Segmented, SkeletonList, SkeletonTable, StatusLamp, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TextLink, TrafficUsage, CopyButton, useConfirm, useToast } from "@weir/ui";
import { ChevronRight, Pencil, Plus, RotateCcw, Trash2 } from "lucide-react";
import { Link } from "react-router-dom";
import { api, clause } from "../api";
import { useRowAction } from "../lib/action";
import { State } from "../components/feedback";
import { UserForm } from "../components/user-form";
import { UserDetailView } from "../components/user-detail-view";
import { bytes, shortDate } from "../lib/models";
import { useConsoleContext } from "../lib/console-context";
import { ObjectLink, dataObject, useDialogParam } from "../components/object-link";
import { healthBucketsByKey, objectHref, useObjectHealth, type ObjectRef } from "../lib/objects";
import { objectStatus, userStatusGroup, type BulkActionResult, type BulkUserBatchDryRunResponse, type BulkUserBatchExecuteResponse, type NodeItem, type UserItem, type UserStatusGroupKind, type Withheld } from "../lib/core";
import { deleteUserToast } from "../lib/user-delete";
import { isTrafficIdle, trafficWidgetValueText } from "../lib/traffic-state";

const statusGroupOrder: Record<UserStatusGroupKind, number> = { care: 0, unknown: 1, idle: 2, ok: 3, disabled: 4 };

function needsCare(u: UserItem) {
  return userStatusGroup(u) === "care";
}

export function userStatusBadgeMeta(
  u: Pick<UserItem, "object_state">,
  grp: UserStatusGroupKind,
): { variant: "status" | "soft"; badgeTone: "ok" | "warn" | "bad" | "neutral"; lampTone: "ok" | "warn" | "bad" | "unknown" | null; label: string } {
  const [stateLabel, rawTone] = objectStatus(u.object_state);
  if (grp === "care") {
    const badgeTone = rawTone === "bad" ? "bad" : rawTone === "warn" ? "warn" : "neutral";
    const lampTone = rawTone === "bad" ? "bad" : rawTone === "warn" ? "warn" : "unknown";
    return { variant: "status", badgeTone, lampTone, label: stateLabel || "未知" };
  }
  if (grp === "idle") {
    return { variant: "soft", badgeTone: "neutral", lampTone: null, label: stateLabel };
  }
  if (grp === "disabled") {
    return { variant: "soft", badgeTone: "neutral", lampTone: null, label: "已停用" };
  }
  if (grp === "unknown") {
    return { variant: "status", badgeTone: "neutral", lampTone: "unknown", label: "未知" };
  }
  return { variant: "status", badgeTone: "ok", lampTone: "ok", label: "可使用" };
}

function userLabel(u: { name?: string; email?: string; user_id?: number }) {
  if (u.name && u.email) return `${u.name}（${u.email}）`;
  return u.name || u.email || (u.user_id != null ? `用户 #${u.user_id}` : "未知用户");
}

// 链接列直接消费列表接口下发的 link_names 与 links 总数，不再逐行请求用户详情。
function LinkNames({ user }: { user: UserItem }) {
  const names = (user.link_names ?? []).map((n) => n.trim() || "未命名链接");
  if (!user.links && names.length === 0) return <span className="text-meta text-[var(--weir-ink-3)]">没有链接</span>;
  if (names.length === 0) return <span className="tabular-nums text-meta text-[var(--weir-ink-2)]">{user.links} 条链接</span>;
  const shown = names.slice(0, 2);
  const rest = Math.max(0, (user.links || names.length) - shown.length);
  return (
    <div className="flex min-w-0 max-w-[220px] items-center gap-1" title={names.join("、")}>
      {shown.map((name, idx) => (
        <Badge key={`${name}-${idx}`} variant="soft" tone="neutral" className="min-w-0 max-w-[112px]">
          <span className="min-w-0 truncate">{name}</span>
        </Badge>
      ))}
      {rest > 0 && <Badge variant="outline" className="shrink-0 tabular-nums">+{rest}</Badge>}
    </div>
  );
}

export function UsersPage() {
  const client = useQueryClient();
  const confirm = useConfirm();
  const users = useQuery({ queryKey: ["users"], queryFn: async () => (await api("/admin/users")).items as UserItem[] });
  const nodes = useQuery({ queryKey: ["nodes"], queryFn: async () => (await api("/admin/nodes")).items as NodeItem[] });
  const [form, setForm] = useState<UserItem | "new" | null>(null);
  const [query, setQuery] = useState("");
  const [groupBy, setGroupBy] = useState("status");
  const [picked, setPicked] = useState<number[]>([]);
  const [bulkBatch, setBulkBatch] = useState<{ mode: "renew" | "disable"; ids: number[] } | null>(null);
  const [showNormal, setShowNormal] = useState(true);
  const [created, setCreated] = useState<UserItem | null>(null);
  const { run: act, isBusy } = useRowAction<string>({ refetch: users.refetch });
  // 地址栏：?user=编号 是这个用户的详情（对象链接、dsh 的界面导航）；?link= / ?chain= 只知道编号时，
  // 先向中心查它属于哪个用户，再打开那个用户并高亮这一项。
  const detailParam = useDialogParam("user", users.data, users.isSuccess);
  const detail = detailParam.current;
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const toast = useToast();
  useEffect(() => {
    for (const type of ["link", "chain"] as const) {
      const id = params.get(type);
      if (!id) continue;
      void api(`/admin/objects/${type}/${encodeURIComponent(id)}`)
        .then((r) => navigate(objectHref(r.object as ObjectRef), { replace: true }))
        .catch(() => {
          toast("没有找到要打开的对象", { tone: "warn", description: "它可能已被删除。" });
          navigate("/users", { replace: true });
        });
    }
  }, [params, navigate, toast]);
  useConsoleContext({ page: "用户", list: { total: users.data?.length ?? 0, items: (users.data ?? []).slice(0, 20).map((u) => ({ type: "user", name: u.name || u.email, id: u.id })) } });
  useConsoleContext(detail ? { object: { type: "user", name: detail.name || detail.email, id: detail.id }, dialog: { title: "用户详情" } } : null);
  const list = users.data ?? [];
  const userHealthQ = useObjectHealth("user", list.map((u) => u.id));
  const userHealthMap = healthBucketsByKey(userHealthQ.data);
  const careCount = list.filter(needsCare).length;
  const idleCount = list.filter((u) => userStatusGroup(u) === "idle").length;
  const totalKnown = list.length === 0 || list.some((u) => Number.isFinite(u.used));
  const total = list.reduce((sum, u) => sum + (Number.isFinite(u.used) ? u.used : 0), 0);
  const header = (
    <PageHeader
      size="data"
      title="用户"
      description={users.data ? (
        <span className="weir-sum">
          <span><b className="tabular-nums">{list.length}</b> 个用户</span>
          <span><b className="tabular-nums">{list.filter((u) => u.enabled).length}</b> 个启用</span>
          {careCount > 0 && <span className="text-[var(--weir-warn-ink)]"><b className="tabular-nums">{careCount}</b> 个需要处理</span>}
          {idleCount > 0 && <span className="text-[var(--weir-ink-3)]"><b className="tabular-nums">{idleCount}</b> 个待分配额度</span>}
          <span className="tabular-nums">本月共 {totalKnown ? bytes(total) : "未知"}</span>
        </span>
      ) : "正在读取用户"}
      actions={<Button className="whitespace-nowrap" onClick={() => setForm("new")}><Plus />新建用户</Button>}
    />
  );
  return (
    <div className="stack">
      {header}
      {users.data && users.data.length > 0 && (
        <Card className="px-[var(--weir-gap-25)] py-[var(--weir-gap-21)]">
          <div className="mb-[var(--weir-gap-13)] flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
            <span className="text-meta text-[var(--weir-ink-2)]">全部用户 · 圆点大小对应本月流量</span>
            <span className="weir-legend flex-wrap gap-y-1">
              <span><i data-tone="ok" />可使用</span>
              <span><i data-tone="warn" />需要处理</span>
              <span><i data-tone="bad" />异常/到期</span>
              <span><i data-tone="idle" />待分配额度</span>
              <span><i data-tone="off" />已停用</span>
            </span>
          </div>
          <DotCrowd
            label="全部用户 · 点越大本月流量越多"
            onSelect={(id) => detailParam.open(Number(id))}
            members={(() => {
              const maxUsed = Math.max(1, ...list.map((v) => (Number.isFinite(v.used) ? v.used : 0)));
              return users.data.map((u) => {
                const statusLabel = u.object_state?.label;
                const displayName = u.name || u.email;
                return {
                  id: String(u.id),
                  name: statusLabel ? `${displayName} · ${statusLabel}` : displayName,
                  weight: Number.isFinite(u.used) ? Math.max(0.08, u.used / maxUsed) : null,
                  tone: u.object_state?.status === "idle" ? "idle" : objectStatus(u.object_state)[1],
                };
              });
            })()}
          />
        </Card>
      )}
      {users.data && users.data.length > 0 && (
        <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)]">
          <SearchInput
            className="w-[281px] max-w-full"
            aria-label="搜索邮箱或名称"
            placeholder="搜索邮箱或名称"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onClear={() => setQuery("")}
          />
          <Segmented aria-label="分组与排序" value={groupBy} onValueChange={setGroupBy} options={[["status", "按状态分组"], ["traffic", "按流量排序"], ["all", "全部平铺"]] as const} />
          <span className="flex-1" />
          <BulkBar count={picked.length}>
            <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={isBusy() || !!bulkBatch} onClick={() => setBulkBatch({ mode: "renew", ids: picked })}>续期 30 天</Button>
            <Button size="sm" variant="outline" className="whitespace-nowrap" disabled={isBusy() || !!bulkBatch} onClick={() => setBulkBatch({ mode: "disable", ids: picked })}>停用</Button>
          </BulkBar>
        </div>
      )}
      {users.isPending || users.error ? (
        <State
          loading={users.isPending}
          error={users.error}
          onRetry={() => users.refetch()}
          skeleton={<SkeletonTable columns={[<span className="sr-only">选择</span>, "用户", "本月流量", "节点", "链接", "到期 / 重置", "状态 / 24h 健康", <span className="sr-only">操作</span>]} rows={4} lines={2} />}
        />
      ) : users.data.length === 0 ? (
        <PageState
          kind="empty"
          title="还没有用户"
          detail="给朋友开账号时在这里建：一次设好额度、到期和节点，保存后自动生成订阅链接。"
          action={<Button variant="outline" onClick={() => setForm("new")}><Plus />新建用户</Button>}
        />
      ) : (
        (() => {
          const keyword = query.trim().toLowerCase();
          const hideNormal = groupBy === "status" && keyword === "" && !showNormal;
          const filtered = [...users.data]
            .filter((u) => `${u.email} ${u.name ?? ""}`.toLowerCase().includes(keyword))
            .sort((a, b) =>
              groupBy === "traffic"
                ? b.used - a.used
                : groupBy === "all"
                  ? a.id - b.id
                  : statusGroupOrder[userStatusGroup(a)] - statusGroupOrder[userStatusGroup(b)] || a.id - b.id,
            );
          if (filtered.length === 0) {
            return (
              <Card className="overflow-hidden p-0">
                <PageState
                  size="sm"
                  kind="empty"
                  title="没有匹配的用户"
                  detail="换个关键词，或清除搜索条件查看全部用户。"
                  action={<Button size="sm" variant="outline" className="whitespace-nowrap" onClick={() => setQuery("")}>清除搜索</Button>}
                />
              </Card>
            );
          }
          const groupCounts = new Map<UserStatusGroupKind, number>();
          for (const item of filtered) {
            const g = userStatusGroup(item);
            groupCounts.set(g, (groupCounts.get(g) ?? 0) + 1);
          }
          const renderGroupLabel = (grp: UserStatusGroupKind, groupCount: number) =>
            grp === "care" ? (
              <span className="tabular-nums">需要处理 · {groupCount}</span>
            ) : grp === "unknown" ? (
              <span className="tabular-nums">状态未知 · {groupCount}</span>
            ) : grp === "idle" ? (
              <span className="tabular-nums">待分配额度 · {groupCount}</span>
            ) : grp === "disabled" ? (
              <span className="tabular-nums">已停用 · {groupCount}</span>
            ) : (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="h-auto px-0 py-0.5 font-semibold text-inherit hover:bg-transparent"
                aria-expanded={!hideNormal}
                aria-label={!hideNormal ? "收起正常用户" : "展开正常用户"}
                onClick={() => setShowNormal((v) => !v)}
              >
                <span className="tabular-nums">正常 · {groupCount}</span>
                <ChevronRight className={`size-4 transition-[rotate] duration-[var(--weir-spring-dur)] ease-[var(--weir-spring)] ${!hideNormal ? "rotate-90" : "rotate-0"}`} />
              </Button>
            );
          const renderProxyModeBadge = (u: UserItem) => {
            if (u.role === "admin") return null;
            if (u.proxy_mode !== "inherit" && u.proxy_mode !== "custom") return null;
            const isCustom = u.proxy_mode === "custom";
            return (
              <TextLink
                render={<Link to={`/proxy?user=${u.id}`} />}
                className="no-underline hover:no-underline"
                aria-label={`前往特调 ${u.name || u.email} 的分组与分流`}
              >
                <Badge variant="soft" tone={isCustom ? "info" : "neutral"}>
                  {isCustom ? "已特调" : "跟随全局"}
                </Badge>
              </TextLink>
            );
          };
          const renderStatusBadge = (u: UserItem, grp: UserStatusGroupKind) => {
            const statusMeta = userStatusBadgeMeta(u, grp);
            return (
              <div className="flex flex-wrap items-center gap-[var(--weir-gap-5)]">
                {statusMeta.variant === "status" && statusMeta.lampTone ? (
                  <Badge variant="status" tone={statusMeta.badgeTone} className="pl-0">
                    <StatusLamp tone={statusMeta.lampTone} />
                    {statusMeta.label}
                  </Badge>
                ) : (
                  <Badge variant="soft" tone={statusMeta.badgeTone}>{statusMeta.label}</Badge>
                )}
                {renderProxyModeBadge(u)}
              </div>
            );
          };
          const renderTraffic = (u: UserItem) =>
            isTrafficIdle(u.traffic_state, u.unlimited, u.quota) ? (
              <span className="text-meta text-[var(--weir-ink-3)]">
                {trafficWidgetValueText({
                  known: true,
                  pending: false,
                  used: u.used,
                  quota: u.quota,
                  unlimited: u.unlimited,
                  hasQuota: false,
                  trafficState: u.traffic_state,
                  formatBytes: bytes,
                })}
              </span>
            ) : (
              <TrafficUsage used={u.used} quota={u.quota} unlimited={u.unlimited} />
            );
          const renderRowActions = (u: UserItem, wrap = false) => (
            <ActionGroup align="end" wrap={wrap} className="max-w-full">
              {u.role !== "admin" && (
                <Button size="sm" variant="ghost" className="whitespace-nowrap" render={<Link to={`/proxy?user=${u.id}`} />}>
                  特调分流
                </Button>
              )}
              <Button size="sm" variant="ghost" className="whitespace-nowrap" onClick={() => detailParam.open(u.id)}>详情</Button>
              <Button size="icon-sm" variant="ghost" title="编辑用户" aria-label={"编辑 " + u.email} onClick={() => setForm(u)}><Pencil /></Button>
              <Button size="icon-sm" variant="ghost" title="清零本周期用量" aria-label={"清零用量 " + u.email} disabled={isBusy()} busy={isBusy("reset:" + u.id)} onClick={async () => (await confirm({ title: `清零 ${u.email} 本周期用量？`, confirmText: "清零", tone: "danger" })) && act("reset:" + u.id, () => api(`/admin/users/${u.id}/reset-usage`, "POST"), "用量已清零")}><RotateCcw /></Button>
              <Button size="icon-sm" variant="ghost" title="删除用户" aria-label={"删除 " + u.email} disabled={isBusy()} busy={isBusy("del:" + u.id)} onClick={async () => (await confirm({ title: `删除用户 ${u.email}？`, description: "其所有链接立即失效。", confirmText: "删除", tone: "danger" })) && act("del:" + u.id, () => api("/admin/users/" + u.id, "DELETE"), undefined, { toast: deleteUserToast })}><Trash2 /></Button>
            </ActionGroup>
          );
          return (
            <>
              <Card className="hidden overflow-hidden p-0 md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="w-[41px]"><span className="sr-only">选择</span></TableHead><TableHead>用户</TableHead>
                      <TableHead>本月流量</TableHead>
                      <TableHead className="whitespace-nowrap">节点</TableHead>
                      <TableHead>链接</TableHead>
                      <TableHead>到期 / 重置</TableHead>
                      <TableHead className="whitespace-nowrap">状态 / 24h 健康</TableHead>
                      <TableHead><span className="sr-only">操作</span></TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.map((u, i, sorted) => {
                      const grp = userStatusGroup(u);
                      const prevGrp = i > 0 ? userStatusGroup(sorted[i - 1]) : null;
                      const groupCount = groupCounts.get(grp) ?? 0;
                      return (
                        <Fragment key={u.id}>
                          {groupBy === "status" && grp !== prevGrp && (
                            <TableRow data-group-row="">
                              <TableCell colSpan={8}>{renderGroupLabel(grp, groupCount)}</TableCell>
                            </TableRow>
                          )}
                          {grp === "ok" && hideNormal ? null : (
                            <TableRow data-state={picked.includes(u.id) ? "selected" : undefined} {...dataObject({ type: "user", id: u.id })}>
                              <TableCell><Checkbox aria-label={"选择 " + u.email} checked={picked.includes(u.id)} onCheckedChange={(on) => setPicked((ids) => on ? [...ids, u.id] : ids.filter((id) => id !== u.id))} /></TableCell>
                              <TableCell className="max-w-[231px]">
                                <span className="flex min-w-0 items-center gap-[var(--weir-gap-9)]">
                                  <Avatar name={u.name || u.email} />
                                  <span className="min-w-0 flex-1">
                                    <ObjectLink className="block max-w-full truncate text-left font-bold" to={{ type: "user", id: u.id, name: u.name || u.email }}><span className="block truncate">{u.name || u.email.split("@")[0]}</span></ObjectLink>
                                    <small className="block truncate text-fine text-[var(--weir-ink-3)]">{u.email}{u.role === "admin" ? " · 管理员" : ""}</small>
                                  </span>
                                </span>
                              </TableCell>
                              <TableCell className="min-w-40">{renderTraffic(u)}</TableCell>
                              <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums">{u.all_nodes ? "全部" : u.node_ids?.length ?? 0}</TableCell>
                              <TableCell><LinkNames user={u} /></TableCell>
                              <TableCell className="whitespace-nowrap">
                                <div className="flex flex-col gap-0.5">
                                  <span className="tabular-nums">
                                    <span className="font-[family-name:var(--weir-mono)]">{u.expires_at ? shortDate(u.expires_at) : "长期"}</span>
                                    {u.expires_at && <span className="ml-[var(--weir-gap-5)] text-meta text-[var(--weir-ink-3)]">到期</span>}
                                  </span>
                                  {u.monthly_reset && <span className="text-fine text-[var(--weir-ink-3)]">每月重置</span>}
                                </div>
                              </TableCell>
                              <TableCell>
                                <div className="flex flex-col items-start gap-1">
                                  {renderStatusBadge(u, grp)}
                                  {userHealthQ.error ? (
                                    <span className="text-fine text-[var(--weir-ink-3)]" title={clause(userHealthQ.error)}>健康未知</span>
                                  ) : (
                                    <HealthStrip
                                      buckets={userHealthMap.get(String(u.id))}
                                      bucketsFrom={userHealthQ.data?.buckets_from}
                                      label={`${u.name || u.email} 近 24 小时健康`}
                                    />
                                  )}
                                </div>
                              </TableCell>
                              <TableCell>{renderRowActions(u)}</TableCell>
                            </TableRow>
                          )}
                        </Fragment>
                      );
                    })}
                  </TableBody>
                </Table>
              </Card>
              <Card className="overflow-hidden md:hidden">
                <CardContent>
                  <InsetRows as="ul" aria-label="用户列表（移动端）">
                {filtered.map((u, i, sorted) => {
                  const grp = userStatusGroup(u);
                  const prevGrp = i > 0 ? userStatusGroup(sorted[i - 1]) : null;
                  const groupCount = groupCounts.get(grp) ?? 0;
                  return (
                    <Fragment key={u.id}>
                      {groupBy === "status" && grp !== prevGrp && (
                        <InsetRow as="li" className="bg-[var(--weir-well)] py-[var(--weir-gap-7)] text-meta font-semibold text-[var(--weir-ink-2)]">
                          {renderGroupLabel(grp, groupCount)}
                        </InsetRow>
                      )}
                      {grp === "ok" && hideNormal ? null : (
                        <InsetRow
                          as="li"
                          className="stack gap-[var(--weir-gap-9)] py-[var(--weir-gap-13)]"
                          {...dataObject({ type: "user", id: u.id })}
                        >
                          <div className="flex min-w-0 items-start justify-between gap-[var(--weir-gap-9)]">
                            <div className="flex min-w-0 flex-1 items-center gap-[var(--weir-gap-9)]">
                              <Checkbox
                                aria-label={"选择 " + u.email}
                                checked={picked.includes(u.id)}
                                onCheckedChange={(on) => setPicked((ids) => on ? [...ids, u.id] : ids.filter((id) => id !== u.id))}
                              />
                              <Avatar name={u.name || u.email} size="md" />
                              <div className="min-w-0 flex-1">
                                <ObjectLink className="block max-w-full truncate text-left font-bold" to={{ type: "user", id: u.id, name: u.name || u.email }}>
                                  <span className="block truncate">{u.name || u.email.split("@")[0]}</span>
                                </ObjectLink>
                                <small className="block truncate text-fine text-[var(--weir-ink-3)]">
                                  {u.email}{u.role === "admin" ? " · 管理员" : ""}
                                </small>
                              </div>
                            </div>
                            <div className="shrink-0">{renderStatusBadge(u, grp)}</div>
                          </div>
                          <div className="min-w-0 pl-[var(--weir-gap-29)]">
                            <div className="text-fine text-[var(--weir-ink-3)]">本月流量</div>
                            <div className="mt-[2px] min-w-0">{renderTraffic(u)}</div>
                          </div>
                          <div className="flex flex-wrap items-center gap-x-[var(--weir-gap-13)] gap-y-[var(--weir-gap-5)] pl-[var(--weir-gap-29)] text-meta text-[var(--weir-ink-2)]">
                            <span className="tabular-nums">节点 {u.all_nodes ? "全部" : u.node_ids?.length ?? 0}</span>
                            <span className="tabular-nums">
                              {u.expires_at ? `${shortDate(u.expires_at)} 到期` : "长期"}
                              {u.monthly_reset ? " · 每月重置" : ""}
                            </span>
                            <LinkNames user={u} />
                          </div>
                          <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)] pl-[var(--weir-gap-29)]">
                            {userHealthQ.error ? (
                              <span className="text-fine text-[var(--weir-ink-3)]" title={clause(userHealthQ.error)}>健康未知</span>
                            ) : (
                              <HealthStrip
                                buckets={userHealthMap.get(String(u.id))}
                                bucketsFrom={userHealthQ.data?.buckets_from}
                                label={`${u.name || u.email} 近 24 小时健康`}
                              />
                            )}
                            {renderRowActions(u, true)}
                          </div>
                        </InsetRow>
                      )}
                    </Fragment>
                  );
                })}
                  </InsetRows>
                </CardContent>
              </Card>
            </>
          );
        })()
      )}
      <UserForm
        value={form}
        nodes={nodes.data ?? []}
        nodesState={{ loading: nodes.isPending, error: nodes.error }}
        close={() => setForm(null)}
        saved={(u) => {
          // 新建后直接打开详情：订阅链接与二维码就在那里，一次性密码也显示在顶部。
          client.setQueryData<UserItem[]>(["users"], old => old ? [...old.filter(item => item.id !== u.id), u] : undefined);
          void users.refetch();
          if (form === "new") {
            setCreated(u);
            navigate(`/users?user=${u.id}&detail_tab=links`);
          }
          setForm(null);
          toast("已保存", { tone: "ok" });
        }}
      />
      <Dialog
        open={!!detail}
        onOpenChange={(o) => {
          if (!o) {
            detailParam.close();
            setCreated(null);
          }
        }}
      >
        {detail && (
          <DialogContent size="xl">
            <DialogTitle className="sr-only">{detail.name || detail.email}</DialogTitle>
            <DialogDescription className="sr-only">账户、链接、链式代理与流量</DialogDescription>
            <div className="stack">
              {created?.id === detail.id && (
                <Notice role="status" tone="ok">
                  <div className="flex flex-wrap items-center gap-2">
                    <span>已创建 {created.email}，默认链接已生成，导入下面的地址或扫描二维码即可使用。</span>
                    {created.password && (
                      <span className="inline-flex flex-wrap items-center gap-2">
                        <span>初始密码只显示这一次：</span>
                        <code className="font-[family-name:var(--weir-mono)]">{created.password}</code>
                        <CopyButton size="sm" variant="outline" value={created.password}>复制密码</CopyButton>
                      </span>
                    )}
                  </div>
                </Notice>
              )}
              <WithheldNotice userId={detail.id} />
              <UserDetailView key={detail.id} user={detail} users={users.data ?? []} inlineQr={created?.id === detail.id} />
            </div>
          </DialogContent>
        )}
      </Dialog>
      {bulkBatch && (
        <BulkBatchDialog
          key={`${bulkBatch.mode}:${bulkBatch.ids.join(",")}`}
          mode={bulkBatch.mode}
          ids={bulkBatch.ids}
          users={users.data ?? []}
          onClose={() => setBulkBatch(null)}
          onMutated={() => void users.refetch()}
          onAllSucceeded={() => {
            setPicked([]);
            void users.refetch();
          }}
        />
      )}
    </div>
  );
}

function BulkBatchDialog({
  mode,
  ids,
  users,
  onClose,
  onMutated,
  onAllSucceeded,
}: {
  mode: "renew" | "disable";
  ids: number[];
  users: UserItem[];
  onClose: () => void;
  onMutated: () => void;
  onAllSucceeded: () => void;
}) {
  const toast = useToast();
  const isRenew = mode === "renew";
  const endpoint = isRenew ? "/admin/users/bulk-renew" : "/admin/users/bulk-disable";
  const [daysText, setDaysText] = useState("30");
  const [base, setBase] = useState<"" | "expiry">("");
  const [previewLoading, setPreviewLoading] = useState(true);
  const [previewError, setPreviewError] = useState("");
  const [preview, setPreview] = useState<BulkUserBatchDryRunResponse | null>(null);
  const [execBusy, setExecBusy] = useState(false);
  const [retryBusy, setRetryBusy] = useState(false);
  const [execError, setExecError] = useState("");
  const [results, setResults] = useState<BulkActionResult[] | null>(null);
  const [snapshots, setSnapshots] = useState<Record<string, string>>({});
  const seqRef = useRef(0);

  const parsedDays = Number(daysText);
  const validDays = Number.isInteger(parsedDays) && parsedDays >= 1 && parsedDays <= 36500;

  const loadPreview = useCallback(async () => {
    if (isRenew && !validDays) {
      setPreviewLoading(false);
      setPreviewError("");
      setPreview(null);
      return;
    }
    const seq = ++seqRef.current;
    setPreviewLoading(true);
    setPreviewError("");
    try {
      const body = isRenew
        ? { ids, days: parsedDays, base, dry_run: true }
        : { ids, dry_run: true };
      const res = (await api(endpoint, "POST", body)) as BulkUserBatchDryRunResponse;
      if (seq !== seqRef.current) return;
      setPreview(res);
      setSnapshots(res.snapshots ?? {});
    } catch (err) {
      if (seq !== seqRef.current) return;
      setPreviewError(clause(err));
    } finally {
      if (seq === seqRef.current) setPreviewLoading(false);
    }
  }, [base, endpoint, ids, isRenew, parsedDays, validDays]);

  useEffect(() => {
    if (results !== null) return;
    void loadPreview();
  }, [loadPreview, results]);

  const executeBatch = async (targetIds: number[], expectedSnapshots: Record<string, string>, isRetry: boolean) => {
    if (isRetry) setRetryBusy(true);
    else setExecBusy(true);
    setExecError("");
    try {
      const body = isRenew
        ? { ids: targetIds, days: parsedDays, base, dry_run: false, expected_snapshots: expectedSnapshots }
        : { ids: targetIds, dry_run: false, expected_snapshots: expectedSnapshots };
      const res = (await api(endpoint, "POST", body)) as BulkUserBatchExecuteResponse;
      const mergedSnapshots = { ...snapshots, ...(res.snapshots ?? {}) };
      setSnapshots(mergedSnapshots);
      setResults((prev) => {
        if (!isRetry || !prev) return res.results;
        const byId = new Map(res.results.map((r) => [r.user_id, r]));
        return prev.map((item) => byId.get(item.user_id) ?? item);
      });
      if (res.failed_count === 0) {
        toast(isRenew ? `已完成批量续期（${res.changed_count} 人）` : `已完成批量停用（${res.changed_count} 人）`, { tone: "ok" });
        onAllSucceeded();
      } else {
        onMutated();
      }
    } catch (err) {
      setExecError(clause(err));
    } finally {
      if (isRetry) setRetryBusy(false);
      else setExecBusy(false);
    }
  };

  const eligible = preview?.eligible ?? [];
  const skipped = preview?.skipped ?? [];
  const pickedUsers = users.filter((u) => ids.includes(u.id));
  const hasExpired =
    pickedUsers.some((u) => u.expiry_status === "expired") ||
    eligible.some((e) => e.base === "today") ||
    base === "expiry";
  const allSkippedUnlimited = skipped.length > 0 && skipped.every((s) => s.reason_code === "unlimited_expiry");
  const failedResults = (results ?? []).filter((r) => !r.ok);
  const changedCount = (results ?? []).filter((r) => r.ok && r.changed).length;
  const skippedCount = (results ?? []).filter((r) => r.ok && r.skipped).length;

  return (
    <Dialog open onOpenChange={(o) => !o && !execBusy && !retryBusy && onClose()}>
      <DialogContent size="lg">
        <DialogTitle>{isRenew ? "批量续期确认" : "批量停用确认"}</DialogTitle>
        <DialogDescription>
          {isRenew
            ? "先预览本次续期影响与被跳过用户；提交时校验状态快照并联动更新匹配链接有效期。"
            : "先预览本次停用影响与受保护/已停用用户；停用后目标用户的所有订阅链接立即失效。"}
        </DialogDescription>

        {results === null ? (
          <div className="stack">
            {isRenew && (
              <div className="stack">
                <Field
                  label="续期天数"
                  customError={!validDays ? "请输入 1 到 36500 之间的整数天数" : undefined}
                >
                  <Input
                    type="number"
                    className="tabular-nums"
                    min={1}
                    max={36500}
                    step={1}
                    disabled={execBusy}
                    value={daysText}
                    onChange={(e) => setDaysText(e.target.value)}
                  />
                </Field>
                {hasExpired && (
                  <Field label="已过期用户续期起点" hint="未过期用户始终从原到期日顺延">
                    <RadioGroup
                      aria-label="已过期用户续期起点"
                      className="flex flex-wrap gap-4"
                      value={base}
                      onValueChange={(v) => setBase(v === "expiry" ? "expiry" : "")}
                    >
                      <label className="weir-press-fill flex min-h-10 cursor-pointer items-center gap-2 rounded-[var(--weir-radius-sm)] px-2 text-body">
                        <Radio value="" disabled={execBusy} />
                        <span>从今天起顺延（默认）</span>
                      </label>
                      <label className="weir-press-fill flex min-h-10 cursor-pointer items-center gap-2 rounded-[var(--weir-radius-sm)] px-2 text-body">
                        <Radio value="expiry" disabled={execBusy} />
                        <span>从原到期日顺延</span>
                      </label>
                    </RadioGroup>
                  </Field>
                )}
              </div>
            )}

            {previewLoading ? (
              <State loading skeleton={<SkeletonList rows={3} lines={2} />} />
            ) : previewError ? (
              <State error={new Error(previewError)} onRetry={() => void loadPreview()} />
            ) : preview ? (
              <div className="stack">
                <div className="stack-tight">
                  <strong className="text-body">{isRenew ? `将续期 ${eligible.length} 人` : `将停用 ${eligible.length} 人`}</strong>
                  {eligible.length === 0 ? (
                    <Notice tone="warn">
                      {isRenew
                        ? "没有可续期的用户：所选用户均为长期有效或已被跳过，无法提交批量续期。"
                        : "没有可停用的用户：所选用户均为管理员账号或已处于停用状态，无法提交批量停用。"}
                    </Notice>
                  ) : (
                    <Card className="overflow-hidden p-0">
                      {eligible.map((item) => (
                        <div key={item.user_id} className="weir-set-row">
                          <div className="min-w-0">
                            <b className="block truncate">{userLabel(item)}</b>
                            {isRenew ? (
                              <small className="block font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                                {item.current_expires_at ? shortDate(item.current_expires_at) : "未知"} → {item.new_expires_at ? shortDate(item.new_expires_at) : "未知"}
                              </small>
                            ) : (
                              <small className="block text-fine text-[var(--weir-ink-3)]">当前启用，停用后所有链接立即不可用</small>
                            )}
                          </div>
                          {isRenew && (
                            <Badge variant="soft" tone={item.base === "today" ? "info" : "neutral"}>
                              {item.base === "today" ? "从今天顺延" : "从原到期顺延"}
                            </Badge>
                          )}
                        </div>
                      ))}
                    </Card>
                  )}
                </div>

                {skipped.length > 0 && (
                  <div className="stack-tight">
                    <strong className="text-body">
                      {isRenew && allSkippedUnlimited
                        ? `将跳过 ${skipped.length} 名长期有效用户（附原因）`
                        : `将跳过 ${skipped.length} 名用户（附原因）`}
                    </strong>
                    <Card className="overflow-hidden p-0">
                      {skipped.map((s) => (
                        <div key={s.user_id} className="weir-set-row">
                          <div className="min-w-0">
                            <b className="block truncate">{userLabel(s)}</b>
                            <small className="block text-fine text-[var(--weir-ink-3)]">{s.reason}</small>
                          </div>
                          <Badge variant="soft" tone="neutral">跳过</Badge>
                        </div>
                      ))}
                    </Card>
                  </div>
                )}
              </div>
            ) : null}

            <DialogFooter error={execError}>
              <Button type="button" variant="ghost" disabled={execBusy} onClick={onClose}>
                取消
              </Button>
              <Button
                type="button"
                variant={isRenew ? "default" : "destructive"}
                disabled={previewLoading || !!previewError || eligible.length === 0 || execBusy || (isRenew && !validDays)}
                busy={execBusy}
                busyText={isRenew ? "正在续期…" : "正在停用…"}
                onClick={() => {
                  const expected: Record<string, string> = {};
                  for (const item of eligible) {
                    if (item.snapshot) expected[String(item.user_id)] = item.snapshot;
                    else if (snapshots[String(item.user_id)]) expected[String(item.user_id)] = snapshots[String(item.user_id)];
                  }
                  void executeBatch(eligible.map((item) => item.user_id), expected, false);
                }}
              >
                {isRenew ? `确认续期（${eligible.length} 人）` : `确认停用（${eligible.length} 人）`}
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <div className="stack">
            <Notice tone={failedResults.length > 0 ? "warn" : "ok"}>
              执行完成：成功 {changedCount} 人{skippedCount > 0 ? `，跳过 ${skippedCount} 人` : ""}{failedResults.length > 0 ? `，失败 ${failedResults.length} 人` : ""}。
            </Notice>
            <Card className="overflow-hidden p-0">
              {results.map((r) => (
                <div key={r.user_id} className="weir-set-row items-start">
                  <div className="min-w-0 stack-tight">
                    <b className="block truncate">{userLabel(r)}</b>
                    {r.ok && r.changed && isRenew && (
                      <>
                        <small className="block font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-2)]">
                          新到期：{r.expires_at ? shortDate(r.expires_at) : "未知"}（{r.base === "today" ? "从今天顺延" : "从原到期顺延"}）
                        </small>
                        {r.renewal && (
                          <div className="stack-tight text-fine text-[var(--weir-ink-3)]">
                            {r.renewal.extended.length > 0 && (
                              <div>
                                已顺延链接（{r.renewal.extended.length}）：
                                {r.renewal.extended.map((l) => `${l.name || "未命名"} → ${l.ends_at ? shortDate(l.ends_at) : "未知"}`).join("、")}
                              </div>
                            )}
                            {r.renewal.preserved.length > 0 && (
                              <div>
                                保留原有效期链接（{r.renewal.preserved.length}）：
                                {r.renewal.preserved.map((l) => `${l.name || "未命名"}（${l.ends_at ? shortDate(l.ends_at) : "长期"}）`).join("、")}
                              </div>
                            )}
                          </div>
                        )}
                      </>
                    )}
                    {r.ok && r.changed && !isRenew && (
                      <small className="block text-fine text-[var(--weir-ink-3)]">已停用并吊销会话</small>
                    )}
                    {r.ok && r.skipped && (
                      <small className="block text-fine text-[var(--weir-ink-3)]">{r.reason || "已跳过"}</small>
                    )}
                    {!r.ok && (
                      <small className="block text-fine text-[var(--weir-bad-ink)]">{r.error_message || "操作失败"}</small>
                    )}
                  </div>
                  {r.ok && r.changed ? (
                    <Badge variant="soft" tone="ok">{isRenew ? "已续期" : "已停用"}</Badge>
                  ) : r.ok && r.skipped ? (
                    <Badge variant="soft" tone="neutral">跳过</Badge>
                  ) : (
                    <Badge variant="soft" tone="bad">失败</Badge>
                  )}
                </div>
              ))}
            </Card>
            <DialogFooter error={execError}>
              {failedResults.length > 0 && (
                <Button
                  type="button"
                  variant="outline"
                  disabled={retryBusy}
                  busy={retryBusy}
                  busyText="正在重试…"
                  onClick={() => {
                    const retryIds = failedResults.map((r) => r.user_id);
                    const expected: Record<string, string> = {};
                    for (const r of failedResults) {
                      const snap = r.snapshot ?? snapshots[String(r.user_id)];
                      if (snap) expected[String(r.user_id)] = snap;
                    }
                    void executeBatch(retryIds, expected, true);
                  }}
                >
                  仅重试失败项（{failedResults.length}）
                </Button>
              )}
              <Button type="button" variant={failedResults.length === 0 ? "default" : "ghost"} disabled={retryBusy} onClick={onClose}>
                关闭
              </Button>
            </DialogFooter>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

// WithheldNotice：因额度没发给这个用户的节点（WireGuard 无法按用户计量，只发给不限额度的用户）。
function WithheldNotice({ userId }: { userId: number }) {
  const q = useQuery({ queryKey: ["user", userId], queryFn: () => api(`/admin/users/${userId}`) as Promise<{ withheld?: Withheld[] }> });
  // 读取失败不能当成「都发了」：说明原因并可重新读取
  if (q.error) return <Notice tone="bad">读不到这个用户有哪些节点没有发给他：{clause(q.error)}。<Button size="xs" variant="ghost" className="ml-2 whitespace-nowrap" disabled={q.isFetching} busy={q.isFetching} busyText="正在读取…" onClick={() => void q.refetch()}>重新加载</Button></Notice>;
  const list = q.data?.withheld ?? [];
  if (list.length === 0) return null;
  return <Notice tone="warn">这些节点没有发给该用户：{list.map((w) => w.name).join("、")}。{list[0].reason}。</Notice>;
}

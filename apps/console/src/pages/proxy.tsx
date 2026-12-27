import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { Trash2 } from "lucide-react";
import {
  Badge, Button, Collapsible, CopyButton, Field, Form, Input, InsetGroup, InsetRow, InsetRows, Notice, PageHeader, PageState,
  ScrollArea, Segmented, Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectSeparator, SelectTrigger, SelectValue, SkeletonCards,
  Table, TableBody, TableCell, TableHead, TableHeader, TableRow, Tabs, TabsList, TabsPanel, TabsTab, useConfirm,
} from "@weir/ui";
import { api, ApiError } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import type { Health, ProxyView, UserItem } from "../lib/core";
import { useUnsavedChanges } from "../lib/dirty";
import { formatByteRate } from "../lib/format-rate";
import { objectHref } from "../lib/objects";
import { proxyURL } from "../lib/proxy-targets";
import { formatGlobalScopeLabel, normalizeProxyMode, proxyModeBadgeTone, proxyModeLabel, type ProxyMode } from "../lib/scenario";
import { SUBSCRIPTION_TARGETS } from "../lib/distribution-view";
import { buildNodeRefNameMap, compatibilityWarningReports, groupCompatibilityWarnings, groupExcludedNodes, type CompatibilityReport } from "../lib/public-pages";
import { useLiveRefetch, useQuery } from "../lib/query";
import { CustomRulesCard } from "../components/custom-rules";
import { DomainCandidates } from "../components/domain-candidates";
import { State } from "../components/feedback";
import { ChainPanel } from "../components/link-panel";
import { MainlineBar } from "../components/mainline-bar";
import { ExitSummary } from "../components/node-summary";
import { ObjectLink, dataObject } from "../components/object-link";
import { ProxyGroups, ProxyMigration } from "../components/proxy-groups";
import { ScenarioAdvisor } from "../components/scenario-advisor";

const healthText: Record<Health, string> = { ok: "可用", down: "不可用", unknown: "未知" };

function useIsWideLayout() {
  const [wide, setWide] = useState(() =>
    typeof window !== "undefined" ? window.matchMedia("(min-width: 1280px)").matches : true,
  );
  useEffect(() => {
    const mq = window.matchMedia("(min-width: 1280px)");
    const sync = () => setWide(mq.matches);
    sync();
    mq.addEventListener("change", sync);
    return () => mq.removeEventListener("change", sync);
  }, []);
  return wide;
}

export function ProxyPage({ admin }: { admin: boolean }) {
  const client = useQueryClient();
  const [params, setParams] = useSearchParams();
  const [previewFmt, setPreviewFmt] = useState("clash");
  const isWide = useIsWideLayout();
  const uid = admin ? Number(params.get("user")) || null : null;
  const base = uid ? `/admin/users/${uid}` : "/me";
  const viewInterval = useLiveRefetch(30_000, 120_000);
  const view = useQuery({ queryKey: ["proxy", base], queryFn: () => api(proxyURL(base)) as Promise<ProxyView>, refetchInterval: viewInterval });
  const usersQuery = useQuery({
    queryKey: ["users"],
    enabled: admin,
    queryFn: async () => (await api("/admin/users")).items as UserItem[],
  });
  const confirm = useConfirm();
  const modeAction = useRowAction<string>({
    invalidate: [["users"], ["proxy", base], ["scenario-advisor"]],
  });
  const selectedUser = uid ? usersQuery.data?.find((u) => u.id === uid) : undefined;
  const globalLabel = formatGlobalScopeLabel(usersQuery.data);
  const effectiveMode: ProxyMode | null = uid
    ? normalizeProxyMode(view.data?.proxy_mode ?? selectedUser?.proxy_mode)
    : "global_owner";
  const isInheritedUser = admin && Boolean(uid) && effectiveMode === "inherit";
  const selectedUserName = selectedUser ? (selectedUser.name || selectedUser.email) : (uid ? `用户 #${uid}` : "");
  const editingLabel = !admin
    ? undefined
    : uid
      ? selectedUserName
      : globalLabel;
  const restoreAction = useRowAction<string>();
  const switchUserParam = (id: number | null) => {
    const p = new URLSearchParams(params);
    if (id) p.set("user", String(id));
    else p.delete("user");
    p.delete("proxy_group");
    p.delete("new_group");
    p.delete("type_exit");
    p.delete("scenario_detail");
    setParams(p);
  };
  const switchProxyMode = async (nextMode: "inherit" | "custom") => {
    if (!uid) return;
    const isCustom = nextMode === "custom";
    const ok = await confirm({
      title: isCustom
        ? `为「${selectedUserName}」开启独立特调？`
        : `让「${selectedUserName}」恢复跟随全局？`,
      description: isCustom
        ? "将从当前全局共享配置复制一份独立分组与分流规则；此后全局共享的改动不再自动同步到该用户。"
        : "将丢弃该用户的独立分组与分流规则，恢复跟随全局共享分组与共享直连清单。",
      confirmText: isCustom ? "开启独立特调" : "恢复跟随全局",
      tone: isCustom ? undefined : "danger",
    });
    if (!ok) return;
    await modeAction.run(
      `mode:${uid}`,
      () => api(`/admin/users/${uid}/proxy-mode`, "PUT", { mode: nextMode }),
      isCustom ? "已开启独立特调" : "已恢复跟随全局",
    );
  };
  const updateView = (updated: ProxyView) => {
    void client.cancelQueries({ queryKey: ["proxy", base], exact: true });
    client.setQueryData(["proxy", base], updated);
  };
  const v = view.data;
  const hasLegacyTypeExit = Boolean(v?.types.some((t) => !!t.exit));
  const rawTab = params.get("tab") ?? "";
  // 普通用户的落地代理与链式线路已迁到 /my/exits，不再在本页显示「链式线路」标签
  const validTabs = admin ? ["clients", "rules", "nodes"] : ["clients", "rules"];
  const tab = validTabs.includes(rawTab) ? rawTab : "clients";

  useConsoleContext({
    page: "分组与分流",
    tab: ({ clients: "策略分组", rules: "网站分流", nodes: "链式线路" })[tab],
    list: {
      filters: admin ? { 正在编辑: editingLabel ?? globalLabel } : undefined,
      total: view.data?.groups.length ?? 0,
    },
  });

  const header = (
    <PageHeader
      size="data"
      title="分组与分流"
      description={proxyLead(view.data, editingLabel)}
      actions={
        admin ? (
          <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)]">
            <UserPick
              value={uid}
              users={usersQuery.data}
              globalLabel={globalLabel}
              onChange={switchUserParam}
            />
            {uid && effectiveMode === "inherit" && (
              <Button
                size="sm"
                variant="outline"
                className="whitespace-nowrap"
                disabled={modeAction.isBusy()}
                busy={modeAction.isBusy(`mode:${uid}`)}
                busyText="切换中…"
                onClick={() => void switchProxyMode("custom")}
              >
                独立特调（脱离全局）
              </Button>
            )}
            {uid && effectiveMode === "custom" && (
              <Button
                size="sm"
                variant="outline"
                className="whitespace-nowrap"
                disabled={modeAction.isBusy()}
                busy={modeAction.isBusy(`mode:${uid}`)}
                busyText="切换中…"
                onClick={() => void switchProxyMode("inherit")}
              >
                恢复跟随全局
              </Button>
            )}
            {uid && effectiveMode === null && (
              <Badge variant="soft" tone="neutral">分流模式未知</Badge>
            )}
          </div>
        ) : undefined
      }
    />
  );

  if (view.isPending || view.error || !v) {
    return (
      <div className="stack">
        {header}
        {admin && <MainlineBar current="proxy" />}
        <State loading={view.isPending} error={view.error} onRetry={() => view.refetch()} skeleton={<SkeletonCards count={3} lines={2} />} />
      </div>
    );
  }

  const disabledTypes = v.policy.disabled ?? [];

  return (
    <div className="stack">
      {header}
      {admin && <MainlineBar current="proxy" />}
      {admin && (
        <ScenarioAdvisor
          uid={uid}
          base={base}
          scopeLabel={editingLabel ?? globalLabel}
        />
      )}
      {isInheritedUser && (
        <Notice tone="info" role="status">
          <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
            <span>正在跟随全局，改动请切到全局共享或先独立特调。</span>
            <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)]">
              <Button size="sm" variant="outline" className="whitespace-nowrap" onClick={() => switchUserParam(null)}>
                切到全局共享
              </Button>
              <Button
                size="sm"
                variant="outline"
                className="whitespace-nowrap"
                disabled={modeAction.isBusy()}
                busy={modeAction.isBusy(`mode:${uid}`)}
                busyText="切换中…"
                onClick={() => void switchProxyMode("custom")}
              >
                独立特调
              </Button>
            </div>
          </div>
        </Notice>
      )}
      {disabledTypes.length > 0 && (
        <Notice tone="warn">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>
              当前有 {disabledTypes.length} 类协议曾被移出订阅（
              {disabledTypes.map((k) => v.types.find((t) => t.key === k)?.label ?? k).join("、")}
              ），恢复后可重新下发到客户端。
            </span>
            <Button
              size="sm"
              variant="outline"
              disabled={restoreAction.isBusy()}
              busy={restoreAction.isBusy("restore-types")}
              busyText="正在恢复…"
              onClick={() =>
                void restoreAction.run(
                  "restore-types",
                  async () => {
                    const updated = (await api(proxyURL(base), "PUT", { ...v.policy, disabled: [] })) as ProxyView;
                    updateView(updated);
                    return updated;
                  },
                  "已恢复全部协议",
                )
              }
            >
              恢复全部协议
            </Button>
          </div>
        </Notice>
      )}
      <ProxyMigration base={base} view={v} onSaved={() => view.refetch()} />
      <div className="grid items-start gap-[var(--weir-gap-29)] xl:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)]">
        {isWide && (
          <div className="flex min-w-0 items-center gap-[var(--weir-space-3)] border-b border-[var(--weir-line-soft)] pb-[var(--weir-gap-9)] xl:col-span-2">
            <span className="shrink-0 whitespace-nowrap text-meta font-medium text-[var(--weir-ink-2)]">预览格式</span>
            <PreviewFormatBar value={previewFmt} onChange={setPreviewFmt} />
          </div>
        )}
        <div id="proxy-tabs" className="stack min-w-0 scroll-mt-[calc(var(--weir-gap-41)*2)]">
          <Tabs
            value={tab}
            onValueChange={(value) => {
              const p = new URLSearchParams(params);
              p.set("tab", String(value));
              p.delete("proxy_group");
              p.delete("new_group");
              p.delete("type_exit");
              setParams(p);
            }}
          >
            <TabsList className="flex h-auto flex-wrap">
              <TabsTab value="clients">策略分组</TabsTab>
              <TabsTab value="rules">网站分流</TabsTab>
              {admin && <TabsTab value="nodes">链式线路</TabsTab>}
            </TabsList>
            <TabsPanel value="clients" className="stack">
              <ProxyGroups key={base} base={base} view={v} admin={admin} readOnly={isInheritedUser} onUpdated={updateView} />
              {!admin && (
                <>
                  {hasLegacyTypeExit && <LegacyTypeExitsCard base={base} view={v} onSaved={() => void view.refetch()} />}
                  <Notice role="status">
                    自建落地代理与链式线路已移至{" "}
                    <Link className="weir-hit relative text-[var(--weir-accent-text)] underline-offset-4 hover:underline" to="/my/exits">
                      我的落地代理
                    </Link>
                    。
                  </Notice>
                  <Collapsible variant="section" title="高级与测速参考" summary="订阅节点刷新间隔、近 24 小时下载速度（P90）">
                    <div className="stack">
                      <PolicyCard key={base + v.policy.revision} base={base} view={v} onUpdated={updateView} />
                      <RankingCard view={v} admin={admin} />
                    </div>
                  </Collapsible>
                </>
              )}
            </TabsPanel>
            <TabsPanel value="rules" className="stack">
              <CustomRulesCard key={base} base={base} view={v} readOnly={isInheritedUser} onSaved={() => view.refetch({ throwOnError: true })} />
              {admin && <DomainCandidates defaultUserId={uid ?? v.user_id} />}
            </TabsPanel>
            {admin && (
              <TabsPanel value="nodes" className="stack">
                <Notice role="status">此处链式线路仅对当前所选用户的订阅生效；全站共用的节点出口在「VPS 与节点」或「落地代理」配置。</Notice>
                {hasLegacyTypeExit && <LegacyTypeExitsCard base={base} view={v} onSaved={() => void view.refetch()} />}
                <ChainPanel key={base} base={base} admin={!!uid} />
                <Collapsible variant="section" title="高级与测速参考" summary="订阅节点刷新间隔、近 24 小时下载速度（P90）">
                  <div className="stack">
                    <PolicyCard key={base + v.policy.revision} base={base} view={v} onUpdated={updateView} />
                    <RankingCard view={v} admin={admin} />
                  </div>
                </Collapsible>
              </TabsPanel>
            )}
          </Tabs>
        </div>
        <div className="min-w-0 xl:sticky xl:top-[var(--weir-gap-25)]">
          <SubscriptionPreview view={v} fmt={previewFmt} onFmtChange={setPreviewFmt} showFormatBar={!isWide} />
        </div>
      </div>
    </div>
  );
}

function proxyLead(view?: ProxyView, editingLabel?: string) {
  if (!view) return editingLabel ? `正在编辑：${editingLabel} · 客户端下次更新订阅时生效。` : "客户端下次更新订阅时生效。";
  const nodes = view.types.reduce((n, t) => n + t.nodes.length, 0);
  return (
    <span className="weir-sum">
      {editingLabel && <span>正在编辑：<b>{editingLabel}</b></span>}
      <span>订阅含 <b>{nodes}</b> 个自有节点</span>
      <span><b>{view.custom.active_count}</b> 条网站分流</span>
      <span>客户端下次更新订阅时生效</span>
    </span>
  );
}

function PreviewFormatBar({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  const fmtHostRef = useRef<HTMLDivElement>(null);
  const [fmtFade, setFmtFade] = useState({ left: false, right: false });
  useEffect(() => {
    const el = fmtHostRef.current?.querySelector<HTMLElement>(".weir-segmented");
    if (!el) return;
    const sync = () => {
      const left = el.scrollLeft > 2;
      const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 2;
      setFmtFade((prev) => (prev.left === left && prev.right === right ? prev : { left, right }));
    };
    sync();
    el.addEventListener("scroll", sync, { passive: true });
    const ro = new ResizeObserver(sync);
    ro.observe(el);
    return () => {
      el.removeEventListener("scroll", sync);
      ro.disconnect();
    };
  }, []);
  const fmtMask =
    fmtFade.left && fmtFade.right
      ? "linear-gradient(to right, transparent, #000 20px, #000 calc(100% - 20px), transparent)"
      : fmtFade.right
        ? "linear-gradient(to right, #000 calc(100% - 24px), transparent)"
        : fmtFade.left
          ? "linear-gradient(to right, transparent, #000 24px)"
          : undefined;
  return (
    <div ref={fmtHostRef} className="min-w-0 max-w-full" style={fmtMask ? { maskImage: fmtMask, WebkitMaskImage: fmtMask } : undefined}>
      <Segmented
        size="sm"
        overflow="scroll"
        aria-label="预览格式"
        value={value}
        onValueChange={onChange}
        options={SUBSCRIPTION_TARGETS}
      />
    </div>
  );
}

function SubscriptionPreview({
  view,
  fmt,
  onFmtChange,
  showFormatBar,
}: {
  view: ProxyView;
  fmt: string;
  onFmtChange: (value: string) => void;
  showFormatBar: boolean;
}) {
  const preview = useQuery({
    queryKey: ["proxy-preview", view, fmt],
    queryFn: () => api(`/proxy/preview?user=${view.user_id}&target=${fmt}`) as Promise<{ body: string; link_name: string; compatibility?: CompatibilityReport[] }>,
  });
  const noNodes = preview.error instanceof ApiError && preview.error.code === "subscription_no_nodes";
  const compatWarnings = compatibilityWarningReports(preview.data?.compatibility, fmt);
  const targetReport = preview.data?.compatibility?.find((r) => r.target === fmt);
  const nodeNames = buildNodeRefNameMap(view.lines, view.ranking);
  const excludedGroups = groupExcludedNodes(targetReport?.excluded_nodes, { nodeNames });
  return (
    <div>
      <div className="mb-[var(--weir-gap-9)] flex flex-col gap-[var(--weir-space-2)]">
        <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
          <div className="flex flex-wrap items-baseline gap-[var(--weir-space-2)]">
            <b className="whitespace-nowrap">订阅预览</b>
            {preview.data && <small className="text-[var(--weir-ink-3)]">{preview.data.link_name || "默认"} · 不计拉取统计</small>}
          </div>
          {preview.data?.body && (
            <CopyButton size="sm" variant="outline" value={preview.data.body}>
              复制
            </CopyButton>
          )}
        </div>
        {showFormatBar && <PreviewFormatBar value={fmt} onChange={onFmtChange} />}
      </div>
      {noNodes ? (
        <PageState
          kind="empty"
          size="sm"
          title="暂无可预览的节点"
          detail="当前订阅里没有可用的代理节点。分配或启用节点后，这里会自动生成配置预览。"
        />
      ) : preview.isPending || preview.error ? (
        <State loading={preview.isPending} error={preview.error} onRetry={() => preview.refetch()} />
      ) : (
        <div className="stack">
          {(compatWarnings.length > 0 || excludedGroups.length > 0) && (
            <div className="grid gap-3">
              {excludedGroups.length > 0 && (
                <Notice tone="warn" role="status">
                  <div className="stack-tight">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge variant="soft" tone="warn">{fmt}</Badge>
                      <span className="text-body font-medium tabular-nums">遗漏节点（{targetReport?.excluded_nodes?.length ?? 0}）</span>
                    </div>
                    <ul className="grid gap-1.5 text-body">
                      {excludedGroups.map((item) => (
                        <li key={item.key} className="grid gap-1">
                          <span>{item.text}</span>
                          {item.hiddenCount > 0 && (
                            <Collapsible variant="inline" title={`展开全部 ${item.nodeCount} 个节点`}>
                              <p className="m-0 text-meta">{item.nodeNames.join("、")}</p>
                            </Collapsible>
                          )}
                        </li>
                      ))}
                    </ul>
                  </div>
                </Notice>
              )}
              {compatWarnings.map((report) => {
                const groupedWarnings = groupCompatibilityWarnings(report.warnings, { nodeNames });
                return (
                  <Notice key={report.target} tone="warn" role="status">
                    <div className="stack-tight">
                      <div className="flex flex-wrap items-center gap-2">
                        <Badge variant="soft" tone="warn">{report.target}</Badge>
                        <span className="text-body font-medium tabular-nums">兼容提示（{groupedWarnings.length}）</span>
                      </div>
                      <ul className="grid gap-1.5 text-body">
                        {groupedWarnings.map((item) => (
                          <li key={item.key} className="grid gap-1">
                            <span>{item.text}</span>
                            {item.hiddenCount > 0 && (
                              <Collapsible variant="inline" title={`展开全部 ${item.nodeCount} 个节点`}>
                                <p className="m-0 text-meta">{item.nodeNames.join("、")}</p>
                              </Collapsible>
                            )}
                          </li>
                        ))}
                      </ul>
                    </div>
                  </Notice>
                );
              })}
            </div>
          )}
          <div className="min-w-0">
            <ScrollArea
              orientation="both"
              className="weir-paper max-h-[421px]"
              viewportProps={{ tabIndex: 0, role: "region", "aria-label": "代理配置预览" }}
              contentClassName="min-w-max px-[var(--weir-gap-21)] py-[var(--weir-gap-17)]"
            >
              <pre className="m-0 whitespace-pre font-[inherit] text-[inherit] leading-[inherit] text-[inherit]">
                {preview.data.body}
              </pre>
            </ScrollArea>
          </div>
        </div>
      )}
    </div>
  );
}

function UserPick({
  value,
  users,
  globalLabel,
  onChange,
}: {
  value: number | null;
  users?: UserItem[];
  globalLabel: string;
  onChange: (id: number | null) => void;
}) {
  const nonAdmins = (users ?? []).filter((u) => u.role !== "admin");
  const current = value ? nonAdmins.find((u) => u.id === value) : undefined;
  const triggerText = value
    ? current
      ? `${current.name || current.email}（${proxyModeLabel(current.proxy_mode)}）`
      : `用户 #${value}`
    : globalLabel;
  return (
    <Select value={value ? String(value) : "self"} onValueChange={(v) => onChange(v === "self" ? null : Number(v))}>
      <SelectTrigger aria-label="切换全局共享或单用户特调" className="min-w-48 max-w-full">
        <SelectValue>{triggerText}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectGroup className="p-1">
          <SelectLabel>全局共享</SelectLabel>
          <SelectItem value="self">{globalLabel}</SelectItem>
        </SelectGroup>
        {nonAdmins.length > 0 && (
          <>
            <SelectSeparator />
            <SelectGroup className="p-1">
              <SelectLabel>单独特调</SelectLabel>
              {nonAdmins.map((u) => (
                <SelectItem key={u.id} value={String(u.id)}>
                  <span className="inline-flex min-w-0 items-center gap-[var(--weir-gap-7)]">
                    <span className="truncate">{u.name || u.email}</span>
                    <Badge variant="soft" tone={proxyModeBadgeTone(u.proxy_mode)}>
                      {proxyModeLabel(u.proxy_mode)}
                    </Badge>
                  </span>
                </SelectItem>
              ))}
            </SelectGroup>
          </>
        )}
      </SelectContent>
    </Select>
  );
}

// LegacyTypeExitsCard：仅当历史账号按协议整类挂过出口时展示清理入口，日常不再鼓励一刀切绑定协议。
function LegacyTypeExitsCard({ base, view, onSaved }: { base: string; view: ProxyView; onSaved: () => void }) {
  const confirm = useConfirm();
  const { run, isBusy } = useRowAction<string>({ refetch: async () => onSaved() });
  const legacy = view.types.filter((t) => !!t.exit);
  if (legacy.length === 0) return null;
  return (
    <InsetGroup title="历史协议级出口" description="此前按整类协议绑定的出口已由「链式线路」替代；可保留或随时移除。">
      <InsetRows>
        {legacy.map((t) => (
          <InsetRow key={t.key} className="flex flex-wrap items-center justify-between gap-2">
            <span className="min-w-0">
              <strong>{t.label}</strong>
              <small className="ml-2 text-[var(--weir-ink-2)]">
                出口：<ExitSummary exit={t.exit!} />
              </small>
            </span>
            <Button
              size="sm"
              variant="destructive"
              aria-label={`去掉 ${t.label} 的出口`}
              disabled={isBusy()}
              busy={isBusy("exit:" + t.key)}
              busyText="正在去掉…"
              onClick={async () =>
                (await confirm({ title: `去掉「${t.label}」的出口？`, description: "这类节点恢复直接从 VPS 出去。", confirmText: "去掉", tone: "danger" })) &&
                run("exit:" + t.key, () => api(proxyURL(base, `/types/${encodeURIComponent(t.key)}/exit`), "DELETE", { revision: view.policy.revision }), "已去掉出口")
              }
            >
              <Trash2 />去掉出口
            </Button>
          </InsetRow>
        ))}
      </InsetRows>
    </InsetGroup>
  );
}

function PolicyCard({ base, view, onUpdated }: { base: string; view: ProxyView; onUpdated: (view: ProxyView) => void }) {
  const [refresh, setRefresh] = useState(String(view.policy.auto.refresh_minutes));
  const dirty = refresh !== String(view.policy.auto.refresh_minutes);
  useUnsavedChanges(dirty);
  const save = useFormAction<ProxyView>(
    () => api(proxyURL(base), "PUT", { ...view.policy, auto: { refresh_minutes: Number(refresh) } }) as Promise<ProxyView>,
    { fields: { invalid_refresh: "refresh" }, onSuccess: onUpdated, ok: "已保存刷新间隔" },
  );
  useConsoleContext({ form: [field("refresh", "节点列表刷新间隔", refresh)] });
  return (
    <InsetGroup title="节点列表刷新">
      <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
        <div className="flex flex-wrap items-end gap-2">
          <Field name="refresh" label="节点列表刷新间隔（分钟）" required hint="30–1440 分钟；分组结构变化需更新完整订阅。" className="min-w-0 flex-1 basis-56">
            <Input type="number" min={30} max={1440} step={1} required value={refresh} onChange={(e) => setRefresh(e.target.value)} />
          </Field>
          <Button type="submit" disabled={!dirty} busy={save.busy} busyText="正在保存">保存</Button>
        </div>
        {save.error && <Notice tone="bad" role="status">{save.error}</Notice>}
      </Form>
    </InsetGroup>
  );
}

// 速度排名只供展示；客户端成员顺序由统一订阅计划决定。
function RankingCard({ view, admin }: { view: ProxyView; admin: boolean }) {
  return (
    <InsetGroup
      title="近 24 小时下载速度（有效分钟 P90）"
      description="近 24 小时已完成且下载至少 1 MiB 的有效分钟，按采样秒数计算速度后取 P90。速度仅作参考，不改变客户端节点与分组顺序。"
    >
      {view.ranking.length === 0 ? (
        <State empty="订阅里没有节点" detail="当前没有可统计的节点，或节点都不可用。" />
      ) : (
        <div>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="min-w-[var(--weir-gap-41)] text-right">名次</TableHead>
                <TableHead>节点</TableHead>
                <TableHead>类型</TableHead>
                <TableHead>状况</TableHead>
                <TableHead className="text-right">下载速度</TableHead>
                <TableHead className="text-right">有效分钟</TableHead>
                <TableHead>自动选择</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {view.ranking.map((r) => {
                const ref = {
                  type: (r.ref.startsWith("chain:") ? "chain" : "node") as "chain" | "node",
                  id: r.ref.startsWith("chain:") ? r.chain_id : r.node_id,
                  owner: view.user_id,
                  name: r.name,
                };
                return (
                <TableRow key={r.ref} {...dataObject({ type: ref.type, id: ref.id })}>
                  <TableCell className="text-right font-mono tabular-nums">{r.rank || "—"}</TableCell>
                  <TableCell>
                    <ObjectLink
                      admin={admin}
                      href={objectHref(ref, { admin }) ?? undefined}
                      to={ref}
                    />
                  </TableCell>
                  <TableCell>{view.types.find((t) => t.key === r.type)?.label ?? r.type}</TableCell>
                  <TableCell>
                    <Badge variant="status" tone={r.health === "ok" ? "ok" : r.health === "down" ? "bad" : "neutral"}>{healthText[r.health]}</Badge>
                    {r.why && <p className="text-meta text-[var(--weir-ink-2)]">{r.why}</p>}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {r.rate.minutes ? formatByteRate(r.rate.p90_bps) : "未知"}
                    {r.rate.from === "all" && <p className="text-meta text-[var(--weir-ink-2)]">全部用户</p>}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{r.rate.minutes || "—"}</TableCell>
                  <TableCell>{r.auto ? "在" : <span className="text-[var(--weir-ink-3)]">不在</span>}</TableCell>
                </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </InsetGroup>
  );
}

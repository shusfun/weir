import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import {
  Badge, Button, Collapsible, Notice, PageHeader, SkeletonCards,
  Tabs, TabsList, TabsPanel, TabsTab, useConfirm,
} from "@weir/ui";
import { api } from "../api";
import { useRowAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import type { ProxyView, UserItem } from "../lib/core";
import { proxyLead, useIsWideLayout } from "../lib/proxy-page";
import { proxyURL } from "../lib/proxy-targets";
import { formatGlobalScopeLabel, normalizeProxyMode, type ProxyMode } from "../lib/scenario";
import { formatProxyTypeLabel } from "../lib/sub-impact";
import { useLiveRefetch, useQuery } from "../lib/query";
import { CustomRulesCard } from "../components/custom-rules";
import { DomainCandidates } from "../components/domain-candidates";
import { State } from "../components/feedback";
import { ChainPanel } from "../components/link-panel";
import { MainlineBar } from "../components/mainline-bar";
import { LegacyTypeExitsCard, PolicyCard, RankingCard } from "../components/proxy-cards";
import { ProxyGroups, ProxyMigration } from "../components/proxy-groups";
import { PreviewFormatBar, SubscriptionPreview, UserPick } from "../components/proxy-preview";
import { ScenarioAdvisor } from "../components/scenario-advisor";
import { useDryRunConfirm } from "../components/sub-impact";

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
  const dryRun = useDryRunConfirm();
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
              {disabledTypes.map((k) => formatProxyTypeLabel(k, v.types.find((t) => t.key === k)?.label)).join("、")}
              ），恢复后可重新下发到客户端。
            </span>
            <Button
              size="sm"
              variant="outline"
              disabled={dryRun.busy}
              busy={dryRun.previewing}
              busyText="正在预演…"
              onClick={() => {
                const path = proxyURL(base);
                const body = { ...v.policy, disabled: [] };
                void dryRun.runPreview({
                  path,
                  method: "PUT",
                  body,
                  title: "恢复全部协议？",
                  description: "请核对订阅与内核的影响后再确认保存。",
                  confirmText: "确认恢复",
                  admin,
                  commit: async () => (await api(path, "PUT", body)) as ProxyView,
                  onSuccess: (updated) => updateView(updated),
                });
              }}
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
                      <PolicyCard key={base + v.policy.revision} base={base} view={v} admin={admin} onUpdated={updateView} />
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
                    <PolicyCard key={base + v.policy.revision} base={base} view={v} admin={admin} onUpdated={updateView} />
                    <RankingCard view={v} admin={admin} />
                  </div>
                </Collapsible>
              </TabsPanel>
            )}
          </Tabs>
        </div>
        <div className="min-w-0 xl:sticky xl:top-[calc(var(--weir-gap-41)*2)]">
          <SubscriptionPreview view={v} fmt={previewFmt} onFmtChange={setPreviewFmt} showFormatBar={!isWide} />
        </div>
      </div>
      {dryRun.dialog}
    </div>
  );
}

import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import { Trash2 } from "lucide-react";
import {
  Badge, Button, Collapsible, Field, Form, Input, InsetGroup, InsetRow, InsetRows, Notice, PageHeader,
  Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SkeletonCards,
  Table, TableBody, TableCell, TableHead, TableHeader, TableRow, Tabs, TabsList, TabsPanel, TabsTab, useConfirm,
} from "@weir/ui";
import { api } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import type { Health, ProxyView, UserItem } from "../lib/core";
import { useUnsavedChanges } from "../lib/dirty";
import { rateText } from "../lib/linkmap";
import { proxyURL } from "../lib/proxy-targets";
import { useLiveRefetch, useQuery } from "../lib/query";
import { CustomRulesCard } from "../components/custom-rules";
import { DomainCandidates } from "../components/domain-candidates";
import { State } from "../components/feedback";
import { ChainPanel, useChains } from "../components/link-panel";
import { MainlineBar } from "../components/mainline-bar";
import { MyExits } from "../components/my-exits";
import { ExitSummary } from "../components/node-summary";
import { ObjectLink, dataObject } from "../components/object-link";
import { PendingExits } from "../components/pending-exits";
import { ProxyGroups, ProxyMigration } from "../components/proxy-groups";

const healthText: Record<Health, string> = { ok: "可用", down: "不可用", unknown: "未知" };

export function ProxyPage({ admin }: { admin: boolean }) {
  const client = useQueryClient();
  const [params, setParams] = useSearchParams();
  const uid = admin ? Number(params.get("user")) || null : null;
  const base = uid ? `/admin/users/${uid}` : "/me";
  const viewInterval = useLiveRefetch(30_000, 120_000);
  const view = useQuery({ queryKey: ["proxy", base], queryFn: () => api(proxyURL(base)) as Promise<ProxyView>, refetchInterval: viewInterval });
  const chains = useChains(base);
  const restoreAction = useRowAction<string>();
  const updateView = (updated: ProxyView) => {
    void client.cancelQueries({ queryKey: ["proxy", base], exact: true });
    client.setQueryData(["proxy", base], updated);
  };
  const v = view.data;
  const hasLegacyTypeExit = Boolean(v?.types.some((t) => !!t.exit));
  const showChainTab = admin || !v || v.allow_chain || hasLegacyTypeExit || (chains.data?.items.length ?? 0) > 0;
  const rawTab = params.get("tab") ?? "";
  const validTabs = showChainTab ? ["clients", "rules", "nodes"] : ["clients", "rules"];
  const tab = validTabs.includes(rawTab) ? rawTab : "clients";

  useConsoleContext({
    page: "分组与分流",
    tab: ({ clients: "策略分组", rules: "网站分流", nodes: "链式线路" })[tab],
    list: {
      filters: admin ? { 用户: uid ? String(uid) : "自己" } : undefined,
      total: view.data?.groups.length ?? 0,
    },
  });

  const header = (
    <PageHeader
      size="data"
      title="分组与分流"
      description={proxyLead(view.data)}
      actions={
        admin ? (
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-meta text-[var(--weir-ink-3)]">当前配置用户</span>
            <UserPick
              value={uid}
              onChange={(id) => {
                const p = new URLSearchParams(params);
                if (id) p.set("user", String(id));
                else p.delete("user");
                p.delete("proxy_group");
                p.delete("new_group");
                p.delete("type_exit");
                setParams(p);
              }}
            />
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
      <div className="grid items-start gap-[var(--weir-gap-29)] xl:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)]">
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
              {showChainTab && <TabsTab value="nodes">链式线路</TabsTab>}
            </TabsList>
            <TabsPanel value="clients">
              <ProxyGroups key={base} base={base} view={v} admin={admin} onUpdated={updateView} />
            </TabsPanel>
            <TabsPanel value="rules" className="stack">
              <CustomRulesCard key={base} base={base} view={v} onSaved={() => view.refetch({ throwOnError: true })} />
              {admin && <DomainCandidates defaultUserId={uid ?? v.user_id} />}
            </TabsPanel>
            {showChainTab && (
              <TabsPanel value="nodes" className="stack">
                {admin && <Notice role="status">此处链式线路仅对当前所选用户的订阅生效；全站共用的节点出口在「VPS 与节点」或「落地代理」配置。</Notice>}
                {hasLegacyTypeExit && <LegacyTypeExitsCard base={base} view={v} onSaved={() => void view.refetch()} />}
                {!admin && <MyExits canSave={v.allow_chain} />}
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
          <SubscriptionPreview view={v} />
        </div>
      </div>
      <PendingExits base={base} />
    </div>
  );
}

function proxyLead(view?: ProxyView) {
  if (!view) return "客户端下次更新订阅时生效。";
  const nodes = view.types.reduce((n, t) => n + t.nodes.length, 0);
  return (
    <span className="weir-sum">
      <span>订阅含 <b>{nodes}</b> 个自有节点</span>
      <span><b>{view.custom.active_count}</b> 条网站分流</span>
      <span>客户端下次更新订阅时生效</span>
    </span>
  );
}

function SubscriptionPreview({ view }: { view: ProxyView }) {
  const [fmt, setFmt] = useState("clash");
  const preview = useQuery({
    queryKey: ["proxy-preview", view, fmt],
    queryFn: () => api(`/proxy/preview?user=${view.user_id}&target=${fmt}`) as Promise<{ body: string; link_name: string }>,
  });
  return (
    <div>
      <div className="mb-[var(--weir-gap-9)] flex flex-wrap items-center justify-between gap-2">
        <div>
          <b>订阅预览</b>
          {preview.data && <small className="ml-2 text-[var(--weir-ink-3)]">{preview.data.link_name || "默认"} · 不计拉取统计</small>}
        </div>
        <Segmented
          size="sm"
          aria-label="预览格式"
          value={fmt}
          onValueChange={setFmt}
          options={[["clash", "Clash"], ["surge", "Surge"], ["singbox", "sing-box"], ["shadowrocket", "Shadowrocket"], ["base64", "Base64"]] as const}
        />
      </div>
      {preview.isPending || preview.error ? (
        <State loading={preview.isPending} error={preview.error} onRetry={() => preview.refetch()} />
      ) : (
        <pre tabIndex={0} role="region" aria-label="代理配置预览" className="weir-paper max-h-[421px] overflow-auto">
          {preview.data.body}
        </pre>
      )}
    </div>
  );
}

function UserPick({ value, onChange }: { value: number | null; onChange: (id: number | null) => void }) {
  const users = useQuery({ queryKey: ["users"], queryFn: async () => (await api("/admin/users")).items as UserItem[] });
  const current = users.data?.find((u) => u.id === value);
  return (
    <Select value={value ? String(value) : "self"} onValueChange={(v) => onChange(v === "self" ? null : Number(v))}>
      <SelectTrigger aria-label="查看哪个用户的代理设置" className="min-w-44">
        <SelectValue>{current ? current.name || current.email : "我自己"}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="self">我自己</SelectItem>
        {(users.data ?? []).filter((u) => u.role !== "admin").map((u) => (
          <SelectItem key={u.id} value={String(u.id)}>{u.name ? `${u.name}（${u.email}）` : u.email}</SelectItem>
        ))}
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
                <TableHead className="w-14">名次</TableHead>
                <TableHead>节点</TableHead>
                <TableHead>类型</TableHead>
                <TableHead>状况</TableHead>
                <TableHead className="text-right">下载速度</TableHead>
                <TableHead className="text-right">有效分钟</TableHead>
                <TableHead>自动选择</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {view.ranking.map((r) => (
                <TableRow key={r.ref} {...dataObject({ type: r.ref.startsWith("chain:") ? "chain" : "node", id: r.ref.startsWith("chain:") ? r.chain_id : r.node_id })}>
                  <TableCell className="tabular-nums">{r.rank || "—"}</TableCell>
                  <TableCell>
                    <ObjectLink
                      href={admin ? undefined : `/proxy?tab=nodes&focus=${encodeURIComponent(r.ref)}`}
                      to={{ type: r.ref.startsWith("chain:") ? "chain" : "node", id: r.ref.startsWith("chain:") ? r.chain_id : r.node_id, owner: view.user_id, name: r.name }}
                    />
                  </TableCell>
                  <TableCell>{view.types.find((t) => t.key === r.type)?.label ?? r.type}</TableCell>
                  <TableCell>
                    <Badge variant="soft" tone={r.health === "ok" ? "ok" : r.health === "down" ? "bad" : "neutral"}>{healthText[r.health]}</Badge>
                    {r.why && <p className="text-meta text-[var(--weir-ink-2)]">{r.why}</p>}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {r.rate.minutes ? rateText(r.rate.p90_bps) : "未知"}
                    {r.rate.from === "all" && <p className="text-meta text-[var(--weir-ink-2)]">全部用户</p>}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{r.rate.minutes || "—"}</TableCell>
                  <TableCell>{r.auto ? "在" : <span className="text-[var(--weir-ink-3)]">不在</span>}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </InsetGroup>
  );
}

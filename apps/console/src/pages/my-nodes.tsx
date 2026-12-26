import { BrowserPathTest } from "../components/browser-test";
import { Suspense, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Activity, Gauge } from "lucide-react";
import { ActionGroup, Badge, Button, Dialog, DialogContent, DialogDescription, DialogTitle, HealthStrip, InsetGroup, InsetRow, InsetRows, Notice, PageHeader, StatusLamp, Tabs, TabsList, TabsPanel, TabsTab } from "@weir/ui";
import { api } from "../api";
import { useQuery } from "../lib/query";
import { objectStatus, protocolNames, sumUsageForCatalogItem, type UsageRankEntry } from "../lib/core";
import { classifyCatalogReach } from "../lib/object-detail";
import { healthBucketsByKey, useObjectHealth } from "../lib/objects";
import { useConsoleContext } from "../lib/console-context";
import type { CatalogNode } from "../components/node-catalog";
import { BatchProbeDialog } from "../components/batch-probe-dialog";
import { ConcurrencyProbeDialog } from "../components/concurrency-probe-dialog";
import { State } from "../components/feedback";
import { ObjectContext } from "../components/object-context";
import { dataObject } from "../components/object-link";
import { bytes, date } from "../lib/models";

const origins = { node: "自有 VPS", source: "订阅源", manual: "手动节点", chain: "本人链式" };
export function MyNodesPage({ linkMap }: { linkMap: ReactNode }) {
  const [params, setParams] = useSearchParams();
  const [batchOpen, setBatchOpen] = useState(false);
  const [concItem, setConcItem] = useState<CatalogNode | null>(null);
  const [detailItem, setDetailItem] = useState<CatalogNode | null>(null);
  const tab = params.get("tab") === "linkmap" ? "linkmap" : "nodes";
  const q = useQuery({ queryKey: ["my-node-catalog"], queryFn: () => api("/me/node-catalog") as Promise<{ items: CatalogNode[] }> });
  const nodeIds = (q.data?.items ?? []).filter((item) => item.kind === "node").map((item) => item.id);
  const chainIds = (q.data?.items ?? []).filter((item) => item.kind === "chain").map((item) => item.id);
  const nodeHealth = useObjectHealth("node", nodeIds, { enabled: nodeIds.length > 0 });
  const chainHealth = useObjectHealth("chain", chainIds, { enabled: chainIds.length > 0 });
  const nodeHealthMap = healthBucketsByKey(nodeHealth.data);
  const chainHealthMap = healthBucketsByKey(chainHealth.data);
  const usage = useQuery({
    queryKey: ["usage-ranking", "/me/usage"],
    queryFn: () => api("/me/usage") as Promise<{ items: UsageRankEntry[]; reason: string }>,
  });
  useConsoleContext({ page: "我的节点", tab: tab === "nodes" ? "节点" : "关系视图", list: tab === "nodes" ? { total: q.data?.items.length ?? 0, items: (q.data?.items ?? []).filter(item => item.kind !== "manual").slice(0, 20).map(item => ({ type: item.kind === "node" ? "node" : item.kind === "chain" ? "chain" : "source", id: item.kind === "source" ? item.source_id : item.id, name: item.name })) } : undefined });
  const selectTab = (value: unknown) => {
    const next = new URLSearchParams(params);
    if (value === "linkmap") next.set("tab", "linkmap");
    else next.delete("tab");
    setParams(next);
  };
  const probeableCount = (q.data?.items ?? []).filter((item) => item.kind === "node").length;
  return <div className="stack">
    <PageHeader
      size="data"
      title="我的节点"
      description={q.data ? `${q.data.items.length} 个已授权节点` : undefined}
      actions={
        <ActionGroup wrap>
          {probeableCount > 0 && (
            <Button variant="outline" onClick={() => setBatchOpen(true)}>
              <Activity aria-hidden />
              批量实测
            </Button>
          )}
          <Button variant="outline" render={<Link to="/proxy" />}>分组与分流</Button>
          <Button render={<Link to="/links" />}>我的订阅</Button>
        </ActionGroup>
      }
    />
    <Tabs value={tab} onValueChange={selectTab}>
      <TabsList aria-label="我的节点视图" data-tour="my-node-tabs">
        <TabsTab value="nodes">节点</TabsTab>
        <TabsTab value="linkmap">关系视图</TabsTab>
      </TabsList>
      <TabsPanel value="nodes" className="stack">
        {usage.error ? (
          <Notice tone="warn">
            暂无法读取单节点用量，以下用量显示为「未知」。
            <Button size="xs" variant="ghost" className="ml-2" disabled={usage.isFetching} onClick={() => void usage.refetch()}>重试</Button>
          </Notice>
        ) : usage.data?.reason ? (
          <Notice>{usage.data.reason}</Notice>
        ) : null}
        {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} /> : q.data.items.length === 0 ? <State empty="还没有获授权的节点" detail="请联系管理员分配节点，授权后可在订阅中选用。" /> : <InsetGroup data-tour="my-node-catalog"><InsetRows>
          {q.data.items.map(item => {
            const metered = item.kind === "node" || item.kind === "chain";
            const used = metered && usage.data ? sumUsageForCatalogItem(usage.data.items, item.kind, item.id) : null;
            const usageText = !metered
              ? "近 30 天用量：未知（未计入 VPS 计数）"
              : usage.isPending
                ? "近 30 天用量：读取中…"
                : usage.error
                  ? "近 30 天用量：未知（读取失败）"
                  : used
                    ? `近 30 天用量：${bytes(used.bytes)}${used.observed_at ? ` · 最近观测 ${date(used.observed_at)}` : ""}`
                    : "近 30 天用量：未知";
            const rowHealth = item.kind === "node" ? nodeHealth : item.kind === "chain" ? chainHealth : null;
            const rowBuckets = item.kind === "node"
              ? nodeHealthMap.get(String(item.id))
              : item.kind === "chain"
                ? chainHealthMap.get(String(item.id))
                : undefined;
            const reachMeta = metered ? classifyCatalogReach(item) : null;
            const focusProps = item.kind === "manual"
              ? undefined
              : dataObject({
                  type: item.kind === "node" ? "node" : item.kind === "chain" ? "chain" : "source",
                  id: item.kind === "source" ? item.source_id : item.id,
                });
            return <InsetRow key={item.ref} className="flex flex-col gap-[var(--weir-space-3)] sm:flex-row sm:items-start sm:justify-between" {...focusProps}>
              <div className="flex w-full min-w-0 flex-1 items-start gap-[var(--weir-space-3)]">
                <StatusLamp tone={objectStatus(item.state)[1]} label={objectStatus(item.state)[0]} />
                <div className="stack-tight min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
                    <strong className="truncate" title={item.name || origins[item.kind]}>{item.name || origins[item.kind]}</strong>
                    <Badge variant="soft" tone="neutral">{origins[item.kind]} · {protocolNames[item.protocol] || item.protocol || "协议未知"}</Badge>
                    {metered && (
                      <HealthStrip
                        buckets={rowBuckets ?? null}
                        bucketsFrom={rowHealth?.data?.buckets_from}
                        label={`${item.name || origins[item.kind]} 近 24 小时健康`}
                      />
                    )}
                    {rowHealth?.isError && (
                      <Badge variant="soft" tone="neutral">健康未知</Badge>
                    )}
                  </div>
                  {item.state.reason && <small className="break-words">{item.state.reason}</small>}
                  {reachMeta && (
                    <small className="text-[var(--weir-ink-3)]">
                      {reachMeta.controlText} · {reachMeta.probeText}
                    </small>
                  )}
                  <small className="font-[family-name:var(--weir-mono)] tabular-nums text-[var(--weir-ink-2)]">{usageText}</small>
                  <small className="text-[var(--weir-ink-3)]">{[item.state.observed_at ? `${date(item.state.observed_at)} 更新` : null, item.chain_entry ? "可作为链式入口" : null].filter(Boolean).join(" · ")}</small>
                  {item.kind === "node" && <BrowserPathTest nodeId={item.id} />}
                </div>
              </div>
              {metered && (
                <ActionGroup wrap={false} className="shrink-0 sm:pt-0.5">
                  <Button size="sm" variant="outline" onClick={() => setDetailItem(item)}>
                    关系与详情
                  </Button>
                  {item.kind === "node" && (
                    <Button size="sm" variant="outline" onClick={() => setConcItem(item)}>
                      <Gauge aria-hidden />
                      并发压测
                    </Button>
                  )}
                </ActionGroup>
              )}
            </InsetRow>;
          })}
        </InsetRows></InsetGroup>}
      </TabsPanel>
      <TabsPanel value="linkmap">
        {tab === "linkmap" && <Suspense fallback={<State loading />}>{linkMap}</Suspense>}
      </TabsPanel>
    </Tabs>
    {batchOpen && <BatchProbeDialog kind="node" role="user" close={() => setBatchOpen(false)} onFinished={() => void q.refetch()} />}
    {detailItem && (detailItem.kind === "node" || detailItem.kind === "chain") && (
      <Dialog open onOpenChange={(o) => !o && setDetailItem(null)}>
        <DialogContent size="lg">
          <DialogTitle>{detailItem.name || origins[detailItem.kind]}</DialogTitle>
          <DialogDescription>
            {origins[detailItem.kind]} · {protocolNames[detailItem.protocol] || detailItem.protocol || "协议未知"} · 查看实时状态、可达性与最近问题。
          </DialogDescription>
          <ObjectContext type={detailItem.kind} objectKey={detailItem.id} />
        </DialogContent>
      </Dialog>
    )}
    {concItem && (
      <ConcurrencyProbeDialog
        targetKind="node"
        targetId={concItem.id}
        targetName={concItem.name || origins[concItem.kind]}
        role="user"
        close={() => setConcItem(null)}
        saved={() => void q.refetch()}
      />
    )}
  </div>;
}

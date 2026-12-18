import { BrowserPathTest } from "../components/browser-test";
import { Suspense, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Activity, Gauge } from "lucide-react";
import { Badge, Button, InsetGroup, InsetRow, InsetRows, PageHeader, StatusLamp, Tabs, TabsList, TabsPanel, TabsTab } from "@weir/ui";
import { api } from "../api";
import { useQuery } from "../lib/query";
import { objectStatus, protocolNames } from "../lib/core";
import { useConsoleContext } from "../lib/console-context";
import type { CatalogNode } from "../components/node-catalog";
import { BatchProbeDialog } from "../components/batch-probe-dialog";
import { ConcurrencyProbeDialog } from "../components/concurrency-probe-dialog";
import { State } from "../components/feedback";
import { date } from "../lib/models";

const origins = { node: "自有 VPS", source: "订阅源", manual: "手动节点", chain: "本人链式" };
export function MyNodesPage({ linkMap }: { linkMap: ReactNode }) {
  const [params, setParams] = useSearchParams();
  const [batchOpen, setBatchOpen] = useState(false);
  const [concItem, setConcItem] = useState<CatalogNode | null>(null);
  const tab = params.get("tab") === "linkmap" ? "linkmap" : "nodes";
  const q = useQuery({ queryKey: ["my-node-catalog"], queryFn: () => api("/me/node-catalog") as Promise<{ items: CatalogNode[] }> });
  useConsoleContext({ page: "我的节点", tab: tab === "nodes" ? "节点" : "链路", list: tab === "nodes" ? { total: q.data?.items.length ?? 0, items: (q.data?.items ?? []).filter(item => item.kind !== "manual").slice(0, 20).map(item => ({ type: item.kind === "node" ? "node" : item.kind === "chain" ? "chain" : "source", id: item.kind === "source" ? item.source_id : item.id, name: item.name })) } : undefined });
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
        <div className="flex flex-wrap gap-2">
          {probeableCount > 0 && (
            <Button variant="outline" onClick={() => setBatchOpen(true)}>
              <Activity aria-hidden />
              批量实测
            </Button>
          )}
          <Button variant="outline" render={<Link to="/proxy" />}>分组与分流</Button>
          <Button render={<Link to="/links" />}>我的订阅</Button>
        </div>
      }
    />
    <Tabs value={tab} onValueChange={selectTab}>
      <TabsList aria-label="我的节点视图" data-tour="my-node-tabs">
        <TabsTab value="nodes">节点</TabsTab>
        <TabsTab value="linkmap">链路</TabsTab>
      </TabsList>
      <TabsPanel value="nodes">
        {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} /> : q.data.items.length === 0 ? <State empty="还没有获授权的节点" detail="请联系管理员分配节点，授权后可在订阅中选用。" /> : <InsetGroup data-tour="my-node-catalog"><InsetRows>
          {q.data.items.map(item => <InsetRow key={item.ref} className="flex flex-wrap items-start justify-between gap-[var(--weir-space-3)]">
            <div className="flex min-w-0 flex-1 items-start gap-[var(--weir-space-3)]">
              <StatusLamp tone={objectStatus(item.state)[1]} label={objectStatus(item.state)[0]} />
              <div className="stack-tight min-w-0 flex-1">
                <strong>{item.name || origins[item.kind]}</strong>
                <span><Badge variant="soft" tone="neutral">{origins[item.kind]} · {protocolNames[item.protocol] || item.protocol || "协议未知"}</Badge></span>
                {item.state.reason && <small>{item.state.reason}</small>}
                <small className="text-[var(--weir-ink-3)]">{[item.state.observed_at ? `${date(item.state.observed_at)} 更新` : null, item.chain_entry ? "可作为链式入口" : null].filter(Boolean).join(" · ")}</small>
                {item.kind === "node" && <BrowserPathTest nodeId={item.id} />}
              </div>
            </div>
            {item.kind === "node" && (
              <Button size="sm" variant="outline" onClick={() => setConcItem(item)}>
                <Gauge aria-hidden />
                并发压测
              </Button>
            )}
          </InsetRow>)}
        </InsetRows></InsetGroup>}
      </TabsPanel>
      <TabsPanel value="linkmap">
        {tab === "linkmap" && <Suspense fallback={<State loading />}>{linkMap}</Suspense>}
      </TabsPanel>
    </Tabs>
    {batchOpen && <BatchProbeDialog kind="node" role="user" close={() => setBatchOpen(false)} onFinished={() => void q.refetch()} />}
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

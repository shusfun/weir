// 机场订阅编排流水线：订阅源 → 手动节点 → 处理链 → 规则模板 → 订阅组，一页按页签顺次完成。
import { Card, CardContent, PipelineBoard, PageHeader, Tabs, TabsList, TabsPanel, TabsTab } from "@weir/ui";
import { useNavigate, useSearchParams } from "react-router-dom";
import { useQuery } from "../lib/query";
import { api } from "../api";
import { SourcesPanel } from "../components/subscription-sources";
import { useSources } from "../lib/subscription-sources";
import { useManualNodes, NodesPanel } from "../components/subscription-nodes";
import { useTemplates, ProfilesPanel } from "../components/subscription-profiles";
import { SettingsPanel, TemplatesPanel } from "../components/subscription-settings";
import { useConsoleContext } from "../lib/console-context";

const allTabs = [
  ["sources", "订阅源"],
  ["nodes", "手动节点"],
  ["profiles", "订阅组"],
  ["templates", "规则模板"],
  ["settings", "默认设置"],
] as const;

function SourcePipeline({ activeTab }: { activeTab: string }) {
  const navigate = useNavigate();
  const sources = useSources();
  const nodes = useManualNodes();
  const profiles = useQuery({ queryKey: ["subscription-profiles"], queryFn: async () => (await api("/admin/subscriptions/profiles")).items as unknown[] });
  const templates = useTemplates();
  // 可用节点合计：只算检测过的源；一个都没检测过时显示未知
  const checked = sources.data?.items.filter((s) => s.health) ?? [];
  const alive = checked.length ? checked.reduce((n, s) => n + (s.health?.alive ?? 0), 0) : null;
  const steps = [
    { name: "拉取", value: sources.data?.items.length, note: "用 VPS 拉订阅源", active: activeTab === "sources", onSelect: () => navigate("/subscriptions?tab=sources") },
    { name: "手动节点", value: nodes.data?.items.length, note: "导入与去重", active: activeTab === "nodes", onSelect: () => navigate("/subscriptions?tab=nodes") },
    { name: "检测", value: alive, note: "可用节点", active: false, onSelect: () => navigate("/subscriptions?tab=sources") },
    { name: "输出模板", value: (templates.data?.builtin.length ?? 0) + (templates.data?.custom.length ?? 0) || null, note: "按格式与规则", active: activeTab === "templates", onSelect: () => navigate("/subscriptions?tab=templates") },
    { name: "挑选输出", value: profiles.data?.length, note: "按地区倍率组合", active: activeTab === "profiles", onSelect: () => navigate("/subscriptions?tab=profiles") },
  ];
  return (
    <Card data-tour="subscription-pipeline" className="px-[var(--weir-gap-25)] py-[var(--weir-gap-21)]">
      <PipelineBoard label="机场订阅流水线" steps={steps} />
    </Card>
  );
}

export function SubscriptionsPage() {
  const [params, setParams] = useSearchParams();
  const rawTab = params.get("tab") ?? "";
  const fallback = params.has("profile") || params.has("profile_detail") || params.get("create") === "profile" ? "profiles" : "sources";
  const tab = allTabs.some(([k]) => k === rawTab) ? rawTab : fallback;
  const sources = useSources();
  const failedCount = (sources.data?.items ?? []).filter((s) => s.last_error).length;
  useConsoleContext({ page: "机场订阅", tab: allTabs.find(([k]) => k === tab)?.[1] });
  return (
    <div className="stack">
      <PageHeader
        size="data"
        title="机场订阅"
        description={failedCount > 0 ? `${failedCount} 个机场订阅源最近一次拉取失败。` : "统一导入第三方机场订阅与零散节点，按地区、倍率与可用性组合并套用规则模板生成独立订阅。"}
      />
      <SourcePipeline activeTab={tab} />
      <Tabs value={tab} onValueChange={(v) => setParams({ tab: String(v) }, { replace: true })}>
        <TabsList aria-label="机场订阅分区">
          {allTabs.map(([k, label]) => <TabsTab key={k} value={k}>{label}</TabsTab>)}
        </TabsList>
        <TabsPanel value="sources"><SourcesPanel /></TabsPanel>
        <TabsPanel value="nodes"><NodesPanel /></TabsPanel>
        <TabsPanel value="profiles"><ProfilesPanel /></TabsPanel>
        <TabsPanel value="templates"><TemplatesPanel /></TabsPanel>
        <TabsPanel value="settings"><Card><CardContent><SettingsPanel /></CardContent></Card></TabsPanel>
      </Tabs>
    </div>
  );
}

// 机场订阅编排流水线：订阅源 → 节点 → 处理链 → 输出模板 → 订阅组，与 navigation.ts 的 subscriptionSteps 保持单一真源对齐。
import { Card, CardContent, PipelineBoard, PageHeader, Tabs, TabsList, TabsPanel, TabsTab } from "@weir/ui";
import { useNavigate, useSearchParams } from "react-router-dom";
import { useQuery } from "../lib/query";
import { api } from "../api";
import { subscriptionSteps } from "../shell/navigation";
import { SourcesPanel } from "../components/subscription-sources";
import { useSources } from "../lib/subscription-sources";
import { useManualNodes, NodesPanel } from "../components/subscription-nodes";
import { useTemplates, ProfilesPanel } from "../components/subscription-profiles";
import { SettingsPanel, TemplatesPanel } from "../components/subscription-settings";
import { useConsoleContext } from "../lib/console-context";
import type { SubscriptionSettings } from "../lib/subscriptions";

function SourcePipeline({ activeTab }: { activeTab: string }) {
  const navigate = useNavigate();
  const sources = useSources();
  const nodes = useManualNodes();
  const settings = useQuery({
    queryKey: ["subscription-settings"],
    queryFn: () => api("/admin/subscriptions/settings") as Promise<SubscriptionSettings>,
  });
  const profiles = useQuery({
    queryKey: ["subscription-profiles"],
    queryFn: async () => (await api("/admin/subscriptions/profiles")).items as unknown[],
  });
  const templates = useTemplates();
  // 可用节点合计：只算检测过的源；一个都没检测过时显示未知
  const checked = sources.data?.items.filter((s) => s.health) ?? [];
  const alive = checked.length ? checked.reduce((n, s) => n + (s.health?.alive ?? 0), 0) : null;

  const valueByKind: Record<(typeof subscriptionSteps)[number]["kind"], number | null | undefined> = {
    sources: sources.data?.items.length,
    nodes: nodes.data?.items.length,
    operators: settings.data ? (settings.data.default_operators?.length ?? 0) : null,
    templates: templates.data ? templates.data.builtin.length + templates.data.custom.length : null,
    profiles: profiles.data?.length,
  };

  const steps = subscriptionSteps.map((step) => ({
    name: step.label,
    value: valueByKind[step.kind],
    note: step.kind === "sources" && alive !== null ? `${step.caption} · ${alive} 可用` : step.caption,
    active: activeTab === step.kind,
    onSelect: () => navigate(`/subscriptions?tab=${step.kind}`),
  }));

  return (
    <Card data-tour="subscription-pipeline" className="px-[var(--weir-gap-25)] py-[var(--weir-gap-21)]">
      <PipelineBoard label="机场订阅流水线" steps={steps} />
    </Card>
  );
}

export function SubscriptionsPage() {
  const [params, setParams] = useSearchParams();
  const rawTab = params.get("tab") ?? "";
  const normalizedRawTab = rawTab === "settings" ? "operators" : rawTab;
  const fallback = params.has("profile") || params.has("profile_detail") || params.get("create") === "profile" ? "profiles" : "sources";
  const tab = subscriptionSteps.some((s) => s.kind === normalizedRawTab) ? normalizedRawTab : fallback;
  const sources = useSources();
  const failedCount = (sources.data?.items ?? []).filter((s) => s.last_error).length;
  useConsoleContext({ page: "机场订阅", tab: subscriptionSteps.find((s) => s.kind === tab)?.label });
  return (
    <div className="stack">
      <PageHeader
        size="data"
        title="机场订阅"
        description={failedCount > 0 ? `${failedCount} 个机场订阅源最近一次拉取失败。` : "统一导入第三方机场订阅与零散节点，按处理链、输出模板与订阅组生成独立订阅。"}
      />
      <SourcePipeline activeTab={tab} />
      <Tabs value={tab} onValueChange={(v) => setParams({ tab: String(v) }, { replace: true })}>
        <TabsList aria-label="机场订阅分区">
          {subscriptionSteps.map((step) => (
            <TabsTab key={step.kind} value={step.kind}>
              {step.label}
            </TabsTab>
          ))}
        </TabsList>
        <TabsPanel value="sources"><SourcesPanel /></TabsPanel>
        <TabsPanel value="nodes"><NodesPanel /></TabsPanel>
        <TabsPanel value="operators"><Card><CardContent><SettingsPanel /></CardContent></Card></TabsPanel>
        <TabsPanel value="templates"><TemplatesPanel /></TabsPanel>
        <TabsPanel value="profiles"><ProfilesPanel /></TabsPanel>
      </Tabs>
    </div>
  );
}

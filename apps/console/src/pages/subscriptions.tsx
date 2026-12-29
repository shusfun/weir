// 机场订阅：订阅源 → 节点 → 处理链 → 默认设置 → 输出模板 → 订阅组 → 订阅检查，与 navigation.ts 的 subscriptionSteps 保持单一真源对齐。
import { Fragment } from "react";
import { Card, CardContent, PageHeader, PipelineBoard, Tabs, TabsList, TabsPanel, TabsTab, type PipelineStatus } from "@weir/ui";
import { useSearchParams } from "react-router-dom";
import { api } from "../api";
import { useQuery } from "../lib/query";
import { subscriptionSteps } from "../shell/navigation";
import { SourcesPanel } from "../components/subscription-sources";
import { useSources } from "../lib/subscription-sources";
import { NodesPanel, useManualNodes } from "../components/subscription-nodes";
import { ProfilesPanel, useTemplates } from "../components/subscription-profiles";
import { OperatorsPanel, SettingsPanel, TemplatesPanel } from "../components/subscription-settings";
import { ProtectedHostsPanel } from "../components/protected-hosts";
import { SubChecks, type SubCheck } from "../components/sub-check";
import { useConsoleContext } from "../lib/console-context";
import { buildSubscriptionPipelineCounts } from "../lib/distribution-view";
import type { Profile, SubscriptionSettings } from "../lib/subscriptions";

export function SubscriptionsPage() {
  const [params, setParams] = useSearchParams();
  const rawTab = params.get("tab") ?? "";
  const fallback = params.has("profile") || params.has("profile_detail") || params.get("create") === "profile" ? "profiles" : "sources";
  const tab = rawTab === "protected" ? "protected" : subscriptionSteps.some((s) => s.kind === rawTab) ? rawTab : fallback;
  const sources = useSources();
  const manualNodes = useManualNodes();
  const settings = useQuery({
    queryKey: ["subscription-settings"],
    queryFn: () => api("/admin/subscriptions/settings") as Promise<SubscriptionSettings>,
  });
  const templates = useTemplates();
  const profiles = useQuery({
    queryKey: ["subscription-profiles"],
    queryFn: async () => (await api("/admin/subscriptions/profiles")).items as Profile[],
  });
  const checks = useQuery({
    queryKey: ["sub-checks"],
    queryFn: () =>
      api("/admin/sub-checks") as Promise<{
        kernels: Record<string, { available: boolean; version?: string; error?: string }>;
        items: SubCheck[];
      }>,
  });
  const sourceItems = sources.data?.items ?? [];
  const failedCount = sourceItems.filter((s) => s.last_error).length;
  const checked = sourceItems.filter((s) => s.health);
  const alive = checked.length ? checked.reduce((n, s) => n + (s.health?.alive ?? 0), 0) : null;
  const counts = buildSubscriptionPipelineCounts({
    sources: sources.data?.items ?? null,
    manualNodes: manualNodes.data?.items ?? null,
    settings: settings.data ?? null,
    templates: templates.data ?? null,
    profiles: profiles.data ?? null,
    checks: checks.data?.items ?? null,
  });
  const failedChecks = checks.data?.items.filter((c) => c.status === "failed").length ?? 0;
  const enabledProfiles = profiles.data?.filter((p) => p.enabled).length ?? 0;
  const pipelineSteps = subscriptionSteps.map((step) => {
    let note: string = step.caption;
    let status: PipelineStatus | undefined;
    if (step.kind === "sources") {
      if (sources.data) {
        note = failedCount > 0 ? `${failedCount} 个刷新失败` : step.caption;
        status = failedCount > 0 ? "bad" : "ok";
      } else {
        status = "unknown";
      }
    } else if (step.kind === "operators" && settings.data) {
      note = "默认处理步骤";
    } else if (step.kind === "defaults" && settings.data) {
      note = "已开启的全局开关";
    } else if (step.kind === "templates" && templates.data) {
      note = `内置 ${templates.data.builtin.length} · 自定义 ${templates.data.custom.length}`;
    } else if (step.kind === "profiles" && profiles.data) {
      note = `${enabledProfiles} 个启用`;
    } else if (step.kind === "checks") {
      if (checks.data) {
        note = failedChecks > 0 ? `${failedChecks} 条未通过` : step.caption;
        status = failedChecks > 0 ? "bad" : "ok";
      } else {
        status = "unknown";
      }
    }
    return {
      name: step.label,
      value: counts[step.kind],
      note,
      status,
      active: tab === step.kind,
      onSelect: () => setParams({ tab: step.kind }, { replace: true }),
    };
  });
  useConsoleContext({ page: "机场订阅", tab: tab === "protected" ? "保护域名" : subscriptionSteps.find((s) => s.kind === tab)?.label });
  const description = failedCount > 0 ? (
    <span className="weir-sum">
      <span className="text-[var(--weir-bad-ink)]"><b className="text-current tabular-nums">{failedCount}</b> 个订阅源最近一次拉取失败</span>
      {alive !== null && <span><b className="tabular-nums">{alive}</b> 个可用节点</span>}
    </span>
  ) : sources.data ? (
    <span className="weir-sum">
      <span><b className="tabular-nums">{sourceItems.length}</b> 个订阅源</span>
      <span><b className="tabular-nums">{alive === null ? "未知" : alive}</b> {alive === null ? "（尚未检测）" : "个可用节点"}</span>
    </span>
  ) : (
    "统一导入第三方机场订阅与零散节点，按处理链、输出模板与订阅组生成独立订阅。"
  );
  return (
    <div className="stack">
      <PageHeader
        size="data"
        title="机场订阅"
        description={description}
      />
      <Card className="p-[var(--weir-space-4)] sm:px-[var(--weir-gap-25)] sm:py-[var(--weir-gap-21)]">
        <div className="mb-[var(--weir-gap-13)] flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
          <span className="text-meta text-[var(--weir-ink-2)]">从左往右流过每一步，点击步骤切换对应分区</span>
          <span className="tabular-nums text-fine text-[var(--weir-ink-3)]">
            {profiles.data ? `${profiles.data.length} 个订阅组` : "订阅组数量未知"}
            {alive !== null ? ` · ${alive} 个可用节点` : ""}
          </span>
        </div>
        <PipelineBoard
          label="机场订阅流水线"
          className="grid-cols-2 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-7"
          steps={pipelineSteps}
        />
      </Card>
      <Tabs value={tab} onValueChange={(v) => setParams({ tab: String(v) }, { replace: true })}>
        <TabsList aria-label="机场订阅分区">
          {subscriptionSteps.map((step) => (
            <Fragment key={step.kind}>
              <TabsTab value={step.kind}>
                {step.label}
              </TabsTab>
              {step.kind === "defaults" && (
                <TabsTab value="protected">保护域名</TabsTab>
              )}
            </Fragment>
          ))}
        </TabsList>
        <TabsPanel value="sources"><SourcesPanel /></TabsPanel>
        <TabsPanel value="nodes"><NodesPanel /></TabsPanel>
        <TabsPanel value="operators"><Card><CardContent><OperatorsPanel /></CardContent></Card></TabsPanel>
        <TabsPanel value="defaults"><Card><CardContent><SettingsPanel /></CardContent></Card></TabsPanel>
        <TabsPanel value="protected"><Card><CardContent><ProtectedHostsPanel /></CardContent></Card></TabsPanel>
        <TabsPanel value="templates"><TemplatesPanel /></TabsPanel>
        <TabsPanel value="profiles"><ProfilesPanel /></TabsPanel>
        <TabsPanel value="checks"><SubChecks /></TabsPanel>
      </Tabs>
    </div>
  );
}

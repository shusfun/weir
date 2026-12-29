import { useState } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Sparkles } from "lucide-react";
import {
  Badge,
  Button,
  Collapsible,
  InsightBanner,
  InsetGroup,
  InsetRow,
  InsetRows,
  Notice,
  Sheet,
  SheetContent,
  StatusLamp,
} from "@weir/ui";
import { api, clause } from "../api";
import { useQuery } from "../lib/query";
import { objectHref } from "../lib/objects";
import { formatGateEligibility } from "../lib/gate-insights";
import {
  checklistReadiness,
  dedupeAssetBadges,
  formatScenarioBannerProgress,
  scenarioAdvisorUrl,
  scenarioRoleLabel,
  scenarioRoleTone,
  type ScenarioAdvice,
  type ScenarioAdvisorResponse,
  type ScenarioAsset,
  type ScenarioChecklistItem,
  type ScenarioChecklistStatus,
} from "../lib/scenario";
import { ObjectLink, useStringDialogParam } from "./object-link";
import { ScenarioApplyDialog } from "./scenario-apply-dialog";

type ActionOutcome = { tone: "ok" | "bad"; text: string };

const checklistMeta: Record<ScenarioChecklistStatus, { lamp: "ok" | "bad" | "warn"; badge: "ok" | "bad" | "warn"; label: string }> = {
  ready: { lamp: "ok", badge: "ok", label: "已就绪" },
  missing: { lamp: "bad", badge: "bad", label: "缺失" },
  warn: { lamp: "warn", badge: "warn", label: "待完善" },
};

const adviceMeta: Record<ScenarioAdvice["severity"], { tone: "bad" | "warn" | "info"; label: string }> = {
  critical: { tone: "bad", label: "严重" },
  warn: { tone: "warn", label: "警告" },
  info: { tone: "info", label: "提示" },
};

export function ScenarioAdvisor({
  uid,
  base,
  scopeLabel,
}: {
  uid: number | null;
  base: string;
  scopeLabel: string;
}) {
  const client = useQueryClient();
  const detailParam = useStringDialogParam("scenario_detail");
  const detailOpen = Boolean(detailParam.value);
  const [applyOpen, setApplyOpen] = useState(false);
  const [applyFocusField, setApplyFocusField] = useState<"direct_domains" | undefined>(undefined);
  const [appliedChanges, setAppliedChanges] = useState<string[] | null>(null);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [outcomes, setOutcomes] = useState<Record<string, ActionOutcome>>({});

  const openApply = (focusField?: "direct_domains") => {
    setApplyFocusField(focusField);
    if (detailOpen) detailParam.close();
    setApplyOpen(true);
  };

  const advisor = useQuery({
    queryKey: ["scenario-advisor", uid ?? "global"],
    retry: false,
    queryFn: () => api(scenarioAdvisorUrl(uid)) as Promise<ScenarioAdvisorResponse>,
  });

  const runGateAction = async (
    key: string,
    gateId: number,
    kind: "optimize_network" | "benchmark",
    label: string,
  ) => {
    if (busyKey) return;
    setBusyKey(key);
    try {
      const path = kind === "optimize_network"
        ? `/admin/gates/${gateId}/optimize-network`
        : `/admin/gates/${gateId}/benchmark`;
      const res = (await api(path, "POST")) as { message?: string; summary?: string } | null;
      const summary =
        (res && typeof res === "object" && (res.message || res.summary)) || `${label}已完成`;
      setOutcomes((prev) => ({ ...prev, [key]: { tone: "ok", text: String(summary) } }));
      await client.invalidateQueries({ queryKey: ["scenario-advisor"] });
    } catch (error) {
      setOutcomes((prev) => ({
        ...prev,
        [key]: { tone: "bad", text: `${label}失败：${clause(error)}` },
      }));
    } finally {
      setBusyKey(null);
    }
  };

  if (advisor.isPending) {
    return (
      <InsightBanner
        laya={false}
        icon={<Sparkles />}
        title={
          <>
            <span className="max-sm:hidden">智能场景编排</span>
            <span className="sm:hidden">场景编排</span>
          </>
        }
        progress="正在读取推荐方案…"
      />
    );
  }

  if (advisor.error || !advisor.data) {
    return (
      <Notice tone="warn" role="status">
        <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
          <span className="min-w-0 break-words">
            智能场景编排暂不可用：{clause(advisor.error) || "未返回推荐数据"}
          </span>
          <Button
            size="sm"
            variant="outline"
            className="shrink-0 whitespace-nowrap"
            onClick={() => void advisor.refetch()}
          >
            重试
          </Button>
        </div>
      </Notice>
    );
  }

  const data = advisor.data;
  const checklist = data.checklist ?? [];
  const assets = data.assets ?? [];
  const advice = data.advice ?? [];
  const readiness = checklistReadiness(checklist);
  const progressText = formatScenarioBannerProgress({
    uid,
    scopeLabel,
    data,
    adviceCount: advice.length,
  });

  const visibleAdvice = advice.slice(0, 3);
  const foldedAdvice = advice.slice(3);

  const renderChecklistAction = (item: ScenarioChecklistItem) => {
    if (item.status !== "missing") return null;
    const isDirect =
      item.id === "direct_bypass" ||
      item.id.includes("direct") ||
      item.title.includes("域名");
    if (isDirect) {
      return (
        <Button
          size="xs"
          variant="outline"
          className="shrink-0 whitespace-nowrap"
          onClick={() => openApply("direct_domains")}
        >
          去补充域名
        </Button>
      );
    }
    if (item.id === "ai_exit" || item.id.includes("exit")) {
      return (
        <Button
          size="xs"
          variant="outline"
          className="shrink-0 whitespace-nowrap"
          render={<Link to="/proxies" />}
        >
          去添加出口
        </Button>
      );
    }
    if (item.id === "primary_entry" || item.id.includes("entry") || item.id.includes("gate")) {
      return (
        <Button
          size="xs"
          variant="outline"
          className="shrink-0 whitespace-nowrap"
          render={<Link to="/gates" />}
        >
          去接入 VPS
        </Button>
      );
    }
    return (
      <Button
        size="xs"
        variant="outline"
        className="shrink-0 whitespace-nowrap"
        onClick={() => openApply()}
      >
        去配置
      </Button>
    );
  };

  const renderAssetActions = (asset: ScenarioAsset) => {
    const actions = asset.actions ?? [];
    if (actions.length === 0) return null;
    return (
      <div className="flex flex-wrap gap-[var(--weir-gap-5)]">
        {actions.map((act) => {
          const actionKey = `asset:${asset.kind}:${asset.id}:${act.id}`;
          if (act.kind === "open_detail") {
            const href = objectHref({ type: asset.kind, id: asset.id }, { admin: true });
            return (
              <Button
                key={act.id}
                size="xs"
                variant="outline"
                className="whitespace-nowrap"
                render={<Link to={href} />}
              >
                {act.label}
              </Button>
            );
          }
          const isGateAction = asset.kind === "gate" && (act.kind === "optimize_network" || act.kind === "benchmark");
          if (!isGateAction) return null;
          const gateKind: "optimize_network" | "benchmark" =
            act.kind === "optimize_network" ? "optimize_network" : "benchmark";
          return (
            <Button
              key={act.id}
              size="xs"
              variant="outline"
              className="whitespace-nowrap"
              disabled={busyKey !== null}
              busy={busyKey === actionKey}
              busyText="执行中…"
              onClick={() => void runGateAction(actionKey, asset.id, gateKind, act.label)}
            >
              {act.label}
            </Button>
          );
        })}
      </div>
    );
  };

  const renderAdviceRow = (item: ScenarioAdvice) => {
    const meta = adviceMeta[item.severity] ?? adviceMeta.info;
    const actionKey = `advice:${item.id}`;
    const outcome = outcomes[actionKey];
    const detailHref = objectHref(
      item.target_kind === "group"
        ? { type: "proxy_group", key: `${uid ?? data.user_id ?? 0}:${item.target_id}`, owner: uid ?? data.user_id }
        : { type: item.target_kind, id: item.target_id },
      { admin: true },
    );
    return (
      <InsetRow key={item.id} className="stack-tight py-[var(--weir-gap-9)]">
        <div className="flex flex-wrap items-start justify-between gap-[var(--weir-gap-9)]">
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)]">
              <Badge variant="soft" tone={meta.tone}>{meta.label}</Badge>
              <strong className="min-w-0 break-words text-body">{item.title}</strong>
            </div>
            {item.reason && (
              <p className="m-0 text-meta text-[var(--weir-ink-2)]">{item.reason}</p>
            )}
          </div>
          {item.action_label && item.action_kind && (
            <div className="shrink-0">
              {item.action_kind === "apply_scenario" ? (
                <Button size="xs" variant="outline" className="whitespace-nowrap" onClick={() => openApply()}>
                  {item.action_label}
                </Button>
              ) : item.action_kind === "open_detail" ? (
                <Button size="xs" variant="outline" className="whitespace-nowrap" render={<Link to={detailHref} />}>
                  {item.action_label}
                </Button>
              ) : item.target_kind === "gate" ? (
                <Button
                  size="xs"
                  variant="outline"
                  className="whitespace-nowrap"
                  disabled={busyKey !== null}
                  busy={busyKey === actionKey}
                  busyText="执行中…"
                  onClick={() => void runGateAction(actionKey, item.target_id, "optimize_network", item.action_label || "优化网络")}
                >
                  {item.action_label}
                </Button>
              ) : null}
            </div>
          )}
        </div>
        {outcome && (
          <p
            role="status"
            className={`m-0 text-meta ${outcome.tone === "bad" ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-ok-ink)]"}`}
          >
            {outcome.text}
          </p>
        )}
      </InsetRow>
    );
  };

  return (
    <div className="stack" data-tour="scenario-advisor">
      <InsightBanner
        laya={false}
        icon={<Sparkles />}
        className="flex-wrap max-sm:items-center max-sm:gap-[var(--weir-gap-9)] max-sm:px-[var(--weir-gap-13)] max-sm:py-[var(--weir-gap-9)] max-sm:[&_.weir-insight-action]:w-full max-sm:[&_.weir-insight-copy]:basis-[calc(100%-53px)]"
        title={
          readiness.known ? (
            <>
              <span className="max-sm:hidden">{`智能场景编排：已就绪 ${readiness.ready}/${readiness.total} 项 · 推荐方案可一键配置`}</span>
              <span className="whitespace-nowrap sm:hidden">{`场景编排 · 就绪 ${readiness.ready}/${readiness.total}`}</span>
            </>
          ) : (
            <>
              <span className="max-sm:hidden">智能场景编排：就绪状态未知 · 可查看详情或按推荐配置</span>
              <span className="whitespace-nowrap sm:hidden">场景编排 · 状态未知</span>
            </>
          )
        }
        progress={progressText}
        action={
          <div className="flex flex-nowrap items-center gap-[var(--weir-gap-7)] max-sm:w-full max-sm:justify-end">
            <Button
              size="sm"
              variant="outline"
              className="whitespace-nowrap"
              aria-expanded={detailOpen}
              onClick={() => detailParam.open("1")}
            >
              查看详情
            </Button>
            <Button size="sm" className="whitespace-nowrap" data-tour="scenario-apply-btn" onClick={() => openApply()}>
              按推荐配置
            </Button>
          </div>
        }
      />

      {appliedChanges && (
        <Notice tone="ok" role="status">
          <div className="stack-tight">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span>
                {appliedChanges.length > 0
                  ? `已应用推荐配置（${appliedChanges.length} 项变更），客户端下次更新订阅时生效。`
                  : "已应用推荐配置，客户端下次更新订阅时生效。"}
              </span>
              <Button size="xs" variant="ghost" onClick={() => setAppliedChanges(null)}>
                知道了
              </Button>
            </div>
            {appliedChanges.length > 0 && (
              <Collapsible title="查看已执行的变更">
                <ul className="m-0 list-disc space-y-1 pl-4 text-meta">
                  {appliedChanges.map((item, idx) => (
                    <li key={`${idx}-${item}`}>{item}</li>
                  ))}
                </ul>
              </Collapsible>
            )}
          </div>
        </Notice>
      )}

      <Sheet
        open={detailOpen}
        onOpenChange={(open) => {
          if (!open) detailParam.close();
        }}
      >
        <SheetContent
          side="right"
          title="智能场景编排详情"
          description={progressText}
          className="w-[min(var(--weir-dialog-md),var(--weir-sheet-width))]"
          footer={
            <>
              <Button type="button" variant="ghost" onClick={() => detailParam.close()}>
                关闭
              </Button>
              <Button type="button" onClick={() => openApply()}>
                按推荐配置
              </Button>
            </>
          }
        >
          <div className="stack">
            <InsetGroup title="需要提供什么" description="检查项按当前资产自动评估">
              {checklist.length === 0 ? (
                <p className="m-0 text-meta text-[var(--weir-ink-3)]">暂无检查项数据（未知）。</p>
              ) : (
                <InsetRows>
                  {checklist.map((item) => {
                    const meta = checklistMeta[item.status] ?? {
                      lamp: "unknown" as const,
                      badge: "neutral" as const,
                      label: "未知",
                    };
                    const checklistAction = renderChecklistAction(item);
                    return (
                      <InsetRow key={item.id} className="stack-tight py-[var(--weir-gap-9)]">
                        <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-7)]">
                          <span className="inline-flex min-w-0 items-center gap-[var(--weir-gap-7)]">
                            <StatusLamp size="sm" tone={meta.lamp} label={meta.label} />
                            <strong className="min-w-0 break-words text-body">{item.title}</strong>
                          </span>
                          <Badge variant="soft" tone={meta.badge}>{meta.label}</Badge>
                        </div>
                        {item.status === "missing" && item.requirement && (
                          <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-7)]">
                            <p className="m-0 min-w-0 flex-1 text-meta text-[var(--weir-bad-ink)]">需要：{item.requirement}</p>
                            {checklistAction}
                          </div>
                        )}
                        {item.status === "missing" && !item.requirement && checklistAction && (
                          <div className="flex justify-end">{checklistAction}</div>
                        )}
                        {item.status !== "missing" && item.requirement && (
                          <p className="m-0 text-meta text-[var(--weir-ink-3)]">{item.requirement}</p>
                        )}
                        {item.detail && (
                          <p className="m-0 text-meta text-[var(--weir-ink-2)]">{item.detail}</p>
                        )}
                      </InsetRow>
                    );
                  })}
                </InsetRows>
              )}
            </InsetGroup>

            <InsetGroup title="现有资产推荐怎么用" description="角色分工与快捷优化动作">
              {assets.length === 0 ? (
                <p className="m-0 text-meta text-[var(--weir-ink-3)]">暂无可推荐的资产。</p>
              ) : (
                <InsetRows>
                  {assets.map((asset) => {
                    const roleText = scenarioRoleLabel(asset.role);
                    const assetBadges = dedupeAssetBadges(roleText, asset.badges);
                    const elig = formatGateEligibility(asset);
                    const actionOutcomes = (asset.actions ?? [])
                      .map((act) => ({ id: act.id, outcome: outcomes[`asset:${asset.kind}:${asset.id}:${act.id}`] }))
                      .filter((x): x is { id: string; outcome: ActionOutcome } => Boolean(x.outcome));
                    return (
                      <InsetRow key={`${asset.kind}:${asset.id}`} className="stack-tight py-[var(--weir-gap-9)]">
                        <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-7)]">
                          <div className="flex min-w-0 flex-wrap items-center gap-[var(--weir-gap-7)]">
                            <ObjectLink
                              admin
                              to={{ type: asset.kind, id: asset.id, name: asset.name }}
                              className="min-w-0 truncate font-semibold"
                            />
                            <Badge variant="soft" tone={scenarioRoleTone(asset.role)}>
                              {roleText}
                            </Badge>
                            {elig.removed && (
                              <Badge variant="soft" tone="bad" title={elig.label}>
                                已移出
                              </Badge>
                            )}
                            {!elig.removed && elig.warnings.length > 0 && (
                              <Badge variant="soft" tone="warn" title={elig.label}>
                                排在后面
                              </Badge>
                            )}
                            {assetBadges.map((b) => (
                              <Badge key={b} variant="outline" tone="neutral">{b}</Badge>
                            ))}
                          </div>
                        </div>
                        {elig.removed && (
                          <p className="m-0 text-meta text-[var(--weir-bad-ink)]">{elig.label}</p>
                        )}
                        {elig.warnings.length > 0 && (
                          <p className="m-0 text-meta text-[var(--weir-warn-ink)]">
                            排在后面：{elig.warnings.join("、")}
                          </p>
                        )}
                        {asset.summary && (
                          <p className="m-0 text-meta text-[var(--weir-ink-2)]">{asset.summary}</p>
                        )}
                        {renderAssetActions(asset)}
                        {actionOutcomes.map((entry) => (
                          <p
                            key={entry.id}
                            role="status"
                            className={`m-0 text-meta ${entry.outcome.tone === "bad" ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-ok-ink)]"}`}
                          >
                            {entry.outcome.text}
                          </p>
                        ))}
                      </InsetRow>
                    );
                  })}
                </InsetRows>
              )}
            </InsetGroup>

            {advice.length > 0 && (
              <InsetGroup title="优化建议" description={`共 ${advice.length} 条建议，可按需处理`}>
                <InsetRows>
                  {visibleAdvice.map(renderAdviceRow)}
                </InsetRows>
                {foldedAdvice.length > 0 && (
                  <div className="border-t border-[var(--weir-line-soft)] pt-[var(--weir-gap-9)]">
                    <Collapsible title={`展开其余 ${foldedAdvice.length} 条建议`}>
                      <InsetRows className="mt-2">
                        {foldedAdvice.map(renderAdviceRow)}
                      </InsetRows>
                    </Collapsible>
                  </div>
                )}
              </InsetGroup>
            )}
          </div>
        </SheetContent>
      </Sheet>

      {applyOpen && (
        <ScenarioApplyDialog
          uid={uid}
          base={base}
          scopeLabel={scopeLabel}
          plan={data.recommended_plan}
          assets={assets}
          initialFocusField={applyFocusField}
          close={() => {
            setApplyOpen(false);
            setApplyFocusField(undefined);
          }}
          applied={(changes) => {
            setAppliedChanges(changes);
            setApplyOpen(false);
            setApplyFocusField(undefined);
          }}
        />
      )}
    </div>
  );
}

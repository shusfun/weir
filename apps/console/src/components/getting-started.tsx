// GettingStarted：管理员 7 步首配上线清单（/admin/onboarding 持久化状态 + 业务真实数据自动核验双结合）。
// 读取中不渲染、失败不覆盖远端进度；支持单步标记完成/跳过、折叠收起与永久隐藏。
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionGroup,
  Badge,
  Button,
  Collapsible,
  InsetGroup,
  InsetRow,
  InsetRows,
  Notice,
  StatusLamp,
} from "@weir/ui";
import { api } from "../api";
import { useRowAction } from "../lib/action";
import type { Gate, LinkStats, NodeItem } from "../lib/core";
import { useQuery } from "../lib/query";
import { useLogo } from "./brand-mark";
import { StartGuideButton } from "./guide";

export const ONBOARDING_STEP_KEYS = [
  "brand",
  "notify",
  "gate",
  "node",
  "routing",
  "user_link",
  "import_verify",
] as const;

export type OnboardingStepKey = (typeof ONBOARDING_STEP_KEYS)[number];

export interface OnboardingState {
  dismissed: boolean;
  completed: string[];
  updated_at?: string;
}

interface StepItem {
  key: OnboardingStepKey;
  label: string;
  detail: string;
  optional?: boolean;
  autoDone: boolean;
  manualDone: boolean;
  done: boolean;
  action?: (isCurrent: boolean) => ReactNode;
}

export function GettingStarted({
  gates,
  nodes,
  addGate,
  addNode,
}: {
  gates: Gate[];
  nodes: NodeItem[];
  addGate: () => void;
  addNode: () => void;
}) {
  const client = useQueryClient();
  const [open, setOpen] = useState(true);
  const autoDismissSent = useRef(false);

  const onboarding = useQuery({
    queryKey: ["onboarding"],
    queryFn: () => api("/admin/onboarding") as Promise<OnboardingState>,
    staleTime: 30_000,
  });
  const logo = useLogo();
  const notify = useQuery({
    queryKey: ["notify-settings"],
    queryFn: () => api("/admin/settings/notify") as Promise<{ enabled?: boolean; token_set?: boolean }>,
  });
  const stats = useQuery({
    queryKey: ["link-stats", true, 0],
    queryFn: async () => ((await api("/admin/link-stats"))?.items ?? []) as LinkStats[],
  });
  const exits = useQuery({
    queryKey: ["exits-onboarding-check"],
    queryFn: async () => ((await api("/admin/exits"))?.items ?? []) as { id: number }[],
  });

  const { run, isBusy } = useRowAction<string>({ invalidate: [["onboarding"]] });

  const persisted = new Set(onboarding.data?.completed ?? []);
  const links = stats.data ?? [];
  const hasExitConfigured =
    nodes.some((n) => n.exit && n.exit.kind !== "freedom") || (exits.isSuccess && (exits.data?.length ?? 0) > 0);
  const hasTestedNode = nodes.some((n) => n.enabled && (n.test?.status === "passed" || n.role === "relay"));
  const hasAnyNode = nodes.length > 0;

  const autoChecks: Record<OnboardingStepKey, boolean> = {
    brand: !!logo.data?.configured,
    notify: !!(notify.data?.enabled && notify.data?.token_set),
    gate: gates.some((g) => g.status === "active"),
    node: hasTestedNode,
    routing: hasExitConfigured,
    user_link: stats.isSuccess && links.length > 0,
    import_verify: stats.isSuccess && links.some((l) => l.pulls_30d > 0),
  };

  const steps: StepItem[] = [
    {
      key: "brand",
      label: "站点品牌与外观",
      detail: "设置控制台与公开导入页的站点 Logo，形成统一品牌识别。",
      optional: true,
      autoDone: autoChecks.brand,
      manualDone: persisted.has("brand"),
      done: autoChecks.brand || persisted.has("brand"),
      action: () => (
        <Button size="xs" variant="outline" render={<Link to="/system?tab=site&setting=logo" />}>
          去设置标识
        </Button>
      ),
    },
    {
      key: "notify",
      label: "配置通知与提醒",
      detail: "开启 Telegram 通知，及时接收 VPS 离线、到期与用量提醒。",
      optional: true,
      autoDone: autoChecks.notify,
      manualDone: persisted.has("notify"),
      done: autoChecks.notify || persisted.has("notify"),
      action: () => (
        <Button size="xs" variant="outline" render={<Link to="/system?tab=notify&setting=notify" />}>
          配置通知
        </Button>
      ),
    },
    {
      key: "gate",
      label: "添加第一台 VPS",
      detail: "使用 SSH 一键安装或复制安装命令接入第一台执行端 VPS。",
      autoDone: autoChecks.gate,
      manualDone: persisted.has("gate"),
      done: autoChecks.gate || persisted.has("gate"),
      action: (isCurrent) => (
        <Button size="xs" variant={isCurrent ? "default" : "outline"} onClick={addGate}>
          添加 VPS
        </Button>
      ),
    },
    {
      key: "node",
      label: "添加并实测第一个节点",
      detail: hasAnyNode && !hasTestedNode
        ? "已创建节点，请前往节点详情完成一次实测以验证端口与链路可用（可选开启 CF 优选）。"
        : "确认公网地址并选择协议方案（VLESS/VMess/Trojan + WS/HTTPUpgrade/XHTTP/gRPC + TLS 可选开启 CF 优选）。",
      autoDone: autoChecks.node,
      manualDone: persisted.has("node"),
      done: autoChecks.node || persisted.has("node"),
      action: (isCurrent) =>
        hasAnyNode && !hasTestedNode ? (
          <Button size="xs" variant={isCurrent ? "default" : "outline"} render={<Link to="/gates?view=nodes" />}>
            去实测节点
          </Button>
        ) : (
          <Button size="xs" variant={isCurrent ? "default" : "outline"} onClick={addNode}>
            新建节点
          </Button>
        ),
    },
    {
      key: "routing",
      label: "配置落地与分流",
      detail: "按需添加落地代理、隐藏中转（Relay）或配置客户端分组与网站分流规则。",
      optional: true,
      autoDone: autoChecks.routing,
      manualDone: persisted.has("routing"),
      done: autoChecks.routing || persisted.has("routing"),
      action: () => (
        <Button size="xs" variant="outline" render={<Link to="/proxies" />}>
          配置落地代理
        </Button>
      ),
    },
    {
      key: "user_link",
      label: "创建第一个用户与订阅链接",
      detail: "在用户页分配授权范围与流量额度，或到订阅链接页取得专属订阅地址。",
      autoDone: autoChecks.user_link,
      manualDone: persisted.has("user_link"),
      done: autoChecks.user_link || persisted.has("user_link"),
      action: (isCurrent) => (
        <ActionGroup wrap={false}>
          <Button size="xs" variant={isCurrent ? "default" : "outline"} render={<Link to="/users" />}>
            管理用户
          </Button>
          <Button size="xs" variant="outline" render={<Link to="/links" />}>
            订阅链接
          </Button>
        </ActionGroup>
      ),
    },
    {
      key: "import_verify",
      label: "完成首次客户端导入与流量核对",
      detail: "将订阅地址导入客户端拉取配置并测试代理访问，确认拉取记录与流量统计正常。",
      autoDone: autoChecks.import_verify,
      manualDone: persisted.has("import_verify"),
      done: autoChecks.import_verify || persisted.has("import_verify"),
      action: (isCurrent) => (
        <Button size="xs" variant={isCurrent ? "default" : "outline"} render={<Link to="/links" />}>
          查看拉取与导入
        </Button>
      ),
    },
  ];

  const allDone = onboarding.isSuccess && steps.every((s) => s.done);

  useEffect(() => {
    if (!allDone || onboarding.data?.dismissed || autoDismissSent.current) return;
    autoDismissSent.current = true;
    void api("/admin/onboarding", "PUT", {
      dismissed: true,
      completed: [...ONBOARDING_STEP_KEYS],
    })
      .then(() => {
        client.setQueryData<OnboardingState>(["onboarding"], {
          dismissed: true,
          completed: [...ONBOARDING_STEP_KEYS],
        });
      })
      .catch(() => {
        autoDismissSent.current = false;
      });
  }, [allDone, onboarding.data?.dismissed, client]);

  if (onboarding.isPending) return null;

  if (onboarding.error) {
    return (
      <Notice tone="warn">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span>暂时无法读取首配上线清单进度：{onboarding.error instanceof Error ? onboarding.error.message : String(onboarding.error)}</span>
          <Button size="xs" variant="outline" onClick={() => void onboarding.refetch()}>
            重试
          </Button>
        </div>
      </Notice>
    );
  }

  if (onboarding.data?.dismissed || allDone) return null;

  const doneCount = steps.filter((s) => s.done).length;
  // 唯一主按钮始终指向第一个未完成的必做项，可选项不抢主按钮
  const firstRequiredIndex = steps.findIndex((s) => !s.done && !s.optional);
  const currentIndex = firstRequiredIndex >= 0 ? firstRequiredIndex : steps.findIndex((s) => !s.done);

  const saveOnboarding = (nextCompleted: string[], nextDismissed = false, key = "save", okMsg?: string) =>
    void run(
      key,
      async () => {
        const res = (await api("/admin/onboarding", "PUT", {
          dismissed: nextDismissed,
          completed: nextCompleted,
        })) as OnboardingState;
        client.setQueryData<OnboardingState>(["onboarding"], res ?? { dismissed: nextDismissed, completed: nextCompleted });
      },
      okMsg,
      { fail: "保存首配清单状态失败" },
    );

  const toggleManual = (stepKey: OnboardingStepKey, nextDone: boolean) => {
    const next = new Set(persisted);
    if (nextDone) next.add(stepKey);
    else next.delete(stepKey);
    saveOnboarding([...next], false, `step:${stepKey}`);
  };

  const dismissAll = () => {
    saveOnboarding([...persisted], true, "dismiss", "已隐藏首配清单，可随时通过页面教程继续指引");
  };

  return (
    <InsetGroup
      aria-label="管理员上线清单"
      title={`上线清单 · ${doneCount} / ${steps.length}`}
      description="按顺序完成首次搭建；已通过系统检查的项会自动打勾，可随时折叠或手动跳过可选项。"
      actions={
        <ActionGroup>
          <StartGuideButton />
          <Button size="sm" variant="ghost" disabled={isBusy()} busy={isBusy("dismiss")} onClick={dismissAll}>
            隐藏清单
          </Button>
        </ActionGroup>
      }
    >
      <Collapsible
        variant="section"
        open={open}
        onOpenChange={setOpen}
        title="清单详情"
        summary={currentIndex >= 0 ? `下一步：${steps[currentIndex].label}` : "全部已完成"}
      >
        <InsetRows as="ol">
          {steps.map((s, i) => {
            const isCurrent = i === currentIndex;
            const statusTone = s.done ? "ok" : isCurrent ? "info" : "off";
            return (
              <InsetRow
                as="li"
                key={s.key}
                aria-current={isCurrent ? "step" : undefined}
                className="flex flex-col items-stretch gap-[var(--weir-space-2)] sm:flex-row sm:items-center sm:justify-between sm:gap-[var(--weir-space-3)]"
              >
                <div className="flex min-w-0 flex-1 items-start gap-[var(--weir-space-2)]">
                  <span className="mt-[var(--weir-gap-5)] flex w-[37px] shrink-0 items-center justify-between gap-[var(--weir-gap-5)]">
                    <StatusLamp tone={statusTone} label={s.done ? "已完成" : isCurrent ? "当前步骤" : "待完成"} />
                    <span className="font-[family-name:var(--weir-mono)] text-meta text-[var(--weir-ink-3)] tabular-nums">
                      {i + 1}.
                    </span>
                  </span>
                  <div className="min-w-0 flex-1 stack-tight">
                    <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
                      <strong className={s.done ? "text-[var(--weir-ink-2)]" : "text-[var(--weir-ink)]"}>{s.label}</strong>
                      {s.optional && <Badge variant="tag">可选</Badge>}
                      {s.autoDone ? (
                        <Badge variant="soft" tone="ok">
                          自动核验已完成
                        </Badge>
                      ) : s.manualDone ? (
                        <Badge variant="soft" tone="neutral">
                          已跳过 / 手动标记
                        </Badge>
                      ) : null}
                    </div>
                    <small className="text-[var(--weir-ink-3)]">{s.detail}</small>
                  </div>
                </div>

                <ActionGroup align="end" className="shrink-0 flex-wrap pl-[45px] sm:pl-0">
                  {!s.autoDone && (
                    <Button
                      size="xs"
                      variant="ghost"
                      className="whitespace-nowrap"
                      disabled={isBusy()}
                      busy={isBusy(`step:${s.key}`)}
                      onClick={() => toggleManual(s.key, !s.manualDone)}
                    >
                      {s.manualDone ? "取消跳过" : s.optional ? "跳过" : "标记完成"}
                    </Button>
                  )}
                  {!s.done && s.action?.(isCurrent)}
                </ActionGroup>
              </InsetRow>
            );
          })}
        </InsetRows>
      </Collapsible>
    </InsetGroup>
  );
}

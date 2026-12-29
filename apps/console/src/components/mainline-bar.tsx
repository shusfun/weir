// 四步配置主线导览条：串联「VPS 与节点 → 落地代理 → 分组与分流 → 订阅链接」，与左侧导航保持一致。
// 上线清单完成（已隐藏、>=6/7 或全部必做项完成）后默认收成紧凑单行，可展开回完整版并记住用户选择。
import { Fragment, useState } from "react";
import { Link } from "react-router-dom";
import { Button } from "@weir/ui";
import { ChevronDown, ChevronRight, ChevronUp } from "lucide-react";
import { api } from "../api";
import {
  MAINLINE_EXPANDED_KEY,
  isMainlineCompactByDefault,
  resolveMainlineCompact,
  type OnboardingCompactInput,
} from "../lib/mainline-state";
import { useQuery } from "../lib/query";

export type MainlineStepKey = "gates" | "proxies" | "proxy" | "links";

const steps: readonly { key: MainlineStepKey; step: number; label: string; to: string; hint: string }[] = [
  { key: "gates", step: 1, label: "VPS 与节点", to: "/gates", hint: "接入服务器并创建入站节点" },
  { key: "proxies", step: 2, label: "落地代理", to: "/proxies", hint: "可选：保存家宽或外部纯净出口" },
  { key: "proxy", step: 3, label: "分组与分流", to: "/proxy", hint: "编排策略组、网站分流与链式线路" },
  { key: "links", step: 4, label: "订阅链接", to: "/links", hint: "复制链接或扫码一键导入客户端" },
];

function readSavedChoice(): "0" | "1" | null {
  try {
    const raw = localStorage.getItem(MAINLINE_EXPANDED_KEY);
    return raw === "0" || raw === "1" ? raw : null;
  } catch {
    return null;
  }
}

export function MainlineBar({ current }: { current: MainlineStepKey }) {
  const [savedChoice, setSavedChoice] = useState<"0" | "1" | null>(readSavedChoice);
  const onboarding = useQuery({
    queryKey: ["onboarding"],
    queryFn: () => api("/admin/onboarding") as Promise<OnboardingCompactInput>,
    staleTime: 30_000,
    retry: false,
  });
  const defaultCompact = isMainlineCompactByDefault(onboarding.data);
  const compact = resolveMainlineCompact(savedChoice, defaultCompact);
  const active = steps.find((s) => s.key === current);

  const toggleCompact = () => {
    const nextChoice: "0" | "1" = compact ? "1" : "0";
    setSavedChoice(nextChoice);
    try {
      localStorage.setItem(MAINLINE_EXPANDED_KEY, nextChoice);
    } catch {
      // 浏览器禁用存储时仅本次会话生效
    }
  };

  if (compact) {
    return (
      <nav
        aria-label="配置主线"
        data-compact="true"
        className="flex min-w-0 items-center justify-between gap-[var(--weir-gap-5)] rounded-[var(--weir-radius-13)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] px-[var(--weir-gap-9)] py-[var(--weir-gap-5)] [corner-shape:squircle]"
      >
        {active && (
          <span className="min-w-0 flex-1 truncate px-1 text-meta text-[var(--weir-ink-2)] sm:hidden" aria-current="step">
            当前第 <span className="font-mono tabular-nums text-[var(--weir-ink)]">{active.step}</span> / {steps.length} 步：<strong className="font-semibold text-[var(--weir-ink)]">{active.label}</strong>
          </span>
        )}
        <div className="flex min-w-0 flex-1 items-center gap-[var(--weir-gap-3)] overflow-x-auto [scrollbar-width:none] max-sm:hidden">
          {steps.map((s, idx) => {
            const isCurrent = s.key === current;
            return (
              <Fragment key={s.key}>
                {idx > 0 && <ChevronRight className="size-[13px] shrink-0 text-[var(--weir-ink-3)]" aria-hidden />}
                <Button
                  size="xs"
                  variant={isCurrent ? "secondary" : "ghost"}
                  className="shrink-0 whitespace-nowrap"
                  aria-current={isCurrent ? "step" : undefined}
                  title={s.hint}
                  render={<Link to={s.to} />}
                >
                  <span className="font-mono text-fine text-[var(--weir-ink-3)]">{s.step}.</span>
                  <span className={isCurrent ? "font-semibold text-[var(--weir-ink)]" : "text-[var(--weir-ink-2)]"}>{s.label}</span>
                </Button>
              </Fragment>
            );
          })}
        </div>
        <Button
          type="button"
          size="xs"
          variant="ghost"
          className="shrink-0 whitespace-nowrap text-[var(--weir-ink-3)]"
          aria-expanded={false}
          aria-label="展开配置主线说明"
          onClick={toggleCompact}
        >
          <span className="max-sm:hidden">展开</span>
          <ChevronDown className="size-[var(--weir-icon-sm)]" aria-hidden />
        </Button>
      </nav>
    );
  }

  return (
    <nav
      aria-label="配置主线"
      data-compact="false"
      className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)] rounded-[var(--weir-radius-17)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] px-[var(--weir-gap-13)] py-[var(--weir-gap-9)] [corner-shape:squircle]"
    >
      <div className="flex flex-wrap items-center gap-[var(--weir-gap-13)]">
        {steps.map((s, idx) => {
          const isCurrent = s.key === current;
          return (
            <Fragment key={s.key}>
              {idx > 0 && <ChevronRight className="size-[var(--weir-icon-sm)] text-[var(--weir-ink-3)] max-sm:hidden" aria-hidden />}
              <Button
                size="sm"
                variant={isCurrent ? "secondary" : "ghost"}
                aria-current={isCurrent ? "step" : undefined}
                title={s.hint}
                render={<Link to={s.to} />}
              >
                <span className="font-mono text-fine text-[var(--weir-ink-3)]">{s.step}.</span>
                <span>{s.label}</span>
              </Button>
            </Fragment>
          );
        })}
      </div>
      <div className="flex items-center gap-[var(--weir-gap-9)]">
        {active && <span className="text-meta text-[var(--weir-ink-3)]">{active.hint}</span>}
        <Button
          type="button"
          size="xs"
          variant="ghost"
          className="shrink-0 whitespace-nowrap text-[var(--weir-ink-3)]"
          aria-expanded={true}
          aria-label="收起配置主线"
          onClick={toggleCompact}
        >
          <span className="max-sm:hidden">收起</span>
          <ChevronUp className="size-[var(--weir-icon-sm)]" aria-hidden />
        </Button>
      </div>
    </nav>
  );
}

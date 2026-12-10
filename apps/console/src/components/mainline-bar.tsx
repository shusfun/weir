// 四步配置主线导览条：串联「VPS 与节点 ⇢ 落地代理（可选） ⇢ 分组与分流 ⇢ 订阅链接」，帮新手一眼看清全局关系。
import { Fragment } from "react";
import { Link } from "react-router-dom";
import { Button } from "@weir/ui";
import { ChevronRight } from "lucide-react";

export type MainlineStepKey = "gates" | "proxies" | "proxy" | "links";

const steps: readonly { key: MainlineStepKey; step: number; label: string; to: string; hint: string }[] = [
  { key: "gates", step: 1, label: "VPS 与节点", to: "/gates", hint: "接入服务器并创建入站节点" },
  { key: "proxies", step: 2, label: "落地代理", to: "/proxies", hint: "可选：保存家宽或外部纯净出口" },
  { key: "proxy", step: 3, label: "分组与分流", to: "/proxy", hint: "编排策略组、网站分流与链式线路" },
  { key: "links", step: 4, label: "订阅链接", to: "/links", hint: "复制链接或扫码一键导入客户端" },
];

export function MainlineBar({ current }: { current: MainlineStepKey }) {
  const active = steps.find((s) => s.key === current);
  return (
    <nav
      aria-label="配置主线"
      className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)] rounded-[var(--weir-radius-17)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] px-[var(--weir-gap-13)] py-[var(--weir-gap-9)] [corner-shape:squircle]"
    >
      <div className="flex flex-wrap items-center gap-[var(--weir-gap-5)]">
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
      {active && <span className="text-meta text-[var(--weir-ink-3)]">{active.hint}</span>}
    </nav>
  );
}

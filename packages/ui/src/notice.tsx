// Weir 提示条：页面 / 弹窗内常驻的说明、结果与错误。语义浅底加全周 1px 细描边（不用左侧色条）；info 只是说明，用中性浅灰底，不抢内容。
// tone=bad 默认 role="alert"（读屏立即播报）；其余语气不默认加 live region，需要时由调用方传 role="status"。
import { ComponentProps } from "react";
import { CircleAlertIcon, CircleCheckIcon, InfoIcon, SparklesIcon, TriangleAlertIcon } from "lucide-react";
import { cn } from "cn";

const tones = {
  info: "border-[var(--weir-line-soft)] bg-[var(--weir-fill-4)] text-[var(--weir-ink-2)]",
  ok: "border-[var(--weir-ok)] bg-[var(--weir-ok-soft)] text-[var(--weir-ok-ink)]",
  warn: "border-[var(--weir-warn)] bg-[var(--weir-warn-soft)] text-[var(--weir-warn-ink)]",
  bad: "border-[var(--weir-bad)] bg-[var(--weir-bad-soft)] text-[var(--weir-bad-ink)]",
  // 洞察：强调色浅底，不是告警。完整横幅用 InsightBanner。
  insight: "border-[var(--weir-accent)] bg-[var(--weir-accent-soft)] text-[var(--weir-accent-soft-ink)]",
} as const;

const toneIcons = {
  info: InfoIcon,
  ok: CircleCheckIcon,
  warn: TriangleAlertIcon,
  bad: CircleAlertIcon,
  insight: SparklesIcon,
} as const;

// 与 Notice 语义一致的装饰性小图标，供 Notice 标题行及字段级就近错误提示复用。
function NoticeIcon({ tone = "info", className }: { tone?: keyof typeof tones; className?: string }) {
  const Icon = toneIcons[tone];
  return <Icon aria-hidden="true" className={cn("size-[var(--weir-icon-sm)] shrink-0", className)} />;
}

function Notice({
  tone = "info",
  role,
  className,
  ...props
}: ComponentProps<"div"> & { tone?: keyof typeof tones }) {
  return (
    <div
      data-slot="notice"
      data-tone={tone}
      role={role ?? (tone === "bad" ? "alert" : undefined)}
      className={cn(
        "relative m-0 rounded-[var(--weir-radius)] border px-4 py-3 text-body wrap-anywhere",
        // 提示条里的段落、链接沿用提示条的文字色
        "[&_p]:m-0 [&_p]:text-inherit [&_a]:underline [&_a]:underline-offset-3",
        tones[tone],
        className,
      )}
      {...props}
    />
  );
}

export { Notice, NoticeIcon };

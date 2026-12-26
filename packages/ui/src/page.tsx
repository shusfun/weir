// Weir 页面骨架：页头、区块、五态页面状态、分页、骨架、键帽。
import { ComponentProps, ReactNode } from "react";
import { cn } from "cn";
import { AlertCircle, Inbox, LoaderCircle, Lock, CheckCircle2, ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "./button";

// 页头：标题、一句说明、右侧操作。高度全站一致：没有说明的页头也占标题加一行说明的高度，操作靠顶对齐。
// 控制台窄屏下标题由顶栏显示，这里只留给读屏（shell.css）。
function PageHeader({
  title,
  description,
  actions,
  eyebrow,
  className,
  size = "data",
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  /** 标题上方的小眉标题（稿子 .v-eye）：状态页写页面名，详情页写对象类型。 */
  eyebrow?: ReactNode;
  className?: string;
  /** data 是数据页和集合页小标题；hero 是状态页大字结论；detail 是详情页对象名。 */
  size?: "data" | "hero" | "detail";
}) {
  const titleClass = size === "hero" ? "text-hero font-bold tracking-[-0.035em]" : size === "detail" ? "text-detail font-bold tracking-[-0.03em]" : "text-title font-bold tracking-[-0.02em]";
  // 状态页大字结论下的说明用导语（稿子 .v-lead：15/25、次要文字色、限宽 521）；数据页是一行摘要
  const leadClass = size === "data" ? "mt-[5px] max-w-[80em] text-body text-[var(--weir-ink-2)]" : "mt-[13px] max-w-[521px] text-lead text-[var(--weir-ink-2)]";
  return (
    <header data-tour="page-header" data-slot="page-header" data-size={size} className={cn("flex min-h-[calc(var(--weir-leading-title)+var(--weir-space-1)+var(--weir-leading-body))] flex-wrap items-start justify-between gap-x-6 gap-y-3", className)}>
      {/* 标题区至少留 16em（容器更窄时取满宽）：放不下操作区时操作区整体换到下一行，标题不会被挤成一字一行 */}
      <div className="min-w-[min(100%,16em)] flex-1">
        {eyebrow && <div data-slot="page-eyebrow" className="mb-[var(--weir-gap-9)] text-fine font-bold tracking-[0.09em] text-[var(--weir-ink-3)]">{eyebrow}</div>}
        <h1 data-slot="page-title" className={cn("m-0 text-[var(--weir-ink)]", titleClass)}>{title}</h1>
        {description && <p className={cn("mb-0", leadClass)}>{description}</p>}
      </div>
      {actions && <div data-slot="page-actions" className="flex max-w-full flex-wrap items-center gap-2">{actions}</div>}
    </header>
  );
}

// 区块标题：卡片 / 分区顶部的标题 + 说明 + 右侧操作。size=sm 用于列表项、步骤卡片内的小标题行。
function SectionHeader({
  title,
  description,
  actions,
  level = "h2",
  size = "default",
  align = "center",
  flush = false,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  level?: "h2" | "h3";
  size?: "default" | "sm";
  // 说明较长、换行时让右侧操作顶部对齐
  align?: "center" | "start";
  // 去掉底部间距（标题行后紧跟紧凑内容）
  flush?: boolean;
  className?: string;
}) {
  const Heading = size === "sm" ? "strong" : level;
  return (
    <div
      data-slot="section-header"
      data-size={size}
      data-flush={flush ? "" : undefined}
      className={cn(
        "weir-section-header flex min-w-0 flex-wrap justify-between gap-x-3 gap-y-2",
        align === "start" ? "items-start" : "items-center",
        className,
      )}
    >
      <div className="min-w-[min(100%,201px)] flex-1">
        <Heading
          className={cn(
            "m-0 block min-w-0 wrap-anywhere text-[var(--weir-ink)] [&>svg]:mr-1.5 [&>svg]:inline [&>svg]:align-[-3px]",
            size === "sm" ? "text-body font-semibold" : "text-heading font-semibold tracking-[-0.015em]",
          )}
        >
          {title}
        </Heading>
        {description && <p className="mt-1 mb-0 text-meta text-[var(--weir-ink-3)]">{description}</p>}
      </div>
      {actions && (
        // max-w-full：操作较多时在标题下方另起一行并在卡片内换行，不会撑出卡片
        <div className="flex max-w-full min-w-0 shrink-0 flex-wrap items-center justify-end gap-2 [&>svg]:text-[var(--weir-ink-3)]">{actions}</div>
      )}
    </div>
  );
}

type StateKind = "loading" | "empty" | "error" | "success" | "forbidden";
const stateIcons = { loading: LoaderCircle, empty: Inbox, error: AlertCircle, success: CheckCircle2, forbidden: Lock };

// size=sm：卡片内的行内状态（无结果、无采样），横向排列、不占大块高度
function PageState({
  kind,
  title,
  detail,
  action,
  size = "default",
  className,
}: {
  kind: StateKind;
  title: ReactNode;
  detail?: ReactNode;
  action?: ReactNode;
  size?: "default" | "sm";
  className?: string;
}) {
  const Icon = stateIcons[kind];
  if (size === "sm")
    return (
      <div
        data-slot="page-state"
        data-kind={kind}
        role={kind === "error" || kind === "forbidden" ? "alert" : "status"}
        className={cn("flex items-center gap-3 py-4 text-body text-[var(--weir-ink-3)]", className)}
      >
        <Icon className={cn("size-4 shrink-0 text-[var(--weir-ink-3)]", kind === "loading" && "animate-spin motion-reduce:animate-none")} />
        <span className="min-w-0">
          {title}
          {detail && <span className="block text-meta">{detail}</span>}
        </span>
        {action}
      </div>
    );
  return (
    <div
      data-slot="page-state"
      data-kind={kind}
      role={kind === "error" || kind === "forbidden" ? "alert" : "status"}
      className={cn("flex min-h-52 flex-col items-center justify-center gap-3 px-6 py-8 text-center", className)}
    >
      <span className="weir-well grid size-12 place-items-center rounded-full text-[var(--weir-ink-3)] in-data-[kind=error]:text-[var(--weir-bad)] in-data-[kind=success]:text-[var(--weir-ok)]">
        <Icon className={cn("size-5", kind === "loading" && "animate-spin motion-reduce:animate-none")} />
      </span>
      <strong className="text-heading font-semibold text-[var(--weir-ink)]">{title}</strong>
      {detail && <p className="m-0 max-w-[48ch] text-meta text-[var(--weir-ink-3)]">{detail}</p>}
      {action}
    </div>
  );
}

// 分页：bar 作为卡片底栏（上方刻线、与卡片同内边距）；inline 放在卡片内容里，不加边线和水平内边距。
// busy 时禁用翻页并把总数显示为“…”，避免加载中误显示为未知。name 区分同页多个分页器（读屏地标）。
function Pager({
  page,
  pageSize,
  total,
  onPage,
  label = "条",
  busy = false,
  variant = "bar",
  name,
  className,
}: {
  page: number;
  pageSize: number;
  total: number | undefined;
  onPage: (page: number) => void;
  label?: string;
  busy?: boolean;
  variant?: "bar" | "inline";
  name?: string;
  className?: string;
}) {
  const pages = total === undefined ? undefined : Math.max(1, Math.ceil(total / pageSize));
  return (
    <nav
      aria-label={name ? name + "分页" : "分页"}
      className={cn(
        "flex items-center justify-between gap-3 text-meta text-[var(--weir-ink-3)]",
        variant === "bar" ? "border-t border-[var(--weir-line-soft)] px-4 py-2" : "pt-3",
        className,
      )}
    >
      <span className="weir-digits">
        {total === undefined ? (busy ? "共 … " + label : "总数未知") : `共 ${total} ${label}`} · 第 {page}
        {pages ? ` / ${pages}` : ""} 页
      </span>
      <span className="flex gap-2">
        <Button variant="outline" size="icon-sm" aria-label="上一页" disabled={busy || page <= 1} onClick={() => onPage(page - 1)}>
          <ChevronLeft />
        </Button>
        <Button
          variant="outline"
          size="icon-sm"
          aria-label="下一页"
          disabled={busy || pages === undefined || page >= pages}
          onClick={() => onPage(page + 1)}
        >
          <ChevronRight />
        </Button>
      </span>
    </nav>
  );
}

function Skeleton({ className, ...props }: ComponentProps<"div">) {
  return <div data-slot="skeleton" aria-hidden className={cn("weir-skeleton h-4", className)} {...props} />;
}

function Kbd({ className, ...props }: ComponentProps<"kbd">) {
  return <kbd data-slot="kbd" className={cn("weir-kbd", className)} {...props} />;
}

export { PageHeader, SectionHeader, PageState, Pager, Skeleton, Kbd };
export type { StateKind };

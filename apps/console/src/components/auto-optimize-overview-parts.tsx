// 首页「线路与自优化」区块与自优化记录页共用的徽章、提示、展开文本、目标链接、池健康行与最近记录列。
import { useEffect, useId, useRef, useState, type ReactElement } from "react";
import {
  Badge,
  Button,
  Card,
  CardContent,
  InsetRow,
  InsetRows,
  Tooltip,
} from "@weir/ui";
import type {
  AutoOptimizeRun,
  AutoOptimizeStep,
  PoolGroupCount,
} from "../lib/auto-optimize";
import {
  autoOptimizeMinGatesText,
  autoOptimizeModeDisplay,
  autoOptimizeStatusMeta,
  formatAutoOptimizeStepTitles,
  formatPoolCount,
  parseAutoOptimizeTarget,
  stepKindLabel,
  stepVerificationMeta,
} from "../lib/auto-optimize-format";
import { date } from "../lib/models";
import { ObjectLink } from "./object-link";

export const AUTO_OPTIMIZE_FOCUS_RING =
  "rounded-[var(--weir-radius-9)] focus-visible:outline-2 " +
  "focus-visible:outline-offset-2 focus-visible:outline-[var(--weir-accent)]";

// Tooltip 补充说明不覆盖可见文本：sr-only 描述放在触发器外部兄弟节点，经 aria-describedby 关联，避免读屏念两遍。
export function InfoTooltip({
  text,
  className = "",
  children,
}: {
  text?: string;
  className?: string;
  children: ReactElement;
}) {
  const descId = useId();
  const content = text?.trim();
  if (!content) return children;
  return (
    <>
      <Tooltip content={content} side="top">
        <span
          aria-describedby={descId}
          className={`inline-flex ${AUTO_OPTIMIZE_FOCUS_RING} ${className}`.trim()}
          tabIndex={0}
        >
          {children}
        </span>
      </Tooltip>
      <span id={descId} className="sr-only">
        {content}
      </span>
    </>
  );
}

function estimateVisualWidth(text: string): number {
  let width = 0;
  for (const ch of text) {
    width += ch.charCodeAt(0) > 127 ? 2 : 1;
  }
  return width;
}

// 截断文本触屏/键盘可达展开：默认最多两行，不依赖 title 悬停提示；随文本与容器宽度双向同步。
export function ExpandableReasonText({
  text,
  className = "",
}: {
  text: string;
  className?: string;
}) {
  const textId = useId();
  const textRef = useRef<HTMLSpanElement | null>(null);
  const [prevText, setPrevText] = useState(text);
  const [expanded, setExpanded] = useState(false);
  const [canExpand, setCanExpand] = useState(() => estimateVisualWidth(text) >= 40);

  if (prevText !== text) {
    setPrevText(text);
    if (expanded) setExpanded(false);
  }

  useEffect(() => {
    if (expanded) return;
    const el = textRef.current;
    if (!el) return;
    const measure = () => {
      if (el.clientHeight > 0 || el.scrollHeight > 0) {
        setCanExpand(el.scrollHeight > el.clientHeight + 1);
      } else {
        setCanExpand(estimateVisualWidth(text) >= 40);
      }
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [text, expanded]);

  return (
    <span className="inline-flex min-w-0 max-w-full flex-wrap items-start gap-x-2 gap-y-1">
      <span
        id={textId}
        ref={textRef}
        className={`min-w-0 break-words ${expanded ? "" : "line-clamp-2"} ${className}`.trim()}
      >
        {text}
      </span>
      {canExpand && (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="h-auto shrink-0 px-0 whitespace-nowrap text-[var(--weir-accent-text)]"
          aria-expanded={expanded}
          aria-controls={textId}
          onClick={() => setExpanded((v) => !v)}
        >
          {expanded ? "收起" : "展开"}
        </Button>
      )}
    </span>
  );
}

export function AutoOptimizeTarget({ target }: { target?: string | null }) {
  const parsed = parseAutoOptimizeTarget(target);
  if (parsed.kind === "object") {
    return <ObjectLink to={parsed.ref} className="min-w-0 truncate" />;
  }
  return <span className="min-w-0 break-all">{parsed.text}</span>;
}

export function AutoOptimizeStatusBadge({
  status,
}: {
  status?: string | null;
}) {
  const meta = autoOptimizeStatusMeta(status);
  return (
    <Badge
      variant="soft"
      tone={meta.tone}
      className="shrink-0 whitespace-nowrap"
    >
      {meta.label}
    </Badge>
  );
}

export function AutoOptimizeModeBadge({ mode }: { mode?: string | null }) {
  const display = autoOptimizeModeDisplay(mode);
  return (
    <Badge
      variant="soft"
      tone={display.tone}
      className="shrink-0 whitespace-nowrap"
    >
      {display.label}
    </Badge>
  );
}

export function AutoOptimizeStepBadge({ step }: { step: AutoOptimizeStep }) {
  const meta = stepVerificationMeta(step);
  const badge = (
    <Badge
      variant="soft"
      tone={meta.tone}
      className="shrink-0 whitespace-nowrap"
    >
      {meta.label}
    </Badge>
  );
  if (!meta.tooltip) {
    return badge;
  }
  return (
    <InfoTooltip text={meta.tooltip} className="shrink-0">
      {badge}
    </InfoTooltip>
  );
}

export function AutoOptimizeStepList({
  steps,
}: {
  steps?: readonly AutoOptimizeStep[] | null;
}) {
  if (!Array.isArray(steps) || steps.length === 0) {
    return (
      <span className="min-w-0 break-words">
        {formatAutoOptimizeStepTitles(steps)}
      </span>
    );
  }
  return (
    <span className="inline-flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
      {steps.map((step, idx) => (
        <span
          key={`${step.action}-${idx}`}
          className="inline-flex min-w-0 flex-wrap items-center gap-1.5"
        >
          <span className="min-w-0 break-words">
            {stepKindLabel(step)}
          </span>
          <AutoOptimizeStepBadge step={step} />
        </span>
      ))}
    </span>
  );
}

export function PoolHealthRow({
  pool,
  fallbackMinGates,
}: {
  pool: PoolGroupCount;
  fallbackMinGates: number | null;
}) {
  const minText = autoOptimizeMinGatesText(
    pool.min_independent_gates,
    fallbackMinGates,
  );
  return (
    <InsetRow
      as="li"
      className="flex min-w-0 flex-wrap items-center justify-between gap-2"
    >
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
        <strong className="min-w-0 truncate text-body font-medium text-[var(--weir-ink)]">
          {pool.name || "未知池"}
        </strong>
        {pool.single_point && (
          <Badge
            variant="soft"
            tone="bad"
            className="shrink-0 whitespace-nowrap"
          >
            单点
          </Badge>
        )}
        {pool.low_redundancy && (
          <Badge
            variant="soft"
            tone="warn"
            className="shrink-0 whitespace-nowrap"
          >
            低于 {minText} 台
          </Badge>
        )}
      </div>
      <div
        className={
          "flex shrink-0 flex-wrap items-center gap-x-3 gap-y-0.5 " +
          "text-meta tabular-nums text-[var(--weir-ink-2)]"
        }
      >
        <span>
          合格 {formatPoolCount(pool.eligible_gates)} / 候选{" "}
          {formatPoolCount(pool.candidate_gates)} 台
        </span>
        <span className="text-[var(--weir-ink-3)]">
          线路 {formatPoolCount(pool.eligible_lines)} 条
        </span>
      </div>
    </InsetRow>
  );
}

export function RecentRunColumn({
  title,
  runs,
  error,
  showVerification = false,
}: {
  title: string;
  runs: AutoOptimizeRun[] | null | undefined;
  error?: string;
  showVerification?: boolean;
}) {
  const list = Array.isArray(runs) ? runs.slice(0, 5) : [];
  return (
    <div className="stack content-start min-w-0 gap-2">
      <h3 className="m-0 text-meta font-semibold text-[var(--weir-ink-2)]">
        {title}
      </h3>
      {runs == null ? (
        <p className="m-0 text-meta text-[var(--weir-ink-3)]">
          未知{error ? <span className="ml-1.5">（{error}）</span> : null}
        </p>
      ) : list.length === 0 ? (
        <p className="m-0 text-meta text-[var(--weir-ink-3)]">暂无</p>
      ) : (
        <Card variant="inset" className="overflow-hidden">
          <CardContent>
            <InsetRows as="ul">
              {list.map((run) => (
                <InsetRow as="li" key={run.id} className="grid min-w-0 gap-1">
                  <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                    <div
                      className={
                        "flex min-w-0 flex-1 items-center gap-2 " +
                        "text-body font-medium text-[var(--weir-ink)]"
                      }
                    >
                      <AutoOptimizeTarget target={run.target} />
                    </div>
                    <AutoOptimizeStatusBadge status={run.status} />
                  </div>
                  <div
                    className={
                      "flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 " +
                      "text-meta text-[var(--weir-ink-3)]"
                    }
                  >
                    <span className="tabular-nums">{date(run.created_at)}</span>
                    <span aria-hidden>·</span>
                    {showVerification ? (
                      <span className="inline-flex min-w-0 flex-wrap items-center text-[var(--weir-ink-2)]">
                        <AutoOptimizeStepList steps={run.steps} />
                      </span>
                    ) : (
                      <span className="min-w-0 break-words text-[var(--weir-ink-2)]">
                        {formatAutoOptimizeStepTitles(run.steps)}
                      </span>
                    )}
                  </div>
                </InsetRow>
              ))}
            </InsetRows>
          </CardContent>
        </Card>
      )}
    </div>
  );
}

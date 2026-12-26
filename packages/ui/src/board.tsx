// 画板反复出现的形态。页面只传入真实数据；数量、地址、版本缺失显示「未知」，不补示例。
import { useEffect, useState, type CSSProperties, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { Check, X } from "lucide-react";
import { cn } from "cn";
import { CopyButton } from "./copy-button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "./dialog";
import { Sheet, SheetContent } from "./overlay";
import { PrivacyEyeIcon } from "./privacy-icon";
import { useMotionTier } from "./motion-tier";

type FlowStatus = "complete" | "current" | "upcoming" | "fail" | "unknown";

function FlowBoard({
  label,
  steps,
  className,
}: {
  label: string;
  steps: { label: string; value?: ReactNode | null; caption?: ReactNode; status?: FlowStatus }[];
  className?: string;
}) {
  return (
    <ol data-slot="flow-board" className={cn("weir-flow", className)} aria-label={label} style={{ "--weir-flow-n": String(steps.length) } as CSSProperties}>
      {steps.map((step, index) => {
        const status = step.status ?? "unknown";
        const mark = status === "complete" ? <Check aria-hidden /> : status === "fail" ? <X aria-hidden /> : status === "unknown" ? "?" : index + 1;
        return (
          <li key={step.label} data-status={status}>
            <b>{mark}</b>
            <span className="weir-flow-label">{step.label}</span>
            <span className="weir-flow-value">{step.value == null || step.value === "" ? "未知" : step.value}</span>
            {step.caption && <small>{step.caption}</small>}
          </li>
        );
      })}
    </ol>
  );
}

// 流水线（设计稿 CSources）：每一步一张小卡，写数量和说明，底下一个点代表一个对象（最多 41 个）；数量缺失写未知。可传 onSelect 点击切换对应分区。
type PipelineStatus = "ok" | "warn" | "bad" | "running" | "unknown";
type PipelineStep = {
  name: string;
  value: number | null | undefined;
  note?: ReactNode;
  status?: PipelineStatus;
  active?: boolean;
  onSelect?: () => void;
};

function PipelineBoard({ label, steps, className }: { label: string; steps: PipelineStep[]; className?: string }) {
  return (
    <ol data-slot="pipeline-board" className={cn("weir-pipeline", className)} aria-label={label}>
      {steps.map((step, i) => {
        const known = typeof step.value === "number" && Number.isFinite(step.value);
        const dots = known ? Math.min(41, step.value as number) : 0;
        const lampTone = step.status === "running" ? "info" : step.status;
        const inner = (
          <>
            <span className="weir-pipeline-head">
              <small>{i + 1}</small>
              {lampTone && (
                <span className="weir-lamp" data-size="sm" data-tone={lampTone} aria-hidden />
              )}
            </span>
            <b>{step.name}</b>
            <strong>{known ? step.value : "未知"}</strong>
            {step.note && <small className="weir-pipeline-note">{step.note}</small>}
            <span className="weir-pipeline-dots" aria-hidden>
              {Array.from({ length: 41 }, (_, k) => <i key={k} data-on={k < dots ? "" : undefined} />)}
            </span>
          </>
        );
        return (
          <li key={step.name} data-active={step.active ? "" : undefined} data-status={step.status}>
            {step.onSelect ? <button type="button" className="weir-pipeline-btn weir-press" aria-current={step.active ? "step" : undefined} onClick={step.onSelect}>{inner}</button> : inner}
          </li>
        );
      })}
    </ol>
  );
}

function LaneMap({
  label,
  lanes,
  empty = "还没有启用的分流规则",
  selectedId,
  onSelect,
  className,
}: {
  label: string;
  lanes: { id: string; from: string; to: string }[];
  empty?: ReactNode;
  selectedId?: string | null;
  onSelect?: (id: string) => void;
  className?: string;
}) {
  if (!lanes.length) {
    return <p data-slot="lane-map" className={cn("m-0 text-body text-[var(--weir-ink-3)]", className)}>{empty}</p>;
  }
  const froms = [...new Set(lanes.map((lane) => lane.from))];
  const tos = [...new Set(lanes.map((lane) => lane.to))];
  const rows = Math.max(froms.length, tos.length, 1);
  const rowHeight = 37;
  const height = rows * rowHeight;
  const y = (index: number, count: number) => ((index + 0.5) / count) * height;
  const fromY = new Map(froms.map((name, index) => [name, y(index, froms.length)]));
  const toY = new Map(tos.map((name, index) => [name, y(index, tos.length)]));
  const lanesByFrom = new Map<string, string[]>();
  const lanesByTo = new Map<string, string[]>();
  for (const lane of lanes) {
    const f = lanesByFrom.get(lane.from) ?? [];
    f.push(lane.id);
    lanesByFrom.set(lane.from, f);
    const t = lanesByTo.get(lane.to) ?? [];
    t.push(lane.id);
    lanesByTo.set(lane.to, t);
  }
  const hasSelection = selectedId != null && selectedId !== "";
  const isLabelSelected = (ids: string[] | undefined) => hasSelection && Boolean(ids?.includes(selectedId!));
  return (
    <div
      data-slot="lane-map"
      data-has-selection={hasSelection ? "" : undefined}
      className={cn("weir-lanes", className)}
      role={onSelect ? "group" : "img"}
      aria-label={label}
      style={{ "--weir-lanes-h": `${height}px` } as CSSProperties}
    >
      <div className="weir-lanes-col weir-lanes-from" style={{ gridTemplateRows: `repeat(${froms.length}, minmax(0, 1fr))` }}>
        {froms.map((name) => {
          const ids = lanesByFrom.get(name);
          const selected = isLabelSelected(ids);
          const targetId = ids?.length === 1 ? ids[0] : undefined;
          return (
            <span
              key={name}
              className="weir-lane-label"
              data-selected={selected ? "" : undefined}
              data-clickable={onSelect && targetId ? "" : undefined}
              title={name}
              onClick={onSelect && targetId ? () => onSelect(targetId) : undefined}
            >
              {name}
            </span>
          );
        })}
      </div>
      <div className="weir-lanes-tracks">
        <svg viewBox={`0 0 200 ${height}`} preserveAspectRatio="none" aria-hidden={onSelect ? undefined : true}>
          {lanes.map((lane) => {
            const y1 = fromY.get(lane.from) ?? 0;
            const y2 = toY.get(lane.to) ?? 0;
            const d = `M 0 ${y1} C 85 ${y1}, 115 ${y2}, 200 ${y2}`;
            const selected = hasSelection && selectedId === lane.id;
            if (!onSelect) {
              return (
                <path
                  key={lane.id}
                  d={d}
                  className="weir-lane-line"
                  data-selected={selected ? "" : undefined}
                  fill="none"
                  stroke="var(--weir-accent)"
                  strokeWidth="1.5"
                  vectorEffect="non-scaling-stroke"
                />
              );
            }
            return (
              <g
                key={lane.id}
                className="weir-lane"
                data-selected={selected ? "" : undefined}
                role="button"
                tabIndex={0}
                aria-label={`${lane.from} → ${lane.to}`}
                aria-pressed={selected}
                onClick={() => onSelect(lane.id)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    onSelect(lane.id);
                  }
                }}
              >
                <path d={d} className="weir-lane-hit" fill="none" stroke="transparent" strokeWidth="13" vectorEffect="non-scaling-stroke" />
                <path d={d} className="weir-lane-line" fill="none" stroke="var(--weir-accent)" strokeWidth={selected ? "2.5" : "1.5"} vectorEffect="non-scaling-stroke" />
              </g>
            );
          })}
        </svg>
      </div>
      <div className="weir-lanes-col weir-lanes-to" style={{ gridTemplateRows: `repeat(${tos.length}, minmax(0, 1fr))` }}>
        {tos.map((name) => {
          const ids = lanesByTo.get(name);
          const selected = isLabelSelected(ids);
          const targetId = ids?.length === 1 ? ids[0] : undefined;
          return (
            <span
              key={name}
              className="weir-lane-label"
              data-selected={selected ? "" : undefined}
              data-clickable={onSelect && targetId ? "" : undefined}
              title={name}
              onClick={onSelect && targetId ? () => onSelect(targetId) : undefined}
            >
              {name}
            </span>
          );
        })}
      </div>
    </div>
  );
}

// 订阅链接票据（设计稿 CLinks）：左边是名称、最近拉取时间、地址、21 天拉取条；右边是撕口存根，放二维码和复制。
// days 是近 21 天每天的拉取结果（从旧到新）；缺失时整排画成未知，不画成没拉过。
type TicketDay = "ok" | "warn" | "none" | "unknown";

const ticketDayLabel: Record<TicketDay, string> = {
  ok: "正常",
  warn: "有异常",
  none: "无拉取",
  unknown: "未知",
};

type TicketProps = {
  name: ReactNode;
  meta?: ReactNode;
  url?: string | null;
  qr?: ReactNode;
  /** 点击二维码放大弹窗标题；默认「扫码导入」 */
  qrZoomTitle?: ReactNode;
  /** 隐私遮罩；传入 true 显示默认遮罩，或传入自定义节点；点击后揭开二维码 */
  qrMask?: ReactNode;
  /** 禁用态视觉样式 */
  disabled?: boolean;
  /** 右上角最近一次拉取的时间 */
  last?: ReactNode;
  tone?: "ok" | "warn" | "bad" | "unknown";
  days?: TicketDay[] | null;
  note?: ReactNode;
  actions?: ReactNode;
  /** 可选紧凑分享/导出工具区扩展插槽 */
  tools?: ReactNode;
  /** 存根里二维码下方的按钮（默认复制；传 urlAction 时自动隐藏避免重复，也可显式传 null 或自定义节点） */
  stub?: ReactNode;
  /** 紧挨订阅地址右侧的操作按钮（如复制按钮） */
  urlAction?: ReactNode;
  /** 底部扩展区（如凭据折叠明细） */
  footer?: ReactNode;
  className?: string;
};

function Ticket({
  name,
  meta,
  url,
  qr,
  qrZoomTitle,
  qrMask,
  disabled,
  last,
  tone = "unknown",
  days,
  note = "最近 21 天的拉取",
  actions,
  tools,
  stub,
  urlAction,
  footer,
  className,
}: TicketProps) {
  const tier = useMotionTier();
  const [zoomOpen, setZoomOpen] = useState(false);
  const [revealed, setRevealed] = useState(false);
  const hasMask = Boolean(qrMask);
  const tiltEnabled = tier === "full" && !disabled;

  useEffect(() => {
    if (!hasMask) setRevealed(false);
  }, [hasMask]);

  useEffect(() => {
    if (disabled || !qr) setZoomOpen(false);
  }, [disabled, qr]);

  const masked = hasMask && !revealed;

  const onPointerMove = (e: ReactPointerEvent<HTMLElement>) => {
    if (!tiltEnabled) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const rx = (e.clientX - rect.left) / Math.max(1, rect.width);
    const ry = (e.clientY - rect.top) / Math.max(1, rect.height);
    e.currentTarget.style.setProperty("--ticket-px", ((rx - 0.5) * 2).toFixed(3));
    e.currentTarget.style.setProperty("--ticket-py", ((ry - 0.5) * 2).toFixed(3));
    e.currentTarget.style.setProperty("--ticket-mx", `${(rx * 100).toFixed(1)}%`);
    e.currentTarget.style.setProperty("--ticket-my", `${(ry * 100).toFixed(1)}%`);
  };

  const onPointerLeave = (e: ReactPointerEvent<HTMLElement>) => {
    if (!tiltEnabled) return;
    e.currentTarget.style.setProperty("--ticket-px", "0");
    e.currentTarget.style.setProperty("--ticket-py", "0");
  };

  return (
    <article
      data-slot="ticket"
      data-disabled={disabled || undefined}
      aria-disabled={disabled || undefined}
      onPointerMove={tiltEnabled ? onPointerMove : undefined}
      onPointerLeave={tiltEnabled ? onPointerLeave : undefined}
      className={cn("weir-ticket", className)}
    >
      {tiltEnabled && <span aria-hidden className="weir-ticket-sheen" />}
      <div className="weir-ticket-body">
        <div className="weir-ticket-main">
          <div className="flex items-center justify-between gap-[var(--weir-gap-9)]">
            <b className="truncate text-headline">{name}</b>
            <span className="flex shrink-0 items-center gap-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-3)]">
              <span className="weir-lamp" data-size="sm" data-tone={tone} />
              {last ?? "未拉取"}
            </span>
          </div>
          {meta && <div className="mt-[var(--weir-gap-3)] truncate text-fine text-[var(--weir-ink-3)]">{meta}</div>}
          <div className="weir-ticket-url-row">
            <div className="weir-ticket-url">{url ?? "地址未知"}</div>
            {urlAction && <div className="weir-ticket-url-action">{urlAction}</div>}
          </div>
          {(() => {
            const normalizedDays: TicketDay[] = Array.from({ length: 21 }, (_, k) => {
              const d = days?.[k];
              return d === "ok" || d === "warn" || d === "none" ? d : "unknown";
            });
            const counts = { ok: 0, warn: 0, none: 0, unknown: 0 };
            for (const d of normalizedDays) counts[d] += 1;
            const aria =
              counts.unknown === 21
                ? "最近 21 天的拉取：未知"
                : `最近 21 天的拉取：正常 ${counts.ok} 天，有异常 ${counts.warn} 天，无拉取 ${counts.none} 天，未知 ${counts.unknown} 天`;
            return (
              <div className="weir-ticket-days" role="img" aria-label={aria} title={aria}>
                {normalizedDays.map((d, k) => <i key={k} data-day={d} title={`第 ${k + 1} 天 · ${ticketDayLabel[d]}`} />)}
              </div>
            );
          })()}
          {note && <div className="mt-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-3)]">{note}</div>}
          {tools && <div className="weir-ticket-tools">{tools}</div>}
          {actions && <div className="weir-ticket-actions">{actions}</div>}
        </div>
        <div className="weir-ticket-stub">
          {qr ? (
            <button
              type="button"
              className="weir-ticket-qr weir-press"
              disabled={disabled}
              aria-label={masked ? "显示二维码" : "放大二维码"}
              onClick={() => {
                if (masked) {
                  setRevealed(true);
                } else {
                  setZoomOpen(true);
                }
              }}
            >
              <span className="weir-ticket-qr-code" data-masked={masked || undefined} aria-hidden={masked || undefined}>
                {qr}
              </span>
              {masked && (
                <span className="weir-ticket-qr-mask">
                  {qrMask === true ? (
                    <span className="weir-ticket-qr-mask-default">
                      <PrivacyEyeIcon masked />
                      <span>点击查看</span>
                    </span>
                  ) : (
                    qrMask
                  )}
                </span>
              )}
            </button>
          ) : (
            <span className="text-fine text-[var(--weir-ink-3)]">已停用</span>
          )}
          {stub !== undefined ? stub : (!urlAction && url && <CopyButton value={url} size="sm">复制</CopyButton>)}
        </div>
      </div>
      {footer && <div className="weir-ticket-footer">{footer}</div>}
      {qr && (
        <Dialog open={zoomOpen} onOpenChange={setZoomOpen}>
          <DialogContent size="sm">
            <DialogHeader>
              <DialogTitle>{qrZoomTitle ?? "扫码导入"}</DialogTitle>
              {name && <DialogDescription>{name}</DialogDescription>}
            </DialogHeader>
            <div className="weir-ticket-qr-zoom">{qr}</div>
          </DialogContent>
        </Dialog>
      )}
    </article>
  );
}

function PhoneFrame({
  title,
  src,
  fallback,
  device = "phone",
  className,
}: {
  title: string;
  src?: string | null;
  fallback?: ReactNode;
  device?: "phone" | "desktop";
  className?: string;
}) {
  return (
    <div data-slot="phone-frame" data-device={device} className={cn("weir-phone", className)}>
      {src ? <iframe title={title} src={src} /> : <div className="weir-phone-fallback">{fallback ?? <p>还没有可预览的内容</p>}</div>}
    </div>
  );
}

function ChoiceBoard({
  label,
  children,
  className,
}: {
  label: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div data-slot="choice-board" role="group" aria-label={label} className={cn("weir-choice-board", className)}>
      {children}
    </div>
  );
}

function ThemeSwatch({ preview }: { preview: "light" | "dark" | "system" }) {
  return <span className="weir-theme-swatch" data-preview={preview} aria-hidden />;
}

function BulkBar({
  count,
  unit = "人",
  label,
  children,
  className,
}: {
  count: number;
  unit?: string;
  label?: ReactNode;
  children?: ReactNode;
  className?: string;
}) {
  if (!count) return null;
  return (
    <div data-slot="bulk-bar" className={cn("weir-bulk", className)} role="status">
      <span>{label ?? `已选 ${count} ${unit}`}</span>
      <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">{children}</div>
    </div>
  );
}

function VersionCell({ version, upgrade }: { version?: string | null; /** 可升级到的版本：显示「当前 → 新」并标黄 */ upgrade?: string | null }) {
  const text = version == null ? "未知" : version === "" ? "未使用" : upgrade ? `${version} → ${upgrade}` : version;
  return <span data-slot="version-cell" className="weir-ver" data-empty={version ? undefined : true} data-old={version && upgrade ? true : undefined}>{text}</span>;
}

function TraceSheet({
  open,
  onOpenChange,
  title = "这次为什么断了",
  description,
  footer,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title?: ReactNode;
  description?: ReactNode;
  footer?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" title={title} description={description} footer={footer}>
        {children}
      </SheetContent>
    </Sheet>
  );
}

function DraftRecheck({
  blocked,
  title = "执行前被拦下",
  detail = "复判结果未知，没有执行。",
  action,
  className,
}: {
  blocked: boolean;
  title?: ReactNode;
  detail?: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  if (!blocked) return null;
  return (
    <section data-slot="draft-recheck" className={cn("weir-recheck", className)} role="status">
      <strong>{title}</strong>
      <p>{detail}</p>
      {action}
    </section>
  );
}

export { BulkBar, ChoiceBoard, DraftRecheck, FlowBoard, LaneMap, PipelineBoard, PhoneFrame, ThemeSwatch, Ticket, TraceSheet, VersionCell };
export type { PipelineStatus, PipelineStep, TicketDay, TicketProps };

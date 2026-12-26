// dsh 外框：标题栏可拖、八边/角可改大小、双击最大化、可缩成胶囊或软隐藏。
// 缩小或软隐藏期间仅通过 hidden 隐藏而不卸载 children（iframe 保活）；拖动/缩放期间覆盖遮罩防止 iframe 吞事件。
// 窄屏（<=640px）自动切为底部面板。内容区只放 dsh 自己的界面，不设模态焦点圈，页面操作仍可用。
import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { Maximize2, Minimize2, Minus, X } from "lucide-react";
import { cn } from "cn";
import { Button } from "./button";
import { Meter } from "./readout";
import { StatusLamp } from "./lamp";
import { Step, Steps } from "./display";

type DshStep = { label: string; status: "done" | "current" | "upcoming"; caption?: ReactNode };

type DshGeometry = { x: number; y: number; w: number; h: number; max?: boolean };

type DshEdge = "n" | "s" | "e" | "w" | "ne" | "nw" | "se" | "sw";
const DSH_EDGES: DshEdge[] = ["n", "s", "e", "w", "ne", "nw", "se", "sw"];
const DSH_EDGE_LABELS: Record<DshEdge, string> = {
  n: "上边",
  s: "下边",
  e: "右边",
  w: "左边",
  ne: "右上角",
  nw: "左上角",
  se: "右下角",
  sw: "左下角",
};

const VIEW_PAD = 9;
const TITLE_SAFE_H = 49;

function clampDshGeometry(g: DshGeometry, minW: number, minH: number): DshGeometry {
  if (typeof window === "undefined") return g;
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const maxW = Math.max(121, vw - VIEW_PAD * 2);
  const maxH = Math.max(121, vh - VIEW_PAD * 2);
  const w = Math.max(Math.min(minW, maxW), Math.min(g.w, maxW));
  const h = Math.max(Math.min(minH, maxH), Math.min(g.h, maxH));
  const x = Math.max(VIEW_PAD, Math.min(g.x, vw - w - VIEW_PAD));
  const y = Math.max(VIEW_PAD, Math.min(g.y, Math.max(VIEW_PAD, vh - TITLE_SAFE_H)));
  return { ...g, x, y, w, h };
}

function resizeDshGeometry(start: DshGeometry, edge: DshEdge, dx: number, dy: number, minW: number, minH: number): DshGeometry {
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  let { x, y, w, h } = start;
  if (edge.includes("e")) w = Math.max(minW, Math.min(start.w + dx, vw - start.x - VIEW_PAD));
  if (edge.includes("s")) h = Math.max(minH, Math.min(start.h + dy, vh - start.y - VIEW_PAD));
  if (edge.includes("w")) {
    x = Math.max(VIEW_PAD, Math.min(start.x + dx, start.x + start.w - minW));
    w = start.w + start.x - x;
  }
  if (edge.includes("n")) {
    y = Math.max(VIEW_PAD, Math.min(start.y + dy, start.y + start.h - minH));
    h = start.h + start.y - y;
  }
  return { ...start, x, y, w, h };
}

function defaultDshGeometry(minW: number, minH: number): DshGeometry {
  if (typeof window === "undefined") return { x: 161, y: 41, w: 521, h: 641 };
  const w = Math.min(521, window.innerWidth - 35);
  const h = Math.min(641, window.innerHeight - 59);
  return clampDshGeometry(
    { x: window.innerWidth - w - 17, y: 41, w, h },
    minW,
    minH,
  );
}

function useNarrowDsh() {
  const query = "(max-width: 640px)";
  const [narrow, setNarrow] = useState(() => (typeof window !== "undefined" ? window.matchMedia(query).matches : false));
  useEffect(() => {
    if (typeof window === "undefined") return;
    const m = window.matchMedia(query);
    const on = () => setNarrow(m.matches);
    on();
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return narrow;
}

type DshFrameProps = {
  title?: ReactNode;
  ariaLabel?: string;
  pageLabel?: ReactNode | null;
  /** 琥珀底密钥提示条；传 null 或空串可隐藏 */
  notice?: ReactNode | null;
  /** 标题栏下方可选动态提示条 */
  hint?: ReactNode;
  /** 标题栏下方可选帮助面板（如 Key 填写说明） */
  helpPanel?: ReactNode;
  /** 标题栏右侧自定义操作（放在缩小/最大化/关闭之前） */
  headerActions?: ReactNode;
  /** 缩小胶囊文案，默认「{title} · 已缩小 · {drafts}」 */
  capsuleLabel?: ReactNode;
  ready?: boolean;
  steps?: DshStep[];
  progress?: number | null;
  draftCount?: number | null;
  /** false 时通过 hidden 软隐藏窗口而不卸载 children（保活 iframe） */
  open?: boolean;
  collapsed?: boolean;
  onCollapsedChange?: (next: boolean) => void;
  onClose?: () => void;
  geometry?: DshGeometry;
  defaultGeometry?: DshGeometry;
  onGeometryChange?: (next: DshGeometry) => void;
  minWidth?: number;
  minHeight?: number;
  children?: ReactNode;
  className?: string;
};

function DshFrame({
  title = "dsh",
  ariaLabel,
  pageLabel,
  notice = "密码、UUID、令牌不要贴进对话，到 Weir 的确认窗里填。",
  hint,
  helpPanel,
  headerActions,
  capsuleLabel,
  ready = true,
  steps,
  progress,
  draftCount,
  open = true,
  collapsed,
  onCollapsedChange,
  onClose,
  geometry,
  defaultGeometry,
  onGeometryChange,
  minWidth = 360,
  minHeight = 320,
  children,
  className,
}: DshFrameProps) {
  const narrow = useNarrowDsh();
  const [innerCollapsed, setInnerCollapsed] = useState(false);
  const isCollapsed = collapsed ?? innerCollapsed;
  const setCollapsed = (next: boolean) => {
    onCollapsedChange?.(next);
    if (collapsed == null) setInnerCollapsed(next);
  };

  const [innerGeom, setInnerGeom] = useState<DshGeometry>(() =>
    defaultGeometry ? clampDshGeometry(defaultGeometry, minWidth, minHeight) : defaultDshGeometry(minWidth, minHeight),
  );
  const geom = geometry ?? innerGeom;
  const geomRef = useRef(geom);
  geomRef.current = geom;

  const setGeom = (next: DshGeometry) => {
    const clamped = next.max ? next : clampDshGeometry(next, minWidth, minHeight);
    geomRef.current = clamped;
    onGeometryChange?.(clamped);
    if (geometry == null) setInnerGeom(clamped);
  };

  const [dragging, setDragging] = useState(false);
  const cleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => () => { cleanupRef.current?.(); }, []);

  useEffect(() => {
    if (typeof window === "undefined") return;
    const onResize = () => {
      const cur = geomRef.current;
      if (cur.max) return;
      const clamped = clampDshGeometry(cur, minWidth, minHeight);
      if (clamped.x !== cur.x || clamped.y !== cur.y || clamped.w !== cur.w || clamped.h !== cur.h) {
        onGeometryChange?.(clamped);
        if (geometry == null) setInnerGeom(clamped);
      }
    };
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, [geometry, minWidth, minHeight, onGeometryChange]);

  function startTrack(e: ReactPointerEvent, next: (dx: number, dy: number) => void) {
    e.preventDefault();
    cleanupRef.current?.();
    const px = e.clientX;
    const py = e.clientY;
    setDragging(true);
    const move = (ev: PointerEvent) => next(ev.clientX - px, ev.clientY - py);
    const end = () => {
      setDragging(false);
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", end);
      window.removeEventListener("pointercancel", end);
      cleanupRef.current = null;
    };
    cleanupRef.current = end;
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", end);
    window.addEventListener("pointercancel", end);
  }

  function onDragDown(e: ReactPointerEvent<HTMLElement>) {
    if (narrow || geom.max || (e.target as HTMLElement).closest("button")) return;
    const start = geomRef.current;
    startTrack(e, (dx, dy) => setGeom({ ...start, x: start.x + dx, y: start.y + dy }));
  }

  function onResizeDown(edge: DshEdge, e: ReactPointerEvent<HTMLDivElement>) {
    if (narrow || geom.max) return;
    e.stopPropagation();
    const start = geomRef.current;
    startTrack(e, (dx, dy) => setGeom(resizeDshGeometry(start, edge, dx, dy, minWidth, minHeight)));
  }

  const toggleMax = () => {
    if (narrow) return;
    const cur = geomRef.current;
    setGeom({ ...cur, max: !cur.max });
  };

  const hasDrafts = typeof draftCount === "number" && draftCount > 0;
  const draftText = draftCount == null ? "未知" : `${draftCount} 份草稿`;
  const page = pageLabel == null || pageLabel === "" ? "未知" : pageLabel;
  const hidden = !open || isCollapsed;
  const inlineStyle =
    narrow || geom.max
      ? undefined
      : { left: geom.x, top: geom.y, width: geom.w, height: geom.h };

  return (
    <>
      {open && isCollapsed && (
        <button
          type="button"
          data-slot="dsh-capsule"
          data-collapsed=""
          data-drafts={hasDrafts ? "" : undefined}
          className="weir-dsh-capsule weir-press"
          onClick={() => setCollapsed(false)}
        >
          {hasDrafts ? <span className="weir-dsh-capsule-dot" aria-hidden /> : <StatusLamp tone="info" />}
          <span>{capsuleLabel ?? <>{title} · 已缩小 · {draftText}</>}</span>
        </button>
      )}
      <section
        data-slot="dsh-frame"
        data-dsh-window=""
        data-max={!narrow && geom.max ? "" : undefined}
        data-dragging={dragging ? "" : undefined}
        hidden={hidden}
        className={cn("weir-dsh", className)}
        aria-label={ariaLabel ?? (typeof title === "string" ? title : "dsh")}
        style={inlineStyle}
      >
        <header
          className="weir-dsh-bar"
          onPointerDown={onDragDown}
          onDoubleClick={(e) => {
            if (!narrow && !(e.target as HTMLElement).closest("button")) toggleMax();
          }}
        >
          <div className="weir-dsh-heading">
            <strong>{title}</strong>
            <div className="weir-dsh-page">已读到当前页面：{page}</div>
          </div>
          <div className="weir-dsh-tools">
            {headerActions}
            <Button type="button" size="icon-xs" variant="ghost" aria-label="缩小" title="缩小：后台保活对话" onClick={() => setCollapsed(true)}><Minus /></Button>
            {!narrow && (
              <Button type="button" size="icon-xs" variant="ghost" aria-label={geom.max ? "还原" : "最大化"} title={geom.max ? "还原" : "最大化"} onClick={toggleMax}>
                {geom.max ? <Minimize2 /> : <Maximize2 />}
              </Button>
            )}
            {onClose && <Button type="button" size="icon-xs" variant="ghost" aria-label="关闭" title="关闭" onClick={onClose}><X /></Button>}
          </div>
        </header>
        {notice != null && notice !== "" && <div className="weir-dsh-notice" role="note">{notice}</div>}
        {hint && <div className="weir-dsh-hint" role="status">{hint}</div>}
        {helpPanel && <div className="weir-dsh-help" role="note">{helpPanel}</div>}
        <div className="weir-dsh-body">
          {ready ? children : (
            <div className="weir-dsh-setup">
              <p className="weir-dsh-setup-title">还没准备好</p>
              {steps && steps.length > 0 ? (
                <Steps>
                  {steps.map((step, i) => (
                    <Step key={step.label} index={i} label={step.label} caption={step.caption} status={step.status === "done" ? "complete" : step.status} />
                  ))}
                </Steps>
              ) : (
                <p>未知</p>
              )}
              <Meter label="准备进度" value={progress ?? null} max={progress == null ? null : 100} />
            </div>
          )}
          {dragging && <div className="weir-dsh-shield" aria-hidden />}
        </div>
        {!narrow && !geom.max && DSH_EDGES.map((edge) => (
          <div
            key={edge}
            className={cn("weir-dsh-resize", `weir-dsh-resize-${edge}`)}
            aria-hidden
            title={`拖动${DSH_EDGE_LABELS[edge]}改大小`}
            onPointerDown={(e) => onResizeDown(edge, e)}
          />
        ))}
        {!narrow && !geom.max && <span className="weir-dsh-grip" aria-hidden />}
      </section>
    </>
  );
}

export { DshFrame };
export type { DshFrameProps, DshGeometry, DshStep };

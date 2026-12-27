// 三栏关系图（实时关系与单台 VPS 配置关系共用）：左「客户端/用户」→ 中「VPS · 节点」→ 右「落地代理」。
// 桌面端 SVG 三次贝塞尔连线 + 跨 VPS 中转回环箭头 + 优先级标签防重叠；窄屏按 VPS 纵排。
// 悬停/聚焦高亮完整路径；未使用出口默认折叠。仅完整动效档 + 实时模式启用轻量流动虚线。
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Badge, Button, ChipLabel, Collapsible, StatusLamp, useMotionTier } from "@weir/ui";
import { ArrowRight } from "lucide-react";
import { formatByteRate } from "../lib/format-rate";
import { bytes } from "../lib/models";
import { formatAddr, usePrivacy } from "../lib/privacy";
import { exitKindName } from "./chain-exit";
import { ObjectLink } from "./object-link";
import {
  computeHighlightKeys,
  formatBindingStatus,
  formatPriorityTag,
  placeEdgeLabels,
  type EdgeLabelInput,
  type EdgeLabelPlaced,
  type RelationEdge,
  type RelationExit,
  type RelationGraphData,
} from "./relation-model";

interface DrawnCurve {
  id: string;
  d: string;
  stroke: string;
  width: number;
  dash?: string;
  opacity: number;
  flow: boolean;
  relay?: boolean;
}

function edgeStrokeWidth(rate: number | null, isChain: boolean): number {
  if (isChain) return 2.6;
  if (rate === null) return 1.5;
  if (rate <= 0) return 1.2;
  return Math.min(3.5, Math.max(1.4, 1.1 + Math.log10(rate / 50000 + 1) * 1.1));
}

function cubicAt(p0: { x: number; y: number }, p1: { x: number; y: number }, p2: { x: number; y: number }, p3: { x: number; y: number }, t: number) {
  const u = 1 - t;
  return {
    x: u * u * u * p0.x + 3 * u * u * t * p1.x + 3 * u * t * t * p2.x + t * t * t * p3.x,
    y: u * u * u * p0.y + 3 * u * u * t * p1.y + 3 * u * t * t * p2.y + t * t * t * p3.y,
  };
}

function edgeColor(e: RelationEdge): string {
  if (!e.enabled) return "var(--weir-ink-4)";
  if (e.failed) return "var(--weir-bad)";
  if (e.kind === "chain") return "var(--weir-accent-text)";
  if (e.kind === "relay") return "var(--weir-accent-text)";
  if (e.kind === "rule") return e.unknown ? "var(--weir-edge)" : "var(--weir-warn)";
  if (e.unknown) return "var(--weir-edge)";
  return "var(--weir-edge-strong)";
}

function activateByKey(e: React.KeyboardEvent, fn: () => void) {
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    fn();
  }
}

export function RelationLegend({ topology = false }: { topology?: boolean }) {
  return (
    <div className="rel-legend" aria-label="连线语义说明">
      <span className="rel-legend-item">
        <svg className="rel-legend-line" viewBox="0 0 23 11" aria-hidden>
          <line x1="1" y1="5.5" x2="22" y2="5.5" stroke="var(--weir-edge-strong)" strokeWidth="2" strokeLinecap="round" />
        </svg>
        默认出口（#1000000）
      </span>
      <span className="rel-legend-item">
        <svg className="rel-legend-line" viewBox="0 0 23 11" aria-hidden>
          <line x1="1" y1="5.5" x2="22" y2="5.5" stroke="var(--weir-warn)" strokeWidth="2" strokeDasharray="5 3" strokeLinecap="round" />
        </svg>
        服务端分流（#1000+N）
      </span>
      <span className="rel-legend-item">
        <svg className="rel-legend-line" viewBox="0 0 23 11" aria-hidden>
          <line x1="1" y1="5.5" x2="22" y2="5.5" stroke="var(--weir-accent-text)" strokeWidth="2.4" strokeLinecap="round" />
        </svg>
        用户链式代理（#0）
      </span>
      <span className="rel-legend-item">
        <svg className="rel-legend-line" viewBox="0 0 23 11" aria-hidden>
          <path d="M1 8.5 H8 L14 2.5 H22" fill="none" stroke="var(--weir-accent-text)" strokeWidth="1.8" strokeDasharray="3 2" />
        </svg>
        跨 VPS 中转
      </span>
      {!topology && (
        <span className="rel-legend-item">
          <svg className="rel-legend-line" viewBox="0 0 23 11" aria-hidden>
            <line x1="1" y1="5.5" x2="22" y2="5.5" stroke="var(--weir-edge)" strokeWidth="1.8" strokeDasharray="4 4" strokeLinecap="round" />
          </svg>
          速率未知 / 数据中断
        </span>
      )}
      {topology && (
        <span className="rel-legend-item">
          <svg className="rel-legend-line" viewBox="0 0 23 11" aria-hidden>
            <line x1="1" y1="5.5" x2="22" y2="5.5" stroke="var(--weir-ink-4)" strokeWidth="1.6" strokeDasharray="3 4" strokeLinecap="round" />
          </svg>
          未建凭据 / 已停用
        </span>
      )}
    </div>
  );
}

export function RelationUnusedExits({
  graph,
  open,
  onOpenChange,
}: {
  graph: Pick<RelationGraphData, "admin" | "unusedExits">;
  open?: boolean;
  onOpenChange?: (next: boolean) => void;
}) {
  if (graph.unusedExits.length === 0) return null;
  return (
    <div className="rel-unused-wrap">
      <Collapsible
        title={`另有 ${graph.unusedExits.length} 个出口未被使用`}
        open={open}
        onOpenChange={onOpenChange}
      >
        <div className="stack gap-[var(--weir-gap-7)] pt-[var(--weir-gap-5)]">
          {graph.unusedExits.map((u) => (
            <div key={u.id} className="rel-unused-item">
              <div className="rel-card-top">
                <span className="rel-card-title">
                  {graph.admin ? (
                    <ObjectLink to={{ type: "exit", id: u.id, name: u.label }} />
                  ) : u.label}
                </span>
                <ChipLabel>{exitKindName[u.kind] ?? u.kind}</ChipLabel>
              </div>
              {u.remark && <div className="rel-card-sub">{u.remark}</div>}
            </div>
          ))}
        </div>
      </Collapsible>
    </div>
  );
}

export function RelationGraph({
  graph,
  selectedKey,
  onSelect,
  compact = false,
}: {
  graph: RelationGraphData;
  selectedKey?: string | null;
  onSelect: (key: string) => void;
  compact?: boolean;
}) {
  const tier = useMotionTier();
  const { masked } = usePrivacy();
  const stageRef = useRef<HTMLDivElement>(null);
  const gatesColRef = useRef<HTMLDivElement>(null);
  const exitsColRef = useRef<HTMLDivElement>(null);
  const [focusKey, setFocusKey] = useState<string | null>(null);
  const [unusedOpen, setUnusedOpen] = useState(false);
  const [layout, setLayout] = useState<{ w: number; h: number; curves: DrawnCurve[]; labels: EdgeLabelPlaced[] }>({
    w: 0,
    h: 0,
    curves: [],
    labels: [],
  });
  const [measureTick, setMeasureTick] = useState(0);

  const activeFocus = focusKey ?? selectedKey ?? null;
  const isLiveMode = graph.mode === "realtime" && graph.range === "live";
  const allowFlow = isLiveMode && tier === "full" && graph.clients.length <= 16;

  const highlight = useMemo(() => computeHighlightKeys(activeFocus, graph), [activeFocus, graph]);
  const exitMap = useMemo(() => new Map(graph.exits.map((e) => [e.id, e])), [graph.exits]);
  const gateMap = useMemo(() => new Map(graph.gates.map((g) => [g.id, g])), [graph.gates]);

  useEffect(() => {
    const el = stageRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => setMeasureTick((t) => t + 1));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useLayoutEffect(() => {
    const stage = stageRef.current;
    if (!stage) return;
    const sr = stage.getBoundingClientRect();
    if (sr.width < 20) return;

    const findEl = (kind: "client" | "node" | "exit", id: string): HTMLElement | null => {
      const attr = kind === "client" ? "data-rel-client" : kind === "node" ? "data-rel-node" : "data-rel-exit";
      const all = stage.querySelectorAll<HTMLElement>(`[${attr}]`);
      for (const el of all) {
        if (el.getAttribute(attr) === id) return el;
      }
      return null;
    };

    const rightOf = (el: HTMLElement) => {
      const r = el.getBoundingClientRect();
      return { x: r.right - sr.left, y: r.top + r.height / 2 - sr.top };
    };
    const leftOf = (el: HTMLElement) => {
      const r = el.getBoundingClientRect();
      return { x: r.left - sr.left, y: r.top + r.height / 2 - sr.top };
    };

    const curves: DrawnCurve[] = [];
    const rawLabels: EdgeLabelInput[] = [];

    for (const e of graph.edges) {
      const fromEl = findEl(e.fromKind, e.fromId);
      const toEl = findEl(e.toKind, e.toId);
      if (!fromEl || !toEl) continue;

      if (e.kind === "relay") {
        const p0 = leftOf(fromEl);
        const p3 = rightOf(toEl);
        const ctrlY = Math.max(p0.y, p3.y) + 27;
        const d = `M${p0.x.toFixed(1)},${(p0.y + 7).toFixed(1)} C${(p0.x - 33).toFixed(1)},${ctrlY.toFixed(1)} ${(p3.x + 33).toFixed(1)},${ctrlY.toFixed(1)} ${(p3.x + 3).toFixed(1)},${(p3.y + 5).toFixed(1)}`;
        curves.push({
          id: e.id,
          d,
          stroke: edgeColor(e),
          width: 1.5,
          dash: "3 3",
          opacity: 0.78,
          flow: false,
          relay: true,
        });
        continue;
      }

      const p0 = rightOf(fromEl);
      const p3 = leftOf(toEl);
      const dx = Math.max(39, Math.abs(p3.x - p0.x) * 0.49);
      const p1 = { x: p0.x + dx, y: p0.y };
      const p2 = { x: p3.x - dx, y: p3.y };
      const d = `M${p0.x.toFixed(1)},${p0.y.toFixed(1)} C${p1.x.toFixed(1)},${p1.y.toFixed(1)} ${p2.x.toFixed(1)},${p2.y.toFixed(1)} ${p3.x.toFixed(1)},${p3.y.toFixed(1)}`;
      const isChain = e.kind === "chain";
      const dash = !e.enabled || e.noCredential
        ? "3 4"
        : e.kind === "rule"
          ? "6 4"
          : e.unknown
            ? "5 5"
            : undefined;
      const opacity = !e.enabled
        ? 0.45
        : e.failed
          ? 0.92
          : isChain
            ? 0.92
            : e.kind === "rule"
              ? 0.85
              : e.unknown
                ? 0.65
                : e.rate && e.rate > 0
                  ? 0.6
                  : 0.35;
      curves.push({
        id: e.id,
        d,
        stroke: edgeColor(e),
        width: edgeStrokeWidth(e.rate, isChain),
        dash,
        opacity,
        flow: allowFlow && e.enabled && !e.unknown && (e.rate ?? 0) > 0,
      });

      if (e.label) {
        const pt = cubicAt(p0, p1, p2, p3, 0.5);
        rawLabels.push({
          id: e.id,
          x: pt.x,
          y: pt.y,
          text: e.label,
          tone: !e.enabled
            ? "disabled"
            : e.failed
              ? "failed"
              : e.kind === "chain"
                ? "chain"
                : e.kind === "rule"
                  ? "rule"
                  : "default",
        });
      }
    }

    const gRect = gatesColRef.current?.getBoundingClientRect();
    const xRect = exitsColRef.current?.getBoundingClientRect();
    const gateRightX = gRect ? gRect.right - sr.left : sr.width * 0.66;
    const gapMidX = gRect && xRect ? (gRect.right - sr.left + (xRect.left - sr.left)) / 2 : sr.width * 0.68;
    const labels = placeEdgeLabels(rawLabels, gapMidX, gateRightX);

    setLayout({ w: sr.width, h: sr.height, curves, labels });
  }, [graph, measureTick, allowFlow, unusedOpen]);

  const bindHover = (key: string) => ({
    onPointerEnter: () => setFocusKey(key),
    onPointerLeave: () => setFocusKey((cur) => (cur === key ? null : cur)),
  });

  const renderExitCard = (x: RelationExit) => {
    const selected = selectedKey === x.key;
    const lit = highlight.exits.has(x.id);
    const kindText = exitKindName[x.kind] ?? x.kind;
    const showRate = graph.mode === "realtime";
    const bindings = x.bindings;
    return (
      <div
        key={x.id}
        role="button"
        tabIndex={0}
        className="rel-card"
        data-rel-exit={x.id}
        data-selected={selected || undefined}
        data-lit={lit || undefined}
        data-failed={x.failedBinding || undefined}
        data-disabled={!x.enabled || undefined}
        aria-pressed={selected}
        onClick={() => onSelect(x.key)}
        onKeyDown={(e) => activateByKey(e, () => onSelect(x.key))}
        {...bindHover(x.key)}
      >
        <span className="rel-port rel-port-l" aria-hidden />
        <div className="rel-card-top">
          <span className="rel-card-title" title={x.label}>{x.label}</span>
          {showRate && (
            <span className="rel-card-rate" data-unknown={x.rate === null || undefined} title={x.staleReason}>
              {formatByteRate(x.rate)}
            </span>
          )}
        </div>
        {(x.sub || x.remark) && (
          <div className="rel-card-sub" title={x.sub || x.remark}>
            {x.sub || x.remark}
          </div>
        )}
        <div className="rel-chips">
          <ChipLabel>{kindText}</ChipLabel>
          {x.tcpOnly && <ChipLabel tone="off">仅 TCP</ChipLabel>}
          {x.owner === "self" && <ChipLabel tone="info">用户自建</ChipLabel>}
          {x.port ? <ChipLabel className="font-[family-name:var(--weir-mono)]">:{x.port}</ChipLabel> : null}
          {graph.admin && x.address ? (
            <ChipLabel className="font-[family-name:var(--weir-mono)]">{formatAddr(x.address, masked)}</ChipLabel>
          ) : null}
          {x.toGate ? (() => {
            const targetName = gateMap.get(x.toGate)?.name?.trim() || (graph.admin ? `VPS #${x.toGate}` : "");
            return <ChipLabel tone="info">{targetName ? `中转 → ${targetName}` : "中转"}</ChipLabel>;
          })() : null}
          {!x.enabled && <ChipLabel tone="off">已停用</ChipLabel>}
        </div>
        {(bindings.length > 1 || x.failedBinding) && (
          <div className="rel-chips">
            {bindings.map((b, idx) => {
              const gName = gateMap.get(b.gate_id)?.name?.trim() || (graph.admin ? `VPS #${b.gate_id}` : "入口");
              const tone = b.status === "applied" ? "ok" : b.status === "failed" ? "bad" : "warn";
              return (
                <Badge key={`${b.gate_id}-${idx}`} variant="status" tone={tone} title={b.reason || undefined}>
                  {gName} · {formatBindingStatus(b.status)}
                </Badge>
              );
            })}
          </div>
        )}
      </div>
    );
  };

  return (
    <div className="rel-stage-wrap" data-compact={compact || undefined}>
      <div className="rel-col-heads">
        <div className="rel-col-head" data-col="1">
          <strong>{graph.mode === "topology" ? "授权用户" : "客户端（订阅链接）"}</strong>
          <span className="font-[family-name:var(--weir-mono)]">{graph.clients.length}</span>
        </div>
        <div className="rel-col-head" data-col="2">
          <strong>VPS · 节点</strong>
          <span className="font-[family-name:var(--weir-mono)]">{graph.gates.length} 台</span>
        </div>
        <div className="rel-col-head" data-col="3">
          <strong>落地代理</strong>
          <span className="font-[family-name:var(--weir-mono)]">
            {graph.exits.length} 个在用{graph.unusedExits.length > 0 ? ` · ${graph.unusedExits.length} 未用` : ""}
          </span>
        </div>
      </div>

      {/* 桌面端：三栏关系图 */}
      <div
        ref={stageRef}
        className="rel-stage"
        data-focus={Boolean(activeFocus) || undefined}
        data-live={allowFlow || undefined}
        aria-label={graph.mode === "topology" ? "单台 VPS 配置关系图" : "实时关系图"}
      >
        <svg className="rel-svg" viewBox={`0 0 ${Math.max(layout.w, 1)} ${Math.max(layout.h, 1)}`} aria-hidden>
          <defs>
            <marker id="rel-arrow-relay" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M1 1 L7 4 L1 7" fill="none" stroke="var(--weir-accent-text)" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" />
            </marker>
          </defs>
          {layout.curves.map((c) => {
            const lit = highlight.edges.has(c.id);
            return (
              <g key={c.id}>
                <path
                  className="rel-edge-path"
                  data-lit={lit || undefined}
                  d={c.d}
                  fill="none"
                  stroke={c.stroke}
                  strokeWidth={c.width}
                  strokeDasharray={c.dash}
                  strokeOpacity={c.opacity}
                  strokeLinecap="round"
                  markerEnd={c.relay ? "url(#rel-arrow-relay)" : undefined}
                />
                {c.flow && (
                  <path
                    className="rel-edge-flow"
                    data-lit={lit || undefined}
                    d={c.d}
                    stroke={c.stroke}
                    strokeWidth={Math.max(1.4, c.width - 0.5)}
                    strokeDasharray="6 28"
                    strokeOpacity={0.85}
                  />
                )}
              </g>
            );
          })}
        </svg>

        <div className="rel-edge-labels" aria-hidden>
          {layout.labels.map((lb) => (
            <span
              key={lb.id}
              className="rel-edge-pill"
              data-tone={lb.tone}
              data-lit={highlight.edges.has(lb.id) || undefined}
              style={{ left: `${lb.x.toFixed(1)}px`, top: `${lb.y.toFixed(1)}px` }}
              title={lb.text}
            >
              {/* 条件过长时只截断条件，优先级编号始终完整可见 */}
              {(() => { const at = lb.text.lastIndexOf(" #"); return at > 0 ? <><span className="rel-pill-cond">{lb.text.slice(0, at)}</span><span>{lb.text.slice(at)}</span></> : lb.text; })()}
            </span>
          ))}
        </div>

        {/* 左栏：客户端 / 授权用户 */}
        <div className="rel-col" data-col="1">
          {graph.clients.map((c) => {
            const selected = selectedKey === c.key;
            const lit = highlight.clients.has(c.id);
            const isChain = c.routeKind === "chain";
            const showRate = graph.mode === "realtime";
            return (
              <div
                key={c.id}
                role="button"
                tabIndex={0}
                className="rel-card"
                data-rel-client={c.id}
                data-selected={selected || undefined}
                data-lit={lit || undefined}
                data-disabled={!c.enabled || !c.hasCredential || undefined}
                aria-pressed={selected}
                onClick={() => onSelect(c.key)}
                onKeyDown={(e) => activateByKey(e, () => onSelect(c.key))}
                {...bindHover(c.key)}
              >
                <div className="rel-card-top">
                  <span className="rel-card-title" title={c.label}>{c.label}</span>
                  {showRate && (
                    <span className="rel-card-rate" data-unknown={c.rate === null || undefined} title={c.staleReason}>
                      {formatByteRate(c.rate)}
                    </span>
                  )}
                </div>
                <div className="rel-card-sub" title={c.sub}>{c.sub}</div>
                <div className="rel-chips">
                  {isChain && <ChipLabel tone="info">仅此用户 #0</ChipLabel>}
                  {!c.hasCredential && <ChipLabel tone="off">未建凭据</ChipLabel>}
                  {!c.enabled && <ChipLabel tone="off">已停用</ChipLabel>}
                  {showRate && (
                    <ChipLabel className="font-[family-name:var(--weir-mono)]">
                      {c.todayBytes === null ? "今天未知" : `今天 ${bytes(c.todayBytes)}`}
                    </ChipLabel>
                  )}
                </div>
                <span className="rel-port rel-port-r" aria-hidden />
              </div>
            );
          })}
        </div>

        {/* 中栏：VPS 容器与内部节点 */}
        <div ref={gatesColRef} className="rel-col" data-col="2">
          {graph.gates.map((g) => {
            const gSelected = selectedKey === g.key;
            const gLit = highlight.gates.has(g.id);
            const tone = g.stale ? "warn" : g.online ? "ok" : "neutral";
            const statusText = g.stale ? "数据中断" : g.online ? "在线" : "离线";
            return (
              <div
                key={g.id}
                className="rel-vps"
                data-stale={g.stale || undefined}
                data-selected={gSelected || undefined}
                data-lit={gLit || undefined}
              >
                <div
                  role="button"
                  tabIndex={0}
                  className="rel-vps-head"
                  aria-pressed={gSelected}
                  onClick={() => onSelect(g.key)}
                  onKeyDown={(e) => activateByKey(e, () => onSelect(g.key))}
                  {...bindHover(g.key)}
                >
                  <span className="flex min-w-0 items-center gap-[var(--weir-gap-7)]">
                    <StatusLamp tone={g.stale ? "warn" : g.online ? "ok" : "off"} />
                    {g.name?.trim() && <strong className="truncate text-body font-semibold">{g.name}</strong>}
                    <span className="truncate text-fine text-[var(--weir-ink-3)]">{g.city}</span>
                  </span>
                  <Badge variant="status" tone={tone}>{statusText}</Badge>
                </div>
                <div className="rel-node-list">
                  {g.nodes.map((n) => {
                    const nSelected = selectedKey === n.key;
                    const nLit = highlight.nodes.has(n.id);
                    const isRelay = n.role === "relay";
                    return (
                      <div
                        key={n.id}
                        role="button"
                        tabIndex={0}
                        className="rel-node"
                        data-rel-node={n.id}
                        data-relay={isRelay || undefined}
                        data-selected={nSelected || undefined}
                        data-lit={nLit || undefined}
                        data-disabled={!n.enabled || undefined}
                        aria-pressed={nSelected}
                        onClick={() => onSelect(n.key)}
                        onKeyDown={(e) => activateByKey(e, () => onSelect(n.key))}
                        {...bindHover(n.key)}
                      >
                        <span className="rel-port rel-port-l" aria-hidden />
                        <div className="rel-card-top">
                          <span className="rel-card-title" title={n.name}>
                            {n.name}{isRelay ? "（隐藏中转）" : ""}
                          </span>
                          {graph.mode === "realtime" && (
                            <span className="rel-card-rate" data-unknown={n.rate === null || undefined} title={n.staleReason}>
                              {formatByteRate(n.rate)}
                            </span>
                          )}
                        </div>
                        <div className="rel-chips">
                          <ChipLabel className="font-[family-name:var(--weir-mono)]">
                            {n.protocol}{n.port ? `:${n.port}` : ""}
                          </ChipLabel>
                          {n.security && n.security !== "none" && <ChipLabel>{n.security}</ChipLabel>}
                          {n.kernel && <ChipLabel>{n.kernel}</ChipLabel>}
                          {!n.enabled && <ChipLabel tone="off">已停用</ChipLabel>}
                        </div>
                        <span className="rel-port rel-port-r" aria-hidden />
                      </div>
                    );
                  })}
                </div>
              </div>
            );
          })}
        </div>

        {/* 右栏：在用出口 + 折叠的未用出口 */}
        <div ref={exitsColRef} className="rel-col" data-col="3">
          {graph.exits.map(renderExitCard)}
          <RelationUnusedExits graph={graph} open={unusedOpen} onOpenChange={setUnusedOpen} />
        </div>
      </div>

      {/* 窄屏（<= 900px / 390px）：按 VPS 纵排，零横向滚动 */}
      <div className="rel-mobile" aria-label="按 VPS 分组的关系列表">
        {graph.gates.map((g) => {
          const tone = g.stale ? "warn" : g.online ? "ok" : "neutral";
          const gClients = graph.clients.filter((c) => {
            if (c.gateId === g.id) return true;
            return graph.edges.some((e) => e.fromKind === "client" && e.fromId === c.id && g.nodes.some((n) => n.id === e.toId));
          });
          const gRules = graph.edges.filter((e) => e.kind === "rule" && e.gateId === g.id);
          return (
            <div key={g.id} className="rel-mobile-group">
              <div
                role="button"
                tabIndex={0}
                className="rel-vps-head"
                onClick={() => onSelect(g.key)}
                onKeyDown={(e) => activateByKey(e, () => onSelect(g.key))}
              >
                <span className="flex min-w-0 items-center gap-[var(--weir-gap-7)]">
                  <StatusLamp tone={g.stale ? "warn" : g.online ? "ok" : "off"} />
                  {g.name?.trim() && <strong className="truncate text-body font-semibold">{g.name}</strong>}
                  <span className="truncate text-fine text-[var(--weir-ink-3)]">{g.city}</span>
                </span>
                <Badge variant="status" tone={tone}>{g.stale ? "数据中断" : g.online ? "在线" : "离线"}</Badge>
              </div>
              {gClients.map((c) => {
                const ex = c.exitId ? exitMap.get(c.exitId) : undefined;
                const isChain = c.routeKind === "chain";
                return (
                  <div
                    key={c.id}
                    role="button"
                    tabIndex={0}
                    className="rel-mobile-hop"
                    data-chain={isChain || undefined}
                    data-failed={ex?.failedBinding || undefined}
                    onClick={() => onSelect(c.key)}
                    onKeyDown={(e) => activateByKey(e, () => onSelect(c.key))}
                  >
                    <div className="rel-card-top">
                      <span className="rel-card-title">{c.label}</span>
                      {graph.mode === "realtime" && (
                        <span className="rel-card-rate" data-unknown={c.rate === null || undefined}>{formatByteRate(c.rate)}</span>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-3)]">
                      <span>{c.nodeName ?? c.sub}</span>
                      <ArrowRight className="size-3 shrink-0" aria-hidden />
                      <span>{ex ? `${ex.label}${ex.port ? ` (:${ex.port})` : ""}` : graph.mode === "topology" ? "见详情" : "未知出口"}</span>
                      {isChain && <ChipLabel tone="info">仅此用户 #0</ChipLabel>}
                      {!c.hasCredential && <ChipLabel tone="off">未建凭据</ChipLabel>}
                      {ex?.failedBinding && <Badge variant="status" tone="bad">验证失败</Badge>}
                    </div>
                  </div>
                );
              })}
              {gRules.map((rl) => {
                const ex = exitMap.get(rl.toId);
                return (
                  <div
                    key={rl.id}
                    role="button"
                    tabIndex={0}
                    className="rel-mobile-hop"
                    data-rule="true"
                    onClick={() => onSelect(ex ? ex.key : g.key)}
                    onKeyDown={(e) => activateByKey(e, () => onSelect(ex ? ex.key : g.key))}
                  >
                    <div className="rel-card-top">
                      <span className="rel-card-title font-[family-name:var(--weir-mono)] text-[var(--weir-warn-ink)]">
                        {rl.label || "服务端分流"}
                      </span>
                      {rl.priority !== undefined && <ChipLabel tone="warn">{formatPriorityTag(rl.priority)}</ChipLabel>}
                    </div>
                    <div className="flex flex-wrap items-center gap-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-3)]">
                      <span>{g.nodes.find((n) => n.id === rl.fromId)?.name ?? rl.fromId}</span>
                      <ArrowRight className="size-3 shrink-0" aria-hidden />
                      <span>{ex?.label ?? "未知出口"}</span>
                    </div>
                  </div>
                );
              })}
              {gClients.length === 0 && gRules.length === 0 && (
                <div className="px-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-3)]">
                  暂无直属客户端（可能仅作为跨 VPS 中转落点）
                </div>
              )}
            </div>
          );
        })}
        <RelationUnusedExits graph={graph} />
        {graph.mode === "topology" && (
          <Button variant="ghost" size="sm" onClick={() => onSelect(graph.gates[0]?.key ?? "")}>
            查看该 VPS 配置摘要
          </Button>
        )}
      </div>
    </div>
  );
}

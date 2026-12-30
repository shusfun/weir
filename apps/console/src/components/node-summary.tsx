import { Badge } from "@weir/ui";
import { isRelayNode, type DisplaySummary, type ExitItem, type Gate, type NodeChoice, type NodeItem } from "../lib/core";
import { buildExitOptionSummary } from "../lib/exit-probe-summary";
import { formatNodeMetaParts } from "../lib/member-display";
import type { ObjectRef } from "../lib/objects";

export const nodeTitle = (node: NodeChoice) => node.display_name?.trim() || node.name?.trim() || "地区未知";
export const exitTitle = (exit: Partial<ExitItem>) => exit.summary?.name?.trim() || exit.remark?.trim() || "地区未知";

const kindText: Record<string, string> = { freedom: "直连", blackhole: "拦截", socks5: "SOCKS5", http: "HTTP", https: "HTTPS", link: "节点链接", node: "节点", source: "订阅节点" };

export interface NodeChainInfo {
  isRelay: boolean;
  tag: string;
  target: string;
  ref?: ObjectRef;
}

export function nodeChainRoute(node: NodeItem, allNodes: NodeItem[] = [], gates: Gate[] = []): NodeChainInfo | null {
  const ex = node.exit;
  if (!ex || ex.kind === "freedom") return null;
  if (ex.kind === "node") {
    const targetNode = ex.node_id ? allNodes.find((x) => x.id === ex.node_id) : undefined;
    const targetGate = targetNode ? (targetNode.gate_name?.trim() || gates.find((g) => g.id === targetNode.gate_id)?.name?.trim()) : undefined;
    const target = targetGate || targetNode?.name || ex.summary?.name || ex.label || "另一台 VPS";
    return {
      isRelay: true,
      tag: "中转",
      target,
      ref: targetNode ? { type: "node", id: targetNode.id, name: targetNode.name } : undefined,
    };
  }
  const target = ex.summary?.name || ex.remark?.trim() || ex.label || kindText[ex.kind] || "外部代理";
  return {
    isRelay: false,
    tag: ex.kind === "blackhole" ? "拦截" : "代理",
    target,
    ref: ex.id ? { type: "exit", id: ex.id, name: target } : undefined,
  };
}

export function ExitSummary({
  exit,
  summary,
  expanded = false,
  gateId,
}: { exit?: Partial<ExitItem>; summary?: DisplaySummary; expanded?: boolean; gateId?: number | null }) {
  const s = summary ?? exit?.summary;
  const kind = s?.kind ?? exit?.kind;
  const name = s?.name || (exit ? exitTitle(exit) : "地区未知");
  const kindLabel = kindText[kind ?? ""] ?? "出口未知";
  if (kind === "freedom") return <span>直连</span>;
  if (kind === "blackhole") return <span>拦截</span>;
  if (expanded) {
    const option = buildExitOptionSummary(exit, gateId);
    return (
      <span className="flex min-w-0 flex-col gap-0.5 whitespace-normal">
        <span className="flex min-w-0 flex-wrap items-center gap-x-[var(--weir-gap-5)] gap-y-0.5">
          <span className="max-w-full truncate font-medium" title={name}>
            {name}
          </span>
          <span className="shrink-0 whitespace-nowrap text-[var(--weir-ink-3)]">{kindLabel}</span>
          <Badge
            variant="soft"
            tone={option.status.tone}
            className="h-auto shrink-0 whitespace-nowrap px-1.5 py-0 text-fine"
          >
            {option.status.label}
          </Badge>
        </span>
        <span
          className="flex min-w-0 flex-wrap items-center gap-x-[var(--weir-gap-5)] gap-y-0.5 text-meta text-[var(--weir-ink-3)]"
          title={option.detail}
        >
          {option.detailParts.map((part) => (
            <span key={part} className="max-w-full whitespace-nowrap">
              {part}
            </span>
          ))}
        </span>
      </span>
    );
  }
  return <span className="min-w-0 break-words">
    <span>{name}</span><span className="text-[var(--weir-ink-3)]"> · {kindLabel}</span>
    {s?.region && s.region !== name && <span className="text-[var(--weir-ink-3)]"> · {s.region}</span>}
  </span>;
}

export function NodeSummary({ node, compact = false }: { node: NodeChoice; compact?: boolean }) {
  const relay = isRelayNode(node);
  const title = nodeTitle(node);
  const meta = formatNodeMetaParts({
    protocol: node.protocol,
    network: node.network,
    security: node.security,
    gate_name: node.gate_name,
    host: node.host,
    port: node.port,
    relay,
  });
  const showRawName = Boolean(node.name?.trim() && node.name.trim() !== title);
  return <span className="min-w-0 break-words">
    <span className="font-medium">{title}</span>
    {(showRawName || meta.length > 0 || node.exit_summary) && (
      <small className={(compact ? " " : "block ") + "text-[var(--weir-ink-3)]"}>
        {[
          ...(showRawName ? [`节点 ${node.name.trim()}`] : []),
          ...meta,
        ].map((v, i) => <span key={i}>{i > 0 || compact ? " · " : ""}{v}</span>)}
        {node.exit_summary && <span>{(showRawName || meta.length > 0 || compact) ? " · " : ""}{node.exit_summary.kind === "freedom" ? "" : "链式 → "}<ExitSummary summary={node.exit_summary} /></span>}
      </small>
    )}
  </span>;
}

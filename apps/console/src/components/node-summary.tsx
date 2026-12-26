import { isRelayNode, type DisplaySummary, type ExitItem, type Gate, type NodeChoice, type NodeItem } from "../lib/core";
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

export function ExitSummary({ exit, summary, expanded = false }: { exit?: Partial<ExitItem>; summary?: DisplaySummary; expanded?: boolean }) {
  const s = summary ?? exit?.summary;
  const kind = s?.kind ?? exit?.kind;
  const name = s?.name || (exit ? exitTitle(exit) : "地区未知");
  if (kind === "freedom") return <span>直连</span>;
  if (kind === "blackhole") return <span>拦截</span>;
  return <span className="min-w-0 break-words">
    <span>{name}</span><span className="text-[var(--weir-ink-3)]"> · {kindText[kind ?? ""] ?? "出口未知"}</span>
    {!expanded && s?.region && s.region !== name && <span className="text-[var(--weir-ink-3)]"> · {s.region}</span>}
    {expanded && <small className="block text-[var(--weir-ink-3)]">
      {s?.region || "地区未知"}{exit?.probe?.ok && exit.probe.mode === "proxy" && exit.probe.exit_ip ? ` · ${exit.probe.exit_ip}` : ""}
      {exit?.probe?.at ? ` · 实测 ${new Date(exit.probe.at).toLocaleString()}` : " · 尚无有效实测"}
    </small>}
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

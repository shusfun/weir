// 节点表纯逻辑 helper：UDP 徽标判定、状态徽标与阻断原因汇总、元信息分段、需要注意分组引用摘要。
import { isRelayNode, protocolNames, type Gate, type NodeItem } from "./core.ts";
import {
  formatGateBlockReason,
  getGateBlockBadge,
  getGateBlockMeta,
  isGateBlockAttention,
  isRedundantGateBlockText,
  resolveNodeGateBlock,
  shouldShowGateBlockReason,
  type GateBlockBadgeSpec,
} from "./gate-block.ts";

export interface NodeUdpState {
  text: string;
  pill?: boolean;
}

export function nodeUdpState(n: NodeItem): NodeUdpState {
  if (n.exit?.udp === "unsupported") return { text: "出口不支持", pill: true };
  const check = n.test?.udp?.status;
  if (check === "passed") return { text: "通过" };
  if (check === "failed") return { text: "未通过", pill: true };
  return { text: "" };
}

const SOFT_STATUS_BADGE_TONES = new Set(["bad", "warn", "info"]);

export function resolveStatusBadgeSpec(
  gateBlock: string | undefined,
  tone: string,
): GateBlockBadgeSpec | undefined {
  const blockBadge = getGateBlockBadge(gateBlock);
  if (blockBadge) return blockBadge;
  if (SOFT_STATUS_BADGE_TONES.has(tone)) {
    return { variant: "soft", tone: tone as "bad" | "warn" | "info" };
  }
  return undefined;
}

export interface NodeBlockDisplay {
  gateBlock?: string;
  blockedByGate: boolean;
  showReason: boolean;
  displayReason: string;
  attention: boolean;
}

export function deriveNodeBlockDisplay(
  n: NodeItem,
  g: Gate | undefined,
  tone: string,
  reason: string,
): NodeBlockDisplay {
  const gateBlock = resolveNodeGateBlock(n, g);
  const blockedByGate = Boolean(gateBlock);
  const meta = getGateBlockMeta(gateBlock);
  // 已知阻断档无节点自身 reason 时走 GATE_BLOCK_META.defaultReason，避免重复 nodeStatus 的占位前缀文案。
  const rawBlockReason = n.object_state?.reason?.trim() ? n.object_state.reason : (meta ? "" : reason);
  const displayReason = gateBlock
    ? formatGateBlockReason(gateBlock, rawBlockReason)
    : reason;
  const showReason = gateBlock
    ? shouldShowGateBlockReason(gateBlock) && Boolean(displayReason)
    : tone === "bad" || tone === "warn";
  const attention = gateBlock
    ? isGateBlockAttention(gateBlock)
    : tone === "bad" || tone === "warn";
  return { gateBlock, blockedByGate, showReason, displayReason, attention };
}

/** 所属 VPS 对象缺失且 gate_name 仅重复阻断档位词（如「已删除」）时不在元信息行重复显示。 */
export function shouldShowNodeGateMeta(
  gateName: string,
  gate: Gate | undefined,
  gateBlock: string | undefined,
): boolean {
  if (gate) return true;
  if (!gateName.trim()) return false;
  return !isRedundantGateBlockText(gateBlock, gateName);
}

export type NodeMetaPart =
  | { key: string; kind: "text"; text: string }
  | { key: string; kind: "gate"; gate: Gate; text: string };

const SECURITY_NAMES: Record<string, string> = { reality: "REALITY", tls: "TLS" };

/** 节点元信息分段：每段独立不可拆，渲染层把分隔符「·」附在前一段末尾避免行首出现中点。 */
export function buildNodeMetaParts(
  n: NodeItem,
  g: Gate | undefined,
  gateLabel: string,
  showGateMeta: boolean,
  provider: string,
): NodeMetaPart[] {
  const parts: NodeMetaPart[] = [];
  if (isRelayNode(n)) {
    parts.push({ key: "relay", kind: "text", text: "隐藏中转" });
    parts.push({ key: "uot", kind: "text", text: "内部 UoT" });
  } else {
    const proto = protocolNames[n.protocol] ?? n.protocol;
    if (proto) parts.push({ key: "proto", kind: "text", text: proto });
    const sec = SECURITY_NAMES[n.security];
    if (sec) parts.push({ key: "sec", kind: "text", text: sec });
    if (n.port) {
      parts.push({ key: "port", kind: "text", text: `${n.port}${n.network === "udp" ? "/udp" : ""}` });
    }
  }
  if (showGateMeta && gateLabel) {
    parts.push(
      g ? { key: "gate", kind: "gate", gate: g, text: gateLabel } : { key: "gate", kind: "text", text: gateLabel },
    );
  }
  if (provider) parts.push({ key: "provider", kind: "text", text: provider });
  return parts;
}

export interface AttentionGroupRefs {
  visibleGateRefs: [number, string][];
  extraGateCount: number;
  totalGateCount: number;
  visibleNodeRefs: { id: number; name: string }[];
  extraNodeCount: number;
  totalNodeCount: number;
}

export function summarizeAttentionRefs(
  list: readonly { blockedByGate: boolean; g?: Gate; n: NodeItem }[],
  getNodeTitle: (n: NodeItem) => string,
): AttentionGroupRefs {
  const gateMap = new Map<number, string>();
  const nodeList: { id: number; name: string }[] = [];
  for (const r of list) {
    if (r.blockedByGate && r.g) {
      gateMap.set(r.g.id, r.g.name);
    } else {
      nodeList.push({ id: r.n.id, name: getNodeTitle(r.n) });
    }
  }
  const gateRefs = Array.from(gateMap.entries());
  const visibleGateRefs = gateRefs.slice(0, 4);
  const visibleNodeRefs = nodeList.slice(0, 3);
  return {
    visibleGateRefs,
    extraGateCount: Math.max(0, gateRefs.length - visibleGateRefs.length),
    totalGateCount: gateRefs.length,
    visibleNodeRefs,
    extraNodeCount: Math.max(0, nodeList.length - visibleNodeRefs.length),
    totalNodeCount: nodeList.length,
  };
}

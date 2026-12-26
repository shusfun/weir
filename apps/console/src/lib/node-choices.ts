import { api } from "../api";
import { isRelayNode, type NodeChoice, type NodeItem, type Preset } from "./core";
import { useLiveRefetch, useQuery } from "./query";

export function useNodeChoices(base: string, enabled = true) {
  const refetchInterval = useLiveRefetch(30_000, 120_000);
  return useQuery({ queryKey: ["node-choices", base], enabled, queryFn: async () => (await api(`${base}/nodes`)).items as (NodeChoice & { gate_id: number })[], refetchInterval });
}

// 中转落地候选节点过滤真源（NodeWizard 与 NodeEdit 共用）：仅保留另一台 VPS 上已启用的隐藏中转节点或支持 chain_exit 的方案节点。
export function filterRelayCandidateNodes<T extends NodeItem>(
  nodes: readonly T[],
  presets: readonly Preset[] | undefined,
  opts: { gateId?: number | null; excludeNodeId?: number },
): T[] {
  const chainExit = new Set((presets ?? []).filter((p) => p.chain_exit).map((p) => p.id));
  return nodes.filter((n) => {
    if (!n.enabled) return false;
    if (opts.excludeNodeId && n.id === opts.excludeNodeId) return false;
    if (opts.gateId != null && n.gate_id === opts.gateId) return false;
    return isRelayNode(n) || chainExit.has(n.preset);
  });
}

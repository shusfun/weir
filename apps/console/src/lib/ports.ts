// Gate 端口占用与 Cloudflare HTTPS 回源端口分析真源：NodeWizard、NodeEdit 与 CdnPortHint 共用。
// 结合后端 listening_ports[].owner 精确豁免当前正在编辑节点自身端口与自身 edge_backend 回环端口，
// 同时绝不豁免外部进程（无 owner）或其他节点/系统组件占用的端口。

export const CF_HTTPS_PORTS = [2053, 8443, 2083, 2087, 2096] as const;

export interface PortOwner {
  kind: string;
  id?: string;
  label?: string;
}

export interface GateListeningPort {
  port: number;
  proto?: string;
  process?: string;
  owner?: PortOwner | null;
}

export interface GatePortSource {
  id: number;
  colocated?: boolean;
  listening_ports?: GateListeningPort[] | null;
}

export interface NodePortSource {
  id: number;
  gate_id: number;
  name: string;
  port?: number | null;
}

export interface GatePortAnalysis {
  occupiedMap: Map<number, string>;
  webBusy: boolean;
  recommendedPort: number;
  hasFreeCdnPort: boolean;
}

export interface GatePortCheckResult {
  available: boolean;
  port: number;
  code?: string;
  reason?: string;
}

export function formatGatePortCheckError(res?: GatePortCheckResult | null): string | undefined {
  if (!res || res.available) return undefined;
  switch (res.code ?? res.reason) {
    case "invalid_port":
      return `端口 ${res.port} 无效，须在 1–65535 之间`;
    case "port_in_use":
      return `端口 ${res.port} 已被该 VPS 上的其他节点或系统服务占用`;
    case "port_in_use_on_gate":
      return `端口 ${res.port} 在该 VPS 上已被其他程序占用`;
    default:
      return res.reason ? `端口 ${res.port} 不可用（${res.reason}）` : `端口 ${res.port} 不可用`;
  }
}

function isSelfOwnedPort(owner: PortOwner | null | undefined, excludeNodeId?: number): boolean {
  if (!owner || !excludeNodeId || excludeNodeId <= 0) return false;
  if (owner.kind !== "node" && owner.kind !== "edge_backend") return false;
  return String(owner.id ?? "").trim() === String(excludeNodeId);
}

function describeListeningPort(p: GateListeningPort): string {
  const ownerLabel = p.owner?.label?.trim();
  if (ownerLabel) return ownerLabel;
  const proc = p.process?.trim();
  const proto = p.proto?.trim();
  if (proc) return proto ? `${proc}（${proto}）` : proc;
  return proto ? proto.toUpperCase() : "未知进程";
}

function appendLabel(map: Map<number, string>, port: number, label: string) {
  const prev = map.get(port);
  if (!prev) {
    map.set(port, label);
    return;
  }
  const parts = prev.split(" / ");
  if (!parts.includes(label)) {
    map.set(port, `${prev} / ${label}`);
  }
}

export function analyzeGatePorts(
  gate: GatePortSource | null | undefined,
  nodes: readonly NodePortSource[] | null | undefined,
  excludeNodeId?: number,
): GatePortAnalysis {
  const occupiedMap = new Map<number, string>();
  const listening = gate?.listening_ports ?? [];

  for (const p of listening) {
    if (!p || typeof p.port !== "number" || !Number.isInteger(p.port) || p.port <= 0 || p.port > 65535) {
      continue;
    }
    if (isSelfOwnedPort(p.owner, excludeNodeId)) {
      continue;
    }
    appendLabel(occupiedMap, p.port, describeListeningPort(p));
  }

  for (const n of nodes ?? []) {
    if (!gate || n.gate_id !== gate.id) continue;
    if (typeof n.port !== "number" || !Number.isInteger(n.port) || n.port <= 0 || n.port > 65535) continue;
    if (excludeNodeId && n.id === excludeNodeId) continue;
    if (!occupiedMap.has(n.port)) {
      occupiedMap.set(n.port, `已有节点「${n.name}」`);
    }
  }

  const webBusy = Boolean(gate?.colocated) || occupiedMap.has(443) || occupiedMap.has(80);
  const freePort = CF_HTTPS_PORTS.find((p) => !occupiedMap.has(p));
  const hasFreeCdnPort = freePort !== undefined;
  const recommendedPort = freePort ?? 2053;
  return { occupiedMap, webBusy, recommendedPort, hasFreeCdnPort };
}

// 关系视图与单台 VPS 配置关系图的共享纯模型（无 React/DOM 依赖，可直接用 node --test 覆盖）。
// 实时关系（/linkmap）与单机配置关系（/admin/gates/:id/topology）共用同一套数据结构、排序、高亮与标签防重叠逻辑。
import type { LinkMap, LiveStore, MapExit, MapExitBinding, MapGate, MapNode, MapPath, MapRule } from "../lib/linkmap";

export type RelationMode = "realtime" | "topology";
export type RelationRange = "live" | "1h" | "24h";
export type RelationEdgeKind = "grant" | "default" | "rule" | "chain" | "relay";

export interface RelationObjectRef {
  type: "user" | "gate" | "node" | "exit" | "link" | "chain" | "route";
  id?: number;
  owner?: number;
  name?: string;
}

export interface RelationClient {
  id: string;
  key: string; // c:<id>
  label: string;
  sub: string;
  userId?: number;
  userName?: string;
  linkId?: number;
  linkName?: string;
  nodeId?: number;
  nodeName?: string;
  gateId?: number;
  exitId?: string;
  chainId?: number;
  chainName?: string;
  routeKind?: "chain" | "nodechain" | "direct" | "grant";
  priority?: number;
  rate: number | null;
  todayBytes: number | null;
  enabled: boolean;
  hasCredential: boolean;
  staleReason?: string;
  objectRef?: RelationObjectRef;
}

export interface RelationNode {
  id: string;
  key: string; // n:<id>
  rawId?: number;
  gateId: number;
  role: "client" | "relay";
  name: string;
  protocol: string;
  network?: string;
  security?: string;
  port: number | null;
  kernel?: string;
  enabled: boolean;
  rate: number | null;
  usersCount?: number;
  staleReason?: string;
  raw?: MapNode;
  objectRef?: RelationObjectRef;
}

export interface RelationGate {
  id: number;
  key: string; // g:<id>
  name: string;
  city: string;
  online: boolean;
  stale: boolean;
  staleReason?: string;
  state?: string;
  nodes: RelationNode[];
  raw?: MapGate;
  objectRef?: RelationObjectRef;
}

export interface RelationExit {
  id: string;
  key: string; // x:<id>
  exitRef?: number;
  kind: string;
  label: string;
  sub: string;
  remark?: string;
  port?: number;
  address?: string;
  owner: "admin" | "self";
  fromGate?: number;
  toGate?: number;
  toNode?: number;
  tcpOnly: boolean;
  udpKnown: boolean;
  enabled: boolean;
  unused: boolean;
  bindings: MapExitBinding[];
  failedBinding: boolean;
  rate: number | null;
  staleReason?: string;
  link?: string;
  raw?: MapExit;
  objectRef?: RelationObjectRef;
}

export interface RelationEdge {
  id: string;
  fromKind: "client" | "node" | "exit";
  fromId: string;
  toKind: "node" | "exit";
  toId: string;
  kind: RelationEdgeKind;
  priority?: number;
  label?: string;
  rate: number | null;
  unknown: boolean;
  failed: boolean;
  enabled: boolean;
  noCredential?: boolean;
  gateId?: number;
  ruleId?: number;
  ruleDomain?: string;
  ruleIp?: string;
}

export interface RelationUnusedExit {
  id: number;
  label: string;
  kind: string;
  remark?: string;
  objectRef: RelationObjectRef;
}

export interface RelationAlert {
  tone: "warn" | "bad";
  text: string;
  targetKey?: string;
}

export interface RelationGraphData {
  mode: RelationMode;
  admin: boolean;
  range: RelationRange;
  clients: RelationClient[];
  gates: RelationGate[];
  exits: RelationExit[];
  unusedExits: RelationUnusedExit[];
  edges: RelationEdge[];
  alerts: RelationAlert[];
  relayTargetGateIds: number[];
  rawMap?: LinkMap;
  rawPaths?: MapPath[];
  rawRules?: MapRule[];
}

export interface RelationFilterOptions {
  user?: number;
  gate?: number;
  activeOnly?: boolean;
  search?: string;
  range?: RelationRange;
  liveReason?: (gateId: number, online?: boolean) => string;
}

// 后端 /admin/gates/:id/topology 的响应结构（兼容 W2 新增字段与历史可选缺省）。
export interface TopologyNodeDTO {
  id: string;
  kind: "user" | "node" | "route" | "exit";
  role?: "client" | "relay" | string;
  label: string;
  sub?: string;
  link?: string;
  enabled?: boolean;
  object_type?: string;
  raw_id?: number;
  has_credential?: boolean;
  to_node?: number;
  to_gate?: number;
  priority?: number;
}

export interface TopologyEdgeDTO {
  from: string;
  to: string;
  kind?: RelationEdgeKind;
  priority?: number;
  label?: string;
  enabled?: boolean;
}

export interface TopologyResponseDTO {
  nodes: TopologyNodeDTO[];
  edges: TopologyEdgeDTO[];
}

export interface HighlightSet {
  clients: Set<string>;
  gates: Set<number>;
  nodes: Set<string>;
  exits: Set<string>;
  edges: Set<string>;
}

export interface EdgeLabelInput {
  id: string;
  x: number;
  y: number;
  text: string;
  tone: "default" | "rule" | "chain" | "relay" | "failed" | "disabled";
}

export interface EdgeLabelPlaced extends EdgeLabelInput {
  x: number;
  y: number;
}

export interface RelationTableRow {
  id: string;
  targetKey: string;
  client: string;
  clientSub: string;
  gate: string;
  node: string;
  routeKind: RelationEdgeKind | "chain" | "default";
  routeText: string;
  priority: number | null;
  exit: string;
  exitSub: string;
  bindingStatus: "applied" | "failed" | "waiting" | "unknown";
  rate: number | null;
  todayBytes: number | null;
  enabled: boolean;
  staleReason?: string;
}

// 按本轮定稿：仅 1h / 24h 显示「未知」速率与当天累计流量，不伪造历史均值。
export function rangeSupportsRate(range: RelationRange): boolean {
  return range === "live";
}

export function routePriorityOf(kind: "chain" | "nodechain" | "direct" | "rule", explicit?: number): number | undefined {
  if (typeof explicit === "number" && Number.isFinite(explicit)) return explicit;
  if (kind === "chain") return 0;
  if (kind === "direct" || kind === "nodechain") return 1_000_000;
  return undefined;
}

export function formatPriorityTag(priority?: number | null): string {
  if (priority === null || priority === undefined || !Number.isFinite(priority)) return "";
  return `#${priority}`;
}

export function exitRefOf(exit: Pick<MapExit, "id" | "exit_ref">): number | undefined {
  if (typeof exit.exit_ref === "number" && exit.exit_ref > 0) return exit.exit_ref;
  const m = /^exit:(\d+)(?:@\d+)?$/.exec(exit.id);
  return m ? Number(m[1]) : undefined;
}

export function exitHasFailedBinding(bindings: readonly MapExitBinding[] | undefined, gateId?: number): boolean {
  if (!bindings || bindings.length === 0) return false;
  return bindings.some((b) => b.status === "failed" && (gateId === undefined || b.gate_id === gateId));
}

export function formatBindingStatus(status: "applied" | "failed" | "waiting" | "unknown"): string {
  if (status === "applied") return "已生效";
  if (status === "failed") return "验证失败";
  if (status === "waiting") return "等待验证";
  return "未知";
}

/** 普通用户关系视图合并重复的入口节点告警并带计数；管理员保留按 VPS 名称分列。 */
export function mergeRelationAlerts(alerts: readonly RelationAlert[], admin: boolean): RelationAlert[] {
  if (admin || alerts.length <= 1) return alerts.slice();
  const out: RelationAlert[] = [];
  const warnGroups = new Map<string, { index: number; count: number; alert: RelationAlert }>();
  for (const alert of alerts) {
    if (alert.tone !== "warn") {
      out.push(alert);
      continue;
    }
    const existing = warnGroups.get(alert.text);
    if (!existing) {
      warnGroups.set(alert.text, { index: out.length, count: 1, alert });
      out.push(alert);
      continue;
    }
    existing.count += 1;
    const mergedText = alert.text.startsWith("入口节点：")
      ? `${existing.count} 个${alert.text}`
      : `${existing.count} 项：${alert.text}`;
    out[existing.index] = { tone: existing.alert.tone, text: mergedText };
  }
  return out;
}

/** 关系视图搜索框占位文案按角色区分：普通用户不暴露 VPS 与 ASN。 */
export function getLinkMapSearchPlaceholder(admin: boolean, isGeoView: boolean): string {
  if (admin) return isGeoView ? "搜城市、链接、VPS、ASN" : "搜链接、VPS、出口";
  return isGeoView ? "搜城市、链接、地区" : "搜链接、节点、地区";
}

export function buildRealtimeRelation(
  map: LinkMap,
  store: Pick<LiveStore, "paths" | "exits" | "stale" | "smooth">,
  opts: RelationFilterOptions = {},
): RelationGraphData {
  const range = opts.range ?? "live";
  const isLive = rangeSupportsRate(range);
  const q = (opts.search ?? "").trim().toLowerCase();
  const gateMap = new Map(map.gates.map((g) => [g.id, g]));
  const exitMap = new Map(map.exits.map((x) => [x.id, x]));
  const reasonOf = (gid: number, online?: boolean) => opts.liveReason ? opts.liveReason(gid, online) : online === false ? "VPS 离线" : "等待 VPS 上报";

  const pathRate = (p: MapPath): number | null => {
    if (!isLive) return null;
    if (store.stale(p.gate_id)) return null;
    return store.smooth(store.paths.get(p.id));
  };

  let filteredPaths = map.paths.filter((p) => {
    if (opts.user !== undefined && p.user_id !== opts.user) return false;
    if (opts.gate !== undefined && p.gate_id !== opts.gate) return false;
    if (opts.activeOnly) {
      const r = pathRate(p);
      if (r === null || r <= 0) return false;
    }
    if (q) {
      const g = gateMap.get(p.gate_id);
      const x = exitMap.get(p.exit_id);
      const hay = [p.user, p.link, p.node, g?.name, x?.label, x?.sub, x?.remark, p.chain].filter(Boolean).join(" ").toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  const visibleGateIds = new Set(filteredPaths.map((p) => p.gate_id));
  const filteredRules = (map.rules ?? []).filter((r) => {
    if (r.enabled === false) return false;
    if (opts.gate !== undefined && r.gate_id !== opts.gate) return false;
    if (opts.user !== undefined && !visibleGateIds.has(r.gate_id)) return false;
    if (opts.activeOnly) return false; // 规则无独立实时采样时，不混入「只看正在用」
    if (q) {
      const g = gateMap.get(r.gate_id);
      const x = exitMap.get(r.exit_id);
      const hay = [r.label, r.domain, r.ip, g?.name, x?.label, x?.sub].filter(Boolean).join(" ").toLowerCase();
      if (!hay.includes(q) && !filteredPaths.some((p) => p.gate_id === r.gate_id && (r.node_id === undefined || p.node_id === r.node_id))) {
        return false;
      }
    }
    return true;
  });

  const usedExitIds = new Set<string>();
  for (const p of filteredPaths) usedExitIds.add(p.exit_id);
  for (const r of filteredRules) usedExitIds.add(r.exit_id);

  const relayTargetGateIds = new Set<number>();
  for (const eid of usedExitIds) {
    const ex = exitMap.get(eid);
    if (ex?.to_gate) relayTargetGateIds.add(ex.to_gate);
  }

  const hasFilter = opts.user !== undefined || opts.gate !== undefined || Boolean(q) || Boolean(opts.activeOnly);
  const visibleGates = map.gates.filter((g) => {
    if (opts.gate !== undefined && g.id !== opts.gate && !relayTargetGateIds.has(g.id)) return false;
    if (filteredPaths.length === 0 && filteredRules.length === 0 && hasFilter) return false;
    if (opts.activeOnly) return visibleGateIds.has(g.id) || relayTargetGateIds.has(g.id);
    if (opts.user !== undefined || q) return visibleGateIds.has(g.id) || relayTargetGateIds.has(g.id);
    return true;
  });

  // 按 VPS 顺序建立节点索引，用于左栏客户端与右栏出口的 barycenter 排序（减少连线交叉）。
  const nodeOrder = new Map<number, number>();
  let orderIdx = 0;
  for (const g of visibleGates) {
    for (const n of g.nodes) nodeOrder.set(n.id, orderIdx++);
  }

  filteredPaths = filteredPaths.slice().sort((a, b) => {
    const ia = nodeOrder.get(a.node_id) ?? 999;
    const ib = nodeOrder.get(b.node_id) ?? 999;
    const labelA = a.link || a.user;
    const labelB = b.link || b.user;
    return ia - ib || labelA.localeCompare(labelB, "zh-CN");
  });

  const clients: RelationClient[] = filteredPaths.map((p) => {
    const g = gateMap.get(p.gate_id);
    const stale = isLive && store.stale(p.gate_id);
    const r = pathRate(p);
    const linkName = p.link?.trim() || undefined;
    const displayLabel = map.admin
      ? (linkName ? `${p.user} · ${linkName}` : `${p.user} · ${p.node}`)
      : (linkName ?? p.node);
    const subParts: string[] = [];
    if (p.route === "chain") subParts.push(p.chain ? `链式 · ${p.chain}` : "自建链式");
    else if (p.route === "nodechain") subParts.push("节点链式");
    else subParts.push(p.node);
    if (linkName && p.node && p.route === "nodechain") subParts.push(p.node);
    return {
      id: p.id,
      key: `c:${p.id}`,
      label: displayLabel,
      sub: subParts.join(" · "),
      userId: p.user_id,
      userName: p.user,
      linkId: p.link_id,
      linkName,
      nodeId: p.node_id,
      nodeName: p.node,
      gateId: p.gate_id,
      exitId: p.exit_id,
      chainId: p.chain_id,
      chainName: p.chain,
      routeKind: p.route,
      priority: routePriorityOf(p.route),
      rate: r,
      todayBytes: p.today_bytes,
      enabled: true,
      hasCredential: true,
      staleReason: stale ? reasonOf(p.gate_id, g?.online) : r === null && isLive ? reasonOf(p.gate_id, g?.online) : undefined,
      objectRef: map.admin ? (p.link_id ? { type: "link", id: p.link_id, owner: p.user_id, name: linkName } : { type: "user", id: p.user_id, name: p.user }) : undefined,
    };
  });

  const gates: RelationGate[] = visibleGates.map((g) => {
    const stale = isLive && store.stale(g.id);
    const sReason = stale ? reasonOf(g.id, g.online) : undefined;
    const nodes: RelationNode[] = g.nodes.map((n) => {
      const nodeIdStr = String(n.id);
      let nodeRate: number | null = null;
      if (isLive && !stale) {
        if (n.role === "relay") {
          const relayExits = map.exits.filter((e) => e.to_node === n.id || (e.to_gate === g.id && !e.to_node));
          let saw = false;
          let sum = 0;
          for (const re of relayExits) {
            const val = store.stale(re.from_gate) ? null : store.smooth(store.exits.get(re.id));
            if (val !== null) {
              sum += val;
              saw = true;
            }
          }
          nodeRate = saw ? sum : relayExits.length > 0 ? null : 0;
        } else {
          const nodePaths = filteredPaths.filter((p) => p.node_id === n.id);
          if (nodePaths.length === 0) {
            nodeRate = 0;
          } else {
            let saw = false;
            let sum = 0;
            for (const p of nodePaths) {
              const val = pathRate(p);
              if (val !== null) {
                sum += val;
                saw = true;
              }
            }
            nodeRate = saw ? sum : null;
          }
        }
      }
      return {
        id: nodeIdStr,
        key: `n:${nodeIdStr}`,
        rawId: n.id,
        gateId: g.id,
        role: n.role === "relay" ? "relay" : "client",
        name: n.name,
        protocol: n.protocol,
        network: n.network,
        security: n.security,
        port: n.port,
        kernel: n.kernel,
        enabled: n.enabled !== false,
        rate: nodeRate,
        usersCount: n.users,
        staleReason: sReason,
        raw: n,
        objectRef: map.admin ? { type: "node", id: n.id, name: n.name } : undefined,
      };
    });
    return {
      id: g.id,
      key: `g:${g.id}`,
      name: g.name,
      city: g.place?.known ? g.place.city || g.place.country || "未知" : "位置未知",
      online: g.online,
      stale,
      staleReason: sReason,
      state: g.state,
      nodes,
      raw: g,
      objectRef: map.admin ? { type: "gate", id: g.id, name: g.name } : undefined,
    };
  });

  const activeExitObjs = map.exits.filter((e) => usedExitIds.has(e.id));
  const exitBary = new Map<string, number>();
  for (const ex of activeExitObjs) {
    const srcs: number[] = [];
    for (const p of filteredPaths) if (p.exit_id === ex.id) srcs.push(nodeOrder.get(p.node_id) ?? 999);
    for (const r of filteredRules) if (r.exit_id === ex.id && r.node_id !== undefined) srcs.push(nodeOrder.get(r.node_id) ?? 999);
    exitBary.set(ex.id, srcs.length > 0 ? srcs.reduce((a, b) => a + b, 0) / srcs.length : 999);
  }
  activeExitObjs.sort((a, b) => (exitBary.get(a.id) ?? 999) - (exitBary.get(b.id) ?? 999) || a.label.localeCompare(b.label, "zh-CN"));

  const exits: RelationExit[] = activeExitObjs.map((x) => {
    const fromGate = gateMap.get(x.from_gate);
    const stale = isLive && store.stale(x.from_gate);
    const r = !isLive || stale ? null : store.smooth(store.exits.get(x.id));
    const refId = exitRefOf(x);
    const bindings = x.bindings ?? [];
    const failed = exitHasFailedBinding(bindings, x.from_gate) || exitHasFailedBinding(bindings);
    return {
      id: x.id,
      key: `x:${x.id}`,
      exitRef: refId,
      kind: x.kind,
      label: x.label,
      sub: x.sub || "",
      remark: x.remark,
      port: x.port,
      address: map.admin ? x.address : undefined,
      owner: x.owner,
      fromGate: x.from_gate,
      toGate: x.to_gate,
      toNode: x.to_node,
      tcpOnly: x.probe?.udp === false,
      udpKnown: x.probe?.udp !== undefined && x.probe?.udp !== null,
      enabled: true,
      unused: false,
      bindings,
      failedBinding: failed,
      rate: r,
      staleReason: stale ? reasonOf(x.from_gate, fromGate?.online) : undefined,
      link: x.link,
      raw: x,
      objectRef: map.admin && refId ? { type: "exit", id: refId, name: x.label } : undefined,
    };
  });

  const unusedExits: RelationUnusedExit[] = map.admin
    ? (map.unused_exits ?? []).map((u) => ({
        id: u.id,
        label: u.label,
        kind: u.kind,
        remark: u.remark,
        objectRef: { type: "exit", id: u.id, name: u.label },
      }))
    : [];

  const edges: RelationEdge[] = [];
  for (const p of filteredPaths) {
    const r = pathRate(p);
    const isChain = p.route === "chain";
    edges.push({
      id: `c2n:${p.id}`,
      fromKind: "client",
      fromId: p.id,
      toKind: "node",
      toId: String(p.node_id),
      kind: isChain ? "chain" : "default",
      priority: routePriorityOf(p.route),
      rate: r,
      unknown: isLive && r === null,
      failed: false,
      enabled: true,
      gateId: p.gate_id,
    });
  }

  // 合并同 node+exit+route 的 node→exit 边，速率求和（有任一缺失且全部缺失则保留 null）。
  const n2xGroups = new Map<string, { nodeId: number; gateId: number; exitId: string; isChain: boolean; rate: number | null; saw: boolean }>();
  for (const p of filteredPaths) {
    const isChain = p.route === "chain";
    const key = `${p.node_id}:${p.exit_id}:${isChain ? "chain" : "def"}`;
    const r = pathRate(p);
    let grp = n2xGroups.get(key);
    if (!grp) {
      grp = { nodeId: p.node_id, gateId: p.gate_id, exitId: p.exit_id, isChain, rate: null, saw: false };
      n2xGroups.set(key, grp);
    }
    if (r !== null) {
      grp.rate = (grp.rate ?? 0) + r;
      grp.saw = true;
    }
  }
  for (const [key, grp] of n2xGroups) {
    const ex = exitMap.get(grp.exitId);
    const failed = ex ? exitHasFailedBinding(ex.bindings, grp.gateId) : false;
    edges.push({
      id: `n2x:${key}`,
      fromKind: "node",
      fromId: String(grp.nodeId),
      toKind: "exit",
      toId: grp.exitId,
      kind: grp.isChain ? "chain" : "default",
      priority: grp.isChain ? 0 : 1_000_000,
      label: grp.isChain ? "仅此用户 #0" : failed ? "验证失败" : ex?.to_gate ? "跨 VPS 中转" : undefined,
      rate: grp.saw ? grp.rate : null,
      unknown: isLive && !grp.saw,
      failed,
      enabled: true,
      gateId: grp.gateId,
    });
  }

  for (const rl of filteredRules) {
    const ex = exitMap.get(rl.exit_id);
    const failed = ex ? exitHasFailedBinding(ex.bindings, rl.gate_id) : false;
    const ruleText = rl.label || rl.domain || rl.ip || "分流规则";
    const ruleTitle = rl.domain && rl.ip && !ruleText.includes(rl.ip) ? `${ruleText} / ${rl.ip}` : ruleText;
    const targetNodeIds = rl.node_id !== undefined
      ? [rl.node_id]
      : (gateMap.get(rl.gate_id)?.nodes.filter((n) => n.role !== "relay").map((n) => n.id) ?? []);
    for (const nid of targetNodeIds) {
      edges.push({
        id: `rule:${rl.id}:${nid}`,
        fromKind: "node",
        fromId: String(nid),
        toKind: "exit",
        toId: rl.exit_id,
        kind: "rule",
        priority: rl.priority,
        label: failed ? `${ruleTitle} · 失败` : rl.priority !== undefined ? `${ruleTitle} #${rl.priority}` : ruleTitle,
        rate: null,
        unknown: isLive,
        failed,
        enabled: rl.enabled !== false,
        gateId: rl.gate_id,
        ruleId: rl.id,
        ruleDomain: rl.domain,
        ruleIp: rl.ip,
      });
    }
  }

  // 跨 VPS 中转回环箭头：exit → 目标 VPS 隐藏 relay 节点
  for (const ex of exits) {
    if (!ex.toGate) continue;
    const targetGate = gates.find((g) => g.id === ex.toGate);
    const targetNode = targetGate?.nodes.find((n) => (ex.toNode ? n.rawId === ex.toNode : n.role === "relay")) ?? targetGate?.nodes[0];
    if (!targetNode) continue;
    edges.push({
      id: `relay:${ex.id}`,
      fromKind: "exit",
      fromId: ex.id,
      toKind: "node",
      toId: targetNode.id,
      kind: "relay",
      label: `→ ${targetGate?.name ?? `VPS #${ex.toGate}`}`,
      rate: ex.rate,
      unknown: isLive && ex.rate === null,
      failed: ex.failedBinding,
      enabled: true,
    });
  }

  const alerts: RelationAlert[] = [];
  if (isLive) {
    for (const g of map.gates) {
      if (store.stale(g.id)) {
        const name = g.name?.trim();
        const reason = reasonOf(g.id, g.online);
        alerts.push({ tone: "warn", text: name ? `${name}：${reason}` : reason, targetKey: `g:${g.id}` });
      }
    }
  }
  const seenFailedExitRef = new Set<number | string>();
  for (const x of map.exits) {
    const key = exitRefOf(x) ?? x.id;
    if (seenFailedExitRef.has(key)) continue;
    const fb = (x.bindings ?? []).find((b) => b.status === "failed");
    if (fb) {
      seenFailedExitRef.add(key);
      const fg = gateMap.get(fb.gate_id);
      alerts.push({ tone: "bad", text: `${x.label} 在「${fg?.name ?? `VPS #${fb.gate_id}`}」验证失败，仍用旧配置`, targetKey: `x:${x.id}` });
    }
  }

  return {
    mode: "realtime",
    admin: map.admin,
    range,
    clients,
    gates,
    exits,
    unusedExits,
    edges,
    alerts: mergeRelationAlerts(alerts, map.admin),
    relayTargetGateIds: [...relayTargetGateIds],
    rawMap: map,
    rawPaths: filteredPaths,
    rawRules: filteredRules,
  };
}

// 将单台 VPS 的 /admin/gates/:id/topology 转换为同一套 RelationGraphData。
export function buildTopologyRelation(
  topo: TopologyResponseDTO,
  gate: { id: number; name: string; city?: string; online?: boolean; state?: string },
): RelationGraphData {
  const nodeById = new Map(topo.nodes.map((n) => [n.id, n]));
  const clients: RelationClient[] = [];
  const gateNodes: RelationNode[] = [];
  const exits: RelationExit[] = [];
  const routeNodes = new Map<string, TopologyNodeDTO>();

  const parseNumeric = (raw: string, fallback?: number) => {
    if (typeof fallback === "number" && Number.isFinite(fallback)) return fallback;
    const m = /(\d+)$/.exec(raw);
    return m ? Number(m[1]) : undefined;
  };

  for (const n of topo.nodes) {
    const enabled = n.enabled !== false;
    if (n.kind === "user") {
      const uid = parseNumeric(n.id, n.raw_id);
      const hasCred = n.has_credential !== false;
      clients.push({
        id: n.id,
        key: `c:${n.id}`,
        label: n.label,
        sub: hasCred ? (n.sub || (enabled ? "已授权" : "已停用")) : "已授权 · 未建凭据",
        userId: uid,
        userName: n.label,
        routeKind: "grant",
        rate: null,
        todayBytes: null,
        enabled,
        hasCredential: hasCred,
        objectRef: uid ? { type: "user", id: uid, name: n.label } : undefined,
      });
    } else if (n.kind === "node") {
      const nid = parseNumeric(n.id, n.raw_id);
      const isRelay = n.role === "relay";
      const portMatch = /:(\d+)/.exec(n.sub ?? "");
      gateNodes.push({
        id: n.id,
        key: `n:${n.id}`,
        rawId: nid,
        gateId: gate.id,
        role: isRelay ? "relay" : "client",
        name: n.label,
        protocol: isRelay ? "中转 · UoT" : (n.sub?.split(" ")[0] || "node"),
        port: portMatch ? Number(portMatch[1]) : null,
        enabled,
        rate: null,
        objectRef: nid ? { type: "node", id: nid, name: n.label } : undefined,
      });
    } else if (n.kind === "route") {
      routeNodes.set(n.id, n);
    } else if (n.kind === "exit") {
      const eid = parseNumeric(n.id, n.raw_id);
      exits.push({
        id: n.id,
        key: `x:${n.id}`,
        exitRef: eid,
        kind: n.sub || "exit",
        label: n.label,
        sub: n.sub || "",
        owner: "admin",
        fromGate: gate.id,
        toGate: n.to_gate,
        toNode: n.to_node,
        tcpOnly: false,
        udpKnown: false,
        enabled,
        unused: false,
        bindings: [],
        failedBinding: false,
        rate: null,
        link: n.link,
        objectRef: eid ? { type: "exit", id: eid, name: n.label } : undefined,
      });
    }
  }

  // 将 route 中间节点折叠成带优先级与语义标签的直连边（node → exit），同时保留 user → route 关联。
  const edges: RelationEdge[] = [];
  const routeIncomingNodes = new Map<string, string[]>();
  const routeOutgoingExits = new Map<string, string[]>();
  const routeIncomingUsers = new Map<string, string[]>();

  for (const e of topo.edges) {
    const src = nodeById.get(e.from);
    const dst = nodeById.get(e.to);
    if (!src || !dst) continue;
    const edgeEnabled = e.enabled !== false && src.enabled !== false && dst.enabled !== false;

    if (dst.kind === "route") {
      if (src.kind === "node") {
        const list = routeIncomingNodes.get(dst.id) ?? [];
        list.push(src.id);
        routeIncomingNodes.set(dst.id, list);
      } else if (src.kind === "user") {
        const list = routeIncomingUsers.get(dst.id) ?? [];
        list.push(src.id);
        routeIncomingUsers.set(dst.id, list);
      }
      continue;
    }
    if (src.kind === "route" && dst.kind === "exit") {
      const list = routeOutgoingExits.get(src.id) ?? [];
      list.push(dst.id);
      routeOutgoingExits.set(src.id, list);
      continue;
    }
    if (src.kind === "user" && dst.kind === "node") {
      edges.push({
        id: `u2n:${e.from}:${e.to}`,
        fromKind: "client",
        fromId: e.from,
        toKind: "node",
        toId: e.to,
        kind: e.kind ?? "grant",
        priority: e.priority,
        label: e.label ?? (src.has_credential === false ? "未建凭据" : undefined),
        rate: null,
        unknown: false,
        failed: false,
        enabled: edgeEnabled,
        noCredential: src.has_credential === false,
        gateId: gate.id,
      });
    } else if (src.kind === "node" && dst.kind === "exit") {
      edges.push({
        id: `n2x:${e.from}:${e.to}:${e.kind ?? "default"}`,
        fromKind: "node",
        fromId: e.from,
        toKind: "exit",
        toId: e.to,
        kind: e.kind ?? "default",
        priority: e.priority ?? 1_000_000,
        label: e.label ?? (dst.to_gate ? `跨 VPS 中转` : "默认出口 #1000000"),
        rate: null,
        unknown: false,
        failed: false,
        enabled: edgeEnabled,
        gateId: gate.id,
      });
    } else if (src.kind === "exit" && dst.kind === "node") {
      edges.push({
        id: `relay:${e.from}:${e.to}`,
        fromKind: "exit",
        fromId: e.from,
        toKind: "node",
        toId: e.to,
        kind: "relay",
        label: e.label,
        rate: null,
        unknown: false,
        failed: false,
        enabled: edgeEnabled,
        gateId: gate.id,
      });
    }
  }

  for (const [rid, rNode] of routeNodes) {
    const isChain = rid.startsWith("chain-") || rNode.object_type === "chain" || rNode.label.includes("链式");
    const kind: RelationEdgeKind = isChain ? "chain" : "rule";
    const priority = rNode.priority ?? (isChain ? 0 : undefined);
    const labelText = rNode.enabled === false
      ? `${rNode.label}（已停用）`
      : priority !== undefined
        ? `${rNode.label} #${priority}`
        : rNode.label;
    const fromNodes = routeIncomingNodes.get(rid) ?? [];
    const toExits = routeOutgoingExits.get(rid) ?? [];
    const userIds = routeIncomingUsers.get(rid) ?? [];
    for (const nid of fromNodes) {
      for (const xid of toExits) {
        edges.push({
          id: `r:${rid}:${nid}:${xid}`,
          fromKind: "node",
          fromId: nid,
          toKind: "exit",
          toId: xid,
          kind,
          priority,
          label: userIds.length > 0 ? `${labelText} · ${userIds.length} 人` : labelText,
          rate: null,
          unknown: false,
          failed: false,
          enabled: rNode.enabled !== false,
          gateId: gate.id,
        });
      }
    }
  }

  return {
    mode: "topology",
    admin: true,
    range: "live",
    clients,
    gates: [
      {
        id: gate.id,
        key: `g:${gate.id}`,
        name: gate.name,
        city: gate.city || "配置视图",
        online: gate.online ?? true,
        stale: false,
        state: gate.state,
        nodes: gateNodes,
        objectRef: { type: "gate", id: gate.id, name: gate.name },
      },
    ],
    exits,
    unusedExits: [],
    edges,
    alerts: [],
    relayTargetGateIds: [],
  };
}

// 悬停/选中高亮：点亮与焦点对象相连的完整路径。
export function computeHighlightKeys(key: string | null, graph: RelationGraphData): HighlightSet {
  const out: HighlightSet = { clients: new Set(), gates: new Set(), nodes: new Set(), exits: new Set(), edges: new Set() };
  if (!key) return out;
  const kind = key.slice(0, 2);
  const id = key.slice(2);

  const nodeToGate = new Map<string, number>();
  for (const g of graph.gates) for (const n of g.nodes) nodeToGate.set(n.id, g.id);

  const lightEdge = (e: RelationEdge) => {
    out.edges.add(e.id);
    if (e.fromKind === "client") out.clients.add(e.fromId);
    if (e.fromKind === "node") {
      out.nodes.add(e.fromId);
      const gid = nodeToGate.get(e.fromId);
      if (gid !== undefined) out.gates.add(gid);
    }
    if (e.fromKind === "exit") out.exits.add(e.fromId);
    if (e.toKind === "node") {
      out.nodes.add(e.toId);
      const gid = nodeToGate.get(e.toId);
      if (gid !== undefined) out.gates.add(gid);
    }
    if (e.toKind === "exit") out.exits.add(e.toId);
  };

  if (kind === "c:") {
    out.clients.add(id);
    const hitNodes = new Set<string>();
    for (const e of graph.edges) {
      if (e.fromKind === "client" && e.fromId === id) {
        lightEdge(e);
        if (e.toKind === "node") hitNodes.add(e.toId);
      }
    }
    const client = graph.clients.find((c) => c.id === id);
    for (const e of graph.edges) {
      if (e.fromKind === "node" && hitNodes.has(e.fromId)) {
        if (!client?.exitId || e.toId === client.exitId) {
          lightEdge(e);
          if (e.toKind === "exit") {
            for (const re of graph.edges) {
              if (re.kind === "relay" && re.fromId === e.toId) lightEdge(re);
            }
          }
        }
      }
    }
  } else if (kind === "g:") {
    const gid = Number(id);
    out.gates.add(gid);
    const gNodes = new Set(graph.gates.find((g) => g.id === gid)?.nodes.map((n) => n.id) ?? []);
    for (const e of graph.edges) {
      if ((e.fromKind === "node" && gNodes.has(e.fromId)) || (e.toKind === "node" && gNodes.has(e.toId))) {
        lightEdge(e);
      }
    }
  } else if (kind === "n:") {
    out.nodes.add(id);
    const gid = nodeToGate.get(id);
    if (gid !== undefined) out.gates.add(gid);
    for (const e of graph.edges) {
      if ((e.fromKind === "node" && e.fromId === id) || (e.toKind === "node" && e.toId === id)) {
        lightEdge(e);
      }
    }
  } else if (kind === "x:") {
    out.exits.add(id);
    const hitNodes = new Set<string>();
    for (const e of graph.edges) {
      if ((e.toKind === "exit" && e.toId === id) || (e.fromKind === "exit" && e.fromId === id)) {
        lightEdge(e);
        if (e.fromKind === "node") hitNodes.add(e.fromId);
      }
    }
    for (const e of graph.edges) {
      if (e.fromKind === "client" && hitNodes.has(e.toId)) lightEdge(e);
    }
  }
  return out;
}

// 标签居中于中右栏间隙并垂直防重叠（单调递增，避免死循环）。
export function placeEdgeLabels(items: readonly EdgeLabelInput[], gapMidX: number, gateRightX: number, minGap = 23): EdgeLabelPlaced[] {
  const placed: EdgeLabelPlaced[] = items.map((it) => ({
    ...it,
    x: it.x > gateRightX - 9 ? gapMidX : it.x,
  }));
  placed.sort((a, b) => a.y - b.y || a.id.localeCompare(b.id));
  for (let i = 1; i < placed.length; i++) {
    for (let j = 0; j < i; j++) {
      if (Math.abs(placed[i].x - placed[j].x) < 121 && Math.abs(placed[i].y - placed[j].y) < minGap) {
        placed[i].y = placed[j].y + minGap;
      }
    }
  }
  return placed;
}

export function buildRelationTableRows(graph: RelationGraphData): RelationTableRow[] {
  const gateMap = new Map(graph.gates.map((g) => [g.id, g]));
  const exitMap = new Map(graph.exits.map((x) => [x.id, x]));
  const rows: RelationTableRow[] = [];

  for (const c of graph.clients) {
    const g = c.gateId !== undefined ? gateMap.get(c.gateId) : undefined;
    const x = c.exitId ? exitMap.get(c.exitId) : undefined;
    const bind = x?.bindings.find((b) => b.gate_id === c.gateId) ?? x?.bindings[0];
    const isChain = c.routeKind === "chain";
    rows.push({
      id: `c:${c.id}`,
      targetKey: c.key,
      client: c.label,
      clientSub: c.hasCredential ? (c.linkName || c.sub) : "已授权 · 未建凭据",
      gate: g?.name?.trim() || "未知",
      node: c.nodeName ?? (graph.mode === "topology" ? "配置关系" : "未知"),
      routeKind: isChain ? "chain" : "default",
      routeText: isChain ? `仅此用户 · ${c.chainName || "链式"}` : c.routeKind === "nodechain" ? "节点链式" : c.routeKind === "grant" ? "节点授权" : "默认出口",
      priority: c.priority ?? null,
      exit: x?.label ?? (graph.mode === "topology" ? "见关系图" : "未知"),
      exitSub: x?.sub ?? "",
      bindingStatus: bind?.status ?? "unknown",
      rate: c.rate,
      todayBytes: c.todayBytes,
      enabled: c.enabled,
      staleReason: c.staleReason,
    });
  }

  for (const e of graph.edges) {
    if (e.kind !== "rule") continue;
    const g = e.gateId !== undefined ? gateMap.get(e.gateId) : undefined;
    const n = g?.nodes.find((item) => item.id === e.fromId);
    const x = exitMap.get(e.toId);
    const bind = x?.bindings.find((b) => b.gate_id === e.gateId) ?? x?.bindings[0];
    rows.push({
      id: `r:${e.id}`,
      targetKey: x ? x.key : n ? n.key : `g:${e.gateId ?? 0}`,
      client: "服务端分流",
      clientSub: e.label || "分流规则",
      gate: g?.name?.trim() || "未知",
      node: n?.name ?? e.fromId,
      routeKind: "rule",
      routeText: e.priority !== undefined ? `分流 #${e.priority}` : "服务端分流",
      priority: e.priority ?? null,
      exit: x?.label ?? "未知",
      exitSub: x?.sub ?? "",
      bindingStatus: bind?.status ?? "unknown",
      rate: e.rate,
      todayBytes: null,
      enabled: e.enabled,
    });
  }

  return rows;
}

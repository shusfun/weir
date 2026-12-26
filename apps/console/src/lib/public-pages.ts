// 公开页卡片与订阅兼容性告警纯函数（零运行时依赖，供控制台与 node --test 共用）。

export interface PageCard {
  id?: string;
  profile_id: number;
  target: string;
  title: string;
}

export interface PublicSubscriptionCard {
  id?: string;
  title: string;
  target: string;
  expires_at: number;
  path: string;
}

export interface GuideSubscriptionItem {
  id?: string;
  title: string;
  target: string;
  expiresAt: number;
  url: string;
}

// 保留已有卡片的稳定 id（去除首尾空白）；新增或空 id 不输出 id 键，交给后端生成。
export function normalizePageCard(card: PageCard): PageCard {
  const id = typeof card.id === "string" ? card.id.trim() : "";
  const base: PageCard = {
    profile_id: card.profile_id,
    target: card.target,
    title: card.title,
  };
  return id ? { id, ...base } : base;
}

export function serializePageCards(cards: readonly PageCard[] | null | undefined): PageCard[] {
  if (!Array.isArray(cards) || cards.length === 0) return [];
  return cards.map(normalizePageCard);
}

export function movePageCard<T>(cards: readonly T[], from: number, to: number): T[] {
  if (from === to || from < 0 || to < 0 || from >= cards.length || to >= cards.length) {
    return [...cards];
  }
  const next = [...cards];
  const [item] = next.splice(from, 1);
  next.splice(to, 0, item);
  return next;
}

// 公开页订阅下载项一律取自后端返回的 path 与 id；缺 path 时跳过，绝不按下标拼地址。
export function toGuideSubscriptions(
  items: readonly PublicSubscriptionCard[] | null | undefined,
): GuideSubscriptionItem[] {
  if (!Array.isArray(items) || items.length === 0) return [];
  const out: GuideSubscriptionItem[] = [];
  for (const item of items) {
    const path = typeof item.path === "string" ? item.path.trim() : "";
    if (!path) continue;
    const id = typeof item.id === "string" ? item.id.trim() : "";
    const entry: GuideSubscriptionItem = {
      title: item.title,
      target: item.target,
      expiresAt: item.expires_at,
      url: path,
    };
    out.push(id ? { id, ...entry } : entry);
  }
  return out;
}

export interface CompatibilityWarning {
  id?: string;
  name?: string;
  reason: string;
}

export interface CompatibilityExcludedNode {
  ref?: string;
  name: string;
  protocol?: string;
  reason: string;
}

export interface CompatibilityReport {
  target: string;
  included_nodes: number;
  excluded_nodes: CompatibilityExcludedNode[];
  affected_groups: { name: string; removed: boolean; reason: string }[];
  warnings?: CompatibilityWarning[];
  affected_rules: { name?: string; reason: string }[];
}

export interface GroupedCompatibilityWarning {
  key: string;
  name: string;
  reason: string;
  nodeNames: string[];
  nodeCount: number;
  hiddenCount: number;
  text: string;
}

const nodeWarningRefPattern = /^(?:node|chain):\d+(?::edge:[^:\s]+)?$/;

// 只读取后端已提供的 ref 与显示名 name（绝不读取 gate_name 或 IP）。
export function buildNodeRefNameMap(
  lines: readonly { ref: string; name: string }[] | null | undefined,
  ranking?: readonly { ref: string; name: string }[] | null | undefined,
): ReadonlyMap<string, string> {
  const map = new Map<string, string>();
  const add = (items: readonly { ref: string; name: string }[] | null | undefined) => {
    if (!Array.isArray(items)) return;
    for (const item of items) {
      if (!item || typeof item.ref !== "string" || typeof item.name !== "string") continue;
      const ref = item.ref.trim();
      const name = item.name.trim();
      if (ref && name && !map.has(ref)) map.set(ref, name);
    }
  };
  add(lines);
  add(ranking);
  return map;
}

function resolveWarningNodeName(id: string, nodeNames?: ReadonlyMap<string, string>): string {
  if (!nodeNames) return "";
  const exact = nodeNames.get(id);
  if (exact) return exact;
  // 边缘入口候选引用格式为 node:<id>:edge:<code> 或 chain:<id>:edge:<code>，回落到基础节点显示名（不暴露候选代码）。
  const edgeIdx = id.indexOf(":edge:");
  if (edgeIdx > 0) return nodeNames.get(id.slice(0, edgeIdx)) ?? "";
  return "";
}

export function formatCompatibilityWarning(warning: {
  name?: string | null;
  reason?: string | null;
}): string {
  const name = typeof warning.name === "string" ? warning.name.trim() : "";
  const reason = typeof warning.reason === "string" ? warning.reason.trim() : "";
  if (name && reason) return `${name}：${reason}`;
  return reason || name;
}

function formatGroupedWarningText(
  name: string,
  reason: string,
  nodeNames: readonly string[],
  unresolvedCount: number,
  maxVisible: number,
): string {
  let scope = "";
  if (nodeNames.length > 0) {
    scope =
      nodeNames.length <= maxVisible
        ? nodeNames.join("、")
        : `${nodeNames.slice(0, maxVisible).join("、")} 等 ${nodeNames.length} 个节点`;
  } else if (unresolvedCount > 1) {
    scope = `${unresolvedCount} 个节点`;
  }
  if (!scope) return formatCompatibilityWarning({ name, reason });
  if (name && reason) return `${name}（${scope}）：${reason}`;
  return `${reason || name}（${scope}）`;
}

// 按告警类型与原因合并节点级告警，展示后端提供的节点显示名；缺映射时不泄露原始 node:id / chain:id。
export function groupCompatibilityWarnings(
  warnings: readonly CompatibilityWarning[] | null | undefined,
  options?: { nodeNames?: ReadonlyMap<string, string>; maxVisible?: number },
): GroupedCompatibilityWarning[] {
  if (!Array.isArray(warnings) || warnings.length === 0) return [];
  const rawMax = options?.maxVisible;
  const maxVisible = typeof rawMax === "number" && Number.isFinite(rawMax) ? Math.max(1, Math.floor(rawMax)) : 3;
  const nodeNamesMap = options?.nodeNames;

  type Bucket = {
    key: string;
    name: string;
    reason: string;
    nodeNames: string[];
    nodeNameSet: Set<string>;
    unresolvedRefs: Set<string>;
  };

  const out: Bucket[] = [];
  const nodeBuckets = new Map<string, Bucket>();

  for (const warning of warnings) {
    if (!warning) continue;
    const name = typeof warning.name === "string" ? warning.name.trim() : "";
    const reason = typeof warning.reason === "string" ? warning.reason.trim() : "";
    if (!name && !reason) continue;

    const id = typeof warning.id === "string" ? warning.id.trim() : "";
    const isNodeScoped = id.length > 0 && nodeWarningRefPattern.test(id);
    if (!isNodeScoped) {
      out.push({
        key: `single-${out.length}`,
        name,
        reason,
        nodeNames: [],
        nodeNameSet: new Set(),
        unresolvedRefs: new Set(),
      });
      continue;
    }

    const bucketKey = `${name}\0${reason}`;
    let bucket = nodeBuckets.get(bucketKey);
    if (!bucket) {
      bucket = {
        key: `node-${nodeBuckets.size}`,
        name,
        reason,
        nodeNames: [],
        nodeNameSet: new Set(),
        unresolvedRefs: new Set(),
      };
      nodeBuckets.set(bucketKey, bucket);
      out.push(bucket);
    }

    const displayName = resolveWarningNodeName(id, nodeNamesMap);
    if (displayName) {
      if (!bucket.nodeNameSet.has(displayName)) {
        bucket.nodeNameSet.add(displayName);
        bucket.nodeNames.push(displayName);
      }
    } else {
      bucket.unresolvedRefs.add(id);
    }
  }

  return out.map((bucket) => {
    const unresolvedCount = bucket.unresolvedRefs.size;
    const nodeCount = bucket.nodeNames.length > 0 ? bucket.nodeNames.length : unresolvedCount;
    const hiddenCount = bucket.nodeNames.length > maxVisible ? bucket.nodeNames.length - maxVisible : 0;
    return {
      key: bucket.key,
      name: bucket.name,
      reason: bucket.reason,
      nodeNames: bucket.nodeNames,
      nodeCount,
      hiddenCount,
      text: formatGroupedWarningText(bucket.name, bucket.reason, bucket.nodeNames, unresolvedCount, maxVisible),
    };
  });
}

// 复用 groupCompatibilityWarnings 合并与折叠遗漏节点，保持 Surge/QuanX 等格式的展示与 Egern 告警一致。
export function groupExcludedNodes(
  excludedNodes: readonly CompatibilityExcludedNode[] | null | undefined,
  options?: { nodeNames?: ReadonlyMap<string, string>; maxVisible?: number },
): GroupedCompatibilityWarning[] {
  if (!Array.isArray(excludedNodes) || excludedNodes.length === 0) return [];
  const mergedNames = new Map<string, string>(options?.nodeNames);
  const warnings: CompatibilityWarning[] = [];
  let syntheticSeq = 1;

  for (const node of excludedNodes) {
    if (!node) continue;
    const reason = typeof node.reason === "string" ? node.reason.trim() : "";
    const fallbackName = typeof node.name === "string" ? node.name.trim() : "";
    if (!reason && !fallbackName) continue;

    const rawRef = typeof node.ref === "string" ? node.ref.trim() : "";
    if (rawRef && nodeWarningRefPattern.test(rawRef)) {
      if (fallbackName && !resolveWarningNodeName(rawRef, mergedNames)) {
        mergedNames.set(rawRef, fallbackName);
      }
      warnings.push({ id: rawRef, name: "", reason });
      continue;
    }

    if (fallbackName) {
      // 无标准 node:/chain: ref 时生成内部占位 ref 并同步写入局部映射，保证按原因合并且不泄露占位符。
      let syntheticRef = `node:${syntheticSeq++}`;
      while (mergedNames.has(syntheticRef)) syntheticRef = `node:${syntheticSeq++}`;
      mergedNames.set(syntheticRef, fallbackName);
      warnings.push({ id: syntheticRef, name: "", reason });
      continue;
    }

    warnings.push({ name: "", reason });
  }

  return groupCompatibilityWarnings(warnings, {
    nodeNames: mergedNames,
    maxVisible: options?.maxVisible,
  });
}

// 从 []CompatibilityReport 中取出带非空 warnings 的报告；传入 target 时只保留匹配目标格式的那一项。
export function compatibilityWarningReports(
  reports: readonly CompatibilityReport[] | null | undefined,
  target?: string,
): { target: string; warnings: CompatibilityWarning[] }[] {
  if (!Array.isArray(reports) || reports.length === 0) return [];
  const out: { target: string; warnings: CompatibilityWarning[] }[] = [];
  for (const report of reports) {
    if (!report || typeof report.target !== "string") continue;
    if (target !== undefined && report.target !== target) continue;
    const rawWarnings: readonly CompatibilityWarning[] = Array.isArray(report.warnings) ? report.warnings : [];
    const warnings = rawWarnings.filter(
      (w) => w && formatCompatibilityWarning(w).length > 0,
    );
    if (warnings.length > 0) {
      out.push({ target: report.target, warnings });
    }
  }
  return out;
}

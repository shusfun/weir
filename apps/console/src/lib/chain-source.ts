// 链式代理来源选项映射与选择状态纯函数（零运行时依赖，供 SourcePicker 与 node --test 共用）。

export interface SourceChoice {
  source_id?: number;
  ref?: string;
  mode?: "node" | "filter";
  match?: string;
  identity?: string;
  insecure_identities?: string[];
}

export interface SourceNode {
  identity: string;
  name: string;
  requires_confirmation: boolean;
}

export interface SourceOption {
  kind: "source" | "catalog";
  id: number;
  ref?: string;
  name: string;
  nodes: string[];
  node_items: SourceNode[];
}

export function isAdminSourcePath(path: string): boolean {
  return path.startsWith("/admin/chain-sources");
}

export function isCatalogMode(options: readonly SourceOption[], path: string): boolean {
  if (options.length > 0) return options[0].kind === "catalog";
  return !isAdminSourcePath(path);
}

export function sourceOptionKey(option: SourceOption): string {
  if (option.kind === "catalog") return option.ref || `catalog:${option.id}`;
  return `source:${option.id}`;
}

export function findSelectedSource(
  options: readonly SourceOption[],
  value: SourceChoice,
): SourceOption | undefined {
  return options.find((o) =>
    o.kind === "catalog"
      ? Boolean(value.ref) && o.ref === value.ref
      : Boolean(value.source_id) && o.id === value.source_id,
  );
}

export function applySourceSelection(
  prev: SourceChoice,
  option: SourceOption,
): SourceChoice {
  if (option.kind === "catalog") {
    const node = option.node_items[0];
    return {
      ...prev,
      source_id: undefined,
      ref: option.ref,
      mode: "node",
      match: node?.name ?? option.name,
      identity: node?.identity ?? "",
      insecure_identities: [],
    };
  }
  return {
    ...prev,
    source_id: option.id,
    ref: undefined,
    match: "",
    identity: "",
    insecure_identities: [],
  };
}

export function matchSourceNodes(
  nodes: readonly SourceNode[],
  mode: string,
  value: SourceChoice,
): SourceNode[] | null {
  if (mode !== "filter") {
    return nodes.filter((n) => (value.identity ? n.identity === value.identity : n.name === value.match));
  }
  if (!value.match) return [];
  try {
    const re = new RegExp(value.match);
    return nodes.filter((n) => re.test(n.name));
  } catch {
    return null;
  }
}

export function isLegacyDeletedGroupError(reason?: string | null): boolean {
  return typeof reason === "string" && reason.includes("来源订阅组已删除");
}

export function formatSourceSummaryText(
  choice?: { ref?: string; mode?: string; match?: string } | null,
  resolved?: { resolved: string[] | null } | null,
): string {
  const names = resolved?.resolved ?? null;
  if (choice?.ref) {
    const label = choice.match || names?.[0] || "已授权机场节点";
    return `机场节点「${label}」${names === null ? "（还没有解析到可用节点，暂时丢弃）" : ""}`;
  }
  if (choice?.mode === "filter") {
    return `订阅节点 一组「${choice?.match ?? ""}」${names === null ? "（还没有解析到可用节点，暂时丢弃）" : `（${names.length} 个，内核自动选择与切换）`}`;
  }
  return `订阅节点 「${choice?.match ?? ""}」${names === null ? "（还没有解析到可用节点，暂时丢弃）" : ""}`;
}

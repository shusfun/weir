export interface MemberGateOption {
  id: number;
  name: string;
}

const ENTRY_GATE_FALLBACK = "入口节点";

/** 返回可见的入口名称；缺失或空串时回退为「入口节点」。 */
export function displayGateName(name?: string | null): string {
  const trimmed = typeof name === "string" ? name.trim() : "";
  return trimmed || ENTRY_GATE_FALLBACK;
}

/**
 * 从普通用户 /me/nodes 响应构建可选入口列表：
 * - 有 gate_name 时保留去空白后的值；
 * - 缺失时单台显示「入口节点」，多台按顺序编号「入口节点 1」「入口节点 2」，避免暴露 VPS 编号或真名。
 */
export function buildMemberGateOptions(
  items: ReadonlyArray<{ gate_id?: number | null; gate_name?: string | null }>,
): MemberGateOption[] {
  const byId = new Map<number, string>();
  for (const item of items) {
    if (typeof item.gate_id !== "number" || item.gate_id <= 0) continue;
    const existing = byId.get(item.gate_id) ?? "";
    const candidate = typeof item.gate_name === "string" ? item.gate_name.trim() : "";
    if (!existing || candidate) {
      byId.set(item.gate_id, existing || candidate);
    }
  }
  const entries = [...byId.entries()];
  const missingCount = entries.filter(([, name]) => !name).length;
  let seq = 0;
  return entries.map(([id, name]) => {
    if (name) return { id, name };
    seq += 1;
    return {
      id,
      name: missingCount > 1 ? `${ENTRY_GATE_FALLBACK} ${seq}` : ENTRY_GATE_FALLBACK,
    };
  });
}

export function formatNodeMetaParts(node: {
  protocol?: string;
  network?: string;
  security?: string;
  gate_name?: string;
  host?: string;
  port?: number | null;
  relay?: boolean;
}): string[] {
  const protocol = node.relay
    ? "隐藏中转 · 内部 UoT"
    : [
        node.protocol?.trim().toUpperCase() || "",
        node.network && node.network !== "tcp" ? node.network.trim().toUpperCase() : "",
        node.security === "reality" ? "REALITY" : "",
      ]
        .filter(Boolean)
        .join(" + ");
  const host = typeof node.host === "string" ? node.host.trim() : "";
  const port = typeof node.port === "number" && node.port > 0 ? node.port : null;
  const endpoint = node.relay
    ? ""
    : host
      ? `${host.includes(":") ? `[${host}]` : host}${port ? `:${port}` : ""}`
      : port
        ? `:${port}`
        : "";
  const gateName = typeof node.gate_name === "string" ? node.gate_name.trim() : "";
  return [protocol, gateName, endpoint].filter(Boolean);
}

const healthText: Record<string, string> = { ok: "可用", down: "不可用", unknown: "未知" };
const gateText: Record<string, string> = { online: "在线", offline: "离线", unknown: "未知" };

export function formatProxyLineMeta(line: {
  ref?: string | null;
  gate_name?: string | null;
  health?: string | null;
  gate_status?: string | null;
}): string {
  if (line.ref && (line.ref.startsWith("source:") || line.ref.startsWith("manual:"))) {
    const health = line.health ? healthText[line.health] ?? "未知" : "未知";
    return `机场节点 · 健康${health} · 速率未知`;
  }
  const gateName = typeof line.gate_name === "string" ? line.gate_name.trim() : "";
  const health = line.health ? healthText[line.health] ?? "未知" : "未知";
  const status = line.gate_status ? gateText[line.gate_status] : "";
  return [gateName, `节点${health}`, status ? `VPS ${status}` : ""].filter(Boolean).join(" · ");
}

export function formatProxyMemberLabel(
  line: { name?: string | null; gate_name?: string | null } | undefined,
  fallbackRef: string,
): string {
  if (!line) return fallbackRef;
  const name = typeof line.name === "string" ? line.name.trim() : "";
  const gateName = typeof line.gate_name === "string" ? line.gate_name.trim() : "";
  if (!name) return gateName || fallbackRef;
  return gateName ? `${name}（${gateName}）` : name;
}

export function formatOmittedLineMeta(line: {
  available?: boolean;
  why?: string | null;
  gate_name?: string | null;
}): string {
  if (!line.available) return (typeof line.why === "string" && line.why.trim()) || "线路不可输出";
  const gateName = typeof line.gate_name === "string" ? line.gate_name.trim() : "";
  return [gateName, "已隐藏单独显示"].filter(Boolean).join(" · ");
}

export function formatGroupGateTitle(
  gateName: string | null | undefined,
  index: number,
  total: number,
): string {
  const trimmed = typeof gateName === "string" ? gateName.trim() : "";
  if (trimmed) return trimmed;
  return total > 1 ? `${ENTRY_GATE_FALLBACK} ${index + 1}` : ENTRY_GATE_FALLBACK;
}

export function formatBatchProbeLocation(
  item: { location?: string | null; gate_name?: string | null },
  mask: (text: string) => string = (text) => text,
): string {
  if (item.location === "gate") {
    return mask(displayGateName(item.gate_name));
  }
  if (item.location === "center") {
    return "控制中心";
  }
  return "未知";
}

export function formatPlaceSummary(place?: {
  known?: boolean;
  country?: string | null;
  city?: string | null;
  org?: string | null;
  asn?: number | null;
} | null): string {
  if (!place || !place.known) return "";
  const parts = [
    typeof place.country === "string" ? place.country.trim() : "",
    typeof place.city === "string" ? place.city.trim() : "",
    typeof place.org === "string" ? place.org.trim() : "",
    typeof place.asn === "number" && place.asn > 0 ? `AS${place.asn}` : "",
  ].filter(Boolean);
  return parts.join(" · ");
}

/** 按管理员 gate_id 或普通用户匿名 entry_group 生成线路分桶键。 */
export function proxyLineBucketKey(line: { gate_id?: number | null; entry_group?: string | null }): string {
  return line.gate_id != null ? `gate:${line.gate_id}` : (line.entry_group?.trim() || "default");
}

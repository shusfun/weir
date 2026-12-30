// 对象类型与纯函数：与中心 internal/center/objects.go、object_context.go、object_health.go 一一对应。
// 此文件保持纯 TS（零运行时外部依赖），方便 node --test 直接导入校验；查询 hooks 由 lib/objects.ts 统一导出。

export type ObjectType =
  | "account_plan"
  | "access_code"
  | "proxy_group"
  | "center"
  | "exit"
  | "edge_pool"
  | "route"
  | "gate"
  | "node"
  | "user"
  | "link"
  | "client_device"
  | "chain"
  | "driver"
  | "kernel"
  | "source"
  | "profile"
  | "page"
  | "cert"
  | "audit";

export interface ObjectRef {
  type: ObjectType;
  // 数字编号的对象填 id；驱动（名称）、内核（内核名，或「内核@版本」指某个版本）、公开页面（地址名）填 key
  id?: number;
  key?: string;
  name?: string;
  // 链接、链式代理所属的用户
  owner?: number;
}

export const objectLabels: Record<ObjectType, string> = {
  account_plan: "套餐预设",
  access_code: "兑换码",
  center: "中心",
  proxy_group: "策略分组",
  exit: "落地代理",
  edge_pool: "CF 优选池",
  route: "服务端路由",
  gate: "VPS",
  node: "节点",
  user: "用户",
  link: "订阅链接",
  client_device: "客户端设备",
  chain: "链式线路",
  driver: "内核驱动",
  kernel: "内核版本",
  source: "机场订阅源",
  profile: "机场订阅组",
  page: "公开页面",
  cert: "证书",
  audit: "审计记录",
};

export const objectTypes = Object.keys(objectLabels) as ObjectType[];

export function objectKey(ref: ObjectRef): string {
  return ref.key ?? (ref.id !== undefined ? String(ref.id) : "");
}

// focusValue 是列表行上的 data-object 值，也是 ?focus= 的值。
export function focusValue(ref: ObjectRef): string {
  return `${ref.type}:${objectKey(ref)}`;
}

// objectHref 按角色生成对象唯一归宿地址。
// 管理员（默认）返回 string；普通用户无归宿的类型返回 null（调用方渲染纯文本）。
export function objectHref(ref: ObjectRef): string;
export function objectHref(ref: ObjectRef, options: { admin: true }): string;
export function objectHref(ref: ObjectRef, options: { admin: false }): string | null;
export function objectHref(ref: ObjectRef, options: { admin: boolean }): string | null;
export function objectHref(ref: ObjectRef, options?: { admin?: boolean }): string | null {
  const admin = options?.admin ?? true;
  const k = encodeURIComponent(objectKey(ref));
  const focus = "focus=" + encodeURIComponent(focusValue(ref));

  if (!admin) {
    switch (ref.type) {
      case "link":
        return `/links?${focus}`;
      case "client_device":
        return `/my/devices?device=${k}`;
      case "node":
        return `/my/nodes?${focus}`;
      case "exit":
        return `/my/exits?${focus}`;
      case "chain":
        return `/my/exits?${focus}`;
      case "proxy_group": {
        const raw = ref.key ?? (ref.owner !== undefined && ref.id !== undefined ? `${ref.owner}:${ref.id}` : objectKey(ref));
        const parts = raw.split(":");
        const local = encodeURIComponent(parts.length > 1 ? parts[1] : parts[0]);
        return `/proxy?proxy_group=${local}`;
      }
      case "gate":
      case "user":
      case "edge_pool":
      case "route":
      case "source":
      case "profile":
      case "driver":
      case "kernel":
      case "cert":
      case "audit":
      case "center":
      case "account_plan":
      case "access_code":
      case "page":
        return null;
    }
  }

  switch (ref.type) {
    case "account_plan":
      return `/codes?tab=plans&plan=${k}`;
    case "access_code":
      return `/codes?tab=codes&code=${k}&${focus}`;
    case "proxy_group": {
      const [owner, local] = (ref.key ?? `${ref.owner}:${ref.id}`).split(":");
      return `/proxy?user=${owner}&proxy_group=${local}`;
    }
    case "center":
      return "/ops/observe?tab=resources";
    case "exit":
      return `/proxies?exit=${k}`;
    case "edge_pool":
      return `/edge-pools?pool=${k}`;
    case "route":
      return ref.owner ? `/gates?gate=${ref.owner}&view=routes&${focus}` : `/gates?view=routes&${focus}`;
    case "gate":
      return `/gates?gate=${k}`;
    case "node":
      return `/gates?node=${k}`;
    case "user":
      return `/users?user=${k}`;
    case "link":
      // 订阅链接在「订阅链接」里：管理员按所属用户筛选后滚到这条
      return ref.owner ? `/links?user=${ref.owner}&${focus}` : `/links?${focus}`;
    case "client_device":
      return `/my/devices?device=${k}`;
    case "chain":
      return ref.owner ? `/users?user=${ref.owner}&detail_tab=chains&${focus}` : `/users?${ref.type}=${k}`;
    case "driver":
      return `/kernels?tab=drivers&driver=${k}`;
    case "kernel":
      return `/kernels?tab=versions&${focus}`;
    case "source":
      return `/subscriptions?tab=sources&source=${k}`;
    case "profile":
      return `/subscriptions?tab=profiles&profile_detail=${k}`;
    case "page":
      return `/pages?tab=pages&page=${k}`;
    case "cert":
      return `/system?tab=domain&setting=certs-manage&${focus}`;
    case "audit":
      return `/ops/audit?audit=${k}`;
  }
}

// parseTarget 把审计里的目标（如 node:12、gate:3:xray）解析成对象；认不出时返回 null。
export function parseTarget(target: string): ObjectRef | null {
  const group = /^proxy_group:(\d+):(\d+)$/.exec(target);
  if (group) return { type: "proxy_group", key: `${group[1]}:${group[2]}`, owner: Number(group[1]) };
  const m = /^([a-z_]+):(\d+)/.exec(target);
  if (!m) return null;
  const type = m[1] as ObjectType;
  if (
    ![
      "account_plan",
      "access_code",
      "exit",
      "edge_pool",
      "route",
      "gate",
      "node",
      "user",
      "link",
      "client_device",
      "chain",
      "source",
      "profile",
      "cert",
    ].includes(type)
  ) {
    return null;
  }
  return { type, id: Number(m[2]) };
}

// ---- /api/v1/objects/health 与 /api/v1/objects/:type/:key/context 共享类型 ----

export type HealthBucket = "ok" | "degraded" | "down" | "unknown";

export interface ObjectHealthItem {
  key: string;
  buckets: HealthBucket[];
}

export interface ObjectHealthResponse {
  buckets_from: string;
  bucket_seconds: number;
  items: ObjectHealthItem[];
}

export type ObjectContextRelation = "grant" | "default" | "route" | "chain" | "relay" | "serves" | "uses";

export interface ObjectContextLink {
  ref: ObjectRef;
  relation: ObjectContextRelation | string;
  label?: string;
}

export interface ObjectContextLive {
  conns: number | null;
  rate_up: number | null;
  rate_down: number | null;
  as_of: string | null;
}

export interface ObjectContextReach {
  control: "online" | "offline" | "unknown";
  control_at: string | null;
  probe: "ok" | "failed" | "untested" | "unknown";
  probe_at: string | null;
  probe_reason?: string;
}

export interface ObjectContextIssue {
  at: string;
  kind: string;
  summary: string;
  trace_id?: string;
  ref?: ObjectRef;
}

export interface ObjectContextRouteChain {
  client: string;
  gate: ObjectRef;
  node: ObjectRef;
  exit: ObjectRef | null;
  rate: number | null;
}

export type GateBlock =
  | "deleted"
  | "revoked"
  | "unreported"
  | "offline"
  | "failed"
  | "pending"
  | "restart_window";

export interface ObjectContextState {
  status: string;
  label?: string;
  reason: string;
  next: string[];
  observed_at?: string | null;
  gate_block?: GateBlock;
}

export interface ObjectContextData {
  object: ObjectRef;
  state: ObjectContextState;
  upstream: ObjectContextLink[];
  downstream: ObjectContextLink[];
  live: ObjectContextLive;
  reach: ObjectContextReach;
  issues: ObjectContextIssue[];
  route_chain?: ObjectContextRouteChain[];
}

export function normalizeHealthKeys(keys: readonly (string | number)[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of keys) {
    const k = String(raw).trim();
    if (!k || seen.has(k)) continue;
    seen.add(k);
    out.push(k);
    if (out.length >= 200) break;
  }
  return out;
}

export function healthBucketsByKey(resp?: ObjectHealthResponse | null): Map<string, HealthBucket[]> {
  const map = new Map<string, HealthBucket[]>();
  if (!resp?.items) return map;
  for (const item of resp.items) {
    if (item && typeof item.key === "string" && Array.isArray(item.buckets)) {
      map.set(item.key, item.buckets);
    }
  }
  return map;
}

// computeRouteLevel 将真实字节速率映射为 0..1 供 .weir-route-stream 亮度使用；缺失或 0 返回 0。
export interface ObjectWarning {
  code: string;
  label: string;
  reason: string;
}

export interface ObjectState {
  status: string;
  label?: string;
  reason: string;
  observed_at?: string | null;
  next: string[];
  gate_block?: GateBlock;
  warnings?: ObjectWarning[];
}

export function computeRouteLevel(rate: number | null | undefined, maxRate: number): number {
  if (typeof rate !== "number" || !Number.isFinite(rate) || rate <= 0) return 0;
  if (!Number.isFinite(maxRate) || maxRate <= 0) return 0;
  const ratio = rate / maxRate;
  return Math.max(0.08, Math.min(1, ratio));
}

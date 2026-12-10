// 新中心接口的类型与通用换算（Gate、节点、用户、链接、链式代理、订阅）。
import type { LampTone } from "@weir/ui";

export interface ObjectState { status: string; label?: string; reason: string; observed_at?: string | null; next: string[]; blocked_by_gate?: boolean }
export function objectStatus(state?: ObjectState): [string, Exclude<LampTone, "active">, string] {
  if (!state) return ["未知", "unknown", "中心尚未提供状态结论"];
  const tone: Record<string, Exclude<LampTone, "active">> = { ok: "ok", partial: "warn", failed: "bad", warning: "warn", pending: "warn", stale: "warn", disabled: "off", revoked: "off", unavailable: "off" };
  return [state.label || "未知", tone[state.status] || "unknown", state.reason];
}

export type NodeRole = "client" | "relay";
export type ExpiryStatus = "unset" | "ok" | "expiring" | "expired";
export type ExitPinMode = "unrestricted" | "pinned" | "pending_rebind";

export interface Gate {
	object_state?: ObjectState;
  id: number;
  name: string;
  status: "active" | "revoked";
  online: boolean;
  state: "applied" | "pending" | "failed" | "revoked";
  public_host: string;
  version: string;
  hostname: string;
  arch: string;
  last_error: string;
  last_seen_at?: string;
  kernels_running?: Record<string, string>;
  // Gate 上报的 1Panel 状态；缺失表示还没有上报（未知）。
  panel?: { kind?: string; http01_webroot?: boolean; detected?: boolean; configured?: boolean; version?: string; error?: string } | null;
  // 本机防火墙（ufw / firewalld / iptables / none）；缺失表示这次没读到（未知）。
  firewall?: { tool: string; active: boolean; rules?: string[]; error?: string; managed_version?: number } | null;
  // 单机安装时建议的公网地址（本机网卡上的公网 IP）；colocated：中心与这台 VPS 在同一台机器上。
  public_host_hint?: string;
  colocated?: boolean;
  cf_dns_hostname?: string;
  config_revision: number;
  applied_revision: number;
  // center_version：中心的版本，Gate 与它不同时会自更新；self_update 是 Gate 随心跳上报的自更新进度或失败原因（成功或同版本时为空）
  center_version?: string;
  self_update?: GateSelfUpdate | null;
  // Gate 最近一次上报的主机观测；字段缺失表示没读到（未知）。
  host?: GateHost | null;
  kernel_events?: KernelEvent[];
  laya?: { state: "active" | "idle" | "stopped" | "none"; deployed: boolean; active: boolean; version?: string } | null;
  expires_at?: string | null;
  expires_date?: string;
  billing_note?: string;
  expiry_status?: ExpiryStatus;
  expiry_days_left?: number | null;
}

export interface KernelEvent {
  at?: string;
  kernel?: string;
  kind?: string;
  pid?: number;
  disconnects?: number;
  reason?: string;
  trace_id?: string;
  revision?: number;
}

export interface ProcessSample { observed_at: string; state: "running" | "stopped" | "unknown"; cpu_percent?: number; memory_rss?: number; error?: string }
export interface GateHealth { dns?: string; congestion?: string; udp_buffer?: number; cpu_steal?: number; ipv6?: boolean; mtu?: number; conntrack_free?: number; file_handles_free?: number; cert_days?: number; cert_id?: number; cert_expires_at?: string; cert_observed_at?: string }
export interface GateHost { observed_at?: string; observation_id?: string; cpu_percent?: number; load1?: number; mem_used?: number; mem_total?: number; disk_used?: number; disk_total?: number; net_rx_bytes?: number; net_tx_bytes?: number; uptime_secs?: number; processes?: Record<string, ProcessSample>; health?: GateHealth | null }
export interface DisplaySummary { name: string; kind: string; region: string }
export interface NodeChoice { id: number; role?: NodeRole; name: string; display_name?: string; protocol?: string; network?: string; security?: string; gate_id?: number; gate_name?: string; host?: string; port?: number | null; exit_summary?: DisplaySummary }
export const isRelayNode = (n?: Pick<NodeChoice, "role"> | null) => n?.role === "relay";

// GateSelfUpdate：state 为 downloading 时 done / total / source 是下载进度与当前来源；replacing 是正在替换程序；
// failed（或只有 error）是失败原因，失败后 10 分钟内 Gate 不自动重试，手动更新不受限。
export interface GateSelfUpdate {
  version: string;
  state?: "downloading" | "replacing" | "failed";
  done?: number;
  total?: number;
  speed?: number;
  source?: string;
  error?: string;
  at: string;
}

// ExitProbe 是一次出口实测。location 为 center 或 gate；中心测通不代表某台 VPS 可用。
export interface ExitProbe {
  ok: boolean;
  mode: "proxy" | "tcp";
  latency_ms?: number;
  exit_ip?: string;
  note?: string;
  error?: string;
  udp?: boolean;
  at: string;
  location?: "center" | "gate";
  gate_id?: number;
  download_bytes?: number;
  download_ms?: number;
  rate_bps?: number;
  download_error?: string;
  place?: { known: boolean; city?: string; country?: string; region?: string; ip?: string; why?: string };
}

// PortNeed 是节点要放行的端口与本机防火墙的对照；Reach 是中心从外部连接的结果。
export interface PortNeed {
  port: number;
  proto: "tcp" | "udp";
  firewall: "open" | "blocked" | "unknown";
  why?: string;
}
export interface Reach {
  status: "ok" | "failed" | "unknown";
  why?: string;
  latency_ms?: number;
  at?: string;
}

export interface NodeTestCheck {
  status: "passed" | "failed" | "unknown" | "not_applicable";
  why?: string;
  latency_ms?: number;
  bytes?: number;
}
export interface NodeTest {
  status: "pending" | "running" | "passed" | "failed" | "unknown";
  why?: string;
  tcp: NodeTestCheck;
  udp: NodeTestCheck;
  at: string;
  job_id: string;
  trace_id: string;
  location: "center" | "colocated" | "gate";
  execution_gate_id?: number;
  external: "passed" | "failed" | "unknown";
  user_id?: number;
  link_id?: number;
}

// PresetField 是方案「高级」里可以改的一个字段（中文名、类型、单位、可选值）。
export interface PresetField {
  key: string;
  label: string;
  kind: "text" | "number" | "select" | "bool";
  unit?: string;
  hint?: string;
  options?: [string, string][];
}

export interface Preset {
  // 带 gate_id 读取时：这台 VPS 现在能不能用及原因
  available?: boolean;
  why?: string;
  id: string;
  name: string;
  summary: string;
  kernel: string;
  protocol: string;
  cert: "none" | "required" | "self_signed_ok";
  chain_exit: boolean;
  fields: PresetField[] | null;
  note?: string;
}

export type ExitKind = "freedom" | "blackhole" | "socks5" | "http" | "https" | "link" | "node" | "source";

export interface ExitSpec {
  kind: ExitKind;
  remark?: string;
  address?: string;
  port?: number;
  username?: string;
  password?: string;
  // link：一条节点链接（不接受订阅地址）
  link?: string;
  node_id?: number;
  // source：管理员用 source_id（订阅源），用户自建用 profile_id（分给他的订阅组）；mode node / filter
  source_id?: number;
  profile_id?: number;
  mode?: "node" | "filter";
  match?: string;
  identity?: string;
  insecure_identities?: string[];
}

// SourceResolved 是订阅源出口当前用的节点（一组时为全部成员）；resolved 为空表示还没解析成功。
export interface SourceResolved {
  resolved: string[] | null;
  group?: boolean;
  // 匹配到但不能作出口的节点及原因
  skipped?: string[] | null;
  at?: string;
}

// Withheld 是因额度没有发给用户的节点（WireGuard 无法按用户计量）。
export interface Withheld {
  node_id: number;
  name: string;
  reason: string;
}

export interface NodeItem extends NodeChoice {
	object_state?: ObjectState;
  id: number;
  gate_id: number;
  role?: NodeRole;
  gate_name?: string;
  host?: string;
  name: string;
  preset: string;
  kernel: string;
  protocol: string;
  port: number | null;
  network: string;
  security: string;
  enabled: boolean;
  credentials: number;
  readiness?: { state: "ready" | "credentials" | "pending" | "kernel" | "listener" | "unknown"; why: string };
  cert_id?: number | null;
  settings?: Record<string, unknown>;
  exit_id: number;
  exit: ExitItem;
  ports?: PortNeed[];
  reach?: Reach;
  test?: NodeTest;
  application?: { state: string; revision: number; applied_revision: number };
  warnings?: string[];
  // 全部用户直连这个节点时的下载速率
  rate?: RateStat;
  rate_error?: string;
  // 近 7 天已收到的用量计数；known 为 false 表示这段时间没有任何上报，不等于零流量
  usage?: { known: boolean; bytes: string; users: number; observed_at: string | null; days: number };
  usage_error?: string;
}

export interface Cert {
  id: number;
  name: string;
  domain: string;
  source: string;
  gate_id?: number | null;
  not_after?: string;
  fingerprint: string;
  // ready / renewing / pending / failed / expired / unknown
  health?: string;
  degraded?: boolean;
  last_error?: string;
  renewed_at?: string;
}

// 带时间戳的待生效结果仍需刷新，直到凭据状态明确或实际监听与探测均已就绪。
export function nodeReachSettled(n?: NodeItem): boolean {
  return n?.readiness?.state === "credentials" || (!!n?.reach?.at && !n.reach.at.startsWith("0001") && (!n.readiness || n.readiness.state === "ready"));
}

export interface Entry {
  name: string;
  node_id: number;
  chain_id?: number;
  protocol: string;
  host: string;
  port: number;
  uuid?: string;
  password?: string;
  uri: string;
  error?: string;
}

export interface LinkItem {
	 catalog_refs?: string[];
  id: number;
  name: string;
  token: string;
  url: string;
  all_nodes: boolean;
  node_ids?: number[] | null;
  chain_ids?: number[] | null;
  enabled: boolean;
  used: number;
  nodes: number;
  last_used_at?: string;
  // 生效时间（都可空）；effective_ends_at 是与用户到期取早者后的实际结束时间
  starts_at?: string | null;
  ends_at?: string | null;
  effective_ends_at?: string | null;
  state: LinkState;
  entries?: Entry[];
}

export type LinkState = "active" | "not_started" | "expired";

// LinkStats 是「订阅链接」里一条链接的拉取统计（最近 30 天）。
export interface LinkStats {
  id: number;
  name: string;
  user_id: number;
  user: string;
  enabled: boolean;
  state: LinkState;
  starts_at?: string | null;
  ends_at?: string | null;
  used: number;
  pulls_24h: number;
  pulls_30d: number;
  refused_30d: number;
  sources_30d: number;
  clients: { name: string; count: number }[];
  last_used_at?: string | null;
  last_pull?: Pull;
}

export interface Pull {
  at: string;
  target: string;
  client: string;
  user_agent: string;
  ip: string;
  status: "ok" | "not_started" | "expired" | "failed";
  place?: string;
  org?: string;
}

// ---- 代理页 ----
export type Health = "ok" | "down" | "unknown";

// RateStat 是近 24 小时已完成且下载至少 1 MiB 的有效分钟速度 P90（字节/秒）。minutes 为 0 是没有数据（未知）；
// from：self 是这个用户自己的，all 是全部用户的（他自己没有数据时补上）。
export interface RateStat {
  p90_bps: number;
  minutes: number;
  from: "self" | "all" | "";
}

export interface ProxyNode extends NodeChoice {
  id: number;
  name: string;
  gate_id?: number;
  gate_name?: string;
  health: Health;
  why?: string;
  rate: RateStat;
}

export interface ProxyType {
  udp?: string;
  key: string;
  label: string;
  enabled: boolean;
  online: number;
  nodes: ProxyNode[];
  exit?: ExitItem;
  missing_exit?: string[] | null;
}

export interface ProxyPolicy {
  version: number; revision: number; hidden_lines?: string[];
  groups?: ProxyGroup[]; target_migration?: string[]; disabled?: string[];
  auto: { refresh_minutes: number };
}
export interface ProxyGroup {
  id: number; name: string; kind: "fallback" | "url-test" | "select";
  members: string[]; interval_seconds: number; tolerance_ms: number;
}
export interface ProxyLine {
  ref: string; name: string; node_id: number; chain_id?: number; gate_id: number; gate_name: string;
  chained: boolean; gate_status: "online" | "offline" | "unknown"; health: Health; why?: string; available: boolean;
}
export interface ProxyGroupView {
  group: ProxyGroup; members: { ref: string; line: ProxyLine; available: boolean; reason?: string }[];
  valid_members: number; used_by: string[]; effective_target: string;
}

export type CustomMode = "off" | "bypass" | "only";
export type CustomRuleKind = "domain" | "domain_suffix" | "domain_keyword" | "ip_cidr";

export interface CustomResult {
  rules: { kind: CustomRuleKind; value: string }[];
  counts: Partial<Record<CustomRuleKind, number>>;
  total: number;
  reduced: number;
  unused: { line: number; text: string; reason: string }[];
  warnings: string[];
}

export interface CustomView {
	version: number;
	revision: number;
	entries: CustomEntry[];
	pending?: { entries: CustomEntry[]; source?: string } | null;
	legacy_only?: boolean;
	migration?: string;
  mode: CustomMode;
  active_mode: CustomMode;
  active_count: number;
  source: string;
  check?: { status: "passed" | "failed" | "unknown"; detail?: string; at: string } | null;
  result: CustomResult;
  refresh_seconds: number;
}

export interface CustomEntry {
  id: string;
  kind: CustomRuleKind;
  value: string;
  target: string;
  enabled: boolean;
  notice?: string;
  effective_target?: string;
  warning?: string;
}

export interface CustomMatch {
  entry_id?: string;
  label: string;
  kind: string;
  value?: string;
  policy: string;
  maybe?: { label: string; kind: string; policy: string }[];
}

export interface ProxyView {
  user_id: number;
  groups: ProxyGroupView[];
  lines: ProxyLine[];
  policy: ProxyPolicy;
  custom: CustomView;
  types: ProxyType[];
  layout: { ref: string; name: string; kind: string; members: string[]; member_refs: string[]; hidden: boolean }[];
  presets: { key: string; label: string; domains: string[] }[];
  ranking: { ref: string; node_id: number; chain_id?: number; name: string; type: string; health: Health; why?: string; rate: RateStat; rank: number; auto: boolean; exploring: boolean }[];
  allow_chain: boolean;
  min_refresh: number;
}

export interface ChainItem {
 display_name?: string;
  id: number;
  name: string;
  entry_node_id: number;
  entry_name?: string;
  exit_id: number;
  exit: ExitItem;
  enabled: boolean;
}

export interface UserItem {
	object_state?: ObjectState;
  id: number;
  email: string;
  name: string;
  role: "admin" | "user";
  enabled: boolean;
  quota: number;
  unlimited: boolean;
  used: number;
  expires_at?: string | null;
  monthly_reset: boolean;
  all_nodes: boolean;
  node_ids?: number[] | null;
  allow_chain: boolean;
  code_issuer_plan_ids?: number[];
  code_issuer_daily_limit?: number;
  links: number;
  link_names?: string[];
  chains: number;
  created_at?: string;
  password?: string;
  link_items?: LinkItem[];
  chain_items?: ChainItem[];
}

export const units = { MiB: 1 << 20, GiB: 1 << 30, TiB: 2 ** 40 } as const;
export type Unit = keyof typeof units;

// toUnits 把字节换成最合适的单位，供编辑表单回填。
export function toUnits(n: number): [string, Unit] {
  if (n > 0 && n % units.TiB === 0) return [String(n / units.TiB), "TiB"];
  if (n > 0 && n % units.GiB === 0) return [String(n / units.GiB), "GiB"];
  if (n > 0) return [String(+(n / units.MiB).toFixed(2)), "MiB"];
  return ["0", "GiB"];
}

export function fromUnits(value: string, unit: Unit) {
  const v = Number(value);
  return Number.isFinite(v) && v > 0 ? Math.round(v * units[unit]) : 0;
}

// localInput / fromLocalInput 在 datetime-local 与 ISO 时间之间换算（按浏览器时区）。
export function localInput(iso?: string | null) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(+d)) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function fromLocalInput(v: string) {
  return v ? new Date(v).toISOString() : null;
}

// dateInput 将服务端业务日期（YYYY-MM-DD）或时间字符串规范为 YYYY-MM-DD，优先避免跨时区漂移。
export function dateInput(iso?: string | null) {
  if (!iso) return "";
  const trimmed = iso.trim();
  if (/^\d{4}-\d{2}-\d{2}$/.test(trimmed)) return trimmed;
  const d = new Date(trimmed);
  if (Number.isNaN(+d)) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

export function expiryDateInput(item?: { expires_date?: string; expires_at?: string | null } | null) {
  return dateInput(item?.expires_date || item?.expires_at);
}

export const protocolNames: Record<string, string> = {
  vless: "VLESS",
  vmess: "VMess",
  trojan: "Trojan",
  shadowsocks: "Shadowsocks 2022",
  hysteria2: "Hysteria2",
  tuic: "TUIC",
  anytls: "AnyTLS",
};

export function nodeStatus(n: NodeItem, _g?: Gate): [string, LampTone, string] {
  return objectStatus(n.object_state);
}

// relativeTime：「30 秒前」「5 分钟前」；没有时间时为「未知时间」，不当成刚刚。
export function relativeTime(value?: string | null) {
  const t = value ? new Date(value).getTime() : NaN;
  if (!Number.isFinite(t) || t <= 0) return "未知时间";
  const s = Math.max(0, Math.round((Date.now() - t) / 1000));
  if (s < 60) return `${s} 秒前`;
  if (s < 3600) return `${Math.floor(s / 60)} 分钟前`;
  if (s < 86400) return `${Math.floor(s / 3600)} 小时前`;
  return `${Math.floor(s / 86400)} 天前`;
}

export interface ExitReference { type: "node" | "chain" | "route"; id: number; name: string; owner?: number; enabled: boolean }
export interface ExitUse { gate_id: number; name?: string; status: string; reason?: string; verified_at?: string; probe?: ExitProbe }
export interface ExitItem extends ExitSpec {
 object_state?: ObjectState;
 has_password?: boolean; has_link?: boolean;
 summary?: DisplaySummary;
 id: number; gate_id?: number | null; owner_user_id: number | null; tag: string; label: string; enabled: boolean; policy_type: string;
 pin_mode?: ExitPinMode; pinned_gate_id?: number | null; pinned_gate_name?: string; policy_version?: number;
 expires_at?: string | null; expires_date?: string; billing_note?: string; expiry_status?: ExpiryStatus; expiry_days_left?: number | null;
 references: ExitReference[]; probe?: ExitProbe; probes?: ExitProbe[]; uses?: ExitUse[]; udp?: "supported" | "unsupported" | "unknown";
 source?: {source_id?:number;profile_id?:number;mode?:"node"|"filter";match?:string;identity?:string;insecure_identities?:string[]};
 resolved?: SourceResolved; place?: {known:boolean;country?:string;city?:string;ip?:string;why?:string};
 applications?: { gate_id: number; name?: string; status: string; reason?: string }[];
}
export interface ExitKindInfo {kind:ExitKind;label:string;group:string;description:string;admin_only:boolean}
export interface ExitDirectoryItem {id:number;owner_user_id:number|null;address:string;port:number;kind:ExitKind;conflict:boolean;reason:string;deployments:ExitItem[]}
export interface ExitList {items:ExitItem[];kinds:ExitKindInfo[];directory:ExitDirectoryItem[]}

export function linkNeedsAttention(link: Pick<LinkItem, "enabled" | "state">, stats?: Pick<LinkStats, "refused_30d">) {
 return !link.enabled || link.state === "expired" || (stats?.refused_30d ?? 0) > 0;
}

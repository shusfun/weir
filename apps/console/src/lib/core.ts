// 新中心接口的类型与通用换算（Gate、节点、用户、链接、链式代理、订阅）。
import type { LampTone } from "@weir/ui";
import type { ObjectRef, ObjectState, ObjectWarning } from "./objects-core.ts";
export type { ObjectState, ObjectWarning };
export function objectStatus(state?: ObjectState): [string, Exclude<LampTone, "active">, string] {
  if (!state) return ["未知", "unknown", "中心尚未提供状态结论"];
  const tone: Record<string, Exclude<LampTone, "active">> = { ok: "ok", partial: "warn", failed: "bad", warning: "warn", pending: "warn", stale: "warn", idle: "idle", disabled: "off", revoked: "off", unavailable: "off" };
  return [state.label || "未知", tone[state.status] || "unknown", state.reason];
}

export type UserStatusGroupKind = "care" | "unknown" | "idle" | "disabled" | "ok";

// 用户列表分组口径：idle（待分配额度）与 disabled（已停用）单独成中性分组，不计入顶部「需要处理」。
export function userStatusGroup(u: { enabled?: boolean; object_state?: ObjectState }): UserStatusGroupKind {
  if (!u.object_state) return u.enabled === false ? "disabled" : "unknown";
  const status = u.object_state.status;
  if (status === "ok") return "ok";
  if (status === "idle") return "idle";
  if (status === "disabled" || status === "revoked") return "disabled";
  return "care";
}

export type NodeRole = "client" | "relay";
export type ExpiryStatus = "unset" | "ok" | "expiring" | "expired";
export type SubscriptionExpiryStatus = ExpiryStatus | "unlimited";
export type TrafficState = "unset" | "unknown" | "idle" | "ok" | "warning" | "critical" | "unlimited";
export type RenewalCycle = "monthly" | "quarterly" | "semiannual" | "annual";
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
  last_error: string; state_corrupt_reason?: string; state_corrupt_at?: string | null; listening_ports_unavailable?: boolean;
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
  days_left?: number | null;
  reset_in_days?: number | null;
  traffic_state?: TrafficState;
  provider_name?: string;
  provider_url?: string;
  renewal_cycle?: RenewalCycle | "";
  renewal_amount_minor?: number | null;
  renewal_currency?: string;
  kernel_pins?: Record<string, string>;
  created_at?: string;
  place?: GatePlace | string | null;
  traffic_used?: number | null;
  traffic_quota?: number | null;
  rate_p90_bps?: number | null;
  proxy_traffic_24h?: number | null;
  proxy_traffic_7d?: number | null;
  active_users_24h?: number | null;
  uptime_7d_pct?: number | null;
  uptime_30d_pct?: number | null;
  uptime_90d_pct?: number | null;
}

export interface GatePlace {
  known?: boolean;
  country?: string;
  region?: string;
  city?: string;
  isp?: string;
  asn?: number | string;
  org?: string;
  lat?: number;
  lon?: number;
  why?: string;
}

export interface GateArchiveItem {
  gate_id: number;
  name: string;
  role?: string;
  hostname?: string;
  public_host?: string;
  arch?: string;
  version?: string;
  place?: GatePlace | string | null;
  node_names?: string[] | null;
  asset?: {
    provider_name?: string;
    provider_url?: string;
    renewal_cycle?: RenewalCycle | "";
    renewal_amount_minor?: number | null;
    renewal_currency?: string;
    expires_at?: string | null;
    expires_date?: string;
    billing_note?: string;
  } | null;
  created_at?: string;
  deleted_at: string;
}

export interface GateHistoryPoint {
  processes?: Record<string, ProcessSample>;
  at: string;
  traffic: number | null;
  cpu?: number | null;
  cpu_max?: number | null;
  mem_used?: number | null;
  mem_total?: number | null;
  mem_pct?: number | null;
  disk_used?: number | null;
  disk_total?: number | null;
  disk_pct?: number | null;
  load1?: number | null;
  cpu_steal?: number | null;
  net_rx_bps?: number | null;
  net_tx_bps?: number | null;
  uptime_pct?: number | null;
}

export interface GateHistoryResponse {
  granularity?: "minute" | "hour" | "day" | string;
  archived?: boolean;
  points: GateHistoryPoint[];
}

export interface GateRatePoint {
  at: string;
  p50_bps: number | null;
  p90_bps: number | null;
  peak_p90_bps?: number | null;
  max_bps: number | null;
  valid_minutes?: number | null;
  total_bytes?: number | null;
}

export interface GateRateSeries {
  node_id: number;
  chain_id?: number | null;
  node_name: string;
  points: GateRatePoint[];
}

export interface GateRateProbe {
  at: string;
  node_id: number;
  node_name: string;
  status: string;
  tcp_ms?: number | null;
  udp_status?: string | null;
  probe_bps?: number | null;
  location?: string | null;
  execution_gate_id?: number | null;
  why?: string | null;
}

export interface GateRatesResponse {
  range: "7d" | "30d" | "90d" | string;
  granularity: "minute" | "hour" | "day" | string;
  archived?: boolean;
  series: GateRateSeries[];
  probes: GateRateProbe[];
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
export interface GateHealth { dns?: string; congestion?: string; udp_buffer?: number; cpu_steal?: number; ipv6?: boolean; mtu?: number; conntrack_free?: number; file_handles_free?: number; cert_days?: number; cert_id?: number; cert_expires_at?: string; cert_observed_at?: string; cert_expiring?: boolean; cert_not_before?: string }
export interface GateHost {
  observed_at?: string;
  observation_id?: string;
  cpu_percent?: number;
  cpu_cores?: number | null;
  cpu_model?: string | null;
  virtualization?: string | null;
  os_name?: string | null;
  kernel_version?: string | null;
  load1?: number;
  load5?: number | null;
  load15?: number | null;
  mem_used?: number;
  mem_total?: number;
  swap_total?: number | null;
  swap_used?: number | null;
  disk_used?: number;
  disk_total?: number;
  net_rx_bytes?: number;
  net_tx_bytes?: number;
  net_rx_bps?: number | null;
  net_tx_bps?: number | null;
  tcp_conns?: number | null;
  udp_conns?: number | null;
  uptime_secs?: number;
  processes?: Record<string, ProcessSample>;
  health?: GateHealth | null;
}
export interface DisplaySummary { name: string; kind: string; region: string }
export interface NodeChoice { id: number; role?: NodeRole; name: string; display_name?: string; protocol?: string; network?: string; security?: string; gate_id?: number; gate_name?: string; host?: string; port?: number | null; tags?: string[]; exit_summary?: DisplaySummary }
export const isRelayNode = (n?: Pick<NodeChoice, "role"> | null) => n?.role === "relay";
export const isAdminOnlyNode = (n?: Pick<NodeItem, "admin_only"> | null) => Boolean(n?.admin_only);
export const isOrdinaryUserAuthorizableNode = (n?: Pick<NodeItem, "role" | "admin_only"> | null) =>
  !isRelayNode(n) && !isAdminOnlyNode(n);
export const canUserAccessNode = (
  n?: Pick<NodeItem, "role" | "admin_only"> | null,
  role?: string | null,
) => !isRelayNode(n) && (!isAdminOnlyNode(n) || role === "admin");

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
  probe_source_gate_name?: string;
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
  // source：管理员用 source_id（订阅源，mode node / filter），用户自建用 ref（授权的机场节点，mode node）
  source_id?: number;
  ref?: string;
  mode?: "node" | "filter";
  match?: string;
  identity?: string;
  insecure_identities?: string[];
  // 第二档并发准入，仅 socks5 可配非 0：max_concurrency 0=关闭（0–512），queue_ms 100–2500，idle_evict_sec 30–3600。
  max_concurrency?: number;
  queue_ms?: number;
  idle_evict_sec?: number;
}

// ExitConnections 是 Gate 上报的出口连接直方图（仅管理员可见）；整体为 null 表示没有数据，显示「未知」而不是 0。
export interface ExitConnCounts { active_tcp: number; idle_tcp: number; udp: number; reaped_total: number }
export interface ExitConnGate extends ExitConnCounts { gate_id: number; gate_name: string; shaper_quota?: number }
export interface ExitConnections extends ExitConnCounts { by_gate?: ExitConnGate[] }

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
  admin_only?: boolean;
  tags?: string[];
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
  relay_refs?: NodeRelayRef[];
  relay_exit_id?: number | null;
  relay_remark?: string | null;
}

export interface NodeRelayRef {
  id?: number;
  node_id?: number;
  name?: string;
  node_name?: string;
  gate_id?: number;
  gate_name?: string;
  online?: boolean;
  gate_online?: boolean;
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
  expiring?: boolean;
  short_lived?: boolean;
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
  pull_days?: (number | null)[];
  pull_day_states?: ("ok" | "warn" | "none" | "unknown")[];
  pull_days_from?: string;
  timezone?: string;
  pull_gap?: PullGap;
}

export type ProxyMode = "global_owner" | "inherit" | "custom";

export interface AdminUserSummary {
  id: number;
  name: string;
  email: string;
  enabled: boolean;
  used: number;
  unlimited: boolean;
  quota: number;
  expires_at?: string | null;
  traffic_state?: TrafficState;
  expiry_status?: SubscriptionExpiryStatus;
  days_left?: number | null;
  proxy_mode?: ProxyMode;
}

export interface AdminUserLinksGroup {
  user: AdminUserSummary;
  links: LinkItem[];
  nodes: (NodeChoice & { gate_id: number })[];
}

export type PullPath = "proxy" | "direct" | "unknown";

export type PullGapState = "ok" | "suspected_gap" | "unknown" | "inactive";

export interface PullGap {
  state: PullGapState;
  last_ok_at: string | null;
  expected_interval_sec: number | null;
  overdue_sec: number;
}

export interface Pull {
  at: string;
  target: string;
  client: string;
  user_agent: string;
  ip?: string;
  status: "ok" | "not_started" | "expired" | "failed";
  place?: string;
  org?: string;
  path?: PullPath;
  expected_interval_sec?: number | null;
  via_gate_name?: string;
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
  // selector 非空为动态选择器组：成员由服务端按绑定出口与实时资格现算，只读，不可手改。
  selector?: { exit_ids: number[] } | null;
}
export interface ProxyLine {
  ref: string; name: string; node_id: number; chain_id?: number; gate_id?: number; entry_group?: string; gate_name?: string;
  chained: boolean; gate_status: "online" | "offline" | "unknown"; health: Health; why?: string; available: boolean;
  reasons?: string[]; warnings?: string[];
}
export interface ProxyGroupView {
  group: ProxyGroup; members: { ref: string; line: ProxyLine; available: boolean; reason?: string }[];
  valid_members: number; used_by: string[]; effective_target: string;
  // 动态选择器组暂无合格成员时服务端给出的原因
  reason?: string;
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

export type CustomEntryShadowStatus = "none" | "shadowed" | "redundant" | "unknown";

export interface CustomEntryProtection {
  state: "ignored" | "covered";
  host: string;
  reason: string;
}

export interface CustomEntry {
  id: string;
  kind: CustomRuleKind;
  value: string;
  target: string;
  enabled: boolean;
  bypass?: boolean;
  notice?: string;
  effective_target?: string;
  warning?: string;
  shadow_status?: CustomEntryShadowStatus;
  shadowed_by_index?: number;
  shadowed_by_id?: string;
  shadowed_by_line?: number;
  shadowed_by_value?: string;
  protection?: CustomEntryProtection;
}

export interface CustomMatch {
  entry_id?: string;
  label: string;
  kind: string;
  value?: string;
  policy: string;
  bypass?: boolean;
  maybe?: { label: string; kind: string; policy: string }[];
}

export interface ProxyView {
  user_id: number;
  proxy_mode?: ProxyMode;
  groups: ProxyGroupView[];
  lines: ProxyLine[];
  policy: ProxyPolicy;
  custom: CustomView;
  types: ProxyType[];
  layout: { ref: string; name: string; kind: string; members: string[]; member_refs: string[]; hidden: boolean }[];
  presets: { key: string; label: string; domains: string[] }[];
  ranking: { ref: string; node_id: number; chain_id?: number; name: string; type: string; health: Health; why?: string; rate: RateStat; rank: number; auto: boolean; exploring: boolean; reasons?: string[]; warnings?: string[] }[];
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
  expiry_status?: SubscriptionExpiryStatus;
  days_left?: number | null;
  reset_in_days?: number | null;
  traffic_state?: TrafficState;
  all_nodes: boolean;
  node_ids?: number[] | null;
  allow_chain: boolean;
  can_issue_codes?: boolean;
  totp_enrolled?: boolean;
  code_issuer_plan_ids?: number[];
  code_issuer_daily_limit?: number;
  links: number;
  link_names?: string[];
  chains: number;
  proxy_mode?: ProxyMode;
  created_at?: string;
  usage_reset_at?: string | null;
  updated_at?: string;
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

// nextRenewalExpiry 计算单用户快捷续期后的到期时间：未过期从原到期日顺延，已过期从当前时刻顺延。
export function nextRenewalExpiry(expiresAt: string | null | undefined, days: number, nowMs = Date.now()): string | null {
  if (!Number.isInteger(days) || days <= 0 || !Number.isFinite(nowMs)) return null;
  const parsed = expiresAt ? Date.parse(expiresAt) : NaN;
  const baseMs = Number.isFinite(parsed) && parsed > nowMs ? parsed : nowMs;
  return new Date(baseMs + days * 86400_000).toISOString();
}

export interface UsageRankEntry {
  node_id: number;
  chain_id: number;
  bytes: number;
  observed_at: string;
}

// sumUsageForCatalogItem 从 /me/usage 返回的汇总项里取出单个目录条目的近 30 天用量；
// 自有节点只计直连（chain_id === 0），链式条目按 chain_id 匹配，缺失观测返回 null 以显示「未知」。
export function sumUsageForCatalogItem(
  items: UsageRankEntry[] | undefined | null,
  kind: "node" | "source" | "manual" | "chain",
  id: number,
): { bytes: number; observed_at: string } | null {
  if (!items || items.length === 0 || (kind !== "node" && kind !== "chain")) return null;
  let found = false;
  let total = 0;
  let latest = "";
  let latestMs = -Infinity;
  for (const r of items) {
    const matched = kind === "node" ? r.node_id === id && r.chain_id === 0 : r.chain_id === id;
    if (!matched || typeof r.bytes !== "number" || !Number.isFinite(r.bytes) || r.bytes < 0) continue;
    found = true;
    total += r.bytes;
    const ms = r.observed_at ? Date.parse(r.observed_at) : NaN;
    if (Number.isFinite(ms) && ms > latestMs) {
      latestMs = ms;
      latest = r.observed_at;
    } else if (!latest && r.observed_at) {
      latest = r.observed_at;
    }
  }
  return found ? { bytes: total, observed_at: latest } : null;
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

export function nodeStatus(n: NodeItem, g?: Gate): [string, Exclude<LampTone, "active">, string] {
  if (!n.enabled) return ["已停用", "off", n.object_state?.reason || "节点已停用"];
  if (g && g.status === "revoked") return ["VPS 已撤销", "off", "所属 VPS 身份已撤销"];
  if ((g && !g.online) || n.object_state?.blocked_by_gate) {
    return ["VPS 离线", "warn", n.object_state?.reason || "所属 VPS 当前离线，暂无法连接或实测"];
  }
  return objectStatus(n.object_state);
}

// isNodeUsable：判断节点当前是否可用；不把超过 5 分钟未测、本机未外测、仅 TCP 通过或近期可达误算作不可用。
export function isNodeUsable(n: NodeItem, g?: Gate): boolean {
  if (!n.enabled) return false;
  if (g && (g.status !== "active" || !g.online)) return false;
  if (n.object_state?.blocked_by_gate) return false;
  const st = n.object_state?.status;
  if (st === "failed" || st === "disabled" || st === "revoked" || st === "unavailable") return false;
  if (n.readiness?.state === "credentials" || n.readiness?.state === "kernel" || n.readiness?.state === "listener") {
    return false;
  }
  if (st === "ok") return true;
  if (isRelayNode(n)) {
    return n.readiness?.state === "ready" || n.application?.state === "applied";
  }
  if (st === "partial" || st === "stale" || st === "warning" || st === "pending") {
    if (
      n.test?.external === "passed" ||
      n.test?.tcp?.status === "passed" ||
      n.test?.status === "passed" ||
      n.reach?.status === "ok" ||
      n.readiness?.state === "ready"
    ) {
      return n.test?.status !== "failed" && n.reach?.status !== "failed";
    }
  }
  return false;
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
export interface ExitUse { id?: number; gate_id: number; name?: string; online?: boolean; status: string; reason?: string; verified_at?: string; probe?: ExitProbe }
export interface ExitItem extends ExitSpec {
 object_state?: ObjectState;
 has_password?: boolean; has_link?: boolean;
 summary?: DisplaySummary;
 id: number; gate_id?: number | null; owner_user_id: number | null; tag: string; label: string; enabled: boolean; policy_type: string;
 pin_mode?: ExitPinMode; pinned_gate_id?: number | null; pinned_gate_name?: string; policy_version?: number;
 expires_at?: string | null; expires_date?: string; billing_note?: string; expiry_status?: ExpiryStatus; expiry_days_left?: number | null; days_left?: number | null;
 provider_name?: string; provider_url?: string; renewal_cycle?: RenewalCycle | ""; renewal_amount_minor?: number | null; renewal_currency?: string;
 references: ExitReference[]; probe?: ExitProbe; probes?: ExitProbe[]; uses?: ExitUse[]; udp?: "supported" | "unsupported" | "unknown";
 source?: {source_id?:number;ref?:string;mode?:"node"|"filter";match?:string;identity?:string;insecure_identities?:string[]};
 resolved?: SourceResolved; place?: {known:boolean;country?:string;city?:string;ip?:string;why?:string};
 applications?: { gate_id: number; name?: string; status: string; reason?: string }[];
 connections?: ExitConnections | null;
}
export interface ExitKindInfo {kind:ExitKind;label:string;group:string;description:string;admin_only:boolean}
export interface ExitDirectoryItem {id:number;owner_user_id:number|null;address:string;port:number;kind:ExitKind;conflict:boolean;reason:string;deployments:ExitItem[]}
export interface ExitList {items:ExitItem[];kinds:ExitKindInfo[];directory:ExitDirectoryItem[]}

export function linkNeedsAttention(link: Pick<LinkItem, "enabled" | "state">, stats?: Pick<LinkStats, "refused_30d">) {
 return !link.enabled || link.state === "expired" || (stats?.refused_30d ?? 0) > 0;
}

// ---- 资产续费与成本汇总 ----
export interface AssetExpiringItem {
  id: number;
  name: string;
  kind?: string;
  expires_at: string | null;
  expires_date: string;
  expiry_status: ExpiryStatus;
  expiry_days_left: number | null;
  provider_name: string;
  provider_url: string;
  renewal_cycle: RenewalCycle | "";
  renewal_amount_minor: number | null;
  renewal_currency: string;
  billing_note: string;
}

export interface AssetCurrencyTotal {
  currency: string;
  amount_minor: number;
  decimals: number;
  asset_count: number;
}

export interface AssetSummary {
  expiring_gates: AssetExpiringItem[];
  expiring_exits: AssetExpiringItem[];
  monthly_totals: AssetCurrencyTotal[];
  unset_amount_count: number;
}

export interface AssetRenewRequest {
  base?: "today" | "expiry";
  cycle?: RenewalCycle;
  target_date?: string;
  expected_expires_at?: string | null;
}

// ---- Gate 周期流量与每日趋势 ----
export interface GateTrafficDailyPoint {
  day: string;
  known: boolean;
  rx: number | null;
  tx: number | null;
  billed: number | null;
  mode?: "sum" | "outbound" | "max" | string;
  observed_at?: string | null;
}

export interface GateTrafficSettings {
  quota: number;
  mode: "sum" | "outbound" | "max";
  reset_day: number;
  overage_billing: boolean;
  calibration?: number | null;
  calibration_base?: string | number;
  calibration_period?: string;
}

export interface GateTrafficView {
  settings: GateTrafficSettings;
  revision: string;
  meter_revision: string;
  used: number | null;
  billed: number | null;
  total_rx: number | null;
  total_tx: number | null;
  days?: number;
  daily: GateTrafficDailyPoint[];
  period_start: string;
  period_end: string;
  timezone: string;
  state: ObjectState;
  alert: "none" | "warning" | "critical" | "unknown" | string;
  archived?: boolean;
}

// ---- 已撤销凭据流量泄漏 ----
export interface TrafficLeakGateItem {
  gate_id: number;
  gate_name: string;
  node_id: number;
  node_name: string;
  stats_key: string;
  reason: string;
  leak_bytes: number;
  last_seen_at: string;
  revoked_at: string;
}

export interface TrafficLeakGroup {
  user_id: number;
  user_name: string;
  user_email: string;
  link_id: number;
  link_name: string;
  reason: string;
  reasons: string[];
  leak_bytes: number;
  last_seen_at: string;
  items: TrafficLeakGateItem[];
}

export interface TrafficLeakListResponse {
  items: TrafficLeakGroup[];
}

// ---- 灰度滚动升级 ----
export type RolloutMode = "auto" | "manual";
export type RolloutState = "idle" | "running" | "paused" | "paused_on_failure" | "completed" | "superseded";

export interface RolloutGateView {
  revision: number;
  mode: RolloutMode;
  target_version: string;
  batches: number[][];
  cursor: number;
  state: RolloutState;
  pause_reason: string;
  timeout_sec: number;
  batch_started_at?: string;
  dispatched_at: Record<string, string>;
  completed_gates: number[];
  failed_gates: Record<string, string>;
  updated_at: string;
  hard_paused: boolean;
  hard_pause_reason?: string;
  center_version: string;
}

export interface RolloutKernelView {
  revision: number;
  kernel: string;
  target_version: string;
  batches: number[][];
  cursor: number;
  state: RolloutState;
  pause_reason: string;
  timeout_sec: number;
  batch_started_at?: string;
  dispatched_at: Record<string, string>;
  completed_gates: number[];
  failed_gates: Record<string, string>;
  updated_at: string;
}

// ---- 通知设置与管理员通知 ----
export interface TelegramPollerStatus {
  running: boolean;
  last_error: string;
  webhook_conflict: boolean;
  updated_at: string | null;
}

export interface NotifySettings {
  enabled: boolean;
  token_set?: boolean;
  chat_id: string;
  api_base: string;
  gate_offline: boolean;
  user_quota_percent: number;
  user_expiry_days: number;
  source_expiry_days: number;
  gate_expiry_days: number;
  exit_expiry_days: number;
  interactive_enabled: boolean;
  admin_tg_user_ids: number[];
  poller_status?: TelegramPollerStatus;
}

export interface NoticeAction {
  kind: "fetch_kernel" | "open" | "update" | "renew";
  label: string;
  kernel?: string;
  version?: string;
  to?: string;
  target_type?: "gate" | "exit" | string;
  target_id?: number;
  expected_expires_at?: string;
  renewal_cycle?: RenewalCycle | "";
  can_quick_renew?: boolean;
}

export interface AdminNotice {
  id: string;
  level: "warn" | "info";
  title: string;
  detail?: string;
  action?: NoticeAction;
  extra?: Record<string, unknown> & { reason?: string; kind?: string; object_id?: number };
  dismissed?: boolean;
  dismissed_at?: string | null;
}

export interface AdminNoticesResponse {
  notices: AdminNotice[];
  dismissed: number;
}

// ---- 全局命令面板搜索 ----
export interface CommandSearchItem {
  id: string;
  kind: string;
  title: string;
  subtitle?: string;
  href: string;
  status?: string;
  ref?: ObjectRef;
}

export interface CommandSearchGroup {
  kind: string;
  label: string;
  items: CommandSearchItem[];
}

export interface CommandSearchResponse {
  groups: CommandSearchGroup[];
}

// ---- 删除影响预览 ----
export interface DeletePreviewNodeSummary {
  id: number;
  name: string;
  gate_id: number;
  protocol?: string;
  role?: string;
  exit_id?: number;
}

export interface DeletePreviewSourceSummary {
  id: number;
  name: string;
  enabled: boolean;
}

export interface DeletePreviewUser {
  id: number;
  email: string;
  name: string;
  scope: "explicit" | "all_nodes" | string;
}

export interface DeletePreviewChain {
  id: number;
  name: string;
  user_id: number;
  entry_node_id: number;
  exit_id: number;
  enabled: boolean;
}

export interface DeletePreviewPolicyGroup {
  user_id: number;
  user_email: string;
  group_id: number;
  group_name: string;
  will_delete: boolean;
}

export interface DeletePreviewExit {
  id: number;
  name: string;
  gate_id?: number;
  kind: string;
  policy_type?: string;
}

export interface DeletePreviewProfile {
  id: number;
  name: string;
  reference_type: "explicit" | "all_sources" | string;
  enabled: boolean;
}

export interface DeletePreviewRoute {
  id: number;
  gate_id: number;
  domain?: string;
  ip?: string;
  exit_id: number;
}

export interface NodeDeletePreviewResponse {
  kind: "node";
  node: DeletePreviewNodeSummary;
  blocked: boolean;
  block_reason?: string;
  blocking_exits: DeletePreviewExit[];
  users: DeletePreviewUser[];
  all_nodes_users: DeletePreviewUser[];
  all_nodes_count: number;
  all_nodes_note?: string;
  chains: DeletePreviewChain[];
  policy_groups: DeletePreviewPolicyGroup[];
  routes: DeletePreviewRoute[];
  credentials_count: number;
  fingerprint: string;
  preview_token: string;
  expires_at: string;
}

export interface SubSourceDeletePreviewResponse {
  kind: "source";
  source: DeletePreviewSourceSummary;
  blocked: boolean;
  block_reason?: string;
  exits: DeletePreviewExit[];
  exit_bindings: DeletePreviewExit[];
  blocking_exits: DeletePreviewExit[];
  profiles: DeletePreviewProfile[];
  nodes: DeletePreviewNodeSummary[];
  chains: DeletePreviewChain[];
  policy_groups: DeletePreviewPolicyGroup[];
  routes: DeletePreviewRoute[];
  fingerprint: string;
  preview_token: string;
  expires_at: string;
}

export type DeletePreviewResponse = NodeDeletePreviewResponse | SubSourceDeletePreviewResponse;

// ---- 节点授权用户反向视图 ----
export interface NodeAuthUserGroupSummary {
  group_id: number;
  name: string;
  kind: string;
  min_members: number;
  matched_members: number;
  inherited: boolean;
  state: string;
}

export interface NodeAuthUserItem {
  user_id: number;
  email: string;
  name: string;
  enabled: boolean;
  all_nodes: boolean;
  direct: boolean;
  inherited: boolean;
  authorized: boolean;
  auth_mode: "all_nodes" | "direct" | "none" | string;
  credential_count: number;
  inherited_groups: NodeAuthUserGroupSummary[];
}

export interface NodeAuthGroupSummary {
  group_id: number;
  name: string;
  kind: string;
  member_count: number;
  inherited_user_ids: number[];
  below_threshold_user_ids: number[];
}

export interface AuthorizedUsersResponse {
  node_id: number;
  node_name: string;
  admin_only?: boolean;
  credential_count: number;
  items: NodeAuthUserItem[];
  group_inheritance: {
    min_members_all_nodes: number;
    min_members_direct: number;
    groups: NodeAuthGroupSummary[];
  };
}

export interface NodeAuthUserResult {
  user_id: number;
  ok: boolean;
  changed: boolean;
  inherited: boolean;
  error_code?: string;
  error_message?: string;
}

export interface PutAuthorizedUsersResponse {
  node_id: number;
  results: NodeAuthUserResult[];
}

// ---- 用户批量操作 ----
export interface BulkEligibleItem {
  user_id: number;
  email: string;
  name: string;
  snapshot: string;
  current_expires_at?: string | null;
  new_expires_at?: string | null;
  base?: "today" | "expiry" | string;
}

export interface BulkSkippedItem {
  user_id: number;
  email?: string;
  name?: string;
  reason_code: string;
  reason: string;
  snapshot?: string;
}

export interface RenewalLinkSummary {
  id: number;
  name: string;
  ends_at: string | null;
}

export interface BulkActionResult {
  user_id: number;
  email?: string;
  name?: string;
  ok: boolean;
  changed: boolean;
  skipped?: boolean;
  reason_code?: string;
  reason?: string;
  error_code?: string;
  error_message?: string;
  snapshot?: string;
  expires_at?: string | null;
  base?: string;
  renewal?: {
    extended: RenewalLinkSummary[];
    preserved: RenewalLinkSummary[];
  };
}

export interface BulkUserBatchDryRunResponse {
  dry_run: true;
  eligible: BulkEligibleItem[];
  skipped: BulkSkippedItem[];
  snapshots: Record<string, string>;
}

export interface BulkUserBatchExecuteResponse {
  dry_run: false;
  results: BulkActionResult[];
  snapshots: Record<string, string>;
  changed_count: number;
  skipped_count: number;
  failed_count: number;
}

export type BulkUserBatchResponse = BulkUserBatchDryRunResponse | BulkUserBatchExecuteResponse;

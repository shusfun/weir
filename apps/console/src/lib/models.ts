export interface Account {
  id: number;
  email: string;
  role: "admin" | "user";
  enabled: boolean;
  quota: number;
  used: number;
  expires: number;
  email_verified: boolean;
  totp_enrolled: boolean;
  password_weak?: boolean;
  password_weak_reason?: string;
  created_at: string;
}
export interface Device {
  id: number;
  name: string;
  status: string;
  last_seen: string;
  fingerprint: string;
  metadata: Record<string, unknown>;
  pair_expires: string;
}
export interface Grant {
  user_email?: string;
  id: number;
  user_id: number;
  device_id: number;
  inbound_id: number;
  enabled: boolean;
  status: string;
  allocated: number;
  used: number;
}
export interface Resource {
  id: number;
  kind: string;
  owner_id: number;
  key: string;
  data: Record<string, unknown>;
  node?: {valid:boolean;protocol?:string;server?:string;port?:number};
}
export interface Task {
  id: number;
  device_id: number;
  operation: string;
  status: string;
  revision: number;
  created_at: string;
  result?: unknown;
  attempts: number;
  expires_at?: string;
  leased_until?: string;
}
export interface Items<T> {
  items: T[];
  total?: number;
  page?: number;
  page_size?: number;
}
export function bytes(n: number | undefined) {
  if (n === undefined || !Number.isFinite(n)) return "未知";
  if (n === 0) return "0 B";
  const i = Math.min(4, Math.floor(Math.log(Math.abs(n)) / Math.log(1024)));
  return (
    (n / 1024 ** i).toLocaleString("zh-CN", { maximumFractionDigits: 2 }) +
    " " +
    ["B", "KiB", "MiB", "GiB", "TiB"][i]
  );
}
// 日志行的时刻：服务端记 UTC，按浏览器本地时间显示时:分:秒
export function clock(value: string) {
  const d = new Date(value);
  return Number.isNaN(+d) ? value : d.toLocaleTimeString("zh-CN", { hour12: false });
}
export function date(value: string | Date | undefined) {
  if (!value || (typeof value === "string" && value.startsWith("0001"))) return "尚无记录";
  const d = value instanceof Date ? value : new Date(value);
  return Number.isNaN(+d)
    ? "未知"
    : d.toLocaleString("zh-CN", { hour12: false });
}
export function shortDate(value: string | Date | undefined) {
  if (!value || (typeof value === "string" && value.startsWith("0001"))) return "尚无记录";
  const d = value instanceof Date ? value : new Date(value);
  return Number.isNaN(+d) ? "未知" : d.toLocaleDateString("zh-CN");
}
export function shortDateTime(value: string | Date | undefined) {
  if (!value || (typeof value === "string" && value.startsWith("0001"))) return "尚无记录";
  const d = value instanceof Date ? value : new Date(value);
  return Number.isNaN(+d)
    ? "未知"
    : d.toLocaleString("zh-CN", { hour12: false, year: "numeric", month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
}
// 上游 Subscription-Userinfo 的秒级 Unix 时间戳；不放进 date() 避免与 JS 毫秒时间戳混用
export function unixSeconds(value: number | undefined) {
  if (!value || !Number.isFinite(value) || value <= 0) return "尚无记录";
  return date(new Date(value * 1000));
}
export const labels: Record<string, string> = {
  active:"运行中",inactive:"已停止",unknown:"未知",
  enabled: "已启用",
  disabled: "已停用",
  approved: "在线",
  offline: "离线",
  pending: "待处理",
  recovery: "待恢复",
  revoked: "已撤销",
  applied: "已生效",
  unapplied: "待首次应用",
  running: "执行中",
  failed: "失败",
  expired: "已过期",
  queued: "待执行",
  success: "已完成",
  completed: "已完成",
  sent: "已发送",
};

export interface SourceUsage {
 status: "empty" | "available" | "partial" | "unknown";
 source: "upstream_subscription_userinfo";
 observed_at: string;
 included: number; excluded: number; disabled: number; unknown_sources: number;
 upload: string | null; download: string | null; total: string | null;
 remaining: string | null; expire: string | null;
}

export interface CatalogClient {id:string;name:string;description:string;platforms:string[];url:string;repo:string;icon:string;icon_data?:string;format:string;import:"copy"|"clash";enabled:boolean}
export interface ClientCatalog {clients:CatalogClient[];revision:string}

export type GateRole = "gate" | "scout";
export function effectiveGateRole(role?: string | null): GateRole {
  return role === "scout" ? "scout" : "gate";
}
export function isScoutGate(g?: { role?: string | null } | null): boolean {
  return effectiveGateRole(g?.role) === "scout";
}

export type EdgeCandidateState = "proposed" | "shadow" | "active" | "quarantined" | "retired";

export interface EdgePoolPolicy {
  top_k: number;
  explore_ratio_pct: number;
  min_users: number;
  min_goodput_bps: number;
  auto_promote: boolean;
  auto_quarantine: boolean;
  auto_adopt_probed?: boolean;
}

export type EdgeFeedFormat = "auto" | "text" | "cfst_csv" | "json";

export interface EdgeFeedDTO {
  id: number;
  pool_id: number;
  name: string;
  url: string;
  format: EdgeFeedFormat;
  enabled: boolean;
  interval_minutes: number;
  max_candidates: number;
  default_port: number;
  target_state: "proposed" | "shadow";
  fetch_gate_id?: number | null;
  auto_retire_stale: boolean;
  prune_after_hours: number;
  last_sync_at?: string | null;
  last_status: string;
  last_error?: string;
  last_count?: number | null;
  created_at: string;
  updated_at: string;
}

export interface EdgeCandidateDTO {
  id: number;
  pool_id: number;
  code: string;
  addr: string;
  port?: number;
  label: string;
  state: EdgeCandidateState;
  source: string;
  feed_id?: number | null;
  colo_hint?: string;
  priority: number;
  quarantine_count: number;
  recommend_retire: boolean;
  last_state_at?: string | null;
  last_seen_at?: string | null;
  state_reason?: string;
  created_at?: string;
}

export interface NodeEdgeCandidate extends EdgeCandidateDTO {
  probe_status?: "passed" | "failed" | "unknown" | null;
  probe_why?: string;
  probe_latency_ms?: number | null;
  probe_bps?: number | null;
  probe_at?: string | null;
  reachability?: number | null;
  goodput_p50_bps?: number | null;
  err_rate?: number | null;
  composite_score?: number | null;
  distinct_users?: number | null;
  source_bucket_id?: string;
  k_anon_ready?: boolean | null;
  traffic_conns?: number | null;
  low_goodput_ratio?: number | null;
  local_probe_ok_rate?: number | null;
  local_probe_goodput_bps?: number | null;
  origin_check_ok?: boolean | null;
}

export interface EdgeScoreRow {
  node_id: number;
  candidate_code: string;
  bucket_id: string;
  source_bucket_id: string;
  distinct_users: number | null;
  active_client_hours: number;
  hit_client_hours: number;
  reachability: number | null;
  goodput_p50_bps: number | null;
  err_rate: number | null;
  composite_score: number | null;
  k_anon_ready?: boolean | null;
  traffic_conns?: number | null;
  low_goodput_ratio?: number | null;
  local_probe_ok_rate?: number | null;
  local_probe_goodput_bps?: number | null;
  origin_check_ok?: boolean | null;
  computed_at?: string;
}

export interface EdgeScoreCandidate {
  code: string;
  addr: string;
  port?: number;
  label: string;
  state: EdgeCandidateState;
}

export interface EdgePoolCandidatesResponse {
  total: number;
  filtered_total: number;
  counts: Partial<Record<EdgeCandidateState, number>>;
  limit: number;
  offset: number;
  candidates: EdgeCandidateDTO[];
}

export interface SubscriptionCoverage {
  authorized_users: number;
  active_links: number;
  edge_active_candidates: number;
  edge_shadow_candidates: number;
}

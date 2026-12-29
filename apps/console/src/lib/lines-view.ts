// 线路页（VPS / 内核 / CF 优选池 / 落地代理）纯展示辅助函数，供页面与 node --test 共用。
import type { DraftImpactData } from "./drafts";
import type { ObjectWarning } from "./objects-core";

export interface FolderTagLike {
  id?: string;
  tone?: "neutral" | "ok" | "warn" | "bad" | "info";
}

export type DraftImpactLike = DraftImpactData;

export interface DraftBannerInput {
  origin?: string | null;
  danger?: boolean;
  impact?: DraftImpactData | null;
}

export interface KernelDownloadProgress {
  known: boolean;
  value: number | null;
  max: number | null;
  percent: number | null;
  valueText: string;
}

export interface KernelUpgradeImpact {
  text: string;
  tone: "unknown" | "muted" | "warn";
}

export type GateFilterKey = "all" | "online" | "attention" | "offline" | "expiring" | "traffic";

export interface GateCertHealthLike {
  cert_days?: number | null;
  cert_expiring?: boolean | null;
}

export interface CertExpiryLike {
  not_after?: string | null;
  expiring?: boolean | null;
}

export interface GateStatusLike {
  status?: string;
  online?: boolean;
  state?: string;
  object_state?: { status?: string; label?: string; reason?: string; warnings?: ObjectWarning[] };
  host?: { health?: { cert_days?: number | null; cert_expiring?: boolean | null; cert_not_before?: string | null } | null } | null;
  expiry_status?: string;
  traffic_state?: string;
  name?: string;
  public_host?: string;
  hostname?: string;
  provider_name?: string;
  billing_note?: string;
}

const CERT_FALLBACK_WARN_MS = 7 * 24 * 60 * 60 * 1000;

function validCertTimestampMs(value?: string | null): number {
  if (!value || value.startsWith("0001-")) return NaN;
  return Date.parse(value);
}

// isGateCertExpired：剩 <= 0 天（含今日到期与已过期）视为到期/已过期。
export function isGateCertExpired(h?: GateCertHealthLike | null): boolean {
  const days = h?.cert_days;
  return typeof days === "number" && Number.isFinite(days) && days <= 0;
}

// isGateCertWarning：统一 Gate 证书临期判断，优先采用后端 cert_expiring（兼容 6.6 天短期 IP 证书）。
export function isGateCertWarning(h?: GateCertHealthLike | null): boolean {
  const days = h?.cert_days;
  if (typeof days !== "number" || !Number.isFinite(days)) return false;
  if (days <= 0) return true;
  if (typeof h?.cert_expiring === "boolean") return h.cert_expiring;
  return days <= 7;
}

// isCertExpiring：统一证书对象临期判断，优先采用后端 expiring（已过期始终返回 true）。
export function isCertExpiring(c?: CertExpiryLike | null, nowMs = Date.now()): boolean {
  if (!c) return false;
  const expiry = validCertTimestampMs(c.not_after);
  if (Number.isFinite(expiry) && expiry <= nowMs) return true;
  if (typeof c.expiring === "boolean") return c.expiring;
  if (!Number.isFinite(expiry)) return false;
  return expiry <= nowMs + CERT_FALLBACK_WARN_MS;
}

const OFFLINE_OBJECT_STATES = new Set(["stale", "unknown", "revoked", "unavailable"]);
const ONLINE_OBJECT_STATES = new Set(["ok", "pending", "failed"]);

// isGateOnline：同一份 Gate 数据下在线 / 离线唯一口径。
// 优先采用后端 object_state（避免重连时陈旧 SSE telemetry 帧把 stale 误覆写为 online: true）。
export function isGateOnline(g: Pick<GateStatusLike, "online" | "object_state">): boolean {
  const status = g.object_state?.status;
  if (typeof status === "string" && status.length > 0) {
    if (OFFLINE_OBJECT_STATES.has(status)) return false;
    if (ONLINE_OBJECT_STATES.has(status)) return true;
  }
  return Boolean(g.online);
}

// gateObjectTone：把后端 object_state.status 映射为文件夹主色调。
export function gateObjectTone(status?: string): "ok" | "warn" | "bad" | "unknown" {
  switch (status) {
    case "ok":
      return "ok";
    case "failed":
      return "bad";
    case "partial":
    case "warning":
    case "pending":
    case "stale":
      return "warn";
    default:
      return "unknown";
  }
}

export function gateIsExpiring(g: Pick<GateStatusLike, "expiry_status">): boolean {
  return g.expiry_status === "expiring" || g.expiry_status === "expired";
}

export function gateIsTrafficTight(g: Pick<GateStatusLike, "traffic_state">): boolean {
  return g.traffic_state === "warning" || g.traffic_state === "critical";
}

export interface StatusBadgeMeta {
  label: string;
  tone: "ok" | "warn" | "bad" | "neutral";
  lamp: "ok" | "warn" | "bad" | "off" | "unknown";
}

// gateConnectionBadgeMeta：统一在线 / 离线 / 待生效 / 应用失败 / 已撤销的徽标色调与文案。
// 离线与待生效统一为 warn，应用失败为 bad，已撤销为 neutral/off。
export function gateConnectionBadgeMeta(g: Pick<GateStatusLike, "online" | "object_state" | "state" | "status">): StatusBadgeMeta {
  if (g.status === "revoked" || g.state === "revoked") {
    return { label: "已撤销", tone: "neutral", lamp: "off" };
  }
  if (g.state === "failed" || g.object_state?.status === "failed") {
    return { label: "应用失败", tone: "bad", lamp: "bad" };
  }
  if (!isGateOnline(g)) {
    return { label: "离线", tone: "warn", lamp: "warn" };
  }
  if (g.state === "pending" || g.object_state?.status === "pending") {
    return { label: "待生效", tone: "warn", lamp: "warn" };
  }
  if (g.object_state?.status === "ok" || g.state === "applied") {
    return { label: "在线", tone: "ok", lamp: "ok" };
  }
  return { label: "未知", tone: "neutral", lamp: "unknown" };
}

// gateFolderStatus：主运行状态徽章，与 isGateOnline / gateNeedsAttention 共用同一来源。
export function gateFolderStatus(
  g: Pick<GateStatusLike, "online" | "object_state">,
): { tone: "bad" | "warn" | "neutral"; text: string } | null {
  const status = g.object_state?.status;
  const tone = gateObjectTone(status);
  if (tone === "ok") return null;
  if (g.object_state?.label) {
    return { tone: tone === "bad" ? "bad" : tone === "warn" ? "warn" : "neutral", text: g.object_state.label };
  }
  if (!isGateOnline(g)) {
    return { tone: "warn", text: "离线" };
  }
  return { tone: "neutral", text: "未知" };
}

// gateStateCorruptWarning：读取后端附加的状态损坏告警（不改变 VPS 主运行状态）。
export function gateStateCorruptWarning(
  g: Pick<GateStatusLike, "object_state">,
): ObjectWarning | null {
  return g.object_state?.warnings?.find((w) => w.code === "gate_state_corrupt") ?? null;
}

// gateNeedsAttention：统一页头「N 件事要处理」、指标条与「需要注意」筛选口径。
export function gateNeedsAttention(g: GateStatusLike): boolean {
  if (g.status !== "active") return false;
  if (!isGateOnline(g) || g.state === "failed" || g.state === "pending") return true;
  if (gateObjectTone(g.object_state?.status) !== "ok") return true;
  if (gateStateCorruptWarning(g)) return true;
  if (isGateCertWarning(g.host?.health)) return true;
  if (gateIsExpiring(g)) return true;
  if (gateIsTrafficTight(g)) return true;
  return false;
}

export function summarizeGates(gates: readonly GateStatusLike[]): {
  total: number;
  online: number;
  offline: number;
  attention: number;
  expiring: number;
  traffic: number;
} {
  let online = 0;
  let offline = 0;
  let attention = 0;
  let expiring = 0;
  let traffic = 0;
  for (const g of gates) {
    if (isGateOnline(g)) online += 1;
    else offline += 1;
    if (gateNeedsAttention(g)) attention += 1;
    if (gateIsExpiring(g)) expiring += 1;
    if (gateIsTrafficTight(g)) traffic += 1;
  }
  return { total: gates.length, online, offline, attention, expiring, traffic };
}

export function filterGates<T extends GateStatusLike>(
  gates: readonly T[],
  filter: GateFilterKey,
  searchQuery: string,
): T[] {
  const q = searchQuery.trim().toLowerCase();
  return gates.filter((g) => {
    switch (filter) {
      case "online":
        if (!isGateOnline(g)) return false;
        break;
      case "attention":
        if (!gateNeedsAttention(g)) return false;
        break;
      case "offline":
        if (isGateOnline(g)) return false;
        break;
      case "expiring":
        if (!gateIsExpiring(g)) return false;
        break;
      case "traffic":
        if (!gateIsTrafficTight(g)) return false;
        break;
    }
    if (!q) return true;
    return [g.name, g.public_host, g.hostname, g.provider_name, g.billing_note]
      .filter((s): s is string => Boolean(s))
      .some((s) => s.toLowerCase().includes(q));
  });
}

// splitFolderTags 将玻璃文件夹前盖标签拆成「默认露出（异常/到期）」与「悬停显示（规格/地域/服务商/正常状态）」。
export function splitFolderTags<T extends FolderTagLike>(items: readonly T[]): { urgent: T[]; meta: T[] } {
  const urgent: T[] = [];
  const meta: T[] = [];
  for (const item of items) {
    if (item.tone === "bad" || item.tone === "warn") urgent.push(item);
    else meta.push(item);
  }
  return { urgent, meta };
}

const bannerOriginText: Record<string, string> = {
  admin_chat: "dsh 已起草",
  console: "控制台草稿",
  security_event: "安全事件起草",
  ops_analysis: "后台分析起草",
  laya_remediation: "Laya 自愈起草",
};

// draftBannerProgress 根据草稿来源与后端派生 impact 生成横幅进度行，缺失 restarting 状态时不臆测。
export function draftBannerProgress(draft: DraftBannerInput | null | undefined): string {
  if (!draft) return "";
  const parts: string[] = [];
  const origin = draft.origin && draft.origin in bannerOriginText ? bannerOriginText[draft.origin] : "待确认草稿";
  parts.push(origin);
  if (draft.impact?.restarts_kernel === false) parts.push("不会重启内核");
  else if (draft.impact?.restarts_kernel === true) parts.push("会重启内核");
  if (draft.danger) parts.push("高影响操作");
  return parts.join(" · ");
}

// kernelUpgradeImpact 计算内核矩阵「升级影响」列文本与色调；未上报运行版本时诚实返回 unknown。
export function kernelUpgradeImpact(
  running: Record<string, string> | null | undefined,
  upgrades: readonly string[],
  kernelNames: Record<string, string>,
): KernelUpgradeImpact {
  if (!running) return { text: "未上报运行版本", tone: "unknown" };
  if (upgrades.length === 0) return { text: "无需升级", tone: "muted" };
  return {
    text: `${upgrades.map((k) => kernelNames[k] ?? k).join("、")} 重启一次`,
    tone: "warn",
  };
}

// kernelDownloadProgress 将任务字节进度规范化为 DotMatrix 所需读数；未知总大小时返回 null 而非 0。
export function kernelDownloadProgress(
  progress?: { done?: number | null; total?: number | null } | null,
): KernelDownloadProgress {
  const done = progress?.done;
  const total = progress?.total;
  if (
    typeof done !== "number" ||
    typeof total !== "number" ||
    !Number.isFinite(done) ||
    !Number.isFinite(total) ||
    total <= 0
  ) {
    return { known: false, value: null, max: null, percent: null, valueText: "大小未知" };
  }
  const clampedDone = Math.max(0, Math.min(total, done));
  const percent = Math.max(0, Math.min(100, Math.round((clampedDone / total) * 100)));
  return {
    known: true,
    value: clampedDone,
    max: total,
    percent,
    valueText: `${percent}%`,
  };
}

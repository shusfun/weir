import type {
  ClientDeviceView,
  ClientOperator,
  ClientPushState,
  OperatorQualityGroup,
  PushLabelMeta,
  QualityCellDisplay,
  QualityHours,
  QualityRow,
} from "./types.ts";

export const UNKNOWN_TEXT = "未知";
export const INSUFFICIENT_TEXT = "样本不足";

export const qualityHoursOptions = [
  ["1", "1 小时"],
  ["6", "6 小时"],
  ["24", "24 小时"],
  ["168", "7 天"],
] as const;

const VALID_QUALITY_HOURS = new Set<number>([1, 6, 24, 168]);

const platformNames: Record<string, string> = {
  macos: "macOS",
  windows: "Windows",
  linux: "Linux",
  ios: "iOS",
  android: "Android",
};

const formatNames: Record<string, string> = {
  mihomo: "mihomo",
  singbox: "sing-box",
};

const diagnoseActionNames: Record<string, string> = {
  refetch_config: "重新拉配置",
  speedtest_line: "线路测速",
  report_errors: "上报最近错误",
};

export function parseQualityHours(raw: string | null | undefined): QualityHours {
  const n = Number(raw);
  return (VALID_QUALITY_HOURS.has(n) ? n : 24) as QualityHours;
}

export function platformLabel(platform: string | null | undefined): string {
  const key = platform?.trim().toLowerCase() ?? "";
  if (!key) return UNKNOWN_TEXT;
  return platformNames[key] ?? platform!.trim();
}

export function formatLabel(format: string | null | undefined): string {
  const key = format?.trim().toLowerCase() ?? "";
  if (!key) return UNKNOWN_TEXT;
  return formatNames[key] ?? format!.trim();
}

export function diagnoseActionLabel(action: string | null | undefined): string {
  const key = action?.trim() ?? "";
  if (!key) return UNKNOWN_TEXT;
  return diagnoseActionNames[key] ?? key;
}

export function diagnoseStatusMeta(status: string | null | undefined): {
  label: string;
  tone: "ok" | "warn" | "neutral";
} {
  switch (status) {
    case "pending":
      return { label: "等待设备响应", tone: "warn" };
    case "done":
      return { label: "已完成", tone: "ok" };
    case "expired":
      return { label: "已过期", tone: "neutral" };
    default:
      return { label: UNKNOWN_TEXT, tone: "neutral" };
  }
}

export function pushStateLabel(push: ClientPushState | null | undefined): PushLabelMeta {
  if (!push || push.behind === null || push.behind === undefined) {
    return { label: UNKNOWN_TEXT, tone: "neutral" };
  }
  if (push.behind) {
    return { label: "落后", tone: "warn" };
  }
  return { label: "已同步", tone: "ok" };
}

export function timeOrUnknown(iso: string | null | undefined, nowMs: number = Date.now()): string {
  if (!iso || iso.startsWith("0001")) return UNKNOWN_TEXT;
  const ts = new Date(iso).getTime();
  if (!Number.isFinite(ts) || ts <= 0) return UNKNOWN_TEXT;
  const s = Math.max(0, Math.round((nowMs - ts) / 1000));
  if (s < 60) return `${s} 秒前`;
  if (s < 3600) return `${Math.floor(s / 60)} 分钟前`;
  if (s < 86400) return `${Math.floor(s / 3600)} 小时前`;
  return `${Math.floor(s / 86400)} 天前`;
}

export function absoluteTimeOrUnknown(iso: string | null | undefined): string {
  if (!iso || iso.startsWith("0001")) return UNKNOWN_TEXT;
  const d = new Date(iso);
  if (Number.isNaN(d.getTime()) || d.getTime() <= 0) return UNKNOWN_TEXT;
  return d.toLocaleString("zh-CN", { hour12: false });
}

export function digestPreview(digest: string | null | undefined): string {
  const trimmed = digest?.trim() ?? "";
  return trimmed ? trimmed.slice(0, 12) : UNKNOWN_TEXT;
}

export function operatorLabel(op: ClientOperator | null | undefined): string {
  if (!op || !Number.isFinite(op.asn) || op.asn <= 0) return UNKNOWN_TEXT;
  const org = op.org?.trim() ?? "";
  return org ? `AS${op.asn} ${org}` : `AS${op.asn}`;
}

export function operatorGroupHeading(asn: number | null | undefined, org: string | null | undefined): string {
  if (asn == null || !Number.isFinite(asn) || asn <= 0) return "运营商未知";
  const orgName = org?.trim() ?? "";
  return orgName ? `AS${asn} · ${orgName}` : `AS${asn}`;
}

export function formatSuccessRate(rate: number | null | undefined): string {
  if (rate == null || !Number.isFinite(rate)) return UNKNOWN_TEXT;
  return `${(rate * 100).toFixed(1)}%`;
}

export function formatLatencyMs(ms: number | null | undefined, over?: boolean): string {
  if (ms == null || !Number.isFinite(ms)) return UNKNOWN_TEXT;
  const rounded = Math.round(ms);
  return over ? `>${rounded} ms` : `${rounded} ms`;
}

export function qualityCells(
  row: Pick<QualityRow, "insufficient" | "success_rate" | "p50_ms" | "p90_ms" | "p90_over">,
): QualityCellDisplay {
  if (row.insufficient) {
    return {
      successRate: INSUFFICIENT_TEXT,
      p50: INSUFFICIENT_TEXT,
      p90: INSUFFICIENT_TEXT,
      insufficient: true,
    };
  }
  return {
    successRate: formatSuccessRate(row.success_rate),
    p50: formatLatencyMs(row.p50_ms),
    p90: formatLatencyMs(row.p90_ms, row.p90_over),
    insufficient: false,
  };
}

export function groupQualityByOperator(rows: readonly QualityRow[]): OperatorQualityGroup[] {
  const buckets = new Map<string, OperatorQualityGroup>();
  for (const row of rows) {
    const known = row.asn != null && Number.isFinite(row.asn) && row.asn > 0;
    const asn = known ? row.asn! : null;
    const org = known ? (row.org?.trim() || null) : null;
    const key = known ? `as:${asn}` : "unknown";
    let group = buckets.get(key);
    if (!group) {
      group = {
        key,
        asn,
        org,
        heading: operatorGroupHeading(asn, org),
        rows: [],
      };
      buckets.set(key, group);
    } else if (known && !group.org && org) {
      group.org = org;
      group.heading = operatorGroupHeading(asn, org);
    }
    group.rows.push(row);
  }
  const groups = [...buckets.values()];
  groups.sort((a, b) => {
    if (a.asn === null && b.asn === null) return 0;
    if (a.asn === null) return 1;
    if (b.asn === null) return -1;
    return a.asn - b.asn;
  });
  for (const group of groups) {
    group.rows.sort((a, b) => a.line.localeCompare(b.line, "zh-CN"));
  }
  return groups;
}

export function summarizeDevices(devices: readonly ClientDeviceView[]): { total: number; online: number } {
  let online = 0;
  for (const d of devices) {
    if (!d.revoked_at && d.online) online += 1;
  }
  return { total: devices.length, online };
}

export function extractQualityLines(rows: readonly QualityRow[] | undefined): string[] {
  if (!rows?.length) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const r of rows) {
    const line = r.line?.trim();
    if (!line || seen.has(line)) continue;
    seen.add(line);
    out.push(line);
  }
  out.sort((a, b) => a.localeCompare(b, "zh-CN"));
  return out;
}

export function formatPairCountdown(expiresAt: string | null | undefined, nowMs: number = Date.now()): {
  label: string;
  expired: boolean;
} {
  if (!expiresAt) return { label: UNKNOWN_TEXT, expired: false };
  const target = new Date(expiresAt).getTime();
  if (!Number.isFinite(target)) return { label: UNKNOWN_TEXT, expired: false };
  const remainSec = Math.floor((target - nowMs) / 1000);
  if (remainSec <= 0) return { label: "已过期", expired: true };
  const mm = String(Math.floor(remainSec / 60)).padStart(2, "0");
  const ss = String(remainSec % 60).padStart(2, "0");
  return { label: `剩余 ${mm}:${ss}`, expired: false };
}

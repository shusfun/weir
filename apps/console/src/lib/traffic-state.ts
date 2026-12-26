import type { TrafficState } from "./core.ts";

export type TrafficTone = "accent" | "ok" | "warn" | "bad" | "off" | "unknown";

// 判断订阅额度是否处于中性「待分配额度」态：
// 优先以中心返回的 traffic_state === "idle" 为唯一来源；仅当响应未携带 traffic_state 时按 !unlimited && quota <= 0 兜底。
export function isTrafficIdle(
  trafficState: TrafficState | undefined,
  unlimited?: boolean,
  quota?: number | null,
): boolean {
  if (trafficState === "unlimited" || unlimited) return false;
  if (trafficState === "idle") return true;
  if (trafficState != null) return false;
  return typeof quota === "number" && Number.isFinite(quota) && quota <= 0;
}

export function trafficWidgetTone(input: {
  known: boolean;
  trafficState?: TrafficState;
  unlimited?: boolean;
  hasQuota: boolean;
  ratio: number;
}): TrafficTone {
  if (!input.known) return "unknown";
  if (input.trafficState === "unlimited" || input.unlimited) return "accent";
  if (input.trafficState === "idle" || input.trafficState === "unset") return "off";
  if (input.trafficState === "unknown") return "unknown";
  if (input.trafficState === "critical" || (input.hasQuota && input.ratio >= 0.95)) return "bad";
  if (input.trafficState === "warning" || (input.hasQuota && input.ratio >= 0.8)) return "warn";
  if (!input.hasQuota) return "off";
  return "accent";
}

export function trafficWidgetValueText(input: {
  known: boolean;
  pending: boolean;
  used: number;
  quota?: number | null;
  unlimited?: boolean;
  hasQuota: boolean;
  trafficState?: TrafficState;
  formatBytes: (n: number) => string;
}): string {
  if (!input.known) return input.pending ? "读取中" : "未知";
  if (input.trafficState === "unlimited" || input.unlimited) return `${input.formatBytes(input.used)} / 不限`;
  if (isTrafficIdle(input.trafficState, input.unlimited, input.quota)) return "待分配额度";
  if (input.trafficState === "unknown") return `${input.formatBytes(input.used)} / 未知`;
  if (input.trafficState === "unset") return "未设置额度";
  if (input.hasQuota && typeof input.quota === "number") return `${input.formatBytes(input.used)} / ${input.formatBytes(input.quota)}`;
  return "待分配额度";
}

export function trafficCaption(
  unlimited: boolean,
  quota: number,
  trafficState: TrafficState | undefined,
  formatBytes: (n: number) => string,
): string {
  if (trafficState === "unlimited" || unlimited) return "不限额度";
  if (isTrafficIdle(trafficState, unlimited, quota)) return "待分配额度";
  if (trafficState === "critical") {
    return quota > 0 ? `共 ${formatBytes(quota)} · 额度已接近或用尽` : "额度已接近或用尽";
  }
  if (trafficState === "warning") {
    return quota > 0 ? `共 ${formatBytes(quota)} · 已用超 80%` : "已用超 80%";
  }
  if (trafficState === "unset") return "未设置额度";
  if (trafficState === "unknown") return "额度状态未知";
  return quota > 0 ? `共 ${formatBytes(quota)}` : "待分配额度";
}

export function userQuotaSummary(
  used: number,
  unlimited: boolean,
  quota: number,
  trafficState: TrafficState | undefined,
  formatBytes: (n: number) => string,
): string {
  if (trafficState === "unlimited" || unlimited) return `已用 ${formatBytes(used)}（不限额度）`;
  if (isTrafficIdle(trafficState, unlimited, quota)) return `已用 ${formatBytes(used)} · 待分配额度`;
  if (trafficState === "unknown") return `已用 ${formatBytes(used)} · 额度状态未知`;
  if (trafficState === "unset") return `已用 ${formatBytes(used)} · 未设置额度`;
  if (quota > 0) return `已用 ${formatBytes(used)} / ${formatBytes(quota)}`;
  return `已用 ${formatBytes(used)} · 待分配额度`;
}

const isNonNegativeFinite = (n: number | null | undefined): n is number =>
  typeof n === "number" && Number.isFinite(n) && n >= 0;

const isPositiveFinite = (n: number | null | undefined): n is number =>
  typeof n === "number" && Number.isFinite(n) && n > 0;

// 订阅源上传 + 下载计数：任一字段缺失、负数或非有限数时返回 null（未知），不落 0。
export function sourceTrafficUsed(
  ui?: { upload?: number | null; download?: number | null } | null,
): number | null {
  if (!ui || !isNonNegativeFinite(ui.upload) || !isNonNegativeFinite(ui.download)) return null;
  const total = ui.upload + ui.download;
  return Number.isFinite(total) ? total : null;
}

export type SourceTrafficDisplay =
  | { mode: "meter"; used: number | null; quota: number; unlimited: boolean; text: string }
  | { mode: "text"; text: string };

// 订阅源用量口径：复用 trafficWidgetValueText。
// 上游 total 为 0 或缺失时按「未知」处理（不进入 TrafficUsage，避免显示「零额度」或 0%）；
// 仅当上游明确无限额或 total > 0 时才进入计量条。
export function resolveSourceTraffic(input: {
  used: number | null | undefined;
  quota?: number | null;
  unlimited?: boolean;
  formatBytes: (n: number) => string;
}): SourceTrafficDisplay {
  const used = isNonNegativeFinite(input.used) ? input.used : null;
  const format = (n: number) => (Number.isFinite(n) ? input.formatBytes(n) : "未知");
  if (input.unlimited) {
    const text = trafficWidgetValueText({
      known: true,
      pending: false,
      used: used ?? Number.NaN,
      quota: 0,
      unlimited: true,
      hasQuota: false,
      trafficState: "unlimited",
      formatBytes: format,
    });
    return { mode: "meter", used, quota: 0, unlimited: true, text };
  }
  if (isPositiveFinite(input.quota)) {
    const text = trafficWidgetValueText({
      known: true,
      pending: false,
      used: used ?? Number.NaN,
      quota: input.quota,
      unlimited: false,
      hasQuota: true,
      trafficState: "ok",
      formatBytes: format,
    });
    return { mode: "meter", used, quota: input.quota, unlimited: false, text };
  }
  const text = trafficWidgetValueText({
    known: used !== null,
    pending: false,
    used: used ?? Number.NaN,
    quota: input.quota,
    unlimited: false,
    hasQuota: false,
    trafficState: "unknown",
    formatBytes: format,
  });
  return { mode: "text", text };
}

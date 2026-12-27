// 速率与字节的唯一格式化来源。
// 约定：字节速率（Byte/s）按 1024 进制，单位 B/s、KiB/s、MiB/s、GiB/s、TiB/s，与 models.ts 的 bytes() 一致；
// 带宽（bit/s）按 1000 进制，单位 bps、Kbps、Mbps、Gbps；字节速率转带宽乘 8。
// 缺失、非有限数或负数一律是「未知」，0 是真实的 0，不当成未知；调用方若 0 表示「没测过」，先传 null 再格式化。

export const UNKNOWN_TEXT = "未知";

const BYTE_RATE_UNITS = ["B/s", "KiB/s", "MiB/s", "GiB/s", "TiB/s"] as const;
const BIT_RATE_UNITS = ["bps", "Kbps", "Mbps", "Gbps", "Tbps"] as const;

function isKnown(v: number | null | undefined): v is number {
  return typeof v === "number" && Number.isFinite(v) && v >= 0;
}

function scaled(value: number, base: number, units: readonly string[]): string {
  if (value === 0) return `0 ${units[0]}`;
  const power = Math.min(units.length - 1, Math.max(0, Math.floor(Math.log(value) / Math.log(base))));
  const n = value / base ** power;
  const text = power === 0 || n >= 100 ? String(Math.round(n)) : n.toFixed(1);
  return `${text} ${units[power]}`;
}

// 字节速率；未知时返回 null，供需要「无值不渲染」的调用方使用。
export function byteRateOrNull(bytesPerSecond: number | null | undefined): string | null {
  return isKnown(bytesPerSecond) ? scaled(bytesPerSecond, 1024, BYTE_RATE_UNITS) : null;
}

// 字节速率；未知时返回「未知」。
export function formatByteRate(bytesPerSecond: number | null | undefined): string {
  return byteRateOrNull(bytesPerSecond) ?? UNKNOWN_TEXT;
}

// 带宽（bit/s）；未知时返回「未知」。
export function formatBitRate(bitsPerSecond: number | null | undefined): string {
  return isKnown(bitsPerSecond) ? scaled(bitsPerSecond, 1000, BIT_RATE_UNITS) : UNKNOWN_TEXT;
}

// 已是 Mbps 的数值（如基准体检 download_mbps）；未知时返回「未知」。
export function formatMbps(mbps: number | null | undefined): string {
  return isKnown(mbps) ? formatBitRate(mbps * 1_000_000) : UNKNOWN_TEXT;
}

// 字节速率换算成 Mbps 数值；未知返回 null。
export function byteRateToMbps(bytesPerSecond: number | null | undefined): number | null {
  return isKnown(bytesPerSecond) ? (bytesPerSecond * 8) / 1_000_000 : null;
}

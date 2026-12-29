import { api } from "../api";

export interface GateRestartWindow {
  revision: number;
  since: string;
  eta: string;
  reason: string;
  active_connections: number | null;
  threshold: number | null;
}

export interface RestartWindowSettings {
  enabled: boolean;
  max_wait_minutes: number;
  threshold: number | null;
}

export interface RestartWindowApplyNowResult {
  gate_id: number;
  revision: number;
  released: true;
}

export function parseRestartWindowApplyNow(raw: unknown): RestartWindowApplyNowResult {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    throw new Error("立即生效返回格式不对");
  }
  const data = raw as Record<string, unknown>;
  if (
    typeof data.gate_id !== "number" ||
    !Number.isInteger(data.gate_id) ||
    typeof data.revision !== "number" ||
    !Number.isInteger(data.revision) ||
    data.released !== true
  ) {
    throw new Error("立即生效返回格式不对");
  }
  return {
    gate_id: data.gate_id,
    revision: data.revision,
    released: true,
  };
}

/** 格式化低峰重启预计时间：本地 24 小时制，同日返回 HH:MM，跨日次日返回「明天 HH:MM」，无效时间返回「未知」。 */
export function formatRestartWindowEta(eta: string | null | undefined, now: Date = new Date()): string {
  if (!eta || !eta.trim() || eta.trim().startsWith("0001")) return "未知";
  const target = new Date(eta);
  if (!Number.isFinite(target.getTime()) || !Number.isFinite(now.getTime())) return "未知";
  const hh = String(target.getHours()).padStart(2, "0");
  const mm = String(target.getMinutes()).padStart(2, "0");
  const hm = `${hh}:${mm}`;
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const startOfTarget = new Date(target.getFullYear(), target.getMonth(), target.getDate()).getTime();
  const diffDays = Math.round((startOfTarget - startOfToday) / 86_400_000);
  if (diffDays === 0) return hm;
  if (diffDays === 1) return `明天 ${hm}`;
  return `${target.getMonth() + 1}月${target.getDate()}日 ${hm}`;
}

export function formatRestartWindowStatus(rw: Pick<GateRestartWindow, "eta">, now: Date = new Date()): string {
  return `待生效，预计 ${formatRestartWindowEta(rw.eta, now)}`;
}

export function formatRestartWindowMeta(rw: Pick<GateRestartWindow, "active_connections" | "threshold">): string {
  const conn =
    typeof rw.active_connections === "number" && Number.isFinite(rw.active_connections)
      ? String(rw.active_connections)
      : "未知";
  const threshold =
    typeof rw.threshold === "number" && Number.isFinite(rw.threshold)
      ? String(rw.threshold)
      : "未知";
  return `等待低峰重启：当前 ${conn} 条连接 / 阈值 ${threshold}`;
}

export async function applyGateRestartWindowNow(gateId: number): Promise<RestartWindowApplyNowResult> {
  const data = await api(`/admin/gates/${gateId}/restart-window/apply-now`, "POST", {});
  return parseRestartWindowApplyNow(data);
}

export function getRestartWindowSettings(): Promise<RestartWindowSettings> {
  return api("/admin/gates/restart-window") as Promise<RestartWindowSettings>;
}

export function updateRestartWindowSettings(settings: RestartWindowSettings): Promise<RestartWindowSettings> {
  return api("/admin/gates/restart-window", "PUT", settings) as Promise<RestartWindowSettings>;
}

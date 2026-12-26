// 事件流是否连着：连着时由中心推送，只做慢节奏校对或完全停掉；断开时各处退回保底轮询，并写明「实时推送不可用」。
import { useSyncExternalStore } from "react";
import type { Query } from "@tanstack/react-query";

let live = false;
let lastEventAt = 0;
const listeners = new Set<() => void>();
const eventTimeListeners = new Set<() => void>();

export function isLive() {
  return live;
}

export function setLive(next: boolean) {
  if (next === live) return;
  live = next;
  for (const f of listeners) f();
}

export function getLastLiveEventAt() {
  return lastEventAt;
}

export function setLastLiveEventAt(ts: number) {
  if (!Number.isFinite(ts) || ts <= 0 || ts === lastEventAt) return;
  lastEventAt = ts;
  for (const f of eventTimeListeners) f();
}

export function onLiveEventAtChange(f: () => void) {
  eventTimeListeners.add(f);
  return () => void eventTimeListeners.delete(f);
}

export function useLastLiveEventAt() {
  return useSyncExternalStore(onLiveEventAtChange, getLastLiveEventAt, getLastLiveEventAt);
}

export function onLiveChange(f: () => void) {
  listeners.add(f);
  return () => void listeners.delete(f);
}

export function useLive() {
  return useSyncExternalStore(onLiveChange, isLive, isLive);
}

export type RefetchIntervalOption<TData = unknown, TError = unknown> =
  | number
  | false
  | ((query: Query<TData, TError, TData, any>) => number | false | undefined);

// liveRefetch：非组件或轮询回调内按当前 SSE 连接状态切换间隔。
export function liveRefetch(fallbackMs: number | false, reconcileMs?: number | false): number | false;
export function liveRefetch<TData = unknown, TError = unknown>(
  fallbackMs: RefetchIntervalOption<TData, TError>,
  reconcileMs?: RefetchIntervalOption<TData, TError>,
): (query: Query<TData, TError, TData, any>) => number | false | undefined;
export function liveRefetch<TData = unknown, TError = unknown>(
  fallbackMs: RefetchIntervalOption<TData, TError>,
  reconcileMs?: RefetchIntervalOption<TData, TError>,
): number | false | ((query: Query<TData, TError, TData, any>) => number | false | undefined) {
  if (typeof fallbackMs !== "function" && typeof reconcileMs !== "function") {
    if (fallbackMs === false) return false;
    return isLive() ? (reconcileMs ?? false) : fallbackMs;
  }
  return (query) => {
    const fb = typeof fallbackMs === "function" ? fallbackMs(query) : fallbackMs;
    if (isLive()) {
      if (fb === false) return false;
      if (reconcileMs === undefined) return false;
      return typeof reconcileMs === "function" ? reconcileMs(query) : reconcileMs;
    }
    return fb;
  };
}

// useLiveRefetch：订阅 SSE 在线状态。SSE 在线时返回 reconcileMs（默认 false 停用轮询，可传 60s–120s 慢校对）；断线时退回 fallbackMs。
export function useLiveRefetch(fallbackMs: number | false, reconcileMs?: number | false): number | false;
export function useLiveRefetch<TData = unknown, TError = unknown>(
  fallbackMs: RefetchIntervalOption<TData, TError>,
  reconcileMs?: RefetchIntervalOption<TData, TError>,
): (query: Query<TData, TError, TData, any>) => number | false | undefined;
export function useLiveRefetch<TData = unknown, TError = unknown>(
  fallbackMs: RefetchIntervalOption<TData, TError>,
  reconcileMs?: RefetchIntervalOption<TData, TError>,
): number | false | ((query: Query<TData, TError, TData, any>) => number | false | undefined) {
  const online = useLive();
  if (typeof fallbackMs !== "function" && typeof reconcileMs !== "function") {
    if (fallbackMs === false) return false;
    return online ? (reconcileMs ?? false) : fallbackMs;
  }
  return (query) => {
    const fb = typeof fallbackMs === "function" ? fallbackMs(query) : fallbackMs;
    if (online) {
      if (fb === false) return false;
      if (reconcileMs === undefined) return false;
      return typeof reconcileMs === "function" ? reconcileMs(query) : reconcileMs;
    }
    return fb;
  };
}

// 轮询时写在等待行末尾的说明
export const pollingNote = "实时推送不可用，每秒刷新";

// 全站统一待处理状态订阅器：汇总 /admin/notices、AI 草稿以及概览/运行观测上报的分域快照，
// 经 summarizeConsoleAttention 产出唯一「待处理」计数与标题口径，不额外发起重复请求。
import { useEffect, useMemo, useSyncExternalStore } from "react";
import type { AdminNoticesResponse } from "./core";
import { AI_DRAFTS_QUERY_KEY, type DraftsQueryResult } from "./drafts";
import { summarizeConsoleAttention, type ConsoleAttentionInput, type ConsoleAttentionSummary } from "./overview-todo";
import { queryClient } from "./query";

type SliceKey = "business" | "observe";

interface AttentionStoreState {
  business: Partial<Pick<ConsoleAttentionInput, "businessActionable" | "businessUnobserved" | "incompleteQueries" | "emptyInventory">>;
  observe: Partial<Pick<ConsoleAttentionInput, "observeActionable" | "healthAlerts" | "healthUnknown" | "failedQueries" | "critical">>;
}

let store: AttentionStoreState = {
  business: {},
  observe: {},
};
let noticesCache: { count: number | null; warn: boolean } = { count: null, warn: false };
let draftsCache: number | null = null;
const listeners = new Set<() => void>();

function emit() {
  for (const fn of listeners) fn();
}

function shallowEqual(a: Record<string, unknown>, b: Record<string, unknown>): boolean {
  const keysA = Object.keys(a);
  const keysB = Object.keys(b);
  if (keysA.length !== keysB.length) return false;
  for (const k of keysA) {
    if (a[k] !== b[k]) return false;
  }
  return true;
}

export function publishAttentionSlice<K extends SliceKey>(key: K, value: AttentionStoreState[K]) {
  if (shallowEqual(store[key] as Record<string, unknown>, value as Record<string, unknown>)) return;
  store = { ...store, [key]: value };
  emit();
}

export function usePublishAttentionSlice<K extends SliceKey>(key: K, value: AttentionStoreState[K]) {
  const serialized = JSON.stringify(value);
  useEffect(() => {
    publishAttentionSlice(key, JSON.parse(serialized) as AttentionStoreState[K]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, serialized]);
}

function readQueryCaches() {
  const noticesData = queryClient.getQueryData<AdminNoticesResponse>(["notices"]);
  const nextNoticesCount = Array.isArray(noticesData?.notices) ? noticesData.notices.length : null;
  const nextNoticesWarn = Array.isArray(noticesData?.notices)
    ? noticesData.notices.some((n) => n.level === "warn")
    : false;

  // 铃铛与全局提醒只计入需要确认的草稿，不计入不可读条数（不可读草稿由对应页面警告提示）。
  const draftsData = queryClient.getQueryData<DraftsQueryResult>(AI_DRAFTS_QUERY_KEY);
  const nextDrafts = Array.isArray(draftsData?.drafts) ? draftsData.drafts.length : null;

  let changed = false;
  if (nextNoticesCount !== noticesCache.count || nextNoticesWarn !== noticesCache.warn) {
    noticesCache = { count: nextNoticesCount, warn: nextNoticesWarn };
    changed = true;
  }
  if (nextDrafts !== draftsCache) {
    draftsCache = nextDrafts;
    changed = true;
  }
  return changed;
}

let cacheUnsub: (() => void) | null = null;
function ensureCacheSubscription() {
  if (cacheUnsub) return;
  readQueryCaches();
  cacheUnsub = queryClient.getQueryCache().subscribe(() => {
    if (readQueryCaches()) emit();
  });
}

function subscribe(listener: () => void) {
  ensureCacheSubscription();
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && cacheUnsub) {
      cacheUnsub();
      cacheUnsub = null;
    }
  };
}

let versionCounter = 0;
let lastStoreRef: AttentionStoreState = store;
let lastNoticesRef: { count: number | null; warn: boolean } = noticesCache;
let lastDraftsRef: number | null = draftsCache;
function getSnapshot(): number {
  if (store !== lastStoreRef || noticesCache !== lastNoticesRef || draftsCache !== lastDraftsRef) {
    lastStoreRef = store;
    lastNoticesRef = noticesCache;
    lastDraftsRef = draftsCache;
    versionCounter += 1;
  }
  return versionCounter;
}

export function useConsoleAttention(overrides?: ConsoleAttentionInput): ConsoleAttentionSummary {
  const version = useSyncExternalStore(subscribe, getSnapshot, () => 0);
  const overrideKey = overrides ? JSON.stringify(overrides) : "";
  return useMemo(() => {
    const noticeCount = overrides?.noticeCount !== undefined ? overrides.noticeCount : noticesCache.count;
    const draftCount = overrides?.draftCount !== undefined ? overrides.draftCount : draftsCache;
    const businessActionable =
      overrides?.businessActionable !== undefined
        ? overrides.businessActionable
        : (store.business.businessActionable ?? null);
    const businessUnobserved =
      overrides?.businessUnobserved !== undefined
        ? overrides.businessUnobserved
        : (store.business.businessUnobserved ?? 0);
    const observeActionable =
      overrides?.observeActionable !== undefined
        ? overrides.observeActionable
        : (store.observe.observeActionable ?? null);
    const incompleteQueries =
      overrides?.incompleteQueries !== undefined
        ? overrides.incompleteQueries
        : (store.business.incompleteQueries ?? 0);
    const failedQueries =
      overrides?.failedQueries !== undefined
        ? overrides.failedQueries
        : (store.observe.failedQueries ?? 0);
    const emptyInventory =
      overrides?.emptyInventory !== undefined
        ? overrides.emptyInventory
        : Boolean(store.business.emptyInventory);
    const healthAlerts =
      overrides?.healthAlerts !== undefined
        ? overrides.healthAlerts
        : (store.observe.healthAlerts ?? 0);
    const healthUnknown =
      overrides?.healthUnknown !== undefined
        ? overrides.healthUnknown
        : (store.observe.healthUnknown ?? 0);
    const critical =
      overrides?.critical !== undefined
        ? overrides.critical
        : Boolean(store.observe.critical || noticesCache.warn);
    return summarizeConsoleAttention({
      businessActionable,
      businessUnobserved,
      observeActionable,
      noticeCount,
      draftCount,
      incompleteQueries,
      failedQueries,
      emptyInventory,
      healthAlerts,
      healthUnknown,
      critical,
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [version, overrideKey]);
}

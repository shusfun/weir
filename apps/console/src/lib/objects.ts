// 对象类型、地址解析与对象级查询 hooks 唯一出口。
// 纯函数与类型定义在 ./objects-core.ts（供 node --test 直接导入），本文件统一导出 hooks。
// 对象上下文 / 健康 / 搜索均显式设 retry: false，需要即时返回错误而不是进入 lib/query 的 120 秒暂态宽限期。
import { useQuery as useStrictQuery } from "@tanstack/react-query";
import { api } from "../api";
import type { CommandSearchResponse } from "./core";
import {
  normalizeHealthKeys,
  type ObjectContextData,
  type ObjectHealthResponse,
  type ObjectType,
} from "./objects-core";

export * from "./objects-core";

export interface ObjectQueryOptions {
  enabled?: boolean;
  refetchInterval?: number | false;
  staleTime?: number;
}

// useObjectContext 读取 /api/v1/objects/:type/:key/context（关系、此刻、诚实可达性、问题、链路卡）。
export function useObjectContext(
  type: ObjectType | string | null | undefined,
  key: string | number | null | undefined,
  options?: ObjectQueryOptions,
) {
  const k = key == null ? "" : String(key).trim();
  const t = type ? String(type).trim() : "";
  const enabled = Boolean(t && k) && (options?.enabled ?? true);
  return useStrictQuery({
    queryKey: ["object-context", t, k],
    queryFn: ({ signal }) =>
      api(`/objects/${encodeURIComponent(t)}/${encodeURIComponent(k)}/context`, "GET", undefined, {
        signal,
      }) as Promise<ObjectContextData>,
    enabled,
    retry: false,
    staleTime: options?.staleTime ?? 10_000,
    refetchInterval: options?.refetchInterval ?? false,
  });
}

// useObjectHealth 批量读取 /api/v1/objects/health?type=&keys=（单批最多 200 个，自动去重排序保证缓存键稳定）。
export function useObjectHealth(
  type: ObjectType | string | null | undefined,
  keys: readonly (string | number)[],
  options?: ObjectQueryOptions,
) {
  const t = type ? String(type).trim() : "";
  const normalized = normalizeHealthKeys(keys);
  const sortedKey = [...normalized].sort().join(",");
  const enabled = Boolean(t && normalized.length > 0) && (options?.enabled ?? true);
  return useStrictQuery({
    queryKey: ["object-health", t, sortedKey],
    queryFn: ({ signal }) =>
      api(
        `/objects/health?type=${encodeURIComponent(t)}&keys=${encodeURIComponent(normalized.join(","))}`,
        "GET",
        undefined,
        { signal },
      ) as Promise<ObjectHealthResponse>,
    enabled,
    retry: false,
    staleTime: options?.staleTime ?? 30_000,
    refetchInterval: options?.refetchInterval ?? false,
  });
}

// useObjectSearch 调用扩展后的 /api/v1/search?q=&limit=（命令面板与对象检索共用）。
export function useObjectSearch(
  q: string,
  limit = 8,
  options?: { enabled?: boolean; admin?: boolean },
) {
  const trimmed = q.trim();
  const safeLimit = Math.max(1, Math.min(50, Math.floor(limit || 8)));
  const enabled = trimmed.length > 0 && (options?.enabled ?? true);
  return useStrictQuery({
    queryKey: ["command-search", options?.admin ?? null, trimmed, safeLimit],
    queryFn: ({ signal }) =>
      api(
        `/search?q=${encodeURIComponent(trimmed)}&limit=${safeLimit}`,
        "GET",
        undefined,
        { signal },
      ) as Promise<CommandSearchResponse>,
    enabled,
    retry: false,
    staleTime: 10_000,
  });
}

// 公开数据图层 TanStack Query Hooks：列表、单层快照（ETag 交给浏览器处理）、管理员设置与手动刷新。
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../../api";
import { useQuery } from "../../lib/query";
import type {
  AtlasData,
  OONIData,
  PublicLayerListResponse,
  PublicLayerSettings,
  PublicLayerSnapshot,
  RadarData,
  RemotePublicLayerId,
  TorData,
} from "./layers";

export interface PublicLayerPayloads {
  atlas: PublicLayerSnapshot<AtlasData> | null;
  tor: PublicLayerSnapshot<TorData> | null;
  ooni: PublicLayerSnapshot<OONIData> | null;
  radar: PublicLayerSnapshot<RadarData> | null;
}

export function usePublicLayersList(enabled = true) {
  return useQuery({
    queryKey: ["public-layers-list"],
    enabled,
    staleTime: 60_000,
    refetchInterval: false,
    queryFn: () => api("/public-layers") as Promise<PublicLayerListResponse>,
  });
}

async function fetchLayerSnapshot<T>(id: RemotePublicLayerId, signal?: AbortSignal): Promise<PublicLayerSnapshot<T>> {
  const res = await fetch(`/api/v1/public-layers/${encodeURIComponent(id)}`, {
    method: "GET",
    credentials: "same-origin",
    signal,
  });
  if (!res.ok) {
    let code = "public_layer_unavailable";
    let message = "公开数据图层暂不可用。";
    try {
      const body = (await res.json()) as { error?: { code?: string; message?: string } };
      if (body?.error?.code) code = body.error.code;
      if (body?.error?.message) message = body.error.message;
    } catch {
      // 忽略非 JSON 错误体
    }
    throw new ApiError(message, code, res.status);
  }
  const json = (await res.json()) as PublicLayerSnapshot<T>;
  const staleHeader = res.headers.get("X-Weir-Layer-Status");
  return {
    ...json,
    stale: staleHeader === "stale",
  };
}

export function usePublicLayerData<T>(id: RemotePublicLayerId, enabled: boolean) {
  return useQuery({
    queryKey: ["public-layer-data", id],
    enabled,
    staleTime: 120_000,
    retry: 1,
    queryFn: ({ signal }) => fetchLayerSnapshot<T>(id, signal),
  });
}

export function usePublicLayersAdminSettings(enabled = true) {
  return useQuery({
    queryKey: ["public-layers-settings"],
    enabled,
    staleTime: 30_000,
    queryFn: () => api("/admin/settings/public-layers") as Promise<PublicLayerSettings>,
  });
}

export function useSavePublicLayersSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (patch: {
      enabled?: boolean;
      layers?: Partial<Record<RemotePublicLayerId, boolean>>;
      fetch_mode?: "direct" | "gate";
      fetch_gate_id?: number;
      radar_token?: string;
      clear_radar_token?: boolean;
    }) => api("/admin/settings/public-layers", "PUT", patch) as Promise<PublicLayerSettings>,
    onSuccess: async () => {
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["public-layers-settings"] }),
        qc.invalidateQueries({ queryKey: ["public-layers-list"] }),
        qc.invalidateQueries({ queryKey: ["public-layer-data"] }),
      ]);
    },
  });
}

export function useRefreshPublicLayer() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: RemotePublicLayerId) => api(`/admin/public-layers/${encodeURIComponent(id)}/refresh`, "POST"),
    onSettled: async () => {
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["public-layers-list"] }),
        qc.invalidateQueries({ queryKey: ["public-layer-data"] }),
      ]);
    },
  });
}

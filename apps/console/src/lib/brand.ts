// 站点品牌动态读取（GET /api/v1/brand）与网页标题同步。
import { useEffect } from "react";
import { useQuery } from "./query";
import { maskSensitiveText, usePrivacy } from "./privacy";

export interface BrandInfo {
  name: string;
  support_url: string;
  has_logo: boolean;
  logo_version: string;
}

export const defaultBrand: BrandInfo = {
  name: "Weir",
  support_url: "",
  has_logo: false,
  logo_version: "0",
};

export function brandInitial(name: string): string {
  const first = Array.from(name.trim())[0];
  return first ? first.toUpperCase() : "W";
}

export function isHttpUrl(url?: string | null): boolean {
  return /^https?:\/\/\S+/i.test((url ?? "").trim());
}

function normalizeBrand(raw: unknown): BrandInfo {
  if (!raw || typeof raw !== "object") return defaultBrand;
  const d = raw as Record<string, unknown>;
  const name = typeof d.name === "string" ? d.name.trim() : "";
  const supportUrl = typeof d.support_url === "string" ? d.support_url.trim() : "";
  return {
    name: name || defaultBrand.name,
    support_url: supportUrl,
    has_logo: Boolean(d.has_logo),
    logo_version: d.logo_version != null && String(d.logo_version).trim() ? String(d.logo_version).trim() : "0",
  };
}

export function useBrandQuery() {
  return useQuery({
    queryKey: ["brand"],
    staleTime: 60_000,
    retry: false,
    queryFn: async () => {
      const res = await fetch("/api/v1/brand", { credentials: "same-origin", cache: "no-cache" });
      if (res.status === 404) return defaultBrand;
      if (!res.ok) throw new Error(`读取站点品牌失败（HTTP ${res.status}）`);
      const body = await res.json().catch(() => null);
      return normalizeBrand(body);
    },
  });
}

export function useBrand(): BrandInfo {
  return useBrandQuery().data ?? defaultBrand;
}

export function useDocumentTitle(pageTitle?: string | null) {
  const brand = useBrand();
  const { masked } = usePrivacy();
  useEffect(() => {
    const rawSub = pageTitle?.trim();
    const sub = rawSub ? maskSensitiveText(rawSub, masked) : "";
    const brandName = maskSensitiveText(brand.name, masked);
    document.title = sub ? `${sub} · ${brandName}` : brandName;
  }, [pageTitle, brand.name, masked]);
}

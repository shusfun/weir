// 普通用户侧栏「本月流量」迷你 DotMatrix 挂件（V16，对照 CSecurity.png）：
// 严格读取 GET /api/v1/me/subscription（与订阅页共享 ["me-subscription"] 缓存，不读 /me/usage）。
// 缺失或读取失败显示「未知」，不落 0。
import { DotMatrix } from "@weir/ui";
import { api } from "../api";
import { useLiveRefetch, useQuery } from "../lib/query";
import { bytes, date } from "../lib/models";
import type { SubscriptionExpiryStatus, TrafficState } from "../lib/core";
import { isTrafficIdle, trafficWidgetTone, trafficWidgetValueText } from "../lib/traffic-state";

interface MeSubscriptionSummary {
  quota: number;
  unlimited: boolean;
  used: number;
  expires_at?: string | null;
  monthly_reset: boolean;
  next_reset?: string | null;
  expiry_status?: SubscriptionExpiryStatus;
  days_left?: number | null;
  reset_in_days?: number | null;
  traffic_state?: TrafficState;
}

export function NavUsageWidget({ collapsed = false }: { collapsed?: boolean }) {
  const interval = useLiveRefetch(30_000, 120_000);
  const q = useQuery({
    queryKey: ["me-subscription"],
    queryFn: () => api("/me/subscription") as Promise<MeSubscriptionSummary>,
    refetchInterval: interval,
  });

  if (collapsed) return null;

  const s = q.data;
  const known = !q.isError && s != null && typeof s.used === "number" && Number.isFinite(s.used);
  const unlimited = Boolean(known && (s.traffic_state === "unlimited" || s.unlimited));
  const idle = Boolean(known && isTrafficIdle(s.traffic_state, s.unlimited, s.quota));
  const hasQuota = Boolean(known && !unlimited && !idle && typeof s.quota === "number" && Number.isFinite(s.quota) && s.quota > 0);
  const ratio = hasQuota ? s!.used / s!.quota : 0;
  const tone = trafficWidgetTone({
    known,
    trafficState: s?.traffic_state,
    unlimited,
    hasQuota,
    ratio,
  });

  const valueText = trafficWidgetValueText({
    known,
    pending: q.isPending,
    used: s?.used ?? 0,
    quota: s?.quota,
    unlimited,
    hasQuota,
    trafficState: s?.traffic_state,
    formatBytes: bytes,
  });

  const resetCaption = !known
    ? q.isError
      ? "读取失败，稍后重试"
      : "正在同步额度"
    : s?.monthly_reset
      ? s.next_reset
        ? `${date(s.next_reset).split(" ")[0]} 重置`
        : s.reset_in_days != null
          ? `${s.reset_in_days} 天后重置`
          : "每月自动重置"
      : s?.expires_at
        ? `${date(s.expires_at).split(" ")[0]} 到期`
        : "不自动重置";

  return (
    <div
      data-slot="nav-usage-widget"
      className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] p-[var(--weir-gap-13)]"
    >
      <DotMatrix
        label="本月流量"
        value={hasQuota ? s!.used : null}
        max={hasQuota ? s!.quota : null}
        valueText={valueText}
        columns={17}
        rows={2}
        tone={tone}
      />
      <div className="mt-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-3)]">{resetCaption}</div>
    </div>
  );
}

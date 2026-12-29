// 订阅快照「回到上一份」纯函数（零运行时依赖，供组件与 node --test 共用）。

export interface SubscriptionSnapshot {
  id: number;
  created_at: string;
  override: boolean;
  override_at?: string | null;
}

export const MAX_VISIBLE_SNAPSHOTS = 5;

export function subscriptionSnapshotEndpoints(admin: boolean, userId?: number) {
  const base = admin ? `/admin/users/${userId}/subscription` : "/me/subscription";
  return {
    list: `${base}/snapshots`,
    restore: (sid: number) => `${base}/snapshots/${sid}/restore`,
    cancelOverride: `${base}/override`,
  };
}

export function visibleSnapshots(
  items: readonly SubscriptionSnapshot[] | null | undefined,
): SubscriptionSnapshot[] {
  if (!Array.isArray(items) || items.length === 0) return [];
  return items.slice(0, MAX_VISIBLE_SNAPSHOTS);
}

export function activeOverrideSnapshot(
  items: readonly SubscriptionSnapshot[] | null | undefined,
): SubscriptionSnapshot | null {
  if (!Array.isArray(items)) return null;
  return items.find((item) => Boolean(item?.override)) ?? null;
}

export function formatOverrideBannerText(
  snapshot: SubscriptionSnapshot | null | undefined,
  formatTime: (iso: string) => string,
): string {
  if (!snapshot) return "";
  const formatted = formatTime(snapshot.created_at).trim() || "未知";
  return `正在使用 ${formatted} 的订阅设置，管理员下次保存改动或你取消后恢复正常`;
}

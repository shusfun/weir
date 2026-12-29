// 订阅快照「回到上一份」状态条与列表：普通用户（/me）与管理员（/admin/users/:uid）共用。
import { Badge, Button, InsetGroup, InsetRow, InsetRows, Notice, SkeletonList, useConfirm } from "@weir/ui";
import { api } from "../api";
import { useRowAction } from "../lib/action";
import { date } from "../lib/models";
import { useQuery } from "../lib/query";
import {
  activeOverrideSnapshot,
  formatOverrideBannerText,
  subscriptionSnapshotEndpoints,
  visibleSnapshots,
  type SubscriptionSnapshot,
} from "../lib/sub-snapshots";
import { State } from "./feedback";

function useSubscriptionSnapshots(admin: boolean, userId?: number) {
  const endpoints = subscriptionSnapshotEndpoints(admin, userId);
  const queryKey = ["sub-snapshots", admin ? userId : "me"];
  const q = useQuery({
    queryKey,
    enabled: !admin || Boolean(userId),
    queryFn: async () => (await api(endpoints.list)).items as SubscriptionSnapshot[],
  });
  const invalidateKeys: (readonly unknown[])[] = admin && userId
    ? [["links", `/admin/users/${userId}`], ["node-catalog", userId], ["user", userId]]
    : [["links", "/me"], ["my-nodes"]];
  const action = useRowAction<string>({
    refetch: q.refetch,
    invalidate: invalidateKeys,
  });
  return { q, endpoints, action };
}

export function SubscriptionOverrideBanner({
  admin,
  userId,
}: {
  admin: boolean;
  userId?: number;
}) {
  const { q, endpoints, action } = useSubscriptionSnapshots(admin, userId);
  const active = activeOverrideSnapshot(q.data);
  if (!active) return null;
  async function cancelOverride() {
    await action.run(
      "cancel",
      () => api(endpoints.cancelOverride, "DELETE"),
      "已取消回退，恢复当前订阅设置",
    );
  }
  return (
    <Notice tone="warn" role="status">
      <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
        <span>{formatOverrideBannerText(active, date)}</span>
        <Button
          size="sm"
          variant="outline"
          disabled={action.isBusy()}
          busy={action.isBusy("cancel")}
          busyText="正在取消…"
          onClick={() => void cancelOverride()}
        >
          取消回退
        </Button>
      </div>
    </Notice>
  );
}

export function SubscriptionSnapshotsCard({
  admin,
  userId,
}: {
  admin: boolean;
  userId?: number;
}) {
  const confirm = useConfirm();
  const { q, endpoints, action } = useSubscriptionSnapshots(admin, userId);
  const items = visibleSnapshots(q.data);

  async function restore(snap: SubscriptionSnapshot) {
    const label = date(snap.created_at) || "未知时间";
    const ok = await confirm({
      title: `回到 ${label} 的订阅设置？`,
      description: "恢复后将临时使用这份快照；管理员下次保存改动或你点击「取消回退」后恢复正常。",
      confirmText: "回到这一份",
    });
    if (!ok) return;
    await action.run(
      `restore:${snap.id}`,
      () => api(endpoints.restore(snap.id), "POST"),
      "已回到选定的订阅快照",
    );
  }

  return (
    <InsetGroup
      title="订阅版本快照"
      description="保留最近 5 份订阅设置快照，需要时可临时回到上一份。"
    >
      {q.isPending || q.error ? (
        <State
          loading={q.isPending}
          error={q.error}
          onRetry={() => void q.refetch()}
          skeleton={<SkeletonList rows={2} lines={1} className="stack" />}
        />
      ) : items.length === 0 ? (
        <State empty="还没有可回退的版本" />
      ) : (
        <InsetRows>
          {items.map((snap) => (
            <InsetRow
              key={snap.id}
              className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]"
            >
              <div className="flex min-w-0 flex-wrap items-center gap-[var(--weir-gap-9)]">
                <span className="font-[family-name:var(--weir-mono)] text-meta tabular-nums">
                  {date(snap.created_at) || "时间未知"}
                </span>
                {snap.override && (
                  <Badge variant="soft" tone="warn">正在使用</Badge>
                )}
              </div>
              <Button
                size="sm"
                variant="outline"
                disabled={snap.override || action.isBusy()}
                busy={action.isBusy(`restore:${snap.id}`)}
                busyText="正在回退…"
                onClick={() => void restore(snap)}
              >
                {snap.override ? "正在使用" : "回到这一份"}
              </Button>
            </InsetRow>
          ))}
        </InsetRows>
      )}
    </InsetGroup>
  );
}

// 管理员通知：中心按当前状态算出要处理的问题（缺内核、版本没有驱动、有新版本、到期提醒、流量泄漏等），
// 每条带处理按钮，可以忽略与恢复；到期通知支持带 CAS 校验的就地续费。只给管理员看。
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../lib/query";
import { useLiveRefetch } from "../lib/live";
import { Link, useNavigate } from "react-router-dom";
import {
  ActionGroup, Badge, BouncyGroup, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle,
  Form, Popover, PopoverContent, PopoverTrigger, ScrollArea, Segmented, TextLink,
} from "@weir/ui";
import { Bell } from "lucide-react";
import { api, isConflict, translateErrorCode } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { useConsoleAttention } from "../lib/console-attention";
import { dateInput, type AdminNotice, type AdminNoticesResponse } from "../lib/core";
import { date } from "../lib/models";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { DraftsPending, useDrafts } from "./draft-confirm";
import { unreadableDraftsText } from "../lib/drafts";
import { ASSETS_SUMMARY_QUERY_KEY } from "./expiry-fields";
import { ConflictNotice } from "./feedback";

const renewalCycleLabels: Record<string, string> = {
  monthly: "按月",
  quarterly: "按季",
  semiannual: "半年",
  annual: "按年",
};

function editUrlForRenewNotice(notice: AdminNotice): string {
  const action = notice.action;
  if (action?.target_type === "gate" && action.target_id) {
    return `/gates?edit=${action.target_id}`;
  }
  if (action?.target_type === "exit" && action.target_id) {
    return `/proxies?exit=${action.target_id}`;
  }
  return action?.to || "/gates";
}

function RenewNoticeDialog({
  notice,
  masked,
  onClose,
}: {
  notice: AdminNotice;
  masked: boolean;
  onClose: () => void;
}) {
  const client = useQueryClient();
  const action = notice.action!;
  const targetType = action.target_type === "exit" ? "exit" : "gate";
  const targetId = action.target_id ?? 0;
  const currentExpiry = action.expected_expires_at
    ? dateInput(action.expected_expires_at) || date(action.expected_expires_at)
    : "未设置";
  const cycleText = action.renewal_cycle ? (renewalCycleLabels[action.renewal_cycle] ?? action.renewal_cycle) : "默认周期";

  const renew = useFormAction(
    () => {
      const endpoint = targetType === "exit" ? `/admin/exits/${targetId}/renew` : `/admin/gates/${targetId}/renew`;
      return api(endpoint, "POST", { expected_expires_at: action.expected_expires_at || null });
    },
    {
      ok: "已更新到期日期",
      invalidate: [["notices"], ["gates"], ["exits"], ASSETS_SUMMARY_QUERY_KEY],
      onSuccess: () => onClose(),
    },
  );

  const reloadOnConflict = () => {
    void Promise.all([
      client.invalidateQueries({ queryKey: ["notices"] }),
      client.invalidateQueries({ queryKey: ["gates"] }),
      client.invalidateQueries({ queryKey: ["exits"] }),
      client.invalidateQueries({ queryKey: ASSETS_SUMMARY_QUERY_KEY }),
    ]);
    onClose();
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !renew.busy && onClose()}>
      <DialogContent size="sm">
        <DialogTitle>确认已续费</DialogTitle>
        <DialogDescription>
          按当前保存的续费周期顺延到期日（带并发版本校验）。
        </DialogDescription>
        <Form busy={renew.busy} errors={renew.errors} onSubmit={() => void renew.submit()}>
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-2 rounded-[var(--weir-radius)] border border-[var(--weir-line)] bg-[var(--weir-well)] p-3 text-body">
            <dt className="text-[var(--weir-ink-3)]">对象</dt>
            <dd className="min-w-0 break-words font-medium">
              {targetType === "exit" ? "落地代理" : "VPS"} · {maskSensitiveText(notice.title, masked)}
            </dd>
            <dt className="text-[var(--weir-ink-3)]">当前到期日</dt>
            <dd className="font-mono">{currentExpiry}</dd>
            <dt className="text-[var(--weir-ink-3)]">续费周期</dt>
            <dd>{cycleText}</dd>
          </dl>
          <ConflictNotice error={renew.raw} onReload={reloadOnConflict} />
          <DialogFooter error={!isConflict(renew.raw) ? renew.error : ""}>
            <Button type="button" variant="ghost" disabled={renew.busy} onClick={onClose}>
              取消
            </Button>
            <Button type="submit" disabled={renew.busy || targetId <= 0} busy={renew.busy} busyText="正在更新…">
              确认续费
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

export function NoticesButton() {
  const { masked } = usePrivacy();
  const [open, setOpen] = useState(false);
  const [scope, setScope] = useState("open");
  const [renewTarget, setRenewTarget] = useState<AdminNotice | null>(null);
  const nav = useNavigate();
  const client = useQueryClient();

  const noticesInterval = useLiveRefetch(60_000, 120_000);
  const openQuery = useQuery({
    queryKey: ["notices"],
    queryFn: () => api("/admin/notices") as Promise<AdminNoticesResponse>,
    refetchInterval: noticesInterval,
  });
  const allQuery = useQuery({
    queryKey: ["notices", "all"],
    queryFn: () => api("/admin/notices?include_dismissed=1") as Promise<AdminNoticesResponse>,
    enabled: open && scope === "all",
  });

  const activeQuery = scope === "all" ? allQuery : openQuery;
  const { run, isBusy } = useRowAction<string>({ invalidate: [["notices"]] });
  const openList = openQuery.data?.notices ?? [];
  const list = activeQuery.data?.notices ?? [];
  const draftsQuery = useDrafts();
  // 铃铛数字只计入需要确认的草稿，不计入不可读条数（不可读草稿在弹层 DraftsUnreadableNotice 与读屏文案提示）。
  const drafts = draftsQuery.data?.drafts.length ?? 0;
  const unreadableDrafts = draftsQuery.data?.unreadableCount ?? 0;
  const unreadableHint = unreadableDraftsText(unreadableDrafts);
  const attention = useConsoleAttention({
    noticeCount: openQuery.isSuccess ? openList.length : null,
    draftCount: draftsQuery.isSuccess ? drafts : null,
  });
  const count = attention.bellCount;
  const warn = attention.tone === "bad" || drafts > 0 || openList.some((n) => n.level === "warn");

  const act = (n: AdminNotice) => {
    const a = n.action!;
    if (a.kind === "fetch_kernel") {
      return run(
        n.id,
        async () => {
          await api(`/admin/kernels/${a.kernel}/fetch`, "POST", { version: a.version });
          await client.invalidateQueries({ queryKey: ["jobs"] });
          setOpen(false);
          nav("/kernels");
        },
        `开始下载 ${a.kernel} ${a.version}`,
      );
    }
    if (a.kind === "renew") {
      if (a.can_quick_renew) {
        setOpen(false);
        setRenewTarget(n);
        return;
      }
      setOpen(false);
      nav(editUrlForRenewNotice(n));
      return;
    }
    setOpen(false);
    nav(a.kind === "update" ? "/system?setting=update" : (a.to ?? "/"));
  };

  return (
    <>
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger
          render={
            <Button
              variant="ghost"
              size="icon-sm"
              className="relative"
              aria-label={
                (count ? `通知：${count} 条待处理` : "通知：没有待处理") +
                (unreadableHint ? `（${unreadableHint}）` : "")
              }
            />
          }
        >
          <Bell />
          {count > 0 && (
            <span
              className={
                "absolute -top-0.5 -right-0.5 max-[900px]:top-1 max-[900px]:right-1 " +
                "min-w-4 rounded-full px-1 text-center text-fine font-semibold text-[var(--weir-badge-ink)] " +
                (warn ? "bg-[var(--weir-badge-bad)]" : "bg-[var(--weir-badge)]")
              }
            >
              {count}
            </span>
          )}
        </PopoverTrigger>
        <PopoverContent className="w-[min(92vw,396px)] p-0">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--weir-line)] px-3 py-2">
            <strong>通知</strong>
            <Segmented
              size="sm"
              aria-label="通知范围"
              value={scope}
              onValueChange={setScope}
              options={[
                ["open", `待处理 ${count}`],
                ["all", "全部"],
              ] as const}
            />
          </div>
          <DraftsPending onOpen={() => setOpen(false)} />
          {activeQuery.error ? (
            <p className="m-0 p-3 text-body text-[var(--weir-bad-ink)]">通知读取失败，稍后重试。</p>
          ) : list.length === 0 ? (
            (drafts > 0 || unreadableDrafts > 0) && scope === "open" ? null : (
              <p className="m-0 p-3 text-body text-[var(--weir-ink-3)]">
                {activeQuery.isPending ? "正在读取…" : scope === "all" ? "没有通知记录。" : "没有待处理的问题。"}
              </p>
            )
          ) : (
            <ScrollArea className="max-h-[60vh]">
              {scope === "open" ? (
                <BouncyGroup
                  className="px-3 py-2"
                  defaultExpanded
                  title={`待处理提醒（${list.length}）`}
                  onDismiss={(id) =>
                    void run(
                      id + ":dismiss",
                      () => api(`/admin/notices/${encodeURIComponent(id)}/dismiss`, "POST"),
                      "已忽略",
                    )
                  }
                  items={list.map((n) => {
                    const reasonText = typeof n.extra?.reason === "string" ? n.extra.reason : "";
                    const isRenew = n.action?.kind === "renew";
                    const canQuickRenew = Boolean(isRenew && n.action?.can_quick_renew);
                    return {
                      id: n.id,
                      tone: n.level === "warn" ? "warn" : "info",
                      title: maskSensitiveText(n.title, masked),
                      description: (
                        <>
                          {n.detail && <span className="block break-words">{maskSensitiveText(translateErrorCode(n.detail), masked)}</span>}
                          {reasonText && <span className="block break-words text-[var(--weir-ink-3)]">{maskSensitiveText(translateErrorCode(reasonText), masked)}</span>}
                          {isRenew && !canQuickRenew && (
                            <span className="block text-[var(--weir-ink-3)]">尚未设置续费周期，请前往编辑补充周期。</span>
                          )}
                        </>
                      ),
                      action: n.action ? (
                        !isRenew ? (
                          <Button size="xs" variant="outline" disabled={isBusy()} busy={isBusy(n.id)} busyText="正在开始…" onClick={() => void act(n)}>
                            {n.action.label}
                          </Button>
                        ) : canQuickRenew ? (
                          <Button size="xs" variant="outline" disabled={isBusy()} onClick={() => void act(n)}>
                            我已续费
                          </Button>
                        ) : (
                          <Button size="xs" variant="outline" disabled={isBusy()} onClick={() => void act(n)}>
                            补充续费周期
                          </Button>
                        )
                      ) : undefined,
                    };
                  })}
                />
              ) : (
                <ul className="m-0 list-none p-0">
                  {list.map((n) => {
                    const isDismissed = Boolean(n.dismissed);
                    const reasonText = typeof n.extra?.reason === "string" ? n.extra.reason : "";
                    const isRenew = n.action?.kind === "renew";
                    const canQuickRenew = Boolean(isRenew && n.action?.can_quick_renew);
                    return (
                      <li
                        key={n.id}
                        className={
                          "stack border-b border-[var(--weir-line)] px-3 py-2 last:border-0 " +
                          (isDismissed ? "bg-[var(--weir-well)] opacity-65" : "")
                        }
                      >
                        <div className="flex flex-wrap items-start gap-2">
                          <Badge variant="soft" tone={isDismissed ? "neutral" : n.level === "warn" ? "warn" : "neutral"}>
                            {isDismissed ? "已忽略" : n.level === "warn" ? "待处理" : "提示"}
                          </Badge>
                          <strong className="min-w-0 flex-1 break-words text-body">{maskSensitiveText(n.title, masked)}</strong>
                        </div>
                        {n.detail && <small className="break-words text-[var(--weir-ink-2)]">{maskSensitiveText(translateErrorCode(n.detail), masked)}</small>}
                        {reasonText && <small className="break-words text-[var(--weir-ink-3)]">{maskSensitiveText(translateErrorCode(reasonText), masked)}</small>}
                        {isRenew && !canQuickRenew && (
                          <small className="text-[var(--weir-ink-3)]">尚未设置续费周期，请前往编辑补充周期。</small>
                        )}
                        <ActionGroup>
                          {n.action && !isRenew && (
                            <Button size="xs" variant="outline" disabled={isBusy()} busy={isBusy(n.id)} busyText="正在开始…" onClick={() => void act(n)}>
                              {n.action.label}
                            </Button>
                          )}
                          {isRenew && canQuickRenew && (
                            <Button size="xs" variant="outline" disabled={isBusy()} onClick={() => void act(n)}>
                              我已续费
                            </Button>
                          )}
                          {isRenew && !canQuickRenew && (
                            <Button size="xs" variant="outline" disabled={isBusy()} onClick={() => void act(n)}>
                              补充续费周期
                            </Button>
                          )}
                          {isDismissed ? (
                            <Button
                              size="xs"
                              variant="outline"
                              disabled={isBusy()}
                              busy={isBusy(n.id + ":undismiss")}
                              busyText="正在恢复…"
                              onClick={() =>
                                void run(
                                  n.id + ":undismiss",
                                  () => api(`/admin/notices/${encodeURIComponent(n.id)}/undismiss`, "POST"),
                                  "已恢复提醒",
                                )
                              }
                            >
                              恢复提醒
                            </Button>
                          ) : (
                            <Button
                              size="xs"
                              variant="ghost"
                              disabled={isBusy()}
                              busy={isBusy(n.id + ":dismiss")}
                              busyText="正在忽略…"
                              onClick={() =>
                                void run(
                                  n.id + ":dismiss",
                                  () => api(`/admin/notices/${encodeURIComponent(n.id)}/dismiss`, "POST"),
                                  "已忽略",
                                )
                              }
                            >
                              忽略
                            </Button>
                          )}
                        </ActionGroup>
                      </li>
                    );
                  })}
                </ul>
              )}
            </ScrollArea>
          )}
          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--weir-line)] px-3 py-2">
            <TextLink render={<Link to="/ops/observe" onClick={() => setOpen(false)} />}>
              {attention.observe != null && attention.observe > 0 ? `运行观测（${attention.observe} 项）` : "在运行观测里查看全部"}
            </TextLink>
            {attention.business != null && attention.business > 0 && (
              <TextLink render={<Link to="/overview#overview-todos" onClick={() => setOpen(false)} />}>
                业务待办（{attention.business} 项）
              </TextLink>
            )}
          </div>
        </PopoverContent>
      </Popover>
      {renewTarget && <RenewNoticeDialog notice={renewTarget} masked={masked} onClose={() => setRenewTarget(null)} />}
    </>
  );
}

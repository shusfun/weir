import {
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Menu,
  MenuContent,
  MenuItem,
  MenuTrigger,
  PageState,
  StatusLamp,
} from "@weir/ui";
import { ChevronDown, RefreshCw, Stethoscope } from "lucide-react";
import { api } from "../../api";
import { State } from "../../components/feedback";
import { ObjectLink } from "../../components/object-link";
import { useConsoleContext } from "../../lib/console-context";
import { useQuery } from "../../lib/query";
import type { ClientDeviceDetailReply, ClientDeviceView, DiagnoseActionName } from "./types";
import {
  absoluteTimeOrUnknown,
  diagnoseActionLabel,
  diagnoseStatusMeta,
  digestPreview,
  formatLabel,
  formatLatencyMs,
  operatorLabel,
  platformLabel,
  pushStateLabel,
  timeOrUnknown,
  UNKNOWN_TEXT,
} from "./view-model";

function InfoRow({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className="flex items-start justify-between gap-3 py-1.5 text-body">
      <dt className="shrink-0 text-meta text-[var(--weir-ink-3)]">{label}</dt>
      <dd className="m-0 min-w-0 text-right break-all text-[var(--weir-ink)]">{value}</dd>
    </div>
  );
}

export function DeviceDetailDialog({
  deviceId,
  admin,
  revokeBusy,
  diagnoseBusy,
  onClose,
  onDiagnose,
  onRevoke,
}: {
  deviceId: number | null;
  admin: boolean;
  revokeBusy: boolean;
  diagnoseBusy: boolean;
  onClose: () => void;
  onDiagnose: (device: ClientDeviceView, action: DiagnoseActionName) => void;
  onRevoke: (device: ClientDeviceView) => void;
}) {
  const open = deviceId !== null;
  const detail = useQuery({
    queryKey: ["client-device-detail", deviceId],
    enabled: open,
    queryFn: () => api(`/me/client-devices/${deviceId}`) as Promise<ClientDeviceDetailReply>,
    refetchInterval: (q) => {
      const data = q.state.data as ClientDeviceDetailReply | undefined;
      return data?.diagnose?.status === "pending" ? 10_000 : false;
    },
  });

  const d = detail.data;
  useConsoleContext(
    open
      ? {
          dialog: { title: "设备详情" },
          ...(d ? { object: { type: "client_device", id: d.id, name: d.name } } : {}),
        }
      : null,
  );

  const revoked = Boolean(d?.revoked_at);
  const push = pushStateLabel(d?.push);
  const diag = d?.diagnose ?? null;
  const diagStatus = diag ? diagnoseStatusMeta(diag.status) : null;

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent size="md">
        <DialogTitle>{d ? d.name : "设备详情"}</DialogTitle>
        <DialogDescription>
          {d
            ? `${platformLabel(d.platform)} · ${d.format ? formatLabel(d.format) : "格式未知"}`
            : "查看设备基本信息、推送同步状态与最近诊断结果。"}
        </DialogDescription>
        {detail.error ? (
          <State error={detail.error} onRetry={() => void detail.refetch()} />
        ) : detail.isPending ? (
          <PageState size="sm" kind="loading" title="正在读取设备详情…" />
        ) : !d ? (
          <PageState size="sm" kind="empty" title="未找到设备详情" />
        ) : (
          <div className="grid gap-3">
            <section>
              <h3 className="m-0 mb-1 text-fine font-semibold tracking-[0.04em] text-[var(--weir-ink-3)]">
                基本信息
              </h3>
              <dl className="m-0 divide-y divide-[var(--weir-line-soft)]">
                <InfoRow
                  label="在线状态"
                  value={
                    revoked ? (
                      <Badge variant="soft" tone="neutral">已撤销</Badge>
                    ) : d.online ? (
                      <Badge variant="status" tone="ok"><StatusLamp tone="ok" />在线</Badge>
                    ) : d.last_seen_at ? (
                      <span className="tabular-nums">最后在线 {timeOrUnknown(d.last_seen_at)}</span>
                    ) : (
                      <Badge variant="status" tone="neutral"><StatusLamp tone="unknown" />{UNKNOWN_TEXT}</Badge>
                    )
                  }
                />
                {admin && d.user_id != null && (
                  <InfoRow
                    label="所属用户"
                    value={
                      <ObjectLink
                        to={{ type: "user", id: d.user_id, name: d.user_name ?? `#${d.user_id}` }}
                        admin={admin}
                      />
                    }
                  />
                )}
                <InfoRow
                  label="订阅链接"
                  value={
                    <ObjectLink
                      to={{ type: "link", id: d.link_id, owner: d.user_id, name: d.link_name || `链接 #${d.link_id}` }}
                      admin={admin}
                    />
                  }
                />
                <InfoRow label="运营商" value={operatorLabel(d.operator)} />
                <InfoRow label="配对时间" value={<span className="tabular-nums">{absoluteTimeOrUnknown(d.created_at)}</span>} />
                {revoked && (
                  <InfoRow label="撤销时间" value={<span className="tabular-nums">{absoluteTimeOrUnknown(d.revoked_at)}</span>} />
                )}
              </dl>
            </section>

            <section className="border-t border-[var(--weir-line-soft)] pt-3">
              <div className="mb-1 flex items-center justify-between gap-2">
                <h3 className="m-0 text-fine font-semibold tracking-[0.04em] text-[var(--weir-ink-3)]">
                  推送状态
                </h3>
                <Badge variant="soft" tone={push.tone}>{push.label}</Badge>
              </div>
              <dl className="m-0 divide-y divide-[var(--weir-line-soft)]">
                <InfoRow
                  label="最后推送"
                  value={<span className="tabular-nums">{absoluteTimeOrUnknown(d.push?.last_push_at)}</span>}
                />
                <InfoRow
                  label="最后拉取"
                  value={<span className="tabular-nums">{absoluteTimeOrUnknown(d.push?.last_pull_at)}</span>}
                />
                <InfoRow
                  label="已拉取摘要"
                  value={<span className="font-mono text-meta">{digestPreview(d.push?.pulled_digest)}</span>}
                />
                <InfoRow
                  label="中心摘要"
                  value={<span className="font-mono text-meta">{digestPreview(d.push?.center_digest)}</span>}
                />
              </dl>
            </section>

            <section className="border-t border-[var(--weir-line-soft)] pt-3">
              <div className="mb-2 flex items-center justify-between gap-2">
                <h3 className="m-0 text-fine font-semibold tracking-[0.04em] text-[var(--weir-ink-3)]">
                  最近诊断
                </h3>
                <Button
                  size="xs"
                  variant="ghost"
                  className="whitespace-nowrap"
                  busy={detail.isFetching}
                  onClick={() => void detail.refetch()}
                >
                  <RefreshCw aria-hidden />
                  刷新
                </Button>
              </div>
              {!diag ? (
                <p className="m-0 text-meta text-[var(--weir-ink-3)]">暂无诊断记录。</p>
              ) : (
                <div className="grid gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="soft" tone={diagStatus?.tone ?? "neutral"}>
                      {diagStatus?.label ?? UNKNOWN_TEXT}
                    </Badge>
                    <span className="text-body font-medium text-[var(--weir-ink)]">
                      {diagnoseActionLabel(diag.action)}
                      {diag.line ? ` · ${diag.line}` : ""}
                    </span>
                    <small className="text-meta text-[var(--weir-ink-3)] tabular-nums">
                      {timeOrUnknown(diag.requested_at)}
                    </small>
                  </div>
                  {diag.result && (
                    <div className="rounded-[var(--weir-radius-sm)] bg-[var(--weir-well)] p-2.5 text-meta">
                      {diag.result.action === "speedtest_line" ? (
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-[var(--weir-ink-2)]">
                            {diag.result.ok ? "测速完成" : "测速失败"}
                          </span>
                          <span className="font-mono tabular-nums text-[var(--weir-ink)]">
                            {formatLatencyMs(diag.result.latency_ms)}
                          </span>
                        </div>
                      ) : diag.result.errors && diag.result.errors.length > 0 ? (
                        <ul className="m-0 grid list-none gap-1 p-0 font-mono">
                          {diag.result.errors.map((err, idx) => (
                            <li key={`${err.stage}-${err.code}-${idx}`} className="flex items-center justify-between gap-3">
                              <span className="min-w-0 truncate text-[var(--weir-ink)]">
                                {err.stage} · {err.code} × {err.count}
                              </span>
                              <span className="shrink-0 text-[var(--weir-ink-3)] tabular-nums">
                                {timeOrUnknown(err.last_at)}
                              </span>
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <span className="text-[var(--weir-ink-2)]">
                          {diag.result.ok
                            ? diag.result.action === "report_errors"
                              ? "未上报错误。"
                              : "设备已完成操作。"
                            : "设备返回执行失败。"}
                        </span>
                      )}
                    </div>
                  )}
                </div>
              )}
            </section>
          </div>
        )}
        <DialogFooter className="max-sm:flex-row max-sm:flex-wrap max-sm:items-center max-sm:justify-end">
          <div className="flex flex-wrap items-center justify-end gap-2">
            {d && !revoked && (
              <>
                <Menu>
                  <MenuTrigger
                    render={
                      <Button
                        variant="outline"
                        className="whitespace-nowrap"
                        busy={diagnoseBusy}
                        busyText="下发中…"
                      />
                    }
                  >
                    <Stethoscope aria-hidden />
                    诊断
                    <ChevronDown aria-hidden />
                  </MenuTrigger>
                  <MenuContent align="end">
                    <MenuItem onClick={() => onDiagnose(d, "refetch_config")}>重新拉配置</MenuItem>
                    <MenuItem onClick={() => onDiagnose(d, "speedtest_line")}>线路测速</MenuItem>
                    <MenuItem onClick={() => onDiagnose(d, "report_errors")}>上报最近错误</MenuItem>
                  </MenuContent>
                </Menu>
                <Button
                  variant="ghost"
                  className="whitespace-nowrap text-[var(--weir-bad-ink)]"
                  busy={revokeBusy}
                  busyText="撤销中…"
                  onClick={() => onRevoke(d)}
                >
                  撤销
                </Button>
              </>
            )}
            <Button variant="ghost" className="whitespace-nowrap" onClick={onClose}>
              关闭
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

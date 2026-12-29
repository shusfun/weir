import {
  Badge,
  Button,
  Card,
  Menu,
  MenuContent,
  MenuItem,
  MenuTrigger,
  StatusLamp,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@weir/ui";
import { ChevronDown, Stethoscope } from "lucide-react";
import { dataObject, ObjectLink } from "../../components/object-link";
import type { ClientDeviceView, DiagnoseActionName } from "./types";
import {
  formatLabel,
  operatorLabel,
  platformLabel,
  pushStateLabel,
  timeOrUnknown,
  UNKNOWN_TEXT,
} from "./view-model";

function DeviceOnlineStatus({
  device,
  revoked,
}: {
  device: ClientDeviceView;
  revoked: boolean;
}) {
  if (revoked) {
    return (
      <Badge variant="soft" tone="neutral">
        已撤销
      </Badge>
    );
  }
  if (device.online) {
    return (
      <Badge variant="status" tone="ok">
        <StatusLamp tone="ok" />
        在线
      </Badge>
    );
  }
  if (device.last_seen_at) {
    return (
      <span className="text-meta text-[var(--weir-ink-2)] tabular-nums">
        最后在线 {timeOrUnknown(device.last_seen_at)}
      </span>
    );
  }
  return (
    <Badge variant="status" tone="neutral">
      <StatusLamp tone="unknown" />
      {UNKNOWN_TEXT}
    </Badge>
  );
}

function DeviceRowActions({
  device,
  revokeBusyId,
  diagnoseBusyId,
  menuAlign = "end",
  onDiagnose,
  onRevoke,
}: {
  device: ClientDeviceView;
  revokeBusyId: number | null;
  diagnoseBusyId: number | null;
  menuAlign?: "start" | "end";
  onDiagnose: (device: ClientDeviceView, action: DiagnoseActionName) => void;
  onRevoke: (device: ClientDeviceView) => void;
}) {
  const rowBusy = revokeBusyId === device.id || diagnoseBusyId === device.id;
  return (
    <div className="inline-flex items-center gap-1">
      <Menu>
        <MenuTrigger
          render={
            <Button
              size="sm"
              variant="ghost"
              className="whitespace-nowrap"
              disabled={rowBusy}
              busy={diagnoseBusyId === device.id}
              busyText="下发中…"
            />
          }
        >
          <Stethoscope aria-hidden />
          诊断
          <ChevronDown aria-hidden />
        </MenuTrigger>
        <MenuContent align={menuAlign}>
          <MenuItem onClick={() => onDiagnose(device, "refetch_config")}>
            重新拉配置
          </MenuItem>
          <MenuItem onClick={() => onDiagnose(device, "speedtest_line")}>
            线路测速
          </MenuItem>
          <MenuItem onClick={() => onDiagnose(device, "report_errors")}>
            上报最近错误
          </MenuItem>
        </MenuContent>
      </Menu>
      <Button
        size="sm"
        variant="ghost"
        className="whitespace-nowrap"
        disabled={revokeBusyId !== null}
        busy={revokeBusyId === device.id}
        busyText="撤销中…"
        onClick={() => onRevoke(device)}
      >
        撤销
      </Button>
    </div>
  );
}

export function DeviceTable({
  devices,
  showUser,
  admin,
  revokeBusyId,
  diagnoseBusyId,
  onOpenDetail,
  onDiagnose,
  onRevoke,
}: {
  devices: ClientDeviceView[];
  showUser: boolean;
  admin: boolean;
  revokeBusyId: number | null;
  diagnoseBusyId: number | null;
  onOpenDetail: (id: number) => void;
  onDiagnose: (device: ClientDeviceView, action: DiagnoseActionName) => void;
  onRevoke: (device: ClientDeviceView) => void;
}) {
  const handleOpenClick = (id: number) => (e: React.MouseEvent<HTMLAnchorElement>) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    e.preventDefault();
    onOpenDetail(id);
  };

  return (
    <Card className="overflow-hidden p-0">
      <div className="hidden sm:block">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>名称</TableHead>
              {showUser && <TableHead className="max-md:hidden">用户</TableHead>}
              <TableHead className="max-md:hidden">订阅链接</TableHead>
              <TableHead>在线</TableHead>
              <TableHead>推送状态</TableHead>
              <TableHead className="max-lg:hidden">运营商</TableHead>
              <TableHead className="text-right">
                <span className="sr-only">操作</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {devices.map((d) => {
              const revoked = Boolean(d.revoked_at);
              const push = pushStateLabel(d.push);
              const lastPush = timeOrUnknown(d.push?.last_push_at);
              const lastPull = timeOrUnknown(d.push?.last_pull_at);
              const bothTimesUnknown = lastPush === UNKNOWN_TEXT && lastPull === UNKNOWN_TEXT;
              const op = operatorLabel(d.operator);
              return (
                <TableRow
                  key={d.id}
                  {...dataObject({ type: "client_device", id: d.id })}
                  className={revoked ? "opacity-85" : undefined}
                >
                  <TableCell className="min-w-0">
                    <div className="flex flex-col gap-0.5">
                      <ObjectLink
                        to={{ type: "client_device", id: d.id, name: d.name }}
                        admin={admin}
                        className={revoked ? "font-medium text-[var(--weir-ink-2)]" : "font-medium"}
                        onClick={handleOpenClick(d.id)}
                      />
                      <small className="text-meta text-[var(--weir-ink-2)]">
                        {platformLabel(d.platform)}
                        {d.format ? ` · ${formatLabel(d.format)}` : ""}
                        <span className="lg:hidden"> · 运营商 {op}</span>
                      </small>
                    </div>
                  </TableCell>
                  {showUser && (
                    <TableCell className="max-md:hidden whitespace-nowrap">
                      {d.user_id != null ? (
                        <ObjectLink
                          to={{ type: "user", id: d.user_id, name: d.user_name ?? `#${d.user_id}` }}
                          admin={admin}
                        />
                      ) : (
                        <span className="text-meta text-[var(--weir-ink-2)]">{UNKNOWN_TEXT}</span>
                      )}
                    </TableCell>
                  )}
                  <TableCell className="max-md:hidden whitespace-nowrap">
                    <ObjectLink
                      to={{ type: "link", id: d.link_id, owner: d.user_id, name: d.link_name || `链接 #${d.link_id}` }}
                      admin={admin}
                    />
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    <DeviceOnlineStatus device={d} revoked={revoked} />
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-col items-start gap-0.5">
                      <Badge variant="soft" tone={push.tone}>
                        {push.label}
                      </Badge>
                      {!bothTimesUnknown && (
                        <small className="text-meta text-[var(--weir-ink-2)] tabular-nums whitespace-nowrap">
                          推送 {lastPush} · 拉取 {lastPull}
                        </small>
                      )}
                    </div>
                  </TableCell>
                  <TableCell className="max-lg:hidden whitespace-nowrap text-meta text-[var(--weir-ink-2)]">
                    {op}
                  </TableCell>
                  <TableCell className="whitespace-nowrap text-right">
                    {revoked ? (
                      <span className="text-meta text-[var(--weir-ink-2)]">—</span>
                    ) : (
                      <DeviceRowActions
                        device={d}
                        revokeBusyId={revokeBusyId}
                        diagnoseBusyId={diagnoseBusyId}
                        onDiagnose={onDiagnose}
                        onRevoke={onRevoke}
                      />
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </div>

      <ul className="m-0 list-none divide-y divide-[var(--weir-line-soft)] p-0 sm:hidden">
        {devices.map((d) => {
          const revoked = Boolean(d.revoked_at);
          const push = pushStateLabel(d.push);
          const lastPush = timeOrUnknown(d.push?.last_push_at);
          const lastPull = timeOrUnknown(d.push?.last_pull_at);
          const bothTimesUnknown = lastPush === UNKNOWN_TEXT && lastPull === UNKNOWN_TEXT;
          const op = operatorLabel(d.operator);
          return (
            <li
              key={d.id}
              {...dataObject({ type: "client_device", id: d.id })}
              className={revoked ? "flex flex-col gap-1.5 px-4 py-3 opacity-85" : "flex flex-col gap-1.5 px-4 py-3"}
            >
              <div className="flex items-start justify-between gap-2">
                <ObjectLink
                  to={{ type: "client_device", id: d.id, name: d.name }}
                  admin={admin}
                  className={
                    revoked
                      ? "min-w-0 break-words font-medium text-[var(--weir-ink-2)]"
                      : "min-w-0 break-words font-medium"
                  }
                  onClick={handleOpenClick(d.id)}
                />
                <span className="shrink-0">
                  <DeviceOnlineStatus device={d} revoked={revoked} />
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-meta text-[var(--weir-ink-2)]">
                <span>
                  {platformLabel(d.platform)}
                  {d.format ? ` · ${formatLabel(d.format)}` : ""}
                </span>
                <span aria-hidden>·</span>
                <span>
                  链接：
                  <ObjectLink
                    to={{ type: "link", id: d.link_id, owner: d.user_id, name: d.link_name || `链接 #${d.link_id}` }}
                    admin={admin}
                  />
                </span>
                {showUser && (
                  <>
                    <span aria-hidden>·</span>
                    <span>
                      用户：
                      {d.user_id != null ? (
                        <ObjectLink
                          to={{ type: "user", id: d.user_id, name: d.user_name ?? `#${d.user_id}` }}
                          admin={admin}
                        />
                      ) : (
                        UNKNOWN_TEXT
                      )}
                    </span>
                  </>
                )}
              </div>
              <div className="text-meta text-[var(--weir-ink-2)] tabular-nums">
                推送 {push.label}
                {!bothTimesUnknown ? ` · 推 ${lastPush} · 拉 ${lastPull}` : ""}
                {` · 运营商 ${op}`}
              </div>
              {!revoked && (
                <div className="flex items-center gap-1 pt-0.5">
                  <DeviceRowActions
                    device={d}
                    revokeBusyId={revokeBusyId}
                    diagnoseBusyId={diagnoseBusyId}
                    menuAlign="start"
                    onDiagnose={onDiagnose}
                    onRevoke={onRevoke}
                  />
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

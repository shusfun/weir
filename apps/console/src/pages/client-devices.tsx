import { useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import {
  Button,
  JobLine,
  PageHeader,
  PageState,
  Segmented,
  SkeletonTable,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
  useConfirm,
  useToast,
  type Job,
} from "@weir/ui";
import { Plus } from "lucide-react";
import { api, ApiError } from "../api";
import { State } from "../components/feedback";
import { useDialogParam } from "../components/object-link";
import { useConsoleContext } from "../lib/console-context";
import { useQuery } from "../lib/query";
import { DeviceDetailDialog } from "../features/client-devices/device-detail";
import { DeviceTable } from "../features/client-devices/device-table";
import { PairDialog } from "../features/client-devices/pair-dialog";
import { QualityPanel } from "../features/client-devices/quality-panel";
import { SpeedtestDialog } from "../features/client-devices/speedtest-dialog";
import type {
  ClientDevicesReply,
  ClientDeviceView,
  DiagnoseActionName,
  DiagnoseSubmitReply,
  QualityHours,
  QualityView,
} from "../features/client-devices/types";
import {
  diagnoseActionLabel,
  extractQualityLines,
  parseQualityHours,
  summarizeDevices,
} from "../features/client-devices/view-model";

const scopeOptions = [
  ["mine", "只看我的"],
  ["all", "全部用户"],
] as const;

export function ClientDevicesPage({ admin = false }: { admin?: boolean }) {
  const [params, setParams] = useSearchParams();
  const queryClient = useQueryClient();
  const confirm = useConfirm();
  const toast = useToast();

  const tab = params.get("tab") === "quality" ? "quality" : "devices";
  const showAll = admin && params.get("all") === "1";
  const hours = parseQualityHours(params.get("hours"));

  const [pairOpen, setPairOpen] = useState(false);
  const [revokeBusyId, setRevokeBusyId] = useState<number | null>(null);
  const [diagnoseBusyId, setDiagnoseBusyId] = useState<number | null>(null);
  const [speedtestDevice, setSpeedtestDevice] = useState<ClientDeviceView | null>(null);
  const [diagJob, setDiagJob] = useState<Job | null>(null);

  const devicesPath = showAll ? "/me/client-devices?all=1" : "/me/client-devices";
  const devicesQuery = useQuery({
    queryKey: ["client-devices", showAll ? "all" : "mine"],
    queryFn: () => api(devicesPath) as Promise<ClientDevicesReply>,
    refetchInterval: 30_000,
  });

  const knownQuality = queryClient.getQueryData<QualityView>(["client-quality", hours]);
  const knownLines = useMemo(() => extractQualityLines(knownQuality?.rows), [knownQuality?.rows]);

  const devices = devicesQuery.data?.devices ?? [];
  const summary = useMemo(() => summarizeDevices(devices), [devices]);
  const forbidden = devicesQuery.error instanceof ApiError && devicesQuery.error.status === 403;

  const detail = useDialogParam("device", devices, !devicesQuery.isPending);
  const detailId = detail.current?.id ?? null;

  useConsoleContext({
    page: "客户端设备",
    tab: tab === "quality" ? "线路质量" : "设备",
    ...(tab === "devices" && devicesQuery.data
      ? {
          list: {
            total: devices.length,
            ...(admin ? { filters: { scope: showAll ? "all" : "mine" } } : {}),
            items: devices.slice(0, 20).map((d) => ({
              type: "client_device",
              id: d.id,
              name: d.name,
            })),
          },
        }
      : {}),
  });

  const updateParams = (patch: (next: URLSearchParams) => void) => {
    const next = new URLSearchParams(params);
    patch(next);
    setParams(next, { replace: true });
  };

  const handleTabChange = (value: unknown) => {
    updateParams((next) => {
      if (value === "quality") next.set("tab", "quality");
      else next.delete("tab");
    });
  };

  const handleScopeChange = (nextScope: string) => {
    updateParams((next) => {
      if (nextScope === "all") next.set("all", "1");
      else next.delete("all");
    });
  };

  const handleHoursChange = (nextHours: QualityHours) => {
    updateParams((next) => {
      if (nextHours === 24) next.delete("hours");
      else next.set("hours", String(nextHours));
    });
  };

  const dispatchDiagnose = async (
    device: ClientDeviceView,
    action: DiagnoseActionName,
    line?: string,
  ) => {
    const label = diagnoseActionLabel(action);
    const title = `${device.name} · ${label}`;
    const startedAt = new Date().toISOString();
    setDiagnoseBusyId(device.id);
    setDiagJob({
      id: `pending-${device.id}-${Date.now()}`,
      kind: "client-diagnose",
      title,
      status: "running",
      step: line ? `正在下发「${line}」` : "正在下发诊断请求",
      started_at: startedAt,
      logs: [{ at: startedAt, text: `目标设备：${device.name}（#${device.id}）` }],
    });
    try {
      const reply = (await api(`/me/client-devices/${device.id}/diagnose`, "POST", {
        action,
        ...(line ? { line } : {}),
      })) as DiagnoseSubmitReply;
      const doneAt = new Date().toISOString();
      setDiagJob({
        id: reply.id,
        kind: "client-diagnose",
        title,
        status: "done",
        source: `编号 ${reply.id.slice(0, 8)}`,
        started_at: startedAt,
        finished_at: doneAt,
        logs: [
          { at: startedAt, text: `动作：${label}${line ? `（线路：${line}）` : ""}` },
          { at: doneAt, text: `已下发，等待设备回传。诊断编号：${reply.id}` },
        ],
      });
      toast(`已向「${device.name}」下发${label}`, { tone: "ok" });
      void queryClient.invalidateQueries({ queryKey: ["client-device-detail", device.id] });
      return true;
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      const failAt = new Date().toISOString();
      setDiagJob({
        id: `failed-${device.id}-${Date.now()}`,
        kind: "client-diagnose",
        title,
        status: "failed",
        error: msg,
        started_at: startedAt,
        finished_at: failAt,
        logs: [{ at: failAt, text: `下发失败：${msg}` }],
      });
      toast(msg, { tone: "bad" });
      return false;
    } finally {
      setDiagnoseBusyId(null);
    }
  };

  const handleDiagnose = (device: ClientDeviceView, action: DiagnoseActionName) => {
    if (action === "speedtest_line") {
      setSpeedtestDevice(device);
      return;
    }
    void dispatchDiagnose(device, action);
  };

  const handleRevoke = async (device: ClientDeviceView) => {
    const ok = await confirm({
      title: `撤销设备「${device.name}」？`,
      description: "撤销后这台设备下一次连接会被拒绝，需要重新配对。",
      tone: "danger",
      confirmText: "撤销",
    });
    if (!ok) return;
    setRevokeBusyId(device.id);
    try {
      await api(`/me/client-devices/${device.id}`, "DELETE");
      toast(`已撤销设备「${device.name}」`, { tone: "ok" });
      await devicesQuery.refetch();
      void queryClient.invalidateQueries({ queryKey: ["client-device-detail", device.id] });
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err), { tone: "bad" });
    } finally {
      setRevokeBusyId(null);
    }
  };

  return (
    <div className="stack pb-16 sm:pb-0">
      <PageHeader
        size="data"
        title="客户端设备"
        description={
          forbidden
            ? "管理已配对的客户端设备与线路质量。"
            : devicesQuery.data
              ? (
                <span className="weir-sum">
                  <span>共 <b className="tabular-nums">{summary.total}</b> 台</span>
                  <span>在线 <b className="tabular-nums">{summary.online}</b> 台</span>
                </span>
              )
              : "管理已配对的客户端设备与线路质量。"
        }
        actions={
          !forbidden ? (
            <>
              {admin && (
                <Segmented
                  aria-label="设备范围"
                  size="sm"
                  value={showAll ? "all" : "mine"}
                  options={scopeOptions}
                  onValueChange={handleScopeChange}
                />
              )}
              <Button className="whitespace-nowrap" onClick={() => setPairOpen(true)}>
                <Plus />
                配对新设备
              </Button>
            </>
          ) : undefined
        }
      />

      <Tabs value={tab} onValueChange={handleTabChange}>
        <TabsList aria-label="客户端设备视图">
          <TabsTab value="devices">设备</TabsTab>
          <TabsTab value="quality">线路质量</TabsTab>
        </TabsList>

        <TabsPanel value="devices" className="stack">
          {!forbidden && (devices.length > 0 || diagJob) && (
            <JobLine
              job={diagJob}
              idle="选择设备的「诊断」菜单可下发重新拉配置、线路测速或上报最近错误。"
              detailDescription="诊断请求通过长轮询推送给设备，结果会在「设备详情」里更新。"
            />
          )}
          {forbidden ? (
            <PageState
              kind="forbidden"
              title="无权访问客户端设备"
              detail="当前账户没有权限查看或管理客户端设备。"
            />
          ) : devicesQuery.error ? (
            <State error={devicesQuery.error} onRetry={() => void devicesQuery.refetch()} />
          ) : devicesQuery.isPending ? (
            <State
              loading
              skeleton={
                <SkeletonTable
                  columns={[
                    "名称",
                    ...(showAll ? ["用户"] : []),
                    "订阅链接",
                    "在线",
                    "推送状态",
                    "运营商",
                    <span key="op" className="sr-only">操作</span>,
                  ]}
                  rows={4}
                  lines={2}
                />
              }
            />
          ) : devices.length === 0 ? (
            admin && !showAll ? (
              <PageState
                kind="empty"
                title="你还没有配对的客户端设备"
                detail="当前仅显示你本人的设备。点击「配对新设备」生成一次性配对码，或切换查看全部用户的设备。"
                action={
                  <Button variant="outline" onClick={() => handleScopeChange("all")}>
                    查看全部用户设备
                  </Button>
                }
              />
            ) : (
              <PageState
                kind="empty"
                title="还没有配对的客户端设备"
                detail="点击「配对新设备」生成一次性配对码。"
              />
            )
          ) : (
            <DeviceTable
              devices={devices}
              showUser={showAll}
              admin={admin}
              revokeBusyId={revokeBusyId}
              diagnoseBusyId={diagnoseBusyId}
              onOpenDetail={(id) => detail.open(id)}
              onDiagnose={handleDiagnose}
              onRevoke={(device) => void handleRevoke(device)}
            />
          )}
        </TabsPanel>

        <TabsPanel value="quality">
          <QualityPanel hours={hours} onHoursChange={handleHoursChange} />
        </TabsPanel>
      </Tabs>

      <PairDialog
        open={pairOpen}
        onClose={() => {
          setPairOpen(false);
          void devicesQuery.refetch();
        }}
      />

      <DeviceDetailDialog
        deviceId={detailId}
        admin={admin}
        revokeBusy={detailId !== null && revokeBusyId === detailId}
        diagnoseBusy={detailId !== null && diagnoseBusyId === detailId}
        onClose={detail.close}
        onDiagnose={handleDiagnose}
        onRevoke={(device) => void handleRevoke(device)}
      />

      <SpeedtestDialog
        device={speedtestDevice}
        lines={knownLines}
        busy={speedtestDevice !== null && diagnoseBusyId === speedtestDevice.id}
        onClose={() => setSpeedtestDevice(null)}
        onSubmit={async (line) => {
          if (!speedtestDevice) return;
          const ok = await dispatchDiagnose(speedtestDevice, "speedtest_line", line);
          if (ok) setSpeedtestDevice(null);
        }}
      />
    </div>
  );
}

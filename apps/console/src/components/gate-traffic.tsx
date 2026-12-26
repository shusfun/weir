import { useState } from "react";
import { Settings2 } from "lucide-react";
import {
  Badge,
  Button,
  Card,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  Input,
  Meter,
  Notice,
  Readout,
  SectionHeader,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Sparkline,
  SwitchField,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@weir/ui";
import { api } from "../api";
import { useQuery, useLiveRefetch } from "../lib/query";
import { useFormAction } from "../lib/action";
import { bytes } from "../lib/models";
import { field, useConsoleContext } from "../lib/console-context";
import type { GateTrafficView } from "../lib/core";
import { State } from "./feedback";
import { useStringDialogParam } from "./object-link";

const modeLabels: Record<string, string> = {
  sum: "双向合计",
  outbound: "只算出站",
  max: "取较大一方",
};

export function GateTraffic({ gateID, archived = false }: { gateID: number; archived?: boolean }) {
  const [days, setDays] = useState<"7" | "30" | "90">("7");
  const refetchInterval = useLiveRefetch(archived ? false : 30_000, archived ? false : 120_000);
  const q = useQuery({
    queryKey: ["gate-traffic", gateID, days],
    queryFn: () => api(`/admin/gates/${gateID}/traffic?days=${days}`) as Promise<GateTrafficView>,
    refetchInterval,
  });
  const dialog = useStringDialogParam("traffic");
  if (q.isPending || q.error) return <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />;
  const data = q.data;
  const isArchived = archived || Boolean(data.archived);
  const configured = data.settings.quota > 0;
  const billed = data.billed ?? data.used;
  const modeLabel = modeLabels[data.settings.mode] ?? data.settings.mode;
  const hasAnyTraffic = billed != null || data.total_tx != null || data.total_rx != null || (data.daily ?? []).some((d) => d.known);
  const resetText = new Date(data.period_end).toLocaleString("zh-CN", { timeZone: "UTC", hour12: false });
  const percentText =
    configured && billed != null
      ? `${((billed / data.settings.quota) * 100).toFixed(1)}%`
      : null;
  const dailyRows = [...(data.daily ?? [])].reverse();
  const sparkTone = data.alert === "critical" ? "bad" : data.alert === "warning" ? "warn" : "neutral";

  return (
    <section className="stack" data-tour="gate-traffic">
      <SectionHeader
        flush
        title="供应商月流量"
        description={configured ? `${resetText} 重置（UTC）` : "网卡用量独立于用户账单"}
        actions={
          isArchived ? (
            <Badge variant="soft" tone="neutral">已退役归档 · 只读</Badge>
          ) : (
            <Button size="sm" variant="outline" onClick={() => dialog.open(String(gateID))}>
              {configured ? (
                "额度与校准"
              ) : (
                <>
                  <Settings2 />
                  设置流量
                </>
              )}
            </Button>
          )
        }
      />

      {(configured || hasAnyTraffic) && (
        <>
          <div className="grid gap-3 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3 sm:grid-cols-3">
            <Readout
              label={`当前计费用量（${modeLabel}）`}
              value={billed == null ? null : bytes(billed)}
              caption={
                configured
                  ? `额度 ${bytes(data.settings.quota)}${percentText ? ` · 已用 ${percentText}` : " · 占比未知"}`
                  : "未设置月额度（仅记录）"
              }
            />
            <Readout
              label="实际总上行（TX）"
              value={data.total_tx == null ? null : bytes(data.total_tx)}
              caption="本周期累计出站"
            />
            <Readout
              label="实际总下行（RX）"
              value={data.total_rx == null ? null : bytes(data.total_rx)}
              caption="本周期累计入站"
            />
          </div>

          {configured && (
            <>
              <Meter value={billed} max={data.settings.quota} label="当前周期计费用量" />
              <Notice tone={data.alert === "critical" ? "bad" : data.alert === "warning" ? "warn" : "info"}>
                {data.alert === "critical"
                  ? "已使用至少 95%，临近供应商额度。"
                  : data.alert === "warning"
                    ? "已使用至少 80%，请关注剩余额度。"
                    : ""}
                {data.state.reason}。
                {data.auto_deprioritized
                  ? "内置自动候选已后移，客户端仍按实际探测选路。"
                  : data.settings.auto_deprioritize
                    ? "达到 95% 后降低内置自动候选优先级。"
                    : "仅提醒。"}
                不影响用户额度。
              </Notice>
            </>
          )}

          <div className="stack-tight">
            <SectionHeader
              flush
              size="sm"
              title="每日流量明细（UTC）"
              description={
                <span className="inline-flex items-center gap-2">
                  <span>按 UTC 自然日统计</span>
                  <Sparkline
                    tone={sparkTone}
                    label={`近 ${days} 天计费流量走势`}
                    values={(data.daily ?? []).map((d) => (d.known ? d.billed : null))}
                  />
                </span>
              }
              actions={
                <Segmented
                  aria-label="每日流量明细天数"
                  size="sm"
                  value={days}
                  onValueChange={(v) => setDays(v)}
                  options={[
                    ["7", "近 7 天"],
                    ["30", "近 30 天"],
                    ["90", "近 90 天"],
                  ]}
                />
              }
            />
            {dailyRows.length === 0 ? (
              <State empty="尚无每日流量记录" />
            ) : (
              <Card className="max-h-[341px] overflow-y-auto p-0">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>日期（UTC）</TableHead>
                      <TableHead className="text-right">计费用量</TableHead>
                      <TableHead className="text-right">实际总上行（TX）</TableHead>
                      <TableHead className="text-right">实际总下行（RX）</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {dailyRows.map((point) => {
                      const known = point.known;
                      return (
                        <TableRow key={point.day}>
                          <TableCell className="whitespace-nowrap font-mono text-meta text-[var(--weir-ink-2)] tabular-nums">{point.day}</TableCell>
                          <TableCell className="text-right font-mono text-meta tabular-nums">
                            {known && point.billed != null ? (
                              <span className="inline-flex items-center justify-end gap-1.5">
                                <span>{bytes(point.billed)}</span>
                                {point.mode && (
                                  <Badge variant="soft" tone="neutral">
                                    {modeLabels[point.mode] ?? point.mode}
                                  </Badge>
                                )}
                              </span>
                            ) : (
                              <span className="text-[var(--weir-ink-3)]">未知</span>
                            )}
                          </TableCell>
                          <TableCell className="text-right font-mono text-meta tabular-nums">
                            {known && point.tx != null ? (
                              bytes(point.tx)
                            ) : (
                              <span className="text-[var(--weir-ink-3)]">未知</span>
                            )}
                          </TableCell>
                          <TableCell className="text-right font-mono text-meta tabular-nums">
                            {known && point.rx != null ? (
                              bytes(point.rx)
                            ) : (
                              <span className="text-[var(--weir-ink-3)]">未知</span>
                            )}
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </Card>
            )}
          </div>
        </>
      )}

      {!isArchived && dialog.value === String(gateID) && (
        <TrafficForm
          gateID={gateID}
          data={data}
          close={dialog.close}
          saved={() => {
            dialog.close();
            void q.refetch();
          }}
        />
      )}
    </section>
  );
}

function TrafficForm({ gateID, data, close, saved }: { gateID: number; data: GateTrafficView; close: () => void; saved: () => void }) {
  const [quota, setQuota] = useState(String(data.settings.quota / 1073741824));
  const [mode, setMode] = useState(data.settings.mode);
  const [day, setDay] = useState(String(data.settings.reset_day));
  const [deprioritize, setDeprioritize] = useState(data.settings.auto_deprioritize);
  const [calibration, setCalibration] = useState("");
  const save = useFormAction(
    () =>
      api(`/admin/gates/${gateID}/traffic`, "PUT", {
        quota: Math.round(Number(quota) * 1073741824),
        mode,
        reset_day: Number(day),
        auto_deprioritize: deprioritize,
        revision: data.revision,
        meter_revision: data.meter_revision,
        ...(calibration.trim() ? { calibration: Math.round(Number(calibration) * 1073741824) } : {}),
      }),
    {
      invalidate: [["gates"], ["gate-traffic", gateID]],
      onSuccess: saved,
    },
  );
  useConsoleContext({
    object: { type: "gate", id: gateID, name: `VPS ${gateID}` },
    dialog: { title: "供应商额度与校准" },
    form: [field("quota", "月额度 GiB", quota), field("reset_day", "重置日", day), field("calibration", "本周期已用 GiB", calibration)],
  });
  return (
    <Dialog open onOpenChange={(open) => !open && !save.busy && close()}>
      <DialogContent size="md">
        <DialogTitle>供应商额度与校准</DialogTitle>
        <DialogDescription>网卡用量独立于用户账单。重置日按 UTC，短月份使用最后一天；0 额度表示仅记录。</DialogDescription>
        <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
          <Field name="quota" label="月额度（GiB）" required>
            <Input type="number" min="0" max="8388607" step="any" required value={quota} onChange={(e) => setQuota(e.target.value)} />
          </Field>
          <Field name="mode" label="供应商计费方式">
            <Select value={mode} onValueChange={(v) => v && setMode(v as GateTrafficView["settings"]["mode"])}>
              <SelectTrigger>
                <SelectValue>{modeLabels[mode] ?? "未知"}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="sum">双向合计</SelectItem>
                <SelectItem value="outbound">只算出站</SelectItem>
                <SelectItem value="max">取较大一方</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Field name="reset_day" label="每月重置日" required>
            <Input type="number" min="1" max="31" step="1" required value={day} onChange={(e) => setDay(e.target.value)} />
          </Field>
          <SwitchField
            checked={deprioritize}
            onCheckedChange={setDeprioritize}
            label="临近额度时降低自动候选优先级"
            description="达到 95% 后，在下一次订阅更新时将该 VPS 的节点后移。手选顺序和自定义分组不变；不会停用节点，客户端仍按探测结果选择。"
          />
          <Field
            name="calibration"
            label="本周期已用校准（GiB）"
            hint="留空保留当前累计；填写后从供应商账单的当前用量继续累加。观测已更新时需重新打开再确认。"
          >
            <Input
              type="number"
              min="0"
              max="8388607"
              step="any"
              value={calibration}
              disabled={(data.billed ?? data.used) == null}
              onChange={(e) => setCalibration(e.target.value)}
            />
          </Field>
          <DialogFooter error={save.error}>
            <Button type="button" variant="outline" disabled={save.busy} onClick={close}>
              取消
            </Button>
            <Button type="submit" busy={save.busy} busyText="正在保存…">
              保存
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

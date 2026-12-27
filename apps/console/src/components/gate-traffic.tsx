import { useState } from "react";
import { Settings2 } from "lucide-react";
import {
  Badge,
  Button,
  Card,
  Collapsible,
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
import {
  computeTrafficBreakdown,
  formatEstimatedDaysShort,
  hasTrafficInsight,
  quotaRiskMeta,
  type BreakdownSegment,
  type GateTrafficInsight,
} from "../lib/gate-insights";
import { State } from "./feedback";
import { useStringDialogParam } from "./object-link";

const modeLabels: Record<string, string> = {
  sum: "双向合计",
  outbound: "只算出站",
  max: "取较大一方",
};

const segmentBarColor: Record<BreakdownSegment["key"], string> = {
  direct: "bg-[var(--weir-accent)]",
  relay: "bg-[var(--weir-ok)]",
  non_proxy: "bg-[var(--weir-warn)]",
};

const segmentDotColor: Record<BreakdownSegment["key"], string> = {
  direct: "bg-[var(--weir-accent)]",
  relay: "bg-[var(--weir-ok)]",
  non_proxy: "bg-[var(--weir-warn)]",
};

function TrafficInsightSection({ data }: { data: GateTrafficInsight }) {
  const hasAny = hasTrafficInsight(data);
  const physical = data.physical_iface?.trim() || "";
  const excluded = Array.isArray(data.excluded_virtual_ifaces)
    ? data.excluded_virtual_ifaces.filter((x) => typeof x === "string" && x.trim() !== "")
    : [];
  const breakdown = computeTrafficBreakdown(data.breakdown);
  const relayByEntry = Array.isArray(data.breakdown?.relay_by_entry)
    ? data.breakdown.relay_by_entry
    : [];
  const relayByUser = Array.isArray(data.breakdown?.relay_by_user)
    ? data.breakdown.relay_by_user
    : [];
  const forecast = data.forecast ?? null;
  const risk = quotaRiskMeta(forecast?.quota_risk);
  const hasForecastValues =
    forecast != null &&
    (typeof forecast.daily_avg_bytes === "number" ||
      typeof forecast.projected_monthly_bytes === "number" ||
      typeof forecast.estimated_days_left === "number" ||
      risk.risk !== "unknown");

  return (
    <div className="stack-tight">
      <SectionHeader
        flush
        size="sm"
        title="流量去向"
        description="区分直连代理、承接中转落地与非代理业务流量"
      />

      {!hasAny ? (
        <Notice tone="info">流量去向未知（中心尚未上报）</Notice>
      ) : (
        <div className="stack-tight rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3">
          {(physical || excluded.length > 0) && (
            <div className="flex flex-wrap items-center gap-2 text-meta text-[var(--weir-ink-2)]">
              <Badge variant="soft" tone="neutral">
                物理网卡：{physical || "未知"}
              </Badge>
              {excluded.length > 0 &&
                (excluded.length <= 2 ? (
                  <span className="text-[var(--weir-ink-3)]">
                    已排除虚拟网卡：{excluded.join("、")}
                  </span>
                ) : (
                  <Collapsible
                    variant="inline"
                    title={`已排除虚拟网卡：${excluded.slice(0, 2).join("、")} 等 ${excluded.length} 个`}
                  >
                    <div className="flex flex-wrap gap-1.5">
                      {excluded.map((iface) => (
                        <Badge key={iface} variant="tag">
                          {iface}
                        </Badge>
                      ))}
                    </div>
                  </Collapsible>
                ))}
            </div>
          )}

          {breakdown ? (
            <div className="stack-tight">
              <div
                role="img"
                aria-label={breakdown.segments
                  .map((s) =>
                    s.pct == null
                      ? `${s.label} 未知`
                      : `${s.label} ${s.pct.toFixed(1)}%`,
                  )
                  .join("，")}
                className="flex h-[11px] w-full overflow-hidden rounded-full border border-[var(--weir-line-soft)] bg-[var(--weir-panel)]"
              >
                {breakdown.allZero
                  ? null
                  : breakdown.segments.map((seg) =>
                      seg.widthPct > 0 ? (
                        <div
                          key={seg.key}
                          className={`${segmentBarColor[seg.key]} h-full transition-[width] duration-[var(--weir-mid)] ease-[var(--weir-ease)]`}
                          style={{ width: `${seg.widthPct}%` }}
                          title={`${seg.label}：${seg.bytes == null ? "未知" : bytes(seg.bytes)}${seg.pct == null ? "" : ` (${seg.pct.toFixed(1)}%)`}`}
                        />
                      ) : null,
                    )}
              </div>
              <div className="grid gap-2 sm:grid-cols-3">
                {breakdown.segments.map((seg) => (
                  <div
                    key={seg.key}
                    title={seg.label}
                    className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 rounded-[var(--weir-radius-9)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] px-2.5 py-2 text-meta"
                  >
                    <span className="inline-flex min-w-0 items-center gap-1.5 whitespace-nowrap text-[var(--weir-ink-2)]">
                      <span
                        className={`size-[9px] shrink-0 rounded-full ${segmentDotColor[seg.key]}`}
                        aria-hidden
                      />
                      <span>{seg.shortLabel}</span>
                    </span>
                    <span className="shrink-0 whitespace-nowrap font-mono tabular-nums text-[var(--weir-ink)]">
                      {seg.bytes == null ? "未知" : bytes(seg.bytes)}
                      <span className="ml-1 text-[var(--weir-ink-3)]">
                        {seg.pct == null ? "未知" : `${seg.pct.toFixed(1)}%`}
                      </span>
                    </span>
                  </div>
                ))}
              </div>
              {breakdown.partialMissing && (
                <p className="m-0 text-meta text-[var(--weir-ink-3)]">
                  部分分类尚未上报，缺失项显示「未知」，已上报占比仅按已知项计算。
                </p>
              )}
            </div>
          ) : (
            <p className="m-0 text-meta text-[var(--weir-ink-3)]">
              流量分类占比未知（中心尚未上报）
            </p>
          )}

          {(relayByEntry.length > 0 || relayByUser.length > 0) && (
            <Collapsible
              variant="card"
              title="中转归因明细"
              summary={`入口 ${relayByEntry.length} · 用户 ${relayByUser.length}`}
            >
              <div className="grid gap-3 md:grid-cols-2">
                <div className="stack-tight">
                  <div className="text-fine font-semibold text-[var(--weir-ink-3)]">
                    按入口 VPS
                  </div>
                  {relayByEntry.length === 0 ? (
                    <span className="text-meta text-[var(--weir-ink-3)]">无记录</span>
                  ) : (
                    <Card className="overflow-hidden p-0">
                      <Table>
                        <TableHeader>
                          <TableRow>
                            <TableHead>入口 VPS</TableHead>
                            <TableHead className="text-right">流量</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {relayByEntry.map((row) => (
                            <TableRow key={row.gate_id}>
                              <TableCell className="truncate">{row.gate_name || `VPS ${row.gate_id}`}</TableCell>
                              <TableCell className="text-right font-mono tabular-nums">
                                {bytes(row.bytes)}
                              </TableCell>
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </Card>
                  )}
                </div>
                <div className="stack-tight">
                  <div className="text-fine font-semibold text-[var(--weir-ink-3)]">
                    按用户
                  </div>
                  {relayByUser.length === 0 ? (
                    <span className="text-meta text-[var(--weir-ink-3)]">无记录</span>
                  ) : (
                    <Card className="overflow-hidden p-0">
                      <Table>
                        <TableHeader>
                          <TableRow>
                            <TableHead>用户</TableHead>
                            <TableHead className="text-right">流量</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {relayByUser.map((row) => (
                            <TableRow key={row.user_id}>
                              <TableCell className="truncate">{row.user_name || `用户 ${row.user_id}`}</TableCell>
                              <TableCell className="text-right font-mono tabular-nums">
                                {bytes(row.bytes)}
                              </TableCell>
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </Card>
                  )}
                </div>
              </div>
            </Collapsible>
          )}

          <div className="stack-tight border-t border-[var(--weir-line-soft)] pt-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2 text-meta">
              <span className="font-semibold text-[var(--weir-ink-2)]">配额预测</span>
              {risk.risk === "unknown" ? (
                <Badge variant="soft" tone="neutral" className="border-dashed bg-transparent">
                  未知
                </Badge>
              ) : (
                <Badge
                  variant="soft"
                  tone={risk.tone === "bad" ? "bad" : risk.tone === "warn" ? "warn" : "ok"}
                >
                  {risk.label}
                </Badge>
              )}
            </div>
            {hasForecastValues ? (
              <div className="grid gap-3 sm:grid-cols-3">
                <Readout
                  label="日均用量"
                  value={
                    typeof forecast?.daily_avg_bytes === "number" && Number.isFinite(forecast.daily_avg_bytes)
                      ? bytes(forecast.daily_avg_bytes)
                      : null
                  }
                />
                <Readout
                  label="月度预计"
                  value={
                    typeof forecast?.projected_monthly_bytes === "number" &&
                    Number.isFinite(forecast.projected_monthly_bytes)
                      ? bytes(forecast.projected_monthly_bytes)
                      : null
                  }
                />
                <Readout
                  label="剩余天数"
                  value={formatEstimatedDaysShort(forecast?.estimated_days_left)}
                  caption={
                    formatEstimatedDaysShort(forecast?.estimated_days_left) != null
                      ? "预计耗尽"
                      : undefined
                  }
                />
              </div>
            ) : (
              <span className="text-meta text-[var(--weir-ink-3)]">预测未知（中心尚未上报）</span>
            )}
            {(risk.risk === "warn" || risk.risk === "critical") && (
              <Notice tone={risk.risk === "critical" ? "bad" : "warn"}>
                {risk.risk === "critical"
                  ? "按当前消耗速度，本月配额预计将耗尽或严重超额，建议尽快分流或切换低占用节点。"
                  : "按当前消耗速度，本月配额偏紧，建议关注高占用入口或中转流量。"}
              </Notice>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

export function GateTraffic({ gateID, archived = false }: { gateID: number; archived?: boolean }) {
  const [days, setDays] = useState<"7" | "30" | "90">("7");
  const refetchInterval = useLiveRefetch(archived ? false : 30_000, archived ? false : 120_000);
  const q = useQuery({
    queryKey: ["gate-traffic", gateID, days],
    queryFn: () => api(`/admin/gates/${gateID}/traffic?days=${days}`) as Promise<GateTrafficInsight>,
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
  const knownDailyCount = (data.daily ?? []).filter(
    (d) => d.known && typeof d.billed === "number" && Number.isFinite(d.billed),
  ).length;
  const sparkTone = data.alert === "critical" ? "bad" : data.alert === "warning" ? "warn" : "neutral";
  const reasonText = data.state?.reason?.trim() || "";
  const alertNotice =
    data.alert === "critical"
      ? reasonText
        ? `${reasonText}，临近供应商额度。`
        : "已使用至少 95%，临近供应商额度。"
      : data.alert === "warning"
        ? reasonText
          ? `${reasonText}，请关注剩余额度。`
          : "已使用至少 80%，请关注剩余额度。"
        : reasonText
          ? `${reasonText}。`
          : "";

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

      {!configured && !hasAnyTraffic && (
        <div className="grid gap-3 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3 sm:grid-cols-2">
          <div className="min-w-0 space-y-1">
            <span className="weir-engraved block">月度配额</span>
            <strong className="block text-body font-semibold text-[var(--weir-ink)]">未设置配额</strong>
            <span className="block text-meta text-[var(--weir-ink-3)]">
              {isArchived ? "已退役归档 · 只读" : "可在上方「设置流量」中配置额度与重置日"}
            </span>
          </div>
          <div className="min-w-0 space-y-1">
            <span className="weir-engraved block">当前计费用量（{modeLabel}）</span>
            <strong className="block text-body font-semibold text-[var(--weir-ink-3)]">
              {billed == null ? "未知" : bytes(billed)}
            </strong>
            <span className="block text-meta text-[var(--weir-ink-3)]">
              {reasonText || "尚未上报流量数据"}
            </span>
          </div>
        </div>
      )}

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
                {alertNotice}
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
                knownDailyCount >= 3 ? (
                  <span className="inline-flex flex-wrap items-center gap-2">
                    <span>按 UTC 自然日统计</span>
                    <Sparkline
                      tone={sparkTone}
                      label={`近 ${days} 天计费流量走势`}
                      values={(data.daily ?? []).map((d) => (d.known ? d.billed : null))}
                    />
                  </span>
                ) : (
                  "按 UTC 自然日统计"
                )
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
                                {point.mode && (
                                  <Badge variant="soft" tone="neutral">
                                    {modeLabels[point.mode] ?? point.mode}
                                  </Badge>
                                )}
                                <span className="whitespace-nowrap">{bytes(point.billed)}</span>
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

      <TrafficInsightSection data={data} />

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

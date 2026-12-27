import { Field, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@weir/ui";
import { api } from "../api";
import { useQuery } from "../lib/query";
import type { Gate } from "../lib/core";
import type { ProbeLocationMode } from "../lib/concurrency-probe";
import { State } from "./feedback";

export function ProbeLocation({
  value,
  change,
  disabled = false,
  allowAuto = false,
  mode,
  onModeChange,
}: {
  value: number;
  change: (value: number) => void;
  disabled?: boolean;
  allowAuto?: boolean;
  mode?: ProbeLocationMode;
  onModeChange?: (mode: ProbeLocationMode, gateId: number) => void;
}) {
  const q = useQuery({ queryKey: ["gates"], queryFn: async () => (await api("/admin/gates")).items as Gate[] });
  const activeGates = (q.data ?? []).filter((g) => g.status === "active");

  if (allowAuto && onModeChange) {
    const resolvedMode: ProbeLocationMode = mode ?? (value > 0 ? "gate" : "auto");
    const selectValue = resolvedMode === "auto" ? "auto" : resolvedMode === "center" ? "center" : String(value);
    const label = resolvedMode === "auto"
      ? "自动选最优入口 VPS"
      : resolvedMode === "center"
        ? "控制中心"
        : q.data?.find((g) => g.id === value)?.name ?? `VPS #${value}`;

    return <Field label="测试位置" hint="默认自动选使用该出口且带宽最高的在线入口 VPS；也可显式切到控制中心或指定 VPS。">
      <Select
        value={selectValue}
        onValueChange={(next) => {
          const raw = String(next);
          if (raw === "auto") {
            onModeChange("auto", 0);
            change(0);
          } else if (raw === "center") {
            onModeChange("center", 0);
            change(0);
          } else {
            const gid = Number(raw);
            onModeChange("gate", gid);
            change(gid);
          }
        }}
        disabled={disabled}
      >
        <SelectTrigger><SelectValue>{label}</SelectValue></SelectTrigger>
        <SelectContent>
          <SelectItem value="auto">自动选最优入口 VPS</SelectItem>
          <SelectItem value="center">控制中心</SelectItem>
          {activeGates.map((g) => <SelectItem key={g.id} value={String(g.id)} disabled={!g.online}>{g.name}{!g.online ? "（离线）" : ""}</SelectItem>)}
        </SelectContent>
      </Select>
      {(q.isPending || q.error) && <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />}
    </Field>;
  }

  return <Field label="测试位置" hint="中心反映中心出口体验；指定 VPS 反映该 VPS 的出口体验。节点所在 VPS 的实测不能证明外部可达。">
    <Select value={String(value)} onValueChange={(id) => change(Number(id))} disabled={disabled}>
      <SelectTrigger><SelectValue>{value === 0 ? "中心" : q.data?.find((g) => g.id === value)?.name ?? `VPS ${value}`}</SelectValue></SelectTrigger>
      <SelectContent><SelectItem value="0">中心</SelectItem>{activeGates.map((g) => <SelectItem key={g.id} value={String(g.id)} disabled={!g.online}>{g.name}{!g.online ? "（离线）" : ""}</SelectItem>)}</SelectContent>
    </Select>
    {(q.isPending || q.error) && <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />}
  </Field>;
}

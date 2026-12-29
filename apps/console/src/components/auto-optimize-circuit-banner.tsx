// 自优化记录页顶部的熔断状态条（未知 / 熔断中 / 未触发）。
import { Badge, Button, Notice, StatusLamp } from "@weir/ui";
import type { AutoOptimizeCircuitState } from "../lib/auto-optimize";
import { date } from "../lib/models";
import { ExpandableReasonText } from "./auto-optimize-overview-parts";

export function AutoOptimizeCircuitBanner({
  circuit,
  circuitError,
  actionError,
  resetBusy,
  onReset,
}: {
  circuit: AutoOptimizeCircuitState | null | undefined;
  circuitError?: string;
  actionError?: string;
  resetBusy: boolean;
  onReset: () => void;
}) {
  if (!circuit) {
    return (
      <p className="m-0 text-meta text-[var(--weir-ink-3)]">
        熔断状态未知
        {circuitError ? (
          <span className="ml-1.5">（{circuitError}）</span>
        ) : null}
      </p>
    );
  }
  if (!circuit.open) {
    return (
      <p className="m-0 text-meta tabular-nums text-[var(--weir-ink-3)]">
        熔断未触发 · 连续失败{" "}
        {typeof circuit.consecutive_failures === "number"
          ? circuit.consecutive_failures
          : "未知"}{" "}
        次
      </p>
    );
  }
  return (
    <Notice tone="bad">
      <div className="stack min-w-0 gap-2">
        <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-3 gap-y-2 sm:flex-nowrap">
          <div className="flex min-w-0 flex-1 flex-wrap items-start gap-2">
            <Badge
              variant="soft"
              tone="bad"
              className="shrink-0 whitespace-nowrap"
            >
              <StatusLamp tone="bad" />
              熔断中
            </Badge>
            <div className="min-w-0 flex-1">
              <ExpandableReasonText
                text={circuit.reason || "连续失败已触发熔断"}
                className="font-medium"
              />
            </div>
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="shrink-0 whitespace-nowrap"
            busy={resetBusy}
            busyText="正在复位…"
            onClick={onReset}
          >
            复位熔断
          </Button>
        </div>
        <small className="text-fine tabular-nums text-[var(--weir-ink-2)]">
          打开时间：{circuit.opened_at ? date(circuit.opened_at) : "未知"} ·
          连续失败{" "}
          {typeof circuit.consecutive_failures === "number"
            ? circuit.consecutive_failures
            : "未知"}{" "}
          次
        </small>
        {actionError && (
          <p role="alert" className="m-0 text-meta text-[var(--weir-bad-ink)]">
            {actionError}
          </p>
        )}
      </div>
    </Notice>
  );
}

// 状态损坏非阻断告警横幅与管理员确认清除入口。
import { Button, Notice, useConfirm } from "@weir/ui";
import { api } from "../api";
import { useRowAction } from "../lib/action";
import type { Gate } from "../lib/core";
import { gateStateCorruptWarning } from "../lib/lines-view";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";

export function GateStateCorruptNotice({ gate, isAdmin }: { gate: Gate; isAdmin: boolean }) {
  const { masked } = usePrivacy();
  const confirm = useConfirm();
  const ackAction = useRowAction<string>({ invalidate: [["gates"], ["gate", gate.id]] });
  const warning = gateStateCorruptWarning(gate);
  if (!warning) return null;

  const onAck = async () => {
    const ok = await confirm({
      title: `清除「${gate.name}」的状态损坏提示？`,
      description: "清除前请确认已核查该 VPS 的运行状态与计量纪元。此操作不会删除 Gate 数据目录里的 .corrupt-* 隔离留档文件。",
      confirmText: "清除提示",
    });
    if (!ok) return;
    await ackAction.run(
      "ack",
      () => api(`/admin/gates/${gate.id}/state-corrupt/ack`, "POST", {}),
      "已清除状态损坏提示",
      { fail: "清除状态损坏提示失败" },
    );
  };

  return (
    <Notice tone="warn">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0 flex-1 break-words">
          <span className="font-medium text-[var(--weir-ink)]">状态损坏：</span>
          <span>{maskSensitiveText(warning.reason, masked)}</span>
        </div>
        {isAdmin && (
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={ackAction.isBusy("ack")}
            busy={ackAction.isBusy("ack")}
            busyText="正在清除…"
            onClick={() => void onAck()}
          >
            已核查，清除提示
          </Button>
        )}
      </div>
    </Notice>
  );
}

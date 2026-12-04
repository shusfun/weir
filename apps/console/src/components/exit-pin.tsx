import { Badge, CheckboxField, Field, Notice, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@weir/ui";
import type { ExitItem, ExitPinMode } from "../lib/core";
import { State } from "./feedback";

export interface ExitPinGateOption {
  id: number;
  name: string;
  status?: "active" | "revoked";
  online?: boolean;
}

export function ExitPinBadge({ exit }: { exit: Pick<ExitItem, "pin_mode" | "pinned_gate_id" | "pinned_gate_name"> }) {
  if (exit.pin_mode === "pending_rebind") {
    return <Badge variant="soft" tone="warn">原 VPS 已删 · 待重绑</Badge>;
  }
  if (exit.pin_mode === "pinned") {
    const label = exit.pinned_gate_name?.trim() || (exit.pinned_gate_id ? `VPS #${exit.pinned_gate_id}` : "单源入口");
    return <Badge variant="soft" tone="info">锁定入口：{label}</Badge>;
  }
  return null;
}

export function ExitPinFields({
  pinMode,
  pinnedGateId,
  pinnedGateName,
  gates,
  gatesLoading,
  gatesError,
  onRetryGates,
  onChange,
  needsOfflineConfirm = false,
  confirmOffline = false,
  onConfirmOffline,
  disabled = false,
}: {
  pinMode: ExitPinMode;
  pinnedGateId: number | null;
  pinnedGateName?: string;
  gates: ExitPinGateOption[];
  gatesLoading?: boolean;
  gatesError?: unknown;
  onRetryGates?: () => void;
  onChange: (mode: "unrestricted" | "pinned", gateId: number | null) => void;
  needsOfflineConfirm?: boolean;
  confirmOffline?: boolean;
  onConfirmOffline?: (v: boolean) => void;
  disabled?: boolean;
}) {
  const activeGates = gates.filter((g) => g.status !== "revoked");
  const selectedGate = activeGates.find((g) => g.id === pinnedGateId);
  return (
    <div className="stack">
      {pinMode === "pending_rebind" && (
        <Notice tone="warn">
          原绑定入口「{pinnedGateName || "已删除 VPS"}」已从面板移除；凭据、到期日期与财务备注均已保留。请重新绑定一台活跃入口 VPS，或改回不限制入口后恢复使用。
        </Notice>
      )}
      <Field label="单源出口保护" name="pin_mode" hint="适合严格绑定单一来源 IP 的静态家宽 / 住宅代理，避免多机并发或中心 IP 探活触发风控">
        <Segmented<ExitPinMode>
          aria-label="单源出口保护"
          size="sm"
          value={pinMode}
          onValueChange={(next) => {
            if (disabled) return;
            if (next === "unrestricted") {
              onChange("unrestricted", null);
            } else {
              const fallback = pinnedGateId ?? activeGates[0]?.id ?? null;
              onChange("pinned", fallback);
            }
          }}
          options={[["unrestricted", "不限制入口"], ["pinned", "单源锁定一台 VPS"]] as const}
        />
      </Field>
      {pinMode === "pinned" && (
        gatesLoading || gatesError ? (
          <State loading={Boolean(gatesLoading) && !gatesError} error={gatesError} onRetry={onRetryGates} />
        ) : activeGates.length === 0 ? (
          <Notice tone="warn">当前没有可用的活跃入口 VPS，请先接入一台 VPS 或改为不限制入口。</Notice>
        ) : (
          <Field label="锁定入口 VPS" name="pinned_gate_id" required>
            <Select
              required
              disabled={disabled}
              value={pinnedGateId ? String(pinnedGateId) : ""}
              onValueChange={(v) => {
                if (!disabled) onChange("pinned", v ? Number(v) : null);
              }}
            >
              <SelectTrigger>
                <SelectValue>
                  {selectedGate
                    ? `${selectedGate.name}${selectedGate.online === false ? "（离线）" : ""}`
                    : pinnedGateId
                      ? pinnedGateName || `VPS #${pinnedGateId}`
                      : "请选择入口 VPS"}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                {activeGates.map((g) => (
                  <SelectItem key={g.id} value={String(g.id)}>
                    {g.name}{g.online === false ? "（离线）" : ""}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        )
      )}
      {needsOfflineConfirm && onConfirmOffline && (
        <Notice tone="warn">
          <div className="stack gap-2">
            <span>原入口 VPS 当前离线或已吊销，尚有未确认的撤回配置或探测任务。若确认旧机已停用，可勾选下方确认后切换：</span>
            <CheckboxField
              label="我确认原离线 VPS 已停用，强制切换到新入口"
              checked={confirmOffline}
              disabled={disabled}
              onCheckedChange={(v) => onConfirmOffline(Boolean(v))}
            />
          </div>
        </Notice>
      )}
    </div>
  );
}

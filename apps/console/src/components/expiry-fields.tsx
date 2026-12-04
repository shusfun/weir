import { Badge, Button, Field, FormGrid, Input } from "@weir/ui";
import { dateInput, type ExpiryStatus } from "../lib/core";

export function ExpiryBadge({
  status,
  daysLeft,
  expiresAt,
  expiresDate,
  showActive = false,
}: {
  status?: ExpiryStatus;
  daysLeft?: number | null;
  expiresAt?: string | null;
  expiresDate?: string;
  showActive?: boolean;
}) {
  if (!status || status === "unset") return null;
  if (status === "expired") {
    const label = daysLeft != null && daysLeft < 0 ? `已到期 ${Math.abs(daysLeft)} 天` : "已到期";
    return <Badge variant="soft" tone="bad">{label}</Badge>;
  }
  if (status === "expiring") {
    const label = daysLeft === 0 ? "今日到期" : daysLeft != null ? `剩 ${daysLeft} 天到期` : "即将到期";
    return <Badge variant="soft" tone="warn">{label}</Badge>;
  }
  if (!showActive) return null;
  const formatted = dateInput(expiresDate || expiresAt);
  return <Badge variant="soft" tone="neutral">{formatted ? `${formatted} 到期` : "有效"}</Badge>;
}

export function ExpiryFields({
  expiresAt,
  onExpiresAt,
  billingNote,
  onBillingNote,
  showDate = true,
  dateHint,
  disabled = false,
}: {
  expiresAt: string;
  onExpiresAt: (v: string) => void;
  billingNote: string;
  onBillingNote: (v: string) => void;
  showDate?: boolean;
  dateHint?: string;
  disabled?: boolean;
}) {
  return (
    <FormGrid>
      {showDate && (
        <Field label="到期日期（可选）" name="expires_at" hint={dateHint ?? "按服务器当地日历日计算；留空表示长期或未记录"}>
          <div className="flex items-center gap-2">
            <Input type="date" value={expiresAt} disabled={disabled} onChange={(e) => onExpiresAt(e.target.value)} />
            {expiresAt && (
              <Button type="button" size="sm" variant="ghost" disabled={disabled} onClick={() => onExpiresAt("")}>
                清空
              </Button>
            )}
          </div>
        </Field>
      )}
      <Field label="财务备注（可选）" name="billing_note" hint="仅管理员可见，不会发给 AI 或 Telegram 通知（最多 200 字）">
        <Input
          value={billingNote}
          disabled={disabled}
          placeholder="如：商家 / 续费周期 / 价格"
          onChange={(e) => onBillingNote(Array.from(e.target.value).slice(0, 200).join(""))}
        />
      </Field>
    </FormGrid>
  );
}

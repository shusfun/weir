import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ExternalLink, RefreshCw } from "lucide-react";
import {
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  FormGrid,
  Input,
  Notice,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  useToast,
} from "@weir/ui";
import { api, ApiError } from "../api";
import { useFormAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import {
  dateInput,
  type AssetRenewRequest,
  type ExitKind,
  type ExpiryStatus,
  type RenewalCycle,
} from "../lib/core";

export const ASSETS_SUMMARY_QUERY_KEY = ["assets", "summary"] as const;
export const MAX_PROVIDER_NAME_LEN = 120;
export const MAX_PROVIDER_URL_LEN = 500;
export const MAX_RENEWAL_AMOUNT_MINOR = 1_000_000_000_000;

export interface CurrencyOption {
  code: string;
  label: string;
  decimals: number;
}

export const RENEWAL_CURRENCIES: readonly CurrencyOption[] = [
  { code: "CNY", label: "CNY · 人民币", decimals: 2 },
  { code: "USD", label: "USD · 美元", decimals: 2 },
  { code: "EUR", label: "EUR · 欧元", decimals: 2 },
  { code: "GBP", label: "GBP · 英镑", decimals: 2 },
  { code: "HKD", label: "HKD · 港元", decimals: 2 },
  { code: "TWD", label: "TWD · 新台币", decimals: 2 },
  { code: "SGD", label: "SGD · 新加坡元", decimals: 2 },
  { code: "JPY", label: "JPY · 日元", decimals: 0 },
  { code: "KRW", label: "KRW · 韩元", decimals: 0 },
  { code: "CAD", label: "CAD · 加元", decimals: 2 },
  { code: "AUD", label: "AUD · 澳元", decimals: 2 },
];

const CURRENCY_DECIMALS: Record<string, number> = Object.fromEntries(
  RENEWAL_CURRENCIES.map((c) => [c.code, c.decimals]),
);

export const RENEWAL_CYCLES: readonly { value: RenewalCycle; label: string; months: number }[] = [
  { value: "monthly", label: "按月", months: 1 },
  { value: "quarterly", label: "按季", months: 3 },
  { value: "semiannual", label: "半年", months: 6 },
  { value: "annual", label: "按年", months: 12 },
];

export function renewalCycleLabel(cycle?: RenewalCycle | "" | null): string {
  if (!cycle) return "";
  return RENEWAL_CYCLES.find((c) => c.value === cycle)?.label ?? cycle;
}

export function getCurrencyDecimals(currency?: string | null): number {
  const code = (currency ?? "").trim().toUpperCase();
  return CURRENCY_DECIMALS[code] ?? 2;
}

/** 仅允许外部可续费出口（严格遵守 ADR 0041：排除 freedom / blackhole / node / source）。 */
export function isRenewableExit(kind?: ExitKind | string | null): boolean {
  return kind !== "freedom" && kind !== "blackhole" && kind !== "node" && kind !== "source";
}

/** 仅允许 http:// 或 https:// 协议的外链地址，拒绝 javascript:/data: 等危险协议。 */
export function safeHttpUrl(raw?: string | null): string | null {
  const trimmed = (raw ?? "").trim();
  if (!trimmed || trimmed.length > MAX_PROVIDER_URL_LEN || /[\s\u0000-\u001f\u007f]/.test(trimmed)) {
    return null;
  }
  try {
    const parsed = new URL(trimmed);
    if ((parsed.protocol === "http:" || parsed.protocol === "https:") && parsed.hostname) {
      return parsed.href;
    }
    return null;
  } catch {
    return null;
  }
}

export function validateProviderUrl(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return "";
  if (trimmed.length > MAX_PROVIDER_URL_LEN) {
    return `供应商网址最多 ${MAX_PROVIDER_URL_LEN} 个字符`;
  }
  if (/[\s\u0000-\u001f\u007f]/.test(trimmed)) {
    return "供应商网址不能包含空格或控制字符";
  }
  if (!safeHttpUrl(trimmed)) {
    return "供应商网址仅支持 http:// 或 https://";
  }
  return "";
}

export type ParsedMinorAmount =
  | { valid: true; minor: number | null }
  | { valid: false; error: string };

/** 纯字符串定点解析最小货币单位整数（空值 -> null，0 -> 0，杜绝浮点误差）。 */
export function parseMinorAmount(rawInput: string, currency?: string | null): ParsedMinorAmount {
  const trimmed = rawInput.trim();
  if (!trimmed) {
    return { valid: true, minor: null };
  }
  const match = trimmed.match(/^(\d+)(?:\.(\d+))?$/);
  if (!match) {
    if (trimmed.startsWith("-")) {
      return { valid: false, error: "续费金额不能为负数" };
    }
    return { valid: false, error: "请输入有效的非负数字金额（免费可填 0）" };
  }
  const decimals = getCurrencyDecimals(currency);
  const intPart = match[1];
  const fracPart = match[2] ?? "";
  if (decimals === 0) {
    if (fracPart && !/^0+$/.test(fracPart)) {
      return { valid: false, error: `${(currency || "当前币种").toUpperCase()} 不支持小数位` };
    }
    const minor = Number(intPart);
    if (!Number.isSafeInteger(minor) || minor < 0 || minor > MAX_RENEWAL_AMOUNT_MINOR) {
      return { valid: false, error: `续费金额须在 0 至 ${MAX_RENEWAL_AMOUNT_MINOR} 之间` };
    }
    return { valid: true, minor };
  }
  if (fracPart.length > decimals && !/^0+$/.test(fracPart.slice(decimals))) {
    return { valid: false, error: `最多支持 ${decimals} 位小数` };
  }
  const paddedFrac = fracPart.slice(0, decimals).padEnd(decimals, "0");
  const scale = 10 ** decimals;
  const whole = Number(intPart);
  const frac = Number(paddedFrac || "0");
  const minor = whole * scale + frac;
  if (!Number.isSafeInteger(minor) || minor < 0 || minor > MAX_RENEWAL_AMOUNT_MINOR) {
    return { valid: false, error: "续费金额超出允许范围" };
  }
  return { valid: true, minor };
}

/** 将最小货币单位整数格式化为输入框字符串（null -> ""，0 -> "0"）。 */
export function formatMinorInput(minor?: number | null, currency?: string | null, decimalsOverride?: number): string {
  if (minor == null || !Number.isFinite(minor)) return "";
  if (minor === 0) return "0";
  const decimals = decimalsOverride ?? getCurrencyDecimals(currency);
  if (decimals <= 0) return String(Math.trunc(minor));
  const scale = 10 ** decimals;
  const intVal = Math.trunc(minor);
  const whole = Math.floor(intVal / scale);
  const frac = Math.abs(intVal % scale);
  return `${whole}.${String(frac).padStart(decimals, "0")}`;
}

export function formatMinorMoney(minor?: number | null, currency?: string | null, decimalsOverride?: number): string {
  if (minor == null || !Number.isFinite(minor) || !currency) return "";
  const code = currency.trim().toUpperCase();
  const decimals = decimalsOverride ?? getCurrencyDecimals(code);
  if (minor === 0) return `0 ${code}`;
  if (decimals <= 0) return `${Math.trunc(minor).toLocaleString("en-US")} ${code}`;
  const scale = 10 ** decimals;
  const intVal = Math.trunc(minor);
  const whole = Math.floor(intVal / scale);
  const frac = Math.abs(intVal % scale);
  return `${whole.toLocaleString("en-US")}.${String(frac).padStart(decimals, "0")} ${code}`;
}

export interface AssetFieldsDraft {
  providerName: string;
  providerUrl: string;
  renewalCycle: RenewalCycle | "";
  renewalAmountInput: string;
  renewalCurrency: string;
}

export interface AssetFieldsInitial {
  provider_name?: string;
  provider_url?: string;
  renewal_cycle?: RenewalCycle | "";
  renewal_amount_minor?: number | null;
  renewal_currency?: string;
}

export function validateAssetFields(draft: AssetFieldsDraft): Record<string, string> {
  const errors: Record<string, string> = {};
  const pname = draft.providerName.trim();
  if (pname.length > MAX_PROVIDER_NAME_LEN) {
    errors.provider_name = `供应商名称最多 ${MAX_PROVIDER_NAME_LEN} 个字符`;
  }
  const urlErr = validateProviderUrl(draft.providerUrl);
  if (urlErr) {
    errors.provider_url = urlErr;
  }
  const hasAmount = draft.renewalAmountInput.trim() !== "";
  const currency = draft.renewalCurrency.trim().toUpperCase();
  const hasCurrency = currency !== "";
  if (hasAmount && !hasCurrency) {
    errors.renewal_currency = "填写金额后请选择续费币种";
  } else if (!hasAmount && hasCurrency) {
    errors.renewal_amount_minor = "选择币种后请填写续费金额（免费可填 0）";
  }
  if (hasAmount) {
    const parsed = parseMinorAmount(draft.renewalAmountInput, currency);
    if (!parsed.valid) {
      errors.renewal_amount_minor = parsed.error;
    }
  }
  return errors;
}

export function buildAssetFieldsPatch(
  draft: AssetFieldsDraft,
  initial?: AssetFieldsInitial,
  forceIncludeWhenSet = false,
): Record<string, unknown> {
  const patch: Record<string, unknown> = {};
  const pname = draft.providerName.trim();
  const purl = draft.providerUrl.trim();
  const currency = draft.renewalCurrency.trim().toUpperCase();
  const parsed = parseMinorAmount(draft.renewalAmountInput, currency);
  const minor = parsed.valid ? parsed.minor : null;

  const initName = (initial?.provider_name ?? "").trim();
  const initUrl = (initial?.provider_url ?? "").trim();
  const initCycle = initial?.renewal_cycle ?? "";
  const initMinor = initial?.renewal_amount_minor ?? null;
  const initCurrency = (initial?.renewal_currency ?? "").trim().toUpperCase();

  if (forceIncludeWhenSet ? Boolean(pname) : pname !== initName) {
    patch.provider_name = pname;
  }
  if (forceIncludeWhenSet ? Boolean(purl) : purl !== initUrl) {
    patch.provider_url = purl;
  }
  if (forceIncludeWhenSet ? Boolean(draft.renewalCycle) : draft.renewalCycle !== initCycle) {
    patch.renewal_cycle = draft.renewalCycle;
  }
  const pricingChanged = forceIncludeWhenSet
    ? minor !== null || currency !== ""
    : minor !== initMinor || currency !== initCurrency;
  if (pricingChanged) {
    patch.renewal_amount_minor = minor;
    patch.renewal_currency = currency;
  }
  return patch;
}

export function ProviderExternalLink({
  name,
  url,
  className,
}: {
  name?: string | null;
  url?: string | null;
  className?: string;
}) {
  const safeUrl = safeHttpUrl(url);
  const label = (name ?? "").trim();
  if (!safeUrl && !label) return null;
  if (!safeUrl) {
    return <span className={className}>{label}</span>;
  }
  return (
    <a
      href={safeUrl}
      target="_blank"
      rel="noopener noreferrer"
      className={
        className ??
        "inline-flex min-w-0 items-center gap-1 text-[var(--weir-accent-text)] underline-offset-4 hover:underline"
      }
    >
      <span className="truncate">{label || "服务商控制台"}</span>
      <ExternalLink className="size-3.5 shrink-0" aria-hidden />
    </a>
  );
}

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
  providerName,
  onProviderName,
  providerUrl,
  onProviderUrl,
  renewalCycle,
  onRenewalCycle,
  renewalAmountInput,
  onRenewalAmountInput,
  renewalCurrency,
  onRenewalCurrency,
  showDate = true,
  dateHint,
  disabled = false,
}: {
  expiresAt: string;
  onExpiresAt: (v: string) => void;
  billingNote: string;
  onBillingNote: (v: string) => void;
  providerName?: string;
  onProviderName?: (v: string) => void;
  providerUrl?: string;
  onProviderUrl?: (v: string) => void;
  renewalCycle?: RenewalCycle | "";
  onRenewalCycle?: (v: RenewalCycle | "") => void;
  renewalAmountInput?: string;
  onRenewalAmountInput?: (v: string) => void;
  renewalCurrency?: string;
  onRenewalCurrency?: (v: string) => void;
  showDate?: boolean;
  dateHint?: string;
  disabled?: boolean;
}) {
  const showStructured =
    onProviderName !== undefined &&
    onProviderUrl !== undefined &&
    onRenewalCycle !== undefined &&
    onRenewalAmountInput !== undefined &&
    onRenewalCurrency !== undefined;

  const urlError = showStructured ? validateProviderUrl(providerUrl ?? "") : "";
  const amountTrimmed = (renewalAmountInput ?? "").trim();
  const currencyCode = (renewalCurrency ?? "").trim().toUpperCase();
  const parsedAmount = showStructured
    ? parseMinorAmount(renewalAmountInput ?? "", currencyCode)
    : ({ valid: true, minor: null } as const);

  const amountError = !showStructured
    ? ""
    : !parsedAmount.valid
      ? parsedAmount.error
      : currencyCode && !amountTrimmed
        ? "选择币种后请填写金额（免费可填 0）"
        : "";
  const currencyError = !showStructured
    ? ""
    : amountTrimmed && !currencyCode
      ? "填写金额后请选择币种"
      : "";

  const currentCycleLabel = renewalCycle ? renewalCycleLabel(renewalCycle) : "未设置";
  const currentCurrencyObj = RENEWAL_CURRENCIES.find((c) => c.code === currencyCode);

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
      {showStructured && (
        <>
          <Field label="服务商名称（可选）" name="provider_name" hint="仅管理员可见（最多 120 字符）">
            <Input
              value={providerName ?? ""}
              maxLength={MAX_PROVIDER_NAME_LEN}
              disabled={disabled}
              placeholder="如：BandwagonHost / DMIT"
              onChange={(e) => onProviderName(e.target.value)}
            />
          </Field>
          <Field
            label="服务商网址（可选）"
            name="provider_url"
            hint="仅支持 http:// 或 https:// 续费/管理页链接"
            customError={urlError}
          >
            <Input
              type="url"
              value={providerUrl ?? ""}
              maxLength={MAX_PROVIDER_URL_LEN}
              disabled={disabled}
              placeholder="https://example.com/billing"
              onChange={(e) => onProviderUrl(e.target.value)}
            />
          </Field>
          <Field label="续费周期（可选）" name="renewal_cycle" hint="用于按原币种折算月均成本与快捷续费">
            <Select
              value={renewalCycle || ""}
              disabled={disabled}
              onValueChange={(v) => onRenewalCycle((v ?? "") as RenewalCycle | "")}
            >
              <SelectTrigger>
                <SelectValue>{currentCycleLabel}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="">未设置</SelectItem>
                {RENEWAL_CYCLES.map((c) => (
                  <SelectItem key={c.value} value={c.value}>
                    {c.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <Field
            label="续费金额（可选）"
            name="renewal_amount_minor"
            hint="填 0 表示免费；留空表示未填写"
            customError={amountError}
          >
            <Input
              type="text"
              inputMode="decimal"
              value={renewalAmountInput ?? ""}
              disabled={disabled}
              placeholder={getCurrencyDecimals(currencyCode) === 0 ? "如：1000 或 0" : "如：19.90 或 0"}
              onChange={(e) => onRenewalAmountInput(e.target.value)}
            />
          </Field>
          <Field
            label="续费币种（可选）"
            name="renewal_currency"
            hint="与金额同时填写或同时留空"
            customError={currencyError}
          >
            <Select
              value={currencyCode}
              disabled={disabled}
              onValueChange={(v) => onRenewalCurrency((v ?? "").toUpperCase())}
            >
              <SelectTrigger>
                <SelectValue>{currentCurrencyObj ? currentCurrencyObj.label : "未选择"}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="">未选择</SelectItem>
                {RENEWAL_CURRENCIES.map((c) => (
                  <SelectItem key={c.code} value={c.code}>
                    {c.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </>
      )}
      <Field label="财务备注（可选）" name="billing_note" hint="仅管理员可见，不会发给 AI 或 Telegram 通知（最多 200 字）">
        <Input
          value={billingNote}
          disabled={disabled}
          placeholder="如：账号邮箱 / 优惠码说明"
          onChange={(e) => onBillingNote(Array.from(e.target.value).slice(0, 200).join(""))}
        />
      </Field>
    </FormGrid>
  );
}

export interface RenewableAssetTarget {
  kind: "gate" | "exit";
  id: number;
  name: string;
  exitKind?: ExitKind | string;
  expires_at?: string | null;
  expires_date?: string;
  expiry_status?: ExpiryStatus;
  expiry_days_left?: number | null;
  renewal_cycle?: RenewalCycle | "";
  renewal_amount_minor?: number | null;
  renewal_currency?: string;
  provider_name?: string;
  provider_url?: string;
}

function previewAddedMonthsDate(anchorStr: string, months: number): string {
  const d = anchorStr ? new Date(anchorStr + "T00:00:00") : new Date();
  if (Number.isNaN(+d)) return "";
  const y = d.getFullYear();
  const m = d.getMonth();
  const day = d.getDate();
  const totalMonths = y * 12 + m + months;
  const newY = Math.floor(totalMonths / 12);
  const newM = totalMonths % 12;
  const lastDay = new Date(newY, newM + 1, 0).getDate();
  const clampedDay = Math.min(day, lastDay);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${newY}-${pad(newM + 1)}-${pad(clampedDay)}`;
}

function localTodayDateStr(): string {
  const now = new Date();
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

export function AssetRenewDialog({
  target,
  close,
  onRenewed,
  onConflictRefresh,
}: {
  target: RenewableAssetTarget;
  close: () => void;
  onRenewed?: (updated: unknown) => void;
  onConflictRefresh?: () => Promise<unknown> | void;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const forbiddenExit = target.kind === "exit" && !isRenewableExit(target.exitKind);
  const hasCurrentExpiry = Boolean(target.expires_at || target.expires_date);
  const isExpired = target.expiry_status === "expired";

  const [mode, setMode] = useState<"cycle" | "date">(() => (hasCurrentExpiry ? "cycle" : "date"));
  const effectiveMode: "cycle" | "date" = hasCurrentExpiry ? mode : "date";
  const [cycle, setCycle] = useState<RenewalCycle>(target.renewal_cycle || "monthly");
  const [base, setBase] = useState<"today" | "expiry">(
    !hasCurrentExpiry || isExpired ? "today" : "expiry",
  );
  const [targetDate, setTargetDate] = useState<string>(() => {
    const cur = dateInput(target.expires_date || target.expires_at);
    return previewAddedMonthsDate(cur || localTodayDateStr(), RENEWAL_CYCLES.find((c) => c.value === (target.renewal_cycle || "monthly"))?.months ?? 1) || localTodayDateStr();
  });
  const [conflict, setConflict] = useState(false);
  const [refreshing, setRefreshing] = useState(false);

  useEffect(() => {
    const nextHasExpiry = Boolean(target.expires_at || target.expires_date);
    setConflict(false);
    setMode(nextHasExpiry ? "cycle" : "date");
    setCycle(target.renewal_cycle || "monthly");
    setBase(!nextHasExpiry || target.expiry_status === "expired" ? "today" : "expiry");
  }, [target.id, target.kind, target.expires_at, target.expires_date, target.expiry_status, target.renewal_cycle]);

  const endpoint = target.kind === "gate" ? `/admin/gates/${target.id}/renew` : `/admin/exits/${target.id}/renew`;

  const save = useFormAction(
    async () => {
      if (forbiddenExit) {
        throw new Error("直连、拦截、内部节点与订阅源出口不支持续费");
      }
      const body: AssetRenewRequest = {
        expected_expires_at: target.expires_at || null,
      };
      if (effectiveMode === "date") {
        body.target_date = targetDate;
      } else {
        body.cycle = cycle;
        body.base = base;
      }
      return api(endpoint, "POST", body);
    },
    {
      fields: {
        invalid_renew_base: "base",
        invalid_renewal_cycle: "cycle",
        missing_renewal_cycle: "cycle",
        invalid_target_date: "target_date",
        missing_expires_at: "base",
      },
      invalidate: [["gates"], ["exits"], ["notices"], ASSETS_SUMMARY_QUERY_KEY],
      onError: (err) => {
        if (err instanceof ApiError && err.status === 409) {
          setConflict(true);
          void queryClient.invalidateQueries({ queryKey: ["gates"] });
          void queryClient.invalidateQueries({ queryKey: ["exits"] });
          void queryClient.invalidateQueries({ queryKey: ASSETS_SUMMARY_QUERY_KEY });
        }
      },
      onSuccess: (updated) => {
        toast("已记录续费", { tone: "ok" });
        onRenewed?.(updated);
        close();
      },
    },
  );

  useConsoleContext({
    object: { type: target.kind, id: target.id, name: target.name },
    dialog: { title: "确认续费" },
  });

  const currentExpiryStr = dateInput(target.expires_date || target.expires_at);
  const selectedMonths = RENEWAL_CYCLES.find((c) => c.value === cycle)?.months ?? 1;
  const previewDate =
    effectiveMode === "date"
      ? targetDate
      : previewAddedMonthsDate(
          (hasCurrentExpiry ? base : "today") === "expiry" && currentExpiryStr
            ? currentExpiryStr
            : localTodayDateStr(),
          selectedMonths,
        );
  const priceText = formatMinorMoney(target.renewal_amount_minor, target.renewal_currency);

  const handleRefreshAfterConflict = async () => {
    setRefreshing(true);
    try {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["gates"] }),
        queryClient.invalidateQueries({ queryKey: ["exits"] }),
        queryClient.invalidateQueries({ queryKey: ASSETS_SUMMARY_QUERY_KEY }),
        onConflictRefresh?.(),
      ]);
      setConflict(false);
    } finally {
      setRefreshing(false);
    }
  };

  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && close()}>
      <DialogContent size="md">
        <DialogTitle>确认续费 · {target.name}</DialogTitle>
        <DialogDescription>
          仅更新到期时间并记录审计，不会下发配置或重启任何内核。
        </DialogDescription>
        {forbiddenExit ? (
          <div className="stack">
            <Notice tone="bad">直连、拦截、内部节点与订阅源出口不支持就地续费。</Notice>
            <DialogFooter>
              <Button type="button" variant="ghost" onClick={close}>关闭</Button>
            </DialogFooter>
          </div>
        ) : (
          <Form
            busy={save.busy}
            errors={save.errors}
            onSubmit={() => void save.submit()}
          >
            <div className="stack-tight rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3 text-meta">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-[var(--weir-ink-3)]">当前到期：</span>
                {hasCurrentExpiry ? (
                  <>
                    <span className="font-mono text-[var(--weir-ink)]">{currentExpiryStr}</span>
                    <ExpiryBadge
                      status={target.expiry_status}
                      daysLeft={target.expiry_days_left}
                      expiresAt={target.expires_at}
                      expiresDate={target.expires_date}
                    />
                  </>
                ) : (
                  <span className="text-[var(--weir-ink-2)]">未设置</span>
                )}
              </div>
              {(target.provider_name || target.provider_url || priceText) && (
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[var(--weir-ink-3)]">
                  {(target.provider_name || target.provider_url) && (
                    <span className="inline-flex items-center gap-1">
                      服务商：
                      <ProviderExternalLink name={target.provider_name} url={target.provider_url} />
                    </span>
                  )}
                  {priceText && (
                    <span>
                      续费参考：<strong className="font-mono text-[var(--weir-ink)]">{priceText}</strong>
                      {target.renewal_cycle ? ` / ${renewalCycleLabel(target.renewal_cycle)}` : ""}
                    </span>
                  )}
                </div>
              )}
            </div>

            {conflict && (
              <Notice tone="bad">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span>到期时间已被其他操作更新，请刷新后再确认续费。</span>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={refreshing}
                    busy={refreshing}
                    busyText="正在刷新…"
                    onClick={() => void handleRefreshAfterConflict()}
                  >
                    <RefreshCw />刷新重试
                  </Button>
                </div>
              </Notice>
            )}

            {hasCurrentExpiry ? (
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-meta text-[var(--weir-ink-2)]">续费方式</span>
                <Segmented
                  aria-label="续费方式"
                  size="sm"
                  value={effectiveMode}
                  onValueChange={(v) => setMode(v)}
                  options={[
                    ["cycle", "按周期顺延"],
                    ["date", "指定目标日期"],
                  ]}
                />
              </div>
            ) : (
              <Notice tone="info">当前未设置到期日，请指定目标到期日期</Notice>
            )}

            {effectiveMode === "cycle" ? (
              <FormGrid>
                <Field label="续费周期" name="cycle" required>
                  <Select
                    value={cycle}
                    disabled={save.busy}
                    onValueChange={(v) => v && setCycle(v as RenewalCycle)}
                  >
                    <SelectTrigger>
                      <SelectValue>{renewalCycleLabel(cycle)}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      {RENEWAL_CYCLES.map((c) => (
                        <SelectItem key={c.value} value={c.value}>
                          {c.label}（{c.months} 个月）
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
                <Field
                  label="起算基准"
                  name="base"
                  hint={
                    !hasCurrentExpiry
                      ? "当前未设置到期时间，将从今日起算"
                      : isExpired
                        ? "当前已过期，默认从今日起算；如需补齐原租期可切换为从原到期日起算"
                        : "当前未过期，默认从原到期日顺延"
                  }
                >
                  {hasCurrentExpiry ? (
                    <Segmented
                      aria-label="续费起算基准"
                      size="sm"
                      value={base}
                      onValueChange={(v) => setBase(v)}
                      options={[
                        ["today", "从今日起"],
                        ["expiry", "从原到期日起"],
                      ]}
                    />
                  ) : (
                    <Input readOnly value="从今日起" />
                  )}
                </Field>
              </FormGrid>
            ) : (
              <Field label="目标到期日期" name="target_date" required hint="将设为所选日期当地 23:59:59">
                <Input
                  type="date"
                  required
                  disabled={save.busy}
                  value={targetDate}
                  onChange={(e) => setTargetDate(e.target.value)}
                />
              </Field>
            )}

            {previewDate && (
              <div className="text-meta text-[var(--weir-ink-2)]">
                预计新到期日：<strong className="font-mono text-[var(--weir-ink)]">{previewDate}</strong>
              </div>
            )}

            <DialogFooter error={save.error}>
              <Button type="button" variant="ghost" disabled={save.busy} onClick={close}>
                取消
              </Button>
              <Button type="submit" disabled={save.busy || conflict} busy={save.busy} busyText="正在记录…">
                确认已续费
              </Button>
            </DialogFooter>
          </Form>
        )}
      </DialogContent>
    </Dialog>
  );
}

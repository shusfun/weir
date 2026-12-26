// 分段码输入原语（OtpInput）：基于 @base-ui/react/otp-field，支持 4/6/8 或任意长度、
// 数字/字母数字校验、自动前进、退格回跳、整串粘贴自动填充、分组分隔符，
// 以及 invalid 错误态轻量横向抖动并可选自动清空或聚焦首格；同时兼容兑换码/邀请码、2FA TOTP/恢复码与 VPS 配对码。
// 交互参考 LeiBox 验证码输入验证，实现为自写。
import { Fragment, useEffect, useRef, useState } from "react";
import { OTPField } from "@base-ui/react/otp-field";
import { cn } from "cn";
import { useMotionTier } from "./motion-tier";

type OtpInputMode = "numeric" | "alphanumeric" | "alpha" | "any";

type OtpInputProps = {
  length?: number;
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  onComplete?: (value: string) => void;
  mode?: OtpInputMode;
  uppercase?: boolean;
  mask?: boolean;
  /** 每隔 N 格渲染一个视觉分隔符（如 6 位 TOTP 设 3、8 位兑换码设 4） */
  groupSize?: number;
  invalid?: boolean;
  /** invalid 触发时自动清空并聚焦首格 */
  clearOnInvalid?: boolean;
  /** invalid 触发时聚焦首格 */
  focusFirstOnInvalid?: boolean;
  disabled?: boolean;
  readOnly?: boolean;
  autoFocus?: boolean;
  name?: string;
  id?: string;
  size?: "sm" | "default";
  "aria-label"?: string;
  className?: string;
};

const modeMap = {
  numeric: "numeric",
  alphanumeric: "alphanumeric",
  alpha: "alpha",
  any: "none",
} as const;

function OtpInput({
  length = 6,
  value,
  defaultValue,
  onValueChange,
  onComplete,
  mode = "numeric",
  uppercase = false,
  mask = false,
  groupSize,
  invalid = false,
  clearOnInvalid = false,
  focusFirstOnInvalid = false,
  disabled = false,
  readOnly = false,
  autoFocus = false,
  name,
  id,
  size = "default",
  "aria-label": ariaLabel = "验证码",
  className,
}: OtpInputProps) {
  const tier = useMotionTier();
  const rootRef = useRef<HTMLDivElement>(null);
  const [inner, setInner] = useState(defaultValue ?? "");
  const [shaking, setShaking] = useState(false);
  const prevInvalid = useRef(false);

  const current = value !== undefined ? value : inner;
  const validationType = modeMap[mode];

  useEffect(() => {
    const justInvalid = invalid && !prevInvalid.current;
    prevInvalid.current = invalid;
    if (!justInvalid) return;

    if (tier !== "lite") {
      setShaking(true);
    }
    if (clearOnInvalid) {
      if (value === undefined) setInner("");
      onValueChange?.("");
    }
    if (clearOnInvalid || focusFirstOnInvalid) {
      requestAnimationFrame(() => {
        const first = rootRef.current?.querySelector<HTMLInputElement>("input:not([type='hidden'])");
        first?.focus();
      });
    }
  }, [invalid, clearOnInvalid, focusFirstOnInvalid, tier, value, onValueChange]);

  const compact = length > 6 || size === "sm";

  return (
    <OTPField.Root
      ref={rootRef}
      id={id}
      name={name}
      length={length}
      value={current}
      validationType={validationType}
      mask={mask}
      disabled={disabled}
      readOnly={readOnly}
      aria-label={ariaLabel}
      aria-invalid={invalid || undefined}
      data-slot="otp-input"
      data-shake={shaking ? "true" : undefined}
      data-invalid={invalid ? "true" : undefined}
      onAnimationEnd={() => setShaking(false)}
      normalizeValue={(raw) => {
        let cleaned = mode === "any" ? raw : raw.replace(/[\s-]+/g, "");
        if (uppercase) cleaned = cleaned.toUpperCase();
        return cleaned;
      }}
      onValueChange={(next) => {
        if (value === undefined) setInner(next);
        onValueChange?.(next);
      }}
      onValueComplete={(next) => {
        onComplete?.(next);
      }}
      className={cn("weir-otp flex max-w-full flex-wrap items-center gap-[var(--weir-gap-5)]", className)}
    >
      {Array.from({ length }, (_, index) => {
        const showSep = Boolean(groupSize && index > 0 && index % groupSize === 0);
        return (
          <Fragment key={index}>
            {showSep && (
              <OTPField.Separator aria-hidden className="px-[var(--weir-gap-3)] text-meta text-[var(--weir-ink-3)] select-none">
                -
              </OTPField.Separator>
            )}
            <OTPField.Input
              autoFocus={autoFocus && index === 0}
              aria-label={`${ariaLabel} 第 ${index + 1} 位`}
              aria-invalid={invalid || undefined}
              className={cn(
                "weir-input weir-otp-slot text-center font-mono font-semibold text-[var(--weir-ink)] transition-colors focus:outline-none disabled:cursor-not-allowed disabled:opacity-50",
                compact
                  ? "h-[var(--weir-input-h)] w-[var(--weir-gap-33)] text-body touch:h-[var(--weir-tap-touch)] touch:w-[var(--weir-tap-touch)]"
                  : "h-[var(--weir-tap-lg)] w-[var(--weir-input-h)] text-heading touch:h-[var(--weir-tap-touch)] touch:w-[var(--weir-tap-touch)]",
                invalid && "border-[var(--weir-bad)]",
              )}
            />
          </Fragment>
        );
      })}
    </OTPField.Root>
  );
}

export { OtpInput };
export type { OtpInputProps, OtpInputMode };

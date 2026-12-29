// Weir 表单：参照 Element Plus el-form。统一字段间距并为每个字段预留说明 / 错误行（错误出现时布局不跳动）；
// 提交时浏览器先按控件约束校验，Field 拦下原生气泡、显示在字段下方并聚焦第一个错误；通过后才调用 onSubmit。
// busy 时整张表单禁用；errors 按字段 name 分发到对应 Field（服务端返回的字段错误），用户改动该字段后自动隐藏；
// 服务端字段错误返回后聚焦第一个出错的字段（提交期间表单禁用，焦点已丢失）。
// 弹窗里的 <Form> 与 <form> 一样：DialogFooter 里的提交按钮自动关联到它。
import {
  createContext,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  type ComponentProps,
  type FormEvent,
  type ReactNode,
} from "react";
import { cn } from "cn";

type FormContextValue = {
  id: string;
  busy: boolean;
  errors: Partial<Record<string, ReactNode>>;
};
const FormContext = createContext<FormContextValue | null>(null);

function useFormContext() {
  return useContext(FormContext);
}

// A nested dialog owns a separate form scope, even when rendered inside a form.
function FormBoundary({ children }: { children: ReactNode }) {
  return <FormContext.Provider value={null}>{children}</FormContext.Provider>;
}

function isFocusableElement(el: HTMLElement): boolean {
  const tag = el.tagName?.toUpperCase();
  if (!tag) return true;
  if (el.getAttribute?.("aria-disabled") === "true") return false;
  if (el.hasAttribute?.("disabled")) return false;
  if (tag === "INPUT") {
    return el.getAttribute?.("type")?.toLowerCase() !== "hidden";
  }
  if (tag === "TEXTAREA" || tag === "SELECT" || tag === "BUTTON") return true;
  if (tag === "A" && el.hasAttribute?.("href")) return true;
  return typeof el.tabIndex === "number" && el.tabIndex >= 0;
}

function resolveInvalidFocusTarget(form: HTMLFormElement): HTMLElement | null {
  const invalid = form.querySelector<HTMLElement>("[aria-invalid=true]");
  if (!invalid) return null;
  if (isFocusableElement(invalid)) return invalid;
  if (typeof invalid.querySelector !== "function") return invalid;
  const radio = invalid.querySelector<HTMLElement>(
    '[role="radio"]:not([aria-disabled="true"])',
  );
  if (radio) return radio;
  const fallback = invalid.querySelector<HTMLElement>(
    [
      'input:not([type="hidden"]):not([disabled]):not([aria-disabled="true"])',
      'textarea:not([disabled]):not([aria-disabled="true"])',
      'select:not([disabled]):not([aria-disabled="true"])',
      'button:not([disabled]):not([aria-disabled="true"])',
      'a[href]:not([aria-disabled="true"])',
      '[tabindex]:not([tabindex="-1"]):not([aria-disabled="true"])',
    ].join(", "),
  );
  return fallback ?? invalid;
}

function Form({
  id,
  busy = false,
  errors,
  onSubmit,
  className,
  children,
  ref: outerRef,
  ...props
}: Omit<ComponentProps<"form">, "onSubmit"> & {
  busy?: boolean;
  errors?: Partial<Record<string, ReactNode>>;
  onSubmit?: (e: FormEvent<HTMLFormElement>) => void;
}) {
  const generatedId = useId();
  const formId = id ?? generatedId;
  const value = useMemo(
    () => ({ id: formId, busy, errors: errors ?? {} }),
    [formId, busy, errors],
  );
  const ref = useRef<HTMLFormElement>(null);
  const prevErrorKeysRef = useRef<Set<string>>(new Set());
  const prevBusyRef = useRef(busy);
  const errorKeySignature = errors
    ? Object.entries(errors)
        .filter(([, msg]) => Boolean(msg))
        .map(([key]) => key)
        .sort()
        .join("\0")
    : "";
  // Field 的布局副作用先于此处执行，出错的控件已带 aria-invalid。
  // 仅当出现新的出错字段，或 busy 从 true 结束且仍有错误时才聚焦，避免错误减少时抢回焦点。
  useEffect(() => {
    const currentKeys = new Set(
      errorKeySignature ? errorKeySignature.split("\0") : [],
    );
    const prevKeys = prevErrorKeysRef.current;
    const hasNewError = [...currentKeys].some((key) => !prevKeys.has(key));
    const busyEndedWithErrors =
      prevBusyRef.current && !busy && currentKeys.size > 0;
    prevErrorKeysRef.current = currentKeys;
    prevBusyRef.current = busy;
    if (busy || currentKeys.size === 0) return;
    if (!hasNewError && !busyEndedWithErrors) return;
    if (!ref.current) return;
    resolveInvalidFocusTarget(ref.current)?.focus();
  }, [errorKeySignature, busy]);
  return (
    <FormContext.Provider value={value}>
      <form
        id={formId}
        ref={(el) => {
          ref.current = el;
          if (typeof outerRef === "function") outerRef(el);
          else if (outerRef) outerRef.current = el;
        }}
        data-slot="form"
        data-tour="form"
        aria-busy={busy || undefined}
        onSubmit={(e) => {
          e.preventDefault();
          if (!busy) onSubmit?.(e);
        }}
        {...props}
      >
        <fieldset
          disabled={busy}
          className={cn(
            "m-0 grid min-w-0 gap-[var(--weir-gap-9)] border-0 p-0",
            className,
          )}
        >
          {children}
        </fieldset>
      </form>
    </FormContext.Provider>
  );
}

// 表单内的多列行：默认窄屏单列，mobileCols=2 时窄屏两列；sm 起两列 / 三列。替代各页手写的 grid gap-* sm:grid-cols-*。
function FormGrid({
  cols = 2,
  mobileCols = 1,
  className,
  ...props
}: ComponentProps<"div"> & { cols?: 2 | 3; mobileCols?: 1 | 2 }) {
  return (
    <div
      data-slot="form-grid"
      className={cn(
        "grid min-w-0 gap-x-[var(--weir-space-3)] gap-y-[var(--weir-gap-9)]",
        mobileCols === 2 ? "grid-cols-2" : undefined,
        cols === 2 ? "sm:grid-cols-2" : "sm:grid-cols-2 lg:grid-cols-3",
        className,
      )}
      {...props}
    />
  );
}

// 表单内的分区（稿子 DForm 的分区小标题 + 分组内容）：长弹窗按业务拆成 2–3 段，替代从头堆到底或老式 <fieldset><legend> 线框。
function FormSection({
  title,
  description,
  actions,
  className,
  children,
  ...props
}: Omit<ComponentProps<"div">, "title"> & {
  title?: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div
      data-slot="form-section"
      className={cn(
        "grid min-w-0 gap-[var(--weir-gap-9)]",
        "not-first:border-t not-first:border-[var(--weir-line-soft)] not-first:pt-[var(--weir-space-3)]",
        className,
      )}
      {...props}
    >
      {(title != null || actions != null) && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            {title != null && (
              <div className="text-fine font-semibold tracking-[0.05em] text-[var(--weir-ink-3)]">
                {title}
              </div>
            )}
            {description != null && (
              <div className="mt-[var(--weir-gap-3)] text-meta text-[var(--weir-ink-3)]">
                {description}
              </div>
            )}
          </div>
          {actions}
        </div>
      )}
      {children}
    </div>
  );
}

export { Form, FormGrid, FormSection, FormBoundary, useFormContext };

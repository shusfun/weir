// 来源 codedthemes/uiable button；按设计稿改为：墨色胶囊主键、卡片底描边次键、透明键，按下缩到 0.97 并叠填充色（.weir-key），松手弹簧回弹。
import type { ComponentProps, ReactNode } from "react";
import { Button as ButtonPrimitive } from "@base-ui/react/button";
import { cva, type VariantProps } from "class-variance-authority";
import { LoaderCircle } from "lucide-react";
import { cn } from "cn";
import { Tooltip } from "./tooltip";
import { useFormContext } from "./form";

// 文字与图标按钮共用尺寸档位：默认 33、小号 29，触屏至少 45。尺寸与内边距统一由公共样式决定。
const buttonVariants = cva(
  "weir-key weir-button group/button inline-flex shrink-0 items-center justify-center rounded-[var(--weir-radius)] font-medium whitespace-nowrap select-none disabled:pointer-events-none disabled:opacity-50 aria-invalid:border-destructive [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-[var(--weir-button-icon)]",
  {
    variants: {
      variant: {
        // 主按钮：墨色胶囊加投影（稿子 .v-btn.p），一个区域最多一个；禁用态退为凹面细描边，权重低于可用次按钮
        default: [
          "weir-key-solid border border-transparent bg-[var(--weir-pill)] text-[var(--weir-pill-ink)]",
          "font-semibold shadow-[var(--weir-shadow-pill)] hover:opacity-90",
          "disabled:opacity-100 disabled:border-[var(--weir-disabled-line)]",
          "disabled:bg-[var(--weir-disabled-bg)] disabled:text-[var(--weir-disabled-ink)] disabled:shadow-none",
        ].join(" "),
        // 次要按钮：卡片底、细描边、顶部高光（稿子 .v-btn）
        outline: "border border-[var(--weir-line)] bg-[var(--weir-panel)] text-[var(--weir-ink)] font-semibold shadow-[var(--weir-highlight)] hover:bg-[var(--weir-raised)]",
        // 选中态：分段控件同款白色滑块
        secondary: "is-pressed text-[var(--weir-ink)]",
        ghost: "weir-key-ghost text-[var(--weir-ink-2)] hover:text-[var(--weir-ink)]",
        // 危险操作：红色描边、透明底（稿子 .v-btn.d）
        destructive: "border border-[var(--weir-bad)] bg-transparent text-[var(--weir-bad-ink)] font-semibold hover:bg-[var(--weir-bad-soft)]",
        // 文字链接：按下变淡（iOS 的 plain 按钮），不缩放、不叠填充
        link: "weir-key-link text-[var(--weir-accent-text)] underline-offset-4 hover:underline",
      },
      size: {
        default: "weir-button-default",
        xs: "weir-button-xs weir-hit",
        sm: "weir-button-sm weir-hit",
        lg: "weir-button-lg rounded-[var(--weir-radius-17)] font-semibold",
        icon: "weir-button-default weir-button-icon",
        "icon-xs": "weir-button-xs weir-button-icon weir-hit",
        "icon-sm": "weir-button-sm weir-button-icon weir-hit",
        "icon-lg": "weir-button-lg weir-button-icon",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
);

// busy：请求进行中，按钮禁用并把文字换成 busyText（默认「正在处理…」）。
// 非忙碌态仅通过伪元素占位保留 busyText 宽度，不把 busyText 写入 DOM textContent 或无障碍树；
// 只有图标的按钮（size 为 icon*）原位换成装饰性转圈，并把按钮自身的 aria-label 切为 busyText。
function Button({
  className,
  variant = "default",
  size = "default",
  nativeButton,
  busy,
  busyText = "正在处理…",
  disabled,
  children,
  "aria-label": ariaLabel,
  ...props
}: ButtonPrimitive.Props & VariantProps<typeof buttonVariants> & { busy?: boolean; busyText?: string }) {
  const form = useFormContext();
  const iconOnly = typeof size === "string" && size.startsWith("icon");
  const isBusy = Boolean(busy);
  const label =
    busy === undefined ? children : iconOnly ? (
      <span className="grid place-items-center [&>*]:col-start-1 [&>*]:row-start-1">
        <span className="weir-button-layer" data-active={!isBusy} aria-hidden={isBusy || undefined}>{children}</span>
        <span className="weir-button-layer" data-active={isBusy} aria-hidden={!isBusy || undefined}>
          <LoaderCircle className="animate-spin motion-reduce:animate-none" aria-hidden="true" />
        </span>
      </span>
    ) : (
      <span className="grid items-center justify-items-center gap-[inherit] [&>*]:col-start-1 [&>*]:row-start-1">
        <span className="weir-button-layer" data-active={!isBusy} aria-hidden={isBusy || undefined}>{children}</span>
        {isBusy ? (
          <span className="weir-button-layer" data-active="true">{busyText}</span>
        ) : (
          <span className="weir-button-busy-sizer" data-busy-text={busyText} aria-hidden="true" />
        )}
      </span>
    );
  const effectiveAriaLabel = iconOnly && isBusy ? busyText : ariaLabel;
  const button = (
    <ButtonPrimitive
      data-slot="button"
      data-variant={variant}
      data-size={size}
      className={cn(buttonVariants({ variant, size, className }))}
      // 以链接等非 <button> 元素渲染时（render={<Link/>}）告知 Base UI，避免丢失按钮语义的警告
      nativeButton={nativeButton ?? !props.render}
      disabled={disabled || isBusy || (props.type === "submit" && form?.busy)}
      aria-busy={isBusy || undefined}
      aria-label={effectiveAriaLabel}
      {...props}
      form={props.form ?? (props.type === "submit" ? form?.id : undefined)}
    >
      {label}
    </ButtonPrimitive>
  );
  return iconOnly && props.title ? <Tooltip content={props.title} side="bottom">{button}</Tooltip> : button;
}

type ButtonGroupProps = ComponentProps<"div"> & {
  orientation?: "horizontal" | "vertical";
  attached?: boolean;
  children: ReactNode;
};

// 按钮组：把同一语境的一组次要/工具按钮收拢并对齐，支持贴合描边（attached）或间距排布。
function ButtonGroup({
  orientation = "horizontal",
  attached = true,
  className,
  children,
  ...props
}: ButtonGroupProps) {
  return (
    <div
      role="group"
      data-slot="button-group"
      data-orientation={orientation}
      data-attached={attached ? "true" : undefined}
      className={cn("weir-button-group", !attached && "gap-[var(--weir-gap-5)]", className)}
      {...props}
    >
      {children}
    </div>
  );
}

export { Button, ButtonGroup, buttonVariants };
export type { ButtonGroupProps };

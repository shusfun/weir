// Weir 浮层：菜单、气泡、提示、侧边面板。浮层从按压处/触发处按轻快弹簧放大并淡入，退场只淡出；
// 仅 full 档叠加克制磨砂层次，balanced / lite 档保持实底，lite 档只淡入不缩放。
import { Menu as MenuPrimitive } from "@base-ui/react/menu";
import { Popover as PopoverPrimitive } from "@base-ui/react/popover";
import { Tooltip, TooltipProvider } from "./tooltip";
import { Dialog as DialogPrimitive } from "@base-ui/react/dialog";
import { cn } from "cn";
import { CheckIcon, XIcon } from "lucide-react";
import { OverlayBody, ActionGroup } from "./overlay-layout";
import { Button } from "./button";
import { originFor, pressOrigin } from "./press-origin";
import { useMotionTier } from "./motion-tier";
import { useId, useLayoutEffect, useState, type ComponentProps, type CSSProperties, type ReactNode } from "react";
import { OverlayOpenContext, dialogLayerZIndex, useDialogStackState, useOverlayOpenState } from "./overlay-stack";

const floating =
  "weir-overlay-glass z-[var(--weir-z-floating)] min-w-44 rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-popover p-1 text-popover-foreground shadow-[0_8px_28px_-6px_var(--weir-shade-strong)] outline-none [transition:opacity_var(--weir-mid)_var(--weir-ease),scale_var(--weir-spring-dur)_var(--weir-spring)] origin-(--transform-origin) data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 data-[ending-style]:[transition-duration:var(--weir-fast)]";

function usePopupOrigin(popup: HTMLElement | null) {
  const tier = useMotionTier();
  useLayoutEffect(() => {
    const p = pressOrigin();
    if (!popup || !p || tier === "lite") return;
    popup.style.transformOrigin = originFor(popup, p);
  }, [popup, tier]);
  return tier;
}

const Menu = MenuPrimitive.Root;
const MenuTrigger = MenuPrimitive.Trigger;
const MenuGroup = MenuPrimitive.Group;
const MenuRadioGroup = MenuPrimitive.RadioGroup;

function MenuContent({
  className,
  side = "bottom",
  align = "end",
  sideOffset = 6,
  ...props
}: MenuPrimitive.Popup.Props & { side?: "top" | "bottom" | "left" | "right"; align?: "start" | "center" | "end"; sideOffset?: number }) {
  const [popup, setPopup] = useState<HTMLElement | null>(null);
  const tier = usePopupOrigin(popup);
  return (
    <MenuPrimitive.Portal>
      <MenuPrimitive.Positioner side={side} align={align} sideOffset={sideOffset} className="z-[var(--weir-z-floating)]">
        <MenuPrimitive.Popup
          ref={setPopup}
          data-slot="menu-content"
          className={cn(floating, tier === "lite" && "data-[starting-style]:scale-100", className)}
          {...props}
        />
      </MenuPrimitive.Positioner>
    </MenuPrimitive.Portal>
  );
}

const menuItemClass =
  "weir-press-fill flex min-h-8 cursor-default items-center gap-2 rounded-[var(--weir-radius-sm)] px-3 text-body outline-none select-none touch:min-h-11 data-[highlighted]:bg-[var(--weir-fill-3)] active:bg-[var(--weir-fill-2)] data-[highlighted]:active:bg-[var(--weir-fill-2)] data-disabled:opacity-50 [&_svg]:size-4 [&_svg]:text-[var(--weir-ink-3)]";

function MenuItem({ className, ...props }: MenuPrimitive.Item.Props) {
  return <MenuPrimitive.Item data-slot="menu-item" className={cn(menuItemClass, className)} {...props} />;
}

function MenuCheckboxItem({ className, children, ...props }: MenuPrimitive.CheckboxItem.Props) {
  return (
    <MenuPrimitive.CheckboxItem data-slot="menu-checkbox-item" className={cn(menuItemClass, "justify-between", className)} {...props}>
      <span className="flex min-w-0 flex-1 items-center gap-2">{children}</span>
      <MenuPrimitive.CheckboxItemIndicator className="inline-flex size-4 shrink-0 items-center justify-center text-[var(--weir-accent-text)]">
        <CheckIcon className="!text-[var(--weir-accent-text)]" />
      </MenuPrimitive.CheckboxItemIndicator>
    </MenuPrimitive.CheckboxItem>
  );
}

function MenuRadioItem({ className, children, ...props }: MenuPrimitive.RadioItem.Props) {
  return (
    <MenuPrimitive.RadioItem data-slot="menu-radio-item" className={cn(menuItemClass, "justify-between", className)} {...props}>
      <span className="flex min-w-0 flex-1 items-center gap-2">{children}</span>
      <MenuPrimitive.RadioItemIndicator className="inline-flex size-4 shrink-0 items-center justify-center text-[var(--weir-accent-text)]">
        <CheckIcon className="!text-[var(--weir-accent-text)]" />
      </MenuPrimitive.RadioItemIndicator>
    </MenuPrimitive.RadioItem>
  );
}

function MenuLabel({ className, children }: { className?: string; children: ReactNode }) {
  return <div className={cn("weir-engraved px-3 pt-2 pb-1", className)}>{children}</div>;
}

function MenuSeparator({ className }: { className?: string }) {
  return <MenuPrimitive.Separator className={cn("mx-2 my-1 h-px bg-[var(--weir-line-soft)]", className)} />;
}

function MenuShortcut({ className, ...props }: ComponentProps<"span">) {
  return <span className={cn("ml-auto font-mono text-fine text-[var(--weir-ink-3)]", className)} {...props} />;
}

const Popover = PopoverPrimitive.Root;
const PopoverTrigger = PopoverPrimitive.Trigger;
const PopoverClose = PopoverPrimitive.Close;

function PopoverContent({
  className,
  positionerClassName,
  side = "bottom",
  align = "end",
  sideOffset = 8,
  collisionPadding,
  ...props
}: PopoverPrimitive.Popup.Props & {
  side?: "top" | "bottom" | "left" | "right";
  align?: "start" | "center" | "end";
  sideOffset?: number;
  collisionPadding?: number;
  positionerClassName?: string;
}) {
  const [popup, setPopup] = useState<HTMLElement | null>(null);
  const tier = usePopupOrigin(popup);
  return (
    <PopoverPrimitive.Portal>
      <PopoverPrimitive.Positioner
        side={side}
        align={align}
        sideOffset={sideOffset}
        collisionPadding={collisionPadding}
        className={cn("z-[var(--weir-z-floating)]", positionerClassName)}
      >
        <PopoverPrimitive.Popup
          ref={setPopup}
          data-slot="popover-content"
          className={cn(floating, "w-80 p-0", tier === "lite" && "data-[starting-style]:scale-100", className)}
          {...props}
        />
      </PopoverPrimitive.Positioner>
    </PopoverPrimitive.Portal>
  );
}

function PopoverHeader({ className, ...props }: ComponentProps<"div">) {
  return <div data-slot="popover-header" className={cn("flex flex-col gap-1 border-b border-[var(--weir-line-soft)] px-4 py-3", className)} {...props} />;
}

function PopoverTitle({ className, ...props }: PopoverPrimitive.Title.Props) {
  return <PopoverPrimitive.Title data-slot="popover-title" className={cn("text-body font-semibold text-[var(--weir-ink)]", className)} {...props} />;
}

function PopoverDescription({ className, ...props }: PopoverPrimitive.Description.Props) {
  return <PopoverPrimitive.Description data-slot="popover-description" className={cn("text-meta text-[var(--weir-ink-3)]", className)} {...props} />;
}

// 侧边面板：移动导航与宽编辑面板。只位移 transform，按轻快弹簧滑入，不改变尺寸。
function Sheet({ open, defaultOpen, onOpenChange, ...props }: DialogPrimitive.Root.Props) {
  const { isOpen, handleOpenChange } = useOverlayOpenState(open, defaultOpen, onOpenChange);
  return (
    <OverlayOpenContext.Provider value={isOpen}>
      <DialogPrimitive.Root
        data-slot="sheet"
        open={open}
        defaultOpen={defaultOpen}
        onOpenChange={handleOpenChange}
        {...props}
      />
    </OverlayOpenContext.Provider>
  );
}
const SheetClose = DialogPrimitive.Close;

type SheetContentProps = {
  side?: "left" | "right";
  title: ReactNode;
  description?: ReactNode;
  className?: string;
  // 自定义关闭键（如与触发键同位的 MenuToggle）；传入后不再渲染右上角的默认关闭键
  close?: ReactNode;
  // 关闭后焦点落点：触发键不是 Sheet 的 Trigger（如在顶栏里单独控制 open）时传入它的 ref
  finalFocus?: DialogPrimitive.Popup.Props["finalFocus"];
  children: ReactNode;
  footer?: ReactNode;
};

function SheetLayer({
  id,
  side = "left",
  title,
  description,
  className,
  close,
  finalFocus,
  footer,
  children,
}: SheetContentProps & { id: string }) {
  const { depth, covered } = useDialogStackState(id);
  const zIndex = dialogLayerZIndex("page", depth);
  const layerStyle = { "--weir-dialog-depth": depth, zIndex } as CSSProperties;
  return (
    <>
      <DialogPrimitive.Backdrop
        data-depth={depth}
        style={layerStyle}
        className="fixed inset-0 z-[var(--weir-z-dialog)] bg-[var(--weir-scrim)] transition-opacity duration-[var(--weir-mid)] data-[starting-style]:opacity-0 data-[ending-style]:opacity-0"
      />
      <DialogPrimitive.Popup
        data-slot="sheet-content"
        data-tour="dialog"
        data-depth={depth}
        data-covered={covered ? "true" : undefined}
        style={layerStyle}
        finalFocus={finalFocus}
        data-side={side}
        className={cn(
          "weir-sheet fixed inset-y-0 z-[var(--weir-z-dialog)] flex w-[min(var(--weir-dialog-sm),var(--weir-sheet-width))] flex-col gap-[var(--weir-space-4)] overflow-hidden border-[var(--weir-line-soft)] bg-[var(--weir-panel)] p-[var(--weir-dialog-padding)] text-body text-card-foreground shadow-[0_0_30px_-10px_var(--weir-shade-strong)] outline-none transition-transform duration-[var(--weir-spring-dur)] ease-[var(--weir-spring)] data-[ending-style]:duration-[var(--weir-slow)] data-[ending-style]:ease-[var(--weir-ease-in)] data-[side=left]:left-0 data-[side=left]:border-r data-[side=right]:right-0 data-[side=right]:border-l data-[side=left]:data-[starting-style]:-translate-x-full data-[side=left]:data-[ending-style]:-translate-x-full data-[side=right]:data-[starting-style]:translate-x-full data-[side=right]:data-[ending-style]:translate-x-full",
          className,
        )}
      >
        <div data-slot="sheet-header" className="flex shrink-0 items-start justify-between gap-[var(--weir-space-3)]">
          <div className="min-w-0">
            <DialogPrimitive.Title className="text-dialog font-semibold">{title}</DialogPrimitive.Title>
            {description && (
              <DialogPrimitive.Description className="mt-1 text-meta text-[var(--weir-ink-3)]">{description}</DialogPrimitive.Description>
            )}
          </div>
          {close ?? (
            <DialogPrimitive.Close
              aria-label="关闭"
              render={<Button variant="ghost" size="icon-sm" className="shrink-0" />}
            >
              <XIcon />
            </DialogPrimitive.Close>
          )}
        </div>
        <OverlayBody className="flex-1">{children}</OverlayBody>
        {footer && <ActionGroup align="end" className="weir-overlay-footer">{footer}</ActionGroup>}
      </DialogPrimitive.Popup>
    </>
  );
}

function SheetContent(props: SheetContentProps) {
  const generatedId = useId();
  return (
    <DialogPrimitive.Portal>
      <SheetLayer id={generatedId} {...props} />
    </DialogPrimitive.Portal>
  );
}

export {
  Menu, MenuTrigger, MenuContent, MenuGroup, MenuItem, MenuCheckboxItem, MenuRadioGroup, MenuRadioItem, MenuLabel, MenuSeparator, MenuShortcut,
  Popover, PopoverTrigger, PopoverContent, PopoverHeader, PopoverTitle, PopoverDescription, PopoverClose,
  TooltipProvider, Tooltip,
  Sheet, SheetContent, SheetClose,
};

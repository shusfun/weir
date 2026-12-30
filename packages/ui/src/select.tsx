"use client";

import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type RefObject,
} from "react";

// third-party
import { Select as SelectPrimitive } from "@base-ui/react/select";
import { cn } from "cn";
import { ScrollArea } from "./scroll-area";
import { originFor, pressOrigin } from "./press-origin";
import { useMotionTier } from "./motion-tier";
import { useSheetCover } from "./overlay-stack";

// assets
import { CheckIcon, ChevronDownIcon, ChevronUpIcon } from "lucide-react";

// 与 Tailwind max-sm 及底部抽屉/弹窗布局切换断点对齐（640px 以下为窄屏抽屉）
const NARROW_SHEET_MEDIA = "(max-width: 639.98px)";

const SelectAnchorContext = createContext<RefObject<HTMLElement | null> | null>(null);
const SelectOpenContext = createContext(false);

function measureFieldLabelClearance(trigger: HTMLElement | null): number {
  if (!trigger) return 0;
  const field = trigger.closest('[data-slot="field"]');
  if (!field) return 0;
  const label = field.querySelector<HTMLElement>('label, [data-slot="field-label"]');
  if (!label) return 0;
  const labelRect = label.getBoundingClientRect();
  const triggerRect = trigger.getBoundingClientRect();
  if (labelRect.height <= 0 || labelRect.bottom > triggerRect.top + 1) return 0;
  return Math.max(0, Math.ceil(triggerRect.top - labelRect.top));
}

function resolveSelectSideOffset(baseOffset: number, side: string, labelClearance: number): number {
  return side === "top" && labelClearance > 0 ? baseOffset + labelClearance : baseOffset;
}

type SelectSide = SelectPrimitive.Positioner.Props["side"];
type SelectCollisionAvoidance = SelectPrimitive.Positioner.Props["collisionAvoidance"];

// 窄屏统一改为底部面板且禁用向上翻转，避免下拉浮层盖住触发器上方的切换栏与单选卡。
function resolveSelectPlacement(
  side: SelectSide,
  collisionAvoidance: SelectCollisionAvoidance,
  alignItemWithTrigger: boolean,
  isNarrow: boolean,
) {
  if (isNarrow) {
    return {
      sheet: true,
      side: "bottom" as const,
      alignItemWithTrigger: false,
      collisionAvoidance: { side: "none" as const, align: "shift" as const, fallbackAxisSide: "none" as const },
    };
  }
  return { sheet: false, side, alignItemWithTrigger, collisionAvoidance };
}

function readNarrowSheetMatch(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia(NARROW_SHEET_MEDIA).matches;
}

function useNarrowSelect(): boolean {
  const [isNarrow, setIsNarrow] = useState(readNarrowSheetMatch);
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia(NARROW_SHEET_MEDIA);
    const sync = () => setIsNarrow(mq.matches);
    sync();
    if (typeof mq.addEventListener === "function") {
      mq.addEventListener("change", sync);
      return () => mq.removeEventListener("change", sync);
    }
    mq.addListener?.(sync);
    return () => mq.removeListener?.(sync);
  }, []);
  return isNarrow;
}

function Select<Value, Multiple extends boolean | undefined = false>({
  open: openProp,
  defaultOpen = false,
  onOpenChange,
  ...props
}: SelectPrimitive.Root.Props<Value, Multiple>) {
  const triggerRef = useRef<HTMLElement | null>(null);
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen);
  const isOpen = openProp !== undefined ? openProp : uncontrolledOpen;
  const handleOpenChange: SelectPrimitive.Root.Props<Value, Multiple>["onOpenChange"] = (
    nextOpen,
    eventDetails,
  ) => {
    onOpenChange?.(nextOpen, eventDetails);
    if (eventDetails.isCanceled) return;
    if (openProp === undefined) setUncontrolledOpen(nextOpen);
  };
  return (
    <SelectAnchorContext.Provider value={triggerRef}>
      <SelectOpenContext.Provider value={isOpen}>
        <SelectPrimitive.Root
          {...props}
          open={openProp}
          defaultOpen={defaultOpen}
          onOpenChange={handleOpenChange}
        />
      </SelectOpenContext.Provider>
    </SelectAnchorContext.Provider>
  );
}

function SelectGroup({ className, ...props }: SelectPrimitive.Group.Props) {
  return (
    <SelectPrimitive.Group
      data-slot="select-group"
      className={cn("scroll-my-1 p-1", className)}
      {...props}
    />
  );
}

function SelectValue({ className, ...props }: SelectPrimitive.Value.Props) {
  return (
    <SelectPrimitive.Value
      data-slot="select-value"
      className={cn("block min-w-0 flex-1 truncate text-left", className)}
      {...props}
    />
  );
}

function SelectTrigger({
  className,
  size = "default",
  ref,
  children,
  ...props
}: SelectPrimitive.Trigger.Props & {
  size?: "sm" | "default";
}) {
  const anchorRef = useContext(SelectAnchorContext);
  const setRefs = (el: HTMLButtonElement | null) => {
    if (anchorRef) anchorRef.current = el;
    if (typeof ref === "function") ref(el);
    else if (ref) (ref as { current: HTMLButtonElement | null }).current = el;
  };
  return (
    <SelectPrimitive.Trigger
      ref={setRefs}
      data-slot="select-trigger"
      data-size={size}
      className={cn(
        // 在 Field 内默认撑满一行；工具栏等独立场景保持内容宽度
        // 与输入框同高（桌面 32、触屏 44）、同样白底细边框；按下与展开中都叠一层填充（.weir-key）
        "weir-key weir-input flex h-8 w-fit min-w-0 items-center justify-between gap-2 rounded-[var(--weir-radius)] px-3 text-control whitespace-nowrap text-[var(--weir-ink)] select-none touch:h-11 in-data-[slot=field]:w-full disabled:pointer-events-none disabled:opacity-50 aria-invalid:border-destructive data-placeholder:text-[var(--weir-ink-3)] data-[size=sm]:h-7 touch:data-[size=sm]:h-11 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
      {...props}
    >
      {children}
      <SelectPrimitive.Icon
        render={
          <ChevronDownIcon className="pointer-events-none size-4 text-[var(--weir-ink-3)]" />
        }
      />
    </SelectPrimitive.Trigger>
  );
}

function SelectContent({
  className,
  children,
  side = "bottom",
  sideOffset = 4,
  align = "center",
  alignOffset = 0,
  alignItemWithTrigger = true,
  collisionAvoidance = { side: "flip", align: "shift", fallbackAxisSide: "none" },
  ...props
}: SelectPrimitive.Popup.Props &
  Pick<
    SelectPrimitive.Positioner.Props,
    "align" | "alignOffset" | "side" | "sideOffset" | "alignItemWithTrigger" | "collisionAvoidance"
  >) {
  const tier = useMotionTier();
  const isNarrow = useNarrowSelect();
  const isOpen = useContext(SelectOpenContext);
  const anchorRef = useContext(SelectAnchorContext);
  const [popup, setPopup] = useState<HTMLElement | null>(null);
  const placement = resolveSelectPlacement(side, collisionAvoidance, alignItemWithTrigger, isNarrow);
  // Base UI 会在触发器聚焦后将 forceMount 置为 true 并保持 Portal 挂载，
  // 必须绑定真实开合状态而非 Portal 挂载态，避免关闭态或退场态隐藏下层抽屉拖拽柄。
  useSheetCover(placement.sheet && isOpen);
  useLayoutEffect(() => {
    const p = pressOrigin();
    if (!popup || !p || tier === "lite" || placement.sheet) return;
    popup.style.transformOrigin = originFor(popup, p);
  }, [popup, tier, placement.sheet]);
  const resolvedSideOffset: SelectPrimitive.Positioner.Props["sideOffset"] = (data) => {
    const base = typeof sideOffset === "function" ? sideOffset(data) : sideOffset;
    const clearance = measureFieldLabelClearance(anchorRef?.current ?? null);
    return resolveSelectSideOffset(base, data.side, clearance);
  };
  const sheetPositionerStyle: CSSProperties | undefined = placement.sheet
    ? {
        position: "fixed",
        top: "auto",
        right: 0,
        bottom: 0,
        left: 0,
        transform: "none",
        width: "100%",
        maxWidth: "none",
      }
    : undefined;
  return (
    <SelectPrimitive.Portal>
      {placement.sheet && (
        <SelectPrimitive.Backdrop
          data-slot="select-backdrop"
          className={cn(
            "fixed inset-0 z-[var(--weir-z-floating)] bg-[var(--weir-scrim)]",
            "transition-opacity duration-[var(--weir-mid)]",
            "data-[starting-style]:opacity-0 data-[ending-style]:opacity-0",
          )}
        />
      )}
      <SelectPrimitive.Positioner
        data-sheet={placement.sheet ? "true" : undefined}
        side={placement.side}
        sideOffset={placement.sheet ? 0 : resolvedSideOffset}
        align={placement.sheet ? "center" : align}
        alignOffset={placement.sheet ? 0 : alignOffset}
        alignItemWithTrigger={placement.alignItemWithTrigger}
        collisionAvoidance={placement.collisionAvoidance}
        style={sheetPositionerStyle}
        className="isolate z-[var(--weir-z-floating)]"
      >
        <SelectPrimitive.Popup
          ref={setPopup}
          data-slot="select-content"
          data-sheet={placement.sheet ? "true" : undefined}
          data-align-trigger={placement.alignItemWithTrigger}
          className={cn(
            // 弹出：按压点源点感知，按轻快弹簧放大并淡入，full 档带克制磨砂，lite 档只淡入不缩放
            "weir-overlay-glass relative isolate z-[var(--weir-z-floating)] flex flex-col overflow-hidden border bg-popover",
            "text-popover-foreground shadow-[0_8px_28px_-6px_var(--weir-shade-strong)]",
            "border-[var(--weir-line-soft)] data-[ending-style]:opacity-0 data-[ending-style]:[transition-duration:var(--weir-fast)]",
            placement.sheet
              ? cn(
                  "weir-select-sheet w-full max-w-none min-w-0 rounded-t-[var(--weir-radius-sheet)] rounded-b-none",
                  "border-x-0 border-b-0 px-[var(--weir-space-2)] pt-[var(--weir-space-2)] pb-[calc(var(--weir-space-5)+env(safe-area-inset-bottom,0px))]",
                  "[transition:translate_var(--weir-spring-dur)_var(--weir-spring),opacity_var(--weir-fast)_var(--weir-ease)]",
                  "data-[starting-style]:translate-y-full data-[ending-style]:translate-y-full",
                )
              : cn(
                  "max-h-(--available-height) w-(--anchor-width) min-w-36 origin-(--transform-origin)",
                  "rounded-[var(--weir-radius-card)] p-1",
                  "[transition:opacity_var(--weir-mid)_var(--weir-ease),scale_var(--weir-spring-dur)_var(--weir-spring)]",
                  "data-[starting-style]:scale-95 data-[starting-style]:opacity-0",
                  tier === "lite" && "data-[starting-style]:scale-100",
                ),
            className,
          )}
          {...props}
        >
          {placement.sheet && (
            <div aria-hidden data-slot="select-handle" className="weir-sheet-handle mb-[var(--weir-space-1)] shrink-0" />
          )}
          <SelectScrollUpButton />
          {/* 列表本身就是滚动元素（Base UI 据它对齐选中项、显示滚动箭头），外面套覆盖式滚动条 */}
          <ScrollArea className="min-h-0 flex-auto" viewportRender={<SelectPrimitive.List />} contentRender={false}>
            {children}
          </ScrollArea>
          <SelectScrollDownButton />
        </SelectPrimitive.Popup>
      </SelectPrimitive.Positioner>
    </SelectPrimitive.Portal>
  );
}

function SelectLabel({
  className,
  ...props
}: SelectPrimitive.GroupLabel.Props) {
  return (
    <SelectPrimitive.GroupLabel
      data-slot="select-label"
      className={cn("px-3 py-1 text-meta text-[var(--weir-ink-3)]", className)}
      {...props}
    />
  );
}

function SelectItem({
  className,
  children,
  ...props
}: SelectPrimitive.Item.Props) {
  return (
    <SelectPrimitive.Item
      data-slot="select-item"
      className={cn(
        // 行高桌面 32、触屏 44；高亮（悬停 / 方向键）与选中态使用可辨语义底色，按下再深一档；选中项独立右列打勾不挤占标题
        "weir-press-fill relative flex min-h-8 w-full cursor-default items-center gap-2 rounded-[var(--weir-radius-sm)]",
        "py-1 px-3 text-body outline-hidden select-none touch:min-h-11",
        "data-[highlighted]:bg-[var(--weir-fill-2)] active:bg-[var(--weir-fill)]",
        "data-[highlighted]:active:bg-[var(--weir-fill)]",
        "data-[selected]:bg-[var(--weir-accent-soft)] data-[selected]:font-semibold",
        "data-[selected]:data-[highlighted]:bg-[var(--weir-accent-soft-hi)]",
        "data-disabled:pointer-events-none data-disabled:opacity-50",
        "[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
      {...props}
    >
      <SelectPrimitive.ItemText className="flex min-w-0 flex-1 gap-2 whitespace-normal break-words">
        {children}
      </SelectPrimitive.ItemText>
      <span
        aria-hidden
        data-slot="select-item-indicator-slot"
        className="pointer-events-none flex size-4 shrink-0 items-center justify-center self-center text-[var(--weir-accent-text)]"
      >
        <SelectPrimitive.ItemIndicator className="flex size-4 items-center justify-center">
          <CheckIcon className="pointer-events-none" />
        </SelectPrimitive.ItemIndicator>
      </span>
    </SelectPrimitive.Item>
  );
}

function SelectSeparator({
  className,
  ...props
}: SelectPrimitive.Separator.Props) {
  return (
    <SelectPrimitive.Separator
      data-slot="select-separator"
      className={cn("pointer-events-none mx-2 my-1 h-px bg-[var(--weir-line-soft)]", className)}
      {...props}
    />
  );
}

function SelectScrollUpButton({
  className,
  style,
  ...props
}: ComponentProps<typeof SelectPrimitive.ScrollUpArrow>) {
  return (
    <SelectPrimitive.ScrollUpArrow
      data-slot="select-scroll-up-button"
      style={{ position: "static", ...style }}
      className={cn(
        "z-10 flex w-full shrink-0 cursor-default items-center justify-center bg-popover py-1 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
      {...props}
    >
      <ChevronUpIcon />
    </SelectPrimitive.ScrollUpArrow>
  );
}

function SelectScrollDownButton({
  className,
  style,
  ...props
}: ComponentProps<typeof SelectPrimitive.ScrollDownArrow>) {
  return (
    <SelectPrimitive.ScrollDownArrow
      data-slot="select-scroll-down-button"
      style={{ position: "static", ...style }}
      className={cn(
        "z-10 flex w-full shrink-0 cursor-default items-center justify-center bg-popover py-1 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
      {...props}
    >
      <ChevronDownIcon />
    </SelectPrimitive.ScrollDownArrow>
  );
}

export {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectScrollDownButton,
  SelectScrollUpButton,
  SelectSeparator,
  SelectTrigger,
  SelectValue,
  measureFieldLabelClearance,
  resolveSelectPlacement,
  resolveSelectSideOffset,
};

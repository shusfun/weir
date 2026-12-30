"use client";

// 可搜索、可手填自定义值的组合输入框（基于 @base-ui/react/autocomplete）。
// 浮层外观、层级（--weir-z-floating）与动效和 Select 保持一致；输入框外观与 Input/InputGroup 一致。
// 浮层关着时 Esc 不清空输入（Base UI 默认会清），交给外层弹窗处理。
import { useLayoutEffect, useMemo, useRef, useState, type JSX, type ReactNode } from "react";

// third-party
import { Autocomplete as AutocompletePrimitive } from "@base-ui/react/autocomplete";
import { cn } from "cn";
import { CheckIcon, ChevronDownIcon } from "lucide-react";

import { useMotionTier } from "./motion-tier";
import { originFor, pressOrigin } from "./press-origin";
import { ScrollArea } from "./scroll-area";
import {
  COMBOBOX_BOTTOM_SIDE_OFFSET,
  COMBOBOX_TOP_SIDE_OFFSET,
  measureFieldLabelClearance,
  measureFieldMessageClearance,
  resolveComboboxCollisionPadding,
  resolveComboboxSideOffset,
} from "./combobox-placement";

export interface ComboboxOption {
  value: string;
  label?: string;
  hint?: string;
}

export interface ComboboxProps {
  value: string;
  onValueChange: (value: string) => void;
  options: readonly ComboboxOption[];
  id?: string;
  name?: string;
  placeholder?: string;
  disabled?: boolean;
  required?: boolean;
  "aria-label"?: string;
  "aria-invalid"?: boolean;
  "aria-describedby"?: string;
  loading?: boolean;
  emptyText?: ReactNode;
  className?: string;
  endAdornment?: ReactNode;
}

const DEFAULT_EMPTY_TEXT = "没有匹配项，可直接使用输入的值";

function filterComboboxOptions(
  options: readonly ComboboxOption[],
  query: string,
): readonly ComboboxOption[] {
  const q = query.trim().toLowerCase();
  if (!q) return options;
  if (options.some((opt) => opt.value.toLowerCase() === q || opt.label?.toLowerCase() === q)) {
    return options;
  }
  return options.filter(
    (opt) =>
      opt.value.toLowerCase().includes(q) ||
      (opt.label?.toLowerCase().includes(q) ?? false),
  );
}

function optionToValue(item: ComboboxOption | string | null | undefined): string {
  if (typeof item === "string") return item;
  return item?.value ?? "";
}

export function Combobox({
  value,
  onValueChange,
  options,
  id,
  name,
  placeholder,
  disabled = false,
  required,
  "aria-label": ariaLabel,
  "aria-invalid": ariaInvalid,
  "aria-describedby": ariaDescribedBy,
  loading = false,
  emptyText = DEFAULT_EMPTY_TEXT,
  className,
  endAdornment,
}: ComboboxProps): JSX.Element {
  const tier = useMotionTier();
  const anchorRef = useRef<HTMLDivElement | null>(null);
  const [popup, setPopup] = useState<HTMLElement | null>(null);
  const [open, setOpen] = useState(false);

  const filtered = useMemo(
    () => filterComboboxOptions(options, value),
    [options, value],
  );
  // 选项列表非空但输入非空且无匹配（非 loading）时抑制空提示浮层，避免压住下方字段；列表整体为空时照常展示 emptyText。
  const suppressEmptyPopup = !loading && value.trim().length > 0 && options.length > 0 && filtered.length === 0;
  const effectiveOpen = open && !suppressEmptyPopup;

  useLayoutEffect(() => {
    const p = pressOrigin();
    if (!popup || !p || tier === "lite") return;
    popup.style.transformOrigin = originFor(popup, p);
  }, [popup, tier]);

  const wrapperClass = cn(
    "weir-input group/combobox relative flex h-8 w-full min-w-0 items-center touch:h-11",
    "has-disabled:cursor-not-allowed has-disabled:bg-[var(--weir-fill-4)] has-disabled:opacity-55",
    "has-[[data-slot][aria-invalid=true]]:border-[var(--weir-bad)]",
    className,
  );

  const inputClass = cn(
    "-my-px block h-[calc(100%+2px)] min-w-0 flex-1 rounded-none border-0 bg-transparent",
    "py-0 pl-3 pr-1 text-control text-[var(--weir-ink)] placeholder:text-[var(--weir-ink-3)]",
    "focus:outline-none disabled:cursor-not-allowed disabled:bg-transparent touch:h-[calc(100%+2px)]",
  );

  const triggerClass = cn(
    "flex h-full w-7 shrink-0 items-center justify-center rounded-[var(--weir-radius-sm)]",
    "text-[var(--weir-ink-3)] outline-none transition-colors",
    "hover:bg-[var(--weir-fill-4)] hover:text-[var(--weir-ink)]",
    "active:bg-[var(--weir-fill)] disabled:pointer-events-none disabled:opacity-50",
  );

  const endClass = cn(
    "my-1 flex shrink-0 items-center gap-1 self-stretch border-l border-[var(--weir-line-soft)] pr-1 pl-1 whitespace-nowrap",
    "[&_button]:shrink-0 [&_button]:whitespace-nowrap",
    "[&_button[data-variant=ghost]]:text-[var(--weir-accent-text)]",
    "[&_button[data-variant=ghost]:hover]:bg-[var(--weir-fill-2)] [&_button[data-variant=ghost]:hover]:text-[var(--weir-accent-text)]",
    "[&_button[data-variant=ghost]:active]:bg-[var(--weir-fill)]",
  );

  const popupClass = cn(
    "weir-overlay-glass relative isolate z-[var(--weir-z-floating)] flex max-h-(--available-height)",
    "w-(--anchor-width) min-w-36 origin-(--transform-origin) flex-col overflow-hidden",
    "rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-popover p-1",
    "text-popover-foreground shadow-[0_8px_28px_-6px_var(--weir-shade-strong),0_-4px_14px_-4px_var(--weir-shade)]",
    "[transition:opacity_var(--weir-mid)_var(--weir-ease),scale_var(--weir-spring-dur)_var(--weir-spring)]",
    "data-[starting-style]:scale-95 data-[starting-style]:opacity-0",
    "data-[ending-style]:opacity-0 data-[ending-style]:[transition-duration:var(--weir-fast)]",
    tier === "lite" && "data-[starting-style]:scale-100",
  );

  const itemClass = cn(
    "weir-press-fill relative flex min-h-8 w-full cursor-default items-center gap-2",
    "rounded-[var(--weir-radius-sm)] py-1 px-3 text-body outline-hidden select-none touch:min-h-11",
    "data-[highlighted]:bg-[var(--weir-fill-2)] active:bg-[var(--weir-fill)]",
    "data-[highlighted]:active:bg-[var(--weir-fill)]",
    "data-[selected]:bg-[var(--weir-accent-soft)] data-[selected]:font-semibold",
    "data-[selected]:data-[highlighted]:bg-[var(--weir-accent-soft-hi)]",
    "data-disabled:pointer-events-none data-disabled:opacity-50",
  );

  return (
    <AutocompletePrimitive.Root<ComboboxOption>
      items={options}
      filteredItems={filtered}
      filter={null}
      value={value}
      onValueChange={(nextValue) => onValueChange(nextValue)}
      itemToStringValue={optionToValue}
      open={effectiveOpen}
      onOpenChange={(nextOpen) => {
        if (disabled && nextOpen) return;
        setOpen(nextOpen);
      }}
      openOnInputClick={!disabled}
      autoHighlight={false}
      loopFocus
      disabled={disabled}
      required={required}
      name={name}
      id={id}
    >
      <div
        ref={anchorRef}
        data-slot="combobox"
        data-disabled={disabled || undefined}
        className={wrapperClass}
      >
        <AutocompletePrimitive.Input
          id={id}
          name={name}
          data-slot="input-group-control"
          placeholder={placeholder}
          disabled={disabled}
          required={required}
          aria-label={ariaLabel}
          aria-invalid={ariaInvalid}
          aria-describedby={ariaDescribedBy}
          className={inputClass}
          onKeyDown={(e) => {
            if (e.key === "Tab" && effectiveOpen) {
              setOpen(false);
            } else if (e.key === "Escape" && !effectiveOpen) {
              e.preventBaseUIHandler();
            }
          }}
        />
        <AutocompletePrimitive.Trigger
          aria-label="展开选项"
          tabIndex={-1}
          disabled={disabled}
          className={triggerClass}
        >
          <ChevronDownIcon className="pointer-events-none size-4" />
        </AutocompletePrimitive.Trigger>
        {endAdornment != null && (
          <div data-slot="combobox-end" className={endClass}>
            {endAdornment}
          </div>
        )}
      </div>

      <AutocompletePrimitive.Portal>
        <AutocompletePrimitive.Positioner
          anchor={anchorRef}
          side="bottom"
          sideOffset={(data) =>
            resolveComboboxSideOffset(
              data.side === "top" ? COMBOBOX_TOP_SIDE_OFFSET : COMBOBOX_BOTTOM_SIDE_OFFSET,
              data.side,
              measureFieldLabelClearance(anchorRef.current),
              measureFieldMessageClearance(anchorRef.current),
            )
          }
          align="start"
          collisionAvoidance={{ side: "flip", align: "shift", fallbackAxisSide: "none" }}
          collisionPadding={resolveComboboxCollisionPadding(anchorRef.current)}
          className="isolate z-[var(--weir-z-floating)]"
        >
          <AutocompletePrimitive.Popup
            ref={setPopup}
            data-slot="combobox-content"
            className={popupClass}
          >
            {loading && (
              <div
                data-slot="combobox-loading"
                role="status"
                aria-live="polite"
                className="shrink-0 px-3 py-1.5 text-meta text-[var(--weir-ink-3)]"
              >
                正在加载…
              </div>
            )}
            <AutocompletePrimitive.Empty
              data-slot="combobox-empty"
              className="px-3 py-2 text-meta text-[var(--weir-ink-3)] empty:hidden"
            >
              {!loading ? emptyText : null}
            </AutocompletePrimitive.Empty>
            <ScrollArea
              className="min-h-0 flex-auto"
              viewportRender={<AutocompletePrimitive.List />}
              contentRender={false}
            >
              {filtered.map((item, idx) => {
                const selected = item.value === value;
                const display = item.label ?? item.value;
                return (
                  <AutocompletePrimitive.Item
                    key={item.value}
                    value={item}
                    index={idx}
                    aria-selected={selected}
                    data-selected={selected || undefined}
                    data-slot="combobox-item"
                    className={itemClass}
                  >
                    <span className="min-w-0 flex-1 truncate" title={item.value}>
                      {display}
                    </span>
                    {item.hint && (
                      <span
                        className="max-w-[45%] shrink-0 truncate text-meta text-[var(--weir-ink-2)]"
                        title={item.hint}
                      >
                        {item.hint}
                      </span>
                    )}
                    <span
                      aria-hidden
                      data-slot="combobox-item-indicator-slot"
                      className={cn(
                        "pointer-events-none flex size-4 shrink-0 items-center justify-center self-center",
                        "text-[var(--weir-accent-text)]",
                      )}
                    >
                      {selected && <CheckIcon className="pointer-events-none size-4" />}
                    </span>
                  </AutocompletePrimitive.Item>
                );
              })}
            </ScrollArea>
          </AutocompletePrimitive.Popup>
        </AutocompletePrimitive.Positioner>
      </AutocompletePrimitive.Portal>
    </AutocompletePrimitive.Root>
  );
}

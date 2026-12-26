// 日期时间选择字段：触发器与 Input 同高同样式，支持清空；支持 datetime（月历 + 时分）与 date（纯月历）两种模式。
// 支持 min/max（时间模式本地分钟精度，日期模式本地日历日精度）、键盘方向键导航、Enter 选择、Esc 关闭并还原焦点。
// datetime 模式按浏览器本地时区与 ISO 8601 字符串互转（localInput / fromLocalInput 单一来源）；date 模式直接输出 YYYY-MM-DD。
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import { CalendarIcon, ChevronLeftIcon, ChevronRightIcon, ClockIcon, XIcon } from "lucide-react";
import { cn } from "cn";
import { Button } from "./button";
import { Popover, PopoverContent, PopoverTrigger } from "./overlay";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./select";

export type DateTimePickerMode = "datetime" | "date";

export interface LocalDateTimeParts {
  year: number;
  /** 1..12 */
  month: number;
  /** 1..31 */
  day: number;
  /** 0..23 */
  hour: number;
  /** 0..59 */
  minute: number;
}

export interface CalendarCell {
  year: number;
  month: number;
  day: number;
  inCurrentMonth: boolean;
  isToday: boolean;
  key: string;
}

const WEEKDAYS = ["一", "二", "三", "四", "五", "六", "日"] as const;
const HOURS = Array.from({ length: 24 }, (_, i) => i);
const MINUTES = Array.from({ length: 60 }, (_, i) => i);
const LOCAL_RE = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})$/;
const DATE_RE = /^(\d{4})-(\d{2})-(\d{2})$/;

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

function pad4(n: number): string {
  return String(n).padStart(4, "0");
}

export function dateKey(year: number, month: number, day: number): string {
  return `${pad4(year)}-${pad2(month)}-${pad2(day)}`;
}

/** 从 Date 实例提取浏览器本地时区的年月日时分。 */
export function partsFromDate(d: Date): LocalDateTimeParts {
  return {
    year: d.getFullYear(),
    month: d.getMonth() + 1,
    day: d.getDate(),
    hour: d.getHours(),
    minute: d.getMinutes(),
  };
}

function normalizeDateParts(parts?: LocalDateTimeParts | null): LocalDateTimeParts | null {
  return parts ? { year: parts.year, month: parts.month, day: parts.day, hour: 0, minute: 0 } : null;
}

/** 解析本地 YYYY-MM-DD（或 ISO / YYYY-MM-DDTHH:mm）为本地日历日（时分归零）；无效或空值返回 null。 */
export function parseLocalDate(value?: string | null): LocalDateTimeParts | null {
  if (!value) return null;
  const trimmed = value.trim();
  if (!trimmed) return null;
  const dm = DATE_RE.exec(trimmed);
  if (dm) {
    const year = Number(dm[1]);
    const month = Number(dm[2]);
    const day = Number(dm[3]);
    const d = new Date(year, month - 1, day, 12, 0, 0, 0);
    if (d.getFullYear() !== year || d.getMonth() !== month - 1 || d.getDate() !== day) {
      return null;
    }
    return { year, month, day, hour: 0, minute: 0 };
  }
  return normalizeDateParts(parseLocalDateTime(trimmed));
}

/** 解析 ISO 8601、本地 YYYY-MM-DDTHH:mm 或 YYYY-MM-DD 为本地年月日时分；无效或空值返回 null。 */
export function parseLocalDateTime(value?: string | null): LocalDateTimeParts | null {
  if (!value) return null;
  const trimmed = value.trim();
  if (!trimmed) return null;
  const dm = DATE_RE.exec(trimmed);
  if (dm) {
    const year = Number(dm[1]);
    const month = Number(dm[2]);
    const day = Number(dm[3]);
    const d = new Date(year, month - 1, day, 12, 0, 0, 0);
    if (d.getFullYear() !== year || d.getMonth() !== month - 1 || d.getDate() !== day) {
      return null;
    }
    return { year, month, day, hour: 0, minute: 0 };
  }
  const m = LOCAL_RE.exec(trimmed);
  if (m) {
    const year = Number(m[1]);
    const month = Number(m[2]);
    const day = Number(m[3]);
    const hour = Number(m[4]);
    const minute = Number(m[5]);
    const d = new Date(year, month - 1, day, hour, minute, 0, 0);
    if (
      d.getFullYear() !== year ||
      d.getMonth() !== month - 1 ||
      d.getDate() !== day ||
      d.getHours() !== hour ||
      d.getMinutes() !== minute
    ) {
      return null;
    }
    return { year, month, day, hour, minute };
  }
  const d = new Date(trimmed);
  if (Number.isNaN(+d)) return null;
  return partsFromDate(d);
}

/** 格式化为本地 YYYY-MM-DD 字符串。 */
export function formatLocalDate(parts: Pick<LocalDateTimeParts, "year" | "month" | "day">): string {
  return dateKey(parts.year, parts.month, parts.day);
}

/** 格式化为纯日期触发器展示文案（YYYY-MM-DD），空值或无效值返回空串。 */
export function formatDisplayDate(value?: string | null): string {
  const parts = parseLocalDate(value);
  return parts ? formatLocalDate(parts) : "";
}

/** 格式化为本地 YYYY-MM-DDTHH:mm 字符串。 */
export function formatLocalDateTime(parts: LocalDateTimeParts): string {
  return `${pad4(parts.year)}-${pad2(parts.month)}-${pad2(parts.day)}T${pad2(parts.hour)}:${pad2(parts.minute)}`;
}

/** 格式化为触发器展示文案（YYYY-MM-DD HH:mm），空值或无效值返回空串。 */
export function formatDisplayDateTime(value?: string | null): string {
  const parts = parseLocalDateTime(value);
  if (!parts) return "";
  return `${pad4(parts.year)}-${pad2(parts.month)}-${pad2(parts.day)} ${pad2(parts.hour)}:${pad2(parts.minute)}`;
}

/** 本地年月日时分转为 UTC ISO 8601 字符串（秒与毫秒归零）。 */
export function partsToIso(parts: LocalDateTimeParts): string {
  return new Date(parts.year, parts.month - 1, parts.day, parts.hour, parts.minute, 0, 0).toISOString();
}

/** ISO 时间字符串转本地 YYYY-MM-DDTHH:mm（按浏览器时区）；空值或无效值返回空串。 */
export function localInput(iso?: string | null): string {
  const parts = parseLocalDateTime(iso);
  return parts ? formatLocalDateTime(parts) : "";
}

/** 本地 YYYY-MM-DDTHH:mm（或 ISO）转 ISO 字符串（按浏览器时区）；空值或无效值返回 null。 */
export function fromLocalInput(v?: string | null): string | null {
  const parts = parseLocalDateTime(v);
  return parts ? partsToIso(parts) : null;
}

/** 分钟精度比较：a < b 返回负数，相等返回 0，a > b 返回正数。 */
export function compareDateTime(a: LocalDateTimeParts, b: LocalDateTimeParts): number {
  const ka = (((a.year * 100 + a.month) * 100 + a.day) * 100 + a.hour) * 100 + a.minute;
  const kb = (((b.year * 100 + b.month) * 100 + b.day) * 100 + b.hour) * 100 + b.minute;
  return ka - kb;
}

/** 将时间钳制到 [min, max] 内；当 min > max 时原样返回，交由外层表单校验报错。 */
export function clampDateTime(
  parts: LocalDateTimeParts,
  min?: LocalDateTimeParts | null,
  max?: LocalDateTimeParts | null,
): LocalDateTimeParts {
  if (min && max && compareDateTime(min, max) > 0) return parts;
  if (min && compareDateTime(parts, min) < 0) return { ...min };
  if (max && compareDateTime(parts, max) > 0) return { ...max };
  return parts;
}

export function isDateTimeDisabled(
  parts: LocalDateTimeParts,
  min?: LocalDateTimeParts | null,
  max?: LocalDateTimeParts | null,
): boolean {
  if (min && compareDateTime(parts, min) < 0) return true;
  if (max && compareDateTime(parts, max) > 0) return true;
  return false;
}

/** 仅当整天（00:00–23:59）都落在 [min, max] 之外时才禁用该日，保证边界日可继续微调时分。 */
export function isCalendarDayDisabled(
  year: number,
  month: number,
  day: number,
  min?: LocalDateTimeParts | null,
  max?: LocalDateTimeParts | null,
): boolean {
  if (min && compareDateTime({ year, month, day, hour: 23, minute: 59 }, min) < 0) return true;
  if (max && compareDateTime({ year, month, day, hour: 0, minute: 0 }, max) > 0) return true;
  return false;
}

export function isHourDisabled(
  year: number,
  month: number,
  day: number,
  hour: number,
  min?: LocalDateTimeParts | null,
  max?: LocalDateTimeParts | null,
): boolean {
  if (min && compareDateTime({ year, month, day, hour, minute: 59 }, min) < 0) return true;
  if (max && compareDateTime({ year, month, day, hour, minute: 0 }, max) > 0) return true;
  return false;
}

export function isMinuteDisabled(
  year: number,
  month: number,
  day: number,
  hour: number,
  minute: number,
  min?: LocalDateTimeParts | null,
  max?: LocalDateTimeParts | null,
): boolean {
  return isDateTimeDisabled({ year, month, day, hour, minute }, min, max);
}

export function shiftMonth(year: number, month: number, delta: number): { year: number; month: number } {
  const total = year * 12 + (month - 1) + delta;
  return { year: Math.floor(total / 12), month: ((total % 12) + 12) % 12 + 1 };
}

export function shiftCalendarDay(
  year: number,
  month: number,
  day: number,
  deltaDays: number,
): { year: number; month: number; day: number } {
  const d = new Date(year, month - 1, day + deltaDays, 12, 0, 0, 0);
  return { year: d.getFullYear(), month: d.getMonth() + 1, day: d.getDate() };
}

/** 周一起始的固定 6 行 × 7 列（42 格）月历，避免翻月时弹窗高度跳变。 */
export function buildCalendarGrid(
  year: number,
  month: number,
  today?: LocalDateTimeParts,
): CalendarCell[] {
  const first = new Date(year, month - 1, 1, 12, 0, 0, 0);
  const mondayOffset = (first.getDay() + 6) % 7;
  const cells: CalendarCell[] = [];
  for (let i = 0; i < 42; i++) {
    const d = new Date(year, month - 1, 1 - mondayOffset + i, 12, 0, 0, 0);
    const cy = d.getFullYear();
    const cm = d.getMonth() + 1;
    const cd = d.getDate();
    cells.push({
      year: cy,
      month: cm,
      day: cd,
      inCurrentMonth: cy === year && cm === month,
      isToday: Boolean(today && today.year === cy && today.month === cm && today.day === cd),
      key: dateKey(cy, cm, cd),
    });
  }
  return cells;
}

/** 计算选中某个日期后的规范纯日期结果（按日历日自动钳制到 [min, max]）。 */
export function resolveDateSelection(
  pickedDay: { year: number; month: number; day: number },
  min?: LocalDateTimeParts | null,
  max?: LocalDateTimeParts | null,
): { parts: LocalDateTimeParts; date: string } {
  const clamped = clampDateTime(
    { year: pickedDay.year, month: pickedDay.month, day: pickedDay.day, hour: 0, minute: 0 },
    normalizeDateParts(min),
    normalizeDateParts(max),
  );
  return {
    parts: clamped,
    date: formatLocalDate(clamped),
  };
}

/** 计算选中某个日期与时分后的规范结果（自动钳制到 [min, max]）。 */
export function resolveDateTimeSelection(
  pickedDay: { year: number; month: number; day: number },
  hour: number,
  minute: number,
  min?: LocalDateTimeParts | null,
  max?: LocalDateTimeParts | null,
): { parts: LocalDateTimeParts; local: string; iso: string } {
  const clamped = clampDateTime(
    { year: pickedDay.year, month: pickedDay.month, day: pickedDay.day, hour, minute },
    min,
    max,
  );
  return {
    parts: clamped,
    local: formatLocalDateTime(clamped),
    iso: partsToIso(clamped),
  };
}

function defaultFocusDay(
  viewYear: number,
  viewMonth: number,
  selected: LocalDateTimeParts | null,
  today: LocalDateTimeParts,
): { year: number; month: number; day: number } {
  if (selected && selected.year === viewYear && selected.month === viewMonth) {
    return { year: selected.year, month: selected.month, day: selected.day };
  }
  if (today.year === viewYear && today.month === viewMonth) {
    return { year: today.year, month: today.month, day: today.day };
  }
  return { year: viewYear, month: viewMonth, day: 1 };
}

export interface DateTimePickerPanelProps {
  mode?: DateTimePickerMode;
  selected: LocalDateTimeParts | null;
  today: LocalDateTimeParts;
  viewYear: number;
  viewMonth: number;
  focusedDay: { year: number; month: number; day: number };
  min?: LocalDateTimeParts | null;
  max?: LocalDateTimeParts | null;
  clearable?: boolean;
  onViewChange: (year: number, month: number) => void;
  onFocusedDayChange: (day: { year: number; month: number; day: number }, fromKeyboard?: boolean) => void;
  onSelectDay: (day: { year: number; month: number; day: number }) => void;
  onTimeChange?: (hour: number, minute: number) => void;
  onClear: () => void;
  onNow: () => void;
  onConfirm: () => void;
  registerDayButton?: (key: string, el: HTMLButtonElement | null) => void;
}

/** 日期时间选择面板（导出供单元测试在无 Portal 环境直接校验结构与状态）。 */
export function DateTimePickerPanel({
  mode = "datetime",
  selected,
  today,
  viewYear,
  viewMonth,
  focusedDay,
  min,
  max,
  clearable = true,
  onViewChange,
  onFocusedDayChange,
  onSelectDay,
  onTimeChange,
  onClear,
  onNow,
  onConfirm,
  registerDayButton,
}: DateTimePickerPanelProps) {
  const isDateOnly = mode === "date";
  const cells = useMemo(() => buildCalendarGrid(viewYear, viewMonth, today), [viewYear, viewMonth, today]);
  const rows = useMemo(() => {
    const out: CalendarCell[][] = [];
    for (let i = 0; i < cells.length; i += 7) out.push(cells.slice(i, i + 7));
    return out;
  }, [cells]);

  const activeDay = selected ?? { year: focusedDay.year, month: focusedDay.month, day: focusedDay.day };
  const activeHour = selected?.hour ?? today.hour;
  const activeMinute = selected?.minute ?? today.minute;
  const focusedKey = dateKey(focusedDay.year, focusedDay.month, focusedDay.day);
  const selectedKey = selected ? dateKey(selected.year, selected.month, selected.day) : null;

  const moveFocus = (next: { year: number; month: number; day: number }) => {
    if (next.year !== viewYear || next.month !== viewMonth) {
      onViewChange(next.year, next.month);
    }
    onFocusedDayChange(next, true);
  };

  const handleGridKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    let next: { year: number; month: number; day: number } | null = null;
    if (e.key === "ArrowLeft") next = shiftCalendarDay(focusedDay.year, focusedDay.month, focusedDay.day, -1);
    else if (e.key === "ArrowRight") next = shiftCalendarDay(focusedDay.year, focusedDay.month, focusedDay.day, 1);
    else if (e.key === "ArrowUp") next = shiftCalendarDay(focusedDay.year, focusedDay.month, focusedDay.day, -7);
    else if (e.key === "ArrowDown") next = shiftCalendarDay(focusedDay.year, focusedDay.month, focusedDay.day, 7);
    else if (e.key === "Home") {
      const dow = (new Date(focusedDay.year, focusedDay.month - 1, focusedDay.day, 12).getDay() + 6) % 7;
      next = shiftCalendarDay(focusedDay.year, focusedDay.month, focusedDay.day, -dow);
    } else if (e.key === "End") {
      const dow = (new Date(focusedDay.year, focusedDay.month - 1, focusedDay.day, 12).getDay() + 6) % 7;
      next = shiftCalendarDay(focusedDay.year, focusedDay.month, focusedDay.day, 6 - dow);
    } else if (e.key === "PageUp") {
      const shifted = shiftMonth(focusedDay.year, focusedDay.month, e.shiftKey ? -12 : -1);
      const last = new Date(shifted.year, shifted.month, 0).getDate();
      next = { year: shifted.year, month: shifted.month, day: Math.min(focusedDay.day, last) };
    } else if (e.key === "PageDown") {
      const shifted = shiftMonth(focusedDay.year, focusedDay.month, e.shiftKey ? 12 : 1);
      const last = new Date(shifted.year, shifted.month, 0).getDate();
      next = { year: shifted.year, month: shifted.month, day: Math.min(focusedDay.day, last) };
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      e.stopPropagation();
      if (!isCalendarDayDisabled(focusedDay.year, focusedDay.month, focusedDay.day, min, max)) {
        onSelectDay(focusedDay);
      }
      return;
    }
    if (next) {
      e.preventDefault();
      e.stopPropagation();
      moveFocus(next);
    }
  };

  return (
    <div data-slot="date-time-panel" data-mode={mode} className="weir-dtp-panel">
      <div className="weir-dtp-header">
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="上一月"
          onClick={() => {
            const prev = shiftMonth(viewYear, viewMonth, -1);
            onViewChange(prev.year, prev.month);
          }}
        >
          <ChevronLeftIcon />
        </Button>
        <div aria-live="polite" className="weir-dtp-month">
          {viewYear} 年 {pad2(viewMonth)} 月
        </div>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="下一月"
          onClick={() => {
            const next = shiftMonth(viewYear, viewMonth, 1);
            onViewChange(next.year, next.month);
          }}
        >
          <ChevronRightIcon />
        </Button>
      </div>

      <div className="weir-dtp-weekdays" aria-hidden="true">
        {WEEKDAYS.map((d) => (
          <span key={d} className="weir-dtp-weekday">{d}</span>
        ))}
      </div>

      <div
        role="grid"
        aria-label={`${viewYear} 年 ${pad2(viewMonth)} 月`}
        className="weir-dtp-grid"
        onKeyDown={handleGridKeyDown}
      >
        {rows.map((week, rowIdx) => (
          <div key={rowIdx} role="row" className="weir-dtp-row">
            {week.map((cell) => {
              const isSelected = selectedKey === cell.key;
              const isFocused = focusedKey === cell.key;
              const disabled = isCalendarDayDisabled(cell.year, cell.month, cell.day, min, max);
              const labelParts = [`${cell.year}年${cell.month}月${cell.day}日`];
              if (cell.isToday) labelParts.push("今天");
              if (isSelected) labelParts.push("已选");
              return (
                <div key={cell.key} role="gridcell" aria-selected={isSelected} aria-disabled={disabled || undefined} className="weir-dtp-cell">
                  <button
                    ref={registerDayButton ? (el) => registerDayButton(cell.key, el) : undefined}
                    type="button"
                    data-slot="date-time-day"
                    data-date={cell.key}
                    data-outside={!cell.inCurrentMonth || undefined}
                    data-today={cell.isToday || undefined}
                    data-selected={isSelected || undefined}
                    disabled={disabled}
                    tabIndex={isFocused ? 0 : -1}
                    aria-label={labelParts.join("，")}
                    aria-current={cell.isToday ? "date" : undefined}
                    aria-pressed={isSelected}
                    className="weir-dtp-day"
                    onFocus={() => onFocusedDayChange({ year: cell.year, month: cell.month, day: cell.day })}
                    onClick={() => {
                      if (disabled) return;
                      onFocusedDayChange({ year: cell.year, month: cell.month, day: cell.day });
                      if (!cell.inCurrentMonth) onViewChange(cell.year, cell.month);
                      onSelectDay({ year: cell.year, month: cell.month, day: cell.day });
                    }}
                  >
                    {cell.day}
                  </button>
                </div>
              );
            })}
          </div>
        ))}
      </div>

      {!isDateOnly && (
        <div className="weir-dtp-time">
          <ClockIcon className="size-4 shrink-0 text-[var(--weir-ink-3)]" aria-hidden="true" />
          <span className="text-meta text-[var(--weir-ink-2)] shrink-0">时间</span>
          <div className="weir-dtp-time-controls">
            <Select
              value={pad2(activeHour)}
              onValueChange={(v) => {
                if (v == null) return;
                const nextHour = Number(v);
                if (Number.isFinite(nextHour)) onTimeChange?.(nextHour, activeMinute);
              }}
            >
              <SelectTrigger size="sm" aria-label="小时" className="w-[75px] tabular-nums">
                <SelectValue>{pad2(activeHour)}</SelectValue>
              </SelectTrigger>
              <SelectContent className="min-w-20 max-h-56">
                {HOURS.map((h) => {
                  const disabled = isHourDisabled(activeDay.year, activeDay.month, activeDay.day, h, min, max);
                  return (
                    <SelectItem key={h} value={pad2(h)} disabled={disabled} className="tabular-nums">
                      {pad2(h)} 时
                    </SelectItem>
                  );
                })}
              </SelectContent>
            </Select>
            <span className="text-body text-[var(--weir-ink-3)] tabular-nums" aria-hidden="true">:</span>
            <Select
              value={pad2(activeMinute)}
              onValueChange={(v) => {
                if (v == null) return;
                const nextMinute = Number(v);
                if (Number.isFinite(nextMinute)) onTimeChange?.(activeHour, nextMinute);
              }}
            >
              <SelectTrigger size="sm" aria-label="分钟" className="w-[75px] tabular-nums">
                <SelectValue>{pad2(activeMinute)}</SelectValue>
              </SelectTrigger>
              <SelectContent className="min-w-20 max-h-56">
                {MINUTES.map((m) => {
                  const disabled = isMinuteDisabled(activeDay.year, activeDay.month, activeDay.day, activeHour, m, min, max);
                  return (
                    <SelectItem key={m} value={pad2(m)} disabled={disabled} className="tabular-nums">
                      {pad2(m)} 分
                    </SelectItem>
                  );
                })}
              </SelectContent>
            </Select>
          </div>
        </div>
      )}

      <div className="weir-dtp-footer">
        <div className="flex items-center gap-[var(--weir-gap-5)]">
          {clearable && (
            <Button type="button" variant="ghost" size="xs" disabled={!selected} onClick={onClear}>
              清空
            </Button>
          )}
          <Button type="button" variant="ghost" size="xs" onClick={onNow}>
            {isDateOnly ? "今天" : "此刻"}
          </Button>
        </div>
        <Button type="button" variant="default" size="xs" onClick={onConfirm}>
          确定
        </Button>
      </div>
    </div>
  );
}

export interface DateTimePickerProps {
  id?: string;
  name?: string;
  /** 模式：datetime（默认，月历+时分，回调 ISO 字符串）或 date（纯月历，回调 YYYY-MM-DD） */
  mode?: DateTimePickerMode;
  /** datetime 模式为 ISO 8601 或本地 YYYY-MM-DDTHH:mm；date 模式为 YYYY-MM-DD（或 ISO 回退按本地日历日解析） */
  value?: string | null;
  /** 值变更回调：datetime 模式回调 UTC ISO 字符串，date 模式回调 YYYY-MM-DD；清空时回调 null */
  onValueChange?: (value: string | null) => void;
  /** 最早可选时间或日期（datetime 模式 ISO/YYYY-MM-DDTHH:mm，date 模式 YYYY-MM-DD/ISO） */
  min?: string | null;
  /** 最晚可选时间或日期（datetime 模式 ISO/YYYY-MM-DDTHH:mm，date 模式 YYYY-MM-DD/ISO） */
  max?: string | null;
  placeholder?: string;
  disabled?: boolean;
  required?: boolean;
  clearable?: boolean;
  clearLabel?: string;
  className?: string;
  align?: "start" | "center" | "end";
  side?: "top" | "bottom" | "left" | "right";
  "aria-label"?: string;
  "aria-labelledby"?: string;
  "aria-describedby"?: string;
  "aria-invalid"?: boolean | "true" | "false";
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** 可选注入当前时间（主要用于测试） */
  now?: Date;
}

export function DateTimePicker({
  id,
  name,
  mode = "datetime",
  value,
  onValueChange,
  min,
  max,
  placeholder,
  disabled = false,
  required = false,
  clearable = true,
  clearLabel,
  className,
  align = "start",
  side = "bottom",
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  "aria-describedby": ariaDescribedBy,
  "aria-invalid": ariaInvalid,
  open: controlledOpen,
  defaultOpen = false,
  onOpenChange,
  now,
}: DateTimePickerProps) {
  const isDateOnly = mode === "date";
  const resolvedPlaceholder = placeholder ?? (isDateOnly ? "选择日期" : "选择日期和时间");
  const resolvedClearLabel = clearLabel ?? (isDateOnly ? "清空日期" : "清空日期时间");
  const [innerOpen, setInnerOpen] = useState(defaultOpen);
  const open = controlledOpen !== undefined ? controlledOpen : innerOpen;

  const selected = useMemo(
    () => (isDateOnly ? parseLocalDate(value) : parseLocalDateTime(value)),
    [isDateOnly, value],
  );
  const minParts = useMemo(
    () => (isDateOnly ? parseLocalDate(min) : parseLocalDateTime(min)),
    [isDateOnly, min],
  );
  const maxParts = useMemo(
    () => (isDateOnly ? parseLocalDate(max) : parseLocalDateTime(max)),
    [isDateOnly, max],
  );
  const today = useMemo(() => partsFromDate(now ?? new Date()), [now]);
  const nativeValue = useMemo(
    () => (selected ? (isDateOnly ? formatLocalDate(selected) : formatLocalDateTime(selected)) : ""),
    [isDateOnly, selected],
  );
  const displayValue = useMemo(
    () => (selected ? (isDateOnly ? nativeValue : formatDisplayDateTime(nativeValue)) : ""),
    [isDateOnly, selected, nativeValue],
  );

  const initialAnchor = selected ?? today;
  const [viewYear, setViewYear] = useState(initialAnchor.year);
  const [viewMonth, setViewMonth] = useState(initialAnchor.month);
  const [focusedDay, setFocusedDay] = useState<{ year: number; month: number; day: number }>(() =>
    defaultFocusDay(initialAnchor.year, initialAnchor.month, selected, today),
  );

  const triggerRef = useRef<HTMLButtonElement>(null);
  const hiddenInputRef = useRef<HTMLInputElement>(null);
  const dayButtonsRef = useRef<Map<string, HTMLButtonElement>>(new Map());
  const keyboardNavRef = useRef(false);

  const setOpen = useCallback(
    (next: boolean) => {
      if (controlledOpen === undefined) setInnerOpen(next);
      onOpenChange?.(next);
    },
    [controlledOpen, onOpenChange],
  );

  const handleOpenChange = useCallback(
    (next: boolean) => {
      if (next && disabled) return;
      if (next) {
        const anchor = selected ?? today;
        setViewYear(anchor.year);
        setViewMonth(anchor.month);
        setFocusedDay(defaultFocusDay(anchor.year, anchor.month, selected, today));
      }
      setOpen(next);
    },
    [disabled, selected, today, setOpen],
  );

  const notifyFieldChange = useCallback((nextLocal: string) => {
    const el = hiddenInputRef.current;
    if (!el) return;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    setter?.call(el, nextLocal);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  }, []);

  const commit = useCallback(
    (nextIso: string | null, nextLocal: string) => {
      notifyFieldChange(nextLocal);
      onValueChange?.(nextIso);
    },
    [notifyFieldChange, onValueChange],
  );

  const registerDayButton = useCallback((key: string, el: HTMLButtonElement | null) => {
    if (el) dayButtonsRef.current.set(key, el);
    else dayButtonsRef.current.delete(key);
  }, []);

  useEffect(() => {
    if (!open || !keyboardNavRef.current) return;
    keyboardNavRef.current = false;
    const key = dateKey(focusedDay.year, focusedDay.month, focusedDay.day);
    dayButtonsRef.current.get(key)?.focus();
  }, [open, viewYear, viewMonth, focusedDay]);

  const handleFocusedDayChange = useCallback(
    (next: { year: number; month: number; day: number }, fromKeyboard = false) => {
      keyboardNavRef.current = fromKeyboard;
      setFocusedDay(next);
    },
    [],
  );

  const handleSelectDay = useCallback(
    (picked: { year: number; month: number; day: number }) => {
      if (isDateOnly) {
        const resolved = resolveDateSelection(picked, minParts, maxParts);
        commit(resolved.date, resolved.date);
        setOpen(false);
        triggerRef.current?.focus();
        return;
      }
      const hour = selected?.hour ?? today.hour;
      const minute = selected?.minute ?? today.minute;
      const resolved = resolveDateTimeSelection(picked, hour, minute, minParts, maxParts);
      commit(resolved.iso, resolved.local);
    },
    [isDateOnly, selected, today, minParts, maxParts, commit, setOpen],
  );

  const handleTimeChange = useCallback(
    (hour: number, minute: number) => {
      const day = selected ?? focusedDay;
      const resolved = resolveDateTimeSelection({ year: day.year, month: day.month, day: day.day }, hour, minute, minParts, maxParts);
      commit(resolved.iso, resolved.local);
    },
    [selected, focusedDay, minParts, maxParts, commit],
  );

  const handleClear = useCallback(() => {
    commit(null, "");
    setOpen(false);
    triggerRef.current?.focus();
  }, [commit, setOpen]);

  const handleNow = useCallback(() => {
    const current = partsFromDate(now ?? new Date());
    if (isDateOnly) {
      const resolved = resolveDateSelection(
        { year: current.year, month: current.month, day: current.day },
        minParts,
        maxParts,
      );
      setViewYear(resolved.parts.year);
      setViewMonth(resolved.parts.month);
      setFocusedDay({ year: resolved.parts.year, month: resolved.parts.month, day: resolved.parts.day });
      commit(resolved.date, resolved.date);
      setOpen(false);
      triggerRef.current?.focus();
      return;
    }
    const resolved = resolveDateTimeSelection(
      { year: current.year, month: current.month, day: current.day },
      current.hour,
      current.minute,
      minParts,
      maxParts,
    );
    setViewYear(resolved.parts.year);
    setViewMonth(resolved.parts.month);
    setFocusedDay({ year: resolved.parts.year, month: resolved.parts.month, day: resolved.parts.day });
    commit(resolved.iso, resolved.local);
  }, [isDateOnly, now, minParts, maxParts, commit, setOpen]);

  const showClear = clearable && Boolean(selected) && !disabled;

  return (
    <div data-slot="date-time-picker" className={cn("relative flex w-full min-w-0 items-center", className)}>
      {/* 隐藏原生输入供 Field 关联 required / customError 约束校验；不设 readOnly 避免被 HTML 校验跳过 */}
      <input
        ref={hiddenInputRef}
        type="text"
        tabIndex={-1}
        aria-hidden="true"
        name={name}
        value={nativeValue}
        required={required}
        disabled={disabled}
        onChange={() => {}}
        className="sr-only pointer-events-none"
      />
      <Popover open={open} onOpenChange={handleOpenChange}>
        <PopoverTrigger
          render={
            <button
              ref={triggerRef}
              id={id}
              type="button"
              data-slot="date-time-trigger"
              data-placeholder={!displayValue || undefined}
              disabled={disabled}
              aria-label={ariaLabel}
              aria-labelledby={ariaLabelledBy}
              aria-describedby={ariaDescribedBy}
              aria-invalid={ariaInvalid}
              className={cn(
                "weir-key weir-input flex h-8 w-full min-w-0 items-center gap-[var(--weir-gap-7)] rounded-[var(--weir-radius)] px-3 text-control text-[var(--weir-ink)] select-none touch:h-11 disabled:cursor-not-allowed disabled:bg-[var(--weir-fill-4)] disabled:opacity-55 aria-invalid:border-[var(--weir-bad)]",
                showClear && "pr-9 touch:pr-11",
              )}
              onKeyDown={(e) => {
                if (e.key === "ArrowDown" && !open && !disabled) {
                  e.preventDefault();
                  handleOpenChange(true);
                }
              }}
            />
          }
        >
          <CalendarIcon className="size-4 shrink-0 text-[var(--weir-ink-3)]" aria-hidden="true" />
          <span
            className={cn(
              "block min-w-0 flex-1 truncate text-left tabular-nums",
              !displayValue && "text-[var(--weir-ink-3)]",
            )}
          >
            {displayValue || resolvedPlaceholder}
          </span>
        </PopoverTrigger>
        <PopoverContent
          side={side}
          align={align}
          collisionPadding={13}
          aria-label={ariaLabel ? `${ariaLabel}选择器` : isDateOnly ? "选择日期" : "选择日期和时间"}
          className="w-[min(calc(100vw-var(--weir-space-5)),297px)] max-w-[calc(100vw-var(--weir-space-5))] p-0"
          initialFocus={(openType) => {
            if (openType === "touch") return undefined;
            const key = dateKey(focusedDay.year, focusedDay.month, focusedDay.day);
            return dayButtonsRef.current.get(key) ?? true;
          }}
          finalFocus={triggerRef}
        >
          <DateTimePickerPanel
            mode={mode}
            selected={selected}
            today={today}
            viewYear={viewYear}
            viewMonth={viewMonth}
            focusedDay={focusedDay}
            min={minParts}
            max={maxParts}
            clearable={clearable}
            onViewChange={(y, m) => {
              setViewYear(y);
              setViewMonth(m);
            }}
            onFocusedDayChange={handleFocusedDayChange}
            onSelectDay={handleSelectDay}
            onTimeChange={isDateOnly ? undefined : handleTimeChange}
            onClear={handleClear}
            onNow={handleNow}
            onConfirm={() => setOpen(false)}
            registerDayButton={registerDayButton}
          />
        </PopoverContent>
      </Popover>
      {showClear && (
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label={resolvedClearLabel}
          title="清空"
          className="absolute right-[var(--weir-gap-5)] top-1/2 -translate-y-1/2 rounded-full text-[var(--weir-ink-3)] hover:text-[var(--weir-ink)]"
          onClick={() => {
            commit(null, "");
            triggerRef.current?.focus();
          }}
        >
          <XIcon />
        </Button>
      )}
    </div>
  );
}

import { test } from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  DateTimePicker,
  DateTimePickerPanel,
  buildCalendarGrid,
  clampDateTime,
  formatDisplayDate,
  formatDisplayDateTime,
  formatLocalDate,
  formatLocalDateTime,
  fromLocalInput,
  isCalendarDayDisabled,
  isHourDisabled,
  isMinuteDisabled,
  localInput,
  parseLocalDate,
  parseLocalDateTime,
  partsToIso,
  resolveDateSelection,
  resolveDateTimeSelection,
  shiftCalendarDay,
  shiftMonth,
} from "../src/date-time-picker.tsx";

const h = React.createElement;
const render = (el) => renderToStaticMarkup(el);

test("localInput / fromLocalInput 按本地时区往返 ISO，空值与非法日期返回空/null 且不抛错", () => {
  assert.equal(localInput(null), "");
  assert.equal(localInput(undefined), "");
  assert.equal(localInput(""), "");
  assert.equal(localInput("not-a-date"), "");
  assert.equal(localInput("2026-02-31T10:00"), "");

  assert.equal(fromLocalInput(null), null);
  assert.equal(fromLocalInput(undefined), null);
  assert.equal(fromLocalInput(""), null);
  assert.equal(fromLocalInput("invalid"), null);
  assert.equal(fromLocalInput("2026-02-30T08:00"), null);

  const localStr = "2026-12-27T18:30";
  const expectedIso = new Date(2026, 11, 27, 18, 30, 0, 0).toISOString();
  assert.equal(fromLocalInput(localStr), expectedIso);
  assert.equal(localInput(expectedIso), localStr);
  assert.equal(formatDisplayDateTime(expectedIso), "2026-12-27 18:30");
  assert.equal(formatDisplayDateTime(""), "");
});

test("选中日期与时分后输出精确 ISO，清空对应未设置", () => {
  const picked = resolveDateTimeSelection({ year: 2026, month: 12, day: 28 }, 23, 59, null, null);
  const expectedIso = new Date(2026, 11, 28, 23, 59, 0, 0).toISOString();
  assert.equal(picked.iso, expectedIso);
  assert.equal(picked.local, "2026-12-28T23:59");
  assert.deepEqual(picked.parts, { year: 2026, month: 12, day: 28, hour: 23, minute: 59 });

  // 清空后表示为 null / 空串
  assert.equal(fromLocalInput(""), null);
  assert.equal(localInput(null), "");
});

test("min/max 限制生效：边界日保持可选，越界日期/时/分禁用并自动钳制", () => {
  const min = parseLocalDateTime("2026-12-27T10:30");
  const max = parseLocalDateTime("2026-12-29T18:15");
  assert.ok(min && max);

  // 日期级禁用：整天落在范围外才禁用
  assert.equal(isCalendarDayDisabled(2026, 12, 26, min, max), true);
  assert.equal(isCalendarDayDisabled(2026, 12, 27, min, max), false);
  assert.equal(isCalendarDayDisabled(2026, 12, 28, min, max), false);
  assert.equal(isCalendarDayDisabled(2026, 12, 29, min, max), false);
  assert.equal(isCalendarDayDisabled(2026, 12, 30, min, max), true);

  // 小时级禁用：边界日按 min/max 禁用
  assert.equal(isHourDisabled(2026, 12, 27, 9, min, max), true);
  assert.equal(isHourDisabled(2026, 12, 27, 10, min, max), false);
  assert.equal(isHourDisabled(2026, 12, 29, 18, min, max), false);
  assert.equal(isHourDisabled(2026, 12, 29, 19, min, max), true);

  // 分钟级禁用
  assert.equal(isMinuteDisabled(2026, 12, 27, 10, 29, min, max), true);
  assert.equal(isMinuteDisabled(2026, 12, 27, 10, 30, min, max), false);
  assert.equal(isMinuteDisabled(2026, 12, 29, 18, 15, min, max), false);
  assert.equal(isMinuteDisabled(2026, 12, 29, 18, 16, min, max), true);

  // 自动钳制
  const tooEarly = resolveDateTimeSelection({ year: 2026, month: 12, day: 27 }, 8, 0, min, max);
  assert.equal(tooEarly.local, "2026-12-27T10:30");
  assert.equal(tooEarly.iso, partsToIso(min));

  const tooLate = resolveDateTimeSelection({ year: 2026, month: 12, day: 29 }, 22, 45, min, max);
  assert.equal(tooLate.local, "2026-12-29T18:15");
  assert.equal(tooLate.iso, partsToIso(max));

  // min > max 时不崩溃，原样返回交给表单报错
  const inverted = clampDateTime({ year: 2026, month: 12, day: 28, hour: 12, minute: 0 }, max, min);
  assert.equal(formatLocalDateTime(inverted), "2026-12-28T12:00");
});

test("buildCalendarGrid / shiftMonth / shiftCalendarDay 满足周一起始 42 格与跨月跨年", () => {
  const today = { year: 2026, month: 12, day: 26, hour: 12, minute: 0 };
  const grid = buildCalendarGrid(2026, 12, today);
  assert.equal(grid.length, 42);
  // 2026-12-01 是星期二，周一首格应为 2026-11-30
  assert.equal(grid[0].key, "2026-11-30");
  assert.equal(grid[0].inCurrentMonth, false);
  assert.equal(grid[1].key, "2026-12-01");
  assert.equal(grid[1].inCurrentMonth, true);
  const todayCell = grid.find((c) => c.key === "2026-12-26");
  assert.ok(todayCell?.isToday);

  assert.deepEqual(shiftMonth(2026, 12, 1), { year: 2027, month: 1 });
  assert.deepEqual(shiftMonth(2026, 1, -1), { year: 2025, month: 12 });
  assert.deepEqual(shiftCalendarDay(2026, 12, 31, 1), { year: 2027, month: 1, day: 1 });
  assert.deepEqual(shiftCalendarDay(2024, 2, 28, 1), { year: 2024, month: 2, day: 29 });
  assert.deepEqual(shiftCalendarDay(2026, 2, 28, 1), { year: 2026, month: 3, day: 1 });
});

test("DateTimePicker 渲染触发器、清空按钮、占位与禁用/必填/无障碍属性", () => {
  const emptyHtml = render(
    h(DateTimePicker, {
      id: "link-start",
      name: "starts_at",
      placeholder: "留空立即生效",
      required: true,
      "aria-describedby": "link-start-hint",
    }),
  );
  assert.match(emptyHtml, /data-slot="date-time-trigger"/);
  assert.match(emptyHtml, /id="link-start"/);
  assert.match(emptyHtml, /weir-input/);
  assert.match(emptyHtml, /留空立即生效/);
  assert.match(emptyHtml, /aria-describedby="link-start-hint"/);
  assert.match(emptyHtml, /required=""/);
  assert.doesNotMatch(emptyHtml, /aria-label="清空日期时间"/);

  const iso = new Date(2026, 11, 27, 18, 30, 0, 0).toISOString();
  const filledHtml = render(
    h(DateTimePicker, {
      id: "link-end",
      value: iso,
      clearLabel: "清空失效结束时间",
      "aria-invalid": "true",
    }),
  );
  assert.match(filledHtml, /2026-12-27 18:30/);
  assert.match(filledHtml, /value="2026-12-27T18:30"/);
  assert.match(filledHtml, /aria-label="清空失效结束时间"/);
  assert.match(filledHtml, /aria-invalid="true"/);

  const disabledHtml = render(
    h(DateTimePicker, {
      value: iso,
      disabled: true,
    }),
  );
  assert.match(disabledHtml, /disabled=""/);
  assert.doesNotMatch(disabledHtml, /aria-label="清空日期时间"/);
});

test("DateTimePickerPanel 渲染月历、今天/已选高亮、越界禁用、时分选择与底部操作", () => {
  const selected = { year: 2026, month: 12, day: 28, hour: 15, minute: 45 };
  const today = { year: 2026, month: 12, day: 26, hour: 9, minute: 10 };
  const min = { year: 2026, month: 12, day: 25, hour: 0, minute: 0 };
  const max = { year: 2026, month: 12, day: 30, hour: 23, minute: 59 };
  const noop = () => {};

  const html = render(
    h(DateTimePickerPanel, {
      selected,
      today,
      viewYear: 2026,
      viewMonth: 12,
      focusedDay: { year: 2026, month: 12, day: 28 },
      min,
      max,
      onViewChange: noop,
      onFocusedDayChange: noop,
      onSelectDay: noop,
      onTimeChange: noop,
      onClear: noop,
      onNow: noop,
      onConfirm: noop,
    }),
  );

  assert.match(html, /2026 年 12 月/);
  assert.match(html, /aria-label="上一月"/);
  assert.match(html, /aria-label="下一月"/);
  assert.match(html, /role="grid"/);
  assert.equal((html.match(/data-slot="date-time-day"/g) ?? []).length, 42);
  // 今天高亮
  assert.match(html, /data-date="2026-12-26"[^>]*data-today="true"/);
  assert.match(html, /aria-current="date"/);
  // 已选高亮
  assert.match(html, /data-date="2026-12-28"[^>]*data-selected="true"/);
  assert.match(html, /aria-pressed="true"/);
  // 越界日期禁用（24 日早于 min，31 日晚于 max）
  assert.match(html, /data-date="2026-12-24"[^>]*disabled=""/);
  assert.match(html, /data-date="2026-12-31"[^>]*disabled=""/);
  // 时分选择器与按钮
  assert.match(html, /aria-label="小时"/);
  assert.match(html, /aria-label="分钟"/);
  assert.match(html, />15</);
  assert.match(html, />45</);
  assert.match(html, />清空</);
  assert.match(html, />此刻</);
  assert.match(html, />确定</);
});

test("date 模式解析与格式化：与原生 <input type=\"date\"> YYYY-MM-DD 一致，拒绝非法日期，支持清空", () => {
  assert.equal(parseLocalDate(null), null);
  assert.equal(parseLocalDate(undefined), null);
  assert.equal(parseLocalDate(""), null);
  assert.equal(parseLocalDate("   "), null);
  assert.equal(parseLocalDate("not-a-date"), null);
  assert.equal(parseLocalDate("2026-02-31"), null);
  assert.equal(parseLocalDate("2026-13-01"), null);

  assert.deepEqual(parseLocalDate("2026-12-28"), {
    year: 2026,
    month: 12,
    day: 28,
    hour: 0,
    minute: 0,
  });
  assert.equal(formatLocalDate({ year: 2026, month: 12, day: 28 }), "2026-12-28");
  assert.equal(formatDisplayDate("2026-12-28"), "2026-12-28");
  assert.equal(formatDisplayDate(""), "");
  assert.equal(formatDisplayDate("2026-02-30"), "");

  // ISO 字符串也可解析为本地日历日
  const iso = new Date(2026, 11, 28, 23, 59, 0, 0).toISOString();
  assert.equal(formatDisplayDate(iso), "2026-12-28");

  // 选日输出格式严格为 YYYY-MM-DD（无时分后缀）
  const picked = resolveDateSelection({ year: 2026, month: 12, day: 28 }, null, null);
  assert.equal(picked.date, "2026-12-28");
  assert.deepEqual(picked.parts, { year: 2026, month: 12, day: 28, hour: 0, minute: 0 });
  assert.equal(parseLocalDateTime("2026-02-31"), null);
  assert.deepEqual(parseLocalDateTime("2026-12-28"), {
    year: 2026,
    month: 12,
    day: 28,
    hour: 0,
    minute: 0,
  });
});

test("date 模式 min/max 禁用与钳制按本地日历日生效", () => {
  const min = parseLocalDate("2026-12-27");
  const max = parseLocalDate("2026-12-29");
  assert.ok(min && max);

  assert.equal(isCalendarDayDisabled(2026, 12, 26, min, max), true);
  assert.equal(isCalendarDayDisabled(2026, 12, 27, min, max), false);
  assert.equal(isCalendarDayDisabled(2026, 12, 28, min, max), false);
  assert.equal(isCalendarDayDisabled(2026, 12, 29, min, max), false);
  assert.equal(isCalendarDayDisabled(2026, 12, 30, min, max), true);

  // 自动钳制到 [min, max]
  assert.equal(resolveDateSelection({ year: 2026, month: 12, day: 20 }, min, max).date, "2026-12-27");
  assert.equal(resolveDateSelection({ year: 2026, month: 12, day: 31 }, min, max).date, "2026-12-29");
  // min > max 时原样返回，交给表单校验报错
  assert.equal(resolveDateSelection({ year: 2026, month: 12, day: 28 }, max, min).date, "2026-12-28");
  // 即使 min/max 传入带时分的 ISO，也按日历日边界钳制
  const minWithTime = parseLocalDateTime("2026-12-27T18:30");
  const maxWithTime = parseLocalDateTime("2026-12-29T08:15");
  assert.equal(resolveDateSelection({ year: 2026, month: 12, day: 26 }, minWithTime, maxWithTime).date, "2026-12-27");
  assert.equal(resolveDateSelection({ year: 2026, month: 12, day: 30 }, minWithTime, maxWithTime).date, "2026-12-29");
});

test("DateTimePicker mode=\"date\" 渲染纯日期触发器、隐藏输入值、清空按钮与禁用/必填", () => {
  const emptyHtml = render(
    h(DateTimePicker, {
      mode: "date",
      id: "expires-at",
      name: "expires_at",
      placeholder: "留空长期有效",
      required: true,
    }),
  );
  assert.match(emptyHtml, /data-slot="date-time-trigger"/);
  assert.match(emptyHtml, /id="expires-at"/);
  assert.match(emptyHtml, /留空长期有效/);
  assert.match(emptyHtml, /required=""/);
  assert.doesNotMatch(emptyHtml, /aria-label="清空日期"/);

  const filledHtml = render(
    h(DateTimePicker, {
      mode: "date",
      name: "expires_at",
      value: "2026-12-28",
      clearLabel: "清空到期日期",
    }),
  );
  assert.match(filledHtml, />2026-12-28</);
  assert.match(filledHtml, /value="2026-12-28"/);
  assert.doesNotMatch(filledHtml, /2026-12-28T/);
  assert.match(filledHtml, /aria-label="清空到期日期"/);

  const noClearHtml = render(
    h(DateTimePicker, {
      mode: "date",
      value: "2026-12-28",
      clearable: false,
    }),
  );
  assert.doesNotMatch(noClearHtml, /aria-label="清空日期"/);

  const disabledHtml = render(
    h(DateTimePicker, {
      mode: "date",
      value: "2026-12-28",
      disabled: true,
    }),
  );
  assert.match(disabledHtml, /disabled=""/);
  assert.doesNotMatch(disabledHtml, /aria-label="清空日期"/);
});

test("DateTimePickerPanel mode=\"date\" 只显示月历与今天/清空/确定，不渲染时分选择", () => {
  const selected = { year: 2026, month: 12, day: 28, hour: 0, minute: 0 };
  const today = { year: 2026, month: 12, day: 26, hour: 9, minute: 10 };
  const min = { year: 2026, month: 12, day: 25, hour: 0, minute: 0 };
  const max = { year: 2026, month: 12, day: 30, hour: 0, minute: 0 };
  const noop = () => {};

  const html = render(
    h(DateTimePickerPanel, {
      mode: "date",
      selected,
      today,
      viewYear: 2026,
      viewMonth: 12,
      focusedDay: { year: 2026, month: 12, day: 28 },
      min,
      max,
      onViewChange: noop,
      onFocusedDayChange: noop,
      onSelectDay: noop,
      onClear: noop,
      onNow: noop,
      onConfirm: noop,
    }),
  );

  assert.match(html, /data-mode="date"/);
  assert.match(html, /2026 年 12 月/);
  assert.equal((html.match(/data-slot="date-time-day"/g) ?? []).length, 42);
  assert.match(html, /data-date="2026-12-26"[^>]*data-today="true"/);
  assert.match(html, /data-date="2026-12-28"[^>]*data-selected="true"/);
  assert.match(html, /data-date="2026-12-24"[^>]*disabled=""/);
  assert.match(html, /data-date="2026-12-31"[^>]*disabled=""/);
  // 纯日期模式不显示时分选择器
  assert.doesNotMatch(html, /aria-label="小时"/);
  assert.doesNotMatch(html, /aria-label="分钟"/);
  assert.doesNotMatch(html, /weir-dtp-time/);
  assert.match(html, />清空</);
  assert.match(html, />今天</);
  assert.doesNotMatch(html, />此刻</);
  assert.match(html, />确定</);
});

import { test } from "node:test";
import assert from "node:assert/strict";
import { date, unixSeconds } from "../src/lib/models.ts";

test("date 格式化 ISO 字符串与 Date 实例，不再放大毫秒时间戳", () => {
  const at = new Date("2026-11-29T13:47:53Z");
  const expected = at.toLocaleString("zh-CN", { hour12: false });
  assert.equal(date("2026-11-29T13:47:53Z"), expected);
  assert.equal(date(at), expected);
  assert.equal(date(undefined), "尚无记录");
  assert.equal(date(""), "尚无记录");
  assert.equal(date("0001-01-01T00:00:00Z"), "尚无记录");
  assert.equal(date("not-a-date"), "未知");
});

test("unixSeconds 单独处理秒级 Unix 时间戳", () => {
  const sec = 1795960073;
  assert.equal(unixSeconds(sec), new Date(sec * 1000).toLocaleString("zh-CN", { hour12: false }));
  assert.equal(unixSeconds(0), "尚无记录");
  assert.equal(unixSeconds(-1), "尚无记录");
  assert.equal(unixSeconds(undefined), "尚无记录");
  assert.equal(unixSeconds(Number.NaN), "尚无记录");
});

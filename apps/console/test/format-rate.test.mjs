import { test } from "node:test";
import assert from "node:assert/strict";
import {
  UNKNOWN_TEXT,
  byteRateOrNull,
  byteRateToMbps,
  formatBitRate,
  formatByteRate,
  formatMbps,
} from "../src/lib/format-rate.ts";

test("byteRateOrNull 与 formatByteRate 对缺失/非有限/负数返回 null 或未知，对 0 和正数按 1024 进制格式化", () => {
  assert.equal(UNKNOWN_TEXT, "未知");
  for (const bad of [null, undefined, Number.NaN, Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY, -1, -0.5]) {
    assert.equal(byteRateOrNull(bad), null);
    assert.equal(formatByteRate(bad), "未知");
  }
  assert.equal(byteRateOrNull(0), "0 B/s");
  assert.equal(formatByteRate(0), "0 B/s");
  assert.equal(byteRateOrNull(512), "512 B/s");
  assert.equal(formatByteRate(512), "512 B/s");
  assert.equal(byteRateOrNull(1024), "1.0 KiB/s");
  assert.equal(formatByteRate(1024), "1.0 KiB/s");
  assert.equal(byteRateOrNull(150 * 1024), "150 KiB/s");
  assert.equal(formatByteRate(150 * 1024), "150 KiB/s");
  assert.equal(byteRateOrNull(1024 * 1024 * 2.5), "2.5 MiB/s");
  assert.equal(formatByteRate(1024 * 1024 * 2.5), "2.5 MiB/s");
});

test("formatBitRate、formatMbps 与 byteRateToMbps 按 1000 进制与 8 倍换算", () => {
  for (const bad of [null, undefined, Number.NaN, Number.POSITIVE_INFINITY, -1]) {
    assert.equal(formatBitRate(bad), "未知");
    assert.equal(formatMbps(bad), "未知");
    assert.equal(byteRateToMbps(bad), null);
  }
  assert.equal(formatBitRate(0), "0 bps");
  assert.equal(formatBitRate(1500), "1.5 Kbps");
  assert.equal(formatMbps(0), "0 bps");
  assert.equal(formatMbps(94.3), "94.3 Mbps");
  assert.equal(byteRateToMbps(0), 0);
  assert.equal(byteRateToMbps(125000), 1);
});

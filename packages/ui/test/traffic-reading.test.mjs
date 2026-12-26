import { test } from "node:test";
import assert from "node:assert/strict";
import * as trafficUsage from "../src/traffic-usage.tsx";

test("trafficReading 有额度与不限额度时已用量均带单位", () => {
  const gib = 1024 ** 3;
  const limited = trafficUsage.trafficReading({ used: 7.9 * gib, quota: 300 * gib, unlimited: false });
  assert.equal(limited.text, "7.9 GiB / 300 GiB");

  const unlimited = trafficUsage.trafficReading({ used: 771.5 * gib, quota: 0, unlimited: true });
  assert.equal(unlimited.text, "771.5 GiB / 不限额度");

  const unknownQuota = trafficUsage.trafficReading({ used: 1024, quota: null, unlimited: false });
  assert.equal(unknownQuota.text, "1 KiB / 额度未知");

  const unknownUsed = trafficUsage.trafficReading({ used: null, quota: 1024, unlimited: false });
  assert.equal(unknownUsed.text, "未知 / 1 KiB");
});

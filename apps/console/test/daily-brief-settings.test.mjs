import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  buildNotifyDraft,
  buildNotifyPayload,
  isDailyBriefMissing,
  validateDailyBriefTime,
} from "../src/lib/notify-settings.ts";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");

const baseValue = {
  enabled: true,
  chat_id: "12345",
  api_base: "https://api.telegram.org",
  interactive_enabled: false,
  admin_tg_user_ids: [],
  gate_offline: true,
  user_quota_percent: 80,
  user_expiry_days: 7,
  source_expiry_days: 7,
  gate_expiry_days: 7,
  exit_expiry_days: 7,
};

test("isDailyBriefMissing 正确识别缺失、空时间与完整配置", () => {
  assert.equal(isDailyBriefMissing(undefined), true);
  assert.equal(isDailyBriefMissing(null), true);
  assert.equal(isDailyBriefMissing({}), true);
  assert.equal(isDailyBriefMissing({ enabled: true }), true);
  assert.equal(isDailyBriefMissing({ enabled: true, time: "   " }), true);
  assert.equal(isDailyBriefMissing({ time: "09:00" }), true);
  assert.equal(isDailyBriefMissing({ enabled: false, time: "09:00" }), false);
  assert.equal(isDailyBriefMissing({ enabled: true, time: "23:59" }), false);
});

test("缺失态不回填 09:00、不阻塞保存其他字段且不提交 daily_brief", () => {
  const draft = buildNotifyDraft({ ...baseValue, daily_brief: null });
  assert.equal(draft.daily_brief_time, "");
  assert.equal(draft.daily_brief_touched, false);
  assert.equal(validateDailyBriefTime(draft.daily_brief_time, { missing: true, touched: false }), "");

  const modified = { ...draft, chat_id: "67890" };
  const payload = buildNotifyPayload(modified, { ...baseValue, daily_brief: null }, []);
  assert.equal("daily_brief" in payload, false);
  assert.equal("daily_brief_touched" in payload, false);
  assert.equal(payload.chat_id, "67890");
});

test("缺失态用户主动修改后须校验时间并提交 daily_brief", () => {
  const draft = buildNotifyDraft({ ...baseValue, daily_brief: undefined });
  const toggled = { ...draft, daily_brief_enabled: true, daily_brief_touched: true };
  assert.ok(validateDailyBriefTime(toggled.daily_brief_time, { missing: true, touched: true }));

  const filled = { ...toggled, daily_brief_time: "08:30" };
  assert.equal(validateDailyBriefTime(filled.daily_brief_time, { missing: true, touched: true }), "");
  const payload = buildNotifyPayload(filled, { ...baseValue, daily_brief: undefined }, []);
  assert.deepEqual(payload.daily_brief, { enabled: true, time: "08:30" });
});

test("完整态正常回填并随保存提交 daily_brief", () => {
  const value = { ...baseValue, daily_brief: { enabled: true, time: "07:45" } };
  const draft = buildNotifyDraft(value);
  assert.equal(draft.daily_brief_enabled, true);
  assert.equal(draft.daily_brief_time, "07:45");
  const payload = buildNotifyPayload(draft, value, []);
  assert.deepEqual(payload.daily_brief, { enabled: true, time: "07:45" });
});

test("system-settings.tsx 中每日简报时间标签为纯字符串且受 enabled 控制禁用", () => {
  const src = fs.readFileSync(path.join(consoleDir, "src/components/system-settings.tsx"), "utf8");
  assert.match(src, /label="每日简报时间"/);
  assert.match(src, /name="daily_brief_time"[\s\S]{0,400}disabled=\{!f\.enabled\}/);
});

test("system-settings.tsx 中每日简报开关受 enabled 控制禁用", () => {
  const src = fs.readFileSync(path.join(consoleDir, "src/components/system-settings.tsx"), "utf8");
  assert.match(src, /<SwitchField[\s\S]{0,300}label="每日简报"[\s\S]{0,300}disabled=\{!f\.enabled\}/);
});

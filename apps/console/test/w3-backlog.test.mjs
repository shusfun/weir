import test from "node:test";
import assert from "node:assert/strict";

import { kernelEventTone } from "../src/lib/kernel-event-tone.ts";
import { dshStatusLabel, taskStatus } from "../src/lib/dsh-status-label.ts";
import { resolveNodeTestOutcome } from "../src/lib/node-test-outcome.ts";

test("dshStatusLabel 包含 blocked 中文标签且覆盖 taskStatus 全部键", () => {
  assert.equal(typeof dshStatusLabel.blocked, "string");
  assert.ok(dshStatusLabel.blocked.trim().length > 0, "blocked 标签不能为空");
  assert.match(dshStatusLabel.blocked, /[\u4e00-\u9fff]/, "blocked 标签应为中文");

  for (const [key, label] of Object.entries(taskStatus)) {
    assert.equal(dshStatusLabel[key], label, `dshStatusLabel 缺少或篡改 taskStatus 键：${key}`);
  }
});

test("kernelEventTone: 只有 crash 与 hot_users_failed 为 fail，start/recover 为正常色调，hot_users_fallback 不误用报错红", () => {
  assert.equal(kernelEventTone("stop"), "neutral");
  assert.notEqual(kernelEventTone("stop"), "fail");

  assert.equal(kernelEventTone("crash"), "fail");
  assert.equal(kernelEventTone("hot_users_failed"), "fail");

  assert.equal(kernelEventTone("hot_users_succeeded"), "hot");
  assert.equal(kernelEventTone("start"), "hot");
  assert.notEqual(kernelEventTone("start"), "restart");
  assert.notEqual(kernelEventTone("start"), "fail");
  assert.equal(kernelEventTone("recover"), "hot");
  assert.notEqual(kernelEventTone("recover"), "restart");
  assert.notEqual(kernelEventTone("recover"), "fail");
  // TimelineTone 暂无 warn（黄）色板，降级为重启暂用中性色避免误报红，不改 packages/ui
  assert.equal(kernelEventTone("hot_users_fallback"), "neutral");
  assert.notEqual(kernelEventTone("hot_users_fallback"), "restart");
  assert.notEqual(kernelEventTone("hot_users_fallback"), "fail");
  assert.equal(kernelEventTone("hot_users_attempted"), "unknown");
  assert.equal(kernelEventTone(undefined), "unknown");
  assert.equal(kernelEventTone(""), "unknown");
});

test("resolveNodeTestOutcome: 未知/超时/失败文案、色调与原因透出（含脱敏）", () => {
  const mask = (text, masked) => (masked ? text.replaceAll("203.0.113.9", "•••.•••.•••.•••") : text);

  // 1. 正在实测
  const busy = resolveNodeTestOutcome({ busy: true, error: "203.0.113.9 timeout" });
  assert.equal(busy.headText, "正在实测…");
  assert.equal(busy.isBusy, true);

  // 2. 未知（无 directError/error，结果 status=unknown）
  const unknown = resolveNodeTestOutcome({
    result: { status: "unknown", why: "连接 203.0.113.9 被重置" },
    masked: true,
    maskText: mask,
  });
  assert.equal(unknown.headText, "本次实测：未知");
  assert.equal(unknown.showReason, true);
  assert.equal(unknown.isTimeout, false);
  assert.equal(unknown.isFailedOrError, false);
  assert.equal(unknown.reasonTone, "text-[var(--weir-warn-ink)]");
  assert.equal(unknown.reasonText, "连接 •••.•••.•••.••• 被重置");

  // 3. 未知但原因缺失 → 兜底「未返回原因」
  const unknownEmpty = resolveNodeTestOutcome({
    result: { status: "unknown" },
  });
  assert.equal(unknownEmpty.headText, "本次实测：未知");
  assert.equal(unknownEmpty.reasonText, "未返回原因");

  // 4. 超时（来自 error 与来自 result.why）
  const errTimeout = resolveNodeTestOutcome({
    error: "dial tcp 203.0.113.9:443 i/o timeout",
    masked: true,
    maskText: mask,
  });
  assert.equal(errTimeout.headText, "本次实测：超时");
  assert.equal(errTimeout.isTimeout, true);
  assert.equal(errTimeout.isFailedOrError, true);
  assert.equal(errTimeout.reasonTone, "text-[var(--weir-bad-ink)]");
  assert.equal(errTimeout.dotFill, "var(--weir-bad)");
  assert.equal(errTimeout.reasonText, "dial tcp •••.•••.•••.•••:443 i/o timeout");

  const unknownTimeout = resolveNodeTestOutcome({
    result: { status: "unknown", why: "请求超时" },
    masked: false,
    maskText: mask,
  });
  assert.equal(unknownTimeout.headText, "本次实测：超时");
  assert.equal(unknownTimeout.reasonTone, "text-[var(--weir-warn-ink)]");
  assert.equal(unknownTimeout.reasonText, "请求超时");

  // 5. 失败（directError 优先于 error 和 result.why）
  const fail = resolveNodeTestOutcome({
    directError: "握手失败 203.0.113.9",
    error: "次要错误",
    result: { status: "passed", why: "旧原因" },
    masked: true,
    maskText: mask,
  });
  assert.equal(fail.headText, "本次实测：失败");
  assert.equal(fail.isFailedOrError, true);
  assert.equal(fail.isPassed, false);
  assert.equal(fail.reasonTone, "text-[var(--weir-bad-ink)]");
  assert.equal(fail.headClass, "text-[var(--weir-bad-ink)]");
  assert.equal(fail.reasonText, "握手失败 •••.•••.•••.•••");

  // 6. result.status === "failed"（无 directError/error）
  const resultFail = resolveNodeTestOutcome({
    result: { status: "failed", why: "证书校验失败", at: "2026-12-30T10:00:00Z", location: "gate" },
    formatTime: () => "10:00",
  });
  assert.equal(resultFail.showReason, true);
  assert.equal(resultFail.isFailedOrError, true);
  assert.equal(resultFail.reasonTone, "text-[var(--weir-bad-ink)]");
  assert.equal(resultFail.dotFill, "var(--weir-bad)");
  assert.equal(resultFail.reasonText, "证书校验失败");
  assert.equal(resultFail.headText, "10:00 · 在 VPS 上");

  // 7. 正常通过且无错误
  const passed = resolveNodeTestOutcome({
    result: { status: "passed", at: "2026-12-30T10:00:00Z", location: "center" },
    formatTime: () => "10:00",
  });
  assert.equal(passed.isPassed, true);
  assert.equal(passed.showReason, false);
  assert.equal(passed.reasonText, "");
  assert.equal(passed.headText, "10:00 · 在中心");
  assert.equal(passed.dotFill, "var(--weir-dot-line)");

  // 8. 无实测结果
  const empty = resolveNodeTestOutcome({});
  assert.equal(empty.headText, "还没有实测");
  assert.equal(empty.showReason, false);
  assert.equal(empty.isPassed, false);
});

import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

// 让 Node 原生 strip-only 测试能够解析 Vite 风格的无后缀相对导入。
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (
      (specifier.startsWith("./") || specifier.startsWith("../")) &&
      !/\.[a-z0-9]+$/i.test(specifier) &&
      context.parentURL?.startsWith("file:")
    ) {
      const parentDir = path.dirname(fileURLToPath(context.parentURL));
      for (const ext of [".ts", ".tsx", "/index.ts", "/index.tsx"]) {
        const candidate = path.join(parentDir, specifier + ext);
        if (fs.existsSync(candidate)) {
          return { url: pathToFileURL(candidate).href, shortCircuit: true };
        }
      }
    }
    return nextResolve(specifier, context);
  },
});

const {
  formatRestartWindowSummary,
  getPendingRestartWindowGates,
  hasRestartWindowFormErrors,
  restartWindowFormToSettings,
  restartWindowSettingsToForm,
  validateRestartWindowForm,
} = await import("../src/lib/restart-window-form.ts");

test("restartWindowSettingsToForm 与 restartWindowFormToSettings 互转", () => {
  const autoForm = restartWindowSettingsToForm({
    enabled: true,
    max_wait_minutes: 30,
    threshold: null,
  });
  assert.deepEqual(autoForm, {
    enabled: true,
    maxWaitMinutes: "30",
    thresholdMode: "auto",
    threshold: "",
  });
  assert.deepEqual(restartWindowFormToSettings(autoForm), {
    enabled: true,
    max_wait_minutes: 30,
    threshold: null,
  });

  // 即使 threshold 里残留了 0 或旧数字，切回 auto 模式后仍必须提交 null
  assert.deepEqual(
    restartWindowFormToSettings({
      enabled: true,
      maxWaitMinutes: "45",
      thresholdMode: "auto",
      threshold: "0",
    }),
    { enabled: true, max_wait_minutes: 45, threshold: null },
  );
  assert.deepEqual(
    restartWindowFormToSettings({
      enabled: false,
      maxWaitMinutes: "1",
      thresholdMode: "auto",
      threshold: "120",
    }),
    { enabled: false, max_wait_minutes: 1, threshold: null },
  );

  // 固定连接数支持 0 和 100000 边界值
  const fixedZeroForm = restartWindowSettingsToForm({
    enabled: true,
    max_wait_minutes: 240,
    threshold: 0,
  });
  assert.deepEqual(fixedZeroForm, {
    enabled: true,
    maxWaitMinutes: "240",
    thresholdMode: "fixed",
    threshold: "0",
  });
  assert.deepEqual(restartWindowFormToSettings(fixedZeroForm), {
    enabled: true,
    max_wait_minutes: 240,
    threshold: 0,
  });

  assert.deepEqual(
    restartWindowFormToSettings({
      enabled: true,
      maxWaitMinutes: "15",
      thresholdMode: "fixed",
      threshold: "100000",
    }),
    { enabled: true, max_wait_minutes: 15, threshold: 100000 },
  );
});

test("validateRestartWindowForm 校验最长等待与固定连接数边界", () => {
  const waitCases = [
    ["", "请输入最长等待分钟数"],
    ["   ", "请输入最长等待分钟数"],
    ["0", "最长等待须在 1–240 分钟之间"],
    ["241", "最长等待须在 1–240 分钟之间"],
    ["-5", "最长等待须为 1–240 之间的整数"],
    ["10.5", "最长等待须为 1–240 之间的整数"],
    ["1e2", "最长等待须为 1–240 之间的整数"],
    ["abc", "最长等待须为 1–240 之间的整数"],
  ];
  for (const [maxWaitMinutes, expected] of waitCases) {
    const errors = validateRestartWindowForm({
      enabled: true,
      maxWaitMinutes,
      thresholdMode: "auto",
      threshold: "",
    });
    assert.equal(errors.maxWaitMinutes, expected, `maxWaitMinutes=${JSON.stringify(maxWaitMinutes)}`);
    assert.equal(errors.threshold, "");
    assert.equal(hasRestartWindowFormErrors(errors), true);
    assert.throws(
      () =>
        restartWindowFormToSettings({
          enabled: true,
          maxWaitMinutes,
          thresholdMode: "auto",
          threshold: "",
        }),
      new RegExp(expected),
    );
  }

  const thresholdCases = [
    ["", "请输入固定连接数阈值"],
    ["   ", "请输入固定连接数阈值"],
    ["100001", "固定连接数须在 0–100000 之间"],
    ["-1", "固定连接数须为 0–100000 之间的整数"],
    ["3.5", "固定连接数须为 0–100000 之间的整数"],
    ["abc", "固定连接数须为 0–100000 之间的整数"],
  ];
  for (const [threshold, expected] of thresholdCases) {
    const errors = validateRestartWindowForm({
      enabled: true,
      maxWaitMinutes: "30",
      thresholdMode: "fixed",
      threshold,
    });
    assert.equal(errors.maxWaitMinutes, "");
    assert.equal(errors.threshold, expected, `threshold=${JSON.stringify(threshold)}`);
    assert.equal(hasRestartWindowFormErrors(errors), true);
    assert.throws(
      () =>
        restartWindowFormToSettings({
          enabled: true,
          maxWaitMinutes: "30",
          thresholdMode: "fixed",
          threshold,
        }),
      new RegExp(expected),
    );
  }

  // auto 模式下忽略隐藏的非法固定连接数文本
  const autoWithJunk = validateRestartWindowForm({
    enabled: true,
    maxWaitMinutes: "30",
    thresholdMode: "auto",
    threshold: "invalid",
  });
  assert.equal(hasRestartWindowFormErrors(autoWithJunk), false);
});

test("getPendingRestartWindowGates 仅筛出 active + pending + restart_window 非空的 VPS", () => {
  const rw = {
    revision: 5,
    since: "2026-12-28T10:00:00Z",
    eta: "2026-12-28T10:30:00Z",
    reason: "restart",
    active_connections: 3,
    threshold: 1,
  };
  const gates = [
    { id: 1, name: "g-pending", status: "active", state: "pending", restart_window: rw },
    { id: 2, name: "g-applied", status: "active", state: "applied", restart_window: rw },
    { id: 3, name: "g-revoked", status: "revoked", state: "pending", restart_window: rw },
    { id: 4, name: "g-null-rw", status: "active", state: "pending", restart_window: null },
    { id: 5, name: "g-undef-rw", status: "active", state: "pending" },
  ];
  assert.deepEqual(
    getPendingRestartWindowGates(gates).map((g) => g.id),
    [1],
  );
  assert.deepEqual(getPendingRestartWindowGates(undefined), []);
  assert.deepEqual(getPendingRestartWindowGates(null), []);
});

test("formatRestartWindowSummary 区分关闭、0 台、多台与未知", () => {
  assert.deepEqual(
    formatRestartWindowSummary({ enabled: false, max_wait_minutes: 30, threshold: null }, 2),
    { text: "立即下发", tone: "plain" },
  );
  assert.deepEqual(
    formatRestartWindowSummary({ enabled: true, max_wait_minutes: 30, threshold: null }, 0),
    { text: "等待低峰，最长 30 分钟 · 0 台待生效", tone: "plain" },
  );
  assert.deepEqual(
    formatRestartWindowSummary({ enabled: true, max_wait_minutes: 45, threshold: 5 }, 2),
    { text: "等待低峰，最长 45 分钟 · 2 台待生效", tone: "warn" },
  );
  assert.deepEqual(
    formatRestartWindowSummary({ enabled: true, max_wait_minutes: 30, threshold: null }, null),
    { text: "等待低峰，最长 30 分钟 · 待生效台数未知", tone: "plain" },
  );
  assert.deepEqual(
    formatRestartWindowSummary({ enabled: true, max_wait_minutes: Number.NaN, threshold: null }, null),
    { text: "等待低峰，最长 未知 分钟 · 待生效台数未知", tone: "plain" },
  );
});

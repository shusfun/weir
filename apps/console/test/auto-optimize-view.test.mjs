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

const autoOptimizeMod = await import("../src/lib/auto-optimize.ts");
const autoOptimizeFormatMod = await import("../src/lib/auto-optimize-format.ts");
const autoOptimizeFormMod = await import("../src/lib/auto-optimize-form.ts");
const { canRevokeAutoOptimizeRun, STEP_UNMEASURED_TOOLTIP } = autoOptimizeMod;
const {
  autoOptimizeCounts24hItems,
  autoOptimizeModeLabel,
  autoOptimizePendingDraftsText,
  autoOptimizeStatusMeta,
  describeAutoOptimizeOverview,
  filterAutoOptimizeRuns,
  formatAutoOptimizeCounts24h,
  formatAutoOptimizeSettingsSummary,
  formatAutoOptimizeStepTitles,
  formatPoolCount,
  isPoolsUnknown,
  parseAutoOptimizeTarget,
  stepKindLabel,
  stepVerificationLabel,
  stepVerificationMeta,
  summarizeAutoOptimizeCounts24h,
} = autoOptimizeFormatMod;
const {
  autoOptimizeFormToSettings,
  autoOptimizeSettingsToForm,
  hasAutoOptimizeFormErrors,
  validateAutoOptimizeForm,
} = autoOptimizeFormMod;

test("autoOptimizeStatusMeta 覆盖全部 8 种已知状态与未知值", () => {
  assert.deepEqual(autoOptimizeStatusMeta("shadow_recorded"), { label: "影子记录", tone: "neutral" });
  assert.deepEqual(autoOptimizeStatusMeta("blocked"), { label: "已拦下", tone: "warn" });
  assert.deepEqual(autoOptimizeStatusMeta("applied"), { label: "已执行", tone: "ok" });
  assert.deepEqual(autoOptimizeStatusMeta("rolled_back"), { label: "已回退", tone: "bad" });
  assert.deepEqual(autoOptimizeStatusMeta("rollback_failed"), { label: "回退失败", tone: "bad" });
  assert.deepEqual(autoOptimizeStatusMeta("revoking"), { label: "撤销中", tone: "info" });
  assert.deepEqual(autoOptimizeStatusMeta("revoked"), { label: "已撤销", tone: "neutral" });
  assert.deepEqual(autoOptimizeStatusMeta("revoke_failed"), { label: "撤销失败", tone: "bad" });

  for (const unknown of ["", null, undefined, "pending", "unknown_status"]) {
    assert.deepEqual(autoOptimizeStatusMeta(unknown), { label: "未知", tone: "neutral" });
  }
});

test("autoOptimizeModeLabel 映射模式文案", () => {
  assert.equal(autoOptimizeModeLabel("off"), "关闭");
  assert.equal(autoOptimizeModeLabel("shadow"), "影子");
  assert.equal(autoOptimizeModeLabel("auto"), "自动");
  assert.equal(autoOptimizeModeLabel("invalid"), "未知");
  assert.equal(autoOptimizeModeLabel(null), "未知");
  assert.equal(autoOptimizeModeLabel(undefined), "未知");
});

test("计数文案与池未知态：null 显示未知，0 显示 0 份", () => {
  assert.equal(autoOptimizePendingDraftsText(null), "未知");
  assert.equal(autoOptimizePendingDraftsText(undefined), "未知");
  assert.equal(autoOptimizePendingDraftsText(-1), "未知");
  assert.equal(autoOptimizePendingDraftsText(1.5), "未知");
  assert.equal(autoOptimizePendingDraftsText(0), "0 份");
  assert.equal(autoOptimizePendingDraftsText(4), "4 份");

  assert.equal(isPoolsUnknown(null), true);
  assert.equal(isPoolsUnknown(undefined), true);
  assert.equal(isPoolsUnknown([]), false);
  assert.equal(formatPoolCount(null), "未知");
  assert.equal(formatPoolCount(0), "0");
  assert.equal(formatPoolCount(3), "3");
});

test("24 小时汇总：回退 = rolled_back + rollback_failed，撤销中/已撤销/未知状态覆盖正数/0/null/缺失", () => {
  assert.deepEqual(
    summarizeAutoOptimizeCounts24h({
      shadow: 5,
      applied: 2,
      rolled_back: 1,
      rollback_failed: 2,
      blocked: 4,
      revoking: 3,
      revoked: 1,
      revoke_failed: 2,
      unknown: 6,
    }),
    { shadow: 5, executed: 2, rolledBack: 3, blocked: 4, revokeFailed: 2, revoking: 3, revoked: 1, unknown: 6 },
  );
  // 全部为正数
  assert.equal(
    formatAutoOptimizeCounts24h({
      shadow: 5,
      applied: 2,
      rolled_back: 1,
      rollback_failed: 2,
      blocked: 4,
      revoking: 3,
      revoked: 1,
      revoke_failed: 2,
      unknown: 6,
    }),
    "影子 5 · 执行 2 · 回退 3 · 拦下 4 · 撤销失败 2 · 撤销中 3 · 已撤销 1 · 未知状态 6",
  );
  // 全部为 0：条件 3 项隐藏
  assert.equal(
    formatAutoOptimizeCounts24h({
      shadow: 0,
      applied: 0,
      rolled_back: 0,
      rollback_failed: 0,
      blocked: 0,
      revoking: 0,
      revoked: 0,
      revoke_failed: 0,
      unknown: 0,
    }),
    "影子 0 · 执行 0 · 回退 0 · 拦下 0 · 撤销失败 0",
  );
  // counts 为 null：全部显示未知（含条件 3 项）
  assert.equal(
    formatAutoOptimizeCounts24h(null),
    "影子 未知 · 执行 未知 · 回退 未知 · 拦下 未知 · 撤销失败 未知 · 撤销中 未知 · 已撤销 未知 · 未知状态 未知",
  );
  // 字段缺失（老版本中心）：缺失项不落 0、不隐藏
  assert.equal(
    formatAutoOptimizeCounts24h({ shadow: 0, applied: 0, rolled_back: 1, blocked: 0 }),
    "影子 0 · 执行 0 · 回退 未知 · 拦下 0 · 撤销失败 未知 · 撤销中 未知 · 已撤销 未知 · 未知状态 未知",
  );
  // 混合：null 显示未知，0 隐藏，正数显示
  assert.equal(
    formatAutoOptimizeCounts24h({
      shadow: 0,
      applied: 0,
      rolled_back: 0,
      rollback_failed: 0,
      blocked: 0,
      revoking: null,
      revoked: 0,
      revoke_failed: null,
      unknown: 2,
    }),
    "影子 0 · 执行 0 · 回退 0 · 拦下 0 · 撤销失败 未知 · 撤销中 未知 · 未知状态 2",
  );
  // autoOptimizeCounts24hItems 单一真源返回结构
  assert.deepEqual(
    autoOptimizeCounts24hItems({
      shadow: 1,
      applied: 0,
      rolled_back: 0,
      rollback_failed: 0,
      blocked: 0,
      revoking: null,
      revoked: 2,
      revoke_failed: 0,
      unknown: 0,
    }),
    [
      { label: "影子", value: 1, text: "影子 1" },
      { label: "执行", value: 0, text: "执行 0" },
      { label: "回退", value: 0, text: "回退 0" },
      { label: "拦下", value: 0, text: "拦下 0" },
      { label: "撤销失败", value: 0, text: "撤销失败 0" },
      { label: "撤销中", value: null, text: "撤销中 未知" },
      { label: "已撤销", value: 2, text: "已撤销 2" },
    ],
  );
});

test("stepVerificationLabel / stepVerificationMeta 映射实测状态与未实测提示", () => {
  assert.equal(stepVerificationLabel({ verified: "measured" }), "已实测");
  assert.equal(stepVerificationLabel({ verified: "unmeasured" }), "未实测");
  for (const step of [{ verified: "" }, {}, { verified: "pending" }, null, undefined]) {
    assert.equal(stepVerificationLabel(step), "未知");
  }

  assert.deepEqual(stepVerificationMeta({ verified: "measured" }), { label: "已实测", tone: "ok" });
  assert.deepEqual(stepVerificationMeta({ verified: "unmeasured" }), {
    label: "未实测",
    tone: "neutral",
    tooltip: STEP_UNMEASURED_TOOLTIP,
  });
  for (const step of [{ verified: "" }, {}, { verified: "pending" }, null, undefined]) {
    assert.deepEqual(stepVerificationMeta(step), { label: "未知", tone: "neutral" });
  }
});

test("stepKindLabel 区分 shadow 采纳与晋升，实测状态只交给徽章", () => {
  assert.equal(
    stepKindLabel({ action: "edge.pool.adopt_candidate", title: "采纳优选候选", verified: "unmeasured" }),
    "shadow 采纳",
  );
  assert.equal(
    stepKindLabel({ action: "edge.pool.adopt_candidate", title: "晋升优选候选", verified: "measured" }),
    "晋升",
  );
  assert.equal(
    stepKindLabel({ action: "edge.pool.adopt_candidate", title: "采纳优选候选" }),
    "采纳优选候选",
  );
  assert.equal(
    stepKindLabel({ action: "edge.pool.adopt_candidate", title: "采纳优选候选", verified: "" }),
    "采纳优选候选",
  );
  assert.equal(
    stepKindLabel({ action: "host.repair", title: "宿主修复", verified: "measured" }),
    "宿主修复",
  );
  assert.equal(stepKindLabel({ action: "edge.enable", title: "" }), "edge.enable");
  assert.equal(stepKindLabel(null), "未知");
});

test("filterAutoOptimizeRuns：回退不含 revoke_failed，已执行包含 revoke_failed", () => {
  const sample = [
    { id: "1", mode: "shadow", status: "shadow_recorded" },
    { id: "2", mode: "auto", status: "applied" },
    { id: "3", mode: "auto", status: "revoked" },
    { id: "4", mode: "auto", status: "revoke_failed" },
    { id: "5", mode: "auto", status: "rolled_back" },
    { id: "6", mode: "auto", status: "rollback_failed" },
    { id: "7", mode: "auto", status: "blocked" },
  ];
  const ids = (filter) => filterAutoOptimizeRuns(sample, filter).map((r) => r.id);

  assert.deepEqual(ids("all"), ["1", "2", "3", "4", "5", "6", "7"]);
  assert.deepEqual(ids("shadow"), ["1"]);
  assert.deepEqual(ids("executed"), ["2", "3", "4"]);
  assert.deepEqual(ids("rollback"), ["5", "6"]);
  assert.deepEqual(ids("blocked"), ["7"]);
  assert.deepEqual(filterAutoOptimizeRuns(null, "all"), []);
});

test("parseAutoOptimizeTarget 解析 gate/node 为对象引用，其余原样，空为未知", () => {
  assert.deepEqual(parseAutoOptimizeTarget("gate:3"), { kind: "object", ref: { type: "gate", id: 3 } });
  assert.deepEqual(parseAutoOptimizeTarget("node:12"), { kind: "object", ref: { type: "node", id: 12 } });
  assert.deepEqual(parseAutoOptimizeTarget("group:2:5"), { kind: "text", text: "group:2:5" });
  assert.deepEqual(parseAutoOptimizeTarget("pool:daily:1"), { kind: "text", text: "pool:daily:1" });
  assert.deepEqual(parseAutoOptimizeTarget("gate:0"), { kind: "text", text: "gate:0" });
  assert.deepEqual(parseAutoOptimizeTarget("gate:abc"), { kind: "text", text: "gate:abc" });
  assert.deepEqual(parseAutoOptimizeTarget(""), { kind: "unknown", text: "未知" });
  assert.deepEqual(parseAutoOptimizeTarget("   "), { kind: "unknown", text: "未知" });
  assert.deepEqual(parseAutoOptimizeTarget(null), { kind: "unknown", text: "未知" });
  assert.deepEqual(parseAutoOptimizeTarget(undefined), { kind: "unknown", text: "未知" });
});

test("步骤标题与设置行尾摘要", () => {
  assert.equal(formatAutoOptimizeStepTitles(null), "未知");
  assert.equal(formatAutoOptimizeStepTitles([]), "无步骤");
  assert.equal(
    formatAutoOptimizeStepTitles([
      { action: "edge.pool.adopt_candidate", title: "补入优选候选", args: null },
      { action: "edge.enable", title: "", args: null },
    ]),
    "补入优选候选 · edge.enable",
  );

  assert.deepEqual(formatAutoOptimizeSettingsSummary({ mode: "auto" }, { open: true }), {
    text: "熔断中 · 自动",
    tone: "bad",
  });
  assert.deepEqual(formatAutoOptimizeSettingsSummary({ mode: "auto" }, { open: false }), {
    text: "自动执行",
    tone: "warn",
  });
  assert.deepEqual(formatAutoOptimizeSettingsSummary({ mode: "shadow" }, null), {
    text: "影子模式",
    tone: "plain",
  });
  assert.deepEqual(formatAutoOptimizeSettingsSummary({ mode: "off" }, null), {
    text: "关闭",
    tone: "plain",
  });
});

test("设置表单互转与边界校验", () => {
  const settings = {
    mode: "shadow",
    hourly_limit: 3,
    target_cooldown_minutes: 30,
    circuit_threshold: 2,
    min_independent_gates: 2,
    revision: "rev-1",
  };
  const form = autoOptimizeSettingsToForm(settings);
  assert.equal(hasAutoOptimizeFormErrors(validateAutoOptimizeForm(form)), false);
  assert.deepEqual(autoOptimizeFormToSettings(form, "rev-1"), settings);

  const bad = validateAutoOptimizeForm({
    mode: "bogus",
    hourlyLimit: "11",
    targetCooldownMinutes: "4",
    circuitThreshold: "0",
    minIndependentGates: "2.5",
  });
  assert.ok(bad.mode);
  assert.ok(bad.hourlyLimit);
  assert.ok(bad.targetCooldownMinutes);
  assert.ok(bad.circuitThreshold);
  assert.ok(bad.minIndependentGates);
  assert.throws(() => autoOptimizeFormToSettings({ ...form, targetCooldownMinutes: "1441" }, "rev-1"));
});

test("revoking 状态文案与可撤销判定", () => {
  assert.deepEqual(autoOptimizeStatusMeta("revoking"), { label: "撤销中", tone: "info" });
  assert.equal(typeof canRevokeAutoOptimizeRun, "function", "缺少 canRevokeAutoOptimizeRun 导出");
  assert.equal(canRevokeAutoOptimizeRun({ status: "applied" }), true);
  assert.equal(canRevokeAutoOptimizeRun({ status: "revoking" }), false);
  assert.equal(canRevokeAutoOptimizeRun({ status: "revoked" }), false);
  assert.equal(canRevokeAutoOptimizeRun({ status: "revoke_failed" }), false);
  assert.equal(canRevokeAutoOptimizeRun({ status: "shadow_recorded" }), false);
  assert.equal(canRevokeAutoOptimizeRun({ status: "blocked" }), false);
  assert.equal(canRevokeAutoOptimizeRun({ status: "rolled_back" }), false);
  assert.equal(canRevokeAutoOptimizeRun({ status: "rollback_failed" }), false);
  assert.equal(canRevokeAutoOptimizeRun(null), false);

  const sample = [
    { id: "1", mode: "auto", status: "applied" },
    { id: "2", mode: "auto", status: "revoking" },
    { id: "3", mode: "auto", status: "revoked" },
    { id: "4", mode: "auto", status: "rolled_back" },
  ];
  assert.deepEqual(
    filterAutoOptimizeRuns(sample, "executed").map((r) => r.id),
    ["1", "2", "3"],
  );
  assert.deepEqual(
    filterAutoOptimizeRuns(sample, "rollback").map((r) => r.id),
    ["4"],
  );
});

test("未知 mode 在表单转换时不回落为 off，总览各 null 字段显式展示未知与错误原因", () => {
  const unknownForm = autoOptimizeSettingsToForm({
    mode: "unknown_mode",
    hourly_limit: 3,
    target_cooldown_minutes: 30,
    circuit_threshold: 2,
    min_independent_gates: 2,
    revision: "rev-x",
  });
  assert.equal(unknownForm.mode, "");
  assert.ok(validateAutoOptimizeForm(unknownForm).mode);

  assert.equal(typeof describeAutoOptimizeOverview, "function", "缺少 describeAutoOptimizeOverview 导出");
  const view = describeAutoOptimizeOverview({
    mode: null,
    min_independent_gates: null,
    settings_error: "settings read failed",
    pools: null,
    pools_error: "pools read failed",
    circuit: null,
    circuit_error: "circuit read failed",
    runs: null,
    runs_error: "runs read failed",
    counts_24h: null,
    pending_drafts: null,
    pending_drafts_error: "drafts read failed",
  });
  assert.equal(view.mode.label, "未知");
  assert.equal(view.mode.error, "settings read failed");
  assert.equal(view.minIndependentGatesText, "未知");
  assert.equal(view.poolsUnknown, true);
  assert.equal(view.poolsError, "pools read failed");
  assert.equal(view.circuit.status, "unknown");
  assert.equal(view.circuit.label, "未知");
  assert.equal(view.circuit.error, "circuit read failed");
  assert.equal(view.runsUnknown, true);
  assert.equal(view.runsError, "runs read failed");
  assert.equal(view.shadowRuns, null);
  assert.equal(view.executedRuns, null);
  assert.equal(view.pendingDraftsText, "未知");
  assert.equal(view.pendingDraftsError, "drafts read failed");

  const okView = describeAutoOptimizeOverview({
    mode: "off",
    min_independent_gates: 2,
    settings_error: "",
    pools: [],
    pools_error: "",
    circuit: { open: false, consecutive_failures: 0, opened_at: null, reason: "", last_run_id: "" },
    circuit_error: "",
    runs: { shadow: [], executed: [] },
    runs_error: "",
    counts_24h: {
      shadow: 0,
      applied: 0,
      rolled_back: 0,
      rollback_failed: 0,
      blocked: 0,
      revoking: 0,
      revoked: 0,
      revoke_failed: 0,
      unknown: 0,
    },
    pending_drafts: 0,
    pending_drafts_error: "",
  });
  assert.equal(okView.mode.label, "关闭");
  assert.equal(okView.minIndependentGatesText, "2");
  assert.equal(okView.circuit.status, "closed");
  assert.equal(okView.circuit.label, "未熔断");
  assert.equal(okView.runsUnknown, false);
  assert.equal(okView.pendingDraftsText, "0 份");
});

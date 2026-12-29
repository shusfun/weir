import { test } from "node:test";
import assert from "node:assert/strict";
import {
  draftBannerProgress,
  filterGates,
  gateConnectionBadgeMeta,
  gateFolderStatus,
  gateNeedsAttention,
  gateStateCorruptWarning,
  isGateOnline,
  kernelDownloadProgress,
  kernelUpgradeImpact,
  splitFolderTags,
  summarizeGates,
} from "../src/lib/lines-view.ts";

test("splitFolderTags 默认只保留异常与到期标签，其余归入悬停组", () => {
  const input = [
    { id: "expired", label: "已到期", tone: "bad" },
    { id: "cert", label: "证书 3d", tone: "warn" },
    { id: "scout", label: "Scout", tone: "info" },
    { id: "spec", label: "2C·2G", tone: "neutral" },
    { id: "laya", label: "Laya 推理中", tone: "ok" },
    { id: "plain", label: "无色调" },
  ];
  const { urgent, meta } = splitFolderTags(input);
  assert.deepEqual(
    urgent.map((t) => t.id),
    ["expired", "cert"],
  );
  assert.deepEqual(
    meta.map((t) => t.id),
    ["scout", "spec", "laya", "plain"],
  );
});

test("splitFolderTags 处理空数组", () => {
  assert.deepEqual(splitFolderTags([]), { urgent: [], meta: [] });
});

test("draftBannerProgress 使用后端 impact 且不臆测重启状态", () => {
  assert.equal(draftBannerProgress(null), "");
  assert.equal(draftBannerProgress({ origin: "admin_chat" }), "dsh 已起草");
  assert.equal(
    draftBannerProgress({ origin: "laya_remediation", impact: { restarts_kernel: false } }),
    "Laya 自愈起草 · 不会重启内核",
  );
  assert.equal(
    draftBannerProgress({ origin: "ops_analysis", danger: true, impact: { restarts_kernel: true } }),
    "后台分析起草 · 会重启内核 · 高影响操作",
  );
  assert.equal(
    draftBannerProgress({ origin: "security_event", impact: { restarts_kernel: null } }),
    "安全事件起草",
  );
  assert.equal(draftBannerProgress({ origin: "unknown_origin" }), "待确认草稿");
});

test("kernelUpgradeImpact 区分未上报、无需升级与需要重启", () => {
  const names = { xray: "Xray", "sing-box": "sing-box" };
  assert.deepEqual(kernelUpgradeImpact(null, [], names), { text: "未上报运行版本", tone: "unknown" });
  assert.deepEqual(kernelUpgradeImpact(undefined, ["xray"], names), { text: "未上报运行版本", tone: "unknown" });
  assert.deepEqual(kernelUpgradeImpact({ xray: "26.3.27" }, [], names), { text: "无需升级", tone: "muted" });
  assert.deepEqual(kernelUpgradeImpact({ xray: "26.3.27", "sing-box": "1.14.4" }, ["sing-box"], names), {
    text: "sing-box 重启一次",
    tone: "warn",
  });
  assert.deepEqual(kernelUpgradeImpact({ xray: "25.12.8", "sing-box": "1.14.4" }, ["xray", "sing-box"], names), {
    text: "Xray、sing-box 重启一次",
    tone: "warn",
  });
});

test("kernelDownloadProgress 校验边界并诚实处理未知总大小", () => {
  assert.deepEqual(kernelDownloadProgress(null), {
    known: false,
    value: null,
    max: null,
    percent: null,
    valueText: "大小未知",
  });
  assert.deepEqual(kernelDownloadProgress({ done: 100, total: 0 }), {
    known: false,
    value: null,
    max: null,
    percent: null,
    valueText: "大小未知",
  });
  assert.deepEqual(kernelDownloadProgress({ done: Number.NaN, total: 100 }), {
    known: false,
    value: null,
    max: null,
    percent: null,
    valueText: "大小未知",
  });
  assert.deepEqual(kernelDownloadProgress({ done: 0, total: 100 }), {
    known: true,
    value: 0,
    max: 100,
    percent: 0,
    valueText: "0%",
  });
  assert.deepEqual(kernelDownloadProgress({ done: 65, total: 100 }), {
    known: true,
    value: 65,
    max: 100,
    percent: 65,
    valueText: "65%",
  });
  assert.deepEqual(kernelDownloadProgress({ done: 150, total: 100 }), {
    known: true,
    value: 100,
    max: 100,
    percent: 100,
    valueText: "100%",
  });
});

test("isGateOnline、summarizeGates、filterGates、gateFolderStatus 在 object_state 与 online 矛盾时口径完全一致", () => {
  const gates = [
    {
      id: 1,
      name: "vps-online",
      status: "active",
      online: true,
      state: "applied",
      object_state: { status: "ok", label: "在线" },
    },
    {
      id: 2,
      name: "vps-stale-drift",
      status: "active",
      // 模拟陈旧 SSE telemetry 覆盖为 online: true，而 object_state 已是 stale
      online: true,
      state: "applied",
      object_state: { status: "stale", label: "离线" },
    },
    {
      id: 3,
      name: "vps-pending-online",
      status: "active",
      online: false,
      state: "pending",
      object_state: { status: "pending", label: "待生效" },
    },
    {
      id: 4,
      name: "vps-failed-online",
      status: "active",
      online: true,
      state: "failed",
      object_state: { status: "failed", label: "应用失败" },
    },
    {
      id: 5,
      name: "vps-no-state-fallback",
      status: "active",
      online: false,
      state: "applied",
    },
  ];

  assert.equal(isGateOnline(gates[0]), true);
  assert.equal(isGateOnline(gates[1]), false);
  assert.equal(isGateOnline(gates[2]), true);
  assert.equal(isGateOnline(gates[3]), true);
  assert.equal(isGateOnline(gates[4]), false);

  assert.deepEqual(gateFolderStatus(gates[0]), null);
  assert.deepEqual(gateFolderStatus(gates[1]), { tone: "warn", text: "离线" });
  assert.deepEqual(gateFolderStatus(gates[2]), { tone: "warn", text: "待生效" });
  assert.deepEqual(gateFolderStatus(gates[3]), { tone: "bad", text: "应用失败" });
  assert.deepEqual(gateFolderStatus(gates[4]), { tone: "warn", text: "离线" });

  assert.equal(gateNeedsAttention(gates[0]), false);
  assert.equal(gateNeedsAttention(gates[1]), true);
  assert.equal(gateNeedsAttention(gates[2]), true);
  assert.equal(gateNeedsAttention(gates[3]), true);
  assert.equal(gateNeedsAttention(gates[4]), true);

  const summary = summarizeGates(gates);
  assert.deepEqual(summary, {
    total: 5,
    online: 3,
    offline: 2,
    attention: 4,
    expiring: 0,
    traffic: 0,
  });

  assert.deepEqual(
    filterGates(gates, "online", "").map((g) => g.id),
    [1, 3, 4],
  );
  assert.deepEqual(
    filterGates(gates, "offline", "").map((g) => g.id),
    [2, 5],
  );
  assert.deepEqual(
    filterGates(gates, "attention", "").map((g) => g.id),
    [2, 3, 4, 5],
  );
  assert.equal(filterGates(gates, "online", "").length, summary.online);
  assert.equal(filterGates(gates, "offline", "").length, summary.offline);
  assert.equal(filterGates(gates, "attention", "").length, summary.attention);
  assert.deepEqual(
    filterGates(gates, "all", "drift").map((g) => g.id),
    [2],
  );
});

test("gateConnectionBadgeMeta 统一在线、离线、待生效、应用失败、已撤销与未知徽标语义", () => {
  assert.deepEqual(gateConnectionBadgeMeta({ status: "revoked", online: false, state: "revoked" }), {
    label: "已撤销",
    tone: "neutral",
    lamp: "off",
  });
  assert.deepEqual(gateConnectionBadgeMeta({ status: "active", online: true, state: "failed" }), {
    label: "应用失败",
    tone: "bad",
    lamp: "bad",
  });
  const corruptGate = {
    status: "active",
    online: true,
    state: "applied",
    object_state: {
      status: "ok",
      label: "在线",
      warnings: [{ code: "gate_state_corrupt", label: "状态损坏", reason: "已隔离" }],
    },
  };
  assert.deepEqual(gateConnectionBadgeMeta(corruptGate), { label: "在线", tone: "ok", lamp: "ok" });
  assert.deepEqual(gateStateCorruptWarning(corruptGate), {
    code: "gate_state_corrupt",
    label: "状态损坏",
    reason: "已隔离",
  });
  assert.equal(gateNeedsAttention(corruptGate), true);
  assert.deepEqual(
    gateConnectionBadgeMeta({ status: "active", online: true, state: "applied", object_state: { status: "stale" } }),
    { label: "离线", tone: "warn", lamp: "warn" },
  );
  assert.deepEqual(gateConnectionBadgeMeta({ status: "active", online: true, state: "pending" }), {
    label: "待生效",
    tone: "warn",
    lamp: "warn",
  });
  assert.deepEqual(
    gateConnectionBadgeMeta({ status: "active", online: true, state: "applied", object_state: { status: "ok" } }),
    { label: "在线", tone: "ok", lamp: "ok" },
  );
  assert.deepEqual(gateConnectionBadgeMeta({ status: "active", online: false, state: "pending" }), {
    label: "离线",
    tone: "warn",
    lamp: "warn",
  });
});

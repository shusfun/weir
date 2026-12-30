import { test } from "node:test";
import assert from "node:assert/strict";
import { GATE_BLOCK_META, gateBlockStatus, resolveNodeGateBlock } from "../src/lib/gate-block.ts";
import { isNodeUsable, nodeStatus } from "../src/lib/core.ts";
import { classifyCatalogReach } from "../src/lib/object-detail.ts";

const TIERS = [
  ["offline", "VPS 离线", "warn", "所属 VPS 离线"],
  ["unreported", "VPS 未上报", "warn", "所属 VPS 未上报"],
  ["revoked", "VPS 已撤销", "off", "所属 VPS 已撤销"],
  ["deleted", "VPS 已删除", "off", "所属 VPS 已删除"],
  ["failed", "VPS 应用失败", "bad", "所属 VPS 应用失败"],
  ["pending", "VPS 待生效", "info", "所属 VPS 待生效"],
  ["restart_window", "VPS 待低峰生效", "info", "所属 VPS 待低峰生效"],
];

test("GATE_BLOCK_META 与 nodeStatus 穷举七档阻断且不将 pending/restart_window/failed 误标离线", () => {
  assert.equal(Object.keys(GATE_BLOCK_META).length, 7);

  const onlineGate = { id: 1, status: "active", online: true };
  const offlineFlagGate = { id: 2, status: "active", online: false };

  for (const [tier, expectedLabel, expectedTone, expectedControl] of TIERS) {
    assert.ok(GATE_BLOCK_META[tier], `缺少档位 ${tier}`);
    const reason = `自定义原因-${tier}`;
    const [label, tone, outReason] = nodeStatus(
      { id: 100, enabled: true, object_state: { status: "unknown", reason, gate_block: tier } },
      tier === "offline" ? offlineFlagGate : onlineGate,
    );
    assert.equal(label, expectedLabel, `tier=${tier} label`);
    assert.equal(tone, expectedTone, `tier=${tier} tone`);
    assert.equal(outReason, reason, `tier=${tier} reason`);

    if (tier !== "offline") {
      assert.doesNotMatch(label, /离线/, `tier=${tier} 不得显示离线`);
    }

    assert.equal(
      isNodeUsable(
        { id: 100, enabled: true, object_state: { status: "ok", reason: "", gate_block: tier } },
        onlineGate,
      ),
      false,
      `tier=${tier} 不可用`,
    );

    const reach = classifyCatalogReach({ kind: "node", state: { status: "unknown", gate_block: tier } });
    assert.equal(reach.controlText, expectedControl, `tier=${tier} controlText`);
  }

  // 即使 Gate 对象的 online=false，显式 gate_block 档位仍优先，避免 unreported/pending 等被覆盖成「VPS 离线」
  const [unreportedLabel, unreportedTone] = nodeStatus(
    { id: 101, enabled: true, object_state: { status: "unknown", reason: "尚未心跳", gate_block: "unreported" } },
    offlineFlagGate,
  );
  assert.equal(unreportedLabel, "VPS 未上报");
  assert.equal(unreportedTone, "warn");
  assert.doesNotMatch(unreportedLabel, /离线/);

  // 仅真离线（g && !g.online 且无 gate_block）显示「VPS 离线」
  const [trueOfflineLabel, trueOfflineTone] = nodeStatus(
    { id: 102, enabled: true, object_state: { status: "ok", reason: "" } },
    offlineFlagGate,
  );
  assert.equal(trueOfflineLabel, "VPS 离线");
  assert.equal(trueOfflineTone, "warn");
});

test("nodeStatus 与 gateBlockStatus 对未知 gate_block 显式走未知态而非离线", () => {
  const [label, tone, reason] = nodeStatus({
    id: 200,
    enabled: true,
    object_state: { status: "unknown", reason: "未知新档位原因", gate_block: "future_tier" },
  });
  assert.equal(label, "VPS 状态未知");
  assert.equal(tone, "unknown");
  assert.equal(reason, "未知新档位原因");
  assert.doesNotMatch(label, /离线/);

  const [directLabel, directTone] = gateBlockStatus("unknown_x");
  assert.equal(directLabel, "VPS 状态未知");
  assert.equal(directTone, "unknown");

  const reach = classifyCatalogReach({ kind: "node", state: { status: "unknown", gate_block: "future_tier" } });
  assert.equal(reach.controlText, "所属 VPS 状态未知");
});

test("resolveNodeGateBlock 区分 unreported 与 offline，不把未上报心跳掩盖为离线", () => {
  const node = { enabled: true };
  assert.equal(
    resolveNodeGateBlock(node, { status: "active", online: false, last_seen_at: null }),
    "unreported",
    "last_seen_at 为 null 的未在线 Gate 应返回 unreported",
  );
  assert.equal(
    resolveNodeGateBlock(node, { status: "active", online: false, last_seen_at: "" }),
    "unreported",
    "last_seen_at 为空字符串的未在线 Gate 应返回 unreported",
  );
  assert.equal(
    resolveNodeGateBlock(node, { status: "active", online: false, last_seen_at: "   " }),
    "unreported",
    "last_seen_at 为空白字符串的未在线 Gate 应返回 unreported",
  );
  assert.equal(
    resolveNodeGateBlock(node, { status: "active", online: false, object_state: { gate_block: "unreported" } }),
    "unreported",
    "Gate 自身 object_state.gate_block=unreported 应透出为 unreported",
  );
  assert.equal(
    resolveNodeGateBlock(node, { status: "active", online: false, last_seen_at: "2026-12-30T00:00:00Z" }),
    "offline",
    "已有心跳时间的未在线 Gate 应返回 offline",
  );
  assert.equal(
    resolveNodeGateBlock(node, { status: "active", online: false }),
    "offline",
    "未提供 last_seen_at 与 object_state 的精简离线对象沿用 offline",
  );
  assert.equal(
    resolveNodeGateBlock(node, { status: "revoked", online: false, last_seen_at: null }),
    "revoked",
    "revoked 优先级高于 unreported",
  );
  assert.equal(
    resolveNodeGateBlock(
      { enabled: true, object_state: { gate_block: "offline" } },
      { status: "active", online: false, last_seen_at: null },
    ),
    "offline",
    "节点自身显式 gate_block 优先于 Gate 推算",
  );
  assert.equal(
    resolveNodeGateBlock({ enabled: false }, { status: "active", online: false, last_seen_at: null }),
    undefined,
    "已停用节点不返回 Gate 阻断",
  );
});

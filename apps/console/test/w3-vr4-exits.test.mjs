import { test } from "node:test";
import assert from "node:assert/strict";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const mod = await import("../src/lib/exit-probe-summary.ts");
const { gateBlockStatus, getGateBlockLampClass } = await import("../src/lib/gate-block.ts");

test("A-04: 已删除前端原因改写 exitStateReasonText，exitStateBadgeLabel 仅按实测结果判断", () => {
  assert.equal(mod.exitStateReasonText, undefined, "不得再在前端改写后端 object_state.reason");

  const centerOnlyExit = {
    id: 2,
    kind: "socks5",
    enabled: true,
    owner_user_id: null,
    tag: "exit-2",
    label: "伦敦备用落地",
    references: [],
    uses: [],
    probes: [
      {
        ok: true,
        mode: "proxy",
        latency_ms: 192,
        at: "2026-12-30T14:35:00Z",
        location: "center",
      },
    ],
  };
  assert.equal(mod.exitStateBadgeLabel(centerOnlyExit, "未知"), "VPS 实测未知");
  assert.equal(mod.exitStateBadgeLabel(centerOnlyExit, "仅中心测通"), "仅中心测通");
});

test("A-06: isCorruptExitProbe 仅认 corrupt===true 契约字段，不靠文案或零时间嗅探", () => {
  // 契约：损坏记录带 corrupt: true（即使 error 文案不同或时间戳非零也视为损坏）
  const corruptProbe = {
    ok: false,
    corrupt: true,
    location: "gate",
    gate_id: 104,
    at: "0001-01-01T00:00:00Z",
    error: "实测记录损坏",
  };
  assert.deepEqual(mod.probeStatusMeta(corruptProbe), {
    outcome: "unknown",
    label: "未知",
    tone: "neutral",
  });

  const corruptCustomMsg = {
    ok: false,
    corrupt: true,
    location: "gate",
    gate_id: 106,
    at: "2026-12-30T14:35:00Z",
    error: "json decode error",
  };
  assert.deepEqual(mod.probeStatusMeta(corruptCustomMsg), {
    outcome: "unknown",
    label: "未知",
    tone: "neutral",
  });

  // 不带 corrupt: true 时，不靠 error 文案或零时间嗅探为损坏
  const textOnlyProbe = {
    ok: false,
    location: "gate",
    gate_id: 107,
    at: "2026-12-30T14:35:00Z",
    error: "实测记录损坏",
  };
  assert.deepEqual(mod.probeStatusMeta(textOnlyProbe), {
    outcome: "bad",
    label: "失败",
    tone: "bad",
  });

  const exit = {
    id: 10,
    kind: "socks5",
    enabled: true,
    owner_user_id: null,
    tag: "exit-10",
    label: "亚太落地",
    references: [],
    uses: [
      { id: 1, gate_id: 103, name: "东京-JP01", online: true, status: "pending" },
      { id: 2, gate_id: 104, name: "首尔-KR01", online: true, status: "applied", probe: corruptProbe },
    ],
    probes: [
      {
        ok: false,
        corrupt: true,
        location: "gate",
        gate_id: 105,
        at: "0001-01-01T00:00:00Z",
        error: "实测记录损坏",
      },
      {
        ok: false,
        location: "gate",
        gate_id: 108,
        at: "0001-01-01T00:00:00Z",
        error: "实测记录损坏",
      },
    ],
  };

  const items = mod.buildExitProbeSummaryItems(exit, [
    { id: 105, name: "大阪-OS01" },
    { id: 108, name: "名古屋-NG01" },
  ]);
  assert.equal(items.length, 4);

  const jp = items.find((i) => i.sourceLabel === "东京-JP01");
  assert.equal(jp.text, "东京-JP01 未知");
  assert.equal(jp.reason, undefined);

  const kr = items.find((i) => i.sourceLabel === "首尔-KR01");
  assert.equal(kr.outcome, "unknown");
  assert.equal(kr.tone, "neutral");
  assert.equal(kr.badgeLabel, "未知");
  assert.equal(kr.text, "首尔-KR01 未知（记录损坏）");
  assert.equal(kr.reason, "实测记录损坏");

  const os = items.find((i) => i.sourceLabel === "大阪-OS01");
  assert.equal(os.text, "大阪-OS01 未知（记录损坏）");
  assert.equal(os.reason, "实测记录损坏");

  // 未标 corrupt: true 的零时间条目按无有效实测处理，显普通「未知」
  const ng = items.find((i) => i.sourceLabel === "名古屋-NG01");
  assert.equal(ng.text, "名古屋-NG01 未知");
  assert.equal(ng.reason, undefined);
});

test("A-03: exitGateLampMeta 只读 gate.object_state.gate_block，不再前端重推 revoked/failed/pending", () => {
  for (const tier of ["unreported", "offline", "revoked", "deleted", "failed", "pending", "restart_window"]) {
    const [expectedLabel, expectedTone] = gateBlockStatus(tier);
    const expectedClass = getGateBlockLampClass(tier);
    const meta = mod.exitGateLampMeta(undefined, {
      object_state: { status: "unknown", reason: "", next: [], gate_block: tier },
    });
    assert.deepEqual(
      meta,
      expectedClass
        ? { tone: expectedTone, label: expectedLabel, className: expectedClass }
        : { tone: expectedTone, label: expectedLabel },
    );
  }

  // 存在 gate 对象但无 gate_block 时一律视作在线（绝不按 status/state/online 重推第二份档位）
  assert.deepEqual(
    mod.exitGateLampMeta(false, {
      status: "revoked",
      state: "failed",
      online: false,
      object_state: { status: "ok", reason: "", next: [] },
    }),
    { tone: "ok", label: "VPS 在线" },
  );
  assert.deepEqual(
    mod.exitGateLampMeta(false, {}),
    { tone: "ok", label: "VPS 在线" },
  );

  // 拿不到 gate 对象时才回退看传入的 online 布尔
  assert.deepEqual(mod.exitGateLampMeta(true, undefined), { tone: "ok", label: "VPS 在线" });
  const [offlineLabel, offlineTone] = gateBlockStatus("offline");
  assert.deepEqual(mod.exitGateLampMeta(false, undefined), { tone: offlineTone, label: offlineLabel });
  assert.notEqual(mod.exitGateLampMeta(false, undefined).tone, "bad");
  assert.deepEqual(mod.exitGateLampMeta(undefined, undefined), { tone: "unknown", label: "VPS 未知" });

  // 未知 gate_block 走 gateBlockStatus 兜底为未知
  const [unknownLabel, unknownTone] = gateBlockStatus("future_block");
  assert.deepEqual(
    mod.exitGateLampMeta(false, {
      object_state: { status: "unknown", reason: "", next: [], gate_block: "future_block" },
    }),
    { tone: unknownTone, label: unknownLabel },
  );
});

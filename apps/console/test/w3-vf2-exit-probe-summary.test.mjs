import { test } from "node:test";
import assert from "node:assert/strict";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const mod = await import("../src/lib/exit-probe-summary.ts");

test("多 VPS 实测汇总逐台列出成功/失败/未知并包含控制中心，各段独立着色且不跨 VPS 兜底", () => {
  const exit = {
    id: 1,
    kind: "socks5",
    enabled: true,
    owner_user_id: null,
    tag: "exit-1",
    label: "东京住宅落地",
    references: [],
    uses: [
      {
        id: 11,
        gate_id: 101,
        name: "香港-HK01",
        online: true,
        status: "applied",
        probe: {
          ok: true,
          mode: "proxy",
          latency_ms: 48,
          at: "2026-12-30T15:34:00Z",
          location: "gate",
          gate_id: 101,
          probe_source_gate_name: "香港-HK01",
        },
      },
      {
        id: 12,
        gate_id: 102,
        name: "新加坡-SG01",
        online: false,
        status: "kept",
        probe: {
          ok: false,
          mode: "proxy",
          error: "dial tcp timeout",
          at: "2026-12-30T15:30:00Z",
          location: "gate",
          gate_id: 102,
          probe_source_gate_name: "新加坡-SG01",
        },
      },
      {
        id: 13,
        gate_id: 103,
        name: "东京-JP01",
        online: true,
        status: "pending",
        // 零时间探测必须视为无效 -> 未知，不得被 HK01 或控制中心兜底
        probe: {
          ok: true,
          mode: "proxy",
          latency_ms: 12,
          at: "0001-01-01T00:00:00Z",
          location: "gate",
          gate_id: 103,
        },
      },
    ],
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

  const items = mod.buildExitProbeSummaryItems(exit, []);
  assert.equal(items.length, 4);

  assert.deepEqual(
    items.map((item) => ({
      source: item.sourceLabel,
      outcome: item.outcome,
      tone: item.tone,
      badge: item.badgeLabel,
    })),
    [
      { source: "香港-HK01", outcome: "ok", tone: "ok", badge: "通过" },
      { source: "新加坡-SG01", outcome: "bad", tone: "bad", badge: "失败" },
      { source: "东京-JP01", outcome: "unknown", tone: "neutral", badge: "未知" },
      { source: "控制中心", outcome: "ok", tone: "ok", badge: "通过" },
    ],
  );
  assert.match(items[0].text, /香港-HK01 实测通过/);
  assert.match(items[0].text, /48 ms/);
  assert.match(items[1].text, /新加坡-SG01 实测失败/);
  assert.match(items[2].text, /东京-JP01 未知/);
  assert.match(items[3].text, /控制中心 实测通过/);
  assert.match(items[3].text, /192 ms/);
});

test("仅中心测过时标题状态文案补充 VPS 实测口径，不改变已有明确状态", () => {
  const centerOnlyExit = {
    id: 2,
    kind: "socks5",
    enabled: true,
    owner_user_id: null,
    tag: "exit-2",
    label: "伦敦备用落地",
    references: [],
    uses: [
      { id: 21, gate_id: 201, name: "法兰克福-DE01", online: true, status: "pending" },
    ],
    probe: {
      ok: true,
      mode: "proxy",
      latency_ms: 192,
      at: "2026-12-30T14:35:00Z",
      location: "center",
    },
  };

  assert.equal(mod.exitStateBadgeLabel(centerOnlyExit, "未知"), "VPS 实测未知");
  assert.equal(mod.exitStateBadgeLabel(centerOnlyExit, "部分异常"), "部分异常");
  assert.equal(mod.exitStateBadgeLabel(centerOnlyExit, "正常"), "正常");

  const items = mod.buildExitProbeSummaryItems(centerOnlyExit, []);
  assert.equal(items.length, 2);
  assert.equal(items[0].sourceLabel, "法兰克福-DE01");
  assert.equal(items[0].outcome, "unknown");
  assert.equal(items[0].tone, "neutral");
  assert.equal(items[1].sourceLabel, "控制中心");
  assert.equal(items[1].outcome, "ok");
  assert.equal(items[1].tone, "ok");
});

test("exitUseKey 在无 id 与无 gate_id 时回退到索引，防止同名撞 key", () => {
  assert.equal(mod.exitUseKey({ id: 9, gate_id: 2, name: "A" }, 0), "9");
  assert.equal(mod.exitUseKey({ gate_id: 2, name: "A" }, 0), "2");
  assert.equal(mod.exitUseKey({ name: "同名" }, 0), "use-0");
  assert.equal(mod.exitUseKey({ name: "同名" }, 1), "use-1");
});

test("选项实测徽标色调、来源归因与详情文案复用 pickExitProbe", () => {
  assert.deepEqual(mod.probeStatusMeta(undefined), { outcome: "unknown", label: "未知", tone: "neutral" });
  assert.deepEqual(
    mod.probeStatusMeta({ ok: true, mode: "proxy", at: "2026-12-30T15:34:00Z" }),
    { outcome: "ok", label: "通过", tone: "ok" },
  );
  assert.deepEqual(
    mod.probeStatusMeta({ ok: false, mode: "tcp", at: "2026-12-30T15:34:00Z" }),
    { outcome: "bad", label: "失败", tone: "bad" },
  );

  assert.equal(
    mod.probeSourceLabel({ ok: true, mode: "proxy", at: "2026-12-30T15:34:00Z", location: "center" }),
    "控制中心",
  );
  assert.equal(
    mod.probeSourceLabel({
      ok: true,
      mode: "proxy",
      at: "2026-12-30T15:34:00Z",
      location: "gate",
      probe_source_gate_name: "香港-HK01",
    }),
    "香港-HK01",
  );
  assert.equal(
    mod.probeSourceLabel({ ok: true, mode: "proxy", at: "2026-12-30T15:34:00Z", location: "gate" }),
    "来源未知",
  );

  const centerExit = {
    summary: { name: "伦敦备用落地", kind: "socks5", region: "英国 伦敦" },
    kind: "socks5",
    probe: {
      ok: true,
      mode: "proxy",
      exit_ip: "198.51.100.44",
      at: "2026-12-30T14:35:00Z",
      location: "center",
    },
  };
  const info = mod.buildExitOptionSummary(centerExit, 101);
  assert.deepEqual(info.status, { outcome: "ok", label: "通过", tone: "ok" });
  assert.equal(info.sourceLabel, "控制中心");
  assert.match(info.detail, /英国 伦敦/);
  assert.match(info.detail, /198\.51\.100\.44/);
  assert.match(info.detail, /来源 控制中心/);

  const unprobedExit = {
    summary: { name: "未测落地", kind: "socks5", region: "日本" },
    kind: "socks5",
  };
  const unprobedInfo = mod.buildExitOptionSummary(unprobedExit, 101);
  assert.deepEqual(unprobedInfo.status, { outcome: "unknown", label: "未知", tone: "neutral" });
  assert.equal(unprobedInfo.sourceLabel, "");
  assert.match(unprobedInfo.detail, /尚无有效实测/);
});

test("exits.tsx probes 中出现未在 uses 里的 VPS 也纳入逐台汇总", () => {
  const exit = {
    id: 3,
    kind: "socks5",
    enabled: true,
    owner_user_id: null,
    tag: "exit-3",
    label: "备用落地",
    references: [],
    uses: [],
    probes: [
      {
        ok: false,
        mode: "proxy",
        error: "timeout",
        at: "2026-12-30T15:00:00Z",
        location: "gate",
        gate_id: 301,
      },
    ],
  };
  const items = mod.buildExitProbeSummaryItems(exit, [{ id: 301, name: "大阪-OS01" }]);
  assert.equal(items.length, 1);
  assert.equal(items[0].sourceLabel, "大阪-OS01");
  assert.equal(items[0].outcome, "bad");
  assert.equal(items[0].tone, "bad");
});

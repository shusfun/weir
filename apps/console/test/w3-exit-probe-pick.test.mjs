import { test } from "node:test";
import assert from "node:assert/strict";
import { pickExitProbe } from "../src/lib/exit-probe-pick.ts";

test("pickExitProbe 优先返回指定 gateId 的有效实测（即使不是最新）", () => {
  const targetOlder = {
    ok: true,
    mode: "proxy",
    location: "gate",
    gate_id: 2,
    latency_ms: 42,
    at: "2026-12-30T01:00:00Z",
    probe_source_gate_name: "东京-2",
  };
  const otherNewer = {
    ok: true,
    mode: "proxy",
    location: "gate",
    gate_id: 3,
    latency_ms: 18,
    at: "2026-12-30T05:00:00Z",
    probe_source_gate_name: "新加坡-3",
  };
  const centerNewer = {
    ok: true,
    mode: "proxy",
    location: "center",
    at: "2026-12-30T06:00:00Z",
  };

  const picked = pickExitProbe({ probes: [otherNewer, targetOlder, centerNewer] }, 2);
  assert.equal(picked, targetOlder);

  // 同一 gateId 有多条时取最新的一条
  const targetNewer = {
    ok: false,
    mode: "proxy",
    location: "gate",
    gate_id: 2,
    error: "handshake timeout",
    at: "2026-12-30T03:00:00Z",
  };
  const pickedFail = pickExitProbe({ probes: [targetOlder, targetNewer, centerNewer] }, 2);
  assert.equal(pickedFail, targetNewer);
});

test("pickExitProbe 未命中 gateId 或未传 gateId 时返回全部有效实测中 at 最新的一条（含失败）", () => {
  const olderOk = {
    ok: true,
    mode: "proxy",
    location: "center",
    at: "2026-12-30T01:00:00Z",
  };
  const newerUseFail = {
    ok: false,
    mode: "proxy",
    location: "gate",
    gate_id: 9,
    error: "connection refused",
    at: "2026-12-30T04:00:00Z",
  };
  const middleFallback = {
    ok: true,
    mode: "tcp",
    location: "gate",
    gate_id: 5,
    at: "2026-12-30T02:00:00Z",
  };

  const exit = {
    probe: middleFallback,
    probes: [olderOk],
    uses: [{ gate_id: 9, probe: newerUseFail }],
  };
  assert.equal(pickExitProbe(exit, 77), newerUseFail);
  assert.equal(pickExitProbe(exit), newerUseFail);
  assert.equal(pickExitProbe(exit, null), newerUseFail);
});

test("pickExitProbe 对空数组、缺 at、非法 at、零时间返回 undefined", () => {
  assert.equal(pickExitProbe({}), undefined);
  assert.equal(pickExitProbe({ probes: [] }, 1), undefined);
  assert.equal(
    pickExitProbe(
      {
        probes: [
          { ok: true, mode: "proxy", location: "gate", gate_id: 1, at: "" },
          { ok: true, mode: "proxy", location: "gate", gate_id: 1, at: "not-a-date" },
          { ok: true, mode: "proxy", location: "gate", gate_id: 1, at: "0001-01-01T00:00:00Z" },
          { ok: true, mode: "proxy", location: "gate", gate_id: 1, at: "1970-01-01T00:00:00Z" },
        ],
      },
      1,
    ),
    undefined,
  );
  // 有效记录会跳过同 gateId 的非法记录
  const validCenter = {
    ok: true,
    mode: "proxy",
    location: "center",
    at: "2026-12-30T02:00:00Z",
  };
  assert.equal(
    pickExitProbe(
      {
        probes: [
          { ok: true, mode: "proxy", location: "gate", gate_id: 1, at: "0001-01-01T00:00:00Z" },
          validCenter,
        ],
      },
      1,
    ),
    validCenter,
  );
});

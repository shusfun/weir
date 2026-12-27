import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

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
  ADMISSION_DEFAULTS,
  ADMISSION_LIMITS,
  admissionDraftFromExit,
  admissionPayload,
  connByGate,
  connSummary,
  isAdmissionOff,
  validateAdmission,
} = await import("../src/lib/exit-conn.ts");
const { buildExitPayload, exitInput, exitSpecConnectionChanged } = await import("../src/lib/exits.ts");

function makeSocksExit(overrides = {}) {
  return {
    id: 101,
    owner_user_id: null,
    tag: "exit-101",
    label: "SOCKS5",
    enabled: true,
    policy_type: "shared",
    kind: "socks5",
    remark: "家宽",
    address: "198.51.100.10",
    port: 1080,
    username: "u",
    password: "p",
    pin_mode: "unrestricted",
    pinned_gate_id: null,
    references: [],
    ...overrides,
  };
}

test("connSummary 空值与缺失返回未知且不含 0", () => {
  for (const input of [null, undefined]) {
    const res = connSummary(input);
    assert.deepEqual(res, { known: false, text: "未知" });
    assert.equal(JSON.stringify(res).includes("0"), false);
  }
});

test("connSummary 全 0 返回已知且四项都是 0", () => {
  const res = connSummary({ active_tcp: 0, idle_tcp: 0, udp: 0, reaped_total: 0 });
  assert.deepEqual(res, {
    known: true,
    items: [
      { label: "活跃 TCP", value: 0 },
      { label: "空闲 TCP", value: 0 },
      { label: "UDP", value: 0 },
      { label: "累计回收", value: 0 },
    ],
  });
});

test("connSummary 负数或非有限整数项显示未知", () => {
  const res = connSummary({ active_tcp: -1, idle_tcp: 1.5, udp: Number.NaN, reaped_total: 41 });
  assert.deepEqual(res, {
    known: true,
    items: [
      { label: "活跃 TCP", value: "未知" },
      { label: "空闲 TCP", value: "未知" },
      { label: "UDP", value: "未知" },
      { label: "累计回收", value: 41 },
    ],
  });
});

test("connByGate 按入口名排序并区分配额缺失与真 0", () => {
  const input = {
    active_tcp: 12,
    idle_tcp: 3,
    udp: 2,
    reaped_total: 41,
    by_gate: [
      { gate_id: 2, gate_name: "tokyo-02", active_tcp: 5, idle_tcp: 1, udp: 0, reaped_total: 10, shaper_quota: 0 },
      { gate_id: 1, gate_name: "hk-01", active_tcp: 7, idle_tcp: 2, udp: 2, reaped_total: 31 },
      { gate_id: 3, gate_name: "us-03", active_tcp: 0, idle_tcp: 0, udp: 0, reaped_total: 0, shaper_quota: 6 },
    ],
  };
  const rows = connByGate(input);
  assert.deepEqual(
    rows.map((r) => [r.gate_id, r.gate_name, r.quota]),
    [
      [1, "hk-01", "不限"],
      [2, "tokyo-02", 0],
      [3, "us-03", 6],
    ],
  );
  // 不修改原数组顺序
  assert.equal(input.by_gate[0].gate_id, 2);
  assert.deepEqual(connByGate(null), []);
  assert.deepEqual(connByGate({ active_tcp: 0, idle_tcp: 0, udp: 0, reaped_total: 0 }), []);
});

test("validateAdmission 校验整数与范围，0 时跳过另两项", () => {
  assert.deepEqual(ADMISSION_LIMITS, {
    max_concurrency: [0, 512],
    queue_ms: [100, 2500],
    idle_evict_sec: [30, 3600],
  });
  assert.deepEqual(ADMISSION_DEFAULTS, {
    max_concurrency: 0,
    queue_ms: 1500,
    idle_evict_sec: 120,
  });

  for (const bad of ["513", "-1", "1.5", "abc", ""]) {
    const errs = validateAdmission({ max_concurrency: bad, queue_ms: "1500", idle_evict_sec: "120" });
    assert.ok(errs.max_concurrency, `expected error for max_concurrency=${bad}`);
  }

  for (const bad of ["99", "2501", "1.5", "x"]) {
    const errs = validateAdmission({ max_concurrency: "10", queue_ms: bad, idle_evict_sec: "120" });
    assert.ok(errs.queue_ms, `expected error for queue_ms=${bad}`);
  }
  assert.deepEqual(validateAdmission({ max_concurrency: "10", queue_ms: "100", idle_evict_sec: "120" }), {});
  assert.deepEqual(validateAdmission({ max_concurrency: "10", queue_ms: "2500", idle_evict_sec: "120" }), {});

  for (const bad of ["29", "3601", "-1", "abc"]) {
    const errs = validateAdmission({ max_concurrency: "10", queue_ms: "1500", idle_evict_sec: bad });
    assert.ok(errs.idle_evict_sec, `expected error for idle_evict_sec=${bad}`);
  }
  assert.deepEqual(validateAdmission({ max_concurrency: "10", queue_ms: "1500", idle_evict_sec: "30" }), {});
  assert.deepEqual(validateAdmission({ max_concurrency: "10", queue_ms: "1500", idle_evict_sec: "3600" }), {});

  // max_concurrency 为 0 时忽略另外两项
  assert.deepEqual(validateAdmission({ max_concurrency: "0", queue_ms: "1", idle_evict_sec: "1" }), {});
  assert.equal(isAdmissionOff("0"), true);
  assert.equal(isAdmissionOff("10"), false);
  assert.deepEqual(admissionDraftFromExit(undefined), {
    max_concurrency: "0",
    queue_ms: "1500",
    idle_evict_sec: "120",
  });
});

test("admissionPayload 仅 socks5 输出三字段数字", () => {
  assert.deepEqual(
    admissionPayload("vless", { max_concurrency: "12", queue_ms: "1200", idle_evict_sec: "90" }),
    {},
  );
  assert.deepEqual(
    admissionPayload("http", { max_concurrency: 12, queue_ms: 1200, idle_evict_sec: 90 }),
    {},
  );
  assert.deepEqual(
    admissionPayload("socks5", { max_concurrency: "12", queue_ms: "1200", idle_evict_sec: "90" }),
    { max_concurrency: 12, queue_ms: 1200, idle_evict_sec: 90 },
  );
  // max_concurrency 为 0 时不透传越界草稿
  assert.deepEqual(
    admissionPayload("socks5", { max_concurrency: "0", queue_ms: "1", idle_evict_sec: "1" }),
    { max_concurrency: 0, queue_ms: 1500, idle_evict_sec: 120 },
  );
});

test("buildExitPayload 仅改准入时发出且不触发连接变更；非 socks5 不发准入字段", () => {
  const old = makeSocksExit({ max_concurrency: 0, queue_ms: 1500, idle_evict_sec: 120 });
  const nextSpec = { ...exitInput(old), max_concurrency: 16 };

  assert.equal(exitSpecConnectionChanged(old, nextSpec), false);
  const payload = buildExitPayload({
    old,
    spec: nextSpec,
    enabled: true,
    supportsPin: true,
    pinMode: "unrestricted",
    pinnedGateId: null,
    confirmOffline: false,
  });
  assert.equal(payload.max_concurrency, 16);
  assert.equal(payload.queue_ms, 1500);
  assert.equal(payload.idle_evict_sec, 120);
  assert.equal("address" in payload, false);
  assert.equal("enabled" in payload, false);

  // 未修改准入时，仅改备注不应携带准入字段
  const remarkOnly = buildExitPayload({
    old,
    spec: { ...exitInput(old), remark: "新备注", max_concurrency: 0, queue_ms: 1500, idle_evict_sec: 120 },
    enabled: true,
    supportsPin: true,
    pinMode: "unrestricted",
    pinnedGateId: null,
    confirmOffline: false,
  });
  assert.deepEqual(remarkOnly, { remark: "新备注" });

  // 非 socks5 即使草稿残留字段也不能发出
  const nonSocksOld = makeSocksExit({ kind: "http" });
  const nonSocksPayload = buildExitPayload({
    old: nonSocksOld,
    spec: { ...exitInput(nonSocksOld), address: "203.0.113.20", max_concurrency: 20, queue_ms: 1000, idle_evict_sec: 60 },
    enabled: true,
    supportsPin: true,
    pinMode: "unrestricted",
    pinnedGateId: null,
    confirmOffline: false,
  });
  assert.equal("max_concurrency" in nonSocksPayload, false);
  assert.equal("queue_ms" in nonSocksPayload, false);
  assert.equal("idle_evict_sec" in nonSocksPayload, false);
});

import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

// 让 Node 原生 strip-only 测试能够解析 Vite 风格的无后缀相对导入（如 ../api → ../api.ts）。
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
  formatRestartWindowEta,
  formatRestartWindowMeta,
  formatRestartWindowStatus,
  parseRestartWindowApplyNow,
} = await import("../src/lib/restart-window.ts");

const testDir = path.dirname(fileURLToPath(import.meta.url));
const applyNowFixturePath = path.join(testDir, "fixtures/restart-window-apply-now.json");

test("parseRestartWindowApplyNow 校验后端返回结构", () => {
  assert.deepEqual(
    parseRestartWindowApplyNow({ gate_id: 1, revision: 6, released: true }),
    { gate_id: 1, revision: 6, released: true },
  );
  assert.deepEqual(
    parseRestartWindowApplyNow({ gate_id: 0, revision: 0, released: true }),
    { gate_id: 0, revision: 0, released: true },
  );

  for (const invalid of [
    null,
    undefined,
    [],
    "ok",
    { gate_id: 1, revision: 6 },
    { gate_id: 1, revision: 6, released: false },
    { gate_id: 1, revision: 6, released: "true" },
    { ok: true },
    { gate_id: "1", revision: 6, released: true },
    { gate_id: 1, revision: "6", released: true },
    { gate_id: 1.5, revision: 6, released: true },
    { gate_id: 1, revision: Number.NaN, released: true },
  ]) {
    assert.throws(() => parseRestartWindowApplyNow(invalid), /立即生效返回格式不对/);
  }
});

test("applyNowRestartWindow 后端响应夹具与前端契约一致", () => {
  const raw = fs.readFileSync(applyNowFixturePath, "utf8");
  const fixture = JSON.parse(raw);
  assert.deepEqual(Object.keys(fixture).sort(), ["gate_id", "released", "revision"]);
  assert.deepEqual(parseRestartWindowApplyNow(fixture), fixture);
});

test("formatRestartWindowEta 处理同日、跨日、更远日期与无效时间", () => {
  const now = new Date(2026, 11, 28, 10, 15, 0);
  const sameDay = new Date(2026, 11, 28, 14, 5, 0).toISOString();
  const nextDay = new Date(2026, 11, 29, 3, 7, 0).toISOString();
  const laterDay = new Date(2026, 11, 31, 9, 30, 0).toISOString();

  assert.equal(formatRestartWindowEta(sameDay, now), "14:05");
  assert.equal(formatRestartWindowEta(nextDay, now), "明天 03:07");
  assert.equal(formatRestartWindowEta(laterDay, now), "12月31日 09:30");

  assert.equal(formatRestartWindowEta("", now), "未知");
  assert.equal(formatRestartWindowEta("   ", now), "未知");
  assert.equal(formatRestartWindowEta(null, now), "未知");
  assert.equal(formatRestartWindowEta(undefined, now), "未知");
  assert.equal(formatRestartWindowEta("0001-01-01T00:00:00Z", now), "未知");
  assert.equal(formatRestartWindowEta("not-a-date", now), "未知");
  assert.equal(formatRestartWindowEta(sameDay, new Date("invalid")), "未知");
});

test("formatRestartWindowStatus 与 formatRestartWindowMeta 区分 0 与未知", () => {
  const now = new Date(2026, 11, 28, 10, 15, 0);
  const sameDay = new Date(2026, 11, 28, 14, 5, 0).toISOString();

  assert.equal(formatRestartWindowStatus({ eta: sameDay }, now), "待生效，预计 14:05");
  assert.equal(formatRestartWindowStatus({ eta: "" }, now), "待生效，预计 未知");

  assert.equal(
    formatRestartWindowMeta({ active_connections: 0, threshold: 0 }),
    "等待低峰重启：当前 0 条连接 / 阈值 0",
  );
  assert.equal(
    formatRestartWindowMeta({ active_connections: null, threshold: 5 }),
    "等待低峰重启：当前 未知 条连接 / 阈值 5",
  );
  assert.equal(
    formatRestartWindowMeta({ active_connections: 12, threshold: null }),
    "等待低峰重启：当前 12 条连接 / 阈值 未知",
  );
  assert.equal(
    formatRestartWindowMeta({ active_connections: Number.NaN, threshold: Number.POSITIVE_INFINITY }),
    "等待低峰重启：当前 未知 条连接 / 阈值 未知",
  );
});

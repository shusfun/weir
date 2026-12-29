import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");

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

const { ApiError, errorMessage } = await import("../src/api.ts");
const { getAutoOptimizeRuns, isAutoOptimizeRevokeUnsaved } = await import(
  "../src/lib/auto-optimize.ts"
);
const {
  resolveAutoOptimizeServerField,
  saveAutoOptimizeSettingsWithConflictRefresh,
} = await import("../src/lib/auto-optimize-form.ts");
const { autoOptimizeMinGatesText } = await import(
  "../src/lib/auto-optimize-format.ts"
);

test("isAutoOptimizeRevokeUnsaved 命中两个新码并拒绝旧码与非 ApiError", () => {
  assert.equal(
    isAutoOptimizeRevokeUnsaved(
      new ApiError(
        errorMessage("auto_optimize_revoke_done_unsaved"),
        "auto_optimize_revoke_done_unsaved",
        503,
      ),
    ),
    true,
  );
  assert.equal(
    isAutoOptimizeRevokeUnsaved(
      new ApiError(
        errorMessage("auto_optimize_revoke_failed_unsaved"),
        "auto_optimize_revoke_failed_unsaved",
        503,
      ),
    ),
    true,
  );
  assert.equal(
    isAutoOptimizeRevokeUnsaved(
      new ApiError("旧文案", ["auto_optimize", "revoke_state_unsaved"].join("_"), 503),
    ),
    false,
  );
  assert.equal(isAutoOptimizeRevokeUnsaved(new Error("boom")), false);
  assert.equal(isAutoOptimizeRevokeUnsaved(null), false);
});

test("getAutoOptimizeRuns 在响应缺少 runs 或 runs 非数组时抛出 invalid_response", async () => {
  const originalFetch = globalThis.fetch;
  try {
    for (const payload of [null, {}, { runs: null }, { runs: "bad" }, { runs: 123 }]) {
      globalThis.fetch = async () =>
        new Response(JSON.stringify(payload), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      await assert.rejects(
        () => getAutoOptimizeRuns(10),
        (err) => {
          assert.ok(err instanceof ApiError, `期望抛出 ApiError，实际为 ${String(err)}`);
          assert.equal(err.code, "invalid_response");
          assert.equal(err.message, errorMessage("invalid_response"));
          return true;
        },
      );
    }

    globalThis.fetch = async () =>
      new Response(JSON.stringify({ runs: [] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    assert.deepEqual(await getAutoOptimizeRuns(10), []);
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("auto-optimize-overview-parts.tsx 与 overview 去掉分隔点并复用 format 助手", () => {
  const partsSrc = fs.readFileSync(
    path.join(consoleDir, "src/components/auto-optimize-overview-parts.tsx"),
    "utf8",
  );
  const overviewSrc = fs.readFileSync(
    path.join(consoleDir, "src/components/auto-optimize-overview.tsx"),
    "utf8",
  );
  assert.match(partsSrc, /autoOptimizeModeDisplay\(mode\)/);
  assert.match(
    partsSrc,
    /autoOptimizeMinGatesText\(\s*pool\.min_independent_gates,\s*fallbackMinGates,?\s*\)/,
  );
  const stepListBlock = partsSrc.slice(
    partsSrc.indexOf("export function AutoOptimizeStepList"),
    partsSrc.indexOf("export function PoolHealthRow"),
  );
  const countsBlock = overviewSrc.slice(
    overviewSrc.indexOf("function Counts24hSummary"),
    overviewSrc.indexOf("export function AutoOptimizeOverview"),
  );
  assert.match(stepListBlock, /gap-x-3/);
  assert.match(countsBlock, /gap-x-3/);
  assert.doesNotMatch(stepListBlock, /·/);
  assert.doesNotMatch(countsBlock, /·/);
  assert.equal(autoOptimizeMinGatesText(3, 2), "3");
  assert.equal(autoOptimizeMinGatesText(undefined, 2), "2");
  assert.equal(autoOptimizeMinGatesText(Number.NaN, 2), "2");
  assert.equal(autoOptimizeMinGatesText(null, null), "未知");
});

test("resolveAutoOptimizeServerField 仅映射白名单内的 extra.field", () => {
  assert.equal(resolveAutoOptimizeServerField({ field: "mode" }), "mode");
  assert.equal(
    resolveAutoOptimizeServerField({ field: "hourly_limit" }),
    "hourly_limit",
  );
  assert.equal(
    resolveAutoOptimizeServerField({ field: "target_cooldown_minutes" }),
    "target_cooldown_minutes",
  );
  assert.equal(
    resolveAutoOptimizeServerField({ field: "circuit_threshold" }),
    "circuit_threshold",
  );
  assert.equal(
    resolveAutoOptimizeServerField({ field: "min_independent_gates" }),
    "min_independent_gates",
  );
  assert.equal(resolveAutoOptimizeServerField({ field: "unknown" }), undefined);
  assert.equal(resolveAutoOptimizeServerField({ field: 123 }), undefined);
  assert.equal(resolveAutoOptimizeServerField(undefined), undefined);
});

test("saveAutoOptimizeSettingsWithConflictRefresh 在 409 刷新失败时不覆盖原错误", async () => {
  const conflictErr = new ApiError("版本冲突", "auto_optimize_conflict", 409);
  const notices = [];
  await assert.rejects(
    () =>
      saveAutoOptimizeSettingsWithConflictRefresh({
        save: async () => {
          throw conflictErr;
        },
        refetch: async () => {
          throw new Error("network down");
        },
        onRefreshed: () => {
          assert.fail("刷新失败时不应调用 onRefreshed");
        },
        onConflict: (msg) => notices.push(msg),
      }),
    (err) => err === conflictErr,
  );
  assert.equal(notices.length, 1);
  assert.match(notices[0], /自动重新读取失败/);

  const fresh = {
    mode: "shadow",
    hourly_limit: 2,
    target_cooldown_minutes: 30,
    circuit_threshold: 3,
    min_independent_gates: 2,
    revision: "rev-2",
  };
  const okNotices = [];
  let refreshed = null;
  await assert.rejects(
    () =>
      saveAutoOptimizeSettingsWithConflictRefresh({
        save: async () => {
          throw conflictErr;
        },
        refetch: async () => fresh,
        onRefreshed: (value) => {
          refreshed = value;
        },
        onConflict: (msg) => okNotices.push(msg),
      }),
    (err) => err === conflictErr,
  );
  assert.deepEqual(refreshed, fresh);
  assert.deepEqual(okNotices, ["设置已被别人改过，已重新读取"]);
});

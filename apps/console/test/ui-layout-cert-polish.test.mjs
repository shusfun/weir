import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { stripTypeScriptTypes } from "node:module";
import { fileURLToPath } from "node:url";
import * as linesView from "../src/lib/lines-view.ts";
import { buildObserveTodos } from "../src/features/observability/observe-helpers.ts";

const here = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(here, "..");
const readConsole = (rel) => fs.readFileSync(path.join(consoleRoot, rel), "utf8");

function loadExportedPureFn(source, fnName, deps = {}) {
  const start = source.indexOf(`export function ${fnName}(`);
  assert.ok(start >= 0, `缺少导出纯函数 ${fnName}`);
  let braceDepth = 0;
  let startedBody = false;
  let end = -1;
  let parenDepth = 0;
  let paramsEndIdx = -1;
  let typeBraceDepth = 0;
  let i = source.indexOf("(", start);
  for (; i < source.length; i++) {
    const ch = source[i];
    if (!startedBody) {
      if (paramsEndIdx < 0) {
        if (ch === "(") parenDepth++;
        else if (ch === ")") {
          parenDepth--;
          if (parenDepth === 0) paramsEndIdx = i;
        }
        continue;
      }
      if (ch === "{") {
        if (typeBraceDepth > 0) {
          typeBraceDepth++;
          continue;
        }
        const between = source.slice(paramsEndIdx + 1, i).trim();
        if (between === ":") {
          typeBraceDepth = 1;
          continue;
        }
        startedBody = true;
        braceDepth = 1;
      } else if (ch === "}" && typeBraceDepth > 0) {
        typeBraceDepth--;
      }
    } else {
      if (ch === "{") braceDepth++;
      else if (ch === "}") {
        braceDepth--;
        if (braceDepth === 0) {
          end = i + 1;
          break;
        }
      }
    }
  }
  assert.ok(end > start, `未能完整解析函数 ${fnName}`);
  const snippet = source.slice(start, end).replace(/^export\s+/, "");
  const js = stripTypeScriptTypes(snippet);
  const depNames = Object.keys(deps);
  const depValues = Object.values(deps);
  return new Function(...depNames, `${js}\nreturn ${fnName};`)(...depValues);
}

test("lines-view: isGateCertWarning / isGateCertExpired / gateNeedsAttention 识别短期 IP 证书不误报", () => {
  assert.equal(typeof linesView.isGateCertWarning, "function", "lines-view 须导出 isGateCertWarning");
  assert.equal(typeof linesView.isGateCertExpired, "function", "lines-view 须导出 isGateCertExpired");
  assert.equal(typeof linesView.isCertExpiring, "function", "lines-view 须导出 isCertExpiring");

  const { isGateCertWarning, isGateCertExpired, isCertExpiring, gateNeedsAttention } = linesView;

  // 短期 IP 证书（总寿命 6.6 天，剩 6 天）：后端 cert_expiring=false，前端绝不误报
  assert.equal(isGateCertWarning({ cert_days: 6, cert_expiring: false }), false);
  assert.equal(isGateCertExpired({ cert_days: 6, cert_expiring: false }), false);
  assert.equal(
    gateNeedsAttention({
      status: "active",
      online: true,
      state: "applied",
      object_state: { status: "ok" },
      host: { health: { cert_days: 6, cert_expiring: false } },
    }),
    false,
  );

  // 短期证书临期：后端 cert_expiring=true 触发告警与注意项
  assert.equal(isGateCertWarning({ cert_days: 1, cert_expiring: true }), true);
  assert.equal(isGateCertExpired({ cert_days: 1, cert_expiring: true }), false);
  assert.equal(
    gateNeedsAttention({
      status: "active",
      online: true,
      state: "applied",
      object_state: { status: "ok" },
      host: { health: { cert_days: 1, cert_expiring: true } },
    }),
    true,
  );

  // 已过期与今日到期（<= 0 天）始终触发
  assert.equal(isGateCertWarning({ cert_days: -1, cert_expiring: false }), true);
  assert.equal(isGateCertExpired({ cert_days: -1 }), true);
  assert.equal(isGateCertWarning({ cert_days: 0, cert_expiring: false }), true);
  assert.equal(isGateCertExpired({ cert_days: 0 }), true);
  assert.equal(
    gateNeedsAttention({
      status: "active",
      online: true,
      state: "applied",
      object_state: { status: "ok" },
      host: { health: { cert_days: -1 } },
    }),
    true,
  );

  // 缺失 cert_expiring 时回退 <= 7 天口径
  assert.equal(isGateCertWarning({ cert_days: 6 }), true);
  assert.equal(isGateCertWarning({ cert_days: 8 }), false);
  // 缺失或非法数字返回 false
  assert.equal(isGateCertWarning(null), false);
  assert.equal(isGateCertWarning({ cert_days: null }), false);
  assert.equal(isGateCertWarning({ cert_days: Number.NaN }), false);
  assert.equal(isGateCertExpired({ cert_days: null }), false);

  // 证书对象 isCertExpiring 单一口径
  const now = Date.parse("2026-12-28T00:00:00Z");
  const in6d = new Date(now + 6 * 24 * 60 * 60 * 1000).toISOString();
  const in10d = new Date(now + 10 * 24 * 60 * 60 * 1000).toISOString();
  const ago1h = new Date(now - 60 * 60 * 1000).toISOString();
  assert.equal(isCertExpiring({ not_after: in6d, expiring: false }, now), false);
  assert.equal(isCertExpiring({ not_after: in6d, expiring: true }, now), true);
  assert.equal(isCertExpiring({ not_after: ago1h, expiring: false }, now), true);
  assert.equal(isCertExpiring({ not_after: in6d }, now), true);
  assert.equal(isCertExpiring({ not_after: in10d }, now), false);
  assert.equal(isCertExpiring({ not_after: "" }, now), false);
});

test("observe-helpers: buildObserveTodos 证书待办遵循后端 expiring 字段", () => {
  const now = Date.parse("2026-12-28T00:00:00Z");
  const in6d = new Date(now + 6 * 24 * 60 * 60 * 1000).toISOString();
  const in1d = new Date(now + 1 * 24 * 60 * 60 * 1000).toISOString();

  // 短期 IP 证书剩 6 天且 expiring=false，不进 problemCerts
  const cleanTodos = buildObserveTodos({
    nowMs: now,
    certs: [{ id: 1, name: "short-ip.example", not_after: in6d, expiring: false, short_lived: true }],
  });
  assert.equal(cleanTodos.some((t) => t.key === "certs:risk"), false);

  // expiring=true 进 certs:risk
  const warnTodos = buildObserveTodos({
    nowMs: now,
    certs: [{ id: 2, name: "short-warn.example", not_after: in1d, expiring: true, short_lived: true }],
  });
  assert.equal(warnTodos.some((t) => t.key === "certs:risk"), true);

  // 降级证书即使 expiring=false 也进 certs:risk
  const degradedTodos = buildObserveTodos({
    nowMs: now,
    certs: [{ id: 3, name: "degraded.example", not_after: in6d, expiring: false, degraded: true }],
  });
  assert.equal(degradedTodos.some((t) => t.key === "certs:risk"), true);

  // 缺失 expiring 字段时回退 7 天规则
  const legacyTodos = buildObserveTodos({
    nowMs: now,
    certs: [{ id: 4, name: "legacy.example", not_after: in6d }],
  });
  assert.equal(legacyTodos.some((t) => t.key === "certs:risk"), true);
});

test("proxy-groups: proxyLineBucketKey 兼容普通用户匿名 entry_group 与管理员 gate_id", () => {
  const src = readConsole("src/components/proxy-groups.tsx");
  const proxyLineBucketKey = loadExportedPureFn(src, "proxyLineBucketKey");

  // 普通用户无 gate_id，仅带 entry_group 时分成 2 桶
  const memberLines = [
    { ref: "n1", entry_group: "entry-1" },
    { ref: "n2", entry_group: "entry-1" },
    { ref: "n3", entry_group: "entry-2" },
  ];
  const memberBuckets = [...new Set(memberLines.map((l) => proxyLineBucketKey(l)))];
  assert.deepEqual(memberBuckets, ["entry-1", "entry-2"]);

  // 管理员带 gate_id 时优先按 gate_id 分桶
  const adminLines = [
    { ref: "a1", gate_id: 10, entry_group: "entry-1" },
    { ref: "a2", gate_id: 20, entry_group: "entry-1" },
    { ref: "a3", gate_id: 0 },
  ];
  assert.deepEqual(adminLines.map((l) => proxyLineBucketKey(l)), ["gate:10", "gate:20", "gate:0"]);

  // 两者都缺失时回退 default
  assert.equal(proxyLineBucketKey({ ref: "x" }), "default");
  assert.equal(proxyLineBucketKey({ ref: "x", entry_group: "   " }), "default");
});

test("exits: shouldShowExitRenewButton 仅在可续费且配置了到期/周期/价格时显示", () => {
  const src = readConsole("src/pages/exits.tsx");
  const shouldShowExitRenewButton = loadExportedPureFn(src, "shouldShowExitRenewButton");

  // 不可续费类型始终返回 false
  assert.equal(
    shouldShowExitRenewButton(
      { expires_at: "2027-01-01T00:00:00Z", renewal_cycle: "monthly", renewal_amount_minor: 500 },
      false,
    ),
    false,
  );

  // 未配置到期日、周期和正数价格时不显示
  assert.equal(shouldShowExitRenewButton({}, true), false);
  assert.equal(
    shouldShowExitRenewButton({ expires_at: null, renewal_cycle: "", renewal_amount_minor: 0 }, true),
    false,
  );
  assert.equal(
    shouldShowExitRenewButton({ expires_at: "", renewal_cycle: undefined, renewal_amount_minor: null }, true),
    false,
  );

  // 任一配置存在即显示
  assert.equal(shouldShowExitRenewButton({ expires_at: "2027-01-01T00:00:00Z" }, true), true);
  assert.equal(shouldShowExitRenewButton({ renewal_cycle: "annual" }, true), true);
  assert.equal(shouldShowExitRenewButton({ renewal_amount_minor: 100 }, true), true);
});

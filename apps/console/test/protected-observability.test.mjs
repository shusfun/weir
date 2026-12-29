import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { createRequire, registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");
const require = createRequire(path.join(consoleDir, "package.json"));
const ts = require("typescript");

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

const { errorFrom, errorMessage, translateErrorCode } = await import("../src/api.ts");

function loadExportedPureFunctions(relPath, names) {
  const filePath = path.join(consoleDir, relPath);
  const src = fs.readFileSync(filePath, "utf8");
  const sf = ts.createSourceFile(filePath, src, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  const snippets = [];
  for (const stmt of sf.statements) {
    if (ts.isFunctionDeclaration(stmt) && stmt.name && names.includes(stmt.name.text)) {
      snippets.push(stmt.getText(sf));
    } else if (ts.isVariableStatement(stmt)) {
      for (const decl of stmt.declarationList.declarations) {
        if (ts.isIdentifier(decl.name) && names.includes(decl.name.text)) {
          snippets.push(`export const ${decl.name.text} = ${decl.initializer.getText(sf)};`);
        }
      }
    }
  }
  const transpiled = ts.transpileModule(snippets.join("\n\n"), {
    compilerOptions: {
      module: ts.ModuleKind.ESNext,
      target: ts.ScriptTarget.ES2022,
    },
  }).outputText;
  const dataUrl = "data:text/javascript;base64," + Buffer.from(transpiled, "utf8").toString("base64");
  return import(dataUrl);
}

test("api.ts 错误码表覆盖 protected_host_direct 与 invalid_protected_host 并保留后端中文 detail", () => {
  for (const code of ["protected_host_direct", "invalid_protected_host"]) {
    const msg = errorMessage(code);
    assert.ok(/[\u4e00-\u9fff]/.test(msg), `${code} 缺少中文兜底文案`);
    assert.ok(!msg.startsWith("操作失败（"), `${code} 未在 messages 表中登记`);
    assert.equal(translateErrorCode(code), msg);
  }

  const directDetail = "weir.example.net 是中心地址，已由系统单独保护，不能设为直连";
  const directErr = errorFrom("/proxy/custom/append", 422, {
    error: { code: "protected_host_direct", detail: directDetail },
  });
  assert.equal(directErr.status, 422);
  assert.equal(directErr.code, "protected_host_direct");
  assert.ok(directErr.message.includes(directDetail), `错误信息应保留后端 detail，实际：${directErr.message}`);

  const hostDetail = '主机 "https://a.com" 不能包含协议';
  const hostErr = errorFrom("/admin/subscriptions/protected-hosts", 422, {
    error: { code: "invalid_protected_host", detail: hostDetail },
  });
  assert.equal(hostErr.status, 422);
  assert.equal(hostErr.code, "invalid_protected_host");
  assert.ok(hostErr.message.includes(hostDetail), `错误信息应保留后端 detail，实际：${hostErr.message}`);
});

test("parseProtectedHostsText 逐行 trim、过滤空行且保留非法项交给后端校验", async () => {
  const { parseProtectedHostsText } = await loadExportedPureFunctions("src/components/protected-hosts.tsx", [
    "parseProtectedHostsText",
  ]);
  assert.deepEqual(parseProtectedHostsText(""), []);
  assert.deepEqual(parseProtectedHostsText("  \n\r\n  "), []);
  assert.deepEqual(
    parseProtectedHostsText(" center2.example.com \r\n\n  203.0.113.10\nhttps://a.com  "),
    ["center2.example.com", "203.0.113.10", "https://a.com"],
  );
});

test("formatPullGapHours 与 pullGapText 仅对 suspected_gap 输出提示文案", async () => {
  const { formatPullGapHours, pullGapText } = await loadExportedPureFunctions("src/components/link-panel.tsx", [
    "formatPullGapHours",
    "pullGapText",
  ]);
  assert.equal(formatPullGapHours(3600), "2");
  assert.equal(formatPullGapHours(1800), "1");
  assert.equal(formatPullGapHours(2700), "1.5");
  assert.equal(formatPullGapHours(0), null);
  assert.equal(formatPullGapHours(null), null);
  assert.equal(formatPullGapHours(undefined), null);

  assert.equal(
    pullGapText({ state: "suspected_gap", last_ok_at: "2026-01-01T00:00:00Z", expected_interval_sec: 3600, overdue_sec: 120 }),
    "已超过 2 倍刷新间隔（2 小时）未成功拉取",
  );
  assert.equal(
    pullGapText({ state: "suspected_gap", last_ok_at: "2026-01-01T00:00:00Z", expected_interval_sec: null, overdue_sec: 120 }),
    "已超过 2 倍刷新间隔未成功拉取",
  );
  assert.equal(pullGapText({ state: "ok", last_ok_at: "2026-01-01T00:00:00Z", expected_interval_sec: 3600, overdue_sec: 0 }), null);
  assert.equal(pullGapText({ state: "inactive", last_ok_at: null, expected_interval_sec: null, overdue_sec: 0 }), null);
  assert.equal(pullGapText({ state: "unknown", last_ok_at: null, expected_interval_sec: null, overdue_sec: 0 }), null);
  assert.equal(pullGapText(null), null);
  assert.equal(pullGapText(undefined), null);
});

test("alert-rules.tsx 补齐 sub.pull_gap 与 cf.ranges_stale 且不提前写入后端未注册的 sub.protected_direct", async () => {
  const { alertKinds, alertMeta } = await loadExportedPureFunctions("src/components/alert-rules.tsx", [
    "alertKinds",
    "alertMeta",
  ]);
  assert.ok(alertKinds.includes("sub.pull_gap"), "alertKinds 缺少 sub.pull_gap");
  assert.ok(alertKinds.includes("cf.ranges_stale"), "alertKinds 缺少 cf.ranges_stale");
  assert.ok(alertKinds.includes("sub.protected_direct"), "alertKinds 缺少 sub.protected_direct");
  assert.deepEqual(alertMeta["sub.pull_gap"], {
    title: "订阅推测断档",
    detail: "订阅链接超过 2 倍刷新间隔未成功拉取",
  });
  assert.deepEqual(alertMeta["cf.ranges_stale"], {
    title: "Cloudflare IP 段更新异常",
    detail: "拉取 Cloudflare IP 段失败，正在沿用上次成功的数据",
  });
});

test("subscriptions.tsx 已挂载「保护域名」Tab 与 ProtectedHostsPanel 且路由仍仅管理员可访问", () => {
  const subSrc = fs.readFileSync(path.join(consoleDir, "src/pages/subscriptions.tsx"), "utf8");
  assert.ok(subSrc.includes("ProtectedHostsPanel"), "subscriptions.tsx 未渲染 ProtectedHostsPanel");
  assert.ok(subSrc.includes('value="protected"'), "subscriptions.tsx 缺少 protected Tab");
  assert.ok(subSrc.includes("保护域名"), "subscriptions.tsx 缺少「保护域名」文案");

  const appSrc = fs.readFileSync(path.join(consoleDir, "src/app.tsx"), "utf8");
  assert.ok(/path="\/subscriptions"\s+element=\{guard\(/.test(appSrc), "/subscriptions 路由必须保留管理员 guard");
});

test("describePullSource 与 resolvePullStatus 统一收口拉取记录的来源与状态判定", async () => {
  const { describePullSource, resolvePullStatus } = await loadExportedPureFunctions("src/components/link-panel.tsx", [
    "pullStatus",
    "resolvePullStatus",
    "describePullSource",
  ]);
  assert.deepEqual(describePullSource({ path: "proxy", via_gate_name: "HK-01" }), {
    kind: "proxy",
    gateName: "HK-01",
  });
  assert.deepEqual(describePullSource({ path: "proxy", via_gate_name: "" }), {
    kind: "proxy",
    gateName: undefined,
  });
  assert.deepEqual(describePullSource({ path: "direct", ip: "198.51.100.20", place: "日本东京", org: "AS1234" }), {
    kind: "direct",
    ip: "198.51.100.20",
    detail: "日本东京 · AS1234",
  });
  assert.deepEqual(describePullSource({ path: "direct", ip: "198.51.100.20", place: "日本东京" }), {
    kind: "direct",
    ip: "198.51.100.20",
    detail: "日本东京",
  });
  assert.deepEqual(describePullSource({ path: "direct", ip: "", place: "" }), {
    kind: "direct",
    ip: undefined,
    detail: "位置未知",
  });
  assert.deepEqual(describePullSource({ path: "unknown" }), { kind: "unknown" });
  assert.deepEqual(describePullSource({}), { kind: "unknown" });

  assert.deepEqual(resolvePullStatus("ok"), ["正常", "ok"]);
  assert.deepEqual(resolvePullStatus("not_started"), ["未到开始时间", "warn"]);
  assert.deepEqual(resolvePullStatus("expired"), ["已过结束时间", "warn"]);
  assert.deepEqual(resolvePullStatus("failed"), ["生成失败", "bad"]);
  assert.deepEqual(resolvePullStatus("weird"), ["weird", "warn"]);
});

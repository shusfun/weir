import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");
const repoRoot = path.resolve(consoleDir, "..", "..");
const centerDir = path.join(repoRoot, "internal", "center");
const require = createRequire(path.join(consoleDir, "package.json"));
const ts = require("typescript");

function stripGoComments(source) {
  let out = "";
  let i = 0;
  while (i < source.length) {
    const ch = source[i];
    const next = source[i + 1];
    if (ch === "/" && next === "/") {
      i += 2;
      while (i < source.length && source[i] !== "\n") i += 1;
      continue;
    }
    if (ch === "/" && next === "*") {
      i += 2;
      while (i < source.length && !(source[i] === "*" && source[i + 1] === "/")) i += 1;
      i += 2;
      continue;
    }
    if (ch === '"') {
      out += ch;
      i += 1;
      while (i < source.length) {
        const c = source[i];
        out += c;
        i += 1;
        if (c === "\\" && i < source.length) {
          out += source[i];
          i += 1;
          continue;
        }
        if (c === '"') break;
      }
      continue;
    }
    if (ch === "`") {
      out += ch;
      i += 1;
      while (i < source.length) {
        const c = source[i];
        out += c;
        i += 1;
        if (c === "`") break;
      }
      continue;
    }
    out += ch;
    i += 1;
  }
  return out;
}

function collectGoStringConsts(filePath) {
  const consts = new Map();
  const singleConstRe = /\bconst\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:string\s*)?=\s*(?:"((?:\\.|[^"\\])*)"|`([^`]*)`)/g;
  const blockConstRe = /\bconst\s*\(([\s\S]*?)\)/g;
  const entryRe = /\b([A-Za-z_][A-Za-z0-9_]*)\s*(?:string\s*)?=\s*(?:"((?:\\.|[^"\\])*)"|`([^`]*)`)/g;
  const decode = (dq, raw) => (raw !== undefined ? raw : JSON.parse(`"${dq}"`));

  const cleaned = stripGoComments(fs.readFileSync(filePath, "utf8"));
  for (const match of cleaned.matchAll(singleConstRe)) {
    consts.set(match[1], decode(match[2], match[3]));
  }
  for (const block of cleaned.matchAll(blockConstRe)) {
    for (const entry of block[1].matchAll(entryRe)) {
      consts.set(entry[1], decode(entry[2], entry[3]));
    }
  }
  return consts;
}

function readBackendAutoOptimizeConsts() {
  const policyPath = path.join(centerDir, "auto_optimize_policy.go");
  const policyConsts = collectGoStringConsts(policyPath);
  const statuses = [];
  const modes = [];

  for (const [name, value] of policyConsts) {
    if (name.startsWith("autoOptimizeStatus")) {
      statuses.push(value);
    } else if (name.startsWith("autoOptimizeMode")) {
      modes.push(value);
    }
  }

  assert.ok(statuses.length > 0, "未在 internal/center/auto_optimize_policy.go 中找到 autoOptimizeStatus* 常量");
  assert.ok(modes.length > 0, "未在 internal/center/auto_optimize_policy.go 中找到 autoOptimizeMode* 常量");

  // 确认其他非测试 Go 文件未重复定义 autoOptimizeStatus* / autoOptimizeMode* 常量。
  const duplicates = [];
  for (const entry of fs.readdirSync(centerDir)) {
    if (!entry.endsWith(".go") || entry.endsWith("_test.go") || entry === "auto_optimize_policy.go") {
      continue;
    }
    const otherConsts = collectGoStringConsts(path.join(centerDir, entry));
    for (const name of otherConsts.keys()) {
      if (name.startsWith("autoOptimizeStatus") || name.startsWith("autoOptimizeMode")) {
        duplicates.push(`${entry}:${name}`);
      }
    }
  }
  assert.deepEqual(duplicates, [], `autoOptimizeStatus*/autoOptimizeMode* 只能在 auto_optimize_policy.go 定义，发现重复: ${duplicates.join(", ")}`);

  return { statuses, modes };
}

function readFrontendConstArray(filePath, constName) {
  const source = fs.readFileSync(filePath, "utf8");
  const sf = ts.createSourceFile(filePath, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS);

  const unwrapExpr = (node) => {
    let cur = node;
    while (cur && (ts.isAsExpression(cur) || ts.isSatisfiesExpression(cur) || ts.isParenthesizedExpression(cur))) {
      cur = cur.expression;
    }
    return cur;
  };

  for (const stmt of sf.statements) {
    if (!ts.isVariableStatement(stmt)) continue;
    for (const decl of stmt.declarationList.declarations) {
      if (!ts.isIdentifier(decl.name) || decl.name.text !== constName || !decl.initializer) continue;
      const init = unwrapExpr(decl.initializer);
      assert.ok(init && ts.isArrayLiteralExpression(init), `${constName} 必须是数组字面量`);
      return init.elements.map((el) => {
        assert.ok(ts.isStringLiteralLike(el), `${constName} 元素必须是字符串字面量`);
        return el.text;
      });
    }
  }

  assert.fail(`未在 ${path.basename(filePath)} 中找到 ${constName}`);
}

function assertSameSet(label, backendValues, frontendValues) {
  assert.equal(new Set(backendValues).size, backendValues.length, `后端 ${label} 存在重复值`);
  assert.equal(new Set(frontendValues).size, frontendValues.length, `前端 ${label} 存在重复值`);

  const backendSet = new Set(backendValues);
  const frontendSet = new Set(frontendValues);
  const missingInConsole = backendValues.filter((v) => !frontendSet.has(v));
  const extraInConsole = frontendValues.filter((v) => !backendSet.has(v));

  assert.deepEqual(
    { missingInConsole, extraInConsole },
    { missingInConsole: [], extraInConsole: [] },
    `前后端 ${label} 不一致：控制台缺少 [${missingInConsole.join(", ")}]，控制台多出 [${extraInConsole.join(", ")}]`,
  );
}

test("auto-optimize.ts 的状态与模式常量与后端 internal/center/auto_optimize_policy.go 完全一致", () => {
  const backend = readBackendAutoOptimizeConsts();
  const tsPath = path.join(consoleDir, "src", "lib", "auto-optimize.ts");
  const frontendStatuses = readFrontendConstArray(tsPath, "AUTO_OPTIMIZE_STATUSES");
  const frontendModes = readFrontendConstArray(tsPath, "AUTO_OPTIMIZE_MODES");

  assertSameSet("自优化运行状态", backend.statuses, frontendStatuses);
  assertSameSet("自优化运行模式", backend.modes, frontendModes);
});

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
    if (ch === '"' || ch === "`") {
      const quote = ch;
      out += ch;
      i += 1;
      while (i < source.length) {
        const c = source[i];
        out += c;
        i += 1;
        if (quote === '"' && c === "\\" && i < source.length) {
          out += source[i];
          i += 1;
          continue;
        }
        if (c === quote) break;
      }
      continue;
    }
    out += ch;
    i += 1;
  }
  return out;
}

function collectGoStringConsts() {
  const consts = new Map();
  const singleConstRe = /\bconst\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:string\s*)?=\s*(?:"((?:\\.|[^"\\])*)"|`([^`]*)`)/g;
  const blockConstRe = /\bconst\s*\(([\s\S]*?)\)/g;
  const entryRe = /\b([A-Za-z_][A-Za-z0-9_]*)\s*(?:string\s*)?=\s*(?:"((?:\\.|[^"\\])*)"|`([^`]*)`)/g;
  const decode = (dq, raw) => (raw !== undefined ? raw : JSON.parse(`"${dq}"`));

  for (const name of fs.readdirSync(centerDir)) {
    if (!name.endsWith(".go") || name.endsWith("_test.go")) continue;
    const cleaned = stripGoComments(fs.readFileSync(path.join(centerDir, name), "utf8"));
    for (const m of cleaned.matchAll(singleConstRe)) {
      consts.set(m[1], decode(m[2], m[3]));
    }
    for (const block of cleaned.matchAll(blockConstRe)) {
      for (const entry of block[1].matchAll(entryRe)) {
        consts.set(entry[1], decode(entry[2], entry[3]));
      }
    }
  }
  return consts;
}

function splitTopLevelCommas(expr) {
  const parts = [];
  let cur = "";
  let depth = 0;
  let quote = "";
  for (let i = 0; i < expr.length; i += 1) {
    const ch = expr[i];
    if (quote) {
      cur += ch;
      if (quote === '"' && ch === "\\" && i + 1 < expr.length) {
        cur += expr[i + 1];
        i += 1;
        continue;
      }
      if (ch === quote) quote = "";
      continue;
    }
    if (ch === '"' || ch === "`") {
      quote = ch;
      cur += ch;
      continue;
    }
    if (ch === "(" || ch === "{" || ch === "[") depth += 1;
    else if (ch === ")" || ch === "}" || ch === "]") depth = Math.max(0, depth - 1);
    else if (ch === "," && depth === 0) {
      parts.push(cur.trim());
      cur = "";
      continue;
    }
    cur += ch;
  }
  if (cur.trim()) parts.push(cur.trim());
  return parts;
}

function resolveStatusToken(rawToken, goConsts) {
  const token = rawToken.trim();
  const strMatch = /^"((?:\\.|[^"\\])*)"$/.exec(token);
  if (strMatch) return JSON.parse(`"${strMatch[1]}"`);
  const rawMatch = /^`([^`]*)`$/.exec(token);
  if (rawMatch) return rawMatch[1];
  if (/^[A-Za-z_][A-Za-z0-9_]*$/.test(token) && goConsts.has(token)) {
    return goConsts.get(token);
  }
  return null;
}

function collectBackendOpsStatuses(goConsts) {
  const statuses = new Map();
  const add = (status, source) => {
    if (!status) return;
    if (!statuses.has(status)) statuses.set(status, new Set());
    statuses.get(status).add(source);
  };

  // 函数调用的第 3 个参数：字面量或 Go 常量标识符
  const callRe = /\b(?:markOpsRecord|finishOps)\s*\(([^;\n]+)\)/g;
  // opsRecord 结构体字面量里的 Status 字段
  const opsStructRe = /\bopsRecord\s*\{([^}]*)\}/g;
  const structStatusRe = /\bStatus\s*:\s*("([^"]+)"|`([^`]*)`|[A-Za-z_][A-Za-z0-9_]*)/g;
  // 单值或多重赋值里的 .OpsStatus / opsRecord 变量的 .Status
  const assignLineRe = /^([^\n:=]+?)\s*=\s*([^\n]+)$/gm;
  const autoOptStatusConstRe = /\bautoOptimizeStatus[A-Za-z0-9_]*\s*(?:string\s*)?=\s*"([^"]+)"/g;

  for (const name of fs.readdirSync(centerDir)) {
    if (!name.endsWith(".go") || name.endsWith("_test.go")) continue;
    const cleaned = stripGoComments(fs.readFileSync(path.join(centerDir, name), "utf8"));
    const isOpsFile = name === "ops_auto.go" || name === "ops_rejudge.go";

    for (const m of cleaned.matchAll(callRe)) {
      const args = splitTopLevelCommas(m[1]);
      if (args.length < 3) continue;
      const val = resolveStatusToken(args[2], goConsts);
      if (val) add(val, `${name} (markOpsRecord/finishOps)`);
    }

    for (const m of cleaned.matchAll(opsStructRe)) {
      for (const sm of m[1].matchAll(structStatusRe)) {
        const val = resolveStatusToken(sm[1], goConsts);
        if (val) add(val, `${name} (opsRecord{Status:})`);
      }
    }

    for (const m of cleaned.matchAll(assignLineRe)) {
      const lhsList = splitTopLevelCommas(m[1]);
      const rhsList = splitTopLevelCommas(m[2]);
      if (lhsList.length !== rhsList.length) continue;
      for (let idx = 0; idx < lhsList.length; idx += 1) {
        const lhs = lhsList[idx];
        const matchOpsStatus = /\.OpsStatus$/.test(lhs);
        const matchRecordStatus = isOpsFile && /\.(?:Status)$/.test(lhs);
        if (!matchOpsStatus && !matchRecordStatus) continue;
        const val = resolveStatusToken(rhsList[idx], goConsts);
        if (val) {
          add(val, `${name} (${matchOpsStatus ? "OpsStatus=" : "Status="})`);
        }
      }
    }

    if (name === "auto_optimize_policy.go") {
      for (const m of cleaned.matchAll(autoOptStatusConstRe)) {
        add(m[1], `${name} (autoOptimizeStatus*)`);
      }
    }
  }
  assert.ok(statuses.size > 0, "未从 internal/center 收集到任何运维记录状态");
  return statuses;
}

function readAutoOptimizeStatuses() {
  const libPath = path.join(consoleDir, "src", "lib", "auto-optimize.ts");
  const source = fs.readFileSync(libPath, "utf8");
  const sf = ts.createSourceFile(libPath, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS);

  const unwrap = (node) => {
    let cur = node;
    while (cur && (ts.isAsExpression(cur) || ts.isSatisfiesExpression(cur) || ts.isParenthesizedExpression(cur))) {
      cur = cur.expression;
    }
    return cur;
  };

  for (const stmt of sf.statements) {
    if (!ts.isVariableStatement(stmt)) continue;
    for (const decl of stmt.declarationList.declarations) {
      if (!ts.isIdentifier(decl.name) || decl.name.text !== "AUTO_OPTIMIZE_STATUSES" || !decl.initializer) continue;
      const init = unwrap(decl.initializer);
      assert.ok(init && ts.isArrayLiteralExpression(init), "AUTO_OPTIMIZE_STATUSES 必须是数组字面量");
      return init.elements.map((el) => {
        assert.ok(ts.isStringLiteralLike(el), "AUTO_OPTIMIZE_STATUSES 元素必须是字符串字面量");
        return el.text;
      });
    }
  }
  assert.fail("未在 apps/console/src/lib/auto-optimize.ts 中找到 AUTO_OPTIMIZE_STATUSES");
}

function parseOpsRecordsFile() {
  const tsxPath = path.join(consoleDir, "src", "features", "ai", "ops-records.tsx");
  const source = fs.readFileSync(tsxPath, "utf8");
  const sf = ts.createSourceFile(tsxPath, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  return { source, sf };
}

function collectFrontendOpsRecordStates(sf) {
  for (const stmt of sf.statements) {
    if (!ts.isVariableStatement(stmt)) continue;
    for (const decl of stmt.declarationList.declarations) {
      if (!ts.isIdentifier(decl.name) || decl.name.text !== "states" || !decl.initializer) continue;
      assert.ok(ts.isObjectLiteralExpression(decl.initializer), "ops-records.tsx 的 states 必须是对象字面量");
      const keys = new Set();
      for (const prop of decl.initializer.properties) {
        if (!ts.isPropertyAssignment(prop)) continue;
        if (ts.isIdentifier(prop.name) || ts.isStringLiteralLike(prop.name)) {
          keys.add(prop.name.text);
        }
      }
      return keys;
    }
  }
  assert.fail("未在 apps/console/src/features/ai/ops-records.tsx 中找到 states 表");
}

test("ops-records.tsx 专属状态表与 AUTO_OPTIMIZE_STATUSES 的并集覆盖后端全部运维状态", () => {
  const goConsts = collectGoStringConsts();
  const backend = collectBackendOpsStatuses(goConsts);
  const { sf } = parseOpsRecordsFile();
  const exclusiveStates = collectFrontendOpsRecordStates(sf);
  const autoOptStatuses = readAutoOptimizeStatuses();
  const merged = new Set([...exclusiveStates, ...autoOptStatuses]);

  // 锁定新扫描形态确实捕获了 judging / drafting / expired
  for (const mustHave of ["judging", "drafting", "expired"]) {
    assert.ok(backend.has(mustHave), `后端状态采集应包含 ${mustHave}`);
  }

  const missing = [];
  for (const [status, sources] of [...backend.entries()].sort()) {
    if (!merged.has(status)) {
      missing.push(`${status} (${[...sources].sort().join(", ")})`);
    }
  }

  assert.deepEqual(missing, [], `ops-records.tsx 专属表 ∪ AUTO_OPTIMIZE_STATUSES 缺少以下后端状态：\n${missing.join("\n")}`);
});

test("ops-records.tsx 不得重复硬编码 AUTO_OPTIMIZE_STATUSES 中的状态键", () => {
  const autoOptSet = new Set(readAutoOptimizeStatuses());
  const { sf } = parseOpsRecordsFile();
  const duplicated = [];
  const visit = (node) => {
    if (ts.isPropertyAssignment(node)) {
      const name = ts.isIdentifier(node.name) || ts.isStringLiteralLike(node.name) ? node.name.text : "";
      if (autoOptSet.has(name)) {
        const line = sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1;
        duplicated.push(`${name} (第 ${line} 行)`);
      }
    } else if (ts.isStringLiteralLike(node) && autoOptSet.has(node.text)) {
      const line = sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1;
      duplicated.push(`"${node.text}" (第 ${line} 行)`);
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);

  assert.deepEqual(
    duplicated,
    [],
    `ops-records.tsx 不得重复出现 AUTO_OPTIMIZE_STATUSES 字面量键，应统一经 autoOptimizeStatusMeta 读取：\n${duplicated.join("\n")}`,
  );
});

import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");
const repoRoot = path.resolve(consoleDir, "..", "..");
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

function readBackendJudgeProtocols() {
  const goFile = path.join(repoRoot, "internal", "center", "judge_protocol.go");
  const cleaned = stripGoComments(fs.readFileSync(goFile, "utf8"));

  const consts = new Map();
  const blockRe = /\bconst\s*\(([\s\S]*?)\)/g;
  const entryRe = /\b([A-Za-z_][A-Za-z0-9_]*)\s+judgeProtocol\s*=\s*"([^"]+)"/g;
  for (const block of cleaned.matchAll(blockRe)) {
    for (const entry of block[1].matchAll(entryRe)) {
      consts.set(entry[1], entry[2]);
    }
  }
  assert.ok(consts.size > 0, "未在 judge_protocol.go 中解析到 judgeProtocol 常量");

  const listMatch = cleaned.match(/\bvar\s+judgeProtocols\s*=\s*\[\]judgeProtocol\s*\{([\s\S]*?)\}/);
  assert.ok(listMatch, "未在 judge_protocol.go 中找到 var judgeProtocols = []judgeProtocol{...}");

  const tokens = listMatch[1]
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
  assert.ok(tokens.length > 0, "judgeProtocols 列表为空");

  return tokens.map((tok) => {
    if (tok.startsWith('"') && tok.endsWith('"')) return JSON.parse(tok);
    assert.ok(consts.has(tok), `judgeProtocols 中的常量 ${tok} 未找到定义`);
    return consts.get(tok);
  });
}

function readFrontendJudgeProtocols() {
  const tsFile = path.join(consoleDir, "src", "features", "ai", "judge-protocol.ts");
  const source = fs.readFileSync(tsFile, "utf8");
  const sf = ts.createSourceFile(tsFile, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS);

  const unwrap = (node) => {
    let cur = node;
    while (cur && (ts.isAsExpression(cur) || ts.isSatisfiesExpression(cur) || ts.isParenthesizedExpression(cur))) {
      cur = cur.expression;
    }
    return cur;
  };

  let protocols = null;
  let metaKeys = null;
  let metaComplete = true;

  for (const stmt of sf.statements) {
    if (!ts.isVariableStatement(stmt)) continue;
    for (const decl of stmt.declarationList.declarations) {
      if (!ts.isIdentifier(decl.name) || !decl.initializer) continue;
      if (decl.name.text === "JUDGE_PROTOCOLS") {
        const init = unwrap(decl.initializer);
        assert.ok(init && ts.isArrayLiteralExpression(init), "JUDGE_PROTOCOLS 必须是数组字面量");
        protocols = init.elements.map((el) => {
          assert.ok(ts.isStringLiteralLike(el), "JUDGE_PROTOCOLS 元素必须是字符串字面量");
          return el.text;
        });
      } else if (decl.name.text === "JUDGE_PROTOCOL_META") {
        const init = unwrap(decl.initializer);
        assert.ok(init && ts.isObjectLiteralExpression(init), "JUDGE_PROTOCOL_META 必须是对象字面量");
        metaKeys = [];
        for (const prop of init.properties) {
          assert.ok(ts.isPropertyAssignment(prop), "JUDGE_PROTOCOL_META 属性必须是字面量赋值");
          const key = ts.isIdentifier(prop.name) || ts.isStringLiteralLike(prop.name) ? prop.name.text : null;
          assert.ok(key, "JUDGE_PROTOCOL_META 键必须是标识符或字符串");
          metaKeys.push(key);
          const val = unwrap(prop.initializer);
          assert.ok(val && ts.isObjectLiteralExpression(val), `JUDGE_PROTOCOL_META[${key}] 必须是对象`);
          const fields = new Map();
          for (const f of val.properties) {
            if (ts.isPropertyAssignment(f) && ts.isIdentifier(f.name) && ts.isStringLiteralLike(f.initializer)) {
              fields.set(f.name.text, f.initializer.text.trim());
            }
          }
          for (const required of [
            "label",
            "baseUrlPlaceholder",
            "baseUrlHint",
            "modelPlaceholder",
            "keyPlaceholder",
          ]) {
            if (!fields.get(required)) metaComplete = false;
          }
        }
      }
    }
  }

  assert.ok(Array.isArray(protocols), "未找到 JUDGE_PROTOCOLS");
  assert.ok(Array.isArray(metaKeys), "未找到 JUDGE_PROTOCOL_META");
  return { protocols, metaKeys, metaComplete };
}

test("前后端判断模型协议枚举逐项同序相等，且每项元数据完整", () => {
  const backend = readBackendJudgeProtocols();
  const frontend = readFrontendJudgeProtocols();

  assert.deepEqual(frontend.protocols, backend, "前端 JUDGE_PROTOCOLS 与后端 judgeProtocols 顺序或成员不一致");
  assert.deepEqual(frontend.metaKeys, backend, "JUDGE_PROTOCOL_META 必须按同序完整覆盖所有协议");
  assert.equal(frontend.metaComplete, true, "每个协议的 label/占位符/提示 均不能为空");
});

function readBackendJudgeEndpointChecks() {
  const goFile = path.join(repoRoot, "internal", "center", "judge_client.go");
  const cleaned = stripGoComments(fs.readFileSync(goFile, "utf8"));
  const fnMatch = cleaned.match(/\bfunc\s+judgePathHasEndpoint\s*\([^)]*\)\s*bool\s*\{([\s\S]*?)\n\}/);
  assert.ok(fnMatch, "未在 judge_client.go 中找到 func judgePathHasEndpoint(...) bool");
  const body = fnMatch[1];

  const containsMatch = body.match(/strings\.Contains\s*\([^,]+,\s*"([^"]+)"\s*\)/);
  assert.ok(containsMatch, "未在 judgePathHasEndpoint 中找到 strings.Contains 字面量");
  const substring = containsMatch[1];

  const sliceMatch = body.match(/\[\]string\s*\{([\s\S]*?)\}/);
  assert.ok(sliceMatch, "未在 judgePathHasEndpoint 中找到 []string{...} 后缀切片");
  const suffixes = [...sliceMatch[1].matchAll(/"([^"]+)"/g)].map((m) => m[1]);
  assert.ok(suffixes.length > 0, "judgePathHasEndpoint 后缀切片为空");
  return { substring, suffixes };
}

function readFrontendJudgeEndpointChecks() {
  const tsFile = path.join(consoleDir, "src", "features", "ai", "judge-protocol.ts");
  const source = fs.readFileSync(tsFile, "utf8");
  const sf = ts.createSourceFile(tsFile, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS);

  const unwrap = (node) => {
    let cur = node;
    while (cur && (ts.isAsExpression(cur) || ts.isSatisfiesExpression(cur) || ts.isParenthesizedExpression(cur))) {
      cur = cur.expression;
    }
    return cur;
  };

  let substring = null;
  let suffixes = null;
  for (const stmt of sf.statements) {
    if (!ts.isVariableStatement(stmt)) continue;
    for (const decl of stmt.declarationList.declarations) {
      if (!ts.isIdentifier(decl.name) || !decl.initializer) continue;
      if (decl.name.text === "JUDGE_ENDPOINT_SUBSTRING") {
        const init = unwrap(decl.initializer);
        assert.ok(init && ts.isStringLiteralLike(init), "JUDGE_ENDPOINT_SUBSTRING 必须是字符串字面量");
        substring = init.text;
      } else if (decl.name.text === "JUDGE_ENDPOINT_SUFFIXES") {
        const init = unwrap(decl.initializer);
        assert.ok(init && ts.isArrayLiteralExpression(init), "JUDGE_ENDPOINT_SUFFIXES 必须是数组字面量");
        suffixes = init.elements.map((el) => {
          assert.ok(ts.isStringLiteralLike(el), "JUDGE_ENDPOINT_SUFFIXES 元素必须是字符串字面量");
          return el.text;
        });
      }
    }
  }
  assert.ok(typeof substring === "string", "未在 judge-protocol.ts 中找到 JUDGE_ENDPOINT_SUBSTRING");
  assert.ok(Array.isArray(suffixes), "未在 judge-protocol.ts 中找到 JUDGE_ENDPOINT_SUFFIXES");
  return { substring, suffixes };
}

test("前后端判断模型端点后缀校验字面量逐项相等", () => {
  const backend = readBackendJudgeEndpointChecks();
  const frontend = readFrontendJudgeEndpointChecks();

  assert.equal(
    frontend.substring,
    backend.substring,
    "前端 JUDGE_ENDPOINT_SUBSTRING 与后端 judgePathHasEndpoint 不一致",
  );
  assert.deepEqual(
    frontend.suffixes,
    backend.suffixes,
    "前端 JUDGE_ENDPOINT_SUFFIXES 与后端 judgePathHasEndpoint 不一致",
  );
});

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

function collectGoStringConsts(goFiles) {
  const consts = new Map();
  const singleConstRe = /\bconst\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:string\s*)?=\s*(?:"((?:\\.|[^"\\])*)"|`([^`]*)`)/g;
  const blockConstRe = /\bconst\s*\(([\s\S]*?)\)/g;
  const entryRe = /\b([A-Za-z_][A-Za-z0-9_]*)\s*(?:string\s*)?=\s*(?:"((?:\\.|[^"\\])*)"|`([^`]*)`)/g;
  const decode = (dq, raw) => (raw !== undefined ? raw : JSON.parse(`"${dq}"`));

  for (const filePath of goFiles) {
    const cleaned = stripGoComments(fs.readFileSync(filePath, "utf8"));
    for (const match of cleaned.matchAll(singleConstRe)) {
      consts.set(match[1], decode(match[2], match[3]));
    }
    for (const block of cleaned.matchAll(blockConstRe)) {
      for (const entry of block[1].matchAll(entryRe)) {
        consts.set(entry[1], decode(entry[2], entry[3]));
      }
    }
  }
  return consts;
}

function readBackendAlertRegistry() {
  const alertsGo = path.join(centerDir, "alerts.go");
  const cleaned = stripGoComments(fs.readFileSync(alertsGo, "utf8"));
  const registryMatch = cleaned.match(/\bvar\s+alertRegistry\s*=\s*\[\]string\s*\{([\s\S]*?)\}/);
  assert.ok(registryMatch, "未在 internal/center/alerts.go 中找到 var alertRegistry = []string{...}");

  const tokens = registryMatch[1]
    .split(",")
    .map((item) => item.trim())
    .filter(Boolean);
  assert.ok(tokens.length > 0, "alertRegistry 解析结果为空");

  const entries = fs.readdirSync(centerDir);
  const alertFiles = entries
    .filter((name) => name.startsWith("alerts") && name.endsWith(".go") && !name.endsWith("_test.go"))
    .map((name) => path.join(centerDir, name));
  let consts = collectGoStringConsts(alertFiles);

  const unresolved = tokens.filter(
    (tok) => !(tok.startsWith('"') || tok.startsWith("`")) && !consts.has(tok),
  );
  if (unresolved.length > 0) {
    const allGoFiles = entries
      .filter((name) => name.endsWith(".go") && !name.endsWith("_test.go"))
      .map((name) => path.join(centerDir, name));
    consts = collectGoStringConsts(allGoFiles);
  }

  return tokens.map((tok) => {
    if (tok.startsWith('"') && tok.endsWith('"')) return JSON.parse(tok);
    if (tok.startsWith("`") && tok.endsWith("`")) return tok.slice(1, -1);
    assert.ok(consts.has(tok), `alertRegistry 中的常量 ${tok} 未在 internal/center/*.go 中找到字符串定义`);
    return consts.get(tok);
  });
}

function readFrontendAlertRules() {
  const filePath = path.join(consoleDir, "src", "components", "alert-rules.tsx");
  const source = fs.readFileSync(filePath, "utf8");
  const sf = ts.createSourceFile(filePath, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);

  let kinds = null;
  let metaEntries = null;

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
      if (!ts.isIdentifier(decl.name) || !decl.initializer) continue;
      if (decl.name.text === "alertKinds") {
        const init = unwrapExpr(decl.initializer);
        assert.ok(init && ts.isArrayLiteralExpression(init), "alertKinds 必须是数组字面量");
        kinds = init.elements.map((el) => {
          assert.ok(ts.isStringLiteralLike(el), "alertKinds 元素必须是字符串字面量");
          return el.text;
        });
      } else if (decl.name.text === "alertMeta") {
        const init = unwrapExpr(decl.initializer);
        assert.ok(init && ts.isObjectLiteralExpression(init), "alertMeta 必须是对象字面量");
        metaEntries = new Map();
        for (const prop of init.properties) {
          assert.ok(ts.isPropertyAssignment(prop), "alertMeta 属性必须是字面量赋值");
          const key = ts.isIdentifier(prop.name) || ts.isStringLiteralLike(prop.name)
            ? prop.name.text
            : null;
          assert.ok(key, "alertMeta 属性键必须是标识符或字符串");
          const value = unwrapExpr(prop.initializer);
          assert.ok(value && ts.isObjectLiteralExpression(value), `alertMeta[${key}] 必须是对象字面量`);
          const fields = new Map();
          for (const field of value.properties) {
            if (ts.isPropertyAssignment(field) && ts.isIdentifier(field.name) && ts.isStringLiteralLike(field.initializer)) {
              fields.set(field.name.text, field.initializer.text.trim());
            }
          }
          metaEntries.set(key, {
            title: fields.get("title") ?? "",
            detail: fields.get("detail") ?? "",
          });
        }
      }
    }
  }

  assert.ok(Array.isArray(kinds), "未在 alert-rules.tsx 中找到 alertKinds");
  assert.ok(metaEntries instanceof Map, "未在 alert-rules.tsx 中找到 alertMeta");
  return { kinds, metaEntries };
}

test("alert-rules.tsx 告警类型清单与后端 internal/center/alerts.go alertRegistry 完全一致", () => {
  const backendKinds = readBackendAlertRegistry();
  const { kinds: frontendKinds, metaEntries } = readFrontendAlertRules();

  assert.equal(new Set(backendKinds).size, backendKinds.length, "后端 alertRegistry 存在重复告警类型");
  assert.equal(new Set(frontendKinds).size, frontendKinds.length, "前端 alertKinds 存在重复告警类型");

  for (const kind of frontendKinds) {
    const meta = metaEntries.get(kind);
    assert.ok(meta, `alertMeta 缺少 ${kind}`);
    assert.ok(meta.title.length > 0, `alertMeta[${kind}].title 不能为空`);
    assert.ok(meta.detail.length > 0, `alertMeta[${kind}].detail 不能为空`);
  }
  const extraMeta = [...metaEntries.keys()].filter((k) => !frontendKinds.includes(k));
  assert.deepEqual(extraMeta, [], `alertMeta 存在未登记于 alertKinds 的多余项: ${extraMeta.join(", ")}`);

  const backendSet = new Set(backendKinds);
  const frontendSet = new Set(frontendKinds);
  const missingInConsole = backendKinds.filter((k) => !frontendSet.has(k));
  const extraInConsole = frontendKinds.filter((k) => !backendSet.has(k));

  assert.deepEqual(
    { missingInConsole, extraInConsole },
    { missingInConsole: [], extraInConsole: [] },
    `前后端告警类型不一致：控制台缺少 [${missingInConsole.join(", ")}]，控制台多出 [${extraInConsole.join(", ")}]`,
  );
});

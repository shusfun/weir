import { test } from "node:test";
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

function parseGoStructJsonKeys(source, structName) {
  const cleaned = stripGoComments(source);
  const headerRe = new RegExp(`\\btype\\s+${structName}\\s+struct\\s*\\{`);
  const headerMatch = headerRe.exec(cleaned);
  assert.ok(headerMatch, `未找到 type ${structName} struct`);

  const openIdx = headerMatch.index + headerMatch[0].length - 1;
  let depth = 1;
  let i = openIdx + 1;
  while (i < cleaned.length && depth > 0) {
    const ch = cleaned[i];
    if (ch === '"' || ch === "`") {
      const quote = ch;
      i += 1;
      while (i < cleaned.length) {
        const c = cleaned[i];
        i += 1;
        if (quote === '"' && c === "\\" && i < cleaned.length) {
          i += 1;
          continue;
        }
        if (c === quote) break;
      }
      continue;
    }
    if (ch === "{") depth += 1;
    else if (ch === "}") depth -= 1;
    i += 1;
  }
  assert.equal(depth, 0, `type ${structName} struct 花括号未闭合`);

  const body = cleaned.slice(openIdx + 1, i - 1);
  const keys = [];
  for (const m of body.matchAll(/`[^`]*\bjson:"([^",]+)[^"]*"[^`]*`/g)) {
    const key = m[1];
    if (key && key !== "-") keys.push(key);
  }
  return keys;
}

function readBackendCounts24hKeys() {
  const goPath = path.join(repoRoot, "internal", "center", "auto_optimize_policy.go");
  const source = fs.readFileSync(goPath, "utf8");
  const keys = parseGoStructJsonKeys(source, "autoOptimizeCounts24h");
  assert.ok(keys.length > 0, "autoOptimizeCounts24h 中未解析到任何 json 标签");
  return keys;
}

function readFrontendCounts24hKeys() {
  const tsPath = path.join(consoleDir, "src", "lib", "auto-optimize.ts");
  const source = fs.readFileSync(tsPath, "utf8");
  const sf = ts.createSourceFile(tsPath, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS);

  for (const stmt of sf.statements) {
    if (!ts.isInterfaceDeclaration(stmt) || stmt.name.text !== "AutoOptimizeCounts24h") continue;
    const keys = [];
    for (const member of stmt.members) {
      if (!ts.isPropertySignature(member)) continue;
      if (ts.isIdentifier(member.name) || ts.isStringLiteralLike(member.name)) {
        keys.push(member.name.text);
      } else {
        assert.fail(`AutoOptimizeCounts24h 包含不支持的属性名节点: ${member.name.getText(sf)}`);
      }
    }
    return keys;
  }

  assert.fail("未在 apps/console/src/lib/auto-optimize.ts 中找到 interface AutoOptimizeCounts24h");
}

test("parseGoStructJsonKeys 剥离注释并使用花括号配平解析", () => {
  const fixture = `
  type sampleCounts struct {
    Active int \`json:"active"\`
    // Commented int \`json:"commented_line"\`
    /* Block int \`json:"commented_block"\` */
    Nested struct { Inner string } \`json:"nested"\`
    Ignored int \`json:"-"\`
    Trailing int \`json:"trailing,omitempty"\` // trailing comment \`json:"fake"\`
  }
  `;
  assert.deepEqual(parseGoStructJsonKeys(fixture, "sampleCounts"), [
    "active",
    "nested",
    "trailing",
  ]);
});

test("AutoOptimizeCounts24h 接口键集与后端 autoOptimizeCounts24h json 标签完全一致", () => {
  const backendKeys = readBackendCounts24hKeys();
  const frontendKeys = readFrontendCounts24hKeys();

  assert.equal(new Set(backendKeys).size, backendKeys.length, "后端 autoOptimizeCounts24h 存在重复 json 键");
  assert.equal(new Set(frontendKeys).size, frontendKeys.length, "前端 AutoOptimizeCounts24h 存在重复属性名");

  const backendSet = new Set(backendKeys);
  const frontendSet = new Set(frontendKeys);
  const missingInConsole = backendKeys.filter((k) => !frontendSet.has(k));
  const extraInConsole = frontendKeys.filter((k) => !backendSet.has(k));

  assert.deepEqual(
    { missingInConsole, extraInConsole },
    { missingInConsole: [], extraInConsole: [] },
    `前后端 counts_24h 键集不一致：控制台缺少 [${missingInConsole.join(", ")}]，控制台多出 [${extraInConsole.join(", ")}]`,
  );
});

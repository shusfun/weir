import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(testDir, "../../..");
const controlsCss = fs.readFileSync(path.join(repoRoot, "packages/ui/src/styles/controls.css"), "utf8");
const tokensCss = fs.readFileSync(path.join(repoRoot, "packages/ui/src/styles/tokens.css"), "utf8");
const shellCss = fs.readFileSync(path.join(repoRoot, "apps/console/src/styles/shell.css"), "utf8");

function readTokenPx(name) {
  const m = tokensCss.match(new RegExp(`${name}:\\s*(\\d+(?:\\.\\d+)?)px`));
  assert.ok(m, `tokens.css 未找到像素变量 ${name}`);
  return Number(m[1]);
}

function extractBlocks(css, headerRegex) {
  const re = new RegExp(headerRegex.source, "g");
  const blocks = [];
  let m;
  while ((m = re.exec(css)) !== null) {
    let idx = m.index + m[0].length;
    let depth = 1;
    while (idx < css.length && depth > 0) {
      if (css[idx] === "{") depth += 1;
      else if (css[idx] === "}") depth -= 1;
      idx += 1;
    }
    assert.equal(depth, 0, `样式块大括号未闭合：${headerRegex}`);
    blocks.push(css.slice(m.index + m[0].length, idx - 1));
  }
  return blocks;
}

test("controls.css 移动端按钮高度满足 xs <= sm <= 默认，且 xs 不继承触屏 min-width", () => {
  const blocks = extractBlocks(
    controlsCss,
    /@media\s*\(pointer:\s*coarse\),\s*\(max-width:\s*767\.98px\)\s*\{/,
  );
  const block = blocks.find((b) => /\.weir-button\s*\{/.test(b));
  assert.ok(block, "controls.css 移动端媒体查询中未找到 .weir-button 规则");

  const baseMatch = block.match(/\.weir-button\s*\{[^}]*--weir-button-height:\s*var\((--weir-tap[a-z-]*)\)/);
  const smMatch = block.match(/\.weir-button-sm\s*\{[^}]*--weir-button-height:\s*var\((--weir-tap[a-z-]*)\)/);
  const xsRule = block.match(/\.weir-button-xs\s*\{([^}]*)\}/);

  assert.ok(baseMatch, "移动端 .weir-button 必须使用 --weir-tap* 变量");
  assert.equal(baseMatch[1], "--weir-tap-touch");
  assert.ok(smMatch, "移动端 .weir-button-sm 必须使用 --weir-tap* 变量");
  assert.equal(smMatch[1], "--weir-tap");
  assert.ok(xsRule, "移动端必须显式定义 .weir-button-xs 防止继承 min-width: var(--weir-tap-touch)");
  assert.match(xsRule[1], /min-width:\s*0\b/);

  const xsToken = xsRule[1].match(/--weir-button-height:\s*var\((--weir-tap[a-z-]*)\)/);
  assert.ok(xsToken, "移动端 .weir-button-xs 必须通过 --weir-tap* 变量设置高度");

  const xsPx = readTokenPx(xsToken[1]);
  const smPx = readTokenPx(smMatch[1]);
  const basePx = readTokenPx(baseMatch[1]);
  assert.ok(xsPx <= smPx && smPx <= basePx, `移动端按钮高度倒挂: xs=${xsPx} sm=${smPx} default=${basePx}`);
});

test("shell.css 窄屏 .topbar-tools 使用 token 间距而非 gap: 0", () => {
  const blocks = extractBlocks(shellCss, /@media\s*\(max-width:\s*900px\)\s*\{/);
  const block = blocks.find((b) => /\.topbar-tools\s*\{/.test(b));
  assert.ok(block, "shell.css 窄屏媒体查询中未找到 .topbar-tools 规则");
  const ruleMatch = block.match(/\.topbar-tools\s*\{([^}]*)\}/);
  assert.ok(ruleMatch, "窄屏未找到 .topbar-tools 规则");
  assert.doesNotMatch(ruleMatch[1], /gap:\s*0\s*;/);
  assert.match(ruleMatch[1], /gap:\s*var\(--weir-(?:space|gap)-[a-z0-9-]+\)/);
});

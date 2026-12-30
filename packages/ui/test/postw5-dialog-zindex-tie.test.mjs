import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { dialogLayerZIndex } from "../src/dialog.tsx";

const here = path.dirname(fileURLToPath(import.meta.url));
const tokensCss = fs.readFileSync(path.resolve(here, "../src/styles/tokens.css"), "utf8");

function readTokenNumber(name) {
  const match = tokensCss.match(new RegExp(`${name}:\\s*(\\d+)\\s*;`));
  assert.ok(match, `tokens.css 应定义整数层级变量 ${name}`);
  return Number(match[1]);
}

function evalCssZIndex(expr, vars) {
  const replaced = expr.replace(/var\((--[a-z0-9-]+)\)/g, (_, name) => {
    assert.ok(name in vars, `未知 CSS 变量 ${name}`);
    return String(vars[name]);
  });
  const evalSimple = (s) => {
    const t = s.trim();
    if (/^\d+$/.test(t)) return Number(t);
    const calcMatch = t.match(/^calc\((.+)\)$/);
    if (calcMatch) return evalSimple(calcMatch[1]);
    const parts = t.split(/\s+([+-])\s+/);
    assert.ok(parts.length >= 3 && parts.length % 2 === 1, `无法解析表达式: ${t}`);
    let acc = evalSimple(parts[0]);
    for (let i = 1; i < parts.length; i += 2) {
      const op = parts[i];
      const rhs = evalSimple(parts[i + 1]);
      acc = op === "+" ? acc + rhs : acc - rhs;
    }
    return acc;
  };
  const minMatch = replaced.match(/^min\((.+),\s*(.+)\)$/);
  if (minMatch) {
    return Math.min(evalSimple(minMatch[1]), evalSimple(minMatch[2]));
  }
  return evalSimple(replaced);
}

test("PostW5: page 层任意深度 z-index 严格小于 top 层第 0 层，top 层任意深度严格小于 floating", () => {
  const zDialog = readTokenNumber("--weir-z-dialog");
  const zDialogTop = readTokenNumber("--weir-z-dialog-top");
  const zFloating = readTokenNumber("--weir-z-floating");
  const topZero = evalCssZIndex(dialogLayerZIndex("top", 0), {
    "--weir-z-dialog": zDialog,
    "--weir-z-dialog-top": zDialogTop,
    "--weir-z-floating": zFloating,
    "--weir-dialog-depth": 0,
  });

  for (const depth of [0, 1, 5, 9, 10, 11, 25, 100]) {
    const vars = {
      "--weir-z-dialog": zDialog,
      "--weir-z-dialog-top": zDialogTop,
      "--weir-z-floating": zFloating,
      "--weir-dialog-depth": depth,
    };
    const pageValue = evalCssZIndex(dialogLayerZIndex("page", depth), vars);
    assert.ok(
      pageValue < topZero,
      `page 层 depth=${depth} 的 z-index (${pageValue}) 必须严格小于 top 层 depth=0 (${topZero})`,
    );
    const topValue = evalCssZIndex(dialogLayerZIndex("top", depth), vars);
    assert.ok(
      topValue < zFloating,
      `top 层 depth=${depth} 的 z-index (${topValue}) 必须严格小于 --weir-z-floating (${zFloating})`,
    );
  }
});

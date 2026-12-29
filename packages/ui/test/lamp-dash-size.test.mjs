import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const cssPath = path.resolve(here, "../src/styles/instruments.css");
const cssSource = fs.readFileSync(cssPath, "utf8");

function stripComments(css) {
  return css.replace(/\/\*[\s\S]*?\*\//g, "");
}

function parseRules(css) {
  const cleaned = stripComments(css);
  const rules = [];
  let i = 0;
  while (i < cleaned.length) {
    const braceOpen = cleaned.indexOf("{", i);
    if (braceOpen === -1) break;
    const selector = cleaned.slice(i, braceOpen).trim();
    if (selector.startsWith("@layer")) {
      i = braceOpen + 1;
      continue;
    }
    let depth = 1;
    let j = braceOpen + 1;
    while (j < cleaned.length && depth > 0) {
      if (cleaned[j] === "{") depth += 1;
      else if (cleaned[j] === "}") depth -= 1;
      j += 1;
    }
    const body = cleaned.slice(braceOpen + 1, j - 1);
    if (!selector.startsWith("@")) {
      const decls = {};
      for (const part of body.split(";")) {
        const colon = part.indexOf(":");
        if (colon === -1) continue;
        const prop = part.slice(0, colon).trim();
        const val = part.slice(colon + 1).trim();
        if (prop) decls[prop] = val;
      }
      for (const sel of selector.split(",").map((s) => s.trim()).filter(Boolean)) {
        rules.push({ selector: sel, decls });
      }
    }
    i = j;
  }
  return rules;
}

function resolveValue(raw, vars, seen = new Set()) {
  if (raw == null) return null;
  const trimmed = raw.trim();
  const varMatch = /^var\((--[A-Za-z0-9_-]+)(?:\s*,\s*([^)]+))?\)$/.exec(trimmed);
  if (varMatch) {
    const [, name, fallback] = varMatch;
    if (seen.has(name)) return null;
    seen.add(name);
    if (vars[name] != null) return resolveValue(vars[name], vars, seen);
    if (fallback != null) return resolveValue(fallback, vars, seen);
    return null;
  }
  return trimmed;
}

function parsePx(raw, vars) {
  const val = resolveValue(raw, vars);
  if (val == null) return null;
  const m = /^(-?\d+(?:\.\d+)?)px$/.exec(val);
  return m ? Number(m[1]) : null;
}

function parseBorderWidthPx(decls, vars) {
  if (decls["border-width"] != null) {
    return parsePx(decls["border-width"], vars);
  }
  if (decls.border != null) {
    const token = decls.border.trim().split(/\s+/)[0];
    return parsePx(token, vars);
  }
  return 0;
}

function computeLampStyle(rules, sizeAttr, toneAttr) {
  const baseDecls = {};
  const sizeDecls = {};
  const toneDecls = {};
  const afterDecls = {};
  const sizeToneAfterDecls = {};

  for (const rule of rules) {
    const s = rule.selector;
    if (s === ".weir-lamp") Object.assign(baseDecls, rule.decls);
    else if (sizeAttr && s === `.weir-lamp[data-size="${sizeAttr}"]`) Object.assign(sizeDecls, rule.decls);
    else if (s === `.weir-lamp[data-tone="${toneAttr}"]`) Object.assign(toneDecls, rule.decls);
    else if (s === `.weir-lamp[data-tone="${toneAttr}"]::after`) Object.assign(afterDecls, rule.decls);
    else if (
      sizeAttr &&
      (s === `.weir-lamp[data-size="${sizeAttr}"][data-tone="${toneAttr}"]::after` ||
        s === `.weir-lamp[data-tone="${toneAttr}"][data-size="${sizeAttr}"]::after`)
    ) {
      Object.assign(sizeToneAfterDecls, rule.decls);
    } else if (sizeAttr && s === `.weir-lamp[data-size="${sizeAttr}"][data-tone="${toneAttr}"]`) {
      Object.assign(toneDecls, rule.decls);
    } else if (sizeAttr && s === `.weir-lamp[data-tone="${toneAttr}"][data-size="${sizeAttr}"]`) {
      Object.assign(toneDecls, rule.decls);
    }
  }

  const merged = { ...baseDecls, ...sizeDecls, ...toneDecls };
  const vars = {};
  for (const [k, v] of Object.entries(merged)) {
    if (k.startsWith("--")) vars[k] = v;
  }
  const after = { ...afterDecls, ...sizeToneAfterDecls };
  for (const [k, v] of Object.entries(after)) {
    if (k.startsWith("--")) vars[k] = v;
  }

  return { merged, after, vars };
}

test("StatusLamp 在 sm / default / lg 下 border-box 未知横线宽度均 >= 2px 且与 off 可区分", () => {
  const rules = parseRules(cssSource);
  const sizes = [
    { name: "sm", attr: "sm", expectedSize: 6 },
    { name: "default", attr: null, expectedSize: 8 },
    { name: "lg", attr: "lg", expectedSize: 10 },
  ];

  for (const { name, attr, expectedSize } of sizes) {
    const unknown = computeLampStyle(rules, attr, "unknown");
    const off = computeLampStyle(rules, attr, "off");

    const width = parsePx(unknown.merged.width, unknown.vars);
    const height = parsePx(unknown.merged.height, unknown.vars);
    assert.equal(width, expectedSize, `${name} 尺寸 width 应为 ${expectedSize}px`);
    assert.equal(height, expectedSize, `${name} 尺寸 height 应为 ${expectedSize}px`);

    const borderWidth = parseBorderWidthPx(unknown.merged, unknown.vars);
    assert.ok(borderWidth != null && borderWidth > 0, `${name} 尺寸 unknown 应有正数边框宽度`);

    const paddingBox = width - 2 * borderWidth;
    const hasAfter = unknown.after.content !== undefined && unknown.after.content !== "none";
    assert.equal(hasAfter, true, `${name} 尺寸 unknown 应渲染 ::after 横线`);

    let dashWidth;
    if (unknown.after.width != null) {
      dashWidth = parsePx(unknown.after.width, unknown.vars);
    } else if (unknown.after["inset-inline"] != null) {
      const inset = parsePx(unknown.after["inset-inline"], unknown.vars);
      assert.ok(inset != null, `${name} 尺寸 ::after inset-inline 应可解析为 px`);
      dashWidth = paddingBox - 2 * inset;
    } else {
      const left = parsePx(unknown.after.left, unknown.vars);
      const right = parsePx(unknown.after.right, unknown.vars);
      assert.ok(left != null && right != null, `${name} 尺寸 ::after 必须定义 width / inset-inline / left+right`);
      dashWidth = paddingBox - left - right;
    }

    const dashHeight = parsePx(unknown.after.height, unknown.vars);
    assert.ok(
      dashWidth != null && dashWidth >= 2,
      `${name} 尺寸 border-box 下 unknown 横线宽度为 ${dashWidth}px（paddingBox=${paddingBox}px），必须 >= 2px`,
    );
    assert.ok(
      dashWidth < paddingBox,
      `${name} 尺寸 unknown 横线宽度 ${dashWidth}px 应小于内框 ${paddingBox}px 以留出间隙`,
    );
    assert.ok(
      dashHeight != null && dashHeight > 0,
      `${name} 尺寸 unknown 横线高度应 > 0px`,
    );

    const offHasAfter = off.after.content !== undefined && off.after.content !== "none";
    assert.equal(offHasAfter, false, `${name} 尺寸 off 不应渲染 ::after 横线，以便与 unknown 区分`);
    assert.notEqual(
      unknown.merged.border,
      off.merged.border,
      `${name} 尺寸 unknown 与 off 边框样式应可区分`,
    );
  }
});

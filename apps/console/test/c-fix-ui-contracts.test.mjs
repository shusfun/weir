import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");
const require = createRequire(path.join(consoleDir, "package.json"));
const ts = require("typescript");

function parseTsx(relPath) {
  const fullPath = path.join(consoleDir, relPath);
  const text = fs.readFileSync(fullPath, "utf8");
  return ts.createSourceFile(fullPath, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
}

function tagNameOf(node) {
  if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
    return node.tagName.getText();
  }
  return "";
}

function getJsxAttr(node, name) {
  if (!ts.isJsxOpeningElement(node) && !ts.isJsxSelfClosingElement(node)) return undefined;
  return node.attributes.properties.find(
    (p) => ts.isJsxAttribute(p) && p.name.getText() === name,
  );
}

function getStringAttrValue(attr) {
  if (!attr?.initializer) return undefined;
  if (ts.isStringLiteral(attr.initializer)) return attr.initializer.text;
  if (ts.isJsxExpression(attr.initializer) && attr.initializer.expression && ts.isStringLiteral(attr.initializer.expression)) {
    return attr.initializer.expression.text;
  }
  return undefined;
}

function getProp(obj, name) {
  return obj.properties.find(
    (p) => ts.isPropertyAssignment(p) && (ts.isIdentifier(p.name) ? p.name.text : p.name.getText()) === name,
  );
}

test("auto-optimize-runs.tsx CopyButton 对齐 audit.tsx：icon-xs、ghost、带 aria-label", () => {
  const sf = parseTsx("src/components/auto-optimize-runs.tsx");
  const buttons = [];
  const visit = (node) => {
    if (tagNameOf(node) === "CopyButton") buttons.push(node);
    ts.forEachChild(node, visit);
  };
  visit(sf);
  assert.equal(buttons.length, 1, "期望恰有 1 个 CopyButton");
  assert.equal(getStringAttrValue(getJsxAttr(buttons[0], "size")), "icon-xs");
  assert.equal(getStringAttrValue(getJsxAttr(buttons[0], "variant")), "ghost");
  assert.ok(getStringAttrValue(getJsxAttr(buttons[0], "aria-label")), "CopyButton 必须提供 aria-label");
  assert.ok(ts.isJsxSelfClosingElement(buttons[0]), "icon-xs CopyButton 不应包含可见文字子节点");
});

test("auto-optimize-overview.tsx 不存在默认 Card 套默认 Card", () => {
  const sf = parseTsx("src/components/auto-optimize-overview.tsx");
  const nestedDefaults = [];
  const visit = (node, insideDefaultCard) => {
    let nextInside = insideDefaultCard;
    if (ts.isJsxElement(node) && tagNameOf(node.openingElement) === "Card") {
      const variant = getStringAttrValue(getJsxAttr(node.openingElement, "variant")) ?? "default";
      if (variant === "default") {
        if (insideDefaultCard) nestedDefaults.push(sf.getLineAndCharacterOfPosition(node.getStart()).line + 1);
        nextInside = true;
      }
    }
    ts.forEachChild(node, (child) => visit(child, nextInside));
  };
  visit(sf, false);
  assert.deepEqual(nestedDefaults, [], `发现默认 Card 嵌套于默认 Card 内（行号：${nestedDefaults.join(", ")}）`);
});

test("danger 确认弹窗（restart-window-settings 与 auto-optimize-runs）均包含 3 行结构化 impact", () => {
  for (const rel of [
    "src/components/restart-window-settings.tsx",
    "src/components/auto-optimize-runs.tsx",
  ]) {
    const sf = parseTsx(rel);
    const dangerConfirms = [];
    const visit = (node) => {
      if (ts.isCallExpression(node) && ts.isIdentifier(node.expression) && node.expression.text === "confirm") {
        const arg = node.arguments[0];
        if (arg && ts.isObjectLiteralExpression(arg)) {
          const toneProp = getProp(arg, "tone");
          if (toneProp && ts.isStringLiteral(toneProp.initializer) && toneProp.initializer.text === "danger") {
            dangerConfirms.push(arg);
          }
        }
      }
      ts.forEachChild(node, visit);
    };
    visit(sf);
    assert.ok(dangerConfirms.length >= 1, `${rel} 应包含 tone: "danger" 的 confirm 调用`);
    for (const obj of dangerConfirms) {
      const impactProp = getProp(obj, "impact");
      assert.ok(impactProp, `${rel} 的 danger confirm 缺少 impact 字段`);
      assert.ok(ts.isArrayLiteralExpression(impactProp.initializer), `${rel} 的 impact 必须是数组字面量`);
      assert.equal(impactProp.initializer.elements.length, 3, `${rel} 的 impact 必须包含 3 行`);
    }
  }
});

test("auto-optimize-runs.tsx 通过 canRevokeAutoOptimizeRun 判定可撤销状态", () => {
  const sf = parseTsx("src/components/auto-optimize-runs.tsx");
  let found = false;
  const visit = (node) => {
    if (
      ts.isCallExpression(node) &&
      ts.isIdentifier(node.expression) &&
      node.expression.text === "canRevokeAutoOptimizeRun"
    ) {
      found = true;
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);
  assert.equal(found, true, "auto-optimize-runs.tsx 必须复用 canRevokeAutoOptimizeRun");
});

test("auto-optimize-overview.tsx 将后端 *_error 原因传入对应展示节点（poolsError 行内渲染于 Notice）", () => {
  const sf = parseTsx("src/components/auto-optimize-overview.tsx");
  const targetTags = new Set(["WithErrorTooltip", "RecentRunColumn"]);
  const boundExprs = new Set();
  const poolsErrorInNotice = [];
  const poolsErrorInTooltip = [];
  const collectAccess = (node) => {
    if (ts.isPropertyAccessExpression(node)) {
      boundExprs.add(node.getText(sf).replace(/\s+/g, ""));
    }
    ts.forEachChild(node, collectAccess);
  };
  const visit = (node, insideNotice, insideTooltip) => {
    const tag = tagNameOf(ts.isJsxElement(node) ? node.openingElement : node);
    const nextNotice = insideNotice || (ts.isJsxElement(node) && tag === "Notice");
    const nextTooltip = insideTooltip || (ts.isJsxElement(node) && tag === "WithErrorTooltip");
    if (targetTags.has(tag)) {
      const errorAttr = getJsxAttr(ts.isJsxElement(node) ? node.openingElement : node, "error");
      if (errorAttr?.initializer && ts.isJsxExpression(errorAttr.initializer) && errorAttr.initializer.expression) {
        collectAccess(errorAttr.initializer.expression);
      }
    }
    if (ts.isJsxExpression(node) && node.expression && node.expression.getText(sf).replace(/\s+/g, "") === "view.poolsError") {
      if (insideTooltip) poolsErrorInTooltip.push(sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1);
      if (insideNotice && !insideTooltip) poolsErrorInNotice.push(sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1);
    }
    ts.forEachChild(node, (child) => visit(child, nextNotice, nextTooltip));
  };
  visit(sf, false, false);
  for (const required of ["view.mode.error", "view.runsError", "view.pendingDraftsError", "view.circuit.error"]) {
    assert.ok(boundExprs.has(required), `auto-optimize-overview.tsx 缺少 error={...${required}...} 绑定到 WithErrorTooltip 或 RecentRunColumn`);
  }
  assert.ok(poolsErrorInNotice.length > 0, "view.poolsError 必须作为文本节点渲染在 Notice 内");
  assert.deepEqual(poolsErrorInTooltip, [], "view.poolsError 不应再包裹在 WithErrorTooltip 中");
});

function collectSourceFiles(dir) {
  const results = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      results.push(...collectSourceFiles(full));
    } else if (/\.(ts|tsx)$/.test(entry.name)) {
      results.push(full);
    }
  }
  return results;
}

function countOccurrences(haystack, needle) {
  if (!needle) return 0;
  let count = 0;
  let pos = 0;
  while ((pos = haystack.indexOf(needle, pos)) !== -1) {
    count += 1;
    pos += needle.length;
  }
  return count;
}

test("auto-optimize-runs.tsx 按两个撤销未保存错误码提示刷新，文案只在 api.ts 出现一次", () => {
  const srcDir = path.join(consoleDir, "src");
  const apiText = fs.readFileSync(path.join(srcDir, "api.ts"), "utf8");
  const sf = parseTsx("src/components/auto-optimize-runs.tsx");
  const runsText = fs.readFileSync(path.join(srcDir, "components/auto-optimize-runs.tsx"), "utf8");

  const doneMatch = /auto_optimize_revoke_done_unsaved\s*:\s*"([^"]+)"/.exec(apiText);
  const failedMatch = /auto_optimize_revoke_failed_unsaved\s*:\s*"([^"]+)"/.exec(apiText);
  assert.ok(doneMatch, "api.ts 必须登记 auto_optimize_revoke_done_unsaved");
  assert.ok(failedMatch, "api.ts 必须登记 auto_optimize_revoke_failed_unsaved");
  for (const [code, msg] of [
    ["auto_optimize_revoke_done_unsaved", doneMatch[1]],
    ["auto_optimize_revoke_failed_unsaved", failedMatch[1]],
  ]) {
    assert.doesNotMatch(msg, /请重试/, `${code} 文案不应提示「请重试」`);
    assert.match(msg, /刷新/, `${code} 文案应提示刷新`);
  }

  const allFiles = collectSourceFiles(srcDir);
  for (const [label, needle] of [
    ["auto_optimize_revoke_done_unsaved 文案", doneMatch[1]],
    ["auto_optimize_revoke_failed_unsaved 文案", failedMatch[1]],
    ["硬编码前缀「撤销已执行」", "撤销已执行"],
  ]) {
    const hits = [];
    let total = 0;
    for (const file of allFiles) {
      const content = fs.readFileSync(file, "utf8");
      const n = countOccurrences(content, needle);
      if (n > 0) {
        total += n;
        hits.push(`${path.relative(consoleDir, file).replace(/\\/g, "/")} (${n})`);
      }
    }
    assert.equal(total, 1, `${label} 只能在 apps/console/src/api.ts 出现一次，实际命中：${hits.join(", ")}`);
    assert.deepEqual(hits, ["src/api.ts (1)"], `${label} 必须仅出现在 src/api.ts，实际命中：${hits.join(", ")}`);
  }

  const legacyCode = ["auto_optimize", "revoke_state_unsaved"].join("_");
  for (const file of allFiles) {
    const content = fs.readFileSync(file, "utf8");
    assert.ok(
      !content.includes(legacyCode),
      `${path.relative(consoleDir, file)} 不得残留旧错误码 ${legacyCode}`,
    );
  }

  let foundGuard = false;
  let foundNewApiError = false;
  const visit = (node) => {
    if (
      ts.isCallExpression(node) &&
      ts.isIdentifier(node.expression) &&
      node.expression.text === "isAutoOptimizeRevokeUnsaved"
    ) {
      foundGuard = true;
    }
    if (
      ts.isNewExpression(node) &&
      ts.isIdentifier(node.expression) &&
      node.expression.text === "ApiError"
    ) {
      foundNewApiError = true;
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);
  assert.equal(foundGuard, true, "auto-optimize-runs.tsx 必须按 isAutoOptimizeRevokeUnsaved 分支处理");
  assert.equal(foundNewApiError, false, "auto-optimize-runs.tsx 不得重新构造 ApiError");
  assert.doesNotMatch(runsText, /AUTO_OPTIMIZE_REVOKE_STATE_UNSAVED_/, "auto-optimize-runs.tsx 不得引用旧常量");
});

test("auto-optimize-settings.tsx 的 onValueChange 使用 isAutoOptimizeMode 拦截未知值", () => {
  const sf = parseTsx("src/components/auto-optimize-settings.tsx");
  let foundGuard = false;
  let fallsBackToOff = false;
  const visit = (node) => {
    if (ts.isJsxAttribute(node) && node.name.getText(sf) === "onValueChange" && node.initializer && ts.isJsxExpression(node.initializer) && node.initializer.expression) {
      const walk = (n) => {
        if (ts.isCallExpression(n) && ts.isIdentifier(n.expression) && n.expression.text === "isAutoOptimizeMode") {
          foundGuard = true;
        }
        if (ts.isStringLiteral(n) && n.text === "off") {
          fallsBackToOff = true;
        }
        ts.forEachChild(n, walk);
      };
      walk(node.initializer.expression);
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);
  assert.equal(foundGuard, true, "onValueChange 必须调用 isAutoOptimizeMode 校验运行模式");
  assert.equal(fallsBackToOff, false, "onValueChange 不应静默回落到 \"off\"");
});

test("auto-optimize-settings.tsx 在未知 mode (空字符串) 时显式提示", () => {
  const sf = parseTsx("src/components/auto-optimize-settings.tsx");
  let found = false;
  const visit = (node) => {
    if (
      ts.isBinaryExpression(node) &&
      node.operatorToken.kind === ts.SyntaxKind.EqualsEqualsEqualsToken &&
      node.left.getText() === "form.mode" &&
      ts.isStringLiteral(node.right) &&
      node.right.text === ""
    ) {
      found = true;
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);
  assert.equal(found, true, "auto-optimize-settings.tsx 必须处理未知 mode (form.mode === '')");
});

function classNameHasZeroPadding(openingEl) {
  const attr = getJsxAttr(openingEl, "className");
  const str = getStringAttrValue(attr);
  if (!str) return false;
  return str.split(/\s+/).includes("p-0");
}

function directJsxChildren(jsxEl) {
  return jsxEl.children.filter(
    (child) => ts.isJsxElement(child) || ts.isJsxSelfClosingElement(child),
  );
}

test("apps/console/src 禁止 Card 带 p-0 直接包裹 InsetRows", () => {
  const violations = [];
  for (const fullPath of collectSourceFiles(path.join(consoleDir, "src"))) {
    if (!fullPath.endsWith(".tsx")) continue;
    const text = fs.readFileSync(fullPath, "utf8");
    const sf = ts.createSourceFile(fullPath, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
    const rel = path.relative(consoleDir, fullPath).replace(/\\/g, "/");
    const visit = (node) => {
      if (ts.isJsxElement(node) && tagNameOf(node.openingElement) === "Card") {
        if (classNameHasZeroPadding(node.openingElement)) {
          const directInset = directJsxChildren(node).some((child) => {
            const name = tagNameOf(ts.isJsxElement(child) ? child.openingElement : child);
            return name === "InsetRows";
          });
          if (directInset) {
            const line = sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1;
            violations.push(`${rel}:${line}`);
          }
        }
      }
      ts.forEachChild(node, visit);
    };
    visit(sf);
  }
  assert.deepEqual(
    violations,
    [],
    `禁止 Card 带 p-0 直接包裹 InsetRows（应改用 Card variant="inset" + CardContent 或 Card + CardContent）：${violations.join(", ")}`,
  );
});

import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "../../..");
const uiSrc = path.join(repoRoot, "packages/ui/src");

function readUi(rel) {
  return fs.readFileSync(path.join(uiSrc, rel), "utf8");
}

function parseZTokens(tokensCss) {
  const map = new Map();
  const re = /(--weir-z-[a-z0-9-]+)\s*:\s*([0-9]+)\s*;/g;
  for (const m of tokensCss.matchAll(re)) {
    map.set(m[1], Number(m[2]));
  }
  return map;
}

function extractCssBlock(css, selector) {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const m = css.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`));
  return m ? m[1] : null;
}

test("tokens.css 定义单一来源的层级变量，且浮层恒高于所有弹窗、提示高于浮层、toast 高于提示", () => {
  const tokensCss = readUi("styles/tokens.css");
  const z = parseZTokens(tokensCss);

  const required = [
    "--weir-z-dialog",
    "--weir-z-dialog-top",
    "--weir-z-floating",
    "--weir-z-tooltip",
    "--weir-z-toast",
  ];
  for (const name of required) {
    assert.ok(z.has(name), `tokens.css 缺少层级变量 ${name}`);
    assert.ok(Number.isInteger(z.get(name)) && z.get(name) > 0, `${name} 应为正整数`);
  }

  const dialog = z.get("--weir-z-dialog");
  const dialogTop = z.get("--weir-z-dialog-top");
  const floating = z.get("--weir-z-floating");
  const tooltip = z.get("--weir-z-tooltip");
  const toast = z.get("--weir-z-toast");

  assert.ok(dialogTop > dialog, `顶层弹窗 (${dialogTop}) 必须高于页面弹窗 (${dialog})`);
  assert.ok(floating > dialogTop, `浮层 (${floating}) 必须高于顶层弹窗 (${dialogTop})`);
  assert.ok(floating > dialog, `浮层 (${floating}) 必须高于页面弹窗 (${dialog})`);
  assert.ok(tooltip > floating, `提示 (${tooltip}) 必须高于浮层 (${floating})`);
  assert.ok(toast > tooltip, `轻提示 (${toast}) 必须高于提示 (${tooltip})`);
});

test("packages/ui 的弹窗、浮层、提示、抽屉与 toast 不再写死 z-50/z-[57]/z-[60]，统一引用层级变量", () => {
  const tsxFiles = [
    "dialog.tsx",
    "select.tsx",
    "overlay.tsx",
    "tooltip.tsx",
    "toast.tsx",
    "drawer.tsx",
    "folder-grid.tsx",
  ];

  const hardcodedPattern = /\bz-(?:50|57|60|\[(?:50|57|60)\])(?![\w-])/;
  for (const file of tsxFiles) {
    const src = readUi(file);
    const hit = src.match(hardcodedPattern);
    assert.equal(hit, null, `${file} 仍存在写死的层级类: ${hit?.[0]}`);
  }

  const dialogSrc = readUi("dialog.tsx");
  assert.match(
    dialogSrc,
    /<DialogPrimitive\.Backdrop[\s\S]*?z-\[var\(--weir-z-dialog\)\]/,
    "DialogOverlay Backdrop 应引用 --weir-z-dialog",
  );
  assert.match(
    dialogSrc,
    /<DialogOverlay[^>]*layer === "top" \? "z-\[var\(--weir-z-dialog-top\)\]"/,
    "layer=\"top\" 的 DialogOverlay 应引用 --weir-z-dialog-top",
  );
  assert.match(
    dialogSrc,
    /layer === "top" \? "z-\[var\(--weir-z-dialog-top\)\]" : "z-\[var\(--weir-z-dialog\)\]"/,
    "DialogPrimitive.Popup 应按 layer 引用 --weir-z-dialog-top / --weir-z-dialog",
  );

  const selectSrc = readUi("select.tsx");
  assert.match(
    selectSrc,
    /<SelectPrimitive\.Positioner[\s\S]*?z-\[var\(--weir-z-floating\)\]/,
    "SelectPrimitive.Positioner 应引用 --weir-z-floating",
  );
  assert.match(
    selectSrc,
    /<SelectPrimitive\.Popup[\s\S]*?z-\[var\(--weir-z-floating\)\]/,
    "SelectPrimitive.Popup 应引用 --weir-z-floating",
  );

  const overlaySrc = readUi("overlay.tsx");
  assert.match(
    overlaySrc,
    /const floating =[\s\S]*?z-\[var\(--weir-z-floating\)\]/,
    "overlay.tsx floating 样式应引用 --weir-z-floating",
  );
  assert.match(
    overlaySrc,
    /<MenuPrimitive\.Positioner[\s\S]*?z-\[var\(--weir-z-floating\)\]/,
    "MenuPrimitive.Positioner 应引用 --weir-z-floating",
  );
  assert.match(
    overlaySrc,
    /<PopoverPrimitive\.Positioner[\s\S]*?z-\[var\(--weir-z-floating\)\]/,
    "PopoverPrimitive.Positioner 应引用 --weir-z-floating",
  );
  assert.match(
    overlaySrc,
    /<DialogPrimitive\.Backdrop[\s\S]*?z-\[var\(--weir-z-dialog\)\]/,
    "SheetContent Backdrop 应引用 --weir-z-dialog",
  );
  assert.match(
    overlaySrc,
    /<DialogPrimitive\.Popup[\s\S]*?z-\[var\(--weir-z-dialog\)\]/,
    "SheetContent Popup 应引用 --weir-z-dialog",
  );

  const tooltipSrc = readUi("tooltip.tsx");
  assert.match(
    tooltipSrc,
    /<TooltipPrimitive\.Positioner[\s\S]*?z-\[var\(--weir-z-tooltip\)\]/,
    "TooltipPrimitive.Positioner 应引用 --weir-z-tooltip",
  );

  const toastSrc = readUi("toast.tsx");
  assert.match(
    toastSrc,
    /<Toast\.Viewport[\s\S]*?z-\[var\(--weir-z-toast\)\]/,
    "Toast.Viewport 应引用 --weir-z-toast",
  );

  const motionCss = readUi("styles/motion.css");
  for (const selector of [".weir-drawer-backdrop", ".weir-drawer-viewport"]) {
    const block = extractCssBlock(motionCss, selector);
    assert.ok(block, `motion.css 缺少 ${selector} 规则`);
    assert.match(
      block,
      /z-index:\s*var\(--weir-z-dialog\)\s*;/,
      `${selector} 应使用 z-index: var(--weir-z-dialog)`,
    );
  }
});

test("全局层级（z-index ≥ 40）只在 tokens.css 定义，其余样式引用 --weir-z-* 变量", () => {
  const dirs = [path.join(uiSrc, "styles"), path.join(repoRoot, "apps/console/src/styles")];
  const hits = [];
  for (const dir of dirs) {
    for (const name of fs.readdirSync(dir).filter((f) => f.endsWith(".css") && f !== "tokens.css")) {
      const css = fs.readFileSync(path.join(dir, name), "utf8");
      for (const m of css.matchAll(/z-index:\s*(\d+)/g)) if (Number(m[1]) >= 40) hits.push(`${name}: ${m[0]}`);
    }
  }
  assert.deepEqual(hits, [], `写死的全局层级应改为 --weir-z-* 变量：${hits.join("；")}`);
});

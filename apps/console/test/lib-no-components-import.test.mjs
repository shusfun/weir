import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(testDir, "..");
const srcDir = path.join(consoleRoot, "src");
const libDir = path.join(srcDir, "lib");
const hooksDir = path.join(srcDir, "hooks");
const componentsDir = path.join(srcDir, "components");
const pagesDir = path.join(srcDir, "pages");
const featuresDir = path.join(srcDir, "features");

const LAYER_TARGETS = {
  components: componentsDir,
  features: featuresDir,
  hooks: hooksDir,
  pages: pagesDir,
};

function walkSourceFiles(dir) {
  const files = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      files.push(...walkSourceFiles(full));
    } else if (entry.isFile() && /\.(?:ts|tsx)$/.test(entry.name)) {
      files.push(full);
    }
  }
  return files;
}

// 仅剥离注释文本同时保留换行，避免注释里的示例路径触发误报，并保证行号与源码一致。
function stripCommentsPreserveLines(source) {
  let out = "";
  let i = 0;
  let inLine = false;
  let inBlock = false;
  let quote = null;
  while (i < source.length) {
    const ch = source[i];
    const next = source[i + 1];
    if (inLine) {
      if (ch === "\n") {
        inLine = false;
        out += "\n";
      } else {
        out += " ";
      }
      i += 1;
      continue;
    }
    if (inBlock) {
      if (ch === "*" && next === "/") {
        inBlock = false;
        out += "  ";
        i += 2;
      } else {
        out += ch === "\n" ? "\n" : " ";
        i += 1;
      }
      continue;
    }
    if (quote) {
      out += ch;
      if (ch === "\\" && i + 1 < source.length) {
        out += next;
        i += 2;
        continue;
      }
      if (ch === quote) quote = null;
      i += 1;
      continue;
    }
    if (ch === "/" && next === "/") {
      inLine = true;
      out += "  ";
      i += 2;
      continue;
    }
    if (ch === "/" && next === "*") {
      inBlock = true;
      out += "  ";
      i += 2;
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") {
      quote = ch;
    }
    out += ch;
    i += 1;
  }
  return out;
}

function isLayerSpecifier(specifier, filePath, layerName) {
  const targetDir = LAYER_TARGETS[layerName];
  if (!targetDir) return false;
  const aliasPrefix = `@/${layerName}`;
  if (specifier === aliasPrefix || specifier.startsWith(`${aliasPrefix}/`)) return true;
  if (new RegExp(`^\\.\\./${layerName}(?:/|$)`).test(specifier)) return true;
  if (specifier.startsWith(".")) {
    const resolved = path.resolve(path.dirname(filePath), specifier);
    const rel = path.relative(targetDir, resolved);
    if (rel === "" || (!rel.startsWith("..") && !path.isAbsolute(rel))) return true;
  }
  return false;
}

function lineNumberAt(text, offset) {
  let line = 1;
  for (let i = 0; i < offset; i += 1) {
    if (text[i] === "\n") line += 1;
  }
  return line;
}

function findReverseImports(source, filePath, forbiddenLayers) {
  const cleaned = stripCommentsPreserveLines(source);
  const violations = [];
  const clause = "(?:\\*\\s+as\\s+[\\w$]+|\\*|" + "\\{[^}]*\\}|[\\w$]+(?:\\s*,\\s*(?:\\{[^}]*\\}|\\*\\s+as\\s+[\\w$]+))?)";
  const patterns = [
    new RegExp(`\\b(?:import|export)\\s+(?:type\\s+)?${clause}\\s+from\\s+["']([^"']+)["']`, "g"),
    /\bimport\s+["']([^"']+)["']/g,
    /\bimport\s*\(\s*["']([^"']+)["']\s*\)/g,
    /\brequire\s*\(\s*["']([^"']+)["']\s*\)/g,
  ];
  const seen = new Set();
  for (const re of patterns) {
    for (const match of cleaned.matchAll(re)) {
      const specifier = match[1];
      const layer = forbiddenLayers.find((name) => isLayerSpecifier(specifier, filePath, name));
      if (!layer) continue;
      const line = lineNumberAt(cleaned, match.index ?? 0);
      const key = `${line}:${layer}:${specifier}`;
      if (seen.has(key)) continue;
      seen.add(key);
      violations.push({ line, layer, specifier });
    }
  }
  return violations.sort((a, b) => a.line - b.line);
}

function findReverseComponentImports(source, filePath) {
  return findReverseImports(source, filePath, ["components"]).map(({ line, specifier }) => ({ line, specifier }));
}

function assertNoReverseImportsInSource(source, filePath, forbiddenLayers) {
  const rel = path.relative(consoleRoot, filePath).replaceAll("\\", "/");
  const hits = findReverseImports(source, filePath, forbiddenLayers).map((v) => `${rel}:${v.line} -> ${v.specifier}`);
  assert.deepEqual(hits, [], `${rel} 存在反向引用 ${forbiddenLayers.join(" / ")}：\n${hits.join("\n")}`);
}

function scanDirectoryForReverseImports(dir, forbiddenLayers) {
  const files = walkSourceFiles(dir);
  assert.ok(files.length > 0, `未找到 ${path.relative(consoleRoot, dir).replaceAll("\\", "/")} 下的源码文件`);
  const hits = [];
  for (const file of files) {
    const source = fs.readFileSync(file, "utf8");
    const rel = path.relative(consoleRoot, file).replaceAll("\\", "/");
    for (const v of findReverseImports(source, file, forbiddenLayers)) {
      hits.push(`${rel}:${v.line} -> ${v.specifier}`);
    }
  }
  return hits;
}

function assertNoReverseImports(dir, label, forbiddenLayers) {
  const hits = scanDirectoryForReverseImports(dir, forbiddenLayers);
  assert.deepEqual(hits, [], `${label} 存在反向引用 ${forbiddenLayers.join(" / ")}：\n${hits.join("\n")}`);
}

test("依赖方向守卫：matcher 正确识别值引用、类型引用、别名与动态导入且忽略注释", () => {
  const sampleFile = path.join(libDir, "nested", "sample.ts");
  const sample = [
    '// import { ghost } from "../components/ignored";',
    '/* import type { Ghost } from "@/components/ignored"; */',
    'import { useDryRunConfirm } from "../components/sub-impact";',
    'import type { Operator } from "@/components/operator-editor";',
    'export { foo } from "../../components/bar";',
    'const mod = import("../components/lazy");',
    'import { ok } from "./other-lib";',
  ].join("\n");
  assert.deepEqual(findReverseComponentImports(sample, sampleFile), [
    { line: 3, specifier: "../components/sub-impact" },
    { line: 4, specifier: "@/components/operator-editor" },
    { line: 5, specifier: "../../components/bar" },
    { line: 6, specifier: "../components/lazy" },
  ]);
});

test("依赖方向守卫：matcher 正确识别 components / pages 各类反向引用且忽略注释与合法引用", () => {
  const componentFile = path.join(componentsDir, "sample.tsx");
  const componentSample = [
    '// import { ghost } from "../pages/ignored";',
    '/* export * from "@/pages/ignored"; */',
    'import { KernelDiagnostics } from "../pages/kernels";',
    'import type { KernelInfo } from "@/pages/kernels";',
    'export { EdgePoolsPage } from "../pages/edge-pools";',
    'export type { EdgePool } from "../pages/edge-pools";',
    'const lazyPage = () => import("../pages/lazy");',
    'import { ok } from "./other-component";',
    'import { util } from "../lib/core";',
  ].join("\n");
  assert.deepEqual(findReverseImports(componentSample, componentFile, ["pages"]), [
    { line: 3, layer: "pages", specifier: "../pages/kernels" },
    { line: 4, layer: "pages", specifier: "@/pages/kernels" },
    { line: 5, layer: "pages", specifier: "../pages/edge-pools" },
    { line: 6, layer: "pages", specifier: "../pages/edge-pools" },
    { line: 7, layer: "pages", specifier: "../pages/lazy" },
  ]);

  const hookFile = path.join(hooksDir, "sample.ts");
  const hookSample = [
    'import { useDryRunConfirm } from "../components/sub-impact";',
    'import type { EdgePool } from "../pages/edge-pools";',
    'export { Foo } from "@/components/foo";',
    'const mod = import("@/pages/bar");',
    'import { ok } from "../lib/query";',
  ].join("\n");
  const hookViolations = findReverseImports(hookSample, hookFile, ["components", "pages"]);
  assert.deepEqual(hookViolations, [
    { line: 1, layer: "components", specifier: "../components/sub-impact" },
    { line: 2, layer: "pages", specifier: "../pages/edge-pools" },
    { line: 3, layer: "components", specifier: "@/components/foo" },
    { line: 4, layer: "pages", specifier: "@/pages/bar" },
  ]);
  assert.throws(
    () => assertNoReverseImportsInSource(hookSample, hookFile, ["components", "pages"]),
    /存在反向引用 components \/ pages/,
  );
  assert.throws(
    () => assertNoReverseImportsInSource(componentSample, componentFile, ["pages"]),
    /存在反向引用 pages/,
  );
});

test("依赖方向守卫：matcher 识别 lib→features 与 features→pages 反向引用", () => {
  const libFile = path.join(libDir, "sample.ts");
  const libSample = [
    'import { x } from "../features/client-devices/view-model";',
    'import type { T } from "@/features/accounts/types";',
    'const m = import("../features/ai/x");',
    '// import { g } from "../features/ignored";',
    'import { ok } from "./core";',
  ].join("\n");
  assert.deepEqual(findReverseImports(libSample, libFile, ["features"]), [
    { line: 1, layer: "features", specifier: "../features/client-devices/view-model" },
    { line: 2, layer: "features", specifier: "@/features/accounts/types" },
    { line: 3, layer: "features", specifier: "../features/ai/x" },
  ]);

  const featureFile = path.join(featuresDir, "client-devices", "sample.tsx");
  const featureSample = [
    'import { ClientDevicesPage } from "../../pages/client-devices";',
    'export type { P } from "@/pages/x";',
    'import { api } from "../../api";',
    'import { y } from "../accounts/types";',
  ].join("\n");
  assert.deepEqual(findReverseImports(featureSample, featureFile, ["pages"]), [
    { line: 1, layer: "pages", specifier: "../../pages/client-devices" },
    { line: 2, layer: "pages", specifier: "@/pages/x" },
  ]);
});

test("依赖方向守卫：apps/console/src/lib 不得反向引用 components、features、hooks 或 pages", () => {
  assertNoReverseImports(libDir, "apps/console/src/lib", ["components", "features", "hooks", "pages"]);
});

test("依赖方向守卫：apps/console/src/components 不得反向引用 pages", () => {
  assertNoReverseImports(componentsDir, "apps/console/src/components", ["pages"]);
});

test("依赖方向守卫：apps/console/src/hooks 不得反向引用 components 或 pages", () => {
  assertNoReverseImports(hooksDir, "apps/console/src/hooks", ["components", "pages"]);
});

test("依赖方向守卫：apps/console/src/features 不得反向引用 pages", () => {
  assertNoReverseImports(featuresDir, "apps/console/src/features", ["pages"]);
});

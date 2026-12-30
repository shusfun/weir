import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { createRequire, registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");
const repoRoot = path.resolve(consoleDir, "..", "..");
const consoleSrcDir = path.join(consoleDir, "src");
const uiSrcDir = path.join(repoRoot, "packages", "ui", "src");
const require = createRequire(path.join(consoleDir, "package.json"));
const ts = require("typescript");

const norm = (p) => {
  const r = path.resolve(p);
  return process.platform === "win32" ? r.toLowerCase() : r;
};
const isInside = (filePath, dir) => {
  const n = norm(filePath);
  const d = norm(dir);
  return n === d || n.startsWith(d + path.sep);
};

const stubModules = new Map([
  [
    "react/jsx-runtime",
    "export const Fragment = Symbol('Fragment'); export const jsx = (t, p) => ({ type: t, props: p }); export const jsxs = jsx;",
  ],
  [
    "react",
    "export const useState = (v) => [v, () => {}]; export const useEffect = () => {}; export const useMemo = (fn) => fn();",
  ],
  [
    "@weir/ui",
    "export const Badge = () => null; export const Button = () => null; export const Notice = () => null; export const StatusLamp = () => null;",
  ],
  [
    "lucide-react",
    "export const RefreshCw = () => null;",
  ],
]);

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (stubModules.has(specifier)) {
      return { url: `stub:${encodeURIComponent(specifier)}`, shortCircuit: true };
    }
    if ((specifier.startsWith("./") || specifier.startsWith("../")) && !/\.[a-z0-9]+$/i.test(specifier) && context.parentURL?.startsWith("file:")) {
      const parentDir = path.dirname(fileURLToPath(context.parentURL));
      for (const ext of [".ts", ".tsx", "/index.ts", "/index.tsx"]) {
        const candidate = path.join(parentDir, specifier + ext);
        if (fs.existsSync(candidate)) {
          return { url: pathToFileURL(candidate).href, shortCircuit: true };
        }
      }
    }
    return nextResolve(specifier, context);
  },
  load(url, context, nextLoad) {
    if (url.startsWith("stub:")) {
      const key = decodeURIComponent(url.slice(5));
      return { format: "module", source: stubModules.get(key), shortCircuit: true };
    }
    if (url.startsWith("file:") && (url.endsWith(".ts") || url.endsWith(".tsx"))) {
      const filePath = fileURLToPath(url);
      if (isInside(filePath, consoleSrcDir) || isInside(filePath, uiSrcDir)) {
        const raw = fs.readFileSync(filePath, "utf8");
        const out = ts.transpileModule(raw, {
          fileName: filePath,
          compilerOptions: {
            module: ts.ModuleKind.ESNext,
            target: ts.ScriptTarget.ES2022,
            jsx: ts.JsxEmit.ReactJSX,
            esModuleInterop: true,
            sourceMap: false,
          },
        });
        return { format: "module", source: out.outputText, shortCircuit: true };
      }
    }
    return nextLoad(url, context, nextLoad);
  },
});

const geoMod = await import("../src/components/geo-data-status.tsx");

test("evaluateGeoDataStatus: 数据缺失显示未知，不得视为就绪", () => {
  const st = geoMod.evaluateGeoDataStatus(undefined);
  assert.equal(st.state, "unknown");
  assert.equal(st.label, "未知");
  assert.equal(st.alertNeeded, true);
  assert.equal(st.dbReady, false);
  assert.equal(st.manifestReady, false);
});

test("evaluateGeoDataStatus: 双就绪时不告警，仅保留低调状态与时间", () => {
  const st = geoMod.evaluateGeoDataStatus({
    ready: true,
    manifest_ready: true,
    built: "2026-12-01T08:00:00Z",
    fetched: "2026-12-02T09:00:00Z",
  });
  assert.equal(st.state, "ready");
  assert.equal(st.label, "已就绪");
  assert.equal(st.alertNeeded, false);
  assert.equal(st.dbAlert, "");
  assert.equal(st.manifestAlert, "");
  assert.ok(st.timeText.length > 0);
});

test("evaluateGeoDataStatus: manifest_ready=false 时告警且文案分开写", () => {
  const withErr = geoMod.evaluateGeoDataStatus({
    ready: true,
    manifest_ready: false,
    manifest_error: "cdn 502",
  });
  assert.equal(withErr.state, "unready");
  assert.equal(withErr.alertNeeded, true);
  assert.equal(withErr.dbAlert, "");
  assert.match(withErr.manifestAlert, /国家数据分发包未就绪：cdn 502/);
  assert.match(withErr.manifestAlert, /国家规则/);

  const withoutErr = geoMod.evaluateGeoDataStatus({
    ready: true,
    manifest_ready: false,
  });
  assert.match(withoutErr.manifestAlert, /国家数据分发包未就绪：未知原因/);
});

test("evaluateGeoDataStatus: 定位库未就绪时透出 geo.error", () => {
  const st = geoMod.evaluateGeoDataStatus({
    ready: false,
    manifest_ready: true,
    error: "mmdb download timeout",
  });
  assert.equal(st.state, "unready");
  assert.equal(st.alertNeeded, true);
  assert.match(st.dbAlert, /mmdb download timeout/);
  assert.equal(st.manifestAlert, "");
});

test("classifyGeoRefreshOutcome: 按 ready 与 manifest_ready 及 in_progress 判定", () => {
  const ok = geoMod.classifyGeoRefreshOutcome({
    ready: true,
    manifest_ready: true,
    error: "",
    in_progress: false,
  });
  assert.equal(ok.tone, "ok");
  assert.equal(ok.shouldReload, true);

  const running = geoMod.classifyGeoRefreshOutcome({
    ready: false,
    manifest_ready: false,
    error: "",
    in_progress: true,
  });
  assert.equal(running.tone, "warn");
  assert.match(running.title, /正在刷新/);

  const manifestBad = geoMod.classifyGeoRefreshOutcome({
    ready: true,
    manifest_ready: false,
    manifest_error: "pack invalid",
    error: "",
    in_progress: false,
  });
  assert.equal(manifestBad.tone, "bad");
  assert.match(manifestBad.description, /国家数据分发包未就绪：pack invalid/);

  const dbBad = geoMod.classifyGeoRefreshOutcome({
    ready: false,
    manifest_ready: true,
    error: "network reset",
    in_progress: false,
  });
  assert.equal(dbBad.tone, "bad");
  assert.match(dbBad.description, /network reset/);
});

test("canRefreshGeoData: 仅管理员非演示模式允许刷新", () => {
  assert.equal(geoMod.canRefreshGeoData(true, false), true);
  assert.equal(geoMod.canRefreshGeoData(true, true), false);
  assert.equal(geoMod.canRefreshGeoData(false, false), false);
  assert.equal(geoMod.canRefreshGeoData(false, true), false);
});

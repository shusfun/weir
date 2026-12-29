// 控制台 Node 测试共用 helper：TS/TSX 转译加载器（幂等）、无 jsdom 的 HTML 解析与 React Query 渲染包装。
import fs from "node:fs";
import path from "node:path";
import { createRequire, registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

const helpersDir = path.dirname(fileURLToPath(import.meta.url));
export const testDir = path.resolve(helpersDir, "..");
export const consoleDir = path.resolve(testDir, "..");
export const repoRoot = path.resolve(consoleDir, "..", "..");
export const consoleSrcDir = path.join(consoleDir, "src");
export const uiSrcDir = path.join(repoRoot, "packages", "ui", "src");

const require = createRequire(path.join(consoleDir, "package.json"));
export const ts = require("typescript");

const norm = (p) => {
  const r = path.resolve(p);
  return process.platform === "win32" ? r.toLowerCase() : r;
};
const consoleSrcNorm = norm(consoleSrcDir);
const uiSrcNorm = norm(uiSrcDir);
const isManagedSrc = (filePath) => {
  const n = norm(filePath);
  return (
    n === consoleSrcNorm ||
    n.startsWith(consoleSrcNorm + path.sep) ||
    n === uiSrcNorm ||
    n.startsWith(uiSrcNorm + path.sep)
  );
};
const filePathFromUrl = (url) => {
  const parsed = new URL(url);
  if (parsed.protocol !== "file:") return null;
  parsed.search = "";
  parsed.hash = "";
  return fileURLToPath(parsed);
};
const isFile = (p) => {
  try {
    return fs.statSync(p).isFile();
  } catch {
    return false;
  }
};

const tsOptions = {
  module: ts.ModuleKind.ESNext,
  target: ts.ScriptTarget.ES2022,
  jsx: ts.JsxEmit.ReactJSX,
  esModuleInterop: true,
  sourceMap: false,
};

const LOADER_KEY = Symbol.for("weir.console.test.tsLoaderRegistered");

export function registerConsoleTsLoader() {
  if (globalThis[LOADER_KEY]) return;
  globalThis[LOADER_KEY] = true;
  registerHooks({
    resolve(specifier, context, nextResolve) {
      if (specifier === "cn") {
        return {
          url: pathToFileURL(path.join(uiSrcDir, "cn.ts")).href,
          shortCircuit: true,
        };
      }
      if (specifier === "@weir/ui") {
        return {
          url: pathToFileURL(path.join(uiSrcDir, "index.ts")).href,
          shortCircuit: true,
        };
      }
      if (
        (specifier.startsWith("./") || specifier.startsWith("../")) &&
        context.parentURL?.startsWith("file:")
      ) {
        const targetUrl = new URL(specifier, context.parentURL);
        const targetPath = filePathFromUrl(targetUrl.href);
        if (targetPath && isManagedSrc(targetPath)) {
          if (targetPath.endsWith(".css")) {
            return { url: targetUrl.href, shortCircuit: true };
          }
          if (!isFile(targetPath)) {
            for (const ext of [".ts", ".tsx", "/index.ts", "/index.tsx"]) {
              const candidate = targetPath + ext;
              if (isManagedSrc(candidate) && isFile(candidate)) {
                return { url: pathToFileURL(candidate).href, shortCircuit: true };
              }
            }
          }
        }
      }
      return nextResolve(specifier, context);
    },
    load(url, context, nextLoad) {
      const filePath = filePathFromUrl(url);
      if (!filePath || !isManagedSrc(filePath)) {
        return nextLoad(url, context);
      }
      if (filePath.endsWith(".css")) {
        return { format: "module", source: "", shortCircuit: true };
      }
      if (filePath.endsWith(".ts") || filePath.endsWith(".tsx")) {
        const source = fs.readFileSync(filePath, "utf8");
        const { outputText } = ts.transpileModule(source, {
          fileName: filePath,
          compilerOptions: tsOptions,
        });
        return { format: "module", source: outputText, shortCircuit: true };
      }
      return nextLoad(url, context);
    },
  });
}

const VOID_TAGS = new Set([
  "area", "base", "br", "col", "embed", "hr", "img",
  "input", "link", "meta", "param", "source", "track", "wbr",
]);

export function parseHtmlNodes(html) {
  const root = { tag: "#root", attrs: {}, children: [], text: "" };
  const stack = [root];
  const tokenRe = /<!--[\s\S]*?-->|<\/([a-zA-Z0-9-]+)\s*>|<([a-zA-Z0-9-]+)([\s\S]*?)(\/?)>/g;
  let lastIndex = 0;
  let m;
  while ((m = tokenRe.exec(html)) !== null) {
    if (m.index > lastIndex) {
      const txt = html.slice(lastIndex, m.index);
      if (txt) stack[stack.length - 1].children.push({ tag: "#text", text: txt, attrs: {}, children: [] });
    }
    lastIndex = tokenRe.lastIndex;
    if (m[0].startsWith("<!--")) continue;
    if (m[1]) {
      const closeTag = m[1].toLowerCase();
      for (let i = stack.length - 1; i > 0; i -= 1) {
        if (stack[i].tag === closeTag) {
          stack.length = i;
          break;
        }
      }
      continue;
    }
    const tag = m[2].toLowerCase();
    const rawAttrs = m[3] || "";
    const selfClosing = Boolean(m[4]) || VOID_TAGS.has(tag);
    const attrs = {};
    const attrRe = /([a-zA-Z0-9_:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;
    let am;
    while ((am = attrRe.exec(rawAttrs)) !== null) {
      attrs[am[1]] = am[2] ?? am[3] ?? am[4] ?? "";
    }
    const node = { tag, attrs, children: [], text: "" };
    stack[stack.length - 1].children.push(node);
    if (!selfClosing) stack.push(node);
  }
  return root;
}

export function findNodes(node, pred, out = []) {
  if (node.tag !== "#root" && node.tag !== "#text" && pred(node)) out.push(node);
  for (const child of node.children) findNodes(child, pred, out);
  return out;
}

export function textOf(node, skipSrOnly = false) {
  if (node.tag === "#text") return node.text;
  if (
    skipSrOnly &&
    typeof node.attrs.class === "string" &&
    node.attrs.class.split(/\s+/).includes("sr-only")
  ) {
    return "";
  }
  return node.children.map((c) => textOf(c, skipSrOnly)).join("");
}

export function createConsoleRenderer({
  React,
  renderToStaticMarkup,
  QueryClient,
  QueryClientProvider,
  MemoryRouter,
  ToastProvider,
  ConfirmProvider,
  TooltipProvider,
}) {
  return function renderWithClient(element, setup) {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Infinity, refetchOnMount: false } },
    });
    setup?.(client);
    return renderToStaticMarkup(
      React.createElement(
        MemoryRouter,
        null,
        React.createElement(
          QueryClientProvider,
          { client },
          React.createElement(
            ToastProvider,
            null,
            React.createElement(
              ConfirmProvider,
              null,
              React.createElement(TooltipProvider, null, element),
            ),
          ),
        ),
      ),
    );
  };
}

export function setQueryError(client, queryKey, error) {
  client.setQueryDefaults(queryKey, {
    retry: false,
    staleTime: Infinity,
    refetchOnMount: false,
    enabled: false,
  });
  const query = client.getQueryCache().build(client, { queryKey });
  query.setState({
    status: "error",
    error,
    data: undefined,
    fetchStatus: "idle",
    errorUpdatedAt: Date.now(),
    errorUpdateCount: 1,
  });
}

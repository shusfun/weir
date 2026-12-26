import fs from "node:fs";
import { registerHooks } from "node:module";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import ts from "typescript";

const uiSrcDir = path.resolve(fileURLToPath(new URL("../src", import.meta.url)));
const norm = (p) => {
  const resolved = path.resolve(p);
  return process.platform === "win32" ? resolved.toLowerCase() : resolved;
};
const uiSrcNorm = norm(uiSrcDir);
const uiSrcPrefix = uiSrcNorm + path.sep;

function isInsideUiSrc(filePath) {
  const n = norm(filePath);
  return n === uiSrcNorm || n.startsWith(uiSrcPrefix);
}

function filePathFromUrl(url) {
  const parsed = new URL(url);
  if (parsed.protocol !== "file:") return null;
  parsed.search = "";
  parsed.hash = "";
  return fileURLToPath(parsed);
}

function isFile(filePath) {
  try {
    return fs.statSync(filePath).isFile();
  } catch {
    return false;
  }
}

const tsOptions = {
  module: ts.ModuleKind.ESNext,
  target: ts.ScriptTarget.ES2022,
  jsx: ts.JsxEmit.ReactJSX,
  esModuleInterop: true,
  sourceMap: false,
};

registerHooks({
  resolve(specifier, context, nextResolve) {
    const parentPath = context.parentURL ? filePathFromUrl(context.parentURL) : null;
    if (parentPath && isInsideUiSrc(parentPath)) {
      // 复刻 Vite / apps/console tsconfig 的 "cn" 别名
      if (specifier === "cn") {
        return {
          url: pathToFileURL(path.join(uiSrcDir, "cn.ts")).href,
          shortCircuit: true,
        };
      }

      if (specifier.startsWith("./") || specifier.startsWith("../")) {
        const targetUrl = new URL(specifier, context.parentURL);
        const targetPath = filePathFromUrl(targetUrl.href);
        if (targetPath && isInsideUiSrc(targetPath)) {
          if (targetPath.endsWith(".css")) {
            return { url: targetUrl.href, shortCircuit: true };
          }
          if (!isFile(targetPath)) {
            for (const ext of [".ts", ".tsx", "/index.ts", "/index.tsx"]) {
              const candidate = targetPath + ext;
              if (isInsideUiSrc(candidate) && isFile(candidate)) {
                const resolvedUrl = pathToFileURL(candidate);
                resolvedUrl.search = targetUrl.search;
                resolvedUrl.hash = targetUrl.hash;
                return { url: resolvedUrl.href, shortCircuit: true };
              }
            }
          }
        }
      }
    }

    return nextResolve(specifier, context);
  },

  load(url, context, nextLoad) {
    const filePath = filePathFromUrl(url);
    if (!filePath || !isInsideUiSrc(filePath)) {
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

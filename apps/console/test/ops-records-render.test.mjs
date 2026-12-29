import { test } from "node:test";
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

const React = (await import("react")).default;
const { renderToStaticMarkup } = await import("react-dom/server");
const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
const { MemoryRouter } = await import("react-router-dom");
const { ApiError } = await import("../src/api.ts");
const { OpsRecords, formatOpsOrigin, fetchOpsRecords } = await import("../src/features/ai/ops-records.tsx");

function renderOpsRecords({ data, error } = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  if (error) {
    client.setQueryDefaults(["ops-records"], {
      retry: false,
      staleTime: Infinity,
      refetchOnMount: false,
      enabled: false,
    });
    const cache = client.getQueryCache();
    const query = cache.build(client, { queryKey: ["ops-records"] });
    query.setState({
      status: "error",
      error,
      data: undefined,
      fetchStatus: "idle",
      errorUpdatedAt: Date.now(),
      errorUpdateCount: 1,
    });
  } else if (data !== undefined) {
    client.setQueryData(["ops-records"], data);
  }
  return renderToStaticMarkup(
    React.createElement(
      MemoryRouter,
      null,
      React.createElement(
        QueryClientProvider,
        { client },
        React.createElement(OpsRecords, { defaultOpen: true }),
      ),
    ),
  );
}

test("OpsRecords 在 corrupt_count > 0 时渲染 warn 提示", () => {
  const html = renderOpsRecords({
    data: { items: [], corrupt_count: 2 },
  });
  assert.match(html, /data-tone="warn"/, "应渲染 tone=warn 的 Notice");
  assert.match(html, /有 2 条记录损坏无法读取/, "应提示损坏记录条数");
});

test("OpsRecords 在 corrupt_count === 0 时不渲染损坏提示", () => {
  const html = renderOpsRecords({
    data: { items: [], corrupt_count: 0 },
  });
  assert.doesNotMatch(html, /记录损坏无法读取/);
});

test("OpsRecords 空列表文案为「还没有运维草稿记录」", () => {
  const html = renderOpsRecords({
    data: { items: [], corrupt_count: 0 },
  });
  assert.match(html, /还没有运维草稿记录/);
  assert.doesNotMatch(html, /还没有自动判断的记录/);
});

test("OpsRecords 在 403 时渲染 forbidden 页面状态", () => {
  const html = renderOpsRecords({
    error: new ApiError("需要管理员权限", "forbidden", 403),
  });
  assert.match(html, /data-kind="forbidden"/);
  assert.match(html, /无权查看运维草稿记录/);
});

test("OpsRecords 在 confidence === 0 时渲染 0%", () => {
  const html = renderOpsRecords({
    data: {
      corrupt_count: 0,
      items: [
        {
          id: "rec-zero",
          gate_id: 1,
          gate: "hk-1",
          origin: "gate.offline",
          detail: "probe timeout",
          trace_id: "trace-zero",
          status: "not_needed",
          confidence: 0,
          created_at: "2026-12-29T00:00:00Z",
        },
      ],
    },
  });
  assert.match(html, /Laya 置信度 0%/);
});

test("OpsRecords 在 corrupt_count === null 时渲染 warn 提示「损坏数量未知」", () => {
  const html = renderOpsRecords({
    data: { items: [], corrupt_count: null },
  });
  assert.match(html, /data-tone="warn"/, "应渲染 tone=warn 的 Notice");
  assert.match(html, /损坏数量未知/, "应提示损坏数量未知");
});

test("OpsRecords 在 corrupt_count > 0 且无可读记录时更新空状态文案", () => {
  const html = renderOpsRecords({
    data: { items: [], corrupt_count: 2 },
  });
  assert.match(html, /data-tone="warn"/, "应渲染 tone=warn 的 Notice");
  assert.match(html, /有 2 条记录损坏无法读取，暂无可读记录/);
  assert.doesNotMatch(html, /还没有运维草稿记录/);
});

test("fetchOpsRecords 校验 items 为数组且保留 corrupt_count 未知状态", async () => {
  const originalFetch = globalThis.fetch;
  const mockJson = (payload) => {
    globalThis.fetch = async () =>
      new Response(JSON.stringify(payload), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
  };
  try {
    const sampleItem = {
      id: "rec-1",
      gate_id: 1,
      gate: "hk-1",
      origin: "gate.offline",
      detail: "offline",
      trace_id: "trace-1",
      status: "pending",
      created_at: "2026-12-29T00:00:00Z",
    };

    mockJson({ items: [sampleItem], corrupt_count: 0 });
    assert.deepEqual(await fetchOpsRecords(), { items: [sampleItem], corrupt_count: 0 });

    mockJson({ items: [], corrupt_count: 3 });
    assert.deepEqual(await fetchOpsRecords(), { items: [], corrupt_count: 3 });

    for (const payload of [
      { items: [] },
      { items: [], corrupt_count: null },
      { items: [], corrupt_count: -1 },
      { items: [], corrupt_count: 1.5 },
      { items: [], corrupt_count: "2" },
    ]) {
      mockJson(payload);
      const res = await fetchOpsRecords();
      assert.equal(res.corrupt_count, null, `payload=${JSON.stringify(payload)} 时 corrupt_count 应为 null`);
    }

    for (const payload of [null, {}, { items: null }, { items: {} }, { items: "bad" }, { items: 123 }]) {
      mockJson(payload);
      await assert.rejects(
        () => fetchOpsRecords(),
        (err) => {
          assert.ok(err instanceof ApiError, `payload=${JSON.stringify(payload)} 期望抛出 ApiError`);
          assert.equal(err.code, "invalid_response");
          return true;
        },
      );
    }
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("formatOpsOrigin 按前缀渲染 ai.route.<kind>，未知 kind 明确标注", () => {
  assert.equal(formatOpsOrigin("gate.offline"), "VPS 断线");
  assert.equal(formatOpsOrigin("ai.route.ai_multi_hop"), "AI 线路异常（多跳中转）");
  assert.equal(formatOpsOrigin("ai.route.ai_split_exit"), "AI 线路异常（多出口分裂）");
  assert.equal(formatOpsOrigin("ai.route.ai_rate_limited"), "AI 线路异常（混入限速机或中心机）");
  assert.equal(formatOpsOrigin("ai.route.ai_exit_down"), "AI 线路异常（固定落地失效）");
  assert.equal(formatOpsOrigin("ai.route.ai_exit_expiring"), "AI 线路异常（固定落地临近到期）");
  assert.equal(formatOpsOrigin("ai.route.ai_direct_looping"), "AI 线路异常（业务域名绕圈）");
  assert.equal(formatOpsOrigin("ai.route.future_kind"), "AI 线路异常（未知类型 future_kind）");
  assert.equal(formatOpsOrigin("ai.route."), "AI 线路异常（未知类型 未知）");

  const html = renderOpsRecords({
    data: {
      corrupt_count: 0,
      items: [
        {
          id: "rec-route-known",
          gate_id: 2,
          gate: "jp-1",
          origin: "ai.route.ai_split_exit",
          detail: "split exit",
          trace_id: "trace-route-1",
          status: "pending",
          created_at: "2026-12-29T00:00:00Z",
        },
        {
          id: "rec-route-unknown",
          gate_id: 3,
          gate: "sg-1",
          origin: "ai.route.new_rule",
          detail: "new rule",
          trace_id: "trace-route-2",
          status: "pending",
          created_at: "2026-12-29T00:00:00Z",
        },
      ],
    },
  });
  assert.match(html, /AI 线路异常（多出口分裂）/);
  assert.match(html, /AI 线路异常（未知类型 new_rule）/);
});

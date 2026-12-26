import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

// 让 Node 原生 strip-only 测试能够解析 Vite 风格的无后缀相对导入（如 ./lib/console-context → ./lib/console-context.ts）。
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (
      (specifier.startsWith("./") || specifier.startsWith("../")) &&
      !/\.[a-z0-9]+$/i.test(specifier) &&
      context.parentURL?.startsWith("file:")
    ) {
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
});

const { api, ApiError } = await import("../src/api.ts");
const { awaitJob, isAwaited } = await import("../src/lib/jobs.ts");
const { LiveStore } = await import("../src/lib/linkmap.ts");
const consoleCtx = await import("../src/lib/console-context.ts");
const apiMod = await import("../src/api.ts");
const queryMod = await import("../src/lib/query.ts");

function installMemoryStorage(name) {
  const store = new Map();
  const obj = {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => { store.set(k, String(v)); },
    removeItem: (k) => { store.delete(k); },
    clear: () => { store.clear(); },
  };
  Object.defineProperty(globalThis, name, { value: obj, configurable: true, writable: true });
  return obj;
}

test("FE-01：console-context 导出 resetConsoleContext 清理 weir-dsh-drawer 与 lastError", () => {
  const ss = installMemoryStorage("sessionStorage");
  ss.setItem("weir-dsh-drawer", "d123");
  consoleCtx.reportError("test_err", "测试错误");
  assert.equal(consoleCtx.drawerId(false), "d123");
  assert.equal(consoleCtx.snapshot().last_error?.code, "test_err");
  assert.equal(typeof consoleCtx.resetConsoleContext, "function", "缺少 resetConsoleContext()");
  consoleCtx.resetConsoleContext();
  assert.equal(ss.getItem("weir-dsh-drawer"), null);
  assert.equal(consoleCtx.snapshot().last_error, undefined);
});

test("FE-02：api.ts 导出 setUnauthorizedHandler 并在非鉴权 401 时只触发一次", async () => {
  assert.equal(typeof apiMod.setUnauthorizedHandler, "function", "缺少 setUnauthorizedHandler()");
  assert.equal(typeof apiMod.resetUnauthorizedGuard, "function", "缺少 resetUnauthorizedGuard()");

  const calls = [];
  apiMod.setUnauthorizedHandler((err) => calls.push(err));
  const origFetch = globalThis.fetch;
  globalThis.fetch = async () =>
    new Response(JSON.stringify({ error: { code: "session_expired" } }), {
      status: 401,
      headers: { "content-type": "application/json" },
    });
  try {
    await assert.rejects(() => api("/auth/login", "POST", {}));
    await assert.rejects(() => api("/setup/status"));
    assert.equal(calls.length, 0);

    await Promise.allSettled([api("/nodes"), api("/gates")]);
    assert.equal(calls.length, 1);

    apiMod.resetUnauthorizedGuard();
    await assert.rejects(() => api("/nodes"));
    assert.equal(calls.length, 2);
  } finally {
    globalThis.fetch = origFetch;
    apiMod.setUnauthorizedHandler(null);
  }
});

test("FE-03：awaitJob 在成功与非 404 终态错误时都必须释放 awaited 并 settle", async () => {
  const origFetch = globalThis.fetch;
  try {
    const doneJob = { id: "job-done-1", kind: "action", status: "done", title: "t", started_at: "2026-01-01T00:00:00Z" };
    const doneResult = await awaitJob(doneJob);
    assert.equal(doneResult.status, "done");
    assert.equal(isAwaited("job-done-1"), false, "成功结束后应从 awaited 移除");

    let fetchCount = 0;
    globalThis.fetch = async () => {
      fetchCount++;
      return new Response(JSON.stringify({ error: { code: "forbidden" } }), {
        status: 403,
        headers: { "content-type": "application/json" },
      });
    };
    const runJob = { id: "job-err-403", kind: "action", status: "running", title: "t", started_at: "2026-01-01T00:00:00Z" };
    // 在 Node 环境中无浏览器窗口焦点，显式触发一次拉取并关闭重试退避以验证终态 403 会 reject 且释放 awaited。
    queryMod.queryClient.setQueryDefaults(["job", "job-err-403"], { retryDelay: 1, staleTime: 0 });
    const jobPromise = awaitJob(runJob);
    const outcome = await Promise.race([
      jobPromise.then(
        () => ({ ok: true }),
        (e) => ({ ok: false, err: e }),
      ),
      new Promise((resolve) => setTimeout(() => resolve({ timeout: true }), 5000)),
    ]);
    assert.equal(outcome.timeout, undefined, `awaitJob 遇到 403 错误不应永久挂起 (fetchCount=${fetchCount})`);
    assert.equal(outcome.ok, false);
    assert.equal(outcome.err?.status, 403);
    assert.equal(isAwaited("job-err-403"), false, "失败结束后应从 awaited 移除");
  } finally {
    globalThis.fetch = origFetch;
    queryMod.resetQueryFailures();
  }
});

test("FE-04：LiveStore 对所有 Map 有上限淘汰且支持 reset()", () => {
  const store = new LiveStore();
  for (let i = 0; i < 1200; i++) {
    store.ingest(
      {
        gate: i,
        at: Date.now() + i,
        net: { up: 1, down: 2 },
        paths: { [`p:${i}`]: { up: 1, down: 1 } },
        exits: { [`e:${i}`]: { up: 1, down: 1 } },
        active: { [`a:${i}`]: i },
        places: [{ id: `link:1:place:${i}`, conns: 1, rate: 10, rate_split: "exact", last_seen_at: "2026-01-01T00:00:00Z" }],
        geo_coverage: [{ source: "xray", node_id: i, status: "supported" }],
      },
      [`p:${i}`],
      [`e:${i}`],
    );
  }
  assert.ok(store.placeLive.size <= 500, `placeLive 应有上限，实际 ${store.placeLive.size}`);
  assert.ok(store.paths.size <= 500, `paths 应有上限，实际 ${store.paths.size}`);
  assert.ok(store.exits.size <= 500, `exits 应有上限，实际 ${store.exits.size}`);
  assert.ok(store.nets.size <= 200, `nets 应有上限，实际 ${store.nets.size}`);
  assert.ok(store.active.size <= 500, `active 应有上限，实际 ${store.active.size}`);
  assert.ok(store.gateAt.size <= 200, `gateAt 应有上限，实际 ${store.gateAt.size}`);
  assert.ok(store.geoCoverage.size <= 500, `geoCoverage 应有上限，实际 ${store.geoCoverage.size}`);
  assert.equal(typeof store.reset, "function", "LiveStore 应提供 reset()");
  store.connected = true;
  store.reset();
  assert.equal(store.connected, false);
  assert.equal(store.placeLive.size, 0);
  assert.equal(store.paths.size, 0);
});

test("FE-05：lib/sse.ts 提供 parseEventJson 容错并计数异常帧", async () => {
  const sse = await import("../src/lib/sse.ts");
  assert.equal(typeof sse.parseEventJson, "function");
  const before = sse.getSSEParseErrors();
  assert.equal(sse.parseEventJson("{bad json"), null);
  assert.equal(sse.getSSEParseErrors(), before + 1);
  assert.deepEqual(sse.parseEventJson('{"ok":true}'), { ok: true });
});

test("FE-09：api() 在 res.text() / res.blob() 阶段被 abort 时抛 AbortError 而非 network_interrupted", async () => {
  const origFetch = globalThis.fetch;
  try {
    const c1 = new AbortController();
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      headers: new Headers({ "content-type": "application/json" }),
      text: () => {
        c1.abort(new DOMException("aborted", "AbortError"));
        return Promise.reject(new TypeError("body stream aborted"));
      },
    });
    await assert.rejects(
      () => api("/test", "GET", undefined, { signal: c1.signal }),
      (e) => {
        assert.notEqual(e?.code, "network_interrupted", "abort 不得误报 network_interrupted");
        assert.equal(e?.name, "AbortError");
        return true;
      },
    );

    const c2 = new AbortController();
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      headers: new Headers({ "content-type": "application/zip" }),
      blob: () => {
        c2.abort(new DOMException("aborted", "AbortError"));
        return Promise.reject(new TypeError("body stream aborted"));
      },
    });
    await assert.rejects(
      () => api("/export", "GET", undefined, { download: true, signal: c2.signal }),
      (e) => {
        assert.notEqual(e?.code, "network_interrupted", "blob abort 不得误报 network_interrupted");
        assert.equal(e?.name, "AbortError");
        return true;
      },
    );
  } finally {
    globalThis.fetch = origFetch;
    queryMod.resetQueryFailures();
  }
});

test("FE-14：lib/query.ts 的 401 过滤与暂态轮询开关行为", () => {
  assert.equal(typeof queryMod.resetQueryFailures, "function", "缺少 resetQueryFailures()");
  assert.equal(typeof queryMod.shouldPollTransient, "function", "缺少 shouldPollTransient()");
  assert.equal(queryMod.shouldPollTransient({ retry: false, refetchInterval: false }), false);
  assert.equal(queryMod.shouldPollTransient({ retry: false }), false);
  assert.equal(queryMod.shouldPollTransient({ refetchInterval: false }), false);
  assert.equal(queryMod.shouldPollTransient({}), true);
  assert.equal(queryMod.shouldRecordQueryFailure(new ApiError("未登录", "unauthorized", 401)), false);
  assert.equal(queryMod.shouldRecordQueryFailure(new ApiError("服务出错", "internal_error", 500)), true);
});

test("普通用户剥离字段：relation-model 与 geo-map-model 对空 gate.name 与 asn=0 不输出空前缀或 AS0", async () => {
  const { buildRealtimeRelation, buildRelationTableRows } = await import("../src/components/relation-model.ts");
  const { aggregateClientPlaces } = await import("../src/components/geo-map-model.ts");

  const map = {
    admin: false,
    version: "v1",
    geo: { ready: true },
    gates: [
      { id: 1, name: "", online: true, entry: true, place: { known: true, city: "东京" }, nodes: [{ id: 101, name: "n1", protocol: "vless", network: "tcp", security: "reality", port: 443, enabled: true }] },
    ],
    exits: [
      { id: "exit:1@1", exit_ref: 1, kind: "direct", label: "东京直出", from_gate: 1, owner: "admin", place: { known: true, city: "东京" } },
    ],
    paths: [
      { id: "p:1:101:1", user_id: 2, user: "bob", link_id: 1, link: "主力", node_id: 101, node: "n1", gate_id: 1, route: "direct", exit_id: "exit:1@1", today_bytes: 100 },
    ],
  };
  const store = { paths: new Map(), exits: new Map(), stale: () => true, smooth: () => null };
  const graph = buildRealtimeRelation(map, store);
  assert.equal(graph.alerts.some((a) => a.text.startsWith("：") || a.text.includes("undefined")), false);
  const rows = buildRelationTableRows(graph);
  assert.equal(rows[0].gate, "未知");

  const { clusters } = aggregateClientPlaces(
    [
      {
        id: "link:1:JP:Tokyo:direct",
        link_id: 1,
        link: "主力",
        user_id: 2,
        user: "bob",
        gate_id: 1,
        node_id: 101,
        exit_id: "exit:1@1",
        via: "direct",
        country: "JP",
        country_name: "日本",
        city: "东京",
        lat: 35.68,
        lon: 139.76,
        asn: 0,
        org: "",
        conns: 1,
        rate: 100,
        rate_split: "exact",
        bytes: 100,
        errors: 0,
        low_goodput: 0,
        last_seen_at: "2026-01-01T00:00:00Z",
      },
    ],
    "city",
    (lon, lat) => [lon, lat],
  );
  assert.equal(clusters[0].topAsns.length, 0, "asn=0 不应生成 AS0");
});

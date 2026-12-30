import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { scanRouteHandlers } from "./helpers/route-guard-scan.mjs";

const SELF_REL_PATH = "apps/console/test/acceptance-route-guard.test.mjs";

function listTrackedFiles(repoRoot) {
  const raw = execFileSync("git", ["ls-files", "-z", "--", "*.mjs", "*.js", "*.ts", "*.py"], {
    cwd: repoRoot,
    encoding: "utf8",
  });
  return raw
    .split("\0")
    .filter(Boolean)
    .map((p) => p.replaceAll("\\", "/"))
    .filter((p) => !p.startsWith("apps/weir/static/") && !/(^|\/)node_modules\//.test(p) && p !== SELF_REL_PATH);
}

test("夹具自测：区分无判定 fulfill、先判非 GET 再 fulfill、只 continue", () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "weir-route-guard-"));
  try {
    const fixtures = [
      ["bad-fulfill.mjs", 'await page.route("**/api/v1/**", (route) => route.fulfill({ status: 200 }));\n'],
      [
        "good-get-guard.mjs",
        [
          'await page.route("**/api/v1/items", async (route) => {',
          '  if (route.request().method() !== "GET") return route.continue();',
          '  return route.fulfill({ status: 200, body: "{}" });',
          "});",
        ].join("\n"),
      ],
      ["continue-only.mjs", 'await page.route("**/api/v1/hold", async (route) => { await route.continue(); });\n'],
    ];
    for (const [name, content] of fixtures) fs.writeFileSync(path.join(tmpDir, name), content);
    const read = (name) => fs.readFileSync(path.join(tmpDir, name), "utf8");

    assert.deepEqual(scanRouteHandlers(read("bad-fulfill.mjs"), "bad-fulfill.mjs"), ["bad-fulfill.mjs:1"]);
    assert.deepEqual(scanRouteHandlers(read("good-get-guard.mjs"), "good-get-guard.mjs"), []);
    assert.deepEqual(scanRouteHandlers(read("continue-only.mjs"), "continue-only.mjs"), []);
    assert.deepEqual(
      scanRouteHandlers(
        `${read("good-get-guard.mjs")}\nawait page.route(\`**/a)b\`, (r) => r.fulfill({ status: 200 });\n`,
        "mixed-unbalanced.mjs",
      ),
      ["mixed-unbalanced.mjs:5"],
    );
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test("夹具自测：覆盖无 return、复合条件、命名 handler（JS 与 Python）", () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "weir-route-guard-v2-"));
  try {
    const fixtures = [
      [
        "bad-no-return-stmt.mjs",
        'await page.route("**/api/v1/a", (r) => { if (r.request().method() !== "GET") r.continue(); r.fulfill({ status: 200 }); });\n',
      ],
      [
        "bad-no-return-block.mjs",
        [
          'await page.route("**/api/v1/a", async (r) => {',
          '  if (r.request().method() !== "GET") { await r.continue(); }',
          '  return r.fulfill({ status: 200 });',
          "});",
        ].join("\n"),
      ],
      [
        "bad-compound-and.mjs",
        [
          'await page.route("**/api/v1/a", async (r) => {',
          '  if (cond && r.request().method() !== "GET") return r.continue();',
          '  return r.fulfill({ status: 200 });',
          "});",
        ].join("\n"),
      ],
      [
        "bad-compound-or.mjs",
        [
          'await page.route("**/api/v1/a", async (r) => {',
          '  if (r.request().method() !== "GET" || cond) return r.continue();',
          '  return r.fulfill({ status: 200 });',
          "});",
        ].join("\n"),
      ],
      [
        "bad-nested-guard.mjs",
        [
          'await page.route("**/api/v1/a", async (r) => {',
          "  if (cond) {",
          '    if (r.request().method() !== "GET") return r.continue();',
          "  }",
          '  return r.fulfill({ status: 200 });',
          "});",
        ].join("\n"),
      ],
      [
        "bad-named-function.mjs",
        [
          "function handleItems(route) {",
          "  return route.fulfill({ status: 200 });",
          "}",
          'await page.route("**/api/v1/items", handleItems);',
        ].join("\n"),
      ],
      [
        "bad-named-arrow.mjs",
        [
          "const handleItems = async (route) => {",
          '  if (cond && route.request().method() !== "GET") return route.continue();',
          "  return route.fulfill({ status: 200 });",
          "};",
          'await page.route("**/api/v1/items", handleItems);',
        ].join("\n"),
      ],
      ["bad-named-missing.mjs", 'await page.route("**/api/v1/items", missingHandler);\n'],
      [
        "good-continue-then-return.mjs",
        [
          'await page.route("**/api/v1/items", async (route) => {',
          '  if (route.request().method() !== "GET") {',
          "    await route.continue();",
          "    return;",
          "  }",
          "  return route.fulfill({ status: 200 });",
          "});",
        ].join("\n"),
      ],
      [
        "good-named-function.mjs",
        [
          "function handleItems(route) {",
          '  if (route.request().method() !== "GET") return route.continue();',
          "  return route.fulfill({ status: 200 });",
          "}",
          'await page.route("**/api/v1/items", handleItems);',
        ].join("\n"),
      ],
      [
        "good-named-arrow.mjs",
        [
          "const handleItems = async (route) => {",
          '  if (route.request().method() !== "GET") {',
          "    await route.continue();",
          "    return;",
          "  }",
          "  return route.fulfill({ status: 200 });",
          "};",
          'await page.route("**/api/v1/items", handleItems);',
        ].join("\n"),
      ],
      [
        "good-named-continue-only.mjs",
        [
          "let handleHold = async (route) => { await route.continue(); };",
          'await page.route("**/api/v1/hold", handleHold);',
        ].join("\n"),
      ],
      [
        "good-asi-before-guard.mjs",
        [
          'await page.route("**/api/v1/items", async (route) => {',
          '  log("a(b")',
          '  if (route.request().method() !== "GET") return route.continue();',
          "  return route.fulfill({ status: 200 });",
          "});",
        ].join("\n"),
      ],
      [
        "bad-unbraced-nested-guard.mjs",
        [
          'await page.route("**/api/v1/items", async (route) => {',
          "  if (cond)",
          '    if (route.request().method() !== "GET") return route.continue();',
          "  return route.fulfill({ status: 200 });",
          "});",
        ].join("\n"),
      ],
      [
        "good-named-decoy-string.mjs",
        [
          'const decoy = "function handleItems(route) { return route.fulfill({ status: 200 }); }";',
          "function handleItems(route) {",
          '  if (route.request().method() !== "GET") return route.continue();',
          "  return route.fulfill({ status: 200 });",
          "}",
          'await page.route("**/api/v1/items", handleItems);',
        ].join("\n"),
      ],
      [
        "good-named-py-continue-plain.py",
        [
          "def handle(route):",
          '    if route.request.method != "GET":',
          "        return route.continue()",
          "    return route.fulfill(status=200)",
          'page.route("**/api/v1/items", handle)',
        ].join("\n"),
      ],
      [
        "bad-no-return.py",
        [
          "def handle(route):",
          '    if route.request.method != "GET":',
          "        route.continue_()",
          "    route.fulfill(status=200)",
          'page.route("**/api/v1/items", handle)',
        ].join("\n"),
      ],
      [
        "bad-compound.py",
        [
          "def handle(route):",
          '    if cond and route.request.method != "GET":',
          "        return route.continue_()",
          "    return route.fulfill(status=200)",
          'page.route("**/api/v1/items", handle)',
        ].join("\n"),
      ],
      ["bad-lambda.py", 'page.route("**/api/v1/items", lambda route: route.fulfill(status=200))\n'],
      [
        "bad-lambda-compound.py",
        'page.route("**/api/v1/items", lambda route: route.continue_() if cond and route.request.method != "GET" else route.fulfill(status=200))\n',
      ],
      ["bad-named-missing.py", 'page.route("**/api/v1/items", unknown_handler)\n'],
      [
        "good-named-continue-underscore.py",
        [
          "def handle(route):",
          '    if route.request.method != "GET":',
          "        return route.continue_()",
          "    return route.fulfill(status=200)",
          'page.route("**/api/v1/items", handle)',
        ].join("\n"),
      ],
      [
        "good-named-continue-then-return.py",
        [
          "async def handle(route):",
          '    if route.request.method != "GET":',
          "        await route.continue_()",
          "        return",
          "    await route.fulfill(status=200)",
          'page.route("**/api/v1/items", handle)',
        ].join("\n"),
      ],
      [
        "good-lambda-ternary.py",
        'page.route("**/api/v1/items", lambda route: route.continue_() if route.request.method != "GET" else route.fulfill(status=200))\n',
      ],
    ];
    for (const [name, content] of fixtures) fs.writeFileSync(path.join(tmpDir, name), content);
    const read = (name) => fs.readFileSync(path.join(tmpDir, name), "utf8");

    // JS negative
    assert.deepEqual(scanRouteHandlers(read("bad-no-return-stmt.mjs"), "bad-no-return-stmt.mjs"), ["bad-no-return-stmt.mjs:1"]);
    assert.deepEqual(scanRouteHandlers(read("bad-no-return-block.mjs"), "bad-no-return-block.mjs"), ["bad-no-return-block.mjs:1"]);
    assert.deepEqual(scanRouteHandlers(read("bad-compound-and.mjs"), "bad-compound-and.mjs"), ["bad-compound-and.mjs:1"]);
    assert.deepEqual(scanRouteHandlers(read("bad-compound-or.mjs"), "bad-compound-or.mjs"), ["bad-compound-or.mjs:1"]);
    assert.deepEqual(scanRouteHandlers(read("bad-nested-guard.mjs"), "bad-nested-guard.mjs"), ["bad-nested-guard.mjs:1"]);
    assert.deepEqual(scanRouteHandlers(read("bad-unbraced-nested-guard.mjs"), "bad-unbraced-nested-guard.mjs"), ["bad-unbraced-nested-guard.mjs:1"]);
    assert.deepEqual(scanRouteHandlers(read("bad-named-function.mjs"), "bad-named-function.mjs"), ["bad-named-function.mjs:4"]);
    assert.deepEqual(scanRouteHandlers(read("bad-named-arrow.mjs"), "bad-named-arrow.mjs"), ["bad-named-arrow.mjs:5"]);
    const missingJs = scanRouteHandlers(read("bad-named-missing.mjs"), "bad-named-missing.mjs");
    assert.equal(missingJs.length, 1);
    assert.ok(missingJs[0].startsWith("bad-named-missing.mjs:1"), `期望包含文件与行号，实际：${missingJs[0]}`);

    // JS positive
    assert.deepEqual(scanRouteHandlers(read("good-continue-then-return.mjs"), "good-continue-then-return.mjs"), []);
    assert.deepEqual(scanRouteHandlers(read("good-named-function.mjs"), "good-named-function.mjs"), []);
    assert.deepEqual(scanRouteHandlers(read("good-named-arrow.mjs"), "good-named-arrow.mjs"), []);
    assert.deepEqual(scanRouteHandlers(read("good-named-continue-only.mjs"), "good-named-continue-only.mjs"), []);
    assert.deepEqual(scanRouteHandlers(read("good-asi-before-guard.mjs"), "good-asi-before-guard.mjs"), []);
    assert.deepEqual(scanRouteHandlers(read("good-named-decoy-string.mjs"), "good-named-decoy-string.mjs"), []);

    // Python negative
    assert.deepEqual(scanRouteHandlers(read("bad-no-return.py"), "bad-no-return.py"), ["bad-no-return.py:5"]);
    assert.deepEqual(scanRouteHandlers(read("bad-compound.py"), "bad-compound.py"), ["bad-compound.py:5"]);
    assert.deepEqual(scanRouteHandlers(read("bad-lambda.py"), "bad-lambda.py"), ["bad-lambda.py:1"]);
    assert.deepEqual(scanRouteHandlers(read("bad-lambda-compound.py"), "bad-lambda-compound.py"), ["bad-lambda-compound.py:1"]);
    const missingPy = scanRouteHandlers(read("bad-named-missing.py"), "bad-named-missing.py");
    assert.equal(missingPy.length, 1);
    assert.ok(missingPy[0].startsWith("bad-named-missing.py:1"), `期望包含文件与行号，实际：${missingPy[0]}`);

    // Python positive
    assert.deepEqual(scanRouteHandlers(read("good-named-continue-underscore.py"), "good-named-continue-underscore.py"), []);
    assert.deepEqual(scanRouteHandlers(read("good-named-continue-then-return.py"), "good-named-continue-then-return.py"), []);
    assert.deepEqual(scanRouteHandlers(read("good-named-py-continue-plain.py"), "good-named-py-continue-plain.py"), []);
    assert.deepEqual(scanRouteHandlers(read("good-lambda-ternary.py"), "good-lambda-ternary.py"), []);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test("夹具自测：Python page.route 关键字参数 handler=...（含具名函数、lambda、未解析表达式）", () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "weir-route-guard-py-kwarg-"));
  try {
    const fixtures = [
      [
        "bad-kwarg-named.py",
        [
          "def stub_post(route):",
          "    return route.fulfill(status=200)",
          'page.route("/api/v1/x", handler=stub_post)',
        ].join("\n"),
      ],
      [
        "bad-kwarg-first-arg.py",
        [
          "def stub_post(route):",
          "    return route.fulfill(status=200)",
          'page.route(handler=stub_post, url="/api/v1/x")',
        ].join("\n"),
      ],
      [
        "bad-kwarg-missing.py",
        'page.route("/api/v1/x", handler=missing_fn)\n',
      ],
      [
        "bad-kwarg-lambda.py",
        'page.route("/api/v1/x", handler=lambda route: route.fulfill(status=200))\n',
      ],
      [
        "bad-kwarg-paren-lambda.py",
        'page.route("/api/v1/x", handler=(lambda route: route.fulfill(status=200)))\n',
      ],
      [
        "bad-kwarg-unresolved-expr.py",
        'page.route("/api/v1/x", handler=make_handler())\n',
      ],
      [
        "good-kwarg-named.py",
        [
          "def stub_get(route):",
          '    if route.request.method != "GET":',
          "        return route.continue_()",
          "    return route.fulfill(status=200)",
          'page.route("/api/v1/x", handler=stub_get)',
        ].join("\n"),
      ],
      [
        "good-kwarg-with-url-kwarg.py",
        [
          "def stub_get(route):",
          '    if route.request.method != "GET":',
          "        return route.continue_()",
          "    return route.fulfill(status=200)",
          'page.route(url="/api/v1/x", handler=stub_get)',
        ].join("\n"),
      ],
      [
        "good-kwarg-lambda.py",
        'page.route("/api/v1/x", handler=lambda route: route.continue_() if route.request.method != "GET" else route.fulfill(status=200))\n',
      ],
      [
        "good-kwarg-continue-only.py",
        [
          "def passthrough(route):",
          "    return route.continue_()",
          'page.route("/api/v1/x", handler=passthrough)',
        ].join("\n"),
      ],
    ];
    for (const [name, content] of fixtures) fs.writeFileSync(path.join(tmpDir, name), content);
    const read = (name) => fs.readFileSync(path.join(tmpDir, name), "utf8");

    // Python kwarg negative
    assert.deepEqual(scanRouteHandlers(read("bad-kwarg-named.py"), "bad-kwarg-named.py"), ["bad-kwarg-named.py:3"]);
    assert.deepEqual(scanRouteHandlers(read("bad-kwarg-first-arg.py"), "bad-kwarg-first-arg.py"), ["bad-kwarg-first-arg.py:3"]);
    const missingKwarg = scanRouteHandlers(read("bad-kwarg-missing.py"), "bad-kwarg-missing.py");
    assert.equal(missingKwarg.length, 1);
    assert.ok(missingKwarg[0].startsWith("bad-kwarg-missing.py:1"), `期望包含文件与行号，实际：${missingKwarg[0]}`);
    assert.deepEqual(scanRouteHandlers(read("bad-kwarg-lambda.py"), "bad-kwarg-lambda.py"), ["bad-kwarg-lambda.py:1"]);
    assert.deepEqual(scanRouteHandlers(read("bad-kwarg-paren-lambda.py"), "bad-kwarg-paren-lambda.py"), ["bad-kwarg-paren-lambda.py:1"]);
    const exprKwarg = scanRouteHandlers(read("bad-kwarg-unresolved-expr.py"), "bad-kwarg-unresolved-expr.py");
    assert.equal(exprKwarg.length, 1);
    assert.ok(exprKwarg[0].startsWith("bad-kwarg-unresolved-expr.py:1"), `期望包含文件与行号，实际：${exprKwarg[0]}`);

    // Python kwarg positive
    assert.deepEqual(scanRouteHandlers(read("good-kwarg-named.py"), "good-kwarg-named.py"), []);
    assert.deepEqual(scanRouteHandlers(read("good-kwarg-with-url-kwarg.py"), "good-kwarg-with-url-kwarg.py"), []);
    assert.deepEqual(scanRouteHandlers(read("good-kwarg-lambda.py"), "good-kwarg-lambda.py"), []);
    assert.deepEqual(scanRouteHandlers(read("good-kwarg-continue-only.py"), "good-kwarg-continue-only.py"), []);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test("仓库已跟踪脚本的 .route() handler 不得对非 GET 请求 route.fulfill", () => {
  const here = path.dirname(fileURLToPath(import.meta.url));
  const repoRoot = execFileSync("git", ["rev-parse", "--show-toplevel"], { cwd: here, encoding: "utf8" }).trim();
  const files = listTrackedFiles(repoRoot);
  assert.ok(files.includes("apps/console/scan/hit-area-overlap.verify.mjs"), "应扫描到现有合规脚本");
  const violations = [];
  for (const rel of files) {
    violations.push(...scanRouteHandlers(fs.readFileSync(path.join(repoRoot, rel), "utf8"), rel));
  }
  assert.deepEqual(violations, [], `发现未先判非 GET 就 fulfill 的 .route():\n${violations.join("\n")}`);
});

import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "../../..");
const selfPath = fileURLToPath(import.meta.url);
const FORBIDDEN =
  "__CLIENT_INTERNALS_" + "DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE";

function walkFiles(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walkFiles(full, out);
    } else if (entry.isFile()) {
      out.push(full);
    }
  }
  return out;
}

test("packages/ui/test 与 apps/console/test 禁止访问 React 私有接口", () => {
  const roots = [
    path.join(repoRoot, "packages/ui/test"),
    path.join(repoRoot, "apps/console/test"),
  ];
  const hits = [];
  for (const root of roots) {
    for (const file of walkFiles(root)) {
      if (path.resolve(file) === path.resolve(selfPath)) continue;
      const content = fs.readFileSync(file, "utf8");
      if (content.includes(FORBIDDEN)) {
        hits.push(path.relative(repoRoot, file));
      }
    }
  }
  assert.deepEqual(
    hits,
    [],
    `以下测试文件仍引用了 React 私有接口 ${FORBIDDEN}：\n${hits.join("\n")}`,
  );
});

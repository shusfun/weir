import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(here, "..");

const targets = [
  { file: "src/components/proxy-preview.tsx", marker: "compatWarnings.length > 0" },
  { file: "src/components/subscription-profiles.tsx", marker: "compatWarnings.length > 0" },
  { file: "src/pages/sub-page.tsx", marker: "affected.length > 0" },
];

for (const { file, marker } of targets) {
  test(`${file} 兼容告警使用公共 Notice tone="warn" 且不降为弱灰文字`, () => {
    const src = fs.readFileSync(path.join(consoleRoot, file), "utf8");
    const idx = src.indexOf(marker);
    assert.ok(idx >= 0, `${file} 未找到 ${marker}`);
    const block = src.slice(idx, idx + 1200);
    assert.equal(
      /<Notice\b[^>]*\btone="warn"/.test(block),
      true,
      `${file} 的兼容告警块应使用公共 <Notice tone="warn">`,
    );
    assert.equal(
      block.includes("text-[var(--weir-ink-2)]"),
      false,
      `${file} 的兼容告警列表不应覆盖为弱灰文字 text-[var(--weir-ink-2)]`,
    );
  });
}

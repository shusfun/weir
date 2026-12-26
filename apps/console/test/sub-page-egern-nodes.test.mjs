import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  buildNodeRefNameMap,
  groupCompatibilityWarnings,
} from "../src/lib/public-pages.ts";

const here = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(here, "..");

test("sub-info nodes 映射到 Egern 告警显示名（含 edge 候选回落与超额折叠）", () => {
  const nodes = [
    { ref: "node:1", name: "香港 A", protocol: "vless", chain: false, available: true },
    { ref: "node:2", name: "东京 B", protocol: "trojan", chain: false, available: true },
    { ref: "chain:3", name: "链式 C", protocol: "vless", chain: true, available: true },
    { ref: "node:4", name: "新加坡 D", protocol: "trojan", chain: false, available: true },
    { ref: "node:5", name: "美国 E", protocol: "vless", chain: false, available: true },
  ];
  const nodeNames = buildNodeRefNameMap(nodes);
  const warnings = [
    { id: "node:1", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "node:1:edge:a1b2c3d4", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "node:2", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "chain:3", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "node:4", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "node:5", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
  ];
  const grouped = groupCompatibilityWarnings(warnings, { nodeNames, maxVisible: 3 });
  assert.equal(grouped.length, 1);
  assert.equal(grouped[0].nodeCount, 5);
  assert.equal(grouped[0].hiddenCount, 2);
  assert.deepEqual(grouped[0].nodeNames, ["香港 A", "东京 B", "链式 C", "新加坡 D", "美国 E"]);
  assert.equal(
    grouped[0].text,
    "TLS 指纹（香港 A、东京 B、链式 C 等 5 个节点）：Egern 不支持 TLS 指纹，已按客户端默认输出。",
  );
  assert.equal(grouped[0].text.includes("node:"), false);
  assert.equal(grouped[0].text.includes("chain:"), false);
  assert.equal(grouped[0].text.includes("edge:"), false);
});

test("sub-info 缺失 ref 或为空时安全回落，不泄露原始 ref", () => {
  const nodeNames = buildNodeRefNameMap([
    { ref: "", name: "空引用节点" },
    { ref: "node:1", name: "" },
    null,
  ]);
  assert.equal(nodeNames.size, 0);
  const grouped = groupCompatibilityWarnings(
    [
      { id: "node:1", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
      { id: "node:2", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    ],
    { nodeNames },
  );
  assert.equal(grouped.length, 1);
  assert.equal(grouped[0].text, "TLS 指纹（2 个节点）：Egern 不支持 TLS 指纹，已按客户端默认输出。");
  assert.equal(grouped[0].text.includes("node:"), false);
});

test("管理端预览无 ref 时，以告警 name 直接显示到节点", () => {
  const grouped = groupCompatibilityWarnings([
    { name: "HK-FP-Node", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { name: "JP-FP-Node", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
  ]);
  assert.equal(grouped.length, 2);
  assert.equal(grouped[0].text, "HK-FP-Node：Egern 不支持 TLS 指纹，已按客户端默认输出。");
  assert.equal(grouped[1].text, "JP-FP-Node：Egern 不支持 TLS 指纹，已按客户端默认输出。");
});

test("sub-page.tsx 接入 d.nodes ref 映射并传给 groupCompatibilityWarnings", () => {
  const src = fs.readFileSync(path.join(consoleRoot, "src/pages/sub-page.tsx"), "utf8");
  assert.match(src, /nodes:\s*\{\s*ref:\s*string;\s*name:\s*string;/);
  assert.match(src, /buildNodeRefNameMap\(d\.nodes\)/);
  assert.match(src, /groupCompatibilityWarnings\(report\.warnings,\s*\{\s*nodeNames\s*\}\)/);
  assert.equal(src.includes("gate_name"), false, "sub-page.tsx 不得读取 gate_name");
});

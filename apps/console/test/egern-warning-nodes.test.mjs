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

test("buildNodeRefNameMap 只读取 ref 与 display name，不读取 gate_name 或 IP，且 lines 优先于 ranking", () => {
  const map = buildNodeRefNameMap(
    [
      { ref: "node:1", name: "香港 A", gate_name: "vps-hk-01-secret" },
      { ref: "  chain:2 ", name: "  东京链式  ", gate_name: "198.51.100.8" },
      { ref: "", name: "无效空 ref" },
      { ref: "node:3", name: "   " },
    ],
    [
      { ref: "node:1", name: "ranking 里旧名字" },
      { ref: "node:4", name: "新加坡 D" },
    ],
  );
  assert.equal(map.get("node:1"), "香港 A");
  assert.equal(map.get("chain:2"), "东京链式");
  assert.equal(map.get("node:4"), "新加坡 D");
  assert.equal(map.has("node:3"), false);
  assert.equal(map.size, 3);
  for (const v of map.values()) {
    assert.equal(v.includes("vps-hk-01-secret"), false);
    assert.equal(v.includes("198.51.100.8"), false);
  }
});

test("groupCompatibilityWarnings 解析 node/chain/edge 引用并按原因合并去重", () => {
  const nodeNames = buildNodeRefNameMap([
    { ref: "node:1", name: "香港 A" },
    { ref: "node:2", name: "东京 B" },
    { ref: "chain:3", name: "链式 C" },
  ]);
  const warnings = [
    { id: "node:1", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "node:1:edge:a1", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "node:2", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "chain:3", name: "UDP 限制", reason: "该线路出口不支持 UDP。" },
    { id: "group:9", name: "主备组", reason: "sing-box 不原生支持 fallback（主备切换）分组，已按 urltest 输出。" },
    { name: "彻底绕过代理", reason: "该格式不支持彻底绕过。" },
  ];

  const grouped = groupCompatibilityWarnings(warnings, { nodeNames, maxVisible: 3 });
  assert.equal(grouped.length, 4);
  assert.equal(grouped[0].text, "TLS 指纹（香港 A、东京 B）：Egern 不支持 TLS 指纹，已按客户端默认输出。");
  assert.deepEqual(grouped[0].nodeNames, ["香港 A", "东京 B"]);
  assert.equal(grouped[0].hiddenCount, 0);
  assert.equal(grouped[1].text, "UDP 限制（链式 C）：该线路出口不支持 UDP。");
  assert.equal(grouped[2].text, "主备组：sing-box 不原生支持 fallback（主备切换）分组，已按 urltest 输出。");
  assert.equal(grouped[3].text, "彻底绕过代理：该格式不支持彻底绕过。");
});

test("groupCompatibilityWarnings 超过 maxVisible 时折叠为「等 X 个节点」并保留完整列表", () => {
  const nodeNames = buildNodeRefNameMap([
    { ref: "node:1", name: "节点 1" },
    { ref: "node:2", name: "节点 2" },
    { ref: "node:3", name: "节点 3" },
    { ref: "node:4", name: "节点 4" },
    { ref: "node:5", name: "节点 5" },
  ]);
  const warnings = [1, 2, 3, 4, 5].map((id) => ({
    id: `node:${id}`,
    name: "TLS 指纹",
    reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。",
  }));

  const grouped = groupCompatibilityWarnings(warnings, { nodeNames, maxVisible: 3 });
  assert.equal(grouped.length, 1);
  assert.equal(grouped[0].nodeCount, 5);
  assert.equal(grouped[0].hiddenCount, 2);
  assert.deepEqual(grouped[0].nodeNames, ["节点 1", "节点 2", "节点 3", "节点 4", "节点 5"]);
  assert.equal(
    grouped[0].text,
    "TLS 指纹（节点 1、节点 2、节点 3 等 5 个节点）：Egern 不支持 TLS 指纹，已按客户端默认输出。",
  );

  // maxVisible 边界值 0 / 负数 / NaN 不得导致「 等 5 个节点」
  assert.equal(
    groupCompatibilityWarnings(warnings, { nodeNames, maxVisible: 0 })[0].text,
    "TLS 指纹（节点 1 等 5 个节点）：Egern 不支持 TLS 指纹，已按客户端默认输出。",
  );
  assert.equal(
    groupCompatibilityWarnings(warnings, { nodeNames, maxVisible: -2 })[0].text,
    "TLS 指纹（节点 1 等 5 个节点）：Egern 不支持 TLS 指纹，已按客户端默认输出。",
  );
});

test("groupCompatibilityWarnings 缺失节点名映射时不泄露原始 node:id / chain:id，按个数汇总", () => {
  assert.deepEqual(groupCompatibilityWarnings(undefined), []);
  assert.deepEqual(groupCompatibilityWarnings(null), []);
  assert.deepEqual(groupCompatibilityWarnings([]), []);
  assert.deepEqual(groupCompatibilityWarnings([{ name: "  ", reason: "  " }]), []);

  const single = groupCompatibilityWarnings([
    { id: "node:7", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
  ]);
  assert.equal(single[0].text, "TLS 指纹：Egern 不支持 TLS 指纹，已按客户端默认输出。");
  assert.equal(single[0].text.includes("node:7"), false);

  const many = groupCompatibilityWarnings([
    { id: "node:7", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "chain:8", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
    { id: "node:9", name: "TLS 指纹", reason: "Egern 不支持 TLS 指纹，已按客户端默认输出。" },
  ]);
  assert.equal(many.length, 1);
  assert.equal(many[0].text, "TLS 指纹（3 个节点）：Egern 不支持 TLS 指纹，已按客户端默认输出。");
  assert.equal(many[0].text.includes("node:"), false);
  assert.equal(many[0].text.includes("chain:"), false);
});

test("proxy.tsx / subscription-profiles.tsx / sub-page.tsx 均接入 groupCompatibilityWarnings", () => {
  const proxySrc = fs.readFileSync(path.join(consoleRoot, "src/components/proxy-preview.tsx"), "utf8");
  assert.match(proxySrc, /buildNodeRefNameMap\(view\.lines,\s*view\.ranking\)/);
  assert.match(proxySrc, /groupCompatibilityWarnings\(/);
  const previewStart = proxySrc.indexOf("function SubscriptionPreview(");
  const previewEnd = proxySrc.indexOf("function UserPick(", previewStart);
  assert.ok(previewStart >= 0 && previewEnd > previewStart, "未定位到 SubscriptionPreview 函数体");
  const previewBody = proxySrc.slice(previewStart, previewEnd);
  assert.equal(previewBody.includes("gate_name"), false, "proxy.tsx SubscriptionPreview 预览告警不得读取 gate_name");

  const profileSrc = fs.readFileSync(path.join(consoleRoot, "src/components/subscription-profiles.tsx"), "utf8");
  assert.match(profileSrc, /groupCompatibilityWarnings\(/);

  const subPageSrc = fs.readFileSync(path.join(consoleRoot, "src/pages/sub-page.tsx"), "utf8");
  assert.match(subPageSrc, /groupCompatibilityWarnings\(/);
});

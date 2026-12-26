import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildMemberGateOptions,
  displayGateName,
  formatBatchProbeLocation,
  formatGroupGateTitle,
  formatNodeMetaParts,
  formatOmittedLineMeta,
  formatPlaceSummary,
  formatProxyLineMeta,
  formatProxyMemberLabel,
} from "../src/lib/member-display.ts";

test("displayGateName 与 buildMemberGateOptions 对缺失/空值回退为入口节点且不露出 VPS 编号", () => {
  assert.equal(displayGateName(undefined), "入口节点");
  assert.equal(displayGateName(""), "入口节点");
  assert.equal(displayGateName("   "), "入口节点");
  assert.equal(displayGateName("香港-01"), "香港-01");

  assert.deepEqual(
    buildMemberGateOptions([
      { gate_id: 7 },
      { gate_id: 7, gate_name: "" },
    ]),
    [{ id: 7, name: "入口节点" }],
  );

  assert.deepEqual(
    buildMemberGateOptions([
      { gate_id: 7 },
      { gate_id: 12, gate_name: "  " },
      { gate_id: 0, gate_name: "无效" },
    ]),
    [
      { id: 7, name: "入口节点 1" },
      { id: 12, name: "入口节点 2" },
    ],
  );

  assert.deepEqual(
    buildMemberGateOptions([
      { gate_id: 1, gate_name: "东京" },
      { gate_id: 2 },
    ]),
    [
      { id: 1, name: "东京" },
      { id: 2, name: "入口节点" },
    ],
  );
});

test("formatNodeMetaParts 跳过缺失字段且不生成 :0 或空段", () => {
  assert.deepEqual(
    formatNodeMetaParts({ protocol: "vless", security: "reality", port: 0 }),
    ["VLESS + REALITY"],
  );
  assert.deepEqual(
    formatNodeMetaParts({ protocol: "vless", gate_name: "  ", host: "", port: null }),
    ["VLESS"],
  );
  assert.deepEqual(
    formatNodeMetaParts({ protocol: "vless", network: "grpc", gate_name: "香港-01", host: "203.0.113.1", port: 443 }),
    ["VLESS + GRPC", "香港-01", "203.0.113.1:443"],
  );
});

test("proxy-groups 相关渲染函数在 gate_name 缺失时无空括号、无前导分隔符、无 undefined", () => {
  assert.equal(
    formatProxyLineMeta({ gate_name: undefined, health: "ok", gate_status: "online" }),
    "节点可用 · VPS 在线",
  );
  assert.equal(
    formatProxyLineMeta({ gate_name: "香港-01", health: "down", gate_status: "offline" }),
    "香港-01 · 节点不可用 · VPS 离线",
  );
  assert.equal(
    formatProxyLineMeta({ gate_name: "", health: undefined, gate_status: "" }),
    "节点未知",
  );

  assert.equal(formatProxyMemberLabel({ name: "香港节点" }, "node:1"), "香港节点");
  assert.equal(formatProxyMemberLabel({ name: "香港节点", gate_name: "" }, "node:1"), "香港节点");
  assert.equal(formatProxyMemberLabel({ name: "香港节点", gate_name: "HK-01" }, "node:1"), "香港节点（HK-01）");
  assert.equal(formatProxyMemberLabel(undefined, "node:1"), "node:1");

  assert.equal(formatOmittedLineMeta({ available: true, gate_name: undefined }), "已隐藏单独显示");
  assert.equal(formatOmittedLineMeta({ available: true, gate_name: "HK-01" }), "HK-01 · 已隐藏单独显示");
  assert.equal(formatOmittedLineMeta({ available: false, why: "节点已停用" }), "节点已停用");

  assert.equal(formatGroupGateTitle("", 0, 1), "入口节点");
  assert.equal(formatGroupGateTitle(undefined, 1, 2), "入口节点 2");
  assert.equal(formatGroupGateTitle("HK-01", 0, 2), "HK-01");
});

test("formatBatchProbeLocation 与 formatPlaceSummary 不输出 VPS #id 或 AS0", () => {
  assert.equal(formatBatchProbeLocation({ location: "gate", gate_name: undefined }), "入口节点");
  assert.equal(formatBatchProbeLocation({ location: "gate", gate_name: "" }), "入口节点");
  assert.equal(formatBatchProbeLocation({ location: "gate", gate_name: "HK-01" }, (s) => `[${s}]`), "[HK-01]");
  assert.equal(formatBatchProbeLocation({ location: "center" }), "控制中心");
  assert.equal(formatBatchProbeLocation({ location: "" }), "未知");

  assert.equal(formatPlaceSummary({ known: true, country: "HK", city: "香港", org: "", asn: 0 }), "HK · 香港");
  assert.equal(formatPlaceSummary({ known: true, country: "HK", city: "香港", org: "TestNet", asn: 64500 }), "HK · 香港 · TestNet · AS64500");
  assert.equal(formatPlaceSummary({ known: false, country: "HK" }), "");
});

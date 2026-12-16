import { test } from "node:test";
import assert from "node:assert/strict";
import { analyzeGatePorts, CF_HTTPS_PORTS, formatGatePortCheckError } from "../src/lib/ports.ts";

test("analyzeGatePorts 处理空 gate、空数组与 0/非法端口", () => {
  const empty = analyzeGatePorts(undefined, []);
  assert.equal(empty.occupiedMap.size, 0);
  assert.equal(empty.webBusy, false);
  assert.equal(empty.hasFreeCdnPort, true);
  assert.equal(empty.recommendedPort, CF_HTTPS_PORTS[0]);

  const invalid = analyzeGatePorts(
    {
      id: 1,
      listening_ports: [
        { port: 0, proto: "tcp", process: "bad0" },
        { port: -1, proto: "tcp", process: "badNeg" },
        { port: 70000, proto: "tcp", process: "badBig" },
        { port: Number.NaN, proto: "tcp", process: "badNaN" },
      ],
    },
    [
      { id: 10, gate_id: 1, name: "中转节点", port: null },
      { id: 11, gate_id: 1, name: "零端口脏值", port: 0 },
    ],
  );
  assert.equal(invalid.occupiedMap.size, 0);
  assert.equal(invalid.recommendedPort, 2053);
});

test("analyzeGatePorts 依据 owner 豁免当前编辑节点自身端口与自身 edge_backend", () => {
  const gate = {
    id: 7,
    listening_ports: [
      { port: 2053, proto: "tcp", process: "weir-edgefront", owner: { kind: "node", id: "42", label: "香港优选" } },
      { port: 2053, proto: "udp", process: "xray", owner: { kind: "node", id: "42", label: "香港优选" } },
      { port: 31200, proto: "tcp", process: "xray", owner: { kind: "edge_backend", id: "42", label: "香港优选 回环后端" } },
      { port: 8443, proto: "tcp", process: "xray", owner: { kind: "node", id: "99", label: "东京直连" } },
      { port: 31201, proto: "tcp", process: "xray", owner: { kind: "edge_backend", id: "99", label: "东京直连 回环后端" } },
      { port: 2083, proto: "tcp", process: "xray", owner: { kind: "stats", id: "xray", label: "Xray 统计接口" } },
    ],
  };
  const nodes = [
    { id: 42, gate_id: 7, name: "香港优选", port: 2053 },
    { id: 99, gate_id: 7, name: "东京直连", port: 8443 },
    { id: 100, gate_id: 8, name: "其他VPS节点", port: 2087 },
  ];

  // 编辑节点 42：豁免 2053 与 31200，保留其他节点/统计/回环端口占用
  const editingSelf = analyzeGatePorts(gate, nodes, 42);
  assert.equal(editingSelf.occupiedMap.has(2053), false);
  assert.equal(editingSelf.occupiedMap.has(31200), false);
  assert.equal(editingSelf.occupiedMap.get(8443), "东京直连");
  assert.equal(editingSelf.occupiedMap.get(31201), "东京直连 回环后端");
  assert.equal(editingSelf.occupiedMap.get(2083), "Xray 统计接口");
  assert.equal(editingSelf.occupiedMap.has(2087), false);
  assert.equal(editingSelf.recommendedPort, 2053);

  // 新建节点（不传 excludeNodeId）：节点 42 的端口与 edge_backend 均视为占用
  const creating = analyzeGatePorts(gate, nodes);
  assert.equal(creating.occupiedMap.get(2053), "香港优选");
  assert.equal(creating.occupiedMap.get(31200), "香港优选 回环后端");
  assert.equal(creating.recommendedPort, 2087);
});

test("analyzeGatePorts 不豁免无 owner 的外部进程，并正确识别 webBusy 与全满状态", () => {
  const gate = {
    id: 2,
    colocated: false,
    listening_ports: [
      { port: 443, proto: "tcp", process: "openresty" },
      { port: 2053, proto: "tcp", process: "nginx" },
      { port: 8443, proto: "tcp", process: "caddy" },
      { port: 2083, proto: "tcp", process: "haproxy" },
      { port: 2087, proto: "tcp", process: "x-ui" },
      { port: 2096, proto: "tcp", process: "apache" },
    ],
  };
  const nodes = [{ id: 5, gate_id: 2, name: "旧节点", port: 2053 }];
  // 即便 excludeNodeId=5 且节点 5 原端口为 2053，无 owner 的外部进程 nginx 仍视为冲突
  const res = analyzeGatePorts(gate, nodes, 5);
  assert.equal(res.occupiedMap.get(2053), "nginx（tcp）");
  assert.equal(res.webBusy, true);
  assert.equal(res.hasFreeCdnPort, false);
  assert.equal(res.recommendedPort, 2053);
});

test("analyzeGatePorts 合并同端口多协议监听且不重复 owner 标签", () => {
  const res = analyzeGatePorts(
    {
      id: 3,
      listening_ports: [
        { port: 8443, proto: "tcp", process: "xray", owner: { kind: "node", id: "8", label: "新加坡" } },
        { port: 8443, proto: "udp", process: "xray", owner: { kind: "node", id: "8", label: "新加坡" } },
        { port: 2053, proto: "tcp", process: "nginx" },
        { port: 2053, proto: "udp", process: "nginx" },
      ],
    },
    [],
  );
  assert.equal(res.occupiedMap.get(8443), "新加坡");
  assert.equal(res.occupiedMap.get(2053), "nginx（tcp） / nginx（udp）");
  assert.equal(res.recommendedPort, 2083);
});

test("formatGatePortCheckError 映射服务端 check-port 结果", () => {
  assert.equal(formatGatePortCheckError({ available: true, port: 2053 }), undefined);
  assert.match(formatGatePortCheckError({ available: false, port: 2053, code: "port_in_use" }) ?? "", /其他节点或系统服务/);
  assert.match(formatGatePortCheckError({ available: false, port: 443, code: "port_in_use_on_gate" }) ?? "", /其他程序占用/);
  assert.match(formatGatePortCheckError({ available: false, port: 0, code: "invalid_port" }) ?? "", /1–65535/);
});

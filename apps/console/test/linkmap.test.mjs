import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildRealtimeRelation,
  buildRelationTableRows,
  buildTopologyRelation,
  computeHighlightKeys,
  exitRefOf,
  placeEdgeLabels,
  rangeSupportsRate,
  routePriorityOf,
} from "../src/components/relation-model.ts";

function makeStore({ staleGates = [], pathRates = {}, exitRates = {} } = {}) {
  const staleSet = new Set(staleGates);
  const paths = new Map(Object.entries(pathRates).map(([k, v]) => [k, { at: [1], v: [v] }]));
  const exits = new Map(Object.entries(exitRates).map(([k, v]) => [k, { at: [1], v: [v] }]));
  return {
    paths,
    exits,
    stale: (gid) => staleSet.has(gid),
    smooth: (s) => (!s || s.v.length === 0 ? null : s.v[s.v.length - 1]),
  };
}

test("exitRefOf 兼容 exit:<id>@<gate>、exit:<id> 与显式 exit_ref", () => {
  assert.equal(exitRefOf({ id: "exit:12@2", exit_ref: 12 }), 12);
  assert.equal(exitRefOf({ id: "exit:12@2" }), 12);
  assert.equal(exitRefOf({ id: "exit:7" }), 7);
  assert.equal(exitRefOf({ id: "invalid" }), undefined);
});

test("routePriorityOf 反映链式 0 与默认 1000000，不凭空编造规则优先级", () => {
  assert.equal(routePriorityOf("chain"), 0);
  assert.equal(routePriorityOf("direct"), 1_000_000);
  assert.equal(routePriorityOf("nodechain"), 1_000_000);
  assert.equal(routePriorityOf("rule"), undefined);
  assert.equal(routePriorityOf("rule", 1002), 1002);
});

test("buildRealtimeRelation 保留多 VPS 共用出口、按链接名展示客户端并折叠未使用出口", () => {
  const map = {
    admin: true,
    version: "v1",
    geo: { ready: true },
    gates: [
      { id: 1, name: "东京", online: true, entry: true, place: { known: true, city: "东京" }, nodes: [{ id: 101, name: "jp-vless", protocol: "vless", network: "tcp", security: "reality", port: 443, enabled: true }] },
      { id: 2, name: "洛杉矶", online: true, entry: true, place: { known: true, city: "洛杉矶" }, nodes: [{ id: 201, name: "us-vless", protocol: "vless", network: "tcp", security: "reality", port: 443, enabled: true }] },
    ],
    exits: [
      { id: "exit:12@1", exit_ref: 12, kind: "socks5", label: "共用住宅", from_gate: 1, owner: "admin", place: { known: true, city: "大阪" }, bindings: [{ gate_id: 1, status: "applied" }] },
      { id: "exit:12@2", exit_ref: 12, kind: "socks5", label: "共用住宅", from_gate: 2, owner: "admin", place: { known: true, city: "大阪" }, bindings: [{ gate_id: 2, status: "failed", reason: "握手超时" }] },
    ],
    paths: [
      { id: "p:1:101:1", user_id: 1, user: "alice", link_id: 11, link: "iPhone", node_id: 101, node: "jp-vless", gate_id: 1, route: "direct", exit_id: "exit:12@1", today_bytes: 1000 },
      { id: "p:1:201:2", user_id: 1, user: "alice", link_id: 12, link: "Mac", node_id: 201, node: "us-vless", gate_id: 2, route: "direct", exit_id: "exit:12@2", today_bytes: 2000 },
    ],
    rules: [
      { id: 5, gate_id: 1, node_id: 101, priority: 1001, domain: "*.example.com", ip: "198.51.100.1", label: "*.example.com", exit_id: "exit:12@1", enabled: true },
      { id: 6, gate_id: 1, node_id: 101, priority: 1002, domain: "*.disabled.com", label: "*.disabled.com", exit_id: "exit:12@1", enabled: false },
    ],
    unused_exits: [{ id: 99, label: "闲置出口", kind: "socks5" }],
  };
  const store = makeStore({
    pathRates: { "p:1:101:1": 500, "p:1:201:2": 800 },
    exitRates: { "exit:12@1": 500, "exit:12@2": 800 },
  });

  const graph = buildRealtimeRelation(map, store);
  assert.equal(graph.exits.length, 2, "多 VPS 共用同一出口应保留两条记录而不被去重吞掉");
  assert.equal(graph.clients[0].label, "alice · iPhone");
  assert.equal(graph.clients[1].label, "alice · Mac");
  assert.equal(graph.unusedExits.length, 1);
  assert.equal(graph.edges.filter((e) => e.kind === "rule").length, 1, "停用规则不应渲染");
  assert.equal(graph.edges.find((e) => e.kind === "rule")?.label.includes("198.51.100.1"), true, "同时有域名与 IP 时保留 IP");
  assert.equal(graph.alerts.some((a) => a.tone === "bad"), true, "失败绑定应产生告警");

  // 客户端副标题不重复节点名（P4a）
  assert.equal(graph.clients[0].sub, "jp-vless");
  assert.equal(graph.clients[1].sub, "us-vless");

  // 高亮路径（P4b：无关分流规则及其出口不随客户端高亮）
  const hl = computeHighlightKeys("c:p:1:101:1", graph);
  assert.equal(hl.gates.has(1), true);
  assert.equal(hl.exits.has("exit:12@1"), true);
  assert.equal(hl.exits.has("exit:12@2"), false);

  // 同节点但指向另一出口的分流规则，在悬停客户端时不应被点亮
  const mapWithOtherExit = {
    ...map,
    exits: [
      ...map.exits,
      { id: "exit:1@1", exit_ref: 1, kind: "direct", label: "direct · 东京", from_gate: 1, owner: "admin", place: { known: true, city: "东京" } },
    ],
    paths: [
      { id: "p:1:101:direct", user_id: 1, user: "alice", link_id: 11, link: "iPhone", node_id: 101, node: "jp-vless", gate_id: 1, route: "direct", exit_id: "exit:1@1", today_bytes: 1000 },
    ],
  };
  const gOther = buildRealtimeRelation(mapWithOtherExit, makeStore());
  const hlOther = computeHighlightKeys("c:p:1:101:direct", gOther);
  assert.equal(hlOther.edges.has("n2x:101:exit:1@1:def"), true);
  assert.equal(hlOther.edges.has("rule:5:101"), false);
  assert.equal(hlOther.exits.has("exit:1@1"), true);
  assert.equal(hlOther.exits.has("exit:12@1"), false);

  // 非实时窗口（1h / 24h）速率统一为 null（未知），不编造历史均值
  assert.equal(rangeSupportsRate("live"), true);
  assert.equal(rangeSupportsRate("1h"), false);
  assert.equal(rangeSupportsRate("24h"), false);
  const graph1h = buildRealtimeRelation(map, store, { range: "1h" });
  assert.equal(graph1h.clients.every((c) => c.rate === null), true);
  assert.equal(graph1h.exits.every((e) => e.rate === null), true);
  assert.equal(graph1h.clients[0].todayBytes, 1000, "当天累计流量保留");
});

test("数据中断的 VPS 速率严格为 null（未知），不混入 0", () => {
  const map = {
    admin: true,
    version: "v1",
    geo: { ready: true },
    gates: [{ id: 1, name: "东京-1", online: true, entry: true, place: { known: true, city: "洛杉矶" }, nodes: [{ id: 101, name: "n1", protocol: "vless", network: "tcp", security: "reality", port: 443, enabled: true }] }],
    exits: [{ id: "exit:1@1", exit_ref: 1, kind: "direct", label: "direct", from_gate: 1, owner: "admin", place: { known: true, city: "洛杉矶" } }],
    paths: [{ id: "p:1:101:1", user_id: 1, user: "你", link: "主力", node_id: 101, node: "n1", gate_id: 1, route: "direct", exit_id: "exit:1@1", today_bytes: null }],
  };
  const store = makeStore({ staleGates: [1], pathRates: { "p:1:101:1": 9999 }, exitRates: { "exit:1@1": 9999 } });
  const graph = buildRealtimeRelation(map, store);
  assert.equal(graph.clients[0].rate, null);
  assert.equal(graph.gates[0].stale, true);
  assert.equal(graph.gates[0].nodes[0].rate, null);
  assert.equal(graph.exits[0].rate, null);
  assert.equal(graph.alerts.some((a) => a.tone === "warn"), true);
});

test("普通用户关系模型不透出管理员出口地址与未使用出口", () => {
  const map = {
    admin: false,
    version: "v1",
    geo: { ready: true },
    gates: [{ id: 1, name: "东京", online: true, entry: true, place: { known: true, city: "东京" }, nodes: [{ id: 101, name: "n1", protocol: "vless", network: "tcp", security: "reality", port: 443, enabled: true }] }],
    exits: [{ id: "exit:2@1", exit_ref: 2, kind: "socks5", label: "管理员出口", from_gate: 1, owner: "admin", address: "198.51.100.99", place: { known: true, city: "大阪" } }],
    paths: [{ id: "p:2:101:1", user_id: 2, user: "bob", link: "手机", node_id: 101, node: "n1", gate_id: 1, route: "direct", exit_id: "exit:2@1", today_bytes: 512 }],
    unused_exits: [{ id: 9, label: "私有出口", kind: "socks5" }],
  };
  const graph = buildRealtimeRelation(map, makeStore());
  assert.equal(graph.exits[0].address, undefined);
  assert.equal(graph.unusedExits.length, 0);
  assert.equal(graph.clients[0].label, "手机");
});

test("buildTopologyRelation 支持未建凭据用户、三种路由优先级、停用态与中转出口", () => {
  const topo = {
    nodes: [
      { id: "user-1", kind: "user", label: "alice", has_credential: false, enabled: true, raw_id: 1 },
      { id: "node-10", kind: "node", label: "inbound-vless", sub: "vless :443", enabled: true, raw_id: 10 },
      { id: "chain-3", kind: "route", label: "链式代理 A", object_type: "chain", priority: 0, enabled: true },
      { id: "route-4", kind: "route", label: "域名 netflix.com", object_type: "route", priority: 1001, enabled: false },
      { id: "exit-5", kind: "exit", label: "日本出口", sub: "SOCKS5", enabled: true, raw_id: 5, to_gate: 2, to_node: 20 },
    ],
    edges: [
      { from: "user-1", to: "node-10", kind: "grant", enabled: true },
      { from: "user-1", to: "chain-3", kind: "chain", priority: 0, enabled: true },
      { from: "node-10", to: "chain-3", kind: "chain", priority: 0, enabled: true },
      { from: "chain-3", to: "exit-5", kind: "chain", priority: 0, enabled: true },
      { from: "node-10", to: "route-4", kind: "rule", priority: 1001, enabled: false },
      { from: "route-4", to: "exit-5", kind: "rule", priority: 1001, enabled: false },
      { from: "node-10", to: "exit-5", kind: "default", priority: 1_000_000, enabled: true },
    ],
  };

  const graph = buildTopologyRelation(topo, { id: 1, name: "东京 VPS", online: true });
  assert.equal(graph.mode, "topology");
  assert.equal(graph.clients[0].hasCredential, false);
  assert.equal(graph.edges.some((e) => e.kind === "grant" && e.noCredential === true), true);
  assert.equal(graph.edges.some((e) => e.kind === "chain" && e.priority === 0), true);
  assert.equal(graph.edges.some((e) => e.kind === "rule" && e.enabled === false), true);
  assert.equal(graph.edges.some((e) => e.kind === "default" && e.priority === 1_000_000), true);

  const rows = buildRelationTableRows(graph);
  assert.equal(rows.some((r) => r.routeKind === "rule" && r.enabled === false), true);
});

test("placeEdgeLabels 垂直防重叠并居中中右栏间隙", () => {
  const placed = placeEdgeLabels(
    [
      { id: "a", x: 300, y: 100, text: "A", tone: "rule" },
      { id: "b", x: 300, y: 102, text: "B", tone: "rule" },
      { id: "c", x: 300, y: 105, text: "C", tone: "chain" },
    ],
    350,
    305,
    23,
  );
  assert.equal(placed[0].x, 350);
  assert.ok(placed[1].y - placed[0].y >= 23);
  assert.ok(placed[2].y - placed[1].y >= 23);
});

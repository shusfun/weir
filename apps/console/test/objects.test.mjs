import { test } from "node:test";
import assert from "node:assert/strict";
import {
  computeRouteLevel,
  focusValue,
  healthBucketsByKey,
  normalizeHealthKeys,
  objectHref,
  objectLabels,
  objectTypes,
  parseTarget,
} from "../src/lib/objects-core.ts";

test("edge_pool 已登记且生成池详情地址", () => {
  assert.ok(objectTypes.includes("edge_pool"));
  assert.equal(objectLabels.edge_pool, "CF 优选池");
  assert.equal(objectHref({ type: "edge_pool", id: 7 }), "/edge-pools?pool=7");
  assert.equal(focusValue({ type: "edge_pool", id: 7 }), "edge_pool:7");
  assert.deepEqual(parseTarget("edge_pool:7"), { type: "edge_pool", id: 7 });
});

test("迁移后对象地址指向新归宿", () => {
  assert.equal(objectHref({ type: "center", id: 1 }), "/ops/observe?tab=resources");
  assert.equal(objectHref({ type: "cert", id: 5 }), "/system?tab=domain&setting=certs-manage&focus=cert%3A5");
  assert.equal(objectHref({ type: "route", id: 12, owner: 3 }), "/gates?gate=3&view=routes&focus=route%3A12");
  assert.equal(objectHref({ type: "route", id: 12 }), "/gates?view=routes&focus=route%3A12");
});

test("objectHref 管理员默认与显式 admin:true 返回管理员路径", () => {
  assert.equal(objectHref({ type: "link", id: 4, owner: 2 }), "/links?user=2&focus=link%3A4");
  assert.equal(objectHref({ type: "link", id: 4, owner: 2 }, { admin: true }), "/links?user=2&focus=link%3A4");
  assert.equal(objectHref({ type: "node", id: 9 }, { admin: true }), "/gates?node=9");
  assert.equal(objectHref({ type: "exit", id: 3 }, { admin: true }), "/proxies?exit=3");
  assert.equal(objectHref({ type: "chain", id: 8, owner: 2 }, { admin: true }), "/users?user=2&detail_tab=chains&focus=chain%3A8");
  assert.equal(objectHref({ type: "proxy_group", key: "2:5", owner: 2 }, { admin: true }), "/proxy?user=2&proxy_group=5");
});

test("objectHref 普通用户仅返回允许的归宿路径，管理员专属类型返回 null", () => {
  assert.equal(objectHref({ type: "link", id: 4, owner: 2 }, { admin: false }), "/links?focus=link%3A4");
  assert.equal(objectHref({ type: "node", id: 9 }, { admin: false }), "/my/nodes?focus=node%3A9");
  assert.equal(objectHref({ type: "exit", id: 3 }, { admin: false }), "/my/exits?focus=exit%3A3");
  assert.equal(objectHref({ type: "chain", id: 8, owner: 2 }, { admin: false }), "/my/exits?focus=chain%3A8");
  assert.equal(objectHref({ type: "proxy_group", key: "2:5", owner: 2 }, { admin: false }), "/proxy?proxy_group=5");
  assert.equal(objectHref({ type: "proxy_group", id: 6, owner: 2 }, { admin: false }), "/proxy?proxy_group=6");

  const adminOnlyTypes = [
    "gate",
    "user",
    "edge_pool",
    "route",
    "source",
    "profile",
    "driver",
    "kernel",
    "cert",
    "audit",
    "center",
    "account_plan",
    "access_code",
    "page",
  ];
  for (const type of adminOnlyTypes) {
    assert.equal(objectHref({ type, id: 1 }, { admin: false }), null, `expected null for ${type}`);
  }
});

test("parseTarget 拒绝空值与非法对象标识", () => {
  assert.equal(parseTarget(""), null);
  assert.equal(parseTarget("unknown:1"), null);
  assert.equal(parseTarget("edge_pool:abc"), null);
  assert.equal(parseTarget("edge_pool:"), null);
  assert.deepEqual(parseTarget("proxy_group:2:9"), { type: "proxy_group", key: "2:9", owner: 2 });
});

test("health 辅助函数去重截断 200 并安全映射", () => {
  assert.deepEqual(normalizeHealthKeys(["", " 1 ", 1, "2", "  "]), ["1", "2"]);
  const many = Array.from({ length: 250 }, (_, i) => i + 1);
  assert.equal(normalizeHealthKeys(many).length, 200);

  const map = healthBucketsByKey({
    buckets_from: "2026-12-22T00:00:00Z",
    bucket_seconds: 3600,
    items: [{ key: "7", buckets: ["ok", "unknown"] }],
  });
  assert.deepEqual(map.get("7"), ["ok", "unknown"]);
  assert.equal(healthBucketsByKey(null).size, 0);
});

test("computeRouteLevel 对空/零/负速率返回 0，正速率归一化到 [0.08, 1]", () => {
  assert.equal(computeRouteLevel(null, 1000), 0);
  assert.equal(computeRouteLevel(0, 1000), 0);
  assert.equal(computeRouteLevel(-5, 1000), 0);
  assert.equal(computeRouteLevel(500, 0), 0);
  assert.equal(computeRouteLevel(1, 10000), 0.08);
  assert.equal(computeRouteLevel(500, 1000), 0.5);
  assert.equal(computeRouteLevel(2000, 1000), 1);
});

import { test } from "node:test";
import assert from "node:assert/strict";
import { formatConcurrencyProbeError } from "../src/lib/concurrency-probe.ts";
import { getLinkMapSearchPlaceholder, mergeRelationAlerts } from "../src/components/relation-model.ts";

test("formatConcurrencyProbeError 按角色区分 probe_unavailable 文案", () => {
  const userMsg = formatConcurrencyProbeError(
    "probe_unavailable",
    "fallback",
    "user",
    "center",
  );
  assert.match(userMsg, /管理员/);
  assert.doesNotMatch(userMsg, /选择.*VPS|改选.*VPS/);

  const adminCenterMsg = formatConcurrencyProbeError(
    "probe_unavailable",
    "fallback",
    "admin",
    "center",
  );
  assert.match(adminCenterMsg, /VPS/);

  const adminDefaultMsg = formatConcurrencyProbeError(
    "probe_unavailable",
    "fallback",
    "admin",
  );
  assert.match(adminDefaultMsg, /VPS/);

  const adminGateMsg = formatConcurrencyProbeError(
    "probe_unavailable",
    "fallback",
    "admin",
    "gate",
  );
  assert.match(adminGateMsg, /所选 VPS/);

  const userColocated = formatConcurrencyProbeError(
    "node_colocated_probe_unsupported",
    "fallback",
    "user",
    "center",
  );
  assert.match(userColocated, /管理员/);
  assert.doesNotMatch(userColocated, /改选.*VPS/);

  const adminColocated = formatConcurrencyProbeError(
    "node_colocated_probe_unsupported",
    "fallback",
    "admin",
    "center",
  );
  assert.match(adminColocated, /VPS/);

  assert.equal(
    formatConcurrencyProbeError("other_code", "自定义错误", "user"),
    "自定义错误",
  );
  assert.equal(
    formatConcurrencyProbeError(undefined, "  ", "admin"),
    "并发压测失败，原因未知。",
  );
  assert.equal(
    formatConcurrencyProbeError("", "", "user"),
    "并发压测失败，原因未知。",
  );
});

test("mergeRelationAlerts 合并普通用户的重复入口节点告警，保留管理员分列", () => {
  const memberDup = [
    { tone: "warn", text: "入口节点：VPS 暂不可用", targetKey: "g:1" },
    { tone: "warn", text: "入口节点：VPS 暂不可用", targetKey: "g:2" },
  ];
  const mergedMember = mergeRelationAlerts(memberDup, false);
  assert.equal(mergedMember.length, 1);
  assert.equal(mergedMember[0].text, "2 个入口节点：VPS 暂不可用");
  assert.equal(mergedMember[0].tone, "warn");
  assert.equal(mergedMember[0].targetKey, undefined);

  const singleMember = [
    { tone: "warn", text: "入口节点：VPS 暂不可用", targetKey: "g:1" },
  ];
  const mergedSingle = mergeRelationAlerts(singleMember, false);
  assert.equal(mergedSingle.length, 1);
  assert.equal(mergedSingle[0].text, "入口节点：VPS 暂不可用");
  assert.equal(mergedSingle[0].targetKey, "g:1");

  const adminAlerts = [
    { tone: "warn", text: "audit-vps-1：VPS 未在线", targetKey: "g:1" },
    { tone: "warn", text: "audit-vps-2：VPS 未在线", targetKey: "g:2" },
  ];
  assert.deepEqual(mergeRelationAlerts(adminAlerts, true), adminAlerts);

  const adminSameText = [
    { tone: "warn", text: "VPS 未在线", targetKey: "g:1" },
    { tone: "warn", text: "VPS 未在线", targetKey: "g:2" },
  ];
  assert.deepEqual(mergeRelationAlerts(adminSameText, true), adminSameText);

  const mixedMember = [
    { tone: "warn", text: "入口节点：VPS 未在线", targetKey: "g:1" },
    { tone: "bad", text: "出口验证失败", targetKey: "x:1" },
    { tone: "warn", text: "入口节点：VPS 未在线", targetKey: "g:2" },
    { tone: "warn", text: "入口节点：VPS 未在线", targetKey: "g:3" },
  ];
  assert.deepEqual(mergeRelationAlerts(mixedMember, false), [
    { tone: "warn", text: "3 个入口节点：VPS 未在线" },
    { tone: "bad", text: "出口验证失败", targetKey: "x:1" },
  ]);

  assert.deepEqual(mergeRelationAlerts([], false), []);
});

test("getLinkMapSearchPlaceholder 按角色区分，普通用户不含 VPS 与 ASN", () => {
  assert.equal(getLinkMapSearchPlaceholder(true, true), "搜城市、链接、VPS、ASN");
  assert.equal(getLinkMapSearchPlaceholder(true, false), "搜链接、VPS、出口");

  const memberGeo = getLinkMapSearchPlaceholder(false, true);
  const memberRel = getLinkMapSearchPlaceholder(false, false);
  assert.doesNotMatch(memberGeo, /VPS|ASN/i);
  assert.doesNotMatch(memberRel, /VPS|ASN/i);
  assert.match(memberGeo, /城市/);
  assert.match(memberRel, /链接/);
});

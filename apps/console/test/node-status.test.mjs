import { test } from "node:test";
import assert from "node:assert/strict";
import { nodeStatus, objectStatus } from "../src/lib/core.ts";

test("nodeStatus 所属 VPS 离线或 gate_block=offline 时统一返回 warn（与 objectStatus stale 一致）", () => {
  const staleRes = objectStatus({ status: "stale", label: "离线", reason: "心跳超时" });
  assert.equal(staleRes[1], "warn");

  const onlineNode = {
    id: 1,
    enabled: true,
    object_state: { status: "ok", label: "可用", reason: "" },
  };
  const offlineGate = { id: 10, status: "active", online: false };
  const [labelOffline, toneOffline] = nodeStatus(onlineNode, offlineGate);
  assert.equal(labelOffline, "VPS 离线");
  assert.equal(toneOffline, "warn");

  const blockedNode = {
    id: 2,
    enabled: true,
    object_state: { status: "stale", label: "VPS 离线", reason: "所属 VPS 离线", gate_block: "offline" },
  };
  const [labelBlocked, toneBlocked] = nodeStatus(blockedNode);
  assert.equal(labelBlocked, "VPS 离线");
  assert.equal(toneBlocked, "warn");

  const failedNode = {
    id: 3,
    enabled: true,
    object_state: { status: "failed", label: "应用失败", reason: "端口被占用" },
  };
  const onlineGate = { id: 11, status: "active", online: true };
  assert.equal(nodeStatus(failedNode, onlineGate)[1], "bad");

  const disabledNode = { id: 4, enabled: false };
  assert.equal(nodeStatus(disabledNode, offlineGate)[1], "off");

  const revokedGate = { id: 12, status: "revoked", online: false };
  assert.equal(nodeStatus(onlineNode, revokedGate)[1], "off");
});

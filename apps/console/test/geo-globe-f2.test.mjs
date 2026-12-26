import { test } from "node:test";
import assert from "node:assert/strict";
import {
  formatPublicLayerStatusBadge,
  formatPublicLayerStatusText,
} from "../src/components/geo-globe/layers.ts";
import { greatCircleSamples } from "../src/components/geo-globe/projection.ts";
import { getGlobeRenderProfile } from "../src/components/geo-globe/tier.ts";

test("F2 复现：列表项缺失或 masterEnabled 未知时显示「未知」而非「已关闭」", () => {
  const unknownBadge = formatPublicLayerStatusBadge("unknown");
  assert.deepEqual(unknownBadge, { label: "未知", tone: "neutral" });

  // item 缺失且 masterEnabled=true（例如接口失败或该层缺失）→ 必须是「未获取状态」，不能出现「已关闭」
  const missingWhenEnabled = formatPublicLayerStatusText(undefined, {
    admin: true,
    masterEnabled: true,
  });
  assert.equal(missingWhenEnabled, "未获取状态");
  assert.ok(!missingWhenEnabled.includes("已关闭"));

  // item 缺失且 masterEnabled=null（尚未拿到服务端总开关）→ 不能说「管理员已关闭」
  const missingWhenMasterUnknown = formatPublicLayerStatusText(undefined, {
    admin: false,
    masterEnabled: null,
  });
  assert.equal(missingWhenMasterUnknown, "未获取状态");
  assert.ok(!missingWhenMasterUnknown.includes("已关闭"));

  // item.enabled=false 时即使 status 为 ready/error 也必须判为「管理员已关闭」
  assert.equal(
    formatPublicLayerStatusText(
      { status: "ready", enabled: false },
      { admin: true, masterEnabled: true },
    ),
    "管理员已关闭",
  );
  assert.equal(
    formatPublicLayerStatusText(
      { status: "error", enabled: false, reason_code: "source_unavailable" },
      { admin: true, masterEnabled: true },
    ),
    "管理员已关闭",
  );
});

test("F2 复现：长弧线与对跖弧线抬升严格封顶于 maxLift (0.23R)", () => {
  const radius = 1.004;
  const maxLift = 0.23;
  const pairs = [
    [{ lat: 31.23, lon: 121.47 }, { lat: -31.23, lon: -58.53 }], // 近对跖
    [{ lat: 51.5, lon: -0.1 }, { lat: -36.85, lon: 174.76 }], // 伦敦-奥克兰
    [{ lat: 0, lon: 0 }, { lat: 0, lon: 180 }], // 精确对跖
    [{ lat: 40.71, lon: -74.01 }, { lat: 1.35, lon: 103.82 }], // 纽约-新加坡
  ];
  for (const [from, to] of pairs) {
    const pts = greatCircleSamples(from, to, { radius, segments: 34, maxLift });
    assert.ok(pts && pts.length === 35);
    const maxR = Math.max(...pts.map((p) => Math.hypot(p.x, p.y, p.z)));
    assert.ok(
      maxR <= radius * (1 + maxLift) + 1e-9,
      `弧顶半径 ${maxR} 超过封顶 ${radius * (1 + maxLift)}`,
    );
  }
});

test("F2 复现：full 档不再启用 Bloom 后处理（改用着色器/sprite 发光）", () => {
  const full = getGlobeRenderProfile("full");
  assert.equal(full.bloomInDark, false);
});

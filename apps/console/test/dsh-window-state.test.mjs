import { test } from "node:test";
import assert from "node:assert/strict";
import {
  clampDshWindowGeometry,
  defaultDshWindowGeometry,
  parseDshWindowGeometry,
  resolveDshPageLabel,
} from "../src/components/dsh-window-state.ts";

test("parseDshWindowGeometry 处理空值、坏 JSON 与非有限数字回退默认值", () => {
  const def = defaultDshWindowGeometry(1440, 900);
  assert.deepEqual(parseDshWindowGeometry(null, 1440, 900), def);
  assert.deepEqual(parseDshWindowGeometry("", 1440, 900), def);
  assert.deepEqual(parseDshWindowGeometry("{bad", 1440, 900), def);
  assert.deepEqual(parseDshWindowGeometry("null", 1440, 900), def);
  assert.deepEqual(parseDshWindowGeometry('{"x":0,"y":0,"w":null,"h":400}', 1440, 900), def);
  assert.deepEqual(parseDshWindowGeometry('{"x":"10","y":10,"w":400,"h":400}', 1440, 900), def);
});

test("clampDshWindowGeometry 收束越界位置、负尺寸与小视口", () => {
  const clamped = clampDshWindowGeometry({ x: 5000, y: 5000, w: 9999, h: 9999 }, 1440, 900);
  assert.equal(clamped.w, 1422);
  assert.equal(clamped.h, 882);
  assert.equal(clamped.x, 9);
  assert.equal(clamped.y, 9);

  const bottomOut = clampDshWindowGeometry({ x: 711, y: 543, w: 720, h: 820 }, 1440, 900);
  assert.equal(bottomOut.y, 71);
  assert.equal(bottomOut.y + bottomOut.h, 891);

  const small = clampDshWindowGeometry({ x: -100, y: -50, w: 0, h: -20 }, 390, 640);
  assert.equal(small.w, 360);
  assert.equal(small.h, 320);
  assert.equal(small.x, 9);
  assert.equal(small.y, 9);

  const maxKept = parseDshWindowGeometry('{"x":100,"y":100,"w":600,"h":500,"max":true}', 1440, 900);
  assert.equal(maxKept.max, true);
});

test("resolveDshPageLabel 按快照→导航→路径顺序并过滤空白", () => {
  assert.equal(resolveDshPageLabel({ snapshotPage: "  系统设置  ", navLabel: "导航", pathname: "/system" }), "系统设置");
  assert.equal(resolveDshPageLabel({ snapshotPage: "   ", navLabel: "VPS 与节点", pathname: "/gates" }), "VPS 与节点");
  assert.equal(resolveDshPageLabel({ snapshotPage: null, navLabel: "", pathname: "/unknown-path" }), "/unknown-path");
  assert.equal(resolveDshPageLabel({ snapshotPage: "", navLabel: " ", pathname: "  " }), null);
  assert.equal(resolveDshPageLabel({}), null);
});

import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (
      (specifier.startsWith("./") || specifier.startsWith("../")) &&
      !/\.[a-z0-9]+$/i.test(specifier) &&
      context.parentURL?.startsWith("file:")
    ) {
      const parentDir = path.dirname(fileURLToPath(context.parentURL));
      for (const ext of [".ts", ".tsx", "/index.ts", "/index.tsx"]) {
        const candidate = path.join(parentDir, specifier + ext);
        if (fs.existsSync(candidate)) {
          return { url: pathToFileURL(candidate).href, shortCircuit: true };
        }
      }
    }
    return nextResolve(specifier, context);
  },
});

const linkmap = await import("../src/lib/linkmap.ts");

test("关系视图数据流三态与历史窗口文案统一且明确限定来源", () => {
  assert.equal(typeof linkmap.linkMapStreamStatusText, "function");
  assert.equal(typeof linkmap.resolveLinkMapStreamState, "function");
  assert.equal(linkmap.linkMapStreamStatusText("live", "connecting"), "关系视图数据流连接中");
  assert.equal(linkmap.linkMapStreamStatusText("live", "live"), "关系视图数据流正常");
  assert.equal(linkmap.linkMapStreamStatusText("live", "reconnecting"), "关系视图数据流重连中");
  assert.equal(linkmap.linkMapStreamStatusText("live", "disconnected"), "关系视图数据流中断");
  assert.equal(linkmap.linkMapStreamStatusText("1h", "disconnected"), "关系视图当前为历史窗口，未开启实时数据流");
  assert.equal(linkmap.linkMapStreamStatusText("24h", "connecting"), "关系视图当前为历史窗口，未开启实时数据流");
  assert.equal(linkmap.LINKMAP_STREAM_DISCONNECTED, "关系视图数据流中断");
});

test("LiveStore 状态机区分连接中、重连中（保留数据）、中断与正常，liveReasonText 共用同一判定", () => {
  const store = new linkmap.LiveStore();
  // 初始尚未收到 hello：连接中
  assert.equal(linkmap.resolveLinkMapStreamState(store), "connecting");
  assert.equal(linkmap.liveReasonText(store, 1, true), "关系视图数据流连接中");

  // 收到 hello 并写入数据
  store.connected = true;
  store.ingest(
    {
      gate: 1,
      at: Date.now(),
      paths: { "p:1": { up: 10, down: 20 } },
      exits: { "e:1": { up: 10, down: 20 } },
    },
    ["p:1"],
    ["e:1"],
  );
  assert.equal(linkmap.resolveLinkMapStreamState(store), "live");
  assert.equal(linkmap.liveReasonText(store, 1, false), "VPS 离线");

  // 2 分钟正常轮换触发 CONNECTING：显示重连中且保留已有数据
  assert.equal(typeof store.setStreamState, "function");
  store.setStreamState("reconnecting");
  assert.equal(store.connected, false);
  assert.equal(linkmap.resolveLinkMapStreamState(store), "reconnecting");
  assert.equal(linkmap.liveReasonText(store, 1, true), "关系视图数据流重连中");
  assert.equal(store.paths.has("p:1"), true, "重连中应保留已有路径数据");

  // CLOSED / 重连失败：中断
  store.setStreamState("disconnected");
  assert.equal(linkmap.resolveLinkMapStreamState(store), "disconnected");
  assert.equal(linkmap.liveReasonText(store, 1, true), "关系视图数据流中断");

  // 超过 35 秒未收到消息也判为中断
  store.connected = true;
  store.heardAt = Date.now() - 40_000;
  assert.equal(store.connected, false);
  assert.equal(linkmap.resolveLinkMapStreamState(store), "disconnected");
  assert.equal(linkmap.liveReasonText(store, 1, true), "关系视图数据流中断");
});

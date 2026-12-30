import test from "node:test";
import assert from "node:assert/strict";
import {
  findNodes,
  parseHtmlNodes,
  registerConsoleTsLoader,
  textOf,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const React = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");
const { GeoDataAlert } = await import("../src/components/geo-data-status.tsx");

const SECRET_MANIFEST_ERR = "fetch https://internal.example/geo/manifest.json failed: /var/lib/weir/geoip 502";
const SECRET_DB_ERR = "open /srv/weir/dbip-city-lite.mmdb: permission denied";

test("GeoDataAlert: admin=false 时不泄露 manifest_error 与 error 原文、无刷新按钮，只显示通用说明与未知状态", () => {
  const html = renderToStaticMarkup(
    React.createElement(GeoDataAlert, {
      geo: {
        ready: false,
        manifest_ready: false,
        error: SECRET_DB_ERR,
        manifest_error: SECRET_MANIFEST_ERR,
      },
      admin: false,
      isDemo: false,
      refreshing: false,
      onRefresh: () => {},
    }),
  );
  const root = parseHtmlNodes(html);
  const fullText = textOf(root);
  const buttons = findNodes(root, (n) => n.tag === "button");

  assert.doesNotMatch(fullText, /internal\.example/, "普通用户不得看到 manifest_error 里的地址");
  assert.doesNotMatch(fullText, /\/var\/lib\/weir\/geoip/, "普通用户不得看到 manifest_error 里的路径");
  assert.doesNotMatch(fullText, /\/srv\/weir\/dbip-city-lite\.mmdb/, "普通用户不得看到 geo.error 里的路径");
  assert.doesNotMatch(fullText, /permission denied/, "普通用户不得看到 geo.error 原文");
  assert.match(fullText, /国家数据暂不可用/, "普通用户应看到通用说明");
  assert.match(fullText, /未知/, "普通用户应看到未知状态");
  assert.equal(buttons.length, 0, "普通用户不得看到刷新按钮");
});

test("GeoDataAlert: admin=false 且仅 manifest_ready=false 时同样不泄露 manifest_error 原文", () => {
  const html = renderToStaticMarkup(
    React.createElement(GeoDataAlert, {
      geo: {
        ready: true,
        manifest_ready: false,
        manifest_error: SECRET_MANIFEST_ERR,
      },
      admin: false,
      isDemo: false,
      refreshing: false,
      onRefresh: () => {},
    }),
  );
  const fullText = textOf(parseHtmlNodes(html));
  assert.doesNotMatch(fullText, /internal\.example/);
  assert.doesNotMatch(fullText, /502/);
  assert.match(fullText, /国家数据暂不可用/);
  assert.match(fullText, /未知/);
});

test("GeoDataAlert: admin=false 且数据双就绪时不渲染告警；数据缺失时显示通用说明与未知且无按钮", () => {
  const readyHtml = renderToStaticMarkup(
    React.createElement(GeoDataAlert, {
      geo: { ready: true, manifest_ready: true },
      admin: false,
      isDemo: false,
      refreshing: false,
      onRefresh: () => {},
    }),
  );
  assert.equal(readyHtml, "");

  const missingHtml = renderToStaticMarkup(
    React.createElement(GeoDataAlert, {
      geo: undefined,
      admin: false,
      isDemo: false,
      refreshing: false,
      onRefresh: () => {},
    }),
  );
  const root = parseHtmlNodes(missingHtml);
  const fullText = textOf(root);
  assert.match(fullText, /国家数据暂不可用/);
  assert.match(fullText, /未知/);
  assert.equal(findNodes(root, (n) => n.tag === "button").length, 0);
});

test("GeoDataAlert: admin=true（非 demo）时保留 manifest_error 与 error 原文及刷新按钮", () => {
  const html = renderToStaticMarkup(
    React.createElement(GeoDataAlert, {
      geo: {
        ready: false,
        manifest_ready: false,
        error: SECRET_DB_ERR,
        manifest_error: SECRET_MANIFEST_ERR,
      },
      admin: true,
      isDemo: false,
      refreshing: false,
      onRefresh: () => {},
    }),
  );
  const root = parseHtmlNodes(html);
  const fullText = textOf(root);
  const buttons = findNodes(root, (n) => n.tag === "button");

  assert.ok(fullText.includes(SECRET_DB_ERR), "管理员应看到 geo.error 原文");
  assert.ok(fullText.includes(SECRET_MANIFEST_ERR), "管理员应看到 manifest_error 原文");
  assert.ok(
    buttons.some((b) => textOf(b).includes("刷新国家数据")),
    "管理员（非 demo）应看到「刷新国家数据」按钮",
  );
});

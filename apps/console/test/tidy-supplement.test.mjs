import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(here, "..");
const repoRoot = path.resolve(consoleRoot, "../..");

test("补充1：/login 登录成功后跳回默认首页，原业务路径保持原地返回", () => {
  const appSrc = fs.readFileSync(path.join(consoleRoot, "src/app.tsx"), "utf8");
  assert.equal(
    appSrc.includes('path="/login"'),
    true,
    "app.tsx 缺少 /login 登录后重定向路由，登录成功会落入 404",
  );
  assert.equal(
    appSrc.includes("matchPageForRole"),
    true,
    "app.tsx 仍应保留按角色匹配的预加载逻辑",
  );
});

test("补充3：/proxy 订阅预览复用 SUBSCRIPTION_TARGETS 且与后端 SubscriptionFormats 一致", async () => {
  const { SUBSCRIPTION_TARGETS } = await import("../src/lib/distribution-view.ts");
  const contractsSrc = fs.readFileSync(path.join(repoRoot, "packages/contracts/subscription.go"), "utf8");
  const m = contractsSrc.match(/var\s+SubscriptionFormats\s*=\s*\[\]string\{([^}]+)\}/);
  assert.ok(m, "未找到 packages/contracts/subscription.go 中的 SubscriptionFormats");
  const backendFormats = [...m[1].matchAll(/"([^"]+)"/g)].map((x) => x[1]).sort();
  const frontendFormats = SUBSCRIPTION_TARGETS.map(([key]) => key).sort();
  assert.deepEqual(frontendFormats, backendFormats, "SUBSCRIPTION_TARGETS 必须与后端 SubscriptionFormats 完全一致");

  const proxySrc = fs.readFileSync(path.join(consoleRoot, "src/components/proxy-preview.tsx"), "utf8");
  assert.equal(
    proxySrc.includes("options={SUBSCRIPTION_TARGETS}"),
    true,
    "/proxy 订阅预览 Segmented 应复用 SUBSCRIPTION_TARGETS，不再手写 5 项清单",
  );
});

test("补充4：管理员 /users 本月流量列复用 traffic-state.ts 口径，零额度显示「待分配额度」", () => {
  const usersSrc = fs.readFileSync(path.join(consoleRoot, "src/pages/users.tsx"), "utf8");
  assert.equal(
    usersSrc.includes("isTrafficIdle("),
    true,
    "users.tsx 应复用 lib/traffic-state.ts 的 isTrafficIdle 处理零额度用户",
  );
  assert.equal(
    usersSrc.includes("trafficWidgetValueText("),
    true,
    "users.tsx 本月流量列应复用 lib/traffic-state.ts 的 trafficWidgetValueText",
  );
});

test("补充5：vite.config.ts 开发代理对浏览器请求 /sub/<token> 走 SPA，订阅客户端仍代理到后端", () => {
  const viteSrc = fs.readFileSync(path.join(consoleRoot, "vite.config.ts"), "utf8");
  assert.equal(
    viteSrc.includes("bypass(") || viteSrc.includes("bypass:"),
    true,
    "vite.config.ts 的 /sub/ 代理缺少 bypass，浏览器打开会拿到内嵌生产 HTML 白屏",
  );
  assert.equal(
    viteSrc.includes("text/html"),
    true,
    "vite.config.ts 的 /sub/ 代理 bypass 应检测 Accept: text/html",
  );
});

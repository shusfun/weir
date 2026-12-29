import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  SCENARIO_AI_GROUP_NAME,
  buildScenarioApplyPayload,
  isSelectorGroup,
  planToDraft,
} from "../src/lib/scenario.ts";

const testDir = dirname(fileURLToPath(import.meta.url));
const consoleRoot = resolve(testDir, "..");

test("planToDraft 缺省或非布尔 include_cloudflare_challenge 一律为 true，显式 false 保留", () => {
  assert.equal(planToDraft({}).includeCloudflareChallenge, true);
  assert.equal(planToDraft(undefined).includeCloudflareChallenge, true);
  assert.equal(planToDraft(null).includeCloudflareChallenge, true);
  assert.equal(
    planToDraft({ include_cloudflare_challenge: "yes" }).includeCloudflareChallenge,
    true,
  );
  assert.equal(
    planToDraft({ include_cloudflare_challenge: 0 }).includeCloudflareChallenge,
    true,
  );
  assert.equal(
    planToDraft({ include_cloudflare_challenge: false }).includeCloudflareChallenge,
    false,
  );
  assert.equal(
    planToDraft({ include_cloudflare_challenge: true }).includeCloudflareChallenge,
    true,
  );
});

test("buildScenarioApplyPayload 输出始终包含布尔 include_cloudflare_challenge", () => {
  const withTrue = buildScenarioApplyPayload({
    aiExitId: 1,
    aiEntryGateIds: [2],
    dailyGateIds: [3],
    directDomainsText: "example.com",
    directBypass: true,
    includeCloudflareChallenge: true,
  });
  assert.equal(typeof withTrue.payload.include_cloudflare_challenge, "boolean");
  assert.equal(withTrue.payload.include_cloudflare_challenge, true);

  const withFalse = buildScenarioApplyPayload({
    aiExitId: null,
    aiEntryGateIds: [],
    dailyGateIds: [],
    directDomainsText: "",
    directBypass: false,
    includeCloudflareChallenge: false,
  });
  assert.equal(typeof withFalse.payload.include_cloudflare_challenge, "boolean");
  assert.equal(withFalse.payload.include_cloudflare_challenge, false);

  const withMissing = buildScenarioApplyPayload({
    aiExitId: null,
    aiEntryGateIds: [],
    dailyGateIds: [],
    directDomainsText: "",
    directBypass: false,
  });
  assert.equal(typeof withMissing.payload.include_cloudflare_challenge, "boolean");
  assert.equal(withMissing.payload.include_cloudflare_challenge, true);
});

test("SCENARIO_AI_GROUP_NAME 为标准分组名 AI 专线", () => {
  assert.equal(SCENARIO_AI_GROUP_NAME, "AI 专线");
});

test("isSelectorGroup 仅在 selector 为对象且 exit_ids 为全正整数非空数组时返回 true", () => {
  assert.equal(isSelectorGroup({ selector: { exit_ids: [3] } }), true);
  assert.equal(isSelectorGroup({ selector: { exit_ids: [17, 18] } }), true);
  assert.equal(isSelectorGroup(null), false);
  assert.equal(isSelectorGroup(undefined), false);
  assert.equal(isSelectorGroup({}), false);
  assert.equal(isSelectorGroup({ selector: null }), false);
  assert.equal(isSelectorGroup({ selector: undefined }), false);
  assert.equal(isSelectorGroup({ selector: {} }), false);
  assert.equal(isSelectorGroup({ selector: { exit_id: 3 } }), false);
  assert.equal(isSelectorGroup({ selector: { exit_ids: [] } }), false);
  assert.equal(isSelectorGroup({ selector: { exit_ids: [0] } }), false);
  assert.equal(isSelectorGroup({ selector: { exit_ids: [17, 0] } }), false);
  assert.equal(isSelectorGroup({ selector: { exit_ids: [-2] } }), false);
  assert.equal(isSelectorGroup({ selector: { exit_ids: [1.5] } }), false);
  assert.equal(isSelectorGroup({ selector: { exit_ids: ["3"] } }), false);
  assert.equal(isSelectorGroup({ selector: { exit_ids: [17, "18"] } }), false);
  assert.equal(isSelectorGroup({ selector: { exit_ids: 3 } }), false);
  assert.equal(isSelectorGroup({ selector: [] }), false);
  assert.equal(isSelectorGroup({ exit_ids: [3] }), false);
  assert.equal(isSelectorGroup({ exit_id: 3 }), false);
});

test("负向断言：场景与分组源码不含已退役旧分组名", () => {
  const files = [
    "src/components/scenario-apply-dialog.tsx",
    "src/components/scenario-advisor.tsx",
    "src/components/proxy-groups.tsx",
    "src/components/proxy-group-dialog.tsx",
    "src/lib/scenario.ts",
  ];
  const forbidden = ["高速直连", "AI 极速"];
  for (const rel of files) {
    const content = readFileSync(resolve(consoleRoot, rel), "utf8");
    for (const term of forbidden) {
      assert.equal(
        content.includes(term),
        false,
        `${rel} 不应包含已退役分组名「${term}」`,
      );
    }
  }
});

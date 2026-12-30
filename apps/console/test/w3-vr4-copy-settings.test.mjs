import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  createConsoleRenderer,
  findNodes,
  parseHtmlNodes,
  registerConsoleTsLoader,
  textOf,
} from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");

function walkSourceFiles(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) walkSourceFiles(full, out);
    else if (/\.(?:ts|tsx)$/.test(entry.name) && !entry.name.endsWith(".d.ts")) out.push(full);
  }
  return out;
}

test("D-09: apps/console/src 全量零残留「核对对」（排除正常词「核对对应」）", () => {
  const srcRoot = path.join(consoleDir, "src");
  const hits = [];
  for (const file of walkSourceFiles(srcRoot)) {
    const rel = path.relative(consoleDir, file).replace(/\\/g, "/");
    const lines = fs.readFileSync(file, "utf8").split(/\r?\n/);
    for (let i = 0; i < lines.length; i += 1) {
      const stripped = lines[i].replaceAll("核对对应", "");
      if (stripped.includes("核对对")) {
        hits.push(`${rel}:${i + 1}: ${lines[i].trim()}`);
      }
    }
  }
  assert.deepEqual(hits, [], `发现残留错字「核对对」：\n${hits.join("\n")}`);

  const customRulesSrc = fs.readFileSync(
    path.join(srcRoot, "components/custom-rules-state.ts"),
    "utf8",
  );
  assert.equal(/[\p{Script=Han}」]\?/u.test(customRulesSrc), false, "中文标题或文案不得使用半角问号");
  assert.match(customRulesSrc, /请核对订阅与内核的影响后再确认保存。/);
  assert.match(customRulesSrc, /请核对订阅与内核的影响后再确认删除。/);
});

test("D-06/D-08: 禁用态弱化由 packages/ui 原件统一提供，Telegram 开关缩短标题并说明置灰原因", async () => {
  const React = await import("react");
  const { renderToStaticMarkup } = await import("react-dom/server");
  const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
  const { MemoryRouter } = await import("react-router-dom");
  const { ToastProvider, ConfirmProvider, TooltipProvider } = await import("@weir/ui");
  const { NotifyCard } = await import("../src/components/system-settings.tsx");

  const render = createConsoleRenderer({
    React,
    renderToStaticMarkup,
    QueryClient,
    QueryClientProvider,
    MemoryRouter,
    ToastProvider,
    ConfirmProvider,
    TooltipProvider,
  });

  const html = render(React.createElement(NotifyCard), (client) => {
    client.setQueryData(["notify-settings"], {
      enabled: false,
      bot_token: "",
      token_set: false,
      chat_id: "",
      api_base: "https://api.telegram.org",
      interactive_enabled: false,
      admin_tg_user_ids: [],
      daily_brief: { enabled: false, time: "09:00" },
    });
  });

  const root = parseHtmlNodes(html);
  const switches = findNodes(root, (el) => el.attrs["data-slot"] === "choice-field");

  const quickSwitch = switches.find((el) => textOf(el).includes("快捷操作按钮"));
  assert.ok(quickSwitch, "应渲染快捷操作按钮开关");
  const quickLabel = findNodes(quickSwitch, (el) => (el.attrs.id || "").endsWith("-label"))[0];
  assert.ok(quickLabel);
  assert.equal(textOf(quickLabel).trim(), "Telegram 快捷操作按钮");
  assert.equal(textOf(quickLabel).includes("出站长轮询"), false, "括号说明应移入 description");
  assert.match(quickLabel.attrs.class || "", /text-\[var\(--weir-disabled-ink\)\]/, "禁用态开关标题应由 ChoiceRow 统一弱化到 --weir-disabled-ink");

  const quickDesc = findNodes(quickSwitch, (el) => (el.attrs.id || "").endsWith("-description"))[0];
  assert.ok(quickDesc, "快捷操作按钮置灰时应有 description");
  assert.match(textOf(quickDesc), /先开启.*Telegram 通知/, "置灰时 description 应写明原因");
  assert.match(textOf(quickDesc), /出站长轮询/, "出站长轮询说明应保留在 description 中");

  const briefSwitch = switches.find((el) => textOf(el).includes("每日简报"));
  assert.ok(briefSwitch, "应渲染每日简报开关");
  const briefLabel = findNodes(briefSwitch, (el) => (el.attrs.id || "").endsWith("-label"))[0];
  assert.ok(briefLabel);
  assert.match(briefLabel.attrs.class || "", /text-\[var\(--weir-disabled-ink\)\]/, "禁用态每日简报开关标题应由 ChoiceRow 统一弱化到 --weir-disabled-ink");

  const apiBaseInput = findNodes(
    root,
    (el) => el.tag === "input" && el.attrs.value === "https://api.telegram.org",
  )[0];
  assert.ok(apiBaseInput, "应渲染接口地址输入框");
  assert.match(
    apiBaseInput.attrs.class || "",
    /disabled:text-\[var\(--weir-ink-3\)\]/,
    "禁用态输入框应由 Input 原件弱化文字色",
  );

  // 确保 system-settings.tsx 已移除局部弱化补丁，由 packages/ui 原件统一处理
  const settingsSrc = fs.readFileSync(
    path.join(consoleDir, "src/components/system-settings.tsx"),
    "utf8",
  );
  assert.equal(settingsSrc.includes("mutedLabel"), false, "应删除 system-settings.tsx 中的局部 mutedLabel");
  assert.equal(
    settingsSrc.includes("disabled:text-[var(--weir-ink-3)]"),
    false,
    "应删除 system-settings.tsx 中的局部 disabled:text-[var(--weir-ink-3)]",
  );
});

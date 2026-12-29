import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { stripTypeScriptTypes } from "node:module";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(here, "..");
const readConsole = (rel) => fs.readFileSync(path.join(consoleRoot, rel), "utf8");

function loadExportedPureFn(source, fnName, deps = {}) {
  const start = source.indexOf(`export function ${fnName}(`);
  assert.ok(start >= 0, `缺少导出函数 ${fnName}`);
  let braceDepth = 0;
  let startedBody = false;
  let end = -1;
  let parenDepth = 0;
  let paramsEndIdx = -1;
  let typeBraceDepth = 0;
  let i = source.indexOf("(", start);
  for (; i < source.length; i++) {
    const ch = source[i];
    if (!startedBody) {
      if (paramsEndIdx < 0) {
        if (ch === "(") parenDepth++;
        else if (ch === ")") {
          parenDepth--;
          if (parenDepth === 0) paramsEndIdx = i;
        }
        continue;
      }
      if (ch === "{") {
        if (typeBraceDepth > 0) {
          typeBraceDepth++;
          continue;
        }
        const between = source.slice(paramsEndIdx + 1, i).trim();
        if (between === ":") {
          typeBraceDepth = 1;
          continue;
        }
        startedBody = true;
        braceDepth = 1;
      } else if (ch === "}" && typeBraceDepth > 0) {
        typeBraceDepth--;
      }
    } else {
      if (ch === "{") braceDepth++;
      else if (ch === "}") {
        braceDepth--;
        if (braceDepth === 0) {
          end = i + 1;
          break;
        }
      }
    }
  }
  assert.ok(end > start, `未能完整解析函数 ${fnName}`);
  const snippet = source.slice(start, end).replace(/^export\s+/, "");
  const js = stripTypeScriptTypes(snippet);
  const depNames = Object.keys(deps);
  const depValues = Object.values(deps);
  return new Function(...depNames, `${js}\nreturn ${fnName};`)(...depValues);
}

function loadExportedConst(source, constName) {
  const marker = `export const ${constName} =`;
  const start = source.indexOf(marker);
  assert.ok(start >= 0, `缺少导出常量 ${constName}`);
  const end = source.indexOf(";", start);
  assert.ok(end > start, `未能定位常量 ${constName} 结束分号`);
  const snippet = source.slice(start, end + 1).replace(/^export\s+/, "");
  const js = stripTypeScriptTypes(snippet);
  return new Function(`${js}\nreturn ${constName};`)();
}

function stripComments(src) {
  return src.replace(/\/\*[\s\S]*?\*\/|\/\/[^\n]*/g, "");
}

test("第 1 条：WAF 未装时已开启橙云仍可关闭，未开启时禁用", () => {
  const src = readConsole("src/components/cloudflare-center-access.tsx");
  const isMainProxySwitchDisabled = loadExportedPureFn(src, "isMainProxySwitchDisabled");
  const isTestProxySwitchDisabled = loadExportedPureFn(src, "isTestProxySwitchDisabled");

  // 主域名：WAF 未装、已开启 -> 关闭可点
  assert.equal(
    isMainProxySwitchDisabled({ busy: false, hasHostname: true, wafInstalled: false, proxied: true }),
    false,
  );
  // 主域名：WAF 未装、未开启 -> 开启禁用
  assert.equal(
    isMainProxySwitchDisabled({ busy: false, hasHostname: true, wafInstalled: false, proxied: false }),
    true,
  );
  // 主域名：WAF 已装、未开启 -> 开启可点
  assert.equal(
    isMainProxySwitchDisabled({ busy: false, hasHostname: true, wafInstalled: true, proxied: false }),
    false,
  );
  // 主域名：忙碌或无域名 -> 始终禁用
  assert.equal(
    isMainProxySwitchDisabled({ busy: true, hasHostname: true, wafInstalled: true, proxied: true }),
    true,
  );
  assert.equal(
    isMainProxySwitchDisabled({ busy: false, hasHostname: false, wafInstalled: true, proxied: true }),
    true,
  );

  // 测试子域名：已开启时即使存在未保存修改或空保存值也可关闭
  assert.equal(
    isTestProxySwitchDisabled({ busy: false, testDirty: true, hasSavedHost: false, proxied: true }),
    false,
  );
  // 测试子域名：未开启时存在脏值或未保存主机名则禁用
  assert.equal(
    isTestProxySwitchDisabled({ busy: false, testDirty: true, hasSavedHost: true, proxied: false }),
    true,
  );
  assert.equal(
    isTestProxySwitchDisabled({ busy: false, testDirty: false, hasSavedHost: false, proxied: false }),
    true,
  );
  assert.equal(
    isTestProxySwitchDisabled({ busy: false, testDirty: false, hasSavedHost: true, proxied: false }),
    false,
  );

  // 确保 JSX 开关实际绑定了这两个函数
  assert.match(src, /isMainProxySwitchDisabled\s*\(/);
  assert.match(src, /isTestProxySwitchDisabled\s*\(/);
});

test("第 2 条：切换失败与已回滚的 Badge 只显示短状态词，错误原文独立返回并换行显示", () => {
  const src = readConsole("src/components/gate-origin.tsx");
  const gateOriginStateMeta = loadExportedPureFn(src, "gateOriginStateMeta", {
    maskSensitiveText: (s) => s,
  });

  const longErr = "dial tcp 203.0.113.10:443: i/o timeout while verifying https://gate.example.com/healthz";
  const failed = gateOriginStateMeta({ state: "switch_failed", error: longErr });
  assert.equal(failed.label, "切换失败");
  assert.equal(failed.error, longErr);
  assert.equal(failed.tone, "bad");

  const rolled = gateOriginStateMeta({ state: "rolled_back", error: longErr });
  assert.equal(rolled.label, "已回滚");
  assert.equal(rolled.error, longErr);
  assert.equal(rolled.tone, "bad");

  const emptyErr = gateOriginStateMeta({ state: "switch_failed", error: "   " });
  assert.equal(emptyErr.label, "切换失败");
  assert.equal(emptyErr.error, undefined);

  // Badge 内仅渲染 meta.label；meta.error 单独渲染在可换行小字中
  assert.match(src, /\{meta\.error\s*&&\s*\(/);
  assert.match(src, /overflow-wrap:anywhere|break-all|break-words/);
  assert.match(src, /whitespace-normal/);
});

test("第 3 条：CF configured 四字段对齐后端，且 CF 未配置时仍渲染 VPS 地址区块", () => {
  const src = readConsole("src/components/cloudflare-settings.tsx");
  const accessSrc = readConsole("src/components/cloudflare-center-access.tsx");
  const isCloudflareCenterConfigured = loadExportedPureFn(src, "isCloudflareCenterConfigured");

  assert.equal(
    isCloudflareCenterConfigured({ enabled: true, token_set: true, zone_id: "z1", zone_name: "example.com" }),
    true,
  );
  // 缺任一字段均为 false
  assert.equal(
    isCloudflareCenterConfigured({ enabled: false, token_set: true, zone_id: "z1", zone_name: "example.com" }),
    false,
  );
  assert.equal(
    isCloudflareCenterConfigured({ enabled: true, token_set: false, zone_id: "z1", zone_name: "example.com" }),
    false,
  );
  assert.equal(
    isCloudflareCenterConfigured({ enabled: true, token_set: true, zone_id: "", zone_name: "example.com" }),
    false,
  );
  assert.equal(
    isCloudflareCenterConfigured({ enabled: true, token_set: true, zone_id: "z1", zone_name: "" }),
    false,
  );
  assert.equal(isCloudflareCenterConfigured(null), false);

  // GateOriginSection 在 CloudflareSettingsCard 中与 {configured && <CloudflareCenterAccess />} 平级，不被 configured  gating
  const cardStart = src.indexOf("export function CloudflareSettingsCard(");
  const cardEnd = src.indexOf("function CloudflareSettingsForm(", cardStart);
  assert.ok(cardStart >= 0 && cardEnd > cardStart);
  const cardBody = src.slice(cardStart, cardEnd);
  assert.match(cardBody, /\{configured && <CloudflareCenterAccess \/>\}/);
  assert.match(cardBody, /^\s*<GateOriginSection \/>\s*$/m);
  assert.doesNotMatch(accessSrc, /<GateOriginSection\b/);
});

test("第 4 条：测试子域名字段错误映射到 test_hostname，非字段错误放在按钮后", () => {
  const src = readConsole("src/components/cloudflare-center-access.tsx");
  const fields = loadExportedConst(src, "TEST_HOSTNAME_ERROR_FIELDS");

  assert.deepEqual(fields, {
    invalid_test_hostname: "test_hostname",
    cf_host_out_of_zone: "test_hostname",
    cf_test_record_active: "test_hostname",
  });
  assert.match(src, /fields:\s*TEST_HOSTNAME_ERROR_FIELDS/);

  // saveTest 的非字段错误应紧跟在 <Form> 的按钮组之后显示
  const formMatch = src.match(/<Form\b[\s\S]*?busy=\{saveTest\.busy\}[\s\S]*?<\/Form>/);
  assert.ok(formMatch, "未找到绑定 saveTest.busy 的 <Form>");
  const formBody = formMatch[0];
  assert.match(formBody, /\{saveTest\.error\s*&&/, "saveTest 的非字段错误必须渲染在表单按钮之后");
  const actionEnd = formBody.indexOf("</ActionGroup>");
  const errPos = formBody.search(/\{saveTest\.error\s*&&/);
  assert.ok(errPos > actionEnd, "saveTest.error 应位于 </ActionGroup> 之后");
});

test("第 5 条：写入失败后也会 invalidateQueries([\"cloudflare-center-access\"])", () => {
  const src = readConsole("src/components/cloudflare-center-access.tsx");
  const helperStart = src.indexOf("const invalidateAccess =");
  const helperEnd = src.indexOf("const saveTest =", helperStart);
  assert.ok(helperStart >= 0 && helperEnd > helperStart, "未找到 invalidateAccess 辅助函数");
  assert.match(
    src.slice(helperStart, helperEnd),
    /invalidateQueries\(\{\s*queryKey:\s*\["cloudflare-center-access"\]\s*\}\)/,
  );

  const saveStart = src.indexOf("const saveTest =");
  const fnStart = src.indexOf("const runAccessAction =", saveStart);
  const fnEnd = src.indexOf("const handleCheck =", fnStart);
  assert.ok(saveStart >= 0 && fnStart > saveStart && fnEnd > fnStart);
  const saveBody = src.slice(saveStart, fnStart);
  assert.match(saveBody, /onError:\s*\([\s\S]*?invalidateAccess\(\)/, "saveTest 失败后也应使查询失效");

  const body = src.slice(fnStart, fnEnd);
  const catchIdx = body.indexOf("catch (err)");
  assert.ok(catchIdx >= 0);
  const catchBody = body.slice(catchIdx);
  assert.match(catchBody, /invalidateAccess\(\)/, "runAccessAction 失败后应使查询失效");
});

test("第 6 条：sslModeMeta 移除死字段 isUnknown，放行 full 与 strict 且文案对齐后端", () => {
  const src = readConsole("src/components/cloudflare-center-access.tsx");
  assert.doesNotMatch(src, /\bisUnknown\b/);
  const sslModeMeta = loadExportedPureFn(src, "sslModeMeta");

  assert.deepEqual(sslModeMeta("full"), { label: "full", isInsecure: false });
  assert.deepEqual(sslModeMeta("strict"), { label: "strict", isInsecure: false });
  assert.deepEqual(sslModeMeta("flexible"), { label: "flexible", isInsecure: true });
  assert.deepEqual(sslModeMeta("off"), { label: "off", isInsecure: true });
  assert.deepEqual(sslModeMeta("partial"), { label: "partial", isInsecure: true });
  assert.deepEqual(sslModeMeta("unknown"), { label: "未知", isInsecure: false });
  assert.deepEqual(sslModeMeta(""), { label: "未知", isInsecure: false });

  assert.doesNotMatch(src, /需改为 Full \(strict\)/);
  assert.match(src, /Full.*Full \(strict\)/);
});

test("第 7 条：本单涉及文件面向用户的文字统一使用「VPS」而非「Gate」", () => {
  for (const rel of [
    "src/components/cloudflare-center-access.tsx",
    "src/components/gate-origin.tsx",
    "src/components/cloudflare-settings.tsx",
  ]) {
    const code = stripComments(readConsole(rel));
    // 提取中英文混合字符串字面量与 JSX 文本中的 "Gate"（排除 URL、类型/标识符如 gate_origin / GateOrigin）
    const matches = code.match(/(?<=["'`>][^"'`<]{0,80})(?<![A-Za-z0-9_/.])Gate(?![A-Za-z0-9_])/g) ?? [];
    assert.deepEqual(matches, [], `${rel} 中仍存在面向用户的 "Gate" 文案：${matches.join(", ")}`);
  }
});

test("第 8 条：gates.tsx 的 VPS 地址列展示 gateOrigin.error 且缺失时不渲染两个「未知」", () => {
  const src = readConsole("src/pages/gates.tsx");
  const start = src.indexOf("const originInfo = isAdmin ? gateOriginMap.get");
  const end = src.indexOf("const { urgent: urgentTags", start);
  assert.ok(start >= 0 && end > start);
  const calcBlock = src.slice(start, end);

  assert.match(calcBlock, /gateOrigin\.error/, "VPS 地址列必须读取 gateOrigin.error，不能吞掉错误");
  assert.match(calcBlock, /originInfo\s*&&\s*originInfo\.state/, "仅在 originInfo 存在时才生成状态 Badge，避免渲染两个「未知」");

  const renderStart = src.indexOf("<span className=\"shrink-0\">连接地址</span>");
  const renderEnd = src.indexOf("metric={memPct}", renderStart);
  assert.ok(renderStart >= 0 && renderEnd > renderStart);
  const renderBlock = src.slice(renderStart, renderEnd);
  assert.match(renderBlock, /originErrorText/, "读不到 VPS 地址时应在悬停或小字中展示错误原因");
});

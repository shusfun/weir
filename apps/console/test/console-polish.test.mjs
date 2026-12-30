import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { stripTypeScriptTypes } from "node:module";
import { fileURLToPath } from "node:url";
import { contextGuide } from "../src/lib/guide-catalog.ts";

const here = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(here, "..");

const readConsole = (rel) => fs.readFileSync(path.join(consoleRoot, rel), "utf8");

/**
 * 从 .tsx 源码中抽出单个导出纯函数的源码并去除 TS 类型，在隔离函数体内实测运行时行为。
 * 这样无需改动业务目录结构或引入额外打包工具即可直接测试导出的纯辅助函数。
 */
function loadExportedPureFn(source, fnName, deps = {}) {
  const start = source.indexOf(`export function ${fnName}(`);
  assert.ok(start >= 0, `缺少导出纯函数 ${fnName}`);
  let braceDepth = 0;
  let startedBody = false;
  let end = -1;
  // 先跳过参数列表与可选返回类型注解（返回类型本身可能含对象字面量 '{ ... }'）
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

test("kernels.tsx: describeReleaseLoadState 区分加载/空/失败/就绪且防御 null/undefined", () => {
  const kernelsSrc = readConsole("src/pages/kernels.tsx");
  assert.equal(
    /q\.data\.releases\.(length|map)/.test(kernelsSrc),
    false,
    "ReleasesDialog 禁止直接访问 q.data.releases.*，防止 releases 为 null/undefined 时抛 TypeError",
  );
  assert.equal(
    /q\.data\.arches\.reduce/.test(kernelsSrc),
    false,
    "ReleasesDialog 禁止直接访问 q.data.arches.reduce，应使用安全兜底后的 arches",
  );

  const describeReleaseLoadState = loadExportedPureFn(kernelsSrc, "describeReleaseLoadState");

  // loading
  assert.deepEqual(describeReleaseLoadState({ isPending: true }), { kind: "loading" });

  // data 为 undefined / null / releases 为 null / 空数组 -> 温和空态
  for (const data of [undefined, null, {}, { releases: null }, { releases: undefined }, { releases: [] }]) {
    const state = describeReleaseLoadState({ isPending: false, error: null, data });
    assert.equal(state.kind, "empty");
    assert.equal(state.title, "暂无可用发布版本");
    assert.match(state.detail, /不影响已安装内核运行/);
  }

  // 上游失败（离线 / 502）-> 温和失败态 + 真实原因 + 可重试
  const errState = describeReleaseLoadState({
    isPending: false,
    error: new Error("upstream 502 bad gateway"),
    data: null,
  });
  assert.equal(errState.kind, "error");
  assert.equal(errState.title, "暂时无法获取发布版本");
  assert.match(errState.detail, /upstream 502 bad gateway/);
  assert.match(errState.detail, /不影响已安装内核运行/);
  assert.equal(errState.canRetry, true);

  // 空错误对象仍有可读中文原因
  const blankErrState = describeReleaseLoadState({
    isPending: false,
    error: new Error("   "),
  });
  assert.equal(blankErrState.kind, "error");
  assert.match(blankErrState.detail, /上游暂不可达/);

  // 正常发布列表，arches / recommended 缺失也不崩溃
  const readyState = describeReleaseLoadState({
    isPending: false,
    error: null,
    data: {
      releases: [{ version: "1.2.3", published_at: "2026-01-01", recommended: true, young: false }],
      arches: null,
      recommended: null,
    },
  });
  assert.equal(readyState.kind, "ready");
  assert.equal(readyState.releases.length, 1);
  assert.deepEqual(readyState.arches, []);
  assert.equal(readyState.recommended, null);

  // KernelUpgrade 与 UpdateAdvice 安全兜底 + 重试入口
  assert.match(kernelsSrc, /r\.data\?\.update\s*&&\s*r\.data\.recommended\?\.version/);
  assert.match(kernelsSrc, /暂时无法获取 \$\{name\} 推荐版本/);
  assert.match(kernelsSrc, /onClick=\{\(\) => void q\.refetch\(\)\}>重试<\/Button>/);
});

test("guide-catalog.ts: 补齐智能场景编排、一键网络调优与基准体检步骤，并匹配源码 data-tour", () => {
  const guideSrc = readConsole("src/lib/guide-catalog.ts");
  const gateOptimizeSrc = readConsole("src/components/gate-optimize.tsx");
  const scenarioAdvisorSrc = readConsole("src/components/scenario-advisor.tsx");

  // 锚点必须真实存在于对应组件源码中
  for (const anchor of ["gate-optimize", "gate-optimize-btn", "gate-benchmark"]) {
    assert.ok(
      gateOptimizeSrc.includes(`data-tour="${anchor}"`),
      `gate-optimize.tsx 缺少稳定锚点 data-tour="${anchor}"`,
    );
  }
  for (const anchor of ["scenario-advisor", "scenario-apply-btn"]) {
    assert.ok(
      scenarioAdvisorSrc.includes(`data-tour="${anchor}"`),
      `scenario-advisor.tsx 缺少稳定锚点 data-tour="${anchor}"`,
    );
  }

  // /proxy 互动教程
  const proxyGuide = contextGuide("/proxy", { page: "分组与分流" }, { id: "1", role: "admin" });
  assert.ok(proxyGuide, "未返回 /proxy 教程");
  assert.equal(proxyGuide.id, "page:/proxy");
  assert.equal(proxyGuide.version, 12, "page:/proxy 版本号应递增为 12");
  const scenarioStep = proxyGuide.steps.find((s) => s.target === '[data-tour="scenario-advisor"]');
  const applyStep = proxyGuide.steps.find((s) => s.target === '[data-tour="scenario-apply-btn"]');
  assert.ok(scenarioStep, "page:/proxy 缺少指向 scenario-advisor 的步骤");
  assert.ok(applyStep, "page:/proxy 缺少指向 scenario-apply-btn 的步骤");
  assert.match(scenarioStep.text, /AI 专线.*固定落地|大流量/);
  assert.match(applyStep.text, /预览.*应用/);

  // dialog:VPS 详情 互动教程
  const vpsDialogGuide = contextGuide("/gates", { dialog: { title: "VPS 详情" } }, { id: "1", role: "admin" });
  assert.ok(vpsDialogGuide, "未返回 VPS 详情弹窗教程");
  assert.equal(vpsDialogGuide.id, "dialog:VPS 详情");
  assert.equal(vpsDialogGuide.version, 5, "dialog:VPS 详情 版本号应递增为 5");
  assert.ok(
    vpsDialogGuide.steps.some((s) => s.target === '[data-tour="gate-optimize"]'),
    "dialog:VPS 详情 缺少指向 gate-optimize 的步骤",
  );
  assert.ok(
    vpsDialogGuide.steps.some((s) => s.target === '[data-tour="gate-benchmark"]'),
    "dialog:VPS 详情 缺少指向 gate-benchmark 的步骤",
  );

  // VPS 详情子标签「流量」与「服务端分流」帮助文案已补齐
  for (const subTab of ["流量", "服务端分流"]) {
    const subGuide = contextGuide("/gates", { dialog: { title: "VPS 详情", step: subTab } }, { id: "1", role: "admin" });
    assert.ok(subGuide, `未返回 VPS 详情 · ${subTab} 教程`);
    assert.notEqual(subGuide.steps[0].text, "核对当前分区说明与实际状态。", `${subTab} 仍为默认占位文案`);
  }

  // 回归断言：versions 表只递增了 page:/proxy 与 dialog:VPS 详情，其他键全部保持原值
  const versionsMatch = guideSrc.match(/const versions: Record<string, number> = \{([\s\S]*?)\};/);
  assert.ok(versionsMatch, "未找到 versions 映射");
  const actualVersions = Object.fromEntries(
    [...versionsMatch[1].matchAll(/"([^"]+)":\s*(\d+)/g)].map((m) => [m[1], Number(m[2])]),
  );
  const expectedVersions = {
    "page:/proxies": 12,
    "page:/proxy": 12,
    "page:/my/nodes": 4,
    "page:/my/exits": 2,
    "page:/system": 13,
    "page:/system:备份与数据": 5,
    "page:/system:域名与证书": 4,
    "page:/system:AI 与护栏": 3,
    "page:/system:数据与运维": 2,
    "page:/kernels": 9,
    "page:/kernels:版本缓存": 7,
    "page:/subscriptions": 9,
    "page:/subscriptions:节点": 3,
    "page:/subscriptions:处理链": 4,
    "page:/subscriptions:默认设置": 2,
    "page:/subscriptions:输出模板": 3,
    "page:/subscriptions:订阅组": 9,
    "page:/subscriptions:订阅检查": 2,
    "page:/pages": 9,
    "page:/users": 10,
    "dialog:创建用户": 5,
    "page:/links": 6,
    "page:/my/codes": 3,
    "page:/codes": 4,
    "page:/codes:兑换码": 4,
    "page:/codes:套餐预设": 3,
    "dialog:新建套餐": 4,
    "dialog:编辑套餐": 4,
    "dialog:生成邀请码": 4,
    "dialog:生成兑换码": 4,
    "page:/system:版本与通知": 7,
    "page:/system:账号与分发": 11,
    "page:/system:AI": 13,
    "page:/gates": 22,
    "page:/edge-pools": 4,
    "dialog:新建节点": 10,
    "dialog:节点详情": 5,
    "dialog:添加 VPS": 5,
    "dialog:VPS 详情": 5,
    "dialog:诊断包预览": 3,
    "dialog:版本与更新": 3,
    "getting-started": 9,
    "page:/ops/audit": 5,
    "page:/overview": 7,
    "page:/ops/observe": 12,
    "page:/ops/observe:系统与任务": 10,
    "page:/ops/observe:AI 判断与费用": 2,
    "page:/ops/observe:退役归档": 2,
    "page:/ops/observe:本机与中心资源": 2,
    "page:/ops/observe:安全事件": 8,
    "page:/ops/observe:订阅流水": 8,
    "page:/linkmap": 5,
    "page:/security": 4,
    "page:/system:我的账号": 4,
    "page:/system:安全": 4,
    "page:/system:节点与下载": 5,
  };
  assert.deepEqual(actualVersions, expectedVersions);
});

test("users.tsx: care/unknown/ok 状态均统一使用 Badge(status)+StatusLamp 且无错位，操作列对齐", async () => {
  const { objectStatus } = await import("../src/lib/core.ts");
  const usersSrc = readConsole("src/pages/users.tsx");

  const userStatusBadgeMeta = loadExportedPureFn(usersSrc, "userStatusBadgeMeta", { objectStatus });

  // care -> warn / bad / fallback unknown，均有 lampTone 且使用 status 变体
  const careWarn = userStatusBadgeMeta({ object_state: { status: "warning", label: "将到期", reason: "", next: [] } }, "care");
  assert.equal(careWarn.variant, "status");
  assert.equal(careWarn.badgeTone, "warn");
  assert.equal(careWarn.lampTone, "warn");
  assert.equal(careWarn.label, "将到期");

  const careBad = userStatusBadgeMeta({ object_state: { status: "failed", label: "已到期", reason: "", next: [] } }, "care");
  assert.equal(careBad.variant, "status");
  assert.equal(careBad.badgeTone, "bad");
  assert.equal(careBad.lampTone, "bad");
  assert.equal(careBad.label, "已到期");

  const careUnknown = userStatusBadgeMeta({ object_state: undefined }, "care");
  assert.equal(careUnknown.variant, "status");
  assert.equal(careUnknown.badgeTone, "neutral");
  assert.equal(careUnknown.lampTone, "unknown");
  assert.equal(careUnknown.label, "未知");

  // unknown -> neutral + StatusLamp unknown
  const unknownMeta = userStatusBadgeMeta({ object_state: undefined }, "unknown");
  assert.equal(unknownMeta.variant, "status");
  assert.equal(unknownMeta.badgeTone, "neutral");
  assert.equal(unknownMeta.lampTone, "unknown");
  assert.equal(unknownMeta.label, "未知");

  // ok -> ok + StatusLamp ok + 可使用
  const okMeta = userStatusBadgeMeta({ object_state: { status: "ok", label: "正常", reason: "", next: [] } }, "ok");
  assert.equal(okMeta.variant, "status");
  assert.equal(okMeta.badgeTone, "ok");
  assert.equal(okMeta.lampTone, "ok");
  assert.equal(okMeta.label, "可使用");

  // 渲染结构：renderStatusBadge 对 status 分支统一使用 Badge variant="status" className="pl-0" + StatusLamp
  const renderBlockMatch = usersSrc.match(/const renderStatusBadge = [\s\S]*?const renderTraffic =/);
  assert.ok(renderBlockMatch, "未找到 renderStatusBadge 定义");
  const renderBlock = renderBlockMatch[0];
  assert.equal(renderBlock.includes("pl-1"), false, "renderStatusBadge 不应包含错位的 pl-1");
  assert.ok(renderBlock.includes("userStatusBadgeMeta(u, grp)"), "renderStatusBadge 应复用 userStatusBadgeMeta");
  assert.ok(renderBlock.includes('<Badge variant="status" tone={statusMeta.badgeTone} className="pl-0">'), "status 分支应统一使用 variant=\"status\" 与 className=\"pl-0\"");
  assert.ok(renderBlock.includes("<StatusLamp tone={statusMeta.lampTone} />"), "status 分支应统一渲染 StatusLamp");

  // 顶部图例 5 个状态圆点保持完整
  for (const tone of ["ok", "warn", "bad", "idle", "off"]) {
    assert.ok(usersSrc.includes(`<i data-tone="${tone}" />`), `users.tsx 顶部图例缺少 data-tone="${tone}"`);
  }

  // 行内操作按钮顺序：「特调分流」置于「详情」之前，保证管理员行与普通用户行的「详情」纵向对齐
  const actionsMatch = usersSrc.match(/const renderRowActions = [\s\S]*?<\/ActionGroup>/);
  assert.ok(actionsMatch, "未找到 renderRowActions 定义");
  const actionsBlock = actionsMatch[0];
  const customIdx = actionsBlock.indexOf("特调分流");
  const detailIdx = actionsBlock.indexOf(">详情<");
  assert.ok(customIdx >= 0 && detailIdx > customIdx, "「特调分流」应在「详情」之前渲染以对齐管理员行");
});

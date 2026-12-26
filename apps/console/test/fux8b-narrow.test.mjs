import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(here, "..");

function readConsole(rel) {
  return fs.readFileSync(path.join(consoleRoot, rel), "utf8");
}

function extractCssBlock(css, selector) {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const m = css.match(new RegExp(`(^|\\n)\\s*${escaped}\\s*\\{([^}]*)\\}`));
  return m ? m[2] : null;
}

test("observe.tsx ScrollableTabsBar 滚动按钮不压可读文字且对键盘一致隐藏", () => {
  const src = readConsole("src/pages/observe.tsx");
  const fnStart = src.indexOf("function ScrollableTabsBar");
  assert.ok(fnStart >= 0, "找不到 ScrollableTabsBar");
  const fnEnd = src.indexOf("export function ObservePage", fnStart);
  const block = src.slice(fnStart, fnEnd > fnStart ? fnEnd : undefined);

  assert.match(block, /aria-label="向左滚动选项卡"/);
  assert.match(block, /aria-label="向右滚动选项卡"/);
  assert.equal((block.match(/tabIndex=\{-1\}/g) ?? []).length, 2, "左右滚动按钮都应设置 tabIndex={-1}");
  assert.equal((block.match(/aria-hidden=\{true\}|aria-hidden="true"/g) ?? []).length, 2, "左右滚动按钮都应设置 aria-hidden");

  assert.doesNotMatch(block, /\bpl-3\b|\bpr-3\b/, "渐隐区不应继续使用过窄的 pl-3/pr-3");
  assert.match(block, /calc\(100%-29px\)/, "按钮本体下方应保持 100% 不透明底色，左侧/右侧留出 29px 渐隐");
  assert.match(block, /scroll-px-\[75px\]/, "TabsList 应增大 scroll-px 以避免聚焦标签被箭头区遮挡");
});

test("proxy-groups.tsx 节点行在窄屏使用两行布局且不触发 ObjectLink 强制单行截断", () => {
  const src = readConsole("src/components/proxy-groups.tsx");

  assert.equal(
    (src.match(/grid-cols-\[minmax\(0,1fr\)_auto\]/g) ?? []).length >= 2,
    true,
    "PROXY 主列表与未单独显示列表的节点行都应使用两列响应网格",
  );
  assert.equal(
    (src.match(/col-span-2[\s\S]{0,120}sm:col-span-1/g) ?? []).length >= 2,
    true,
    "节点名称行在窄屏应占满两列、桌面退回左列",
  );
  assert.equal(
    (src.match(/line-clamp-2[\s\S]{0,80}sm:line-clamp-none/g) ?? []).length >= 2,
    true,
    "节点名称在窄屏应支持最多两行换行、桌面恢复单行",
  );

  // ObjectLink 源码按 /\btruncate\b/.test(className) 包裹单行截断 span；sm:truncate 也会命中！
  const linkTags = [...src.matchAll(/<ObjectLink\b[\s\S]*?\/>/g)].map((m) => m[0]);
  const lineLinks = linkTags.filter((tag) => tag.includes("objectHref(lineRef"));
  assert.equal(lineLinks.length, 2, "应找到两处节点行的 ObjectLink");
  for (const tag of lineLinks) {
    assert.doesNotMatch(tag, /\btruncate\b/, `节点行 ObjectLink 不得传 truncate 类（含 sm:truncate）：${tag}`);
  }
});

test("linkmap.tsx 搜索框宽度可完整容纳最长占位文案且窄屏全宽", () => {
  const src = readConsole("src/pages/linkmap.tsx");
  const m = src.match(/<SearchInput[\s\S]*?placeholder=\{getLinkMapSearchPlaceholder/);
  assert.ok(m, "找不到 SearchInput");
  const snippet = m[0];
  const widthMatch = snippet.match(/w-\[(\d+)px\]/);
  assert.ok(widthMatch, "SearchInput 应显式设置桌面宽度");
  assert.ok(Number(widthMatch[1]) >= 261, `搜索框桌面宽度 ${widthMatch[1]}px 不足以稳妥容纳「搜城市、链接、VPS、ASN」`);
  assert.match(snippet, /max-sm:w-full/, "窄屏下搜索框应撑满整行");
});

test("sub-page.tsx 与 content.css：390 设备卡单列、中文大字号读数降字重", () => {
  const css = readConsole("src/styles/content.css");
  const mediaMatch = css.match(/@media\s*\(max-width:\s*541px\)\s*\{([\s\S]*?)\n\}/);
  assert.ok(mediaMatch, "content.css 应包含 @media (max-width: 541px)");
  assert.match(
    mediaMatch[1],
    /\.subscription-guide-devices\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\)/,
    "窄屏下「三步连接你的设备」卡片应切为单列",
  );
  assert.match(
    css,
    /\.subscription-import-page\s+\.sub-readout-text\s+\.weir-readout-value\s*\{[^}]*font-weight:\s*var\(--weir-weight-(?:regular|medium)\)/,
    "中文 display 读数应使用 --weir-weight-regular 或 --weir-weight-medium",
  );
  assert.match(
    css,
    /\.subscription-import-page\s+\.sub-readout-text\s+\.weir-readout-value\s*\{[^}]*font-family:\s*var\(--weir-font\)/,
    "中文 display 读数应使用正文无衬线字体 --weir-font 而非等宽字体",
  );

  const src = readConsole("src/pages/sub-page.tsx");
  assert.match(src, /sub-readout-text/, "sub-page.tsx 应对中文读数应用 sub-readout-text 类");
  assert.match(src, /\\u4e00-\\u9fff/, "sub-page.tsx 应按中文字符判定 display 文本读数");
});

test("shell.css 桌面顶栏使用不透明底色，滚动时不透出下层文字", () => {
  const css = readConsole("src/styles/shell.css");
  const topbar = extractCssBlock(css, ".topbar");
  assert.ok(topbar, "shell.css 找不到 .topbar 规则");
  assert.doesNotMatch(topbar, /linear-gradient/, "桌面顶栏不应再使用透明渐隐背景");
  assert.match(topbar, /background:\s*var\(--weir-base\)\s*;/, "桌面顶栏应使用实底 background: var(--weir-base)");
  assert.match(topbar, /border-bottom:\s*1px solid var\(--weir-line-soft\)\s*;/, "桌面顶栏应与窄屏一致带底部分隔线");
});

test("concurrency-probe-dialog.tsx 按分组组织表单参数，避免窄屏首屏标题半露", () => {
  const src = readConsole("src/components/concurrency-probe-dialog.tsx");
  assert.match(src, /<FormSection\b[\s\S]*?title="并发策略"/, "应将压测模式与并发档位收为「并发策略」分组");
  assert.match(src, /<FormSection\b[\s\S]*?title="请求参数"/, "应将轮次与载荷收为「请求参数」分组");
});

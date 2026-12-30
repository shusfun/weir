import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { installDom } from "../../../packages/ui/test/dom-mount.mjs";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const here = path.dirname(fileURLToPath(import.meta.url));
const proxyPreviewSrc = fs.readFileSync(path.resolve(here, "../src/components/proxy-preview.tsx"), "utf8");
const systemPageSrc = fs.readFileSync(path.resolve(here, "../src/pages/system.tsx"), "utf8");

test("PostW5: proxy-preview.tsx 复用 @weir/ui 的 useHorizontalOverflowFade，删除重复 scrollFadeMask 与 SCROLL_FADE_WIDTH_PX", () => {
  assert.doesNotMatch(proxyPreviewSrc, /\bscrollFadeMask\b/, "proxy-preview.tsx 不得再定义或调用 scrollFadeMask");
  assert.doesNotMatch(proxyPreviewSrc, /\bSCROLL_FADE_WIDTH_PX\b/, "proxy-preview.tsx 不得再定义 SCROLL_FADE_WIDTH_PX");
  assert.match(proxyPreviewSrc, /\buseHorizontalOverflowFade\b/, "proxy-preview.tsx 应直接复用 @weir/ui 的 useHorizontalOverflowFade");
  assert.doesNotMatch(proxyPreviewSrc, /useEffect\s*\(/, "proxy-preview.tsx 不得再手写重复的滚动/ResizeObserver useEffect");
});

test("PostW5: PreviewFormatBar 与 SubscriptionPreview 使用 useHorizontalOverflowFade 输出渐隐遮罩", async () => {
  const view = {
    user_id: 1,
    groups: [],
    lines: [],
    policy: { revision: 1, hidden_lines: [], auto: { refresh_minutes: 60 } },
    custom: {
      version: 1,
      revision: 1,
      entries: [],
      mode: "off",
      active_mode: "off",
      active_count: 0,
      source: "",
      result: { rules: [], counts: {}, total: 0, reduced: 0, unused: [], warnings: [] },
      refresh_seconds: 60,
    },
    types: [],
    layout: [],
    presets: [],
    ranking: [],
    allow_chain: false,
    min_refresh: 30,
  };
  const dom = installDom({ url: "http://localhost/proxy", width: 390, height: 844 });
  try {
    const React = (await import("react")).default;
    const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
    const { TooltipProvider } = await import("@weir/ui");
    const { PreviewFormatBar, SubscriptionPreview } = await import("../src/components/proxy-preview.tsx");
    const h = React.createElement;
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Infinity, gcTime: Infinity, refetchOnMount: false } },
    });
    client.setQueryData(["proxy-preview", view, "clash"], { body: "proxies: []", link_name: "默认", compatibility: [] });

    const mounted = dom.mount(
      h(
        QueryClientProvider,
        { client },
        h(
          TooltipProvider,
          null,
          h(PreviewFormatBar, { value: "clash", onChange: () => {} }),
          h(SubscriptionPreview, { view, fmt: "clash", onFmtChange: () => {}, showFormatBar: false }),
        ),
      ),
    );
    try {
      const seg = mounted.container.querySelector(".weir-segmented");
      const vp = mounted.container.querySelector('[data-slot="scroll-area-viewport"]');
      assert.ok(seg && vp, "应渲染格式条与预览滚动视口");

      Object.defineProperty(seg, "clientWidth", { configurable: true, get: () => 200 });
      Object.defineProperty(seg, "scrollWidth", { configurable: true, get: () => 500 });
      Object.defineProperty(seg, "scrollLeft", { configurable: true, get: () => 0 });
      await dom.act(async () => {
        seg.dispatchEvent(new dom.window.Event("scroll"));
      });
      const host = seg.parentElement;
      assert.match(host.style.maskImage, /var\(--weir-gap-25\)/, "PreviewFormatBar 应使用统一的 buildTabsMaskImage 渐隐");

      Object.defineProperty(vp, "clientWidth", { configurable: true, get: () => 240 });
      Object.defineProperty(vp, "scrollWidth", { configurable: true, get: () => 640 });
      Object.defineProperty(vp, "scrollLeft", { configurable: true, get: () => 80 });
      await dom.act(async () => {
        vp.dispatchEvent(new dom.window.Event("scroll"));
      });
      assert.match(vp.style.maskImage, /var\(--weir-gap-25\)/, "SubscriptionPreview 应使用统一的 buildTabsMaskImage 渐隐");
      assert.ok(mounted.container.querySelector('[data-slot="preview-scroll-hint"]'), "横向溢出时应展示滚动提示");
    } finally {
      mounted.unmount();
      client.clear();
    }
  } finally {
    dom.dispose();
  }
});

test("PostW5: system.tsx 设置导航按 960px 布局方向切换 useHorizontalOverflowFade orientation", () => {
  assert.doesNotMatch(
    systemPageSrc,
    /useHorizontalOverflowFade\s*\(\s*navRef\s*,\s*"horizontal"/,
    "system.tsx 不应在桌面垂直布局下固定传 horizontal",
  );
  assert.match(systemPageSrc, /min-width:\s*960px/, "system.tsx 应与 layout.css 的 960px 断点对齐");
});

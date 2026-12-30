// 通用搜索锚点落点提示工具（无 React 依赖，可在任意页面与单测直接复用）：
// 通过 ?anchor=<id> 或 #<id> 定位目标元素（优先匹配 [data-search-anchor="<id>"]，其次 #id），
// 滚动到可视区并附加一次约 1.5 秒的临时高亮标记；尊重 prefers-reduced-motion 与省电档。

export const SEARCH_ANCHOR_PARAM = "anchor";
export const SEARCH_ANCHOR_ATTR = "data-search-anchor";
export const SEARCH_ANCHOR_HIGHLIGHT_ATTR = "data-search-highlight";
export const SEARCH_ANCHOR_CLASS = "search-anchor-highlight";
export const SEARCH_ANCHOR_HIGHLIGHT_MS = 1500;

export function withSearchAnchor(path: string, anchor: string): string {
  const clean = anchor.trim();
  if (!clean) return path;
  const hashIdx = path.indexOf("#");
  const base = hashIdx >= 0 ? path.slice(0, hashIdx) : path;
  const hash = hashIdx >= 0 ? path.slice(hashIdx) : "";
  const sep = base.includes("?") ? "&" : "?";
  return `${base}${sep}${SEARCH_ANCHOR_PARAM}=${encodeURIComponent(clean)}${hash}`;
}

export function readSearchAnchor(location: { search?: string; hash?: string }): string | null {
  const search = location.search ?? "";
  if (search) {
    const params = new URLSearchParams(search.startsWith("?") ? search : `?${search}`);
    const value = params.get(SEARCH_ANCHOR_PARAM)?.trim();
    if (value) return value;
  }
  const hash = (location.hash ?? "").replace(/^#/, "").trim();
  return hash || null;
}

export function clearSearchAnchorHighlight(el: HTMLElement): void {
  el.classList.remove(SEARCH_ANCHOR_CLASS);
  el.removeAttribute(SEARCH_ANCHOR_HIGHLIGHT_ATTR);
}

function queryAnchorSelector(doc: Document, anchor: string): HTMLElement | null {
  const escaped = typeof CSS !== "undefined" && typeof CSS.escape === "function"
    ? CSS.escape(anchor)
    : anchor.replace(/["\\]/g, "\\$&");
  return (
    doc.querySelector<HTMLElement>(`[${SEARCH_ANCHOR_ATTR}="${escaped}"]`) ??
    doc.getElementById(anchor)
  );
}

export function findSearchAnchorElement(doc: Document, anchor: string): HTMLElement | null {
  const clean = anchor.trim();
  if (!clean) return null;
  return queryAnchorSelector(doc, clean);
}

export interface SearchAnchorHighlightOptions {
  durationMs?: number;
  reducedMotion?: boolean;
  scroll?: boolean;
  setTimer?: (fn: () => void, ms: number) => number;
  clearTimer?: (id: number) => void;
}

const activeHighlights = new WeakMap<HTMLElement, () => void>();

export function applySearchAnchorHighlight(
  el: HTMLElement,
  options: SearchAnchorHighlightOptions = {},
): () => void {
  activeHighlights.get(el)?.();
  const doc = el.ownerDocument;
  const win = doc.defaultView;
  const durationMs = options.durationMs ?? SEARCH_ANCHOR_HIGHLIGHT_MS;
  const reduced =
    options.reducedMotion ??
    Boolean(
      win?.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches ||
        doc.documentElement?.getAttribute("data-motion") === "lite",
    );

  if (options.scroll !== false && typeof el.scrollIntoView === "function") {
    el.scrollIntoView({
      block: "center",
      behavior: reduced ? "auto" : "smooth",
    });
  }

  el.classList.add(SEARCH_ANCHOR_CLASS);
  el.setAttribute(SEARCH_ANCHOR_HIGHLIGHT_ATTR, "true");

  const setTimer =
    options.setTimer ??
    ((fn, ms) => (win ? win.setTimeout(fn, ms) : globalThis.setTimeout(fn, ms) as unknown as number));
  const clearTimer =
    options.clearTimer ??
    ((id) => {
      if (win) win.clearTimeout(id);
      else globalThis.clearTimeout(id as unknown as ReturnType<typeof setTimeout>);
    });

  let active = true;
  let timerId = 0;
  const cancel = () => {
    if (!active) return;
    active = false;
    if (activeHighlights.get(el) === cancel) activeHighlights.delete(el);
    clearTimer(timerId);
    clearSearchAnchorHighlight(el);
  };
  activeHighlights.set(el, cancel);
  timerId = setTimer(() => {
    if (!active) return;
    active = false;
    if (activeHighlights.get(el) === cancel) activeHighlights.delete(el);
    clearSearchAnchorHighlight(el);
  }, durationMs);

  return cancel;
}

// 若当前地址指向指定锚点，则滚动并短暂高亮目标元素；同时监听 hashchange / popstate 以便同页跳转触发。
// 清理函数只移除监听，不中断进行中的高亮，避免 StrictMode 双挂载或同页重挂清掉已消费的锚点提示。
export function observeSearchAnchor(
  anchor: string,
  options: SearchAnchorHighlightOptions & { doc?: Document; clearUrlParam?: boolean } = {},
): () => void {
  const doc = options.doc ?? (typeof document !== "undefined" ? document : null);
  const win = doc?.defaultView;
  if (!doc || !win) return () => {};

  const maybeTrigger = () => {
    const requested = readSearchAnchor(win.location);
    if (!requested || requested !== anchor) return;
    const target = findSearchAnchorElement(doc, anchor);
    if (!target) return;
    applySearchAnchorHighlight(target, options);
    if (options.clearUrlParam !== false && win.history?.replaceState) {
      const url = new URL(win.location.href);
      if (url.searchParams.has(SEARCH_ANCHOR_PARAM)) {
        url.searchParams.delete(SEARCH_ANCHOR_PARAM);
        win.history.replaceState(win.history.state, "", `${url.pathname}${url.search}${url.hash}`);
      }
    }
  };

  maybeTrigger();
  win.addEventListener("hashchange", maybeTrigger);
  win.addEventListener("popstate", maybeTrigger);
  return () => {
    win.removeEventListener("hashchange", maybeTrigger);
    win.removeEventListener("popstate", maybeTrigger);
  };
}

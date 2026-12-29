import { Window } from "happy-dom";
import { act } from "react";
import { createRoot } from "react-dom/client";

const GLOBAL_KEYS = [
  "window",
  "document",
  "navigator",
  "HTMLElement",
  "HTMLInputElement",
  "HTMLTextAreaElement",
  "HTMLSelectElement",
  "HTMLButtonElement",
  "HTMLAnchorElement",
  "HTMLFormElement",
  "HTMLDivElement",
  "Element",
  "Node",
  "SVGElement",
  "DocumentFragment",
  "Event",
  "CustomEvent",
  "MouseEvent",
  "KeyboardEvent",
  "FocusEvent",
  "InputEvent",
  "MutationObserver",
  "ResizeObserver",
  "DOMException",
  "getComputedStyle",
  "requestAnimationFrame",
  "cancelAnimationFrame",
  "matchMedia",
  "IS_REACT_ACT_ENVIRONMENT",
];

function saveDescriptors(keys) {
  const saved = new Map();
  for (const key of keys) {
    saved.set(key, Object.getOwnPropertyDescriptor(globalThis, key));
  }
  return saved;
}

function restoreDescriptors(saved) {
  for (const [key, desc] of saved) {
    if (desc) {
      Object.defineProperty(globalThis, key, desc);
    } else {
      delete globalThis[key];
    }
  }
}

function defineGlobal(key, value) {
  Object.defineProperty(globalThis, key, {
    value,
    configurable: true,
    writable: true,
  });
}

class NoopResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

let activeCount = 0;

/**
 * 安装 happy-dom 全局环境，供依赖模块顶层 DOM 检测的库（如 @base-ui/react）在动态 import 前调用。
 * 调用方须在 finally 中调用 dispose() 释放环境。
 */
export function installDom({ url = "http://localhost/", width = 1280, height = 800 } = {}) {
  if (activeCount > 0) {
    throw new Error("installDom/mountDom 不支持同进程嵌套或并行挂载，请先释放上一个实例");
  }
  activeCount += 1;
  const saved = saveDescriptors(GLOBAL_KEYS);
  const win = new Window({ url, width, height });

  defineGlobal("window", win);
  defineGlobal("document", win.document);
  defineGlobal("navigator", win.navigator);
  defineGlobal("HTMLElement", win.HTMLElement);
  defineGlobal("HTMLInputElement", win.HTMLInputElement);
  defineGlobal("HTMLTextAreaElement", win.HTMLTextAreaElement);
  defineGlobal("HTMLSelectElement", win.HTMLSelectElement);
  defineGlobal("HTMLButtonElement", win.HTMLButtonElement);
  defineGlobal("HTMLAnchorElement", win.HTMLAnchorElement);
  defineGlobal("HTMLFormElement", win.HTMLFormElement);
  defineGlobal("HTMLDivElement", win.HTMLDivElement);
  defineGlobal("Element", win.Element);
  defineGlobal("Node", win.Node);
  defineGlobal("SVGElement", win.SVGElement);
  defineGlobal("DocumentFragment", win.DocumentFragment);
  defineGlobal("Event", win.Event);
  defineGlobal("CustomEvent", win.CustomEvent);
  defineGlobal("MouseEvent", win.MouseEvent);
  defineGlobal("KeyboardEvent", win.KeyboardEvent);
  defineGlobal("FocusEvent", win.FocusEvent);
  defineGlobal("InputEvent", win.InputEvent);
  defineGlobal("MutationObserver", win.MutationObserver);
  defineGlobal("ResizeObserver", win.ResizeObserver ?? NoopResizeObserver);
  defineGlobal("DOMException", win.DOMException);
  defineGlobal("getComputedStyle", win.getComputedStyle.bind(win));
  defineGlobal("requestAnimationFrame", win.requestAnimationFrame.bind(win));
  defineGlobal("cancelAnimationFrame", win.cancelAnimationFrame.bind(win));
  defineGlobal("matchMedia", win.matchMedia.bind(win));
  defineGlobal("IS_REACT_ACT_ENVIRONMENT", true);

  let disposed = false;
  const roots = new Set();

  const mount = (element) => {
    const container = win.document.createElement("div");
    win.document.body.appendChild(container);
    const root = createRoot(container);
    roots.add(root);
    let unmounted = false;

    const render = (nextElement) => {
      act(() => {
        root.render(nextElement);
      });
    };
    render(element);

    const unmount = () => {
      if (unmounted) return;
      unmounted = true;
      roots.delete(root);
      act(() => {
        root.unmount();
      });
      container.remove();
    };

    return {
      window: win,
      document: win.document,
      container,
      act,
      rerender: render,
      unmount,
    };
  };

  const dispose = () => {
    if (disposed) return;
    disposed = true;
    try {
      for (const root of [...roots]) {
        roots.delete(root);
        act(() => {
          root.unmount();
        });
      }
    } finally {
      try {
        win.happyDOM?.cancelAsync?.();
        win.happyDOM?.close?.();
      } finally {
        restoreDescriptors(saved);
        activeCount -= 1;
      }
    }
  };

  return {
    window: win,
    document: win.document,
    act,
    mount,
    dispose,
  };
}

/**
 * 一步创建 DOM 环境并通过 react-dom/client 挂载 React 元素。
 * 调用方须在 finally 中调用 unmount() 释放 React root 与 DOM 环境。
 */
export function mountDom(element, options) {
  const dom = installDom(options);
  let mounted;
  try {
    mounted = dom.mount(element);
  } catch (err) {
    dom.dispose();
    throw err;
  }
  return {
    window: dom.window,
    document: dom.document,
    container: mounted.container,
    act: dom.act,
    rerender: mounted.rerender,
    unmount() {
      try {
        mounted.unmount();
      } finally {
        dom.dispose();
      }
    },
  };
}

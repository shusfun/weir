import { createContext, useContext, useId, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";

// 维护打开中的弹窗 / 底部抽屉 / 侧边面板叠放顺序与底部覆盖面板（含窄屏 Select 底部面板）：
// 叠层 depth 按 dialogStack 下标计算，确保底部 Select 面板不会扰动弹窗层级或顶部错位；
// covered 同时响应上层弹窗/抽屉/侧边面板与打开中的底部 Select 面板，用于隐藏被覆盖面板的拖拽柄。
const dialogStack: string[] = [];
const sheetCovers = new Set<string>();
const stackListeners = new Set<() => void>();

export const OverlayOpenContext = createContext(true);

export function useOverlayOpenState<Details extends { isCanceled: boolean }>(
  openProp: boolean | undefined,
  defaultOpen: boolean | undefined,
  onOpenChange: ((open: boolean, eventDetails: Details) => void) | undefined,
) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(Boolean(defaultOpen));
  const isOpen = openProp !== undefined ? openProp : uncontrolledOpen;
  const handleOpenChange = (nextOpen: boolean, eventDetails: Details) => {
    onOpenChange?.(nextOpen, eventDetails);
    if (eventDetails.isCanceled) return;
    if (openProp === undefined) setUncontrolledOpen(nextOpen);
  };
  return { isOpen, handleOpenChange };
}

const notifyStack = () => {
  stackListeners.forEach((listener) => listener());
};

const subscribeStack = (listener: () => void) => {
  stackListeners.add(listener);
  return () => {
    stackListeners.delete(listener);
  };
};

// 按层与嵌套深度计算基于 tokens.css 的层级表达式：
// page 叠层从 --weir-z-dialog 起随深度递增，上限严格低于 --weir-z-dialog-top；
// top 叠层从 --weir-z-dialog-top 起随深度递增，上限严格低于 --weir-z-floating。
export function dialogLayerZIndex(layer: "page" | "top", depth: number): string {
  const safeDepth = Number.isFinite(depth) && depth > 0 ? Math.floor(depth) : 0;
  if (layer === "top") {
    return safeDepth > 0
      ? "min(calc(var(--weir-z-floating) - 1), calc(var(--weir-z-dialog-top) + var(--weir-dialog-depth)))"
      : "var(--weir-z-dialog-top)";
  }
  return safeDepth > 0
    ? "min(calc(var(--weir-z-dialog-top) - 1), calc(var(--weir-z-dialog) + var(--weir-dialog-depth)))"
    : "var(--weir-z-dialog)";
}

export function useDialogStackState(id: string, activeOverride?: boolean): { depth: number; covered: boolean } {
  const contextOpen = useContext(OverlayOpenContext);
  const active = activeOverride ?? contextOpen;
  const lastDepthRef = useRef(0);

  useLayoutEffect(() => {
    if (!active) return;
    dialogStack.push(id);
    notifyStack();
    return () => {
      const index = dialogStack.indexOf(id);
      if (index >= 0) dialogStack.splice(index, 1);
      notifyStack();
    };
  }, [id, active]);

  const depth = useSyncExternalStore(
    subscribeStack,
    () => {
      const index = dialogStack.indexOf(id);
      return index >= 0 ? index : lastDepthRef.current;
    },
    () => 0,
  );
  useLayoutEffect(() => {
    if (active) {
      lastDepthRef.current = depth;
    }
  }, [active, depth]);
  const covered = useSyncExternalStore(
    subscribeStack,
    () => {
      if (!active) return false;
      const index = dialogStack.indexOf(id);
      return index >= 0 && (index < dialogStack.length - 1 || sheetCovers.size > 0);
    },
    () => false,
  );
  return { depth, covered };
}

export function useSheetCover(active: boolean): void {
  const id = useId();
  useLayoutEffect(() => {
    if (!active) return;
    sheetCovers.add(id);
    notifyStack();
    return () => {
      if (sheetCovers.delete(id)) notifyStack();
    };
  }, [active, id]);
}

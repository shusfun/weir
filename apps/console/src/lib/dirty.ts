import { useEffect, useRef, useState, type SetStateAction } from "react";
import { useConfirm } from "@weir/ui";
import { discardChangesConfirm } from "./unsaved-confirm";
export { DISCARD_CHANGES_CONFIRM, discardChangesConfirm } from "./unsaved-confirm";
const dirty = new Set<symbol>();
let allowNavigationDepth = 0;

export function hasUnsavedChanges() { return dirty.size > 0; }

// 确认放弃后包裹同步关闭回调：react-router 7 的 navigate() 会在首个 await 前同步调用 useBlocker，
// 因此放行仅在该回调同步栈帧内生效；若回调未触发导航或抛错，finally 会立即复位，且不清空其他表单脏标记。
export function runDiscardingNavigation(action: () => void) {
  allowNavigationDepth += 1;
  try {
    action();
  } finally {
    allowNavigationDepth -= 1;
  }
}

export function isDiscardingNavigation() {
  return allowNavigationDepth > 0;
}

export function useDraft<T>(remote: T) {
  const remoteKey = JSON.stringify(remote);
  const [state, setState] = useState(() => ({ value: remote, baseline: remoteKey, remote: remoteKey }));
  const changed = JSON.stringify(state.value) !== state.baseline;
  const clear = useUnsavedChanges(changed);
  useEffect(() => {
    setState(previous => {
      if (previous.remote === remoteKey) return previous;
      return JSON.stringify(previous.value) === previous.baseline
        ? { value: remote, baseline: remoteKey, remote: remoteKey }
        : { ...previous, remote: remoteKey };
    });
  }, [remoteKey]);
  return {
    value: state.value, changed,
    set: (value: SetStateAction<T>) => setState(previous => ({ ...previous, value: typeof value === "function" ? (value as (p: T) => T)(previous.value) : value })),
    reset: () => { clear(); setState({ value: remote, baseline: remoteKey, remote: remoteKey }); },
    commit: (value?: T) => { clear(); setState(previous => {const next=value??previous.value;return {...previous,value:next,baseline:JSON.stringify(next)};}); },
  };
}
export function useUnsavedChanges(value: boolean) {
  const id = useRef(Symbol("form"));
  useEffect(() => {
    if (value) dirty.add(id.current); else dirty.delete(id.current);
    const token = id.current;
    const before = (event: BeforeUnloadEvent) => { if (hasUnsavedChanges()) { event.preventDefault(); event.returnValue = ""; } };
    window.addEventListener("beforeunload", before);
    return () => { dirty.delete(token); window.removeEventListener("beforeunload", before); };
  }, [value]);
  return () => dirty.delete(id.current);
}

export function useFormGuard(value: unknown, close: () => void, busy = false) {
  const initial = useRef(JSON.stringify(value));
  const changed = initial.current !== JSON.stringify(value);
  const clear = useUnsavedChanges(changed);
  const confirm = useConfirm();
  return {
    changed,
    commit: () => { initial.current = JSON.stringify(value); clear(); },
    close: async () => {
      if (busy) return;
      if (!changed || await confirm(discardChangesConfirm())) { clear(); close(); }
    },
  };
}

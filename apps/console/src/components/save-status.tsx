// 设置弹窗底部的操作状态：弹窗里的各张设置卡片自己发请求，这一行统一回答「做成了没有」。
// 只看弹窗打开之后发起的请求；成功后刷新页面上的查询，弹窗外那一行的状态随之更新。
import { createContext, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useIsMutating, useQueryClient } from "@tanstack/react-query";
import { Button, DialogFooter } from "@weir/ui";
import { date } from "../lib/models";

type Status = { kind: "ok"; at: Date; text: string } | { kind: "bad"; message: string } | null;

export type FooterSlotController = {
  register: (token: symbol, actions: ReactNode) => void;
  clear: (token: symbol) => void;
};

const FooterActionsContext = createContext<FooterSlotController | null>(null);

function tailKey(registry: Map<symbol, ReactNode>): symbol | undefined {
  let last: symbol | undefined;
  for (const key of registry.keys()) last = key;
  return last;
}

export function useDialogFooterActions(actions: ReactNode) {
  const slot = useContext(FooterActionsContext);
  const tokenRef = useRef<symbol | null>(null);
  if (!tokenRef.current) tokenRef.current = Symbol("dialog-footer-actions");
  // 清理与内容更新拆开：依赖变化时只原地更新 registry，不把已注册 token 先 delete 再插到尾部。
  useEffect(() => {
    if (!slot) return;
    const token = tokenRef.current!;
    return () => slot.clear(token);
  }, [slot]);
  useEffect(() => {
    if (!slot) return;
    slot.register(tokenRef.current!, actions);
  }, [slot, actions]);
}

export function useSettingsSaveFooter(
  formId: string,
  { dirty, disabled, busy, onReset, active = true }: { dirty: boolean; disabled?: boolean; busy: boolean; onReset?: () => void; active?: boolean },
) {
  const slot = useContext(FooterActionsContext);
  const tokenRef = useRef<symbol | null>(null);
  if (!tokenRef.current) tokenRef.current = Symbol("settings-save-footer");
  const resetRef = useRef(onReset);
  resetRef.current = onReset;
  const hasReset = Boolean(onReset);
  useEffect(() => {
    if (!slot || !active) return;
    const token = tokenRef.current!;
    return () => slot.clear(token);
  }, [slot, active]);
  useEffect(() => {
    if (!slot || !active) return;
    const token = tokenRef.current!;
    slot.register(
      token,
      <>
        {dirty && hasReset && (
          <Button type="button" variant="ghost" disabled={busy} onClick={() => resetRef.current?.()}>
            放弃修改
          </Button>
        )}
        <Button type="submit" form={formId} disabled={disabled ?? (busy || !dirty)} busy={busy} busyText="正在保存…">
          保存
        </Button>
      </>,
    );
  }, [active, busy, dirty, disabled, formId, hasReset, slot]);
}

export function useSaveFooterSlot() {
  const [actions, setActions] = useState<ReactNode>(null);
  const registryRef = useRef<Map<symbol, ReactNode>>(new Map());
  const controller = useMemo<FooterSlotController>(
    () => ({
      register(token, next) {
        const registry = registryRef.current;
        const existed = registry.has(token);
        registry.set(token, next);
        if (!existed || tailKey(registry) === token) {
          setActions(next);
        }
      },
      clear(token) {
        const registry = registryRef.current;
        if (!registry.has(token)) return;
        registry.delete(token);
        let latest: ReactNode = null;
        for (const value of registry.values()) latest = value;
        setActions(latest);
      },
    }),
    [],
  );
  return { actions, controller };
}

export const DialogFooterActionsProvider = FooterActionsContext.Provider;

// 成功文案：行操作在提交参数里带 ok，表单操作放在 meta.ok；按结果生成的文案或没有文案时写「已完成」。
function okText(variables: unknown, meta: Record<string, unknown> | undefined) {
  const fromRow = variables && typeof variables === "object" && "ok" in variables ? (variables as { ok?: unknown }).ok : undefined;
  const text = typeof fromRow === "string" ? fromRow : typeof meta?.ok === "string" ? meta.ok : "";
  return text || "已完成";
}

export function useSaveStatus() {
  const client = useQueryClient();
  const busy = useIsMutating() > 0;
  const [status, setStatus] = useState<Status>(null);
  const opened = useRef(Date.now());
  useEffect(() => client.getMutationCache().subscribe((event) => {
    if (event.type !== "updated" || event.action.type !== "success" && event.action.type !== "error") return;
    if (event.mutation.state.submittedAt < opened.current) return;
    if (event.action.type === "success") {
      setStatus({ kind: "ok", at: new Date(), text: okText(event.mutation.state.variables, event.mutation.options.meta) });
      void client.invalidateQueries({ type: "active" });
    } else {
      const error = event.mutation.state.error;
      setStatus({ kind: "bad", message: error instanceof Error ? error.message : "原因未知" });
    }
  }), [client]);
  return { busy, status };
}

// 用弹窗自带的固定底栏：滚动到哪里都看得到结果，错误放在按钮左侧；支持设置卡片将主提交按钮放入同一底栏。
export function SaveStatusBar({
  busy,
  status,
  close,
  actions,
}: ReturnType<typeof useSaveStatus> & { close: () => void; actions?: ReactNode }) {
  const ok = !busy && status?.kind === "ok" ? `${status.text} · ${date(status.at)}` : "";
  return <DialogFooter
    error={!busy && status?.kind === "bad" ? `没有完成：${status.message}` : undefined}
    status={busy ? "正在处理…" : ok && <span className="text-[var(--weir-ok-ink)] tabular-nums">{ok}</span>}>
    <Button type="button" variant="outline" disabled={busy} onClick={close}>关闭</Button>
    {actions}
  </DialogFooter>;
}

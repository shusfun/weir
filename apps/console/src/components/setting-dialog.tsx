import { useEffect, useRef, type ReactNode } from "react";
import { useBlocker } from "react-router-dom";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  useConfirm,
  useToast,
} from "@weir/ui";
import {
  DialogFooterActionsProvider,
  SaveStatusBar,
  useSaveFooterSlot,
  useSaveStatus,
} from "./save-status";
import {
  discardChangesConfirm,
  hasUnsavedChanges,
  isDiscardingNavigation,
  runDiscardingNavigation,
} from "../lib/dirty";
import { InlineSaveStatusProvider } from "../lib/action";
import { SettingsDialogProvider } from "./system-settings";

// 路由切换保护：有未保存改动时拦截导航并弹窗确认。
export function UnsavedGuard() {
  const confirm = useConfirm();
  const blocker = useBlocker(() => !isDiscardingNavigation() && hasUnsavedChanges());
  const asking = useRef(false);
  useEffect(() => {
    if (blocker.state !== "blocked" || asking.current) return;
    asking.current = true;
    void confirm(discardChangesConfirm("离开会丢失当前表单修改。"))
      .then((ok) => {
        if (ok) blocker.proceed();
        else blocker.reset();
      })
      .finally(() => {
        asking.current = false;
      });
  }, [blocker, confirm]);
  return null;
}

// 设置弹窗外壳：底部固定显示操作状态；操作进行中不关闭，有未保存输入时点遮罩不关、X/Esc/关闭先确认。
export function SettingDialog({
  title,
  description,
  close,
  children,
}: {
  title: string;
  description?: ReactNode;
  close: () => void;
  children: ReactNode;
}) {
  const save = useSaveStatus();
  const footerSlot = useSaveFooterSlot();
  const toast = useToast();
  const confirm = useConfirm();
  const attemptClose = async () => {
    if (save.busy) {
      toast("操作还没完成，完成后再关闭", { tone: "warn" });
      return;
    }
    if (hasUnsavedChanges()) {
      if (!(await confirm(discardChangesConfirm()))) return;
      runDiscardingNavigation(close);
      return;
    }
    close();
  };
  return (
    <Dialog
      open
      onOpenChange={(open, details) => {
        if (open) return;
        if (save.busy) {
          toast("操作还没完成，完成后再关闭", { tone: "warn" });
          return;
        }
        if (details?.reason === "outside-press" && hasUnsavedChanges()) return;
        void attemptClose();
      }}
    >
      <DialogContent size="xl" initialFocusTarget="body-input">
        <DialogTitle>{title}</DialogTitle>
        <DialogDescription>{description}</DialogDescription>
        <SettingsDialogProvider value={true}>
          <InlineSaveStatusProvider value={true}>
            <DialogFooterActionsProvider value={footerSlot.controller}>
              <div className="stack">{children}</div>
            </DialogFooterActionsProvider>
          </InlineSaveStatusProvider>
        </SettingsDialogProvider>
        <SaveStatusBar
          {...save}
          close={() => void attemptClose()}
          actions={footerSlot.actions}
        />
      </DialogContent>
    </Dialog>
  );
}

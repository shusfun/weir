import type { ConfirmOptions } from "@weir/ui";

export const DISCARD_CHANGES_CONFIRM = {
  title: "放弃未保存修改？",
  confirmText: "放弃修改",
  cancelText: "继续编辑",
  tone: "danger",
} as const satisfies ConfirmOptions;

export function discardChangesConfirm(description = "关闭后会丢失当前填写内容。"): ConfirmOptions {
  return { ...DISCARD_CHANGES_CONFIRM, description };
}

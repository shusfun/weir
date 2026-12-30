// Combobox 内部浮层定位测量工具：不经 packages/ui 公共入口导出，避免内部辅助函数泄漏为公开 API。
import { measureFieldLabelClearance } from "./select";

const COMBOBOX_COLLISION_GAP = 9;
const COMBOBOX_BOTTOM_SIDE_OFFSET = 4;
// 向上展开时贴在字段标签上方 4px（避免 9px 时切进上一字段说明行底部）
const COMBOBOX_TOP_SIDE_OFFSET = 4;

// 向下展开时避开 Field 内非空说明/错误行，避免浮层上沿压住提示文字。
function measureFieldMessageClearance(anchor: HTMLElement | null): number {
  if (!anchor) return 0;
  const field = anchor.closest('[data-slot="field"]');
  if (!field) return 0;
  const message = field.querySelector<HTMLElement>('[data-slot="field-message"]');
  if (!message || !message.textContent?.trim()) return 0;
  const msgRect = message.getBoundingClientRect();
  const anchorRect = anchor.getBoundingClientRect();
  if (msgRect.height <= 0 || msgRect.bottom <= anchorRect.bottom) return 0;
  return Math.max(0, Math.ceil(msgRect.bottom - anchorRect.bottom));
}

function resolveComboboxSideOffset(
  baseOffset: number,
  side: string,
  labelClearance: number,
  messageClearance: number,
): number {
  if (side === "top" && labelClearance > 0) return baseOffset + labelClearance;
  if (side === "bottom" && messageClearance > 0) return baseOffset + messageClearance;
  return baseOffset;
}

// 位于弹窗内时，上下 collisionPadding 避开固定头与固定操作栏并预留安全间距。
function resolveComboboxCollisionPadding(anchor: HTMLElement | null): {
  top: number;
  right: number;
  bottom: number;
  left: number;
} {
  let top = COMBOBOX_COLLISION_GAP;
  let bottom = COMBOBOX_COLLISION_GAP;
  if (anchor && typeof window !== "undefined") {
    const dialog = anchor.closest('[data-slot="dialog-content"]');
    const header = dialog?.querySelector<HTMLElement>('[data-slot="dialog-pinned-header"]:not(.sr-only)');
    if (header) {
      const headerRect = header.getBoundingClientRect();
      if (headerRect.height > 0 && headerRect.bottom > 0) {
        top = Math.max(COMBOBOX_COLLISION_GAP, Math.ceil(headerRect.bottom + COMBOBOX_COLLISION_GAP));
      }
    }
    const footer = dialog?.querySelector<HTMLElement>('[data-slot="dialog-footer"]');
    if (footer) {
      const footerRect = footer.getBoundingClientRect();
      if (footerRect.height > 0 && footerRect.top < window.innerHeight) {
        bottom = Math.max(
          COMBOBOX_COLLISION_GAP,
          Math.ceil(window.innerHeight - footerRect.top + COMBOBOX_COLLISION_GAP),
        );
      }
    }
  }
  return {
    top,
    right: COMBOBOX_COLLISION_GAP,
    bottom,
    left: COMBOBOX_COLLISION_GAP,
  };
}

export {
  COMBOBOX_BOTTOM_SIDE_OFFSET,
  COMBOBOX_TOP_SIDE_OFFSET,
  measureFieldLabelClearance,
  measureFieldMessageClearance,
  resolveComboboxCollisionPadding,
  resolveComboboxSideOffset,
};

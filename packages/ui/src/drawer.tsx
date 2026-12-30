// 底部抽屉：基于 Base UI Drawer（iOS sheet），支持拖动把手下滑关闭。入场按轻快弹簧从底部升起；
// 拖动时面板跟手（transform），入场只用 translate，两者互不干扰。
// 退场时长随下滑力度变化（--drawer-swipe-strength）。样式见 styles/motion.css 的 .weir-drawer-*。
import { Drawer as DrawerPrimitive } from "@base-ui/react/drawer";
import { useId, type CSSProperties, type ReactNode } from "react";
import { cn } from "cn";
import { OverlayBody, ActionGroup } from "./overlay-layout";
import { OverlayOpenContext, dialogLayerZIndex, useDialogStackState, useOverlayOpenState } from "./overlay-stack";

function Drawer({ open, defaultOpen, onOpenChange, ...props }: DrawerPrimitive.Root.Props) {
  const { isOpen, handleOpenChange } = useOverlayOpenState(open, defaultOpen, onOpenChange);
  return (
    <OverlayOpenContext.Provider value={isOpen}>
      <DrawerPrimitive.Root
        data-slot="drawer"
        open={open}
        defaultOpen={defaultOpen}
        onOpenChange={handleOpenChange}
        {...props}
      />
    </OverlayOpenContext.Provider>
  );
}

const DrawerTrigger = DrawerPrimitive.Trigger;
const DrawerClose = DrawerPrimitive.Close;

type DrawerContentProps = {
  title: ReactNode;
  description?: ReactNode;
  // 底部操作区（按钮），固定在抽屉底部不随内容滚动
  footer?: ReactNode;
  className?: string;
  children?: ReactNode;
};

function DrawerLayer({ id, title, description, footer, className, children }: DrawerContentProps & { id: string }) {
  const { depth, covered } = useDialogStackState(id);
  const zIndex = dialogLayerZIndex("page", depth);
  const layerStyle = { "--weir-dialog-depth": depth, zIndex } as CSSProperties;
  return (
    <>
      <DrawerPrimitive.Backdrop className="weir-drawer-backdrop" data-depth={depth} style={layerStyle} />
      <DrawerPrimitive.Viewport className="weir-drawer-viewport" data-depth={depth} style={layerStyle}>
        <DrawerPrimitive.Popup
          data-slot="drawer-content"
          data-depth={depth}
          data-covered={covered ? "true" : undefined}
          className={cn("weir-drawer-popup", className)}
        >
          <div className="weir-drawer-handle" aria-hidden />
          <DrawerPrimitive.Content className="weir-drawer-content">
            <DrawerPrimitive.Title className="text-dialog font-semibold tracking-[-0.015em] text-[var(--weir-ink)]">{title}</DrawerPrimitive.Title>
            {description && (
              <DrawerPrimitive.Description className="mt-1 text-body text-[var(--weir-ink-3)]">{description}</DrawerPrimitive.Description>
            )}
            {children && <OverlayBody className="weir-drawer-body">{children}</OverlayBody>}
            {footer && <ActionGroup align="end" className="weir-overlay-footer">{footer}</ActionGroup>}
          </DrawerPrimitive.Content>
        </DrawerPrimitive.Popup>
      </DrawerPrimitive.Viewport>
    </>
  );
}

function DrawerContent(props: DrawerContentProps) {
  const generatedId = useId();
  return (
    <DrawerPrimitive.Portal>
      <DrawerLayer id={generatedId} {...props} />
    </DrawerPrimitive.Portal>
  );
}

export { Drawer, DrawerTrigger, DrawerClose, DrawerContent };

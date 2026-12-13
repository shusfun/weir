// Weir 轻提示：操作结果的短暂反馈。错误与需要核对的结果仍在页面内常驻显示。
// 抬高面板、圆角 12，从下方按轻快弹簧升起并淡入，退场只淡出。
import { Toast } from "@base-ui/react/toast";
import { XIcon } from "lucide-react";
import { useCallback, type ReactNode } from "react";
import { StatusLamp, type LampTone } from "./lamp";
import { CheckMark } from "./check-mark";

function ToastViewport({ formatText }: { formatText?: (text: string) => string }) {
  const { toasts } = Toast.useToastManager();
  return (
    <Toast.Portal>
      <Toast.Viewport className="fixed right-4 bottom-4 z-[60] flex w-[min(360px,calc(100vw-32px))] flex-col gap-2 outline-none">
        {toasts.map((toast) => {
          const title = typeof toast.title === "string" && formatText ? formatText(toast.title) : toast.title;
          const description = typeof toast.description === "string" && formatText ? formatText(toast.description) : toast.description;
          return (
            <Toast.Root
              key={toast.id}
              toast={toast}
              className="flex items-start gap-3 rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-[var(--weir-raised)] py-3 pr-2 pl-4 shadow-[0_8px_28px_-8px_var(--weir-shade-strong)] [transition:opacity_var(--weir-mid)_var(--weir-ease),translate_var(--weir-spring-dur)_var(--weir-spring)] data-[starting-style]:translate-y-2 data-[starting-style]:opacity-0 data-[ending-style]:opacity-0"
            >
              {/* 成功提示：圈和对勾依次画出；其他语气仍用指示灯 */}
              {toast.type === "ok" ? (
                <CheckMark circle className="mt-px size-4 shrink-0 text-[var(--weir-ok)]" />
              ) : (
                <StatusLamp tone={(toast.type as LampTone) || "info"} className="mt-1.5" />
              )}
              <div className="min-w-0 flex-1">
                <Toast.Title className="text-body font-semibold text-[var(--weir-ink)]">{title}</Toast.Title>
                <Toast.Description className="mt-1 text-meta text-[var(--weir-ink-3)]">{description}</Toast.Description>
              </div>
              <Toast.Close aria-label="关闭提示" className="weir-key weir-key-ghost -my-1 grid size-7 shrink-0 place-items-center rounded-full text-[var(--weir-ink-3)] touch:size-11">
                <XIcon className="size-4" />
              </Toast.Close>
            </Toast.Root>
          );
        })}
      </Toast.Viewport>
    </Toast.Portal>
  );
}

function ToastProvider({ children, formatText }: { children: ReactNode; formatText?: (text: string) => string }) {
  return (
    <Toast.Provider timeout={4000} limit={3}>
      {children}
      <ToastViewport formatText={formatText} />
    </Toast.Provider>
  );
}

// useToast 返回的函数在组件整个生命周期里不变（只依赖 Base UI 稳定的 add）：放进 effect 依赖时，
// 新提示出现引起的重新渲染不会让 effect 再跑一遍、再弹一次。
function useToast() {
  const { add } = Toast.useToastManager();
  return useCallback(
    (title: string, options: { description?: string; tone?: LampTone } = {}) => add({ title, description: options.description, type: options.tone ?? "ok" }),
    [add],
  );
}

export { ToastProvider, useToast };

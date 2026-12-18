// 选择文件：点按或拖入文件。升级拖入态磁性虚线高亮、文件已选中后的结构化文件名/大小展示条与轻量状态回馈。
// accept 与 maxBytes 不符时调 onError，不调 onFile；错误交给外层 Field 显示在下方。
import { useRef, useState, type ComponentProps, type ReactNode } from "react";
import { FileCheck2, FileUp, X } from "lucide-react";
import { cn } from "cn";
import { Button } from "./button";
import { CheckMark } from "./check-mark";
import { useMotionTier } from "./motion-tier";

function matches(file: File, accept?: string) {
  if (!accept) return true;
  const name = file.name.toLowerCase();
  return accept.split(",").map((a) => a.trim().toLowerCase()).some((a) => {
    if (!a) return false;
    if (a.startsWith(".")) return name.endsWith(a);
    if (a.endsWith("/*")) return file.type.startsWith(a.slice(0, -1));
    return file.type === a;
  });
}

function sizeText(n: number) {
  if (n >= 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MiB`;
  if (n >= 1024) return `${Math.round(n / 1024)} KiB`;
  return `${n} B`;
}

type FileSummary = { name: string; size?: number };

type FilePickerProps = Omit<ComponentProps<"button">, "onError" | "children"> & {
  accept?: string;
  maxBytes?: number;
  onFile: (file: File) => void;
  onError?: (message: string) => void;
  onClear?: () => void;
  file?: FileSummary | null;
  anyType?: boolean;
  children?: ReactNode;
};

function FilePicker({
  id,
  accept,
  maxBytes,
  onFile,
  onError,
  onClear,
  file: controlledFile,
  disabled,
  // anyType：accept 只用于文件对话框的默认筛选，不拦截别的类型（如没有扩展名的私钥文件）
  anyType = false,
  children = "选择文件，或拖到这里",
  className,
  ...props
}: FilePickerProps) {
  const tier = useMotionTier();
  const input = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const [picked, setPicked] = useState<FileSummary | null>(null);
  const [pickSeq, setPickSeq] = useState(0);
  const currentFile = controlledFile !== undefined ? controlledFile : picked;

  const take = (file?: File | null) => {
    if (!file) return;
    if (!anyType && !matches(file, accept)) {
      onError?.(`不支持这种文件（${file.name}）`);
      return;
    }
    if (maxBytes && file.size > maxBytes) {
      onError?.(`文件太大：${sizeText(file.size)}，最多 ${sizeText(maxBytes)}`);
      return;
    }
    setPicked({ name: file.name, size: file.size });
    setPickSeq((s) => s + 1);
    onFile(file);
  };

  const clear = () => {
    setPicked(null);
    if (input.current) input.current.value = "";
    onClear?.();
  };

  return (
    <div className="grid min-w-0 gap-[var(--weir-gap-7)]">
      <button
        type="button"
        id={id}
        data-slot="file-picker"
        data-over={over || undefined}
        data-has-file={currentFile ? "true" : undefined}
        disabled={disabled}
        className={cn(
          "weir-key weir-key-ghost relative flex min-h-11 w-full min-w-0 items-center gap-[var(--weir-gap-9)] rounded-[var(--weir-radius)] border border-dashed border-[var(--weir-line)] px-[var(--weir-space-3)] text-left text-body text-[var(--weir-ink-2)] [transition:border-color_var(--weir-fast)_var(--weir-ease),background-color_var(--weir-fast)_var(--weir-ease),scale_var(--weir-spring-dur)_var(--weir-spring)] hover:border-[var(--weir-input-line-hi)] disabled:pointer-events-none disabled:opacity-50 data-[over]:border-[var(--weir-accent)] data-[over]:bg-[var(--weir-accent-soft)] data-[over]:text-[var(--weir-accent-text)] [&_svg]:size-4 [&_svg]:shrink-0",
          tier !== "lite" && "data-[over]:scale-[1.01]",
          className,
        )}
        onClick={() => input.current?.click()}
        onDragEnter={(e) => {
          e.preventDefault();
          if (!disabled) setOver(true);
        }}
        onDragOver={(e) => {
          e.preventDefault();
          if (!disabled) setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setOver(false);
          if (!disabled) take(e.dataTransfer.files?.[0]);
        }}
        {...props}
      >
        <FileUp className={cn("transition-transform duration-[var(--weir-spring-dur)] ease-[var(--weir-spring)]", over && tier !== "lite" && "-translate-y-0.5 scale-110")} aria-hidden />
        <span className="min-w-0 flex-1 truncate">{over ? "松开以放入文件" : children}</span>
      </button>
      {currentFile && (
        <div
          data-slot="file-picker-summary"
          role="status"
          className="flex min-w-0 items-center gap-[var(--weir-gap-9)] rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-3)] py-[var(--weir-gap-7)] text-meta"
        >
          <FileCheck2 className="size-4 shrink-0 text-[var(--weir-ok-ink)]" aria-hidden />
          <span className="min-w-0 flex-1 truncate font-medium text-[var(--weir-ink)]" title={currentFile.name}>
            {currentFile.name}
          </span>
          {typeof currentFile.size === "number" && (
            <span className="weir-digits shrink-0 text-fine text-[var(--weir-ink-3)]">
              {sizeText(currentFile.size)}
            </span>
          )}
          <span className="inline-flex size-4 shrink-0 items-center justify-center text-[var(--weir-ok-ink)]" aria-hidden>
            <CheckMark key={pickSeq} animate={tier !== "lite" && pickSeq > 0} />
          </span>
          {(onClear || controlledFile === undefined) && !disabled && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label="移除已选文件"
              onClick={clear}
              className="-mr-1 rounded-full text-[var(--weir-ink-3)] hover:text-[var(--weir-ink)]"
            >
              <X />
            </Button>
          )}
        </div>
      )}
      <input
        ref={input}
        type="file"
        accept={accept}
        tabIndex={-1}
        aria-hidden
        className="hidden"
        onChange={(e) => {
          take(e.target.files?.[0]);
          e.target.value = "";
        }}
      />
    </div>
  );
}

export { FilePicker };
export type { FilePickerProps, FileSummary };

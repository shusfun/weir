// 主题图标与切换器：单个 SVG 四段三次曲线共用拓扑，在太阳、月亮与显示器之间连续变形；
// ThemeToggle 在支持 document.startViewTransition 的浏览器且仅 full 档下开启触发点扩散柔和扫光切换。
import type { ComponentProps, CSSProperties, MouseEvent } from "react";
import { flushSync } from "react-dom";
import { Button } from "./button";
import { useMotionTier } from "./motion-tier";

type ThemeMode = "light" | "dark" | "system";

const outlines: Record<ThemeMode, string> = {
  light: "M 18 12 C 18 15.3 15.3 18 12 18 C 8.7 18 6 15.3 6 12 C 6 8.7 8.7 6 12 6 C 15.3 6 18 8.7 18 12 Z",
  dark: "M 20 13 C 19 18 15 21 10 19 C 5 17 3 12 6 7 C 7 5 9 4 12 4 C 8 10 14 16 20 13 Z",
  system: "M 21 5 C 21 5 21 17 21 17 C 21 17 3 17 3 17 C 3 17 3 5 3 5 C 3 5 21 5 21 5 Z",
};
const rays = [
  "M12 1 L12 3",
  "M12 21 L12 23",
  "M1 12 L3 12",
  "M21 12 L23 12",
  "M4 4 L5 5",
  "M19 19 L20 20",
  "M4 20 L5 19",
  "M19 5 L20 4",
];

const modeMeta: Record<ThemeMode, { label: string; next: ThemeMode }> = {
  light: { label: "浅色", next: "dark" },
  dark: { label: "深色", next: "system" },
  system: { label: "跟随系统", next: "light" },
};

function ThemeIcon({ mode, className }: { mode: ThemeMode; className?: string }) {
  const pathStyle = (d: string) => ({ d: `path('${d}')` }) as CSSProperties;
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
      className={className ? `weir-theme-icon ${className}` : "weir-theme-icon"}
    >
      <path d={outlines[mode]} style={pathStyle(outlines[mode])} />
      {rays.map((d, i) => {
        const shape =
          mode === "light"
            ? d
            : mode === "system" && i === 1
              ? "M12 17 L12 21"
              : mode === "system" && i === 2
                ? "M8 21 L16 21"
                : "M12 12 L12 12";
        return <path key={i} d={shape} style={pathStyle(shape)} />;
      })}
    </svg>
  );
}

type ThemeToggleProps = Omit<ComponentProps<typeof Button>, "children" | "onClick"> & {
  mode: ThemeMode;
  onModeChange: (next: ThemeMode) => void;
  /** 可选同步更新 DOM 主题回调；在 full 档视图过渡内通过 flushSync 一并提交 */
  applyTheme?: (next: ThemeMode) => void;
  withLabel?: boolean;
};

type ViewTransitionDoc = Document & {
  startViewTransition?: (cb: () => void) => { ready: Promise<void>; finished: Promise<void> };
};

function ThemeToggle({
  mode,
  onModeChange,
  applyTheme,
  withLabel = false,
  variant,
  size,
  ...props
}: ThemeToggleProps) {
  const tier = useMotionTier();
  const current = modeMeta[mode];
  const nextInfo = modeMeta[current.next];

  const handleClick = (e: MouseEvent<HTMLButtonElement>) => {
    const next = current.next;
    const doc = typeof document !== "undefined" ? (document as ViewTransitionDoc) : null;
    if (tier !== "full" || !doc || typeof doc.startViewTransition !== "function") {
      onModeChange(next);
      applyTheme?.(next);
      return;
    }

    const rect = e.currentTarget.getBoundingClientRect();
    const x = e.clientX > 0 ? e.clientX : rect.left + rect.width / 2;
    const y = e.clientY > 0 ? e.clientY : rect.top + rect.height / 2;
    const maxR = Math.hypot(
      Math.max(x, window.innerWidth - x),
      Math.max(y, window.innerHeight - y),
    );

    const root = doc.documentElement;
    root.dataset.themeTransition = "radial";
    const vt = doc.startViewTransition(() => {
      flushSync(() => {
        onModeChange(next);
        applyTheme?.(next);
      });
    });

    void vt.ready.then(
      () => {
        root.animate(
          {
            clipPath: [`circle(0px at ${x}px ${y}px)`, `circle(${Math.ceil(maxR)}px at ${x}px ${y}px)`],
          },
          {
            duration: 400,
            easing: "cubic-bezier(0.16, 1, 0.3, 1)",
            pseudoElement: "::view-transition-new(root)",
          },
        );
      },
      () => {},
    );
    void vt.finished.finally(() => {
      delete root.dataset.themeTransition;
    });
  };

  return (
    <Button
      type="button"
      variant={variant ?? (withLabel ? "outline" : "ghost")}
      size={size ?? (withLabel ? "sm" : "icon-sm")}
      aria-label={`界面主题：${current.label}，点击切换为${nextInfo.label}`}
      title={`主题：${current.label}（点击切换为${nextInfo.label}）`}
      onClick={handleClick}
      {...props}
    >
      <ThemeIcon mode={mode} />
      {withLabel && <span>{current.label}</span>}
    </Button>
  );
}

export { ThemeIcon, ThemeToggle };
export type { ThemeMode, ThemeToggleProps };

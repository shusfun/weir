// 隐私显隐图标：睁眼（visible）↔ 闭眼（masked）共享曲线拓扑，在 motion.css 中连续形变。
import type { CSSProperties } from "react";
import { cn } from "cn";

export type PrivacyEyeIconProps = {
  /** 是否明文可见；不传时由 masked 决定 */
  visible?: boolean;
  /** 是否处于遮罩状态（闭眼）；当同时传入 visible 时以 visible 为准 */
  masked?: boolean;
  className?: string;
};

// 上下眼睑共用单段三次贝塞尔曲线，瞳孔共用四段闭合圆曲线，睫毛共用单段线段。
const upper = {
  open: "M 2 12 C 6 5 18 5 22 12",
  closed: "M 2 12 C 6 17 18 17 22 12",
};

const lower = {
  open: "M 2 12 C 6 19 18 19 22 12",
  closed: "M 2 12 C 6 17 18 17 22 12",
};

const pupil = {
  open: "M 15 12 C 15 13.7 13.7 15 12 15 C 10.3 15 9 13.7 9 12 C 9 10.3 10.3 9 12 9 C 13.7 9 15 10.3 15 12 Z",
  closed: "M 12 15.75 C 12 15.75 12 15.75 12 15.75 C 12 15.75 12 15.75 12 15.75 C 12 15.75 12 15.75 12 15.75 C 12 15.75 12 15.75 12 15.75 Z",
};

const lashes = [
  { open: "M 6.75 8.1 L 6.75 8.1", closed: "M 6.75 14.8 L 5.5 17.5" },
  { open: "M 12 6.75 L 12 6.75", closed: "M 12 15.75 L 12 19" },
  { open: "M 17.25 8.1 L 17.25 8.1", closed: "M 17.25 14.8 L 18.5 17.5" },
];

export function PrivacyEyeIcon({ visible, masked, className }: PrivacyEyeIconProps) {
  const isMasked = visible !== undefined ? !visible : Boolean(masked);
  const state = isMasked ? "closed" : "open";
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
      data-slot="privacy-eye-icon"
      data-masked={isMasked || undefined}
      className={cn("weir-privacy-icon", className)}
    >
      <path d={upper[state]} style={pathStyle(upper[state])} />
      <path d={lower[state]} style={pathStyle(lower[state])} />
      <path className="weir-privacy-icon-pupil" d={pupil[state]} style={pathStyle(pupil[state])} />
      {lashes.map((lash, i) => (
        <path key={i} className="weir-privacy-icon-lash" d={lash[state]} style={pathStyle(lash[state])} />
      ))}
    </svg>
  );
}

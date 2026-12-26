// 关系视图 3D 地球渲染档位配置（纯 TS，无 React/DOM/three 依赖，可直接 node --test）。
// 极致档（full）为满血体验：持续自转、双层大气、暗色着色器/sprite 辉光（零全屏 Bloom 后处理）、星空、实时晨昏线与夜光、弧线粒子流动、光柱脉冲、镜头飞行与进场推近全开。
// 均衡档（balanced）仍为 3D，但无自转/辉光/粒子/脉冲，交互或数据变化时 ≤30fps，静止即停。
// 省电档（lite）仍为 3D，纯 demand 单帧，零持续 rAF，零粒子/零自转，DPR ≤ 1。
import type { MotionTier } from "../../../../../packages/ui/src/motion.ts";

export type GlobeFrameMode = "continuous" | "active" | "demand";
export type GlobeAtmosphereMode = "dual" | "single" | "contour";
export type GlobeDayNightMode = "realtime" | "static" | "off";
export type GlobeStarfieldMode = "drift" | "static" | "off";
export type GlobeLandDensity = "high" | "medium" | "low";

export interface GlobeRenderProfile {
  tier: MotionTier;
  frameMode: GlobeFrameMode;
  continuousAnimation: boolean;
  /** 0 表示不限制（跟随 rAF 满帧） */
  maxFps: number;
  /** 弧线/自转等自动旋转速度（rad/s），0 为关闭 */
  autoRotateSpeed: number;
  /** 交互结束多少 ms 后恢复自转（0 = 不恢复） */
  autoRotateResumeMs: number;
  atmosphere: GlobeAtmosphereMode;
  /** 已停用全屏 Bloom 后处理（保持 false） */
  bloomInDark: boolean;
  /** 暗色主题着色器/sprite 柔光晕与信标辉光（仅单 pass 绘制，零全屏多 pass 开销） */
  glowInDark: boolean;
  starfield: GlobeStarfieldMode;
  dayNight: GlobeDayNightMode;
  landDensity: GlobeLandDensity;
  /** 陆地点阵目标点数（high ~18k，medium ~9k，low 复用 land-dots） */
  landTargetDots: number;
  arcParticles: boolean;
  arcParticleMaxPerArc: number;
  spikePulse: boolean;
  cameraFlyMs: number;
  introDollyMs: number;
  dprCap: number;
  antialias: boolean;
  inertia: boolean;
}

const PROFILES: Record<MotionTier, GlobeRenderProfile> = {
  full: {
    tier: "full",
    frameMode: "continuous",
    continuousAnimation: true,
    maxFps: 0,
    autoRotateSpeed: 0.045,
    autoRotateResumeMs: 3000,
    atmosphere: "dual",
    bloomInDark: false,
    glowInDark: true,
    starfield: "drift",
    dayNight: "realtime",
    landDensity: "high",
    landTargetDots: 40000,
    arcParticles: true,
    arcParticleMaxPerArc: 3,
    spikePulse: true,
    cameraFlyMs: 700,
    introDollyMs: 950,
    dprCap: 2,
    antialias: true,
    inertia: true,
  },
  balanced: {
    tier: "balanced",
    frameMode: "active",
    continuousAnimation: false,
    maxFps: 30,
    autoRotateSpeed: 0,
    autoRotateResumeMs: 0,
    atmosphere: "single",
    bloomInDark: false,
    glowInDark: false,
    starfield: "static",
    dayNight: "static",
    landDensity: "medium",
    landTargetDots: 20000,
    arcParticles: false,
    arcParticleMaxPerArc: 0,
    spikePulse: false,
    cameraFlyMs: 300,
    introDollyMs: 0,
    dprCap: 1.5,
    antialias: true,
    inertia: true,
  },
  lite: {
    tier: "lite",
    frameMode: "demand",
    continuousAnimation: false,
    maxFps: 0,
    autoRotateSpeed: 0,
    autoRotateResumeMs: 0,
    atmosphere: "contour",
    bloomInDark: false,
    glowInDark: false,
    starfield: "off",
    dayNight: "off",
    landDensity: "low",
    landTargetDots: 0,
    arcParticles: false,
    arcParticleMaxPerArc: 0,
    spikePulse: false,
    cameraFlyMs: 0,
    introDollyMs: 0,
    dprCap: 1,
    antialias: false,
    inertia: false,
  },
};

export function getGlobeRenderProfile(tier: MotionTier): GlobeRenderProfile {
  if (tier === "full") return PROFILES.full;
  if (tier === "lite") return PROFILES.lite;
  return PROFILES.balanced;
}

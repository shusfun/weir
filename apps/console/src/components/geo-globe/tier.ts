// 关系视图 3D 地球渲染档位配置（纯 TS，无 React/DOM/three 依赖，可直接 node --test）。
// 极致档（full）：高分矢量贴图（4096×2048）、有真实速率时大圆飞线粒子流动、镜头飞行与进场推近。
// 均衡档（balanced）：高分矢量贴图（4096×2048），无粒子流动，交互或数据变化时 ≤30fps，静止即停。
// 省电档（lite）：标准矢量贴图（2048×1024），纯 demand 单帧，零持续 rAF，零粒子，DPR ≤ 1。
import type { MotionTier } from "../../../../../packages/ui/src/motion.ts";

export type GlobeFrameMode = "continuous" | "active" | "demand";

export interface GlobeRenderProfile {
  tier: MotionTier;
  frameMode: GlobeFrameMode;
  continuousAnimation: boolean;
  /** 0 表示不限制（跟随 rAF 满帧） */
  maxFps: number;
  /** 程序化矢量底图等距柱状纹理宽度（高度为宽度的一半） */
  textureWidth: number;
  /** 仅在有真实速率 (> 0) 时渲染大圆飞线粒子流动 */
  arcParticles: boolean;
  arcParticleMaxPerArc: number;
  /** 镜头飞行过渡时长（ms），0 表示直接切换 */
  cameraFlyMs: number;
  /** 进场推近时长（ms），0 表示跳过 */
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
    textureWidth: 4096,
    arcParticles: true,
    arcParticleMaxPerArc: 3,
    cameraFlyMs: 650,
    introDollyMs: 850,
    dprCap: 2,
    antialias: true,
    inertia: true,
  },
  balanced: {
    tier: "balanced",
    frameMode: "active",
    continuousAnimation: false,
    maxFps: 30,
    textureWidth: 4096,
    arcParticles: false,
    arcParticleMaxPerArc: 0,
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
    textureWidth: 2048,
    arcParticles: false,
    arcParticleMaxPerArc: 0,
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

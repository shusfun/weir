// WebGL 能力探测：仅做一次性能力检查，探测完成后立即调用 WEBGL_lose_context 释放上下文槽位。
// 不可用时返回明确中文原因，由页面显示 Notice 并切换平面图。

export interface WebGLProbeResult {
  available: boolean;
  version: 2 | 1 | 0;
  software: boolean;
  renderer: string;
  reason: string;
}

let cachedProbe: WebGLProbeResult | null = null;

function isSoftwareRenderer(name: string): boolean {
  return /swiftshader|llvmpipe|software|mesa offscreen|warp/i.test(name);
}

export function probeWebGL(opts: { fresh?: boolean } = {}): WebGLProbeResult {
  if (cachedProbe && !opts.fresh) return cachedProbe;

  if (typeof document === "undefined" || typeof window === "undefined") {
    return {
      available: false,
      version: 0,
      software: false,
      renderer: "",
      reason: "当前运行环境不支持浏览器 WebGL",
    };
  }

  if (typeof WebGLRenderingContext === "undefined" && typeof WebGL2RenderingContext === "undefined") {
    cachedProbe = {
      available: false,
      version: 0,
      software: false,
      renderer: "",
      reason: "当前浏览器不支持 WebGL",
    };
    return cachedProbe;
  }

  let gl: WebGLRenderingContext | WebGL2RenderingContext | null = null;
  let version: 2 | 1 | 0 = 0;
  let canvas: HTMLCanvasElement | null = null;
  try {
    canvas = document.createElement("canvas");
    const attrs: WebGLContextAttributes = {
      alpha: false,
      antialias: false,
      powerPreference: "default",
    };
    gl = canvas.getContext("webgl2", attrs) as WebGL2RenderingContext | null;
    if (gl) {
      version = 2;
    } else {
      gl = (canvas.getContext("webgl", attrs) ||
        canvas.getContext("experimental-webgl", attrs)) as WebGLRenderingContext | null;
      if (gl) version = 1;
    }

    if (!gl || gl.isContextLost()) {
      cachedProbe = {
        available: false,
        version: 0,
        software: false,
        renderer: "",
        reason: "WebGL 上下文创建失败（浏览器可能已禁用硬件加速或显卡上下文已满）",
      };
      return cachedProbe;
    }

    let renderer = "";
    const dbg = gl.getExtension("WEBGL_debug_renderer_info");
    if (dbg) {
      const raw = gl.getParameter(dbg.UNMASKED_RENDERER_WEBGL);
      if (typeof raw === "string") renderer = raw;
    }

    cachedProbe = {
      available: true,
      version,
      software: isSoftwareRenderer(renderer),
      renderer,
      reason: "",
    };
    return cachedProbe;
  } catch (err) {
    cachedProbe = {
      available: false,
      version: 0,
      software: false,
      renderer: "",
      reason: err instanceof Error ? `WebGL 不可用：${err.message}` : "WebGL 不可用",
    };
    return cachedProbe;
  } finally {
    try {
      gl?.getExtension("WEBGL_lose_context")?.loseContext();
    } catch {
      // 忽略清理异常，不影响探测结果
    }
    if (canvas) {
      canvas.width = 0;
      canvas.height = 0;
    }
  }
}

export function clearWebGLProbeCache() {
  cachedProbe = null;
}

// 3D 地球自定义 GLSL 着色器集合（无 React 依赖）。
// 地表为风格化配色：NASA 贴图只作海陆掩码与夜面城市灯光来源；主光固定在相机左上方，真实昼夜只作淡阴影。
// 支持可选的 OONI 国家封锁率等距柱状叠加纹理（缺失区域透明，不着色成 0）。

export const EARTH_VERTEX_SHADER = /* glsl */ `
  varying vec2 vUv;
  varying vec3 vNormalWorld;
  varying vec3 vWorldPos;

  void main() {
    vUv = uv;
    vec4 worldPos = modelMatrix * vec4(position, 1.0);
    vWorldPos = worldPos.xyz;
    vNormalWorld = normalize(mat3(modelMatrix) * normal);
    gl_Position = projectionMatrix * viewMatrix * worldPos;
  }
`;

export const EARTH_FRAGMENT_SHADER = /* glsl */ `
  uniform sampler2D uDayMap;
  uniform sampler2D uNightMap;
  uniform sampler2D uOoniMap;
  uniform vec3 uSunDir;
  uniform vec3 uKeyDir;         // 相机相对的固定主光（左上方），保证任何时刻打开都有完整立体感
  uniform vec3 uOceanDeep;
  uniform vec3 uOceanLift;
  uniform vec3 uLandFill;
  uniform vec3 uRimColor;
  uniform vec3 uCityColor;
  uniform float uRimMix;
  uniform float uNightShade;    // 真实夜面压暗强度
  uniform float uNightBoost;    // 夜面城市灯光强度（亮色主题为 0）
  uniform float uHasTextures;
  uniform float uHasOoni;
  uniform float uDayNight;      // 1.0 叠加真实昼夜，0.0 关闭

  varying vec2 vUv;
  varying vec3 vNormalWorld;
  varying vec3 vWorldPos;

  void main() {
    vec3 N = normalize(vNormalWorld);
    vec3 V = normalize(cameraPosition - vWorldPos);
    vec3 K = normalize(uKeyDir);
    float ndv = clamp(dot(N, V), 0.0, 1.0);
    float shade = pow(clamp(dot(N, K) * 0.5 + 0.5, 0.0, 1.0), 1.35);

    // 贴图只用作海陆掩码与城市灯光来源，地表本身走风格化配色
    float landMask = 0.0;
    vec3 nightTex = vec3(0.0);
    if (uHasTextures > 0.5) {
      vec3 dayTex = texture2D(uDayMap, vUv).rgb;
      float blueExcess = dayTex.b - max(dayTex.r, dayTex.g) * 0.82;
      landMask = 1.0 - smoothstep(0.015, 0.14, blueExcess);
      nightTex = texture2D(uNightMap, vUv).rgb;
    }

    vec3 ocean = mix(uOceanDeep, uOceanLift, shade);
    vec3 land = mix(uOceanDeep, uLandFill, 0.3 + 0.7 * shade);
    vec3 color = mix(ocean, land, landMask);

    vec3 H = normalize(K + V);
    color += uRimColor * pow(max(dot(N, H), 0.0), 28.0) * 0.12 * (1.0 - landMask);

    if (uDayNight > 0.5) {
      float ndl = dot(N, normalize(uSunDir));
      float night = 1.0 - smoothstep(-0.16, 0.22, ndl);
      color *= 1.0 - night * uNightShade;
      float city = smoothstep(0.1, 0.62, dot(nightTex, vec3(0.35, 0.52, 0.13))) * landMask;
      color += uCityColor * city * night * uNightBoost;
    }

    float rim = pow(1.0 - ndv, 3.2);
    color = mix(color, uRimColor, rim * uRimMix);

    // OONI 国家封锁率着色叠加（透明像素保留原地表，缺失不着色成 0）
    if (uHasOoni > 0.5) {
      vec4 ooni = texture2D(uOoniMap, vUv);
      if (ooni.a > 0.01) {
        color = mix(color, ooni.rgb, clamp(ooni.a * 0.66, 0.0, 0.78));
      }
    }

    gl_FragColor = vec4(color, 1.0);
    #include <colorspace_fragment>
  }
`;

export const LAND_DOT_VERTEX_SHADER = /* glsl */ `
  uniform float uSize;
  uniform float uPixelRatio;
  uniform vec3 uKeyDir;
  varying float vFacing;
  varying float vKey;

  void main() {
    vec4 worldPos = modelMatrix * vec4(position, 1.0);
    vec3 n = normalize(worldPos.xyz);
    vFacing = dot(n, normalize(cameraPosition));
    vKey = clamp(dot(n, normalize(uKeyDir)) * 0.5 + 0.5, 0.0, 1.0);
    vec4 mvPos = viewMatrix * worldPos;
    gl_PointSize = uSize * uPixelRatio * (10.0 / max(1.0, -mvPos.z));
    gl_Position = projectionMatrix * mvPos;
  }
`;

export const LAND_DOT_FRAGMENT_SHADER = /* glsl */ `
  uniform vec3 uColor;
  uniform float uOpacity;
  varying float vFacing;
  varying float vKey;

  void main() {
    vec2 c = gl_PointCoord - vec2(0.5);
    float d = length(c);
    if (d > 0.5) discard;
    // 越靠近球缘越淡，背光侧略暗，点阵自带体积感
    float alpha = smoothstep(0.5, 0.26, d) * uOpacity * smoothstep(0.0, 0.32, vFacing) * (0.42 + 0.58 * vKey);
    if (alpha < 0.01) discard;
    gl_FragColor = vec4(uColor, alpha);
    #include <colorspace_fragment>
  }
`;

export const ATMOSPHERE_VERTEX_SHADER = /* glsl */ `
  varying vec3 vNormalWorld;
  varying vec3 vWorldPos;

  void main() {
    vec4 worldPos = modelMatrix * vec4(position, 1.0);
    vWorldPos = worldPos.xyz;
    vNormalWorld = normalize(mat3(modelMatrix) * normal);
    gl_Position = projectionMatrix * viewMatrix * worldPos;
  }
`;

export const ATMOSPHERE_FRAGMENT_SHADER = /* glsl */ `
  uniform vec3 uColor;
  uniform vec3 uSunDir;
  uniform float uIntensity;
  uniform float uPower;
  uniform float uSunBias; // 1.0 太阳面增强，0.0 均匀轮廓
  uniform float uEdge;    // 地球轮廓在壳面上对应的 rim 值：辉光在这里最亮，向壳外缘衰减到 0，不留硬边

  varying vec3 vNormalWorld;
  varying vec3 vWorldPos;

  void main() {
    vec3 N = normalize(vNormalWorld);
    vec3 V = normalize(cameraPosition - vWorldPos);
    float rim = max(0.0, dot(-N, V));
    float glow = pow(smoothstep(0.0, uEdge, rim), uPower) * (1.0 - smoothstep(uEdge, uEdge * 2.4, rim) * 0.85);
    float sunFactor = mix(1.0, 0.42 + 0.68 * smoothstep(-0.4, 0.85, dot(N, normalize(uSunDir))), uSunBias);
    float alpha = clamp(glow * uIntensity * sunFactor, 0.0, 0.92);
    gl_FragColor = vec4(uColor * alpha * 1.4, alpha);
    #include <colorspace_fragment>
  }
`;

export const LIGHT_HALO_FRAGMENT_SHADER = /* glsl */ `
  uniform vec3 uColor;
  uniform float uIntensity;
  uniform float uPower;
  uniform float uEdge;

  varying vec3 vNormalWorld;
  varying vec3 vWorldPos;

  void main() {
    vec3 N = normalize(vNormalWorld);
    vec3 V = normalize(cameraPosition - vWorldPos);
    float rim = max(0.0, dot(-N, V));
    // 贴着地球轮廓的一圈柔和蓝晕，向外平滑衰减，不留硬边
    float alpha = pow(smoothstep(0.0, uEdge, rim), uPower) * uIntensity;
    gl_FragColor = vec4(uColor, clamp(alpha, 0.0, 0.24));
    #include <colorspace_fragment>
  }
`;

export const STARFIELD_VERTEX_SHADER = /* glsl */ `
  attribute float aSize;
  attribute float aPhase;
  uniform float uTime;
  uniform float uDrift;
  uniform float uPixelRatio;

  varying float vTwinkle;

  void main() {
    vec4 mvPos = modelViewMatrix * vec4(position, 1.0);
    float tw = 0.72 + 0.28 * sin(uTime * 0.9 + aPhase);
    vTwinkle = mix(0.85, tw, uDrift);
    gl_PointSize = aSize * uPixelRatio * (18.0 / max(4.0, -mvPos.z));
    gl_Position = projectionMatrix * mvPos;
  }
`;

export const STARFIELD_FRAGMENT_SHADER = /* glsl */ `
  uniform vec3 uColor;
  uniform float uOpacity;
  varying float vTwinkle;

  void main() {
    vec2 c = gl_PointCoord - vec2(0.5);
    float d = length(c);
    if (d > 0.5) discard;
    float alpha = smoothstep(0.5, 0.08, d) * vTwinkle * uOpacity;
    gl_FragColor = vec4(uColor, alpha);
    #include <colorspace_fragment>
  }
`;

export const ARC_VERTEX_SHADER = /* glsl */ `
  attribute float aAlpha;
  varying vec3 vColor;
  varying float vAlpha;
  varying vec3 vWorldPos;

  void main() {
    vColor = color;
    vAlpha = aAlpha;
    vec4 worldPos = modelMatrix * vec4(position, 1.0);
    vWorldPos = worldPos.xyz;
    gl_Position = projectionMatrix * viewMatrix * worldPos;
  }
`;

export const ARC_FRAGMENT_SHADER = /* glsl */ `
  uniform float uOpacity;
  varying vec3 vColor;
  varying float vAlpha;
  varying vec3 vWorldPos;

  void main() {
    vec3 camDir = normalize(cameraPosition);
    vec3 posDir = normalize(vWorldPos);
    float facing = dot(posDir, camDir);
    // 背面弧线按与视线夹角淡出（与 FlightRoutes 背面 z < -0.05 淡出一致）
    float backFade = smoothstep(0.2, 0.52, facing);
    float alpha = vAlpha * uOpacity * backFade;
    if (alpha < 0.01) discard;
    gl_FragColor = vec4(vColor, alpha);
    #include <colorspace_fragment>
  }
`;

export const ARC_PARTICLE_VERTEX_SHADER = /* glsl */ `
  uniform float uSize;
  uniform float uPixelRatio;
  varying vec3 vColor;
  varying vec3 vWorldPos;

  void main() {
    vColor = color;
    vec4 worldPos = modelMatrix * vec4(position, 1.0);
    vWorldPos = worldPos.xyz;
    vec4 mvPos = viewMatrix * worldPos;
    gl_PointSize = uSize * uPixelRatio * (3.2 / max(1.2, -mvPos.z));
    gl_Position = projectionMatrix * mvPos;
  }
`;

export const ARC_PARTICLE_FRAGMENT_SHADER = /* glsl */ `
  uniform float uOpacity;
  uniform float uDark;
  varying vec3 vColor;
  varying vec3 vWorldPos;

  void main() {
    float facing = dot(normalize(vWorldPos), normalize(cameraPosition));
    float backFade = smoothstep(0.2, 0.5, facing);
    if (backFade < 0.01) discard;
    vec2 c = gl_PointCoord - vec2(0.5);
    float d = length(c);
    if (d > 0.5) discard;
    float core = exp(-d * d * 24.0);
    float halo = smoothstep(0.5, 0.0, d);
    float intensity = uDark > 0.5 ? (core * 0.98 + halo * halo * 0.36) : (core * 0.88 + halo * 0.28);
    float alpha = clamp(intensity * uOpacity * backFade, 0.0, 1.0);
    vec3 outCol = uDark > 0.5 ? mix(vColor, vec3(1.0), core * 0.25) : vColor;
    gl_FragColor = vec4(outCol, alpha);
    #include <colorspace_fragment>
  }
`;

export const GLOW_HALO_VERTEX_SHADER = /* glsl */ `
  attribute float aSize;
  uniform float uPixelRatio;
  varying vec3 vColor;
  varying vec3 vWorldPos;

  void main() {
    vColor = color;
    vec4 worldPos = modelMatrix * vec4(position, 1.0);
    vWorldPos = worldPos.xyz;
    vec4 mvPos = viewMatrix * worldPos;
    gl_PointSize = aSize * uPixelRatio * (3.5 / max(1.2, -mvPos.z));
    gl_Position = projectionMatrix * mvPos;
  }
`;

export const GLOW_HALO_FRAGMENT_SHADER = /* glsl */ `
  uniform float uOpacity;
  varying vec3 vColor;
  varying vec3 vWorldPos;

  void main() {
    float facing = dot(normalize(vWorldPos), normalize(cameraPosition));
    float backFade = smoothstep(0.04, 0.3, facing);
    if (backFade < 0.01) discard;
    vec2 c = gl_PointCoord - vec2(0.5);
    float d = length(c);
    if (d > 0.5) discard;
    float core = exp(-d * d * 18.0);
    float halo = pow(clamp(1.0 - d * 2.0, 0.0, 1.0), 2.5);
    float alpha = clamp((core * 0.52 + halo * 0.28) * uOpacity * backFade, 0.0, 0.72);
    gl_FragColor = vec4(vColor * (1.0 + core * 0.22), alpha);
    #include <colorspace_fragment>
  }
`;

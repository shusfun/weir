// 3D 地球自定义 GLSL 着色器集合（无 React 依赖）。
// 地表为程序化矢量等距柱状纹理（海面 + 经纬网 + 陆地 + 国界），叠加可选 OONI 国家异常率纹理；
// 节点采用贴面 SDF 同心双环（内实心圆 + 外同心环），屏幕空间亚像素抗锯齿。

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
  uniform sampler2D uMapTex;
  uniform sampler2D uOoniMap;
  uniform vec3 uKeyDir;
  uniform vec3 uRimColor;
  uniform float uRimOpacity;
  uniform float uShadeStrength;
  uniform float uHasOoni;

  varying vec2 vUv;
  varying vec3 vNormalWorld;
  varying vec3 vWorldPos;

  void main() {
    vec3 N = normalize(vNormalWorld);
    vec3 V = normalize(cameraPosition - vWorldPos);
    vec3 K = normalize(uKeyDir);

    vec3 color = texture2D(uMapTex, vUv).rgb;

    // 极克制的立体明暗：保持高对比矢量色阶不发灰
    float shade = clamp(dot(N, K) * 0.5 + 0.5, 0.0, 1.0);
    color *= mix(1.0 - uShadeStrength, 1.0, smoothstep(0.0, 1.0, shade));

    // OONI 国家封锁率着色叠加（透明像素保留原地表，缺失不着色成 0）
    if (uHasOoni > 0.5) {
      vec4 ooni = texture2D(uOoniMap, vUv);
      if (ooni.a > 0.01) {
        color = mix(color, ooni.rgb, clamp(ooni.a * 0.68, 0.0, 0.8));
      }
    }

    // 球边极细冷色轮廓（无厚重雾化大气光晕）
    float ndv = clamp(dot(N, V), 0.0, 1.0);
    float rim = smoothstep(0.18, 0.02, ndv);
    color = mix(color, uRimColor, rim * uRimOpacity);

    gl_FragColor = vec4(color, 1.0);
    #include <colorspace_fragment>
  }
`;

// 贴面同心双环节点：1 个 InstancedMesh 绘制全部客户端簇 / VPS 锚点 / 出口节点。
// aGeom: (innerRadius, ringOuterRadius, ringWidth, borderWidth)，单位为 quad 半宽 [0..1]
// aFlags: (dimFactor, nodeType)，nodeType: 0 = 普通实心圆+可选外环, 1 = VPS 锚点(高饱和强调色+反色细边), 2 = 未知状态(空心圆)
export const NODE_RING_VERTEX_SHADER = /* glsl */ `
  attribute vec4 aGeom;
  attribute vec2 aFlags;
  attribute vec3 aFillColor;
  attribute vec3 aRingColor;

  varying vec2 vLocal;
  varying vec3 vFillColor;
  varying vec3 vRingColor;
  varying vec4 vGeom;
  varying vec2 vFlags;
  varying vec3 vWorldPos;

  void main() {
    vLocal = position.xz;
    vFillColor = aFillColor;
    vRingColor = aRingColor;
    vGeom = aGeom;
    vFlags = aFlags;

    vec4 worldPos = modelMatrix * instanceMatrix * vec4(position, 1.0);
    vWorldPos = worldPos.xyz;
    gl_Position = projectionMatrix * viewMatrix * worldPos;
  }
`;

export const NODE_RING_FRAGMENT_SHADER = /* glsl */ `
  uniform vec3 uBackdropColor;
  uniform vec3 uAnchorEdgeColor;

  varying vec2 vLocal;
  varying vec3 vFillColor;
  varying vec3 vRingColor;
  varying vec4 vGeom;
  varying vec2 vFlags;
  varying vec3 vWorldPos;

  void main() {
    float facing = dot(normalize(vWorldPos), normalize(cameraPosition));
    float limbFade = smoothstep(0.06, 0.28, facing);
    if (limbFade < 0.01) discard;

    float d = length(vLocal);
    if (d > 1.0) discard;

    float innerR = vGeom.x;
    float outerR = vGeom.y;
    float ringW = vGeom.z;
    float borderW = vGeom.w;
    float dim = vFlags.x;
    float nodeType = vFlags.y;

    float aa = max(0.014, fwidth(d) * 1.1);

    vec3 outCol = vec3(0.0);
    float outAlpha = 0.0;

    // 外同心环（承载 / 中转 / VPS 外环）
    if (outerR > innerR + aa && ringW > 0.001) {
      float ringIn = outerR - ringW;
      float ringMask = smoothstep(ringIn - aa, ringIn + aa, d) * (1.0 - smoothstep(outerR - aa, outerR + aa, d));
      // 环内外轻分隔，保持重叠区域可读
      float gapOuter = outerR + borderW * 0.65;
      float gapIn = max(0.0, ringIn - borderW * 0.65);
      float ringGap = smoothstep(gapIn - aa, gapIn + aa, d) * (1.0 - smoothstep(gapOuter - aa, gapOuter + aa, d));
      if (ringGap > 0.01) {
        float gapA = ringGap * (nodeType > 0.5 && nodeType < 1.5 ? 0.52 : 0.28);
        outCol = uBackdropColor;
        outAlpha = gapA;
      }
      if (ringMask > 0.01) {
        float rAlpha = ringMask * (nodeType > 0.5 && nodeType < 1.5 ? 0.96 : 0.88);
        outCol = mix(outCol, vRingColor, ringMask);
        outAlpha = max(outAlpha, rAlpha);
      }
    }

    // 内圆（未知状态画空心环，不冒充健康实心）
    float isAnchor = nodeType > 0.5 && nodeType < 1.5 ? 1.0 : 0.0;
    float isUnknown = nodeType > 1.5 ? 1.0 : 0.0;
    float discEdgeR = innerR + borderW * (isAnchor > 0.5 ? 1.1 : 0.72);
    float edgeMask = 1.0 - smoothstep(discEdgeR - aa, discEdgeR + aa, d);
    float innerMask = 1.0 - smoothstep(innerR - aa, innerR + aa, d);

    if (edgeMask > 0.01 && isUnknown < 0.5) {
      vec3 edgeCol = isAnchor > 0.5 ? uAnchorEdgeColor : uBackdropColor;
      float edgeA = edgeMask * (isAnchor > 0.5 ? 0.92 : 0.42);
      outCol = mix(outCol, edgeCol, edgeMask * (1.0 - innerMask));
      outAlpha = max(outAlpha, edgeA);
    }

    if (innerMask > 0.01) {
      if (isUnknown > 0.5) {
        float strokeW = max(0.14, innerR * 0.44);
        float stroke = smoothstep(innerR - strokeW - aa, innerR - strokeW + aa, d) * innerMask;
        float fillA = innerMask * 0.16;
        outCol = mix(outCol, uBackdropColor, fillA);
        outCol = mix(outCol, vFillColor, stroke);
        outAlpha = max(outAlpha, max(fillA, stroke));
      } else {
        outCol = mix(outCol, vFillColor, innerMask);
        outAlpha = max(outAlpha, innerMask * (isAnchor > 0.5 ? 1.0 : 0.95));
      }
    }

    outAlpha *= limbFade * dim;
    if (outAlpha < 0.015) discard;
    gl_FragColor = vec4(outCol, clamp(outAlpha, 0.0, 1.0));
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
    if (facing <= 0.12) discard;
    float backFade = smoothstep(0.12, 0.42, facing);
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
  varying vec3 vColor;
  varying vec3 vWorldPos;

  void main() {
    float facing = dot(normalize(vWorldPos), normalize(cameraPosition));
    if (facing <= 0.12) discard;
    float backFade = smoothstep(0.12, 0.42, facing);
    if (backFade < 0.01) discard;
    vec2 c = gl_PointCoord - vec2(0.5);
    float d = length(c);
    if (d > 0.5) discard;
    float core = exp(-d * d * 24.0);
    float halo = smoothstep(0.5, 0.0, d);
    float alpha = clamp((core * 0.94 + halo * halo * 0.28) * uOpacity * backFade, 0.0, 1.0);
    gl_FragColor = vec4(vColor, alpha);
    #include <colorspace_fragment>
  }
`;

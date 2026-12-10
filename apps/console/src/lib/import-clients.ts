const enc = encodeURIComponent;
const b64 = (s: string) => btoa(unescape(enc(s)));

export type ClientPlatform = "windows" | "macos" | "linux" | "ios" | "android";

export const platformLabels: Record<ClientPlatform, string> = {
  windows: "Windows",
  macos: "macOS",
  linux: "Linux",
  ios: "iOS / iPadOS",
  android: "Android",
};

export interface ImportClient {
  name: string;
  platforms: string;
  target: string;
  href: (url: string, name: string) => string;
}

export function withTarget(url: string, target: string) {
  const result = new URL(url, location.origin);
  result.searchParams.set("target", target);
  return result.href;
}

// 导入构造只包装给定地址；动态订阅由调用方选择格式，已发布快照保持原地址。
export const importClients: ImportClient[] = [
  { name: "Clash Verge / Mihomo Party", platforms: "Windows · macOS · Linux", target: "clash", href: (u, n) => `clash://install-config?url=${enc(u)}&name=${enc(n)}` },
  { name: "FlClash", platforms: "Windows · macOS · Linux · Android", target: "clash", href: (u, n) => `flclash://install-config?url=${enc(u)}&name=${enc(n)}` },
  { name: "Clash Meta for Android", platforms: "Android", target: "clash", href: (u, n) => `clashmeta://install-config?url=${enc(u)}&name=${enc(n)}` },
  { name: "Stash", platforms: "iOS · macOS", target: "clash", href: (u, n) => `stash://install-config?url=${enc(u)}&name=${enc(n)}` },
  { name: "Surfboard", platforms: "Android", target: "surge", href: (u) => `surfboard:///install-config?url=${enc(u)}` },
  { name: "sing-box", platforms: "全平台", target: "singbox", href: (u, n) => `sing-box://import-remote-profile?url=${enc(u)}#${enc(n)}` },
  { name: "Hiddify", platforms: "全平台", target: "singbox", href: (u, n) => `hiddify://import/${enc(u)}#${enc(n)}` },
  { name: "Karing", platforms: "全平台", target: "singbox", href: (u, n) => `karing://install-config?url=${enc(u)}&name=${enc(n)}` },
  { name: "Shadowrocket", platforms: "iOS", target: "base64", href: (u, n) => `shadowrocket://add/sub://${b64(u)}?remark=${enc(n)}` },
  { name: "Quantumult X", platforms: "iOS", target: "quanx", href: (u, n) => `quantumult-x:///add-resource?remote-resource=${enc(JSON.stringify({ server_remote: [`${u}, tag=${n}`] }))}` },
  { name: "Surge", platforms: "iOS · macOS", target: "surge", href: (u, n) => `surge:///install-config?url=${enc(u)}&name=${enc(n)}` },
  { name: "Loon", platforms: "iOS", target: "loon", href: (u) => `loon://import?sub=${enc(u)}` },
  { name: "Egern", platforms: "iOS", target: "egern", href: (u, n) => `egern:///subscriptions/new?name=${enc(n)}&url=${enc(u)}` },
  { name: "Streisand", platforms: "iOS", target: "base64", href: (u, n) => `streisand://import/${enc(u)}#${enc(n)}` },
  { name: "V2Box", platforms: "iOS · Android", target: "base64", href: (u, n) => `v2box://install-sub?url=${enc(u)}&name=${enc(n)}` },
  { name: "v2rayNG", platforms: "Android", target: "base64", href: (u, n) => `v2rayng://install-config?url=${enc(u)}&name=${enc(n)}` },
  { name: "NekoBox", platforms: "Android", target: "base64", href: (u, n) => `sn://subscription?url=${enc(u)}&name=${enc(n)}` },
];

export function detectPlatform(ua = typeof navigator !== "undefined" ? navigator.userAgent : ""): ClientPlatform {
  const s = ua.toLowerCase();
  if (/iphone|ipad|ipod/.test(s)) return "ios";
  // iPadOS 桌面模式 UA 常带 Macintosh + 触控点
  if (/macintosh/.test(s) && typeof navigator !== "undefined" && navigator.maxTouchPoints > 1) return "ios";
  if (/android/.test(s)) return "android";
  if (/mac os x|macintosh/.test(s)) return "macos";
  if (/linux/.test(s)) return "linux";
  return "windows";
}

const recommendedNames: Record<ClientPlatform, string[]> = {
  windows: ["Clash Verge / Mihomo Party", "FlClash", "sing-box"],
  macos: ["Clash Verge / Mihomo Party", "Stash", "Surge"],
  linux: ["Clash Verge / Mihomo Party", "FlClash", "sing-box"],
  ios: ["Shadowrocket", "Stash", "Surge"],
  android: ["v2rayNG", "FlClash", "Clash Meta for Android"],
};

export function recommendedClientsFor(platform: ClientPlatform): ImportClient[] {
  const names = recommendedNames[platform];
  return names
    .map((name) => importClients.find((c) => c.name === name))
    .filter((c): c is ImportClient => Boolean(c));
}

// 全局隐私脱敏模式：持久化在 localStorage（键 weir-privacy-mask），支持跨标签页同步与无 Provider 回退。
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ComponentProps,
  type ReactNode,
} from "react";
import { Button, PrivacyEyeIcon } from "@weir/ui";

export const PRIVACY_STORAGE_KEY = "weir-privacy-mask";

const MASK_IPV4 = "•••.•••.•••.•••";
const MASK_IPV6 = "••••:••••:••••";
const MASK_HOST = "•••.•••";
const MASK_LABEL = "••••••";
const MASK_TOKEN = "••••••••";

const IGNORED_FILE_EXTS = new Set([
  "service", "socket", "timer", "target", "mount",
  "json", "yaml", "yml", "toml", "conf", "ini", "log", "txt", "md",
  "html", "htm", "css", "scss", "js", "mjs", "cjs", "ts", "tsx", "jsx",
  "go", "py", "sh", "bash", "db", "sqlite", "sql", "tar", "gz", "zip", "xz",
  "crt", "key", "pem", "pub", "exe", "bin", "map", "csv", "xml", "pdf",
  "png", "jpg", "jpeg", "gif", "svg", "webp", "woff", "woff2",
]);

const SENSITIVE_QUERY_KEYS = new Set(["token", "key", "secret", "password", "pass", "auth", "code"]);

function parseStoredMasked(raw: string | null): boolean {
  return raw === "1" || raw === "true";
}

function readStoredMasked(): boolean {
  if (typeof window === "undefined") return false;
  try {
    return parseStoredMasked(window.localStorage.getItem(PRIVACY_STORAGE_KEY));
  } catch {
    return false;
  }
}

let storeMasked = readStoredMasked();
const listeners = new Set<() => void>();
let storageBound = false;

function emitPrivacyChange() {
  for (const listener of listeners) listener();
}

function ensureStorageListener() {
  if (storageBound || typeof window === "undefined") return;
  storageBound = true;
  window.addEventListener("storage", (event) => {
    if (event.key !== PRIVACY_STORAGE_KEY && event.key !== null) return;
    const next = parseStoredMasked(event.key === null ? readStoredMasked() ? "true" : "false" : event.newValue);
    if (next !== storeMasked) {
      storeMasked = next;
      emitPrivacyChange();
    }
  });
}

function subscribePrivacy(listener: () => void): () => void {
  ensureStorageListener();
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function getPrivacySnapshot(): boolean {
  ensureStorageListener();
  return storeMasked;
}

function writeStoredMasked(next: boolean) {
  storeMasked = next;
  if (typeof window !== "undefined") {
    try {
      window.localStorage.setItem(PRIVACY_STORAGE_KEY, next ? "true" : "false");
    } catch {
      // 浏览器禁用本地存储时仅保留当前会话内存态
    }
  }
  emitPrivacyChange();
}

export interface PrivacyContextValue {
  masked: boolean;
  setMasked: (value: boolean | ((prev: boolean) => boolean)) => void;
  toggle: () => void;
}

const PrivacyContext = createContext<PrivacyContextValue | null>(null);

function useSyncedPrivacyState(): PrivacyContextValue {
  const masked = useSyncExternalStore(subscribePrivacy, getPrivacySnapshot, () => false);
  const setMasked = useCallback((value: boolean | ((prev: boolean) => boolean)) => {
    const next = typeof value === "function" ? value(storeMasked) : value;
    writeStoredMasked(Boolean(next));
  }, []);
  const toggle = useCallback(() => {
    writeStoredMasked(!storeMasked);
  }, []);
  return useMemo(() => ({ masked, setMasked, toggle }), [masked, setMasked, toggle]);
}

export function PrivacyProvider({ children }: { children: ReactNode }) {
  const value = useSyncedPrivacyState();
  return <PrivacyContext.Provider value={value}>{children}</PrivacyContext.Provider>;
}

/** 读取全局隐私隐藏状态；未包裹 PrivacyProvider 时安全回退到本地存储同步态。 */
export function usePrivacy(): PrivacyContextValue {
  const ctx = useContext(PrivacyContext);
  const fallback = useSyncedPrivacyState();
  return ctx ?? fallback;
}

const IPV4_EXACT_RE = /^(?:25[0-5]|2[0-4]\d|1?\d?\d)(?:\.(?:25[0-5]|2[0-4]\d|1?\d?\d)){3}(:\d{1,5})?(\/\d{1,2})?$/;
const BRACKET_IPV6_EXACT_RE = /^\[([0-9a-fA-F:]*:[0-9a-fA-F:]*)\](:\d{1,5})?(\/\d{1,3})?$/;
const BARE_IPV6_EXACT_RE = /^([0-9a-fA-F:]+)(\/\d{1,3})?$/;
const HOST_PORT_RE = /^([^:\s/]+):(\d{1,5})$/;
const SINGLE_HOSTNAME_RE = /^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/;
const MULTI_LABEL_HOST_RE = /^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,24}$/;
const URL_SCHEME_RE = /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//;
const EMBEDDED_URL_RE = /(?:https?|socks5h?|vless|vmess|trojan|hysteria2|hy2|tuic|ss|anytls):\/\/[^\s"'<>）)]+/gi;
const EMBEDDED_BRACKET_IPV6_RE = /\[([0-9a-fA-F:]*:[0-9a-fA-F:]*)\](:\d{1,5})?(\/\d{1,3})?/g;
const EMBEDDED_IPV4_RE = /(?<![vV\d.])(?:25[0-5]|2[0-4]\d|1?\d?\d)(?:\.(?:25[0-5]|2[0-4]\d|1?\d?\d)){3}(?!\.\d)(?::\d{1,5})?(?:\/\d{1,2})?/g;
const EMBEDDED_IPV6_RE = /(?<![:\w])(?:[0-9a-fA-F]{0,4}:){2,7}[0-9a-fA-F]{0,4}(?:\/\d{1,3})?(?![:\w])/g;
const EMBEDDED_HOST_RE = /(?<![@\w./•-])(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+(?:[a-zA-Z]{2,24})(?::\d{1,5})?(?![\w./-])/g;

function looksLikeIPv6(addr: string): boolean {
  if (!addr.includes(":")) return false;
  if (!/^[0-9a-fA-F:]+$/.test(addr)) return false;
  const colonCount = (addr.match(/:/g) ?? []).length;
  // 排除 12:34:56 这类仅含两个冒号且全为数字的时间字符串
  return addr.includes("::") || colonCount >= 3 || /[a-fA-F]/.test(addr);
}

function maskHostPart(host: string): string {
  const trimmed = host.trim();
  if (!trimmed) return host;
  if (IPV4_EXACT_RE.test(trimmed)) return MASK_IPV4;
  const bracket = trimmed.match(BRACKET_IPV6_EXACT_RE);
  if (bracket && looksLikeIPv6(bracket[1])) return `[${MASK_IPV6}]`;
  if (looksLikeIPv6(trimmed)) return `[${MASK_IPV6}]`;
  if (MULTI_LABEL_HOST_RE.test(trimmed)) return MASK_HOST;
  if (SINGLE_HOSTNAME_RE.test(trimmed)) return MASK_LABEL;
  return MASK_HOST;
}

/** 将 IPv4 / IPv6 / 公网域名主体脱敏为圆点，保留端口、协议前缀、路径与对象名称。 */
export function maskIPOrHost(value: string, masked: boolean): string {
  if (!masked || !value) return value;
  const trimmed = value.trim();
  if (!trimmed || trimmed === "未知") return value;

  if (URL_SCHEME_RE.test(trimmed)) {
    return maskURLStructure(trimmed, false);
  }

  const ipv4 = trimmed.match(IPV4_EXACT_RE);
  if (ipv4) {
    return `${MASK_IPV4}${ipv4[1] ?? ""}${ipv4[2] ?? ""}`;
  }

  const bracket = trimmed.match(BRACKET_IPV6_EXACT_RE);
  if (bracket && looksLikeIPv6(bracket[1])) {
    return `[${MASK_IPV6}]${bracket[2] ?? ""}${bracket[3] ?? ""}`;
  }

  const bareV6 = trimmed.match(BARE_IPV6_EXACT_RE);
  if (bareV6 && looksLikeIPv6(bareV6[1])) {
    return `${MASK_IPV6}${bareV6[2] ?? ""}`;
  }

  const hostPort = trimmed.match(HOST_PORT_RE);
  if (hostPort) {
    const [, h, port] = hostPort;
    if (MULTI_LABEL_HOST_RE.test(h) || SINGLE_HOSTNAME_RE.test(h)) {
      return `${MULTI_LABEL_HOST_RE.test(h) ? MASK_HOST : MASK_LABEL}:${port}`;
    }
  }

  if (MULTI_LABEL_HOST_RE.test(trimmed)) return MASK_HOST;
  if (SINGLE_HOSTNAME_RE.test(trimmed)) return MASK_LABEL;

  return maskSensitiveText(value, true);
}

export function formatHost(host: string | null | undefined, masked: boolean): string {
  if (!host || !host.trim()) return "未知";
  return maskIPOrHost(host.trim(), masked);
}

export function formatAddr(addr: string | null | undefined, masked: boolean): string {
  if (!addr || !addr.trim()) return "未知";
  return maskIPOrHost(addr.trim(), masked);
}

export function formatDisplayIP(ip: string | null | undefined, masked: boolean): string {
  if (!ip || !ip.trim()) return "未知";
  return maskIPOrHost(ip.trim(), masked);
}

function maskPathname(pathname: string, maskTokens: boolean): string {
  if (!maskTokens || !pathname || pathname === "/") return pathname;
  const segments = pathname.split("/");
  for (let i = 0; i < segments.length; i++) {
    const seg = segments[i];
    if (!seg) continue;
    const prev = i > 0 ? segments[i - 1].toLowerCase() : "";
    if ((prev === "sub" || prev === "subscribe" || prev === "token") && seg.length > 0) {
      segments[i] = MASK_TOKEN;
      continue;
    }
    if (/^[A-Za-z0-9_-]{16,}$/.test(seg) && /[A-Za-z]/.test(seg) && /\d/.test(seg)) {
      segments[i] = MASK_TOKEN;
    }
  }
  return segments.join("/");
}

function maskSearchParams(search: string, maskTokens: boolean): string {
  if (!maskTokens || !search) return search;
  const params = new URLSearchParams(search);
  let changed = false;
  for (const [k] of params.entries()) {
    if (SENSITIVE_QUERY_KEYS.has(k.toLowerCase())) {
      params.set(k, MASK_TOKEN);
      changed = true;
    }
  }
  if (!changed) return search;
  const out = params.toString();
  return out ? `?${out}` : "";
}

function maskURLStructure(url: string, maskTokens: boolean): string {
  if (/^vmess:\/\/[A-Za-z0-9+/=_-]+$/i.test(url.trim())) {
    return `vmess://${MASK_TOKEN}`;
  }
  if (url.startsWith("/")) {
    const qIdx = url.indexOf("?");
    const hIdx = url.indexOf("#");
    const endPath = qIdx >= 0 ? qIdx : hIdx >= 0 ? hIdx : url.length;
    const pathname = url.slice(0, endPath);
    const search = qIdx >= 0 ? url.slice(qIdx, hIdx >= 0 ? hIdx : url.length) : "";
    const hash = hIdx >= 0 ? url.slice(hIdx) : "";
    return `${maskPathname(pathname, maskTokens)}${maskSearchParams(search, maskTokens)}${hash}`;
  }
  try {
    const parsed = new URL(url);
    const hasAuth = Boolean(parsed.username || parsed.password);
    const auth = hasAuth ? (maskTokens ? `${MASK_LABEL}@` : `${parsed.username}${parsed.password ? ":•••" : ""}@`) : "";
    const host = parsed.hostname ? maskHostPart(parsed.hostname) : "";
    const port = parsed.port ? `:${parsed.port}` : "";
    const pathname = maskPathname(parsed.pathname, maskTokens);
    const search = maskSearchParams(parsed.search, maskTokens);
    return `${parsed.protocol}//${auth}${host}${port}${pathname}${search}${parsed.hash}`;
  } catch {
    return maskSensitiveText(url, true);
  }
}

/** 仅用于页面展示的 URL 脱敏（隐藏主机名与订阅 token）；点击复制时必须传真实 URL。 */
export function maskURLHost(url: string, masked: boolean): string {
  if (!masked || !url) return url;
  return maskURLStructure(url, true);
}

/** 替换通知详情、Toast、审计详情或标题中内嵌的 IP、主机名与 URL。 */
export function maskSensitiveText(text: string, masked: boolean): string {
  if (!masked || !text) return text;

  let out = text.replace(EMBEDDED_URL_RE, (match) => maskURLHost(match, true));
  out = out.replace(EMBEDDED_BRACKET_IPV6_RE, (match, addr: string, port?: string, cidr?: string) =>
    looksLikeIPv6(addr) ? `[${MASK_IPV6}]${port ?? ""}${cidr ?? ""}` : match,
  );
  out = out.replace(EMBEDDED_IPV4_RE, (match) => maskIPOrHost(match, true));
  out = out.replace(EMBEDDED_IPV6_RE, (match) => {
    const [addr, cidr] = match.split("/");
    if (!looksLikeIPv6(addr)) return match;
    return cidr ? `${MASK_IPV6}/${cidr}` : MASK_IPV6;
  });
  out = out.replace(EMBEDDED_HOST_RE, (match) => {
    const colonIdx = match.indexOf(":");
    const host = colonIdx >= 0 ? match.slice(0, colonIdx) : match;
    const port = colonIdx >= 0 ? match.slice(colonIdx) : "";
    const lastDot = host.lastIndexOf(".");
    const tld = lastDot >= 0 ? host.slice(lastDot + 1).toLowerCase() : "";
    if (IGNORED_FILE_EXTS.has(tld)) return match;
    return `${MASK_HOST}${port}`;
  });
  return out;
}

export function formatEdgeCandidateAddr(
  cand: { addr: string; port?: number | null },
  masked: boolean,
): string {
  const host = formatHost(cand.addr, masked);
  const port = typeof cand.port === "number" && Number.isFinite(cand.port) && cand.port > 0 ? Math.trunc(cand.port) : 0;
  if (port <= 0) {
    return host;
  }
  const bare = host.trim();
  const formattedHost = bare.includes(":") && !(bare.startsWith("[") && bare.endsWith("]")) ? `[${bare}]` : bare;
  return `${formattedHost}:${port}`;
}

export function formatEdgeCandidateLabel(
  cand: { label?: string | null; addr: string; port?: number | null },
  masked: boolean,
): string {
  const raw = cand.label?.trim() ?? "";
  const addr = cand.addr.trim();
  const port = typeof cand.port === "number" && Number.isFinite(cand.port) && cand.port > 0 ? Math.trunc(cand.port) : 0;
  const addrWithPort =
    port > 0
      ? addr.includes(":") && !(addr.startsWith("[") && addr.endsWith("]"))
        ? `[${addr}]:${port}`
        : `${addr}:${port}`
      : addr;
  if (!raw || raw === addr || raw === addrWithPort) {
    return formatEdgeCandidateAddr(cand, masked);
  }
  return maskSensitiveText(raw, masked);
}

export function maskJob<
  T extends {
    title: string;
    step?: string;
    error?: string;
    source?: string;
    progress?: { done: number; total: number; speed: number; source: string };
    logs?: { at: string; text: string }[];
  },
>(job: T | undefined | null, masked: boolean): T | undefined {
  if (!job) return undefined;
  if (!masked) return job;
  return {
    ...job,
    title: maskSensitiveText(job.title, true),
    ...(job.step !== undefined ? { step: maskSensitiveText(job.step, true) } : {}),
    ...(job.error !== undefined ? { error: maskSensitiveText(job.error, true) } : {}),
    ...(job.source !== undefined ? { source: maskSensitiveText(job.source, true) } : {}),
    ...(job.progress ? { progress: { ...job.progress, source: maskSensitiveText(job.progress.source, true) } } : {}),
    ...(job.logs ? { logs: job.logs.map((l) => ({ ...l, text: maskSensitiveText(l.text, true) })) } : {}),
  };
}

export type MaskedTextKind = "host" | "addr" | "ip" | "url" | "text";

export function MaskedText({
  value,
  kind = "text",
  fallback = "未知",
  className,
}: {
  value?: string | null;
  kind?: MaskedTextKind;
  fallback?: string;
  className?: string;
}) {
  const { masked } = usePrivacy();
  if (value == null || !value.trim()) {
    return <span className={className}>{fallback}</span>;
  }
  let formatted: string;
  switch (kind) {
    case "host":
      formatted = formatHost(value, masked);
      break;
    case "addr":
      formatted = formatAddr(value, masked);
      break;
    case "ip":
      formatted = formatDisplayIP(value, masked);
      break;
    case "url":
      formatted = maskURLHost(value, masked);
      break;
    default:
      formatted = maskSensitiveText(value, masked);
      break;
  }
  return (
    <span className={className} title={masked ? undefined : value}>
      {formatted}
    </span>
  );
}

export function PrivacyToggleButton({
  variant = "ghost",
  size = "icon-sm",
  className,
}: {
  variant?: ComponentProps<typeof Button>["variant"];
  size?: ComponentProps<typeof Button>["size"];
  className?: string;
}) {
  const { masked, toggle } = usePrivacy();
  const label = masked ? "隐私模式已开启：隐藏 IP 与地址，点击恢复显示" : "隐私模式已关闭：点击隐藏 IP 与地址";
  return (
    <Button
      type="button"
      variant={variant}
      size={size}
      className={className}
      aria-label={label}
      aria-pressed={masked}
      title={masked ? "隐私模式：已隐藏敏感地址（点击显示）" : "隐私模式：隐藏 IP 与敏感地址"}
      onClick={toggle}
    >
      <PrivacyEyeIcon masked={masked} />
    </Button>
  );
}

/** 隐私模式下为二维码叠加可点击揭开的半透明遮罩层，不改变 77px / 放大态容器尺寸。 */
export function MaskedQR({
  children,
  masked: maskedOverride,
  label = "点击查看",
  className,
}: {
  children: ReactNode;
  masked?: boolean;
  label?: string;
  className?: string;
}) {
  const { masked: globalMasked } = usePrivacy();
  const masked = maskedOverride ?? globalMasked;
  const [revealed, setRevealed] = useState(false);

  useEffect(() => {
    setRevealed(false);
  }, [masked]);

  const hidden = masked && !revealed;
  return (
    <span className={className ? `relative inline-grid place-items-center ${className}` : "relative inline-grid place-items-center"}>
      <span className={hidden ? "pointer-events-none select-none opacity-25 blur-[5px]" : "contents"} aria-hidden={hidden || undefined}>
        {children}
      </span>
      {hidden && (
        <button
          type="button"
          className="weir-ticket-qr-mask cursor-pointer"
          aria-label="二维码已隐藏，点击临时查看"
          onClick={(e) => {
            e.stopPropagation();
            setRevealed(true);
          }}
        >
          <span className="weir-ticket-qr-mask-default">
            <PrivacyEyeIcon masked />
            <span>{label}</span>
          </span>
        </button>
      )}
    </span>
  );
}

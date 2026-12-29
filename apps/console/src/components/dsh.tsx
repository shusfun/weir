// 托管的 dsh（DeepSeek Harness）：浮动窗口内嵌 dsh 原生界面（独立地址，只能从这里打开），
// 以及 dsh 的启用 / 子域名设置与版本管理。DeepSeek 的 Key 在 dsh 自己的设置里填写，Weir 不保存。
import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { useLocation } from "react-router-dom";
import { reopenDrafts, useDrafts } from "./draft-confirm";
import { unreadableDraftsText } from "../lib/drafts";
import { useQueryClient } from "@tanstack/react-query";
import { liveRefetch, useQuery } from "../lib/query";
import { ActionGroup, Badge, Button, CodeBlock, Collapsible, Dialog, DialogContent, DialogDescription, DialogTitle, DotPulse, DshFrame, Field, Form, Input, Notice, ScrollArea, SkeletonList, StatusLamp, SwitchField, useConfirm, useMotionTier, type DshGeometry } from "@weir/ui";
import { Bot, CircleHelp, Cloud, Download, Plus, RotateCcw, Star, Trash2, X } from "lucide-react";
import { api, ApiError } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { ActionsWait } from "./wait";
import { date } from "../lib/models";
import { drawerId, field, snapshot, subscribeContext, useConsoleContext } from "../lib/console-context";
import { currentNav } from "../shell/navigation";
import { useCloudflareSettings } from "./cloudflare-settings";
import { DshContextReporter } from "./dsh-context";
import { DSH_MIN_HEIGHT, DSH_MIN_WIDTH, clampDshWindowGeometry, defaultDshWindowGeometry, parseDshWindowGeometry, resolveDshPageLabel } from "./dsh-window-state";
import { State } from "./feedback";
import { JobLine, latestJob, useJobs, useStartedJob } from "./job";
import { Section } from "./system-settings";
import { formatHost, maskSensitiveText, usePrivacy } from "../lib/privacy";

export interface DshSettings {
  enabled: boolean;
  domain: string;
  version: string;
  previous?: string;
  auto_analyze: boolean;
}
interface DshInstalled {
  version: string;
  integrity: string;
  registry: string;
  installed_at: string;
}
export interface DshView {
  settings: DshSettings;
  status: { state: "stopped" | "starting" | "running" | "failed"; version?: string; error?: string; started_at?: string; logs: string[] };
  // waiting：还在「正在启动」的原因（如中心刚重启、在等 dsh 换上新的连接设置），不是错误
  waiting?: string;
  installed: DshInstalled[];
  unsupported: string;
  ready: boolean;
  generation?: number;
  desired_generation?: number;
  // Weir 插件：label 为期望加载的插件，loaded 为实际加载的插件，note / error 为没有加载的原因。
  plugin: { label: string; note: string; loaded: string; error: string; verified: boolean };
}

interface DshTicketCheckResponse {
  reached?: boolean;
  stage?: string;
  reason?: string;
  detail?: string;
  error?: string;
}

interface DshCfDnsResponse {
  hostname?: string;
  name?: string;
  ip?: string;
  content?: string;
  type?: string;
  proxied?: boolean;
}

// 打开窗口时附带的提示：notice 显示在窗口顶部。dsh 看到的页面与对象由各页面声明（见 lib/console-context.ts）。
export interface DshHint {
  notice: string;
  nodeId?: number;
  nodeName?: string;
}

const stateLabel: Record<string, [string, "ok" | "warn" | "bad" | "off" | "info"]> = {
  running: ["运行中", "ok"],
  starting: ["正在启动", "info"],
  failed: ["启动失败", "bad"],
  stopped: ["未运行", "off"],
};

export function useDsh(enabled = true) {
  // 已启用但还没在运行（刚保存、正在启动、刚重启）时 3 秒刷新一次；SSE 在线时退为 120s 慢校对
  return useQuery({
    queryKey: ["dsh"],
    queryFn: () => api("/admin/dsh") as Promise<DshView>,
    enabled,
    refetchInterval: (q) => liveRefetch(q.state.data?.settings.enabled && q.state.data.status.state !== "running" ? 3000 : 30000, 120_000),
  });
}

// 其他页面通过事件打开 dsh 窗口（例如节点上的「AI 调整」），附带上下文。
export function openDsh(hint?: DshHint) {
  window.dispatchEvent(new CustomEvent("weir:dsh-open", { detail: hint }));
}

// notReady 是 dsh 不能打开时的一句话原因（工具提示用）；窗口里显示的是 DshSetup 的步骤清单。
function notReady(v: DshView | undefined): string {
  if (!v) return "暂时无法读取 dsh 状态，请重试。";
  if (v.unsupported) return v.unsupported + "。";
  if (!v.settings.version) return "还没有下载 dsh。";
  if (!v.settings.domain || !v.settings.enabled) return "dsh 还没有启用。";
  switch (v.status.state) {
    case "starting":
      return "dsh 正在启动，稍等几秒。";
    case "failed":
      return "dsh 启动失败" + (v.status.error ? "：" + v.status.error : "") + "。";
    default:
      return "dsh 没有在运行。";
  }
}

// DshWindow：管理员在任何页面都有右下角入口，打开的是复用 @weir/ui DshFrame 的浮动窗口，不挡页面：
// 窗口可拖动标题栏移动、拖八边/角改大小、双击标题栏最大化（位置与大小记在本浏览器）。
// - 缩小：窗口收起成右下角胶囊（带草稿数；有草稿且极致档带呼吸点），dsh 继续在后台运行、对话不断；点一下恢复原样。
// - 关闭：30 分钟内软隐藏保留 iframe 与对话上下文，超时后自动释放；如需重置会话可点顶栏「+ 新对话」。
// dsh 没就绪时窗口里列出还差的步骤并就地完成。「让 dsh 起草」「AI 调整」也打开这里；窄屏（<=640px）为底部面板。
type WindowMode = "closed" | "open" | "min";
const SOFT_CLOSE_TTL_MS = 30 * 60 * 1000;
const geometryKey = "weir:dsh-window";

function loadGeometry(): DshGeometry {
  if (typeof window === "undefined") return defaultDshWindowGeometry(1280, 800, DSH_MIN_WIDTH, DSH_MIN_HEIGHT);
  let raw: string | null = null;
  try {
    raw = localStorage.getItem(geometryKey);
  } catch {
    // 本地存储不可用：使用默认位置
  }
  return parseDshWindowGeometry(raw, window.innerWidth, window.innerHeight, DSH_MIN_WIDTH, DSH_MIN_HEIGHT);
}

function saveGeometry(g: DshGeometry) {
  try {
    localStorage.setItem(geometryKey, JSON.stringify(g));
  } catch {
    // 记不住位置只是不方便，不影响使用
  }
}

function useCurrentDshPageLabel(): string | null {
  const { pathname } = useLocation();
  const [ctxPage, setCtxPage] = useState<string | undefined>(() => snapshot().page);
  useEffect(() => {
    const sync = () => setCtxPage(snapshot().page);
    sync();
    return subscribeContext(sync);
  }, [pathname]);
  return resolveDshPageLabel({
    snapshotPage: ctxPage,
    navLabel: currentNav(pathname, true)?.label,
    pathname,
  });
}

function DshHintObjectContext({ nodeId, nodeName }: { nodeId: number; nodeName?: string }) {
  useConsoleContext({ object: { type: "node", name: nodeName ?? "节点", id: nodeId } });
  return null;
}

const INTERACTIVE_SELECTOR =
  'button, a[href], input, select, textarea, label:has(input, [role="checkbox"], [role="radio"], [role="switch"]), [data-slot="input-group"], [data-slot="search-input"], [role="button"], [role="tab"], [role="combobox"], [role="switch"], [role="checkbox"], [role="radio"]';

// 检测到默认右下角位置下方存在可交互控件时，仅上移悬浮按钮避让，避免遮挡「全部清空」、搜索框等可点击元素。
function useFabDodge(fabRef: RefObject<HTMLButtonElement | null>, active: boolean) {
  useEffect(() => {
    if (!active) return;
    let rafId = 0;
    const apply = () => {
      rafId = 0;
      const fab = fabRef.current;
      if (!fab) return;
      const cs = getComputedStyle(fab);
      const bottomPx = parseFloat(cs.bottom) || 0;
      const rightPx = parseFloat(cs.right) || 0;
      const fabW = fab.offsetWidth || 45;
      const fabH = fab.offsetHeight || 45;
      const baseRight = window.innerWidth - rightPx;
      const baseLeft = baseRight - fabW;
      const baseBottom = window.innerHeight - bottomPx;
      const baseTop = baseBottom - fabH;
      const topbarBottom = document.querySelector(".topbar")?.getBoundingClientRect().bottom ?? 0;
      const minTop = Math.max(9, topbarBottom + 9);
      const maxLift = Math.max(0, Math.min(baseTop - minTop, window.innerWidth <= 640 ? 72 : 140));
      const pad = 5;
      const gap = 9;

      const findBlockingRect = (top: number, bottom: number): DOMRect | null => {
        const xs = [baseLeft + 2, (baseLeft + baseRight) / 2, baseRight - 2];
        const ys = [top + 2, (top + bottom) / 2, bottom - 2];
        let highest: DOMRect | null = null;
        for (const x of xs) {
          if (x < 0 || x > window.innerWidth) continue;
          for (const y of ys) {
            if (y < 0 || y > window.innerHeight) continue;
            const els = document.elementsFromPoint(x, y);
            for (const el of els) {
              if (el === fab || fab.contains(el)) continue;
              if (el.closest(".topbar, .rail, [data-slot='dialog-content'], [data-slot='sheet-content'], [data-slot='drawer-content']")) continue;
              const hit = el.closest(INTERACTIVE_SELECTOR) as HTMLElement | null;
              if (!hit || hit === fab || fab.contains(hit)) continue;
              if (hit.getAttribute("aria-hidden") === "true") continue;
              const hr = hit.getBoundingClientRect();
              if (hr.width === 0 || hr.height === 0) continue;
              if (hr.height > 120 || (window.innerWidth <= 640 && hr.width > window.innerWidth * 0.65 && hr.height > 72)) continue;
              if (hr.right + pad <= baseLeft || hr.left - pad >= baseRight || hr.bottom + pad <= top || hr.top - pad >= bottom) continue;
              if (!highest || hr.top < highest.top) highest = hr;
            }
          }
        }
        return highest;
      };

      let lift = 0;
      for (let i = 0; i < 8; i += 1) {
        const blocker = findBlockingRect(baseTop - lift, baseBottom - lift);
        if (!blocker) break;
        const nextLift = Math.min(maxLift, baseBottom - (blocker.top - gap));
        if (nextLift <= lift + 1 || nextLift >= maxLift) {
          lift = nextLift;
          break;
        }
        lift = nextLift;
      }

      if (lift > 0) {
        fab.style.translate = `0 -${Math.ceil(lift)}px`;
        fab.dataset.dodged = "true";
      } else {
        fab.style.translate = "";
        delete fab.dataset.dodged;
      }
    };

    const schedule = () => {
      if (rafId) return;
      rafId = window.requestAnimationFrame(apply);
    };

    schedule();
    window.addEventListener("scroll", schedule, { passive: true });
    window.addEventListener("resize", schedule, { passive: true });
    const main = document.querySelector(".shell-main");
    const mo = main && typeof MutationObserver !== "undefined" ? new MutationObserver(schedule) : null;
    if (main && mo) mo.observe(main, { childList: true, subtree: true });
    return () => {
      if (rafId) window.cancelAnimationFrame(rafId);
      window.removeEventListener("scroll", schedule);
      window.removeEventListener("resize", schedule);
      mo?.disconnect();
    };
  }, [fabRef, active]);
}

export function DshWindow() {
  const fabRef = useRef<HTMLButtonElement>(null);
  const dsh = useDsh();
  const { masked } = usePrivacy();
  const motionTier = useMotionTier();
  const pageLabel = useCurrentDshPageLabel();
  const [mode, setModeState] = useState<WindowMode>("closed");
  const modeRef = useRef<WindowMode>("closed");
  const setMode = (m: WindowMode) => {
    modeRef.current = m;
    setModeState(m);
  };
  const [geometry, setGeometry] = useState<DshGeometry>(loadGeometry);
  const [help, setHelp] = useState(false);
  const geometryRef = useRef<DshGeometry>(geometry);
  geometryRef.current = geometry;
  const saveTimerRef = useRef<number | null>(null);
  const [src, setSrc] = useState("");
  const [sessionSeq, setSessionSeq] = useState(0);
  const [ticketToken, setTicketToken] = useState("");
  const [iframeLoaded, setIframeLoaded] = useState(false);
  const [loadDiagnostic, setLoadDiagnostic] = useState<{ phase: "checking" | "stuck"; text: string } | null>(null);
  const [diagDismissed, setDiagDismissed] = useState(false);
  const [reconnectNotice, setReconnectNotice] = useState("");
  const [error, setError] = useState("");
  const [hint, setHint] = useState<DshHint | null>(null);
  const [mounted, setMounted] = useState(false);
  const ready = !!dsh.data?.ready;
  const currentGen = dsh.data?.generation;
  const desiredGen = dsh.data?.desired_generation;
  const draftsQuery = useDrafts();
  const draftCount = draftsQuery.data?.drafts.length ?? null;
  const pendingDrafts = draftsQuery.data?.drafts.length ?? 0;
  const unreadableHint = unreadableDraftsText(draftsQuery.data?.unreadableCount ?? 0);
  const ticketing = useRef(false);
  const boundGenerationRef = useRef<number | null>(null);
  const softCloseTimerRef = useRef<number | null>(null);

  function scheduleSaveGeometry(next: DshGeometry) {
    geometryRef.current = next;
    setGeometry(next);
    if (saveTimerRef.current !== null) window.clearTimeout(saveTimerRef.current);
    saveTimerRef.current = window.setTimeout(() => {
      saveTimerRef.current = null;
      saveGeometry(geometryRef.current);
    }, 120);
  }

  useEffect(() => () => {
    if (saveTimerRef.current !== null) {
      window.clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
      saveGeometry(geometryRef.current);
    }
  }, []);

  useEffect(() => {
    const onResize = () => {
      const cur = geometryRef.current;
      if (cur.max) return;
      const clamped = clampDshWindowGeometry(cur, window.innerWidth, window.innerHeight, DSH_MIN_WIDTH, DSH_MIN_HEIGHT);
      if (clamped.x !== cur.x || clamped.y !== cur.y || clamped.w !== cur.w || clamped.h !== cur.h) {
        geometryRef.current = clamped;
        setGeometry(clamped);
      }
    };
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  function cancelSoftCloseTimer() {
    if (softCloseTimerRef.current !== null) {
      window.clearTimeout(softCloseTimerRef.current);
      softCloseTimerRef.current = null;
    }
  }

  function teardownSession() {
    cancelSoftCloseTimer();
    setMounted(false);
    setSrc("");
    setTicketToken("");
    setIframeLoaded(false);
    setLoadDiagnostic(null);
    setDiagDismissed(false);
    setReconnectNotice("");
    boundGenerationRef.current = null;
    setError("");
    setHint(null);
  }

  async function ticket(reason?: string, resetSession = false) {
    // 票据一次性，同一次打开只领一张：重复领取会让 iframe 换地址重新加载。
    if (ticketing.current) return;
    ticketing.current = true;
    setError("");
    setLoadDiagnostic(null);
    setDiagDismissed(false);
    setIframeLoaded(false);
    setSrc("");
    setTicketToken("");
    if (resetSession) {
      setHint(null);
      setSessionSeq((n) => n + 1);
    }
    if (reason) setReconnectNotice(reason);
    try {
      // 每次连接都领取一次性票据；网关用它换会话，令牌不经过页面。同时告诉 dsh 管理员正在看哪里。
      const { url } = (await api("/admin/dsh/ticket", "POST", { drawer: drawerId() })) as { url: string };
      let token = "";
      try {
        token = new URL(url, window.location.origin).searchParams.get("t") || "";
      } catch {
        token = "";
      }
      boundGenerationRef.current = typeof dsh.data?.generation === "number" && dsh.data.generation > 0 ? dsh.data.generation : null;
      setTicketToken(token);
      setSrc(url);
    } catch (e) {
      setReconnectNotice("");
      setError(e instanceof ApiError && e.code === "dsh_not_running" ? notReady(dsh.data) : e instanceof Error ? e.message : "暂时无法打开 dsh，请重试。");
    } finally {
      ticketing.current = false;
    }
  }
  // show：30 分钟软隐藏内重新打开直接恢复既有 iframe 与对话上下文；首次或超时释放后重新连接。
  async function show(next?: DshHint | null) {
    cancelSoftCloseTimer();
    drawerId(true); // 这个标签的 dsh 会话：页面感知与界面导航都按它隔离
    if (next) setHint(next);
    const needConnect = !mounted || !src;
    setMounted(true);
    setMode("open");
    // 连接由下面的 effect 统一发起；这里只刷新状态，避免打开时用旧的「已就绪」。
    if (needConnect) await dsh.refetch();
  }
  function close() {
    setMode("closed");
    setHint(null);
    // 30 分钟软隐藏：保留 iframe 与对话上下文，超时后自动卸载释放资源。
    cancelSoftCloseTimer();
    softCloseTimerRef.current = window.setTimeout(() => {
      if (modeRef.current === "closed") {
        teardownSession();
      }
    }, SOFT_CLOSE_TTL_MS);
  }
  function startNewConversation() {
    cancelSoftCloseTimer();
    if (!ready) {
      void dsh.refetch();
      return;
    }
    void ticket("正在重置根会话并开启新对话…", true);
  }
  useEffect(() => {
    const onOpen = (e: Event) => void show((e as CustomEvent).detail);
    window.addEventListener("weir:dsh-open", onOpen);
    return () => {
      window.removeEventListener("weir:dsh-open", onOpen);
      cancelSoftCloseTimer();
    };
  }, []);
  // 打开窗口时，以及在窗口里配置好、dsh 刚就绪时，连上它
  useEffect(() => {
    if (mode !== "closed" && ready && !src && !error) void ticket();
  }, [mode, ready]);

  // 监测 dsh 实例 generation 变化：窗口挂载期间发生重启时提示并自动重领票据，防止旧 iframe 残留导致 SlotAssemblyError 白屏。
  useEffect(() => {
    if (!mounted || !ready || !src || typeof currentGen !== "number" || currentGen <= 0) return;
    if (boundGenerationRef.current === null) {
      boundGenerationRef.current = currentGen;
      return;
    }
    if (boundGenerationRef.current !== currentGen) {
      boundGenerationRef.current = currentGen;
      void ticket("检测到 dsh 进程已重启，正在自动重新建立连接…");
    }
  }, [mounted, ready, src, currentGen]);

  // 12 秒未触发 onLoad 时自动调 /admin/dsh/ticket-check 诊断真实卡点并给出非阻塞重试入口
  useEffect(() => {
    if (mode !== "open" || !src || iframeLoaded) return;
    let cancelled = false;
    const timer = window.setTimeout(async () => {
      if (cancelled) return;
      setDiagDismissed(false);
      setLoadDiagnostic({ phase: "checking", text: "页面加载超过 12 秒，正在诊断反代与网关连通性…" });
      try {
        if (!ticketToken) {
          setLoadDiagnostic({
            phase: "stuck",
            text: "未能识别一次性票据参数，请点击「重新连接」再次尝试。",
          });
          return;
        }
        const checkRes = (await api(`/admin/dsh/ticket-check?t=${encodeURIComponent(ticketToken)}`)) as DshTicketCheckResponse;
        if (cancelled) return;
        const explicitReason = checkRes.detail || checkRes.reason || checkRes.error || "";
        if (explicitReason) {
          setLoadDiagnostic({ phase: "stuck", text: explicitReason });
          return;
        }
        const host = dsh.data?.settings.domain || "dsh 子域名";
        if (checkRes.reached) {
          setLoadDiagnostic({
            phase: "stuck",
            text: `一次性票据已抵达中心网关，但浏览器未能完成「${host}」页面渲染。请检查反代是否转发 WebSocket / 响应头，或 dsh 正在重启中，可点击「重新连接」。`,
          });
        } else {
          setLoadDiagnostic({
            phase: "stuck",
            text: `票据尚未经「${host}」抵达中心网关。请核对 DNS 解析（如使用 Cloudflare 请设为灰云直连）、HTTPS 证书，以及反代是否已将该子域名（含 Host 与 X-Forwarded-Proto）转发到中心。`,
          });
        }
      } catch (e) {
        if (cancelled) return;
        setLoadDiagnostic({
          phase: "stuck",
          text: `诊断票据状态失败：${e instanceof Error ? e.message : String(e)}`,
        });
      }
    }, 12_000);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [mode, src, iframeLoaded, ticketToken, dsh.data?.settings.domain]);

  const restartingNotice =
    !reconnectNotice &&
    typeof currentGen === "number" &&
    typeof desiredGen === "number" &&
    desiredGen > 0 &&
    currentGen !== desiredGen
      ? "dsh 正在切换到新配置实例，稍后将自动重连…"
      : "";

  const fabLabel = (ready ? "打开 dsh" : "dsh：还没配置好，点开查看还差哪几步") + (unreadableHint ? `（${unreadableHint}）` : "");
  const fabTitle = ready
    ? [mounted && src ? "恢复上次 dsh 对话（30 分钟内保留）" : "", unreadableHint].filter(Boolean).join(" · ") || undefined
    : ["dsh 还没配置好：" + maskSensitiveText(notReady(dsh.data), masked), unreadableHint].filter(Boolean).join(" · ");
  const capsuleLabel = unreadableHint ? `dsh · 已缩小 · ${draftCount == null ? "未知" : `${draftCount} 份草稿`}（${unreadableHint}）` : undefined;
  const draftBtnText = pendingDrafts > 0 ? `${pendingDrafts} 份待确认${unreadableHint ? `（${unreadableHint}）` : ""}` : unreadableHint;
  useFabDodge(fabRef, mode === "closed");

  return (
    <>
      {mode === "closed" && (
        <Button ref={fabRef} className="dsh-fab weir-hit" size="icon-lg" aria-label={fabLabel} title={fabTitle} onClick={() => void show()}>
          <Bot />
          {!ready && dsh.data && <span className="absolute -top-0.5 -right-0.5 size-2.5 rounded-full bg-[var(--weir-warn)]" aria-hidden />}
          {ready && pendingDrafts > 0 && <span className="absolute -top-0.5 -right-0.5 min-w-4 rounded-full bg-[var(--weir-badge)] px-1 text-center text-fine font-semibold text-[var(--weir-badge-ink)]">{pendingDrafts}</span>}
        </Button>
      )}
      {drawerId() && <DshContextReporter open={mode !== "closed"} />}
      {mode === "open" && hint?.nodeId && <DshHintObjectContext nodeId={hint.nodeId} nodeName={hint.nodeName} />}
      {mounted && (
        <DshFrame className="dsh-shell-frame" title="dsh" ariaLabel="dsh" pageLabel={pageLabel}
          notice="密码、UUID、令牌不要贴进对话，到 Weir 的确认窗里填。" draftCount={draftCount} capsuleLabel={capsuleLabel}
          ready open={mode !== "closed"} collapsed={mode === "min"} onCollapsedChange={(next) => setMode(next ? "min" : "open")}
          onClose={close} geometry={geometry} onGeometryChange={scheduleSaveGeometry} minWidth={DSH_MIN_WIDTH} minHeight={DSH_MIN_HEIGHT}
          headerActions={
            <>
              {(pendingDrafts > 0 || unreadableHint) && (
                <Button size="xs" variant={pendingDrafts > 0 ? "default" : "outline"} className="whitespace-nowrap" onClick={reopenDrafts}>
                  {draftBtnText}
                </Button>
              )}
              {ready && <Button size="xs" variant="ghost" className="whitespace-nowrap" aria-label="开启新对话并重置根会话" title="新对话：重新连接并重置根会话" onClick={startNewConversation}><Plus />新对话</Button>}
              <Button size="icon-xs" variant="ghost" aria-label="怎么填 DeepSeek Key" aria-expanded={help} title="怎么填 DeepSeek Key" onClick={() => setHelp((v) => !v)}><CircleHelp /></Button>
            </>
          }
          hint={hint ? (
            <>
              <span className="min-w-0 flex-1">{maskSensitiveText(hint.notice, masked)}</span>
              <Button size="icon-xs" variant="ghost" aria-label="收起这条提示" onClick={() => setHint(null)}><X /></Button>
            </>
          ) : undefined}
          helpPanel={help ? keyHelp : undefined}
        >
          {!ready ? (
            <ScrollArea className="min-h-0 flex-1" viewportClassName="weir-focus-gutter p-3"><DshSetup view={dsh.data} /></ScrollArea>
          ) : error ? (
            <div className="stack p-3">
              <Notice tone="warn" role="status">{maskSensitiveText(error, masked)}</Notice>
              <div className="actions"><Button variant="outline" size="sm" onClick={() => void ticket()}><RotateCcw />重试</Button></div>
            </div>
          ) : src ? (
            <div className="relative flex min-h-0 flex-1 flex-col">
              {(reconnectNotice || restartingNotice) && (
                <div className="border-b border-[var(--weir-line-soft)] px-3 py-2">
                  <Notice tone="info" role="status">
                    {maskSensitiveText(reconnectNotice || restartingNotice, masked)}
                  </Notice>
                </div>
              )}
              {/* 非阻塞加载与 12s 诊断横幅：置于顶栏下方、绝不遮盖或锁死下方 iframe 交互 */}
              {!iframeLoaded && !diagDismissed && (
                <div
                  className="flex flex-col gap-2 border-b border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2"
                  role="status"
                  aria-live="polite"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <DotPulse
                        tone={loadDiagnostic?.phase === "stuck" ? "warn" : "accent"}
                        active={loadDiagnostic?.phase !== "stuck"}
                        label={
                          loadDiagnostic?.phase === "stuck"
                            ? "dsh 页面加载超时"
                            : loadDiagnostic?.phase === "checking"
                              ? "正在诊断加载卡点…"
                              : "正在连接 dsh…"
                        }
                      />
                    </div>
                    <ActionGroup wrap={false}>
                      <Button size="xs" variant="outline" onClick={() => void ticket()}>
                        <RotateCcw />
                        重新连接
                      </Button>
                      <Button size="xs" variant="ghost" onClick={() => void dsh.refetch()}>
                        刷新状态
                      </Button>
                      {loadDiagnostic && (
                        <Button size="icon-xs" variant="ghost" aria-label="收起加载诊断提示" onClick={() => setDiagDismissed(true)}>
                          <X />
                        </Button>
                      )}
                    </ActionGroup>
                  </div>
                  {loadDiagnostic ? (
                    <Notice tone={loadDiagnostic.phase === "stuck" ? "warn" : "info"}>
                      {maskSensitiveText(loadDiagnostic.text, masked)}
                    </Notice>
                  ) : (
                    <small className="text-[var(--weir-ink-3)]">
                      {motionTier === "lite"
                        ? "正在建立一次性网关会话并载入 dsh 界面，请稍候。"
                        : "正在经一次性票据建立网关会话；超过 12 秒未响应将自动诊断，期间不影响下方页面显示与操作。"}
                    </small>
                  )}
                </div>
              )}
              <iframe
                key={`${sessionSeq}:${src}`}
                title="dsh"
                src={src}
                className="min-h-0 w-full flex-1 border-0 bg-[var(--weir-well)]"
                sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-downloads allow-modals"
                allow="clipboard-write"
                referrerPolicy="no-referrer"
                onLoad={() => {
                  setIframeLoaded(true);
                  setLoadDiagnostic(null);
                  setDiagDismissed(false);
                  setReconnectNotice("");
                }}
              />
            </div>
          ) : <div className="p-3"><State loading /></div>}
        </DshFrame>
      )}
    </>
  );
}

// dsh 的「DeepSeek 账号登录」只接受本机回环地址（http://127.0.0.1:端口）作为登录回调，经 Weir 的 dsh 地址打开时
// dsh 会拒绝这次登录；所以在 Weir 里用 API Key。这是 dsh 的限制，不是 Weir 能绕过的。
const keyHelp = "在 dsh 的设置里选「API Key」，填 DeepSeek 开放平台（platform.deepseek.com）创建的 API Key。不要用「DeepSeek 账号登录」：dsh 只允许在它所在的机器上用账号登录，经 Weir 打开时会失败。Key 只保存在 dsh 里，Weir 不保存、也不会发给别处。";
type StepState = "done" | "current" | "todo";

// DshSetup：dsh 还差哪几步。只有当前这一步显示操作，做完自动进入下一步；做过的步骤保留一行结果。
export function DshSetup({ view }: { view?: DshView }) {
  const { masked } = usePrivacy();
  if (!view) return <State loading />;
  const set = view.settings;
  const steps: [string, StepState][] = [
    ["下载 dsh", set.version ? "done" : "current"],
    ["填写 dsh 地址并启用", !set.version ? "todo" : set.enabled && set.domain ? "done" : "current"],
    ["等待 dsh 启动", !(set.version && set.enabled && set.domain) ? "todo" : view.status.state === "running" ? "done" : "current"],
    ["在 dsh 里填 DeepSeek API Key", view.ready ? "current" : "todo"],
  ];
  return (
    <ol className="m-0 list-none space-y-3 p-0" aria-label="dsh 配置步骤">
      {view.unsupported && <li><Notice tone="warn">{view.unsupported}。</Notice></li>}
      <SetupStep n={1} title={steps[0][0]} state={steps[0][1]} done={set.version ? `已下载 ${set.version}` : ""}>
        <DshFetchStep blocked={!!view.unsupported} />
      </SetupStep>
      <SetupStep n={2} title={steps[1][0]} state={steps[1][1]} done={set.domain ? `已启用，地址 ${formatHost(set.domain, masked)}` : ""}>
        <DshAddressForm view={view} turnOn />
      </SetupStep>
      <SetupStep n={3} title={steps[2][0]} state={steps[2][1]} done="运行中">
        <DshStartStep view={view} />
      </SetupStep>
      <SetupStep n={4} title={steps[3][0]} state={steps[3][1]} done="">
        <small className="text-[var(--weir-ink-3)]">{keyHelp}</small>
      </SetupStep>
    </ol>
  );
}

function SetupStep({ n, title, state, done, children }: { n: number; title: string; state: StepState; done: string; children: ReactNode }) {
  return (
    <li className="stack rounded-[var(--weir-radius)] border border-[var(--weir-line)] p-3" aria-current={state === "current" ? "step" : undefined}>
      <div className="flex items-center gap-2">
        <Badge variant="soft" tone={state === "done" ? "ok" : state === "current" ? "info" : "neutral"}>{state === "done" ? "已完成" : state === "current" ? `第 ${n} 步` : "待完成"}</Badge>
        <strong className="text-body">{title}</strong>
        {state === "done" && done && <small className="min-w-0 truncate text-[var(--weir-ink-3)]">{done}</small>}
      </div>
      {state === "current" && children}
    </li>
  );
}

// DshFetchStep：下载推荐版本（Weir 插件已验证范围内最新的一个）；下载完自动设为当前版本。
function DshFetchStep({ blocked }: { blocked: boolean }) {
  const q = useQuery({ queryKey: ["dsh-releases"], queryFn: async () => (await api("/admin/dsh/releases")).releases as DshRelease[] });
  const jobs = useJobs("dsh");
  const started = useStartedJob();
  const client = useQueryClient();
  const [job, setJob] = useState<string | null>(null);
  const [releases, setReleases] = useState(false);
  const { run, isBusy } = useRowAction<string>();
  const pick = q.data?.find((r) => r.verified) ?? q.data?.[0];
  return (
    <div className="stack">
      {q.error ? <State error={q.error} onRetry={() => q.refetch()} /> : (
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" disabled={blocked || !pick || isBusy()} busy={isBusy()} busyText="正在开始…" onClick={() => pick && void run("fetch", async () => setJob(started((await api("/admin/dsh/fetch", "POST", { version: pick.version })).job.id)), `开始下载 dsh ${pick.version}`, { fail: "下载没有开始" })}>
            <Download />{pick ? `下载 dsh ${pick.version}` : "正在读取版本…"}
          </Button>
          <Button size="sm" variant="outline" disabled={blocked} onClick={() => setReleases(true)}>选择其他版本</Button>
          {pick && <small className="text-[var(--weir-ink-3)]">{pick.verified ? "Weir 插件已验证这个版本" : "这个版本超出 Weir 插件已验证的范围：只启用基础预设"}；首次下载还会装 Node.js，约需几分钟。</small>}
        </div>
      )}
      <JobLine id={job} job={latestJob(jobs.data, "dsh:")} idle="下载进度显示在这里" onFinish={() => void client.invalidateQueries({ queryKey: ["dsh"] })} />
      {releases && <DshReleases close={() => setReleases(false)} fetched={() => void client.invalidateQueries({ queryKey: ["dsh"] })} />}
    </div>
  );
}

// DshGatewayCheck：通过一次性票据与隐藏 iframe 验证浏览器经反代子域名能否连通中心 dsh 网关。
function DshGatewayCheck({ view }: { view: DshView }) {
  const { masked } = usePrivacy();
  const [probeSrc, setProbeSrc] = useState("");
  const [checking, setChecking] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  async function check() {
    if (!view.ready) {
      setResult({ ok: false, text: `中心侧 dsh 尚未就绪（${notReady(view)}），请等待上方状态变为「运行中」后再检查反代连通。` });
      return;
    }
    setChecking(true);
    setResult(null);
    setProbeSrc("");
    try {
      const { url } = (await api("/admin/dsh/ticket", "POST", { drawer: drawerId(true) })) as { url: string };
      const t = new URL(url).searchParams.get("t") || "";
      setProbeSrc(url);
      let reached = false;
      for (let i = 0; i < 10; i++) {
        await new Promise((r) => window.setTimeout(r, 500));
        const checkRes = (await api(`/admin/dsh/ticket-check?t=${encodeURIComponent(t)}`)) as { reached?: boolean };
        if (checkRes.reached) {
          reached = true;
          break;
        }
      }
      setResult(reached
        ? { ok: true, text: `反代连通正常：浏览器已成功经「${view.settings.domain}」连通中心 dsh 网关，可打开右下角窗口使用。` }
        : { ok: false, text: `中心侧 dsh 进程正常，但浏览器未能经「${view.settings.domain}」连回中心网关。请核对 DNS 解析、泛域名 HTTPS 证书，以及反代是否已把该地址（含 Host 与 X-Forwarded-Proto）转发到中心。` });
    } catch (e) {
      setResult({ ok: false, text: e instanceof Error ? e.message : "无法发起反代连通检查" });
    } finally {
      setProbeSrc("");
      setChecking(false);
    }
  }
  return (
    <div className="stack">
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" variant="outline" disabled={checking || !view.settings.domain} busy={checking} busyText="正在检查反代…" onClick={() => void check()}>检查反代连通</Button>
        {view.ready && <Button size="sm" variant="outline" onClick={() => openDsh()}><Bot />打开 dsh 窗口</Button>}
      </div>
      {probeSrc && <iframe title="dsh-gateway-probe" src={probeSrc} aria-hidden tabIndex={-1} className="pointer-events-none fixed -top-10 -left-10 h-px w-px border-0 opacity-0" sandbox="allow-scripts allow-same-origin" referrerPolicy="no-referrer" />}
      {result && <Notice tone={result.ok ? "ok" : "warn"}>{maskSensitiveText(result.text, masked)}</Notice>}
    </div>
  );
}

// DshStartStep：启用后由管理进程启动 dsh；失败时显示原因与最近日志，可以就地重启。
function DshStartStep({ view }: { view: DshView }) {
  const client = useQueryClient();
  const { masked } = usePrivacy();
  const { run, isBusy } = useRowAction({ refetch: () => client.invalidateQueries({ queryKey: ["dsh"] }) });
  const st = view.status;
  const [label, tone] = stateLabel[st.state] ?? stateLabel.stopped;
  return (
    <div className="stack">
      <div className="flex flex-wrap items-center gap-2">
        <StatusLamp tone={tone} />
        <span>中心进程：{label}</span>
        {st.error && <small className="min-w-0 flex-1 truncate text-[var(--weir-bad-ink)]" title={maskSensitiveText(st.error, masked)}>{maskSensitiveText(st.error, masked)}</small>}
        <Button className="ml-auto" size="sm" variant="outline" disabled={isBusy()} busy={isBusy()} busyText="正在重启…" onClick={() => void run("restart", () => api("/admin/dsh/restart", "POST"), "正在重启 dsh")}><RotateCcw />重启</Button>
      </div>
      {view.waiting && !st.error && <small className="text-[var(--weir-ink-3)]">{maskSensitiveText(view.waiting, masked)}</small>}
      {view.settings.enabled && view.settings.domain && <DshGatewayCheck view={view} />}
      <Collapsible title={`运行日志（最近 ${st.logs.length} 行，令牌已隐藏）`} defaultOpen={st.state === "failed"}>
        <CodeBlock className="block h-48 overflow-auto whitespace-pre text-meta">{st.logs.length ? maskSensitiveText(st.logs.join("\n"), masked) : "（还没有日志）"}</CodeBlock>
      </Collapsible>
    </div>
  );
}

function domainBelongsToZone(rawDomain: string, zoneName: string): boolean {
  const domain = rawDomain.trim().toLowerCase().replace(/\.$/, "");
  const zone = zoneName.trim().toLowerCase().replace(/\.$/, "");
  if (!domain || !zone || domain.includes(":")) return false;
  return domain !== zone && domain.endsWith("." + zone);
}

// DshAddressForm：dsh 地址、启用、后台分析，保存直接生效。turnOn：配置清单里默认勾上「启用」，填好地址一次保存。
function DshAddressForm({ view, turnOn }: { view: DshView; turnOn?: boolean }) {
  const client = useQueryClient();
  const { masked } = usePrivacy();
  const cf = useCloudflareSettings(true);
  const { run: runCfDns, isBusy: isCfDnsBusy } = useRowAction<string>();
  const saved = view.settings;
  const [draft, setDraft] = useState<DshSettings | null>(null);
  const [cfDnsResult, setCfDnsResult] = useState<{ tone: "ok" | "bad"; text: string } | null>(null);
  const v = draft ?? (turnOn ? { ...saved, enabled: true } : saved);
  const save = useFormAction(() => api("/admin/dsh/settings", "PUT", { ...v, domain: v.domain.trim() }), {
    ok: "已保存",
    fields: { invalid_dsh_domain: "domain" },
    onSuccess: () => {
      setDraft(null);
      void client.invalidateQueries({ queryKey: ["dsh"] });
    },
  });
  const showCfGreyDns =
    Boolean(cf.data?.enabled && cf.data.token_set && cf.data.zone_name) &&
    domainBelongsToZone(v.domain, cf.data!.zone_name);

  const handleCreateCfGreyDns = async () => {
    setCfDnsResult(null);
    let capturedError = "";
    const ok = await runCfDns(
      "dsh-cf-dns",
      async (track) => {
        try {
          const res = (await api("/admin/dsh/cf-dns", "POST", { domain: v.domain.trim() }, track)) as DshCfDnsResponse;
          const host = res.hostname || res.name || v.domain.trim();
          const ip = res.ip || res.content || "";
          setCfDnsResult({
            tone: "ok",
            text: `已创建 Cloudflare 灰云（DNS Only）记录：${host}${ip ? ` → ${ip}` : ""}`,
          });
          await client.invalidateQueries({ queryKey: ["cloudflare-settings"] });
          return res;
        } catch (e) {
          capturedError = e instanceof Error ? e.message : String(e);
          throw e;
        }
      },
      "已创建 Cloudflare 灰云记录",
      { fail: "创建 Cloudflare 灰云记录失败" },
    );
    if (!ok && capturedError) {
      setCfDnsResult({ tone: "bad", text: capturedError });
    }
  };

  useConsoleContext({ form: [field("dsh_domain", "dsh 地址", v.domain), field("dsh_enabled", "启用 dsh", v.enabled ? "是" : "否"), field("auto_analyze", "可疑事件自动分析", v.auto_analyze ? "是" : "否")] });
  return (
    <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
      <Field label="dsh 地址" name="domain" required={v.enabled} hint="与控制台同一个站点、不同的独立子域名（如 k3f9x2.你的域名）。在反代里把它转发到中心（与控制台相同的上游），中心按地址分流。">
        <div className="flex flex-wrap gap-2">
          <Input className="min-w-0 flex-1" autoComplete="off" data-1p-ignore data-lpignore="true" placeholder={masked ? "dsh.•••.•••" : "dsh." + siteOf(window.location.hostname)} value={v.domain} onChange={(e) => { setDraft({ ...v, domain: e.target.value }); setCfDnsResult(null); }} />
          <Button type="button" variant="outline" onClick={() => { setDraft({ ...v, domain: randomLabel() + "." + siteOf(window.location.hostname) }); setCfDnsResult(null); }}>随机生成</Button>
          {showCfGreyDns && (
            <Button
              type="button"
              variant="outline"
              disabled={save.busy || isCfDnsBusy()}
              busy={isCfDnsBusy("dsh-cf-dns")}
              busyText="正在创建…"
              title="在已启用的 Cloudflare 托管域名下创建灰云（DNS Only）A/AAAA 解析，不经过 CF 代理"
              onClick={() => void handleCreateCfGreyDns()}
            >
              <Cloud />
              一键创建 CF 灰云记录
            </Button>
          )}
        </div>
      </Field>
      {cfDnsResult && <Notice tone={cfDnsResult.tone}>{maskSensitiveText(cfDnsResult.text, masked)}</Notice>}
      <DshDomainGuide domain={v.domain} />
      <div className="settings-group">
        <SwitchField placement="end" label="启用 dsh" checked={v.enabled} onCheckedChange={(on) => setDraft({ ...v, enabled: on })} />
        <SwitchField placement="end" label="Laya 判为可疑的事件自动交给 dsh 分析" checked={v.auto_analyze} onCheckedChange={(on) => setDraft({ ...v, auto_analyze: on })} />
      </div>
      <div className="actions"><Button type="submit" busy={save.busy} busyText="正在保存…">保存</Button></div>
      {save.error && <Notice tone="bad">{save.error}</Notice>}
    </Form>
  );
}

// DshSettingsCard：系统设置里的 dsh：没配好时就是同一份步骤清单；配好后显示运行状态与地址、开关，并直接内嵌版本管理。
// 先回答「要不要用 AI 助手」：没开时只给一句说明和开关，打开后才展开配置步骤；
// 已运行时显示状态与地址。反代片段、版本与插件收进高级选项。
export function DshSettingsCard() {
  const q = useDsh();
  const [want, setWant] = useState(false);
  const set = q.data?.settings;
  const configured = !!set?.version && !!set.enabled && !!set.domain;
  const showSetup = configured || want || !!set?.version || !!set?.domain;
  return (
    <div className="stack">
      <Section title="dsh 服务与版本" description="AI 助手 dsh 在控制台右下角的窗口里对话、分析事件并生成待确认草稿。DeepSeek 的 Key 在 dsh 自己的设置里填写，Weir 不保存。">
        {q.isPending || q.error || !q.data ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : !showSetup ? (
          <div className="settings-group">
            <SwitchField placement="end" label="使用 AI 助手 dsh" description="打开后按步骤下载并填写地址；不用可以一直关着，基础功能不受影响" checked={false} onCheckedChange={(on) => setWant(on)} />
          </div>
        ) : !configured ? <DshSetup view={q.data} /> : (
          <div className="stack">
            <DshStartStep view={q.data} />
            <DshAddressForm view={q.data} />
          </div>
        )}
      </Section>
      {q.data && (q.data.installed.length > 0 || showSetup) && <Collapsible variant="section" title="高级：版本与插件" summary={set?.version ? `当前 ${set.version}` : "尚未下载"}>
        <DshVersions />
      </Collapsible>}
    </div>
  );
}

// siteOf 取控制台所在站点（粗略取最后两段，供占位与随机生成用；服务端按公共后缀表校验）。
function siteOf(host: string) {
  const parts = host.replace(/:\d+$/, "").split(".");
  return parts.length > 2 ? parts.slice(-2).join(".") : host;
}

function randomLabel() {
  const chars = "abcdefghijklmnopqrstuvwxyz0123456789";
  const bytes = crypto.getRandomValues(new Uint8Array(6));
  return Array.from(bytes, (b) => chars[b % chars.length]).join("");
}

// DshDomainGuide：DNS 与证书由管理员配置；可选的反代断开配置让浏览器显示原生错误页。Weir 不改反代。
function DshDomainGuide({ domain }: { domain: string }) {
  const { masked } = usePrivacy();
  const site = siteOf(domain.includes(".") ? domain : window.location.hostname);
  const displaySite = formatHost(site, masked);
  const displayDomain = domain ? formatHost(domain, masked) : "随机名." + displaySite;
  const snippet = `# dsh 站点（${displayDomain}）：把 404 改为直接断开连接
proxy_intercept_errors on;
error_page 404 = @drop;
location @drop { return 444; }

# 反代默认站点：未配置的域名同样断开
server {
    listen 443 ssl default_server;
    ssl_reject_handshake on;
}`;
  return (
    <Collapsible title="高级：DNS、证书与反代片段">
      <ul className="m-0 list-disc space-y-1 pl-5 text-body text-[var(--weir-ink-2)]">
        <li>证书用泛域名证书（*.{displaySite}），不要为这个子域名单独签证书：单独签发的名字会写进公开的证书透明日志。</li>
        <li>最好配泛解析（*.{displaySite}），让 dsh 子域名和任意不存在的子域名解析结果一样。</li>
        <li>dsh 子域名只出现在管理员页面里；登录页、公开页、订阅与错误信息里都不会出现。dsh 只监听本机回环，其他途径访问只会得到空的 404。</li>
        <li>可选：想让浏览器直接显示原生的连接错误，在反代的 dsh 站点里加入下面的配置（OpenResty / Nginx）。</li>
      </ul>
      <CodeBlock className="block overflow-auto whitespace-pre text-meta">{snippet}</CodeBlock>
    </Collapsible>
  );
}

interface DshRelease {
  version: string;
  published_at: string;
  tags?: string[];
  // 在 Weir 插件已验证的版本范围内
  verified?: boolean;
}

// DshVersions：与内核相同的版本管理：下载（官方摘要校验）、设为当前版本（切换前备份会话）、回退、删除。
export function DshVersions() {
  const confirm = useConfirm();
  const { masked } = usePrivacy();
  const q = useDsh();
  const jobs = useJobs("dsh");
  const [releases, setReleases] = useState(false);
  const { run: act, isBusy, waitFor } = useRowAction<string>({ refetch: q.refetch });
  const set = q.data?.settings;
  return (
    <Section sub title="已安装版本">
      {q.isPending || q.error || !q.data ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : (
        <div className="stack">
          <div className="flex flex-wrap items-center gap-2">
            <small className="text-[var(--weir-ink-3)]">{set?.version ? `当前版本 ${set.version}` : "尚未下载：第一次下载的版本会自动设为当前版本"}{set?.previous ? `，上一版本 ${set.previous}` : ""}</small>
            <Button size="sm" variant="outline" disabled={!!q.data.unsupported} onClick={() => setReleases(true)}><Download />拉取版本</Button>
            {set?.previous && q.data.installed.some((i) => i.version === set.previous) && (
              <Button size="sm" variant="outline" disabled={isBusy()} busy={isBusy("rollback")} busyText="正在回退…" onClick={() => void act("rollback", () => api("/admin/dsh/version", "PUT", { version: set.previous }), `已回退到 ${set.previous}`, { wait: { label: `正在备份会话并回退到 ${set.previous}` } })}><RotateCcw />回退到 {set.previous}</Button>
            )}
            <ActionsWait wait={waitFor("rollback") || q.data.installed.map((i) => waitFor("use:" + i.version)).find(Boolean) || null} />
          </div>
          {q.data.unsupported && <Notice tone="warn">{q.data.unsupported}。</Notice>}
          <JobLine job={latestJob(jobs.data, "dsh:")} idle="没有进行中的下载" onFinish={() => void q.refetch()} />
          {q.data.installed.length === 0 ? <small>尚未下载</small> : (
            <div className="flex flex-wrap gap-2">
              {q.data.installed.map((i) => (
                <span key={i.version} className="flex items-center gap-1 rounded-[var(--weir-radius)] border border-[var(--weir-line)] px-2 py-1" title={`${i.integrity.slice(0, 24)}… · 来自 ${maskSensitiveText(i.registry, masked)} · ${date(i.installed_at)}`}>
                  <code className="text-meta">{i.version}</code>
                  {set?.version === i.version ? <Badge variant="soft" tone="ok">当前</Badge> : (
                    <>
                      <Button size="xs" variant="ghost" disabled={isBusy()} busy={isBusy("use:" + i.version)} busyText="正在切换…" onClick={() => void act("use:" + i.version, () => api("/admin/dsh/version", "PUT", { version: i.version }), `已切换到 ${i.version}，dsh 正在重启`, { wait: { label: `正在备份会话并切换到 ${i.version}` } })}><Star />设为当前</Button>
                      <Button size="xs" variant="ghost" aria-label={"删除 " + i.version} disabled={isBusy()} busy={isBusy("del:" + i.version)} busyText="正在删除" onClick={async () => (await confirm({ title: `删除 dsh ${i.version}？`, confirmText: "删除", tone: "danger" })) && void act("del:" + i.version, () => api("/admin/dsh/versions/" + encodeURIComponent(i.version), "DELETE"), "已删除")}><Trash2 /></Button>
                    </>
                  )}
                </span>
              ))}
            </div>
          )}
          <PluginStatus view={q.data} />
        </div>
      )}
      {releases && <DshReleases close={() => setReleases(false)} fetched={() => void q.refetch()} />}
    </Section>
  );
}

// PluginStatus：Weir 插件的加载情况。插件随 Weir 发版适配；dsh 版本超出已验证范围时只启用基础预设、后台安全分析暂停。
function PluginStatus({ view }: { view: DshView }) {
  const p = view.plugin;
  return (
    <div className="stack rounded-[var(--weir-radius)] border border-[var(--weir-line)] p-3">
      <div className="flex flex-wrap items-center gap-2">
        <strong>Weir 插件</strong>
        {p.loaded ? <Badge variant="soft" tone="ok">{p.loaded}</Badge> : <Badge variant="soft" tone="warn">{p.verified ? "未加载" : "版本未验证"}</Badge>}
      </div>
      <small className="text-[var(--weir-ink-3)]">提供「Weir 助手」预设、控制台上下文、Weir 说明与 skill（调节点、写驱动、研判安全事件）。插件不可用时只启用基础预设，Weir 的工具照常可用。</small>
      {p.note && <Notice tone="warn">{p.note}</Notice>}
      {p.error && <Notice tone="bad">{p.error}</Notice>}
    </div>
  );
}

function DshReleases({ close, fetched }: { close: () => void; fetched: () => void }) {
  const q = useQuery({ queryKey: ["dsh-releases"], queryFn: async () => (await api("/admin/dsh/releases")).releases as DshRelease[] });
  const jobs = useJobs("dsh");
  const [job, setJob] = useState<string | null>(null);
  const started = useStartedJob();
  const { run, isBusy } = useRowAction<string>();
  const download = (version: string) => run(version, async () => setJob(started((await api("/admin/dsh/fetch", "POST", { version })).job.id)), `开始下载 dsh ${version}`, { fail: "下载没有开始" });
  return (
    <Dialog open onOpenChange={(o) => !o && close()}>
      <DialogContent size="lg">
        <DialogTitle>dsh · 上游版本</DialogTitle>
        <DialogDescription>来自 npm 官方源的 @deepseek-ai/dsh，任何版本都能装；超出 Weir 插件已验证范围的版本只启用基础预设、后台安全分析暂停。首次下载还会安装 Node.js 运行环境（可续传），需要几分钟；关掉窗口下载照常进行。</DialogDescription>
        <JobLine id={job} job={latestJob(jobs.data, "dsh:")} idle="点版本右侧的「下载」开始；进度显示在这里" onFinish={fetched} />
        {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} skeleton={<SkeletonList rows={5} lines={1} className="stack" rowClassName="flex items-center justify-between gap-2" />} /> : q.data.length === 0 ? <State empty="没有可用版本" /> : (
          // 版本列表在弹窗正文里，随弹窗正文一起滚动，不另设内层滚动区
          <ul className="group-list">
            {q.data.map((r) => (
              <li key={r.version} className="group-row flex items-center justify-between gap-2">
                <span className="flex flex-wrap items-center gap-2"><code>{r.version}</code>{(r.tags ?? []).map((t) => <Badge key={t} variant="soft" tone={t === "latest" ? "ok" : "neutral"}>{t}</Badge>)}{r.verified ? <Badge variant="soft" tone="ok">插件已验证</Badge> : <Badge variant="soft" tone="neutral" title="超出 Weir 插件已验证的范围：只启用基础预设，后台安全分析暂停">未验证</Badge>}<small className="text-[var(--weir-ink-3)]">{date(r.published_at)}</small></span>
                <Button size="sm" variant="outline" disabled={isBusy()} onClick={() => void download(r.version)}>下载</Button>
              </li>
            ))}
          </ul>
        )}
      </DialogContent>
    </Dialog>
  );
}

import {PublicGuestbook} from "../components/guestbook";
import {PublicSubscriptions,type PublicSubscriptionCard} from "../components/public-subscriptions";
import {GlobalAnnouncement} from "../components/global-announcement";
import { GuideButton } from "../components/guide";
import { useEffect, useState } from "react";
import { useQuery } from "../lib/query";
import {
  Activity,
  ArrowUpRight,
  Globe2,
  KeyRound,
  LogIn,
  QrCode,
} from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import {
  Badge,
  Button,
  Card,
  CardContent,
  CopyButton,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Field,
  Form,
  IconTile,
  Input,
  Meter,
  Notice,
  Sparkline,
  StatusLamp,
} from "@weir/ui";
import { api } from "../api";
import { State } from "../components/feedback";
import { useBrand, useDocumentTitle } from "../lib/brand";
import type { components } from "../lib/contracts/public.gen";
import "./public-page.css";

import {PublishedAnnouncement,type PublishedNotice} from "../components/published-announcement";

type PublicStatusBoardConfig = components["schemas"]["PublicStatusBoardConfig"];
type PublicStatusResponse = components["schemas"]["PublicStatusResponse"];

type PublishedPage = PublishedNotice & {
  title: string;
  description: string;
  notice: string;
  show_login: boolean;
  theme?: string;
  show_share?: boolean;
  guestbook?: {enabled:boolean;allow_anonymous:boolean};
  status_board?: PublicStatusBoardConfig;
  subscriptions?: PublicSubscriptionCard[];
  cards?: { title: string; description: string; slug: string }[];
};

const statusTokenStorageKey = (slug: string) => `weir:public-status-token:${slug}`;

function extractHashToken(): string {
  const rawHash = window.location.hash;
  if (!rawHash) return "";
  const stripped = rawHash.startsWith("#") ? rawHash.slice(1) : rawHash;
  if (!stripped) return "";
  const hashParams = new URLSearchParams(stripped);
  const token = hashParams.get("token")?.trim() ?? "";
  if (!token) return "";
  hashParams.delete("token");
  const rest = hashParams.toString();
  const cleanUrl = window.location.pathname + window.location.search + (rest ? "#" + rest : "");
  window.history.replaceState(null, "", cleanUrl);
  return token;
}

function readInitialStatusToken(slug: string): string {
  const fromHash = extractHashToken();
  if (fromHash) {
    try {
      sessionStorage.setItem(statusTokenStorageKey(slug), fromHash);
    } catch { /* 无存储权限时仅保留组件内存态 */ }
    return fromHash;
  }
  try {
    return sessionStorage.getItem(statusTokenStorageKey(slug)) ?? "";
  } catch {
    return "";
  }
}

function persistStatusToken(slug: string, token: string) {
  try {
    if (token) sessionStorage.setItem(statusTokenStorageKey(slug), token);
    else sessionStorage.removeItem(statusTokenStorageKey(slug));
  } catch { /* ignore */ }
}

type StatusFetchResult =
  | { kind: "ok"; data: PublicStatusResponse }
  | { kind: "unavailable" };

async function fetchPublicStatus(slug: string, token: string): Promise<StatusFetchResult> {
  const res = await fetch("/api/v1/pages/" + encodeURIComponent(slug) + "/status", {
    credentials: "same-origin",
    headers: token ? { "X-Weir-Status-Token": token } : {},
  });
  if (res.status === 404) {
    return { kind: "unavailable" };
  }
  if (!res.ok) {
    throw new Error("状态暂不可用");
  }
  const data = (await res.json()) as PublicStatusResponse;
  return { kind: "ok", data };
}

function formatObservedMinute(iso?: string | null): string {
  if (!iso) return "未知";
  const d = new Date(iso);
  if (Number.isNaN(+d)) return "未知";
  return d.toLocaleString("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

export function PublicPage() {
  const slug = location.pathname.slice(3);
  const query = useQuery({
    queryKey: ["public-page", slug],
    queryFn: () =>
      api("/pages/" + encodeURIComponent(slug)) as Promise<PublishedPage>,
    retry: false,
    refetchInterval: 30000,
  });
  const [qr, setQR] = useState(false),
    [copied, setCopied] = useState(false),
    [error, setError] = useState("");
  const page = !query.isError ? query.data : undefined;
  const pageURL = location.origin + "/p/" + encodeURIComponent(slug);
  const brand = useBrand();
  useDocumentTitle(page?.title || "公开页面");
  useEffect(() => {
    if (!copied) return;
    const timeout = setTimeout(() => setCopied(false), 2500);
    return () => clearTimeout(timeout);
  }, [copied]);
  // 复制反馈由 CopyButton 负责；页面另在下方显示一次“已复制”状态
  const copyProps = {
    value: pageURL,
    onCopied: () => {
      setCopied(true);
      setError("");
    },
    onError: () => setError("无法访问剪贴板，请通过二维码或浏览器地址栏分享。"),
  };
  return (
    <main className="published-page" data-theme={page?.theme || "violet"}>
      <header className="published-top">
        <a className="published-brand weir-press weir-hit relative" href={pageURL}>
          <Globe2 size={21} />
          <span>公开目录</span>
        </a>
        <div className="published-top-actions">
        <GuideButton />
        {page?.show_login && (
          <Button variant="outline" onClick={() => location.assign("/")}>
            <LogIn size={16} />
            登录
          </Button>
        )}
        </div>
      </header>
      {query.isPending ? (
        <Card>
          <CardContent>
            <State loading />
          </CardContent>
        </Card>
      ) : query.isError ? (
        <Card>
          <CardContent>
            <div className="stack">
              <h1>页面不可用</h1>
              <Notice tone="bad">{query.error.message}</Notice>
              <State error={query.error} onRetry={() => query.refetch()} />
            </div>
          </CardContent>
        </Card>
      ) : (
        page && (
          <>
            <section className="published-hero">
                            <h1>{page.title}</h1>
              {page.description && (
                <p className="published-description">{page.description}</p>
              )}
              {page.show_share && (
                <div className="published-actions">
                  <CopyButton {...copyProps}>复制页面地址</CopyButton>
                  <Button variant="outline" onClick={() => setQR(true)}>
                    <QrCode size={16} />
                    页面二维码
                  </Button>
                </div>
              )}
              {copied && <p role="status">页面地址已复制。</p>}
              {error && <Notice tone="bad">{error}</Notice>}
            </section>
            {!!page.subscriptions?.length&&<PublicSubscriptions items={page.subscriptions}/>}
            <GlobalAnnouncement audience="public"/>
            <PublishedAnnouncement notice={page} scope={slug}/>
            {page.status_board?.enabled && <PublicStatusBoard key={slug} slug={slug} config={page.status_board} />}
            {!!page.cards?.length && (
              <section
                className="published-directory"
                aria-labelledby="directory-title"
              >
                <div className="published-directory-heading">
                  <h2 id="directory-title">探索目录</h2>
                  <span>{page.cards.length} 个公开页面</span>
                </div>
                <div className="published-grid">
                  {page.cards.map((card) => (
                    <a
                      className="published-card-link"
                      key={card.slug}
                      href={"/p/" + encodeURIComponent(card.slug)}
                    >
                      <Card size="lg" className="published-card">
                        <CardContent className="published-card-body">
                          <IconTile size="lg" tone="soft">
                            <Globe2 />
                          </IconTile>
                          <h3>{card.title}</h3>
                          {card.description && <p>{card.description}</p>}
                          <span className="published-card-action">
                            查看页面
                            <ArrowUpRight size={16} />
                          </span>
                        </CardContent>
                      </Card>
                    </a>
                  ))}
                </div>
              </section>
            )}
            {page.guestbook?.enabled&&<PublicGuestbook slug={slug}/>}
<footer className="published-footer">{brand.name} · 公开内容</footer>
          </>
        )
      )}
      <Dialog open={qr && page?.show_share === true} onOpenChange={setQR}>
        <DialogContent className="published-qr">
          <DialogTitle>页面二维码</DialogTitle>
          <DialogDescription>仅分享当前公开页面地址。</DialogDescription>
          <QRCodeSVG value={pageURL} size={192} title="公开页面二维码" />
          <p className="break-all">{pageURL}</p>
          <CopyButton {...copyProps} icon={false}>复制页面地址</CopyButton>
        </DialogContent>
      </Dialog>
    </main>
  );
}

function PublicStatusBoard({ slug, config }: { slug: string; config: PublicStatusBoardConfig }) {
  const [token, setToken] = useState(() => readInitialStatusToken(slug));
  const [tokenInput, setTokenInput] = useState("");

  useEffect(() => {
    const syncHash = () => {
      const next = extractHashToken();
      if (next) {
        persistStatusToken(slug, next);
        setToken(next);
        setTokenInput("");
      }
    };
    syncHash();
    window.addEventListener("hashchange", syncHash);
    return () => window.removeEventListener("hashchange", syncHash);
  }, [slug]);

  const needTokenInput = config.require_token && !token;
  const statusQuery = useQuery({
    queryKey: ["public-status", slug, token],
    enabled: config.enabled && !needTokenInput,
    queryFn: () => fetchPublicStatus(slug, token),
    retry: false,
    refetchInterval: 60_000,
  });

  const heading = config.title || "节点状态";
  const applyToken = () => {
    const trimmed = tokenInput.trim();
    if (!trimmed) return;
    persistStatusToken(slug, trimmed);
    setToken(trimmed);
    setTokenInput("");
  };
  const clearToken = () => {
    persistStatusToken(slug, "");
    setToken("");
  };

  const renderTokenPrompt = (description: string) => (
    <Card>
      <CardContent className="stack gap-3">
        <Notice tone="info">{description}</Notice>
        <Form onSubmit={applyToken}>
          <div className="flex flex-wrap items-start gap-2">
            <Field label="状态看板访问令牌" className="min-w-0 flex-1 basis-56">
              <Input
                autoComplete="off"
                placeholder="输入访问令牌"
                value={tokenInput}
                onChange={(e) => setTokenInput(e.target.value)}
              />
            </Field>
            <Button type="submit" className="sm:mt-7" disabled={!tokenInput.trim()}>
              <KeyRound size={16} />查看状态
            </Button>
            {token && (
              <Button type="button" variant="ghost" className="sm:mt-7" onClick={clearToken}>
                清除令牌
              </Button>
            )}
          </div>
        </Form>
      </CardContent>
    </Card>
  );

  const res = statusQuery.data;
  const boardData = res?.kind === "ok" ? res.data : null;
  const gates = boardData?.gates ?? [];
  const showCpu = gates.some((g) => g.cpu_percent !== null);
  const showMem = gates.some((g) => g.mem_percent !== null);
  const showTraffic = gates.some((g) => g.traffic_state !== null || g.traffic_percent !== null);
  const showUptime = gates.some((g) => g.uptime_24h.length > 0);

  return (
    <section className="published-directory" aria-labelledby="status-board-title">
      <div className="published-directory-heading">
        <div className="published-section-title mb-0">
          <Activity size={18} />
          <h2 id="status-board-title">{boardData?.title || heading}</h2>
        </div>
        {boardData && <span>{gates.length} 个节点</span>}
      </div>

      {needTokenInput ? (
        renderTokenPrompt("该状态看板已启用令牌保护，请通过带 #token= 的完整链接访问，或在下方输入访问令牌。")
      ) : statusQuery.isPending ? (
        <Card>
          <CardContent>
            <State loading />
          </CardContent>
        </Card>
      ) : statusQuery.isError ? (
        <Card>
          <CardContent>
            <State detail="节点状态暂时无法读取，请稍后重试。" error={new Error("节点状态暂时无法读取，请稍后重试。")} onRetry={() => void statusQuery.refetch()} />
          </CardContent>
        </Card>
      ) : res?.kind === "unavailable" ? (
        config.require_token
          ? renderTokenPrompt("状态看板暂不可用或访问令牌无效，请核对令牌后重试。")
          : (
            <Card>
              <CardContent>
                <Notice tone="info">节点状态暂不可用。</Notice>
              </CardContent>
            </Card>
          )
      ) : boardData ? (
        <div className="stack gap-3">
          {gates.length === 0 ? (
            <Card>
              <CardContent>
                <p className="m-0 text-meta text-[var(--weir-ink-3)]">暂无展示中的节点。</p>
              </CardContent>
            </Card>
          ) : (
            <div className="published-grid">
              {gates.map((g, idx) => {
                const knownUptime = g.uptime_24h.filter((v): v is number => typeof v === "number" && Number.isFinite(v));
                const avgUptime = knownUptime.length > 0
                  ? knownUptime.reduce((sum, v) => sum + v, 0) / knownUptime.length
                  : null;
                return (
                  <Card key={`${g.public_label}-${idx}`}>
                    <CardContent className="stack gap-3">
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div className="min-w-0 stack gap-1">
                          <strong className="truncate text-headline font-semibold" title={g.public_label}>
                            {g.public_label}
                          </strong>
                          {g.region && (
                            <Badge variant="soft" tone="neutral" className="w-fit">
                              {g.region}
                            </Badge>
                          )}
                        </div>
                        <Badge variant="status" tone={g.online ? "ok" : "bad"}>
                          <StatusLamp tone={g.online ? "ok" : "bad"} />
                          {g.online ? "在线" : "离线"}
                        </Badge>
                      </div>

                      {showCpu && (
                        <div className="stack gap-1">
                          <div className="flex items-center justify-between text-fine">
                            <span className="text-[var(--weir-ink-3)]">CPU</span>
                            <span className="font-mono tabular-nums text-[var(--weir-ink-2)]">
                              {g.cpu_percent !== null ? `${g.cpu_percent.toFixed(1)}%` : "未知"}
                            </span>
                          </div>
                          <Meter value={g.cpu_percent} max={100} label={`${g.public_label} CPU`} />
                        </div>
                      )}

                      {showMem && (
                        <div className="stack gap-1">
                          <div className="flex items-center justify-between text-fine">
                            <span className="text-[var(--weir-ink-3)]">内存</span>
                            <span className="font-mono tabular-nums text-[var(--weir-ink-2)]">
                              {g.mem_percent !== null ? `${g.mem_percent.toFixed(1)}%` : "未知"}
                            </span>
                          </div>
                          <Meter value={g.mem_percent} max={100} label={`${g.public_label} 内存`} />
                        </div>
                      )}

                      {showTraffic && (
                        <div className="stack gap-1">
                          <div className="flex items-center justify-between text-fine">
                            <span className="text-[var(--weir-ink-3)]">
                              流量{g.traffic_state === "stale" ? "（非实时）" : ""}
                            </span>
                            <span className="font-mono tabular-nums text-[var(--weir-ink-2)]">
                              {g.traffic_percent !== null ? `${g.traffic_percent.toFixed(1)}%` : "未知"}
                            </span>
                          </div>
                          <Meter value={g.traffic_percent} max={100} label={`${g.public_label} 流量`} />
                        </div>
                      )}

                      {showUptime && (
                        <div className="flex items-center justify-between gap-3 pt-1">
                          <div className="stack gap-0.5">
                            <span className="text-fine text-[var(--weir-ink-3)]">24h 可用率</span>
                            <span className="font-mono text-meta tabular-nums text-[var(--weir-ink-2)]">
                              {avgUptime !== null ? `${(avgUptime * 100).toFixed(1)}%` : "未知"}
                            </span>
                          </div>
                          <Sparkline
                            values={g.uptime_24h}
                            tone={avgUptime === null ? "neutral" : avgUptime >= 0.99 ? "ok" : avgUptime >= 0.9 ? "warn" : "bad"}
                            label={`${g.public_label} 24 小时可用率`}
                            className="shrink-0"
                          />
                        </div>
                      )}
                    </CardContent>
                  </Card>
                );
              })}
            </div>
          )}
          <div className="flex flex-wrap items-center justify-between gap-2 text-fine text-[var(--weir-ink-3)]">
            <span>观测时间（分钟级）：{formatObservedMinute(boardData.observed_at)}</span>
            {config.require_token && token && (
              <Button type="button" size="xs" variant="ghost" onClick={clearToken}>
                更换令牌
              </Button>
            )}
          </div>
        </div>
      ) : null}
    </section>
  );
}

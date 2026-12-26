import { useFormGuard } from "../lib/dirty";
// 公开页面：匿名可访问的介绍页（/p/<slug>），展示已分享的订阅组卡片与留言板。
import { Link, Navigate, useNavigate, useSearchParams } from "react-router-dom";
import { useState } from "react";
import { useQuery } from "../lib/query";
import { Badge, Button, Card, CardContent, CheckboxField, CopyButton, CopyField, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, FormGrid, FormSection, Input, Notice, PageHeader, PageState, PhoneFrame, Readout, SectionHeader, Segmented, SkeletonList, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SortableList, StatusLamp, SwitchField, SwitchGroup, Textarea, useToast, useConfirm } from "@weir/ui";
import { ArrowUpRight, KeyRound, MessageSquare, Plus, Trash2 } from "lucide-react";
import { api, ApiError } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { State } from "../components/feedback";
import { GuestbookManager } from "../components/guestbook";
import type { Gate } from "../lib/core";
import type { Profile } from "../lib/subscriptions";
import { dataObject, useStringDialogParam } from "../components/object-link";
import { field, useConsoleContext } from "../lib/console-context";
import { formatHost, maskURLHost, usePrivacy } from "../lib/privacy";

import { serializePageCards, type PageCard } from "../lib/public-pages";
interface StatusBoardGate {
  gate_id: number;
  public_label: string;
  region: string;
}
interface StatusBoardConfig {
  enabled: boolean;
  title: string;
  require_token: boolean;
  has_token?: boolean;
  show_cpu: boolean;
  show_mem: boolean;
  show_traffic: boolean;
  show_uptime_24h: boolean;
  gates: StatusBoardGate[];
}
interface PageData {
  enabled: boolean;
  title: string;
  description: string;
  notice: string;
  notice_title: string;
  notice_type: string;
  notice_dismissible: boolean;
  show_login: boolean;
  theme: string;
  show_share: boolean;
  cards: PageCard[] | null;
  status_board?: StatusBoardConfig;
}
interface PageItem {
  id: number;
  slug: string;
  data: PageData;
}

const blankStatusBoard: StatusBoardConfig = {
  enabled: false,
  title: "",
  require_token: false,
  show_cpu: true,
  show_mem: true,
  show_traffic: true,
  show_uptime_24h: true,
  gates: [],
};
const blank: PageData = { enabled: false, title: "", description: "", notice: "", notice_title: "", notice_type: "info", notice_dismissible: true, show_login: true, theme: "violet", show_share: false, cards: [], status_board: blankStatusBoard };
import { SUBSCRIPTION_TARGETS } from "../lib/distribution-view";
const targets = SUBSCRIPTION_TARGETS;

export function PublicPagesPage() {
  const [params, setParams] = useSearchParams();
  const rawTab = params.get("tab");
  const detail = useStringDialogParam("page");
  const confirm = useConfirm();
  const toast = useToast();
  const q = useQuery({ queryKey: ["public-pages"], queryFn: async () => (await api("/admin/public-pages")).items as PageItem[] });
  const [edit, setEdit] = useState<PageItem | "new" | null>(null);
  const [guestbook, setGuestbook] = useState<PageItem | null>(null);
  const [preview, setPreview] = useState<number | null>(null);
  const [mintedToken, setMintedToken] = useState<{ slug: string; token: string } | null>(null);
  const { run, isBusy } = useRowAction<number>({ refetch: q.refetch });
  async function remove(p: PageItem) {
    if (!(await confirm({ title: `删除页面「${p.data.title}」？`, description: "它的留言会一并删除。", confirmText: "删除", tone: "danger" }))) return;
    await run(p.id, () => api("/admin/public-pages/" + p.id, "DELETE"), "页面已删除", { fail: "删除失败" });
  }
  useConsoleContext({ page: "公开页面", list: { total: q.data?.length ?? 0, items: (q.data ?? []).slice(0, 20).map((p) => ({ type: "page", name: p.data.title, key: p.slug })) } });
  if (rawTab === "clients") return <Navigate to="/system?tab=site&setting=clients" replace />;
  if (rawTab === "announcements") return <Navigate to="/system?tab=site&setting=announcements" replace />;
  return (
    <div className="stack">
      <PageHeader size="data" title="公开页面" description={q.data ? `${q.data.filter((p) => p.data.enabled).length} 个已发布 · ${q.data.filter((p) => !p.data.enabled).length} 个草稿` : "管理不用登录就能看的介绍页、分享卡片与留言板。"} actions={<Button onClick={() => setEdit("new")}><Plus />新建公开页</Button>} />
      {q.isPending || q.error ? (
        <State
          loading={q.isPending}
          error={q.error}
          onRetry={() => q.refetch()}
          skeleton={<Card><CardContent><SkeletonList rows={3} lines={2} className="stack" rowClassName="flex items-center justify-between gap-2" /></CardContent></Card>}
        />
      ) : q.data.length === 0 ? (
        <State empty="还没有公开页面" detail="公开页面是不用登录就能看的介绍页，可以展示分享的订阅组和留言板。点上方「新建公开页」开始。" />
      ) : (
        <PageBoard pages={q.data} selected={q.data.find((p) => p.id === preview) ?? q.data.find((p) => p.data.enabled) ?? q.data[0]} onSelect={setPreview} onEdit={setEdit} onGuestbook={setGuestbook} onRemove={(p) => void remove(p)} busy={isBusy} />
      )}
      {detail.value && (
        <Dialog open onOpenChange={(o) => !o && detail.close()}>
          <DialogContent size="xl">
            <DialogTitle>{q.data?.find((p) => p.slug === detail.value || String(p.id) === detail.value)?.data.title || "公开页面"}</DialogTitle>
            <DialogDescription>管理页面内容、分享与留言。</DialogDescription>
            <Segmented aria-label="公开页详情分区" value={params.get("detail_tab") || "content"} onValueChange={(value) => setParams((p) => { p.set("detail_tab", value); return p; }, { replace: true })} options={[["content", "内容"], ["share", "分享"]]} />
            <PublicPageDetailView key={detail.value} id={detail.value} tab={params.get("detail_tab") || "content"} />
          </DialogContent>
        </Dialog>
      )}
      {edit && (
        <PageForm
          value={edit}
          close={() => setEdit(null)}
          saved={(minted) => {
            setEdit(null);
            toast("已保存", { tone: "ok" });
            if (minted) setMintedToken(minted);
            void q.refetch();
          }}
        />
      )}
      {guestbook && <GuestbookManager page={{ id: guestbook.id, data: { ...guestbook.data } }} close={() => setGuestbook(null)} />}
      {mintedToken && <MintedStatusTokenDialog info={mintedToken} close={() => setMintedToken(null)} />}
    </div>
  );
}

export function PublicPageDetailView({ id, tab }: { id: string; tab: string }) {
  const navigate = useNavigate();
  const confirm = useConfirm();
  const toast = useToast();
  const q = useQuery({ queryKey: ["public-pages"], queryFn: async () => (await api("/admin/public-pages")).items as PageItem[] });
  const [edit, setEdit] = useState(false);
  const [guestbook, setGuestbook] = useState(false);
  const [mintedToken, setMintedToken] = useState<{ slug: string; token: string } | null>(null);
  const { run, isBusy } = useRowAction<number>({ refetch: q.refetch });
  const item = q.data?.find((p) => p.slug === id || String(p.id) === id);
  useConsoleContext({ object: item ? { type: "page", key: item.slug, name: item.data.title } : undefined, dialog: { title: "公开页详情" } });
  if (q.isPending) return <State loading />;
  if (q.error) return <State error={q.error} onRetry={() => void q.refetch()} />;
  if (!item) return <PageState kind="empty" title="没有这个公开页" detail="它可能已被删除，或你没有权限查看。" action={<Link to="/pages">返回公开页面</Link>} />;
  async function remove() {
    if (!(await confirm({ title: `删除页面「${item!.data.title}」？`, description: "它的留言会一并删除。", confirmText: "删除", tone: "danger" }))) return;
    const removed = await run(item!.id, () => api("/admin/public-pages/" + item!.id, "DELETE"), "页面已删除", { fail: "删除失败" });
    if (removed) navigate("/pages");
  }
  const cards = item.data.cards?.length;
  return (
    <section className="stack">
      <div className="flex flex-wrap gap-1.5">
        {item.data.enabled && <Button size="sm" variant="outline" render={<a href={"/p/" + item.slug} target="_blank" rel="noopener noreferrer" />}>打开<ArrowUpRight /></Button>}
        <Button size="sm" variant="outline" onClick={() => setGuestbook(true)}><MessageSquare />留言板</Button>
        <Button size="sm" variant="outline" onClick={() => setEdit(true)}>编辑</Button>
        <Button size="sm" variant="destructive" disabled={isBusy()} busy={isBusy(item.id)} busyText="正在删除" onClick={() => void remove()}><Trash2 />删除</Button>
      </div>
      {tab === "share" ? (
        <div className="grid gap-3 sm:grid-cols-2">
          <Readout label="公开地址" value={item.data.enabled ? `/p/${item.slug}` : null} caption={item.data.enabled ? "已发布" : "未发布时没有公开地址"} />
          <Readout label="允许复制地址与二维码" value={item.data.show_share ? "允许" : "不允许"} />
        </div>
      ) : (
        <div className="grid gap-3 sm:grid-cols-3">
          <Readout label="状态" value={item.data.enabled ? "已发布" : "草稿"} />
          <Readout label="地址" value={item.slug ? `/p/${item.slug}` : null} />
          <Readout label="订阅卡片" value={cards ?? null} />
          <Readout label="标题" value={item.data.title || null} />
          <Readout label="说明" value={item.data.description || null} />
          <Readout label="登录入口" value={item.data.show_login ? "显示" : "不显示"} />
          <Readout label="状态看板" value={item.data.status_board?.enabled ? `已开启（${item.data.status_board.gates?.length ?? 0} 台节点）` : "未开启"} />
        </div>
      )}
      {edit && (
        <PageForm
          value={item}
          close={() => setEdit(false)}
          saved={(minted) => {
            setEdit(false);
            toast("已保存", { tone: "ok" });
            if (minted) setMintedToken(minted);
            void q.refetch();
          }}
        />
      )}
      {guestbook && <GuestbookManager page={{ id: item.id, data: { ...item.data } }} close={() => setGuestbook(false)} />}
      {mintedToken && <MintedStatusTokenDialog info={mintedToken} close={() => setMintedToken(null)} />}
    </section>
  );
}

function PageBoard({ pages, selected, onSelect, onEdit, onGuestbook, onRemove, busy }: { pages: PageItem[]; selected: PageItem; onSelect: (id: number) => void; onEdit: (p: PageItem) => void; onGuestbook: (p: PageItem) => void; onRemove: (p: PageItem) => void; busy: (id: number) => boolean }) {
  const { masked } = usePrivacy();
  const [device, setDevice] = useState("phone");
  return (
    <div className="public-page-board" data-device={device}>
      <div className="stack">
        {pages.map((p) => {
          const active = p.id === selected.id;
          const url = `${location.origin}/p/${p.slug}`;
          return (
            <Card key={p.id} {...dataObject({ type: "page", key: p.slug })} data-selected={active || undefined} className={active ? "border-[var(--weir-accent)]" : undefined}>
              <CardContent className="space-y-3">
                <button
                  type="button"
                  aria-pressed={active}
                  onClick={() => onSelect(p.id)}
                  className="weir-press flex min-h-[var(--weir-tap)] touch:min-h-[var(--weir-tap-touch)] w-full cursor-pointer items-center justify-between gap-2 border-0 bg-transparent p-0 text-left text-inherit"
                >
                  <strong className="truncate text-headline font-semibold">{p.data.title || "未命名页面"}</strong>
                  <Badge variant="status" tone={p.data.enabled ? "ok" : "neutral"}>{p.data.enabled ? "已发布" : "草稿"}</Badge>
                </button>
                <div className="truncate rounded-[var(--weir-radius-9)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 font-mono text-fine text-[var(--weir-ink-2)]" title={`${formatHost(location.host, masked)}/p/${p.slug}`}>
                  {formatHost(location.host, masked)}/p/{p.slug}
                </div>
                <small className="block text-[var(--weir-ink-3)]">
                  {p.data.cards?.length ?? 0} 张订阅卡片 · {p.data.show_login ? "显示登录入口" : "纯公开展示"}
                  {p.data.status_board?.enabled ? ` · 状态看板（${p.data.status_board.gates?.length ?? 0} 台）` : ""}
                </small>
                <div className="flex flex-wrap items-center justify-between gap-1.5 pt-0.5">
                  <span className="flex flex-wrap items-center gap-1">
                    <Button size="sm" variant="outline" onClick={() => onEdit(p)}>编辑</Button>
                    {p.data.enabled && <CopyButton size="sm" variant="outline" value={url}>复制地址</CopyButton>}
                    <Button size="sm" variant="ghost" onClick={() => onGuestbook(p)}><MessageSquare />留言板</Button>
                  </span>
                  <Button size="icon-sm" variant="ghost" aria-label={"删除 " + p.data.title} disabled={busy(p.id)} busy={busy(p.id)} onClick={() => onRemove(p)}><Trash2 /></Button>
                </div>
              </CardContent>
            </Card>
          );
        })}
      </div>
      <div className="stack">
        <SectionPreview device={device} setDevice={setDevice} page={selected} />
      </div>
    </div>
  );
}

const themeNames: Record<string, string> = { violet: "紫罗兰", ocean: "海蓝", forest: "森林" };

function SectionPreview({ page, device, setDevice }: { page: PageItem; device: string; setDevice: (v: string) => void }) {
  const cards = page.data.cards ?? [];
  // 卡片没写标题时显示所选订阅组的名称，与编辑窗共用订阅组缓存
  const profiles = useQuery({ queryKey: ["subscription-profiles"], enabled: cards.some((c) => !c.title), queryFn: async () => (await api("/admin/subscriptions/profiles")).items as Profile[] });
  const cardTitle = (c: { title?: string; profile_id: number }) => c.title || profiles.data?.find((x) => x.id === c.profile_id)?.name || (profiles.isPending ? "正在读取订阅组" : "已删除的订阅组");
  return (
    <>
      <SectionHeader
        flush
        title="实时预览"
        description={page.data.enabled ? "访客实际打开页面时的画面" : "草稿未对外公开，以下为排版预览"}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {page.data.enabled && (
              <Button size="sm" variant="outline" render={<a href={"/p/" + page.slug} target="_blank" rel="noopener noreferrer" />}>
                打开<ArrowUpRight />
              </Button>
            )}
            <Segmented size="sm" aria-label="预览宽度" value={device} onValueChange={setDevice} options={[["phone", "手机"], ["desktop", "电脑"]] as const} />
          </div>
        }
      />
      <PhoneFrame
        title={page.data.title || "公开页预览"}
        device={device === "desktop" ? "desktop" : "phone"}
        src={page.data.enabled ? "/p/" + page.slug : null}
        fallback={
          <div className="space-y-4 p-2">
            <div className="flex items-center justify-between gap-2">
              <Badge variant="soft" tone="neutral">草稿 · {themeNames[page.data.theme] ?? "默认主题"}</Badge>
              {page.data.show_login && <small className="text-[var(--weir-ink-3)]">登录入口</small>}
            </div>
            {page.data.notice && (
              <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3 text-meta">
                {page.data.notice_title && <strong className="mb-1 block">{page.data.notice_title}</strong>}
                <span className="text-[var(--weir-ink-2)]">{page.data.notice}</span>
              </div>
            )}
            <div className="space-y-1.5">
              <h3 className="m-0 text-title2 font-bold">{page.data.title || "未命名公开页"}</h3>
              <p className="m-0 text-meta text-[var(--weir-ink-2)]">{page.data.description || "点左侧「编辑」填写公开介绍与订阅卡片。"}</p>
            </div>
            {page.data.status_board?.enabled && (
              <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3 text-meta">
                <strong className="mb-1 block">{page.data.status_board.title || page.data.title || "节点状态"}</strong>
                <span className="text-[var(--weir-ink-3)]">
                  状态看板已开启 · 白名单 {page.data.status_board.gates?.length ?? 0} 台节点{page.data.status_board.require_token ? " · 需令牌访问" : ""}
                </span>
              </div>
            )}
            {cards.length > 0 ? (
              <div className="space-y-2">
                {cards.slice(0, 4).map((c, i) => (
                  <div key={c.id || `preview-${i}`} className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] px-3.5 py-3">
                    <strong className="block text-body">{cardTitle(c)}</strong>
                    <small className="font-mono text-fine text-[var(--weir-ink-3)]">{targets.find(([k]) => k === c.target)?.[1] ?? c.target}</small>
                  </div>
                ))}
              </div>
            ) : (
              <div className="rounded-[var(--weir-radius)] border border-dashed border-[var(--weir-line)] p-4 text-center text-meta text-[var(--weir-ink-3)]">
                暂未添加订阅卡片
              </div>
            )}
            <small className="block pt-2 text-center text-fine text-[var(--weir-ink-3)]">开启「发布页面」保存后生成公开地址 /p/{page.slug}</small>
          </div>
        }
      />
    </>
  );
}

const flags = [
  ["enabled", "发布页面"],
  ["show_login", "显示登录入口"],
  ["show_share", "允许复制页面地址与二维码"],
  ["notice_dismissible", "允许关闭公告"],
] as const;

function normalizeStatusBoard(raw?: Partial<StatusBoardConfig>): StatusBoardConfig {
  return {
    enabled: Boolean(raw?.enabled),
    title: raw?.title ?? "",
    require_token: Boolean(raw?.require_token),
    show_cpu: raw?.show_cpu ?? true,
    show_mem: raw?.show_mem ?? true,
    show_traffic: raw?.show_traffic ?? true,
    show_uptime_24h: raw?.show_uptime_24h ?? true,
    gates: (raw?.gates ?? []).map((g) => ({
      gate_id: g.gate_id,
      public_label: g.public_label ?? "",
      region: g.region ?? "",
    })),
  };
}

function statusTokenURL(slug: string, token: string) {
  return `${location.origin}/p/${encodeURIComponent(slug)}#token=${token}`;
}

function maskStatusTokenURL(slug: string, token: string, masked: boolean) {
  const full = statusTokenURL(slug, token);
  if (!masked) return full;
  return `${maskURLHost(`${location.origin}/p/${encodeURIComponent(slug)}`, true)}#token=••••••••`;
}

function MintedStatusTokenDialog({ info, close }: { info: { slug: string; token: string }; close: () => void }) {
  const { masked } = usePrivacy();
  return (
    <Dialog open onOpenChange={(open) => !open && close()}>
      <DialogContent size="md">
        <DialogTitle>状态看板访问令牌已生成</DialogTitle>
        <DialogDescription>
          明文令牌仅显示这一次，请立即复制保存；关闭后无法再次查看，如需更换可在编辑器点击「轮换令牌」。
        </DialogDescription>
        <div className="stack">
          <CopyField label="访问令牌（X-Weir-Status-Token）" value={info.token} displayValue={masked ? "••••••••" : info.token} />
          <CopyField label="带令牌访问链接（#token=）" value={statusTokenURL(info.slug, info.token)} displayValue={maskStatusTokenURL(info.slug, info.token, masked)} />
        </div>
        <DialogFooter>
          <Button onClick={close}>我已保存</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function PageForm({ value, close, saved }: { value: PageItem | "new"; close: () => void; saved: (minted?: { slug: string; token: string }) => void }) {
  const p = value === "new" ? undefined : value;
  const confirm = useConfirm();
  const toast = useToast();
  const { masked } = usePrivacy();
  const profiles = useQuery({ queryKey: ["subscription-profiles"], queryFn: async () => (await api("/admin/subscriptions/profiles")).items as Profile[] });
  const gates = useQuery({ queryKey: ["gates"], queryFn: async () => (await api("/admin/gates")).items as Gate[] });
  const [slug, setSlug] = useState(p?.slug ?? "");
  const [d, setD] = useState<PageData>({
    ...blank,
    ...p?.data,
    cards: p?.data.cards ?? [],
    status_board: normalizeStatusBoard(p?.data.status_board),
  });
  const [hasToken, setHasToken] = useState(Boolean(p?.data.status_board?.has_token));
  const [rotatedToken, setRotatedToken] = useState("");
  const [rotating, setRotating] = useState(false);
  const [rotateError, setRotateError] = useState("");
  const [boardSubmitError, setBoardSubmitError] = useState("");
  const set = (patch: Partial<PageData>) => setD((prev) => ({ ...prev, ...patch }));
  const sb = d.status_board ?? blankStatusBoard;
  const setSB = (patch: Partial<StatusBoardConfig>) => {
    setBoardSubmitError("");
    setD((prev) => ({ ...prev, status_board: { ...(prev.status_board ?? blankStatusBoard), ...patch } }));
  };
  const cards = d.cards ?? [];
  const setCard = (i: number, patch: Partial<PageCard>) => set({ cards: cards.map((c, n) => (n === i ? { ...c, ...patch } : c)) });
  const guard = useFormGuard({ slug, d }, close);

  const labelCounts = new Map<string, number>();
  for (const sg of sb.gates) {
    const trimmed = sg.public_label.trim();
    if (trimmed) labelCounts.set(trimmed, (labelCounts.get(trimmed) ?? 0) + 1);
  }
  const gateLabelError = (sg: StatusBoardGate) => {
    const trimmed = sg.public_label.trim();
    if (!trimmed) return "请填写独立公开名称（必填）";
    if (Array.from(trimmed).length > 60) return "公开名称最多 60 个字符";
    if ((labelCounts.get(trimmed) ?? 0) > 1) return "公开名称须保持独立，不可与其他 VPS 重复";
    return "";
  };
  const gateRegionError = (sg: StatusBoardGate) => (Array.from(sg.region.trim()).length > 60 ? "地区最多 60 个字符" : "");
  const hasGateErrors = sb.gates.some((sg) => Boolean(gateLabelError(sg) || gateRegionError(sg)));

  const buildPayload = (): PageData => ({
    ...d,
    cards: serializePageCards(d.cards),
    status_board: {
      enabled: sb.enabled,
      title: sb.title.trim(),
      require_token: sb.require_token,
      show_cpu: sb.show_cpu,
      show_mem: sb.show_mem,
      show_traffic: sb.show_traffic,
      show_uptime_24h: sb.show_uptime_24h,
      gates: sb.gates.map((sg) => ({
        gate_id: sg.gate_id,
        public_label: sg.public_label.trim(),
        region: sg.region.trim(),
      })),
    },
  });

  const save = useFormAction(
    () => {
      const payload = buildPayload();
      return (p
        ? api("/admin/public-pages/" + p.id, "PATCH", { data: payload })
        : api("/admin/public-pages", "POST", { slug: slug.trim(), data: payload })) as Promise<PageItem & { status_token?: string }>;
    },
    {
      fields: { invalid_slug: "slug", slug_taken: "slug", invalid_status_board: "status_board_title" },
      onSuccess: (result) => {
        guard.commit();
        saved(result?.status_token ? { slug: result.slug || slug.trim(), token: result.status_token } : undefined);
      },
    },
  );
  const rotateToken = async () => {
    if (!p || rotating) return;
    if (hasToken && !(await confirm({ title: "轮换状态看板访问令牌？", description: "轮换后旧令牌立即失效，访客须使用新令牌或新链接查看状态看板。", confirmText: "确认轮换", tone: "danger" }))) {
      return;
    }
    setRotating(true);
    setRotateError("");
    try {
      const res = (await api(`/admin/public-pages/${p.id}/status-token/rotate`, "POST")) as { token: string };
      setHasToken(true);
      setRotatedToken(res.token);
      toast("状态看板令牌已轮换", { tone: "ok" });
    } catch (err) {
      setRotateError(err instanceof ApiError || err instanceof Error ? err.message : "轮换失败");
    } finally {
      setRotating(false);
    }
  };
  const activeGates = (gates.data ?? []).filter((g) => g.status === "active");
  const shared = (profiles.data ?? []).filter((x) => x.shared);
  useConsoleContext({ dialog: { title: p ? "编辑页面" : "新建页面" }, object: p ? { type: "page", name: p.data.title, key: p.slug } : undefined, form: [field("slug", "地址名", slug), field("title", "标题", d.title), field("enabled", "发布", d.enabled ? "是" : "否"), field("cards", "订阅卡片", String(d.cards?.length ?? 0)), field("status_board.enabled", "状态看板", sb.enabled ? "是" : "否")] });
  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && void guard.close()}>
      <DialogContent size="lg">
        <DialogTitle>{p ? "编辑页面" : "新建页面"}</DialogTitle>
        <DialogDescription>页面任何人都能访问，请不要填写私人信息。订阅卡片只显示仍在分享期内的订阅组，下载时再次核对。</DialogDescription>
        <Form
          busy={save.busy}
          errors={save.errors}
          onSubmit={() => {
            if (hasGateErrors) {
              setBoardSubmitError("请先为每台入选状态看板的 VPS 填写独立、有效的公开名称（最多 60 个字符）后再保存。");
              return;
            }
            setBoardSubmitError("");
            void save.submit();
          }}
        >
          <FormSection title="页面标识与外观">
            <FormGrid>
              <Field label="访问路径" name="slug" hint="小写字母、数字与 -，创建后不可修改" customError={/^[a-z0-9-]*$/.test(slug) ? "" : "地址只能使用小写字母、数字与 -"}>
                <Input required disabled={!!p} placeholder="例如：guide" value={slug} onChange={(e) => setSlug(e.target.value.toLowerCase())} />
              </Field>
              <Field label="页面标题"><Input required maxLength={200} placeholder="欢迎使用" value={d.title} onChange={(e) => set({ title: e.target.value })} /></Field>
            </FormGrid>
            <Field label="页面介绍"><Textarea rows={2} placeholder="简要说明页面用途或接入步骤" value={d.description} onChange={(e) => set({ description: e.target.value })} /></Field>
            <Field label="页面主题色"><Segmented aria-label="页面主题" value={d.theme || "violet"} onValueChange={(theme) => set({ theme })} options={[["violet", "紫罗兰"], ["ocean", "海蓝"], ["forest", "森林"]] as const} /></Field>
          </FormSection>

          <FormSection title="展示与顶栏公告">
            <FormGrid>
              <SwitchGroup>
                {flags.slice(0, 2).map(([k, label]) => (
                  <SwitchField key={k} placement="end" label={label} checked={d[k]} onCheckedChange={(v) => set({ [k]: v })} />
                ))}
              </SwitchGroup>
              <SwitchGroup>
                {flags.slice(2).map(([k, label]) => (
                  <SwitchField key={k} placement="end" label={label} checked={d[k]} onCheckedChange={(v) => set({ [k]: v })} />
                ))}
              </SwitchGroup>
            </FormGrid>
            <FormGrid>
              <Field label="公告标题（可选）"><Input maxLength={200} placeholder="维护通知 / 使用提醒" value={d.notice_title} onChange={(e) => set({ notice_title: e.target.value })} /></Field>
              <Field label="公告样式"><Segmented aria-label="公告类型" value={d.notice_type || "info"} onValueChange={(notice_type) => set({ notice_type })} options={[["info", "通知"], ["success", "成功"], ["warning", "提醒"], ["error", "警告"]] as const} /></Field>
            </FormGrid>
            <Field label="公告正文（可选）"><Textarea rows={2} value={d.notice} onChange={(e) => set({ notice: e.target.value })} /></Field>
          </FormSection>

          <FormSection
            title={`公开订阅卡片（${cards.length} / 24）`}
            description="仅展示仍在匿名分享期内的机场订阅组"
            actions={
              <Button type="button" size="xs" variant="outline" disabled={cards.length >= 24 || !profiles.data || profiles.data.length === 0} onClick={() => set({ cards: [...cards, { profile_id: (shared[0] ?? profiles.data?.[0])?.id ?? 0, target: "clash", title: "" }] })}>
                <Plus />添加卡片
              </Button>
            }
          >
            {profiles.error && <State error={profiles.error} onRetry={() => profiles.refetch()} />}
            {cards.length === 0 ? (
              <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-4 py-5 text-center text-meta text-[var(--weir-ink-3)]">
                暂未添加订阅卡片。可只作纯说明页，或点右上角「添加卡片」挂载已分享的订阅组。
              </div>
            ) : (
              <SortableList
                label="公开订阅卡片顺序"
                items={cards}
                onReorder={(next) => set({ cards: next })}
                itemLabel={(c, i) => c.title.trim() || `第 ${i + 1} 张卡片`}
                renderItem={(c, { index: i, reorder }) => (
                  <div className="grid items-start gap-x-2.5 gap-y-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3 sm:grid-cols-[minmax(0,1fr)_125px_minmax(0,1fr)_auto]">
                    <Field label="订阅组">
                      <Select required value={c.profile_id ? String(c.profile_id) : ""} onValueChange={(v) => setCard(i, { profile_id: Number(v) })}>
                        <SelectTrigger><SelectValue>{!c.profile_id ? "请选择" : (profiles.data ?? []).find((x) => x.id === c.profile_id)?.name ?? (profiles.isPending ? "正在读取订阅组" : "已删除的订阅组")}</SelectValue></SelectTrigger>
                        <SelectContent>{(profiles.data ?? []).map((x) => <SelectItem key={x.id} value={String(x.id)}>{x.name}{x.shared ? "" : "（未分享）"}</SelectItem>)}</SelectContent>
                      </Select>
                    </Field>
                    <Field label="输出格式">
                      <Select value={c.target} onValueChange={(v) => setCard(i, { target: String(v) })}>
                        <SelectTrigger><SelectValue>{targets.find(([k]) => k === c.target)?.[1] ?? c.target}</SelectValue></SelectTrigger>
                        <SelectContent>{targets.map(([k, l]) => <SelectItem key={k} value={k}>{l}</SelectItem>)}</SelectContent>
                      </Select>
                    </Field>
                    <Field label="显示名称（可选）"><Input placeholder="留空沿用组名" value={c.title} onChange={(e) => setCard(i, { title: e.target.value })} /></Field>
                    <div className="flex items-center gap-1 sm:mt-[25px]">
                      {reorder}
                      <Button type="button" size="icon-sm" variant="ghost" aria-label={`移除第 ${i + 1} 张卡片`} onClick={() => set({ cards: cards.filter((_, n) => n !== i) })}><Trash2 /></Button>
                    </div>
                  </div>
                )}
              />
            )}
            {(profiles.data ?? []).length > 0 && shared.length === 0 && (
              <small className="text-[var(--weir-ink-3)]">
                当前还没有开启匿名分享的订阅组；请先前往 <Link className="weir-hit relative text-[var(--weir-accent-text)] underline-offset-4 transition-opacity hover:underline active:opacity-60" to="/subscriptions?tab=profiles" target="_blank">机场订阅组</Link> 开启分享。
              </small>
            )}
          </FormSection>

          <FormSection
            title="状态看板"
            description="在公开页展示白名单 VPS 的脱敏运行状态；仅公开你填写的公开名称与地区，不暴露真实主机名或 IP。"
          >
            <SwitchGroup>
              <SwitchField placement="end" label="启用状态看板" checked={sb.enabled} onCheckedChange={(enabled) => setSB({ enabled })} />
              <SwitchField
                placement="end"
                label="启用访问令牌保护"
                description={hasToken ? "已设置访问令牌；访客须持令牌通过 #token= 链接或输入访问。" : "开启后首次保存将自动签发一次性明文令牌。"}
                checked={sb.require_token}
                onCheckedChange={(require_token) => setSB({ require_token })}
              />
            </SwitchGroup>

            <Field label="看板标题（可选）" name="status_board_title" hint="留空时默认沿用公开页标题。">
              <Input maxLength={200} placeholder="节点运行状态" value={sb.title} onChange={(e) => setSB({ title: e.target.value })} />
            </Field>

            <FormGrid>
              <SwitchGroup>
                <SwitchField placement="end" label="展示 CPU 占用" checked={sb.show_cpu} onCheckedChange={(show_cpu) => setSB({ show_cpu })} />
                <SwitchField placement="end" label="展示内存占用" checked={sb.show_mem} onCheckedChange={(show_mem) => setSB({ show_mem })} />
              </SwitchGroup>
              <SwitchGroup>
                <SwitchField placement="end" label="展示流量进度" checked={sb.show_traffic} onCheckedChange={(show_traffic) => setSB({ show_traffic })} />
                <SwitchField placement="end" label="展示 24h 可用率曲线" checked={sb.show_uptime_24h} onCheckedChange={(show_uptime_24h) => setSB({ show_uptime_24h })} />
              </SwitchGroup>
            </FormGrid>

            {p && (sb.require_token || hasToken) && (
              <div className="stack gap-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <small className="text-meta text-[var(--weir-ink-3)]">
                    {hasToken ? "状态看板令牌已配置（不可逆加密存储，如需重新获取请轮换）。" : "保存后将生成令牌，也可立即轮换生成新令牌。"}
                  </small>
                  <Button type="button" size="sm" variant="outline" disabled={rotating || save.busy} busy={rotating} busyText="正在轮换…" onClick={() => void rotateToken()}>
                    <KeyRound />{hasToken ? "轮换令牌" : "生成令牌"}
                  </Button>
                </div>
                {rotateError && <Notice tone="bad">{rotateError}</Notice>}
                {rotatedToken && (
                  <Notice tone="ok">
                    <div className="stack gap-2">
                      <strong>新状态看板令牌已生成（仅显示这一次，请立即复制保存）：</strong>
                      <CopyField label="访问令牌" value={rotatedToken} displayValue={masked ? "••••••••" : rotatedToken} />
                      <CopyField label="带令牌访问链接" value={statusTokenURL(p.slug, rotatedToken)} displayValue={maskStatusTokenURL(p.slug, rotatedToken, masked)} />
                    </div>
                  </Notice>
                )}
              </div>
            )}

            <div className="stack gap-2">
              <strong className="text-body">白名单 VPS（已选 {sb.gates.length} 台）</strong>
              <small className="text-meta text-[var(--weir-ink-3)]">
                每台入选 VPS 必须填写独立的公开名称（禁止留空，建议脱敏命名）；不勾选的设备不会出现在公开状态接口中。
              </small>
              {gates.isPending ? (
                <State loading />
              ) : gates.error ? (
                <State error={gates.error} onRetry={() => void gates.refetch()} />
              ) : activeGates.length === 0 ? (
                <small className="text-meta text-[var(--weir-ink-3)]">暂无可勾选的在线/有效 VPS。</small>
              ) : (
                <div className="grid gap-2">
                  {activeGates.map((g) => {
                    const entry = sb.gates.find((sg) => sg.gate_id === g.id);
                    const checked = Boolean(entry);
                    return (
                      <div key={g.id} className="stack gap-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3">
                        <CheckboxField
                          checked={checked}
                          onCheckedChange={(on) => {
                            if (on) {
                              if (!entry) setSB({ gates: [...sb.gates, { gate_id: g.id, public_label: "", region: "" }] });
                            } else {
                              setSB({ gates: sb.gates.filter((sg) => sg.gate_id !== g.id) });
                            }
                          }}
                          label={
                            <span className="inline-flex flex-wrap items-center gap-2">
                              <StatusLamp tone={g.online === true ? "ok" : g.online === false ? "off" : "unknown"} label={g.online === true ? "在线" : g.online === false ? "离线" : "未知"} />
                              <span className="font-medium">{g.name}</span>
                              <code className="text-fine text-[var(--weir-ink-3)]">{g.public_host ? formatHost(g.public_host, masked) : "地址未知"}</code>
                            </span>
                          }
                        />
                        {entry && (
                          <FormGrid>
                            <Field label="公开名称" required customError={gateLabelError(entry)} hint="对外展示的节点别名，不可为空。">
                              <Input
                                maxLength={60}
                                placeholder="例如：香港 BGP 01"
                                value={entry.public_label}
                                onChange={(e) =>
                                  setSB({
                                    gates: sb.gates.map((sg) => (sg.gate_id === g.id ? { ...sg, public_label: e.target.value } : sg)),
                                  })
                                }
                              />
                            </Field>
                            <Field label="地区（可选）" customError={gateRegionError(entry)} hint="如：香港、日本东京">
                              <Input
                                maxLength={60}
                                placeholder="例如：香港"
                                value={entry.region}
                                onChange={(e) =>
                                  setSB({
                                    gates: sb.gates.map((sg) => (sg.gate_id === g.id ? { ...sg, region: e.target.value } : sg)),
                                  })
                                }
                              />
                            </Field>
                          </FormGrid>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
              {boardSubmitError && <Notice tone="bad">{boardSubmitError}</Notice>}
            </div>
          </FormSection>

          <DialogFooter error={save.error}>
            <Button type="button" variant="ghost" disabled={save.busy} onClick={() => { if (!save.busy) void guard.close(); }}>取消</Button>
            <Button type="submit" disabled={save.busy || hasGateErrors} busy={save.busy} busyText="正在保存…">保存</Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

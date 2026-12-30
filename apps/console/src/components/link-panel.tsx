import { linkNeedsAttention, type NodeChoice } from "../lib/core";
import { ClientDistribution } from "./client-distribution";
import { NodeSummary, ExitSummary, nodeTitle } from "./node-summary";
import { pickExitProbe } from "../lib/exit-probe-pick";
import { useNodeChoices } from "../lib/node-choices";
// 订阅链接与自建链式代理：管理员（按用户）与用户本人共用。base 为 "/admin/users/<id>" 或 "/me"。
// 每条链接一行：地址框末尾是复制图标，常用操作平铺在下面；换地址、换凭据、删除在编辑弹窗底部。
import { useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../lib/query";
import { field, useConsoleContext } from "../lib/console-context";
import { dataObject, ObjectLink, useStringDialogParam } from "./object-link";
import { discardChangesConfirm, useUnsavedChanges } from "../lib/dirty";
import { toTicketDays } from "../lib/distribution-view";
import { healthBucketsByKey, objectHref, useObjectHealth } from "../lib/objects";
import { ObjectContext } from "./object-context";
import {
  Badge,
  Button,
  CheckboxField,
  CopyButton,
  Ticket,
  CodeBlock,
  Collapsible,
  CopyField,
  DateTimePicker,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  FormGrid,
  FormSection,
  HealthStrip,
  Input,
  InsetRow,
  InsetRows,
  InsetGroup,
  Menu,
  MenuContent,
  MenuItem,
  MenuSeparator,
  MenuTrigger,
  Notice,
  SectionHeader,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Separator,
  SkeletonList,
  SplitButton,
  Switch,
  SwitchField,
  SwitchGroup, Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
  fromLocalInput, localInput, useToast, useConfirm, SecretText,
} from "@weir/ui";
import { ArrowUpRight, CirclePause, CirclePlay, ExternalLink, History, KeyRound, MoreHorizontal, Pencil, Plus, QrCode, RefreshCw, Trash2 } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { api, clause } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { WaitText } from "./wait";
import { bytes, date } from "../lib/models";
import { useBrand } from "../lib/brand";
import { detectPlatform, recommendedClientsFor, withTarget } from "../lib/import-clients";
import { formatDisplayIP, formatHost, MaskedQR, maskURLHost, usePrivacy } from "../lib/privacy";
import {
  isRelayNode, type ChainItem, type Entry, type ExitSpec, type LinkItem,
  type LinkState, type LinkStats, type Pull, type PullGap, type SourceResolved,
} from "../lib/core";
import { formatSourceSummaryText, isLegacyDeletedGroupError } from "../lib/chain-source";
import { ExitFields, exitErrorFields, exitKindName, probeText } from "./chain-exit";
import { ExitSelector } from "./exit-selector";
import { State } from "./feedback";
import type { CatalogNode } from "./node-catalog";

export interface NodeOption extends NodeChoice { gate_id: number }

export function useLinks(base: string, enabled = true) {
  return useQuery({ queryKey: ["links", base], enabled, queryFn: async () => (await api(base + "/links")).items as LinkItem[] });
}

export function useChains(base: string, enabled = true) {
  return useQuery({
    queryKey: ["chains", base],
    enabled,
    queryFn: async () => (await api(base + "/chains")) as { items: ChainItem[]; allow_chain: boolean },
  });
}

export const stateText: Record<LinkState, [string, "ok" | "warn" | "bad"]> = {
  active: ["生效中", "ok"],
  not_started: ["未开始", "warn"],
  expired: ["已结束", "bad"],
};

// windowText 说明链接什么时候能用；结束时间被套餐到期提前时写明。
export function windowText(l: Pick<LinkItem, "starts_at" | "ends_at" | "effective_ends_at">) {
  const end = l.effective_ends_at ?? l.ends_at;
  const byPlan = !!l.effective_ends_at && l.effective_ends_at !== l.ends_at;
  if (!l.starts_at && !end) return "一直可用";
  const from = l.starts_at ? date(l.starts_at) + " 起" : "现在起";
  const to = end ? "到 " + date(end) + (byPlan ? "（套餐到期）" : "") : "不限结束";
  return `${from}，${to}`;
}

export function LinkPanel({
  base,
  showCredentials,
  inlineQr,
  planEnds,
  stats,
  preloadedLinks,
  preloadedNodes,
  title = "订阅链接",
  description = "每条链接凭据独立、共用同一份额度；最多 10 条。",
  variant = "rows",
  query = "",
  attention = "all",
  nodeFilter,
  actionVariant = "outline",
}: {
  base: string;
  showCredentials?: boolean;
  // inlineQr：刚建好的用户直接在链接下显示二维码，不用再点开。
  inlineQr?: boolean;
  // planEnds：用户的到期时间，链接的结束时间不能晚于它
  planEnds?: string | null;
  // stats：订阅链接页传入的拉取统计（按链接编号）
  stats?: Map<number, LinkStats>;
  // preloadedLinks / preloadedNodes：由批量接口预加载时传入，避免按用户重复发请求
  preloadedLinks?: LinkItem[];
  preloadedNodes?: NodeOption[];
  title?: ReactNode;
  description?: ReactNode;
  variant?: "rows" | "tickets";
  query?: string;
  attention?: "all" | "care" | "off";
  nodeFilter?: number;
  /** 「新链接」按钮样式；默认 outline 避免列表多卡片出现多个实心主按钮。 */
  actionVariant?: "default" | "outline";
}) {
  const toast = useToast();
  const client = useQueryClient();
  const [edit, setEdit] = useState<LinkItem | "new" | null>(null);
  const links = useLinks(base, preloadedLinks === undefined);
  const chains = useChains(base, Boolean(edit));
  const choices = useNodeChoices(base, preloadedNodes === undefined);
  const linkItems = preloadedLinks ?? links.data;
  const nodes = preloadedNodes ?? choices.data ?? [];
  const linksLoading = preloadedLinks === undefined && links.isPending;
  const linksError = preloadedLinks === undefined ? links.error : null;
  const nodesPending = preloadedNodes === undefined && choices.isPending;
  const nodesError = preloadedNodes === undefined ? choices.error : null;
  // 链接变了，订阅链接页的批量列表与统计（生效中的链接数等）跟着刷新
  const refetch = () => {
    if (preloadedLinks === undefined) void links.refetch();
    void client.invalidateQueries({ queryKey: ["admin-links"] });
    void client.invalidateQueries({ queryKey: ["link-stats"] });
  };
  return (
    <section className="stack">
      <SectionHeader flush
        title={title}
        description={description}
        actions={
          <Button size="sm" variant={actionVariant} disabled={(linkItems?.length ?? 0) >= 10} onClick={() => setEdit("new")}>
            <Plus />
            新链接
          </Button>
        }
      />
      {linksLoading || linksError || !linkItems ? (
        <State
          loading={linksLoading}
          error={linksError}
          onRetry={() => links.refetch()}
          skeleton={<SkeletonList rows={2} lines={2} className="stack" />}
        />
      ) : linkItems.length === 0 ? (
        <State empty="还没有链接" detail="订阅链接导入客户端后才能上网。点上方「新链接」生成一条；默认包含全部节点，以后新增的自动加入。" />
      ) : (
        <LinkList variant={variant} links={linkItems.filter((l) => linkVisible(l, stats?.get(l.id), query, attention, nodeFilter))} base={base} nodes={nodes} stats={stats} showCredentials={showCredentials} inlineQr={inlineQr || variant === "tickets"} onEdit={setEdit} refetch={refetch} />
      )}
      {edit && (nodesPending || nodesError ? <State loading={nodesPending} error={nodesError} onRetry={() => choices.refetch()} /> : (
        <LinkForm
          base={base}
          value={edit}
          nodes={nodes}
          chains={chains.data?.items ?? []}
          planEnds={planEnds}
          close={() => setEdit(null)}
          changed={() => {
            setEdit(null);
            refetch();
          }}
          saved={() => {
            setEdit(null);
            toast("链接已保存", { tone: "ok" });
            refetch();
          }}
        />
      ))}
    </section>
  );
}

export function linkVisible(l: LinkItem, stats: LinkStats | undefined, query: string, attention: "all" | "care" | "off", nodeFilter?: number) {
  if (nodeFilter && !(l.all_nodes || (l.node_ids ?? []).includes(nodeFilter))) return false;
  const text = `${l.name ?? ""} ${stats?.user ?? ""}`.toLowerCase();
  if (query && !text.includes(query.trim().toLowerCase())) return false;
  if (attention === "off") return !l.enabled;
  if (attention === "care") return linkNeedsAttention(l, stats);
  return true;
}

function LinkList({ variant, links, base, nodes, stats, showCredentials, inlineQr, onEdit, refetch }: { variant: "rows" | "tickets"; links: LinkItem[]; base: string; nodes: NodeOption[]; stats?: Map<number, LinkStats>; showCredentials?: boolean; inlineQr?: boolean; onEdit: (l: LinkItem) => void; refetch: () => void }) {
  if (!links.length) return <State empty="没有符合筛选的链接" />;
  const rows = links.map((l) => <LinkRow key={l.id} base={base} nodes={nodes} link={l} stats={stats?.get(l.id)} showCredentials={showCredentials} inlineQr={inlineQr} ticket={variant === "tickets"} onEdit={() => onEdit(l)} refetch={refetch} />);
  return variant === "tickets" ? <div className="weir-ticket-grid">{rows}</div> : <InsetRows>{rows}</InsetRows>;
}

function buildLinkActions({
  link: l,
  base,
  variant,
  brandName,
  busy,
  onToggleEnabled,
  onOpenPulls,
  onEdit,
  onOpenQr,
}: {
  link: LinkItem;
  base: string;
  variant: "rows" | "tickets";
  brandName: string;
  busy: boolean;
  onToggleEnabled: () => void;
  onOpenPulls: () => void;
  onEdit: () => void;
  onOpenQr: () => void;
}) {
  const btnVariant = variant === "tickets" ? "ghost" : "outline";
  const isMe = base === "/me";
  const recommended = isMe ? recommendedClientsFor(detectPlatform()) : [];
  const primaryClient = recommended[0];
  const importName = l.name ? `${brandName} · ${l.name}` : brandName;

  return (
    <>
      {isMe && primaryClient ? (
        <SplitButton
          size="sm"
          variant="outline"
          disabled={!l.enabled}
          menuLabel="更多客户端导入"
          className="shrink-0 whitespace-nowrap"
          main={
            <Button
              size="sm"
              variant="outline"
              className="whitespace-nowrap"
              disabled={!l.enabled}
              title={`一键导入到 ${primaryClient.name}`}
              render={l.enabled ? <a href={primaryClient.href(withTarget(l.url, primaryClient.target), importName)} /> : undefined}
            >
              <ArrowUpRight />
              一键导入
            </Button>
          }
          items={[
            ...recommended.map((c) => ({
              label: `导入 ${c.name}`,
              icon: <ArrowUpRight />,
              disabled: !l.enabled,
              onSelect: () => {
                window.location.assign(c.href(withTarget(l.url, c.target), importName));
              },
            })),
            "separator" as const,
            {
              label: "打开完整导入页",
              icon: <ExternalLink />,
              onSelect: () => {
                window.open(l.url, "_blank", "noopener,noreferrer");
              },
            },
          ]}
        />
      ) : (
        <Button size="sm" variant={btnVariant} className="shrink-0 whitespace-nowrap" onClick={() => window.open(l.url, "_blank", "noopener,noreferrer")}>
          <ExternalLink />
          导入页
        </Button>
      )}
      {variant === "rows" ? (
        <>
          <Button size="sm" variant="outline" className="shrink-0 whitespace-nowrap" disabled={!l.enabled} onClick={onOpenQr}>
            <QrCode />
            二维码
          </Button>
          <Button size="sm" variant={btnVariant} className="shrink-0 whitespace-nowrap" onClick={onOpenPulls}>
            <History />
            拉取记录
          </Button>
          <Button size="sm" variant={btnVariant} className="shrink-0 whitespace-nowrap" onClick={onEdit}>
            <Pencil />
            编辑
          </Button>
          <Button
            size="sm"
            variant={btnVariant}
            className="shrink-0 whitespace-nowrap"
            disabled={busy}
            busy={busy}
            busyText="处理中"
            onClick={onToggleEnabled}
          >
            {l.enabled ? <><CirclePause />停用</> : <><CirclePlay />启用</>}
          </Button>
        </>
      ) : (
        <>
          <Button size="sm" variant={btnVariant} className="shrink-0 whitespace-nowrap" onClick={onEdit}>
            <Pencil />
            编辑
          </Button>
          <Menu>
            <MenuTrigger
              render={
                <Button size="icon-sm" variant="ghost" className="shrink-0" aria-label="更多操作" title="更多操作" disabled={busy}>
                  <MoreHorizontal />
                </Button>
              }
            />
            <MenuContent align="end">
              <MenuItem onClick={onOpenPulls}>
                <History />
                拉取记录
              </MenuItem>
              <MenuSeparator />
              <MenuItem
                disabled={busy}
                onClick={onToggleEnabled}
                className={l.enabled ? "text-[var(--weir-bad-ink)] [&_svg]:!text-[var(--weir-bad-ink)]" : undefined}
              >
                {l.enabled ? <><CirclePause />停用</> : <><CirclePlay />启用</>}
              </MenuItem>
            </MenuContent>
          </Menu>
        </>
      )}
    </>
  );
}

// R1-05：节点与凭据原文唯一收口组件，列表态与 Ticket 态共用。
function LinkCredentialsSection({
  entries,
  nodes,
  masked,
}: {
  entries?: Entry[];
  nodes: NodeOption[];
  masked: boolean;
}) {
  const toast = useToast();
  const [entryQr, setEntryQr] = useState<Entry | null>(null);
  const nodeById = new Map(nodes.map((n) => [n.id, n]));
  const clientEntries = (entries ?? []).filter((e) => {
    if (e.protocol === "relay") return false;
    if (e.node_id > 0) {
      const node = nodeById.get(e.node_id);
      if (node && isRelayNode(node)) return false;
    }
    return true;
  });
  if (clientEntries.length === 0) return null;
  return (
    <>
      <Collapsible title={`节点与凭据原文（${clientEntries.length}）`}>
        <ul className="stack">
          {clientEntries.map((e) => (
            <li key={`${e.node_id}-${e.chain_id ?? 0}-${e.uri || e.name}`} className="stack">
              <small>
                <strong>{e.name}</strong>
                {e.chain_id ? "（链式代理）" : ""} · {formatHost(e.host, masked)}:{e.port}
                {e.uuid ? ` · UUID ${e.uuid}` : ""}
                {e.password && <> · 密码 <SecretText value={e.password} /></>}
              </small>
              {e.uri ? (
                <div className="flex flex-wrap items-start gap-2">
                  <CodeBlock className="min-w-0 flex-1 break-all text-meta">{maskURLHost(e.uri, masked)}</CodeBlock>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <CopyButton
                      value={e.uri}
                      size="sm"
                      variant="outline"
                      aria-label={`复制 ${e.name} 节点链接`}
                      onError={() => toast("复制失败", { description: "浏览器未允许复制，请手动复制。", tone: "warn" })}
                    >
                      复制 URI
                    </CopyButton>
                    <Button type="button" size="sm" variant="outline" onClick={() => setEntryQr(e)}>
                      <QrCode />
                      二维码
                    </Button>
                  </div>
                </div>
              ) : (
                <small className="text-[var(--weir-bad-ink)]">{e.error}</small>
              )}
            </li>
          ))}
        </ul>
      </Collapsible>
      <Dialog open={!!entryQr} onOpenChange={(o) => !o && setEntryQr(null)}>
        <DialogContent size="sm">
          <DialogTitle>{entryQr?.name || "节点二维码"}</DialogTitle>
          <DialogDescription>使用客户端扫描导入此单节点链接</DialogDescription>
          {entryQr?.uri && (
            <div className="flex justify-center">
              <MaskedQR masked={masked}>
                <div className="weir-ticket-qr-zoom">
                  <QRCodeSVG value={entryQr.uri} size={201} title={(entryQr.name || "节点") + " 二维码"} />
                </div>
              </MaskedQR>
            </div>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}

export function formatPullGapHours(expectedIntervalSec?: number | null): string | null {
  if (typeof expectedIntervalSec !== "number" || !Number.isFinite(expectedIntervalSec) || expectedIntervalSec <= 0) {
    return null;
  }
  const hours = (expectedIntervalSec * 2) / 3600;
  return Number.isInteger(hours) ? String(hours) : hours.toFixed(1).replace(/\.0$/, "");
}

export function pullGapText(gap?: PullGap | null): string | null {
  if (gap?.state !== "suspected_gap") return null;
  const hours = formatPullGapHours(gap.expected_interval_sec);
  return hours ? `已超过 2 倍刷新间隔（${hours} 小时）未成功拉取` : "已超过 2 倍刷新间隔未成功拉取";
}

function PullGapBadge({ gap }: { gap?: PullGap | null }) {
  const detail = pullGapText(gap);
  if (!detail) return null;
  return (
    <Badge variant="soft" tone="warn" title={detail}>
      推测断档
    </Badge>
  );
}

// LinkRow：一条链接。复制在地址框末尾（最常用），其余常用操作平铺在地址下面。
function LinkRow({ base, nodes, link: l, stats, showCredentials, inlineQr, ticket, onEdit, refetch }: {
  base: string;
  nodes: NodeOption[];
  link: LinkItem;
  stats?: LinkStats;
  showCredentials?: boolean;
  inlineQr?: boolean;
  ticket?: boolean;
  onEdit: () => void;
  refetch: () => void;
}) {
  const toast = useToast();
  const confirm = useConfirm();
  const brand = useBrand();
  const { masked } = usePrivacy();
  const [qr, setQr] = useState(false);
  const [pulls, setPulls] = useState(false);
  const { run: act, isBusy } = useRowAction<number>({ refetch: async () => refetch() });
  const [stateLabel, stateTone] = stateText[l.state ?? "active"];
  const handleToggleEnabled = async () => {
    if (l.enabled && !(await confirm({
      title: `停用链接「${l.name || "未命名"}」？`,
      description: "停用后客户端将无法拉取订阅，对应凭据立即暂停，可随时重新启用。",
      confirmText: "停用",
      tone: "danger",
    }))) {
      return;
    }
    void act(
      l.id,
      () => api(`${base}/links/${l.id}`, "PATCH", { enabled: !l.enabled }),
      l.enabled ? "链接已停用" : "链接已启用",
    );
  };
  const actions = buildLinkActions({
    link: l,
    base,
    variant: ticket ? "tickets" : "rows",
    brandName: brand.name,
    busy: isBusy(l.id),
    onToggleEnabled: () => void handleToggleEnabled(),
    onOpenPulls: () => setPulls(true),
    onEdit,
    onOpenQr: () => setQr(true),
  });
  const credentials = showCredentials ? (
    <LinkCredentialsSection entries={l.entries} nodes={nodes} masked={masked} />
  ) : undefined;
  const gapNotice = pullGapText(stats?.pull_gap);
  if (ticket) {
    const ownerPrefix = stats?.user ? `${stats.user} · ` : base === "/me" ? "" : "使用者未知 · ";
    const days = toTicketDays(stats);
    const noteText = stats
      ? `最近 21 天的拉取 · 近 24 小时 ${stats.pulls_24h} 次 · 30 天 ${stats.pulls_30d} 次`
      : "最近 21 天的拉取：未知";
    const note = gapNotice ? (
      <>
        <span>{noteText}</span>
        <span className="block text-[var(--weir-warn-ink)]">{gapNotice}</span>
      </>
    ) : noteText;
    return (
      <div {...dataObject({ type: "link", id: l.id })}>
        <Ticket
          name={gapNotice ? (
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <span className="truncate">{l.name || "未命名"}</span>
              <PullGapBadge gap={stats?.pull_gap} />
            </span>
          ) : (l.name || "未命名")}
          meta={`${ownerPrefix}${windowText(l)} · ${l.nodes} 个节点`}
          url={maskURLHost(l.url, masked)}
          urlAction={
            <CopyButton
              value={l.url}
              size="sm"
              className="whitespace-nowrap"
              onError={() => toast("复制失败", { description: "浏览器未允许复制，请在地址框里手动复制。", tone: "warn" })}
            >
              复制
            </CopyButton>
          }
          disabled={!l.enabled}
          qrZoomTitle="扫码导入"
          qrMask={masked}
          last={stats?.last_pull ? new Date(stats.last_pull.at).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false }) : l.last_used_at ? date(l.last_used_at) : "未拉取"}
          tone={!l.enabled ? "unknown" : stats && stats.pulls_24h > 0 ? "ok" : "warn"}
          days={days}
          qr={l.enabled ? <QRCodeSVG value={l.url} size={77} bgColor="transparent" fgColor="currentColor" title={(l.name || "订阅链接") + " 二维码"} /> : undefined}
          note={note}
          actions={actions}
          footer={credentials}
        />
        {pulls && <PullsDialog base={base} link={l} close={() => setPulls(false)} />}
      </div>
    );
  }
  return (
    <InsetRow {...dataObject({ type: "link", id: l.id })} className="stack">
      <div>
        <div className="min-w-0">
          <strong className="flex flex-wrap items-center gap-1.5">
            {l.name || "未命名"}
            {!l.enabled ? <Badge variant="soft" tone="warn">已停用</Badge> : <Badge variant="soft" tone={stateTone}>{stateLabel}</Badge>}
            <PullGapBadge gap={stats?.pull_gap} />
          </strong>
          {gapNotice && <small className="block text-[var(--weir-warn-ink)]">{gapNotice}</small>}
          <small className="block text-[var(--weir-ink-3)]">
            {windowText(l)} · {l.all_nodes ? "全部节点" : "部分节点"} · {l.nodes} 个节点 · 已用 {bytes(l.used)}
          </small>
          <small className="block text-[var(--weir-ink-3)]">
            {stats
              ? <>近 24 小时拉取 <span className="tabular-nums">{stats.pulls_24h}</span> 次 · 最近 {stats.last_pull ? `${date(stats.last_pull.at)}（${stats.last_pull.client || "未识别"}）` : "尚无记录"}</>
              : <>最近获取 {date(l.last_used_at)}</>}
          </small>
        </div>
      </div>
      {stats && <Collapsible title="客户端分布"><ClientDistribution clients={stats.clients} /></Collapsible>}
      <CopyField label="订阅地址" value={l.url} displayValue={maskURLHost(l.url, masked)} onError={() => toast("复制失败", { description: "浏览器未允许复制，请在地址框里手动复制。", tone: "warn" })} />
      <div className="flex flex-wrap gap-1.5">
        {actions}
      </div>
      {inlineQr && l.enabled && (
        <div className="qr-code mx-auto">
          <MaskedQR masked={masked}>
            <QRCodeSVG value={l.url} size={180} title={(l.name || "订阅链接") + " 二维码"} />
          </MaskedQR>
        </div>
      )}
      {credentials}
      <Dialog open={qr} onOpenChange={setQr}>
        <DialogContent size="sm">
          <DialogTitle>扫码导入</DialogTitle>
          <DialogDescription>{l.name || "订阅链接"}</DialogDescription>
          <div className="qr-code mx-auto">
            <MaskedQR masked={masked}>
              <QRCodeSVG value={l.url} size={200} title="订阅二维码" />
            </MaskedQR>
          </div>
        </DialogContent>
      </Dialog>
      {pulls && <PullsDialog base={base} link={l} close={() => setPulls(false)} />}
    </InsetRow>
  );
}

const pullStatus: Record<Pull["status"], [string, "ok" | "warn" | "bad"]> = {
  ok: ["正常", "ok"],
  not_started: ["未到开始时间", "warn"],
  expired: ["已过结束时间", "warn"],
  failed: ["生成失败", "bad"],
};

export function resolvePullStatus(status: Pull["status"]): [string, "ok" | "warn" | "bad"] {
  return pullStatus[status] ?? [status, "warn"];
}

export function describePullSource(
  p: Pick<Pull, "path" | "via_gate_name" | "ip" | "place" | "org">,
): { kind: "proxy"; gateName?: string } | { kind: "direct"; ip?: string; detail: string } | { kind: "unknown" } {
  if (p.path === "proxy") {
    return { kind: "proxy", gateName: p.via_gate_name || undefined };
  }
  if (p.path === "direct") {
    return {
      kind: "direct",
      ip: p.ip || undefined,
      detail: p.place ? `${p.place}${p.org ? " · " + p.org : ""}` : "位置未知",
    };
  }
  return { kind: "unknown" };
}

function PullSource({ pull: p, masked }: { pull: Pull; masked: boolean }) {
  const source = describePullSource(p);
  if (source.kind === "proxy") {
    return (
      <>
        <span>经代理</span>
        {source.gateName && <small className="block break-words text-[var(--weir-ink-3)]">{source.gateName}</small>}
      </>
    );
  }
  if (source.kind === "direct") {
    return (
      <>
        <span className="break-all font-mono text-meta">{source.ip ? formatDisplayIP(source.ip, masked) : "未知"}</span>
        <small className="block break-words text-[var(--weir-ink-3)]">{source.detail}</small>
      </>
    );
  }
  return <span className="text-[var(--weir-ink-3)]">未知</span>;
}

function PullStatusBadge({ status }: { status: Pull["status"] }) {
  const [text, tone] = resolvePullStatus(status);
  return <Badge variant="soft" tone={tone}>{text}</Badge>;
}

// PullsDialog：最近的拉取记录（最多 200 条、保留 30 天）。
function PullsDialog({ base, link: l, close }: { base: string; link: LinkItem; close: () => void }) {
  const { masked } = usePrivacy();
  const q = useQuery({ queryKey: ["pulls", base, l.id], queryFn: async () => (await api(`${base}/links/${l.id}/pulls`)).items as Pull[] });
  useConsoleContext({ dialog: { title: "拉取记录" }, object: { type: "link", name: l.name || "未命名", id: l.id } });
  return (
    <Dialog open onOpenChange={(o) => !o && close()}>
      <DialogContent size="xl">
        <DialogTitle>拉取记录：{l.name || "未命名"}</DialogTitle>
        <DialogDescription>每次客户端更新订阅记一条，保留 30 天。来源地址只有你和管理员能看到。经代理 = 订阅经你的某台 VPS 拉取。</DialogDescription>
        {q.isPending || q.error ? (
          <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />
        ) : q.data.length === 0 ? (
          <State empty="还没有拉取记录" detail="把订阅地址导入客户端并更新一次后，这里会出现记录。" />
        ) : (
          <>
            <div className="hidden sm:block">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>时间</TableHead>
                    <TableHead>客户端</TableHead>
                    <TableHead>格式</TableHead>
                    <TableHead>来源</TableHead>
                    <TableHead>结果</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {q.data.map((p, i) => (
                    <TableRow key={i}>
                      <TableCell className="whitespace-nowrap tabular-nums">{date(p.at)}</TableCell>
                      <TableCell title={p.user_agent}>{p.client || <span className="text-[var(--weir-ink-3)]">未识别</span>}</TableCell>
                      <TableCell>{p.target}</TableCell>
                      <TableCell><PullSource pull={p} masked={masked} /></TableCell>
                      <TableCell><PullStatusBadge status={p.status} /></TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <InsetRows as="ul" className="sm:hidden">
              {q.data.map((p, i) => (
                <InsetRow as="li" key={i} className="flex min-w-0 flex-col gap-[var(--weir-gap-5)]">
                  <div className="flex flex-wrap items-center justify-between gap-x-[var(--weir-gap-9)] gap-y-[var(--weir-gap-3)]">
                    <span className="whitespace-nowrap tabular-nums text-body font-medium text-[var(--weir-ink)]">{date(p.at)}</span>
                    <PullStatusBadge status={p.status} />
                  </div>
                  <div className="min-w-0 break-words text-meta text-[var(--weir-ink-2)]">
                    <span title={p.user_agent}>{p.client || <span className="text-[var(--weir-ink-3)]">未识别</span>}</span>
                    <span className="mx-[var(--weir-gap-5)] text-[var(--weir-ink-3)]" aria-hidden>·</span>
                    <span>{p.target}</span>
                  </div>
                  <div className="min-w-0 text-meta text-[var(--weir-ink)]">
                    <PullSource pull={p} masked={masked} />
                  </div>
                </InsetRow>
              ))}
            </InsetRows>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

function LinkForm({
  base,
  value,
  nodes,
  chains,
  planEnds,
  close,
  changed,
  saved,
}: {
  base: string;
  value: LinkItem | "new";
  nodes: NodeOption[];
  chains: ChainItem[];
  planEnds?: string | null;
  close: () => void;
  // changed：换地址、换凭据、删除完成后关掉弹窗并刷新列表
  changed: () => void;
  saved: () => void;
}) {
  const l = value === "new" ? undefined : value;
  const confirm = useConfirm();
  const { run, isBusy } = useRowAction<string>({ refetch: async () => changed() });
  const rotate = async (credentials: boolean) => {
    const ok = await confirm(
      credentials
        ? {
            title: "更换该链接在所有节点上的凭据？",
            description: "现有连接会断开，已导入的客户端需要重新更新订阅。",
            impact: [
              { label: "会断开的连接", value: "该链接当前全部活跃连接", tone: "warn" },
              { label: "影响的节点", value: l?.all_nodes ? "全部授权节点" : `${(l?.node_ids?.length ?? 0) + (l?.chain_ids?.length ?? 0)} 个节点` },
              { label: "客户端要做的", value: "重新更新订阅" },
            ],
            confirmText: "更换凭据",
            tone: "danger",
          }
        : { title: "更换订阅地址？", description: "旧地址立即失效，已导入的客户端节点仍可用。", confirmText: "更换地址", tone: "danger" },
    );
    if (ok) void run(credentials ? "credentials" : "address", () => api(`${base}/links/${l!.id}/rotate`, "POST", credentials ? { credentials: true } : {}), credentials ? "凭据已更换" : "订阅地址已更换");
  };
  const [name, setName] = useState(l?.name ?? "");
  const [all, setAll] = useState(l?.all_nodes ?? true);
  const [picked, setPicked] = useState<number[]>(l?.node_ids ?? []);
  const [pickedChains, setPickedChains] = useState<number[]>(l?.chain_ids ?? []);
  const [pickedCatalog, setPickedCatalog] = useState<string[]>(l?.catalog_refs ?? []);
  const catalog = useQuery({ queryKey: ["node-catalog", base], queryFn: async () => (await api(`${base}/node-catalog`)).items as CatalogNode[] });
  const [enabled, setEnabled] = useState(l?.enabled ?? true);
  const [start, setStart] = useState<string | null>(() => fromLocalInput(localInput(l?.starts_at)));
  const [end, setEnd] = useState<string | null>(() => fromLocalInput(localInput(l?.ends_at)));
  const save = useFormAction(
    () => {
      const body = { name: name.trim(), all_nodes: all, node_ids: all ? [] : picked, chain_ids: all ? [] : pickedChains, catalog_refs: all ? [] : pickedCatalog, enabled, starts_at: start, ends_at: end };
      return l ? api(`${base}/links/${l.id}`, "PATCH", body) : api(base + "/links", "POST", body);
    },
    { fields: { link_window_order: "ends_at", link_window_exceeds_plan: "ends_at", invalid_link_window: "starts_at" }, onSuccess: saved },
  );
  const toggle = (list: number[], id: number, on: boolean) => (on ? [...list, id] : list.filter((x) => x !== id));
  const order = start && end && new Date(start) >= new Date(end) ? "结束时间要晚于开始时间" : "";
  const overPlan = planEnds && end && new Date(end) > new Date(planEnds) ? `不能晚于套餐到期时间 ${date(planEnds)}` : "";
  useConsoleContext({
    dialog: { title: l ? "编辑链接" : "新链接" },
    object: l ? { type: "link", name: l.name || "未命名", id: l.id } : undefined,
    form: [
      field("name", "名称", name), field("all_nodes", "全部节点", all ? "是" : "否"), field("node_ids", "选中的节点", nodes.filter((n) => picked.includes(n.id)).map(nodeTitle).join("、")),
      field("chain_ids", "选中的链式代理", chains.filter((c) => pickedChains.includes(c.id)).map((c) => c.display_name || c.name).join("、")), field("enabled", "启用", enabled ? "是" : "否"),
      field("starts_at", "开始时间", localInput(start) || "不限"), field("ends_at", "结束时间", localInput(end) || "不限"),
    ],
  });
  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && close()}>
      <DialogContent size="md">
        <DialogTitle>{l ? "编辑链接" : "新链接"}</DialogTitle>
        <DialogDescription>默认包含全部可用节点与链式代理；也可只选其中几个，例如给某台设备单独一条。</DialogDescription>
        <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
          <FormSection title="基本与生效时段">
            <Field label="链接名称" hint="例如：iPhone、公司 MacBook">
              <Input maxLength={100} placeholder="默认链接" value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <FormGrid>
              <Field label="生效开始时间" name="starts_at" hint="留空立即生效">
                <DateTimePicker value={start} onValueChange={setStart} max={end || undefined} placeholder="立即生效" clearLabel="清空生效开始时间" />
              </Field>
              <Field label="失效结束时间" name="ends_at" hint={planEnds ? `留空跟随套餐（${date(planEnds)}）` : "留空长期有效"} customError={order || overPlan}>
                <DateTimePicker value={end} onValueChange={setEnd} min={start || undefined} max={planEnds || undefined} placeholder={planEnds ? "跟随套餐" : "长期有效"} clearLabel="清空失效结束时间" />
              </Field>
            </FormGrid>
          </FormSection>

          <FormSection title="包含范围与状态">
            <SwitchGroup>
              <SwitchField placement="end" label="包含全部节点与链式代理" description="后续新增节点自动加入；关闭后按列表勾选" checked={all} onCheckedChange={setAll} />
              {l && <SwitchField placement="end" label="启用此订阅链接" description="关闭后客户端无法拉取，且对应凭据立即暂停" checked={enabled} onCheckedChange={setEnabled} />}
            </SwitchGroup>
            {!all && (
              <div className="grid gap-2.5">
                <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-4)] py-[var(--weir-space-3)]">
                  <div className="mb-2 text-fine font-semibold text-[var(--weir-ink-2)]">自有节点</div>
                  <div className="grid max-h-40 gap-2 overflow-y-auto">
                    {nodes.map((n) => (
                      <CheckboxField key={n.id} label={<NodeSummary node={n} />} checked={picked.includes(n.id)} onCheckedChange={(v) => setPicked(toggle(picked, n.id, v))} />
                    ))}
                  </div>
                </div>
                {chains.length > 0 && (
                  <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-4)] py-[var(--weir-space-3)]">
                    <div className="mb-2 text-fine font-semibold text-[var(--weir-ink-2)]">链式代理</div>
                    <div className="grid max-h-36 gap-2 overflow-y-auto">
                      {chains.map((c) => (
                        <CheckboxField key={c.id} label={<ExitSummary exit={c.exit} expanded />} checked={pickedChains.includes(c.id)} onCheckedChange={(v) => setPickedChains(toggle(pickedChains, c.id, v))} />
                      ))}
                    </div>
                  </div>
                )}
                <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-4)] py-[var(--weir-space-3)]">
                  <div className="mb-2 text-fine font-semibold text-[var(--weir-ink-2)]">外部机场与手动节点</div>
                  <div className="grid max-h-36 gap-2 overflow-y-auto">
                    {catalog.isPending || catalog.error ? <State loading={catalog.isPending} error={catalog.error} onRetry={() => catalog.refetch()} /> : catalog.data.filter((item) => (item.kind === "source" || item.kind === "manual") && item.selected && item.authorized).map((item) => <CheckboxField key={item.ref} label={item.name || item.ref} description={item.state.reason} checked={pickedCatalog.includes(item.ref)} onCheckedChange={(on) => setPickedCatalog((old) => on ? [...old, item.ref] : old.filter((ref) => ref !== item.ref))} />)}
                  </div>
                </div>
              </div>
            )}
          </FormSection>

          <DialogFooter inline={Boolean(l)} error={save.error}>
            <Button type="button" variant="ghost" disabled={save.busy} onClick={close}>取消</Button>
            <Button type="submit" disabled={save.busy || !!order || !!overPlan} busy={save.busy} busyText="正在保存…">保存</Button>
          </DialogFooter>
        </Form>
        {l && (
          <>
            <Separator />
            <section
              aria-label="危险操作"
              className="stack gap-[var(--weir-space-3)] rounded-[var(--weir-radius-card)] border border-[color-mix(in_oklab,var(--weir-bad)_30%,transparent)] bg-[var(--weir-bad-soft)] p-[var(--weir-space-4)]"
            >
              <div className="stack gap-[var(--weir-gap-3)]">
                <h3 className="m-0 text-body font-semibold text-[var(--weir-bad-ink)]">危险操作</h3>
                <p className="m-0 text-meta text-[var(--weir-ink-2)]">以下操作确认后立即生效，不需要保存；上方「取消」无法撤回。</p>
              </div>
              <div className="grid gap-[var(--weir-gap-9)]">
                <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)] border-b border-[var(--weir-line-soft)] pb-[var(--weir-gap-9)]">
                  <div className="min-w-0">
                    <strong className="block text-body">更换订阅地址</strong>
                    <small className="block text-[var(--weir-ink-3)]">旧地址立即失效，已导入客户端的节点仍可用</small>
                  </div>
                  <Button type="button" size="sm" variant="outline" className="shrink-0 whitespace-nowrap" disabled={isBusy() || save.busy} busy={isBusy("address")} busyText="正在更换…" onClick={() => void rotate(false)}><RefreshCw />更换订阅地址</Button>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)] border-b border-[var(--weir-line-soft)] pb-[var(--weir-gap-9)]">
                  <div className="min-w-0">
                    <strong className="block text-body">重签节点凭据</strong>
                    <small className="block text-[var(--weir-ink-3)]">现有连接会断开，客户端需要重新更新订阅</small>
                  </div>
                  <Button type="button" size="sm" variant="outline" className="shrink-0 whitespace-nowrap" disabled={isBusy() || save.busy} busy={isBusy("credentials")} busyText="正在更换…" onClick={() => void rotate(true)}><KeyRound />重签节点凭据</Button>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
                  <div className="min-w-0">
                    <strong className="block text-body">删除链接</strong>
                    <small className="block text-[var(--weir-ink-3)]">删除后无法恢复，对应凭据全部移除</small>
                  </div>
                  <Button type="button" size="sm" variant="destructive" className="shrink-0 whitespace-nowrap" disabled={isBusy() || save.busy} busy={isBusy("delete")} busyText="正在删除…" onClick={async () => { if (await confirm({ title: `删除链接「${l.name || "未命名"}」？`, description: "删除后立即生效且无法恢复，对应凭据将被移除。", confirmText: "删除", tone: "danger" })) void run("delete", () => api(`${base}/links/${l.id}`, "DELETE"), "链接已删除"); }}><Trash2 />删除链接</Button>
                </div>
              </div>
            </section>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

// ChainPanel：用户自建链式代理 = 一个新节点（入口节点 → 授权的机场节点、SOCKS5 / HTTP(S) 代理、另一节点或一条节点链接）。
// 出口只允许公网地址，不接受订阅地址；在入口 VPS 上使用时由该 VPS 实测。
// SourceSummary：订阅源或机场节点出口一行说明。
export function SourceSummary({ choice, resolved }: { choice?: { ref?: string; mode?: string; match?: string } | null; resolved?: SourceResolved }) {
  return <>{formatSourceSummaryText(choice, resolved)}</>;
}

export function ChainPanel({ base, admin }: { base: string; admin?: boolean }) {
  const confirm = useConfirm();
  const chains = useChains(base);
  const choices = useNodeChoices(base);
  const nodes = choices.data ?? [];
  const create = useStringDialogParam("new_chain");
  const [editing, setEditing] = useState<ChainItem | null>(null);
  const [detailChain, setDetailChain] = useState<ChainItem | null>(null);
  const { run: act, isBusy } = useRowAction<number>({ refetch: chains.refetch });
  const chainItems = chains.data?.items ?? [];
  const chainHealthQ = useObjectHealth("chain", chainItems.map((c) => c.id));
  const chainHealthMap = healthBucketsByKey(chainHealthQ.data);
  useConsoleContext({ list: { total: chainItems.length, items: chainItems.map((c) => ({ type: "chain", id: c.id, name: c.name })) } });
  if (chains.isPending || choices.isPending || chains.error || choices.error)
    return <State loading={chains.isPending || choices.isPending} error={chains.error ?? choices.error} onRetry={() => { void chains.refetch(); void choices.refetch(); }} />;
  const name = (id?: number | null) => { const n = nodes.find((n) => n.id === id); return n ? nodeTitle(n) : "节点已删除"; };
  const ownerId = base === "/me" ? undefined : (Number(base.split("/").at(-1)) || undefined);
  const targetAdmin = base !== "/me";
  const chainRef = (c: ChainItem) => ({ type: "chain" as const, id: c.id, owner: ownerId, name: c.name });
  return (
    <InsetGroup
        title="链式线路"
        description="经入口节点再从订阅节点、落地代理或另一节点出去；流量只在入口计量一次。"
        actions={
          chains.data.allow_chain && (
            <Button
              size="sm"
              disabled={chains.data.items.length >= 10 || nodes.length === 0}
              onClick={() => create.open("1")}
            >
              <Plus />
              新建
            </Button>
          )
        }
      >
      {!chains.data.allow_chain && (
        <Notice role="status">{admin ? "该用户未开放链式代理，可在编辑用户中打开。" : "管理员未开放链式代理。"}</Notice>
      )}
      {chains.data.items.length === 0 ? (
        <State empty="还没有链式代理" detail="想让流量经另一个代理再出去时才需要。" />
      ) : (
        <InsetRows>
          {chains.data.items.map((c) => {
            const ref = chainRef(c);
            const entryGateId = nodes.find((n) => n.id === c.entry_node_id)?.gate_id;
            const legacyReason = [c.exit.object_state?.reason, ...(c.exit.uses ?? []).map((u) => u.reason)].find((r) => isLegacyDeletedGroupError(r));
            return (
            <InsetRow key={c.id} {...dataObject({ type: "chain", id: c.id })} className="flex flex-wrap items-center justify-between gap-2">
              <span className="min-w-0">
                <ObjectLink to={ref} admin={targetAdmin} href={objectHref(ref, { admin: targetAdmin }) ?? undefined} />{" · "}
                <ExitSummary exit={c.exit} expanded />{" "}
                {!c.enabled && (
                  <Badge variant="soft" tone="warn">
                    已停用
                  </Badge>
                )}
                <small className="block text-[var(--weir-ink-3)]">
                  {c.entry_name ?? name(c.entry_node_id)} →{" "}
                  {c.exit.kind === "socks5" || c.exit.kind === "http" || c.exit.kind === "https" ? (
                    <>
                      {exitKindName[c.exit.kind]} {c.exit.address}:{c.exit.port}
                      {admin && c.exit.username && (
                        <>
                          {" "}（{c.exit.username} / <SecretText value={c.exit.password ?? ""} />）
                        </>
                      )}
                    </>
                  ) : c.exit.kind === "link" ? (
                    <>
                      节点链接 {c.exit.address}:{c.exit.port}
                      {admin && c.exit.link && <> （<SecretText value={c.exit.link} />）</>}
                    </>
                  ) : c.exit.kind === "source" ? (
                    <SourceSummary choice={c.exit.source} resolved={c.exit.resolved} />
                  ) : (
                    name(c.exit.node_id)
                  )}
                </small>
                {legacyReason && <small className="block text-[var(--weir-bad-ink)]">{legacyReason}</small>}
                <small className="block text-[var(--weir-ink-3)]">{probeText(pickExitProbe(c.exit, entryGateId))}</small>
              </span>
              <span className="actions flex flex-wrap items-center gap-2">
                {chainHealthQ.error ? (
                  <span className="text-fine text-[var(--weir-ink-3)]" title={clause(chainHealthQ.error)}>健康未知</span>
                ) : (
                  <HealthStrip
                    buckets={chainHealthMap.get(String(c.id))}
                    bucketsFrom={chainHealthQ.data?.buckets_from}
                    label={`${c.name} 近 24 小时健康`}
                  />
                )}
                {legacyReason && (
                  <Button size="sm" variant="outline" onClick={() => setEditing(c)}>
                    重新选择
                  </Button>
                )}
                <Button size="sm" variant="ghost" onClick={() => setDetailChain(c)}>
                  详情
                </Button>
                <Switch
                  aria-label={"启用 " + c.name}
                  checked={c.enabled}
                  disabled={isBusy(c.id) || isBusy(-c.id)}
                  onCheckedChange={(v) =>
                    act(c.id, () => api(`${base}/chains/${c.id}`, "PATCH", { enabled: v }), v ? "已启用" : "已停用")
                  }
                />
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={"编辑 " + c.name}
                  disabled={isBusy()}
                  onClick={() => setEditing(c)}
                >
                  <Pencil />
                </Button>
                <Button
                  size="icon-sm"
                  variant="destructive"
                  aria-label={"删除 " + c.name}
                  disabled={isBusy()}
                  busy={isBusy(-c.id)}
                  busyText="正在删除"
                  onClick={async () =>
                    (await confirm({ title: `删除链式代理「${c.name}」？`, confirmText: "删除", tone: "danger" })) &&
                    act(-c.id, () => api(`${base}/chains/${c.id}`, "DELETE"), "已删除")
                  }
                >
                  <Trash2 />
                </Button>
              </span>
            </InsetRow>
            );
          })}
        </InsetRows>
      )}
      {detailChain && (
        <Dialog open onOpenChange={(o) => !o && setDetailChain(null)}>
          <DialogContent size="lg">
            <DialogTitle>{detailChain.name}</DialogTitle>
            <DialogDescription>链式线路关系、此刻状态、实测可达性与近 24 小时问题</DialogDescription>
            <ObjectContext type="chain" objectKey={detailChain.id} />
          </DialogContent>
        </Dialog>
      )}
      {(create.value || editing) && (
        <ChainForm
          key={editing ? `edit:${editing.id}` : "new"}
          base={base}
          nodes={nodes}
          admin={admin}
          allowChain={chains.data.allow_chain}
          editing={editing ?? undefined}
          close={() => {
            if (editing) setEditing(null);
            else create.close();
          }}
          saved={() => {
            if (editing) setEditing(null);
            else create.close();
            void chains.refetch();
          }}
        />
      )}
    </InsetGroup>
  );
}

function ChainForm({
  base,
  nodes,
  admin,
  allowChain,
  editing,
  close,
  saved,
}: {
  base: string;
  nodes: NodeOption[];
  admin?: boolean;
  allowChain: boolean;
  editing?: ChainItem;
  close: () => void;
  saved: () => void;
}) {
  const [name, setName] = useState(editing?.name ?? "");
  const [entry, setEntry] = useState(editing?.entry_node_id ?? nodes[0]?.id ?? 0);
  const [changeExit, setChangeExit] = useState(!editing);
  const [exitId, setExitId] = useState<number | undefined>();
  // 授权的机场节点排第一个；为空时默认填代理。
  const groups = useQuery({
    queryKey: ["chain-sources", base],
    enabled: changeExit,
    queryFn: async () => (await api(base === "/me" ? "/me/chain-sources" : `${base}/chain-sources`)).items as unknown[],
  });
  const [exit, setExit] = useState<ExitSpec | null>(null);
  // 来源列表没读到时不按「有机场节点」默认：等读到再定，读失败时说明原因并可重新读取
  const current: ExitSpec = exit ?? (groups.data && groups.data.length === 0 ? { kind: "socks5" } : { kind: "source", mode: "node" });
  const confirm = useConfirm();
  const entryChanged = editing ? entry !== editing.entry_node_id : false;
  const exitChanged = editing ? changeExit && Boolean(exitId || exit) : true;
  const needsProbe = !editing || entryChanged || exitChanged;
  const dirty = editing
    ? name.trim() !== editing.name || entryChanged || exitChanged
    : !!name || entry !== (nodes[0]?.id ?? 0) || !!exitId || !!exit;
  const markSaved = useUnsavedChanges(dirty);
  const save = useFormAction(
    (track) => {
      if (editing) {
        const body: Record<string, unknown> = { name: name.trim() };
        if (entryChanged) body.entry_node_id = entry;
        if (changeExit) {
          if (exitId) body.exit_id = exitId;
          else if (exit) body.exit = current;
        }
        return api(`${base}/chains/${editing.id}`, "PATCH", body, track);
      }
      return api(base + "/chains", "POST", { name: name.trim(), entry_node_id: entry, ...(exitId ? { exit_id: exitId } : { exit: current }) }, track);
    },
    {
      fields: {
        invalid_name: "name",
        entry_not_allowed: "entry",
        exit_not_allowed: "exit_id",
        ...(changeExit && !exitId ? exitErrorFields(current.kind) : {}),
      },
      onSuccess: () => { markSaved(); saved(); },
      onDetach: () => { markSaved(); close(); },
      wait: needsProbe
        ? () => ({ label: `正在让入口 VPS 经出口实测（${nodes.find((n) => n.id === entry)?.name ?? "入口节点"}）`, max: 45 })
        : undefined,
    },
  );
  const requestClose = async () => {
    if (save.busy && !save.detachable) return;
    if (!dirty || await confirm(discardChangesConfirm("链式代理尚未保存。"))) {
      save.leave(); markSaved(); close();
    }
  };
  useConsoleContext({
    dialog: { title: editing ? "编辑链式代理" : "新建链式代理" },
    object: editing ? { type: "chain", id: editing.id, name: editing.name } : undefined,
    form: [
      field("name", "名称", name),
      field("entry_node_id", "入口节点", nodes.find((n) => n.id === entry)?.name),
      ...(changeExit
        ? [
            field("exit_kind", "出口类型", exitKindName[current.kind]),
            ...(["socks5", "http", "https"].includes(current.kind)
              ? [field("address", "代理地址", current.address), field("port", "端口", current.port), field("username", "用户名", current.username), field("password", "代理密码", current.password, true)]
              : []),
            ...(current.kind === "link" ? [field("link", "节点链接", current.link, true)] : []),
          ]
        : []),
    ],
  });
  return (
    <Dialog open onOpenChange={(o) => { if (!o) void requestClose(); }}>
        <DialogContent size="lg">
        <DialogTitle>{editing ? "编辑链式代理" : "新建链式代理"}</DialogTitle>
        <DialogDescription>
          {editing
            ? "仅修改显示名称会直接保存；修改入口节点或更换出口将由入口 VPS 重新实测。"
            : "作为一条新节点加入订阅；由所选入口所在的 VPS 实测连通后生效。"}
        </DialogDescription>
        {editing && <ObjectContext type="chain" objectKey={editing.id} compact />}
        <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
          <FormGrid>
            <Field label="显示名称" name="name" required>
              <Input required maxLength={100} placeholder="例如：东京 ⇢ 住宅代理" value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <Field label="入口节点" name="entry" required>
              <Select
                required
                disabled={Boolean(editing && !allowChain)}
                value={entry ? String(entry) : ""}
                onValueChange={(v) => {
                  setEntry(Number(v));
                  setExitId(undefined);
                }}
              >
                <SelectTrigger>
                  <SelectValue>{nodes.find((n) => n.id === entry) ? <NodeSummary node={nodes.find((n) => n.id === entry)!} compact /> : "请选择"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {nodes.map((n) => (
                    <SelectItem key={n.id} value={String(n.id)}>
                      <NodeSummary node={n} />
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </FormGrid>
          {editing && !changeExit ? (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-4)] py-[var(--weir-space-3)]">
              <div className="min-w-0">
                <span className="block text-meta text-[var(--weir-ink-3)]">当前出口</span>
                <ExitSummary exit={editing.exit} expanded />
              </div>
              {allowChain && (
                <Button type="button" size="sm" variant="outline" onClick={() => setChangeExit(true)}>
                  更换出口
                </Button>
              )}
            </div>
          ) : groups.isPending || groups.error ? (
            <State loading={groups.isPending} error={groups.error} onRetry={() => groups.refetch()} />
          ) : (
            <div className="stack">
              {editing && (
                <div className="flex items-center justify-between gap-2">
                  <small className="text-[var(--weir-ink-3)]">选择或填写新出口，保存时会由入口 VPS 实测。</small>
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    onClick={() => {
                      setChangeExit(false);
                      setExitId(undefined);
                      setExit(null);
                    }}
                  >
                    保留原出口
                  </Button>
                </div>
              )}
              <ExitSelector
                key={entry}
                gateId={nodes.find((n) => n.id === entry)?.gate_id ?? 0}
                exitId={exitId}
                onExitId={setExitId}
                ownerUserId={admin ? Number(base.split("/").at(-1)) : undefined}
                value={current}
                onChange={setExit}
                admin={false}
                sourcePath={base === "/me" ? "/me/chain-sources" : `${base}/chain-sources`}
                nodes={nodes.filter((n) => n.gate_id !== nodes.find((x) => x.id === entry)?.gate_id)}
                nodeHint="出口需要你可用的另一个节点。"
              />
            </div>
          )}
          <DialogFooter error={save.error} status={save.wait && <WaitText wait={save.wait} />}>
            <Button type="button" variant="ghost" disabled={save.busy} onClick={() => void requestClose()}>
              取消
            </Button>
            <Button
              type="submit"
              disabled={save.busy || (editing ? !dirty : false) || (changeExit && !groups.data)}
              busy={save.busy}
              busyText={needsProbe ? "正在实测并保存…" : "正在保存…"}
            >
              保存
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

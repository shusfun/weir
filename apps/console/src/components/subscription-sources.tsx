// 订阅源：机场订阅地址。拉取走「指定 VPS → 默认 VPS → 其他在线 VPS → 中心直连」，拉到后在同一台 VPS 上检测节点。
// 每一行先回答「这个源现在能用多少、下次什么时候刷新、上次是谁拉的」，内部处理参数收进「高级」。
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useQueryClient, type QueryKey } from "@tanstack/react-query";
import { useFormGuard } from "../lib/dirty";
import { useSources } from "../lib/subscription-sources";
import { ActionGroup, Badge, Button, Card, CardContent, Collapsible, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, FormGrid, Input, Notice, PageState, Readout, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SkeletonList, SkeletonTable, SwitchField, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, Textarea, TrafficUsage, useConfirm, useToast } from "@weir/ui";
import { Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api, ApiError, translateErrorCode } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { WaitText } from "./wait";
import { date, bytes, unixSeconds } from "../lib/models";
import type { InspectedNode, Source, SourceHealth, SourceInspection } from "../lib/subscriptions";
import type { Operator } from "../lib/operator";
import { OperatorEditor } from "./operator-editor";
import { State } from "./feedback";
import { dataObject, ObjectLink, useDialogParam } from "./object-link";
import { field, useConsoleContext } from "../lib/console-context";
import { objectStatus, type SubSourceDeletePreviewResponse } from "../lib/core";
import { formatHost, maskSensitiveText, maskURLHost, usePrivacy } from "../lib/privacy";
import { refreshChoices, refreshText, SourceGateSelect } from "./source-gate";
import { resolveSourceTraffic, sourceTrafficUsed } from "../lib/traffic-state";
function decodeBase64Title(raw?: string | null): string {
  const value = (raw ?? "").trim();
  if (!value) return "";
  if (!value.toLowerCase().startsWith("base64:")) return value;
  const payload = value.slice(7).trim().replace(/-/g, "+").replace(/_/g, "/");
  if (!payload) return "";
  try {
    const padded = payload + "=".repeat((4 - (payload.length % 4)) % 4);
    const bin = atob(padded);
    const buf = Uint8Array.from(bin, (ch) => ch.charCodeAt(0));
    const decoded = new TextDecoder("utf-8", { fatal: true }).decode(buf).trim();
    if (!decoded || /[\u0000-\u001f\u007f]/.test(decoded)) return "";
    return decoded;
  } catch {
    return "";
  }
}

function urlHost(raw?: string | null): string {
  if (!raw) return "";
  try {
    return new URL(raw).hostname;
  } catch {
    return "";
  }
}

export function sourceLabel(s: Partial<Pick<Source, "id" | "name" | "title" | "url">>): string {
  return (
    decodeBase64Title(s.name) ||
    decodeBase64Title(s.title) ||
    urlHost(s.url) ||
    (s.id ? `订阅源 #${s.id}` : "未命名订阅源")
  );
}

// 可用数一句话：未检测的单独说，不算进不可用
function healthText(h: SourceHealth | null | undefined, nodeCount: number, fetched: boolean) {
  if (!h) return fetched ? `${nodeCount} 个节点 · 未检测` : "还没有拉取";
  const parts = [`${h.alive}/${h.total} 可用`];
  if (h.unchecked) parts.push(`${h.unchecked} 个未检测`);
  if (h.checked_at) parts.push(`${date(h.checked_at)} 检测`);
  return parts.join(" · ");
}

// 地区小标签：可用数最多的前几个
function topRegions(h: SourceHealth | null | undefined, limit = 4) {
  if (!h?.regions) return [];
  return Object.entries(h.regions).sort((a, b) => b[1] - a[1]).slice(0, limit).map(([region, total]) => ({ region, total, alive: h.region_alive?.[region] ?? 0 }));
}

function refreshLine(s: Source) {
  const next = s.next_refresh_at ? `下次 ${date(s.next_refresh_at)}` : s.effective_refresh_hours ? "" : "不自动刷新";
  const last = s.last_attempt_at ? `${date(s.last_attempt_at)} 由 ${s.last_location_label || "未知"} 拉取${s.last_error ? "失败" : ""}` : "";
  return [next, last].filter(Boolean).join(" · ");
}

function changeText(c: Source["change"]) {
  if (!c || !c.added && !c.removed && !c.renamed) return "";
  return ["较上次", c.added ? `+${c.added}` : "", c.removed ? `−${c.removed}` : "", c.renamed ? `改名 ${c.renamed}` : ""].filter(Boolean).join(" ");
}

function useRefresh(refetch: () => unknown) {
  const toast = useToast();
  const row = useRowAction<string>({ refetch });
  const refresh = (s: Source) => row.run("refresh:" + s.id, async (track) => {
    const r = await api(`/admin/subscriptions/sources/${s.id}/refresh`, "POST", {}, track) as { source: Source };
    const h = r.source.health;
    if (r.source.last_error) toast("刷新没有成功", { tone: "bad", description: translateErrorCode(r.source.last_error) });
    else toast("已刷新", { tone: "ok", description: healthText(h, r.source.node_count, true) });
  }, undefined, { wait: { label: `正在拉取并检测「${sourceLabel(s)}」` } });
  return { ...row, refresh };
}

const acceptEmptyInvalidationKeys: QueryKey[] = [
  ["subscription-sources"],
  ["subscription-profiles"],
  ["subscription-profile-nodes"],
];

function useAcceptEmpty() {
  const toast = useToast();
  const row = useRowAction<string>({ invalidate: acceptEmptyInvalidationKeys });
  const acceptEmpty = (s: Source) => row.run("accept-empty:" + s.id, async (track) => {
    const r = await api(`/admin/subscriptions/sources/${s.id}/accept-empty`, "POST", {}, track) as { source: Source };
    if (r.source.last_error) toast("接受空结果未完成", { tone: "bad", description: translateErrorCode(r.source.last_error) });
    else toast("已接受空结果", { tone: "ok", description: `当前节点数：${r.source.node_count}` });
  }, undefined, { fail: "接受空结果失败", wait: { label: `正在接受「${sourceLabel(s)}」的空结果` } });
  return { ...row, acceptEmpty };
}

function SourceDeletePreviewDialog({
  source,
  onClose,
  onDeleted,
}: {
  source: Source | null;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const { masked } = usePrivacy();
  const toast = useToast();
  const client = useQueryClient();
  const [preview, setPreview] = useState<SubSourceDeletePreviewResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [staleNotice, setStaleNotice] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState("");

  const sourceId = source?.id ?? 0;

  const loadPreview = useCallback(async () => {
    if (!sourceId) return;
    setLoading(true);
    setLoadError("");
    try {
      const res = (await api(
        `/admin/subscriptions/sources/${sourceId}/delete-preview`,
        "POST",
        {},
      )) as SubSourceDeletePreviewResponse;
      setPreview(res);
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, [sourceId]);

  useEffect(() => {
    if (!source) {
      setPreview(null);
      setLoadError("");
      setStaleNotice("");
      setDeleteError("");
      return;
    }
    void loadPreview();
  }, [source, loadPreview]);

  if (!source) return null;

  const handleConfirmDelete = async () => {
    if (!preview || preview.blocked || deleting) return;
    setDeleting(true);
    setDeleteError("");
    setStaleNotice("");
    try {
      await api(`/admin/subscriptions/sources/${source.id}`, "DELETE", {
        preview_token: preview.preview_token,
      });
      toast("订阅源已删除", { tone: "ok" });
      await Promise.all([
        client.invalidateQueries({ queryKey: ["subscription-sources"] }),
        client.invalidateQueries({ queryKey: ["subscription-profiles"] }),
        client.invalidateQueries({ queryKey: ["exits"] }),
        client.invalidateQueries({ queryKey: ["nodes"] }),
        client.invalidateQueries({ queryKey: ["gates"] }),
        client.invalidateQueries({ queryKey: ["routes"] }),
        client.invalidateQueries({ queryKey: ["users"] }),
      ]);
      onDeleted();
    } catch (e) {
      if (e instanceof ApiError && e.code === "delete_preview_stale") {
        setStaleNotice("影响范围已变化或删除预览已过期，已自动为您重新拉取最新预览，请核对后再确认。");
        await loadPreview();
        return;
      }
      setDeleteError(e instanceof Error ? e.message : String(e));
    } finally {
      setDeleting(false);
    }
  };

  const hasCascade =
    preview &&
    (preview.exits.length > 0 ||
      preview.exit_bindings.length > 0 ||
      preview.blocking_exits.length > 0 ||
      preview.profiles.length > 0 ||
      preview.nodes.length > 0 ||
      preview.chains.length > 0 ||
      preview.policy_groups.length > 0 ||
      preview.routes.length > 0);

  return (
    <Dialog open onOpenChange={(o) => !o && !deleting && onClose()}>
      <DialogContent size="lg">
        <DialogTitle>删除订阅源「{sourceLabel(source)}」？</DialogTitle>
        <DialogDescription>
          删除前核对引用此订阅源的出口（ADR 0032）、保留绑定与订阅组，避免级联失效或断流。
        </DialogDescription>
        <div className="stack">
          {staleNotice && <Notice tone="warn">{staleNotice}</Notice>}
          {loading ? (
            <State loading skeleton={<SkeletonList rows={3} lines={2} />} />
          ) : loadError ? (
            <State error={new Error(loadError)} onRetry={() => void loadPreview()} />
          ) : preview ? (
            <>
              {preview.blocked && (
                <Notice tone="bad">
                  <div className="stack-tight">
                    <strong>{preview.block_reason || "仍有落地代理或绑定引用此订阅源，暂时无法删除。"}</strong>
                    <small>请先前往下方列出的落地代理切换或解绑订阅源，然后点击「重新检查」。</small>
                  </div>
                </Notice>
              )}

              {!hasCascade && !preview.blocked && (
                <Notice tone="info">当前没有引用此订阅源的落地代理、保留绑定或订阅组，可直接删除。</Notice>
              )}

              {preview.exits.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">引用此源的落地代理（ADR 0032 · {preview.exits.length}）</b>
                  <div className="flex flex-wrap gap-2">
                    {preview.exits.map((ex) => (
                      <ObjectLink key={ex.id} to={{ type: "exit", id: ex.id, name: ex.name }} />
                    ))}
                  </div>
                </div>
              )}

              {preview.exit_bindings.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">已下发快照保留绑定（{preview.exit_bindings.length}）</b>
                  <div className="flex flex-wrap gap-2">
                    {preview.exit_bindings.map((b, idx) => (
                      <span key={`${b.id}:${b.gate_id ?? 0}:${idx}`} className="inline-flex items-center gap-1.5">
                        <ObjectLink to={{ type: "exit", id: b.id, name: b.name }} />
                        {b.gate_id ? (
                          <ObjectLink to={{ type: "gate", id: b.gate_id, name: `VPS #${b.gate_id}` }} />
                        ) : null}
                      </span>
                    ))}
                  </div>
                </div>
              )}

              {preview.blocking_exits.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">额外阻塞出口（{preview.blocking_exits.length}）</b>
                  <div className="flex flex-wrap gap-2">
                    {preview.blocking_exits.map((ex) => (
                      <ObjectLink key={ex.id} to={{ type: "exit", id: ex.id, name: ex.name }} />
                    ))}
                  </div>
                </div>
              )}

              {preview.profiles.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">订阅组引用（{preview.profiles.length}）</b>
                  <div className="flex flex-wrap gap-2">
                    {preview.profiles.map((p) => (
                      <span key={p.id} className="inline-flex items-center gap-1">
                        <ObjectLink to={{ type: "profile", id: p.id, name: p.name }} />
                        <Badge variant="soft" tone={p.reference_type === "all_sources" ? "neutral" : "warn"}>
                          {p.reference_type === "all_sources" ? "全部来源（自动排除）" : "显式引用（将移除）"}
                        </Badge>
                      </span>
                    ))}
                  </div>
                </div>
              )}

              {preview.nodes.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">关联入口节点（{preview.nodes.length}）</b>
                  <div className="flex flex-wrap gap-2">
                    {preview.nodes.map((nd) => (
                      <ObjectLink key={nd.id} to={{ type: "node", id: nd.id, name: nd.name }} />
                    ))}
                  </div>
                </div>
              )}

              {preview.chains.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">关联链式代理（{preview.chains.length}）</b>
                  <div className="flex flex-wrap gap-2">
                    {preview.chains.map((ch) => (
                      <ObjectLink key={ch.id} to={{ type: "chain", id: ch.id, owner: ch.user_id, name: ch.name }} />
                    ))}
                  </div>
                </div>
              )}

              {preview.policy_groups.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">受影响策略分组（{preview.policy_groups.length}）</b>
                  <div className="flex flex-wrap gap-2">
                    {preview.policy_groups.map((pg) => (
                      <span key={`${pg.user_id}:${pg.group_id}`} className="inline-flex items-center gap-1">
                        <ObjectLink
                          to={{
                            type: "proxy_group",
                            key: `${pg.user_id}:${pg.group_id}`,
                            owner: pg.user_id,
                            name: `${pg.group_name}（${pg.user_email}）`,
                          }}
                        />
                        <Badge variant="soft" tone={pg.will_delete ? "warn" : "neutral"}>
                          {pg.will_delete ? "将被删除" : "移除成员"}
                        </Badge>
                      </span>
                    ))}
                  </div>
                </div>
              )}

              {preview.routes.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">关联服务端路由（{preview.routes.length}）</b>
                  <div className="flex flex-wrap gap-2">
                    {preview.routes.map((rt) => (
                      <ObjectLink
                        key={rt.id}
                        to={{ type: "route", id: rt.id, name: formatHost(rt.domain || rt.ip, masked) }}
                      />
                    ))}
                  </div>
                </div>
              )}
            </>
          ) : null}
        </div>
        <DialogFooter error={deleteError}>
          <Button type="button" variant="ghost" disabled={deleting} onClick={onClose}>
            取消
          </Button>
          {preview?.blocked ? (
            <Button type="button" variant="outline" disabled={loading} busy={loading} onClick={() => void loadPreview()}>
              重新检查
            </Button>
          ) : (
            <Button
              type="button"
              variant="destructive"
              disabled={!preview || loading || deleting}
              busy={deleting}
              busyText="正在删除…"
              onClick={() => void handleConfirmDelete()}
            >
              确认删除
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function SourcesPanel() {
  const { masked } = usePrivacy();
  const q = useSources();
  const detail = useDialogParam("source", q.data?.items, q.isSuccess);
  const [edit, setEdit] = useState<Source | "new" | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Source | null>(null);
  const { refresh, isBusy, waitFor } = useRefresh(q.refetch);
  useConsoleContext({ tab: "订阅源", list: { total: q.data?.items.length ?? 0, items: (q.data?.items ?? []).slice(0, 20).map((s) => ({ type: "source", name: sourceLabel(s), id: s.id })) } });
  return (
    <section className="stack">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-meta text-[var(--weir-ink-3)]">
          {q.data && q.data.items.length > 0 ? `上游流量合计 · ${q.data.traffic.sources} 个来源报告了流量` : "填上机场订阅地址，用你的 VPS 拉取并检测节点"}
        </span>
        <Button size="sm" onClick={() => setEdit("new")}><Plus />添加订阅源</Button>
      </div>
      {q.isPending || q.error ? (
        <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} skeleton={<SkeletonTable card={false} columns={["名称", "可用", "用量", "刷新", ""]} rows={4} lines={2} />} />
      ) : q.data.items.length === 0 ? (
        <State empty="还没有订阅源" detail="添加后会立即用 VPS 拉取并检测节点，再到「订阅组」按地区、倍率挑选，分给用户。" />
      ) : (
        <>
          {q.data.traffic.sources > 0 && (() => {
            const summaryTraffic = resolveSourceTraffic({ used: q.data.traffic.used, quota: q.data.traffic.total, formatBytes: bytes });
            return summaryTraffic.mode === "meter"
              ? <TrafficUsage used={summaryTraffic.used} quota={summaryTraffic.quota} unlimited={summaryTraffic.unlimited} />
              : <span className="text-meta tabular-nums text-[var(--weir-ink-2)]">{summaryTraffic.text}</span>;
          })()}
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {[...q.data.items].sort((a, b) => Number(!!b.last_error) - Number(!!a.last_error)).map((s) => {
              const labelText = sourceLabel(s);
              const ui = s.user_info;
              const traffic = resolveSourceTraffic({ used: sourceTrafficUsed(ui), quota: ui?.total, formatBytes: bytes });
              const [label, tone] = objectStatus(s.object_state);
              const change = changeText(s.change);
              const wait = waitFor("refresh:" + s.id);
              return (
                <Card key={s.id} className={`flex h-full flex-col ${s.last_error ? "border-[var(--weir-bad)]" : ""}`} {...dataObject({ type: "source", id: s.id })}>
                  <CardContent className="flex flex-1 flex-col gap-[var(--weir-space-3)]">
                    <div className="flex items-start justify-between gap-[var(--weir-space-2)]">
                      <div className="min-w-0 flex-1">
                        <strong className="block min-w-0 truncate" title={labelText}>
                          <ObjectLink className="block max-w-full min-w-0 truncate" to={{ type: "source", id: s.id, name: labelText }}>
                            <span className="block truncate">{labelText}</span>
                          </ObjectLink>
                        </strong>
                        <small className="block tabular-nums text-[var(--weir-ink-2)]">{healthText(s.health, s.node_count, !!s.fetched_at)}{change ? ` · ${change}` : ""}</small>
                      </div>
                      {tone !== "ok" && <Badge variant="status" tone={tone === "bad" ? "bad" : tone === "warn" ? "warn" : "neutral"}>{label}</Badge>}
                    </div>
                    {topRegions(s.health).length > 0 && <div className="flex flex-wrap gap-[var(--weir-gap-5)]">{topRegions(s.health).map((r) => <Badge key={r.region} variant="tag">{r.region} {r.alive}/{r.total}</Badge>)}</div>}
                    {traffic.mode === "meter" ? (
                      <TrafficUsage used={traffic.used} quota={traffic.quota} unlimited={traffic.unlimited} />
                    ) : (
                      <span className="text-meta tabular-nums text-[var(--weir-ink-2)]">{traffic.text}</span>
                    )}
                    {ui?.expire ? <small className="tabular-nums text-[var(--weir-ink-3)]">{unixSeconds(ui.expire)} 到期</small> : null}
                    <small className="break-words tabular-nums text-[var(--weir-ink-3)]">{s.refreshing ? "正在拉取…" : refreshLine(s)}</small>
                    {s.last_route_reason && <small className="break-words text-[var(--weir-warn-ink)]">{maskSensitiveText(s.last_route_reason, masked)}</small>}
                    {s.last_error === "source_empty_rejected" ? (
                      <small className="break-words text-[var(--weir-warn-ink)]">
                        上游返回空结果，已保留上次的节点{s.empty_notice ? `（${maskSensitiveText(s.empty_notice, masked)}）` : ""}
                      </small>
                    ) : s.last_error ? (
                      <small className="break-words text-[var(--weir-bad-ink)]">{maskSensitiveText(translateErrorCode(s.last_error), masked)}</small>
                    ) : null}
                    {wait && <WaitText wait={wait} />}
                    <ActionGroup wrap={false} className="mt-auto pt-[var(--weir-space-2)]">
                      <Button size="sm" variant="outline" busy={isBusy("refresh:" + s.id)} busyText="正在刷新" onClick={() => void refresh(s)}><RefreshCw aria-hidden />刷新</Button>
                      <Button size="icon-sm" variant="ghost" title="编辑" aria-label={"编辑 " + labelText} onClick={() => setEdit(s)}><Pencil aria-hidden /></Button>
                      <Button size="icon-sm" variant="ghost" title="删除" aria-label={"删除 " + labelText} onClick={() => setDeleteTarget(s)}><Trash2 aria-hidden /></Button>
                    </ActionGroup>
                  </CardContent>
                </Card>
              );
            })}
          </div>
        </>
      )}
      {detail.current && <Dialog open onOpenChange={o => !o && detail.close()}><DialogContent size="xl"><DialogTitle>{sourceLabel(detail.current)}</DialogTitle><DialogDescription>{healthText(detail.current.health, detail.current.node_count, !!detail.current.fetched_at)}</DialogDescription><SourceDetail key={detail.current.id} id={String(detail.current.id)} /></DialogContent></Dialog>}
      {edit && <SourceForm value={edit} close={() => setEdit(null)} saved={() => { setEdit(null); void q.refetch(); }} />}
      <SourceDeletePreviewDialog source={deleteTarget} onClose={() => setDeleteTarget(null)} onDeleted={() => { setDeleteTarget(null); void q.refetch(); }} />
    </section>
  );
}

// 「地区 × 倍率」统计：订阅组按这些属性挑节点，这里先让人看清这个源里有什么
function HealthBreakdown({ h }: { h: SourceHealth }) {
  const regions = Object.entries(h.regions ?? {}).sort((a, b) => b[1] - a[1]);
  const multipliers = Object.entries(h.multipliers ?? {}).sort((a, b) => (a[0] === "未标注" ? 1 : b[0] === "未标注" ? -1 : Number(a[0]) - Number(b[0])));
  return <div className="grid gap-[var(--weir-space-3)] md:grid-cols-2">
    <Table>
      <TableHeader><TableRow><TableHead>地区</TableHead><TableHead className="text-right">可用 / 总数</TableHead></TableRow></TableHeader>
      <TableBody>{regions.map(([r, total]) => <TableRow key={r}><TableCell>{r}</TableCell><TableCell className="text-right font-mono tabular-nums">{h.region_alive?.[r] ?? 0} / {total}</TableCell></TableRow>)}</TableBody>
    </Table>
    <Table>
      <TableHeader><TableRow><TableHead>倍率</TableHead><TableHead className="text-right">节点数</TableHead></TableRow></TableHeader>
      <TableBody>{multipliers.map(([m, n]) => <TableRow key={m}><TableCell>{m === "未标注" ? m : `${m} 倍`}</TableCell><TableCell className="text-right font-mono tabular-nums">{n}</TableCell></TableRow>)}</TableBody>
    </Table>
  </div>;
}

export function SourceDetail({ id }: { id: string }) {
  const { masked } = usePrivacy();
  const confirm = useConfirm();
  const navigate = useNavigate();
  const q = useSources();
  const [edit, setEdit] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<Source | null>(null);
  const { refresh, isBusy, waitFor } = useRefresh(q.refetch);
  const { acceptEmpty, isBusy: isAcceptBusy, waitFor: acceptWaitFor } = useAcceptEmpty();
  const item = q.data?.items.find((s) => String(s.id) === id);
  useConsoleContext({ object: item ? { type: "source", id: item.id, name: sourceLabel(item) } : undefined, dialog: { title: "订阅源详情" } });
  if (q.isPending) return <State loading />;
  if (q.error) return <State error={q.error} onRetry={() => void q.refetch()} />;
  if (!item) return <PageState kind="empty" title="没有这个订阅源" detail="它可能已被删除，或你没有权限查看。" action={<Link to="/subscriptions?tab=sources">返回订阅源</Link>} />;
  const source = item;
  const ui = source.user_info;
  const traffic = resolveSourceTraffic({ used: sourceTrafficUsed(ui), quota: ui?.total, formatBytes: bytes });
  const wait = waitFor("refresh:" + source.id);
  const acceptWait = acceptWaitFor("accept-empty:" + source.id);
  const busyAny = isBusy() || isAcceptBusy();
  async function handleAcceptEmpty() {
    const ok = await confirm({
      title: `接受「${sourceLabel(source)}」的空结果？`,
      description: "确认后将清空该订阅源现有的节点缓存，可能影响引用它的订阅组与出口。",
      confirmText: "接受空结果",
      tone: "danger",
    });
    if (!ok) return;
    await acceptEmpty(source);
  }
  return (
    <section className="stack">
      <div className="flex flex-wrap gap-1.5">
        <Button size="sm" variant="outline" disabled={busyAny} busy={isBusy("refresh:" + source.id)} busyText="正在刷新" onClick={() => void refresh(source)}><RefreshCw />刷新</Button>
        <Button size="sm" variant="outline" disabled={busyAny} onClick={() => setEdit(true)}>编辑</Button>
        <Button size="sm" variant="ghost" disabled={busyAny} onClick={() => setDeleteTarget(source)}><Trash2 />删除</Button>
      </div>
      {(wait || acceptWait) && <WaitText wait={(wait || acceptWait)!} />}
      {source.last_error === "source_empty_rejected" ? (
        <Notice tone="warn">
          <div className="stack-tight">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <strong>上游返回空结果，已保留上次的节点</strong>
              <Button
                size="sm"
                variant="destructive"
                disabled={busyAny}
                busy={isAcceptBusy("accept-empty:" + source.id)}
                busyText="正在接受…"
                onClick={() => void handleAcceptEmpty()}
              >
                接受空结果
              </Button>
            </div>
            {source.empty_notice && (
              <small className="break-words">
                上游提示：{maskSensitiveText(source.empty_notice, masked)}
              </small>
            )}
            <small className="tabular-nums">
              拒绝时间：{source.empty_rejected_at ? date(source.empty_rejected_at) : "未知"}
            </small>
          </div>
        </Notice>
      ) : source.last_error ? (
        <Notice tone="bad">{maskSensitiveText(translateErrorCode(source.last_error), masked)}</Notice>
      ) : source.last_route_reason ? (
        <Notice tone="warn">{maskSensitiveText(source.last_route_reason, masked)}</Notice>
      ) : null}
      <div className="grid gap-3 sm:grid-cols-3">
        <Readout label="可用节点" value={source.health ? `${source.health.alive} / ${source.health.total}` : null} caption={source.health?.reason || (source.health?.checked_at ? `${date(source.health.checked_at)} 检测` : "未检测")} />
        <Readout label="用量" value={traffic.text} caption={ui?.expire ? `到期 ${unixSeconds(ui.expire)}` : "到期未知"} />
        <Readout label="拉取" value={source.gate?.name ?? "自动"} caption={source.last_attempt_at ? `上次由 ${source.last_location_label || "未知"} 拉取` : "还没有拉取"} />
        <Readout label="自动刷新" value={source.effective_refresh_hours ? refreshText(source.effective_refresh_hours) : "不自动刷新"} caption={source.next_refresh_at ? `下次 ${date(source.next_refresh_at)}` : source.refresh_hours ? "" : "跟随默认设置"} />
        <Readout label="节点变化" value={changeText(source.change) || null} caption={source.change?.samples?.slice(0, 3).join("、")} />
        <Readout label="订阅地址" value={source.url ? maskURLHost(source.url, masked) : null} />
      </div>
      {source.health && source.health.total > 0 && <HealthBreakdown h={source.health} />}
      {source.remark && <p className="text-body text-[var(--weir-ink-2)]">{source.remark}</p>}
      {edit && <SourceForm value={source} close={() => setEdit(false)} saved={() => { setEdit(false); void q.refetch(); }} />}
      <SourceDeletePreviewDialog
        source={deleteTarget}
        onClose={() => setDeleteTarget(null)}
        onDeleted={() => {
          setDeleteTarget(null);
          navigate("/subscriptions?tab=sources", { replace: true });
        }}
      />
    </section>
  );
}

const flags = [
  ["enabled", "启用"],
  ["node_cache", "拉取失败时沿用上次结果"],
  ["plus_as_space", "名称中的 + 视为空格"],
  ["exclude_traffic", "不计入上游流量合计"],
] as const;

// 试拉结果就地显示：先看清能用多少、在哪些地区、用量到期，再决定保存
function InspectionResult({ r }: { r: SourceInspection }) {
  if (!r.ok) return <Notice tone="bad">没拉到：{r.error ? translateErrorCode(r.error) : "未知原因"}{r.route_reason ? `（${r.route_reason}）` : ""}</Notice>;
  const h = r.summary!;
  const ui = r.user_info;
  const traffic = resolveSourceTraffic({ used: sourceTrafficUsed(ui), quota: ui?.total, formatBytes: bytes });
  return <div className="stack-tight">
    <div className="grid gap-3 sm:grid-cols-3">
      <Readout label="可用节点" value={`${h.alive} / ${h.total}`} caption={h.reason || (h.unchecked ? `${h.unchecked} 个未检测` : "全部已检测")} />
      <Readout label="用量" value={traffic.text} caption={ui?.expire ? `到期 ${unixSeconds(ui.expire)}` : "到期未知"} />
      <Readout label="拉取位置" value={r.location_label || "未知"} caption={r.route_reason || undefined} />
    </div>
    {topRegions(h, 8).length > 0 && <div className="flex flex-wrap gap-1">{topRegions(h, 8).map((x) => <Badge key={x.region} variant="tag">{x.region} {x.alive}/{x.total}</Badge>)}</div>}
    <Collapsible title={`节点列表（${r.nodes?.length ?? 0}）`}>
      <Table>
        <TableHeader><TableRow><TableHead>名称</TableHead><TableHead>地区</TableHead><TableHead className="text-right">倍率</TableHead><TableHead className="text-right">检测</TableHead></TableRow></TableHeader>
        <TableBody>{(r.nodes ?? []).slice(0, 300).map((n: InspectedNode) => <TableRow key={n.identity}>
          <TableCell className="break-all">{n.name || "未命名"}</TableCell><TableCell>{n.region}</TableCell><TableCell className="text-right font-mono tabular-nums">{n.multiplier != null ? `${n.multiplier} 倍` : "未标注"}</TableCell>
          <TableCell className="text-right font-mono tabular-nums">{n.status === "alive" ? `${n.latency_ms ?? "未知"} ms` : n.status === "failed" ? <span className="text-[var(--weir-bad-ink)]">{n.why || "不可用"}</span> : <span className="text-[var(--weir-ink-3)]">未检测</span>}</TableCell>
        </TableRow>)}</TableBody>
      </Table>
    </Collapsible>
  </div>;
}

function SourceForm({ value, close, saved }: { value: Source | "new"; close: () => void; saved: () => void }) {
  const s = value === "new" ? undefined : value;
  const toast = useToast();
  const [form, setForm] = useState({
    name: s?.name ?? "", url: s?.url ?? "", user_agent: s?.user_agent ?? "", filter_include: s?.filter_include ?? "", filter_exclude: s?.filter_exclude ?? "",
    website: s?.website ?? "", remark: s?.remark ?? "", enabled: s?.enabled ?? true, node_cache: s?.node_cache ?? true, plus_as_space: s?.plus_as_space ?? false, exclude_traffic: s?.exclude_traffic ?? false,
    gate_id: s?.gate_id ?? 0, refresh_hours: s?.refresh_hours ?? 0,
  });
  const [ops, setOps] = useState<Operator[]>(s?.operators ?? []);
  const [inspection, setInspection] = useState<(SourceInspection & { for: string }) | null>(null);
  const set = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });
  const guard = useFormGuard({ form, ops }, close);
  const inspectionKey = (value: typeof form) => JSON.stringify([value.url.trim(), value.user_agent.trim(), value.plus_as_space, value.gate_id]);
  const draftKey = inspectionKey(form);
  const current = inspection && inspection.for === draftKey ? inspection : null;
  const inspect = useFormAction(
    (track) => api("/admin/subscriptions/sources/inspect", "POST", { url: form.url, user_agent: form.user_agent, plus_as_space: form.plus_as_space, gate_id: form.gate_id }, track) as Promise<SourceInspection>,
    {
      fields: { invalid_source_url: "url", source_url_credentials: "url", source_url_private: "url", source_unresolvable: "url" },
      wait: { label: "正在用 VPS 拉取并检测节点", max: 120 },
      onSuccess: (r) => {
        const gateID = r.ok && form.gate_id === 0 && r.gate_id ? r.gate_id : form.gate_id;
        setInspection({ ...r, for: inspectionKey({ ...form, gate_id: gateID }) });
        if (gateID !== form.gate_id) {
          setForm((latest) => inspectionKey(latest) === draftKey ? { ...latest, gate_id: gateID } : latest);
        }
      },
    },
  );
  const save = useFormAction(
    () => {
      const body = { ...form, operators: ops, inspection_id: current?.ok ? current.inspection_id : undefined };
      return s ? api("/admin/subscriptions/sources/" + s.id, "PATCH", body) : api("/admin/subscriptions/sources", "POST", body);
    },
    {
      fields: { invalid_source_url: "url", source_url_credentials: "url", source_url_private: "url", source_unresolvable: "url", invalid_user_agent: "user_agent", invalid_source_gate: "gate_id", invalid_refresh_hours: "refresh_hours" },
      onSuccess: (r) => {
        guard.commit();
        toast("已保存", { tone: "ok", description: (r as Source).refreshing ? "正在后台拉取并检测节点" : undefined });
        saved();
      },
    },
  );
  const text = (key: "name" | "url" | "user_agent" | "website" | "remark", label: string, hint?: string) => (
    <Field label={label} name={key} hint={hint} required={key === "url"}>
      <Input type={key === "url" ? "url" : "text"} required={key === "url"} value={form[key]} onChange={(e) => set({ [key]: e.target.value })} />
    </Field>
  );
  useConsoleContext({ dialog: { title: s ? "编辑订阅源" : "添加订阅源" }, object: s ? { type: "source", name: s.name, id: s.id } : undefined, form: Object.entries(form).map(([k, v]) => field(k, k, typeof v === "object" ? JSON.stringify(v) : v, k === "url")) });
  const busy = save.busy || inspect.busy;
  const formErrors = useMemo(() => ({ ...inspect.errors, ...save.errors }), [inspect.errors, save.errors]);
  return (
    <Dialog open onOpenChange={(o) => !o && !busy && void guard.close()}>
      <DialogContent size="lg">
        <DialogTitle>{s ? "编辑订阅源" : "添加订阅源"}</DialogTitle>
        <DialogDescription>先试拉看看能用多少节点，再保存。</DialogDescription>
        <Form busy={busy} errors={formErrors} onSubmit={() => void save.submit()}>
          {text("url", "订阅地址")}
          <FormGrid>
            {text("name", "名称", "节点会加上这个前缀（可在默认设置中关闭）。")}
            <Field label="用哪台 VPS 拉取" name="gate_id" hint="这台离线或拉不到时，自动换其他在线 VPS，最后由中心直接下载。">
              <SourceGateSelect value={form.gate_id} onChange={(gate_id) => set({ gate_id })} autoLabel="自动（默认 VPS 优先）" />
            </Field>
            <Field label="自动刷新" name="refresh_hours">
              <Select value={String(form.refresh_hours)} onValueChange={(v) => set({ refresh_hours: Number(v) || 0 })}>
                <SelectTrigger><SelectValue>{form.refresh_hours ? refreshText(form.refresh_hours) : "跟随默认设置"}</SelectValue></SelectTrigger>
                <SelectContent><SelectItem value="0">跟随默认设置</SelectItem>{refreshChoices.map((h) => <SelectItem key={h} value={String(h)}>{refreshText(h)}</SelectItem>)}</SelectContent>
              </Select>
            </Field>
          </FormGrid>
          <div className="actions">
            <Button type="button" variant="outline" disabled={!form.url.trim() || save.busy} busy={inspect.busy} busyText="正在试拉" onClick={() => void inspect.submit()}>试拉</Button>
            {inspect.wait && <WaitText wait={inspect.wait} />}
          </div>
          {inspect.error && <Notice tone="bad">{inspect.error}</Notice>}
          {current && <InspectionResult r={current} />}
          {inspection && !current && <small className="text-[var(--weir-ink-3)]">拉取参数已更改，试拉结果不再使用。</small>}
          <Collapsible title="高级">
            <div className="stack">
              <FormGrid>
                {text("user_agent", "自定义 User-Agent", "留空时按客户端类型自动选择。")}
                {text("website", "机场网站", "只作记录，中心不会访问。")}
              </FormGrid>
              <Field label="只保留（每行一条，支持正则）"><Textarea rows={2} value={form.filter_include} onChange={(e) => set({ filter_include: e.target.value })} /></Field>
              <Field label="排除（每行一条，支持正则）"><Textarea rows={2} value={form.filter_exclude} onChange={(e) => set({ filter_exclude: e.target.value })} /></Field>
              {text("remark", "备注")}
              <FormGrid>{flags.map(([k, label]) => <SwitchField key={k} label={label} checked={form[k]} onCheckedChange={(v) => set({ [k]: v })} />)}</FormGrid>
              <Collapsible title={`本源的处理链（${ops.length} 步）`}><OperatorEditor value={ops} change={setOps} /></Collapsible>
            </div>
          </Collapsible>
          <DialogFooter error={save.error}>
            <Button type="button" variant="outline" disabled={busy} onClick={() => { if (!busy) void guard.close(); }}>取消</Button>
            <Button type="submit" disabled={inspect.busy} busy={save.busy} busyText="正在保存">{current?.ok ? "保存" : "保存并拉取"}</Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

// 已退役 VPS 历史归档：列表、只读趋势弹窗与永久清理确认。供「运行观测 → 退役归档」挂载。
import { useState } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionGroup,
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  InsetGroup,
  InsetRow,
  InsetRows,
  Notice,
  Tooltip,
  useToast,
} from "@weir/ui";
import { Archive, Trash2 } from "lucide-react";
import { api } from "../api";
import { useQuery } from "../lib/query";
import { useConsoleContext } from "../lib/console-context";
import { useIsAdmin } from "../lib/role";
import { date } from "../lib/models";
import { formatHost, maskSensitiveText, usePrivacy } from "../lib/privacy";
import type { Gate, GateArchiveItem } from "../lib/core";
import { State } from "./feedback";
import { GateTraffic } from "./gate-traffic";
import { HistoryCharts } from "./history-charts";
import { GateRateHistory } from "./gate-rate-history";

export function formatPlace(place: Gate["place"], masked: boolean): string {
  if (!place) return "地域未知";
  if (typeof place === "string") return maskSensitiveText(place, masked) || "地域未知";
  if (place.known === false) return "地域未知";
  const region = [place.country, place.city || place.region].filter(Boolean).join(" · ");
  const isp = place.isp || place.org || "";
  const text = [region, isp ? maskSensitiveText(isp, masked) : ""].filter(Boolean).join(" · ");
  return text || "地域未知";
}

export function GateArchives() {
  const toast = useToast();
  const client = useQueryClient();
  const isAdmin = useIsAdmin();
  const { masked } = usePrivacy();
  const [archiveTarget, setArchiveTarget] = useState<GateArchiveItem | null>(null);
  const [archivePurgeTarget, setArchivePurgeTarget] = useState<GateArchiveItem | null>(null);
  const [purgeAllOpen, setPurgeAllOpen] = useState(false);
  const [archiveDeleting, setArchiveDeleting] = useState(false);
  const [archiveDeleteErr, setArchiveDeleteErr] = useState("");

  const archives = useQuery({
    queryKey: ["gate-archives"],
    queryFn: async () => ((await api("/admin/gate-archives"))?.items ?? []) as GateArchiveItem[],
  });

  const archiveCount = archives.data?.length ?? 0;
  const clearAllDisabledReason = archives.isPending
    ? "正在加载退役归档"
    : archives.error
      ? "归档列表加载失败，暂不可清空"
      : archiveCount === 0
        ? "暂无可清空的退役归档"
        : "";
  const clearAllDisabled = Boolean(clearAllDisabledReason) || archiveDeleting;

  useConsoleContext(archiveTarget ? { dialog: { title: "退役归档详情" } } : null);

  async function invalidateArchiveQueries() {
    await Promise.all([
      client.invalidateQueries({ queryKey: ["gate-archives"] }),
      client.invalidateQueries({ queryKey: ["gate-traffic"] }),
      client.invalidateQueries({ queryKey: ["history"] }),
      client.invalidateQueries({ queryKey: ["gate-rates"] }),
    ]);
  }

  async function purgeArchive(target: GateArchiveItem) {
    if (!isAdmin || archiveDeleting) return;
    setArchiveDeleting(true);
    setArchiveDeleteErr("");
    try {
      await api(`/admin/gate-archives/${target.gate_id}`, "DELETE");
      toast(`已清理「${target.name}」归档`, { tone: "ok" });
      setArchivePurgeTarget(null);
      if (archiveTarget?.gate_id === target.gate_id) setArchiveTarget(null);
      await invalidateArchiveQueries();
    } catch (err) {
      setArchiveDeleteErr(err instanceof Error ? err.message : String(err));
    } finally {
      setArchiveDeleting(false);
    }
  }

  async function purgeAllArchives() {
    if (!isAdmin || archiveDeleting) return;
    setArchiveDeleting(true);
    setArchiveDeleteErr("");
    try {
      const res = (await api("/admin/gate-archives", "DELETE")) as { purged?: number } | undefined;
      const purged = typeof res?.purged === "number" ? res.purged : archiveCount;
      toast(`已清空 ${purged} 台退役 VPS 归档`, { tone: "ok" });
      setPurgeAllOpen(false);
      setArchivePurgeTarget(null);
      setArchiveTarget(null);
      await invalidateArchiveQueries();
    } catch (err) {
      setArchiveDeleteErr(err instanceof Error ? err.message : String(err));
    } finally {
      setArchiveDeleting(false);
    }
  }

  return (
    <>
      <InsetGroup
        title={`已退役 VPS 历史归档（${archiveCount}）`}
        description="删除 VPS 后保留的只读聚合记录；点击任意条目可继续查看 30d/90d 历史趋势、流量与速率探针记录。"
        actions={
          <ActionGroup wrap={false}>
            <Button size="sm" variant="outline" render={<Link to="/system?tab=data&setting=retention" />}>
              保留策略
            </Button>
            {isAdmin && (
              <Tooltip content={clearAllDisabledReason} side="bottom" disabled={!clearAllDisabledReason}>
                <span className="inline-flex" tabIndex={clearAllDisabledReason ? 0 : undefined}>
                  <Button
                    size="sm"
                    variant="destructive"
                    disabled={clearAllDisabled}
                    onClick={() => {
                      setArchiveDeleteErr("");
                      setPurgeAllOpen(true);
                    }}
                  >
                    <Trash2 aria-hidden />
                    全部清空
                  </Button>
                </span>
              </Tooltip>
            )}
          </ActionGroup>
        }
      >
        {archives.isPending || archives.error ? (
          <State loading={archives.isPending} error={archives.error} onRetry={() => void archives.refetch()} />
        ) : archiveCount === 0 ? (
          <State empty="暂无已退役 VPS 历史归档" detail="当删过的 VPS 留有聚合历史时，会在此处提供只读追溯与清理；当前列表为空，「全部清空」已禁用。" />
        ) : (
          <InsetRows>
            {archives.data!.map((item) => (
              <InsetRow key={item.gate_id} className="flex flex-wrap items-center justify-between gap-3">
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Archive className="size-4 text-[var(--weir-ink-3)]" aria-hidden />
                    <strong className="text-body">{item.name}</strong>
                    <Badge variant="soft" tone="neutral">{item.role === "scout" ? "Scout 探针" : "VPS"}</Badge>
                    {item.arch && <Badge variant="soft" tone="neutral">{item.arch}</Badge>}
                    <span className="text-meta text-[var(--weir-ink-3)]">删除于 {date(item.deleted_at)}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-meta text-[var(--weir-ink-3)]">
                    <span>{formatPlace(item.place, masked)}</span>
                    {item.public_host && <span className="font-mono">{formatHost(item.public_host, masked)}</span>}
                    {item.asset?.provider_name && <span>服务商：{item.asset.provider_name}</span>}
                    {(item.node_names?.length ?? 0) > 0 && (
                      <span>
                        原节点：{item.node_names!.slice(0, 4).join("、")}
                        {item.node_names!.length > 4 ? ` 等 ${item.node_names!.length} 个` : ""}
                      </span>
                    )}
                  </div>
                </div>
                <ActionGroup wrap={false}>
                  <Button size="sm" variant="outline" onClick={() => setArchiveTarget(item)}>
                    查看历史趋势
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={!isAdmin}
                    onClick={() => {
                      setArchiveDeleteErr("");
                      setArchivePurgeTarget(item);
                    }}
                  >
                    清理
                  </Button>
                </ActionGroup>
              </InsetRow>
            ))}
          </InsetRows>
        )}
      </InsetGroup>

      {archiveTarget && (
        <Dialog open onOpenChange={(open) => !open && setArchiveTarget(null)}>
          <DialogContent size="xl">
            <DialogTitle className="flex flex-wrap items-center gap-2">
              <span>{archiveTarget.name}</span>
              <Badge variant="soft" tone="neutral">已退役归档 · 只读</Badge>
              <Badge variant="soft" tone="neutral">{archiveTarget.role === "scout" ? "Scout 探针" : "VPS"}</Badge>
            </DialogTitle>
            <DialogDescription>
              {formatPlace(archiveTarget.place, masked)} ·{" "}
              {archiveTarget.public_host ? formatHost(archiveTarget.public_host, masked) : "地址未知"} · 删除于{" "}
              {date(archiveTarget.deleted_at)}
            </DialogDescription>
            <div className="stack p-4">
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta">
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[var(--weir-ink-3)]">
                  <span>架构：{archiveTarget.arch || "未知"}</span>
                  <span>最后版本：{archiveTarget.version || "未知"}</span>
                  {archiveTarget.asset?.provider_name && <span>服务商：{archiveTarget.asset.provider_name}</span>}
                  {(archiveTarget.node_names?.length ?? 0) > 0 && (
                    <span>原节点：{archiveTarget.node_names!.join("、")}</span>
                  )}
                </div>
                <Button
                  size="sm"
                  variant="destructive"
                  onClick={() => {
                    setArchiveDeleteErr("");
                    setArchivePurgeTarget(archiveTarget);
                  }}
                >
                  <Trash2 />
                  清理此归档
                </Button>
              </div>
              <GateTraffic gateID={archiveTarget.gate_id} archived />
              <HistoryCharts path={`/admin/gates/${archiveTarget.gate_id}/history`} host archived />
              <GateRateHistory gateID={archiveTarget.gate_id} archived />
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={() => setArchiveTarget(null)}>关闭</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}

      {archivePurgeTarget && (
        <Dialog open onOpenChange={(open) => !open && !archiveDeleting && setArchivePurgeTarget(null)}>
          <DialogContent size="sm">
            <DialogTitle>清理「{archivePurgeTarget.name}」退役归档？</DialogTitle>
            <DialogDescription>
              将永久删除该退役 VPS 保留的 30d/90d 历史采样、每日流量、速率与探针记录，无法撤销。
            </DialogDescription>
            {archiveDeleteErr && <Notice tone="bad">{archiveDeleteErr}</Notice>}
            <DialogFooter>
              <Button type="button" variant="ghost" className="max-sm:w-full" disabled={archiveDeleting} onClick={() => setArchivePurgeTarget(null)}>
                取消
              </Button>
              <Button
                type="button"
                variant="destructive"
                className="max-sm:w-full"
                disabled={archiveDeleting}
                busy={archiveDeleting}
                busyText="正在清理…"
                onClick={() => void purgeArchive(archivePurgeTarget)}
              >
                清理归档
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}

      {purgeAllOpen && (
        <Dialog open onOpenChange={(open) => !open && !archiveDeleting && setPurgeAllOpen(false)}>
          <DialogContent size="sm">
            <DialogTitle>清空全部退役归档？</DialogTitle>
            <DialogDescription>
              将永久删除当前 {archiveCount} 台已退役 VPS 保留的 30d/90d 历史采样、每日流量、速率与探针记录，无法撤销。
            </DialogDescription>
            {archiveDeleteErr && <Notice tone="bad">{archiveDeleteErr}</Notice>}
            <DialogFooter>
              <Button type="button" variant="ghost" className="max-sm:w-full" disabled={archiveDeleting} onClick={() => setPurgeAllOpen(false)}>
                取消
              </Button>
              <Button
                type="button"
                variant="destructive"
                className="max-sm:w-full"
                disabled={archiveDeleting}
                busy={archiveDeleting}
                busyText="正在清空…"
                onClick={() => void purgeAllArchives()}
              >
                确认清空
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}

// 全球客户端地图「城市 / 国家 / 位置未知」详情弹窗（复用 @weir/ui 原语与 ObjectLink）。
// 隐私口径：管理员看国家/城市 + ASN（国内附运营商 + 省份），绝不显示 IP；普通用户不显示 ASN / 运营商 / 他人数据。
import { Badge, Button, ChipLabel, Collapsible, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Notice, OverlayBody, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@weir/ui";
import { Focus } from "lucide-react";
import { formatByteRate } from "../lib/format-rate";
import type { ClientGeoCoverage, LinkMap, LiveStore, MapClientPlace } from "../lib/linkmap";
import { bytes } from "../lib/models";

function compactTime(iso: string | undefined): string {
  if (!iso) return "未知";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "未知";
  const now = new Date();
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate();
  const hh = String(d.getHours()).padStart(2, "0");
  const mm = String(d.getMinutes()).padStart(2, "0");
  if (sameDay) {
    const ss = String(d.getSeconds()).padStart(2, "0");
    return `${hh}:${mm}:${ss}`;
  }
  return `${d.getMonth() + 1}/${d.getDate()} ${hh}:${mm}`;
}
import {
  geoCoverageSourceLabel,
  geoCoverageStatusLabel,
  isNodeScopedPlace,
  unsupportedGeoCoverage,
  type ClientCluster,
} from "../lib/geo-map-model";
import { formatSplitRate } from "../lib/geo-map-cluster";
import { ObjectLink } from "./object-link";

function StatBars({ title, items }: { title: string; items: { key: string; label: string; count: number; meta?: string }[] }) {
  if (items.length === 0) return null;
  const max = Math.max(...items.map((i) => i.count), 1);
  return (
    <div className="geo-stat-box">
      <strong className="text-meta font-semibold text-[var(--weir-ink)]">{title}</strong>
      <div className="flex flex-col gap-[var(--weir-gap-7)]">
        {items.map((it) => (
          <div key={it.key} className="geo-stat-bar-row">
            <div className="flex items-center justify-between gap-2 text-fine">
              <span className="min-w-0 truncate text-[var(--weir-ink-2)]">{it.label}</span>
              <span className="shrink-0 font-[family-name:var(--weir-mono)] tabular-nums text-[var(--weir-ink-3)]">
                {it.count}{it.meta ? ` · ${it.meta}` : ""}
              </span>
            </div>
            <div className="geo-stat-bar-track">
              <div className="geo-stat-bar-fill" style={{ width: `${Math.max(4, Math.round((it.count / max) * 100))}%` }} />
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

export function GeoMapDetailDialog({
  open,
  mode,
  cluster,
  unknownPlaces,
  map,
  store,
  admin,
  rangeLabel,
  coverage,
  onClose,
  onFocus,
}: {
  open: boolean;
  mode: "cluster" | "unknown";
  cluster: ClientCluster | null;
  unknownPlaces: readonly MapClientPlace[];
  map: LinkMap;
  store: LiveStore;
  admin: boolean;
  rangeLabel: string;
  coverage?: readonly ClientGeoCoverage[];
  onClose: () => void;
  onFocus?: (selKey: string) => void;
}) {
  if (!open) return null;
  if (mode === "cluster" && !cluster) return null;

  const gateById = new Map(map.gates.map((g) => [g.id, g]));
  const exitById = new Map(map.exits.map((x) => [x.id, x]));
  const nodeNameById = new Map<number, string>();
  for (const g of map.gates) {
    for (const n of g.nodes) nodeNameById.set(n.id, n.name);
  }
  const unsupported = unsupportedGeoCoverage(coverage ?? map.geo_coverage);
  const items = mode === "unknown" ? unknownPlaces : cluster!.places;

  const totalGateRate = mode === "cluster" && cluster && cluster.gateIds.length === 1
    ? (store.stale(cluster.gateIds[0]) ? null : store.smooth(store.nets.get(cluster.gateIds[0])))
    : null;

  const title = mode === "unknown"
    ? `位置未知客户端（${unknownPlaces.length}）`
    : `${cluster!.label}${cluster!.province && cluster!.province !== cluster!.city ? ` · ${cluster!.province}` : ""}`;

  const desc = mode === "unknown"
    ? "这些客户端暂缺经纬度定位，不放置在默认坐标上。"
    : cluster!.nodeScopedCount > 0
      ? `${cluster!.countryName} · ${cluster!.clientCount} 条位置记录 · ${cluster!.userCount} 位已知用户（含 ${cluster!.nodeScopedCount} 条按节点统计） · 时间窗：${rangeLabel}`
      : `${cluster!.countryName} · ${cluster!.clientCount} 个客户端 · ${cluster!.userCount} 位用户 · 时间窗：${rangeLabel}`;

  const healthTone = cluster?.health === "bad" ? "bad" : cluster?.health === "warn" ? "warn" : cluster?.health === "ok" ? "ok" : "neutral";
  const healthLabel = cluster?.health === "bad" ? "失败率高" : cluster?.health === "warn" ? "轻微波动" : cluster?.health === "ok" ? "健康" : "未知";

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) onClose(); }}>
      <DialogContent className="sm:max-w-[var(--weir-dialog-xl)]">
        <DialogHeader>
          <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)]">
            {mode === "cluster" && cluster && (
              <Badge variant="status" tone={healthTone}>{healthLabel}</Badge>
            )}
            {mode === "cluster" && cluster?.hasUnsplit && (
              <Badge variant="soft" tone="warn">含分城市未知</Badge>
            )}
            {mode === "unknown" && (
              <Badge variant="soft" tone="neutral">未落默认坐标</Badge>
            )}
          </div>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{desc}</DialogDescription>
        </DialogHeader>

        <OverlayBody className="stack gap-[var(--weir-gap-17)]">
          {unsupported.length > 0 && (
            <Notice tone="warn">
              <div className="stack gap-[var(--weir-gap-5)]">
                <strong className="text-meta font-semibold">部分来源不支持定位或按个人拆分</strong>
                {unsupported.map((c, idx) => (
                  <div key={`${c.source}:${c.node_id ?? 0}:${idx}`} className="flex flex-wrap items-center gap-[var(--weir-gap-7)] text-fine">
                    <ChipLabel tone="warn">{geoCoverageStatusLabel(c.status)}</ChipLabel>
                    <span className="font-medium text-[var(--weir-ink)]">
                      {geoCoverageSourceLabel(c.source)}
                      {c.node_id ? ` · ${nodeNameById.get(c.node_id) ?? `节点 #${c.node_id}`}` : ""}
                    </span>
                    {c.reason && <span className="text-[var(--weir-ink-2)]">{c.reason}</span>}
                  </div>
                ))}
              </div>
            </Notice>
          )}
          {/* 顶部核心汇总 */}
          {mode === "cluster" && cluster && (
            <div className="grid grid-cols-2 gap-[var(--weir-gap-9)] sm:grid-cols-4">
              <div className="geo-stat-box">
                <span className="text-fine text-[var(--weir-ink-3)]">聚合速率</span>
                <strong className="font-[family-name:var(--weir-mono)] text-meta tabular-nums">
                  {formatSplitRate(cluster, formatByteRate, totalGateRate)}
                </strong>
              </div>
              <div className="geo-stat-box">
                <span className="text-fine text-[var(--weir-ink-3)]">累计流量（{rangeLabel}）</span>
                <strong className="font-[family-name:var(--weir-mono)] text-meta tabular-nums">
                  {cluster.bytes === null ? "未知" : bytes(cluster.bytes)}
                </strong>
              </div>
              <div className="geo-stat-box">
                <span className="text-fine text-[var(--weir-ink-3)]">失败次数</span>
                <strong className="font-[family-name:var(--weir-mono)] text-meta tabular-nums">
                  {cluster.errors === null ? "未知" : `${cluster.errors} 次`}
                </strong>
              </div>
              <div className="geo-stat-box">
                <span className="text-fine text-[var(--weir-ink-3)]">低吞吐</span>
                <strong className="font-[family-name:var(--weir-mono)] text-meta tabular-nums">
                  {cluster.lowGoodput === null ? "未知" : `${cluster.lowGoodput} 次`}
                </strong>
              </div>
            </div>
          )}

          {/* 管理员专有：ASN / 运营商 / 省份 / CF 机房分布 */}
          {mode === "cluster" && cluster && admin && (
            (cluster.topAsns.length > 0 || cluster.carriers.length > 0 || cluster.provinces.length > 0 || cluster.colos.length > 0) && (
              <div className="geo-stat-grid">
                <StatBars
                  title="ASN / 运营商分布"
                  items={cluster.topAsns.map((a) => ({
                    key: String(a.asn),
                    label: `AS${a.asn} · ${a.org}`,
                    count: a.count,
                  }))}
                />
                {cluster.carriers.length > 0 && (
                  <StatBars title="国内运营商分布" items={cluster.carriers} />
                )}
                {cluster.provinces.length > 0 && (
                  <StatBars title="省份分布" items={cluster.provinces} />
                )}
                {cluster.colos.length > 0 && (
                  <StatBars title="CF 机房（colo）" items={cluster.colos} />
                )}
              </div>
            )
          )}

          {/* 客户端明细表（无裸 table；无 IP 字段） */}
          <div className="stack gap-[var(--weir-gap-7)]">
            <strong className="text-meta font-semibold">
              客户端名单（{items.length}{items.length > 80 ? "，仅显示前 80 条" : ""}）
            </strong>
            <div className="overflow-x-auto rounded-[var(--weir-radius-13)] border border-[var(--weir-line-soft)]">
              <Table>
                <TableHeader>
                  <TableRow>
                    {admin && <TableHead>用户</TableHead>}
                    <TableHead>订阅链接</TableHead>
                    <TableHead>入口 VPS</TableHead>
                    <TableHead>出口</TableHead>
                    <TableHead>路径 / 机房</TableHead>
                    <TableHead>速率</TableHead>
                    <TableHead>失败</TableHead>
                    <TableHead>最后活跃</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.slice(0, 80).map((cp) => {
                    const g = gateById.get(cp.gate_id);
                    const x = exitById.get(cp.exit_id);
                    const gRate = store.stale(cp.gate_id) ? null : store.smooth(store.nets.get(cp.gate_id));
                    const nodeScoped = isNodeScopedPlace(cp);
                    const possibleLinks = admin && nodeScoped ? (cp.possible_links ?? []) : [];
                    return (
                      <TableRow key={cp.id}>
                        {admin && (
                          <TableCell className="whitespace-nowrap">
                            {nodeScoped || cp.user_id === null || cp.user_id <= 0 ? (
                              <span className="text-[var(--weir-ink-2)]">未归属（按节点统计）</span>
                            ) : (
                              <ObjectLink to={{ type: "user", id: cp.user_id, name: cp.user }} />
                            )}
                          </TableCell>
                        )}
                        <TableCell className="whitespace-nowrap">
                          {nodeScoped || cp.link_id === null || cp.link_id <= 0 ? (
                            <div className="stack gap-[var(--weir-gap-5)]">
                              <span className="text-[var(--weir-ink-2)]">未归属（按节点统计）</span>
                              {possibleLinks.length > 0 && (
                                <Collapsible title={`已授权订阅（${possibleLinks.length}）`}>
                                  <div className="stack gap-[var(--weir-gap-5)]">
                                    {possibleLinks.map((pl) => (
                                      <div key={pl.id} className="flex flex-wrap items-center gap-[var(--weir-gap-5)] text-fine">
                                        {pl.id > 0 && pl.user_id > 0 ? (
                                          <ObjectLink to={{ type: "link", id: pl.id, owner: pl.user_id, name: pl.name }} />
                                        ) : (
                                          <span>{pl.name}</span>
                                        )}
                                        {pl.user && <span className="text-[var(--weir-ink-3)]">· {pl.user}</span>}
                                      </div>
                                    ))}
                                  </div>
                                </Collapsible>
                              )}
                            </div>
                          ) : admin ? (
                            <ObjectLink to={{ type: "link", id: cp.link_id, owner: cp.user_id ?? undefined, name: cp.link }} />
                          ) : (
                            <span className="font-medium">{cp.link}</span>
                          )}
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          {admin && g ? (
                            <ObjectLink to={{ type: "gate", id: g.id, name: g.name }} />
                          ) : (
                            <span>{g?.name?.trim() || (g?.place?.known ? g.place.city || g.place.country : "") || "入口节点"}</span>
                          )}
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          {admin && x?.exit_ref ? (
                            <ObjectLink to={{ type: "exit", id: x.exit_ref, name: x.label }} />
                          ) : (
                            <span>{x?.label ?? "出口未知"}</span>
                          )}
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          <div className="flex items-center gap-1">
                            <ChipLabel tone={cp.via === "edge" ? "info" : undefined}>
                              {cp.via === "edge" ? "CF" : "直连"}
                            </ChipLabel>
                            {admin && cp.colo && <ChipLabel className="font-[family-name:var(--weir-mono)]">{cp.colo}</ChipLabel>}
                          </div>
                        </TableCell>
                        <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums">
                          {cp.rate_split === "unsplit"
                            ? <span className="text-[var(--weir-warn-ink)]">{formatSplitRate({ rate: null, rate_split: "unsplit" }, formatByteRate, gRate)}</span>
                            : formatByteRate(cp.rate)}
                        </TableCell>
                        <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums">
                          {cp.errors === null ? (
                            <span className="text-[var(--weir-ink-3)]">未知</span>
                          ) : cp.errors > 0 ? (
                            <span className="text-[var(--weir-bad-ink)]">{cp.errors}</span>
                          ) : (
                            <span>0</span>
                          )}
                        </TableCell>
                        <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                          {compactTime(cp.last_seen_at)}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          </div>
        </OverlayBody>

        <DialogFooter>
          {mode === "cluster" && cluster && onFocus && (
            <Button
              variant="outline"
              onClick={() => {
                onFocus(cluster.selKey);
                onClose();
              }}
            >
              <Focus aria-hidden />
              聚焦此{cluster.level === "country" ? "国家" : "城市"}
            </Button>
          )}
          <Button variant="default" onClick={onClose}>关闭</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// VPS 页的节点表：按「需要注意 / 正常」分组。每行先回答「有没有人在用」（近 7 天用量、用户数、最后上报），
// 协议并进名称下方的小字；UDP 只在出口不支持或实测失败时出现；状态正常时只是一句灰字，有事才用状态标签。
import { Fragment, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import {
  Badge,
  BulkBar,
  Button,
  Card,
  Checkbox,
  HealthStrip,
  SearchInput,
  Segmented,
  SectionHeader,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  StackedTags,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TextLink,
} from "@weir/ui";
import { Activity } from "lucide-react";
import { isRelayNode, nodeStatus, protocolNames, type Gate, type NodeItem } from "../lib/core";
import {
  buildNodeMetaParts,
  deriveNodeBlockDisplay,
  nodeUdpState,
  resolveStatusBadgeSpec,
  shouldShowNodeGateMeta,
  summarizeAttentionRefs,
  type NodeUdpState,
} from "../lib/gate-node-table";
import { isGateOnline } from "../lib/lines-view";
import { bytes, date } from "../lib/models";
import { healthBucketsByKey, useObjectHealth } from "../lib/objects";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { BatchProbeDialog } from "./batch-probe-dialog";
import { ObjectLink, dataObject } from "./object-link";
import { nodeChainRoute, nodeTitle } from "./node-summary";

type Filter = "all" | "chained" | "attention" | "tcp";

function UsageCell({ n, compact = false }: { n: NodeItem; compact?: boolean }) {
  const wrapCls = compact ? "break-words" : "whitespace-nowrap";
  if (n.usage_error) return <span className={`text-meta ${wrapCls} text-[var(--weir-warn-ink)]`}>{n.usage_error}</span>;
  if (!n.usage?.known) return <span className={`text-meta ${wrapCls} text-[var(--weir-ink-3)]`}>尚无用量上报</span>;
  const detail = `${n.usage.users} 人在用${n.usage.observed_at ? ` · ${date(n.usage.observed_at)}` : ""}`;
  return (
    <>
      <span className={`font-[family-name:var(--weir-mono)] tabular-nums${compact ? "" : " whitespace-nowrap"}`}>
        {bytes(Number(n.usage.bytes))}
      </span>
      {compact ? (
        <span className="text-fine text-[var(--weir-ink-3)] tabular-nums">{detail}</span>
      ) : (
        <small className="block whitespace-nowrap text-fine text-[var(--weir-ink-3)] tabular-nums">{detail}</small>
      )}
    </>
  );
}

function StatusBadges({
  label, tone, gateBlock, reason, udp, masked,
}: {
  label: string; tone: string; gateBlock?: string; reason?: string; udp: NodeUdpState; masked: boolean;
}) {
  const badge = resolveStatusBadgeSpec(gateBlock, tone);
  const title = badge && (tone === "info" || gateBlock) ? maskSensitiveText(reason || "", masked) || undefined : undefined;
  return (
    <span className="inline-flex flex-wrap items-center gap-[var(--weir-gap-5)]">
      {badge ? (
        <Badge variant={badge.variant} tone={badge.tone} className={badge.className} title={title}>{label}</Badge>
      ) : (
        <span className="text-meta text-[var(--weir-ink-3)]">{label === "在线" ? "可用" : label}</span>
      )}
      {udp.pill && <Badge variant="soft" tone="neutral" className="border-dashed bg-transparent">UDP {udp.text}</Badge>}
    </span>
  );
}
export function GateNodeTable({
  gates,
  nodes,
  openNode,
  admin = true,
}: {
  gates: Gate[];
  nodes: NodeItem[];
  openNode: (n: NodeItem) => void;
  admin?: boolean;
}) {
  const { masked } = usePrivacy();
  const [filter, setFilter] = useState<Filter>("all");
  const [search, setSearch] = useState("");
  const [gateFilter, setGateFilter] = useState("all");
  const [tagFilter, setTagFilter] = useState("all");
  const [providerFilter, setProviderFilter] = useState("all");
  const [picked, setPicked] = useState<number[]>([]);
  const [batchIds, setBatchIds] = useState<number[] | null>(null);

  const nodeHealthIds = useMemo(() => nodes.map((n) => n.id), [nodes]);
  const nodeHealthQuery = useObjectHealth("node", nodeHealthIds, { enabled: nodeHealthIds.length > 0 });
  const nodeHealthMap = useMemo(() => healthBucketsByKey(nodeHealthQuery.data), [nodeHealthQuery.data]);

  const gateById = useMemo(() => new Map(gates.map((g) => [g.id, g])), [gates]);

  const tagOptions = useMemo(
    () => Array.from(new Set(nodes.flatMap((n) => n.tags ?? []))).sort((a, b) => a.localeCompare(b, "zh-CN")),
    [nodes],
  );

  // 商家严格从所属 Gate.provider_name 派生，不维护第二份来源。
  const providerOptions = useMemo(
    () =>
      Array.from(
        new Set(
          gates
            .map((g) => g.provider_name?.trim() ?? "")
            .filter((name) => name.length > 0),
        ),
      ).sort((a, b) => a.localeCompare(b, "zh-CN")),
    [gates],
  );
  const hasUnsetProvider = useMemo(
    () => nodes.some((n) => !(gateById.get(n.gate_id)?.provider_name?.trim())),
    [nodes, gateById],
  );

  const rows = useMemo(
    () =>
      nodes.map((n) => {
        const g = gateById.get(n.gate_id);
        const normalizedGate = g ? { ...g, online: isGateOnline(g) } : g;
        const [label, tone, reason] = nodeStatus(n, normalizedGate);
        const block = deriveNodeBlockDisplay(n, normalizedGate, tone, reason);
        const udp = nodeUdpState(n);
        const chain = nodeChainRoute(n, nodes, gates);
        const provider = g?.provider_name?.trim() ?? "";
        return {
          n, g: normalizedGate, provider, label, tone, reason, ...block, udp, chain,
          tcpOnly: udp.text === "出口不支持" || udp.text === "不支持",
        };
      }),
    [nodes, gates, gateById],
  );

  const normalizedSearch = search.trim().toLowerCase();
  const baseMatched = useMemo(
    () =>
      rows.filter((r) => {
        if (gateFilter !== "all" && String(r.n.gate_id) !== gateFilter) return false;
        if (tagFilter !== "all" && !(r.n.tags ?? []).includes(tagFilter)) return false;
        if (providerFilter === "__unset") {
          if (r.provider) return false;
        } else if (providerFilter !== "all" && r.provider !== providerFilter) {
          return false;
        }
        if (normalizedSearch) {
          const haystacks = [
            nodeTitle(r.n),
            r.n.name,
            r.n.display_name ?? "",
            r.n.protocol,
            protocolNames[r.n.protocol] ?? "",
            r.n.port ? String(r.n.port) : "",
            r.g?.name ?? r.n.gate_name ?? "",
            r.provider,
            ...(admin ? (r.n.tags ?? []) : []),
          ];
          if (!haystacks.some((item) => item.toLowerCase().includes(normalizedSearch))) return false;
        }
        return true;
      }),
    [rows, gateFilter, tagFilter, providerFilter, normalizedSearch, admin],
  );

  const chained = baseMatched.filter((r) => !!r.chain);
  const attention = baseMatched.filter((r) => r.attention);
  const tcp = baseMatched.filter((r) => r.tcpOnly);
  const shown = filter === "chained" ? chained : filter === "attention" ? attention : filter === "tcp" ? tcp : baseMatched;
  const groups = [
    { key: "attention", title: "需要注意", list: shown.filter((r) => r.attention) },
    { key: "ok", title: "其他节点", list: shown.filter((r) => !r.attention) },
  ].filter((g) => g.list.length > 0);

  const hasFilters =
    filter !== "all" ||
    search.trim() !== "" ||
    gateFilter !== "all" ||
    tagFilter !== "all" ||
    providerFilter !== "all";

  const resetFilters = () => {
    setFilter("all");
    setSearch("");
    setGateFilter("all");
    setTagFilter("all");
    setProviderFilter("all");
  };

  const probeableAllIds = useMemo(
    () => new Set(nodes.filter((n) => n.enabled && !isRelayNode(n)).map((n) => n.id)),
    [nodes],
  );
  const selectedIds = useMemo(
    () => picked.filter((id) => probeableAllIds.has(id)),
    [picked, probeableAllIds],
  );
  const shownProbeableIds = useMemo(
    () => shown.filter(({ n }) => n.enabled && !isRelayNode(n)).map(({ n }) => n.id),
    [shown],
  );
  const allShownSelected =
    shownProbeableIds.length > 0 && shownProbeableIds.every((id) => selectedIds.includes(id));

  const toggleAllShown = (checked: boolean) => {
    if (checked) {
      setPicked((prev) => Array.from(new Set([...prev, ...shownProbeableIds])));
    } else {
      const shownSet = new Set(shownProbeableIds);
      setPicked((prev) => prev.filter((id) => !shownSet.has(id)));
    }
  };

  const toggleOne = (id: number, checked: boolean) => {
    setPicked((prev) => (checked ? (prev.includes(id) ? prev : [...prev, id]) : prev.filter((x) => x !== id)));
  };

  return (
    <>
      <SectionHeader
        flush
        className="mt-[var(--weir-gap-33)]"
        title="节点"
        actions={
          <div className="flex flex-wrap items-center gap-[var(--weir-gap-9)]">
            {admin && probeableAllIds.size > 0 && (
              <Button size="sm" variant="outline" onClick={() => setBatchIds([])}>
                <Activity aria-hidden />
                批量实测
              </Button>
            )}
            <Segmented
              aria-label="筛选节点"
              value={filter}
              onValueChange={setFilter}
              options={[
                ["all", `全部 ${baseMatched.length}`],
                ["chained", `链式 ${chained.length}`],
                ["attention", `需要注意 ${attention.length}`],
                ["tcp", `仅 TCP ${tcp.length}`],
              ]}
            />
          </div>
        }
      />
      {admin && selectedIds.length > 0 && (
        <div className="mb-[var(--weir-gap-9)] flex flex-wrap items-center justify-end">
          <BulkBar count={selectedIds.length} unit="个节点">
            <Button size="sm" variant="outline" onClick={() => setBatchIds(selectedIds)}>
              批量实测已选
            </Button>
            <Button size="sm" variant="outline" onClick={() => setPicked([])}>
              清空
            </Button>
          </BulkBar>
        </div>
      )}
      <div className="mb-[var(--weir-gap-13)] flex flex-wrap items-center gap-[var(--weir-gap-9)]">
        <SearchInput
          aria-label="搜索节点"
          placeholder="搜索节点名、协议、端口或标签…"
          className="w-full min-w-0 sm:w-[241px]"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <Select value={gateFilter} onValueChange={(v) => setGateFilter(String(v))}>
          <SelectTrigger aria-label="按 VPS 筛选" className="min-w-[131px] flex-1 sm:flex-initial">
            <SelectValue>
              {gateFilter === "all" ? "全部 VPS" : (gateById.get(Number(gateFilter))?.name ?? "全部 VPS")}
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部 VPS</SelectItem>
            {gates.map((g) => (
              <SelectItem key={g.id} value={String(g.id)}>
                {g.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {admin && (
          <Select value={tagFilter} onValueChange={(v) => setTagFilter(String(v))}>
            <SelectTrigger aria-label="按标签筛选" className="min-w-[131px] flex-1 sm:flex-initial">
              <SelectValue>{tagFilter === "all" ? "全部标签" : tagFilter}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部标签</SelectItem>
              {tagOptions.map((tag) => (
                <SelectItem key={tag} value={tag}>
                  {tag}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
        <Select value={providerFilter} onValueChange={(v) => setProviderFilter(String(v))}>
          <SelectTrigger aria-label="按商家筛选" className="min-w-[131px] flex-1 sm:flex-initial">
            <SelectValue>
              {providerFilter === "all" ? "全部商家" : providerFilter === "__unset" ? "未标注商家" : providerFilter}
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部商家</SelectItem>
            {providerOptions.map((provider) => (
              <SelectItem key={provider} value={provider}>
                {provider}
              </SelectItem>
            ))}
            {hasUnsetProvider && <SelectItem value="__unset">未标注商家</SelectItem>}
          </SelectContent>
        </Select>
        {hasFilters && (
          <Button type="button" size="sm" variant="ghost" onClick={resetFilters}>
            重置筛选
          </Button>
        )}
      </div>
      {nodeHealthQuery.isError && (
        <div className="mb-[var(--weir-gap-9)] flex flex-wrap items-center gap-2 text-meta text-[var(--weir-ink-3)]">
          <span>24 小时健康条读取失败，当前显示为未知。</span>
          <Button type="button" size="xs" variant="ghost" onClick={() => void nodeHealthQuery.refetch()}>
            重试
          </Button>
        </div>
      )}
      <Card className="overflow-hidden p-0">
        <Table>
          <TableHeader>
            <TableRow>
              {admin && (
                <TableHead className="w-[41px]">
                  <Checkbox
                    aria-label="全选当前筛选节点"
                    checked={allShownSelected}
                    disabled={shownProbeableIds.length === 0}
                    onCheckedChange={(v) => toggleAllShown(v)}
                  />
                </TableHead>
              )}
              <TableHead>节点</TableHead>
              <TableHead className="hidden sm:table-cell">出口走向</TableHead>
              <TableHead className="hidden text-right sm:table-cell">近 7 天用量</TableHead>
              <TableHead className="hidden sm:table-cell">状态</TableHead>
              <TableHead className="hidden whitespace-nowrap sm:table-cell">24h 健康</TableHead>
              <TableHead className="hidden text-right sm:table-cell">链接</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {groups.length === 0 && (
              <TableRow>
                <TableCell colSpan={admin ? 7 : 6} className="text-[var(--weir-ink-3)]">
                  没有符合条件的节点
                </TableCell>
              </TableRow>
            )}
            {groups.map((group) => {
              const refs = group.key === "attention" ? summarizeAttentionRefs(group.list, nodeTitle) : null;
              return (
              <Fragment key={group.key}>
                <TableRow data-group-row="">
                  <TableCell colSpan={admin ? 7 : 6}>
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <span>{group.title} · {group.list.length}</span>
                      {refs && refs.visibleGateRefs.length > 0 && (
                        <span className="inline-flex flex-wrap items-center gap-x-1 text-fine font-normal text-[var(--weir-ink-3)]">
                          <span>所属 VPS：</span>
                          {refs.visibleGateRefs.map(([gid, gname], idx) => (
                            <Fragment key={gid}>
                              {idx > 0 && "、"}
                              <ObjectLink to={{ type: "gate", id: gid, name: gname }} onClick={(e) => e.stopPropagation()} />
                            </Fragment>
                          ))}
                          {refs.extraGateCount > 0 && <span>等 {refs.totalGateCount} 台</span>}
                        </span>
                      )}
                      {refs && refs.visibleNodeRefs.length > 0 && (
                        <span className="inline-flex flex-wrap items-center gap-x-1 text-fine font-normal text-[var(--weir-ink-3)]">
                          <span>节点：</span>
                          {refs.visibleNodeRefs.map((ref, idx) => (
                            <Fragment key={ref.id}>
                              {idx > 0 && "、"}
                              <ObjectLink to={{ type: "node", id: ref.id, name: ref.name }} onClick={(e) => e.stopPropagation()} />
                            </Fragment>
                          ))}
                          {refs.extraNodeCount > 0 && <span>等 {refs.totalNodeCount} 个</span>}
                        </span>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
                {group.list.map(({ n, g, provider, label, tone, gateBlock, reason, displayReason, showReason, blockedByGate, udp, chain }) => {
                  const canPick = admin && n.enabled && !isRelayNode(n);
                  const gateLabel = g?.name ?? n.gate_name ?? "";
                  const showGateMeta = shouldShowNodeGateMeta(gateLabel, g, gateBlock);
                  const metaParts = buildNodeMetaParts(n, g, gateLabel, showGateMeta, provider);
                  const statusBadges = <StatusBadges label={label} tone={tone} gateBlock={gateBlock} reason={reason} udp={udp} masked={masked} />;
                  const maskedReason = displayReason ? maskSensitiveText(displayReason, masked) : "";
                  const reasonBody = maskedReason;
                  const chainBadge = chain ? (
                    <Badge variant="soft" tone="info">
                      经 {chain.ref
                        ? <ObjectLink className="text-inherit" to={chain.ref} onClick={(e) => e.stopPropagation()} />
                        : maskSensitiveText(chain.target, masked)}
                    </Badge>
                  ) : null;
                  return (
                  <TableRow key={n.id} {...dataObject({ type: "node", id: n.id })} onClick={() => openNode(n)}>
                    {admin && (
                      <TableCell onClick={(e) => e.stopPropagation()}>
                        <Checkbox
                          aria-label={`选择节点 ${nodeTitle(n)}`}
                          checked={canPick && selectedIds.includes(n.id)}
                          disabled={!canPick}
                          onCheckedChange={(v) => toggleOne(n.id, v)}
                        />
                      </TableCell>
                    )}
                    <TableCell className="min-w-0 max-sm:w-full max-sm:[overflow-wrap:anywhere]">
                      <div className="min-w-0">
                        <ObjectLink
                          className="font-semibold text-[var(--weir-ink)]"
                          to={{ type: "node", id: n.id, name: nodeTitle(n) }}
                          onClick={(e) => e.stopPropagation()}
                        />
                        <small className="block text-fine text-[var(--weir-ink-3)]">
                          {metaParts.map((part, idx) => (
                            <Fragment key={part.key}>
                              {idx > 0 ? " " : null}
                              <span data-meta-part={part.key} className="inline-block whitespace-nowrap">
                                {part.kind === "gate" ? (
                                  <ObjectLink
                                    className="text-[var(--weir-ink-3)] hover:text-[var(--weir-accent-text)]"
                                    to={{ type: "gate", id: part.gate.id, name: part.text }}
                                    onClick={(e) => e.stopPropagation()}
                                  />
                                ) : (
                                  part.text
                                )}
                                {idx < metaParts.length - 1 ? "\u00a0·" : null}
                              </span>
                            </Fragment>
                          ))}
                        </small>
                        <div className="mt-[var(--weir-gap-5)] flex flex-col items-start gap-[var(--weir-gap-3)] sm:hidden">
                          <div className="flex flex-wrap items-center gap-[var(--weir-gap-5)]">{statusBadges}{chainBadge}</div>
                          {showReason && (
                            <small className="block text-pretty break-words text-fine text-[var(--weir-ink-3)]" onClick={(e) => e.stopPropagation()}>
                              {reasonBody}
                            </small>
                          )}
                          <div className="flex flex-wrap items-baseline gap-x-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-3)]">
                            <span>近 7 天</span>
                            <UsageCell n={n} compact />
                          </div>
                        </div>
                        {admin && (n.admin_only || (n.tags?.length ?? 0) > 0 || (n.relay_refs?.length ?? 0) > 0) && (
                          <div className="mt-[var(--weir-gap-5)] flex flex-wrap items-center gap-[var(--weir-gap-5)]">
                            {n.admin_only && !isRelayNode(n) && (
                              <Badge variant="soft" tone="info">
                                仅管理员
                              </Badge>
                            )}
                            {(n.relay_refs?.length ?? 0) > 0 && (
                              <Badge variant="soft" tone="neutral">
                                被 {n.relay_refs!.length} 个入口引用
                              </Badge>
                            )}
                            {(n.tags?.length ?? 0) > 0 && (
                              <StackedTags
                                interactive={false}
                                maxVisible={3}
                                items={n.tags!.map((tag) => ({ id: tag, label: tag, tone: "neutral" }))}
                              />
                            )}
                          </div>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="hidden sm:table-cell">
                      {chainBadge ?? <span className="text-meta text-[var(--weir-ink-3)]">直连</span>}
                    </TableCell>
                    <TableCell className="hidden pr-[15px] text-right tabular-nums sm:table-cell">
                      <UsageCell n={n} />
                    </TableCell>
                    <TableCell className="hidden sm:table-cell">
                      <div className="flex flex-col items-start gap-[var(--weir-gap-3)]">
                        {statusBadges}
                        {showReason && (
                          <small
                            className="block max-w-[361px] text-pretty break-words leading-[var(--weir-leading-meta)] text-fine text-[var(--weir-ink-3)]"
                            title={maskedReason || undefined}
                            onClick={(e) => e.stopPropagation()}
                          >
                            {reasonBody}
                          </small>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="hidden sm:table-cell">
                      <HealthStrip
                        buckets={nodeHealthMap.get(String(n.id))}
                        bucketsFrom={nodeHealthQuery.data?.buckets_from}
                        label={`${nodeTitle(n)} 近 24 小时健康`}
                      />
                    </TableCell>
                    <TableCell className="hidden text-right sm:table-cell">
                      {isRelayNode(n) ? (
                        <span className="text-meta text-[var(--weir-ink-3)]">—</span>
                      ) : (
                        <TextLink
                          className="text-meta whitespace-nowrap"
                          render={<Link to={`/links?node=${n.id}`} onClick={(e) => e.stopPropagation()} />}
                        >
                          含此节点的链接
                        </TextLink>
                      )}
                    </TableCell>
                  </TableRow>
                  );
                })}
              </Fragment>
              );
            })}
          </TableBody>
        </Table>
      </Card>
      {batchIds !== null && (
        <BatchProbeDialog
          kind="node"
          role="admin"
          selectedIds={batchIds}
          selectedCount={batchIds.length}
          gates={gates}
          close={() => setBatchIds(null)}
        />
      )}
    </>
  );
}

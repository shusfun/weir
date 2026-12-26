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
import { isGateOnline } from "../lib/lines-view";
import { bytes, date } from "../lib/models";
import { healthBucketsByKey, useObjectHealth } from "../lib/objects";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { BatchProbeDialog } from "./batch-probe-dialog";
import { ObjectLink, dataObject } from "./object-link";
import { nodeChainRoute, nodeTitle } from "./node-summary";

type Filter = "all" | "chained" | "attention" | "tcp";

const securityNames: Record<string, string> = { reality: "REALITY", tls: "TLS" };

function udpOf(n: NodeItem): { text: string; pill?: boolean } {
  if (n.exit?.udp === "unsupported") return { text: "出口不支持", pill: true };
  const check = n.test?.udp?.status;
  if (check === "passed") return { text: "通过" };
  if (check === "failed") return { text: "未通过", pill: true };
  return { text: "" };
}

function UsageCell({ n }: { n: NodeItem }) {
  if (n.usage_error) return <span className="text-meta text-[var(--weir-warn-ink)]">{n.usage_error}</span>;
  if (!n.usage?.known) return <span className="text-meta text-[var(--weir-ink-3)]">尚无用量上报</span>;
  return (
    <>
      <span className="font-[family-name:var(--weir-mono)] tabular-nums">{bytes(Number(n.usage.bytes))}</span>
      <small className="block text-fine text-[var(--weir-ink-3)] tabular-nums">
        {n.usage.users} 人在用{n.usage.observed_at ? ` · ${date(n.usage.observed_at)}` : ""}
      </small>
    </>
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
        const blockedByGate = Boolean(
          (normalizedGate && (!normalizedGate.online || normalizedGate.status === "revoked")) ||
            n.object_state?.blocked_by_gate,
        );
        const udp = udpOf(n);
        const chain = nodeChainRoute(n, nodes, gates);
        const provider = g?.provider_name?.trim() ?? "";
        return {
          n,
          g: normalizedGate,
          provider,
          label,
          tone,
          reason,
          blockedByGate,
          udp,
          chain,
          attention: tone === "bad" || tone === "warn",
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
              <TableHead>出口走向</TableHead>
              <TableHead className="text-right">近 7 天用量</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="whitespace-nowrap">24h 健康</TableHead>
              <TableHead className="text-right">链接</TableHead>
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
              const attentionGateMap = new Map<number, string>();
              const attentionNodeList: { id: number; name: string }[] = [];
              if (group.key === "attention") {
                for (const r of group.list) {
                  if (r.blockedByGate && r.g) {
                    attentionGateMap.set(r.g.id, r.g.name);
                  } else {
                    attentionNodeList.push({ id: r.n.id, name: nodeTitle(r.n) });
                  }
                }
              }
              const gateRefs = Array.from(attentionGateMap.entries());
              const visibleGateRefs = gateRefs.slice(0, 4);
              const extraGateCount = Math.max(0, gateRefs.length - visibleGateRefs.length);
              const visibleNodeRefs = attentionNodeList.slice(0, 3);
              const extraNodeCount = Math.max(0, attentionNodeList.length - visibleNodeRefs.length);
              return (
              <Fragment key={group.key}>
                <TableRow data-group-row="">
                  <TableCell colSpan={admin ? 7 : 6}>
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <span>{group.title} · {group.list.length}</span>
                      {group.key === "attention" && visibleGateRefs.length > 0 && (
                        <span className="inline-flex flex-wrap items-center gap-x-1 text-fine font-normal text-[var(--weir-ink-3)]">
                          <span>所属 VPS：</span>
                          {visibleGateRefs.map(([gid, gname], idx) => (
                            <Fragment key={gid}>
                              {idx > 0 && "、"}
                              <ObjectLink to={{ type: "gate", id: gid, name: gname }} onClick={(e) => e.stopPropagation()} />
                            </Fragment>
                          ))}
                          {extraGateCount > 0 && <span>等 {gateRefs.length} 台</span>}
                        </span>
                      )}
                      {group.key === "attention" && visibleNodeRefs.length > 0 && (
                        <span className="inline-flex flex-wrap items-center gap-x-1 text-fine font-normal text-[var(--weir-ink-3)]">
                          <span>节点：</span>
                          {visibleNodeRefs.map((ref, idx) => (
                            <Fragment key={ref.id}>
                              {idx > 0 && "、"}
                              <ObjectLink to={{ type: "node", id: ref.id, name: ref.name }} onClick={(e) => e.stopPropagation()} />
                            </Fragment>
                          ))}
                          {extraNodeCount > 0 && <span>等 {attentionNodeList.length} 个</span>}
                        </span>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
                {group.list.map(({ n, g, provider, label, tone, reason, blockedByGate, udp, chain }) => {
                  const canPick = admin && n.enabled && !isRelayNode(n);
                  const gateLabel = g?.name ?? n.gate_name ?? "";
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
                    <TableCell>
                      <div className="min-w-0">
                        <ObjectLink
                          className="font-semibold text-[var(--weir-ink)]"
                          to={{ type: "node", id: n.id, name: nodeTitle(n) }}
                          onClick={(e) => e.stopPropagation()}
                        />
                        <small className="block text-fine text-[var(--weir-ink-3)]">
                          {(isRelayNode(n)
                            ? ["隐藏中转 · 内部 UoT"]
                            : [
                                protocolNames[n.protocol] ?? n.protocol,
                                securityNames[n.security],
                                n.port ? `${n.port}${n.network === "udp" ? "/udp" : ""}` : null,
                              ]
                          )
                            .filter(Boolean)
                            .join(" · ")}
                          {gateLabel && (
                            <>
                              {" · "}
                              {g ? (
                                <ObjectLink
                                  className="text-[var(--weir-ink-3)] hover:text-[var(--weir-accent-text)]"
                                  to={{ type: "gate", id: g.id, name: gateLabel }}
                                  onClick={(e) => e.stopPropagation()}
                                />
                              ) : (
                                gateLabel
                              )}
                            </>
                          )}
                          {provider ? ` · ${provider}` : ""}
                        </small>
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
                    <TableCell>
                      {chain ? (
                        <Badge variant="soft" tone="info">
                          经{" "}
                          {chain.ref ? (
                            <ObjectLink className="text-inherit" to={chain.ref} onClick={(e) => e.stopPropagation()} />
                          ) : (
                            maskSensitiveText(chain.target, masked)
                          )}
                        </Badge>
                      ) : (
                        <span className="text-meta text-[var(--weir-ink-3)]">直连</span>
                      )}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      <UsageCell n={n} />
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-col items-start gap-[var(--weir-gap-3)]">
                        <span className="inline-flex flex-wrap items-center gap-[var(--weir-gap-5)]">
                          {tone === "bad" || tone === "warn" ? (
                            <Badge variant="soft" tone={tone}>
                              {label}
                            </Badge>
                          ) : (
                            <span className="text-meta text-[var(--weir-ink-3)]">{label === "在线" ? "可用" : label}</span>
                          )}
                          {udp.pill && (
                            <Badge variant="soft" tone="neutral" className="border-dashed bg-transparent">
                              UDP {udp.text}
                            </Badge>
                          )}
                        </span>
                        {(tone === "bad" || tone === "warn") && (
                          <small
                            className="block max-w-[241px] truncate text-fine text-[var(--weir-ink-3)]"
                            title={maskSensitiveText(reason || "", masked) || undefined}
                            onClick={(e) => e.stopPropagation()}
                          >
                            {blockedByGate && g ? (
                              <>
                                VPS <ObjectLink to={{ type: "gate", id: g.id, name: g.name }} />
                              </>
                            ) : (
                              <>
                                <ObjectLink to={{ type: "node", id: n.id, name: nodeTitle(n) }} />
                                {reason ? ` · ${maskSensitiveText(reason, masked)}` : ""}
                              </>
                            )}
                          </small>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
                      <HealthStrip
                        buckets={nodeHealthMap.get(String(n.id))}
                        bucketsFrom={nodeHealthQuery.data?.buckets_from}
                        label={`${nodeTitle(n)} 近 24 小时健康`}
                      />
                    </TableCell>
                    <TableCell className="text-right">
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

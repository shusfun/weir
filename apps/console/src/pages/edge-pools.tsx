// CF 优选候选池管理页（路由 /edge-pools）：维护优选池策略、EdgeCandidate 5 态候选生命周期与 NetBucket k-匿名评分矩阵。
// 候选地址支持独立增删改与状态迁移（/candidates、/transition），空/缺失评分指标一律展示「未知」，绝不伪装成 0。
import { useMemo, useState } from "react";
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
  Field,
  Form,
  FormGrid,
  Input,
  InsetGroup,
  InsetRow,
  InsetRows,
  MetricStrip,
  Notice,
  PageHeader,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SkeletonList,
  StatusLamp,
  SwitchField,
  SwitchGroup,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
  useConfirm,
} from "@weir/ui";
import { AlertTriangle, FlaskConical, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api, ApiError } from "../api";
import { ConflictNotice, State } from "../components/feedback";
import { ObjectLink } from "../components/object-link";
import type { NodeWithEdge } from "../components/node-test";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useFormGuard } from "../lib/dirty";
import { rateText } from "../lib/linkmap";
import {
  date,
  type EdgeCandidateDTO,
  type EdgeCandidateState,
  type EdgePoolPolicy,
  type EdgeScoreRow,
} from "../lib/models";
import { formatHost, usePrivacy } from "../lib/privacy";
import { useQuery } from "../lib/query";

export interface EdgePool {
  id: number;
  name: string;
  revision: number;
  position: number;
  top_k: number;
  explore_ratio_pct: number;
  shadow_min_users: number;
  auto_promote: boolean;
  auto_quarantine: boolean;
  policy: EdgePoolPolicy;
  candidates: EdgeCandidateDTO[];
  candidate_count: number;
  active_count: number;
  node_count: number;
  created_at?: string;
  updated_at?: string;
}

export interface EdgePoolDeletePreview {
  id: number;
  name: string;
  revision: number;
  candidate_count: number;
  node_count: number;
  referencing_nodes: {
    id: number;
    name: string;
    gate_id: number;
    edge_mode?: string;
  }[];
  can_delete: boolean;
}

export const DEFAULT_EDGE_POOL_POLICY: EdgePoolPolicy = {
  top_k: 3,
  explore_ratio_pct: 10,
  shadow_min_users: 3,
  auto_promote: true,
  auto_quarantine: true,
};

export const EDGE_CANDIDATE_STATES: readonly EdgeCandidateState[] = [
  "proposed",
  "shadow",
  "active",
  "quarantined",
  "retired",
] as const;

export const candidateStateMeta: Record<
  EdgeCandidateState,
  { label: string; tone: "ok" | "info" | "warn" | "bad" | "neutral"; lamp: "ok" | "info" | "warn" | "bad" | "off" }
> = {
  proposed: { label: "待验证", tone: "neutral", lamp: "off" },
  shadow: { label: "灰度", tone: "info", lamp: "info" },
  active: { label: "启用", tone: "ok", lamp: "ok" },
  quarantined: { label: "已隔离", tone: "warn", lamp: "warn" },
  retired: { label: "已退役", tone: "neutral", lamp: "off" },
};

export const allowedCandidateTransitions: Record<EdgeCandidateState, readonly EdgeCandidateState[]> = {
  proposed: ["shadow", "active", "retired"],
  shadow: ["active", "quarantined", "retired"],
  active: ["shadow", "quarantined", "retired"],
  quarantined: ["shadow", "active", "retired"],
  retired: ["shadow"],
};

const transitionActionLabel: Record<EdgeCandidateState, string> = {
  proposed: "待验证",
  shadow: "转灰度",
  active: "启用",
  quarantined: "隔离",
  retired: "退役",
};

const edgeModeText: Record<string, string> = {
  off: "未启用",
  edge: "仅 CF 优选",
  "edge+direct": "优选 + 直连",
};

export function useEdgePools(enabled = true) {
  return useQuery({
    queryKey: ["edge-pools"],
    queryFn: async () => {
      const res = (await api("/admin/edge-pools")) as { edge_pools?: EdgePool[] | null } | null;
      return (res?.edge_pools ?? []) as EdgePool[];
    },
    enabled,
  });
}

function isValidIPv4(addr: string): boolean {
  const parts = addr.split(".");
  if (parts.length !== 4) return false;
  return parts.every((part) => /^(0|[1-9]\d{0,2})$/.test(part) && Number(part) <= 255);
}

function isValidIPv6(raw: string): boolean {
  const bare = raw.startsWith("[") && raw.endsWith("]") ? raw.slice(1, -1) : raw;
  if (!bare.includes(":") || /[\s/?#@]/.test(bare)) return false;
  try {
    const parsed = new URL(`http://[${bare}]`);
    return parsed.hostname.startsWith("[") && parsed.hostname.endsWith("]");
  } catch {
    return false;
  }
}

function isValidHostname(addr: string): boolean {
  if (!addr || addr.length > 253 || addr.includes(":") || !addr.includes(".")) return false;
  const labels = addr.split(".");
  if (labels.some((l) => l.length === 0 || l.length > 63 || !/^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?$/.test(l))) {
    return false;
  }
  const tld = labels[labels.length - 1];
  return !/^\d+$/.test(tld);
}

export function normalizeEdgeAddr(raw: string): string {
  const trimmed = raw.trim();
  if (trimmed.startsWith("[") && trimmed.endsWith("]") && trimmed.includes(":")) {
    return trimmed.slice(1, -1);
  }
  return trimmed;
}

export function validateEdgeAddr(raw: string): string {
  const value = raw.trim();
  if (!value) return "请填写候选 IP 或域名";
  if (/^[a-zA-Z]+:\/\//.test(value) || value.includes("/")) {
    return "只填 IP 或域名本身，不要带协议或路径";
  }
  if (isValidIPv4(value)) return "";
  if (isValidIPv6(value)) return "";
  if (/:\d+$/.test(value)) {
    return "不要附带端口（端口统一在节点设置）";
  }
  if (isValidHostname(value)) return "";
  return "请输入有效的公网 IPv4、IPv6 或域名";
}

function formatRatioPct(v: number | null | undefined): string {
  if (typeof v !== "number" || !Number.isFinite(v)) return "未知";
  return `${Math.round(v * 100)}%`;
}

function formatComposite(v: number | null | undefined): string {
  if (typeof v !== "number" || !Number.isFinite(v)) return "未知";
  return `${Math.round(v * 100)} 分`;
}

function bucketDepth(b: string): number {
  if (!b || b === "global") return 0;
  return b.split(":").length;
}

function poolPolicyOf(pool: EdgePool): EdgePoolPolicy {
  return {
    top_k: pool.policy?.top_k ?? pool.top_k ?? DEFAULT_EDGE_POOL_POLICY.top_k,
    explore_ratio_pct: pool.policy?.explore_ratio_pct ?? pool.explore_ratio_pct ?? DEFAULT_EDGE_POOL_POLICY.explore_ratio_pct,
    shadow_min_users: pool.policy?.shadow_min_users ?? pool.shadow_min_users ?? DEFAULT_EDGE_POOL_POLICY.shadow_min_users,
    auto_promote: pool.policy?.auto_promote ?? pool.auto_promote ?? DEFAULT_EDGE_POOL_POLICY.auto_promote,
    auto_quarantine: pool.policy?.auto_quarantine ?? pool.auto_quarantine ?? DEFAULT_EDGE_POOL_POLICY.auto_quarantine,
  };
}

export function EdgePoolsPage() {
  const { masked } = usePrivacy();
  const pools = useEdgePools(true);
  const nodesQ = useQuery({
    queryKey: ["nodes"],
    queryFn: async () => ((await api("/admin/nodes")) as { items?: NodeWithEdge[] }).items ?? [],
  });
  const [editingPool, setEditingPool] = useState<EdgePool | "new" | null>(null);
  const [deletingPool, setDeletingPool] = useState<EdgePool | null>(null);

  const items = pools.data ?? [];
  const allNodes = nodesQ.data ?? [];
  const totalCandidates = items.reduce((sum, p) => sum + (p.candidates?.length ?? p.candidate_count ?? 0), 0);
  const totalActive = items.reduce(
    (sum, p) => sum + (p.candidates ? p.candidates.filter((c) => c.state === "active").length : (p.active_count ?? 0)),
    0,
  );
  const totalShadow = items.reduce(
    (sum, p) => sum + (p.candidates ?? []).filter((c) => c.state === "shadow").length,
    0,
  );
  const totalNodes = items.reduce((sum, p) => sum + (p.node_count ?? 0), 0);

  useConsoleContext({
    page: "CF 优选候选池",
    list: {
      total: pools.isSuccess ? items.length : undefined,
      items: items.slice(0, 20).map((p) => ({ type: "edge_pool", id: p.id, name: p.name })),
    },
  });

  return (
    <div className="stack">
      <PageHeader
        size="data"
        title="CF 优选候选池"
        description="按策略配额管理 Cloudflare 优选候选的五态生命周期（待验证 / 灰度 / 启用 / 已隔离 / 已退役）与分网络桶（NetBucket）k-匿名评分矩阵。"
        actions={
          <Button onClick={() => setEditingPool("new")}>
            <Plus />
            新建优选池
          </Button>
        }
      />

      <MetricStrip
        items={[
          { label: "优选池", value: pools.isSuccess ? items.length : null },
          { label: "启用候选（Active）", value: pools.isSuccess ? totalActive : null },
          { label: "灰度候选（Shadow）", value: pools.isSuccess ? totalShadow : null },
          { label: "候选总数", value: pools.isSuccess ? totalCandidates : null },
          { label: "已关联节点", value: pools.isSuccess ? totalNodes : null },
        ]}
      />

      {pools.isPending || pools.error ? (
        <State
          loading={pools.isPending}
          error={pools.error}
          onRetry={() => void pools.refetch()}
          skeleton={<SkeletonList rows={3} />}
        />
      ) : items.length === 0 ? (
        <InsetGroup>
          <div className="stack">
            <State
              empty="还没有 CF 优选候选池"
              detail="新建候选池并配置 Top-K 策略与候选 IP / 域名后，即可在兼容节点（VLESS/VMess/Trojan + WS/XHTTP/gRPC + TLS）中开启 CDN 优选接入。"
            />
            <div className="flex justify-center">
              <Button variant="outline" onClick={() => setEditingPool("new")}>
                <Plus />
                新建优选池
              </Button>
            </div>
          </div>
        </InsetGroup>
      ) : (
        <div className="stack">
          {items.map((pool) => (
            <EdgePoolCard
              key={pool.id}
              pool={pool}
              nodes={allNodes.filter((n) => n.edge_pool_id === pool.id)}
              masked={masked}
              onEditPool={() => setEditingPool(pool)}
              onDeletePool={() => setDeletingPool(pool)}
              onReload={() => void pools.refetch()}
            />
          ))}
        </div>
      )}

      {editingPool && (
        <EdgePoolPolicyDialog
          initial={editingPool === "new" ? null : editingPool}
          close={() => setEditingPool(null)}
          reload={() => void pools.refetch()}
        />
      )}

      {deletingPool && (
        <EdgePoolDeleteDialog
          pool={deletingPool}
          close={() => setDeletingPool(null)}
          reload={() => void pools.refetch()}
        />
      )}
    </div>
  );
}

function EdgePoolCard({
  pool,
  nodes,
  masked,
  onEditPool,
  onDeletePool,
  onReload,
}: {
  pool: EdgePool;
  nodes: NodeWithEdge[];
  masked: boolean;
  onEditPool: () => void;
  onDeletePool: () => void;
  onReload: () => void;
}) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const [tab, setTab] = useState("candidates");
  const [stateFilter, setStateFilter] = useState<"all" | EdgeCandidateState>("all");
  const [candDialog, setCandDialog] = useState<EdgeCandidateDTO | "new" | null>(null);
  const [selectedNodeId, setSelectedNodeId] = useState<number>(() => nodes.find((n) => n.enabled)?.id ?? nodes[0]?.id ?? 0);
  const { run, isBusy } = useRowAction<string>({
    invalidate: [["edge-pools"], ["nodes"], ["edge-scores", pool.id]],
  });

  const policy = poolPolicyOf(pool);
  const candidates = pool.candidates ?? [];
  const counts = useMemo(() => {
    const map: Record<EdgeCandidateState, number> = {
      proposed: 0,
      shadow: 0,
      active: 0,
      quarantined: 0,
      retired: 0,
    };
    for (const c of candidates) {
      if (c.state in map) map[c.state]++;
    }
    return map;
  }, [candidates]);
  const retireWarnCount = candidates.filter((c) => c.recommend_retire && c.state !== "retired").length;
  const visibleCandidates = stateFilter === "all" ? candidates : candidates.filter((c) => c.state === stateFilter);

  const probeNode =
    nodes.find((n) => n.id === selectedNodeId && n.enabled) ??
    nodes.find((n) => n.enabled) ??
    null;

  const handleTransition = async (cand: EdgeCandidateDTO, toState: EdgeCandidateState) => {
    if (toState === "retired") {
      const ok = await confirm({
        title: `将候选「${cand.label || cand.addr}」设为退役？`,
        description: "退役后不再参与订阅下发或自动晋升；后续如需恢复可手动转回灰度（shadow）重新观测。",
        confirmText: "确认退役",
        tone: "danger",
      });
      if (!ok) return;
    }
    await run(
      `tr:${cand.code}:${toState}`,
      async () => {
        try {
          await api(`/admin/edge-pools/${pool.id}/candidates/${cand.code}/transition`, "POST", {
            expected_revision: pool.revision,
            to_state: toState,
            reason: `console:${toState}`,
          });
        } catch (err) {
          if (err instanceof ApiError && err.code === "edge_pool_conflict") {
            onReload();
          }
          throw err;
        }
      },
      `候选「${cand.label || cand.addr}」已切换为${candidateStateMeta[toState].label}`,
      { fail: "候选状态迁移失败" },
    );
  };

  const handleDeleteCandidate = async (cand: EdgeCandidateDTO) => {
    const ok = await confirm({
      title: `删除候选「${cand.label || cand.addr}」？`,
      description: `地址 ${formatHost(cand.addr, masked)}（代码 ${cand.code}）将被永久移除，且不再保留关联历史。`,
      confirmText: "确认删除",
      tone: "danger",
    });
    if (!ok) return;
    await run(
      `del:${cand.code}`,
      () => api(`/admin/edge-pools/${pool.id}/candidates/${cand.code}?revision=${pool.revision}`, "DELETE"),
      `已删除候选「${cand.label || cand.addr}」`,
      { fail: "删除候选失败" },
    );
  };

  const handleProbeCandidate = async (cand: EdgeCandidateDTO) => {
    if (!probeNode) return;
    await run(
      `probe:${cand.code}`,
      (track) =>
        api(
          `/admin/nodes/${probeNode.id}/test`,
          "POST",
          { gate_id: 0, candidate_code: cand.code },
          track,
        ),
      `候选「${cand.label || cand.addr}」实测完成`,
      { fail: "候选实测失败" },
    );
    await client.invalidateQueries({ queryKey: ["nodes"] });
  };

  return (
    <InsetGroup
      data-object={`edge_pool:${pool.id}`}
      title={
        <span className="inline-flex flex-wrap items-center gap-2">
          <span>{pool.name}</span>
          <Badge variant="tag" className="tabular-nums">v{pool.revision}</Badge>
          <Badge variant="soft" tone={counts.active > 0 ? "ok" : "neutral"} className="tabular-nums">
            启用 {counts.active} / {candidates.length}
          </Badge>
          {counts.shadow > 0 && (
            <Badge variant="soft" tone="info" className="tabular-nums">
              灰度 {counts.shadow}
            </Badge>
          )}
          {counts.quarantined > 0 && (
            <Badge variant="soft" tone="warn" className="tabular-nums">
              隔离 {counts.quarantined}
            </Badge>
          )}
          <Badge variant="soft" tone={pool.node_count > 0 ? "info" : "neutral"} className="tabular-nums">
            关联 {pool.node_count} 节点
          </Badge>
        </span>
      }
      description={
        <span>
          策略：Top-{policy.top_k} · 探索 {policy.explore_ratio_pct}% · 灰度最少 {policy.shadow_min_users} 位独立用户 ·{" "}
          自动晋升{policy.auto_promote ? "开" : "关"} · 自动隔离{policy.auto_quarantine ? "开" : "关"}
          {pool.updated_at ? ` · 更新于 ${date(pool.updated_at)}` : ""}
        </span>
      }
      actions={
        <ActionGroup wrap={false}>
          <Button size="sm" variant="outline" onClick={() => setCandDialog("new")}>
            <Plus />
            添加候选
          </Button>
          <Button size="sm" variant="outline" onClick={onEditPool}>
            <Pencil />
            策略设置
          </Button>
          <Button size="sm" variant="destructive" onClick={onDeletePool}>
            删除
          </Button>
        </ActionGroup>
      }
    >
      {retireWarnCount > 0 && (
        <Notice tone="warn">
          该优选池中有 {retireWarnCount} 条候选累计隔离次数已达阈值（≥3 次），系统建议评估后将其退役（retired）。
        </Notice>
      )}

      <Tabs value={tab} onValueChange={(v) => setTab(String(v))}>
        <TabsList aria-label={`${pool.name} 管理标签`}>
          <TabsTab value="candidates">候选池（{candidates.length}）</TabsTab>
          <TabsTab value="scores">NetBucket 评分矩阵</TabsTab>
        </TabsList>

        <TabsPanel value="candidates" className="stack">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Segmented
              aria-label="按候选状态筛选"
              size="sm"
              value={stateFilter}
              onValueChange={(v) => setStateFilter(v as "all" | EdgeCandidateState)}
              options={[
                ["all", `全部 ${candidates.length}`],
                ["active", `启用 ${counts.active}`],
                ["shadow", `灰度 ${counts.shadow}`],
                ["proposed", `待验证 ${counts.proposed}`],
                ["quarantined", `隔离 ${counts.quarantined}`],
                ["retired", `退役 ${counts.retired}`],
              ]}
            />
            {nodes.length > 1 && probeNode && (
              <div className="flex items-center gap-2">
                <small className="text-[var(--weir-ink-3)]">实测节点：</small>
                <div className="w-[181px] max-w-full">
                  <Select value={String(probeNode.id)} onValueChange={(v) => setSelectedNodeId(Number(v))}>
                    <SelectTrigger aria-label={`选择 ${pool.name} 实测节点`}>
                      <SelectValue>{probeNode.name}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      {nodes.map((n) => (
                        <SelectItem key={n.id} value={String(n.id)}>
                          {n.name}{n.enabled ? "" : "（已停用）"}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>
            )}
          </div>

          {visibleCandidates.length === 0 ? (
            <State
              empty={candidates.length === 0 ? "当前优选池尚无候选地址" : "当前筛选状态下没有候选地址"}
              detail={candidates.length === 0 ? "点击右上角「添加候选」录入公网 IP 或域名。" : undefined}
            />
          ) : (
            <InsetRows className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] px-[var(--weir-space-3)]">
              {visibleCandidates.map((cand) => {
                const st = candidateStateMeta[cand.state] ?? candidateStateMeta.proposed;
                const nextStates = allowedCandidateTransitions[cand.state] ?? [];
                const displayLabel = cand.label?.trim() || formatHost(cand.addr, masked);
                return (
                  <InsetRow key={cand.code} className="grid gap-2">
                    <div className="flex flex-wrap items-start justify-between gap-2">
                      <div className="min-w-0 flex-1 stack-tight">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <strong className="text-body text-[var(--weir-ink)]">{displayLabel}</strong>
                          <Badge variant="status" tone={st.tone}>
                            <StatusLamp size="sm" tone={st.lamp} />
                            {st.label}
                          </Badge>
                          <Badge variant="tag" className="font-[family-name:var(--weir-mono)] tabular-nums">
                            {cand.code}
                          </Badge>
                          {cand.colo_hint && (
                            <Badge variant="soft" tone="neutral">{cand.colo_hint}</Badge>
                          )}
                          {cand.recommend_retire && cand.state !== "retired" && (
                            <Badge variant="soft" tone="bad">
                              <AlertTriangle className="size-3" aria-hidden />
                              建议退役（隔离 {cand.quarantine_count} 次）
                            </Badge>
                          )}
                        </div>
                        <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-meta text-[var(--weir-ink-3)]">
                          <span className="font-[family-name:var(--weir-mono)]">{formatHost(cand.addr, masked)}</span>
                          <span className="tabular-nums">优先级 {cand.priority}</span>
                          <span>来源：{cand.source || "manual"}</span>
                          {cand.quarantine_count > 0 && <span className="tabular-nums">累计隔离 {cand.quarantine_count} 次</span>}
                          {cand.state_reason && <span className="truncate max-w-[261px]" title={cand.state_reason}>原因：{cand.state_reason}</span>}
                          {cand.last_state_at && <span className="tabular-nums">状态更新：{date(cand.last_state_at)}</span>}
                        </div>
                      </div>

                      <ActionGroup wrap>
                        {nextStates.map((target) => (
                          <Button
                            key={target}
                            type="button"
                            size="xs"
                            variant={target === "retired" ? "destructive" : "outline"}
                            disabled={isBusy()}
                            busy={isBusy(`tr:${cand.code}:${target}`)}
                            busyText="迁移中…"
                            onClick={() => void handleTransition(cand, target)}
                          >
                            {transitionActionLabel[target]}
                          </Button>
                        ))}
                        {probeNode && (
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            disabled={isBusy()}
                            busy={isBusy(`probe:${cand.code}`)}
                            busyText="实测中…"
                            title={`经节点「${probeNode.name}」单条实测该候选`}
                            onClick={() => void handleProbeCandidate(cand)}
                          >
                            <FlaskConical />
                            实测
                          </Button>
                        )}
                        <Button
                          type="button"
                          size="icon-sm"
                          variant="ghost"
                          title="编辑候选"
                          aria-label={`编辑候选 ${displayLabel}`}
                          disabled={isBusy()}
                          onClick={() => setCandDialog(cand)}
                        >
                          <Pencil />
                        </Button>
                        <Button
                          type="button"
                          size="icon-sm"
                          variant="ghost"
                          title="删除候选"
                          aria-label={`删除候选 ${displayLabel}`}
                          disabled={isBusy()}
                          busy={isBusy(`del:${cand.code}`)}
                          busyText="正在删除…"
                          onClick={() => void handleDeleteCandidate(cand)}
                        >
                          <Trash2 />
                        </Button>
                      </ActionGroup>
                    </div>
                  </InsetRow>
                );
              })}
            </InsetRows>
          )}
        </TabsPanel>

        <TabsPanel value="scores" className="stack">
          <EdgePoolScoreMatrix pool={pool} nodes={nodes} masked={masked} />
        </TabsPanel>
      </Tabs>

      {candDialog && (
        <EdgeCandidateDialog
          pool={pool}
          initial={candDialog === "new" ? null : candDialog}
          close={() => setCandDialog(null)}
          reload={onReload}
        />
      )}
    </InsetGroup>
  );
}

function EdgePoolScoreMatrix({
  pool,
  nodes,
  masked,
}: {
  pool: EdgePool;
  nodes: NodeWithEdge[];
  masked: boolean;
}) {
  const [filterNodeId, setFilterNodeId] = useState<string>(() => (nodes[0] ? String(nodes[0].id) : ""));
  const [filterBucket, setFilterBucket] = useState<string>("");

  const effectiveNodeId =
    filterNodeId && nodes.some((n) => String(n.id) === filterNodeId)
      ? filterNodeId
      : nodes[0]
        ? String(nodes[0].id)
        : "";

  const scoresQ = useQuery({
    queryKey: ["edge-scores", pool.id, effectiveNodeId, filterBucket],
    enabled: nodes.length > 0,
    queryFn: async () => {
      const qs = new URLSearchParams();
      if (effectiveNodeId) qs.set("node_id", effectiveNodeId);
      if (filterBucket.trim()) qs.set("bucket_id", filterBucket.trim());
      const suffix = qs.toString() ? `?${qs.toString()}` : "";
      const res = (await api(`/admin/edge-pools/${pool.id}/scores${suffix}`)) as { scores?: EdgeScoreRow[] | null };
      return res.scores ?? [];
    },
  });

  const rows = scoresQ.data ?? [];
  const buckets = useMemo(() => {
    const set = new Set<string>();
    for (const r of rows) {
      if (r.bucket_id) set.add(r.bucket_id);
    }
    return [...set].sort((a, b) => {
      const da = bucketDepth(a);
      const db = bucketDepth(b);
      if (da !== db) return da - db;
      return a.localeCompare(b);
    });
  }, [rows]);

  const cellMap = useMemo(() => {
    const map = new Map<string, EdgeScoreRow>();
    for (const r of rows) {
      map.set(`${r.candidate_code}::${r.bucket_id}`, r);
    }
    return map;
  }, [rows]);

  const candidates = pool.candidates ?? [];

  if (nodes.length === 0) {
    return (
      <State
        empty="该优选池尚未关联任何节点"
        detail="在支持 CF 优选的节点中选用此优选池并产生观测样本后，这里将按候选 × 网络桶展示 k-匿名评分矩阵。"
      />
    );
  }

  return (
    <div className="stack">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="flex flex-wrap items-end gap-3">
          <div className="w-[221px] max-w-full">
            <Field label="观测节点">
              <Select value={effectiveNodeId} onValueChange={(v) => setFilterNodeId(String(v))}>
                <SelectTrigger aria-label={`选择 ${pool.name} 评分矩阵节点`}>
                  <SelectValue>{nodes.find((n) => String(n.id) === effectiveNodeId)?.name ?? "请选择节点"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {nodes.map((n) => (
                    <SelectItem key={n.id} value={String(n.id)}>
                      {n.name}{n.enabled ? "" : "（已停用）"}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>
          <div className="w-[221px] max-w-full">
            <Field label="按 NetBucket 过滤（可选）">
              <Input
                placeholder="例如 global 或 cn:ct"
                className="font-[family-name:var(--weir-mono)]"
                value={filterBucket}
                onChange={(e) => setFilterBucket(e.target.value)}
              />
            </Field>
          </div>
        </div>
        <Button
          type="button"
          size="sm"
          variant="outline"
          busy={scoresQ.isFetching}
          busyText="刷新中…"
          onClick={() => void scoresQ.refetch()}
        >
          <RefreshCw />
          刷新评分
        </Button>
      </div>

      <small className="text-[var(--weir-ink-3)]">
        独立用户数低于最小阈值（k-匿名门限）时自动上卷继承父桶评分；无样本或缺失指标严格显示「未知」，绝不以 0 代替。
      </small>

      {scoresQ.isPending || scoresQ.error ? (
        <State loading={scoresQ.isPending} error={scoresQ.error} onRetry={() => void scoresQ.refetch()} skeleton={<SkeletonList rows={3} />} />
      ) : candidates.length === 0 || buckets.length === 0 ? (
        <State empty="暂无已物化的 NetBucket 评分数据" detail="等待客户端产生真实观测并完成物化后将自动展示；在此之前所有指标均为未知。" />
      ) : (
        <div className="overflow-x-auto rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)]">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>候选入口</TableHead>
                {buckets.map((b) => (
                  <TableHead key={b} className="font-[family-name:var(--weir-mono)] whitespace-nowrap">
                    {b}
                  </TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>
              {candidates.map((cand) => {
                const st = candidateStateMeta[cand.state] ?? candidateStateMeta.proposed;
                return (
                  <TableRow key={cand.code}>
                    <TableCell className="whitespace-nowrap">
                      <div className="stack-tight">
                        <div className="flex items-center gap-1.5">
                          <strong className="text-meta text-[var(--weir-ink)]">{cand.label || formatHost(cand.addr, masked)}</strong>
                          <Badge variant="soft" tone={st.tone}>{st.label}</Badge>
                        </div>
                        <small className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                          {formatHost(cand.addr, masked)}
                        </small>
                      </div>
                    </TableCell>
                    {buckets.map((bucket) => {
                      const cell = cellMap.get(`${cand.code}::${bucket}`);
                      if (!cell) {
                        return (
                          <TableCell key={bucket} className="align-top">
                            <Badge variant="soft" tone="neutral">未知</Badge>
                          </TableCell>
                        );
                      }
                      const rolledUp = Boolean(cell.source_bucket_id && cell.source_bucket_id !== cell.bucket_id);
                      const hasGoodput = typeof cell.goodput_p50_bps === "number" && Number.isFinite(cell.goodput_p50_bps) && cell.goodput_p50_bps > 0;
                      const scoreKnown = typeof cell.composite_score === "number" && Number.isFinite(cell.composite_score);
                      const scoreTone: "ok" | "warn" | "bad" | "neutral" =
                        !scoreKnown
                          ? "neutral"
                          : cell.composite_score! >= 0.75
                            ? "ok"
                            : cell.composite_score! >= 0.45
                              ? "warn"
                              : "bad";
                      return (
                        <TableCell key={bucket} className="min-w-[161px] align-top tabular-nums">
                          <div className="stack-tight">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Badge variant="soft" tone={scoreTone}>
                                {formatComposite(cell.composite_score)}
                              </Badge>
                              {rolledUp && (
                                <Badge variant="tag" title={`样本不足，上卷继承自 ${cell.source_bucket_id}`}>
                                  ↑ {cell.source_bucket_id}
                                </Badge>
                              )}
                            </div>
                            <small className="block font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-2)]">
                              可达 {formatRatioPct(cell.reachability)} · 错率 {formatRatioPct(cell.err_rate)}
                            </small>
                            <small className="block font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                              P50 {hasGoodput ? rateText(cell.goodput_p50_bps) : "未知"} · {cell.distinct_users} 用户
                            </small>
                          </div>
                        </TableCell>
                      );
                    })}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}

function EdgePoolPolicyDialog({
  initial,
  close,
  reload,
}: {
  initial: EdgePool | null;
  close: () => void;
  reload: () => void;
}) {
  const client = useQueryClient();
  const basePolicy = initial ? poolPolicyOf(initial) : DEFAULT_EDGE_POOL_POLICY;
  const [name, setName] = useState(initial?.name ?? "");
  const [topK, setTopK] = useState(String(basePolicy.top_k));
  const [exploreRatio, setExploreRatio] = useState(String(basePolicy.explore_ratio_pct));
  const [shadowMinUsers, setShadowMinUsers] = useState(String(basePolicy.shadow_min_users));
  const [autoPromote, setAutoPromote] = useState(basePolicy.auto_promote);
  const [autoQuarantine, setAutoQuarantine] = useState(basePolicy.auto_quarantine);
  const [localErrors, setLocalErrors] = useState<Record<string, string>>({});

  const guard = useFormGuard(
    { name, topK, exploreRatio, shadowMinUsers, autoPromote, autoQuarantine },
    close,
  );

  useConsoleContext({
    dialog: { title: initial ? "编辑优选池策略" : "新建 CF 优选候选池" },
    object: initial ? { type: "edge_pool", id: initial.id, name: initial.name } : undefined,
    form: [
      field("name", "优选池名称", name),
      field("top_k", "Top-K 下发数量", topK),
      field("explore_ratio_pct", "探索比例（%）", exploreRatio),
      field("shadow_min_users", "灰度最小独立用户数", shadowMinUsers),
    ],
  });

  const save = useFormAction(
    async () => {
      const errs: Record<string, string> = {};
      const parsedTopK = Number(topK);
      const parsedExplore = Number(exploreRatio);
      const parsedMinUsers = Number(shadowMinUsers);
      if (!name.trim()) errs.name = "请填写优选池名称";
      if (!Number.isInteger(parsedTopK) || parsedTopK < 1 || parsedTopK > 20) errs.top_k = "Top-K 须为 1–20 的整数";
      if (!Number.isInteger(parsedExplore) || parsedExplore < 0 || parsedExplore > 50) errs.explore_ratio_pct = "探索比例须为 0–50 的整数";
      if (!Number.isInteger(parsedMinUsers) || parsedMinUsers < 1 || parsedMinUsers > 100) errs.shadow_min_users = "最小独立用户数须为 1–100 的整数";
      setLocalErrors(errs);
      if (Object.keys(errs).length > 0) {
        throw new Error(Object.values(errs)[0]);
      }
      const payload = {
        name: name.trim(),
        ...(initial ? { revision: initial.revision, position: initial.position } : {}),
        top_k: parsedTopK,
        explore_ratio_pct: parsedExplore,
        shadow_min_users: parsedMinUsers,
        auto_promote: autoPromote,
        auto_quarantine: autoQuarantine,
      };
      return (initial
        ? api(`/admin/edge-pools/${initial.id}`, "PATCH", payload)
        : api("/admin/edge-pools", "POST", payload)) as Promise<EdgePool>;
    },
    {
      ok: initial ? "优选池策略已保存" : "优选候选池已创建",
      fields: {
        edge_pool_name_required: "name",
        invalid_pool_name: "name",
        invalid_name: "name",
        edge_invalid_top_k: "top_k",
        edge_invalid_explore_ratio: "explore_ratio_pct",
        edge_invalid_shadow_min_users: "shadow_min_users",
      },
      onSuccess: async () => {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["edge-pools"] }),
          client.invalidateQueries({ queryKey: ["nodes"] }),
        ]);
        guard.commit();
        close();
      },
    },
  );

  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && void guard.close()}>
      <DialogContent size="lg">
        <DialogTitle>{initial ? `编辑优选池策略 · ${initial.name}` : "新建 CF 优选候选池"}</DialogTitle>
        <DialogDescription>
          配置每个用户网络桶下发的 Top-K 数量、灰度探索比例与非 AI 自动晋升/隔离规则；候选地址可在创建后于池内单独增删改与迁移状态。
        </DialogDescription>
        <Form
          busy={save.busy}
          errors={{ ...save.errors, ...localErrors }}
          onSubmit={() => void save.submit()}
        >
          <ConflictNotice
            error={save.raw}
            onReload={() => {
              reload();
              close();
            }}
          />
          <Field label="优选池名称" name="name" required>
            <Input
              required
              maxLength={100}
              placeholder="例如 电信优选池 / 全网自适应池"
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                setLocalErrors((prev) => ({ ...prev, name: "" }));
              }}
            />
          </Field>
          <FormGrid>
            <Field label="单桶下发 Top-K" name="top_k" required hint="1–20，默认 3；每个网络桶按综合评分取前 K 条 active 候选">
              <Input
                type="number"
                min={1}
                max={20}
                value={topK}
                onChange={(e) => {
                  setTopK(e.target.value);
                  setLocalErrors((prev) => ({ ...prev, top_k: "" }));
                }}
              />
            </Field>
            <Field label="灰度探索比例（%）" name="explore_ratio_pct" required hint="0–50，默认 10%；向订阅按比例注入 shadow 候选采样">
              <Input
                type="number"
                min={0}
                max={50}
                value={exploreRatio}
                onChange={(e) => {
                  setExploreRatio(e.target.value);
                  setLocalErrors((prev) => ({ ...prev, explore_ratio_pct: "" }));
                }}
              />
            </Field>
            <Field label="k-匿名最小独立用户数" name="shadow_min_users" required hint="1–100，默认 3；不足此门限时评分自动上卷继承父桶">
              <Input
                type="number"
                min={1}
                max={100}
                value={shadowMinUsers}
                onChange={(e) => {
                  setShadowMinUsers(e.target.value);
                  setLocalErrors((prev) => ({ ...prev, shadow_min_users: "" }));
                }}
              />
            </Field>
          </FormGrid>
          <SwitchGroup>
            <SwitchField
              placement="end"
              label="自动晋升健康灰度候选（shadow → active）"
              description="当灰度候选在足够独立用户与活跃小时下达到可达率与低错率阈值时自动转为启用。"
              checked={autoPromote}
              onCheckedChange={setAutoPromote}
            />
            <SwitchField
              placement="end"
              label="自动隔离劣化启用候选（active → quarantined）"
              description="当启用候选出现显著不可达或高错率且关联节点仍有可用兜底路径时自动隔离。"
              checked={autoQuarantine}
              onCheckedChange={setAutoQuarantine}
            />
          </SwitchGroup>
          <DialogFooter error={save.error}>
            <Button type="button" variant="ghost" disabled={save.busy} onClick={() => void guard.close()}>
              取消
            </Button>
            <Button type="submit" busy={save.busy} busyText="正在保存…">
              {initial ? "保存策略" : "创建优选池"}
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

function EdgeCandidateDialog({
  pool,
  initial,
  close,
  reload,
}: {
  pool: EdgePool;
  initial: EdgeCandidateDTO | null;
  close: () => void;
  reload: () => void;
}) {
  const client = useQueryClient();
  const [addr, setAddr] = useState(initial?.addr ?? "");
  const [label, setLabel] = useState(initial ? (initial.label === initial.addr ? "" : initial.label) : "");
  const [coloHint, setColoHint] = useState(initial?.colo_hint ?? "");
  const [priority, setPriority] = useState(String(initial?.priority ?? 0));
  const [state, setState] = useState<EdgeCandidateState>(initial?.state ?? "shadow");

  const addrError = addr.trim() ? validateEdgeAddr(addr) : "";
  const guard = useFormGuard({ addr, label, coloHint, priority, state }, close);

  useConsoleContext({
    dialog: { title: initial ? "编辑优选候选" : "添加优选候选" },
    object: { type: "edge_pool", id: pool.id, name: pool.name },
    form: [
      field("addr", "候选地址", addr),
      field("label", "展示标签（可选）", label),
      field("colo_hint", "机房提示（可选）", coloHint),
      field("priority", "优先级", priority),
    ],
  });

  const save = useFormAction(
    () => {
      const normalized = normalizeEdgeAddr(addr);
      const err = validateEdgeAddr(normalized);
      if (err) throw new Error(err);
      const parsedPriority = Number(priority) || 0;
      if (initial) {
        return api(`/admin/edge-pools/${pool.id}/candidates/${initial.code}`, "PATCH", {
          revision: pool.revision,
          addr: normalized,
          label: label.trim(),
          colo_hint: coloHint.trim(),
          priority: Math.trunc(parsedPriority),
        }) as Promise<EdgeCandidateDTO>;
      }
      return api(`/admin/edge-pools/${pool.id}/candidates`, "POST", {
        revision: pool.revision,
        addr: normalized,
        label: label.trim(),
        state,
        source: "manual",
        colo_hint: coloHint.trim(),
        priority: Math.trunc(parsedPriority),
      }) as Promise<EdgeCandidateDTO>;
    },
    {
      ok: initial ? "候选条目已更新" : "候选条目已添加",
      fields: {
        invalid_edge_candidate_addr: "addr",
        duplicate_edge_candidate_addr: "addr",
        invalid_edge_candidate_code: "addr",
        duplicate_edge_candidate_code: "addr",
        invalid_candidate_state: "state",
      },
      onSuccess: async () => {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["edge-pools"] }),
          client.invalidateQueries({ queryKey: ["nodes"] }),
          client.invalidateQueries({ queryKey: ["edge-scores", pool.id] }),
        ]);
        guard.commit();
        close();
      },
    },
  );

  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && void guard.close()}>
      <DialogContent size="md">
        <DialogTitle>{initial ? `编辑候选 · ${initial.label || initial.addr}` : `向「${pool.name}」添加候选`}</DialogTitle>
        <DialogDescription>
          填写公网 IPv4 / IPv6 或域名（不含协议与端口）。展示标签为可选项，留空时服务端自动使用地址本身。
        </DialogDescription>
        <Form
          busy={save.busy}
          errors={save.errors}
          onSubmit={() => {
            if (!addrError && addr.trim()) void save.submit();
          }}
        >
          <ConflictNotice
            error={save.raw}
            onReload={() => {
              reload();
              close();
            }}
          />
          <Field label="候选地址（IP / 域名）" name="addr" required customError={addrError || undefined}>
            <Input
              required
              autoComplete="off"
              className="font-[family-name:var(--weir-mono)]"
              placeholder="例如 104.16.123.96 或 cf.example.com"
              value={addr}
              onChange={(e) => setAddr(e.target.value)}
            />
          </Field>
          <FormGrid>
            <Field label="展示标签（可选）" name="label" hint="留空默认显示候选地址">
              <Input
                maxLength={60}
                placeholder="例如 香港移动优选"
                value={label}
                onChange={(e) => setLabel(e.target.value)}
              />
            </Field>
            <Field label="机房 / Colo 提示（可选）" name="colo_hint" hint="如 HKG、SIN、SJC">
              <Input
                maxLength={32}
                placeholder="HKG"
                value={coloHint}
                onChange={(e) => setColoHint(e.target.value.toUpperCase())}
              />
            </Field>
          </FormGrid>
          <FormGrid>
            <Field label="排序优先级" name="priority" hint="数值越小越靠前，默认 0">
              <Input
                type="number"
                value={priority}
                onChange={(e) => setPriority(e.target.value)}
              />
            </Field>
            {!initial && (
              <Field label="初始状态" name="state" hint="推荐从灰度或启用开始；创建后可通过状态迁移调整">
                <Select value={state} onValueChange={(v) => setState(v as EdgeCandidateState)}>
                  <SelectTrigger>
                    <SelectValue>{candidateStateMeta[state].label}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {EDGE_CANDIDATE_STATES.map((st) => (
                      <SelectItem key={st} value={st}>
                        {candidateStateMeta[st].label}（{st}）
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            )}
          </FormGrid>
          <DialogFooter error={save.error}>
            <Button type="button" variant="ghost" disabled={save.busy} onClick={() => void guard.close()}>
              取消
            </Button>
            <Button type="submit" disabled={!addr.trim() || !!addrError} busy={save.busy} busyText="正在保存…">
              {initial ? "保存修改" : "添加候选"}
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

function EdgePoolDeleteDialog({
  pool,
  close,
  reload,
}: {
  pool: EdgePool;
  close: () => void;
  reload: () => void;
}) {
  const client = useQueryClient();
  const { run, isBusy } = useRowAction<string>();
  const preview = useQuery({
    queryKey: ["edge-pool-delete-preview", pool.id],
    queryFn: () => api(`/admin/edge-pools/${pool.id}/delete-preview`, "POST", {}) as Promise<EdgePoolDeletePreview>,
    staleTime: 0,
  });

  const referencingNodes = preview.data?.referencing_nodes ?? [];
  const blockedByRefs = preview.isSuccess && (preview.data?.can_delete === false || referencingNodes.length > 0);

  const confirmDelete = () =>
    void run(
      "delete",
      async () => {
        try {
          await api(`/admin/edge-pools/${pool.id}`, "DELETE");
        } catch (err) {
          if (err instanceof ApiError && (err.code === "edge_pool_in_use" || err.status === 409)) {
            await preview.refetch();
          }
          throw err;
        }
        await Promise.all([
          client.invalidateQueries({ queryKey: ["edge-pools"] }),
          client.invalidateQueries({ queryKey: ["nodes"] }),
        ]);
        reload();
        close();
      },
      `已删除优选池「${pool.name}」`,
      { fail: "删除优选池失败" },
    );

  return (
    <Dialog open onOpenChange={(o) => !o && !isBusy() && close()}>
      <DialogContent size="md">
        <DialogTitle>删除优选池「{pool.name}」</DialogTitle>
        <DialogDescription>删除前检查是否仍有节点引用该优选池，避免用户订阅失效。</DialogDescription>

        {preview.isPending || preview.error ? (
          <State loading={preview.isPending} error={preview.error} onRetry={() => void preview.refetch()} />
        ) : blockedByRefs ? (
          <div className="stack">
            <Notice tone="bad">
              仍有 {referencingNodes.length} 个节点正在使用该优选池，无法删除。请先前往下列节点切换或关闭 CDN 优选接入后再删：
            </Notice>
            <InsetRows className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] px-[var(--weir-space-4)]">
              {referencingNodes.map((n) => (
                <InsetRow key={n.id} className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0">
                    <ObjectLink to={{ type: "node", id: n.id, name: n.name }} />
                    <small className="block text-[var(--weir-ink-3)]">
                      VPS #{n.gate_id}
                    </small>
                  </div>
                  <Badge variant="soft" tone="neutral">
                    {edgeModeText[n.edge_mode ?? "edge"] ?? n.edge_mode ?? "已引用"}
                  </Badge>
                </InsetRow>
              ))}
            </InsetRows>
          </div>
        ) : (
          <Notice tone="info">
            当前没有节点引用优选池「{pool.name}」（包含 {pool.candidates?.length ?? pool.candidate_count ?? 0} 条候选），确认后将一并删除且不可恢复。
          </Notice>
        )}

        <DialogFooter>
          <Button type="button" variant="ghost" disabled={isBusy()} onClick={close}>
            取消
          </Button>
          <Button
            type="button"
            variant="destructive"
            disabled={preview.isPending || !!preview.error || blockedByRefs || isBusy()}
            busy={isBusy("delete")}
            busyText="正在删除…"
            onClick={confirmDelete}
          >
            确认删除
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

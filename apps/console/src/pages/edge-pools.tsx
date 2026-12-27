// CF 优选池管理页（路由 /edge-pools）：采用池列表 + 单池详情（?pool=<id>）布局，
// 维护优选池策略、候选五态生命周期、外部优选源与按需展开的网络分区评分。
// 空/缺失评分指标一律展示「未知」，绝不伪装成 0。
import { useEffect, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import {
  ActionGroup,
  Badge,
  Button,
  Collapsible,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  FormGrid,
  HealthStrip,
  Input,
  InsetGroup,
  InsetRow,
  InsetRows,
  MetricStrip,
  Notice,
  PageHeader,
  PageState,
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
import { AlertTriangle, ChevronRight, FlaskConical, Pencil, Plus, RefreshCw, Trash2, Upload } from "lucide-react";
import { api, ApiError } from "../api";
import { EdgeCandidateImportDialog, EdgeFeedsTabPanel } from "../components/edge-feeds-panel";
import { ConflictNotice, State } from "../components/feedback";
import { JobLine, useJobs, useStartedJob } from "../components/job";
import { ObjectContext } from "../components/object-context";
import { ObjectLink } from "../components/object-link";
import { useNodeEdgeCandidates, type NodeTestWithEdge, type NodeWithEdge } from "../components/node-test";
import { objectStatus, type ObjectState } from "../lib/core";
import { healthBucketsByKey, useObjectHealth } from "../lib/objects";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useFormGuard } from "../lib/dirty";
import {
  EDGE_CANDIDATE_STATES,
  allowedCandidateTransitions,
  candidateStateMeta,
  formatEdgeSource,
  formatEdgeStateReason,
  getCandidateStateMeta,
  summarizeProbeWhy,
  transitionActionLabel,
} from "../lib/edge-meta";
import { formatByteRate } from "../lib/format-rate";
import {
  date,
  type EdgeCandidateDTO,
  type EdgeCandidateState,
  type EdgePoolCandidatesResponse,
  type EdgePoolPolicy,
  type EdgeScoreCandidate,
  type EdgeScoreRow,
} from "../lib/models";
import {
  formatEdgeCandidateAddr,
  formatEdgeCandidateLabel,
  formatHost,
  maskSensitiveText,
  usePrivacy,
} from "../lib/privacy";
import { useQuery } from "../lib/query";

export interface EdgePool {
  id: number;
  name: string;
  revision: number;
  position: number;
  top_k: number;
  explore_ratio_pct: number;
  min_users: number;
  min_goodput_bps: number;
  auto_promote: boolean;
  auto_quarantine: boolean;
  auto_adopt_probed?: boolean;
  policy: EdgePoolPolicy;
  candidate_count: number;
  active_count: number;
  counts?: Partial<Record<EdgeCandidateState, number>>;
  recommend_retire_count?: number;
  node_count: number;
  edge_only_node_count?: number;
  affected_node_count?: number;
  object_state?: ObjectState;
  created_at?: string;
  updated_at?: string;
}

export interface EdgePoolDeletePreview {
  id: number;
  name: string;
  revision: number;
  candidate_count: number;
  feed_count?: number;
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
  min_users: 3,
  min_goodput_bps: 0,
  auto_promote: true,
  auto_quarantine: true,
  auto_adopt_probed: false,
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

function useEdgePoolCandidates(
  poolId: number,
  params: { state?: EdgeCandidateState; limit: number; offset: number },
  enabled = true,
) {
  const { state, limit, offset } = params;
  return useQuery({
    queryKey: ["edge-pool-candidates", poolId, state ?? "all", limit, offset],
    queryFn: async () => {
      const qs = new URLSearchParams();
      if (state) qs.set("state", state);
      qs.set("limit", String(limit));
      qs.set("offset", String(offset));
      return api(`/admin/edge-pools/${poolId}/candidates?${qs.toString()}`) as Promise<EdgePoolCandidatesResponse>;
    },
    enabled: enabled && poolId > 0,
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

export function splitEdgeAddrAndPort(raw: string): { addr: string; port: number | null; portError: string } {
  const trimmed = raw.trim();
  if (trimmed.startsWith("[")) {
    const closeIdx = trimmed.indexOf("]");
    if (closeIdx > 1) {
      const inner = trimmed.slice(1, closeIdx);
      const rest = trimmed.slice(closeIdx + 1);
      if (rest === "") {
        return { addr: inner, port: null, portError: "" };
      }
      if (rest.startsWith(":")) {
        const pStr = rest.slice(1);
        if (!/^\d+$/.test(pStr)) {
          return { addr: inner, port: null, portError: "端口须为 1 至 65535 的整数" };
        }
        const p = Number(pStr);
        if (!Number.isInteger(p) || p < 1 || p > 65535) {
          return { addr: inner, port: null, portError: "端口须在 1 至 65535 之间" };
        }
        return { addr: inner, port: p, portError: "" };
      }
    }
  }
  const colonCount = (trimmed.match(/:/g) ?? []).length;
  if (colonCount === 1) {
    const idx = trimmed.indexOf(":");
    const host = trimmed.slice(0, idx);
    const pStr = trimmed.slice(idx + 1);
    if (!/^\d+$/.test(pStr)) {
      return { addr: trimmed, port: null, portError: "端口须为 1 至 65535 的整数" };
    }
    const p = Number(pStr);
    if (!Number.isInteger(p) || p < 1 || p > 65535) {
      return { addr: trimmed, port: null, portError: "端口须在 1 至 65535 之间" };
    }
    return { addr: host, port: p, portError: "" };
  }
  return { addr: trimmed, port: null, portError: "" };
}

export function normalizeEdgeAddr(raw: string): string {
  return splitEdgeAddrAndPort(raw).addr;
}

export function validateEdgeAddr(raw: string): string {
  const value = raw.trim();
  if (!value) return "请填写候选 IP 或域名";
  if (/^[a-zA-Z]+:\/\//.test(value) || value.includes("/")) {
    return "只填 IP[:端口] 或域名[:端口]，不要带协议或路径";
  }
  const { addr, portError } = splitEdgeAddrAndPort(value);
  if (portError) return portError;
  if (isValidIPv4(addr)) return "";
  if (isValidIPv6(addr)) return "";
  if (isValidHostname(addr)) return "";
  return "请输入有效的公网 IPv4、IPv6 或域名（可选 :端口）";
}

function formatRatioPct(v: number | null | undefined): string {
  if (typeof v !== "number" || !Number.isFinite(v)) return "未知";
  return `${Math.round(v * 100)}%`;
}

function formatComposite(v: number | null | undefined): string {
  if (typeof v !== "number" || !Number.isFinite(v)) return "未知";
  return `${Math.round(v * 100)} 分`;
}

function formatCount(v: number | null | undefined, unit: string): string {
  if (typeof v !== "number" || !Number.isFinite(v)) return `${unit}未知`;
  return `${v} ${unit}`;
}

function formatOriginCheck(v: boolean | null | undefined): string {
  if (v === true) return "正常";
  if (v === false) return "异常";
  return "未知";
}

function formatMinGoodputKiB(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return "关闭";
  const kib = Math.round(bps / 1024);
  return `${kib} KiB/s`;
}

function extractCandidateProbe(raw: unknown, code: string): NodeTestWithEdge | null {
  if (!raw || typeof raw !== "object") return null;
  const obj = raw as Record<string, unknown>;
  const body = (obj.body && typeof obj.body === "object" ? obj.body : obj) as {
    test?: NodeTestWithEdge;
    edge_results?: Record<string, NodeTestWithEdge>;
  };
  const fromEdge = body.edge_results?.[code] ?? body.test?.edge_results?.[code];
  if (fromEdge) return fromEdge;
  if (body.test && body.test.status && body.test.status !== "unknown") return body.test;
  return null;
}

function bucketDepth(b: string): number {
  if (!b || b === "global") return 0;
  return b.split(":").length;
}

function poolPolicyOf(pool: EdgePool): EdgePoolPolicy {
  return {
    top_k: pool.policy?.top_k ?? pool.top_k ?? DEFAULT_EDGE_POOL_POLICY.top_k,
    explore_ratio_pct: pool.policy?.explore_ratio_pct ?? pool.explore_ratio_pct ?? DEFAULT_EDGE_POOL_POLICY.explore_ratio_pct,
    min_users: pool.policy?.min_users ?? pool.min_users ?? DEFAULT_EDGE_POOL_POLICY.min_users,
    min_goodput_bps: pool.policy?.min_goodput_bps ?? pool.min_goodput_bps ?? DEFAULT_EDGE_POOL_POLICY.min_goodput_bps,
    auto_promote: pool.policy?.auto_promote ?? pool.auto_promote ?? DEFAULT_EDGE_POOL_POLICY.auto_promote,
    auto_quarantine: pool.policy?.auto_quarantine ?? pool.auto_quarantine ?? DEFAULT_EDGE_POOL_POLICY.auto_quarantine,
    auto_adopt_probed: pool.policy?.auto_adopt_probed ?? pool.auto_adopt_probed ?? DEFAULT_EDGE_POOL_POLICY.auto_adopt_probed,
  };
}

export function EdgePoolsPage() {
  const { masked } = usePrivacy();
  const [params, setParams] = useSearchParams();
  const pools = useEdgePools(true);
  const nodesQ = useQuery({
    queryKey: ["nodes"],
    queryFn: async () => ((await api("/admin/nodes")) as { items?: NodeWithEdge[] }).items ?? [],
  });
  const [editingPool, setEditingPool] = useState<EdgePool | "new" | null>(null);
  const [deletingPool, setDeletingPool] = useState<EdgePool | null>(null);

  const items = pools.data ?? [];
  const allNodes = nodesQ.data ?? [];
  const poolHealthIds = useMemo(() => items.map((p) => p.id), [items]);
  const poolHealthQuery = useObjectHealth("edge_pool", poolHealthIds, { enabled: poolHealthIds.length > 0 });
  const poolHealthMap = useMemo(() => healthBucketsByKey(poolHealthQuery.data), [poolHealthQuery.data]);
  const poolParamRaw = params.get("pool");
  const poolParamId = poolParamRaw && /^\d+$/.test(poolParamRaw) ? Number(poolParamRaw) : null;
  const matchedPool = poolParamId ? items.find((p) => p.id === poolParamId) ?? null : null;
  const missingRequestedPool = pools.isSuccess && poolParamRaw !== null && !matchedPool && items.length > 0;
  const selectedPool = matchedPool ?? items[0] ?? null;

  const selectPool = (id: number, replace = false) => {
    const next = new URLSearchParams(params);
    next.set("pool", String(id));
    setParams(next, { replace });
  };

  const clearPoolParam = () => {
    const next = new URLSearchParams(params);
    next.delete("pool");
    setParams(next, { replace: true });
  };

  const totalCandidates = items.reduce((sum, p) => sum + (p.candidate_count ?? 0), 0);
  const totalActive = items.reduce((sum, p) => sum + (p.active_count ?? p.counts?.active ?? 0), 0);
  const totalShadow = items.reduce((sum, p) => sum + (p.counts?.shadow ?? 0), 0);
  const totalNodes = items.reduce((sum, p) => sum + (p.node_count ?? 0), 0);

  useConsoleContext({
    page: "CF 优选池",
    object: selectedPool ? { type: "edge_pool", id: selectedPool.id, name: selectedPool.name } : undefined,
    list: {
      total: pools.isSuccess ? items.length : undefined,
      items: items.slice(0, 20).map((p) => ({ type: "edge_pool", id: p.id, name: p.name })),
    },
  });

  const isEmpty = pools.isSuccess && items.length === 0;

  return (
    <div className="stack min-w-0">
      <PageHeader
        size="data"
        title="CF 优选池"
        description="管理给节点复用的 Cloudflare 优选 IP 和域名，按实测与访问表现自动切换，也可按需展开各网络分区的评分。"
        actions={
          !isEmpty && pools.isSuccess ? (
            <Button onClick={() => setEditingPool("new")}>
              <Plus />
              新建优选池
            </Button>
          ) : undefined
        }
      />

      <MetricStrip
        items={[
          { label: "优选池", value: pools.isSuccess ? items.length : null },
          { label: "启用候选", value: pools.isSuccess ? totalActive : null },
          { label: "灰度候选", value: pools.isSuccess ? totalShadow : null },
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
          <PageState
            kind="empty"
            title="还没有 CF 优选池"
            detail="创建一个优选池并添加候选 IP 或域名后，即可在节点中复用。"
            action={
              <Button onClick={() => setEditingPool("new")}>
                <Plus />
                新建优选池
              </Button>
            }
          />
        </InsetGroup>
      ) : (
        <div className="stack min-w-0">
          {missingRequestedPool && (
            <Notice tone="info">
              未找到地址栏指定的优选池，已显示「{selectedPool?.name}」。
            </Notice>
          )}
          <div className="grid items-start gap-[var(--weir-gap-17)] lg:grid-cols-[261px_minmax(0,1fr)]">
            <InsetGroup title={`优选池（${items.length}）`} description="选择一个优选池查看候选与策略。">
              {poolHealthQuery.isError && (
                <div className="mb-2 flex flex-wrap items-center gap-2 text-fine text-[var(--weir-ink-3)]">
                  <span>24 小时健康条读取失败 · 未知</span>
                  <Button type="button" size="xs" variant="ghost" onClick={() => void poolHealthQuery.refetch()}>
                    重试
                  </Button>
                </div>
              )}
              <InsetRows as="ul">
                {items.map((pool) => {
                  const activeCount = pool.active_count ?? pool.counts?.active ?? 0;
                  const totalCount = pool.candidate_count ?? 0;
                  const [poolStateLabel, poolStateTone] = pool.object_state
                    ? objectStatus(pool.object_state)
                    : [activeCount > 0 ? "正常" : "未知", activeCount > 0 ? "ok" : "unknown"] as const;
                  const isSelected = selectedPool?.id === pool.id;
                  return (
                    <InsetRow as="li" key={pool.id} className="p-0" data-object={`edge_pool:${pool.id}`}>
                      <Button
                        type="button"
                        variant={isSelected ? "secondary" : "ghost"}
                        aria-current={isSelected ? "true" : undefined}
                        className="h-auto w-full flex-col items-stretch gap-1.5 rounded-[var(--weir-radius-9)] px-3 py-2.5 text-left font-normal"
                        onClick={() => selectPool(pool.id)}
                      >
                        <span className="flex w-full items-center justify-between gap-2">
                          <span className="min-w-0 flex-1 stack-tight">
                            <span className="flex items-center gap-1.5">
                              <StatusLamp size="sm" tone={poolStateTone} label={poolStateLabel} />
                              <span className={`truncate text-body ${isSelected ? "font-semibold text-[var(--weir-ink)]" : "font-medium text-[var(--weir-ink)]"}`}>
                                {pool.name}
                              </span>
                            </span>
                            <small className="tabular-nums text-fine text-[var(--weir-ink-3)]">
                              启用 {activeCount}/{totalCount} · 节点 {typeof pool.node_count === "number" ? pool.node_count : "未知"}
                              {pool.object_state && pool.object_state.status !== "ok" && pool.object_state.status !== "idle" ? ` · ${poolStateLabel}` : ""}
                            </small>
                          </span>
                          <ChevronRight className="size-4 shrink-0 text-[var(--weir-ink-3)]" aria-hidden />
                        </span>
                        <span className="flex items-center justify-end">
                          <HealthStrip
                            buckets={poolHealthMap.get(String(pool.id))}
                            bucketsFrom={poolHealthQuery.data?.buckets_from}
                            label={`${pool.name} 近 24 小时健康`}
                          />
                        </span>
                      </Button>
                    </InsetRow>
                  );
                })}
              </InsetRows>
            </InsetGroup>

            {selectedPool && (
              <EdgePoolCard
                key={selectedPool.id}
                pool={selectedPool}
                nodes={allNodes.filter((n) => n.edge_pool_id === selectedPool.id)}
                masked={masked}
                onEditPool={() => setEditingPool(selectedPool)}
                onDeletePool={() => setDeletingPool(selectedPool)}
                onReload={() => void pools.refetch()}
              />
            )}
          </div>
        </div>
      )}

      {editingPool && (
        <EdgePoolPolicyDialog
          initial={editingPool === "new" ? null : editingPool}
          close={() => setEditingPool(null)}
          reload={() => void pools.refetch()}
          onCreated={(created) => selectPool(created.id)}
        />
      )}

      {deletingPool && (
        <EdgePoolDeleteDialog
          pool={deletingPool}
          close={() => setDeletingPool(null)}
          reload={() => void pools.refetch()}
          onDeleted={(deletedId) => {
            if (poolParamId === deletedId) clearPoolParam();
          }}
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
  const [scoresOpen, setScoresOpen] = useState(false);
  const [stateFilter, setStateFilter] = useState<"all" | EdgeCandidateState>("all");
  const [page, setPage] = useState(0);
  const pageSize = 50;
  const [candDialog, setCandDialog] = useState<EdgeCandidateDTO | "new" | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [batchProbeJobId, setBatchProbeJobId] = useState<string | null>(null);
  const [selectedNodeId, setSelectedNodeId] = useState<number>(() => nodes.find((n) => n.enabled)?.id ?? nodes[0]?.id ?? 0);
  const [liveProbes, setLiveProbes] = useState<Record<string, NodeTestWithEdge>>({});
  const actionJobs = useJobs("action");
  const startedJob = useStartedJob();
  const { run, isBusy } = useRowAction<string>({
    invalidate: [["edge-pools"], ["edge-pool-candidates", pool.id], ["nodes"], ["edge-scores", pool.id]],
  });

  const policy = poolPolicyOf(pool);
  const candidatesQ = useEdgePoolCandidates(
    pool.id,
    {
      state: stateFilter === "all" ? undefined : stateFilter,
      limit: pageSize,
      offset: page * pageSize,
    },
    true,
  );
  const visibleCandidates = candidatesQ.data?.candidates ?? [];
  const counts = useMemo<Record<EdgeCandidateState, number>>(() => {
    const src = candidatesQ.data?.counts ?? pool.counts ?? {};
    return {
      proposed: src.proposed ?? 0,
      shadow: src.shadow ?? 0,
      active: src.active ?? 0,
      quarantined: src.quarantined ?? 0,
      retired: src.retired ?? 0,
    };
  }, [candidatesQ.data?.counts, pool.counts]);
  const totalCandidatesCount = candidatesQ.data?.total ?? pool.candidate_count ?? 0;
  const filteredTotal =
    candidatesQ.data?.filtered_total ?? (stateFilter === "all" ? totalCandidatesCount : counts[stateFilter]);
  const retireWarnCount = pool.recommend_retire_count ?? 0;

  useEffect(() => {
    if (!candidatesQ.isSuccess || page === 0) return;
    if (page * pageSize >= filteredTotal) {
      setPage(Math.max(0, Math.ceil(filteredTotal / pageSize) - 1));
    }
  }, [candidatesQ.isSuccess, filteredTotal, page, pageSize]);

  const probeNode =
    nodes.find((n) => n.id === selectedNodeId && n.enabled) ??
    nodes.find((n) => n.enabled) ??
    null;

  const probeCandidatesQ = useNodeEdgeCandidates(
    probeNode?.id,
    { has_probe: true, limit: 500, offset: 0 },
    { enabled: Boolean(probeNode?.id) },
  );
  const nodeCandidateByCode = useMemo(() => {
    const map = new Map<string, NonNullable<typeof probeCandidatesQ.data>["edge_candidates"][number]>();
    for (const c of probeCandidatesQ.data?.edge_candidates ?? []) {
      map.set(c.code, c);
    }
    return map;
  }, [probeCandidatesQ.data]);

  const [poolStateLabel, poolStateTone, poolStateReason] = pool.object_state
    ? objectStatus(pool.object_state)
    : [counts.active > 0 ? "正常" : "未知", counts.active > 0 ? "ok" : "unknown", ""] as const;
  const poolBadgeTone: "ok" | "warn" | "bad" | "neutral" =
    poolStateTone === "ok"
      ? "ok"
      : poolStateTone === "bad"
        ? "bad"
        : poolStateTone === "warn"
          ? "warn"
          : "neutral";

  const handleTransition = async (cand: EdgeCandidateDTO, toState: EdgeCandidateState) => {
    if (toState === "retired") {
      const ok = await confirm({
        title: `将候选「${formatEdgeCandidateLabel(cand, masked)}」设为退役？`,
        description: "退役后不再参与订阅下发或自动晋升；后续如需恢复可手动转回灰度重新观测。",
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
            void client.invalidateQueries({ queryKey: ["edge-pool-candidates", pool.id] });
          }
          throw err;
        }
      },
      `候选「${formatEdgeCandidateLabel(cand, masked)}」已切换为${candidateStateMeta[toState].label}`,
      { fail: "候选状态迁移失败" },
    );
  };

  const handleDeleteCandidate = async (cand: EdgeCandidateDTO) => {
    const ok = await confirm({
      title: `删除候选「${formatEdgeCandidateLabel(cand, masked)}」？`,
      description: `地址 ${formatEdgeCandidateAddr(cand, masked)}（代码 ${cand.code}）将被永久移除，且不再保留关联历史。`,
      confirmText: "确认删除",
      tone: "danger",
    });
    if (!ok) return;
    await run(
      `del:${cand.code}`,
      () => api(`/admin/edge-pools/${pool.id}/candidates/${cand.code}?revision=${pool.revision}`, "DELETE"),
      `已删除候选「${formatEdgeCandidateLabel(cand, masked)}」`,
      { fail: "删除候选失败" },
    );
  };

  const handleProbeCandidate = async (cand: EdgeCandidateDTO) => {
    if (!probeNode) return;
    const probeKey = `${probeNode.id}:${cand.code}`;
    await run(
      `probe:${cand.code}`,
      async (track) => {
        try {
          const res = await api(
            `/admin/nodes/${probeNode.id}/test`,
            "POST",
            { gate_id: 0, candidate_code: cand.code },
            track,
          );
          const item = extractCandidateProbe(res, cand.code);
          if (item) {
            setLiveProbes((prev) => ({ ...prev, [probeKey]: item }));
            if (item.status === "failed") {
              throw new ApiError(
                item.why || item.tcp?.why || item.udp?.why || "优选候选实测失败",
                "job_failed",
                200,
                { body: res, probe_why: item.why },
              );
            }
          }
          return res;
        } catch (err) {
          if (err instanceof ApiError && err.extra?.body) {
            const item = extractCandidateProbe(err.extra.body, cand.code);
            if (item) {
              setLiveProbes((prev) => ({ ...prev, [probeKey]: item }));
            }
          }
          throw err;
        }
      },
      `候选「${formatEdgeCandidateLabel(cand, masked)}」实测通过`,
      { fail: `候选「${formatEdgeCandidateLabel(cand, masked)}」实测失败` },
    );
    await client.invalidateQueries({ queryKey: ["nodes"] });
    await client.invalidateQueries({ queryKey: ["node-edge-candidates", probeNode.id] });
  };

  return (
    <InsetGroup
      data-object={`edge_pool:${pool.id}`}
      title={
        <span className="inline-flex flex-wrap items-center gap-2">
          <span>{pool.name}</span>
          <Badge variant="tag" className="tabular-nums">v{pool.revision}</Badge>
          <Badge variant="soft" tone={poolBadgeTone} className="tabular-nums">
            启用 {counts.active} / {totalCandidatesCount}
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
          策略：Top-{policy.top_k} · 探索 {policy.explore_ratio_pct}% · 最少 {policy.min_users} 位独立用户
          {policy.min_users === 1 ? "（单用户私有自愈）" : ""} · 最低吞吐 {formatMinGoodputKiB(policy.min_goodput_bps)} ·{" "}
          自动晋升{policy.auto_promote ? "开" : "关"} · 自动隔离{policy.auto_quarantine ? "开" : "关"} · 探活自动转灰度
          {policy.auto_adopt_probed ? "开" : "关"}
          {pool.updated_at ? ` · 更新于 ${date(pool.updated_at)}` : ""}
        </span>
      }
      actions={
        <ActionGroup>
          <Button size="sm" variant="outline" onClick={() => setCandDialog("new")}>
            <Plus />
            添加候选
          </Button>
          <Button size="sm" variant="outline" onClick={() => setImportOpen(true)}>
            <Upload />
            批量导入
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={!probeNode || isBusy()}
            busy={isBusy("batch-probe")}
            busyText="批量实测中…"
            title={probeNode ? "按当前节点对未验证/灰度候选执行批量实测并自动评估" : "请先为该优选池关联至少一个已启用优选节点"}
            onClick={() => {
              if (!probeNode) return;
              void run(
                "batch-probe",
                async (track) => {
                  const res = (await api(
                    `/admin/edge-pools/${pool.id}/probe`,
                    "POST",
                    {
                      node_id: probeNode.id,
                      limit: 10,
                    },
                    {
                      onJob: (j) => {
                        track.onJob(j);
                        startedJob(j.id);
                        setBatchProbeJobId(j.id);
                      },
                    },
                  )) as { total?: number; passed?: number; failed?: number; unknown?: number };
                  return res;
                },
                (raw) => {
                  const r = (raw ?? {}) as { total?: number; passed?: number; failed?: number; unknown?: number };
                  const passed = typeof r.passed === "number" ? r.passed : 0;
                  const failed = typeof r.failed === "number" ? r.failed : 0;
                  const unknown = typeof r.unknown === "number" ? r.unknown : 0;
                  const total = typeof r.total === "number" ? r.total : passed + failed + unknown;
                  return `批量实测完成：通过 ${passed} · 失败 ${failed}${unknown > 0 ? ` · 未知 ${unknown}` : ""}（共 ${total} 条）`;
                },
                { fail: "优选池批量实测失败" },
              );
            }}
          >
            <FlaskConical />
            批量实测
          </Button>
          <Button size="sm" variant="outline" onClick={onEditPool}>
            <Pencil />
            策略设置
          </Button>
          <Button size="sm" variant="destructive" onClick={onDeletePool}>
            <Trash2 />
            删除
          </Button>
        </ActionGroup>
      }
    >
      {pool.object_state && (pool.object_state.status === "failed" || pool.object_state.status === "warning") && (
        <Notice tone={pool.object_state.status === "failed" ? "bad" : "warn"}>
          {poolStateLabel}：{poolStateReason}
        </Notice>
      )}
      {retireWarnCount > 0 && (
        <Notice tone="warn">
          该优选池中有 {retireWarnCount} 条候选累计隔离次数已达阈值（≥3 次），系统建议评估后将其退役。
        </Notice>
      )}

      <ObjectContext type="edge_pool" objectKey={pool.id} compact />

      {batchProbeJobId && (
        <JobLine
          id={batchProbeJobId}
          job={(actionJobs.data ?? []).find((j) => j.id === batchProbeJobId)}
          idle="正在等待批量实测状态…"
          detailDescription="逐个测试候选可达性与回源状态，并在结束后立即汇总评分。"
          onFinish={() => {
            void Promise.all([
              client.invalidateQueries({ queryKey: ["edge-pools"] }),
              client.invalidateQueries({ queryKey: ["edge-pool-candidates", pool.id] }),
              client.invalidateQueries({ queryKey: ["edge-scores", pool.id] }),
              client.invalidateQueries({ queryKey: ["nodes"] }),
              ...(probeNode ? [client.invalidateQueries({ queryKey: ["node-edge-candidates", probeNode.id] })] : []),
            ]);
            onReload();
          }}
        />
      )}

      <Tabs value={tab} onValueChange={(v) => setTab(String(v))}>
        <TabsList aria-label={`${pool.name} 管理标签`}>
          <TabsTab value="candidates">候选地址（{totalCandidatesCount}）</TabsTab>
          <TabsTab value="feeds">外部优选源</TabsTab>
        </TabsList>

        <TabsPanel value="candidates" className="stack">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Segmented
              aria-label="按候选状态筛选"
              size="sm"
              value={stateFilter}
              onValueChange={(v) => {
                setStateFilter(v as "all" | EdgeCandidateState);
                setPage(0);
              }}
              options={[
                ["all", `全部 ${totalCandidatesCount}`],
                ["active", `启用 ${counts.active}`],
                ["shadow", `灰度 ${counts.shadow}`],
                ["proposed", `待验证 ${counts.proposed}`],
                ["quarantined", `隔离 ${counts.quarantined}`],
                ["retired", `退役 ${counts.retired}`],
              ]}
            />
            <div className="flex flex-wrap items-center gap-3">
              {filteredTotal > pageSize && (
                <div className="flex items-center gap-2 text-fine text-[var(--weir-ink-3)] tabular-nums">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={page === 0 || candidatesQ.isFetching}
                    onClick={() => setPage((p) => Math.max(0, p - 1))}
                  >
                    上一页
                  </Button>
                  <span>
                    第 {page + 1} / {Math.max(1, Math.ceil(filteredTotal / pageSize))} 页（共 {filteredTotal} 条）
                  </span>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={(page + 1) * pageSize >= filteredTotal || candidatesQ.isFetching}
                    onClick={() => setPage((p) => p + 1)}
                  >
                    下一页
                  </Button>
                </div>
              )}
              {nodes.length > 1 && probeNode && (
                <div className="flex items-center gap-2">
                  <small className="text-[var(--weir-ink-3)]">实测节点：</small>
                  <div className="w-[181px] max-w-full">
                    <Select value={String(probeNode.id)} onValueChange={(v) => setSelectedNodeId(Number(v))}>
                      <SelectTrigger aria-label={`选择 ${pool.name} 实测节点`}>
                        <SelectValue>{maskSensitiveText(probeNode.name, masked)}</SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        {nodes.map((n) => (
                          <SelectItem key={n.id} value={String(n.id)} disabled={!n.enabled}>
                            {maskSensitiveText(n.name, masked)}{n.enabled ? "" : "（已停用）"}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                </div>
              )}
            </div>
          </div>

          {candidatesQ.isPending || candidatesQ.error ? (
            <State
              loading={candidatesQ.isPending}
              error={candidatesQ.error}
              onRetry={() => void candidatesQ.refetch()}
              skeleton={<SkeletonList rows={3} />}
            />
          ) : visibleCandidates.length === 0 ? (
            <State
              empty={totalCandidatesCount === 0 ? "当前优选池尚无候选地址" : "当前筛选状态下没有候选地址"}
              detail={totalCandidatesCount === 0 ? "点击右上角「添加候选」录入公网 IP 或域名。" : undefined}
            />
          ) : (
            <InsetRows className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] px-[var(--weir-space-3)]">
              {visibleCandidates.map((cand) => {
                const st = getCandidateStateMeta(cand.state);
                const nextStates = allowedCandidateTransitions[cand.state] ?? [];
                const displayLabel = formatEdgeCandidateLabel(cand, masked);
                const nodeCand = nodeCandidateByCode.get(cand.code);
                const liveProbe = probeNode ? liveProbes[`${probeNode.id}:${cand.code}`] : undefined;
                const probeStatus = liveProbe?.status ?? nodeCand?.probe_status ?? null;
                const probeLatency = liveProbe?.tcp?.latency_ms ?? nodeCand?.probe_latency_ms;
                const probeTone: "ok" | "bad" | "neutral" =
                  probeStatus === "passed" ? "ok" : probeStatus === "failed" ? "bad" : "neutral";
                const probeLabel =
                  probeStatus === "passed"
                    ? typeof probeLatency === "number" && Number.isFinite(probeLatency)
                      ? `实测通过 ${Math.round(probeLatency)} ms`
                      : "实测通过"
                    : probeStatus === "failed"
                      ? "实测失败"
                      : "实测未知";
                const probeWhy = summarizeProbeWhy(liveProbe?.why || nodeCand?.probe_why);
                const reasonText = cand.state_reason ? formatEdgeStateReason(cand.state_reason) : "";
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
                          {(probeNode || probeStatus !== null) && (
                            <Badge variant="status" tone={probeTone} className="tabular-nums">
                              <StatusLamp
                                size="sm"
                                tone={isBusy(`probe:${cand.code}`) ? "active" : probeTone === "neutral" ? "unknown" : probeTone}
                              />
                              {isBusy(`probe:${cand.code}`) ? "实测中" : probeLabel}
                            </Badge>
                          )}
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
                          <span className="font-[family-name:var(--weir-mono)]">{formatEdgeCandidateAddr(cand, masked)}</span>
                          <Badge variant="tag">{cand.port && cand.port > 0 ? `端口 ${cand.port}` : "跟随节点"}</Badge>
                          <span className="tabular-nums">优先级 {cand.priority}</span>
                          <span>来源：{formatEdgeSource(cand.source)}</span>
                          {cand.quarantine_count > 0 && <span className="tabular-nums">累计隔离 {cand.quarantine_count} 次</span>}
                          {reasonText && <span className="truncate max-w-[261px]" title={reasonText}>原因：{reasonText}</span>}
                          {cand.last_seen_at && <span className="tabular-nums">最近同步：{date(cand.last_seen_at)}</span>}
                          {cand.last_state_at && <span className="tabular-nums">状态更新：{date(cand.last_state_at)}</span>}
                        </div>
                        {probeWhy.short && (
                          <small
                            className={
                              "block truncate text-fine " +
                              (probeStatus === "failed" ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-ink-3)]")
                            }
                            title={maskSensitiveText(probeWhy.full, masked)}
                          >
                            实测详情：{maskSensitiveText(probeWhy.short, masked)}
                          </small>
                        )}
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
                            title={`经节点「${maskSensitiveText(probeNode.name, masked)}」单条实测该候选`}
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

        <TabsPanel value="feeds" className="stack">
          <EdgeFeedsTabPanel poolId={pool.id} poolName={pool.name} masked={masked} onPoolChanged={onReload} />
        </TabsPanel>
      </Tabs>

      <Collapsible
        variant="card"
        open={scoresOpen}
        onOpenChange={setScoresOpen}
        title={
          <span className="inline-flex flex-wrap items-center gap-2">
            <span className="font-medium">网络分区评分</span>
            <small className="font-normal text-[var(--weir-ink-3)]">按候选与网络地区对比质量，展开后加载</small>
          </span>
        }
      >
        {scoresOpen && (
          <div className="pt-2">
            <EdgePoolScoreMatrix pool={pool} nodes={nodes} masked={masked} />
          </div>
        )}
      </Collapsible>

      {importOpen && (
        <EdgeCandidateImportDialog
          poolId={pool.id}
          poolName={pool.name}
          masked={masked}
          close={() => setImportOpen(false)}
          imported={() => {
            void Promise.all([
              client.invalidateQueries({ queryKey: ["edge-pools"] }),
              client.invalidateQueries({ queryKey: ["edge-pool-candidates", pool.id] }),
              client.invalidateQueries({ queryKey: ["nodes"] }),
            ]);
            onReload();
          }}
        />
      )}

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
      const res = (await api(`/admin/edge-pools/${pool.id}/scores${suffix}`)) as {
        scores?: EdgeScoreRow[] | null;
        candidates?: EdgeScoreCandidate[] | null;
      };
      return { scores: res.scores ?? [], candidates: res.candidates ?? [] };
    },
  });

  const rows = scoresQ.data?.scores ?? [];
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

  const candidates = scoresQ.data?.candidates ?? [];

  if (nodes.length === 0) {
    return (
      <State
        empty="该优选池尚未关联任何节点"
        detail="在支持 Cloudflare 优选的节点中选用此优选池并产生访问记录后，这里会按候选和网络地区展示评分。"
      />
    );
  }

  return (
    <div className="stack min-w-0">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="flex flex-wrap items-end gap-3">
          <div className="w-[221px] max-w-full">
            <Field label="观测节点">
              <Select value={effectiveNodeId} onValueChange={(v) => setFilterNodeId(String(v))}>
                <SelectTrigger aria-label={`选择 ${pool.name} 评分矩阵节点`}>
                  <SelectValue>
                    {(() => {
                      const selectedName = nodes.find((n) => String(n.id) === effectiveNodeId)?.name;
                      return selectedName ? maskSensitiveText(selectedName, masked) : "请选择节点";
                    })()}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {nodes.map((n) => (
                    <SelectItem key={n.id} value={String(n.id)}>
                      {maskSensitiveText(n.name, masked)}{n.enabled ? "" : "（已停用）"}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>
          <div className="w-[221px] max-w-full">
            <Field label="按网络分区筛选（可选）">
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
        某个网络分区的独立用户数不足时，会自动参考上一级分区评分；少于 3 位独立用户标为「私有」，仅供本地自愈，不输入 AI 优化。缺失指标显示「未知」。
      </small>

      {scoresQ.isPending || scoresQ.error ? (
        <State loading={scoresQ.isPending} error={scoresQ.error} onRetry={() => void scoresQ.refetch()} skeleton={<SkeletonList rows={3} />} />
      ) : candidates.length === 0 || buckets.length === 0 ? (
        <State empty="暂无网络评分数据" detail="等待客户端产生真实访问并完成汇总后会显示在这里；此前各项指标保持「未知」。" />
      ) : (
        <div className="min-w-0 max-w-full overflow-hidden rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)]">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="sticky left-0 z-10 border-r border-[var(--weir-line-soft)] bg-[var(--weir-panel)] whitespace-nowrap">
                  候选入口
                </TableHead>
                {buckets.map((b) => (
                  <TableHead key={b} className="min-w-[161px] font-[family-name:var(--weir-mono)] whitespace-nowrap">
                    {b}
                  </TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>
              {candidates.map((cand) => {
                const st = getCandidateStateMeta(cand.state);
                return (
                  <TableRow key={cand.code}>
                    <TableCell className="sticky left-0 z-10 border-r border-[var(--weir-line-soft)] bg-[var(--weir-panel)] whitespace-nowrap">
                      <div className="stack-tight">
                        <div className="flex items-center gap-1.5">
                          <strong className="text-meta text-[var(--weir-ink)]">{formatEdgeCandidateLabel(cand, masked)}</strong>
                          <Badge variant="soft" tone={st.tone}>{st.label}</Badge>
                        </div>
                        <small className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                          {formatEdgeCandidateAddr(cand, masked)}
                        </small>
                      </div>
                    </TableCell>
                    {buckets.map((bucket) => {
                      const cell = cellMap.get(`${cand.code}::${bucket}`);
                      if (!cell) {
                        return (
                          <TableCell key={bucket} className="min-w-[161px] whitespace-nowrap align-top">
                            <Badge variant="soft" tone="neutral">未知</Badge>
                          </TableCell>
                        );
                      }
                      const rolledUp = Boolean(cell.source_bucket_id && cell.source_bucket_id !== cell.bucket_id);
                      const hasGoodput = typeof cell.goodput_p50_bps === "number" && Number.isFinite(cell.goodput_p50_bps) && cell.goodput_p50_bps > 0;
                      const hasLocalGoodput =
                        typeof cell.local_probe_goodput_bps === "number" &&
                        Number.isFinite(cell.local_probe_goodput_bps) &&
                        cell.local_probe_goodput_bps > 0;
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
                        <TableCell key={bucket} className="min-w-[161px] whitespace-nowrap align-top tabular-nums">
                          <div className="stack-tight">
                            <div className="flex items-center gap-1.5">
                              <Badge variant="soft" tone={scoreTone}>
                                {formatComposite(cell.composite_score)}
                              </Badge>
                              {cell.k_anon_ready === false && (
                                <Badge
                                  variant="soft"
                                  tone="info"
                                  title="少于 3 位独立用户，仅供本地自愈参考，不输入 AI 优化"
                                >
                                  私有
                                </Badge>
                              )}
                              {cell.origin_check_ok === false && (
                                <Badge variant="soft" tone="bad" title="回源校验未通过">
                                  回源异常
                                </Badge>
                              )}
                              {rolledUp && (
                                <Badge variant="tag" title={`样本不足，上卷继承自 ${cell.source_bucket_id}`}>
                                  ↑ {cell.source_bucket_id}
                                </Badge>
                              )}
                            </div>
                            <small className="block font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-2)]">
                              可达 {formatRatioPct(cell.reachability)} · 错率 {formatRatioPct(cell.err_rate)} · 低速 {formatRatioPct(cell.low_goodput_ratio)}
                            </small>
                            <small className="block font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                              P50 {hasGoodput ? formatByteRate(cell.goodput_p50_bps) : "未知"} · {formatCount(cell.traffic_conns, "连接")} · {formatCount(cell.distinct_users, "用户")}
                            </small>
                            <small className="block font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                              探活 {formatRatioPct(cell.local_probe_ok_rate)} / {hasLocalGoodput ? formatByteRate(cell.local_probe_goodput_bps) : "未知"} · 回源 {formatOriginCheck(cell.origin_check_ok)}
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
  onCreated,
}: {
  initial: EdgePool | null;
  close: () => void;
  reload: () => void;
  onCreated?: (created: EdgePool) => void;
}) {
  const client = useQueryClient();
  const basePolicy = initial ? poolPolicyOf(initial) : DEFAULT_EDGE_POOL_POLICY;
  const [name, setName] = useState(initial?.name ?? "");
  const [topK, setTopK] = useState(String(basePolicy.top_k));
  const [exploreRatio, setExploreRatio] = useState(String(basePolicy.explore_ratio_pct));
  const [minUsers, setMinUsers] = useState(String(basePolicy.min_users));
  const [minGoodputKiB, setMinGoodputKiB] = useState(
    basePolicy.min_goodput_bps > 0 ? String(Math.round(basePolicy.min_goodput_bps / 1024)) : "0",
  );
  const [autoPromote, setAutoPromote] = useState(basePolicy.auto_promote);
  const [autoQuarantine, setAutoQuarantine] = useState(basePolicy.auto_quarantine);
  const [autoAdoptProbed, setAutoAdoptProbed] = useState(basePolicy.auto_adopt_probed ?? false);
  const [localErrors, setLocalErrors] = useState<Record<string, string>>({});

  const guard = useFormGuard(
    { name, topK, exploreRatio, minUsers, minGoodputKiB, autoPromote, autoQuarantine, autoAdoptProbed },
    close,
  );

  useConsoleContext({
    dialog: { title: initial ? "编辑优选池策略" : "新建 CF 优选池" },
    object: initial ? { type: "edge_pool", id: initial.id, name: initial.name } : undefined,
    form: [
      field("name", "优选池名称", name),
      field("top_k", "Top-K 下发数量", topK),
      field("explore_ratio_pct", "探索比例（%）", exploreRatio),
      field("min_users", "最小独立用户数", minUsers),
      field("min_goodput_bps", "最低吞吐门限（KiB/s）", minGoodputKiB),
    ],
  });

  const save = useFormAction(
    async () => {
      const errs: Record<string, string> = {};
      const parsedTopK = Number(topK);
      const parsedExplore = Number(exploreRatio);
      const parsedMinUsers = Number(minUsers);
      const parsedMinGoodputKiB = minGoodputKiB.trim() === "" ? 0 : Number(minGoodputKiB);
      if (!name.trim()) errs.name = "请填写优选池名称";
      if (!Number.isInteger(parsedTopK) || parsedTopK < 1 || parsedTopK > 20) errs.top_k = "Top-K 须为 1–20 的整数";
      if (!Number.isInteger(parsedExplore) || parsedExplore < 0 || parsedExplore > 50) errs.explore_ratio_pct = "探索比例须为 0–50 的整数";
      if (!Number.isInteger(parsedMinUsers) || parsedMinUsers < 1 || parsedMinUsers > 100) {
        errs.min_users = "最小独立用户数须为 1–100 的整数";
      }
      if (!Number.isInteger(parsedMinGoodputKiB) || parsedMinGoodputKiB < 0) {
        errs.min_goodput_bps = "最低吞吐门限须为非负整数（KiB/s，0 表示关闭）";
      }
      setLocalErrors(errs);
      if (Object.keys(errs).length > 0) {
        throw new Error(Object.values(errs)[0]);
      }
      const payload = {
        name: name.trim(),
        ...(initial ? { revision: initial.revision, position: initial.position } : {}),
        top_k: parsedTopK,
        explore_ratio_pct: parsedExplore,
        min_users: parsedMinUsers,
        min_goodput_bps: parsedMinGoodputKiB * 1024,
        auto_promote: autoPromote,
        auto_quarantine: autoQuarantine,
        auto_adopt_probed: autoAdoptProbed,
      };
      return (initial
        ? api(`/admin/edge-pools/${initial.id}`, "PATCH", payload)
        : api("/admin/edge-pools", "POST", payload)) as Promise<EdgePool>;
    },
    {
      ok: initial ? "优选池策略已保存" : "CF 优选池已创建",
      fields: {
        edge_pool_name_required: "name",
        invalid_pool_name: "name",
        invalid_name: "name",
        edge_invalid_top_k: "top_k",
        edge_invalid_explore_ratio: "explore_ratio_pct",
        edge_invalid_min_users: "min_users",
        edge_invalid_min_goodput_bps: "min_goodput_bps",
      },
      onSuccess: async (created) => {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["edge-pools"] }),
          client.invalidateQueries({ queryKey: ["nodes"] }),
        ]);
        guard.commit();
        if (!initial && created?.id) onCreated?.(created);
        close();
      },
    },
  );

  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && void guard.close()}>
      <DialogContent size="lg">
        <DialogTitle>{initial ? `编辑优选池策略 · ${initial.name}` : "新建 CF 优选池"}</DialogTitle>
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
            <Field label="单桶下发 Top-K" name="top_k" required hint="1–20，默认 3；每个网络桶按综合评分取前 K 条启用候选">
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
            <Field label="灰度探索比例（%）" name="explore_ratio_pct" required hint="0–50，默认 10%；向订阅按比例注入灰度候选采样">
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
            <Field
              label="最小独立用户数"
              name="min_users"
              required
              hint="1–100，默认 3；设为 1 开启单用户私有自愈，AI 优化仍要求至少 3 位独立用户"
            >
              <Input
                type="number"
                min={1}
                max={100}
                value={minUsers}
                onChange={(e) => {
                  setMinUsers(e.target.value);
                  setLocalErrors((prev) => ({ ...prev, min_users: "" }));
                }}
              />
            </Field>
            <Field
              label="最低吞吐门限（KiB/s）"
              name="min_goodput_bps"
              hint="0 表示关闭；常用建议 128 或 256 KiB/s，低于此吞吐的样本计入低吞吐占比"
            >
              <Input
                type="number"
                min={0}
                step={1}
                placeholder="0（关闭），建议 128 或 256"
                value={minGoodputKiB}
                onChange={(e) => {
                  setMinGoodputKiB(e.target.value);
                  setLocalErrors((prev) => ({ ...prev, min_goodput_bps: "" }));
                }}
              />
            </Field>
          </FormGrid>
          <SwitchGroup>
            <SwitchField
              placement="end"
              label="自动晋升健康灰度候选（灰度 → 启用）"
              description="当灰度候选在足够独立用户与活跃小时下达到可达率与低错率阈值时自动转为启用。"
              checked={autoPromote}
              onCheckedChange={setAutoPromote}
            />
            <SwitchField
              placement="end"
              label="自动隔离劣化启用候选（启用 → 已隔离）"
              description="当启用候选出现显著不可达、高错率或低吞吐且关联节点仍有可用兜底路径时自动隔离。"
              checked={autoQuarantine}
              onCheckedChange={setAutoQuarantine}
            />
            <SwitchField
              placement="end"
              label="探活通过自动转灰度（待验证 → 灰度）"
              description="当待验证候选的本地探测通过或回源检测正常时，自动转入灰度池（上限 max(2×Top-K, 6)），绝不跨级直接启用。"
              checked={autoAdoptProbed}
              onCheckedChange={setAutoAdoptProbed}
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
  const { masked } = usePrivacy();
  const [addr, setAddr] = useState(initial?.addr ?? "");
  const [port, setPort] = useState(initial?.port && initial.port > 0 ? String(initial.port) : "");
  const [label, setLabel] = useState(
    initial
      ? initial.label === initial.addr || initial.label === formatEdgeCandidateAddr(initial, false)
        ? ""
        : initial.label
      : "",
  );
  const [coloHint, setColoHint] = useState(initial?.colo_hint ?? "");
  const [priority, setPriority] = useState(String(initial?.priority ?? 0));
  const [state, setState] = useState<EdgeCandidateState>(initial?.state ?? "shadow");

  const splitAddr = splitEdgeAddrAndPort(addr);
  const portText = port.trim();
  const explicitPortNum = portText === "" ? null : Number(portText);
  const portFieldError =
    portText !== "" && (!/^\d+$/.test(portText) || !Number.isInteger(explicitPortNum) || explicitPortNum! < 0 || explicitPortNum! > 65535)
      ? "端口须为 0（跟随节点）或 1 至 65535 之间的整数"
      : splitAddr.port !== null && explicitPortNum !== null && splitAddr.port !== explicitPortNum
        ? "独立端口与地址内的 :端口 不一致，请只保留一处或保持一致"
        : "";
  const addrError = addr.trim() ? validateEdgeAddr(addr) : "";
  const guard = useFormGuard({ addr, port, label, coloHint, priority, state }, close);

  useConsoleContext({
    dialog: { title: initial ? "编辑优选候选" : "添加优选候选" },
    object: { type: "edge_pool", id: pool.id, name: pool.name },
    form: [
      field("addr", "候选地址", addr),
      field("port", "候选端口（可选）", port),
      field("label", "展示标签（可选）", label),
      field("colo_hint", "机房提示（可选）", coloHint),
      field("priority", "优先级", priority),
    ],
  });

  const save = useFormAction(
    () => {
      const err = validateEdgeAddr(addr);
      if (err) throw new Error(err);
      if (portFieldError) throw new Error(portFieldError);
      const parsedPort = explicitPortNum !== null && explicitPortNum > 0 ? explicitPortNum : (splitAddr.port ?? 0);
      const normalized = splitAddr.addr;
      const parsedPriority = Number(priority) || 0;
      if (initial) {
        return api(`/admin/edge-pools/${pool.id}/candidates/${initial.code}`, "PATCH", {
          revision: pool.revision,
          addr: normalized,
          port: parsedPort,
          label: label.trim(),
          colo_hint: coloHint.trim(),
          priority: Math.trunc(parsedPriority),
        }) as Promise<EdgeCandidateDTO>;
      }
      return api(`/admin/edge-pools/${pool.id}/candidates`, "POST", {
        revision: pool.revision,
        addr: normalized,
        port: parsedPort,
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
        invalid_edge_candidate_port: "port",
        invalid_edge_candidate_code: "addr",
        duplicate_edge_candidate_code: "addr",
        invalid_candidate_state: "state",
      },
      onSuccess: async () => {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["edge-pools"] }),
          client.invalidateQueries({ queryKey: ["edge-pool-candidates", pool.id] }),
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
        <DialogTitle>{initial ? `编辑候选 · ${formatEdgeCandidateLabel(initial, masked)}` : `向「${pool.name}」添加候选`}</DialogTitle>
        <DialogDescription>
          填写公网 IPv4 / IPv6 或域名，支持 <code>ip:port</code> 写法；使用 443 端口时需在 Cloudflare 设置同步 Origin Rules。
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
          <FormGrid>
            <Field label="候选地址（IP / 域名）" name="addr" required customError={addrError || undefined}>
              <Input
                required
                autoComplete="off"
                className="font-[family-name:var(--weir-mono)]"
                placeholder="例如 104.16.123.96 或 104.16.123.96:443"
                value={addr}
                onChange={(e) => setAddr(e.target.value)}
              />
            </Field>
            <Field label="候选端口（可选）" name="port" customError={portFieldError || undefined} hint="留空或填 0 表示跟随节点端口；若用 443 需启用 Origin Rules。">
              <Input
                type="number"
                min={0}
                max={65535}
                placeholder="0（跟随节点），如 443 / 2053 / 8443"
                value={port}
                onChange={(e) => setPort(e.target.value)}
              />
            </Field>
          </FormGrid>
          <FormGrid>
            <Field label="展示标签（可选）" name="label" hint="留空默认显示候选地址[:端口]">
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
                        {candidateStateMeta[st].label}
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
            <Button type="submit" disabled={!addr.trim() || !!addrError || !!portFieldError} busy={save.busy} busyText="正在保存…">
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
  onDeleted,
}: {
  pool: EdgePool;
  close: () => void;
  reload: () => void;
  onDeleted?: (deletedId: number) => void;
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
        onDeleted?.(pool.id);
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
            当前没有节点引用优选池「{pool.name}」（包含 {preview.data?.candidate_count ?? pool.candidate_count ?? 0} 条候选{(preview.data?.feed_count ?? 0) > 0 ? `及 ${preview.data!.feed_count} 个优选源` : ""}），确认后将一并删除且不可恢复。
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

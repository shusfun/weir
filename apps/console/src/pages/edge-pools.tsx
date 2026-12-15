// CF 优选入口池管理页（路由 /edge-pools）：维护全局可复用的优选 IP / 域名入口列表。
// 调整顺序、标签或启停时原样传回已有条目的 id，保持客户端订阅节点名称稳定不漂移；修改地址则省略 id 以分配新编号；删除前强制预览引用节点。
import { useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionGroup,
  Badge,
  Button,
  ChipLabel,
  Collapsible,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  Input,
  InsetGroup,
  InsetRow,
  InsetRows,
  MetricStrip,
  Notice,
  PageHeader,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SkeletonList,
  SortableList,
  StatusLamp,
  Switch,
  Textarea,
  useToast,
} from "@weir/ui";
import { FlaskConical, Plus, Trash2 } from "lucide-react";
import { api, ApiError } from "../api";
import { ConflictNotice, State } from "../components/feedback";
import { ObjectLink } from "../components/object-link";
import type { NodeEdgeEntry, NodeWithEdge } from "../components/node-test";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useFormGuard } from "../lib/dirty";
import { date } from "../lib/models";
import { formatHost, usePrivacy } from "../lib/privacy";
import { useQuery } from "../lib/query";

export const MAX_POOL_ENTRIES = 20;
export const MAX_NODE_ENABLED_ENTRIES = 8;

export interface EdgePoolEntry {
  id: string;
  addr: string;
  label: string;
  enabled: boolean;
}

export interface EdgePool {
  id: number;
  name: string;
  entries: EdgePoolEntry[];
  revision: number;
  position: number;
  node_count: number;
  created_at?: string;
  updated_at?: string;
}

export interface EdgePoolDeletePreview {
  pool_id: number;
  name: string;
  nodes: {
    id: number;
    name: string;
    gate_id: number;
    gate_name?: string;
    edge_mode?: string;
  }[];
}

interface PoolMutationResponse extends EdgePool {
  warnings?: string[];
}

interface DraftEntry {
  _key: string;
  id?: string;
  origAddr?: string;
  addr: string;
  label: string;
  enabled: boolean;
}

function isEntryAddrChanged(e: DraftEntry): boolean {
  return Boolean(e.id && e.origAddr !== undefined && normalizeEdgeAddr(e.addr) !== e.origAddr);
}

export function useEdgePools(enabled = true) {
  return useQuery({
    queryKey: ["edge-pools"],
    queryFn: async () => {
      const res = (await api("/admin/edge-pools")) as { items?: EdgePool[] | null } | null;
      return (res?.items ?? []) as EdgePool[];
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
  if (!value) return "请填写入口 IP 或域名";
  if (/^[a-zA-Z]+:\/\//.test(value) || value.includes("/")) {
    return "只填 IP 或域名本身，不要带协议或路径";
  }
  if (isValidIPv4(value)) return "";
  if (isValidIPv6(value)) return "";
  if (/:\d+$/.test(value)) {
    return "不要附带端口（端口统一在节点设置）";
  }
  if (isValidHostname(value)) return "";
  return "请输入有效的 IPv4、IPv6 或域名";
}

function parseBatchLines(text: string): {
  entries: { addr: string; label: string }[];
  errors: string[];
} {
  const entries: { addr: string; label: string }[] = [];
  const errors: string[] = [];
  const lines = text.split(/\r?\n/);
  lines.forEach((rawLine, idx) => {
    const line = rawLine.trim();
    if (!line || line.startsWith("#")) return;
    const hashPos = line.indexOf("#");
    const addrRaw = (hashPos >= 0 ? line.slice(0, hashPos) : line).trim();
    const label = (hashPos >= 0 ? line.slice(hashPos + 1) : "").trim();
    const err = validateEdgeAddr(addrRaw);
    if (err) {
      errors.push(`第 ${idx + 1} 行（${addrRaw || line}）：${err}`);
      return;
    }
    entries.push({ addr: normalizeEdgeAddr(addrRaw), label });
  });
  return { entries, errors };
}

const edgeModeText: Record<string, string> = {
  off: "未启用",
  edge: "仅 CF 优选",
  "edge+direct": "优选 + 直连",
};

function StandbyProbeSection({
  pool,
  standbyEntries,
  nodes,
  masked,
}: {
  pool: EdgePool;
  standbyEntries: EdgePoolEntry[];
  nodes: NodeWithEdge[];
  masked: boolean;
}) {
  const client = useQueryClient();
  const { run, isBusy } = useRowAction<string>({
    refetch: () => client.invalidateQueries({ queryKey: ["nodes"] }),
  });
  const eligibleNodes = nodes.filter((n) => n.enabled);
  const [selectedNodeId, setSelectedNodeId] = useState<number>(() => eligibleNodes[0]?.id ?? nodes[0]?.id ?? 0);
  const activeNode =
    eligibleNodes.find((n) => n.id === selectedNodeId) ??
    eligibleNodes[0] ??
    nodes.find((n) => n.id === selectedNodeId) ??
    nodes[0] ??
    null;

  const entryMap = new Map<string, NodeEdgeEntry>();
  for (const e of activeNode?.edge_entries ?? []) {
    entryMap.set(e.entry_id, e);
  }

  return (
    <Collapsible
      variant="section"
      title={`停用热备入口实测（${standbyEntries.length} 条）`}
      summary={
        activeNode
          ? `观测节点：${activeNode.name}${eligibleNodes.length > 1 ? `（共 ${eligibleNodes.length} 个启用节点）` : ""}`
          : "暂无关联的启用节点，实测状态未知"
      }
    >
      <div className="stack-tight">
        {nodes.length > 1 && activeNode && (
          <div className="flex flex-wrap items-center gap-2">
            <small className="text-[var(--weir-ink-3)]">选择用于实测与展示的关联节点：</small>
            <div className="w-[221px] max-w-full">
              <Select value={String(activeNode.id)} onValueChange={(v) => setSelectedNodeId(Number(v))}>
                <SelectTrigger aria-label={`选择优选池 ${pool.name} 的实测节点`}>
                  <SelectValue>{activeNode.name}</SelectValue>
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
        <InsetRows className="rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3">
          {standbyEntries.map((entry) => {
            const obs = entryMap.get(entry.id);
            const status = obs?.probe_status ?? "unknown";
            const latencyMs =
              status === "passed" && typeof obs?.probe_latency_ms === "number" && Number.isFinite(obs.probe_latency_ms)
                ? obs.probe_latency_ms
                : null;
            const tone: "ok" | "bad" | "neutral" = status === "passed" ? "ok" : status === "failed" ? "bad" : "neutral";
            const label = status === "passed" ? "通过" : status === "failed" ? "失败" : "未知";
            const actionKey = `probe:${pool.id}:${entry.id}`;
            const canProbe = Boolean(activeNode && activeNode.enabled);
            return (
              <InsetRow key={entry.id} className="flex flex-wrap items-center justify-between gap-2">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <strong className="text-meta">{entry.label || formatHost(entry.addr, masked)}</strong>
                    <Badge variant="soft" tone="neutral">
                      热备
                    </Badge>
                    <code className="text-fine text-[var(--weir-ink-3)]">{formatHost(entry.addr, masked)}</code>
                  </div>
                  <small className="block text-[var(--weir-ink-3)] tabular-nums">
                    {obs?.probe_at ? `最近实测：${date(obs.probe_at)}` : "尚未实测"}
                  </small>
                </div>
                <div className="flex shrink-0 flex-wrap items-center gap-2">
                  <span className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-2)] tabular-nums">
                    {latencyMs !== null ? `${Math.round(latencyMs)} ms` : "未知"}
                  </span>
                  <Badge variant="status" tone={tone}>
                    <StatusLamp size="sm" tone={isBusy(actionKey) ? "active" : tone === "neutral" ? "unknown" : tone} />
                    {isBusy(actionKey) ? "实测中" : label}
                  </Badge>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={!canProbe || isBusy()}
                    busy={isBusy(actionKey)}
                    busyText="实测中"
                    title={canProbe ? `通过节点「${activeNode!.name}」单条实测热备入口` : "请先在启用节点关联此优选池后再触发实测"}
                    onClick={() => {
                      if (!activeNode) return;
                      void run(
                        actionKey,
                        (track) =>
                          api(
                            `/admin/nodes/${activeNode.id}/test`,
                            "POST",
                            { gate_id: 0, edge_entry_id: entry.id },
                            track,
                          ),
                        `热备入口「${entry.label || entry.addr}」实测完成`,
                        { fail: "热备入口实测失败" },
                      );
                    }}
                  >
                    <FlaskConical />
                    单条实测
                  </Button>
                </div>
              </InsetRow>
            );
          })}
        </InsetRows>
      </div>
    </Collapsible>
  );
}

export function EdgePoolsPage() {
  const { masked } = usePrivacy();
  const pools = useEdgePools(true);
  const nodesQ = useQuery({
    queryKey: ["nodes"],
    queryFn: async () => ((await api("/admin/nodes")) as { items?: NodeWithEdge[] }).items ?? [],
  });
  const [editing, setEditing] = useState<EdgePool | "new" | null>(null);
  const [deleting, setDeleting] = useState<EdgePool | null>(null);

  const items = pools.data ?? [];
  const allNodes = nodesQ.data ?? [];
  const totalEnabled = items.reduce(
    (sum, p) => sum + (p.entries ?? []).filter((e) => e.enabled).length,
    0,
  );
  const totalStandby = items.reduce(
    (sum, p) => sum + (p.entries ?? []).filter((e) => !e.enabled).length,
    0,
  );
  const totalNodes = items.reduce((sum, p) => sum + (p.node_count ?? 0), 0);

  useConsoleContext({
    page: "CF 优选入口池",
    list: {
      total: pools.isSuccess ? items.length : undefined,
      items: items.slice(0, 20).map((p) => ({ type: "edge_pool", id: p.id, name: p.name })),
    },
  });

  return (
    <div className="stack">
      <PageHeader
        size="data"
        title="CF 优选入口池"
        description="集中维护 Cloudflare 优选 IP 或域名入口列表；单池最多 20 条，单个节点最多实际启用前 8 条。调整池中条目后自动同步至关联节点订阅。"
        actions={
          <Button onClick={() => setEditing("new")}>
            <Plus />
            新建优选池
          </Button>
        }
      />

      <MetricStrip
        items={[
          { label: "优选入口池", value: pools.isSuccess ? items.length : null },
          { label: "已启用入口", value: pools.isSuccess ? totalEnabled : null },
          { label: "停用热备入口", value: pools.isSuccess ? totalStandby : null },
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
              empty="还没有 CF 优选入口池"
              detail="新建一个入口池并填入优选 IP 或域名后，即可在兼容节点（VLESS/VMess/Trojan + WS/XHTTP/gRPC + TLS）中开启 CDN 优选接入。"
            />
            <div className="flex justify-center">
              <Button variant="outline" onClick={() => setEditing("new")}>
                <Plus />
                新建优选池
              </Button>
            </div>
          </div>
        </InsetGroup>
      ) : (
        <InsetGroup
          title="全部入口池"
          description="排序与启停变更将保留既有条目 ID，避免客户端更新订阅后节点列表重复或漂移。"
        >
          <InsetRows as="ul">
            {items.map((pool) => {
              const entries = pool.entries ?? [];
              const enabledEntries = entries.filter((e) => e.enabled);
              const standbyEntries = entries.filter((e) => !e.enabled);
              const poolNodes = allNodes.filter((n) => n.edge_pool_id === pool.id);
              const overNodeLimit = enabledEntries.length > MAX_NODE_ENABLED_ENTRIES;
              return (
                <InsetRow
                  as="li"
                  key={pool.id}
                  data-object={`edge_pool:${pool.id}`}
                  className="stack gap-[var(--weir-gap-9)]"
                >
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0 flex-1 stack-tight">
                      <div className="flex flex-wrap items-center gap-2">
                        <strong className="text-body font-semibold text-[var(--weir-ink)]">{pool.name}</strong>
                        <Badge variant="tag" className="tabular-nums">
                          v{pool.revision}
                        </Badge>
                        <Badge variant="soft" tone={overNodeLimit ? "warn" : enabledEntries.length > 0 ? "ok" : "neutral"} className="tabular-nums">
                          启用 {enabledEntries.length} / {entries.length} 条
                        </Badge>
                        {standbyEntries.length > 0 && (
                          <Badge variant="soft" tone="neutral" className="tabular-nums">
                            热备 {standbyEntries.length} 条
                          </Badge>
                        )}
                        <Badge variant="soft" tone={pool.node_count > 0 ? "info" : "neutral"} className="tabular-nums">
                          关联 {pool.node_count} 个节点
                        </Badge>
                      </div>
                      <small className="text-[var(--weir-ink-3)]">
                        {overNodeLimit
                          ? `已启用超过单节点 ${MAX_NODE_ENABLED_ENTRIES} 条上限，下发节点时仅取排序靠前的前 ${MAX_NODE_ENABLED_ENTRIES} 条。`
                          : pool.updated_at
                            ? `最近更新：${date(pool.updated_at)}`
                            : "更新时间未知"}
                      </small>
                    </div>
                    <ActionGroup wrap={false}>
                      <Button size="sm" variant="outline" onClick={() => setEditing(pool)}>
                        编辑
                      </Button>
                      <Button size="sm" variant="destructive" onClick={() => setDeleting(pool)}>
                        删除
                      </Button>
                    </ActionGroup>
                  </div>

                  {entries.length > 0 && (
                    <div className="flex flex-wrap items-center gap-1.5">
                      {entries.slice(0, 4).map((entry) => (
                        <ChipLabel
                          key={entry.id}
                          tone={entry.enabled ? "ok" : "off"}
                          meta={<span className="font-[family-name:var(--weir-mono)]">{formatHost(entry.addr, masked)}</span>}
                        >
                          {entry.label || formatHost(entry.addr, masked)}
                        </ChipLabel>
                      ))}
                      {entries.length > 4 && (
                        <small className="px-1 text-[var(--weir-ink-3)] tabular-nums">
                          其余 {entries.length - 4} 条
                        </small>
                      )}
                    </div>
                  )}

                  {standbyEntries.length > 0 && (
                    <StandbyProbeSection
                      pool={pool}
                      standbyEntries={standbyEntries}
                      nodes={poolNodes}
                      masked={masked}
                    />
                  )}
                </InsetRow>
              );
            })}
          </InsetRows>
        </InsetGroup>
      )}

      {editing && (
        <EdgePoolEditorDialog
          initial={editing === "new" ? null : editing}
          close={() => setEditing(null)}
          reload={() => void pools.refetch()}
        />
      )}

      {deleting && (
        <EdgePoolDeleteDialog
          pool={deleting}
          close={() => setDeleting(null)}
          reload={() => void pools.refetch()}
        />
      )}
    </div>
  );
}

function EdgePoolEditorDialog({
  initial,
  close,
  reload,
}: {
  initial: EdgePool | null;
  close: () => void;
  reload: () => void;
}) {
  const client = useQueryClient();
  const toast = useToast();
  const seq = useRef(0);
  const nextKey = () => `new:${++seq.current}`;

  const [name, setName] = useState(initial?.name ?? "");
  const [entries, setEntries] = useState<DraftEntry[]>(() =>
    initial && (initial.entries ?? []).length > 0
      ? initial.entries.map((e) => ({
          _key: `id:${e.id}`,
          id: e.id,
          origAddr: normalizeEdgeAddr(e.addr),
          addr: e.addr,
          label: e.label,
          enabled: e.enabled,
        }))
      : [{ _key: "new:init", addr: "", label: "", enabled: true }],
  );
  const [batchText, setBatchText] = useState("");
  const [batchFeedback, setBatchFeedback] = useState<{ tone: "ok" | "bad"; text: string } | null>(null);

  const normalizedSnap = entries.map((e) => ({
    id: e.id ?? "",
    addr: e.addr,
    label: e.label,
    enabled: e.enabled,
  }));
  const guard = useFormGuard({ name, entries: normalizedSnap }, close);

  useConsoleContext({
    dialog: { title: initial ? "编辑 CF 优选入口池" : "新建 CF 优选入口池" },
    object: initial ? { type: "edge_pool", id: initial.id, name: initial.name } : undefined,
    form: [
      field("name", "入口池名称", name),
      field("entry_count", "入口数量", `${entries.length} 条`),
    ],
  });

  const entryErrors = useMemo(() => entries.map((e) => validateEdgeAddr(e.addr)), [entries]);
  const hasEntryError = entryErrors.some(Boolean);
  const overPoolLimit = entries.length > MAX_POOL_ENTRIES;
  const enabledCount = entries.filter((e) => e.enabled).length;
  const overNodeLimit = enabledCount > MAX_NODE_ENABLED_ENTRIES;

  const save = useFormAction(
    () => {
      const payload = {
        name: name.trim(),
        ...(initial && typeof initial.position === "number" ? { position: initial.position } : {}),
        entries: entries.map((e) => {
          const keepId = Boolean(e.id) && !isEntryAddrChanged(e);
          return {
            ...(keepId ? { id: e.id } : {}),
            addr: normalizeEdgeAddr(e.addr),
            label: e.label.trim(),
            enabled: e.enabled,
          };
        }),
      };
      return (initial
        ? api(`/admin/edge-pools/${initial.id}`, "PATCH", payload)
        : api("/admin/edge-pools", "POST", payload)) as Promise<PoolMutationResponse>;
    },
    {
      ok: initial ? "优选入口池已保存" : "优选入口池已创建",
      fields: {
        invalid_pool_name: "name",
        invalid_name: "name",
      },
      onSuccess: async (res) => {
        if (res?.warnings?.length) {
          toast("保存完成，部分入口提醒", {
            description: res.warnings.join("；"),
            tone: "warn",
          });
        }
        await Promise.all([
          client.invalidateQueries({ queryKey: ["edge-pools"] }),
          client.invalidateQueries({ queryKey: ["nodes"] }),
        ]);
        guard.commit();
        close();
      },
    },
  );

  const parsedBatch = useMemo(() => parseBatchLines(batchText), [batchText]);

  const handleBatchImport = () => {
    setBatchFeedback(null);
    if (!batchText.trim()) {
      setBatchFeedback({ tone: "bad", text: "请先输入至少一行要导入的优选 IP 或域名。" });
      return;
    }
    if (parsedBatch.errors.length > 0) {
      setBatchFeedback({ tone: "bad", text: parsedBatch.errors.slice(0, 4).join("；") });
      return;
    }
    if (parsedBatch.entries.length === 0) {
      setBatchFeedback({ tone: "bad", text: "未识别出有效的优选地址行。" });
      return;
    }
    // 如果当前只有一条初始空白占位行，导入时自动替换掉空白占位，避免无意义空行占名额。
    const base =
      entries.length === 1 && !entries[0].id && !entries[0].addr.trim() && !entries[0].label.trim()
        ? []
        : entries;
    if (base.length + parsedBatch.entries.length > MAX_POOL_ENTRIES) {
      setBatchFeedback({
        tone: "bad",
        text: `导入后将达到 ${base.length + parsedBatch.entries.length} 条，超过单池最多 ${MAX_POOL_ENTRIES} 条的上限。`,
      });
      return;
    }
    const appended: DraftEntry[] = parsedBatch.entries.map((item) => ({
      _key: nextKey(),
      addr: item.addr,
      label: item.label,
      enabled: true,
    }));
    setEntries([...base, ...appended]);
    setBatchText("");
    setBatchFeedback({ tone: "ok", text: `已追加 ${appended.length} 条优选入口，记得核对顺序后保存。` });
  };

  const addEmptyEntry = () => {
    if (entries.length >= MAX_POOL_ENTRIES) return;
    setEntries((prev) => [...prev, { _key: nextKey(), addr: "", label: "", enabled: true }]);
  };

  const updateEntry = (key: string, patch: Partial<DraftEntry>) => {
    setEntries((prev) => prev.map((e) => (e._key === key ? { ...e, ...patch } : e)));
  };

  const removeEntry = (key: string) => {
    setEntries((prev) => prev.filter((e) => e._key !== key));
  };

  const submitBlocked =
    save.busy ||
    !name.trim() ||
    entries.length === 0 ||
    hasEntryError ||
    overPoolLimit;

  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && void guard.close()}>
      <DialogContent size="xl">
        <DialogTitle>{initial ? `编辑优选入口池 · ${initial.name}` : "新建 CF 优选入口池"}</DialogTitle>
        <DialogDescription>
          支持拖拽或上下移动调整入口优先级；调整顺序、标签或启停时会保留条目 ID，修改入口地址将分配新 ID 并重新统计速率。
        </DialogDescription>

        <Form
          busy={save.busy}
          errors={save.errors}
          onSubmit={() => {
            if (!submitBlocked) void save.submit();
          }}
        >
          <ConflictNotice
            error={save.raw}
            onReload={() => {
              reload();
              close();
            }}
          />

          <Notice tone="info">
            配额约束：每个优选池最多 <strong>{MAX_POOL_ENTRIES}</strong> 条入口，单个节点最多实际启用前{" "}
            <strong>{MAX_NODE_ENABLED_ENTRIES}</strong> 条已开启的入口。
          </Notice>

          <Field label="入口池名称" name="name" required>
            <Input
              required
              maxLength={100}
              placeholder="例如 电信优选 / 移动高防入口"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>

          <Collapsible
            variant="section"
            title="批量导入"
            summary={`每行「IP/域名 # 标签」，还可加 ${Math.max(0, MAX_POOL_ENTRIES - entries.length)} 条`}
          >
            <div className="stack">
              <Field
                label="批量文本"
                hint="示例：104.16.123.96 # 圣何塞电信 · 或 2606:4700::1 # IPv6 备用；支持 # 注释行。"
              >
                <Textarea
                  rows={4}
                  className="font-[family-name:var(--weir-mono)] text-meta"
                  placeholder={"104.16.123.96 # 香港移动优选\ncf.example.com # 自选 CNAME 域名"}
                  value={batchText}
                  onChange={(e) => {
                    setBatchText(e.target.value);
                    setBatchFeedback(null);
                  }}
                />
              </Field>
              <ActionGroup>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={entries.length >= MAX_POOL_ENTRIES}
                  onClick={handleBatchImport}
                >
                  追加到入口列表
                </Button>
              </ActionGroup>
              {batchFeedback && <Notice tone={batchFeedback.tone}>{batchFeedback.text}</Notice>}
            </div>
          </Collapsible>

          {overNodeLimit && (
            <Notice tone="warn">
              当前开启了 {enabledCount} 条入口，超过单节点 {MAX_NODE_ENABLED_ENTRIES} 条上限；超出第 {MAX_NODE_ENABLED_ENTRIES} 条的启用品在生成节点订阅时会被截断。
            </Notice>
          )}
          {overPoolLimit && (
            <Notice tone="bad">
              当前共 {entries.length} 条入口，已超过单池最多 {MAX_POOL_ENTRIES} 条限制，请移除多余条目后保存。
            </Notice>
          )}

          <div className="stack-tight">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <strong className="text-body">
                入口条目（<span className="tabular-nums">{entries.length}</span> / {MAX_POOL_ENTRIES}）
              </strong>
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={entries.length >= MAX_POOL_ENTRIES}
                onClick={addEmptyEntry}
              >
                <Plus />
                添加一条
              </Button>
            </div>

            {entries.length === 0 ? (
              <State empty="至少保留 1 条入口" detail="可点右上角「添加一条」或使用上方批量导入。" />
            ) : (
              <SortableList
                items={entries}
                getId={(item) => item._key}
                label="CF 优选入口顺序"
                itemLabel={(item, idx) => item.label || item.addr || `第 ${idx + 1} 条入口`}
                onReorder={(next) => setEntries(next)}
                renderItem={(item, ctx) => {
                  const err = entryErrors[ctx.index];
                  return (
                    <div className="grid min-w-0 gap-2 py-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="w-6 shrink-0 font-[family-name:var(--weir-mono)] text-meta text-[var(--weir-ink-3)] tabular-nums">
                          {ctx.index + 1}.
                        </span>
                        <div className="min-w-[181px] flex-[2]">
                          <Input
                            aria-label={`第 ${ctx.index + 1} 条入口地址`}
                            className="font-[family-name:var(--weir-mono)]"
                            placeholder="优选 IP 或域名（不带端口）"
                            value={item.addr}
                            aria-invalid={err ? true : undefined}
                            onChange={(e) => updateEntry(item._key, { addr: e.target.value })}
                          />
                        </div>
                        <div className="min-w-[141px] flex-1">
                          <Input
                            aria-label={`第 ${ctx.index + 1} 条入口标签`}
                            maxLength={60}
                            placeholder="展示标签（可选）"
                            value={item.label}
                            onChange={(e) => updateEntry(item._key, { label: e.target.value })}
                          />
                        </div>
                        <div className="flex shrink-0 items-center gap-2">
                          <Switch
                            size="sm"
                            aria-label={`启用第 ${ctx.index + 1} 条入口`}
                            checked={item.enabled}
                            onCheckedChange={(enabled) => updateEntry(item._key, { enabled })}
                          />
                          {ctx.reorder}
                          <Button
                            type="button"
                            size="icon-sm"
                            variant="ghost"
                            aria-label={`删除第 ${ctx.index + 1} 条入口`}
                            title="删除该条入口"
                            disabled={entries.length <= 1}
                            onClick={() => removeEntry(item._key)}
                          >
                            <Trash2 />
                          </Button>
                        </div>
                      </div>
                      {err ? (
                        <small role="alert" className="pl-8 text-meta text-[var(--weir-bad-ink)]">
                          {err}
                        </small>
                      ) : isEntryAddrChanged(item) ? (
                        <small className="pl-8 text-meta text-[var(--weir-warn-ink)]">
                          地址已修改，保存后将分配新入口 ID 并从零重新统计速率与凭据。
                        </small>
                      ) : null}
                    </div>
                  );
                }}
              />
            )}
          </div>

          <DialogFooter error={save.error}>
            <Button type="button" variant="ghost" disabled={save.busy} onClick={() => void guard.close()}>
              取消
            </Button>
            <Button type="submit" disabled={submitBlocked} busy={save.busy} busyText="正在保存…">
              {initial ? "保存入口池" : "创建入口池"}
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

  const referencingNodes = preview.data?.nodes ?? [];
  const blockedByRefs = preview.isSuccess && referencingNodes.length > 0;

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
        <DialogDescription>删除前检查是否仍有节点引用该入口池，避免用户订阅失效。</DialogDescription>

        {preview.isPending || preview.error ? (
          <State loading={preview.isPending} error={preview.error} onRetry={() => void preview.refetch()} />
        ) : blockedByRefs ? (
          <div className="stack">
            <Notice tone="bad">
              仍有 {referencingNodes.length} 个节点正在使用该入口池，无法删除。请先前往下列节点切换或关闭 CDN 优选接入后再删：
            </Notice>
            <InsetRows className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] px-[var(--weir-space-4)]">
              {referencingNodes.map((n) => (
                <InsetRow key={n.id} className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0">
                    <ObjectLink to={{ type: "node", id: n.id, name: n.name }} />
                    <small className="block text-[var(--weir-ink-3)]">
                      {n.gate_name || `VPS #${n.gate_id}`}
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
            当前没有节点引用优选池「{pool.name}」（包含 {pool.entries?.length ?? 0} 条入口），确认后可安全删除且不可恢复。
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

// 服务端出站路由：按单台 VPS 展示或按 VPS 分组展示全部（供「VPS 与节点 → 服务端分流」与 VPS 详情共用）。
// 后端路由优先级：用户链式 0 > 本表 1000 + 序号 > 节点默认出口 1,000,000。
import { useEffect, useMemo, useState } from "react";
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
  LaneMap,
  Notice,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SortableList,
  SwitchField,
  SwitchGroup,
  Textarea,
  useConfirm,
  useMotionTier,
} from "@weir/ui";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { api, ApiError, clause, isConflict } from "../api";
import { useQuery } from "../lib/query";
import { bytes } from "../lib/models";
import { isScoutGate, type GateRole } from "../lib/models";
import { isGateOnline } from "../lib/lines-view";
import type { Gate, NodeItem, UserItem } from "../lib/core";
import { buildServerRouteLanes, sortServerRoutes } from "../lib/distribution-view";
import { exitChoices, exitTitle, useExitCatalog } from "../lib/exits";
import { useFormAction, useRowAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import { ObjectLink, dataObject } from "./object-link";
import { State } from "./feedback";
import { ExitSummary } from "./node-summary";

export interface RouteItem {
  id: number;
  gate_id: number;
  exit_id: number;
  exit_name?: string;
  domain: string;
  ip: string;
  priority: number;
  enabled: boolean;
  node_id?: number | null;
  user_id?: number | null;
  usage?: {
    bytes: number | null;
    observed_at: string | null;
    coverage: string;
    reason: string;
  };
}

type GateWithRole = Gate & { role?: GateRole };

export function GateServerRoutes({
  gateId,
  defaultExpanded,
}: {
  gateId?: number;
  defaultExpanded?: boolean;
}) {
  const gatesQ = useQuery({
    queryKey: ["gates"],
    enabled: gateId === undefined,
    queryFn: async () => (await api("/admin/gates")).items as GateWithRole[],
  });
  const nodesQ = useQuery({
    queryKey: ["nodes"],
    queryFn: async () => (await api("/admin/nodes")).items as NodeItem[],
  });
  const usersQ = useQuery({
    queryKey: ["users"],
    queryFn: async () => (await api("/admin/users")).items as UserItem[],
  });

  const [selectedGateFilter, setSelectedGateFilter] = useState<string>("all");

  const activeGates = useMemo(
    () => (gatesQ.data ?? []).filter((g) => g.status === "active" && !isScoutGate(g)),
    [gatesQ.data],
  );

  if (gateId !== undefined) {
    return (
      <GateServerRoutesSection
        gateId={gateId}
        defaultExpanded={defaultExpanded}
        nodes={nodesQ.data ?? []}
        users={usersQ.data ?? []}
      />
    );
  }

  if (gatesQ.isPending || gatesQ.error) {
    return <State loading={gatesQ.isPending} error={gatesQ.error} onRetry={() => void gatesQ.refetch()} />;
  }

  if (activeGates.length === 0) {
    return (
      <State
        empty="还没有可配置服务端分流的 VPS"
        detail="添加并启用普通 VPS 后，可在此按 VPS 管理域名或 IP 的服务端强制出口规则。"
      />
    );
  }

  const shownGates =
    selectedGateFilter === "all"
      ? activeGates
      : activeGates.filter((g) => String(g.id) === selectedGateFilter);

  return (
    <div className="stack">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <Select value={selectedGateFilter} onValueChange={(v) => setSelectedGateFilter(String(v))}>
            <SelectTrigger aria-label="按 VPS 筛选分流规则" className="min-w-[161px]">
              <SelectValue>
                {selectedGateFilter === "all"
                  ? `全部 VPS（${activeGates.length}）`
                  : (activeGates.find((g) => String(g.id) === selectedGateFilter)?.name ?? "全部 VPS")}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部 VPS（{activeGates.length}）</SelectItem>
              {activeGates.map((g) => (
                <SelectItem key={g.id} value={String(g.id)}>
                  {g.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {selectedGateFilter !== "all" && (
            <Button size="sm" variant="ghost" onClick={() => setSelectedGateFilter("all")}>
              显示全部
            </Button>
          )}
        </div>
        <span className="text-meta text-[var(--weir-ink-3)]">
          优先级：用户链式 0 &gt; 服务端分流 1000 + 序号 &gt; 节点默认出口 1,000,000
        </span>
      </div>

      {shownGates.map((gate) => (
        <GateServerRoutesSection
          key={gate.id}
          gateId={gate.id}
          gateName={gate.name}
          gateOnline={isGateOnline(gate)}
          showGateTitle
          nodes={nodesQ.data ?? []}
          users={usersQ.data ?? []}
        />
      ))}
    </div>
  );
}

function GateServerRoutesSection({
  gateId,
  gateName,
  gateOnline,
  showGateTitle = false,
  defaultExpanded,
  nodes,
  users,
}: {
  gateId: number;
  gateName?: string;
  gateOnline?: boolean;
  showGateTitle?: boolean;
  defaultExpanded?: boolean;
  nodes: NodeItem[];
  users: UserItem[];
}) {
  const catalog = useExitCatalog(true, gateId);
  const exits = catalog.data?.items.filter((exit) => exit.owner_user_id == null && (exit.gate_id == null || exit.gate_id === gateId)) ?? [];
  const base = `/admin/gates/${gateId}/routes`;
  const client = useQueryClient();
  const tier = useMotionTier();
  const q = useQuery({
    queryKey: ["routes", gateId],
    queryFn: async () => {
      const res = (await api(base)) as { items: RouteItem[]; revision?: number };
      return {
        items: sortServerRoutes(res.items ?? []),
        revision: typeof res.revision === "number" ? res.revision : null,
      };
    },
  });
  const [edit, setEdit] = useState<RouteItem | "new" | null>(null);
  const [ordered, setOrdered] = useState<RouteItem[] | null>(null);
  const [reorderBusy, setReorderBusy] = useState(false);
  const [reorderNotice, setReorderNotice] = useState<{ tone: "warn" | "bad"; text: string } | null>(null);
  const [selectedLaneId, setSelectedLaneId] = useState<string | null>(null);
  const confirm = useConfirm();
  const action = useRowAction<number>({
    refetch: () => q.refetch(),
    invalidate: [["exits"], ["topology"]],
  });

  useEffect(() => {
    setOrdered(null);
  }, [q.data?.revision]);

  const gateNodes = useMemo(() => nodes.filter((n) => n.gate_id === gateId), [nodes, gateId]);
  const nodeById = useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);
  const userById = useMemo(() => new Map(users.map((u) => [u.id, u])), [users]);
  const serverRoutes = q.data?.items ?? [];
  const displayedRoutes = ordered ?? serverRoutes;

  const getExitLabel = (r: RouteItem) => {
    const routeExitName = r.exit_name?.trim();
    if (routeExitName) return routeExitName;
    const matchedExit = exits.find((e) => e.id === r.exit_id);
    if (matchedExit?.label?.trim()) return matchedExit.label.trim();
    if (matchedExit) return exitTitle(matchedExit);
    return `出口 #${r.exit_id}`;
  };
  const lanes = useMemo(
    () => buildServerRouteLanes(displayedRoutes, getExitLabel),
    [displayedRoutes, exits],
  );

  const handleSelectLane = (id: string) => {
    setSelectedLaneId((prev) => (prev === id ? null : id));
    const el = document.querySelector<HTMLElement>(`[data-object="${CSS.escape(`route:${id}`)}"]`);
    if (el) {
      el.scrollIntoView({ block: "center", behavior: tier === "lite" ? "auto" : "smooth" });
      el.classList.add("weir-flash");
      window.setTimeout(() => el.classList.remove("weir-flash"), 2200);
    }
  };

  const handleReorder = async (next: RouteItem[], from: number, to: number) => {
    if (from === to || reorderBusy) return;
    const revision = q.data?.revision;
    if (typeof revision !== "number") {
      setReorderNotice({ tone: "bad", text: "缺少配置版本号，已取消排序；请刷新列表后重试。" });
      void q.refetch();
      return;
    }
    setOrdered(next);
    setReorderBusy(true);
    setReorderNotice(null);
    try {
      const res = (await api(`${base}/order`, "PUT", {
        revision,
        ids: next.map((r) => r.id),
      })) as { revision: number; ids: number[] };
      const updatedItems = next.map((r, i) => ({ ...r, priority: (i + 1) * 10 }));
      client.setQueryData(["routes", gateId], { items: updatedItems, revision: res.revision });
      setOrdered(null);
      void client.invalidateQueries({ queryKey: ["exits"] });
      void client.invalidateQueries({ queryKey: ["topology"] });
      void q.refetch();
    } catch (error) {
      setOrdered(null);
      if (error instanceof ApiError && (error.code === "revision_conflict" || isConflict(error))) {
        setReorderNotice({
          tone: "warn",
          text: "服务端分流规则已被其他操作更新（版本冲突），已自动刷新最新列表，请确认后重新拖动排序。",
        });
        void q.refetch();
      } else {
        setReorderNotice({ tone: "bad", text: clause(error) });
      }
    } finally {
      setReorderBusy(false);
    }
  };

  const title = showGateTitle && gateName ? (
    <span className="inline-flex flex-wrap items-center gap-2">
      <ObjectLink to={{ type: "gate", id: gateId, name: gateName }} />
      {gateOnline === false && <Badge variant="soft" tone="warn">离线</Badge>}
      <span className="text-meta font-normal text-[var(--weir-ink-3)]">{serverRoutes.length} 条规则</span>
    </span>
  ) : (
    "服务端出站路由"
  );

  return (
    <InsetGroup
      data-expanded={defaultExpanded ? "1" : undefined}
      title={title}
      description={
        showGateTitle
          ? "仅在直接分享裸节点链接、或需要在服务端封堵黑洞目标时使用。"
          : "仅在直接分享裸节点链接、或需要在服务端封堵黑洞目标时使用。优先级：#0 用户链式优先 > 本表 1000 + 序号 > 各节点默认出口。"
      }
      actions={
        <Button size="sm" variant="outline" disabled={reorderBusy} onClick={() => setEdit("new")}>
          <Plus />
          添加规则
        </Button>
      }
    >
      {reorderNotice && (
        <Notice tone={reorderNotice.tone}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>{reorderNotice.text}</span>
            <Button size="xs" variant="ghost" onClick={() => setReorderNotice(null)}>知道了</Button>
          </div>
        </Notice>
      )}
      {!q.data ? (
        <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <div className="stack">
          <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-gap-17)] py-[var(--weir-gap-13)]">
            <div className="mb-[var(--weir-gap-9)] flex flex-wrap items-center justify-between gap-2">
              <span className="text-fine font-medium text-[var(--weir-ink-2)]">分流轨道总览</span>
              <span className="text-fine text-[var(--weir-ink-3)]">
                {lanes.length > 0 ? `启用 ${lanes.length} 条规则 · 点击轨道定位到对应行` : "尚未启用服务端分流规则"}
              </span>
            </div>
            <LaneMap
              label={`${gateName ?? `VPS #${gateId}`} 服务端分流轨道`}
              lanes={lanes}
              empty="还没有启用的服务端分流规则，流量按各节点默认出口转发。"
              selectedId={selectedLaneId}
              onSelect={handleSelectLane}
            />
          </div>

          <div
            data-slot="server-routes-top"
            className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-b border-[var(--weir-line-soft)] pb-3 text-meta text-[var(--weir-ink-2)]"
          >
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <span className="font-mono text-fine tabular-nums text-[var(--weir-ink-3)]">#0</span>
              <strong className="text-body text-[var(--weir-ink)]">用户链式优先</strong>
              <span className="text-fine text-[var(--weir-ink-3)]">命中用户自建链式线路时直接按链式出口转发</span>
            </div>
            <Badge variant="soft" tone="neutral">只读优先</Badge>
          </div>

          {!displayedRoutes.length ? (
            <State empty="还没有服务端路由规则" />
          ) : (
            <SortableList
              label={`${gateName ?? `VPS #${gateId}`} 服务端路由规则（按编译优先级排序）`}
              items={displayedRoutes}
              getId={(r) => r.id}
              disabled={reorderBusy || q.data.revision === null}
              onReorder={(next, from, to) => void handleReorder(next, from, to)}
              itemLabel={(r) => `#${1000 + r.priority} ${[r.domain, r.ip].filter(Boolean).join(" · ") || `规则 #${r.id}`}`}
              className="gap-0 divide-y divide-[var(--weir-line-soft)]"
              itemClassName="items-start py-3 first:pt-0 last:pb-0"
              renderItem={(r, { reorder }) => {
                const exitLabel = getExitLabel(r);
                const scopedNode = r.node_id ? nodeById.get(r.node_id) : undefined;
                const scopedUser = r.user_id ? userById.get(r.user_id) : undefined;
                return (
                  <div
                    {...dataObject({ type: "route", id: r.id })}
                    data-disabled={!r.enabled || undefined}
                    className={`flex min-w-0 flex-wrap items-center justify-between gap-3${r.enabled ? "" : " opacity-60"}`}
                  >
                    <div className="min-w-0 space-y-1 break-words">
                      <div className="flex flex-wrap items-center gap-2">
                        <span
                          className="font-mono text-meta tabular-nums text-[var(--weir-ink-3)]"
                          title={`原始优先级 ${r.priority}，编译后优先级 ${1000 + r.priority}`}
                        >
                          #{1000 + r.priority}
                        </span>
                        <strong className="font-mono text-body">{[r.domain, r.ip].filter(Boolean).join(" · ")}</strong>
                        <Badge variant="soft" tone={r.enabled ? "info" : "neutral"}>
                          ⇢{" "}
                          <ObjectLink
                            to={{ type: "exit", id: r.exit_id, name: exitLabel }}
                            className="text-inherit"
                          />
                          {!r.enabled && " · 停用"}
                        </Badge>
                        {r.node_id ? (
                          <Badge variant="soft" tone="neutral">
                            仅节点{" "}
                            <ObjectLink
                              to={{ type: "node", id: r.node_id, name: scopedNode?.name ?? `#${r.node_id}` }}
                              className="text-inherit"
                            />
                          </Badge>
                        ) : null}
                        {r.user_id ? (
                          <Badge variant="soft" tone="neutral">
                            仅用户{" "}
                            <ObjectLink
                              to={{
                                type: "user",
                                id: r.user_id,
                                name: scopedUser ? (scopedUser.name || scopedUser.email) : `#${r.user_id}`,
                              }}
                              className="text-inherit"
                            />
                          </Badge>
                        ) : null}
                      </div>
                      <small className="block text-[var(--weir-ink-3)]" title={r.usage?.reason}>
                        序号 {r.priority} · 近 30 天 {r.usage?.bytes == null ? "用量未知" : bytes(r.usage.bytes)} ·{" "}
                        {r.usage?.coverage === "native" ? "原生计数" : r.usage?.coverage === "partial" ? "部分覆盖" : "尚无观测"}
                        {r.usage?.observed_at && ` · ${new Date(r.usage.observed_at).toLocaleString()}`}
                      </small>
                    </div>
                    <ActionGroup wrap={false}>
                      {displayedRoutes.length > 1 && reorder}
                      <Button size="sm" variant="outline" disabled={reorderBusy} onClick={() => setEdit(r)}>
                        <Pencil />
                        编辑
                      </Button>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        disabled={reorderBusy}
                        title={`删除规则 #${1000 + r.priority}`}
                        aria-label={`删除规则 #${1000 + r.priority}`}
                        onClick={async () => {
                          if (await confirm({ title: "删除服务端路由规则？", tone: "danger", confirmText: "删除" })) {
                            void action.run(r.id, () => api(`${base}/${r.id}`, "DELETE"), "已删除");
                          }
                        }}
                      >
                        <Trash2 />
                      </Button>
                    </ActionGroup>
                  </div>
                );
              }}
            />
          )}

          <div
            data-slot="server-routes-fallback"
            className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-t border-[var(--weir-line-soft)] pt-3 text-meta text-[var(--weir-ink-2)]"
          >
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <span className="font-mono text-fine tabular-nums text-[var(--weir-ink-3)]">兜底</span>
              <span>各节点默认出口</span>
            </div>
            <Badge variant="soft" tone="neutral">只读兜底</Badge>
          </div>
        </div>
      )}
      {edit && (
        <RouteEditor
          value={edit}
          base={base}
          gateId={gateId}
          gateNodes={gateNodes}
          users={users}
          close={() => setEdit(null)}
          saved={() => {
            setEdit(null);
            void q.refetch();
          }}
        />
      )}
    </InsetGroup>
  );
}

function RouteEditor({
  value,
  base,
  gateId,
  gateNodes,
  users,
  close,
  saved,
}: {
  value: RouteItem | "new";
  base: string;
  gateId: number;
  gateNodes: NodeItem[];
  users: UserItem[];
  close: () => void;
  saved: () => void;
}) {
  const catalog = useExitCatalog(true);
  const exits = exitChoices(catalog.data?.items ?? [], gateId, null);
  const old = value === "new" ? undefined : value;
  const [v, setV] = useState({
    exit_id: old?.exit_id ?? 0,
    domain: old?.domain ?? "",
    ip: old?.ip ?? "",
    priority: old?.priority ?? 0,
    enabled: old?.enabled ?? true,
    node_id: old?.node_id ?? null as number | null,
    user_id: old?.user_id ?? null as number | null,
  });

  const priorityError =
    !Number.isFinite(v.priority) || v.priority < 0 || v.priority > 100000
      ? "优先级须为 0–100000 的整数"
      : "";

  const save = useFormAction(
    () =>
      api(old ? `${base}/${old.id}` : base, old ? "PATCH" : "POST", {
        exit_id: v.exit_id,
        domain: v.domain,
        ip: v.ip,
        priority: Math.trunc(v.priority),
        enabled: v.enabled,
        node_id: v.node_id ?? null,
        user_id: v.user_id ?? null,
      }),
    {
      fields: {
        exit_not_allowed: "exit_id",
        invalid_route_match: "domain",
        invalid_priority: "priority",
        unknown_node: "node_id",
        unknown_user: "user_id",
      },
      invalidate: [["exits"], ["routes", gateId], ["topology"]],
      onSuccess: saved,
    },
  );
  useConsoleContext({ dialog: { title: "服务端路由规则" } });

  const selectedNode = v.node_id ? gateNodes.find((n) => n.id === v.node_id) : undefined;
  const selectedUser = v.user_id ? users.find((u) => u.id === v.user_id) : undefined;

  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && close()}>
      <DialogContent size="md">
        <DialogTitle>{old ? "编辑服务端路由规则" : "添加服务端路由规则"}</DialogTitle>
        <DialogDescription>
          域名或 IP 至少填一项（每行一条）；整个节点的默认出口请在节点详情「出口」标签中设置。
        </DialogDescription>
        <Form
          busy={save.busy}
          errors={save.errors}
          onSubmit={() => {
            if (!priorityError) void save.submit();
          }}
        >
          <div className="grid min-w-0 gap-x-[var(--weir-space-3)] gap-y-[var(--weir-gap-9)] sm:grid-cols-[minmax(0,1fr)_131px]">
            <Field label="目标出口" name="exit_id" required>
              <Select required value={v.exit_id ? String(v.exit_id) : ""} onValueChange={(id) => setV({ ...v, exit_id: Number(id) })}>
                <SelectTrigger>
                  <SelectValue>
                    {exits.find((e) => e.id === v.exit_id) ? <ExitSummary exit={exits.find((e) => e.id === v.exit_id)!} /> : "请选择"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {exits.map((e) => (
                    <SelectItem key={e.id} value={String(e.id)}>
                      <ExitSummary exit={e} />
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="优先级" name="priority" hint="越小越优先（1000+N）" customError={priorityError}>
              <Input
                type="number"
                min={0}
                max={100000}
                value={Number.isFinite(v.priority) ? v.priority : ""}
                onChange={(e) => {
                  const raw = e.target.value;
                  setV({ ...v, priority: raw === "" ? NaN : Number(raw) });
                }}
              />
            </Field>
          </div>

          <FormGrid>
            <Field label="限定节点（可选）" name="node_id" hint="不选则对此 VPS 全部节点生效">
              <Select
                value={v.node_id ? String(v.node_id) : "__all"}
                onValueChange={(val) => setV({ ...v, node_id: val === "__all" ? null : Number(val) })}
              >
                <SelectTrigger>
                  <SelectValue>
                    {v.node_id
                      ? (selectedNode ? selectedNode.name : `节点 #${v.node_id}`)
                      : "此 VPS 全部节点"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="__all">此 VPS 全部节点</SelectItem>
                  {gateNodes.map((n) => (
                    <SelectItem key={n.id} value={String(n.id)}>
                      {n.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="限定用户（可选）" name="user_id" hint="不选则对全部用户生效">
              <Select
                value={v.user_id ? String(v.user_id) : "__all"}
                onValueChange={(val) => setV({ ...v, user_id: val === "__all" ? null : Number(val) })}
              >
                <SelectTrigger>
                  <SelectValue>
                    {v.user_id
                      ? (selectedUser ? (selectedUser.name || selectedUser.email) : `用户 #${v.user_id}`)
                      : "全部用户"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="__all">全部用户</SelectItem>
                  {users.map((u) => (
                    <SelectItem key={u.id} value={String(u.id)}>
                      {u.name ? `${u.name}（${u.email}）` : u.email}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </FormGrid>

          {!catalog.data ? (
            <State loading={catalog.isPending} error={catalog.error} onRetry={() => void catalog.refetch()} />
          ) : (
            !exits.length && <State empty="没有可选的出口" detail="请先在「落地代理」页添加并启用出口。" />
          )}

          <FormGrid>
            <Field
              label="匹配域名"
              name="domain"
              hint="例如 openai.com"
              customError={!v.domain.trim() && !v.ip.trim() ? "域名或 IP 至少填一项" : ""}
            >
              <Textarea rows={4} mono value={v.domain} onChange={(e) => setV({ ...v, domain: e.target.value })} />
            </Field>
            <Field label="匹配 IP / CIDR" name="ip" hint="例如 1.1.1.0/24">
              <Textarea rows={4} mono value={v.ip} onChange={(e) => setV({ ...v, ip: e.target.value })} />
            </Field>
          </FormGrid>
          <SwitchGroup>
            <SwitchField
              placement="end"
              label="启用此规则"
              checked={v.enabled}
              onCheckedChange={(enabled) => setV({ ...v, enabled })}
            />
          </SwitchGroup>
          <DialogFooter error={save.error}>
            <Button type="button" variant="ghost" onClick={close}>
              取消
            </Button>
            <Button type="submit" busy={save.busy} disabled={!!priorityError}>
              保存
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

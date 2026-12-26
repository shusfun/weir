import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import {
  ActionGroup,
  Badge,
  Button,
  InsetGroup,
  InsetRow,
  InsetRows,
  Notice,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  TextLink,
  useConfirm,
} from "@weir/ui";
import { api } from "../api";
import { useLiveRefetch, useQuery } from "../lib/query";
import { useRowAction } from "../lib/action";
import { proxyURL } from "../lib/proxy-targets";
import type { Gate } from "../lib/core";
import { State } from "./feedback";
import { ObjectLink } from "./object-link";
import { useConsoleContext } from "../lib/console-context";
import { guideRequest } from "../lib/guide-events";

export interface PendingExit {
  id: string;
  revision: number;
  kind: string;
  user_id?: number;
  status: string;
  reason: string;
  trace_id: string;
  at?: string;
  gate_id: number;
  node_id: number;
  exit_id: number;
}

const labels: Record<string, string> = {
  waiting: "等待验证",
  failed: "验证失败",
  stale: "配置已变化",
  applied: "已应用",
  discarded: "已放弃",
};
const kinds: Record<string, string> = {
  "node.create": "新建节点",
  "node.update": "节点出口",
  "chain.create": "新建链式代理",
  "chain.update": "链式代理出口",
  "exit.save": "出口",
  "type.exit": "类型出口",
};

function usePendingExitList(base: string, all: boolean) {
  const url = proxyURL(base, "/pending-exits");
  const pendingInterval = useLiveRefetch(5000, 60_000);
  return useQuery({
    queryKey: ["pending-exits", base, all],
    queryFn: async () =>
      (await api(url + (all ? (url.includes("?") ? "&" : "?") + "all=true" : ""))).items as PendingExit[],
    refetchInterval: pendingInterval,
  });
}

// 完整的出口验证任务列表：仅挂在「落地代理」页，默认只看本人任务，按 VPS 筛选，不默认混入其他用户任务。
export function PendingExits({
  base = "/me",
  candidate,
  all = false,
  gateId,
  nodeId,
  gates,
  onGateChange,
  showScopeToggle = false,
}: {
  base?: string;
  candidate?: string;
  all?: boolean;
  gateId?: number;
  nodeId?: number;
  gates?: Gate[];
  onGateChange?: (id: number | null) => void;
  showScopeToggle?: boolean;
}) {
  const [scope, setScope] = useState<"self" | "all">(all ? "all" : "self");
  const effectiveAll = showScopeToggle ? scope === "all" : all;
  const list = usePendingExitList(base, effectiveAll);
  const action = useRowAction<string>({
    refetch: () => list.refetch(),
    invalidate: [["nodes"], ["chains"], ["exits"], ["proxy"], ["gates"]],
  });
  const confirm = useConfirm();

  const rawActive = (list.data ?? []).filter(
    (p) => (candidate ? p.id === candidate : !["applied", "discarded"].includes(p.status)) && (!nodeId || p.node_id === nodeId),
  );
  const items = rawActive.filter((p) => !gateId || p.gate_id === gateId);

  useEffect(() => {
    for (const p of list.data ?? []) {
      if (p.kind === "node.create" && p.status !== "waiting") {
        guideRequest(p.trace_id, "/admin/nodes", "POST", p.status === "applied" ? 200 : 409);
      }
    }
  }, [list.data]);

  useConsoleContext({
    notices: items.map((p) => `${kinds[p.kind] ?? "出口"}：${labels[p.status] ?? "未知"}，${p.reason}`),
  });

  if (list.data && !rawActive.length && !gateId && !(showScopeToggle && scope === "all")) {
    return null;
  }

  const gateName = (id: number) => gates?.find((g) => g.id === id)?.name || `VPS #${id}`;
  const hasFilters = Boolean(gates?.length) || showScopeToggle;

  return (
    <InsetGroup
      title="出口验证任务"
      description="验证通过后自动应用。等待期间保留原出口，新资源不会进入订阅。"
      actions={
        hasFilters ? (
          <div className="flex flex-wrap items-center gap-2">
            {showScopeToggle && (
              <Segmented
                aria-label="验证任务范围"
                size="sm"
                value={scope}
                onValueChange={(v) => setScope(v as "self" | "all")}
                options={[
                  ["self", "本人"],
                  ["all", "全部用户"],
                ]}
              />
            )}
            {gates && gates.length > 0 && onGateChange && (
              <Select
                value={gateId ? String(gateId) : "__all"}
                onValueChange={(v) => onGateChange(v === "__all" ? null : Number(v))}
              >
                <SelectTrigger aria-label="按 VPS 筛选验证任务" className="min-w-[141px]">
                  <SelectValue>{gateId ? gateName(gateId) : "全部 VPS"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="__all">全部 VPS</SelectItem>
                  {gates.map((g) => (
                    <SelectItem key={g.id} value={String(g.id)}>
                      {g.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </div>
        ) : undefined
      }
    >
      {list.isPending || list.error ? (
        <State loading={list.isPending} error={list.error} onRetry={() => void list.refetch()} />
      ) : items.length === 0 ? (
        <State empty={gateId ? "当前 VPS 暂无待验证任务" : "暂无待验证任务"} />
      ) : (
        <InsetRows>
          {items.map((p) => (
            <InsetRow key={p.id} className="flex flex-wrap items-center justify-between gap-3">
              <div className="min-w-0 flex-1 basis-[221px] space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <strong>{kinds[p.kind] ?? "出口"}</strong>
                  <Badge variant="soft" tone={p.status === "failed" ? "bad" : p.status === "stale" ? "warn" : "info"}>
                    {labels[p.status] ?? "未知"}
                  </Badge>
                  {p.gate_id > 0 && (
                    <ObjectLink to={{ type: "gate", id: p.gate_id, name: gateName(p.gate_id) }} />
                  )}
                  {effectiveAll && p.user_id ? (
                    <ObjectLink to={{ type: "user", id: p.user_id, name: `用户 #${p.user_id}` }} />
                  ) : null}
                  <code className="font-mono text-fine text-[var(--weir-ink-3)]" title={`任务 ${p.id}`}>
                    #{p.id.slice(0, 8)}
                  </code>
                </div>
                <div className="break-words text-meta text-[var(--weir-ink-2)]">{p.reason}</div>
              </div>
              {!["applied", "discarded"].includes(p.status) && (
                <ActionGroup wrap={false}>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={action.isBusy() || p.status === "stale" || p.status === "waiting"}
                    busy={action.isBusy(p.id)}
                    busyText="正在重试"
                    onClick={() =>
                      action.run(p.id, () =>
                        api(proxyURL(base, `/pending-exits/${p.id}/retry`), "POST", { revision: p.revision }),
                      )
                    }
                  >
                    重试
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={action.isBusy()}
                    onClick={async () => {
                      if (
                        await confirm({
                          title: "放弃候选出口？",
                          description: "当前生效配置保持不变。",
                          confirmText: "放弃",
                        })
                      ) {
                        await action.run(p.id, () =>
                          api(proxyURL(base, `/pending-exits/${p.id}`), "DELETE", { revision: p.revision }),
                        );
                      }
                    }}
                  >
                    放弃
                  </Button>
                </ActionGroup>
              )}
            </InsetRow>
          ))}
        </InsetRows>
      )}
    </InsetGroup>
  );
}

// 精简状态行：仅用于 VPS 详情、节点详情与建节点向导，展示本对象的待验证状态并跳转至「落地代理」页处理。
export function PendingExitStatusLine({
  base = "/me",
  gateId,
  nodeId,
  candidateId,
  onNavigate,
}: {
  base?: string;
  gateId?: number;
  nodeId?: number;
  candidateId?: string;
  onNavigate?: () => void;
}) {
  const list = usePendingExitList(base, false);

  useEffect(() => {
    for (const p of list.data ?? []) {
      if (p.kind === "node.create" && p.status !== "waiting") {
        guideRequest(p.trace_id, "/admin/nodes", "POST", p.status === "applied" ? 200 : 409);
      }
    }
  }, [list.data]);

  const matched = (list.data ?? []).filter((p) => {
    if (candidateId) return p.id === candidateId;
    if (["applied", "discarded"].includes(p.status)) return false;
    if (nodeId) return p.node_id === nodeId;
    if (gateId) return p.gate_id === gateId;
    return false;
  });

  if (candidateId && list.isPending) {
    return <Notice tone="info">正在读取验证任务状态…</Notice>;
  }
  if (!matched.length) return null;

  const first = matched[0];
  const hasFailed = matched.some((p) => p.status === "failed");
  const tone = hasFailed ? "bad" : matched.some((p) => p.status === "stale") ? "warn" : "info";
  const href = gateId ? `/proxies?gate=${gateId}` : first.gate_id ? `/proxies?gate=${first.gate_id}` : "/proxies";

  return (
    <Notice tone={tone}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="min-w-0 break-words">
          <strong>{kinds[first.kind] ?? "出口"} · {labels[first.status] ?? "未知"}</strong>
          {matched.length > 1 ? `（共 ${matched.length} 条）` : ""}
          {first.reason ? `：${first.reason}` : ""}
        </span>
        <TextLink render={<Link to={href} onClick={onNavigate} />} className="whitespace-nowrap">
          前往落地代理处理
        </TextLink>
      </div>
    </Notice>
  );
}

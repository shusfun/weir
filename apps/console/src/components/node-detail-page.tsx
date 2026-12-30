// 节点详情页（设计稿 BNodeDetail）：对象页头 + 右侧「最近实测」卡；标签页：链路三段（含 CF 优选池分段表）、授权与凭据、出口、端口与防火墙、用量、记录。
// 实测数据与速率样本缺失时统一写「未知」配中性标签；链路三段只写真实数据（用户数、入口 VPS、出口），读不到的写未知。
import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionGroup,
  Badge,
  Button,
  Card,
  CardContent,
  Checkbox,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Form,
  InsetGroup,
  InsetRow,
  InsetRows,
  Notice,
  ObjectHeader,
  Segmented,
  SkeletonList,
  StatusLamp,
  SwitchField,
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
  TextLink,
  useToast,
} from "@weir/ui";
import { FlaskConical, RefreshCw } from "lucide-react";
import { api, ApiError } from "../api";
import { useQuery } from "../lib/query";
import { describeResult, originOf } from "../lib/audit-view";
import { formatEdgeCandidateAddr, formatEdgeCandidateLabel, formatHost, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { useDryRunConfirm } from "./sub-impact";
import { ExitSummary } from "./node-summary";
import { pickExitProbe } from "../lib/exit-probe-pick";
import { ExitSelector } from "./exit-selector";
import { exitErrorFields, exitKindName, probeText } from "./chain-exit";
import { NodeAccess } from "./node-access";
import { NodeTestControl, nodeTestBlocked, useNodeEdgeCandidates, useNodeTest, type NodeWithEdge } from "./node-test";
import { ObjectContext } from "./object-context";
import { ObjectLink, dataObject } from "./object-link";
import { PendingExitStatusLine, type PendingExit } from "./pending-exits";
import { State } from "./feedback";
import { UsageRanking } from "./usage-ranking";
import { useFormAction } from "../lib/action";
import { filterRelayCandidateNodes } from "../lib/node-choices";
import { objectHref } from "../lib/objects";
import {
  isRelayNode,
  nodeStatus,
  protocolNames,
  type AuthorizedUsersResponse,
  type ExitSpec,
  type Gate,
  type NodeAuthUserResult,
  type NodeDeletePreviewResponse,
  type NodeItem,
  type NodeRelayRef,
  type NodeTestCheck,
  type Preset,
  type PutAuthorizedUsersResponse,
} from "../lib/core";
import { formatByteRate } from "../lib/format-rate";
import { formatEdgeDirectWarning, getCandidateStateMeta, summarizeProbeWhy } from "../lib/edge-meta";
import { isGateOnline } from "../lib/lines-view";
import { resolveNodeTestOutcome } from "../lib/node-test-outcome";
import { bytes, date, type EdgeCandidateState, type Items, type NodeEdgeCandidate } from "../lib/models";

const securityNames: Record<string, string> = { reality: "REALITY", tls: "TLS" };

const edgeModeNames: Record<string, string> = {
  edge: "仅 CF 优选",
  "edge+direct": "CF 优选 + 直连",
};

type NodeAuditRecord = {
  id: number;
  actor: number;
  action: string;
  action_label: string;
  actor_name: string;
  target: string;
  target_name: string;
  result: string;
  ip: string;
  created_at: string;
  trace_id?: string;
};

const auditResultTones: Record<string, "ok" | "bad" | "warn"> = {
  ok: "ok",
  denied: "bad",
  failed: "bad",
  queued: "warn",
};

function checkValue(c?: NodeTestCheck) {
  if (!c) return { value: "未知", unit: "" };
  if (c.status === "not_applicable") return { value: "不支持", unit: "" };
  if (c.status !== "passed") return { value: c.status === "failed" ? "失败" : "未知", unit: "" };
  return typeof c.latency_ms === "number" && Number.isFinite(c.latency_ms)
    ? { value: String(Math.round(c.latency_ms)), unit: "ms" }
    : { value: "通过", unit: "" };
}

function formatRatioPct(v: number | null | undefined): string {
  if (typeof v !== "number" || !Number.isFinite(v)) return "未知";
  return `${Math.round(v * 100)}%`;
}

function formatOriginCheck(v: boolean | null | undefined): string {
  if (v === true) return "正常";
  if (v === false) return "异常";
  return "未知";
}

// 右侧的实测卡：点阵光环 + 三个读数（全部数字等宽 tabular-nums 对齐）
type TestCardState = Pick<ReturnType<typeof useNodeTest>, "busy" | "directBusy" | "directError" | "error" | "result" | "job">;
function TestCard({ node, test }: { node: NodeItem; test?: TestCardState }) {
  const { masked } = usePrivacy();
  const t = test?.result ?? node.test;
  const edgeNode = node as NodeWithEdge;
  const tcp = checkValue(t?.tcp);
  const udp = t?.udp?.status === "passed" ? "通过" : t?.udp?.status === "not_applicable" ? "不支持" : t?.udp?.status === "failed" ? "失败" : "未知";
  const has24hRate = Boolean(node.rate?.minutes);
  const hasProbeBps = typeof edgeNode.probe_bps === "number" && Number.isFinite(edgeNode.probe_bps) && edgeNode.probe_bps > 0;
  const speedText = has24hRate ? formatByteRate(node.rate!.p90_bps) : hasProbeBps ? formatByteRate(edgeNode.probe_bps) : "未知";
  const speedLabel = has24hRate ? "24h 下载 P90" : hasProbeBps ? "单次实测速率" : "下载速率";
  const outcome = resolveNodeTestOutcome({ ...test, result: t, masked, maskText: maskSensitiveText });
  const dots = Array.from({ length: 5 }, (_, k) => Array.from({ length: 23 + k * 7 }, (_, i) => {
    const a = (i / (23 + k * 7)) * Math.PI * 2;
    return { x: 190 + Math.cos(a) * (19 + k * 23), y: 55 + Math.sin(a) * (9 + k * 9), o: 0.9 - k * 0.15 };
  })).flat();
  return (
    <Card className="px-[var(--weir-gap-21)] py-[var(--weir-gap-21)]">
      <div className="flex items-center justify-between gap-3">
        <b>最近实测</b>
        <span className={`font-[family-name:var(--weir-mono)] text-fine tabular-nums ${outcome.headClass}`}>
          {outcome.headText}
        </span>
      </div>
      {outcome.reasonText && <p className={`mt-1 mb-0 break-words text-fine ${outcome.reasonTone}`}>{outcome.reasonText}</p>}
      <svg viewBox="0 0 381 111" className="my-[var(--weir-gap-13)] block h-[111px] w-full" aria-hidden>
        {dots.map((d, i) => <circle key={i} cx={d.x} cy={d.y} r={1.5} opacity={outcome.isPassed ? d.o : d.o * 0.37} fill={outcome.dotFill} />)}
      </svg>
      <div className="grid grid-cols-3 gap-3">
        <div><span className="font-[family-name:var(--weir-mono)] text-title2 font-bold tabular-nums">{tcp.value}</span>
          {tcp.unit && <small className="ml-1 text-fine text-[var(--weir-ink-3)]">{tcp.unit}</small>}
          <div className="text-fine text-[var(--weir-ink-3)]">TCP 建连</div></div>
        <div><span className="font-[family-name:var(--weir-mono)] text-title2 font-bold tabular-nums">{speedText}</span>
          <div className="text-fine text-[var(--weir-ink-3)]">{speedLabel}</div></div>
        <div><span className="text-headline font-bold">{udp}</span><div className="text-fine text-[var(--weir-ink-3)]">UDP</div></div>
      </div>
    </Card>
  );
}

function Segment({ index, kind, title, sub, tone }: { index: number; kind: string; title: string; sub: string; tone?: "warn" }) {
  return (
    <div className="weir-chain-seg" data-tone={tone}>
      <small>
        {["①", "②", "③"][index]} {kind}
      </small>
      <b className="block truncate text-headline">{title}</b>
      <span className="block truncate font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">{sub}</span>
    </div>
  );
}

function edgeCandidateStatus(
  cand: NodeEdgeCandidate,
  live: ReturnType<typeof useNodeTest>["edgeResults"][string] | undefined,
): {
  tone: "ok" | "bad" | "neutral";
  label: string;
  latencyMs: number | null;
  probeBps: number | null;
  at: string | null;
  why: { short: string; full: string };
} {
  const status = live?.status ?? cand.probe_status ?? null;
  const rawLatency = live?.tcp?.latency_ms ?? cand.probe_latency_ms;
  const latencyMs =
    status === "passed" && typeof rawLatency === "number" && Number.isFinite(rawLatency)
      ? rawLatency
      : null;
  const rawProbeBps =
    (live as (typeof live & { probe_bps?: number | null }) | undefined)?.probe_bps ??
    cand.probe_bps;
  const probeBps =
    typeof rawProbeBps === "number" && Number.isFinite(rawProbeBps) && rawProbeBps > 0
      ? rawProbeBps
      : null;
  const at = live?.at ?? cand.probe_at ?? null;
  const why = summarizeProbeWhy(live?.why || cand.probe_why);
  if (status === "passed") return { tone: "ok", label: "通过", latencyMs, probeBps, at, why };
  if (status === "failed") return { tone: "bad", label: "失败", latencyMs: null, probeBps, at, why };
  return { tone: "neutral", label: "未知", latencyMs: null, probeBps, at, why };
}

function groupStateLabel(state: string, matched: number, min: number): { text: string; tone: "ok" | "info" | "warn" | "neutral" } {
  switch (state) {
    case "inherited":
      return { text: "已继承", tone: "ok" };
    case "customized":
      return { text: "已自定义", tone: "info" };
    case "rejected":
      return { text: "已拒绝", tone: "neutral" };
    default:
      return { text: `未达阈值 ${matched}/${min}`, tone: "warn" };
  }
}

function NodeAuthorizedUsersPanel({ node }: { node: NodeItem }) {
  const relay = isRelayNode(node);
  const client = useQueryClient();
  const toast = useToast();
  const authQ = useQuery({
    queryKey: ["node-authorized-users", node.id],
    enabled: !relay && !node.admin_only,
    queryFn: () => api(`/admin/nodes/${node.id}/authorized-users`) as Promise<AuthorizedUsersResponse>,
  });

  const [draftDirectIds, setDraftDirectIds] = useState<Set<number> | null>(null);
  const [saving, setSaving] = useState(false);
  const [retryingUserId, setRetryingUserId] = useState<number | null>(null);
  const [saveError, setSaveError] = useState("");
  const [resultsByUser, setResultsByUser] = useState<Map<number, NodeAuthUserResult>>(() => new Map());
  const dryRun = useDryRunConfirm();

  useEffect(() => {
    setDraftDirectIds(null);
    setSaveError("");
    setResultsByUser(new Map());
  }, [node.id]);

  const serverDirectIds = useMemo(
    () => new Set((authQ.data?.items ?? []).filter((u) => !u.all_nodes && u.direct).map((u) => u.user_id)),
    [authQ.data],
  );
  const activeSet = draftDirectIds ?? serverDirectIds;

  const hasChanges = useMemo(() => {
    if (!draftDirectIds) return false;
    if (draftDirectIds.size !== serverDirectIds.size) return true;
    for (const id of draftDirectIds) {
      if (!serverDirectIds.has(id)) return true;
    }
    return false;
  }, [draftDirectIds, serverDirectIds]);

  if (relay) {
    return (
      <Notice tone="info">
        隐藏中转节点不对外授权给普通用户，也不生成客户端凭据；仅由入口 VPS 使用系统内部加密 UoT 凭据转发连接。
      </Notice>
    );
  }

  if (node.admin_only) {
    return (
      <Notice tone="info">
        该节点已设为仅管理员可见：所有普通用户（含全部节点用户）不可见且不会分配订阅凭据，也不参与普通用户分组继承。
      </Notice>
    );
  }

  if (authQ.isPending || authQ.error) {
    return (
      <State
        loading={authQ.isPending}
        error={authQ.error}
        onRetry={() => void authQ.refetch()}
        skeleton={<SkeletonList rows={4} lines={2} />}
      />
    );
  }

  const data = authQ.data;
  const allNodesCount = data.items.filter((u) => u.all_nodes).length;
  const selectedDirectCount = data.items.filter((u) => !u.all_nodes && activeSet.has(u.user_id)).length;
  const failedResults = Array.from(resultsByUser.values()).filter((r) => !r.ok);

  const toggleUser = (uid: number, checked: boolean) => {
    const next = new Set(activeSet);
    if (checked) next.add(uid);
    else next.delete(uid);
    setDraftDirectIds(next);
  };

  const commitUserIds = async (targetIds: number[], singleRetryUid?: number) => {
    setSaveError("");
    setSaving(true);
    if (singleRetryUid !== undefined) setRetryingUserId(singleRetryUid);
    try {
      const res = (await api(`/admin/nodes/${node.id}/authorized-users`, "PUT", {
        user_ids: targetIds,
      })) as PutAuthorizedUsersResponse;
      const nextResults = new Map(singleRetryUid !== undefined ? resultsByUser : []);
      for (const item of res.results) {
        nextResults.set(item.user_id, item);
      }
      setResultsByUser(nextResults);

      const failedSet = new Set(res.results.filter((r) => !r.ok).map((r) => r.user_id));
      const changedCount = res.results.filter((r) => r.ok && r.changed).length;
      if (failedSet.size === 0) {
        setDraftDirectIds(null);
        toast("节点授权已保存", {
          tone: "ok",
          description: changedCount > 0 ? `已更新 ${changedCount} 位用户的节点授权。` : "授权范围无变更。",
        });
      } else {
        toast("部分用户授权保存失败", {
          tone: "warn",
          description: `共 ${failedSet.size} 位用户更新失败，可逐项重试。`,
        });
      }

      await Promise.all([
        authQ.refetch(),
        client.invalidateQueries({ queryKey: ["nodes"] }),
        client.invalidateQueries({ queryKey: ["users"] }),
        client.invalidateQueries({ queryKey: ["gates"] }),
        client.invalidateQueries({ queryKey: ["links"] }),
      ]);
    } catch (e) {
      setSaveError(e instanceof Error ? e.message : String(e));
      throw e;
    } finally {
      setSaving(false);
      setRetryingUserId(null);
    }
  };

  const previewAndCommitUserIds = (targetIds: number[], title: string, singleRetryUid?: number) => {
    setSaveError("");
    const authPath = `/admin/nodes/${node.id}/authorized-users`;
    void dryRun.runPreview({
      path: authPath,
      method: "PUT",
      body: { user_ids: targetIds },
      title,
      description: "请核对受影响用户的订阅与 VPS 凭据变化后再确认保存。",
      confirmText: "确认保存",
      admin: true,
      onPreviewAbort: (error) => setSaveError(error instanceof Error ? error.message : String(error)),
      commit: () => commitUserIds(targetIds, singleRetryUid),
    });
  };

  const retrySingle = (uid: number) => {
    const desired = new Set(serverDirectIds);
    if (activeSet.has(uid)) desired.add(uid);
    else desired.delete(uid);
    previewAndCommitUserIds(Array.from(desired), "确认重试该用户的节点授权？", uid);
  };

  const retryAllFailed = () => {
    const desired = new Set(serverDirectIds);
    for (const r of failedResults) {
      if (activeSet.has(r.user_id)) desired.add(r.user_id);
      else desired.delete(r.user_id);
    }
    previewAndCommitUserIds(Array.from(desired), "确认重试失败的节点授权？");
  };

  const gi = data.group_inheritance;

  return (
    <div className="stack">
      <Card>
        <CardContent className="flex flex-wrap items-center justify-between gap-3">
          <div className="stack-tight">
            <div className="text-body">
              当前共 <strong className="font-[family-name:var(--weir-mono)] tabular-nums">{data.credential_count}</strong> 份订阅凭据 ·{" "}
              已授权 <strong>{allNodesCount + selectedDirectCount}</strong> 位用户（全部节点继承 {allNodesCount} 位，指定授权 {selectedDirectCount} 位）
            </div>
            <small className="text-[var(--weir-ink-3)]">
              凭据原文请在对应用户详情的「订阅链接」中查看；保存指定授权变更后会自动排队下发到 VPS。
            </small>
          </div>
          <ActionGroup>
            {hasChanges && (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={saving}
                onClick={() => {
                  setDraftDirectIds(null);
                  setSaveError("");
                }}
              >
                重置改动
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              disabled={(!hasChanges && failedResults.length === 0) || saving || dryRun.busy}
              busy={(saving && retryingUserId === null) || dryRun.previewing}
              busyText={dryRun.previewing ? "正在预演…" : "正在保存…"}
              onClick={() => previewAndCommitUserIds(Array.from(activeSet), "确认保存节点授权变更？")}
            >
              保存授权
            </Button>
          </ActionGroup>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="stack-tight">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <b>客户端分组继承摘要（ADR 0036）</b>
            <small className="text-[var(--weir-ink-3)]">
              全部节点用户匹配 ≥ {gi.min_members_all_nodes} 个成员即继承；指定授权用户匹配 ≥ {gi.min_members_direct} 个成员继承
            </small>
          </div>
          {gi.groups.length === 0 ? (
            <small className="text-[var(--weir-ink-3)]">管理员主策略分组当前未包含此节点，暂不触发客户端分组自动继承。</small>
          ) : (
            <div className="flex flex-wrap gap-2">
              {gi.groups.map((grp) => (
                <Badge key={grp.group_id} variant="soft" tone="neutral">
                  {grp.name}（{grp.kind} · {grp.member_count} 成员）· 已继承 {grp.inherited_user_ids.length} 人 · 未达阈值 {grp.below_threshold_user_ids.length} 人
                </Badge>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      {saveError && <Notice tone="bad">{saveError}</Notice>}

      {failedResults.length > 0 && (
        <Notice tone="warn">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>有 {failedResults.length} 位用户的节点授权更新失败，请检查下表逐项结果。</span>
            <Button size="xs" variant="outline" disabled={saving} busy={saving && retryingUserId === null} onClick={() => void retryAllFailed()}>
              重试失败项
            </Button>
          </div>
        </Notice>
      )}

      {data.items.length === 0 ? (
        <State empty="暂无普通用户" detail="创建普通用户后可在此为其分配该节点授权。" />
      ) : (
        <Card className="overflow-hidden p-0">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-[45px]">授权</TableHead>
                <TableHead>用户</TableHead>
                <TableHead>授权方式</TableHead>
                <TableHead className="text-right">当前凭据</TableHead>
                <TableHead>分组继承</TableHead>
                {resultsByUser.size > 0 && <TableHead className="text-right">保存结果</TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.items.map((u) => {
                const checked = u.all_nodes || activeSet.has(u.user_id);
                const res = resultsByUser.get(u.user_id);
                const labelName = u.name ? `${u.name}（${u.email}）` : u.email;
                return (
                  <TableRow key={u.user_id}>
                    <TableCell>
                      <Checkbox
                        checked={checked}
                        disabled={u.all_nodes || saving}
                        aria-label={u.all_nodes ? `${u.email} 全部节点（继承）` : `授权用户 ${u.email}`}
                        onCheckedChange={(v) => {
                          if (!u.all_nodes) toggleUser(u.user_id, Boolean(v));
                        }}
                      />
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <ObjectLink to={{ type: "user", id: u.user_id, name: labelName }} />
                        {!u.enabled && (
                          <Badge variant="soft" tone="neutral">
                            已停用
                          </Badge>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
                      {u.all_nodes ? (
                        <Badge variant="soft" tone="info">
                          全部节点（继承）
                        </Badge>
                      ) : checked ? (
                        <Badge variant="soft" tone="ok">
                          指定授权
                        </Badge>
                      ) : (
                        <span className="text-meta text-[var(--weir-ink-3)]">未授权</span>
                      )}
                    </TableCell>
                    <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums">
                      {u.credential_count}
                    </TableCell>
                    <TableCell>
                      {u.inherited_groups.length === 0 ? (
                        <span className="text-meta text-[var(--weir-ink-3)]">—</span>
                      ) : (
                        <div className="flex flex-wrap gap-1">
                          {u.inherited_groups.map((grp) => {
                            const st = groupStateLabel(grp.state, grp.matched_members, grp.min_members);
                            return (
                              <Badge key={grp.group_id} variant="soft" tone={st.tone}>
                                {grp.name} · {st.text}
                              </Badge>
                            );
                          })}
                        </div>
                      )}
                    </TableCell>
                    {resultsByUser.size > 0 && (
                      <TableCell className="text-right">
                        {!res ? (
                          <span className="text-meta text-[var(--weir-ink-3)]">—</span>
                        ) : res.ok ? (
                          <Badge variant="soft" tone={res.changed ? "ok" : "neutral"}>
                            {res.changed ? "已更新" : "未变更"}
                          </Badge>
                        ) : (
                          <span className="inline-flex flex-wrap items-center justify-end gap-1.5">
                            <Badge variant="soft" tone="bad">
                              {res.error_message || res.error_code || "失败"}
                            </Badge>
                            <Button
                              size="xs"
                              variant="outline"
                              disabled={saving}
                              busy={retryingUserId === u.user_id}
                              onClick={() => void retrySingle(u.user_id)}
                            >
                              重试
                            </Button>
                          </span>
                        )}
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </Card>
      )}
      {dryRun.dialog}
    </div>
  );
}

function NodeAuditPanel({ nodeId }: { nodeId: number }) {
  const { masked } = usePrivacy();
  const targetQuery = `node:${nodeId}`;
  const auditQ = useQuery({
    queryKey: ["node-audit", nodeId],
    queryFn: () =>
      api(`/admin/audit?page=1&page_size=20&kind=all&q=${encodeURIComponent(targetQuery)}`) as Promise<Items<NodeAuditRecord>>,
  });

  return (
    <InsetGroup
      title="最近操作记录（最多 20 条）"
      description="展示与该节点相关的创建、变更、授权与下发记录。"
      actions={
        <Button size="sm" variant="outline" render={<Link to={`/ops/audit?q=${encodeURIComponent(targetQuery)}`} />}>
          查看完整审计
        </Button>
      }
    >
      {auditQ.isPending ? (
        <State loading skeleton={<SkeletonList rows={4} lines={2} />} />
      ) : auditQ.error ? (
        <State error={auditQ.error} onRetry={() => void auditQ.refetch()} />
      ) : !auditQ.data?.items.length ? (
        <State empty="暂无与该节点相关的操作记录" />
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>时间</TableHead>
              <TableHead>发起方</TableHead>
              <TableHead>操作</TableHead>
              <TableHead>结果</TableHead>
              <TableHead className="text-right">记录</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {auditQ.data.items.map((item) => {
              const code = item.result.split(" ")[0] ?? "";
              const desc = describeResult(item.result);
              const origin = originOf(item);
              return (
                <TableRow key={item.id} {...dataObject({ type: "audit", id: item.id })}>
                  <TableCell className="font-[family-name:var(--weir-mono)] text-fine whitespace-nowrap tabular-nums">
                    {date(item.created_at)}
                  </TableCell>
                  <TableCell className="text-meta">{origin.label}</TableCell>
                  <TableCell>{maskSensitiveText(item.action_label || item.action, masked)}</TableCell>
                  <TableCell>
                    {code === "ok" ? (
                      <span className="text-meta text-[var(--weir-ink-3)]">
                        {desc.extras.length ? `成功（${desc.extras.join(" · ")}）` : "成功"}
                      </span>
                    ) : (
                      <Badge variant="soft" tone={auditResultTones[code] ?? "neutral"}>
                        {desc.label}
                      </Badge>
                    )}
                  </TableCell>
                  <TableCell className="text-right">
                    <ObjectLink to={{ type: "audit", id: item.id, name: `#${item.id}` }} />
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
    </InsetGroup>
  );
}

export function NodeDeletePreviewDialog({
  node,
  open,
  onClose,
  onDeleted,
}: {
  node: NodeItem;
  open: boolean;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const { masked } = usePrivacy();
  const toast = useToast();
  const [preview, setPreview] = useState<NodeDeletePreviewResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [staleNotice, setStaleNotice] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState("");

  const loadPreview = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    try {
      const res = (await api(`/admin/nodes/${node.id}/delete-preview`, "POST", {})) as NodeDeletePreviewResponse;
      setPreview(res);
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, [node.id]);

  useEffect(() => {
    if (!open) {
      setPreview(null);
      setLoadError("");
      setStaleNotice("");
      setDeleteError("");
      return;
    }
    void loadPreview();
  }, [open, loadPreview]);

  const handleConfirmDelete = async () => {
    if (!preview || preview.blocked || deleting) return;
    setDeleting(true);
    setDeleteError("");
    setStaleNotice("");
    try {
      await api(`/admin/nodes/${node.id}`, "DELETE", { preview_token: preview.preview_token });
      toast("节点已删除", { tone: "ok" });
      onDeleted();
    } catch (e) {
      if (e instanceof ApiError && e.code === "delete_preview_stale") {
        setStaleNotice("影响范围已发生变化或预览已过期，已自动重新获取最新影响预览，请核对后再确认。");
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
    (preview.users.length > 0 ||
      preview.all_nodes_count > 0 ||
      preview.chains.length > 0 ||
      preview.policy_groups.length > 0 ||
      preview.routes.length > 0 ||
      preview.credentials_count > 0);

  return (
    <Dialog open={open} onOpenChange={(o) => !o && !deleting && onClose()}>
      <DialogContent size="lg">
        <DialogTitle>删除节点「{node.name}」？</DialogTitle>
        <DialogDescription>删除前先核对受影响的用户、链式代理、策略分组与服务端路由；确认后凭据将立即撤销。</DialogDescription>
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
                    <strong>{preview.block_reason || "当前存在阻塞依赖，暂时无法删除此节点。"}</strong>
                    {preview.blocking_exits.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="text-meta">阻塞落地代理：</span>
                        {preview.blocking_exits.map((ex) => (
                          <ObjectLink key={ex.id} to={{ type: "exit", id: ex.id, name: ex.name }} />
                        ))}
                      </div>
                    )}
                    <small>请先前往上述落地代理切换或解绑出口节点，然后点击下方「重新检查」。</small>
                  </div>
                </Notice>
              )}

              {!hasCascade && !preview.blocked && (
                <Notice tone="info">当前没有关联的用户指定授权、链式代理、策略分组或服务端路由，可直接删除。</Notice>
              )}

              {preview.credentials_count > 0 && (
                <div className="text-body text-[var(--weir-ink-2)]">
                  将立即撤销 <strong className="font-[family-name:var(--weir-mono)] tabular-nums">{preview.credentials_count}</strong> 份订阅凭据。
                </div>
              )}

              {(preview.users.length > 0 || preview.all_nodes_count > 0) && (
                <div className="stack-tight">
                  <b className="text-meta">受影响用户</b>
                  {preview.all_nodes_note && <small className="text-[var(--weir-ink-3)]">{preview.all_nodes_note}</small>}
                  <div className="flex flex-wrap gap-2">
                    {preview.users.map((u) => (
                      <ObjectLink
                        key={`exp-${u.id}`}
                        to={{ type: "user", id: u.id, name: u.name ? `${u.name}（${u.email}）` : u.email }}
                      />
                    ))}
                    {preview.all_nodes_users.map((u) => (
                      <span key={`all-${u.id}`} className="inline-flex items-center gap-1">
                        <ObjectLink to={{ type: "user", id: u.id, name: u.name ? `${u.name}（${u.email}）` : u.email }} />
                        <Badge variant="tag">全部节点</Badge>
                      </span>
                    ))}
                  </div>
                </div>
              )}

              {preview.chains.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">将一并删除的链式代理（{preview.chains.length}）</b>
                  <div className="flex flex-wrap gap-2">
                    {preview.chains.map((ch) => (
                      <ObjectLink key={ch.id} to={{ type: "chain", id: ch.id, owner: ch.user_id, name: ch.name }} />
                    ))}
                  </div>
                </div>
              )}

              {preview.policy_groups.length > 0 && (
                <div className="stack-tight">
                  <b className="text-meta">受影响的策略分组（{preview.policy_groups.length}）</b>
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
                  <b className="text-meta">将移除的服务端路由（{preview.routes.length}）</b>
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

export function NodeDetailPage({
  node: n,
  gate: g,
  onEdit,
  onToggle,
  busy,
  tabKey = "tab",
  layout = "page",
  onClose,
  extraActions,
}: {
  node: NodeItem;
  gate?: Gate;
  onEdit: () => void;
  onToggle: (enabled: boolean) => void;
  busy: boolean;
  tabKey?: string;
  layout?: "dialog" | "page";
  onClose?: () => void;
  extraActions?: ReactNode;
}) {
  const { masked } = usePrivacy();
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const location = useLocation();
  const client = useQueryClient();
  const [deleteOpen, setDeleteOpen] = useState(false);

  const detailQ = useQuery({
    queryKey: ["node", n.id],
    queryFn: () => api(`/admin/nodes/${n.id}`) as Promise<NodeItem>,
  });
  const nodeData = detailQ.data ? { ...n, ...detailQ.data } : n;
  const cachedNodes = client.getQueryData<NodeItem[]>(["nodes"]) ?? [];
  const cachedGates = client.getQueryData<Gate[]>(["gates"]) ?? [];

  const tab = params.get(tabKey) || "chain";
  const relay = isRelayNode(nodeData);
  const edgeNode = nodeData as NodeWithEdge;
  const edgeMode = edgeNode.edge_mode ?? "off";
  const edgeSummary = edgeNode.edge_summary;
  const hasEdge = !relay && (edgeMode !== "off" || (edgeSummary?.total ?? 0) > 0);
  const [edgeStateFilter, setEdgeStateFilter] = useState<"all" | EdgeCandidateState>("all");
  const [edgePage, setEdgePage] = useState(0);
  const edgePageSize = 50;
  const edgeCandidatesQ = useNodeEdgeCandidates(
    n.id,
    {
      state: edgeStateFilter === "all" ? undefined : edgeStateFilter,
      limit: edgePageSize,
      offset: edgePage * edgePageSize,
    },
    { enabled: hasEdge && tab === "chain" },
  );
  const allCandidates = edgeCandidatesQ.data?.edge_candidates ?? [];
  const edgeCounts = edgeCandidatesQ.data?.counts ?? edgeSummary?.counts ?? {};
  const edgeTotal = edgeCandidatesQ.data?.total ?? edgeSummary?.total ?? 0;
  const edgeFilteredTotal = edgeCandidatesQ.data?.filtered_total ?? edgeTotal;
  const activeCandidateCount = edgeSummary?.active_count ?? edgeCounts.active ?? 0;
  const shadowCandidateCount = edgeSummary?.shadow_count ?? edgeCounts.shadow ?? 0;
  const cdnHost = typeof nodeData.settings?.cdn_host === "string" ? nodeData.settings.cdn_host : "";

  const derivedRelayRefs = useMemo<NodeRelayRef[]>(() => {
    if (Array.isArray(nodeData.relay_refs)) return nodeData.relay_refs;
    return cachedNodes
      .filter((x) => x.exit?.kind === "node" && x.exit?.node_id === nodeData.id)
      .map((x) => {
        const gt = cachedGates.find((gItem) => gItem.id === x.gate_id);
        return {
          node_id: x.id,
          node_name: x.name,
          gate_id: x.gate_id,
          gate_name: gt?.name ?? x.gate_name,
          gate_online: gt?.online,
        };
      });
  }, [nodeData.relay_refs, nodeData.id, cachedNodes, cachedGates]);

  const showRelayPanel = relay || Boolean(nodeData.relay_exit_id) || derivedRelayRefs.length > 0;

  const normalizedGate = g ? { ...g, online: isGateOnline(g) } : g;
  const [label, tone] = nodeStatus(n, normalizedGate);
  const tcpOnly = n.exit?.udp === "unsupported";
  const tags = relay
    ? ["隐藏中转", "内部 UoT"]
    : ([
        protocolNames[n.protocol] ?? n.protocol,
        securityNames[n.security],
        n.port ? String(n.port) : null,
        edgeMode !== "off" ? edgeModeNames[edgeMode] ?? edgeMode : null,
      ].filter(Boolean) as string[]);
  const exitName = !n.exit || n.exit.kind === "freedom" ? "直连" : n.exit.summary?.name || n.exit.label || exitKindName[n.exit.kind] || "未知";
  const test = useNodeTest(n, 0);
  const testBlocked = nodeTestBlocked(n, normalizedGate);
  const usageLine = n.usage_error
    ? `用量${n.usage_error.replace(/^用量/, "")}。`
    : n.usage?.known
      ? `近 ${n.usage.days} 天 ${bytes(Number(n.usage.bytes))}，${n.usage.users} 人在用${n.usage.observed_at ? `，${date(n.usage.observed_at)} 最后上报` : ""}。`
      : "近 7 天尚无用量上报。";

  const handleDeleted = () => {
    setDeleteOpen(false);
    // 先清理 URL 上的 node 参数，避免 useDialogParam 在节点从缓存移除后弹出误报提示。
    if (params.has("node")) {
      setParams(
        (p) => {
          p.delete("node");
          p.delete(tabKey);
          return p;
        },
        { replace: true },
      );
    }
    client.setQueryData<NodeItem[]>(["nodes"], (old) => old?.filter((x) => x.id !== n.id));
    client.removeQueries({ queryKey: ["node", n.id] });
    void client.invalidateQueries({ queryKey: ["gates"] });
    void client.invalidateQueries({ queryKey: ["exits"] });
    void client.invalidateQueries({ queryKey: ["routes"] });
    void client.invalidateQueries({ queryKey: ["users"] });
    void client.invalidateQueries({ queryKey: ["links"] });
    void client.invalidateQueries({ queryKey: ["topology"] });
    if (location.pathname.startsWith("/nodes/")) {
      navigate("/gates", { replace: true });
    }
  };

  const headerBtnSize = layout === "dialog" ? "sm" : "default";
  return (
    <div className="stack">
      <ObjectHeader
        back={<Link to="/gates" onClick={onClose}>VPS 与节点</Link>}
        crumb={
          <span className="inline-flex flex-wrap items-center gap-x-[var(--weir-gap-5)]">
            <Link className="text-[var(--weir-accent-text)] no-underline hover:underline" to={objectHref({ type: "gate", id: n.gate_id })} onClick={onClose}>
              {g?.name ?? "未知 VPS"}
            </Link>
            <span className="font-normal text-[var(--weir-ink-3)]" aria-hidden>/</span>
            <span>{n.name}</span>
          </span>
        }
        actions={
          <ActionGroup wrap>
            {extraActions}
            <Button size={headerBtnSize} variant="outline" onClick={onEdit}>
              编辑
            </Button>
            {!relay && (
              <Button
                size={headerBtnSize}
                busy={test.busy && test.activeScope === "direct"}
                busyText="正在实测"
                disabled={!!testBlocked || test.busy}
                title={testBlocked || "实测这个节点直连回源"}
                onClick={() => {
                  setParams(
                    (p) => {
                      p.set(tabKey, "chain");
                      return p;
                    },
                    { replace: true },
                  );
                  void test.run();
                }}
              >
                实测
              </Button>
            )}
          </ActionGroup>
        }
        tone={tone}
        status={[label, tcpOnly ? "仅 TCP" : null].filter(Boolean).join(" · ")}
        title={n.name}
        meta={
          <div className="flex flex-wrap items-center gap-2">
            {n.admin_only && !relay && (
              <Badge variant="soft" tone="info">
                仅管理员
              </Badge>
            )}
            {(tags.length > 0 || (n.tags?.length ?? 0) > 0) && (
              <span className="weir-tags">
                {tags.map((t) => (
                  <span key={t}>{t}</span>
                ))}
                {(n.tags ?? []).map((t) => (
                  <Badge key={`tag:${t}`} variant="tag">
                    {t}
                  </Badge>
                ))}
              </span>
            )}
          </div>
        }
        banner={
          <p className="m-0 max-w-[521px] text-lead text-[var(--weir-ink-2)]">
            {relay ? `入口 VPS 经加密 UoT 转到 ${g?.name ?? "未知 VPS"}，` : `客户端经 ${g?.name ?? "未知 VPS"} 进来，`}
            {exitName === "直连" ? "直接出去" : `再从${exitName}出去`}。{relay ? "不直接面向用户订阅。" : usageLine}
          </p>
        }
        aside={
          relay ? (
            <Card className="px-[var(--weir-gap-21)] py-[var(--weir-gap-21)]">
              <b>内部中转</b>
              <p className="mt-2 mb-0 text-meta text-[var(--weir-ink-3)]">隐藏落地节点不开放公网客户端入站，仅经原生 SS-2022 UoT 承载入口 VPS 转发流量。</p>
            </Card>
          ) : (
            <TestCard node={n} test={test} />
          )
        }
      />
      <Tabs
        value={tab}
        onValueChange={(v) =>
          setParams(
            (p) => {
              p.set(tabKey, String(v));
              return p;
            },
            { replace: true },
          )
        }
      >
        <TabsList aria-label="节点详情">
          <TabsTab value="chain">链路</TabsTab>
          <TabsTab value="credentials">授权与凭据 {n.credentials}</TabsTab>
          <TabsTab value="exit">出口</TabsTab>
          <TabsTab value="ports">端口与防火墙</TabsTab>
          <TabsTab value="traffic">用量</TabsTab>
          <TabsTab value="log">记录</TabsTab>
        </TabsList>
        <TabsPanel value="chain" className="stack">
          {formatEdgeDirectWarning(edgeNode.edge_direct_warning) && (
            <Notice tone="warn">
              {maskSensitiveText(formatEdgeDirectWarning(edgeNode.edge_direct_warning), masked)}
            </Notice>
          )}
          <div className="weir-chain">
            <Segment
              index={0}
              kind={relay ? "入口来源" : "客户端"}
              title={relay ? "由入口 VPS 转发" : n.credentials ? `${n.credentials} 份凭据` : "还没有凭据"}
              sub={relay ? "经内部加密 UoT 通道" : n.rate?.minutes ? `共 ${formatByteRate(n.rate.p90_bps)} · 订阅里叫「${n.name}」` : `订阅里叫「${n.name}」`}
            />
            <span className="weir-chain-dots" aria-hidden>
              <i />
              <i />
              <i />
            </span>
            <Segment index={1} kind={relay ? "中转 VPS" : "入口 VPS"} title={g?.name ?? "未知"} sub={tags.join(" · ")} />
            <span className="weir-chain-dots" aria-hidden>
              <i />
              <i />
              <i />
            </span>
            <Segment
              index={2}
              kind="出口"
              title={exitName}
              sub={[n.exit?.address ? formatHost(n.exit.address, masked) : "", n.exit?.place?.city].filter(Boolean).join(" · ") || "地址未知"}
              tone={tcpOnly ? "warn" : undefined}
            />
          </div>

          <ObjectContext type="node" objectKey={n.id} />

          <Card className="overflow-hidden p-0">
            {!relay && (
              <div className="weir-set-row">
                <div>
                  <b>伪装目标</b>
                  <div className="text-meta text-[var(--weir-ink-3)]">
                    {maskSensitiveText(String(n.settings?.reality_dest ?? n.settings?.tls_sni ?? (cdnHost || "未知")), masked)}
                  </div>
                </div>
                <Button size="sm" variant="ghost" onClick={onEdit}>
                  换一个
                </Button>
              </div>
            )}
            {!relay && (
              <div className="weir-set-row flex-col items-stretch gap-3">
                <div>
                  <b>实测</b>
                  <div className="text-meta text-[var(--weir-ink-3)]">短期内部凭据；不扣用户额度，配置变化后结果失效</div>
                </div>
                <NodeTestControl node={n} gate={g} detail />
              </div>
            )}
            <div className="weir-set-row">
              <div>
                <b>UDP 处理</b>
                <div className="text-meta text-[var(--weir-ink-3)]">{tcpOnly ? "服务端拒绝 UDP，不退回入口直连" : n.exit?.udp === "supported" ? "出口支持 UDP" : "出口的 UDP 支持未知"}</div>
              </div>
            </div>
            <div className="weir-set-row">
              <div>
                <b>启用</b>
                <div className="text-meta text-[var(--weir-ink-3)]">
                  {relay ? "停用后引用它的入口 VPS 将无法经此节点转发" : "停用后这个节点不在任何订阅里，VPS 上也不再监听"}
                </div>
              </div>
              <SwitchField label="启用" className="[&_label]:sr-only" checked={n.enabled} disabled={busy} onCheckedChange={onToggle} />
            </div>
          </Card>

          {showRelayPanel && (
            <InsetGroup
              title={`引用本中转的入口节点与 VPS（${derivedRelayRefs.length}）`}
              description="跨机内部中转关系在此查看；备注在「落地代理」页统一维护。"
              actions={
                nodeData.relay_exit_id ? (
                  <TextLink render={<Link to={objectHref({ type: "exit", id: nodeData.relay_exit_id })} />}>
                    {nodeData.relay_remark ? "去落地代理修改备注" : "去落地代理添加备注"}
                  </TextLink>
                ) : undefined
              }
            >
              {nodeData.relay_remark && (
                <div className="mb-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-3 py-2 text-meta">
                  <span>中转备注：<strong className="text-[var(--weir-ink)]">{nodeData.relay_remark}</strong></span>
                </div>
              )}
              {derivedRelayRefs.length === 0 ? (
                <State empty="当前没有入口节点引用此中转" detail="在新建或编辑其他 VPS 的入口节点时，可选择此节点作为跨机中转落地。" />
              ) : (
                <InsetRows>
                  {derivedRelayRefs.map((ref, idx) => {
                    const refNodeId = ref.node_id ?? ref.id;
                    const refNodeName = ref.node_name || ref.name || (refNodeId ? `节点 #${refNodeId}` : "入口节点");
                    const gateObj = ref.gate_id ? cachedGates.find((gItem) => gItem.id === ref.gate_id) : undefined;
                    const refGateName = ref.gate_name || gateObj?.name || (ref.gate_id ? `VPS #${ref.gate_id}` : "未知 VPS");
                    const online = ref.gate_online ?? ref.online ?? gateObj?.online;
                    const lampTone = online === true ? "ok" : online === false ? "warn" : "unknown";
                    const lampLabel = online === true ? "在线" : online === false ? "离线" : "未知";
                    return (
                      <InsetRow key={`${refNodeId ?? idx}-${ref.gate_id ?? 0}`} className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex min-w-0 flex-wrap items-center gap-2">
                          <ObjectLink to={{ type: "node", id: refNodeId, name: refNodeName }} />
                          <span className="text-meta text-[var(--weir-ink-3)]">来自</span>
                          <span className="inline-flex items-center gap-1.5">
                            <StatusLamp size="sm" tone={lampTone} label={lampLabel} />
                            {ref.gate_id ? (
                              <ObjectLink to={{ type: "gate", id: ref.gate_id, name: refGateName }} />
                            ) : (
                              <span className="text-meta text-[var(--weir-ink-2)]">{refGateName}</span>
                            )}
                          </span>
                        </div>
                        <Badge variant="soft" tone={online === true ? "ok" : online === false ? "warn" : "neutral"}>
                          {lampLabel}
                        </Badge>
                      </InsetRow>
                    );
                  })}
                </InsetRows>
              )}
            </InsetGroup>
          )}

          {hasEdge && (
            <InsetGroup
              title="CF 优选候选入口"
              description={
                <>
                  {edgeNode.edge_pool_name ? (
                    <>
                      优选池：<TextLink render={<Link to={edgeNode.edge_pool_id ? objectHref({ type: "edge_pool", id: edgeNode.edge_pool_id }) : "/edge-pools"} />}>{edgeNode.edge_pool_name}</TextLink>
                    </>
                  ) : (
                    "已启用 Cloudflare 优选入口"
                  )}
                  {cdnHost && (
                    <>
                      {" · "}回源域名：<code className="text-meta">{formatHost(cdnHost, masked)}</code>
                    </>
                  )}
                  {` · 启用 ${activeCandidateCount} 条`}
                  {shadowCandidateCount > 0 && ` · 灰度 ${shadowCandidateCount} 条`}
                  {" · "}速率列明确区分「24h P50 吞吐」与「单次实测速率」；总流量额度按节点与用户汇总计费
                </>
              }
              actions={
                <ActionGroup>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={!!testBlocked || test.busy}
                    busy={test.busy && test.activeScope === "all"}
                    busyText="正在全量实测…"
                    title={testBlocked || "重测主节点直连与全部活跃 CF 优选候选"}
                    onClick={() => void test.run({ include_edge: true })}
                  >
                    <RefreshCw />
                    全部重测（含直连与优选候选）
                  </Button>
                </ActionGroup>
              }
            >
              {test.edgeError && <Notice tone="bad">{maskSensitiveText(test.edgeError, masked)}</Notice>}
              {edgeTotal > 0 && (
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Segmented
                    aria-label="按候选状态筛选"
                    size="sm"
                    value={edgeStateFilter}
                    onValueChange={(v) => {
                      setEdgeStateFilter(v as "all" | EdgeCandidateState);
                      setEdgePage(0);
                    }}
                    options={[
                      ["all", `全部 ${edgeTotal}`],
                      ["active", `启用 ${edgeCounts.active ?? 0}`],
                      ["shadow", `灰度 ${edgeCounts.shadow ?? 0}`],
                      ["proposed", `待验证 ${edgeCounts.proposed ?? 0}`],
                      ["quarantined", `隔离 ${edgeCounts.quarantined ?? 0}`],
                      ["retired", `退役 ${edgeCounts.retired ?? 0}`],
                    ]}
                  />
                  {edgeFilteredTotal > edgePageSize && (
                    <div className="flex items-center gap-2 text-fine text-[var(--weir-ink-3)] tabular-nums">
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        disabled={edgePage === 0 || edgeCandidatesQ.isFetching}
                        onClick={() => setEdgePage((p) => Math.max(0, p - 1))}
                      >
                        上一页
                      </Button>
                      <span>
                        第 {edgePage + 1} / {Math.max(1, Math.ceil(edgeFilteredTotal / edgePageSize))} 页（共 {edgeFilteredTotal} 条）
                      </span>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        disabled={(edgePage + 1) * edgePageSize >= edgeFilteredTotal || edgeCandidatesQ.isFetching}
                        onClick={() => setEdgePage((p) => p + 1)}
                      >
                        下一页
                      </Button>
                    </div>
                  )}
                </div>
              )}
              {edgeCandidatesQ.isPending || edgeCandidatesQ.error ? (
                <State
                  loading={edgeCandidatesQ.isPending}
                  error={edgeCandidatesQ.error}
                  onRetry={() => void edgeCandidatesQ.refetch()}
                  skeleton={<SkeletonList rows={3} />}
                />
              ) : allCandidates.length === 0 ? (
                <State
                  empty={edgeTotal === 0 ? "当前优选池暂无候选入口" : "当前筛选状态下没有候选入口"}
                  detail={edgeTotal === 0 ? "可在 CF 优选候选池中新增候选并调整状态。" : undefined}
                />
              ) : (
                <div className="min-w-0 max-w-full overflow-hidden">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>优选候选</TableHead>
                        <TableHead>最近实测与回源</TableHead>
                        <TableHead className="text-right">实测延迟</TableHead>
                        <TableHead className="text-right">观测与吞吐（24h / 探活）</TableHead>
                        <TableHead className="text-right">操作</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {allCandidates.map((cand) => {
                        const stateMeta = getCandidateStateMeta(cand.state);
                        const st = edgeCandidateStatus(cand, test.edgeResults[cand.code]);
                        const hasGoodput =
                          typeof cand.goodput_p50_bps === "number" &&
                          Number.isFinite(cand.goodput_p50_bps) &&
                          cand.goodput_p50_bps > 0;
                        const hasLocalProbeGoodput =
                          typeof cand.local_probe_goodput_bps === "number" &&
                          Number.isFinite(cand.local_probe_goodput_bps) &&
                          cand.local_probe_goodput_bps > 0;
                        const hasProbeBps = st.probeBps !== null;
                        const hasTrafficConns =
                          typeof cand.traffic_conns === "number" && Number.isFinite(cand.traffic_conns);
                        const testingThis =
                          test.busy &&
                          (test.busyEntryId === cand.code ||
                            ((cand.state === "active" || cand.state === "shadow") && test.activeScope === "all"));
                        return (
                          <TableRow key={cand.code}>
                            <TableCell>
                              <div className="min-w-0">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <strong className="truncate text-body font-medium text-[var(--weir-ink)]">
                                    {formatEdgeCandidateLabel(cand, masked)}
                                  </strong>
                                  <Badge variant="soft" tone={stateMeta.tone}>
                                    {stateMeta.label}
                                  </Badge>
                                  {cand.k_anon_ready === false && (
                                    <Badge
                                      variant="soft"
                                      tone="info"
                                      title="未达到 k-匿名门限（少于 3 位独立用户），仅用于私有自愈，不输入 AI / 判断模型"
                                    >
                                      私有
                                    </Badge>
                                  )}
                                  {cand.origin_check_ok === false && (
                                    <Badge variant="soft" tone="bad" title="回源校验未通过">
                                      回源异常
                                    </Badge>
                                  )}
                                  {cand.recommend_retire && cand.state !== "retired" && (
                                    <Badge variant="soft" tone="bad">建议退役</Badge>
                                  )}
                                </div>
                                <span className="block truncate font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                                  {formatEdgeCandidateAddr(cand, masked)}
                                  {cand.colo_hint ? ` · ${cand.colo_hint}` : ""}
                                </span>
                              </div>
                            </TableCell>
                            <TableCell className="max-w-[261px]">
                              <div className="stack-tight">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <Badge variant="status" tone={st.tone}>
                                    <StatusLamp size="sm" tone={testingThis ? "active" : st.tone === "neutral" ? "unknown" : st.tone} />
                                    {testingThis ? "实测中" : st.label}
                                  </Badge>
                                  <small className="text-fine text-[var(--weir-ink-3)] tabular-nums">
                                    回源 {formatOriginCheck(cand.origin_check_ok)} · 探活 {formatRatioPct(cand.local_probe_ok_rate)}
                                  </small>
                                </div>
                                <small
                                  className={
                                    "block truncate text-fine tabular-nums " +
                                    (st.tone === "bad" && st.why.short ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-ink-3)]")
                                  }
                                  title={st.why.full ? maskSensitiveText(st.why.full, masked) : undefined}
                                >
                                  {st.why.short
                                    ? maskSensitiveText(st.why.short, masked)
                                    : st.at
                                      ? date(st.at)
                                      : "尚未实测"}
                                </small>
                              </div>
                            </TableCell>
                            <TableCell className="text-right font-[family-name:var(--weir-mono)] tabular-nums">
                              {st.latencyMs !== null ? (
                                <span>{Math.round(st.latencyMs)} ms</span>
                              ) : (
                                <Badge variant="soft" tone="neutral">
                                  未知
                                </Badge>
                              )}
                            </TableCell>
                            <TableCell className="text-right tabular-nums">
                              <div className="stack-tight items-end">
                                {hasGoodput ? (
                                  <>
                                    <span className="font-[family-name:var(--weir-mono)]">{formatByteRate(cand.goodput_p50_bps)}</span>
                                    <small className="text-fine text-[var(--weir-ink-3)]">
                                      24h P50 · 探活{" "}
                                      {hasLocalProbeGoodput
                                        ? formatByteRate(cand.local_probe_goodput_bps)
                                        : hasProbeBps
                                          ? formatByteRate(st.probeBps)
                                          : "未知"}
                                    </small>
                                  </>
                                ) : hasLocalProbeGoodput ? (
                                  <>
                                    <span className="font-[family-name:var(--weir-mono)]">{formatByteRate(cand.local_probe_goodput_bps)}</span>
                                    <small className="text-fine text-[var(--weir-ink-3)]">探活吞吐 · 24h P50 未知</small>
                                  </>
                                ) : hasProbeBps ? (
                                  <>
                                    <span className="font-[family-name:var(--weir-mono)]">{formatByteRate(st.probeBps)}</span>
                                    <small className="text-fine text-[var(--weir-ink-3)]">单次实测速率 · 24h P50 未知</small>
                                  </>
                                ) : (
                                  <Badge variant="soft" tone="neutral">
                                    未知
                                  </Badge>
                                )}
                                <small className="text-fine text-[var(--weir-ink-3)]">
                                  连接 {hasTrafficConns ? cand.traffic_conns : "未知"} · 低速 {formatRatioPct(cand.low_goodput_ratio)}
                                </small>
                              </div>
                            </TableCell>
                            <TableCell className="text-right">
                              <Button
                                size="xs"
                                variant="outline"
                                disabled={!!testBlocked || test.busy}
                                busy={test.busyEntryId === cand.code}
                                busyText="测速中"
                                title={maskSensitiveText(testBlocked || `仅实测候选 ${formatEdgeCandidateLabel(cand, masked)}（不覆盖直连结论）`, masked)}
                                onClick={() => void test.run({ candidate_code: cand.code })}
                              >
                                <FlaskConical />
                                仅测此候选
                              </Button>
                            </TableCell>
                          </TableRow>
                        );
                      })}
                    </TableBody>
                  </Table>
                </div>
              )}
            </InsetGroup>
          )}
        </TabsPanel>
        <TabsPanel value="credentials" className="stack">
          <NodeAuthorizedUsersPanel node={n} />
        </TabsPanel>
        <TabsPanel value="exit" className="stack">
          <div className="text-body">
            <ExitSummary exit={nodeData.exit} expanded />
          </div>
          {nodeData.exit.kind !== "freedom" && (
            <p className="m-0 text-meta text-[var(--weir-ink-3)]">
              {maskSensitiveText(probeText(pickExitProbe(nodeData.exit, n.gate_id)), masked)}
            </p>
          )}
          <PendingExitStatusLine nodeId={n.id} gateId={n.gate_id} />
          <NodeExitEditor node={nodeData} nodes={cachedNodes} />
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              onClick={() =>
                navigate(
                  nodeData.exit_id && nodeData.exit?.kind !== "freedom"
                    ? objectHref({ type: "exit", id: nodeData.exit_id })
                    : `/proxies?gate=${n.gate_id}`,
                )
              }
            >
              管理落地代理
            </Button>
            <Button variant="outline" onClick={() => navigate(`/gates?gate=${n.gate_id}&detail_tab=routes`)}>
              服务端分流规则
            </Button>
          </div>
        </TabsPanel>
        <TabsPanel value="ports" className="stack">
          {relay ? <Notice tone="info">隐藏中转节点无固定公网客户端入站端口，仅按内部 UoT 接收器承载入口 VPS 转发流量。</Notice> : <NodeAccess ports={n.ports} reach={n.reach} />}
        </TabsPanel>
        <TabsPanel value="traffic" className="stack">
          <UsageRanking path={`/admin/nodes/${n.id}/usage`} byUser />
        </TabsPanel>
        <TabsPanel value="log" className="stack">
          <NodeAuditPanel nodeId={n.id} />
          <div>
            <Button variant="destructive" disabled={busy} onClick={() => setDeleteOpen(true)}>
              删除节点
            </Button>
          </div>
        </TabsPanel>
      </Tabs>
      <NodeDeletePreviewDialog node={n} open={deleteOpen} onClose={() => setDeleteOpen(false)} onDeleted={handleDeleted} />
    </div>
  );
}

type ExitSwitchReceipt =
  | { kind: "pending"; pending: PendingExit }
  | { kind: "applied"; probeSummary: string; applySummary: string; warnings: string[] };

function NodeExitEditor({ node, nodes }: { node: NodeItem; nodes: NodeItem[] }) {
  const client = useQueryClient();
  const toast = useToast();
  const { masked } = usePrivacy();
  const [exitId, setExitId] = useState<number | undefined>(node.exit_id);
  const [exit, setExit] = useState<ExitSpec>({ kind: node.exit?.kind ?? "freedom" });
  const [receipt, setReceipt] = useState<ExitSwitchReceipt | null>(null);

  useEffect(() => {
    setExitId(node.exit_id);
    setExit({ kind: node.exit?.kind ?? "freedom" });
    setReceipt(null);
  }, [node.id]);

  const presets = useQuery({
    queryKey: ["presets", node.gate_id],
    queryFn: async () => (await api(`/admin/presets?gate_id=${node.gate_id}`)).items as Preset[],
  });

  const relayCandidates = useMemo(
    () => filterRelayCandidateNodes(nodes, presets.data, { gateId: node.gate_id, excludeNodeId: node.id }),
    [nodes, presets.data, node.gate_id, node.id],
  );

  const unchanged = Boolean(exitId && exitId === node.exit_id);

  const save = useFormAction(
    (track) =>
      api(
        `/admin/nodes/${node.id}`,
        "PATCH",
        exitId ? { exit_id: exitId } : { exit },
        track,
      ) as Promise<NodeItem | { pending: PendingExit }>,
    {
      fields: {
        exit_not_allowed: "exit_id",
        exit_pending_rebind: "exit_id",
        exit_pinned_to_other_gate: "exit_id",
        ...(exitId ? {} : exitErrorFields(exit.kind)),
      },
      onSuccess: (updated) => {
        if ("pending" in updated) {
          setReceipt({ kind: "pending", pending: updated.pending });
          toast("新出口等待验证", { tone: "warn", description: "验证通过前保留原出口。" });
        } else {
          client.setQueryData<NodeItem[]>(["nodes"], (old) => old?.map((x) => (x.id === updated.id ? updated : x)));
          const updatedProbe = updated.exit ? pickExitProbe(updated.exit, updated.gate_id) : undefined;
          const probeSummary =
            updated.exit?.kind === "freedom"
              ? "直连无需出口代理实测"
              : updatedProbe
                ? maskSensitiveText(probeText(updatedProbe), masked)
                : "已排队后台复测";
          const applyState = updated.application?.state;
          const applySummary =
            applyState === "applied"
              ? `已下发到 VPS（配置版本 ${updated.application?.applied_revision ?? updated.application?.revision ?? "未知"}）`
              : applyState === "failed"
                ? "下发失败，请在 VPS 详情查看失败原因"
                : "已排队下发到 VPS";
          setReceipt({
            kind: "applied",
            probeSummary,
            applySummary,
            warnings: updated.warnings ?? [],
          });
          setExitId(updated.exit_id);
          setExit({ kind: updated.exit?.kind ?? "freedom" });
          toast("出口已更新", { tone: "ok", description: applySummary });
        }
        void Promise.all([
          client.invalidateQueries({ queryKey: ["node", node.id] }),
          client.invalidateQueries({ queryKey: ["nodes"] }),
          client.invalidateQueries({ queryKey: ["gates"] }),
          client.invalidateQueries({ queryKey: ["exits"] }),
          client.invalidateQueries({ queryKey: ["pending-exits"] }),
          client.invalidateQueries({ queryKey: ["topology"] }),
        ]);
      },
    },
  );

  return (
    <InsetGroup
      title="切换默认出口"
      description="保存后会实测新出口并下发到所属 VPS；若验证暂未通过，将保留原出口并生成待验证任务。"
    >
      <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()} className="stack p-3">
        <ExitSelector
          admin
          gateId={node.gate_id}
          exitId={exitId}
          onExitId={(id) => {
            setExitId(id);
            setReceipt(null);
          }}
          value={exit}
          onChange={(next) => {
            setExit(next);
            setReceipt(null);
          }}
          sourcePath="/admin/chain-sources"
          nodes={relayCandidates}
          nodesLoading={presets.isPending}
          nodesError={presets.error}
          onRetryNodes={() => void presets.refetch()}
          nodeHint="先在另一台 VPS 创建支持中转落地的节点或隐藏中转节点"
        />
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" disabled={unchanged} busy={save.busy} busyText="正在实测并下发…">
            保存并切换出口
          </Button>
          {save.error && <span className="text-meta text-[var(--weir-bad-ink)]">{save.error}</span>}
        </div>
        {receipt?.kind === "pending" && (
          <Notice tone={receipt.pending.status === "failed" ? "bad" : "info"}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="min-w-0 break-words">
                <strong>新出口待验证（原出口保持不变）</strong>
                {receipt.pending.reason ? `：${receipt.pending.reason}` : ""}
              </span>
              <TextLink render={<Link to={`/proxies?gate=${node.gate_id}`} />} className="whitespace-nowrap">
                前往落地代理查看任务
              </TextLink>
            </div>
          </Notice>
        )}
        {receipt?.kind === "applied" && (
          <Notice tone={receipt.warnings.length > 0 ? "warn" : "ok"}>
            <div className="stack-tight">
              <div><strong>实测：</strong>{receipt.probeSummary}</div>
              <div><strong>下发：</strong>{receipt.applySummary}</div>
              {receipt.warnings.map((w, idx) => (
                <div key={idx} className="text-meta">{w}</div>
              ))}
            </div>
          </Notice>
        )}
      </Form>
    </InsetGroup>
  );
}

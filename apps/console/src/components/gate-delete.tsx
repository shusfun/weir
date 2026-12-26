import { useRef, useState, useSyncExternalStore } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, ChevronDown, Clock, ShieldOff, Trash2 } from "lucide-react";
import {
  Badge, Button, CopyField, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle,
  Field, Form, Input, Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger, Notice, SectionHeader, StatusLamp, TextLink, useConfirm,
} from "@weir/ui";
import { api } from "../api";
import { useLiveRefetch, useQuery } from "../lib/query";
import { useFormAction, useRowAction } from "../lib/action";
import type { Gate } from "../lib/core";
import { date } from "../lib/models";
import { useConsoleContext } from "../lib/console-context";
import { ObjectLink } from "./object-link";
import { State } from "./feedback";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";

interface DeleteObject { id: number; name: string }
interface DeleteImpact {
  nodes: DeleteObject[];
  chains: DeleteObject[];
  exits: DeleteObject[];
  blocked_exits: DeleteObject[];
  pinned_exits?: DeleteObject[];
  routes: number[];
  users: number[];
  links: number[];
  credentials: number[];
  certificates: DeleteObject[];
  laya: boolean;
  online?: boolean;
  colocated?: boolean;
  ever_seen?: boolean;
  require_confirm_name?: boolean;
  will_revoke?: boolean;
  will_stop_laya?: boolean;
  sub_sources?: DeleteObject[];
  edge_feeds?: DeleteObject[];
  default_fetch_gate?: boolean;
  public_layers_fetch_gate?: boolean;
  pending_tasks?: number;
  cf_dns_hostname?: string;
  uninstall_command?: string;
  verify_stop_command?: string;
  verify_log_command?: string;
  notes?: string[];
}

interface DeletePreview {
  preview_token: string;
  expires_at?: string;
  impact: DeleteImpact;
}

interface DeleteResult {
  deleted?: boolean;
  impact?: DeleteImpact;
  warnings?: string[];
  tombstone_id?: number;
  waiting_confirm?: boolean;
  uninstall_command?: string;
  verify_stop_command?: string;
  verify_log_command?: string;
}

function isColocatedDuplicateNote(note: string): boolean {
  return (
    note.includes("整机卸载") ||
    note.includes("重新启用本机执行端") ||
    note.includes("本机执行端运行在控制中心进程内") ||
    note.includes("weir-helper.service")
  );
}

interface TombstoneStatus {
  id: number;
  gate_id: number;
  name: string;
  revoked_at?: string | null;
  last_rejected_at?: string | null;
  rejected: boolean;
  status?: "pending" | "rejected";
}

interface GateDeleteSession {
  key: number;
  gate: Gate;
  onDeleted?: () => void;
}

let gateDeleteSession: GateDeleteSession | null = null;
let gateDeleteSeq = 0;
const gateDeleteListeners = new Set<() => void>();

function notifyGateDeleteStore() {
  for (const listener of gateDeleteListeners) listener();
}

function subscribeGateDeleteStore(listener: () => void) {
  gateDeleteListeners.add(listener);
  return () => {
    gateDeleteListeners.delete(listener);
  };
}

function getGateDeleteSnapshot() {
  return gateDeleteSession;
}

export function openGateDelete(gate: Gate, onDeleted?: () => void) {
  gateDeleteSeq += 1;
  gateDeleteSession = { key: gateDeleteSeq, gate, onDeleted };
  notifyGateDeleteStore();
}

export function closeGateDelete() {
  if (gateDeleteSession === null) return;
  gateDeleteSession = null;
  notifyGateDeleteStore();
}

// 顶层宿主挂载删除弹窗，避免底层 gates 列表刷新或详情抽屉关闭把结果页与墓碑轮询一并卸载。
export function GateDeleteHost() {
  const session = useSyncExternalStore(subscribeGateDeleteStore, getGateDeleteSnapshot, getGateDeleteSnapshot);
  if (!session) return null;
  return <GateDelete key={session.key} gate={session.gate} close={closeGateDelete} onDeleted={session.onDeleted} />;
}

export function GateLifecycle({
  gate,
  size = "sm",
  onDeleted,
}: {
  gate: Gate;
  size?: "sm" | "default";
  onDeleted?: () => void;
}) {
  const confirm = useConfirm();
  const action = useRowAction<number>({ invalidate: [["gates"], ["nodes"], ["local-gate"]] });

  return (
    <Menu>
      <MenuTrigger
        render={
          <Button
            size={size}
            variant="outline"
            disabled={action.isBusy()}
            busy={action.isBusy(gate.id)}
            busyText="处理中…"
            className="[&_svg]:transition-transform [&_svg]:duration-[var(--weir-spring-dur)] [&_svg]:ease-[var(--weir-spring)] data-[popup-open]:[&_svg:last-child]:rotate-180"
          />
        }
      >
        <span>更多操作</span>
        <ChevronDown />
      </MenuTrigger>
      <MenuContent align="end">
        {gate.status === "active" && (
          <>
            <MenuItem
              className="text-[var(--weir-bad-ink)] [&_svg]:!text-[var(--weir-bad-ink)]"
              onClick={async () => {
                if (
                  await confirm({
                    title: `停用身份（撤销）「${gate.name}」？`,
                    description: "VPS 得知撤销后会立即停止托管内核，重启后也不会恢复。当前失联时无法确认服务已经停止。",
                    confirmText: "停用身份",
                    tone: "danger",
                  })
                ) {
                  await action.run(gate.id, () => api(`/admin/gates/${gate.id}/revoke`, "POST", {}), "身份已撤销");
                }
              }}
            >
              <ShieldOff />
              停用身份（撤销）
            </MenuItem>
            <MenuSeparator />
          </>
        )}
        <MenuItem
          className="text-[var(--weir-bad-ink)] [&_svg]:!text-[var(--weir-bad-ink)]"
          onClick={() => openGateDelete(gate, onDeleted)}
        >
          <Trash2 />
          {gate.status === "active" ? "撤销并删除 VPS" : "删除 VPS"}
        </MenuItem>
      </MenuContent>
    </Menu>
  );
}

const refreshKeys = [
  "gates", "nodes", "exits", "routes", "users", "links",
  "node-catalog", "certs", "laya", "local-gate", "subscription-sources", "cloudflare-settings",
] as const;

function GateDelete({ gate, close, onDeleted }: { gate: Gate; close: () => void; onDeleted?: () => void }) {
  const client = useQueryClient();
  const { masked } = usePrivacy();
  const [confirmName, setConfirmName] = useState("");
  const [result, setResult] = useState<DeleteResult | null>(null);
  const notifiedDeleted = useRef(false);
  const notifyDeletedOnce = () => {
    if (notifiedDeleted.current) return;
    notifiedDeleted.current = true;
    onDeleted?.();
  };

  const q = useQuery({
    queryKey: ["gate-delete-preview", gate.id],
    enabled: !result,
    queryFn: () => api(`/admin/gates/${gate.id}/delete-preview`, "POST", {}) as Promise<DeletePreview>,
    staleTime: 0,
    refetchOnWindowFocus: false,
  });

  const p = q.data?.impact;
  const requireName = Boolean(p?.require_confirm_name ?? p?.ever_seen);
  const nameMatches = !requireName || confirmName === gate.name;

  const action = useFormAction(
    () => {
      const payload: { preview_token?: string; confirm_name?: string } = {
        preview_token: q.data?.preview_token,
      };
      if (requireName) payload.confirm_name = confirmName;
      return api(`/admin/gates/${gate.id}`, "DELETE", payload) as Promise<DeleteResult>;
    },
    {
      fields: { gate_delete_confirm_name_mismatch: "confirm_name" },
      onSuccess: async (value) => {
        setResult(value);
        notifyDeletedOnce();
        await Promise.all(refreshKeys.map((key) => client.invalidateQueries({ queryKey: [key] })));
        const nextIsColocated = Boolean(value.impact?.colocated ?? p?.colocated ?? gate.colocated);
        const nextCmd = nextIsColocated ? "" : (value.uninstall_command || p?.uninstall_command || "");
        const nextVerifyCmd = value.verify_stop_command || p?.verify_stop_command || "";
        const nextVerifyLogCmd = nextIsColocated ? "" : (value.verify_log_command || p?.verify_log_command || "");
        if (!value.waiting_confirm && !value.warnings?.length && !nextCmd && !nextVerifyCmd && !nextVerifyLogCmd && !nextIsColocated) {
          close();
        }
      },
    },
  );

  const tombstoneId = result?.tombstone_id;
  const shouldPollTombstone = Boolean(result && result.waiting_confirm && tombstoneId);
  const tombstoneInterval = useLiveRefetch<TombstoneStatus>(
    (query) => (query.state.data?.rejected ? false : 2500),
    15_000,
  );
  const tombstone = useQuery({
    queryKey: ["gate-tombstone", tombstoneId],
    enabled: shouldPollTombstone,
    queryFn: () => api(`/admin/gates/tombstones/${tombstoneId}`) as Promise<TombstoneStatus>,
    refetchInterval: tombstoneInterval,
    refetchOnWindowFocus: false,
  });

  useConsoleContext({
    object: { type: "gate", id: gate.id, name: gate.name },
    dialog: { title: p?.will_revoke ? "撤销并删除 VPS" : "删除 VPS" },
  });

  const isColocated = Boolean(result?.impact?.colocated ?? p?.colocated ?? gate.colocated);
  const cmd = isColocated ? "" : (result?.uninstall_command || p?.uninstall_command || "");
  const verifyCmd = result?.verify_stop_command || p?.verify_stop_command || "";
  const verifyLogCmd = isColocated ? "" : (result?.verify_log_command || p?.verify_log_command || "");
  const rawResultNotes = result?.impact?.notes ?? p?.notes ?? [];
  const resultNotes = isColocated
    ? rawResultNotes.filter((note) => !isColocatedDuplicateNote(note))
    : rawResultNotes;
  const previewNotes = p?.colocated
    ? (p.notes ?? []).filter((note) => !isColocatedDuplicateNote(note))
    : (p?.notes ?? []);
  const waitingColocatedReject = isColocated && shouldPollTombstone && !tombstone.data?.rejected;
  const finishClose = () => {
    if (result) notifyDeletedOnce();
    close();
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !action.busy && finishClose()}>
      <DialogContent size="lg">
        <DialogTitle>{p?.will_revoke ? `撤销并删除「${gate.name}」` : `删除「${gate.name}」`}</DialogTitle>
        <DialogDescription>
          {p?.will_revoke
            ? "将在同一次操作中吊销设备身份、停止在线内核并删除控制中心记录；已有订阅令牌保留。"
            : "先核对影响再确认删除。已有订阅令牌保留，已删除节点的凭据将立即失效。"}
        </DialogDescription>

        {result ? (
          <div className="stack">
            <Notice tone={result.warnings?.length ? "warn" : "ok"}>
              <span className="block font-medium">VPS「{gate.name}」已从中心删除。</span>
              {result.warnings?.length ? (
                <ul className="mt-1 mb-0 list-disc pl-5 text-meta">
                  {result.warnings.map((w, idx) => <li key={idx}>{w}</li>)}
                </ul>
              ) : null}
            </Notice>

            {(isColocated || resultNotes.length > 0) && (
              <Notice tone="info">
                {isColocated && (
                  <span className="block">
                    {waitingColocatedReject ? (
                      <>
                        当前 VPS 与控制中心部署在同一主机，已隐藏整机卸载命令以免误删控制中心与本地数据。正在等待本机执行端触发 403 拦截并停止托管内核；确认停止或需要恢复时，可前往{" "}
                        <TextLink render={<Link to="/ops/observe?tab=resources" onClick={finishClose} />}>运行观测 → 本机与中心资源</TextLink>{" "}
                        操作。
                      </>
                    ) : (
                      <>
                        当前 VPS 与控制中心部署在同一主机，已隐藏整机卸载命令以免误删控制中心与本地数据。如需重新启用本机节点能力，请前往{" "}
                        <TextLink render={<Link to="/ops/observe?tab=resources" onClick={finishClose} />}>运行观测 → 本机与中心资源</TextLink>{" "}
                        一键重启用。
                      </>
                    )}
                  </span>
                )}
                {resultNotes.length > 0 && (
                  <ul className={isColocated ? "mt-1 mb-0 list-disc pl-5 text-meta" : "m-0 list-disc pl-5 text-meta"}>
                    {resultNotes.map((note, idx) => <li key={idx}>{note}</li>)}
                  </ul>
                )}
              </Notice>
            )}

            {shouldPollTombstone && (
              <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3">
                {tombstone.error ? (
                  <Notice tone="warn">设备撤销回执轮询失败：{tombstone.error instanceof Error ? tombstone.error.message : String(tombstone.error)}</Notice>
                ) : tombstone.data?.rejected ? (
                  <div className="flex items-start gap-2 text-[var(--weir-ok-ink)]">
                    <CheckCircle2 className="mt-0.5 size-4 shrink-0" />
                    <div className="min-w-0 text-body">
                      <strong className="block">已拦截设备重连并下发撤销响应（403）</strong>
                      <small className="block text-[var(--weir-ink-3)]">设备收到 403 拒绝响应后会尝试自动停止托管内核（不自动卸载控制中心或其他服务）；如需手动确认执行端是否已停核，请登录对应主机运行下方只读状态检查命令。</small>
                      {tombstone.data.last_rejected_at && (
                        <small className="block text-[var(--weir-ink-3)]">最近拦截于 {date(tombstone.data.last_rejected_at)}</small>
                      )}
                    </div>
                  </div>
                ) : (
                  <div className="flex items-start gap-2 text-[var(--weir-warn-ink)]">
                    <Clock className="mt-0.5 size-4 shrink-0" />
                    <div className="min-w-0 text-body">
                      <strong className="block">正在等待设备触发撤销拦截…</strong>
                      <small className="block text-[var(--weir-ink-3)]">设备下次心跳或请求时将收到 403 撤销响应（可关闭窗口）。</small>
                    </div>
                  </div>
                )}
              </div>
            )}

            {(verifyCmd || (!isColocated && verifyLogCmd)) && (
              <div className="stack-tight">
                <span className="text-meta text-[var(--weir-ink-2)]">
                  {isColocated
                    ? "单机版托管内核运行在 weir-helper.service 进程树内（由控制中心进程直接拉起），如需确认本机是否已停止托管内核，可运行下方只读状态检查命令（不会修改或删除中心与本地数据）："
                    : "托管内核运行在 weir-helper.service 进程树内（weir-gate.service 为常驻代理进程）。如需确认执行端是否已停止托管内核或核对拦截日志，可登录对应主机运行下方只读检查命令（不会修改或删除中心与本地数据）："}
                </span>
                {verifyCmd && <CopyField label="核查托管内核进程树（只读）" value={verifyCmd} displayValue={maskSensitiveText(verifyCmd, masked)} />}
                {!isColocated && verifyLogCmd && <CopyField label="核查撤销拦截日志（只读）" value={verifyLogCmd} displayValue={maskSensitiveText(verifyLogCmd, masked)} />}
              </div>
            )}

            {!isColocated && cmd && (
              <div className="stack-tight">
                <Notice tone="warn">
                  仅当需要将本 VPS 连同代理执行端彻底从远程主机移除时才运行下方卸载命令；命令包含 <code className="font-mono">--purge</code>，会清除该执行端配置与本地数据。
                </Notice>
                <CopyField label="彻底卸载远程 VPS 服务命令" value={cmd} displayValue={maskSensitiveText(cmd, masked)} />
              </div>
            )}
          </div>
        ) : !p ? (
          <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} />
        ) : (
          <Form
            busy={action.busy}
            errors={action.errors}
            onSubmit={() => {
              if (!q.isFetching && nameMatches) void action.submit();
            }}
          >
            <div className="stack">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge variant="status" tone={p.online ? "ok" : "warn"}>
                  <StatusLamp size="sm" tone={p.online ? "ok" : "warn"} />
                  {p.online ? "在线" : "离线"}
                </Badge>
                {p.colocated && <Badge variant="soft" tone="info">中心同机本机执行端</Badge>}
                {p.will_revoke && <Badge variant="soft" tone="warn">将同时撤销设备身份</Badge>}
                {p.ever_seen && !p.online && <Badge variant="soft" tone="neutral">曾经上线过</Badge>}
              </div>

              <Notice tone="warn">
                将删除 {p.nodes.length} 个节点、{p.chains.length} 条链式、{p.exits.length} 个出口、{p.routes.length} 条分流规则及 {p.credentials.length} 份凭据，并更新 {p.users.length} 个用户授权与 {p.links.length} 条订阅的选用列表。
              </Notice>

              {p.colocated && (
                <Notice tone="info">
                  这是中心同机执行端，删除后将隐藏整机卸载命令以免误删控制中心与本地数据；如需重新启用，请前往{" "}
                  <TextLink render={<Link to="/ops/observe?tab=resources" onClick={finishClose} />}>运行观测 → 本机与中心资源</TextLink>。
                </Notice>
              )}

              {(p.will_stop_laya || p.laya) && (
                <Notice tone="warn">Laya 当前部署或绑定在此 VPS，删除时将停用 Laya 并解除设备绑定；重新选择设备并验证后才能启用。</Notice>
              )}

              {p.default_fetch_gate && (
                <Notice tone="warn">此 VPS 当前是订阅源的「默认拉取 VPS」，删除后将自动清除该默认设置并改由其他在线 VPS 或中心接替。</Notice>
              )}

              {p.public_layers_fetch_gate && (
                <Notice tone="warn">公开数据图层的代拉 VPS 会被清除。</Notice>
              )}

              {(p.sub_sources?.length ?? 0) > 0 && (
                <div>
                  <SectionHeader flush title={`解除订阅源指定拉取绑定（${p.sub_sources!.length}）`} />
                  <ul className="m-0 mt-1 flex flex-wrap gap-1.5 list-none p-0">
                    {p.sub_sources!.map((s) => (
                      <li key={s.id}>
                        <Badge variant="soft" tone="neutral"><ObjectLink to={{ type: "source", id: s.id }}>{s.name}</ObjectLink></Badge>
                      </li>
                    ))}
                  </ul>
                </div>
              )}

              {(p.edge_feeds?.length ?? 0) > 0 && (
                <div>
                  <SectionHeader flush title={`停用并解除优选源抓取绑定（${p.edge_feeds!.length}）`} />
                  <ul className="m-0 mt-1 flex flex-wrap gap-1.5 list-none p-0">
                    {p.edge_feeds!.map((f) => (
                      <li key={f.id}>
                        <Badge variant="soft" tone="neutral">{f.name}</Badge>
                      </li>
                    ))}
                  </ul>
                </div>
              )}

              {(p.pending_tasks ?? 0) > 0 && (
                <Notice tone="warn">这台 VPS 上还有 {p.pending_tasks} 个进行中或待执行的后台任务，删除后将被取消或标记为失效。</Notice>
              )}

              {p.cf_dns_hostname && (
                <Notice tone="info">
                  关联 Cloudflare DNS 记录：<code className="font-mono">{p.cf_dns_hostname}</code>。删除此 VPS 后将自动尝试清理该 DNS 记录；若清理失败，可前往{" "}
                  <TextLink render={<Link to="/system?tab=domain&setting=cloudflare" onClick={finishClose} />}>Cloudflare 设置</TextLink> 手动清理遗留记录。
                </Notice>
              )}

              {previewNotes.length > 0 && (
                <Notice tone="info">
                  <ul className="m-0 list-disc pl-5">
                    {previewNotes.map((note, idx) => <li key={idx}>{note}</li>)}
                  </ul>
                </Notice>
              )}

              {p.nodes.length > 0 && (
                <div>
                  <SectionHeader flush title="删除节点" />
                  <div className="mt-1 flex flex-wrap gap-2">
                    {p.nodes.map((n) => <ObjectLink key={n.id} to={{ type: "node", id: n.id }}>{n.name}</ObjectLink>)}
                  </div>
                </div>
              )}

              {p.chains.length > 0 && (
                <div>
                  <SectionHeader flush title="删除链式" />
                  <div className="mt-1 flex flex-wrap gap-2 text-meta">
                    {p.chains.map((n) => <span key={n.id}>{n.name} · #{n.id}</span>)}
                  </div>
                </div>
              )}

              {p.certificates.length > 0 && (
                <div>
                  <SectionHeader flush title="保留证书并解除 VPS 绑定" />
                  <Notice tone="warn">保留证书编号、材料与其他节点的引用。原 VPS 的申请、续签和本机私钥访问停止。</Notice>
                  <div className="mt-1 flex flex-wrap gap-2">
                    {p.certificates.map((cert) => <ObjectLink key={cert.id} to={{ type: "cert", id: cert.id }}>{cert.name}</ObjectLink>)}
                  </div>
                </div>
              )}

              {p.blocked_exits.length > 0 && (
                <div>
                  <SectionHeader flush title="其他 VPS 上的落地引用" />
                  <Notice tone="warn">以下出口保留编号，改为拦截全部匹配流量。请另行选择可用落地。</Notice>
                  <div className="mt-1 flex flex-wrap gap-2">
                    {p.blocked_exits.map((e) => <ObjectLink key={e.id} to={{ type: "exit", id: e.id }}>{e.name}</ObjectLink>)}
                  </div>
                </div>
              )}

              {(p.pinned_exits?.length ?? 0) > 0 && (
                <div>
                  <SectionHeader flush title="保留单源出口并转为待重绑" />
                  <Notice tone="warn">以下单源出口将保留编号、凭据、到期时间与财务备注，解除与本 VPS 的绑定并自动停用；重新绑定其他入口 VPS 或改为不限制后即可恢复使用。</Notice>
                  <div className="mt-1 flex flex-wrap gap-2">
                    {p.pinned_exits!.map((e) => <ObjectLink key={e.id} to={{ type: "exit", id: e.id }}>{e.name}</ObjectLink>)}
                  </div>
                </div>
              )}

              {p.users.length > 0 && (
                <p className="m-0 flex flex-wrap items-center gap-1.5 text-meta">
                  <span>受影响用户：</span>
                  {p.users.map((id) => <ObjectLink key={id} to={{ type: "user", id }}>#{id}</ObjectLink>)}
                </p>
              )}

              {p.links.length > 0 && (
                <p className="m-0 flex flex-wrap items-center gap-1.5 text-meta">
                  <span>受影响订阅：</span>
                  {p.links.map((id) => <ObjectLink key={id} to={{ type: "link", id }}>#{id}</ObjectLink>)}
                </p>
              )}

              {!p.colocated && p.uninstall_command && (
                <div className="stack-tight">
                  <span className="text-meta text-[var(--weir-ink-2)]">
                    彻底卸载远程 VPS 服务命令（仅需移除整台远程执行端时使用，含 <code className="font-mono">--purge</code> 会清除配置与本地数据；删除后仍可在结果页复制）：
                  </span>
                  <CopyField label="彻底卸载远程 VPS 服务命令" value={p.uninstall_command} displayValue={maskSensitiveText(p.uninstall_command, masked)} />
                </div>
              )}

              {requireName && (
                <Field
                  label={`输入 VPS 名称「${gate.name}」确认删除`}
                  name="confirm_name"
                  required
                  hint="此 VPS 曾经上线过，需精确输入完整名称以防止误删在线或已接入设备。"
                  customError={confirmName && !nameMatches ? `名称须与「${gate.name}」完全一致` : ""}
                >
                  <Input
                    required
                    autoComplete="off"
                    placeholder={gate.name}
                    value={confirmName}
                    onChange={(e) => setConfirmName(e.target.value)}
                  />
                </Field>
              )}
            </div>

            <DialogFooter error={action.error}>
              <Button type="button" variant="outline" disabled={action.busy} onClick={finishClose}>取消</Button>
              <Button type="button" variant="outline" disabled={action.busy} busy={q.isFetching} onClick={() => void q.refetch()}>重新预览</Button>
              <Button
                type="submit"
                variant="destructive"
                disabled={!p || q.isFetching || !nameMatches}
                busy={action.busy}
                busyText="正在删除…"
                className="max-sm:w-full"
              >
                {p?.will_revoke ? "撤销并删除" : "删除 VPS"}
              </Button>
            </DialogFooter>
          </Form>
        )}

        {result && (
          <DialogFooter>
            <Button onClick={finishClose}>关闭</Button>
          </DialogFooter>
        )}
      </DialogContent>
    </Dialog>
  );
}

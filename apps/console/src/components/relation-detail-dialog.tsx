// 关系视图可寻址详情弹窗（?sel=），窄屏自动切换为底部抽屉。
// 统一使用 objectHref / ObjectLink 跳转对象真实归宿页；观测缺失一律显示「未知」。
import { Badge, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, OverlayBody, Sparkline } from "@weir/ui";
import { useNavigate } from "react-router-dom";
import { formatByteRate } from "../lib/format-rate";
import { pickExitProbe } from "../lib/exit-probe-pick";
import { liveReasonText, placeText, type LiveStore, type Series } from "../lib/linkmap";
import { bytes, date } from "../lib/models";
import { objectHref } from "../lib/objects";
import { formatAddr, formatDisplayIP, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { exitKindName, probeText } from "./chain-exit";
import { NodeAccess } from "./node-access";
import { ObjectLink } from "./object-link";
import {
  formatBindingStatus, formatPriorityTag,
  type RelationClient, type RelationExit, type RelationGate, type RelationGraphData, type RelationNode,
} from "./relation-model";

function KvRow({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <>
      <dt className="leading-[var(--weir-leading-body)] text-[var(--weir-ink-3)]">{k}</dt>
      <dd className="min-w-0 break-words leading-[var(--weir-leading-body)]">{children}</dd>
    </>
  );
}

function LiveRateBlock({ series, rate, reason }: { series?: Series; rate: number | null; reason?: string }) {
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-[var(--weir-gap-9)]">
      <strong className="font-[family-name:var(--weir-mono)] leading-[var(--weir-leading-body)] tabular-nums">
        {rate === null ? "未知" : formatByteRate(rate)}
      </strong>
      {rate === null && reason && <small className="text-[var(--weir-warn-ink)]">{reason}</small>}
      {series && series.v.length > 0 && (
        <span className="inline-flex h-[var(--weir-gap-21)] shrink-0 items-center overflow-hidden">
          <Sparkline
            values={series.v}
            label="近 5 分钟速率走势"
            tone={rate === null ? "warn" : "info"}
            className="h-full w-auto max-w-[var(--weir-spark-w)] overflow-hidden"
          />
        </span>
      )}
    </div>
  );
}

const pct = (v: unknown) => (typeof v === "number" ? `${v.toFixed(1)}%` : "未知");
const sizeText = (v: unknown) => (typeof v === "number" ? bytes(v) : "未知");

export function RelationDetailDialog({
  graph,
  store,
  selectedKey,
  onClose,
  onFilterGate,
}: {
  graph: RelationGraphData;
  store?: LiveStore;
  selectedKey: string | null;
  onClose: () => void;
  onFilterGate?: (gateId: number) => void;
}) {
  const navigate = useNavigate();
  const { masked } = usePrivacy();

  const kind = selectedKey ? selectedKey.slice(0, 2) : "";
  const id = selectedKey ? selectedKey.slice(2) : "";

  let client: RelationClient | undefined;
  let gate: RelationGate | undefined;
  let node: RelationNode | undefined;
  let exit: RelationExit | undefined;

  if (kind === "c:") client = graph.clients.find((c) => c.id === id);
  else if (kind === "g:") gate = graph.gates.find((g) => String(g.id) === id);
  else if (kind === "n:") {
    for (const g of graph.gates) {
      const found = g.nodes.find((n) => n.id === id);
      if (found) {
        gate = g;
        node = found;
        break;
      }
    }
  } else if (kind === "x:") exit = graph.exits.find((x) => x.id === id);

  const open = Boolean(client || gate || node || exit);
  if (!open) return null;

  const isRealtime = graph.mode === "realtime";
  const isAdmin = graph.admin;

  let title = "关系详情";
  let subtitle = "";
  let jumpHref: string | undefined;
  let jumpLabel = "打开对象详情";
  let badges: React.ReactNode = null;
  let body: React.ReactNode = null;

  if (client) {
    const g = client.gateId !== undefined ? graph.gates.find((item) => item.id === client!.gateId) : undefined;
    const x = client.exitId ? graph.exits.find((item) => item.id === client!.exitId) : undefined;
    title = client.label;
    subtitle = client.sub;
    badges = (
      <div className="flex flex-wrap gap-1.5">
        {client.routeKind === "chain" && <Badge variant="soft" tone="info">用户链式 #0</Badge>}
        {!client.hasCredential && <Badge variant="soft" tone="neutral">已授权 · 未建凭据</Badge>}
        {!client.enabled && <Badge variant="soft" tone="neutral">已停用</Badge>}
      </div>
    );
    if (isAdmin && client.objectRef) {
      jumpHref = objectHref(client.objectRef);
      jumpLabel = client.objectRef.type === "link" ? "查看订阅链接" : "查看用户详情";
    }
    body = (
      <dl className="grid grid-cols-[6rem_1fr] gap-x-3 gap-y-2 text-meta">
        {isAdmin && client.userName && (
          <KvRow k="所属用户">
            {client.userId ? <ObjectLink to={{ type: "user", id: client.userId, name: client.userName }} /> : client.userName}
          </KvRow>
        )}
        {client.linkName && (
          <KvRow k="订阅链接">
            {isAdmin && client.linkId && client.userId
              ? <ObjectLink to={{ type: "link", id: client.linkId, owner: client.userId, name: client.linkName }} />
              : client.linkName}
          </KvRow>
        )}
        {g && (isAdmin || g.name?.trim()) && (
          <KvRow k="入口 VPS">
            {isAdmin ? <ObjectLink to={{ type: "gate", id: g.id, name: g.name }} /> : g.name}
          </KvRow>
        )}
        {client.nodeName && (
          <KvRow k="入口节点">
            {isAdmin && client.nodeId ? <ObjectLink to={{ type: "node", id: client.nodeId, name: client.nodeName }} /> : client.nodeName}
          </KvRow>
        )}
        <KvRow k="路由方式">
          {client.routeKind === "chain"
            ? `自建链式代理「${client.chainName || "未命名"}」 ${formatPriorityTag(client.priority ?? 0)}`
            : client.routeKind === "nodechain"
              ? `节点链式代理 ${formatPriorityTag(client.priority ?? 1_000_000)}`
              : client.routeKind === "grant"
                ? "已授权接入"
                : `默认出口 ${formatPriorityTag(client.priority ?? 1_000_000)}`}
        </KvRow>
        {x && (
          <KvRow k="当前出口">
            {isAdmin && x.exitRef ? <ObjectLink to={{ type: "exit", id: x.exitRef, name: x.label }} /> : x.label}
          </KvRow>
        )}
        {isRealtime && (
          <KvRow k="实时速率">
            <LiveRateBlock
              series={store?.paths.get(client.id)}
              rate={client.rate}
              reason={client.staleReason ?? (graph.range !== "live" ? "非实时窗口暂不计算历史速率" : store && client.gateId ? liveReasonText(store, client.gateId, g?.online) : undefined)}
            />
          </KvRow>
        )}
        {isRealtime && (
          <KvRow k="今天流量">
            <span className="font-[family-name:var(--weir-mono)] tabular-nums">
              {client.todayBytes === null ? "未知" : bytes(client.todayBytes)}
            </span>
          </KvRow>
        )}
        {!isAdmin && (graph.rawMap?.hidden_rules ?? 0) > 0 && (
          <KvRow k="分流提示">
            <span className="text-[var(--weir-ink-3)]">入口上有 {graph.rawMap?.hidden_rules} 条管理员分流规则，部分网站可能经其他出口出去。</span>
          </KvRow>
        )}
      </dl>
    );
  } else if (node && gate) {
    title = node.name;
    subtitle = `${gate.name} · ${node.role === "relay" ? "隐藏中转节点" : `${node.protocol}${node.port ? `:${node.port}` : ""}`}`;
    badges = (
      <div className="flex flex-wrap gap-1.5">
        {node.role === "relay" && <Badge variant="soft" tone="info">隐藏中转</Badge>}
        {!node.enabled && <Badge variant="soft" tone="neutral">已停用</Badge>}
      </div>
    );
    if (isAdmin && node.rawId) {
      jumpHref = objectHref({ type: "node", id: node.rawId, name: node.name });
      jumpLabel = "查看节点详情";
    }
    const relatedRules = graph.edges.filter((e) => e.kind === "rule" && e.fromId === node!.id);
    const relatedClients = graph.edges.filter((e) => e.fromKind === "client" && e.toId === node!.id).length;
    body = (
      <div className="stack gap-3">
        <dl className="grid grid-cols-[6rem_1fr] gap-x-3 gap-y-2 text-meta">
          <KvRow k="所属 VPS">
            {isAdmin ? <ObjectLink to={{ type: "gate", id: gate.id, name: gate.name }} /> : gate.name}
          </KvRow>
          <KvRow k="协议与端口">
            <span className="font-[family-name:var(--weir-mono)]">
              {node.role === "relay" || !node.port ? "内部 UoT 中转" : `${node.protocol} · ${node.network ?? "—"} · ${node.port}`}
            </span>
          </KvRow>
          {node.kernel && <KvRow k="运行内核">{node.kernel}</KvRow>}
          <KvRow k="关联客户端">{relatedClients} 条</KvRow>
          {isRealtime && (
            <KvRow k="当前速率">
              <strong className="font-[family-name:var(--weir-mono)] tabular-nums">{node.rate === null ? "未知" : formatByteRate(node.rate)}</strong>
              {node.rate === null && node.staleReason && <small className="ml-2 text-[var(--weir-warn-ink)]">{node.staleReason}</small>}
            </KvRow>
          )}
        </dl>
        {isAdmin && node.raw && <NodeAccess ports={node.raw.ports} reach={node.raw.reach} compact />}
        {relatedRules.length > 0 && (
          <div className="stack gap-1.5">
            <strong className="text-meta font-semibold">命中此节点的分流规则</strong>
            <div className="flex flex-wrap gap-1.5">
              {relatedRules.map((rl) => (
                <Badge key={rl.id} variant="soft" tone={rl.failed ? "bad" : "warn"}>
                  {rl.label || `规则 ${formatPriorityTag(rl.priority)}`}
                </Badge>
              ))}
            </div>
          </div>
        )}
      </div>
    );
  } else if (gate) {
    const raw = gate.raw;
    const h = raw?.host ?? {};
    title = gate.name?.trim() || gate.city || "入口节点";
    subtitle = gate.name?.trim() ? gate.city : "";
    badges = (
      <Badge variant="status" tone={gate.stale ? "warn" : gate.online ? "ok" : "neutral"}>
        {gate.stale ? "数据中断" : gate.online ? "在线" : "离线"}
      </Badge>
    );
    if (isAdmin) {
      jumpHref = objectHref({ type: "gate", id: gate.id, name: gate.name });
      jumpLabel = "查看 VPS 详情";
    }
    body = (
      <div className="stack gap-3">
        <dl className="grid grid-cols-[6rem_1fr] gap-x-3 gap-y-2 text-meta">
          <KvRow k="位置">{raw ? placeText(raw.place) : gate.city}</KvRow>
          {isAdmin && raw?.place.org && <KvRow k="运营商">{raw.place.org}{raw.place.asn ? ` · AS${raw.place.asn}` : ""}</KvRow>}
          {isAdmin && raw?.place.ip && <KvRow k="地址"><span className="font-[family-name:var(--weir-mono)]">{formatDisplayIP(raw.place.ip, masked)}</span></KvRow>}
          {isRealtime && isAdmin && (
            <KvRow k="网卡速率">
              <LiveRateBlock
                series={store?.nets.get(gate.id)}
                rate={gate.stale || !store || graph.range !== "live" ? null : store.smooth(store.nets.get(gate.id))}
                reason={gate.staleReason ?? (graph.range !== "live" ? "非实时窗口暂不计算历史速率" : store ? liveReasonText(store, gate.id, gate.online) : undefined)}
              />
            </KvRow>
          )}
          {isAdmin && raw && (
            <>
              <KvRow k="CPU / 负载">{pct(h.cpu_percent)} · {typeof h.load1 === "number" ? h.load1.toFixed(2) : "未知"}</KvRow>
              <KvRow k="内存">{sizeText(h.mem_used)} / {sizeText(h.mem_total)}</KvRow>
              <KvRow k="磁盘">{sizeText(h.disk_used)} / {sizeText(h.disk_total)}</KvRow>
              <KvRow k="配置状态">
                {raw.state === "applied" ? "已生效" : raw.state === "pending" ? "待生效" : raw.state === "failed" ? `失败：${raw.last_error ? maskSensitiveText(raw.last_error, masked) : "未知"}` : raw.state ?? "未知"}
              </KvRow>
              <KvRow k="内核">{Object.entries(raw.kernels ?? {}).map(([k, v]) => `${k} ${v}`).join("、") || "未知"}</KvRow>
              <KvRow k="最近心跳">{date(raw.last_seen_at)}</KvRow>
            </>
          )}
        </dl>
        {gate.nodes.length > 0 && (
          <div className="stack gap-1.5">
            <strong className="text-meta font-semibold">节点清单（{gate.nodes.length}）</strong>
            <div className="flex flex-wrap gap-1.5">
              {gate.nodes.map((n) => (
                <Badge key={n.id} variant="soft" tone={n.enabled ? "neutral" : "warn"}>
                  {n.name}{n.role === "relay" ? "（中转）" : ""}{!n.enabled ? " · 已停用" : ""}
                </Badge>
              ))}
            </div>
          </div>
        )}
      </div>
    );
  } else if (exit) {
    const raw = exit.raw;
    const pickedProbe = raw ? pickExitProbe(raw, exit.fromGate) : undefined;
    const fromGate = exit.fromGate !== undefined ? graph.gates.find((g) => g.id === exit!.fromGate) : undefined;
    const toGate = exit.toGate !== undefined ? graph.gates.find((g) => g.id === exit!.toGate) : undefined;
    title = exit.label;
    subtitle = exit.sub || exitKindName[exit.kind] || exit.kind;
    badges = (
      <div className="flex flex-wrap gap-1.5">
        <Badge variant="soft" tone="neutral">{exitKindName[exit.kind] ?? exit.kind}</Badge>
        {exit.tcpOnly && <Badge variant="soft" tone="neutral">仅 TCP</Badge>}
        {exit.failedBinding && <Badge variant="status" tone="bad">验证失败</Badge>}
        {!exit.enabled && <Badge variant="soft" tone="neutral">已停用</Badge>}
      </div>
    );
    if (isAdmin && exit.exitRef) {
      jumpHref = objectHref({ type: "exit", id: exit.exitRef, name: exit.label });
      jumpLabel = "查看落地代理";
    }
    body = (
      <div className="stack gap-3">
        <dl className="grid grid-cols-[6rem_1fr] gap-x-3 gap-y-2 text-meta">
          <KvRow k="类型">{exitKindName[exit.kind] ?? exit.kind}{exit.owner === "self" ? "（用户自建）" : isAdmin ? "" : "（管理员配置）"}</KvRow>
          {fromGate && (isAdmin || fromGate.name?.trim()) && <KvRow k="入口 VPS">{isAdmin ? <ObjectLink to={{ type: "gate", id: fromGate.id, name: fromGate.name }} /> : fromGate.name}</KvRow>}
          {toGate && (isAdmin || toGate.name?.trim()) && <KvRow k="中转目标">{isAdmin ? <ObjectLink to={{ type: "gate", id: toGate.id, name: toGate.name }} /> : toGate.name}</KvRow>}
          {exit.remark && <KvRow k="备注">{maskSensitiveText(exit.remark, masked)}</KvRow>}
          {isAdmin && exit.address && <KvRow k="地址"><span className="font-[family-name:var(--weir-mono)]">{formatAddr(exit.address, masked)}{exit.port ? `:${exit.port}` : ""}</span></KvRow>}
          {raw && <KvRow k="位置">{placeText(raw.place)}</KvRow>}
          {isAdmin && raw?.place.org && <KvRow k="运营商">{raw.place.org}{raw.place.asn ? ` · AS${raw.place.asn}` : ""}</KvRow>}
          {raw && exit.kind !== "direct" && exit.kind !== "block" && (
            <KvRow k="实测">
              {maskSensitiveText(probeText(pickedProbe), masked)}
              {pickedProbe?.at ? ` · ${date(pickedProbe.at)}` : ""}
            </KvRow>
          )}
          {isRealtime && (
            <KvRow k="实时速率">
              <LiveRateBlock
                series={store?.exits.get(exit.id)}
                rate={exit.rate}
                reason={exit.staleReason ?? (graph.range !== "live" ? "非实时窗口暂不计算历史速率" : store && exit.fromGate ? liveReasonText(store, exit.fromGate, fromGate?.online) : undefined)}
              />
            </KvRow>
          )}
        </dl>
        {exit.bindings.length > 0 && (
          <div className="stack gap-1.5">
            <strong className="text-meta font-semibold">各 VPS 生效状态</strong>
            <div className="stack gap-1.5">
              {exit.bindings.map((b, idx) => {
                const gName = graph.gates.find((g) => g.id === b.gate_id)?.name ?? `VPS #${b.gate_id}`;
                const tone = b.status === "applied" ? "ok" : b.status === "failed" ? "bad" : "warn";
                return (
                  <div key={`${b.gate_id}-${idx}`} className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--weir-radius-9)] border border-[var(--weir-line-soft)] px-3 py-2 text-meta">
                    <span className="flex items-center gap-2">
                      <Badge variant="status" tone={tone}>{formatBindingStatus(b.status)}</Badge>
                      <strong>{gName}</strong>
                    </span>
                    <span className="text-fine text-[var(--weir-ink-3)]">{b.reason || (b.verified_at ? date(b.verified_at) : "未知")}</span>
                  </div>
                );
              })}
            </div>
          </div>
        )}
        {raw?.members && raw.members.length > 0 && (
          <div className="stack gap-1.5">
            <strong className="text-meta font-semibold">{raw.group ? "自动测速成员组" : "订阅成员"}</strong>
            <div className="flex flex-wrap gap-1.5">
              {raw.members.map((m, i) => (
                <Badge key={`${m}-${i}`} variant="soft" tone="neutral">{m}</Badge>
              ))}
            </div>
          </div>
        )}
      </div>
    );
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) onClose(); }}>
      <DialogContent className="sm:max-w-[var(--weir-dialog-md)]">
        <DialogHeader>
          {badges}
          <DialogTitle>{title}</DialogTitle>
          {subtitle && <DialogDescription className="font-[family-name:var(--weir-mono)]">{subtitle}</DialogDescription>}
        </DialogHeader>
        <OverlayBody>
          {body}
        </OverlayBody>
        <DialogFooter>
          {gate && onFilterGate && (
            <Button variant="outline" onClick={() => { onFilterGate(gate!.id); onClose(); }}>
              只看此 VPS
            </Button>
          )}
          {jumpHref && (
            <Button variant="default" onClick={() => { onClose(); navigate(jumpHref!); }}>
              {jumpLabel}
            </Button>
          )}
          <Button variant={jumpHref ? "outline" : "default"} onClick={onClose}>关闭</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// 节点详情页（设计稿 BNodeDetail）：对象页头 + 右侧「最近实测」卡；标签页：链路三段（含 CF 优选入口分段表）、凭据、出口、端口与防火墙、记录。
// 实测数据与速率样本缺失时统一写「未知」配中性标签；链路三段只写真实数据（用户数、入口 VPS、出口），读不到的写未知。
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import {
  ActionGroup,
  Badge,
  Button,
  Card,
  InsetGroup,
  Notice,
  ObjectHeader,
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
} from "@weir/ui";
import { FlaskConical, RefreshCw } from "lucide-react";
import { ExitSummary } from "./node-summary";
import { exitKindName, probeText } from "./chain-exit";
import { NodeAccess } from "./node-access";
import { NodeTestControl, nodeTestBlocked, useNodeTest, type NodeEdgeEntry, type NodeWithEdge } from "./node-test";
import { PendingExits } from "./pending-exits";
import { State } from "./feedback";
import { UsageRanking } from "./usage-ranking";
import { isRelayNode, nodeStatus, protocolNames, type Gate, type NodeItem, type NodeTestCheck } from "../lib/core";
import { rateText } from "../lib/linkmap";
import { bytes, date } from "../lib/models";

const securityNames: Record<string, string> = { reality: "REALITY", tls: "TLS" };

const edgeModeNames: Record<string, string> = {
  edge: "仅 CF 优选",
  "edge+direct": "CF 优选 + 直连",
};

function checkValue(c?: NodeTestCheck) {
  if (!c) return { value: "未知", unit: "" };
  if (c.status === "not_applicable") return { value: "不支持", unit: "" };
  if (c.status !== "passed") return { value: c.status === "failed" ? "失败" : "未知", unit: "" };
  return typeof c.latency_ms === "number" && Number.isFinite(c.latency_ms)
    ? { value: String(Math.round(c.latency_ms)), unit: "ms" }
    : { value: "通过", unit: "" };
}

// 右侧的实测卡：点阵光环 + 三个读数（全部数字等宽 tabular-nums 对齐）
function TestCard({ node }: { node: NodeItem }) {
  const t = node.test;
  const tcp = checkValue(t?.tcp);
  const udp = t?.udp?.status === "passed" ? "通过" : t?.udp?.status === "not_applicable" ? "不支持" : t?.udp?.status === "failed" ? "失败" : "未知";
  const dots = Array.from({ length: 5 }, (_, k) =>
    Array.from({ length: 23 + k * 7 }, (_, i) => {
      const a = (i / (23 + k * 7)) * Math.PI * 2;
      return { x: 190 + Math.cos(a) * (19 + k * 23), y: 55 + Math.sin(a) * (9 + k * 9), o: 0.9 - k * 0.15 };
    }),
  ).flat();
  return (
    <Card className="px-[var(--weir-gap-21)] py-[var(--weir-gap-21)]">
      <div className="flex items-center justify-between gap-3">
        <b>最近实测</b>
        <span className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)] tabular-nums">
          {t ? `${new Date(t.at).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false })} · ${t.location === "gate" ? "在 VPS 上" : "在中心"}` : "还没有实测"}
        </span>
      </div>
      <svg viewBox="0 0 381 111" className="my-[var(--weir-gap-13)] block h-[111px] w-full" aria-hidden>
        {dots.map((d, i) => (
          <circle
            key={i}
            cx={d.x}
            cy={d.y}
            r={1.5}
            opacity={t?.status === "passed" ? d.o : d.o * 0.37}
            fill={t?.status === "failed" ? "var(--weir-bad)" : "var(--weir-dot-line)"}
          />
        ))}
      </svg>
      <div className="grid grid-cols-3 gap-3">
        <div>
          <span className="font-[family-name:var(--weir-mono)] text-title2 font-bold tabular-nums">{tcp.value}</span>
          {tcp.unit && <small className="ml-1 text-fine text-[var(--weir-ink-3)]">{tcp.unit}</small>}
          <div className="text-fine text-[var(--weir-ink-3)]">TCP 建连</div>
        </div>
        <div>
          <span className="font-[family-name:var(--weir-mono)] text-title2 font-bold tabular-nums">{node.rate?.minutes ? rateText(node.rate.p90_bps) : "未知"}</span>
          <div className="text-fine text-[var(--weir-ink-3)]">下载</div>
        </div>
        <div>
          <span className="text-headline font-bold">{udp}</span>
          <div className="text-fine text-[var(--weir-ink-3)]">UDP</div>
        </div>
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

function edgeEntryStatus(
  entry: NodeEdgeEntry,
  live: ReturnType<typeof useNodeTest>["edgeResults"][string] | undefined,
): {
  tone: "ok" | "bad" | "neutral";
  label: string;
  latencyMs: number | null;
  at: string | null;
  why: string;
} {
  const status = live?.status ?? entry.probe_status ?? null;
  const rawLatency = live?.tcp?.latency_ms ?? entry.probe_latency_ms;
  const latencyMs =
    status === "passed" && typeof rawLatency === "number" && Number.isFinite(rawLatency)
      ? rawLatency
      : null;
  const at = live?.at ?? entry.probe_at ?? null;
  const why = live?.why ?? "";
  if (status === "passed") return { tone: "ok", label: "通过", latencyMs, at, why };
  if (status === "failed") return { tone: "bad", label: "失败", latencyMs: null, at, why };
  return { tone: "neutral", label: "未知", latencyMs: null, at, why };
}

export function NodeDetailPage({
  node: n,
  gate: g,
  onEdit,
  onToggle,
  onDelete,
  busy,
  tabKey = "tab",
}: {
  node: NodeItem;
  gate?: Gate;
  onEdit: () => void;
  onToggle: (enabled: boolean) => void;
  onDelete: () => void;
  busy: boolean;
  tabKey?: string;
}) {
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const tab = params.get(tabKey) || "chain";
  const relay = isRelayNode(n);
  const edgeNode = n as NodeWithEdge;
  const edgeMode = edgeNode.edge_mode ?? "off";
  const hasEdge = !relay && (edgeMode !== "off" || (edgeNode.edge_entries?.length ?? 0) > 0);
  const enabledEntries = (edgeNode.edge_entries ?? []).filter((e) => e.enabled !== false);
  const disabledEntryCount = (edgeNode.edge_entries ?? []).length - enabledEntries.length;
  const cdnHost = typeof n.settings?.cdn_host === "string" ? n.settings.cdn_host : "";

  const [label, tone] = nodeStatus(n, g);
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
  const testBlocked = nodeTestBlocked(n, g);
  const usageLine = n.usage_error
    ? `用量${n.usage_error.replace(/^用量/, "")}。`
    : n.usage?.known
      ? `近 ${n.usage.days} 天 ${bytes(Number(n.usage.bytes))}，${n.usage.users} 人在用${n.usage.observed_at ? `，${date(n.usage.observed_at)} 最后上报` : ""}。`
      : "近 7 天尚无用量上报。";

  return (
    <div className="stack">
      <ObjectHeader
        back={<Link to="/gates">VPS 与节点</Link>}
        crumb={
          <>
            <Link className="text-[var(--weir-accent-text)] no-underline" to={`/gates/${n.gate_id}`}>
              {g?.name ?? "未知 VPS"}
            </Link>
            <span className="mx-[var(--weir-gap-7)] font-normal text-[var(--weir-ink-3)]">/</span>
            {n.name}
          </>
        }
        actions={
          <>
            <Button variant="outline" onClick={onEdit}>
              编辑
            </Button>
            {!relay && (
              <Button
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
          </>
        }
        tone={tone}
        status={[label, tcpOnly ? "仅 TCP" : null].filter(Boolean).join(" · ")}
        title={n.name}
        meta={
          <span className="weir-tags">
            {tags.map((t) => (
              <span key={t}>{t}</span>
            ))}
          </span>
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
            <TestCard node={n} />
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
          <TabsTab value="credentials">凭据 {n.credentials}</TabsTab>
          <TabsTab value="exit">出口</TabsTab>
          <TabsTab value="ports">端口与防火墙</TabsTab>
          <TabsTab value="traffic">用量</TabsTab>
          <TabsTab value="log">记录</TabsTab>
        </TabsList>
        <TabsPanel value="chain" className="stack">
          <div className="weir-chain">
            <Segment
              index={0}
              kind={relay ? "入口来源" : "客户端"}
              title={relay ? "由入口 VPS 转发" : n.credentials ? `${n.credentials} 份凭据` : "还没有凭据"}
              sub={relay ? "经内部加密 UoT 通道" : n.rate?.minutes ? `共 ${rateText(n.rate.p90_bps)} · 订阅里叫「${n.name}」` : `订阅里叫「${n.name}」`}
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
            <Segment index={2} kind="出口" title={exitName} sub={[n.exit?.address, n.exit?.place?.city].filter(Boolean).join(" · ") || "地址未知"} tone={tcpOnly ? "warn" : undefined} />
          </div>

          <Card className="overflow-hidden p-0">
            {!relay && (
              <div className="weir-set-row">
                <div>
                  <b>伪装目标</b>
                  <div className="text-meta text-[var(--weir-ink-3)]">{String(n.settings?.reality_dest ?? n.settings?.tls_sni ?? (cdnHost || "未知"))}</div>
                </div>
                <Button size="sm" variant="ghost" onClick={onEdit}>
                  换一个
                </Button>
              </div>
            )}
            {!relay && (
              <div className="weir-set-row">
                <div>
                  <b>实测</b>
                  <div className="text-meta text-[var(--weir-ink-3)]">短期内部凭据；不扣用户额度，配置变化后结果失效</div>
                </div>
                <div className="w-[341px] max-w-full">
                  <NodeTestControl node={n} gate={g} />
                </div>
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

          {hasEdge && (
            <InsetGroup
              title="CF 优选入口"
              description={
                <>
                  {edgeNode.edge_pool_name ? (
                    <>
                      优选池：<TextLink render={<Link to="/edge-pools" />}>{edgeNode.edge_pool_name}</TextLink>
                    </>
                  ) : (
                    "已启用 Cloudflare 优选入口"
                  )}
                  {cdnHost && (
                    <>
                      {" · "}回源域名：<code className="text-meta">{cdnHost}</code>
                    </>
                  )}
                  {disabledEntryCount > 0 && ` · 另有 ${disabledEntryCount} 条已停用入口未下发`}
                  {" · "}下表按各入口单独统计近 24h 客户端真实 P90 速率；总流量额度按节点与用户汇总计费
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
                    title={testBlocked || "重测主节点直连与全部启用的 CF 优选入口"}
                    onClick={() => void test.run({ include_edge: true })}
                  >
                    <RefreshCw />
                    全部重测（含直连与优选入口）
                  </Button>
                </ActionGroup>
              }
            >
              {test.edgeError && <Notice tone="bad">{test.edgeError}</Notice>}
              {enabledEntries.length === 0 ? (
                <State
                  empty="当前优选池暂无启用的入口"
                  detail="可在 CF 优选入口池中启用或新增入口，最多取前 8 条启用条目。"
                />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>优选入口</TableHead>
                      <TableHead>最近实测状态</TableHead>
                      <TableHead className="text-right">实测延迟</TableHead>
                      <TableHead className="text-right">近 24h P90 速率</TableHead>
                      <TableHead className="text-right">操作</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {enabledEntries.map((entry) => {
                      const st = edgeEntryStatus(entry, test.edgeResults[entry.entry_id]);
                      const hasP90 = typeof entry.p90_bps === "number" && Number.isFinite(entry.p90_bps) && entry.p90_bps > 0;
                      const testingThis = test.busy && (test.busyEntryId === entry.entry_id || test.activeScope === "all");
                      return (
                        <TableRow key={entry.entry_id}>
                          <TableCell>
                            <div className="min-w-0">
                              <strong className="block truncate text-body font-medium text-[var(--weir-ink)]">
                                {entry.label || entry.addr}
                              </strong>
                              <span className="block truncate font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                                {entry.addr}
                              </span>
                            </div>
                          </TableCell>
                          <TableCell>
                            <div className="stack-tight">
                              <Badge variant="status" tone={st.tone}>
                                <StatusLamp size="sm" tone={testingThis ? "active" : st.tone === "neutral" ? "unknown" : st.tone} />
                                {testingThis ? "实测中" : st.label}
                              </Badge>
                              <small className="text-fine text-[var(--weir-ink-3)] tabular-nums">
                                {st.why ? st.why : st.at ? date(st.at) : "尚未实测"}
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
                            {hasP90 ? (
                              <div className="stack-tight items-end">
                                <span className="font-[family-name:var(--weir-mono)]">{rateText(entry.p90_bps)}</span>
                                <small className="text-fine text-[var(--weir-ink-3)]">流量随节点/用户汇总</small>
                              </div>
                            ) : (
                              <div className="stack-tight items-end">
                                <Badge variant="soft" tone="neutral">
                                  未知
                                </Badge>
                                <small className="text-fine text-[var(--weir-ink-3)]">流量随节点/用户汇总</small>
                              </div>
                            )}
                          </TableCell>
                          <TableCell className="text-right">
                            <Button
                              size="xs"
                              variant="outline"
                              disabled={!!testBlocked || test.busy}
                              busy={test.busyEntryId === entry.entry_id}
                              busyText="测速中"
                              title={testBlocked || `仅实测入口 ${entry.label || entry.addr}（不覆盖直连结论）`}
                              onClick={() => void test.run({ edge_entry_id: entry.entry_id })}
                            >
                              <FlaskConical />
                              仅测此入口
                            </Button>
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              )}
            </InsetGroup>
          )}
        </TabsPanel>
        <TabsPanel value="credentials" className="stack">
          <p className="m-0 text-body text-[var(--weir-ink-2)]">
            {relay ? (
              "隐藏中转节点不生成客户端凭据，也不向用户发放订阅；仅由入口 VPS 使用系统内部 UoT 凭据连接。"
            ) : (
              <>
                每条订阅链接一份凭据，共 {n.credentials} 份。凭据原文在 <Link to="/users">用户</Link> 的链接里查看。
              </>
            )}
          </p>
        </TabsPanel>
        <TabsPanel value="exit" className="stack">
          <div className="text-body">
            <ExitSummary exit={n.exit} expanded />
          </div>
          {n.exit.kind !== "freedom" && <p className="m-0 text-meta text-[var(--weir-ink-3)]">{probeText(n.exit.probe)}</p>}
          <PendingExits all nodeId={n.id} />
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" onClick={() => navigate("/proxies")}>
              管理代理
            </Button>
            <Button variant="outline" onClick={() => navigate(`/rules?gate=${n.gate_id}`)}>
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
          <p className="m-0 text-body text-[var(--weir-ink-2)]">
            这个节点的操作记录在 <Link to={`/ops/audit?q=node:${n.id}`}>操作审计</Link>。
          </p>
          <div>
            <Button variant="destructive" disabled={busy} onClick={onDelete}>
              删除节点
            </Button>
          </div>
        </TabsPanel>
      </Tabs>
    </div>
  );
}

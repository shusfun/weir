import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { useQuery as useStrictQuery, useQueryClient } from "@tanstack/react-query";
import {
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
  FormSection,
  Input,
  Notice,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SwitchField,
  TextLink,
} from "@weir/ui";
import { State } from "./feedback";
import { api } from "../api";
import { isRelayNode, type ExitSpec, type NodeItem } from "../lib/core";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useQuery } from "../lib/query";
import { useFormGuard } from "../lib/dirty";
import { nodeTitle } from "./node-summary";
import {
  AdvancedFields,
  CdnPortHint,
  NodeTagsField,
  cdnEligibility,
  gateSuggestedCdnHost,
  type EdgeMode,
  type GateWithCdn,
  type PresetWithTransport,
} from "./node-wizard";
import {
  analyzeGatePorts,
  CF_HTTPS_PORTS,
  formatGatePortCheckError,
  type GatePortCheckResult,
} from "../lib/ports";
import { filterRelayCandidateNodes } from "../lib/node-choices";
import { ExitSelector } from "./exit-selector";
import { exitErrorFields } from "./chain-exit";
import type { PendingExit } from "./pending-exits";
import { useCerts } from "./cert-manager";
import { useCloudflareSettings } from "./cloudflare-settings";
import { useEdgePools } from "../pages/edge-pools";

type NodeWithEdgeFields = NodeItem & {
  edge_mode?: EdgeMode;
  edge_pool_id?: number | null;
};

export function NodeEdit({ node, nodes, close }: { node: NodeItem; nodes: NodeItem[]; close: () => void }) {
  const client = useQueryClient();
  const relay = isRelayNode(node);
  const initialEdge = (node as NodeWithEdgeFields).edge_mode ?? "off";
  const initialPoolId = (node as NodeWithEdgeFields).edge_pool_id ?? 0;
  const initialCdnHost = String(node.settings?.cdn_host ?? "");

  const [name, setName] = useState(node.name);
  const [adminOnly, setAdminOnly] = useState(Boolean(node.admin_only));
  const [tags, setTags] = useState<string[]>(node.tags ?? []);
  const [port, setPort] = useState(node.port != null ? String(node.port) : "");
  const [exitId, setExitId] = useState<number | undefined>(node.exit_id);
  const [exit, setExit] = useState<ExitSpec>({ kind: "freedom" });
  const [settings, setSettings] = useState<Record<string, string | number | boolean>>({});
  const [target, setTarget] = useState(String(node.settings?.reality_server_names ?? "").split(",")[0]);
  const [edgeMode, setEdgeMode] = useState<EdgeMode>(initialEdge);
  const [edgePoolId, setEdgePoolId] = useState<number>(initialPoolId);
  const [cdnHost, setCdnHost] = useState<string>(initialCdnHost);

  const presets = useQuery({
    queryKey: ["presets", node.gate_id],
    queryFn: async () => (await api("/admin/presets?gate_id=" + node.gate_id)).items as PresetWithTransport[],
  });
  const gates = useQuery({
    queryKey: ["gates"],
    enabled: !relay,
    queryFn: async () => (await api("/admin/gates")).items as GateWithCdn[],
  });
  const certs = useCerts();
  const edgePools = useEdgePools(!relay);
  const cfSettings = useCloudflareSettings(!relay);

  const matchedPreset = presets.data?.find((p) => p.id === node.preset);
  const fields = matchedPreset?.fields ?? [];
  const gate = gates.data?.find((g) => g.id === node.gate_id);
  const certObj = certs.data?.find((c) => c.id === node.cert_id);

  const eligibility = cdnEligibility({
    role: relay ? "relay" : "client",
    protocol: node.protocol,
    network: node.network,
    security: node.security,
    certMode: matchedPreset?.cert,
    certSource: certObj?.source,
  });

  const activeEdgeMode: EdgeMode = eligibility.eligible ? edgeMode : "off";
  const cdnActive = activeEdgeMode !== "off";
  const suggestedHost = gateSuggestedCdnHost(gate, cfSettings.data);
  const poolList = edgePools.data ?? [];

  const { occupiedMap, recommendedPort } = useMemo(
    () => analyzeGatePorts(gate, nodes, node.id),
    [gate, nodes, node.id],
  );
  const numericPort = Number(port) || 0;
  const localOccupiedBy = numericPort > 0 ? occupiedMap.get(numericPort) : undefined;
  const portCheck = useStrictQuery({
    queryKey: ["gate-check-port", gate?.id ?? 0, numericPort, node.id],
    enabled: Boolean(!relay && gate?.id && numericPort >= 1 && numericPort <= 65535 && !localOccupiedBy),
    queryFn: ({ signal }) =>
      api(`/admin/gates/${gate!.id}/check-port?port=${numericPort}&node_id=${node.id}`, "GET", undefined, { signal }) as Promise<GatePortCheckResult>,
    staleTime: 5000,
    retry: false,
  });
  const portConflictError = localOccupiedBy
    ? `端口 ${numericPort} 已被 ${localOccupiedBy} 占用`
    : formatGatePortCheckError(portCheck.data);

  const relayCandidates = useMemo(
    () => filterRelayCandidateNodes(nodes, presets.data, { gateId: node.gate_id, excludeNodeId: node.id }),
    [nodes, presets.data, node.gate_id, node.id],
  );

  const handleToggleCdn = (enabled: boolean) => {
    if (!enabled) {
      setEdgeMode("off");
      return;
    }
    if (!eligibility.eligible) return;
    setEdgeMode((prev) => (prev === "off" ? "edge+direct" : prev));
    if (!edgePoolId && poolList.length > 0) {
      setEdgePoolId(poolList[0].id);
    }
    if (!cdnHost.trim() && suggestedHost) {
      setCdnHost(suggestedHost);
    }
    const currentPort = Number(port) || 0;
    if (!currentPort || !(CF_HTTPS_PORTS as readonly number[]).includes(currentPort)) {
      setPort(String(recommendedPort));
    }
  };

  const save = useFormAction(
    async (track) => {
      if (exitId && exit.kind === "node" && exit.remark !== undefined && exit.remark.trim() !== (node.exit?.remark ?? "").trim()) {
        await api(`/admin/exits/${exitId}`, "PATCH", { remark: exit.remark.trim() }, track);
      }
      const nextSettings: Record<string, string | number | boolean> = { ...settings };
      if (cdnActive && cdnHost.trim()) {
        nextSettings.cdn_host = cdnHost.trim();
      }
      return api(
        `/admin/nodes/${node.id}`,
        "PATCH",
        relay
          ? {
              name: name.trim(),
              tags,
              ...(exitId ? { exit_id: exitId } : { exit }),
            }
          : {
              name: name.trim(),
              admin_only: adminOnly,
              tags,
              port: Number(port),
              settings: nextSettings,
              ...(node.security === "reality" ? { reality_target: target.trim() } : {}),
              ...(exitId ? { exit_id: exitId } : { exit }),
              edge_mode: activeEdgeMode,
              edge_pool_id: cdnActive ? edgePoolId || null : null,
            },
        track,
      );
    },
    {
      fields: {
        invalid_reality_target: "target",
        reality_probe_failed: "target",
        invalid_name: "name",
        admin_only_node_forbidden: "name",
        invalid_node_tags: "tags",
        node_role_immutable: "name",
        invalid_port: "port",
        port_in_use: "port",
        port_in_use_on_gate: "port",
        edge_invalid_port: "port",
        edge_no_free_port: "port",
        edge_pool_not_found: "edge_pool_id",
        invalid_edge_pool: "edge_pool_id",
        invalid_edge_domain: "cdn_host",
        invalid_cdn_host: "cdn_host",
        edge_invalid_cdn_host: "cdn_host",
        exit_not_allowed: "exit_id",
        exit_pending_rebind: "exit_id",
        exit_pinned_to_other_gate: "exit_id",
        ...(exitId ? {} : exitErrorFields(exit.kind)),
      },
      onSuccess: (updated: NodeItem | { pending: PendingExit }) => {
        if (!("pending" in updated)) {
          client.setQueryData<NodeItem[]>(["nodes"], (old) => old?.map((n) => (n.id === updated.id ? updated : n)));
        }
        void client.invalidateQueries({ queryKey: ["gates"] });
        void client.invalidateQueries({ queryKey: ["topology"] });
        void client.invalidateQueries({ queryKey: ["pending-exits"] });
        void client.invalidateQueries({ queryKey: ["edge-pools"] });
        guard.commit();
        close();
      },
    },
  );
  const guard = useFormGuard({ name, adminOnly, tags, port, exitId, exit, settings, target, edgeMode, edgePoolId, cdnHost }, close, save.busy);
  useConsoleContext({
    object: { type: "node", id: node.id, name: nodeTitle(node) },
    dialog: { title: "编辑节点" },
    form: [
      field("name", "节点名称", name),
      ...(!relay && adminOnly ? [field("admin_only", "可见范围", "仅管理员")] : []),
      ...(tags.length > 0 ? [field("tags", "用途标签", tags.join("、"))] : []),
    ],
  });

  const cdnInvalid = !relay && cdnActive && (!edgePoolId || !cdnHost.trim());

  return (
    <Dialog open onOpenChange={(v) => !v && void guard.close()}>
      <DialogContent size="lg">
        <DialogTitle className="flex flex-wrap items-center gap-2">
          <span>编辑节点</span>
          <Badge variant="soft" tone={relay ? "info" : "neutral"}>
            {relay ? "隐藏中转" : node.protocol.toUpperCase()}
          </Badge>
        </DialogTitle>
        <DialogDescription>
          {relay
            ? "隐藏中转节点不开放公网端口或客户端协议；修改名称或出站走向后会同步相关 VPS 配置。"
            : "修改监听端口、协议参数或 CF 优选接入配置会触发这台 VPS 的内核平滑应用或重启。"}
        </DialogDescription>
        <Form
          busy={save.busy}
          errors={save.errors}
          onSubmit={() => {
            if (!cdnInvalid && !portConflictError) void save.submit();
          }}
        >
          <FormSection title={relay ? "基本信息" : "基本监听"}>
            {relay ? (
              <>
                <Field label="节点名称" name="name" required>
                  <Input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
                </Field>
                <Notice tone="info">节点角色创建后不可变更；如需改建客户端入口节点，请删除后新建。</Notice>
              </>
            ) : (
              <>
                <div className="grid min-w-0 gap-x-[var(--weir-space-3)] gap-y-[var(--weir-gap-9)] sm:grid-cols-[minmax(0,1fr)_151px]">
                  <Field label="节点名称" name="name" required>
                    <Input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
                  </Field>
                  <Field label="监听端口" name="port" required customError={portConflictError}>
                    <Input
                      required
                      inputMode="numeric"
                      className="font-[family-name:var(--weir-mono)] tabular-nums"
                      value={port}
                      onChange={(e) => setPort(e.target.value.replace(/\D/g, ""))}
                    />
                  </Field>
                </div>
                {node.security === "reality" && (
                  <Field label="伪装目标" name="target" required hint="填写域名，由 VPS 探测握手后应用">
                    <Input required value={target} onChange={(e) => setTarget(e.target.value)} />
                  </Field>
                )}
                {presets.isError && <State error={presets.error} onRetry={() => void presets.refetch()} />}
                {fields.some((f) => !f.key.includes("private") && !f.key.includes("password")) && (
                  <AdvancedFields
                    fields={fields.filter((f) => !f.key.includes("private") && !f.key.includes("password"))}
                    value={{
                      ...(Object.fromEntries(
                        Object.entries(node.settings ?? {}).filter(([, v]) => typeof v === "string" || typeof v === "number" || typeof v === "boolean"),
                      ) as Record<string, string | number | boolean>),
                      ...settings,
                    }}
                    onChange={(v) => setSettings(Object.fromEntries(Object.entries(v).filter(([k, x]) => x !== node.settings?.[k])))}
                  />
                )}
              </>
            )}
            <NodeTagsField value={tags} onChange={setTags} disabled={save.busy} />
            {!relay && (
              <SwitchField
                placement="end"
                label="仅管理员可见"
                description="开启后仅管理员可使用与测试，所有普通用户（含全部节点用户）不可见也不分配凭据。"
                disabled={save.busy}
                checked={adminOnly}
                onCheckedChange={setAdminOnly}
              />
            )}
          </FormSection>

          <FormSection title="CF CDN 优选接入">
            <SwitchField
              placement="end"
              label="开启 CF CDN 优选接入"
              description={
                eligibility.eligible
                  ? "使用 Cloudflare 优选 IP / 域名入口分担中转，需配合可信证书及 CF 支持的 HTTPS 端口。"
                  : "当前节点类型或协议不支持 Cloudflare CDN 中转。"
              }
              disabled={!eligibility.eligible && edgeMode === "off"}
              checked={eligibility.eligible ? cdnActive : edgeMode !== "off"}
              onCheckedChange={handleToggleCdn}
            />
            {!eligibility.eligible && <Notice tone="info">{eligibility.reason}</Notice>}
            {cdnActive && (
              <div className="stack">
                <Field label="接入模式" name="edge_mode">
                  <Segmented
                    aria-label="CDN 接入模式"
                    value={activeEdgeMode}
                    onValueChange={(v) => setEdgeMode(v as EdgeMode)}
                    options={[
                      ["edge", "仅优选线路"],
                      ["edge+direct", "优选与直连并存"],
                    ]}
                  />
                </Field>
                <FormGrid>
                  <Field
                    label="全局优选入口池"
                    name="edge_pool_id"
                    required
                    customError={!edgePoolId ? "请选择一个 CF 优选入口池" : ""}
                    hint={
                      <>
                        订阅按优选池 Top-K 策略与网络桶评分选路。
                        <TextLink render={<Link to="/edge-pools" onClick={close} />}>管理优选入口池</TextLink>
                      </>
                    }
                  >
                    {edgePools.isPending || edgePools.error ? (
                      <State loading={edgePools.isPending} error={edgePools.error} onRetry={() => void edgePools.refetch()} />
                    ) : (
                      <Select value={edgePoolId ? String(edgePoolId) : ""} onValueChange={(v) => setEdgePoolId(Number(v))}>
                        <SelectTrigger>
                          <SelectValue>
                            {poolList.find((p) => p.id === edgePoolId)?.name ?? (poolList.length === 0 ? "暂无优选池，请先新建" : "请选择入口池")}
                          </SelectValue>
                        </SelectTrigger>
                        <SelectContent>
                          {poolList.map((p) => {
                            const activeCount = p.active_count ?? (p.candidates ?? []).filter((c) => c.state === "active").length;
                            const totalCount = p.candidate_count ?? (p.candidates ?? []).length;
                            return (
                              <SelectItem key={p.id} value={String(p.id)}>
                                {p.name}（{activeCount}/{totalCount} 条启用）
                              </SelectItem>
                            );
                          })}
                        </SelectContent>
                      </Select>
                    )}
                  </Field>

                  <Field
                    label="CDN 回源 / 托管域名（cdn_host）"
                    name="cdn_host"
                    required
                    customError={!cdnHost.trim() ? "请填写 Cloudflare 代理域名" : ""}
                    hint={
                      suggestedHost ? (
                        <>
                          已绑定或建议使用 VPS 托管域名{" "}
                          <Button type="button" size="xs" variant="ghost" onClick={() => setCdnHost(suggestedHost)}>
                            填入 {suggestedHost}
                          </Button>
                        </>
                      ) : cfSettings.data?.enabled && cfSettings.data.zone_name ? (
                        <>
                          已开启 CF 一级子域名托管（{cfSettings.data.zone_name}），可在 VPS 详情绑定精确域名或手动输入。
                        </>
                      ) : (
                        <>
                          填写开启橙云代理的域名，或前往{" "}
                          <TextLink render={<Link to="/system?setting=cloudflare" onClick={close} />}>Cloudflare 设置</TextLink>
                        </>
                      )
                    }
                  >
                    <Input
                      required
                      autoComplete="off"
                      placeholder={suggestedHost || "例如 edge-node.example.com"}
                      value={cdnHost}
                      onChange={(e) => setCdnHost(e.target.value)}
                    />
                  </Field>
                </FormGrid>

                <CdnPortHint
                  portValue={port}
                  onSelectPort={setPort}
                  gate={gate}
                  nodes={nodes}
                  excludeNodeId={node.id}
                  cdnActive={cdnActive}
                />
              </div>
            )}
          </FormSection>

          <FormSection title="出站走向">
            <ExitSelector
              admin
              gateId={node.gate_id}
              exitId={exitId}
              onExitId={setExitId}
              value={exit}
              onChange={setExit}
              sourcePath="/admin/chain-sources"
              nodes={relayCandidates}
              nodesLoading={presets.isPending}
              nodesError={presets.error}
              onRetryNodes={() => void presets.refetch()}
              nodeHint="先在另一台 VPS 创建支持中转落地的节点或隐藏中转节点"
            />
          </FormSection>
          <DialogFooter error={save.error}>
            <Button type="button" variant="ghost" onClick={() => void guard.close()} disabled={save.busy}>
              取消
            </Button>
            <Button type="submit" disabled={(!relay && (presets.isPending || presets.isError)) || cdnInvalid || !!portConflictError} busy={save.busy} busyText="正在保存…">
              保存
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

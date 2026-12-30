import { NodeTestControl, type NodeWithEdge } from "./node-test";
// 建节点：一页选 VPS、协议、出口（以及合规协议的 CF CDN 优选接入）就能创建。
// 伪装、传输参数由内置方案给出，名称、端口、证书与方案字段都在「高级」里；
// REALITY 目标由 VPS 实测选择；证书由系统按 VPS 准备；这台 VPS 现在用不了的方案标出原因。
import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { X } from "lucide-react";
import { useQuery as useStrictQuery, useQueryClient } from "@tanstack/react-query";
import { discardChangesConfirm, useUnsavedChanges } from "../lib/dirty";
import { liveRefetch, useQuery } from "../lib/query";
import {
  Badge,
  Button,
  Checkbox,
  Chip,
  ChoiceCard,
  Collapsible,
  CopyField,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  FormGrid,
  Input,
  Notice,
  Radio,
  RadioGroup,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Step,
  Steps,
  SwitchField,
  TextLink,
  useConfirm,
} from "@weir/ui";
import { QRCodeSVG } from "qrcode.react";
import { ExitSelector } from "./exit-selector";
import { api, ApiError } from "../api";
import { useFormAction } from "../lib/action";
import { WaitText } from "./wait";
import { field, useConsoleContext } from "../lib/console-context";
import {
  isRelayNode, nodeReachSettled, protocolNames,
  type Cert, type ExitSpec, type Gate, type NodeItem, type NodeRole, type Preset, type PresetField, type UserItem,
} from "../lib/core";
import { pickExitProbe } from "../lib/exit-probe-pick";
import { useCerts } from "./cert-manager";
import { State } from "./feedback";
import { exitErrorFields, exitKindName, probeText } from "./chain-exit";
import { Link } from "react-router-dom";
import { objectHref } from "../lib/objects";
import { PendingExitStatusLine, type PendingExit } from "./pending-exits";
import { NodeAccess } from "./node-access";
import { useCloudflareSettings, type CloudflareSettings } from "./cloudflare-settings";
import { useEdgePools, type EdgePool } from "../hooks/edge-pools";
import { MaskedQR, maskURLHost, usePrivacy } from "../lib/privacy";
import { isScoutGate, type GateRole } from "../lib/models";
import { filterRelayCandidateNodes } from "../lib/node-choices";
import { analyzeGatePorts, CF_HTTPS_PORTS, formatGatePortCheckError, type GateListeningPort, type GatePortCheckResult } from "../lib/ports";

export { analyzeGatePorts, CF_HTTPS_PORTS, type GateListeningPort };

export type EdgeMode = "off" | "edge" | "edge+direct";

export type GateWithCdn = Gate & {
  role?: GateRole;
  cf_dns_hostname?: string;
  listening_ports?: GateListeningPort[];
};

export type PresetWithTransport = Preset & {
  network?: string;
  security?: string;
};

export function inferPresetTransport(preset?: PresetWithTransport): { network: string; security: string } {
  if (!preset) return { network: "", security: "" };
  const id = preset.id.toLowerCase();
  const network =
    preset.network ||
    (id.includes("-ws-") || id.endsWith("-ws")
      ? "ws"
      : id.includes("-httpupgrade-") || id.endsWith("-httpupgrade")
        ? "httpupgrade"
        : id.includes("-xhttp-") || id.endsWith("-xhttp")
          ? "xhttp"
          : id.includes("-grpc-") || id.endsWith("-grpc")
            ? "grpc"
            : ["hysteria2", "tuic", "wireguard"].includes(preset.protocol)
              ? "udp"
              : "tcp");
  const security =
    preset.security ||
    (id.includes("reality")
      ? "reality"
      : id.includes("tls") || ["anytls", "hysteria2", "tuic"].includes(preset.protocol)
        ? "tls"
        : "none");
  return { network, security };
}

export function cdnEligibility(params: {
  role: NodeRole;
  protocol?: string;
  network?: string;
  security?: string;
  certMode?: Preset["cert"];
  certSource?: Cert["source"];
}): { eligible: boolean; reason: string } {
  const { role, protocol = "", network = "", security = "", certMode, certSource } = params;
  if (role === "relay") {
    return { eligible: false, reason: "隐藏中转节点不开放公网客户端入站，不支持 CDN 优选接入。" };
  }
  if (security === "reality") {
    return { eligible: false, reason: "REALITY 依赖原生 TCP TLS 握手特征与直接回源，不支持经 Cloudflare CDN 中转。" };
  }
  if (!["vless", "vmess", "trojan"].includes(protocol)) {
    const label = protocolNames[protocol] ?? (protocol ? protocol.toUpperCase() : "当前协议");
    return { eligible: false, reason: `${label} 不支持 Cloudflare HTTPS CDN 中转；仅 VLESS / VMess / Trojan（WS / HTTPUpgrade / XHTTP / gRPC + TLS）支持。` };
  }
  if (security !== "tls") {
    return { eligible: false, reason: "当前传输安全层未使用 TLS，Cloudflare CDN 回源要求完整 TLS 加密。" };
  }
  if (!["ws", "xhttp", "grpc", "httpupgrade"].includes(network)) {
    const netLabel = network ? network.toUpperCase() : "TCP";
    return { eligible: false, reason: `当前传输层为 ${netLabel}（如 TCP+TLS），Cloudflare CDN 仅支持 WebSocket / HTTPUpgrade / XHTTP / gRPC 传输。` };
  }
  if (certSource === "self_signed" || certMode === "self_signed_ok") {
    return { eligible: false, reason: "当前选用自签证书，Cloudflare CDN 回源不支持非受信任自签证书，请改用受信任证书或系统准备。" };
  }
  return { eligible: true, reason: "" };
}

export function gateSuggestedCdnHost(gate?: GateWithCdn, cf?: CloudflareSettings): string {
  if (!gate) return "";
  if (gate.cf_dns_hostname?.trim()) return gate.cf_dns_hostname.trim();
  const fromRecord = cf?.managed_records?.[String(gate.id)]?.hostname?.trim();
  if (fromRecord) return fromRecord;
  return "";
}

export function CdnPortHint({
  portValue,
  onSelectPort,
  gate,
  nodes,
  excludeNodeId,
  cdnActive,
}: {
  portValue: string;
  onSelectPort: (nextPort: string) => void;
  gate?: GateWithCdn;
  nodes: NodeItem[];
  excludeNodeId?: number;
  cdnActive: boolean;
}) {
  const { occupiedMap, webBusy, recommendedPort, hasFreeCdnPort } = useMemo(
    () => analyzeGatePorts(gate, nodes, excludeNodeId),
    [gate, nodes, excludeNodeId],
  );
  const numericPort = Number(portValue) || 0;
  const occupiedBy = numericPort > 0 ? occupiedMap.get(numericPort) : undefined;
  const inWhitelist = numericPort > 0 && (CF_HTTPS_PORTS as readonly number[]).includes(numericPort);

  return (
    <div className="stack-tight">
      <div className="flex flex-wrap items-center gap-1.5">
        <small className="text-[var(--weir-ink-3)]">CF 支持的 HTTPS 端口：</small>
        {CF_HTTPS_PORTS.map((p) => {
          const busyBy = occupiedMap.get(p);
          const isCurrent = numericPort === p;
          const isRec = p === recommendedPort && !busyBy;
          return (
            <Chip
              key={p}
              selected={isCurrent}
              tone={busyBy ? "bad" : isRec ? "ok" : undefined}
              meta={busyBy ? "已占用" : isRec ? "推荐" : undefined}
              disabled={!!busyBy}
              onClick={() => onSelectPort(String(p))}
            >
              <span className="font-[family-name:var(--weir-mono)] tabular-nums">{p}</span>
            </Chip>
          );
        })}
      </div>

      {webBusy && hasFreeCdnPort && (
        <Notice tone="info">
          {gate?.colocated
            ? "目标 VPS 与中心同机部署，通常由反代 / OpenResty 占用 80/443；"
            : "目标 VPS 已上报占用 443 或 80 端口（如 OpenResty / 反代）；"}
          已主动推荐端口 <strong className="font-[family-name:var(--weir-mono)] tabular-nums">{recommendedPort}</strong>
          {numericPort !== recommendedPort && !occupiedBy && (
            <>
              {" "}
              <Button
                type="button"
                size="xs"
                variant="outline"
                onClick={() => onSelectPort(String(recommendedPort))}
              >
                改用 {recommendedPort}
              </Button>
            </>
          )}
          。
        </Notice>
      )}

      {occupiedBy && (
        <Notice tone="bad">
          端口 <strong className="font-[family-name:var(--weir-mono)] tabular-nums">{numericPort}</strong> 已被{" "}
          {occupiedBy} 占用，保存将会冲突。
          {hasFreeCdnPort ? (
            <>
              请改选未占用的白名单端口（推荐{" "}
              <strong className="font-[family-name:var(--weir-mono)] tabular-nums">{recommendedPort}</strong>）。
            </>
          ) : (
            "当前所有 Cloudflare HTTPS 支持端口（2053 / 2083 / 2087 / 2096 / 8443）均已被占用，请先释放端口。"
          )}
        </Notice>
      )}

      {cdnActive && !hasFreeCdnPort && !occupiedBy && (
        <Notice tone="bad">
          这台 VPS 的 Cloudflare HTTPS 支持端口（2053 / 2083 / 2087 / 2096 / 8443）均已被占用，请先释放端口后再开启优选。
        </Notice>
      )}

      {cdnActive && numericPort > 0 && !occupiedBy && !inWhitelist && (
        <Notice tone="warn">
          端口 <strong className="font-[family-name:var(--weir-mono)] tabular-nums">{numericPort}</strong> 不在 Cloudflare
          标准 HTTPS 回源白名单（2053 / 2083 / 2087 / 2096 / 8443）内，优选节点仅支持上述非特权端口。
        </Notice>
      )}
    </div>
  );
}

export const MAX_NODE_TAGS = 10;
export const MAX_NODE_TAG_LEN = 32;

function normalizeNodeTag(raw: string): string {
  return raw.normalize("NFKC").trim().toLowerCase();
}

/** 节点用途标签录入控件：回车或逗号添加胶囊，最多 10 个、单个 ≤32 字，仅管理员筛选用。 */
export function NodeTagsField({
  value,
  onChange,
  disabled,
}: {
  value: string[];
  onChange: (next: string[]) => void;
  disabled?: boolean;
}) {
  const [draft, setDraft] = useState("");
  const [localError, setLocalError] = useState("");

  const commitTokens = (rawText: string, clearDraftOnOk = true): boolean => {
    const parts = rawText.split(/[,，\n]/);
    const next = [...value];
    let changed = false;
    for (const part of parts) {
      const tag = normalizeNodeTag(part);
      if (!tag) continue;
      if (Array.from(tag).length > MAX_NODE_TAG_LEN) {
        setLocalError(`单个标签不能超过 ${MAX_NODE_TAG_LEN} 个字符`);
        return false;
      }
      if (next.includes(tag)) continue;
      if (next.length >= MAX_NODE_TAGS) {
        setLocalError(`最多设置 ${MAX_NODE_TAGS} 个标签`);
        return false;
      }
      next.push(tag);
      changed = true;
    }
    setLocalError("");
    if (changed) onChange(next);
    if (clearDraftOnOk) setDraft("");
    return true;
  };

  const handleChange = (raw: string) => {
    if (localError) setLocalError("");
    if (/[,，]/.test(raw)) {
      const lastSep = Math.max(raw.lastIndexOf(","), raw.lastIndexOf("，"));
      const head = raw.slice(0, lastSep);
      const tail = raw.slice(lastSep + 1);
      if (commitTokens(head, false)) {
        setDraft(tail);
      } else {
        setDraft(raw);
      }
      return;
    }
    setDraft(raw);
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter") {
      e.preventDefault();
      if (draft.trim()) void commitTokens(draft);
    } else if (e.key === "Backspace" && !draft && value.length > 0) {
      e.preventDefault();
      setLocalError("");
      onChange(value.slice(0, -1));
    }
  };

  return (
    <Field
      label="用途标签"
      name="tags"
      customError={localError || undefined}
      hint="仅管理员筛选用，不影响客户端订阅线路名（回车或逗号添加，最多 10 个，单个 ≤32 字）"
    >
      <div className="stack-tight">
        {value.length > 0 && (
          <div className="flex flex-wrap gap-[var(--weir-gap-5)]">
            {value.map((tag) => (
              <Badge key={tag} variant="tag" className="gap-1 pr-1">
                <span>{tag}</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  disabled={disabled}
                  title={`移除标签 ${tag}`}
                  aria-label={`移除标签 ${tag}`}
                  className="size-4 min-h-0 min-w-0 rounded-full p-0 text-[var(--weir-ink-3)] hover:bg-[var(--weir-fill-3)] hover:text-[var(--weir-ink)]"
                  onClick={() => {
                    setLocalError("");
                    onChange(value.filter((x) => x !== tag));
                  }}
                >
                  <X className="size-3" />
                </Button>
              </Badge>
            ))}
          </div>
        )}
        <Input
          disabled={disabled}
          value={draft}
          placeholder={value.length >= MAX_NODE_TAGS ? `已达上限 ${MAX_NODE_TAGS} 个` : "输入用途标签后按回车或逗号，如：流媒体、hk-家宽"}
          onChange={(e) => handleChange(e.target.value)}
          onKeyDown={handleKeyDown}
          onBlur={() => {
            if (draft.trim()) void commitTokens(draft);
          }}
        />
      </div>
    </Field>
  );
}

// 默认列出最常用的四个（含 CF 兼容的 VLESS + WebSocket + TLS），其余收在「更多协议」里。
const recommended = ["vless-reality", "vless-ws-tls", "hysteria2", "ss2022"];

interface Share {
  user_id: number;
  email: string;
  name: string;
  links: { link: string; uri: string; error?: string }[];
  error?: string;
}

// gateId：从某台 VPS 的「＋ 节点」打开时已选好这台 VPS（仍可改）。
type NodeWizardProps = { open: boolean; close: () => void; done: () => void; gates: Gate[]; nodes: NodeItem[]; gateId?: number };
export function NodeWizard(props: NodeWizardProps) {
  return props.open ? <NodeWizardForm {...props} /> : null;
}

function NodeWizardForm({ open, close, done, gates, nodes, gateId: initialGate }: NodeWizardProps) {
  const active = gates.filter((g) => g.status === "active" && !isScoutGate(g as GateWithCdn));
  const [gateId, setGateId] = useState<number | null>(() => {
    if (initialGate && active.some((g) => g.id === initialGate)) return initialGate;
    return active.length === 1 ? active[0].id : null;
  });
  const [savedGate, setSavedGate] = useState<Gate | null>(null);
  const currentGate = active.find((g) => g.id === gateId);
  const gate = (savedGate && currentGate && savedGate.id === currentGate.id && savedGate.config_revision >= currentGate.config_revision
    ? savedGate
    : currentGate) as GateWithCdn | undefined;
  const [hostDraft, setHostDraft] = useState<string | null>(null);
  const host = hostDraft ?? gate?.public_host_hint ?? "";
  const [traceId] = useState(() => crypto.randomUUID().replaceAll("-", ""));
  const client = useQueryClient();
  const confirm = useConfirm();
  const hostSaving = useRef(false);
  const effectiveHost = (gate?.public_host || host).trim();
  const [queryHost, setQueryHost] = useState(effectiveHost);
  useEffect(() => {
    if (!effectiveHost || gate?.public_host) {
      setQueryHost(effectiveHost);
      return;
    }
    const timer = setTimeout(() => setQueryHost(effectiveHost), 200);
    return () => clearTimeout(timer);
  }, [effectiveHost, gate?.public_host]);
  // 地址是方案可用性的前置条件；刷新失败不能沿用旧成功结果解锁创建。
  const presets = useStrictQuery({
    queryKey: ["presets", gateId ?? 0, gate?.public_host ?? "", queryHost],
    queryFn: async ({ signal }) => {
      const qs = gate?.public_host || !queryHost ? "" : `&public_host=${encodeURIComponent(queryHost)}`;
      return (await api(`/admin/presets?gate_id=${gateId}${qs}`, "GET", undefined, { traceId, signal })).items as PresetWithTransport[];
    },
    enabled: !!gateId,
    staleTime: 0,
  });
  const me = useQuery({ queryKey: ["me-account"], queryFn: () => api("/me") as Promise<{ id: number }>, enabled: open });
  const usersQ = useQuery({
    queryKey: ["users"],
    queryFn: async () => (await api("/admin/users")).items as UserItem[],
    enabled: open,
  });
  const certs = useCerts();
  const edgePools = useEdgePools(open);
  const cfSettings = useCloudflareSettings(open);

  const [role, setRole] = useState<NodeRole>("client");
  const [preset, setPreset] = useState("vless-reality");
  const [certId, setCertId] = useState(0);
  const [exitId, setExitId] = useState(0);
  const [chain, setChain] = useState<ExitSpec>({ kind: "freedom" });
  const [name, setName] = useState("");
  const [adminOnly, setAdminOnly] = useState(false);
  const [selectedUserIds, setSelectedUserIds] = useState<number[] | null>(null);
  const [tags, setTags] = useState<string[]>([]);
  const [port, setPort] = useState("");
  const [target, setTarget] = useState("");
  const [edgeMode, setEdgeMode] = useState<EdgeMode>("off");
  const [edgePoolId, setEdgePoolId] = useState(0);
  const [cdnHost, setCdnHost] = useState("");
  // 高级字段（只放改过的）；保存成功后显示管理员本人的链接。
  const [advanced, setAdvanced] = useState<Record<string, string | number | boolean>>({});
  const [shares, setShares] = useState<Share[] | null>(null);
  const [created, setCreated] = useState<NodeItem | null>(null);
  const [candidate, setCandidate] = useState<PendingExit | null>(null);

  const chosen = presets.data?.find((p) => p.id === preset);
  const selectedCert = certs.data?.find((c) => c.id === certId);
  const transport = inferPresetTransport(chosen);
  const eligibility = cdnEligibility({
    role,
    protocol: chosen?.protocol,
    network: transport.network,
    security: transport.security,
    certMode: chosen?.cert,
    certSource: selectedCert?.source,
  });

  const activeEdgeMode: EdgeMode = eligibility.eligible ? edgeMode : "off";
  const cdnActive = activeEdgeMode !== "off";
  const suggestedHost = gateSuggestedCdnHost(gate, cfSettings.data);
  const { occupiedMap, recommendedPort } = useMemo(
    () => analyzeGatePorts(gate, nodes),
    [gate, nodes],
  );
  const numericPort = Number(port) || 0;
  const localPortOccupiedError = numericPort > 0 && occupiedMap.has(numericPort)
    ? `端口 ${numericPort} 已被 ${occupiedMap.get(numericPort)} 占用`
    : undefined;
  const portCheck = useStrictQuery({
    queryKey: ["gate-check-port", gate?.id ?? 0, numericPort, 0],
    enabled: Boolean(open && gate?.id && numericPort >= 1 && numericPort <= 65535 && !localPortOccupiedError),
    queryFn: ({ signal }) =>
      api(`/admin/gates/${gate!.id}/check-port?port=${numericPort}`, "GET", undefined, { signal }) as Promise<GatePortCheckResult>,
    staleTime: 5000,
    retry: false,
  });
  const portOccupiedError = localPortOccupiedError ?? formatGatePortCheckError(portCheck.data);

  const poolList: EdgePool[] = edgePools.data ?? [];

  const handleToggleCdn = (enabled: boolean) => {
    if (!eligibility.eligible) return;
    if (!enabled) {
      setEdgeMode("off");
      return;
    }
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

  const exits = useMemo(
    () => filterRelayCandidateNodes(nodes, presets.data, { gateId }),
    [nodes, presets.data, gateId],
  );
  const exitFields = exitId ? { exit_not_allowed: "exit_id", exit_pending_rebind: "exit_id", exit_pinned_to_other_gate: "exit_id" } : exitErrorFields(chain.kind);
  const errorFields: Record<string, string> = {
    port_in_use: "port",
    port_in_use_on_gate: "port",
    invalid_port: "port",
    no_free_port: "port",
    edge_invalid_port: "port",
    edge_no_free_port: "port",
    invalid_reality_target: "target",
    reality_probe_failed: "target",
    invalid_node_settings: "advanced",
    cert_unavailable: "cert",
    gate_no_public_host: "gate",
    relay_requires_uot: "gate",
    relay_node_no_public_listener: "gate",
    invalid_name: "name",
    invalid_node_tags: "tags",
    edge_pool_not_found: "edge_pool_id",
    invalid_edge_pool: "edge_pool_id",
    invalid_edge_domain: "cdn_host",
    invalid_cdn_host: "cdn_host",
    edge_invalid_cdn_host: "cdn_host",
    ...exitFields,
  };
  // 错误落在「高级」里的字段时自动展开，否则看不到。
  const [more, setMore] = useState(false);

  const effectiveUserIds = useMemo(() => {
    if (selectedUserIds !== null) return selectedUserIds;
    return me.data ? [me.data.id] : [];
  }, [selectedUserIds, me.data]);

  const { manualUserCount, allNodesUserCount } = useMemo(() => {
    const list = usersQ.data ?? [];
    let allCount = 0;
    let manualCount = 0;
    for (const u of list) {
      if (u.all_nodes) allCount += 1;
      else if (effectiveUserIds.includes(u.id)) manualCount += 1;
    }
    return { manualUserCount: manualCount, allNodesUserCount: allCount };
  }, [usersQ.data, effectiveUserIds]);

  const toggleAuthorizedUser = (uid: number, checked: boolean) => {
    const baseSet = new Set(effectiveUserIds);
    if (checked) baseSet.add(uid);
    else baseSet.delete(uid);
    setSelectedUserIds([...baseSet]);
  };

  const save = useFormAction(
    (track) => {
      const mergedSettings: Record<string, string | number | boolean> = { ...advanced };
      if (cdnActive && cdnHost.trim()) {
        mergedSettings.cdn_host = cdnHost.trim();
      }
      const payload =
        role === "relay"
          ? {
              gate_id: gateId,
              role: "relay",
              name: name.trim(),
              tags,
              ...(exitId ? { exit_id: exitId } : { exit: chain }),
            }
          : {
              gate_id: gateId,
              role: "client",
              preset,
              name: name.trim(),
              admin_only: adminOnly,
              tags,
              port: Number(port) || 0,
              cert_id: certId || 0,
              reality_target: target.trim(),
              ...(exitId ? { exit_id: exitId } : { exit: chain }),
              edge_mode: activeEdgeMode,
              edge_pool_id: cdnActive ? edgePoolId || null : null,
              settings: mergedSettings,
              user_ids: adminOnly ? [] : effectiveUserIds,
            };
      return api("/admin/nodes", "POST", payload, { ...track, traceId }) as Promise<
        (NodeItem & { shares?: Share[] }) | { pending: PendingExit }
      >;
    },
    {
      wait: () => ({ label: role === "relay" ? `正在 ${gate?.name ?? "VPS"} 上新建隐藏中转节点` : `正在 ${gate?.name ?? "VPS"} 上新建 ${chosen?.name ?? ""} 节点` }),
      fields: errorFields,
      onError: (e) => {
        const f = e instanceof ApiError ? errorFields[e.code] : undefined;
        if (f && ["advanced", "cert", "port", "target"].includes(f)) setMore(true);
      },
      onSuccess: (n) => {
        done();
        if ("pending" in n) {
          setCandidate(n.pending);
          return;
        }
        setCreated(n);
        setShares(n.shares ?? []);
      },
    },
  );
  const address = useFormAction(
    () => api("/admin/gates/" + gateId, "PATCH", { public_host: host.trim() }, { traceId }) as Promise<Gate>,
    {
      fields: { invalid_public_host: "public_host", public_host_not_public: "public_host", public_host_unresolved: "public_host", public_host_lookup_failed: "public_host" },
      onSuccess: async (updated) => {
        setSavedGate(updated);
        setHostDraft(null);
        client.setQueryData<Gate[]>(["gates"], (items) => items?.map((g) => (g.id === updated.id ? updated : g)));
        void client.invalidateQueries({ queryKey: ["presets", updated.id] });
        done();
      },
    },
  );
  const addressNeeded = !!gate && !gate.public_host;
  const dirty =
    !shares &&
    !candidate &&
    (hostDraft !== null ||
      role !== "client" ||
      preset !== "vless-reality" ||
      name !== "" ||
      adminOnly ||
      tags.length > 0 ||
      port !== "" ||
      target !== "" ||
      certId !== 0 ||
      exitId !== 0 ||
      chain.kind !== "freedom" ||
      edgeMode !== "off" ||
      edgePoolId !== 0 ||
      cdnHost !== "" ||
      Object.keys(advanced).length > 0);
  const clearDirty = useUnsavedChanges(dirty);
  const discard = async () =>
    !dirty ||
    (await confirm(discardChangesConfirm("已保存的公网地址会保留，尚未创建的节点填写内容会丢失。")));
  const changeGate = async (id: number) => {
    if (id === gateId || hostSaving.current || save.busy || !(await discard())) return;
    clearDirty();
    setHostDraft(null);
    setSavedGate(null);
    address.reset();
    save.reset();
    setRole("client");
    setPreset("vless-reality");
    setAdvanced({});
    setCertId(0);
    setChain({ kind: "freedom" });
    setExitId(0);
    setName("");
    setAdminOnly(false);
    setSelectedUserIds(null);
    setTags([]);
    setPort("");
    setTarget("");
    setEdgeMode("off");
    setEdgePoolId(0);
    setCdnHost("");
    setMore(false);
    setGateId(id);
  };
  const submitWizard = async () => {
    if (addressNeeded) {
      if (hostSaving.current || !host.trim()) return;
      hostSaving.current = true;
      let ok = false;
      try {
        ok = await address.submit();
      } finally {
        hostSaving.current = false;
      }
      if (!ok) return;
    }
    if (save.busy) return;
    await save.submit();
  };
  const reset = () => {
    setMore(false);
    setRole("client");
    setChain({ kind: "freedom" });
    setExitId(0);
    setName("");
    setAdminOnly(false);
    setSelectedUserIds(null);
    setTags([]);
    setPort("");
    setTarget("");
    setCertId(0);
    setEdgeMode("off");
    setEdgePoolId(0);
    setCdnHost("");
    setAdvanced({});
    setShares(null);
    setCreated(null);
    setCandidate(null);
    save.reset();
    close();
  };
  const requestClose = async () => {
    if (hostSaving.current || (save.busy && !save.detachable)) return;
    if (save.busy || (await discard())) {
      clearDirty();
      save.leave();
      reset();
    }
  };
  // 页面感知：向导进行到第几步、未保存的填写内容（SOCKS5 密码只标已填 / 未填）。须在下面显示链接的提前返回之前调用。
  useConsoleContext(
    open && !shares
      ? {
          dialog: { title: "新建节点" },
          object: gate ? { type: "gate", name: gate.name, id: gate.id } : undefined,
          form: [
            field("role", "节点类型", role === "relay" ? "隐藏中转节点" : "客户端入口节点"),
            ...(role === "client" ? [field("preset", "协议方案", chosen?.name)] : []),
            field("gate", "VPS", gate?.name),
            field("public_host", "公网地址", gate?.public_host || host),
            field("chain", "出口", exitKindName[chain.kind]),
            ...(["socks5", "http", "https"].includes(chain.kind)
              ? [field("chain_address", "代理地址", chain.address), field("chain_port", "代理端口", chain.port), field("chain_password", "代理密码", chain.password, true)]
              : []),
            ...(chain.kind === "link" ? [field("chain_link", "节点链接", chain.link, true)] : []),
            field("name", "节点名称", name),
            ...(role === "client" && adminOnly ? [field("admin_only", "可见范围", "仅管理员")] : []),
            ...(tags.length > 0 ? [field("tags", "用途标签", tags.join("、"))] : []),
            ...(role === "client"
              ? [
                  field("port", "端口", port),
                  field("target", "伪装目标", target),
                  field("edge_mode", "CDN 优选模式", activeEdgeMode),
                  ...(cdnActive ? [field("edge_pool_id", "CF 优选池", edgePoolId), field("cdn_host", "CDN 回源域名", cdnHost)] : []),
                  ...Object.entries(advanced).map(([k, v]) => field("set." + k, chosen?.fields?.find((f) => f.key === k)?.label ?? k, v)),
                ]
              : []),
          ],
        }
      : null,
  );
  if (candidate)
    return (
      <Dialog open={open} onOpenChange={(o) => !o && reset()}>
        <DialogContent size="lg">
          <DialogTitle>出口已保存，等待验证</DialogTitle>
          <DialogDescription>节点尚未创建，验证通过后自动创建并下发。可以关闭窗口，稍后在落地代理页查看任务。</DialogDescription>
          <PendingExitStatusLine candidateId={candidate.id} gateId={gateId ?? undefined} onNavigate={reset} />
          <DialogFooter>
            <Button onClick={reset}>完成</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    );
  if (shares) {
    const createdEdge = created as NodeWithEdge | null;
    const coverage = createdEdge?.subscription_coverage;
    const coverageText = (() => {
      if (!coverage) {
        return "VPS 应用配置约需数秒。订阅覆盖范围未知，请核对下方链接或前往用户页确认分配。";
      }
      const userPart =
        coverage.authorized_users === 0
          ? "当前尚未授权给任何用户"
          : coverage.active_links > 0
            ? `已授权 ${coverage.authorized_users} 位用户、覆盖 ${coverage.active_links} 条启用订阅链接`
            : `已授权 ${coverage.authorized_users} 位用户，但尚未进入任何启用订阅链接（可在下方或用户详情中勾选加入）`;
      const edgePart =
        createdEdge?.edge_mode && createdEdge.edge_mode !== "off"
          ? coverage.edge_active_candidates > 0
            ? `；优选池含 ${coverage.edge_active_candidates} 条启用候选${coverage.edge_shadow_candidates > 0 ? `、${coverage.edge_shadow_candidates} 条灰度候选` : ""}`
            : "；当前优选池尚无启用（active）候选，暂不会下发优选线路"
          : "";
      return `VPS 应用配置约需数秒。${userPart}${edgePart}；其他用户可到`;
    })();
    return (
      <Dialog open={open} onOpenChange={(o) => !o && reset()}>
        <DialogContent size="lg">
          <DialogTitle>{isRelayNode(created) ? "隐藏中转节点已创建" : "节点已创建"}</DialogTitle>
          <DialogDescription>
            {isRelayNode(created) ? (
              "无公网监听端口，也不进入任何用户订阅；VPS 应用配置约需数秒。接下来可在其他入口节点中选用它作为落地。"
            ) : (
              <>
                {coverageText}{" "}
                <Link className="underline" to="/users" onClick={reset}>
                  用户
                </Link>{" "}
                或节点详情「授权与凭据」里调整。
              </>
            )}
          </DialogDescription>
          {created && <CreatedAccess node={created} gate={gate} />}
          {created && created.exit.kind !== "freedom" && (
            <small className="text-[var(--weir-ink-3)]">
              出口 {exitKindName[created.exit.kind]}：{probeText(pickExitProbe(created.exit, created.gate_id))}
            </small>
          )}
          {shares.length > 0 && <ShareList shares={shares} leave={reset} />}
          <DialogFooter>
            {created && !isRelayNode(created) && (
              <Button variant="outline" render={<Link to={`/links?node=${created.id}`} onClick={reset} />}>
                去订阅链接
              </Button>
            )}
            <Button onClick={reset}>完成</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    );
  }
  const gateReady = !!effectiveHost;
  const protocolReady =
    role === "relay"
      ? gateReady
      : gateReady && queryHost === effectiveHost && !presets.isPending && !presets.isFetching && !presets.error && !!chosen && chosen.available !== false;
  const cdnInvalid = role === "client" && cdnActive && (!edgePoolId || !cdnHost.trim());
  const blocked =
    !protocolReady ||
    address.busy ||
    !!portOccupiedError ||
    cdnInvalid ||
    (chain.kind === "node" && exits.length === 0) ||
    (chain.kind === "source" && (!chain.source_id || !chain.match));
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) void requestClose();
      }}
    >
      <DialogContent size="lg">
        <DialogTitle>新建节点</DialogTitle>
        <Steps orientation="horizontal" aria-label="新建节点">
          <Step index={0} label="VPS" status={gateReady ? "complete" : "current"} />
          <Step index={1} label="协议" status={!gateReady ? "upcoming" : protocolReady ? "complete" : "current"} />
          <Step index={2} label="出口" status={protocolReady ? "current" : "upcoming"} />
          <Step index={3} label="创建" status="upcoming" />
        </Steps>
        <DialogDescription>创建后显示端口并后台实测，失败保留节点，可放行防火墙后重试；链式出口验证通过后才启用。</DialogDescription>
        <Form
          busy={save.busy || address.busy}
          errors={{ ...save.errors, ...address.errors }}
          onSubmit={() => {
            if (!blocked) void submitWizard();
          }}
        >
          {active.length === 0 ? (
            <State empty="还没有已连接的 VPS" detail="先在列表页添加 VPS 并执行安装命令。" />
          ) : (
            <Field label="VPS" name="gate" required>
              <Select required value={gateId ? String(gateId) : ""} onValueChange={(v) => void changeGate(Number(v))}>
                <SelectTrigger>
                  <SelectValue>{gate ? gate.name : "请选择"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {active.map((g) => (
                    <SelectItem key={g.id} value={String(g.id)}>
                      {g.name}
                      {g.online ? "" : "（离线）"}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          )}
          {gate && !gate.online && <Notice tone="warn">这台 VPS 当前离线，无法实测伪装目标与链式代理。</Notice>}
          {addressNeeded && (
            <Field
              label="节点连接地址"
              name="public_host"
              required
              data-tour="node-public-host"
              hint={
                gate.public_host_hint
                  ? "已填入本机识别的公网 IP，请核对后直接点「保存地址并创建节点」；也可改为其他公网 IP 或直连域名。"
                  : "填写客户端连接这台 VPS 的公网 IP 或直连域名，将随节点一并保存。"
              }
            >
              <Input
                required
                value={host}
                onChange={(e) => {
                  setHostDraft(e.target.value);
                  address.reset();
                }}
                placeholder="公网 IP 或域名"
              />
            </Field>
          )}
          <Field label="节点类型" name="role">
            <RadioGroup aria-label="节点类型" value={role} onValueChange={(v) => setRole(String(v) as NodeRole)} className="grid gap-2 sm:grid-cols-2">
              <ChoiceCard selected={role === "client"} render={<label />} className="min-w-0 cursor-pointer">
                <span className="flex items-center gap-2">
                  <Radio value="client" />
                  <strong className="truncate">客户端入口节点</strong>
                </span>
                <small className="text-[var(--weir-ink-3)]">分配公网端口与协议凭据，可分配给用户订阅</small>
              </ChoiceCard>
              <ChoiceCard selected={role === "relay"} render={<label />} className="min-w-0 cursor-pointer">
                <span className="flex items-center gap-2">
                  <Radio value="relay" />
                  <strong className="truncate">隐藏中转落地节点</strong>
                </span>
                <small className="text-[var(--weir-ink-3)]">不开放公网入站、不进订阅，专供入口 VPS 经内部 UoT 转发</small>
              </ChoiceCard>
            </RadioGroup>
          </Field>
          {role === "client" ? (
            <>
              <Field label="协议" data-tour="node-preset">
                <PresetChoice
                  hasGate={!!gateId}
                  presets={presets}
                  value={preset}
                  onChange={(v) => {
                    setPreset(v);
                    setAdvanced({});
                  }}
                />
              </Field>
              {chosen?.note && <Notice tone="warn">{chosen.note}</Notice>}
            </>
          ) : (
            <div className="stack">
              <Notice tone="info">隐藏中转节点不监听公网端口、不生成客户端订阅链接，可作为多台入口 VPS 共享落地目标，通过内部加密 sing-box UoT 承载 TCP / UDP。</Notice>
              <Field label="节点名称" name="name" hint="留空自动命名">
                <Input maxLength={100} value={name} placeholder={gate ? `${gate.name} 中转` : ""} onChange={(e) => setName(e.target.value)} />
              </Field>
            </div>
          )}

          <div className="stack rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-fill-4)] p-[var(--weir-space-3)]">
            <SwitchField
              placement="end"
              label="开启 CF CDN 优选接入"
              description={
                eligibility.eligible
                  ? "使用 Cloudflare 优选 IP / 域名入口分担中转，需配合可信证书及 CF 支持的 HTTPS 端口。"
                  : "当前选择的节点类型或协议暂不支持 Cloudflare CDN 中转。"
              }
              disabled={!eligibility.eligible}
              checked={cdnActive}
              onCheckedChange={handleToggleCdn}
            />
            {!eligibility.eligible && (
              <Notice tone="info">{eligibility.reason}</Notice>
            )}
            {cdnActive && (
              <div className="stack border-t border-[var(--weir-line-soft)] pt-[var(--weir-space-3)]">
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
                    label="CF 优选池"
                    name="edge_pool_id"
                    required
                    customError={!edgePoolId ? "请选择一个 CF 优选池" : ""}
                    hint={
                      <>
                        订阅按优选池 Top-K 策略与网络桶评分选路。
                        <TextLink render={<Link to={edgePoolId ? objectHref({ type: "edge_pool", id: edgePoolId }) : "/edge-pools"} onClick={() => { clearDirty(); reset(); }} />}>管理 CF 优选池</TextLink>
                      </>
                    }
                  >
                    {edgePools.isPending || edgePools.error ? (
                      <State loading={edgePools.isPending} error={edgePools.error} onRetry={() => void edgePools.refetch()} />
                    ) : (
                      <Select value={edgePoolId ? String(edgePoolId) : ""} onValueChange={(v) => setEdgePoolId(Number(v))}>
                        <SelectTrigger>
                          <SelectValue>
                            {poolList.find((p) => p.id === edgePoolId)?.name ?? (poolList.length === 0 ? "暂无优选池，请先新建" : "请选择优选池")}
                          </SelectValue>
                        </SelectTrigger>
                        <SelectContent>
                          {poolList.map((p) => {
                            const activeCount = p.active_count ?? p.counts?.active ?? 0;
                            const totalCount = p.candidate_count ?? 0;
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
                    customError={cdnActive && !cdnHost.trim() ? "请填写 Cloudflare 代理域名" : ""}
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
                          填写已开启橙云代理的域名，或前往{" "}
                          <TextLink render={<Link to="/system?tab=domain&setting=cloudflare" onClick={() => { clearDirty(); reset(); }} />}>Cloudflare 设置</TextLink>{" "}
                          开启托管。
                        </>
                      )
                    }
                  >
                    <Input
                      required={cdnActive}
                      autoComplete="off"
                      placeholder={suggestedHost || "例如 edge-node.example.com"}
                      value={cdnHost}
                      onChange={(e) => setCdnHost(e.target.value)}
                    />
                  </Field>
                </FormGrid>

                <Field
                  label="CDN 回源监听端口"
                  name="port"
                  customError={portOccupiedError}
                  hint="留空或点击下方白名单端口标签快速预设；将同步应用到高级端口字段。"
                >
                  <Input
                    inputMode="numeric"
                    className="font-[family-name:var(--weir-mono)] tabular-nums"
                    placeholder={`推荐 ${recommendedPort}`}
                    value={port}
                    onChange={(e) => setPort(e.target.value.replace(/\D/g, ""))}
                  />
                </Field>
                <CdnPortHint
                  portValue={port}
                  onSelectPort={setPort}
                  gate={gate}
                  nodes={nodes}
                  cdnActive={cdnActive}
                />
              </div>
            )}
          </div>

          <ExitSelector
            gateId={gateId ?? 0}
            exitId={exitId}
            onExitId={(id) => setExitId(id ?? 0)}
            value={chain}
            onChange={setChain}
            admin
            sourcePath="/admin/chain-sources"
            nodes={exits}
            nodeHint="先在另一台 VPS 上创建节点或中转节点后即可选作中转落地。"
          />
          <small className="text-[var(--weir-ink-3)]">
            按网站分流或配置用户自己的链式线路，请在{" "}
            <Link className="underline" to="/proxy">
              分组与分流
            </Link>{" "}
            中设置。
          </small>
          <NodeTagsField value={tags} onChange={setTags} disabled={save.busy || address.busy} />
          {role === "client" && (
            <SwitchField
              placement="end"
              label="仅管理员可见"
              description="开启后仅管理员可使用与测试，所有普通用户（含全部节点用户）不可见也不分配凭据。"
              disabled={save.busy || address.busy}
              checked={adminOnly}
              onCheckedChange={setAdminOnly}
            />
          )}
          {role === "client" && !adminOnly && (
            <Field
              label={
                usersQ.data
                  ? `授权用户（手动 ${manualUserCount} 位 · 全部节点用户 ${allNodesUserCount} 位）`
                  : "授权用户"
              }
              name="user_ids"
              hint="勾选创建后立即分配的用户；拥有「全部节点」权限的用户会自动继承。创建后也可在节点详情「授权与凭据」调整。"
            >
              {usersQ.isPending ? (
                <State loading />
              ) : usersQ.error ? (
                <State error={usersQ.error} onRetry={() => void usersQ.refetch()} />
              ) : (usersQ.data?.length ?? 0) === 0 ? (
                <small className="text-[var(--weir-ink-3)]">暂无用户可选</small>
              ) : (
                <div className="grid max-h-[161px] gap-1.5 overflow-y-auto rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-2.5 sm:grid-cols-2">
                  {usersQ.data!.map((u) => {
                    const isAllNodes = Boolean(u.all_nodes);
                    const checked = isAllNodes || effectiveUserIds.includes(u.id);
                    const display = u.name ? `${u.name}（${u.email}）` : u.email;
                    return (
                      <label key={u.id} className="flex min-w-0 cursor-pointer items-center gap-2 rounded-[var(--weir-radius)] px-1.5 py-1 text-meta hover:bg-[var(--weir-fill-4)]">
                        <Checkbox
                          checked={checked}
                          disabled={isAllNodes || save.busy || address.busy}
                          onCheckedChange={(v) => {
                            if (!isAllNodes) toggleAuthorizedUser(u.id, Boolean(v));
                          }}
                        />
                        <span className="min-w-0 flex-1 truncate">{display}</span>
                        {isAllNodes && <Badge variant="soft" tone="info">全部节点</Badge>}
                      </label>
                    );
                  })}
                </div>
              )}
            </Field>
          )}
          {role === "client" && (
            <div data-tour="node-options">
              <Collapsible key={more ? "more" : "less"} title="高级：名称、端口、证书" defaultOpen={more}>
                <div className="grid gap-[var(--weir-gap-9)] pt-1">
                  <FormGrid>
                    <Field label="节点名称" hint="留空自动命名">
                      <Input
                        maxLength={100}
                        value={name}
                        placeholder={gate && chosen ? `${gate.name} ${chosen.name}` : ""}
                        onChange={(e) => setName(e.target.value)}
                      />
                    </Field>
                    {!cdnActive ? (
                      <Field label="监听端口" name="port" customError={portOccupiedError} hint="留空自动分配空闲端口">
                        <Input
                          inputMode="numeric"
                          className="font-[family-name:var(--weir-mono)] tabular-nums"
                          placeholder="自动分配"
                          value={port}
                          onChange={(e) => setPort(e.target.value.replace(/\D/g, ""))}
                        />
                      </Field>
                    ) : (
                      <Field label="监听端口" hint="已在上方「CF CDN 优选接入」中统一设置回源监听端口。">
                        <Input
                          readOnly
                          aria-label="监听端口（已在上方 CF CDN 区设置）"
                          className="font-[family-name:var(--weir-mono)] tabular-nums text-[var(--weir-ink-3)]"
                          value={port || `推荐 ${recommendedPort}`}
                        />
                      </Field>
                    )}
                  </FormGrid>
                  {!cdnActive && (
                    <CdnPortHint
                      portValue={port}
                      onSelectPort={setPort}
                      gate={gate}
                      nodes={nodes}
                      cdnActive={false}
                    />
                  )}
                  {chosen?.id === "vless-reality" && (
                    <Field label="伪装目标" name="target" hint="留空由这台 VPS 用 DoH 探测 TLS 1.3 / h2 最快目标站点">
                      <Input value={target} placeholder="www.microsoft.com" onChange={(e) => setTarget(e.target.value)} />
                    </Field>
                  )}
                  {chosen && chosen.cert !== "none" && (
                    <Field
                      label="证书"
                      name="cert"
                      hint={chosen.cert === "required" ? "默认由系统准备或复用「系统设置 → 域名与证书」" : "默认共用本机自签证书并固定订阅指纹"}
                    >
                      <Select value={String(certId)} onValueChange={(v) => setCertId(Number(v))}>
                        <SelectTrigger>
                          <SelectValue>{certs.data?.find((c) => c.id === certId)?.domain ?? "由系统准备"}</SelectValue>
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="0">由系统准备</SelectItem>
                          {(certs.data ?? [])
                            .filter((c) => !c.gate_id || c.gate_id === gateId)
                            .map((c) => (
                              <SelectItem key={c.id} value={String(c.id)}>
                                {c.domain}（{c.name}）
                              </SelectItem>
                            ))}
                        </SelectContent>
                      </Select>
                    </Field>
                  )}
                  {chosen && !!chosen.fields?.length && (
                    <Field label="方案字段" name="advanced" hint="留空使用方案默认值">
                      <AdvancedFields fields={chosen.fields} value={advanced} onChange={setAdvanced} />
                    </Field>
                  )}
                </div>
              </Collapsible>
            </div>
          )}
          <DialogFooter error={address.error || save.error} status={save.wait && <WaitText wait={save.wait} />}>
            <Button type="button" variant="ghost" disabled={save.busy || address.busy} onClick={() => void requestClose()}>
              取消
            </Button>
            <Button
              data-tour="node-submit"
              type="submit"
              disabled={blocked}
              busy={address.busy || save.busy}
              busyText={address.busy ? "正在保存地址…" : "正在保存并下发…"}
            >
              {addressNeeded ? "保存地址并创建节点" : "创建节点"}
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

// CreatedAccess：外部连接在中心后台检查（等 VPS 应用了新配置再连，最多约 1 分钟）：结果出来之前每 2 秒刷新，
// 不停在创建那一刻的「还没有检查过」。超过 100 秒还没有结果时如实写明，不再刷新。
function CreatedAccess({ node, gate }: { node: NodeItem; gate?: Gate }) {
  const [since] = useState(() => Date.now());
  const checked = nodeReachSettled;
  const q = useQuery({
    queryKey: ["node", node.id, "reach"],
    queryFn: () => api("/admin/nodes/" + node.id) as Promise<NodeItem>,
    initialData: node,
    refetchInterval: (query) => (checked(query.state.data) && query.state.data?.test?.status !== "pending" || Date.now() - since > 100_000 ? false : liveRefetch(2000, 15_000)),
  });
  const n = q.data ?? node;
  if (isRelayNode(n)) {
    return (
      <div className="stack">
        <Notice tone="ok">隐藏中转节点已保存，内部加密 UoT 将随 VPS 配置同步就绪，无需公网探活。</Notice>
        {n.warnings?.map((w) => <Notice key={w} tone="warn">{w}</Notice>)}
      </div>
    );
  }
  const done = checked(n);
  const reach =
    n.readiness?.state === "credentials"
      ? { status: "unknown" as const, why: n.readiness.why }
      : done
        ? n.reach
        : { status: "unknown" as const, why: Date.now() - since > 100_000 ? n.readiness?.why || "100 秒内没有得到检查结果，稍后在节点详情里查看" : "正在检查：等 VPS 应用新配置后从中心连接一次" };
  return (
    <div className="stack">
      <Notice tone="ok">
        节点已保存，端口 {n.port}。配置
        {n.application?.state === "applied" ? "已应用" : n.application?.state === "failed" ? "应用失败" : "待应用"}
        ，实测会在后台进行。
      </Notice>
      {n.warnings?.map((w) => (
        <Notice key={w} tone="warn">
          {w}
        </Notice>
      ))}
      <NodeAccess ports={n.ports} reach={reach} />
      <NodeTestControl node={n} gate={gate} detail />
    </div>
  );
}

// AdvancedFields 按方案给出的字段说明渲染；只记改过的字段，留空即用默认值。
export function AdvancedFields({
  fields,
  value,
  onChange,
}: {
  fields: PresetField[];
  value: Record<string, string | number | boolean>;
  onChange: (v: Record<string, string | number | boolean>) => void;
}) {
  const set = (key: string, v: string | number | boolean | undefined) => {
    const next = { ...value };
    if (v === undefined || v === "") delete next[key];
    else next[key] = v;
    onChange(next);
  };
  return (
    <FormGrid>
      {fields.map((f) => {
        const label = f.unit ? `${f.label}（${f.unit}）` : f.label;
        const v = value[f.key];
        switch (f.kind) {
          case "bool":
            return <SwitchField key={f.key} label={label} description={f.hint} checked={v === true} onCheckedChange={(on) => set(f.key, on)} />;
          case "select":
            return (
              <Field key={f.key} label={label} hint={f.hint}>
                <Select value={v === undefined ? "__default" : String(v)} onValueChange={(x) => (x === "__default" ? set(f.key, undefined) : onChange({ ...value, [f.key]: String(x) }))}>
                  <SelectTrigger>
                    <SelectValue>{v === undefined ? "方案默认" : f.options?.find(([o]) => o === v)?.[1] ?? String(v)}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__default">方案默认</SelectItem>
                    {(f.options ?? []).map(([o, text]) => (
                      <SelectItem key={o || "none"} value={o}>
                        {text}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            );
          case "number":
            return (
              <Field key={f.key} label={label} hint={f.hint}>
                <Input
                  inputMode="numeric"
                  placeholder="方案默认"
                  value={v === undefined ? "" : String(v)}
                  onChange={(e) => {
                    const d = e.target.value.replace(/\D/g, "");
                    set(f.key, d ? Number(d) : undefined);
                  }}
                />
              </Field>
            );
          default:
            return (
              <Field key={f.key} label={label} hint={f.hint}>
                <Input placeholder="方案默认" value={v === undefined ? "" : String(v)} onChange={(e) => set(f.key, e.target.value.trim())} />
              </Field>
            );
        }
      })}
    </FormGrid>
  );
}

// ShareList：新节点上的链接；点「二维码」展开，拿不到链接时说明原因。链接没包含新节点时给「去加上」，点了关掉这个窗口再跳过去。
function ShareList({ shares, leave }: { shares: Share[]; leave: () => void }) {
  const { masked } = usePrivacy();
  const [qr, setQr] = useState("");
  return (
    <ul className="stack">
      {shares.map((s) => (
        <li key={s.user_id} className="rounded-[var(--weir-radius)] border border-[var(--weir-line)] p-3">
          <Link
            to={objectHref({ type: "user", id: s.user_id })}
            onClick={leave}
            className="text-body font-semibold weir-hit relative text-[var(--weir-accent-text)] underline-offset-4 transition-opacity hover:underline active:opacity-60"
          >
            {s.name ? `${s.name}（${s.email}）` : s.email}
          </Link>
          {s.error ? (
            <div className="mt-1 flex flex-wrap items-center gap-2">
              <small className="text-[var(--weir-warn-ink)]">{s.error}</small>
              <Button size="xs" variant="outline" render={<Link to={objectHref({ type: "user", id: s.user_id })} onClick={leave} />}>
                去用户详情加上
              </Button>
            </div>
          ) : (
            s.links.map((l) => (
              <div key={l.link + l.uri} className="mt-2 stack">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant="soft" tone="neutral">
                    {l.link}
                  </Badge>
                  {l.uri ? (
                    <Button size="xs" variant="outline" aria-expanded={qr === l.uri} onClick={() => setQr(qr === l.uri ? "" : l.uri)}>
                      二维码
                    </Button>
                  ) : (
                    <small className="text-[var(--weir-bad-ink)]">{l.error || "暂时生成不了链接"}</small>
                  )}
                </div>
                {l.uri && <CopyField label="节点链接" value={l.uri} displayValue={maskURLHost(l.uri, masked)} />}
                {qr === l.uri && l.uri && (
                  <div className="qr-code mx-auto">
                    <MaskedQR masked={masked}>
                      <QRCodeSVG value={l.uri} size={200} title="节点二维码" />
                    </MaskedQR>
                  </div>
                )}
              </div>
            ))
          )}
        </li>
      ))}
    </ul>
  );
}

// PresetChoice：常用的四个（含 CF 兼容 TLS 方案）直接列出，其余折叠；选中的不在常用里时展开。这台 VPS 用不了的方案不能选，写明原因。
function PresetChoice({ hasGate, presets, value, onChange }: { hasGate: boolean; presets: ReturnType<typeof useQuery<PresetWithTransport[]>>; value: string; onChange: (v: string) => void }) {
  if (!hasGate) return <Notice tone="info">请先在上方选择一台 VPS，再加载可用的协议方案。</Notice>;
  if (presets.isPending || presets.error) return <State loading={presets.isPending} error={presets.error} onRetry={() => presets.refetch()} />;
  const card = (p: PresetWithTransport) => {
    const off = p.available === false;
    const tp = inferPresetTransport(p);
    const cfOk = !off && cdnEligibility({ role: "client", protocol: p.protocol, network: tp.network, security: tp.security, certMode: p.cert }).eligible;
    return (
      <ChoiceCard key={p.id} selected={p.id === value} render={<label />} className={off ? "opacity-55" : "cursor-pointer"}>
        <Radio value={p.id} disabled={off} className="sr-only" />
        <span className="flex items-center justify-between gap-2">
          <strong className="truncate">{p.name}</strong>
          <span className="flex shrink-0 items-center gap-1">
            {off ? (
              <Badge variant="soft" tone="neutral">不可用</Badge>
            ) : (
              <>
                {p.id === recommended[0] && <Badge variant="soft" tone="info">推荐</Badge>}
                {cfOk && <Badge variant="soft" tone="ok">支持 CF</Badge>}
              </>
            )}
          </span>
        </span>
        <small className={off ? "text-fine text-[var(--weir-warn-ink)]" : "text-fine text-[var(--weir-ink-3)]"}>{off ? p.why : p.summary.replace("（推荐）", "")}</small>
      </ChoiceCard>
    );
  };
  const top = presets.data.filter((p) => recommended.includes(p.id));
  const rest = presets.data.filter((p) => !recommended.includes(p.id));
  return (
    <RadioGroup aria-label="协议方案" className="stack" value={value} onValueChange={(v) => onChange(String(v))}>
      <div className="grid gap-2 sm:grid-cols-2">{top.map(card)}</div>
      {rest.length > 0 && (
        <Collapsible title={`更多协议（${rest.length}）`} defaultOpen={rest.some((p) => p.id === value)}>
          <div className="grid gap-2 sm:grid-cols-2">{rest.map(card)}</div>
        </Collapsible>
      )}
    </RadioGroup>
  );
}

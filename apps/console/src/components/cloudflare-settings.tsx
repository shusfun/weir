// Cloudflare 账号托管、一级子域名与按 VPS 精确证书设置组件（系统设置「域名与证书」弹窗与页内通用）。
// API Token 留空提交时不发送该键，保留服务端已存凭据；绝不把 Token 原文回传给前端或 dsh 上下文。
import { useState } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionButton,
  ActionGroup,
  Badge,
  Button,
  Chip,
  Collapsible,
  Field,
  Form,
  FormGrid,
  Input,
  InsetRow,
  InsetRows,
  Notice,
  PasswordInput,
  StatusLamp,
  SwitchField,
  TextLink,
  useConfirm,
  useToast,
  type ActionState,
} from "@weir/ui";
import { api, ApiError } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useDraft } from "../lib/dirty";
import { date } from "../lib/models";
import { formatHost, usePrivacy } from "../lib/privacy";
import { useQuery } from "../lib/query";
import { CloudflareCenterAccess } from "./cloudflare-center-access";
import { State } from "./feedback";
import { GateOriginSection } from "./gate-origin";
import { JobLine, latestJob, useJobs, useStartedJob } from "./job";
import { ObjectLink } from "./object-link";
import { Section } from "./system-settings";
import { ActionsWait, WaitText } from "./wait";

export interface CloudflareManagedRecord {
  hostname?: string;
  record_id?: string;
  type?: string;
  ip?: string;
  gate_id?: number;
  gate_name?: string;
  orphaned?: boolean;
  legacy?: boolean;
  manual_origin?: boolean;
  stale_record_ids?: string[];
  cert_id?: number | null;
  cert_health?: string | null;
  cert_not_after?: string | null;
  updated_at?: string;
}

export interface CloudflareLegacyRecord {
  gate_id: number;
  gate_name?: string;
  hostname: string;
  target_hostname?: string;
  record_id?: string;
  orphaned?: boolean;
}

export interface CloudflareStaleRecord {
  gate_id: number;
  gate_name?: string;
  hostname?: string;
  record_id?: string;
  stale_record_ids?: string[];
  stale_count?: number;
  orphaned?: boolean;
}

export interface CloudflareSettings {
  enabled: boolean;
  token_set: boolean;
  zone_id: string;
  zone_name: string;
  subdomain_prefix: string;
  wildcard_cert_id?: number | null;
  wildcard_cert_health?: string | null;
  wildcard_not_after?: string | null;
  verified_at?: string | null;
  managed_records_count?: number | null;
  orphaned_records_count?: number | null;
  managed_records?: Record<string, CloudflareManagedRecord> | null;
  migration_pending?: boolean;
  legacy_records?: CloudflareLegacyRecord[] | null;
  stale_records_count?: number | null;
  stale_records?: CloudflareStaleRecord[] | null;
  last_error?: string | null;
  origin_rules?: {
    status?: string | null;
    count?: number | null;
    synced_at?: string | null;
    error?: string | null;
  } | null;
}

export function countCloudflareStaleRecords(value: CloudflareSettings): number {
  if (typeof value.stale_records_count === "number") {
    return Math.max(0, Math.trunc(value.stale_records_count));
  }
  if (Array.isArray(value.stale_records)) {
    return value.stale_records.reduce((sum, item) => {
      if (Array.isArray(item.stale_record_ids)) return sum + item.stale_record_ids.length;
      if (typeof item.stale_count === "number") return sum + Math.max(0, Math.trunc(item.stale_count));
      return sum + 1;
    }, 0);
  }
  return Object.values(value.managed_records ?? {}).reduce(
    (sum, rec) => sum + (rec.stale_record_ids?.length ?? 0),
    0,
  );
}

interface CloudflareZoneOption {
  id: string;
  name: string;
}

interface CloudflareTestResponse {
  ok: boolean;
  need_zone?: boolean;
  zone_id?: string;
  zone_name?: string;
  zones?: CloudflareZoneOption[];
  error?: string;
}

const certHealthMap: Record<string, { label: string; tone: "ok" | "warn" | "bad" | "neutral" }> = {
  ready: { label: "正常", tone: "ok" },
  renewing: { label: "续签中", tone: "warn" },
  pending: { label: "申请中", tone: "neutral" },
  failed: { label: "签发失败", tone: "bad" },
  expired: { label: "已过期", tone: "bad" },
  unknown: { label: "未知", tone: "neutral" },
};

export function useCloudflareSettings(enabled = true) {
  return useQuery({
    queryKey: ["cloudflare-settings"],
    queryFn: () => api("/admin/settings/cloudflare") as Promise<CloudflareSettings>,
    enabled,
  });
}

function firstLevelPreview(prefix: string, zoneName: string) {
  const cleanPrefix = prefix.trim().toLowerCase().replace(/^\*\./, "").replace(/\.$/, "");
  const cleanZone = zoneName.trim().toLowerCase().replace(/\.$/, "");
  if (!cleanZone) return "";
  if (cleanPrefix) return `${cleanPrefix}-<slug>-<id>.${cleanZone}`;
  return `<slug>-<id>.${cleanZone}`;
}

function summarizeExactCerts(records: CloudflareManagedRecord[]): {
  label: string;
  tone: "ok" | "warn" | "bad" | "neutral";
  detail: string;
} {
  const active = records.filter((r) => !r.orphaned);
  if (active.length === 0) {
    return {
      label: "待绑定 VPS",
      tone: "neutral",
      detail: "为 VPS 创建 Cloudflare 托管解析时，将自动经 DNS-01 签发并续签该 VPS 的精确证书。",
    };
  }
  const bad = active.filter((r) => r.cert_health === "failed" || r.cert_health === "expired").length;
  const renewing = active.filter((r) => r.cert_health === "renewing").length;
  const ready = active.filter((r) => r.cert_health === "ready").length;
  const unknown = active.length - bad - renewing - ready;
  const parts = [
    bad > 0 ? `${bad} 异常` : "",
    renewing > 0 ? `${renewing} 续签中` : "",
    unknown > 0 ? `${unknown} 未知/待签` : "",
    ready > 0 ? `${ready} 正常` : "",
  ].filter(Boolean);
  const tone: "ok" | "warn" | "bad" | "neutral" =
    bad > 0 ? "bad" : renewing > 0 || unknown > 0 ? "warn" : "ok";
  return {
    label: parts.join(" · ") || "未知",
    tone,
    detail: "每台 VPS 使用独立的一级子域名与 DNS-01 精确证书，兼容 Cloudflare 免费版 Universal SSL。",
  };
}

export function isCloudflareCenterConfigured(
  data: Pick<CloudflareSettings, "enabled" | "token_set" | "zone_id" | "zone_name"> | null | undefined,
): boolean {
  return Boolean(data?.enabled && data?.token_set && data?.zone_id && data?.zone_name);
}

export function CloudflareSettingsCard() {
  const q = useCloudflareSettings(true);
  const configured = isCloudflareCenterConfigured(q.data);
  return (
    <>
      <Section
        title="Cloudflare 托管与精确证书"
        description="为每台 VPS 分配一级子域名记录并自动经 DNS-01 签发按 VPS 精确证书，适配 Cloudflare 免费版通用边缘证书并隔离回源凭据。"
      >
        {q.isPending || q.error || !q.data ? (
          <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} />
        ) : (
          <CloudflareSettingsForm value={q.data} refetch={() => void q.refetch()} />
        )}
      </Section>
      {configured && <CloudflareCenterAccess />}
      <GateOriginSection />
    </>
  );
}

function CloudflareSettingsForm({ value, refetch }: { value: CloudflareSettings; refetch: () => void }) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const toast = useToast();
  const { masked } = usePrivacy();
  const cfJobs = useJobs("cloudflare");
  const startedJob = useStartedJob();

  const draft = useDraft({
    enabled: value.enabled,
    api_token: "",
    zone_id: value.zone_id ?? "",
    zone_name: value.zone_name ?? "",
    subdomain_prefix: value.subdomain_prefix ?? "",
  });
  const f = draft.value;
  const setF = draft.set;
  const dirty = draft.changed;

  const [testOutcome, setTestOutcome] = useState<{ tone: "ok" | "warn" | "bad"; text: string; zones?: CloudflareZoneOption[] } | null>(null);
  const [originRulesError, setOriginRulesError] = useState<string | null>(null);
  const [cleanupError, setCleanupError] = useState<string | null>(null);
  const [migrateJobId, setMigrateJobId] = useState<string | null>(null);
  const [migrateError, setMigrateError] = useState<string | null>(null);

  useConsoleContext({
    form: [
      field("enabled", "启用 Cloudflare 托管", f.enabled ? "已开启" : "已停用"),
      field("api_token", "API Token", f.api_token || (value.token_set ? "set" : ""), true),
      field("zone_id", "Zone ID", f.zone_id),
      field("zone_name", "根域名", f.zone_name),
      field("subdomain_prefix", "一级子域名前缀", f.subdomain_prefix),
    ],
  });

  const refreshRelated = async () => {
    await Promise.all([
      client.invalidateQueries({ queryKey: ["cloudflare-settings"] }),
      client.invalidateQueries({ queryKey: ["certs"] }),
      client.invalidateQueries({ queryKey: ["gates"] }),
      client.invalidateQueries({ queryKey: ["nodes"] }),
    ]);
    refetch();
  };

  const save = useFormAction(
    () => {
      const payload: {
        enabled: boolean;
        api_token?: string;
        zone_id: string;
        zone_name: string;
        subdomain_prefix: string;
      } = {
        enabled: f.enabled,
        zone_id: f.zone_id.trim(),
        zone_name: f.zone_name.trim(),
        subdomain_prefix: f.subdomain_prefix.trim().toLowerCase(),
      };
      if (f.api_token.trim()) payload.api_token = f.api_token.trim();
      return api("/admin/settings/cloudflare", "PUT", payload) as Promise<CloudflareSettings>;
    },
    {
      ok: "Cloudflare 托管配置已保存",
      fields: {
        invalid_dns_provider: "zone_id",
        invalid_domain: "zone_name",
        invalid_edge_domain: "subdomain_prefix",
        cf_migration_in_progress: "subdomain_prefix",
      },
      onSuccess: async (saved) => {
        const nextValue: CloudflareSettings = {
          ...saved,
          verified_at: saved.verified_at ?? value.verified_at ?? null,
        };
        client.setQueryData<CloudflareSettings>(["cloudflare-settings"], nextValue);
        draft.commit({
          enabled: nextValue.enabled,
          api_token: "",
          zone_id: nextValue.zone_id ?? f.zone_id.trim(),
          zone_name: nextValue.zone_name ?? f.zone_name.trim(),
          subdomain_prefix: nextValue.subdomain_prefix ?? f.subdomain_prefix.trim().toLowerCase(),
        });
        await refreshRelated();
      },
    },
  );

  const { run, isBusy, waitFor } = useRowAction<string>();

  const testState: ActionState = isBusy("test")
    ? "busy"
    : testOutcome?.tone === "ok"
      ? "ok"
      : testOutcome?.tone === "bad"
        ? "error"
        : "idle";

  const originRulesInfo = value.origin_rules ?? null;
  const originRulesStatusRaw = (originRulesInfo?.status ?? "").trim().toLowerCase();
  const originRulesBadge: { label: string; tone: "ok" | "warn" | "bad" | "neutral"; lamp: "ok" | "warn" | "bad" | "unknown" } =
    originRulesStatusRaw === "ok"
      ? { label: "已同步", tone: "ok", lamp: "ok" }
      : originRulesStatusRaw === "permission_missing"
        ? { label: "缺少权限", tone: "warn", lamp: "warn" }
        : originRulesStatusRaw === "error"
          ? { label: "同步失败", tone: "bad", lamp: "bad" }
          : { label: "未知", tone: "neutral", lamp: "unknown" };
  const originRulesCount =
    typeof originRulesInfo?.count === "number" && Number.isFinite(originRulesInfo.count)
      ? Math.max(0, Math.trunc(originRulesInfo.count))
      : null;
  const originRulesState: ActionState = isBusy("origin-rules")
    ? "busy"
    : originRulesStatusRaw === "ok" && !originRulesError
      ? "ok"
      : originRulesError || originRulesStatusRaw === "error"
        ? "error"
        : "idle";

  const handleSyncOriginRules = async () => {
    setOriginRulesError(null);
    let captured = "";
    const ok = await run(
      "origin-rules",
      async (track) => {
        try {
          const res = (await api("/admin/settings/cloudflare/origin-rules/sync", "POST", {}, track)) as {
            ok?: boolean;
            managed_rules?: number;
            preserved_custom?: number;
            synced_at?: string;
          };
          const managedCount = typeof res?.managed_rules === "number" ? res.managed_rules : null;
          const preservedCount = typeof res?.preserved_custom === "number" && res.preserved_custom > 0 ? res.preserved_custom : 0;
          toast("Cloudflare Origin Rules 已同步", {
            tone: "ok",
            description:
              managedCount !== null
                ? `已同步 ${managedCount} 条 443 回源规则${preservedCount > 0 ? `（已保留 ${preservedCount} 条用户自定义规则）` : "（已保留用户原有规则）"}。`
                : "443 回源规则已同步完成。",
          });
          await refreshRelated();
          return res;
        } catch (err) {
          captured = err instanceof Error ? err.message : String(err);
          await client.invalidateQueries({ queryKey: ["cloudflare-settings"] });
          throw err;
        }
      },
      undefined,
      {
        fail: "同步 Cloudflare Origin Rules 失败",
        wait: { label: "正在同步 Cloudflare Origin Rules（443 回源端口改写）", max: 20 },
      },
    );
    if (!ok && captured) {
      setOriginRulesError(captured);
    }
  };

  const handleTestClick = async () => {
    setTestOutcome(null);
    const body: { api_token?: string; zone_id?: string } = {};
    if (f.api_token.trim()) body.api_token = f.api_token.trim();
    if (f.zone_id.trim()) body.zone_id = f.zone_id.trim();
    let capturedError = "";
    const ok = await run(
      "test",
      async (track) => {
        try {
          const res = (await api("/admin/settings/cloudflare/test", "POST", body, track)) as CloudflareTestResponse;
          if (!res.ok) {
            if (res.need_zone) {
              const warnText =
                res.error || "检测到多个可用域名，请先点击下方域名芯片选择目标域名，再重新测通 DNS 读写权限。";
              setTestOutcome({
                tone: "warn",
                text: warnText,
                zones: res.zones,
              });
              toast("请先选择目标域名后再测通", { tone: "warn", description: warnText });
              return res;
            }
            throw new Error(res.error || "Token 或域名权限校验未通过");
          }
          if (res.zone_id && !f.zone_id.trim()) setF((prev) => ({ ...prev, zone_id: res.zone_id! }));
          if (res.zone_name && !f.zone_name.trim()) setF((prev) => ({ ...prev, zone_name: res.zone_name! }));
          setTestOutcome({
            tone: "ok",
            text: `权限校验通过：${res.zone_name ? formatHost(res.zone_name, masked) : f.zone_name.trim() ? formatHost(f.zone_name.trim(), masked) : "域名就绪"}${res.zone_id ? `（Zone ${res.zone_id}）` : ""}`,
            zones: res.zones,
          });
          toast("Cloudflare 权限测试通过", { tone: "ok" });
          await client.invalidateQueries({ queryKey: ["cloudflare-settings"] });
          return res;
        } catch (err) {
          capturedError = err instanceof Error ? err.message : String(err);
          throw err;
        }
      },
      undefined,
      {
        fail: "Cloudflare 测通失败",
        wait: { label: "正在验证 Cloudflare Token 与 DNS 权限", max: 20 },
      },
    );
    if (!ok && capturedError) {
      setTestOutcome({ tone: "bad", text: capturedError });
    }
  };

  const handleStartMigration = async (force = false, staleOnly = false) => {
    setMigrateError(null);
    await run(
      force ? "migrate-force" : "migrate",
      async () => {
        try {
          const res = (await api(
            force ? "/admin/settings/cloudflare/migrate?force=true" : "/admin/settings/cloudflare/migrate",
            "POST",
            {},
          )) as { job?: { id: string } };
          if (res?.job?.id) {
            setMigrateJobId(startedJob(res.job.id));
          }
          await refreshRelated();
        } catch (err) {
          const msg = err instanceof Error ? err.message : String(err);
          setMigrateError(msg);
          throw err;
        }
      },
      staleOnly
        ? force
          ? "已重新发起遗留旧 DNS 清理任务"
          : "已开始清理遗留的旧 Cloudflare DNS 记录"
        : force
          ? "已重新发起批量迁移任务"
          : "已开始批量迁移一级域名与精确证书",
      { fail: staleOnly ? "启动遗留旧记录清理失败" : "启动批量迁移失败" },
    );
  };

  const handleDelete = async () => {
    const first = await confirm({
      title: "停用并解绑 Cloudflare 托管？",
      description: "将清除已保存的 Cloudflare API Token 与托管配置；不会自动删除 Cloudflare 侧已创建的 DNS 记录。",
      confirmText: "解绑并停用",
      tone: "danger",
    });
    if (!first) return;

    await run(
      "delete",
      async () => {
        try {
          await api("/admin/settings/cloudflare", "DELETE");
        } catch (err) {
          if (err instanceof ApiError && err.status === 409) {
            const forced = await confirm({
              title: "存在仍由系统记录的 VPS 托管解析，仍要解绑？",
              description: `${err.message} 强制解绑后，这些 VPS 将不再由本面板自动更新 DNS，已有节点正在使用的精确证书会保留但无法再经 Cloudflare DNS-01 自动续签。`,
              confirmText: "强制解绑",
              tone: "danger",
            });
            if (!forced) return;
            await api("/admin/settings/cloudflare?force=true", "DELETE");
          } else {
            throw err;
          }
        }
        setTestOutcome(null);
        setCleanupError(null);
        setMigrateError(null);
        await refreshRelated();
        toast("Cloudflare 托管已停用并解绑", { tone: "ok" });
      },
      undefined,
      { fail: "解绑失败" },
    );
  };

  const handleCleanupRecord = async (gateKey: string, gateId: number, rec: CloudflareManagedRecord) => {
    setCleanupError(null);
    const label = rec.hostname || rec.gate_name || `VPS #${gateId}`;
    await run(
      `cleanup:${gateKey}`,
      async (track) => {
        try {
          await api(`/admin/settings/cloudflare/records/${gateId}`, "DELETE", undefined, track);
          await refreshRelated();
        } catch (err) {
          const msg = err instanceof Error ? err.message : String(err);
          setCleanupError(`${label}：${msg}`);
          if (err instanceof ApiError && err.code === "cf_record_not_found") {
            await refreshRelated();
          }
          throw err;
        }
      },
      "已清理遗留的 Cloudflare DNS 记录",
      {
        fail: "清理 Cloudflare DNS 记录失败",
        wait: { label: `正在清理 ${label} 的 Cloudflare DNS 记录`, max: 20 },
      },
    );
  };

  const recordsMap = value.managed_records ?? null;
  const recordEntries = recordsMap ? Object.entries(recordsMap) : [];
  const recordsCount =
    typeof value.managed_records_count === "number"
      ? value.managed_records_count
      : recordsMap
        ? recordEntries.length
        : null;
  const orphanedEntriesCount = recordEntries.filter(([, rec]) => Boolean(rec.orphaned)).length;
  const orphanedCount =
    typeof value.orphaned_records_count === "number"
      ? value.orphaned_records_count
      : orphanedEntriesCount;
  const legacyRecords = value.legacy_records ?? [];
  const staleRecords: CloudflareStaleRecord[] =
    value.stale_records != null
      ? value.stale_records
      : recordEntries
          .filter(([, rec]) => (rec.stale_record_ids?.length ?? 0) > 0)
          .map(([gateKey, rec]) => ({
            gate_id:
              typeof rec.gate_id === "number" && rec.gate_id > 0
                ? rec.gate_id
                : Number(gateKey) || 0,
            gate_name: rec.gate_name,
            hostname: rec.hostname,
            stale_record_ids: rec.stale_record_ids,
            orphaned: rec.orphaned,
          }));
  const staleRecordsCount = countCloudflareStaleRecords(value);
  const migrationPending =
    Boolean(value.migration_pending) || legacyRecords.length > 0 || staleRecordsCount > 0;
  const staleOnlyPending = legacyRecords.length === 0 && staleRecordsCount > 0;
  const allStaleOrphaned =
    staleOnlyPending && staleRecords.length > 0 && staleRecords.every((item) => Boolean(item.orphaned));
  const showMigrateAction = migrationPending && !allStaleOrphaned;
  const latestMigrateJob = latestJob(cfJobs.data, "cf-migrate");
  const migrateRunning = latestMigrateJob?.status === "running";

  const sortedRecordEntries = [...recordEntries].sort(([, a], [, b]) => {
    const score = (r: CloudflareManagedRecord) =>
      r.orphaned ? 3 : r.legacy ? 2 : (r.stale_record_ids?.length ?? 0) > 0 ? 1 : 0;
    return score(b) - score(a);
  });

  const exactCertSummary = summarizeExactCerts(recordEntries.map(([, rec]) => rec));
  const domainPreview = firstLevelPreview(f.subdomain_prefix, f.zone_name);
  const savedDomainPreview = firstLevelPreview(value.subdomain_prefix, value.zone_name);
  const prefixChangedWhilePending =
    migrationPending &&
    f.subdomain_prefix.trim().toLowerCase() !== (value.subdomain_prefix ?? "").trim().toLowerCase();
  const canStartMigration =
    value.enabled &&
    value.token_set &&
    Boolean(value.zone_id) &&
    Boolean(value.zone_name) &&
    !dirty &&
    !migrateRunning &&
    !isBusy() &&
    !save.busy;
  const migrationDisabledHint = dirty
    ? "下方存在未保存的表单修改；可先保存设置或放弃修改后再发起迁移。"
    : !value.enabled || !value.token_set || !value.zone_id || !value.zone_name
      ? "请先启用托管并保存有效的 API Token、Zone ID 与根域名。"
      : "";

  return (
    <div className="stack">
      <Notice tone="info">
        最小权限要求：请在 Cloudflare 控制台创建仅限目标域名的自定义 API Token，只需授予 <strong>Zone:DNS:Edit</strong> 与 <strong>Zone:Read</strong>；每台 VPS 使用一级子域名与独立 DNS-01 精确证书，兼容 Cloudflare 免费版 Universal SSL。若需在客户端通过 <strong>443 端口</strong>接入且 VPS 仅开放非特权回源端口（2053/8443 等），请额外授予 <strong>Zone:Origin Rules:Edit</strong>。
      </Notice>

      {value.last_error && (
        <Notice tone="bad">最近一次托管或签发异常：{value.last_error}</Notice>
      )}

      <InsetRows className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-4)]">
        <InsetRow className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <strong className="text-body">托管状态</strong>
            <small className="block text-[var(--weir-ink-3)]">
              最近校验：{value.verified_at ? date(value.verified_at) : "未知"}
            </small>
          </div>
          <Badge variant="status" tone={value.enabled && value.token_set ? "ok" : "neutral"}>
            <StatusLamp size="sm" tone={value.enabled && value.token_set ? "ok" : "off"} />
            {value.enabled && value.token_set ? "已启用" : value.enabled ? "待配置凭据" : "未启用"}
          </Badge>
        </InsetRow>

        <InsetRow className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <strong className="text-body">
              一级子域名与按 VPS 精确证书
              {savedDomainPreview ? (
                <span className="ml-1 font-[family-name:var(--weir-mono)] text-meta font-normal text-[var(--weir-ink-2)]">
                  （{formatHost(savedDomainPreview, masked)}）
                </span>
              ) : null}
            </strong>
            <small className="block text-[var(--weir-ink-3)]">
              {exactCertSummary.detail}
              {value.wildcard_cert_id ? ` · 遗留泛域名证书 #${value.wildcard_cert_id} 仅作迁移期只读回退` : ""}
            </small>
          </div>
          <Badge variant="status" tone={exactCertSummary.tone}>
            <StatusLamp size="sm" tone={exactCertSummary.tone === "neutral" ? "unknown" : exactCertSummary.tone} />
            {exactCertSummary.label}
          </Badge>
        </InsetRow>

        <InsetRow className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <strong className="text-body">已托管 VPS 记录</strong>
            <small className="block text-[var(--weir-ink-3)]">
              托管记录数由 VPS 绑定自动维护 ·{" "}
              <TextLink render={<Link to="/gates" />}>前往 VPS 与节点管理记录</TextLink>
            </small>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {legacyRecords.length > 0 && (
              <Badge variant="soft" tone="warn" className="tabular-nums">
                {legacyRecords.length} 条旧二级待迁移
              </Badge>
            )}
            {staleRecordsCount > 0 && (
              <Badge variant="soft" tone="warn" className="tabular-nums">
                {staleRecordsCount} 条旧 DNS 待清理
              </Badge>
            )}
            {orphanedCount > 0 && (
              <Badge variant="soft" tone="warn" className="tabular-nums">
                {orphanedCount} 条孤立待清理
              </Badge>
            )}
            <Badge variant="soft" tone="neutral" className="tabular-nums">
              {recordsCount === null ? "未知" : `${recordsCount} 条`}
            </Badge>
          </div>
        </InsetRow>

        <InsetRow className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <strong className="text-body">Cloudflare Origin Rules（443 端口解锁）</strong>
              <Badge variant="status" tone={originRulesBadge.tone}>
                <StatusLamp size="sm" tone={originRulesBadge.lamp} />
                {originRulesBadge.label}
              </Badge>
              <Badge variant="soft" tone="neutral" className="tabular-nums">
                {originRulesCount === null ? "规则数未知" : `${originRulesCount} 条规则`}
              </Badge>
            </div>
            <small className="block text-[var(--weir-ink-3)]">
              按托管主机名将 Cloudflare 443 回源重写为对应节点 CF 支持端口（自动保留非 Weir 既有规则）；最近同步：
              {originRulesInfo?.synced_at ? date(originRulesInfo.synced_at) : "未知"}
            </small>
            {(originRulesError || originRulesInfo?.error || originRulesStatusRaw === "permission_missing") && (
              <small
                className={
                  "block " +
                  (originRulesStatusRaw === "permission_missing"
                    ? "text-[var(--weir-warn-ink)]"
                    : "text-[var(--weir-bad-ink)]")
                }
              >
                {originRulesError ||
                  originRulesInfo?.error ||
                  "API Token 缺少 Zone:Origin Rules:Edit 权限，未影响现有 DNS 托管。"}
              </small>
            )}
          </div>
          <ActionButton
            type="button"
            size="sm"
            variant="outline"
            className="self-start shrink-0 sm:self-center"
            state={originRulesState}
            busyText="正在同步…"
            disabled={save.busy || isBusy() || !value.enabled || !value.token_set || !value.zone_id}
            onClick={() => void handleSyncOriginRules()}
          >
            同步 Origin Rules
          </ActionButton>
        </InsetRow>
      </InsetRows>

      <ActionsWait wait={waitFor("origin-rules")} />

      {(migrationPending || latestMigrateJob) && (
        <div className="stack rounded-[var(--weir-radius)] border border-[var(--weir-line)] bg-[var(--weir-well)] p-[var(--weir-space-4)]">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="min-w-0 flex-1 stack-tight">
              <div className="flex flex-wrap items-center gap-2">
                <strong className="text-body">
                  {staleOnlyPending ? "遗留旧 DNS 记录待清理" : "一级子域名与精确证书批量迁移"}
                </strong>
                <Badge variant="status" tone={migrateRunning ? "info" : migrationPending ? "warn" : "ok"}>
                  <StatusLamp size="sm" tone={migrateRunning ? "active" : migrationPending ? "warn" : "ok"} />
                  {migrateRunning
                    ? staleOnlyPending
                      ? "清理进行中"
                      : "迁移进行中"
                    : migrationPending
                      ? staleOnlyPending
                        ? `待清理 ${staleRecordsCount} 条`
                        : "待迁移"
                      : "已完成"}
                </Badge>
              </div>
              <small className="text-[var(--weir-ink-3)]">
                {migrationPending
                  ? staleOnlyPending
                    ? allStaleOrphaned
                      ? `所有托管主机名均已切换为一级子域名，但仍有 ${staleRecordsCount} 条已删除 VPS 遗留的旧 Cloudflare DNS 记录待清理；请点击下方每条记录右侧的「重试清理 DNS」移除。清理完成前不可修改前缀。`
                      : `所有托管主机名均已切换为一级子域名，但仍有 ${staleRecordsCount} 条迁移遗留的旧 Cloudflare DNS 记录尚未清理；在清理完成前不可修改子域名前缀。点击右侧「清理遗留旧记录」可触发后台任务自动清理。`
                    : `检测到旧二级子域名记录${staleRecordsCount > 0 ? `及 ${staleRecordsCount} 条未清理的遗留旧 DNS 记录` : "或仍引用旧泛域名证书的节点"}。批量迁移会逐台新建一级子域名解析、经 DNS-01 签发精确证书并切换节点，全部完成后自动清理旧记录与无引用的旧泛域名证书。迁移期间不可修改前缀。`
                  : "所有托管记录均已使用一级子域名与按 VPS 精确证书，且无遗留旧记录。"}
              </small>
            </div>
            {showMigrateAction && (
              <ActionGroup>
                {dirty && (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={save.busy || isBusy()}
                    onClick={() => {
                      draft.reset();
                      save.reset();
                    }}
                  >
                    放弃表单修改
                  </Button>
                )}
                <Button
                  type="button"
                  size="sm"
                  disabled={!canStartMigration}
                  title={migrationDisabledHint || undefined}
                  busy={isBusy("migrate")}
                  busyText="正在启动…"
                  onClick={() => void handleStartMigration(false, staleOnlyPending)}
                >
                  {staleOnlyPending ? "清理遗留旧记录" : "开始批量迁移"}
                </Button>
                {latestMigrateJob?.status === "failed" && (
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={!canStartMigration}
                    title={migrationDisabledHint || undefined}
                    busy={isBusy("migrate-force")}
                    busyText="正在重试…"
                    onClick={() => void handleStartMigration(true, staleOnlyPending)}
                  >
                    跳过退避重试
                  </Button>
                )}
              </ActionGroup>
            )}
          </div>
          {showMigrateAction && !canStartMigration && migrationDisabledHint && (
            <small className="text-[var(--weir-warn-ink)]">{migrationDisabledHint}</small>
          )}

          {legacyRecords.length > 0 && (
            <InsetRows className="rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] px-3">
              {legacyRecords.map((item) => (
                <InsetRow key={item.gate_id} className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      {item.orphaned ? (
                        <strong className="text-meta">{item.gate_name || `VPS #${item.gate_id}`}</strong>
                      ) : (
                        <ObjectLink to={{ type: "gate", id: item.gate_id, name: item.gate_name || `VPS #${item.gate_id}` }} />
                      )}
                      {item.orphaned && <Badge variant="soft" tone="warn">原 VPS 已删除</Badge>}
                    </div>
                    <small className="block font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)] break-all">
                      {formatHost(item.hostname, masked)}
                      {item.target_hostname ? ` → ${formatHost(item.target_hostname, masked)}` : ""}
                    </small>
                  </div>
                  <Badge variant="soft" tone="warn">待迁移</Badge>
                </InsetRow>
              ))}
            </InsetRows>
          )}

          {staleRecords.length > 0 && (
            <InsetRows className="rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-panel)] px-3">
              {staleRecords.map((item, idx) => {
                const itemCount = Array.isArray(item.stale_record_ids)
                  ? item.stale_record_ids.length
                  : typeof item.stale_count === "number"
                    ? item.stale_count
                    : 1;
                const staleIdsText =
                  item.stale_record_ids && item.stale_record_ids.length > 0
                    ? item.stale_record_ids.join("、")
                    : item.record_id || "";
                const cleanupKey = `cleanup:${item.gate_id}`;
                return (
                  <InsetRow
                    key={`${item.gate_id}-${item.record_id ?? idx}`}
                    className="flex flex-wrap items-center justify-between gap-2"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        {item.orphaned || item.gate_id <= 0 ? (
                          <strong className="text-meta">{item.gate_name || `VPS #${item.gate_id}`}</strong>
                        ) : (
                          <ObjectLink
                            to={{
                              type: "gate",
                              id: item.gate_id,
                              name: item.gate_name || `VPS #${item.gate_id}`,
                            }}
                          />
                        )}
                        {item.orphaned && <Badge variant="soft" tone="warn">原 VPS 已删除</Badge>}
                      </div>
                      <small className="block font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)] break-all">
                        {item.hostname ? `${formatHost(item.hostname, masked)} · ` : ""}
                        待清理旧 DNS 记录{itemCount > 1 ? `（${itemCount} 条）` : ""}
                        {staleIdsText ? `：${staleIdsText}` : ""}
                      </small>
                    </div>
                    {item.orphaned && item.gate_id > 0 ? (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        disabled={save.busy || isBusy("delete")}
                        busy={isBusy(cleanupKey)}
                        busyText="正在清理…"
                        onClick={() =>
                          void handleCleanupRecord(String(item.gate_id), item.gate_id, {
                            gate_id: item.gate_id,
                            gate_name: item.gate_name,
                            hostname: item.hostname,
                            orphaned: true,
                          })
                        }
                      >
                        重试清理 DNS
                      </Button>
                    ) : (
                      <Badge variant="soft" tone="warn" className="tabular-nums">
                        {itemCount > 1 ? `${itemCount} 条待清理` : "待清理旧 DNS"}
                      </Badge>
                    )}
                  </InsetRow>
                );
              })}
            </InsetRows>
          )}

          <JobLine
            id={migrateJobId}
            job={latestMigrateJob}
            idle={
              staleOnlyPending
                ? "点击「清理遗留旧记录」查看旧 DNS 记录清理进度与结果"
                : "点击「开始批量迁移」查看逐台迁移进度与结果"
            }
            detailDescription="关掉这个窗口任务照常进行；可随时回到此处查看逐台执行进度与日志。"
            onFinish={() => void refreshRelated()}
          />
          {migrateError && <Notice tone="bad">{migrateError}</Notice>}
        </div>
      )}

      {orphanedCount > 0 && (
        <Notice tone="warn">
          有 {orphanedCount} 条原 VPS 已删除但尚未清理的 Cloudflare DNS 记录，可点击下方对应记录右侧的「重试清理 DNS」移除。
        </Notice>
      )}

      {recordEntries.length > 0 && (
        <Collapsible
          variant="section"
          defaultOpen={orphanedCount > 0 || legacyRecords.length > 0 || staleRecordsCount > 0}
          title="已托管的 VPS DNS 记录与精确证书"
          summary={
            orphanedCount > 0 || legacyRecords.length > 0 || staleRecordsCount > 0
              ? `${recordEntries.length} 条记录（${[legacyRecords.length > 0 ? `${legacyRecords.length} 旧二级` : "", staleRecordsCount > 0 ? `${staleRecordsCount} 旧 DNS 待清理` : "", orphanedCount > 0 ? `${orphanedCount} 孤立待清理` : ""].filter(Boolean).join(" · ")}）`
              : `${recordEntries.length} 台 VPS`
          }
        >
          <InsetRows>
            {sortedRecordEntries.map(([gateKey, rec]) => {
              const parsedKey = Number(gateKey);
              const gateId =
                typeof rec.gate_id === "number" && rec.gate_id > 0
                  ? rec.gate_id
                  : Number.isInteger(parsedKey) && parsedKey > 0
                    ? parsedKey
                    : undefined;
              const isOrphaned = Boolean(rec.orphaned);
              const isLegacy = Boolean(rec.legacy);
              const certMeta = rec.cert_health ? certHealthMap[rec.cert_health] ?? certHealthMap.unknown : null;
              const cleanupKey = `cleanup:${gateKey}`;
              const wait = waitFor(cleanupKey);
              return (
                <InsetRow key={gateKey} className="stack-tight">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        {isOrphaned ? (
                          <strong className="text-body">{rec.gate_name || (gateId ? `VPS #${gateId}` : gateKey)}</strong>
                        ) : gateId ? (
                          <ObjectLink to={{ type: "gate", id: gateId, name: rec.gate_name || `VPS #${gateId}` }} />
                        ) : (
                          <strong>{rec.gate_name || gateKey}</strong>
                        )}
                        {isOrphaned && (
                          <Badge variant="soft" tone="warn">
                            原 VPS 已删除 · 待清理
                          </Badge>
                        )}
                        {isLegacy && !isOrphaned && (
                          <Badge variant="soft" tone="warn">
                            旧二级域名 · 待迁移
                          </Badge>
                        )}
                        {!isOrphaned && (rec.stale_record_ids?.length ?? 0) > 0 && (
                          <Badge variant="soft" tone="warn" className="tabular-nums">
                            遗留旧 DNS ×{rec.stale_record_ids!.length} · 待清理
                          </Badge>
                        )}
                        {!isOrphaned && certMeta && (
                          <Badge variant="status" tone={certMeta.tone}>
                            <StatusLamp size="sm" tone={certMeta.tone === "neutral" ? "unknown" : certMeta.tone} />
                            精确证书{certMeta.label}
                          </Badge>
                        )}
                        {rec.hostname && (
                          <code className="text-meta text-[var(--weir-ink-2)]">{formatHost(rec.hostname, masked)}</code>
                        )}
                      </div>
                      <small className="block text-[var(--weir-ink-3)]">
                        解析 IP：{rec.ip ? formatHost(rec.ip, masked) : "未知"}
                        {rec.cert_not_after ? ` · 证书至 ${date(rec.cert_not_after)}` : ""}
                        {" · "}更新于 {rec.updated_at ? date(rec.updated_at) : "未知"}
                      </small>
                    </div>
                    {isOrphaned && (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        disabled={save.busy || isBusy("delete") || !gateId}
                        busy={isBusy(cleanupKey)}
                        busyText="正在清理…"
                        onClick={() => {
                          if (gateId) void handleCleanupRecord(gateKey, gateId, rec);
                        }}
                      >
                        重试清理 DNS
                      </Button>
                    )}
                  </div>
                  {wait && (
                    <small className="block text-[var(--weir-ink-3)]">
                      <WaitText wait={wait} />
                    </small>
                  )}
                </InsetRow>
              );
            })}
          </InsetRows>
        </Collapsible>
      )}

      {cleanupError && (
        <Notice tone="bad">清理遗留 DNS 记录失败：{cleanupError}</Notice>
      )}

      <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
        <div className="settings-group">
          <SwitchField
            placement="end"
            label="启用 Cloudflare 一级子域名托管与按 VPS 精确证书"
            description="开启后可为每台 VPS 自动分配一级子域名解析，并经 DNS-01 单独签发及自动续签精确证书。"
            checked={f.enabled}
            onCheckedChange={(enabled) => setF((prev) => ({ ...prev, enabled }))}
          />
        </div>

        <FormGrid>
          <Field
            label="API Token"
            name="api_token"
            hint={value.token_set ? "已保存 Token；留空则沿用原值，仅在更换时填写。" : "仅需目标域名的 Zone:DNS:Edit + Zone:Read 权限。"}
          >
            <PasswordInput
              autoComplete="new-password"
              data-1p-ignore
              data-lpignore="true"
              placeholder={value.token_set ? "留空保留已保存 Token" : "粘贴 Cloudflare API Token"}
              value={f.api_token}
              onChange={(e) => setF((prev) => ({ ...prev, api_token: e.target.value }))}
            />
          </Field>

          <Field label="Zone ID" name="zone_id" hint="32 位 Cloudflare 区域 ID；可先填 Token 后点测通自动读取。">
            <Input
              autoComplete="off"
              className="font-[family-name:var(--weir-mono)]"
              placeholder="例如 023e105f4ecef8ad9ca31a8372d0c353"
              value={f.zone_id}
              onChange={(e) => setF((prev) => ({ ...prev, zone_id: e.target.value.trim() }))}
            />
          </Field>

          <Field label="根域名（Zone Name）" name="zone_name" hint="填写你在 Cloudflare 托管的根域名，如 example.com。">
            <Input
              autoComplete="off"
              placeholder="example.com"
              value={f.zone_name}
              onChange={(e) => setF((prev) => ({ ...prev, zone_name: e.target.value.trim() }))}
            />
          </Field>

          <Field
            label="一级子域名前缀（可选）"
            name="subdomain_prefix"
            customError={prefixChangedWhilePending ? "存在待迁移或待清理记录，请先完成迁移后再修改前缀" : undefined}
            hint={
              migrationPending
                ? "当前存在待迁移或待清理的旧记录，完成上方迁移任务前已锁定前缀修改。"
                : domainPreview
                  ? `实时预览：${formatHost(domainPreview, masked)}（仅支持小写字母、数字和单个连字符）`
                  : "可留空（格式 <slug>-<id>.<zone>）；填写前缀后格式为 <prefix>-<slug>-<id>.<zone>。"
            }
          >
            <Input
              autoComplete="off"
              disabled={migrationPending || save.busy}
              placeholder="留空或填前缀，如 edge"
              value={f.subdomain_prefix}
              onChange={(e) => setF((prev) => ({ ...prev, subdomain_prefix: e.target.value.trim().toLowerCase() }))}
            />
          </Field>
        </FormGrid>

        <ActionGroup>
          <Button type="submit" disabled={save.busy || !dirty || prefixChangedWhilePending} busy={save.busy} busyText="正在保存…">
            保存设置
          </Button>
          {dirty && (
            <Button type="button" variant="ghost" disabled={save.busy} onClick={draft.reset}>
              放弃修改
            </Button>
          )}
          <ActionButton
            type="button"
            variant="outline"
            state={testState}
            busyText="正在测通…"
            disabled={save.busy || isBusy()}
            onClick={() => void handleTestClick()}
          >
            测通 Token 与域名权限
          </ActionButton>
          {(value.enabled || value.token_set || value.zone_id) && (
            <Button
              type="button"
              variant="destructive"
              disabled={save.busy || isBusy()}
              busy={isBusy("delete")}
              busyText="正在解绑…"
              onClick={() => void handleDelete()}
            >
              解绑并停用
            </Button>
          )}
        </ActionGroup>

        <ActionsWait wait={waitFor("test")} />

        {dirty && (
          <small className="text-[var(--weir-ink-3)]">
            有未保存的修改；请先保存设置后再发起批量迁移或为 VPS 分配托管记录。
          </small>
        )}
        {save.error && <Notice tone="bad">{save.error}</Notice>}
        {testOutcome && (
          <div className="stack-tight">
            <Notice tone={testOutcome.tone}>{testOutcome.text}</Notice>
            {testOutcome.zones && testOutcome.zones.length > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                <small className="text-[var(--weir-ink-3)]">可用域名（点击填入）：</small>
                {testOutcome.zones.map((z) => (
                  <Chip
                    key={z.id}
                    selected={f.zone_id === z.id}
                    meta={z.id.slice(0, 8)}
                    onClick={() => setF((prev) => ({ ...prev, zone_id: z.id, zone_name: z.name }))}
                  >
                    {formatHost(z.name, masked)}
                  </Chip>
                ))}
              </div>
            )}
          </div>
        )}
      </Form>
    </div>
  );
}
